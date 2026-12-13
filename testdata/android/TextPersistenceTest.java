package dev.ninelives.agent;

// Drive the production polling loop with a virtual clock. No UI, timers or writes.
public final class TextPersistenceTest {
    private static void expect(boolean flutter, boolean expected, long[] times, boolean... observations) throws Exception {
        class Script implements Agent.Observation, Agent.Pause {
            int reads;
            long now;
            public boolean matches() {
                if (reads >= times.length || times[reads] != now) throw new AssertionError("unexpected read at " + now);
                return observations[reads++];
            }
            public void sleep(long ms) { now += ms; }
        }
        Script script = new Script();
        boolean actual = Agent.textPersists(flutter, script, script);
        if (actual != expected || script.reads != times.length) throw new AssertionError("wrong result or missing read");
    }

    public static void main(String[] args) throws Exception {
        expect(true, false, new long[]{0, 500}, true, false);
        expect(true, true, new long[]{0, 500}, true, true);
        expect(true, false, new long[]{0, 100, 600}, false, true, false);
        expect(false, true, new long[]{0}, true);
        expect(false, false, new long[]{0}, false);
    }
}
