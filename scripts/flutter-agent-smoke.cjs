// Opt-in real-device qualification of the device agents on a Flutter app: a
// debug build of testdata/flutter/main.dart on an owned iOS Simulator or
// Android emulator, driven with no Appium tools. Needs a Flutter SDK besides
// what smoke:ios-agent or smoke:android-agent need.
// Usage: flutter-agent-smoke.cjs <ios|android>
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {spawnSync} = require('node:child_process');
const {installDriver} = require('./native-agent-smoke.cjs');
const root = path.resolve(__dirname, '..');
const platform = process.argv[2];
assert(['ios', 'android'].includes(platform), 'usage: flutter-agent-smoke.cjs <ios|android>');
if (platform === 'android') {
  assert(process.env.ANDROID_HOME && process.env.JAVA_HOME, 'set ANDROID_HOME and JAVA_HOME');
  assert.match(process.env.NINELIVES_ANDROID_AVD || '', /^[a-zA-Z0-9_.-]{1,100}$/, 'set NINELIVES_ANDROID_AVD to an installed AVD');
}
const os = process.env.NINELIVES_IOS_OS || '18.6';
const work = path.join(root, '.context/flutter-qualification', `agent-${platform}-${Date.now()}`);
fs.mkdirSync(work, {recursive: true});
process.env.NINELIVES_DRIVER_DIR = path.join(work, 'drivers');
function command(file, args, options = {}) {
  const result = spawnSync(file, args, {cwd: root, encoding: 'utf8', timeout: 1800000, maxBuffer: 4 << 20, ...options});
  assert.ifError(result.error); return result;
}
const engine = path.join(work, '9l');
assert.equal(command('go', ['build', '-o', engine, './cmd/9l']).status, 0, 'build engine');
assert.equal(command(process.execPath, ['scripts/build-flutter-fixture.cjs', platform], {stdio: ['ignore', 'inherit', 'inherit']}).status, 0, 'build the Flutter fixture');
try {
  const agent = installDriver(command, engine, platform);
  const run = command(engine, ['run', path.join(root, 'testdata/sdk/flutter/native.spec.ts'), '--sdk', '--config', path.join(root, 'testdata/sdk/flutter.config.ts'),
    '--target', `${platform}:flutter`, '--timeout', '8m', '--deadline', '9m', '--attempts', '3', '--receipt-dir', path.join(work, 'login'), '--format', 'json',
    '--pass-env', 'NINELIVES_DRIVER_DIR,NINELIVES_IOS_OS,NINELIVES_IOS_DEVICE_TYPE,NINELIVES_ANDROID_AVD,DEVELOPER_DIR,ANDROID_HOME,ANDROID_AVD_HOME,JAVA_HOME'],
    {env: {...process.env, NINELIVES_IOS_OS: os}});
  // Only the sanitized engine receipt persists.
  fs.writeFileSync(path.join(work, 'login.json'), run.stdout, {mode: 0o600});
  const data = JSON.parse(run.stdout), receipt = data.receipts[0];
  assert.equal(data.receipts.length, 1); assert.equal(receipt.attempt, 1, 'native mutations cannot retry');
  assert.equal(receipt.validated, true, 'complete terminal evidence');
  const raw = receipt.evidence.stdoutPath ? fs.readFileSync(receipt.evidence.stdoutPath, 'utf8') : '';
  for (const value of ['Library', 'Tab 2 of 5', 'for review', 'Show details', 'Link opened', 'Tab opened', 'Close ✓', '👩‍💻', 'Duplicate', 'Closed', 'transient-input', 'ada@example.com', 'correct-horse', 'correct-house', 'Welcome', 'Signed out', 'Rejected']) {
    assert(!raw.includes(value) && !run.stdout.includes(value), 'app content in the evidence');
  }
  const steps = raw.trim().split('\n').filter(Boolean).map(JSON.parse).filter(f => f.type === 'step_end' && f.operation);
  const failed = receipt.failureSummary?.tests?.[0];
  assert.equal(run.status, 0, `the login did not pass: ${steps.map(f => `${f.operation}/${f.status}`).join(' ')} ` +
    `(${failed?.operation} / ${failed?.reason} / ${failed?.layer}; setup ${receipt.targetSetup?.[0]?.phase} / ${receipt.targetSetup?.[0]?.reason})`);
  assert.equal(data.outcome, 'passed');
  assert.deepEqual(receipt.targetLayers || [], [], 'no layer record on a passed test');
  assert.deepEqual(steps.map(f => `${f.operation}/${f.status}`),
    ['open', 'assert-text', 'fill', 'fill', 'tap', 'assert-text', 'fill', ...(platform === 'ios' ? [] : ['tap']), 'assert-text',
      'assert-visible', 'assert-visible', 'assert-visible', 'tap', 'assert-visible', 'assert-hidden', 'tap', 'assert-visible',
      'assert-state', 'tap', 'assert-text', 'assert-hidden'].map(operation => `${operation}/passed`));
  const [runtime] = receipt[platform + 'Runtimes'];
  assert.equal(runtime.deviceProtocol, '9l.device/1');
  // The receipt names the installed agent: the APK, or the copied XCTest bundle.
  assert.equal(runtime.agentSHA256, platform === 'android' ? agent.sha256
    : require('../packages/playwright/dist/ios').iosAppDigest(path.join(agent.path, 'Debug-iphonesimulator/NineLives-Runner.app/PlugIns/NineLives.xctest')));
  console.log(`Flutter login passed through the ${platform} device agent` + (platform === 'ios' ? ` on iOS ${os}` : ` on API ${runtime.api}`));
} finally { fs.rmSync(engine, {force: true}); }
