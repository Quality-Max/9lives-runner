'use strict';
// Run the same transfer against a known good and a deliberately wrong app.
// No Appium installation, WebDriverAgent products or external service.
const assert = require('node:assert/strict');
const {spawnSync} = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');
const {iosAppDigest} = require('../packages/playwright/dist/ios');
const {requireBranch, provenanceFailure} = require('./smoke-branch.cjs');
const {discardContent, smokeCases, installDriver, checkedReceipt, checkedProbe, startupTrace} = require('./native-agent-smoke.cjs');

const root = path.resolve(__dirname, '..');
const os = process.env.NINELIVES_IOS_OS || '27.0';
assert.match(os, /^[0-9]{1,3}(\.[0-9]{1,5}){1,2}$/);
const failures = {
  defect: ['assertion_failed', 'app', 'present'],
  ambiguous: ['ambiguous_test_id', 'test', 'ambiguous'],
  'label-only': ['assertion_failed', 'test', 'absent'],
  'agent-lost': ['operation_failed', 'automation', 'unread'],
  'app-stopped': ['operation_timeout', 'app', 'unread'],
};
// save-password runs only by name: whether iOS offers to save a password for an
// unverified domain depends on the runtime (docs/ios-driver.md).
const cases = process.argv.slice(2).join() === 'save-password' ? ['save-password']
  : smokeCases(process.argv.slice(2), ['healthy', 'defect'], failures, ['login']);
// A clone could bring saved passwords or apps; only a new Simulator will do.
assert(!cases.includes('save-password') || !process.env.NINELIVES_IOS_TEMPLATE_UDID, 'save-password does not accept a Simulator template');
assert.equal(process.platform, 'darwin', 'requires Xcode and an installed iOS Simulator runtime');
requireBranch(root, 'smoke:ios-agent');
fs.mkdirSync(path.join(root, '.context'), {recursive: true});
const work = fs.mkdtempSync(path.join(root, '.context/ios-agent-smoke-'));
const engine = path.join(work, '9l');
process.env.NINELIVES_DRIVER_DIR = path.join(work, 'drivers');
function command(file, args, options = {}) {
  const result = spawnSync(file, args, {cwd: root, encoding: 'utf8', timeout: 600000, maxBuffer: 4 << 20, ...options});
  assert(!result.error, `${path.basename(file)} did not finish`);
  return result;
}
function prepare(file, args) {
  const result = command(file, args);
  assert.equal(result.status, 0, `${path.basename(file)} preparation failed`);
  return result.stdout;
}
const xcode = /^Xcode ([0-9.]+)\n/.exec(prepare('/usr/bin/xcodebuild', ['-version']))?.[1];
assert.ok(xcode, 'full Xcode required');
// Exercise the real tap and fill dispatch with a virtual clock and a
// moving, always-hittable control. Only the private host copy uses doubles.
const motion = path.join(work, 'FrameStability.swift');
const agentSource = fs.readFileSync(path.join(root, 'native/ios/Agent.swift'), 'utf8');
const doubles = fs.readFileSync(path.join(root, 'testdata/ios/FrameStability.swift'), 'utf8');
fs.writeFileSync(motion, agentSource.replace(/^import XCTest$/m, '') + '\n' + doubles);
const exercise = path.join(work, 'frame-stability');
prepare('/usr/bin/xcrun', ['swiftc', '-parse-as-library', motion, '-o', exercise]);
prepare(exercise, []);

// Start CoreSimulator outside the short doctor probe on a cold CI host.
const runtimeID = `com.apple.CoreSimulator.SimRuntime.iOS-${os.replaceAll('.', '-')}`;
const {runtimes} = JSON.parse(prepare('/usr/bin/xcrun', ['simctl', 'list', 'runtimes', '-j']));
assert(runtimes.some(r => r.identifier === runtimeID && r.isAvailable), `requires iOS ${os} on Xcode ${xcode}`);
prepare('go', ['build', '-o', engine, './cmd/9l']);
prepare(process.execPath, ['scripts/build-ios-fixture.cjs']);
const agent = installDriver(command, engine, 'ios');
const agentSHA256 = iosAppDigest(path.join(agent.path, 'Debug-iphonesimulator/NineLives-Runner.app/PlugIns/NineLives.xctest'));
const spec = path.join(root, 'testdata/sdk/ios/agent.spec.ts');
const creation = command(engine, ['provenance', spec, '--agent', 'codex']);
assert.equal(creation.status, 0, provenanceFailure(creation));
const provenance = path.join(work, 'creation.json');
fs.writeFileSync(provenance, creation.stdout, {mode: 0o600});

