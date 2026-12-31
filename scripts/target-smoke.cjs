// Deterministic shared web/fake-native contract qualification. No device/provider.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {createHash} = require('node:crypto');
const {spawnSync} = require('node:child_process');
const root = path.resolve(__dirname, '..');
// No branch is needed here: provenance is recorded in a throwaway repository
// below, so this smoke also runs on a detached checkout such as CI's.
const {provenanceFailure} = require('./smoke-branch.cjs');
const work = path.join(root, '.context', 'target-contract', `smoke-${Date.now()}`);
fs.mkdirSync(work, {recursive: true});
const engine = path.join(work, process.platform === 'win32' ? '9l.exe' : '9l');
function sync(command, args, options = {}) {
  const result = spawnSync(command, args, {cwd: root, encoding: 'utf8', timeout: 60000, maxBuffer: 4 << 20, ...options});
  assert.ifError(result.error);
  return result;
}
assert.equal(sync('go', ['build', '-o', engine, './cmd/9l']).status, 0);
const targetAssertions = sync(process.execPath, [path.join(root, 'node_modules', '@playwright', 'test', 'cli.js'),
  'test', '--config', 'testdata/sdk/target-assertion.config.ts', '--reporter=line']);
assert.equal(targetAssertions.status, 0, targetAssertions.stderr || targetAssertions.stdout);
// SDK-only opt-in. Kill real workers inside the synthetic driver's open and
// reset, before either can report a decision or run fixture teardown.
{
  const effects = path.join(work, 'batch-exit.effects');
  const junit = path.join(work, 'batch-exit.xml');
  const result = sync(engine, ['run', 'testdata/sdk/targets/batch-exit.spec.ts', '--sdk',
    '--config', 'testdata/sdk/targets.config.ts', '--target', 'android:finance',
    '--attempts', '1', '--timeout', '40s', '--format', 'json', '--junit', junit,
    '--receipt-dir', path.join(work, 'batch-exit'), '--pass-env', 'NINELIVES_TARGET_EFFECTS'],
    {env: {...process.env, NINELIVES_TARGET_EFFECTS: effects}});
  assert.equal(result.status, 1, 'worker exits must fail the batch');
  const {receipts: [receipt]} = JSON.parse(result.stdout);
  assert.equal(receipt.validated, true);
  assert.deepEqual(fs.readFileSync(effects, 'utf8').trim().split('\n'), ['open', 'mutation', 'reset', 'mutation']);
  assert.deepEqual(receipt.tests.map(t => [t.status, t.deviceReuse, t.targetAssertions ?? 0]), [
    ['failed', 'unverified', 0], ['passed', 'first', 1], ['failed', 'unverified', 0], ['passed', 'first', 1],
  ]);
  const dir = path.join(path.dirname(receipt.evidence.stdoutPath), 'flows');
  assert.equal(fs.readdirSync(dir).length, 4);
  assert.equal(new Set(receipt.tests.map(t => t.attemptId)).size, 4);
  const xml = fs.readFileSync(junit, 'utf8');
  for (const test of receipt.tests) {
    assert.match(test.attemptId, /^[a-f0-9]{64}$/);
    const flow = JSON.parse(fs.readFileSync(path.join(dir, test.attemptId + '.json'), 'utf8'));
    assert.equal(flow.testId, test.testId);
    assert.equal(flow.status, test.status);
    assert.equal(flow.deviceReuse, test.deviceReuse);
    assert(xml.includes(`name="flowAttemptId" value="${test.attemptId}"`));
  }
}
// Keep the public shared spec runnable on browser-only CI. A broken build
// must reach the final text assertion, even without the native toolchains.
for (const variant of ['healthy', 'defect']) {
  const result = sync(engine, ['run', 'demo/transfer/transfer.spec.ts', '--sdk',
    '--config', 'demo/transfer/playwright.config.ts', '--target', 'web:finance',
    '--attempts', '1', '--format', 'json', '--pass-env', 'TRANSFER_CASE',
    '--receipt-dir', path.join(work, `transfer-${variant}`)],
    {env: {...process.env, TRANSFER_CASE: variant}});
  const healthy = variant === 'healthy';
  assert.equal(result.status, healthy ? 0 : 1, variant);
  const {receipts} = JSON.parse(result.stdout);
  assert.equal(receipts.length, 1);
  const [receipt] = receipts;
  assert.equal(receipt.target, 'web:finance');
  assert.equal(receipt.validated, true);
  assert.equal(receipt.executedTests, 1);
  assert.equal(receipt.status, healthy ? 'passed' : 'failed');
  if (healthy) assert.equal(receipt.targetAssertions, 3);
  else {
    const [failure] = receipt.failureSummary.tests;
    assert.equal(failure.operation, 'assert-text');
    assert.equal(failure.class, 'assertion');
  }
}
// A throwaway repository supports provenance even on detached CI checkouts.
const project = path.join(work, 'project');
fs.cpSync(path.join(root, 'testdata/sdk/targets'), path.join(project, 'targets'), {recursive: true});
fs.copyFileSync(path.join(root, 'testdata/sdk/targets.config.ts'), path.join(project, 'targets.config.ts'));
const playwrightVersion = JSON.parse(fs.readFileSync(path.join(root, 'package.json'))).devDependencies['@playwright/test'];
fs.writeFileSync(path.join(project, 'package.json'), JSON.stringify({private: true, devDependencies: {'@playwright/test': playwrightVersion}}));
const git = (...args) => assert.equal(sync('git', args, {cwd: project}).status, 0, `git ${args[0]}`);
git('init', '--quiet', '-b', 'target-qualification');
git('add', 'targets', 'targets.config.ts', 'package.json');
git('-c', 'user.name=9lives', '-c', 'user.email=fixture@9lives.invalid', 'commit', '--quiet', '-m', 'Pin target fixture');
fs.symlinkSync(path.join(root, 'node_modules'), path.join(project, 'node_modules'), process.platform === 'win32' ? 'junction' : 'dir');
const spec = path.join(project, 'targets/shared.spec.ts');
const config = path.join(project, 'targets.config.ts');
const provenance = path.join(work, 'creation.json');
const creation = sync(engine, ['provenance', spec, '--agent', 'codex']);
assert.equal(creation.status, 0, provenanceFailure(creation));
fs.writeFileSync(provenance, creation.stdout, {mode: 0o600});
const cases = [];
function invoke(mode, {targets = ['android-fake:finance'], grep = 'one deterministic scenario', file = spec, extra = []} = {}) {
  const effects = path.join(work, `${mode}.effects`);
  const result = sync(engine, ['run', file, '--sdk', ...targets.flatMap(target => ['--target', target]), ...extra,
    '--config', config, '--grep', grep, '--attempts', '3', '--timeout', mode === 'deadline' ? '6s' : '20s',
    '--format', 'json', '--receipt-dir', path.join(work, mode),
    '--pass-env', 'NINELIVES_TARGET_CASE', '--pass-env', 'NINELIVES_TARGET_EFFECTS',
    ...(targets.length === 1 && file === spec ? ['--agent-provenance', provenance] : [])], {
    env: {...process.env, NINELIVES_TARGET_CASE: mode, NINELIVES_TARGET_EFFECTS: effects},
  });
  const summary = JSON.parse(result.stdout);
  fs.writeFileSync(path.join(work, `${mode}.json`), result.stdout, {mode: 0o600});
  assert.equal(summary.receipts.length, targets.length, mode);
  for (const [index, receipt] of summary.receipts.entries()) {
    assert.equal(receipt.target, targets[index], mode);
    assert.equal(receipt.attempt, 1, `${mode}: mutation must never retry`);
    if (targets.length === 1 && file === spec) assert.equal(receipt.agentProvenance.status, 'matched', mode);
  }
  const mutations = fs.existsSync(effects) ? fs.readFileSync(effects, 'utf8').trim().split('\n') : [];
  cases.push({mode, file: path.basename(file), outcome: summary.outcome, statuses: summary.receipts.map(r => r.status), attempts: summary.receipts.map(r => r.attempt)});
  return {code: result.status, summary, mutations};
}

