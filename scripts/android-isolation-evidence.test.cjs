const assert = require('node:assert/strict');
const test = require('node:test');
const {assertIsolationEvidence} = require('./android-isolation-evidence.cjs');
const {stepFacts} = require('./android-step-facts.cjs');

// Protocol-shaped traces of the private isolation spec. Passing target steps
// intentionally omit controls, as the real reporter does for privacy.
function trace(mode) {
  let step = 0;
  return [
    ['open', 'reset', 'assert-text', 'tap', 'assert-text', 'assert-text'],
    ['open', 'reset', 'assert-text', 'tap', 'assert-text', 'terminate', 'activate', 'assert-text', 'reset', 'assert-text'],
  ].flatMap((operations, index) => {
    const testId = `test-${index}`;
    const status = index === 0 || mode === 'isolation-defect' ? 'failed' : 'passed';
    const fixture = () => ({type: 'step_end', testId, stepId: `step-${++step}`, category: 'fixture', status: 'passed'});
    return [
      {type: 'test_begin', testId, retry: 0, expectedStatus: 'passed'}, fixture(),
      ...operations.map((operation, i) => ({
        type: 'step_end', testId, stepId: `step-${++step}`,
        category: operation.startsWith('assert-') ? 'assertion' : 'action', operation,
        status: i === operations.length - 1 ? status : 'passed',
        ...(i === operations.length - 1 && status === 'failed' ? {control: 'session.status', reason: 'assertion_failed'} : {}),
      })),
      fixture(), {type: 'test_end', testId, status},
    ];
  });
}

for (const mode of ['isolation', 'isolation-defect']) {
  test(`${mode}: accepts the complete prerequisite and assertion sequence`, () => {
    assert.doesNotThrow(() => assertIsolationEvidence(trace(mode), mode));
  });
  test(`${mode}: rejects a teardown failure in the intentionally failing test`, () => {
    const frames = trace(mode);
    frames.filter(f => f.testId === 'test-0' && f.category === 'fixture').at(-1).status = 'failed';
    assert.throws(() => assertIsolationEvidence(frames, mode), /isolation:/);
  });
}

test('rejects the first test failing before sign-in', () => {
  const frames = trace('isolation');
  const failure = frames.find(f => f.testId === 'test-0' && f.operation === 'assert-text');
  Object.assign(failure, {status: 'failed', control: 'session.status', reason: 'assertion_failed'});
  const truncated = frames.filter(f => f.testId !== 'test-0' || !f.operation || frames.indexOf(f) <= frames.indexOf(failure));
  assert.throws(() => assertIsolationEvidence(truncated, 'isolation'), /isolation:/);
});

test('rejects the defect control failing its persistence assertion before the final reset', () => {
  const frames = trace('isolation-defect');
  const activateIndex = frames.findIndex(f => f.operation === 'activate');
  const failure = frames[activateIndex + 1];
  Object.assign(failure, {status: 'failed', control: 'session.status', reason: 'assertion_failed'});
  const truncated = frames.filter(f => f.testId !== 'test-1' || !f.operation || frames.indexOf(f) <= frames.indexOf(failure));
  assert.throws(() => assertIsolationEvidence(truncated, 'isolation-defect'), /isolation:/);
});

test('rejects an omitted final reset even if all assertion statuses match', () => {
  const frames = trace('isolation');
  const finalReset = frames.filter(f => f.testId === 'test-1' && f.operation === 'reset').at(-1);
  assert.throws(() => assertIsolationEvidence(frames.filter(f => f !== finalReset), 'isolation'), /isolation:/);
});

test('rejects prerequisite steps attributed to the other test', () => {
  const frames = trace('isolation');
  frames.find(f => f.testId === 'test-1' && f.operation === 'tap').testId = 'test-0';
  assert.throws(() => assertIsolationEvidence(frames, 'isolation'), /isolation:/);
});

// What one unqualified result line says (#323): the check that rejected the
// evidence and, per test, the step it stopped at. Each case below must be told
// apart from the others by these two alone, without the job's artifacts.
const qualifies = {
  isolation: [
    {status: 'failed', steps: 6, failed: {step: 6, operation: 'assert-text', reason: 'assertion_failed'}},
    {status: 'passed', steps: 10},
  ],
  'isolation-defect': [
    {status: 'failed', steps: 6, failed: {step: 6, operation: 'assert-text', reason: 'assertion_failed'}},
    {status: 'failed', steps: 10, failed: {step: 10, operation: 'assert-text', reason: 'assertion_failed'}},
  ],
};
const sequence = index => `isolation: test ${index} must complete its prerequisite and assertion sequence`;

