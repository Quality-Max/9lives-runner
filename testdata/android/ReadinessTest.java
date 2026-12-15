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

    public static void main(String[] args) throws Exception {
        expectBudget(1999, 0, "ready");
        expectBudget(2000, 0, "expired");
        expectBudget(2001, 0, "expired");
        expectBudget(0, 1900, "expired");
        expectBudget(0, 1901, "expired");
        expectBudget(1000, 900, "expired");
        expect("ready", 1, "ready");
        expect("ready", 4, "changed", "missing", "notHittable", "ready");
        expect("notHittable", 20, "notHittable");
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
