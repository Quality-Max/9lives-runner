'use strict';
// Exercise the real Go → SDK → instrumentation path with no Appium tools.
const assert = require('node:assert/strict');
const {spawnSync} = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');
const {setTimeout: delay} = require('node:timers/promises');
const {requireBranch, provenanceFailure} = require('./smoke-branch.cjs');
const {smokeCases, installDriver, checkedReceipt, checkedProbe} = require('./native-agent-smoke.cjs');

const failures = {
  defect: ['assertion_failed', 'app', 'present'],
  'state-defect': ['assertion_failed', 'app', 'present'],
  ambiguous: ['ambiguous_test_id', 'test', 'ambiguous'],
  missing: ['missing_test_id', 'unknown', 'absent'],
  'agent-lost': ['operation_failed', 'automation', 'unread'],
  'app-gone': ['operation_failed', 'app', 'failed'],
  'focus-lost': ['operation_failed', 'unknown', 'present'],
  recreated: ['operation_failed', 'unknown', 'present'],
};
// The agent's own code for a fill it refused. No other failure has one.
const agentCodes = {'focus-lost': 'focusLost', recreated: 'fieldReplaced'};
const cases = smokeCases(process.argv.slice(2), ['healthy', 'defect', 'state-defect'], failures, ['late-frame', 'late-label']);
assert(process.env.ANDROID_HOME && process.env.JAVA_HOME, 'set ANDROID_HOME and JAVA_HOME');
assert.match(process.env.NINELIVES_ANDROID_AVD || '', /^[a-zA-Z0-9_.-]{1,100}$/, 'set NINELIVES_ANDROID_AVD to an installed AVD');
const root = path.resolve(__dirname, '..');
requireBranch(root, 'smoke:android-agent');
fs.mkdirSync(path.join(root, '.context'), {recursive: true});
const work = fs.mkdtempSync(path.join(root, '.context/android-agent-smoke-'));
const engine = path.join(work, '9l');
process.env.NINELIVES_DRIVER_DIR = path.join(work, 'drivers');
const adb = path.resolve(process.env.ANDROID_HOME, 'platform-tools/adb');
const spec = path.join(root, 'testdata/sdk/android/agent.spec.ts');
const provenance = path.join(work, 'creation.json');

function command(file, args, options = {}) {
  const result = spawnSync(file, args, {cwd: root, encoding: 'utf8', timeout: 400000, maxBuffer: 4 << 20, ...options});
  assert(!result.error, `${path.basename(file)} did not finish`);
  return result;
}
function prepare(file, args) {
  const result = command(file, args);
  assert.equal(result.status, 0, `${path.basename(file)} preparation failed`);
  return result.stdout;
}
function inventory() {
  return prepare(adb, ['devices']).trim().split('\n').slice(1).sort().join('\n');
}
function build(mode) {
  prepare(process.execPath, ['scripts/build-android-fixture.cjs', mode]);
  const dir = path.join('android-fixture', mode);
  return JSON.parse(fs.readFileSync(path.join(root, '.context', dir, 'build.json'), 'utf8'));
}

function checkAgentPolicies() {
  const jar = path.join(process.env.ANDROID_HOME, 'platforms/android-35/android.jar');
  const bin = path.join(process.env.JAVA_HOME, 'bin');
  prepare(path.join(bin, 'javac'), ['-cp', jar, '-d', work, 'native/android/Agent.java', 'testdata/android/TextPersistenceTest.java', 'testdata/android/ReadinessTest.java']);
  prepare(path.join(bin, 'java'), ['-cp', work + path.delimiter + jar, 'dev.ninelives.agent.ReadinessTest']);
  prepare(path.join(bin, 'java'), ['-cp', work + path.delimiter + jar, 'dev.ninelives.agent.TextPersistenceTest']);
}