// The first line, as the smoke prints it: Node may append a diff.
function refuses(frames, mode, message) {
  assert.throws(() => assertIsolationEvidence(frames, mode), error => {
    assert(error instanceof assert.AssertionError);
    assert.equal(error.message.split('\n')[0], message);
    return true;
  });
}

function rejects(frames, mode, message, facts) {
  refuses(frames, mode, message);
  assert.deepEqual(stepFacts(frames), facts);
}

// The nth target step (from 1) of a test stops it: later target steps never ran.
function stopAt(frames, testId, step, reason, status = 'failed') {
  const targets = frames.filter(f => f.testId === testId && f.operation);
  Object.assign(targets[step - 1], {status: 'failed', control: 'session.status', reason});
  frames.find(f => f.testId === testId && f.type === 'test_end').status = status;
  return frames.filter(f => !targets.slice(step).includes(f));
}

for (const mode of ['isolation', 'isolation-defect']) {
  test(`${mode}: the qualifying line names only the deliberate assertion failures`, () => {
    assert.deepEqual(stepFacts(trace(mode)), qualifies[mode]);
  });

  test(`${mode}: the deliberate last assertion ending as a timeout does not qualify`, () => {
    // 2026-11-25: every prerequisite passed, but the 1 s bound ended before a
    // read completed. The status and step are those of a qualifying run.
    rejects(stopAt(trace(mode), 'test-0', 6, 'operation_timeout'), mode, sequence(1),
      [{status: 'failed', steps: 6, failed: {step: 6, operation: 'assert-text', reason: 'operation_timeout'}}, qualifies[mode][1]]);
  });

  test(`${mode}: the deliberate last assertion must fail on the session status`, () => {
    const frames = trace(mode);
    frames.find(f => f.testId === 'test-0' && f.reason).control = 'sign-in';
    rejects(frames, mode, sequence(1), qualifies[mode]);
  });
}

test('a test-budget timeout is not the deliberate failure', () => {
  rejects(stopAt(trace('isolation'), 'test-0', 6, 'deadline', 'timedOut'), 'isolation', 'isolation: exact terminal outcomes',
    [{status: 'timedOut', steps: 6, failed: {step: 6, operation: 'assert-text', reason: 'deadline'}}, qualifies.isolation[1]]);
});

test('a prerequisite of test 1 that fails is named, although test 1 is expected to fail', () => {
  // 2026-12-07: reset did not complete; the second test passed.
  rejects(stopAt(trace('isolation'), 'test-0', 2, 'operation_failed'), 'isolation', sequence(1),
    [{status: 'failed', steps: 2, failed: {step: 2, operation: 'reset', reason: 'operation_failed'}}, qualifies.isolation[1]]);
});

test('the second test stopping after the first ran as designed is named', () => {
  // 2026-11-26: the first read after reset. 2026-12-08: the final reset.
  for (const [step, operation, reason] of [[3, 'assert-text', 'assertion_failed'], [9, 'reset', 'operation_failed']]) {
    rejects(stopAt(trace('isolation'), 'test-1', step, reason), 'isolation', 'isolation: exact terminal outcomes',
      [qualifies.isolation[0], {status: 'failed', steps: step, failed: {step, operation, reason}}]);
  }
});

test('a missing reset shows as a missing step, not as a failed one', () => {
  for (const [testId, index] of [['test-0', 1], ['test-1', 2]]) {
    const frames = trace('isolation');
    const reset = frames.find(f => f.testId === testId && f.operation === 'reset');
    const facts = structuredClone(qualifies.isolation);
    facts[index - 1].steps--;
    if (facts[index - 1].failed) facts[index - 1].failed.step--;
    rejects(frames.filter(f => f !== reset), 'isolation', sequence(index), facts);
  }
});

test('evidence cut before a terminal outcome does not qualify', () => {
  const frames = trace('isolation');
  const cut = frames.findIndex(f => f.testId === 'test-1' && f.operation === 'activate');
  rejects(frames.slice(0, cut), 'isolation', 'isolation: exact terminal outcomes', [qualifies.isolation[0], {status: 'none', steps: 6}]);
});

test('target steps of a test that is not one of the two are foreign', () => {
  const frames = trace('isolation');
  frames.splice(-1, 0, {type: 'step_end', testId: 'test-9', category: 'action', operation: 'tap', status: 'passed'});
  rejects(frames, 'isolation', 'isolation: foreign target steps', [...qualifies.isolation, {status: 'none', steps: 1}]);
});

test('two outcomes of one test do not stand for two tests', () => {
  const frames = trace('isolation').map(f => ({...f, testId: 'test-0'}));
  refuses(frames, 'isolation', 'isolation: distinct test identities');
});