const baseline = invoke('healthy', {targets: ['web:finance', 'android-fake:finance']});
assert.equal(baseline.code, 0);
assert.equal(baseline.summary.complete, true);
assert.deepEqual(baseline.mutations, ['mutation']);
for (const receipt of baseline.summary.receipts) {
  assert.equal(receipt.validated, true);
  assert.equal(receipt.executedTests, 1);
  assert.equal(receipt.targetAssertions, 3);
  assert.equal(receipt.verifiedAssertions, 0, 'worker-reported target checks are not independent verification');
  assert.equal(receipt.assertionCoverage, 'unknown');
  const raw = fs.readFileSync(receipt.evidence.stdoutPath, 'utf8');
  assert(!raw.includes('Sent $') && !raw.includes('receipt') && !raw.includes('amount'));
  const frames = raw.trim().split('\n').map(line => JSON.parse(line));
  const targetId = createHash('sha256').update(receipt.target).digest('hex');
  assert(frames.every(f => f.targetId === targetId && f.attemptId === receipt.attemptId && f.jobId === receipt.jobId && f.runId === receipt.runId));
  assert.equal(frames.filter(f => f.type === 'required_test').length, 1);
  assert.equal(frames.filter(f => f.operation).length, 7);
}
const defect = invoke('defect');
assert.equal(defect.code, 1);
assert.equal(defect.summary.outcome, 'failed');
assert.equal(defect.summary.receipts[0].validated, true);
assert.equal(defect.summary.receipts[0].failureCount, 1);
assert.deepEqual(defect.mutations, ['mutation']);
const defectFrames = fs.readFileSync(defect.summary.receipts[0].evidence.stdoutPath, 'utf8').trim().split('\n').map(JSON.parse);
assert(defectFrames.some(f => f.operation === 'assert-text' && f.status === 'failed'), 'wrong finance result must fail the exact assertion');
// The driver's last observation must survive teardown without claiming the
// gateway was unreachable or turning a timeout into a completed diagnosis.
for (const [mode, reason, phase, failureClass] of [
  ['open-failed', 'operation_failed', 'instrumentation', 'setup'],
  ['open-timeout', 'operation_timeout', 'gateway', 'action-timeout'],
]) {
  const {code, summary, mutations} = invoke(mode, {targets: ['android:finance']});
  assert.equal(code, 1);
  assert.equal(summary.outcome, 'failed');
  const [receipt] = summary.receipts;
  assert.equal(receipt.validated, true);
  assert.equal(receipt.status, 'failed');
  assert.equal(receipt.targetAssertions ?? 0, 0);
  assert.deepEqual(mutations, ['close']);
  assert.equal(receipt.failureSummary.tests.length, 1);
  const [failure] = receipt.failureSummary.tests;
  assert.equal(failure.operation, 'open');
  assert.equal(failure.reason, reason);
  assert.equal(failure.class, failureClass);
  assert.equal(failure.setupPhase, phase);
  assert.deepEqual(receipt.targetSetup, [{testId: failure.testId, classification: 'unknown', reason: 'device-state-unknown', stage: 'open', phase}]);
  assert(!JSON.stringify(receipt).includes('synthetic-open-detail'));
  assert(!fs.readFileSync(receipt.evidence.stdoutPath, 'utf8').includes('synthetic-open-detail'));
}
// A driver that rejects its own options never reached a device: the receipt
// says so, instead of an unexplained fixture failure, for a plain run and for
// a shared device. Neither the label nor the error text crosses the bridge.
for (const extra of [[], ['--device-reuse', 'batch']]) {
  const {code, summary, mutations} = invoke('configuration', {targets: ['android:finance'], extra});
  assert.equal(code, 1, 'configuration: the test fails');
  const [receipt] = summary.receipts;
  assert.equal(receipt.validated, true, 'configuration: classified evidence validates');
  assert.equal(receipt.targetAssertions ?? 0, 0);
  assert.deepEqual(mutations, [], 'configuration: no driver operation ran');
  const [failure] = receipt.failureSummary.tests;
  assert.deepEqual([failure.class, failure.setup, failure.operation, failure.layer], ['setup', 'mismatch', undefined, undefined]);
  assert.deepEqual(receipt.targetSetup, [{testId: failure.testId, classification: 'mismatch', reason: 'driver-configuration', stage: 'open'}]);
  assert.equal(receipt.targetLayers, undefined, 'configuration: nothing was probed');
  for (const text of [JSON.stringify(receipt), fs.readFileSync(receipt.evidence.stdoutPath, 'utf8')]) {
    assert(!text.includes('synthetic-private-label') && !text.includes('invalid_button_labels'), 'configuration: closed tokens only');
  }
}
// A driver's setup classification keeps the test failed, names the reason in
// the receipt and classes the failure as setup, never as an application defect.
const locked = invoke('locked', {extra: ['--failure-details']});
assert.equal(locked.code, 1);
assert.equal(locked.summary.receipts[0].validated, true, 'locked: classified evidence still validates');
assert.equal(locked.summary.receipts[0].status, 'failed');
assert.deepEqual(locked.summary.receipts[0].targetSetup.map(({testId, ...rest}) => rest), [{classification: 'blocked', reason: 'device-locked', stage: 'open'}]);
assert.equal(locked.summary.receipts[0].failures[0].class, 'setup', 'locked: failure class');
assert(locked.summary.receipts[0].failures[0].message.includes('9lives target stopped: setup_blocked'));
assert(locked.summary.receipts[0].validation.includes('1 test(s) carry a driver setup classification'));
assert(!locked.mutations.includes('mutation'), 'locked: nothing ran against the app');
const posture = invoke('posture', {extra: ['--failure-details']});
assert.equal(posture.code, 1);
assert.deepEqual(posture.summary.receipts[0].targetSetup.map(({testId, ...rest}) => rest), [{classification: 'mismatch', reason: 'posture', stage: 'open'}]);
assert.equal(posture.summary.receipts[0].failures[0].class, 'setup', 'posture: a spec needing another posture is a setup mismatch');
const staleBuild = invoke('stale-build', {extra: ['--failure-details']});
assert.equal(staleBuild.code, 1);
assert.deepEqual(staleBuild.summary.receipts[0].targetSetup.map(({testId, ...rest}) => rest), [{classification: 'mismatch', reason: 'build-version', stage: 'open'}]);
assert(!staleBuild.mutations.includes('mutation'), 'stale-build: nothing ran against the wrong build');
const lockRecheck = invoke('lock-recheck', {extra: ['--failure-details']});
assert.equal(lockRecheck.code, 1);
assert.deepEqual(lockRecheck.summary.receipts[0].targetSetup.map(({testId, ...rest}) => rest), [{classification: 'blocked', reason: 'device-locked', stage: 'recheck'}]);
assert.equal(lockRecheck.summary.receipts[0].failures[0].class, 'setup');
const recheckFrames = fs.readFileSync(lockRecheck.summary.receipts[0].evidence.stdoutPath, 'utf8').trim().split('\n').map(JSON.parse);
assert(recheckFrames.some(f => f.operation === 'assert-text' && f.status === 'failed'), 'lock-recheck: the assertion step stays failed');
assert.equal(recheckFrames.filter(f => f.type === 'target_setup').length, 1);
// A recovered baseline before the test and a lock found after the failed
// assertion are both kept, and the test stays failed.
const recoveredThenLock = invoke('recovered-then-lock', {extra: ['--failure-details']});
assert.equal(recoveredThenLock.code, 1);
assert.equal(recoveredThenLock.summary.receipts[0].validated, true, 'recovered-then-lock: two records at distinct stages validate');
assert.deepEqual(recoveredThenLock.summary.receipts[0].targetSetup.map(({testId, ...rest}) => rest), [
  {classification: 'dirty', reason: 'extra-window', stage: 'open', recovery: {method: 'back', presses: 2, restored: true}},
  {classification: 'blocked', reason: 'device-locked', stage: 'recheck'},
]);
const recovered = invoke('dirty-recovered');
assert.equal(recovered.code, 0, 'dirty-recovered: the test ran from the restored baseline');
assert.deepEqual(recovered.summary.receipts[0].targetSetup.map(({testId, ...rest}) => rest), [{classification: 'dirty', reason: 'extra-window', stage: 'open', recovery: {method: 'back', presses: 2, restored: true}}]);
assert.equal(recovered.summary.receipts[0].targetAssertions, 3);
const reasons = {ambiguous: 'ambiguous_test_id', missing: 'missing_test_id', version: 'unsupported_driver_contract', capabilities: 'unsupported_driver_contract'};
const rejected = {};
for (const mode of ['ambiguous', 'missing', 'version', 'capabilities', 'cancel', 'deadline', 'timeout', 'late', 'caught', 'forged']) {
  const grep = {caught: 'caught failures', forged: 'named like a target assertion'}[mode];
  const result = invoke(mode, {grep, extra: reasons[mode] ? ['--failure-details'] : []});
  rejected[mode] = result;
  assert.notEqual(result.code, 0, mode);
  assert.notEqual(result.summary.outcome, 'passed', mode);
  assert(!result.mutations.includes('mutation'), `${mode}: no side effect`);
  if (['cancel', 'deadline', 'timeout', 'late'].includes(mode)) assert(result.mutations.includes('started'), `${mode}: mutation was actually pending`);
  // The worker's own operation bound settles a validated failure before Go's deadline.
  if (mode === 'timeout' || mode === 'late') assert.equal(result.summary.receipts[0].status, 'failed', `${mode}: operation timeout is a worker-side failure`);
  if (mode === 'caught' || mode === 'forged') assert.equal(result.summary.receipts[0].validated, false, `${mode}: cannot green`);
  if (reasons[mode]) {
    const message = result.summary.receipts[0].failures?.[0]?.message ?? '';
    assert(message.includes(`9lives target stopped: ${reasons[mode]}`), `${mode}: specific reason, got ${message}`);
  }
}
// Operations beyond tap/fill: geometry, touch, scrolling, back and hidden
// assertions on both targets; keyboard and process lifecycle on the native
// target; a web call to a native-only operation fails with a stable reason.
const operations = path.join(project, 'targets/operations.spec.ts');
const portable = invoke('operations', {targets: ['web:finance', 'android-fake:finance'], grep: 'portable', file: operations});
assert.equal(portable.code, 0, 'operations: portable operations pass on both targets');
for (const receipt of portable.summary.receipts) {
  assert.equal(receipt.targetAssertions, 4, `${receipt.target}: portable assertions`);
  const frames = fs.readFileSync(receipt.evidence.stdoutPath, 'utf8').trim().split('\n').map(JSON.parse);
  assert.deepEqual(frames.filter(f => f.operation).map(f => f.operation), ['open', 'viewport', 'bounds', 'tap-at', 'assert-text', 'scroll', 'assert-text', 'assert-hidden', 'screen-digest', 'screen-digest', 'back', 'assert-text'], receipt.target);
  assert(!fs.readFileSync(receipt.evidence.stdoutPath, 'utf8').includes('PNG'), `${receipt.target}: no image in evidence`);
}
const lifecycle = invoke('lifecycle', {targets: ['android-fake:finance'], grep: 'native only', file: operations});
assert.equal(lifecycle.code, 0, 'lifecycle: keyboard and restart pass on the native target');
assert.equal(lifecycle.summary.receipts[0].targetAssertions, 4);
const unemulated = invoke('unemulated', {targets: ['web:unemulated'], grep: 'portable', file: operations});
assert.equal(unemulated.code, 0, 'viewport: null still reports a real viewport');
const edge = invoke('edge', {targets: ['web:finance', 'android-fake:finance'], grep: 'outside the viewport', file: operations, extra: ['--failure-details']});
assert.notEqual(edge.code, 0);
for (const receipt of edge.summary.receipts) assert(receipt.failures[0].message.includes('9lives target stopped: invalid_point'), `${receipt.target}: edge touch refused before dispatch`);
assert(!edge.mutations.includes('mutation'));
// Neither an undefined visibility answer nor a match without a handle is absence.
for (const mode of ['malformed-visibility', 'malformed-handle']) {
  const malformed = invoke(mode, {targets: ['android-fake:finance'], grep: 'malformed visibility', file: operations, extra: ['--failure-details']});
  assert.notEqual(malformed.code, 0, `${mode}: cannot pass toBeHidden`);
  assert(malformed.summary.receipts[0].failures[0].message.includes('9lives target stopped: invalid_property'), `${mode}: stable reason`);
}
const validation = invoke('validation', {targets: ['web:finance'], grep: 'validation state', file: operations});
assert.equal(validation.code, 0, 'validation: the web reads constraint validation and aria-invalid');
assert.equal(validation.summary.receipts[0].targetAssertions, 3);
const noInvalid = invoke('validation-native', {targets: ['android-fake:finance'], grep: 'validation state', file: operations, extra: ['--failure-details']});
assert.notEqual(noInvalid.code, 0);
assert(noInvalid.summary.receipts[0].failures[0].message.includes('9lives target stopped: unsupported_state'), 'validation: a handle without the invalid read is unsupported, never another state');
const errorText = invoke('validation-error', {targets: ['web:finance'], grep: 'validation error', file: operations});
assert.equal(errorText.code, 0, 'validation-error: the web reads the aria-errormessage text');
assert.equal(errorText.summary.receipts[0].targetAssertions, 1, 'validation-error: one assertion');
const wrongError = invoke('wrong-error', {targets: ['web:finance'], grep: 'validation error', file: operations, extra: ['--failure-details']});
assert.notEqual(wrongError.code, 0, 'wrong-error: another text cannot pass');
assert(wrongError.summary.receipts[0].failures[0].message.includes('9lives target stopped: assertion_failed'), 'wrong-error: a plain assertion failure');
assert(!JSON.stringify(wrongError.summary).includes('Flagged for review'), 'wrong-error: the shown error text is never recorded');
const noError = invoke('validation-error-native', {targets: ['android-fake:finance'], grep: 'validation error', file: operations, extra: ['--failure-details']});
assert.notEqual(noError.code, 0);
assert(noError.summary.receipts[0].failures[0].message.includes('9lives target stopped: unsupported_state'), 'validation-error: a handle without the error read is unsupported');
// Queries: a control that is absent or not yet shown answers false without
// ending the session, and the test's later steps still run. They are
// executed actions, never assertions; ambiguity still fails.
const queries = invoke('queries', {targets: ['web:finance', 'android-fake:finance'], grep: 'queries', file: operations});
assert.equal(queries.code, 0, 'queries: a false visibility answer keeps the session');
for (const receipt of queries.summary.receipts) {
  const frames = fs.readFileSync(receipt.evidence.stdoutPath, 'utf8').trim().split('\n').map(JSON.parse).filter(f => f.operation);
  const native = receipt.target.startsWith('android-fake:');
  assert.deepEqual(frames.map(f => `${f.operation}:${f.category}:${f.status}`), ['open:action:passed', 'query-visible:action:passed', 'query-visible:action:passed', 'bounds:action:passed', 'tap-at:action:passed', 'query-visible:action:passed',
    ...(native ? ['foreground:action:passed'] : []), 'query-text:action:passed', 'assert-text:assertion:passed'], receipt.target);
  assert.equal(receipt.targetAssertions, 1, `${receipt.target}: queries are not assertions`);
  // Like other passing steps the text read carries no test ID, and the value
  // it returned to the spec is nowhere in the evidence.
  assert.equal(frames.find(f => f.operation === 'query-text').control, undefined, `${receipt.target}: a passing read names no control`);
  for (const file of [receipt.evidence.stdoutPath, receipt.receiptPath]) {
    assert(!fs.readFileSync(file, 'utf8').includes('tapped'), `${receipt.target}: the value read stays out of ${path.basename(file)}`);
  }
}
// The web driver reads what a user sees, and refuses what a user cannot read.
const readText = path.join(project, 'targets/read-text.spec.ts');
const readsSeen = invoke('read-seen', {targets: ['web:finance'], grep: 'text reads what a user sees', file: readText});
assert.equal(readsSeen.code, 0, 'read-seen: a field value, a chosen option and visible text are read');
for (const [mode, grep, reason] of [['read-hidden', 'text of a hidden control', 'missing_test_id'],
  ['read-password', 'text of a password field', 'unsupported_state'], ['read-long', 'text over the bound', 'invalid_property']]) {
  const refused = invoke(mode, {targets: ['web:finance'], grep, file: readText, extra: ['--failure-details']});
  assert.notEqual(refused.code, 0, mode);
  const failed = refused.summary.receipts[0].failureSummary.tests[0];
  assert.deepEqual([failed.operation, failed.reason], ['query-text', reason], mode);
  // Nothing the page holds reaches the receipt or the failure details.
  const written = fs.readFileSync(path.join(work, `${mode}.json`), 'utf8');
  for (const value of ['hunter2', 'not shown', 'xxxxxxxxxx']) assert(!written.includes(value), `${mode}: page text in the result`);
}
const missingText = invoke('missing-text', {targets: ['web:finance', 'android-fake:finance'], grep: 'a text read needs its control', file: operations, extra: ['--failure-details']});
assert.notEqual(missingText.code, 0, 'missing-text: reading an absent control fails');
for (const receipt of missingText.summary.receipts) {
  assert.equal(receipt.failureSummary.tests[0].operation, 'query-text', `${receipt.target}: the failed step is the text read`);
  assert.equal(receipt.failureSummary.tests[0].reason, 'missing_test_id', `${receipt.target}: an absent control is missing, not empty text`);
}
// Which layer failed: after the failed tap the driver's probe is asked once,
// for that operation and control, and its closed tokens reach the receipt
// with the one classification they give. A web target has no such record;
// a probe that never answers, throws, or answers with what it saw instead of
// a token leaves the failure as it was, without one. The cases fail on an
// identifier that matches twice, which stops at once: a missing control
// stops at its bound, where a late answer releases the driver unprobed.
const duplicated = 'a duplicated control stops';
const layered = invoke('layer', {targets: ['web:finance', 'android-fake:finance'], grep: duplicated, file: operations, extra: ['--failure-details']});
assert.notEqual(layered.code, 0);
assert.equal(layered.summary.receipts[0].targetLayers, undefined, 'layer: no record on a web target');
assert.equal(layered.summary.receipts[0].failureSummary.tests[0].layer, undefined);
{
  const receipt = layered.summary.receipts[1], [record] = receipt.targetLayers, [failed] = receipt.failureSummary.tests;
  assert.equal(receipt.targetLayers.length, 1, 'layer: one record per test');
  const {testId, probeMs, ...tokens} = record;
  assert.deepEqual(tokens, {operation: 'tap', reason: 'ambiguous_test_id', layer: 'test', server: 'alive', agent: 'alive', command: 'none',
    lookupBefore: 'ok', control: 'ambiguous', twin: 'unread', snapshot: 'ok', appTree: 'unread', appProcess: 'running'});
  assert.equal(testId, failed.testId);
  assert(Number.isInteger(probeMs) && probeMs >= 0 && probeMs < 8000, `layer: probe time ${probeMs}`);
  assert.deepEqual([failed.operation, failed.reason, failed.layer], ['tap', 'ambiguous_test_id', 'test'], 'layer: named beside the failure');
  assert.deepEqual(layered.mutations.filter(line => line.startsWith('probe')), ['probe tap ambiguous_test_id twice'], 'layer: asked once, with the control');
  assert.equal(receipt.status, 'failed'); assert.equal(receipt.attempt, 1);
  assert(receipt.validation.includes('1 failed test(s) carry a driver-probed failure layer'), receipt.validation);
}
for (const mode of ['layer-stalled', 'layer-throws', 'layer-content']) {
  const result = invoke(mode, {targets: ['android-fake:finance'], grep: duplicated, file: operations, extra: ['--failure-details']});
  const receipt = result.summary.receipts[0];
  assert.equal(receipt.status, 'failed', `${mode}: a worker-side failure, not the engine deadline`);
  assert.equal(receipt.validated, true, `${mode}: the evidence is still valid`);
  assert.equal(receipt.failureSummary.tests[0].reason, 'ambiguous_test_id', mode);
  assert.equal(receipt.targetLayers, undefined, `${mode}: no record`);
  assert.equal(receipt.failureSummary.tests[0].layer, undefined, mode);
  assert.equal(result.mutations.filter(line => line.startsWith('probe')).length, 1, `${mode}: asked once`);
  assert(!fs.readFileSync(path.join(work, `${mode}.json`), 'utf8').includes('synthetic-probe-secret'), `${mode}: nothing the probe saw reaches the result`);
}
// A passing test and a failure the spec caused by its own arguments are not probed.
assert.equal(invoke('layer-healthy', {targets: ['android-fake:finance']}).summary.receipts[0].targetLayers, undefined);
const ambiguousQuery = invoke('ambiguous-query', {targets: ['android-fake:finance'], grep: 'queries', file: operations, extra: ['--failure-details']});
assert.notEqual(ambiguousQuery.code, 0);
assert(ambiguousQuery.summary.receipts[0].failures[0].message.includes('9lives target stopped: ambiguous_test_id'), 'ambiguous-query: a query never picks a match');
const foreign = invoke('foreign', {targets: ['android-fake:finance'], grep: 'foreground window is read', file: operations});
assert.equal(foreign.code, 0, 'foreign: a system window in front is read, and the serial is unsupported on the fake');
const fingerprint = invoke('fingerprint', {targets: ['android-fake:finance'], grep: 'fingerprint signs in', file: operations});
assert.equal(fingerprint.code, 0, 'fingerprint: the enrolled finger signs in on the native target');
assert.equal(fingerprint.summary.receipts[0].targetAssertions, 1, 'fingerprint: the touch is an action, the sign-in an assertion');
const biometric = invoke('biometric', {targets: ['android-fake:finance'], grep: 'biometric signs in', file: operations});
assert.equal(biometric.code, 0, 'biometric: the enrolled face or finger signs in on the native target');
assert.equal(biometric.summary.receipts[0].targetAssertions, 1, 'biometric: the presentations are actions, the sign-in an assertion');
const webBiometric = invoke('biometric-web', {targets: ['web:finance'], grep: 'biometric signs in', file: operations, extra: ['--failure-details']});
assert.notEqual(webBiometric.code, 0, 'biometric-web: the web has no biometric prompt');
assert(webBiometric.summary.receipts[0].failures[0].message.includes('9lives target stopped: unsupported_operation'), 'biometric-web: no prompt, a stable reason');
const alertAnswered = invoke('answer-alert', {targets: ['android-fake:finance'], grep: 'system alert is answered', file: operations});
assert.equal(alertAnswered.code, 0, 'answer-alert: the named button answers the native alert');
assert.equal(alertAnswered.summary.receipts[0].targetAssertions, 1, 'answer-alert: the answer is an action, its effect an assertion');
const webAlert = invoke('answer-alert-web', {targets: ['web:finance'], grep: 'system alert is answered', file: operations, extra: ['--failure-details']});
assert.notEqual(webAlert.code, 0, 'answer-alert-web: the web has no system alerts');
assert(webAlert.summary.receipts[0].failures[0].message.includes('9lives target stopped: unsupported_operation'), 'answer-alert-web: a stable reason');
const webFingerprint = invoke('fingerprint-web', {targets: ['web:finance'], grep: 'fingerprint signs in', file: operations, extra: ['--failure-details']});
assert.notEqual(webFingerprint.code, 0);
assert(webFingerprint.summary.receipts[0].failures[0].message.includes('9lives target stopped: unsupported_operation'), 'fingerprint-web: no sensor, a stable reason');
const submitted = invoke('submit', {targets: ['web:finance'], grep: 'keyboard action', file: operations});
assert.equal(submitted.code, 0, 'submit: the web presses Enter in the filled field');
const noSubmit = invoke('submit-native', {targets: ['android-fake:finance'], grep: 'keyboard action', file: operations, extra: ['--failure-details']});
assert.notEqual(noSubmit.code, 0);
assert(noSubmit.summary.receipts[0].failures[0].message.includes('9lives target stopped: unsupported_operation'), 'submit-native: a handle without submit refuses');
assert(!noSubmit.mutations.includes('mutation'), 'submit-native: nothing filled before the refusal');
const unsupported = invoke('unsupported', {targets: ['web:finance'], grep: 'native only', file: operations, extra: ['--failure-details']});
assert.notEqual(unsupported.code, 0);
assert(unsupported.summary.receipts[0].failures[0].message.includes('9lives target stopped: unsupported_operation'), 'unsupported: stable capability error');
// With opt-in diagnostics, a hidden assertion the window manager contradicts
// is classified as observer staleness and the failure carries a metadata record.
const observer = invoke('observer', {targets: ['android-fake:finance'], grep: 'outside touch', file: operations, extra: ['--failure-details']});
assert.equal(observer.code, 1);
assert.equal(observer.summary.receipts[0].status, 'failed');
assert.deepEqual(observer.summary.receipts[0].targetSetup.map(({testId, ...rest}) => rest), [{classification: 'observer', reason: 'window-gone-element-displayed', stage: 'recheck'}]);
assert.equal(observer.summary.receipts[0].failures[0].class, 'setup');
const diagnostic = observer.summary.receipts[0].targetDiagnostics[0];
assert.equal(diagnostic.operation, 'assert-hidden');
assert.equal(diagnostic.reason, 'assertion_failed', 'observer: the operation\'s own failure, before reclassification');
assert.deepEqual([diagnostic.windowsBefore, diagnostic.windowsAfter, diagnostic.viewportWidth], [2, 1, 400]);
assert(diagnostic.elapsedMs >= 250 && diagnostic.elapsedMs < 5000, `observer: poll duration recorded, got ${diagnostic.elapsedMs}`);
assert.equal(observer.summary.receipts[0].targetDiagnostics.length, 1, 'observer: one record per test');
const clean = invoke('healthy-modal', {targets: ['web:finance', 'android-fake:finance'], grep: 'outside touch', file: operations});
assert.equal(clean.code, 0, 'healthy modal dismissal passes on both targets');
for (const receipt of clean.summary.receipts) {
  assert.equal(receipt.targetDiagnostics, undefined, `${receipt.target}: no diagnostics without a failure`);
  assert.equal(receipt.targetAssertions, 2, `${receipt.target}: the modal was seen open before the dismissal was asserted`);
}
// An app that ignores the outside touch fails the same hidden assertion as an
// ordinary assertion failure: no observer classification, no diagnostics.
const ignored = invoke('ignored-touch', {targets: ['android-fake:finance'], grep: 'outside touch', file: operations, extra: ['--failure-details']});
assert.equal(ignored.code, 1);
assert(ignored.summary.receipts[0].failures[0].message.includes('9lives target stopped: assertion_failed'), 'ignored-touch: plain assertion failure');
assert.equal(ignored.summary.receipts[0].targetSetup, undefined);
assert.equal(ignored.summary.receipts[0].targetDiagnostics, undefined);
// A diagnostics hook that never answers is abandoned at its bound: the
// failure is still reported by the worker, without a record.
const stalled = invoke('stalled-diagnose', {targets: ['android-fake:finance'], grep: 'outside touch', file: operations, extra: ['--failure-details']});
assert.equal(stalled.code, 1);
assert.equal(stalled.summary.receipts[0].status, 'failed', 'stalled-diagnose: a worker-side failure, not the engine deadline');
assert(stalled.summary.receipts[0].failures[0].message.includes('9lives target stopped: assertion_failed'), 'stalled-diagnose: plain assertion failure');
assert.equal(stalled.summary.receipts[0].targetDiagnostics, undefined);
// Opt-in failure capture (a driver option; the fake opts in by mode), run
// under a real `android:` target name so the engine's native private output
// and retention path run end to end. The engine tells the worker whether the
// attempt keeps a capture: only with --failure-details --keep-attachments on
// an android target. Then a failed test attaches one PNG and one view tree,
// and only those two files leave the private output, copied into the receipt
// directory (the view tree redacted), although the config also keeps a trace
// there. The receipt never holds the image or the XML; the stream only counts.
const captureNames = ['9l.failure-screenshot', '9l.failure-view-tree'];
const keep = ['--failure-details', '--keep-attachments'];
// On android-fake the project's own Playwright files (error context) are
// referenced as before; the native private output's never are.
const noCaptureContent = (receipt, label, native = true) => {
  for (const file of [receipt.receiptPath, receipt.evidence.stdoutPath]) {
    const text = fs.readFileSync(file, 'utf8');
    for (const leaked of ['synthetic fake screen', 'synthetic view tree', 'synthetic-capture-secret', '<hierarchy', ...(native ? ['trace.zip', 'error-context'] : [])]) assert(!text.includes(leaked), `${label}: ${path.basename(file)} carries ${leaked}`);
  }
};
const captureKept = invoke('capture', {targets: ['android:finance'], extra: keep});
assert.equal(captureKept.code, 1, 'capture: the test still fails');
assert.deepEqual(captureKept.mutations, ['mutation', 'capture'], 'capture: asked once, after the test');
{
  const receipt = captureKept.summary.receipts[0];
  assert.equal(receipt.status, 'failed');
  assert.equal(receipt.validated, true, 'capture: the evidence validates');
  assert(receipt.failures[0].message.includes('9lives target stopped: assertion_failed'), 'capture: the failure is unchanged');
  const files = receipt.failures[0].attachments;
  assert.deepEqual(files.map(a => [a.name, a.contentType, a.retained]), [['9l.failure-screenshot', 'image/png', true], ['9l.failure-view-tree', 'text/xml', true]], 'capture: only the two capture files are kept');
  assert.deepEqual([receipt.failureAttachments, receipt.retainedAttachments], [2, 2]);
  for (const file of files) assert(file.path.startsWith(path.join(work, 'capture')) && /^[a-f0-9]{64}$/.test(file.sha256), 'capture: copied into the receipt directory with a digest');
  assert.deepEqual(fs.readdirSync(path.dirname(files[0].path)).length, 2, 'capture: nothing else in the receipt directory');
  assert(fs.readFileSync(files[0].path).subarray(0, 8).equals(Buffer.from('\x89PNG\r\n\x1a\n', 'latin1')), 'capture: the PNG is retained as is');
  const tree = fs.readFileSync(files[1].path, 'utf8');
  assert(tree.includes('synthetic view tree') && !tree.includes('synthetic-capture-secret'), 'capture: the retained view tree is redacted');
  noCaptureContent(receipt, 'capture');
  const frames = fs.readFileSync(receipt.evidence.stdoutPath, 'utf8').trim().split('\n').map(JSON.parse);
  const artifacts = frames.find(f => f.type === 'test_end').artifacts;
  // The capture's image and tree plus the trace the config kept, counted only.
  assert.equal(artifacts.filter(a => a.kind === 'image').length, 1, 'capture: one image counted');
  assert(artifacts.length >= 3, `capture: the trace was produced beside the capture, got ${artifacts.length} attachments`);
  assert(artifacts.every(a => a.retained === false && Object.keys(a).length === 3), 'capture: counted, never carried');
}
// Not kept, so not taken: failure details alone, no flags, or the same
// flags on a target that is not android. Nothing is read or referenced.
for (const [mode, targets, extra] of [['capture-details', ['android:finance'], ['--failure-details']], ['capture-bare', ['android:finance'], []],
  ['capture-retain-only', ['android:finance'], ['--keep-attachments']], ['capture-fake', ['android-fake:finance'], keep]]) {
  const skipped = invoke(mode, {targets, extra});
  assert.equal(skipped.code, 1, `${mode}: the test still fails`);
  assert(!skipped.mutations.includes('capture'), `${mode}: nothing captured when it would not be kept`);
  const receipt = skipped.summary.receipts[0];
  assert.equal(receipt.validated, true, mode);
  assert.deepEqual((receipt.failures?.[0]?.attachments ?? []).filter(a => captureNames.includes(a.name)), [], `${mode}: nothing referenced`);
  if (targets[0] === 'android:finance') assert.equal(receipt.failures?.[0]?.attachments, undefined, `${mode}: nothing from the private output is referenced`);
  noCaptureContent(receipt, mode, targets[0] === 'android:finance');
}
const capturePass = invoke('capture-pass', {targets: ['android:finance'], extra: keep});
assert.equal(capturePass.code, 0, 'capture-pass: a passing test passes');
assert(!capturePass.mutations.includes('capture'), 'capture-pass: a passing test captures nothing');
for (const mode of ['capture-stalled', 'capture-oversized']) {
  const skipped = invoke(mode, {targets: ['android:finance'], extra: keep});
  assert.equal(skipped.code, 1, `${mode}: the test still fails`);
  assert.equal(skipped.summary.receipts[0].status, 'failed', `${mode}: a worker-side failure, not the engine deadline`);
  assert(skipped.summary.receipts[0].failures[0].message.includes('9lives target stopped: assertion_failed'), `${mode}: the failure is unchanged`);
  assert.deepEqual(skipped.summary.receipts[0].failures[0].attachments, undefined, `${mode}: nothing attached, and no trace kept`);
  assert(skipped.mutations.includes('capture'), `${mode}: the capture was asked for`);
}
// Every attempt that did not pass keeps a bounded, metadata-only failure
// summary in its receipt, with or without --failure-details, so different
// causes can be told apart without a rerun. It carries no message text.
const failureSummary = (run, label) => {
  const receipt = run.summary.receipts[0];
  const summary = receipt.failureSummary;
  assert(summary, `${label}: failure summary retained`);
  assert.deepEqual(JSON.parse(fs.readFileSync(receipt.receiptPath, 'utf8')).failureSummary, summary, `${label}: summary persisted in receipt.json`);
  // The one identifier a summary may name is the failed control's test ID;
  // everything else stays free of text.
  for (const test of summary.tests ?? []) if (test.control !== undefined) assert.match(test.control, /^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$/, `${label}: control is an identifier`);
  const text = JSON.stringify({...summary, tests: summary.tests?.map(({control, ...test}) => test)});
  for (const leaked of ['9lives target stopped', 'Sent $', 'Error', 'http', 'spec.ts', 'deterministic', 'receipt']) assert(!text.includes(leaked), `${label}: summary carries no ${leaked}`);
  for (const test of summary.tests ?? []) assert.match(test.testId, /^[a-f0-9]{64}$/, `${label}: bound to the engine test digest`);
  return summary;
};
const described = (run, label) => {
  const summary = failureSummary(run, label);
  assert.equal(summary.stop, 'test_failed', label);
  assert.equal(summary.failedTests, 1, label);
  assert.equal(summary.testsTruncated, undefined, label);
  return summary.tests.map(({testId, failedSteps, attempts, ...rest}) => rest);
};
// Without --failure-details the receipt has no failures and no error text at all.
for (const [run, label] of [[defect, 'defect'], [rejected.timeout, 'timeout']]) {
  assert.equal(run.summary.receipts[0].failures, undefined, `${label}: no details without the opt-in`);
  const persisted = fs.readFileSync(run.summary.receipts[0].receiptPath, 'utf8');
  for (const leaked of ['9lives target stopped', 'Sent $', 'toHaveText']) assert(!persisted.includes(leaked), `${label}: receipt.json carries no ${leaked}`);
}
const distinct = {
  defect: [described(defect, 'defect'), [{class: 'assertion', status: 'failed', step: 'assertion', operation: 'assert-text', control: 'receipt', reason: 'assertion_failed'}]],
  // The call's own 100 ms bound is operation_timeout; deadline names only the attempt's.
  timeout: [described(rejected.timeout, 'timeout'), [{class: 'action-timeout', status: 'failed', step: 'action', operation: 'tap', control: 'send', reason: 'operation_timeout'}]],
  locked: [described(locked, 'locked'), [{class: 'setup', status: 'failed', step: 'action', operation: 'open', reason: 'setup_blocked', setup: 'blocked'}]],
  lockRecheck: [described(lockRecheck, 'lock-recheck'), [{class: 'setup', status: 'failed', step: 'assertion', operation: 'assert-text', control: 'receipt', reason: 'assertion_failed', setup: 'blocked'}]],
  ambiguous: [described(rejected.ambiguous, 'ambiguous'), [{class: 'other', status: 'failed', step: 'action', operation: 'fill', control: 'amount', reason: 'ambiguous_test_id'}]],
  observer: [described(observer, 'observer'), [{class: 'setup', status: 'failed', step: 'assertion', operation: 'assert-hidden', control: 'status', reason: 'assertion_failed', setup: 'observer'}]],
};
for (const [label, [actual, expected]] of Object.entries(distinct)) assert.deepEqual(actual, expected, `${label}: failure summary`);
assert.equal(new Set(Object.values(distinct).map(([actual]) => JSON.stringify(actual))).size, Object.keys(distinct).length, 'each cause has its own summary');
assert.equal(locked.summary.receipts[0].failureSummary.tests[0].testId, locked.summary.receipts[0].targetSetup[0].testId, 'locked: summary and setup record name the same test');
// The Go-owned deadline either stops the attempt (no validated tests) or the
// worker's own deadline settles a failure first; both say so.
const deadlineSummary = failureSummary(rejected.deadline, 'deadline');
if (rejected.deadline.summary.receipts[0].status === 'timed_out') {
  assert.deepEqual(deadlineSummary, {stop: 'deadline', failedTests: 0}, 'deadline: attempt stopped by the engine');
} else {
  assert.equal(deadlineSummary.tests[0].reason, 'deadline', 'deadline: worker-side deadline');
}
assert.deepEqual(failureSummary(rejected.caught, 'caught'), {stop: 'invalid_evidence', failedTests: 0}, 'caught: evidence that cannot validate describes no tests');
for (const receipt of [...baseline.summary.receipts, ...recovered.summary.receipts]) assert.equal(receipt.failureSummary, undefined, 'a passed receipt has no failure summary');
// A platform skip is complete only when pinned, like any other SDK skip.
const skip = 'one deterministic scenario|skipped on the native target';
const unpinned = invoke('skip-unpinned', {grep: skip});
assert.equal(unpinned.summary.receipts[0].validated, false, 'unpinned target skip cannot green');
const pinned = invoke('skip-pinned', {grep: skip, extra: ['--pin-skip', 'shared.spec.ts › skipped on the native target']});
assert.equal(pinned.code, 0);
assert.equal(pinned.summary.receipts[0].executedTests, 1);
assert.equal(pinned.summary.receipts[0].skippedTests, 1);
// Web actions follow a node replaced by re-rendering instead of a stale handle.
const rerender = invoke('rerender', {targets: ['web:finance'], grep: 're-rendered control', file: path.join(project, 'targets/rerender.spec.ts')});
assert.equal(rerender.code, 0, 'rerender');
assert.equal(rerender.summary.receipts[0].targetAssertions, 1);
// Specs remain listable by plain Playwright and editors without 9l.
const listing = sync(process.execPath, [path.join(root, 'node_modules', '@playwright', 'test', 'cli.js'), 'test', '--list', '--config', 'testdata/sdk/targets.config.ts'],
  {env: Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.startsWith('NINELIVES_')))});