async function main() {
  checkAgentPolicies();
  prepare('go', ['build', '-o', engine, './cmd/9l']);
  const creation = command(engine, ['provenance', spec, '--agent', 'codex']);
  assert.equal(creation.status, 0, provenanceFailure(creation));
  fs.writeFileSync(provenance, creation.stdout, {mode: 0o600});
  const agent = installDriver(command, engine, 'android');
  const fixtures = new Map();
  for (const scenario of cases) {
    const mode = scenario === 'late-frame' || scenario === 'late-label' ? 'healthy' : scenario;
    console.log(`Running Android ${scenario}`);
    const fault = mode === 'agent-lost' || mode === 'app-gone';
    const name = fault ? 'healthy' : scenario;
    if (!fixtures.has(name)) fixtures.set(name, build(name));
    const fixture = fixtures.get(name);
    const before = inventory();
    const run = command(engine, ['run', spec, '--sdk', '--config', 'testdata/sdk/android.config.ts', '--target', 'android:finance',
      '--agent-provenance', provenance, '--timeout', '5m', '--deadline', '6m', '--attempts', '3',
      '--receipt-dir', path.join(work, scenario), '--format', 'json',
      '--pass-env', 'NINELIVES_DRIVER_DIR,NINELIVES_ANDROID_CASE,NINELIVES_ANDROID_REQUIRE_HOST_GATEWAY,NINELIVES_ANDROID_SNAPSHOT,NINELIVES_ANDROID_BOOT_SHA256,NINELIVES_ANDROID_AVD,ANDROID_HOME,ANDROID_AVD_HOME,JAVA_HOME'],
      {env: {...process.env, NINELIVES_ANDROID_CASE: scenario}});
    fs.writeFileSync(path.join(work, scenario + '.json'), run.stdout, {mode: 0o600});
    // adb can keep the exited emulator in its offline list while the
    // host is busy. Require the exact original inventory before continuing.
    const cleanupDeadline = Date.now() + 15000;
    while (inventory() !== before) {
      assert(Date.now() < cleanupDeadline, 'device set or state changed');
      await delay(250);
    }
    const receipt = checkedReceipt(run, 'android', mode);
    const [runtime] = receipt.androidRuntimes;
    assert.equal(runtime.agentSHA256, agent.sha256);
    assert.equal(runtime.apkSHA256, fixture.apkSHA256);
    assert.equal(runtime.appPackage, fixture.appPackage);
    assert.ok(runtime.emulator);
    assert.equal(runtime.deviceHash, undefined);
    assert.equal(runtime.appium, '');
    assert.equal(runtime.uiautomator2, '');
    const raw = fs.readFileSync(receipt.evidence.stdoutPath, 'utf8');
    const pinnedBoot = process.env.NINELIVES_ANDROID_BOOT_SHA256;
    if (pinnedBoot) assert(!raw.includes(pinnedBoot) && !run.stdout.includes(pinnedBoot), 'guest boot digest in evidence');
    assert(!['Sent $', 'Ada', 'hierarchy'].some(value => raw.includes(value)), 'app content in evidence');
    const steps = raw.trim().split('\n').map(JSON.parse).filter(f => f.type === 'step_end' && f.operation);
    const expected = ['open', ...(fault ? ['reset'] : []), 'fill', 'fill'];
    if (mode === 'healthy') expected.push('assert-text');
    expected.push('assert-state');
    if (mode === 'healthy') expected.push('screen-digest');
    if (scenario === 'late-label') expected.push('tap');
    else if (mode === 'healthy' || mode === 'defect') expected.push('assert-state');
    expected.push('tap');
    if (['healthy', 'defect', 'state-defect'].includes(mode)) {
      expected.push('assert-visible');
      if (mode === 'defect') expected.push('assert-state');
      expected.push('assert-text');
    }
    if (mode === 'healthy' || mode === 'state-defect') expected.push('assert-state');
    if (mode === 'healthy') expected.push('screen-digest');
    // A refused first fill is the last step: nothing is typed or tapped after it.
    if (agentCodes[mode]) expected.length = 2;
    assert.deepEqual(steps.map(f => f.operation), expected);
    assert(steps.slice(0, -1).every(f => f.status === 'passed'));
    assert.equal(receipt.targetAssertions ?? 0, agentCodes[mode] ? 0 : {'late-label': 5, healthy: 6, defect: 4, 'state-defect': 3}[scenario === 'late-label' ? scenario : mode] ?? 1);
    if (mode === 'healthy') {
      assert.equal(steps.at(-1).status, 'passed');
    } else {
      assert.equal(steps.at(-1).status, 'failed');
      const layer = checkedProbe(receipt, mode, steps.at(-1).operation, failures[mode]);
      assert.equal(layer.agent, mode === 'agent-lost' ? 'unreachable' : 'alive');
      assert.equal(layer.snapshot, mode === 'app-gone' ? 'failed' : fault ? 'unread' : 'ok');
      assert.equal(layer.server, 'unread');
      assert.equal(layer.agentCode, agentCodes[mode]);
      assert.equal(receipt.failureSummary.tests[0].agentCode, agentCodes[mode]);
      if (mode === 'app-gone') assert.equal(layer.appProcess, 'gone');
    }
    console.log(`${scenario} passed smoke checks on Android API ${runtime.api} (${steps.at(-1).operation} ${steps.at(-1).status})`);
  }
}
main().catch(error => { console.error(error); process.exitCode = 1; });
