'use strict';
// Restart an app on owned Simulators and check its signed-out state apart
// from the foreground. Local only: hosted runners do not qualify this.
const assert = require('node:assert/strict');
const {spawnSync} = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');
const {installDriver} = require('./native-agent-smoke.cjs');

const root = path.resolve(__dirname, '..');
const os = process.env.NINELIVES_IOS_OS || '27.0';
assert.match(os, /^[0-9]{1,3}(\.[0-9]{1,5}){1,2}$/);
// Each case gets a new Simulator: a lost observer ends its session.
const all = ['restart', 'defect', 'exit', 'pending', 'observer'];
const args = process.argv.slice(2);
const cases = args.length ? args : all;
assert(cases.every(mode => all.includes(mode)), 'unknown restart case');
assert.equal(process.platform, 'darwin', 'requires Xcode and an installed iOS Simulator runtime');
fs.mkdirSync(path.join(root, '.context'), {recursive: true});
const work = fs.mkdtempSync(path.join(root, '.context/ios-restart-smoke-'));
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
const {runtimes} = JSON.parse(prepare('/usr/bin/xcrun', ['simctl', 'list', 'runtimes', '-j']));
assert(runtimes.some(r => r.identifier === `com.apple.CoreSimulator.SimRuntime.iOS-${os.replaceAll('.', '-')}` && r.isAvailable), `requires iOS ${os}`);
prepare('go', ['build', '-o', engine, './cmd/9l']);
prepare(process.execPath, ['scripts/build-ios-fixture.cjs']);
installDriver(command, engine, 'ios');

const facts = path.join(root, '.context/ios-restart-smoke-facts.jsonl');
const summary = [];
for (const mode of cases) {
  console.log(`Running iOS restart ${mode}`);
  fs.rmSync(facts, {force: true});
  let run;
  try {
    run = command(engine, ['run', 'testdata/sdk/ios/restart.spec.ts', '--sdk', '--config', 'testdata/sdk/ios.config.ts',
      '--target', 'ios:finance', '--timeout', '21m', '--deadline', '22m', '--attempts', '1',
      '--receipt-dir', path.join(work, mode), '--format', 'json', '--pass-env', 'NINELIVES_DRIVER_DIR,NINELIVES_IOS_CASE,NINELIVES_IOS_OS,DEVELOPER_DIR'],
      {timeout: 1380000, env: {...process.env, NINELIVES_IOS_CASE: mode, NINELIVES_IOS_OS: os}});
  } finally {
    let lines = '';
    try { lines = fs.readFileSync(facts, 'utf8').trim(); } catch { /* the case records none */ }
    for (const line of lines.split('\n').filter(Boolean)) {
      const {name, state, ms} = JSON.parse(line);
      console.log(`  ${name}: ${state} (${ms} ms)`);
      summary.push({os, case: mode, name, state, ms});
    }
  }
  const data = JSON.parse(run.stdout);
  assert.equal(data.receipts.length, 1, 'no retries');
  const [receipt] = data.receipts;
  assert.equal(receipt.validated, true);
  assert.equal(receipt.targetCleanup, undefined, 'worker should remove the device');
  assert.equal(receipt.iosRuntimes?.length, 1, `${mode} did not reach a live session`);
  assert.equal(receipt.iosRuntimes[0].os, os);
  const raw = fs.readFileSync(receipt.evidence.stdoutPath, 'utf8');
  assert(!['Signed in', 'Signed out', 'restart_', 'next-launch'].some(value => raw.includes(value) || run.stdout.includes(value)), 'app content or a local cause in evidence');
  const steps = raw.trim().split('\n').map(JSON.parse).filter(f => f.type === 'step_end' && f.operation);
  if (mode === 'defect') {
    assert.equal(run.status, 1);
    assert.equal(data.outcome, 'failed');
    assert.deepEqual(steps.slice(-3).map(f => `${f.operation}/${f.status}`),
      ['terminate/passed', 'activate/passed', 'assert-visible/failed'], 'the foreground must not satisfy the signed-out check');
    const [failure] = receipt.failureSummary.tests;
    assert.deepEqual([failure.operation, failure.reason], ['assert-visible', 'assertion_failed']);
  } else {
    assert.equal(run.status, 0, `${mode} failed after ${steps.length} steps`);
    assert.equal(data.outcome, 'passed');
    assert(steps.every(f => f.status === 'passed'));
  }
  assert.equal(receipt.targetAssertions, {restart: 13, defect: 2}[mode] ?? 1);
  summary.push({os, case: mode, name: 'result', state: data.outcome, assertions: receipt.targetAssertions});
  console.log(`${mode} passed restart checks on iOS ${os}`);
}
fs.writeFileSync(path.join(work, 'summary.json'), JSON.stringify(summary, null, 1) + '\n', {mode: 0o600});
