package dev.ninelives.agent;

// Script only pre-dispatch observations. A failed click cannot be replayed.
public final class ReadinessTest {
    private static final class Script extends Agent.Readiness<String> {
        final String[] sequence;
        int reads;
        long time;
        Script(String... sequence) { this.sequence = sequence; }
        @Override long now() { return time; }
        @Override void pause(long ms) { time += ms; }
        @Override String read() throws Agent.Failure {
            String result = sequence[Math.min(sequence.length - 1, reads++)];
            if (!result.equals("ready")) throw new Agent.Failure(result);
            return result;
        }
    }

    private static void expect(String result, int reads, String... sequence) throws Exception {
        Script script = new Script(sequence);
        String actual;
        try {
            actual = script.resolve();
        } catch (Agent.Failure e) {
            actual = e.getMessage();
        }
        if (!result.equals(actual) || script.reads != reads || script.time != (reads - 1) * 100L)
            throw new AssertionError("unexpected readiness result or budget");
    }

    private static void expectBudget(long readMs, long oversleepMs, String expected) throws Exception {
        Agent.Readiness<String> timed = new Agent.Readiness<String>() {
            long time;
            int reads;
            @Override long now() { return time; }
            @Override void pause(long ms) { time += ms + oversleepMs; }
            @Override String read() throws Agent.Failure {
                if (time >= 2000) throw new AssertionError("started a late read");
                if (oversleepMs > 0 && reads++ == 0) throw new Agent.Failure("changed");
                time += readMs;
                return "ready";
            }
        };
        String actual;
        try {
            actual = timed.resolve();
        } catch (Agent.Failure e) {
            actual = e.getMessage();
        }
        if (!expected.equals(actual)) throw new AssertionError("wrong observation boundary: " + actual);
    }

    private static void expectFocus(String expected, boolean required, boolean focused, boolean focusable) {
        String actual = "ready";
        try {
            Agent.checkFocus(required, focused, focusable);
        } catch (Agent.Failure e) {
            actual = e.getMessage();
        }
        if (!expected.equals(actual)) throw new AssertionError("wrong focus classification: " + actual);
    }

    public static void main(String[] args) throws Exception {
        // Before focus is requested, then after it.
        for (boolean required : new boolean[]{false, true}) {
            expectFocus("ready", required, true, true);
            expectFocus("ready", required, true, false);
            expectFocus("notHittable", required, false, false);
        }
        expectFocus("ready", false, false, true);
        expectFocus("focusLost", true, false, true);
        String socket = "/9l-gc-501/r-0123456789abcdef/d/agent-01234567";
        if (!Agent.simulatorSocket("/tmp/a.b-_" + socket) || !Agent.simulatorSocket("/tmp" + socket.replace("gc", "gs")))
            throw new AssertionError("rejected an engine socket");
        for (String invalid : new String[]{"/tmp/agent-01234567", "/tmp/.." + socket, "/tmp/." + socket,
                "/tmp/a b" + socket, "/tmp" + socket + "/other", "relative" + socket, socket + socket + socket}) {
            if (Agent.simulatorSocket(invalid)) throw new AssertionError("accepted an invalid simulator socket");
        }
        for (boolean enabled : new boolean[]{true, false}) {
            for (boolean checked : new boolean[]{true, false}) {
                if (Agent.matchesFlags("11", enabled, true, checked) != (enabled && checked) ||
                    Agent.matchesFlags("*0", enabled, true, checked) == checked ||
                    Agent.matchesFlags("1*", enabled, false, checked) != enabled) throw new AssertionError();
            }
        }
        for (String invalid : new String[]{"**", "1", "1x", "100", "*0"}) {
            try {
                Agent.matchesFlags(invalid, true, false, false);
                throw new AssertionError();
            } catch (Agent.Failure failure) {
                if (!(invalid.equals("*0") ? "unsupported" : "invalid").equals(failure.getMessage())) throw failure;
            }
        }
        expectBudget(1999, 0, "ready");
        expectBudget(2000, 0, "expired");
        expectBudget(2001, 0, "expired");
        expectBudget(0, 1900, "expired");
        expectBudget(0, 1901, "expired");
        expectBudget(1000, 900, "expired");
        expect("ready", 1, "ready");
        expect("ready", 4, "changed", "missing", "notHittable", "ready");
        expect("notHittable", 20, "notHittable");
        expect("ready", 3, "focusLost", "focusLost", "ready");
        expect("focusLost", 20, "focusLost");
        Agent.Readiness<String> slow = new Agent.Readiness<String>() {
            long time;
            @Override long now() { return time; }
            @Override void pause(long ms) { throw new AssertionError("exceeded wait budget"); }
            @Override String read() throws Agent.Failure {
                time += 1950;
                throw new Agent.Failure("changed");
            }
        };
        try {
            slow.resolve();
            throw new AssertionError("an incomplete lookup must fail");
        } catch (Agent.Failure e) {
            if (!"changed".equals(e.getMessage())) throw e;
        }
        for (String code : new String[]{"ambiguous", "unsupported", "windowChanged", "fieldReplaced", "expired", "invalid"})
            expect(code, 2, "changed", code, "ready");
    }
}
