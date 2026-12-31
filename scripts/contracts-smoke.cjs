// Validate actual CLI/receipt documents independently of the Go schema generator.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {spawnSync} = require('node:child_process');

const root = path.resolve(__dirname, '..');
const work = fs.mkdtempSync(path.join(os.tmpdir(), '9lives-contract-smoke-'));
const engine = path.join(work, process.platform === 'win32' ? '9l.exe' : '9l');
const receipts = path.join(work, 'receipts');
const samples = [];
let active = 'build';

function command(binary, args, options = {}) {
  const result = spawnSync(binary, args, {cwd: root, encoding: 'utf8', timeout: 60000, maxBuffer: 4 << 20, ...options});
  assert.ifError(result.error);
  return result;
}

function emit(schema, args, code = 0, options) {
  active = schema;
  const result = command(engine, [...args, '--format', 'json'], options);
  assert.equal(result.status, code);
  const document = JSON.parse(result.stdout);
  samples.push({schema, document, valid: true});
  return document;
}

try {
  assert.equal(command('go', ['build', '-o', engine, './cmd/9l']).status, 0);
  emit('version', ['version']);
  // Exercise remediation reports without touching the user's cache or SDK.
  const driverOptions = {env: {NINELIVES_DRIVER_DIR: path.join(work, 'drivers'),
    ANDROID_HOME: path.join(work, 'missing-sdk'), JAVA_HOME: path.join(work, 'missing-jdk')}};
  emit('driver', ['driver', 'list'], 0, driverOptions);
  emit('driver', ['driver', 'doctor', 'android'], 1, driverOptions);
  emit('driver', ['driver', 'install', 'android'], 1, driverOptions);
  emit('plan', ['plan', 'testdata/sdk/tests/checkout.spec.ts', '--sdk']);
  // Exercise forwarded, unset, and runner-overridden names on a real run.
  active = 'progress-event';
  const progress = command(engine, ['run', 'testdata/sdk/tests/checkout.spec.ts', '--sdk', '--receipt-dir', receipts, '--events', 'ndjson', '--pass-env', 'PATH,NINELIVES_CONTRACT_SMOKE_UNSET,CI']);
  assert.equal(progress.status, 0);
  const events = progress.stdout.trimEnd().split('\n').map(line => JSON.parse(line));
  const runId = events[0].runId;
  assert.equal(events[0].type, 'run_started');
  assert.equal(events.at(-1).type, 'run_finished');
  assert.equal(progress.stdout, fs.readFileSync(path.join(receipts, runId, 'events.jsonl'), 'utf8'));
  for (const [index, document] of events.entries()) {
    assert.equal(document.runId, runId);
    assert.equal(document.sequence, index + 1);
    samples.push({schema: 'progress-event', document, valid: true});
  }
  const passed = emit('run-result', ['result', runId, '--receipt-dir', receipts]);
  assert.deepEqual(passed.passEnv, {forwarded: ['PATH'], unset: ['NINELIVES_CONTRACT_SMOKE_UNSET'], overridden: ['CI']});
  const status = emit('run-status', ['status', passed.runId, '--receipt-dir', receipts]);
  assert.deepEqual(status.result.passEnv, passed.passEnv);
  const failed = emit('run-result', ['run', 'testdata/sdk/tests/goal-mixed-failure.spec.ts', '--sdk', '--receipt-dir', receipts], 1);
  emit('run-result', ['run', 'testdata/sdk/tests/goal-start-failure.spec.ts', '--sdk', '--receipt-dir', receipts], 3);
  // A scripted goal records real decisions. A script sends no provider
  // request, so its decisions carry no request count or model.
  const goal = emit('run-result', ['run', 'testdata/sdk/tests/goal.spec.ts', '--sdk', '--goal-script', 'testdata/sdk/goal-script.json', '--receipt-dir', receipts]);
  const decision = document => document.receipts[0].goals[0].decisions[0];
  assert.ok(decision(goal) && !('requests' in decision(goal)) && !('model' in decision(goal)));
  assert.equal(goal.goalProviderEgress, undefined);
  emit('assess', ['assess', 'testdata/sdk/tests/checkout.spec.ts']);
  emit('assess-suite', ['assess', 'testdata/sdk/tests/checkout.spec.ts', 'testdata/sdk/tests/defect.spec.ts']);
  // A blocked inspection, then a draft from one Compose file and Dockerfile.
  const app = path.join(work, 'app');
  fs.mkdirSync(app);
  emit('env-inspect', ['env', 'inspect', app], 3);
  fs.writeFileSync(path.join(app, 'compose.yaml'), 'services:\n  app:\n    build: .\n    ports: ["3000"]\n    environment: {MODE: test}\n');
  fs.writeFileSync(path.join(app, 'Dockerfile'), 'FROM scratch\n');
  const inspection = emit('env-inspect', ['env', 'inspect', app]);
  for (const mutate of [doc => { doc.status = 'approved'; }, doc => { delete doc.requirements; }, doc => { doc.signals[0].confidence = 'certain'; }]) {
    const document = structuredClone(inspection);
    mutate(document);
    samples.push({schema: 'env-inspect', document, valid: false});
  }
  // A receipt that did not pass always carries its metadata-only failure summary.
  assert.equal(passed.receipts[0].failureSummary, undefined);
  assert.equal(typeof failed.receipts[0].failureSummary?.stop, 'string');
  for (const receipt of [...passed.receipts, ...failed.receipts, ...goal.receipts]) {
    samples.push({schema: 'receipt', document: JSON.parse(fs.readFileSync(receipt.receiptPath, 'utf8')), valid: true});
  }
  for (const mutate of [
    doc => { doc.version = 99; },
    doc => { doc.outcome = 'unknown'; },
    doc => { delete doc.outcome; },
    doc => { doc.receipts[0].status = 'unknown'; },
    doc => { doc.receipts[0].nonGoalFailureCount = 'one'; },
    doc => { delete doc.receipts[0].failureSummary.stop; },
    doc => { doc.receipts[0].failureSummary.failedTests = 'one'; },
    doc => { doc.passEnv = {forwarded: 'PATH', unset: []}; },
    doc => { doc.passEnv = {forwarded: []}; },
  ]) {
    const document = structuredClone(failed);
    mutate(document);
    samples.push({schema: 'run-result', document, valid: false});
  }
  // A provider's reported request count and model are optional, typed fields.
  for (const [mutate, valid] of [
    [entry => { entry.requests = 2; entry.model = 'fixture-model'; }, true],
    [entry => { entry.requests = 0; }, true],
    [entry => { entry.requests = 'two'; }, false],
    [entry => { entry.model = 7; }, false],
  ]) {
    const document = structuredClone(goal);
    mutate(decision(document));
    samples.push({schema: 'run-result', document, valid});
  }
  const egress = {provider: 'fixture', host: 'fixture.example', model: 'fixture-model', decisionCount: 1,
    decisionsWithUsage: 1, inputTokens: 42, outputTokens: 6, estimatedCostMicros: 9};
  for (const [mutate, valid] of [
    [record => { delete record.host; delete record.model; delete record.estimatedCostMicros; }, true],
    [record => { delete record.decisionCount; }, false],
    [record => { record.estimatedCostMicros = 'nine'; }, false],
  ]) {
    const document = {...goal, goalProviderEgress: {...egress}};
    mutate(document.goalProviderEgress);
    samples.push({schema: 'run-result', document, valid});
  }
  active = 'independent-validator';
  const validation = command(process.env.NINELIVES_CONTRACT_PYTHON || 'python3', ['scripts/validate-cli-contracts.py'], {input: JSON.stringify(samples)});
  assert.equal(validation.status, 0);
  console.log(`CLI contracts: ${samples.filter(item => item.valid).length} documents across ${new Set(samples.map(item => item.schema)).size} schemas validated; ${samples.filter(item => !item.valid).length} invalid mutations rejected`);
} catch (error) {
  // Never echo process output, document bodies or exception payloads.
  console.error(`CLI contract smoke failed at ${active} (${error instanceof assert.AssertionError ? 'assertion' : 'execution'})`);
  process.exitCode = 1;
} finally {
  fs.rmSync(work, {recursive: true, force: true});
}
