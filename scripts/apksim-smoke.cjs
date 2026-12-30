'use strict';
// Exercise the real Go → SDK → agent path on Google's host-process Android
// simulator. Cases own separate simulators, so they run at the same time.
const assert = require('node:assert/strict');
const {execFile, spawnSync} = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');
const {setTimeout: delay} = require('node:timers/promises');
const {checkOpen} = require('./apksim-open.cjs');

const operations = {
  healthy: ['open', 'assert-state', 'fill', 'fill', 'tap', 'assert-state', 'assert-text'],
  defect: ['open', 'assert-state', 'fill', 'fill', 'tap', 'assert-state', 'assert-text'],
  missing: ['open', 'assert-state', 'fill', 'fill', 'tap'],
};
operations.reset = [...operations.healthy, 'reset', ...operations.healthy.slice(1)];
const all = [...Object.keys(operations), 'hang'];
const cases = process.argv.length > 2 ? process.argv.slice(2) : all;
assert(cases.every(name => all.includes(name)), `cases: ${all.join(', ')}`);
assert(process.env.ANDROID_HOME && process.env.JAVA_HOME, 'set ANDROID_HOME and JAVA_HOME');

const root = path.resolve(__dirname, '..');
fs.mkdirSync(path.join(root, '.context'), {recursive: true});
const work = fs.mkdtempSync(path.join(root, '.context/apksim-smoke-'));
const engine = path.join(work, '9l');
const opened = path.join(work, 'hang-open-passed.json');
process.env.NINELIVES_DRIVER_DIR = path.join(work, 'drivers');

function prepare(file, args) {
  const result = spawnSync(file, args, {cwd: root, encoding: 'utf8', timeout: 300000, maxBuffer: 4 << 20});
  assert.equal(result.status, 0, `${path.basename(file)} ${args[0]} failed`);
  return result.stdout;
}
// Match command lines in pgrep so the smoke only collects process IDs.
function simulators() {
  const result = spawnSync('pgrep', ['-f', 'apksim_engine|/apksim/bin/apksim|android-cli .*apksim'], {encoding: 'utf8', timeout: 5000});
  if (result.status === 1) return [];
  assert.equal(result.status, 0, 'could not check simulator processes');
  return result.stdout.trim().split('\n');
}

const run = scenario => new Promise(done => execFile(engine, ['run', 'testdata/sdk/android/apksim.spec.ts', '--sdk',
  '--config', 'testdata/sdk/android.config.ts', '--target', 'android:finance', '--attempts', '3',
  '--timeout', scenario === 'hang' ? '20s' : '90s', '--deadline', '2m', '--receipt-dir', path.join(work, scenario), '--format', 'json',
  '--pass-env', 'NINELIVES_DRIVER_DIR,NINELIVES_APKSIM_CASE,NINELIVES_SMOKE_MARKER,ANDROID_HOME,JAVA_HOME'],
{cwd: root, env: {...process.env, NINELIVES_APKSIM_CASE: scenario, NINELIVES_SMOKE_MARKER: opened}, maxBuffer: 4 << 20, timeout: 150000}, (error, stdout) => {
  fs.writeFileSync(path.join(work, scenario + '.json'), stdout, {mode: 0o600});
  done({scenario, status: error ? error.code : 0, stdout});
}));

function check({scenario, status, stdout}, agent) {
  const data = JSON.parse(stdout);
  assert.equal(data.receipts.length, 1, `${scenario}: no retries`);
  const [receipt] = data.receipts;
  if (scenario === 'hang') {
    assert.notEqual(status, 0);
    assert.equal(data.outcome, 'incomplete');
    assert.equal(receipt.status, 'timed_out');
    assert.equal(receipt.validated, false);
    assert.equal(receipt.termination?.kind, 'timeout', 'hang: the engine must stop the attempt');
    checkOpen(opened, receipt);
    console.log('hang passed smoke checks: the engine timed out after open');
    return;
  }
  const passes = scenario === 'healthy' || scenario === 'reset';
  assert.equal(data.outcome, passes ? 'passed' : 'failed', `${scenario}: ${JSON.stringify(receipt.failureSummary?.tests?.[0] ?? {})} ${JSON.stringify(receipt.targetSetup ?? [])}`);
  assert.equal(status, passes ? 0 : 1);
  assert.equal(receipt.validated, true);
  assert.equal(receipt.verifiedAssertions, 0);
  const [runtime] = receipt.androidRuntimes;
  assert.equal(receipt.androidRuntimes.length, 1);
  assert.equal(runtime.device, 'apksim');
  assert.match(runtime.simulator, /^[0-9.]+$/);
  for (const key of ['emulator', 'deviceHash']) assert.equal(runtime[key], undefined, `${scenario}: ${key} claimed`);
  assert.equal(runtime.agentSHA256, agent.sha256);
  const raw = fs.readFileSync(receipt.evidence.stdoutPath, 'utf8');
  assert(!['Sent $', 'Ada'].some(value => raw.includes(value)), 'app content in evidence');
  const steps = raw.trim().split('\n').map(line => JSON.parse(line)).filter(f => f.type === 'step_end' && f.operation);
  assert.deepEqual(steps.map(f => f.operation), operations[scenario]);
  assert(steps.slice(0, -1).every(f => f.status === 'passed'));
  assert.equal(steps.at(-1).status, passes ? 'passed' : 'failed');
  if (!passes) assert.equal(receipt.failureSummary.tests[0].reason, scenario === 'defect' ? 'assertion_failed' : 'missing_test_id');
  console.log(`${scenario} passed smoke checks on apksim ${runtime.simulator}, API ${runtime.api} (${receipt.durationMs} ms)`);
}

async function main() {
  prepare('go', ['build', '-o', engine, './cmd/9l']);
  const [agent] = JSON.parse(prepare(engine, ['driver', 'install', 'android', '--format', 'json'])).drivers;
  assert.equal(agent.status, 'installed');
  for (const mode of ['healthy', ...cases.filter(name => name === 'defect' || name === 'missing')]) prepare(process.execPath, ['scripts/build-android-fixture.cjs', mode]);
  const before = new Set(simulators());
  const results = await Promise.all(cases.map(run));
  for (const result of results) check(result, agent);
  // Nothing started here may outlive its attempt, including the stopped one.
  const left = () => simulators().filter(pid => !before.has(pid));
  for (const end = Date.now() + 5000; left().length && Date.now() < end;) await delay(100);
  assert.deepEqual(left(), [], 'a simulator process outlived its attempt');
  console.log(`No simulator process left after ${cases.length} cases`);
}
main().catch(error => { console.error(error); process.exitCode = 1; });
