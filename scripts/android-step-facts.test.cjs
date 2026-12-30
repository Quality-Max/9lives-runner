const assert = require('node:assert/strict');
const test = require('node:test');
const {stepFacts, tapFacts, inputSignature} = require('./android-step-facts.cjs');

// A protocol-shaped test: fixture steps around target steps, the last of
// which may stop with a status and reason.
function traced(testId, operations, end = {}) {
  const frames = [{type: 'test_begin', testId}, {type: 'step_end', testId, category: 'fixture', status: 'passed'}];
  operations.forEach((operation, i) => {
    const last = i === operations.length - 1;
    frames.push({type: 'step_end', testId, category: operation.startsWith('assert-') ? 'assertion' : 'action', operation,
      status: last && end.step ? end.step : 'passed', ...(last && end.reason ? {control: 'session.status', reason: end.reason} : {})});
  });
  frames.push({type: 'test_end', testId, status: end.test ?? 'passed'});
  return frames;
}

test('a passing test reports its status and step count only', () => {
  assert.deepEqual(stepFacts(traced('a', ['open', 'reset', 'fill', 'tap', 'assert-text'])), [{status: 'passed', steps: 5}]);
});

test('each test of a stream names its first failed step, in stream order', () => {
  // The 2026-11-26 isolation miss: the second test failed its first read after reset.
  const frames = [
    ...traced('first', ['open', 'reset', 'assert-text', 'tap', 'assert-text', 'assert-text'], {step: 'failed', reason: 'assertion_failed', test: 'failed'}),
    ...traced('second', ['open', 'reset', 'assert-text'], {step: 'failed', reason: 'assertion_failed', test: 'failed'}),
  ];
  assert.deepEqual(stepFacts(frames), [
    {status: 'failed', steps: 6, failed: {step: 6, operation: 'assert-text', reason: 'assertion_failed'}},
    {status: 'failed', steps: 3, failed: {step: 3, operation: 'assert-text', reason: 'assertion_failed'}},
  ]);
});

test('the first failed step is named even when a later step fails too', () => {
  const frames = traced('a', ['open', 'reset'], {step: 'failed', reason: 'operation_failed', test: 'failed'});
  frames.splice(-1, 0, {type: 'step_end', testId: 'a', category: 'assertion', operation: 'assert-text', status: 'failed', reason: 'assertion_failed'});
  assert.deepEqual(stepFacts(frames), [{status: 'failed', steps: 3, failed: {step: 2, operation: 'reset', reason: 'operation_failed'}}]);
});

test('an operation timeout keeps its own reason', () => {
  const timedOut = traced('a', ['open', 'reset', 'assert-text'], {step: 'failed', reason: 'operation_timeout', test: 'failed'});
  assert.deepEqual(stepFacts(timedOut)[0].failed, {step: 3, operation: 'assert-text', reason: 'operation_timeout'});
});

test('a test-budget timeout keeps Playwright\x27s timedOut status, and every engine status is kept', () => {
  // The test budget ran out during the last step: the test ends `timedOut`.
  const budget = traced('a', ['open', 'reset', 'assert-text'], {step: 'failed', reason: 'deadline', test: 'timedOut'});
  assert.deepEqual(stepFacts(budget), [{status: 'timedOut', steps: 3, failed: {step: 3, operation: 'assert-text', reason: 'deadline'}}]);
  for (const status of ['passed', 'failed', 'skipped']) {
    assert.equal(stepFacts([{type: 'test_end', testId: 'a', status}])[0].status, status);
  }
  // A status the engine never accepts is not passed through.
  const interrupted = traced('b', ['open', 'tap'], {step: 'interrupted', test: 'interrupted'});
  assert.deepEqual(stepFacts(interrupted), [{status: 'other', steps: 2, failed: {step: 2, operation: 'tap', status: 'other'}}]);
});

test('only fixed words are kept: other text becomes `other` or is dropped', () => {
  const frames = [
    {type: 'step_end', testId: 'a', operation: 'Sent $5 to Ada', status: 'failed', reason: 'expected "Signed in"'},
    {type: 'test_end', testId: 'a', status: 'Signed out'},
  ];
  assert.deepEqual(stepFacts(frames), [{status: 'other', steps: 1, failed: {step: 1, operation: 'other'}}]);
  assert.doesNotMatch(JSON.stringify(stepFacts(frames)), /Sent|Ada|Signed/);
});

test('frames without a test, and a test that never ended, are handled', () => {
  assert.deepEqual(stepFacts([]), []);
  assert.deepEqual(stepFacts([{type: 'run_started'}, null, {type: 'step_end', testId: 'a', operation: 'open', status: 'passed'}]), [{status: 'none', steps: 1}]);
});

const read = (...events) => ({log: 'read', events});
const touched = control => [`touch down ${control}`, `touch up ${control}`];