assert.equal(listing.status, 0, listing.stderr);
// Existing ordinary specs still run without SDK opt-in.
assert.equal(sync(process.execPath, [path.join(root, 'node_modules', '@playwright', 'test', 'cli.js'),
  'test', 'testdata/sdk/tests/nested/config.spec.ts', '--config', 'testdata/sdk/playwright.config.ts', '--reporter=line']).status, 0);
// The creation snapshot covers the spec's local driver helper: editing it
// afterwards refuses execution before the worker starts and names the helper.
assert.deepEqual(JSON.parse(creation.stdout).dependencies.map(d => [d.kind, d.path]), [['import', 'targets/fake-finance.ts']]);
const helper = path.join(project, 'targets/fake-finance.ts');
const helperSource = fs.readFileSync(helper, 'utf8');
fs.appendFileSync(helper, '\n// edited after the creation snapshot\n');
const driftEffects = path.join(work, 'helper-drift.effects');
const drift = sync(engine, ['run', spec, '--sdk', '--target', 'android-fake:finance', '--config', config, '--grep', 'one deterministic scenario',
  '--attempts', '3', '--timeout', '20s', '--format', 'json', '--receipt-dir', path.join(work, 'helper-drift'), '--agent-provenance', provenance,
  '--pass-env', 'NINELIVES_TARGET_CASE', '--pass-env', 'NINELIVES_TARGET_EFFECTS'],
{env: {...process.env, NINELIVES_TARGET_CASE: 'healthy', NINELIVES_TARGET_EFFECTS: driftEffects}});
fs.writeFileSync(helper, helperSource);
const driftSummary = JSON.parse(drift.stdout);
fs.writeFileSync(path.join(work, 'helper-drift.json'), drift.stdout, {mode: 0o600});
assert.equal(drift.status, 3, 'helper drift: incomplete, never green');
assert.equal(driftSummary.outcome, 'incomplete');
const driftReceipt = driftSummary.receipts[0];
assert.equal(driftReceipt.status, 'error');
assert.equal(driftReceipt.attempt, 1, 'helper drift: not retried');
assert.equal(driftReceipt.agentProvenance.status, 'mismatch');
assert.equal(driftReceipt.agentProvenance.source, 'matched', 'helper drift: the spec itself is unchanged');
assert.equal(driftReceipt.agentProvenance.dependencies, 'mismatch');
assert.deepEqual(driftReceipt.agentProvenance.dependencyChanges, [{path: 'targets/fake-finance.ts', kind: 'import', change: 'modified'}]);
assert(!fs.existsSync(driftEffects), 'helper drift: the worker never started');
cases.push({mode: 'helper-drift', file: path.basename(spec), outcome: driftSummary.outcome, statuses: [driftReceipt.status], attempts: [driftReceipt.attempt]});
fs.writeFileSync(path.join(work, 'results.json'), JSON.stringify({version: 1, cases, ordinaryPlaywright: 'passed'}, null, 2));
console.log('Target contract: web + fake native passed; exact-result defect, ambiguous/missing locators, incompatible drivers, caught failures, forged steps, unpinned skips and pending cancellation/timeout/deadline rejected; locked-device and lock-during-assertion classified as setup, recovered dirty baseline passed with its record; an opted-in failure capture taken only when kept (--failure-details --keep-attachments on an android target), only its two files retained from the native output (view tree redacted, trace not), skipped when stalled or oversized; a failed native operation carried its probed layer once, as closed tokens, and none when the probe stalled, threw or answered with content; distinct metadata-only failure summaries retained without --failure-details; pinned skip, re-rendered web control and plain listing passed; a helper edited after the creation snapshot refused before execution with the helper named; one attempt each.');
console.log(`Bounded receipts: ${path.relative(root, work)}`);
