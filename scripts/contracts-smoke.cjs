// Validate actual CLI/receipt documents independently of the Go schema generator.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {spawn, spawnSync} = require('node:child_process');
const readline = require('node:readline');

const root = path.resolve(__dirname, '..');
const work = fs.mkdtempSync(path.join(os.tmpdir(), '9lives-contract-smoke-'));
const engine = path.join(work, process.platform === 'win32' ? '9l.exe' : '9l');
const receipts = path.join(work, 'receipts');
const samples = [];
let active = 'build';
let site;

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

// One page load must give a valid scan result and SARIF log, whatever its verdict.
function scan(origin, page, args, code, verdict) {
  active = 'scan-result';
  const files = Object.fromEntries(['json', 'junit', 'sarif'].map(name => [name, path.join(work, `scan.${name}`)]));
  const result = command(engine, ['scan', `${origin}${page}`, '--allow-private-network', ...args,
    ...Object.entries(files).flatMap(([name, file]) => [`--${name}`, file])], {cwd: work});
  assert.equal(result.status, code);
  const document = JSON.parse(fs.readFileSync(files.json, 'utf8'));
  const log = JSON.parse(fs.readFileSync(files.sarif, 'utf8'));
  const junit = fs.readFileSync(files.junit, 'utf8');
  assert.equal(document.verdict, verdict);
  assert.equal(log.runs[0].properties.verdict, verdict);
  assert.equal(junit.includes('<failure '), verdict === 'FAIL');
  assert.equal(result.stdout.includes(`**Result: ${verdict}**`), true);
  assert.deepEqual(log.runs[0].results.map(item => item.partialFingerprints['9livesFinding/v1']), (document.findings ?? []).map(item => item.id));
  assert.deepEqual(log.runs[0].results.map(item => item.partialFingerprints['9livesInstance/v1']), (document.findings ?? []).map(item => item.instance));
  const gap = document.comparison?.baseline?.status === 'incomplete';
  assert.equal(junit.includes('9l scan baseline'), gap);
  assert.equal(log.runs[0].invocations[0].executionSuccessful, document.coverage.complete && !gap && verdict !== 'INCOMPLETE');
  samples.push({schema: 'scan-result', document, valid: true}, {schema: 'sarif', document: log, valid: true});
  return {document, log};
}

// Call tools of one `9l mcp` and record each JSON result under its schema.
async function callTools(calls, env = process.env) {
  const server = spawn(engine, ['mcp', '--provider', 'none'], {cwd: work, env, stdio: ['pipe', 'pipe', 'ignore']});
  const ended = new Promise(resolve => server.once('close', resolve));
  const timer = setTimeout(() => server.kill(), 60000);
  try {
    const replies = readline.createInterface({input: server.stdout})[Symbol.asyncIterator]();
    const request = async (id, method, params) => {
      server.stdin.write(JSON.stringify({jsonrpc: '2.0', id, method, params}) + '\n');
      const {value, done} = await replies.next();
      assert.equal(done, false);
      return JSON.parse(value).result;
    };
    await request(0, 'initialize', {protocolVersion: '2025-06-18', capabilities: {}});
    const documents = [];
    for (const [index, [schema, name, args]] of calls.entries()) {
      active = name;
      const result = await request(index + 1, 'tools/call', {name, arguments: args});
      assert.equal(result.isError, false);
      const document = JSON.parse(result.content[0].text);
      samples.push({schema, document, valid: true});
      documents.push(document);
    }
    return documents;
  } finally {
    // It holds its working directory until it has exited, which blocks cleanup on Windows.
    server.stdin.end();
    await ended;
    clearTimeout(timer);
  }
}

// Every change must make a valid document invalid.
function reject(schema, document, mutations) {
  for (const mutate of mutations) {
    const changed = structuredClone(document);
    mutate(changed);
    assert.notDeepEqual(changed, document);
    samples.push({schema, document: changed, valid: false});
  }
}