test('a tap reported done is compared with what the app handled', () => {
  const transfer = traced('a', ['open', 'reset', 'fill', 'fill', 'tap', 'assert-text'], {step: 'failed', reason: 'assertion_failed', test: 'failed'});
  const fills = ['create', 'drawn', 'focus in', ...touched('recipient'), ...touched('amount')];
  assert.deepEqual(tapFacts(transfer, [read(...fills, ...touched('send'), 'click send 1 3')]), [{reported: 1, handled: 1, outcome: 'handled'}]);
  // The fills' own touches never count for the lost tap on send.
  assert.deepEqual(tapFacts(transfer, [read(...fills)]), [{reported: 1, handled: 0, outcome: 'missed'}]);
  assert.deepEqual(tapFacts(transfer, [read(...fills, ...touched('send'))]), [{reported: 1, handled: 0, outcome: 'unhandled'}]);
  // The 2026-11-27 local failure: no focus, no touch, no handler.
  assert.deepEqual(tapFacts(transfer, [read('create', 'drawn')]), [{reported: 1, handled: 0, outcome: 'unfocused'}]);
  assert.deepEqual(tapFacts(transfer, [{log: 'unreachable'}]), [{reported: 1, outcome: 'unread'}]);
  assert.deepEqual(tapFacts(transfer, [{...read('create'), truncated: true}]), [{reported: 1, outcome: 'unread'}]);
  assert.deepEqual(tapFacts(transfer, []), [undefined]);
  // An empty, malformed, cut or headless log proves no lost tap.
  for (const log of [read(), read('drawn', 'focus in'), read('create'), {...read('create', 'drawn'), other: 1}, {...read('create', 'drawn'), partial: true}, {log: 'read'}]) {
    const taps = tapFacts(transfer, [log]);
    assert.deepEqual(taps, [{reported: 1, outcome: 'unread'}]);
    assert.equal(inputSignature({taps}), undefined);
  }
});

test('only completed taps since the last reset count, per test', () => {
  // A tap that failed was not reported done; a reset clears the app's log.
  assert.deepEqual(tapFacts(traced('a', ['open', 'reset', 'tap'], {step: 'failed', reason: 'operation_timeout'}), [read('create')]), [undefined]);
  assert.deepEqual(tapFacts(traced('a', ['open', 'tap', 'reset', 'assert-text']), [read('create', 'drawn out')]), [undefined]);
  // The 2026-12-26 isolation-defect run: with reset suppressed, the second
  // test's tap followed an open whose app never took focus.
  const frames = [
    ...traced('first', ['open', 'reset', 'assert-text', 'tap', 'assert-text', 'assert-text'], {step: 'failed', reason: 'assertion_failed', test: 'failed'}),
    ...traced('second', ['open', 'reset', 'assert-text', 'tap', 'assert-text'], {step: 'failed', reason: 'assertion_failed', test: 'failed'}),
  ];
  const taps = tapFacts(frames, [read('create', 'drawn out', 'focus in', ...touched('sign-in'), 'click sign-in'), read('create', 'drawn out')]);
  assert.deepEqual(taps.map(tap => tap.outcome), ['handled', 'unfocused']);
  assert.equal(inputSignature({taps}), 'lost-tap-unfocused');
});

test('a failed reset can erase the evidence of a tap that already landed', () => {
  const frames = [
    ...traced('first', ['open', 'tap', 'assert-text']),
    ...traced('second', ['open', 'tap', 'terminate', 'activate', 'reset'], {step: 'failed', reason: 'operation_failed', test: 'failed'}),
  ];
  const taps = tapFacts(frames, [
    read('create', 'drawn out', 'focus in', ...touched('sign-in'), 'click sign-in'),
    read('create', 'drawn out'),
  ]);
  assert.deepEqual(taps, [{reported: 1, handled: 1, outcome: 'handled'}, undefined]);
  assert.equal(inputSignature({taps}), undefined);
  assert.equal(inputSignature({taps, tests: {second: {driverReason: 'relaunch_focus_unknown'}}}), 'input-focus-unread');
});

test('observed focus, an unavailable reading and a lost tap have different signatures', () => {
  for (const cause of ['relaunch_focus_none', 'relaunch_focus_other']) {
    assert.equal(inputSignature({driverReason: cause}), 'no-input-focus');
    assert.equal(inputSignature({driverReason: 'open_failed_input_focus', driverCause: cause}), 'no-input-focus');
    assert.equal(inputSignature({tests: {first: {}, second: {driverReason: cause}}}), 'no-input-focus');
  }
  for (const facts of [{driverReason: 'relaunch_focus_unknown'}, ...['relaunch_focus_unknown', 'device_command_failed', undefined]
    .map(driverCause => ({driverReason: 'open_failed_input_focus', driverCause}))]) {
    assert.equal(inputSignature(facts), 'input-focus-unread');
    assert.equal(inputSignature({tests: {first: facts}}), 'input-focus-unread');
  }
  assert.equal(inputSignature({driverReason: '', taps: [undefined, {reported: 1, handled: 0, outcome: 'missed'}]}), 'lost-tap-missed');
  // Another failure is never named as either: a handled tap, an unread log,
  // a relaunch that was not reported, an adb failure elsewhere, or no facts.
  for (const facts of [{taps: [{outcome: 'handled'}]}, {taps: [{outcome: 'unread'}]}, {driverReason: 'relaunch_failed'}, {driverReason: 'device_command_failed'}, {tests: {}}, {}])
    assert.equal(inputSignature(facts), undefined);
});
