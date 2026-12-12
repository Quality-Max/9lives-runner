// Opt-in real-device qualification of the layer probe on a Flutter app: a
// debug build on an owned iOS Simulator or Android emulator, never a
// synthetic transport. Needs a Flutter SDK besides what smoke:ios or
// smoke:android need. Usage: flutter-layer-smoke.cjs <ios|android> [case...]
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {spawnSync} = require('node:child_process');
const root = path.resolve(__dirname, '..');
const platform = process.argv[2];
assert(['ios', 'android'].includes(platform), 'usage: flutter-layer-smoke.cjs <ios|android> [case...]');
// The app's process: its main thread is read on a Simulator, and on Android
// only whether the process is there and not suspended.
const answered = {server: 'alive', agent: 'alive', command: 'none', lookupBefore: 'ok', snapshot: 'ok', appProcess: platform === 'ios' ? 'running' : 'unread'};
// An app that stopped running: the operation runs out of its time on a
// lookup WebDriverAgent never answers, and no probe goes through the agent.
const stalled = {operation: 'assert-visible', reason: 'operation_timeout', layer: 'app', server: 'alive', agent: 'unreachable', command: 'failed', lookupBefore: 'failed',
  control: 'unread', twin: 'unread', snapshot: 'unread', appTree: 'unread'};
const missing = {reason: 'missing_test_id', ...answered, control: 'absent'};
// What each case must leave in the receipt. `login` passes and leaves nothing.
const expected = {
  login: undefined,
  // Neither tree has the control: the app, or what the test expected of it.
  absent: {operation: 'tap', layer: 'app', ...missing, twin: 'none', appTree: 'absent'},
  // Fault injection (see the spec): the OS tree stops answering for the
  // password field's identifier while the app still declares it.
  'os-tree-lost': {operation: 'fill', layer: 'app-accessibility', ...missing, twin: 'same-type', appTree: 'present'},
  ...(platform === 'ios' ? {
    // An identifier equal to its label is refused by the iOS lookup: the
    // test's address. The app's tree is not read for it.
    label: {operation: 'tap', layer: 'test', ...missing, twin: 'label', appTree: 'unread'},
    // The fixture's own button puts its main thread to sleep for good.
    'app-blocked': {...stalled, appProcess: 'blocked'},
    // The app's process is suspended from outside (see the spec).
    'app-stopped': {...stalled, appProcess: 'stopped'},
  } : {}),
};
const selected = process.argv.slice(3).length ? process.argv.slice(3) : Object.keys(expected);
assert(selected.every(mode => mode in expected), `unknown case; known: ${Object.keys(expected).join(', ')}`);
const os = process.env.NINELIVES_IOS_OS || '18.6';
const work = path.join(root, '.context/flutter-qualification', `smoke-${platform}-${Date.now()}`);
fs.mkdirSync(work, {recursive: true});
function command(file, args, options = {}) {
  const result = spawnSync(file, args, {cwd: root, encoding: 'utf8', timeout: 1800000, maxBuffer: 4 << 20, ...options});
  assert.ifError(result.error); return result;
}
const engine = path.join(work, '9l');
assert.equal(command('go', ['build', '-o', engine, './cmd/9l']).status, 0, 'build engine');
assert.equal(command(process.execPath, ['scripts/build-flutter-fixture.cjs', platform], {stdio: ['ignore', 'inherit', 'inherit']}).status, 0, 'build the Flutter fixture');
if (platform === 'ios') assert.equal(command(process.execPath, ['scripts/build-ios-wda.cjs'], {stdio: ['ignore', 'inherit', 'inherit']}).status, 0, 'build WebDriverAgent');
const results = [];
try {
  for (const mode of selected) {
    const probe = path.join(work, `${mode}-probe.json`);
    const run = command(engine, ['run', path.join(root, 'testdata/sdk/flutter/layer.spec.ts'), '--sdk', '--config', path.join(root, 'testdata/sdk/flutter.config.ts'),
      '--target', `${platform}:flutter`, '--timeout', '8m', '--deadline', '9m', '--attempts', '3', '--receipt-dir', path.join(work, mode), '--format', 'json',
      '--pass-env', 'NINELIVES_FLUTTER_CASE,NINELIVES_FLUTTER_PROBE,NINELIVES_IOS_OS,NINELIVES_ANDROID_AVD,DEVELOPER_DIR,ANDROID_HOME,ANDROID_SDK_ROOT,HOMEBREW_PREFIX,JAVA_HOME'],
      {env: {...process.env, NINELIVES_FLUTTER_CASE: mode, NINELIVES_FLUTTER_PROBE: probe, NINELIVES_IOS_OS: os}});
    // Only sanitized engine receipts and bounded facts persist.
    fs.writeFileSync(path.join(work, `${mode}.json`), run.stdout, {mode: 0o600});
    const data = JSON.parse(run.stdout), receipt = data.receipts[0];
    assert.equal(data.receipts.length, 1, mode); assert.equal(receipt.attempt, 1, `${mode}: native mutations cannot retry`);
    assert.equal(receipt.validated, true, `${mode}: complete terminal evidence`);
    assert.equal(receipt.targetSetup, undefined, `${mode}: open completed`);
    const facts = JSON.parse(fs.readFileSync(probe, 'utf8'));
    const raw = receipt.evidence.stdoutPath ? fs.readFileSync(receipt.evidence.stdoutPath, 'utf8') : '';
    for (const value of ['ada@example.com', 'correct-horse', 'SemanticsNode', 'Dart VM service', 'Welcome', 'ws://']) {
      assert(!raw.includes(value) && !run.stdout.includes(value), `${mode}: app content or a service address in the evidence`);
    }
    const probed = (receipt.targetLayers || []).map(({testId, probeMs, ...tokens}) => tokens);
    if (!expected[mode]) {
      assert.equal(run.status, 0, `${mode}: the login passes`); assert.equal(data.outcome, 'passed');
      assert.deepEqual(probed, [], `${mode}: no record on a passed test`);
    } else {
      assert.notEqual(run.status, 0, mode); assert.equal(facts.stopReason, expected[mode].reason, `${mode}: stop reason`);
      assert.deepEqual(probed, [expected[mode]], `${mode}: layer record ${JSON.stringify(probed)}`);
      const {probeMs, testId} = receipt.targetLayers[0], failed = receipt.failureSummary.tests[0];
      assert(Number.isInteger(probeMs) && probeMs >= 0 && probeMs <= 8000, `${mode}: probe bound, got ${probeMs}`);
      assert.deepEqual([failed.testId, failed.layer], [testId, expected[mode].layer], `${mode}: the failed test names its layer`);
      if (mode === 'os-tree-lost') assert(facts.replaced >= 1, 'os-tree-lost: the lookup answer was replaced');
      facts.layer = expected[mode].layer; facts.probeMs = probeMs;
    }
    const result = {mode, platform, ...(platform === 'ios' ? {os} : {}), qualified: true, outcome: data.outcome, validated: receipt.validated, ...facts};
    results.push(result); fs.writeFileSync(path.join(work, 'results.json'), JSON.stringify({version: 1, cases: results}, null, 2));
    console.log(JSON.stringify(result));
  }
} finally { fs.rmSync(engine, {force: true}); }
console.log(`Bounded real Flutter evidence: ${path.relative(root, work)}`);