// Screens come from a stand-in adb, and from the iOS helper's own reading of a
// recorded page source. No device or simulator is used, so this checks the
// documents and does not qualify a platform. The stand-ins are shell scripts.
async function screens() {
  active = 'inspect-screen-result';
  const sdk = path.join(work, 'sdk');
  fs.mkdirSync(path.join(sdk, 'platform-tools'), {recursive: true});
  const node = attributes => `<node package="com.example.app" class="android.view.View" clickable="true" ${attributes} />`;
  const window = `<hierarchy rotation="0">${node('resource-id="save" text="Save"')}${node('content-desc="Alerts"')}${node('bounds="[1,2][3,4]"')}</hierarchy>`;
  fs.writeFileSync(path.join(sdk, 'platform-tools', 'adb'), `#!/bin/sh\nif [ "$1" = devices ]; then printf 'List of devices attached\\nemulator-5554\\tdevice\\n'; exit 0; fi\ncat <<'XML'\n${window}\nXML\n`, {mode: 0o755});
  const env = {...process.env, ANDROID_HOME: sdk};
  const android = emit('inspect-screen-result', ['inspect', '--android', '--package', 'com.example.app'], 0, {cwd: work, env});
  assert.deepEqual([android.platform, android.nodeCount, android.scope.package], ['android', 3, 'com.example.app']);
  const [tool] = await callTools([['inspect-screen-result', 'inspect_screen', {platform: 'android', package: 'com.example.app'}]], env);
  assert.deepEqual(tool, android);

  const {inspectIosSource} = require('../packages/browser-checks/dist/inspect-ios.js');
  const element = (type, attributes) => `<XCUIElementType${type} enabled="true" visible="true" x="0" y="0" width="9" height="9" ${attributes}/>`;
  const source = `<XCUIElementTypeApplication name="Example" label="Example">${element('Button', 'name="save" label="Save"')}${element('Switch', 'name="Alerts" label="Alerts"')}</XCUIElementTypeApplication>`;
  const bin = path.join(work, 'bin');
  fs.mkdirSync(bin);
  fs.writeFileSync(path.join(bin, 'answer.json'), JSON.stringify({version: 1, result: inspectIosSource(source)}));
  fs.writeFileSync(path.join(bin, 'node'), `#!/bin/sh\n/bin/cat >/dev/null\n/bin/cat '${path.join(bin, 'answer.json')}'\n`, {mode: 0o755});
  const ios = emit('inspect-screen-result', ['inspect', '--ios'], 0, {cwd: work, env: {...process.env, PATH: `${bin}${path.delimiter}${process.env.PATH}`}});
  assert.deepEqual([ios.platform, ios.elementCount, ios.controls.length], ['ios', 3, 2]);

  reject('inspect-screen-result', android, [
    doc => { doc.version = 2; },
    doc => { delete doc.version; },
    doc => { delete doc.tool; },
    doc => { delete doc.testIds; },
    doc => { doc.testIds.save = 'one'; },
    doc => { doc.platform = 'windows'; },
    doc => { doc.platform = 'ios'; },
    doc => { delete doc.nodeCount; },
    doc => { doc.elementCount = 3; },
    doc => { doc.controls[0].stability = 'fragile'; },
    doc => { delete doc.controls[0].className; },
    doc => { doc.controls = null; },
    doc => { doc.unknown = true; },
    doc => { doc.scope.serial = 'emulator-5554'; },
  ]);
  reject('inspect-screen-result', ios, [
    doc => { doc.platform = 'android'; },
    doc => { doc.controls[0].resourceId = 'save'; },
    doc => { doc.scope.package = 'com.example.app'; },
  ]);
}