function inventory() {
  const devices = JSON.parse(prepare('/usr/bin/xcrun', ['simctl', 'list', 'devices', '-j'])).devices;
  return Object.values(devices).flat().map(d => `${d.udid}:${d.state}`).sort().join(',');
}
for (const mode of cases) {
  console.log(`Running iOS ${mode}`);
  // The spec appends its open phase trace here; see startupTrace (#443).
  const timings = path.join(root, '.context/ios-agent-smoke-timings.jsonl');
  fs.rmSync(timings, {force: true});
  const before = inventory();
  let run;
  try {
    run = command(engine, ['run', spec, '--sdk', '--config', 'testdata/sdk/ios.config.ts', '--target', 'ios:finance',
      '--agent-provenance', provenance, '--timeout', '13m', '--deadline', '14m', '--attempts', '3',
      '--receipt-dir', path.join(work, mode), '--format', 'json', '--pass-env', 'NINELIVES_DRIVER_DIR,NINELIVES_IOS_CASE,NINELIVES_IOS_OS,NINELIVES_IOS_TEMPLATE_UDID,DEVELOPER_DIR'],
      {timeout: 900000, env: {...process.env, NINELIVES_IOS_CASE: mode, NINELIVES_IOS_OS: os}});
  } finally {
    // Print the trace even when the engine outlives the outer timeout; the failure still propagates.
    let trace = '';
    try { trace = fs.readFileSync(timings, 'utf8'); } catch { /* no open began */ }
    for (const line of startupTrace(trace)) console.log(`iOS ${mode} startup ${line}`);
    if (!trace) console.log(`iOS ${mode} startup: no phase trace`);
    if (mode === 'save-password') discardContent([path.join(work, mode)]);
  }
  fs.writeFileSync(path.join(work, mode + '.json'), run.stdout, {mode: 0o600});
  if (mode === 'save-password') discardContent([path.join(work, mode), path.join(work, mode + '.json')]);
  assert(inventory() === before, 'Simulator set or state changed');
  const receipt = checkedReceipt(run, 'ios', mode);
  const [runtime] = receipt.iosRuntimes;
  const fault = mode === 'agent-lost' || mode === 'app-stopped';
  const fixture = JSON.parse(fs.readFileSync(path.join(root, '.context/ios-fixture', fault ? 'healthy' : mode, 'build.json'), 'utf8'));
  assert.equal(runtime.agentSHA256, agentSHA256);
  assert.equal(runtime.appSHA256, fixture.appSHA256);
  assert.equal(runtime.bundleId, fixture.bundleId);
  assert.equal(runtime.xcode, xcode);
  assert.equal(runtime.os, os);
  assert.equal(runtime.runtime, runtimeID);
  assert.equal(runtime.deviceType, 'com.apple.CoreSimulator.SimDeviceType.iPhone-16');
  // Version 2 receipts require both strings even when Appium was unused.
  assert.equal(runtime.appium, '');
  assert.equal(runtime.xcuitest, '');
  const raw = fs.readFileSync(receipt.evidence.stdoutPath, 'utf8');
  const template = process.env.NINELIVES_IOS_TEMPLATE_UDID;
  if (template) assert(!raw.includes(template) && !run.stdout.includes(template), 'source Simulator ID in evidence');
  assert(!['Sent $', 'Pending', 'Documents/started', 'hierarchy'].some(value => raw.includes(value)), 'app content in evidence');
  const steps = raw.trim().split('\n').map(JSON.parse).filter(f => f.type === 'step_end' && f.operation);
  if (mode === 'login') {
    for (const value of ['Allow', 'Turn on notifications', 'Notifications on', 'ada@example.com', 'correct-horse']) {
      assert(!raw.includes(value) && !run.stdout.includes(value), 'login or alert content in evidence');
    }
    assert.deepEqual(steps.map(f => f.operation), ['open', 'fill', 'assert-visible', 'fill', 'assert-hidden',
      'assert-visible', 'assert-keyboard', 'answer-alert', 'tap', 'answer-alert', 'answer-alert', 'tap', 'answer-alert',
      'assert-text', 'tap', 'answer-alert', 'assert-text']);
    assert(steps.every(f => f.status === 'passed'));
    assert.equal(receipt.targetAssertions, 6);
    console.log(`login passed smoke checks on Xcode ${xcode}, iOS ${os}`);
    continue;
  }
  if (mode === 'save-password') {
    assert.deepEqual(steps.map(f => f.operation), ['open', 'fill', 'fill', 'answer-alert', 'answer-alert', 'tap', 'assert-text']);
    assert(steps.every(f => f.status === 'passed'));
    assert.equal(receipt.targetAssertions, 1);
    console.log(`save-password passed smoke checks on Xcode ${xcode}, iOS ${os}`);
    continue;
  }
  const expected = ['open'];
  if (fault) expected.push('reset');
  expected.push('assert-visible');
  if (mode === 'healthy') expected.push('assert-text');
  expected.push('fill');
  if (mode === 'healthy') expected.push('assert-text');
  expected.push('assert-state');
  if (mode === 'healthy') expected.push('screen-digest');
  if (mode === 'healthy' || mode === 'defect') expected.push('assert-state');
  if (fault) expected.push('tap');
  if (mode === 'healthy' || mode === 'defect') expected.push('tap', 'assert-visible', 'assert-text');
  if (mode === 'healthy') expected.push('screen-digest');
  assert.deepEqual(steps.map(f => f.operation), expected);
  assert(steps.slice(0, -1).every(f => f.status === 'passed'));
  assert.equal(receipt.targetAssertions, {healthy: 7, defect: 4}[mode] ?? (fault ? 2 : 1));
  if (mode === 'healthy') {
    assert.equal(steps.at(-1).status, 'passed');
  } else {
    assert.equal(steps.at(-1).status, 'failed');
    const layer = checkedProbe(receipt, mode, steps.at(-1).operation, failures[mode]);
    assert.equal(layer.agent, mode === 'app-stopped' ? 'unread' : mode === 'agent-lost' ? 'unreachable' : 'alive');
    assert.equal(layer.snapshot, fault ? 'unread' : 'ok');
    if (mode === 'app-stopped') assert.equal(layer.appProcess, 'stopped');
    assert.equal(layer.server, 'unread');
    if (mode === 'label-only') assert.equal(layer.twin, 'label');
  }
  console.log(`${mode} passed smoke checks on Xcode ${xcode}, iOS ${os} (${steps.at(-1).operation} ${steps.at(-1).status})`);
}
