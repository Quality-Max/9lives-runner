const assert = require('node:assert/strict');

// Called only after the engine has validated the receipt and source provenance.
function assertIsolationEvidence(frames, mode) {
  assert(['isolation', 'isolation-defect'].includes(mode), 'isolation: unknown qualification mode');
  const terminals = frames.filter(f => f.type === 'test_end');
  assert.deepEqual(terminals.map(f => f.status), ['failed', mode === 'isolation' ? 'passed' : 'failed'], 'isolation: exact terminal outcomes');
  const ids = new Set(terminals.map(f => f.testId));
  assert.equal(ids.size, 2, 'isolation: distinct test identities');
  const steps = frames.filter(f => f.type === 'step_end');
  assert(steps.filter(f => !f.operation).every(f => f.status === 'passed'), 'isolation: fixture and hook steps must pass');
  const targetSteps = steps.filter(f => f.operation);
  assert(targetSteps.every(f => ids.has(f.testId)), 'isolation: foreign target steps');
  // Passing controls are redacted by the reporter. The exact per-test order,
  // together with matched source provenance, identifies each prerequisite and
  // the final assertion without retaining expected text or page content.
  const operations = [
    ['open', 'reset', 'assert-text', 'tap', 'assert-text', 'assert-text'],
    ['open', 'reset', 'assert-text', 'tap', 'assert-text', 'terminate', 'activate', 'assert-text', 'reset', 'assert-text'],
  ];
  terminals.forEach((terminal, index) => {
    const actual = targetSteps.filter(f => f.testId === terminal.testId)
      .map(({category, operation, status, control, reason}) => ({category, operation, status, control, reason}));
    const expected = operations[index].map((operation, i, sequence) => {
      const failed = i === sequence.length - 1 && terminal.status === 'failed';
      return {
        category: operation.startsWith('assert-') ? 'assertion' : 'action', operation,
        status: failed ? 'failed' : 'passed',
        control: failed ? 'session.status' : undefined,
        reason: failed ? 'assertion_failed' : undefined,
      };
    });
    assert.deepEqual(actual, expected, `isolation: test ${index + 1} must complete its prerequisite and assertion sequence`);
  });
  return terminals;
}

// The step sequence alone cannot say why a deliberate `Signed out` check
// failed: a control that left the screen and a session that reads `Signed in`
// both end `assertion_failed`. Two independent records tell them apart. The
// receipt's layer record says the status control was still on screen, and the
// fixture's own log, which data clearing deletes with the session, says what
// each launch since the last clear drew from the stored session.
function assertIsolationState(tests, layers, terminals, mode) {
  assert(['isolation', 'isolation-defect'].includes(mode), 'isolation: unknown qualification mode');
  const failed = terminals.filter(f => f.status === 'failed').map(f => f.testId);
  const records = layers ?? [];
  assert.deepEqual(records.map(l => l.testId).sort(), [...failed].sort(), 'isolation: one layer record per deliberate failure');
  // Each refusal names what was missing: a control that left the screen, a
  // last read the device never completed (the control may well be there; an
  // `unread` one was not looked up again, which is not absence), or
  // a layer other than the app.
  terminals.forEach(({testId}, index) => {
    const record = records.find(l => l.testId === testId);
    if (!record) return;
    const {operation, reason, layer, control, command, lookupBefore} = record, name = `isolation: test ${index + 1}`;
    assert.deepEqual({operation, reason, control}, {operation: 'assert-text', reason: 'assertion_failed', control: 'present'},
      `${name} must fail on a session status still on screen (control ${control})`);
    assert.deepEqual({command, lookupBefore}, {command: 'none', lookupBefore: 'ok'}, `${name} must fail on a completed read, not a failed command`);
    assert.equal(layer, 'app', `${name} must fail in the app layer`);
  });
  // An activity Android recreates draws the same stored session again.
  const signIn = ['drawn out', 'click sign-in'];
  const expected = [
    {name: 'test 1', states: signIn, why: 'must sign in from a cleared session and stay signed in'},
    mode === 'isolation'
      ? {name: 'test 2', states: ['drawn out'], why: 'must relaunch signed out after its final reset'}
      : {name: 'test 2', states: [...signIn, 'drawn in'], why: 'must relaunch still signed in with reset disabled'},
  ];
  ['first', 'second'].forEach((key, index) => {
    const {name, states, why} = expected[index];
    const app = tests?.[key]?.app;
    assert.equal(app?.log, 'read', `isolation: ${name} app log must be read`);
    assert(!app.other && !app.truncated && !app.partial, `isolation: ${name} app log must be complete`);
    const actual = app.events.filter(e => e.startsWith('drawn') || e === 'click sign-in')
      .filter((e, i, all) => !e.startsWith('drawn') || e !== all[i - 1]);
    // Only test 1 may also be recreated after its sign-in.
    if (index === 0 && actual.length === 3 && actual[2] === 'drawn in') actual.pop();
    assert.deepEqual(actual, states, `isolation: ${name} ${why}`);
  });
}

module.exports = {assertIsolationEvidence, assertIsolationState};