(async () => {
try {
  assert.equal(command('go', ['build', '-o', engine, './cmd/9l']).status, 0);
  const info = emit('version', ['version']);
  // Every published output contract is listed with the version its schema pins.
  for (const [name, file] of Object.entries({scanResult: 'scan-result', scanObservation: 'scan-observation', inspectResult: 'inspect-result', inspectScreenResult: 'inspect-screen-result'})) {
    const schema = JSON.parse(fs.readFileSync(path.join(root, 'docs/contracts', `${file}.schema.json`), 'utf8'));
    assert.equal(info.contracts[name], schema.properties.version.const);
  }
  assert.ok(info.contracts.browserCheckProtocol >= 1 && info.mcpTools.includes('scan_url'));
  reject('version', info, [doc => { doc.contracts.inspectResult = '1'; }, doc => { doc.mcpTools = 'scan_url'; }]);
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
  const suite = emit('assess-suite', ['assess', 'testdata/sdk/tests/checkout.spec.ts', 'testdata/sdk/tests/defect.spec.ts']);
  assert.equal(suite.summary.unrecognized, 0);
  const legacySuite = structuredClone(suite);
  delete legacySuite.summary.unrecognized;
  samples.push({schema: 'assess-suite', document: legacySuite, valid: true});
  const malformedSuite = structuredClone(suite);
  malformedSuite.summary.unrecognized = 'unknown';
  samples.push({schema: 'assess-suite', document: malformedSuite, valid: false});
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
  // The commands below block this process, so the page is served by another.
  site = spawn(process.execPath, ['-e', `require('node:http').createServer((request, response) => {
    response.setHeader('content-type', 'text/html');
    if (request.url === '/down') response.statusCode = 503;
    response.end('<!doctype html><html lang="en"><title>Contract fixture</title><h1>Orders</h1>' + (request.url === '/broken' ? '<script>console.error("boom")</script>' : '')
      + (request.url === '/form' ? '<form><label>Name <input name="name"></label><button data-testid="save">Save</button></form>' : ''));
  }).listen(0, '127.0.0.1', function () { console.log(this.address().port); })`], {stdio: ['ignore', 'pipe', 'ignore']});
  active = 'scan-fixture';
  const origin = `http://127.0.0.1:${await new Promise((resolve, reject) => {
    site.stdout.once('data', data => resolve(String(data).trim()));
    site.once('exit', () => reject(new Error('fixture server exited')));
  })}`;
  // The pages are builds of one page, which only a declared route says.
  const build = ['--map', `app=${origin}`, '--route', '/orders'];
  // Scans use the project's Playwright and read a baseline from their own directory.
  fs.symlinkSync(path.join(root, 'node_modules'), path.join(work, 'node_modules'), 'junction');
  assert.equal(command(engine, ['scan', `${origin}/`, '--allow-private-network', '--checks', 'console,seo', '--json', 'baseline.json', ...build], {cwd: work}).status, 0);
  scan(origin, '/', ['--fail-on', 'high'], 0, 'PASS');
  scan(origin, '/down', ['--checks', 'seo'], 3, 'INCOMPLETE');
  scan(origin, '/broken', ['--checks', 'console,seo', '--baseline', 'baseline.json', '--fail-on-new'], 3, 'INCOMPLETE');
  const {document, log} = scan(origin, '/broken', ['--checks', 'console,seo', '--baseline', 'baseline.json', '--fail-on-new', ...build], 1, 'FAIL');
  // What the first scan found is accepted, then the regression is suppressed.
  const own = args => command(engine, ['baseline', ...args], {cwd: work});
  assert.equal(own(['create', 'baseline.json']).status, 0);
  assert.notEqual(own(['promote', 'scan.json', '--accept-new']).status, 0);
  const until = new Date(Date.now() + 7 * 86400000).toISOString().slice(0, 10);
  assert.equal(own(['suppress', 'scan.json', '--finding', document.delta.new[0].instance, '--reason', 'Contract fixture', '--until', until]).status, 0);
  const gated = scan(origin, '/broken', ['--checks', 'console,seo', '--accepted-baseline', '--fail-on-new', ...build], 0, 'PASS');
  assert.equal(gated.document.policy.exempted.length, 1);
  assert.equal(gated.log.runs[0].results.filter(result => result.suppressions.length === 1).length, 1);
  active = 'accepted-baseline';
  const memory = path.join(work, '.9lives', 'memory', 'baselines');
  assert.equal(fs.readdirSync(memory).length, 1);
  const stored = JSON.parse(fs.readFileSync(path.join(memory, fs.readdirSync(memory)[0]), 'utf8'));
  samples.push({schema: 'accepted-baseline', document: stored, valid: true});
  for (const mutate of [doc => { doc.version = 2; }, doc => { doc.findings[0].message = 'page text'; }, doc => { delete doc.debt[0].expires; }]) {
    const changed = structuredClone(stored);
    mutate(changed);
    samples.push({schema: 'accepted-baseline', document: changed, valid: false});
  }
  for (const mutate of [
    doc => { doc.version = 99; },
    doc => { delete doc.version; },
    doc => { doc.verdict = 'PASS'; },
    doc => { delete doc.coverage; },
    doc => { delete doc.findings[0].rule; },
    doc => { delete doc.findings[0].instance; },
    doc => { delete doc.comparison; },
    doc => { doc.comparison.baseline.status = 'incomplete'; },
    doc => { doc.findings[0].severity = 'blocker'; },
    doc => { doc.unknown = true; },
  ]) {
    const changed = structuredClone(document);
    mutate(changed);
    samples.push({schema: 'scan-result', document: changed, valid: false});
  }
  // A baseline of another version is refused, not read as an empty one.
  for (const version of [0, 2, '1', null]) {
    fs.writeFileSync(path.join(work, 'other.json'), JSON.stringify({...document, version}));
    const refused = command(engine, ['scan', `${origin}/broken`, '--allow-private-network', '--baseline', 'other.json', '--fail-on-new'], {cwd: work});
    assert.equal(refused.status, 2);
    assert.match(refused.stderr, /unsupported result version/);
  }

  active = 'inspect-result';
  const inspected = emit('inspect-result', ['inspect', `${origin}/form`, '--allow-private-network'], 0, {cwd: work});
  assert.deepEqual([inspected.scope.viewport, inspected.coverage.complete, inspected.forms.length], [{width: 1366, height: 900}, true, 1]);
  const page = {url: `${origin}/form`, allow_private_network: true};
  const [same, reduced, observation] = await callTools([
    ['inspect-result', 'inspect_page', page],
    ['inspect-result', 'inspect_page', {...page, include_forms: false, include_accessibility_tree: false, viewport: {width: 390, height: 844}}],
    ['scan-observation', 'scan_url', {url: `${origin}/broken`, allow_private_network: true, checks: ['console', 'seo'], environment: {app: origin}, route: '/orders', baseline: 'baseline.json'}],
    ['scan-observation', 'scan_url', {url: `${origin}/broken`, allow_private_network: true, checks: ['seo'], baseline: 'baseline.json'}],
    ['scan-observation', 'scan_url', {url: `${origin}/down`, allow_private_network: true}],
  ]);
  assert.deepEqual(same, inspected);
  assert.deepEqual(reduced.coverage.parts.map(entry => entry.status), ['completed', 'completed', 'not_run', 'not_run']);
  assert.equal(observation.delta.new.length, 1);
  // What scan_url returned is a baseline for the command.
  fs.writeFileSync(path.join(work, 'observed.json'), JSON.stringify(observation));
  scan(origin, '/broken', ['--checks', 'console,seo', '--baseline', 'observed.json', '--fail-on-new', ...build], 0, 'PASS');
  reject('inspect-result', inspected, [
    doc => { doc.version = 2; },
    doc => { delete doc.version; },
    doc => { delete doc.tool; },
    doc => { delete doc.tool.browserCheckProtocol; },
    doc => { delete doc.scope.viewport; },
    doc => { delete doc.title; },
    doc => { doc.title = null; },
    doc => { delete doc.coverage; },
    doc => { doc.coverage.parts.pop(); },
    doc => { doc.coverage.parts.reverse(); },
    doc => { doc.coverage.parts[1].status = 'incomplete'; },
    doc => { doc.coverage.parts[1].status = 'incomplete'; doc.coverage.parts[1].reason = 'r'; },
    doc => { doc.coverage.parts[1].status = 'incomplete'; doc.coverage.complete = false; },
    doc => { doc.coverage.parts[1].reason = 'r'; },
    doc => { doc.coverage.complete = false; },
    doc => { doc.coverage.parts[2].status = 'not_run'; },
    doc => { delete doc.accessibilityTree; },
    doc => { doc.interactive[0].stability = 'repeated'; },
    doc => { delete doc.interactive[0].testId; },
    doc => { doc.interactive[0].unknown = true; },
    doc => { doc.forms[0].fields = null; },
    doc => { doc.unknown = true; },
  ]);
  reject('scan-observation', observation, [
    doc => { doc.version = 2; },
    doc => { delete doc.version; },
    doc => { delete doc.tool; },
    doc => { delete doc.coverage; },
    doc => { delete doc.score; },
    doc => { delete doc.comparison; },
    doc => { delete doc.delta; },
    doc => { delete doc.findings[0].instance; },
    doc => { doc.findings[0].severity = 'blocker'; },
    doc => { doc.verdict = 'PASS'; },
  ]);
  if (process.platform !== 'win32') await screens();

  const changed = structuredClone(log);
  delete changed.runs[0].results[0].message;
  samples.push({schema: 'sarif', document: changed, valid: false});
  active = 'independent-validator';
  const validation = command(process.env.NINELIVES_CONTRACT_PYTHON || 'python3', ['scripts/validate-cli-contracts.py'], {input: JSON.stringify(samples)});
  assert.equal(validation.status, 0);
  if (process.platform === 'win32') console.log('CLI contracts: inspect-screen-result was not checked on Windows (shell-script stand-ins)');
  console.log(`CLI contracts: ${samples.filter(item => item.valid).length} documents across ${new Set(samples.map(item => item.schema)).size} schemas validated; ${samples.filter(item => !item.valid).length} invalid mutations rejected`);
} catch (error) {
  // Never echo process output, document bodies or exception payloads.
  console.error(`CLI contract smoke failed at ${active} (${error instanceof assert.AssertionError ? 'assertion' : 'execution'})`);
  process.exitCode = 1;
} finally {
  site?.kill();
  fs.rmSync(work, {recursive: true, force: true});
}
})();
