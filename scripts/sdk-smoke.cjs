// Deterministic browser/receipt qualification. No account, provider or network app.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const net = require('node:net');
const {spawn, spawnSync} = require('node:child_process');

const root = path.resolve(__dirname, '..');
const work = fs.mkdtempSync(path.join(os.tmpdir(), '9lives-sdk-smoke-'));
const engine = path.join(work, process.platform === 'win32' ? '9l.exe' : '9l');
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
let smokeCase = 'engine-build';

function sync(command, args, options = {}) {
  const result = spawnSync(command, args, {cwd: root, encoding: 'utf8', timeout: 60000, maxBuffer: 4 << 20, ...options});
  assert.ifError(result.error);
  return result;
}
function invoke(spec, options = []) {
  smokeCase = path.basename(spec);
  const result = sync(engine, ['run', spec, '--sdk', '--format', 'json', '--receipt-dir', path.join(work, 'receipts'), ...options]);
  return {code: result.status, summary: JSON.parse(result.stdout)};
}
// The totals and testcases of a --junit report, as a CI dashboard reads them.
function readJUnit(file) {
  const raw = fs.readFileSync(file, 'utf8');
  assert(raw.startsWith('<?xml version="1.0" encoding="UTF-8"?>'));
  const totals = raw.match(/<testsuites name="9l run-[^"]+" tests="(\d+)" failures="(\d+)" errors="(\d+)" skipped="(\d+)"/);
  assert(totals, 'JUnit report has run totals');
  const testcases = [...raw.matchAll(/<testcase name="([^"]*)" classname="[^"]*"( time="[^"]*")?>([\s\S]*?)<\/testcase>/g)]
    .map(([, name, time, body]) => ({name, timed: Boolean(time), body}));
  assert.equal(testcases.length, Number(totals[1]), 'every testcase is counted');
  return {raw, tests: Number(totals[1]), failures: Number(totals[2]), errors: Number(totals[3]), skipped: Number(totals[4]), testcases};
}
function readEvents(receipt) {
  const raw = fs.readFileSync(receipt.evidence.stdoutPath, 'utf8');
  assert(!raw.includes('synthetic worker log'));
  assert(!raw.includes('Order confirmed'));
  assert(!raw.includes('injecting env')); // config stdout stays out of evidence
  return raw.trim().split('\n').map(line => JSON.parse(line));
}
function processTable() {
  // Process identities/status only: never collect arguments or environment.
  if (process.platform === 'win32') {
    const result = sync('powershell.exe', ['-NoProfile', '-NonInteractive', '-Command',
      "Get-CimInstance Win32_Process | Select-Object ProcessId,ParentProcessId,Name,@{n='Started';e={if ($_.CreationDate) { $_.CreationDate.ToUniversalTime().ToString('o') } else { '' }}} | ConvertTo-Json -Compress"]);
    assert.equal(result.status, 0, 'process identity query failed');
    // Windows reuses process IDs quickly, so a process is the same one only
    // when its creation time matches too.
    return [].concat(JSON.parse(result.stdout)).map(item => ({pid: item.ProcessId, parent: item.ParentProcessId, group: 0, state: 'R', name: item.Name, started: item.Started || ''}));
  }
  return sync('ps', ['-axo', 'pid=,ppid=,pgid=,stat=,comm=']).stdout.trim().split('\n').map(line => {
    const match = line.trim().match(/^(\d+)\s+(\d+)\s+(\d+)\s+(\S+)\s+(.+)$/);
    return match ? {pid: Number(match[1]), parent: Number(match[2]), group: Number(match[3]), state: match[4], name: match[5]} : null;
  }).filter(Boolean);
}
async function unusedPort() {
  const server = net.createServer();
  await new Promise((resolve, reject) => { server.once('error', reject); server.listen(0, '127.0.0.1', resolve); });
  const port = server.address().port;
  await new Promise((resolve, reject) => server.close(error => error ? reject(error) : resolve()));
  return port;
}
async function interrupted(kind, webServer = false) {
  smokeCase = `owned-${webServer ? 'webserver-' : ''}${kind}`;
  const marker = path.join(work, `${smokeCase}.json`);
  const receipts = path.join(work, smokeCase);
  const spec = webServer ? 'testdata/sdk/tests/webserver-cleanup/owned.spec.ts' : 'testdata/sdk/tests/slow.spec.ts';
  const selection = webServer ? ['--config', path.join(root, 'testdata/sdk/tests/webserver-cleanup/playwright.config.ts')] : [];
  const port = webServer ? String(await unusedPort()) : '';
  const environment = {...process.env, NINELIVES_SMOKE_MARKER: marker, NINELIVES_SMOKE_PORT: port, NINELIVES_SMOKE_WAIT: '1'};
  const passedEnv = ['--pass-env', 'NINELIVES_SMOKE_MARKER', '--pass-env', 'NINELIVES_SMOKE_PORT', '--pass-env', 'NINELIVES_SMOKE_WAIT'];
  const budget = kind === 'timeout' ? (process.platform === 'win32' ? '25s' : '12s') : '45s';
  const junit = path.join(work, `${smokeCase}.xml`);
  const child = spawn(engine, ['run', spec, '--sdk', '--format', 'json', webServer ? '--deadline' : '--timeout', budget, ...selection, ...passedEnv, '--receipt-dir', receipts, '--junit', junit], {
    cwd: root, env: environment, stdio: ['ignore', 'pipe', 'pipe'],
  });
  let output = '';
  // Engine diagnostics are not needed for this synthetic smoke.
  child.stdout.on('data', chunk => { output += chunk; assert(output.length < 4 << 20); });
  child.stderr.resume();
  const completion = new Promise((resolve, reject) => { child.once('error', reject); child.once('close', code => resolve(code)); });
  const guard = setTimeout(() => child.kill('SIGTERM'), 65000);
  try {
    const start = Date.now();
    let readyMs = 0;
    while (!fs.existsSync(marker)) {
      // A cancel case has a 45 s budget, so a slow hosted runner gets 30 s to
      // start the web server and browser (#320); a timeout case must reach the
      // browser well inside its own 12 s (25 s on Windows) deadline.
      const ready = kind === 'cancel' ? 30000 : process.platform === 'win32' ? 20000 : 10000;
      assert(Date.now() - start < ready, `real browser did not become ready within ${ready} ms`);
      assert(child.exitCode === null, 'engine exited before real browser work');
      await sleep(50);
    }
    readyMs = Date.now() - start;
    const {workerPID} = JSON.parse(fs.readFileSync(marker));
    const table = processTable();
    const worker = table.find(item => item.pid === workerPID);
    assert(worker, 'worker is running');
    // Chromium starts a separate group; include descendants as well as the
    // engine group so a leaked browser cannot hide behind a successful exit.
    const ownedIds = new Set(process.platform === 'win32' ? [workerPID] : table.filter(item => item.group === worker.group).map(item => item.pid));
    if (webServer) {
      const {serverPID} = JSON.parse(fs.readFileSync(`${marker}.server`));
      const server = table.find(item => item.pid === serverPID);
      assert(server, 'real webServer is running');
      if (process.platform !== 'win32') assert.notEqual(server.group, worker.group, 'webServer exercises a detached process group');
      ownedIds.add(serverPID);
    }
    // A child names its parent by ID. On Windows IDs are reused, so a process
    // whose recorded parent ID now belongs to an owned process may be an
    // unrelated system process (csrss.exe, winlogon.exe were seen) whose real
    // parent exited long ago. A real child starts after its parent.
    const byPid = new Map(table.map(item => [item.pid, item]));
    const childOf = (item, parent) => process.platform !== 'win32'
      || (!!parent?.started && !!item.started && Date.parse(item.started) >= Date.parse(parent.started));
    for (let changed = true; changed;) {
      changed = false;
      for (const item of table) {
        if (ownedIds.has(item.parent) && !ownedIds.has(item.pid) && childOf(item, byPid.get(item.parent))) { ownedIds.add(item.pid); changed = true; }
      }
    }
    const owned = table.filter(item => ownedIds.has(item.pid));
    assert(owned.some(item => /chrom(e|ium)/i.test(item.name)), 'real Chromium is owned by the test worker');
    if (webServer) console.log(`${smokeCase} ps before: ${JSON.stringify(owned.map(({pid, parent, group, state}) => ({pid, parent, group, state})))}`);
    if (kind === 'cancel') {
      const states = fs.readdirSync(receipts).filter(name => name.startsWith('run-'));
      assert.equal(states.length, 1);
      assert.equal(sync(engine, ['cancel', states[0], '--receipt-dir', receipts]).status, 0);
    }
    assert.equal(await completion, 3); // incomplete, not a test failure
    const summary = JSON.parse(output);
    assert.equal(summary.outcome, 'incomplete');
    const receipt = summary.receipts[0];
    assert.equal(receipt.status, kind === 'cancel' ? 'canceled' : 'timed_out');
    assert.equal(receipt.validated, false);
    assert(receipt.termination && receipt.termination.signal === (process.platform === 'win32' ? 'TerminateJobObject' : 'SIGTERM'), 'cleanup recorded');
    // An interrupted run still writes its report, as one error: a test the
    // worker never finished is not shown as passed, failed or skipped.
    const report = readJUnit(junit);
    assert.deepEqual([report.tests, report.failures, report.errors, report.skipped], [1, 0, 1, 0]);
    assert(report.testcases[0].body.includes(`<error type="${kind === 'cancel' ? 'canceled' : 'deadline'}"`), 'the error carries the stop reason');
    const deadline = Date.now() + 5000;
    // Same process: same ID and, on Windows, which reuses IDs quickly, the
    // same name and creation time, so a new process that took a freed ID is
    // not reported as a survivor. Unix keeps the ID-only match.
    const same = (item, original) => item.pid === original.pid &&
      (process.platform !== 'win32' || (item.name === original.name && item.started === original.started));
    while (true) {
      const live = processTable().filter(item => owned.some(original => same(item, original)) && !item.state.startsWith('Z'));
      if (!live.length) break;
      if (Date.now() >= deadline) {
        // Identities only, never arguments or environment.
        console.error(`${smokeCase} survivors: ${JSON.stringify(live.map(({pid, parent, name, started}) => ({pid, parent, name, started})))}`);
      }
      assert(Date.now() < deadline, 'owned worker/browser processes survived cancellation');
      await sleep(100);
    }
    if (webServer) {
      // Reuse the identical port without allowing Playwright to reuse a server.
      // Also exercise ordinary Playwright execution independently of --sdk.
      for (const sdk of [true, false]) {
        const rerun = sync(engine, ['run', spec, ...(sdk ? ['--sdk'] : []), '--format', 'json', ...selection, ...passedEnv, '--receipt-dir', receipts], {
          env: {...environment, NINELIVES_SMOKE_WAIT: '0'},
        });
        if (rerun.status !== 0) {
          // Metadata only (#232): the exit code, outcome and receipt stop, and
          // the engine's own `9l:` lines, never test output or environment.
          let parsed;
          try { parsed = JSON.parse(rerun.stdout); } catch { parsed = undefined; }
          const receipts = (parsed?.receipts ?? []).map(r => ({status: r.status, stop: r.failureSummary?.stop, exitCode: r.exitCode}));
          const engineLines = String(rerun.stderr).split(/\r?\n/).filter(line => line.startsWith('9l: ')).slice(0, 5).map(line => line.slice(0, 200));
          console.error(`${smokeCase} ${sdk ? 'SDK' : 'ordinary'} rerun: ${JSON.stringify({status: rerun.status, signal: rerun.signal, outcome: parsed?.outcome, receipts, engine: engineLines})}`);
        }
        assert.equal(rerun.status, 0, 'healthy rerun on the same port succeeds');
        const result = JSON.parse(rerun.stdout);
        assert.equal(result.outcome, 'passed');
        assert.equal(result.receipts[0].executedTests, 1);
      }
    }
    console.log(`SDK ${webServer ? 'webServer ' : ''}${kind}: browser ready in ${readyMs} ms; ps verified no live owned processes${webServer ? `, same-port ${port} SDK/ordinary reruns passed` : ''} and terminal receipt verified`);
  } finally {
    clearTimeout(guard);
    if (child.exitCode === null) { child.kill('SIGTERM'); await completion; }
  }
}

// A one-order shop in its own process: spawnSync blocks this one.
async function shop(defect) {
  const marker = path.join(work, `shop-${defect ? 'defect' : 'ok'}`);
  const env = {NINELIVES_SMOKE_MARKER: marker, NINELIVES_SMOKE_DEFECT: defect ? '1' : '0'};
  if (process.env.SystemRoot) env.SystemRoot = process.env.SystemRoot;
  const child = spawn(process.execPath, [path.join(root, 'testdata/sdk/tests/verify/server.cjs')], {env, stdio: 'ignore'});
  const deadline = Date.now() + 10000;
  while (!fs.existsSync(marker)) {
    assert(child.exitCode === null && Date.now() < deadline, 'shop fixture did not start');
    await sleep(20);
  }
  return {child, url: `http://127.0.0.1:${JSON.parse(fs.readFileSync(marker, 'utf8')).port}`};
}
// Engine-observed postconditions: the same green spec passes against a shop
// that stored the order, and is not green against one that only said so.
async function independentVerification() {
  const spec = 'testdata/sdk/tests/verify/order.spec.ts';
  for (const defect of [false, true]) {
    const {child, url} = await shop(defect);
    try {
      const checks = path.join(work, `checks-${defect}.json`);
      fs.writeFileSync(checks, JSON.stringify({version: 1, checks: [
        {id: 'order-stored-confirmed', outcomeId: 'order-confirmed', method: 'GET', url: `${url}/api/orders/1?probe=SMOKE-QUERY`,
          expectStatus: 200, jsonPointer: '/status', equals: 'confirmed', withinMs: 2000},
        {id: 'order-kept-one-item', method: 'GET', url: `${url}/api/orders/1`, expectStatus: 200, jsonPointer: '/items', equals: 1},
      ]}));
      process.env.NINELIVES_SMOKE_SHOP_URL = url;
      const pass = ['--pass-env', 'NINELIVES_SMOKE_SHOP_URL'];
      // Without the checks the weak assertion is all there is: green either way.
      const unchecked = invoke(spec, pass);
      assert.equal(unchecked.code, 0);
      assert.equal(unchecked.summary.receipts[0].verifiedAssertions, 0);
      assert.equal(unchecked.summary.receipts[0].verifications, undefined);
      const junit = path.join(work, `verify-${defect}.xml`);
      const checked = invoke(spec, [...pass, '--verify', checks, '--junit', junit]);
      smokeCase = `verify-${defect ? 'contradicted' : 'verified'}`;
      const receipt = checked.summary.receipts[0];
      const report = readJUnit(junit);
      // The worker's own evidence is the same in both runs: one passed test.
      assert.equal(receipt.validated, true);
      assert.equal(receipt.failureCount, 0);
      assert.equal(receipt.executedTests, 1);
      assert.equal(receipt.assertionCoverage, 'unknown');
      assert.match(receipt.verificationSha256, /^[a-f0-9]{64}$/);
      assert.deepEqual(receipt.verifications.map(item => [item.id, item.observedBy, item.httpStatus]),
        [['order-stored-confirmed', 'engine', 200], ['order-kept-one-item', 'engine', 200]]);
      if (!defect) {
        assert.equal(checked.code, 0);
        assert.equal(checked.summary.outcome, 'passed');
        assert.equal(receipt.status, 'passed');
        assert.equal(receipt.verifiedAssertions, 2);
        assert.deepEqual(receipt.verifications.map(item => item.result), ['verified', 'verified']);
        assert.deepEqual([report.tests, report.failures, report.errors], [3, 0, 0]);
      } else {
        assert.equal(checked.code, 1);
        assert.equal(checked.summary.outcome, 'failed');
        assert.equal(checked.summary.complete, false);
        assert.equal(receipt.status, 'failed');
        assert.equal(receipt.verifiedAssertions, 1);
        assert.equal(receipt.failureSummary.stop, 'verification_contradicted');
        assert.deepEqual(receipt.verifications.map(item => [item.result, item.reason]), [['contradicted', 'json_value'], ['verified', undefined]]);
        assert.deepEqual([report.tests, report.failures, report.errors], [3, 1, 0]);
        assert(report.testcases.find(item => item.name === 'verify order-stored-confirmed').body.includes('<failure type="verification_contradicted"'));
        const events = readEvents(receipt);
        assert(events.some(event => event.type === 'test_end' && event.status === 'passed'), 'the worker still reported its test passed');
      }
      // Nothing the engine sent or compared is kept, and the worker saw none of it.
      const directory = path.dirname(receipt.receiptPath);
      const kept = fs.readdirSync(directory).map(name => fs.readFileSync(path.join(directory, name), 'utf8')).join('\n') + JSON.stringify(checked.summary) + report.raw;
      for (const leaked of ['SMOKE-QUERY', '/api/orders', 'jsonPointer', 'checks-', '"confirmed"'])
        assert(!kept.includes(leaked), `receipt evidence holds ${leaked}`);
    } finally {
      delete process.env.NINELIVES_SMOKE_SHOP_URL;
      child.kill();
    }
  }
  console.log('Independent verification: a green spec with a weak assertion is verified against a correct shop and fails, contradicted, against a defective one');
}
async function main() {
  assert.equal(sync('go', ['build', '-o', engine, './cmd/9l']).status, 0);
  const passing = invoke('testdata/sdk/tests/checkout.spec.ts');
  assert.equal(passing.code, 0);
  assert.equal(passing.summary.complete, true);
  assert.equal(passing.summary.version, 2);
  assert.equal(passing.summary.outcome, 'passed');
  assert.equal(passing.summary.plannedJobs, 1);
  const receipt = passing.summary.receipts[0];
  assert.equal(receipt.status, 'passed');
  assert.equal(receipt.validated, true);
  assert.equal(receipt.executedTests, 1);
  assert.equal(receipt.verifiedAssertions, 0); // A step category is not proof of assertion coverage.
  assert.equal(receipt.annotations, undefined); // Runtime annotations are opt-in with --failure-details.
  const frames = readEvents(receipt);
  assert(frames.some(frame => frame.type === 'step_end' && frame.category === 'assertion'));
  assert(frames.some(frame => frame.type === 'test_end' && frame.artifacts.some(artifact => artifact.kind === 'json' && !artifact.retained)));
  for (const frame of frames) {
    assert.equal(frame.runId, receipt.runId);
    assert.equal(frame.jobId, receipt.jobId);
    assert.equal(frame.attemptId, receipt.attemptId);
  }
  const canonical = JSON.parse(fs.readFileSync(path.join(path.dirname(receipt.receiptPath), 'execution-receipt-1.0.json')));
  assert.equal(canonical.framework, 'playwright');
  assert.equal(canonical.verdict, 'passed');
  assert.equal(canonical.correlation.attempt_id, receipt.attemptId);
  assert.equal(canonical.counts.total, 1);
  assert.equal(canonical.counts.availability, 'available');
  // The per-test list a JUnit report is built from: a digest and an outcome,
  // with no title and no invented duration.
  assert.equal(receipt.tests.length, 1);
  assert.deepEqual(Object.keys(receipt.tests[0]).sort(), ['status', 'testId']);
  assert.equal(receipt.tests[0].status, 'passed');
  const passingJUnit = path.join(work, 'passing.xml');
  assert.equal(invoke('testdata/sdk/tests/checkout.spec.ts', ['--junit', passingJUnit]).code, 0);
  const passingReport = readJUnit(passingJUnit);
  assert.deepEqual([passingReport.tests, passingReport.failures, passingReport.errors, passingReport.skipped], [1, 0, 0, 0]);
  assert.match(passingReport.testcases[0].name, /^test [a-f0-9]{12}$/);
  assert.equal(passingReport.testcases[0].timed, false, 'the engine measures no per-test duration');
  assert(!passingReport.raw.includes('synthetic checkout'), 'no title without --failure-details');
  const annotatedJUnit = path.join(work, 'annotated.xml');
  const annotated = invoke('testdata/sdk/tests/checkout.spec.ts', ['--failure-details', '--junit', annotatedJUnit]);
  assert.equal(annotated.code, 0);
  // With the opt-in, Playwright's report names the test the stream identified.
  assert.equal(annotated.summary.receipts[0].tests[0].title, 'synthetic checkout confirms an order');
  assert.equal(readJUnit(annotatedJUnit).testcases[0].name, 'synthetic checkout confirms an order');
  assert.equal(annotated.summary.receipts[0].status, 'passed');
  assert.deepEqual(annotated.summary.receipts[0].annotations, [{
    test: 'synthetic checkout confirms an order',
    type: 'smoke-runtime',
    description: 'runtime annotation reaches receipts',
  }]);
  // --show-output streams the worker's console to the CLI's stderr, redacted,
  // while stdout stays the JSON result and the evidence stays the protocol.
  // Under --sdk Playwright relays a spec's console only to a terminal
  // reporter, so the documented form adds --reporter list.
  smokeCase = 'show-output';
  const shown = sync(engine, ['run', 'testdata/sdk/tests/console-output.spec.ts', '--sdk', '--reporter', 'list', '--format', 'json', '--receipt-dir', path.join(work, 'receipts'), '--show-output'], {env: {...process.env, CI: ''}});
  assert.equal(shown.status, 0, shown.stderr);
  const shownSummary = JSON.parse(shown.stdout);
  assert.equal(shownSummary.outcome, 'passed');
  assert.match(shown.stderr, /\[job-001 stdout\] [^\n]*show-output check: token=\[REDACTED\]/);
  assert(!shown.stderr.includes('fixture-smoke-secret') && !shown.stdout.includes('fixture-smoke-secret'));
  assert(!shown.stdout.includes('show-output check'));
  const shownReceipt = shownSummary.receipts[0];
  assert.equal(shownReceipt.validated, true);
  assert.equal(shownReceipt.evidence.stderrPath, undefined);
  const shownEvidence = fs.readFileSync(shownReceipt.evidence.stdoutPath, 'utf8');
  assert(!shownEvidence.includes('show-output check') && !shownEvidence.includes('injecting env'));
  readEvents(shownReceipt);
  assert(!fs.readFileSync(shownReceipt.receiptPath, 'utf8').includes('show-output check'));
  const failingJUnit = path.join(work, 'failing.xml');
  const failing = invoke('testdata/sdk/tests/defect.spec.ts', ['--junit', failingJUnit]);
  assert.equal(failing.code, 1);
  // A defect is a <failure>, classed from the engine's own facts.
  const failingReport = readJUnit(failingJUnit);
  assert.deepEqual([failingReport.tests, failingReport.failures, failingReport.errors, failingReport.skipped], [1, 1, 0, 0]);
  assert(failingReport.testcases[0].body.includes('<failure type="assertion" message="assertion: assertion step"'));
  for (const leaked of ['business failure', 'Order rejected', 'toHaveText', 'getByRole']) {
    assert(!failingReport.raw.includes(leaked), `JUnit report carries no ${leaked}`);
  }
  assert.equal(failing.summary.outcome, 'failed');
  assert.equal(failing.summary.receipts[0].status, 'failed');
  assert.equal(failing.summary.receipts[0].failureCount, 1);
  assert.equal(failing.summary.receipts[0].failures, undefined); // titles and errors stay out by default
  // The failure summary is kept without the opt-in: the expect inside the
  // n9l.step is the cause, not its wrapper, and no title, selector or text of
  // the error reaches the receipt.
  const failingSummary = failing.summary.receipts[0].failureSummary;
  assert.equal(failingSummary.stop, 'test_failed');
  assert.equal(failingSummary.failedTests, 1);
  assert.equal(failingSummary.tests.length, 1);
  const {testId, ...failedTest} = failingSummary.tests[0];
  assert.match(testId, /^[a-f0-9]{64}$/);
  assert.deepEqual(failedTest, {class: 'assertion', status: 'failed', step: 'assertion', failedSteps: 2, attempts: 1});
  const failingReceipt = fs.readFileSync(failing.summary.receipts[0].receiptPath, 'utf8');
  assert.deepEqual(JSON.parse(failingReceipt).failureSummary, failingSummary);
  for (const leaked of ['Order confirmed', 'Order rejected', 'toHaveText', 'getByRole', 'business failure', 'verify the required outcome']) {
    assert(!failingReceipt.includes(leaked), `failure receipt carries no ${leaked}`);
  }
  assert.equal(receipt.failureSummary, undefined); // a passed receipt has none
  // Opt-in failure details come from Playwright's JSON reporter beside the
  // evidence stream; the validated stream itself still carries no titles.
  const detailedJUnit = path.join(work, 'detailed.xml');
  const detailed = invoke('testdata/sdk/tests/defect.spec.ts', ['--failure-details', '--junit', detailedJUnit]);
  assert.equal(detailed.code, 1);
  const detailedReport = readJUnit(detailedJUnit);
  assert.equal(detailedReport.testcases[0].name, 'business failure remains a failure');
  assert.match(detailedReport.testcases[0].body, /<failure type="assertion"[\s\S]*toHaveText/);
  // `9l result --junit` rebuilds the same report from the stored run.
  const rebuiltJUnit = path.join(work, 'rebuilt.xml');
  assert.equal(sync(engine, ['result', detailed.summary.runId, '--receipt-dir', path.join(work, 'receipts'), '--junit', rebuiltJUnit]).status, 0);
  assert.equal(fs.readFileSync(rebuiltJUnit, 'utf8'), detailedReport.raw);
  assert.equal(detailed.summary.receipts[0].status, 'failed');
  const [detail] = detailed.summary.receipts[0].failures;
  assert.deepEqual(detailed.summary.receipts[0].failureSummary.tests.map(({testId, ...rest}) => rest), [failedTest], 'the summary does not depend on --failure-details');
  assert.equal(detail.title, 'business failure remains a failure');
  assert.match(detail.location, /defect\.spec\.ts:\d+$/);
  assert.match(detail.message, /toHaveText/);
  assert(detail.attachments.some(attachment => attachment.name === 'error-context' && !attachment.retained));
  readEvents(detailed.summary.receipts[0]);
  const skipped = invoke('testdata/sdk/tests/skipped.spec.ts');
  assert.equal(skipped.code, 3);
  assert.equal(skipped.summary.outcome, 'incomplete');
  assert.equal(skipped.summary.complete, false);
  assert.equal(skipped.summary.receipts[0].validated, false);
  assert.equal(skipped.summary.receipts[0].evidence.stdoutPath || '', '');
  // A declared pin accepts that skip; it stays counted as skipped, not executed.
  const pinnedJUnit = path.join(work, 'pinned.xml');
  const pinned = invoke('testdata/sdk/tests/skipped.spec.ts', ['--pin-skip', 'skipped.spec.ts › selected test has no execution evidence', '--junit', pinnedJUnit]);
  assert.equal(pinned.code, 0);
  const pinnedReport = readJUnit(pinnedJUnit);
  assert.deepEqual([pinnedReport.tests, pinnedReport.failures, pinnedReport.errors, pinnedReport.skipped], [2, 0, 0, 1]);
  assert.equal(pinned.summary.complete, true);
  assert.equal(pinned.summary.receipts[0].validated, true);
  assert.equal(pinned.summary.receipts[0].executedTests, 1);
  assert.equal(pinned.summary.receipts[0].skippedTests, 1);
  const pinnedCanonical = JSON.parse(fs.readFileSync(path.join(path.dirname(pinned.summary.receipts[0].receiptPath), 'execution-receipt-1.0.json')));
  assert.equal(pinnedCanonical.counts.skipped, 1);
  assert.equal(pinnedCanonical.counts.passed, 1);
  const wrongPin = invoke('testdata/sdk/tests/skipped.spec.ts', ['--pin-skip', 'skipped.spec.ts › some other test']);
  assert.equal(wrongPin.code, 3);
  assert.equal(wrongPin.summary.complete, false);
  const nested = invoke('testdata/sdk/tests/nested/config.spec.ts');
  assert.equal(nested.code, 0);
  assert.equal(nested.summary.complete, true);
  assert.equal(nested.summary.receipts[0].executedTests, 1);
  const serial = invoke('testdata/sdk/tests/serial-retry.spec.ts');
  assert.equal(serial.code, 0);
  assert.equal(serial.summary.complete, true);
  assert.equal(serial.summary.receipts[0].validated, true);
  assert.equal(serial.summary.receipts[0].executedTests, 3);
  assert.equal(serial.summary.receipts[0].failureCount, 0);
  const serialFrames = readEvents(serial.summary.receipts[0]);
  assert.equal(serialFrames.filter(frame => frame.type === 'test_begin' && frame.retry === 1).length, 3);
  assert(serialFrames.some(frame => frame.type === 'test_end' && frame.retry === 0 && frame.status === 'skipped'));
  // Playwright 1.66 added conditional and deferred retries. Only the outage
  // matches the retry condition, and the unrelated failure must stay red.
  if (Number(require('@playwright/test/package.json').version.split('.')[1]) >= 66) {
    const conditional = invoke('testdata/sdk/conditional-retry/checkout.spec.ts');
    assert.equal(conditional.code, 1);
    assert.equal(conditional.summary.outcome, 'failed');
    const [receipt] = conditional.summary.receipts;
    assert.equal(receipt.validated, true);
    assert.equal(receipt.executedTests, 2);
    assert.equal(receipt.flakyTests, 1);
    assert.equal(receipt.failureCount, 1);
    const ends = readEvents(receipt).filter(frame => frame.type === 'test_end');
    assert.deepEqual(ends.map(({retry, status}) => [retry, status]), [[0, 'failed'], [0, 'failed'], [1, 'passed']]);
    assert.equal(ends[2].testId, ends[0].testId);
  }
  // Playwright 1.61.1 through 1.66.0 (microsoft/playwright#43738): test.fail()
  // in an after hook relabels a completed failing test as expected and exits 0.
  // The receipt keeps that verdict and says the expectation came from a runtime
  // test.fail(); the stream shows the declared and the final expected status.
  const relabeledFailure = invoke('testdata/sdk/tests/after-hook-fail.spec.ts');
  assert.equal(relabeledFailure.code, 0);
  assert.equal(relabeledFailure.summary.outcome, 'passed');
  assert.equal(relabeledFailure.summary.receipts[0].executedTests, 1);
  assert.equal(relabeledFailure.summary.receipts[0].failureCount, 0);
  assert.equal(relabeledFailure.summary.receipts[0].runtimeExpectedFailures, 1);
  assert.match(relabeledFailure.summary.receipts[0].validation, /1 failed test\(s\) expected to fail only by a runtime test\.fail\(\)/);
  const relabeledFrames = readEvents(relabeledFailure.summary.receipts[0]);
  assert(relabeledFrames.some(frame => frame.type === 'test_begin' && frame.expectedStatus === 'passed'));
  assert(relabeledFrames.some(frame => frame.type === 'test_end' && frame.status === 'failed' && frame.expectedStatus === 'failed'));
  // A declared test.fail() is only an annotation before the first attempt. The
  // title form, a suite-level call and a static condition are declarations;
  // only a condition function and a call in the body count as runtime.
  const declaredFail = invoke('testdata/sdk/tests/declared-fail.spec.ts', ['--pin-skip', 'declared-fail.spec.ts › failing suite › declared fixme inside a failing suite']);
  assert.equal(declaredFail.code, 0);
  const [declaredReceipt] = declaredFail.summary.receipts;
  assert.deepEqual([declaredReceipt.executedTests, declaredReceipt.skippedTests, declaredReceipt.failureCount, declaredReceipt.runtimeExpectedFailures], [5, 1, 0, 2]);
  const declaredFrames = readEvents(declaredReceipt);
  assert.deepEqual(declaredFrames.filter(frame => frame.type === 'test_begin').map(frame => frame.expectedStatus).sort(), ['failed', 'failed', 'failed', 'passed', 'passed', 'skipped']);
  assert.deepEqual(declaredFrames.filter(frame => frame.type === 'test_end').map(frame => frame.expectedStatus).sort(), ['failed', 'failed', 'failed', 'failed', 'failed', 'skipped']);
  // A selection that matches nothing names itself; a selected test that was
  // skipped was matched, so that reason must not blame the selection.
  const unmatched = invoke('testdata/sdk/tests/checkout.spec.ts', ['--grep', 'matches no test title']);
  assert.equal(unmatched.code, 3);
  assert.match(unmatched.summary.receipts[0].error, /Playwright found no tests in this spec.*the test selection \(--grep "matches no test title"\) may match none of its tests/);
  const selectedSkip = invoke('testdata/sdk/tests/skipped.spec.ts', ['--grep', 'selected test has no execution evidence']);
  assert.equal(selectedSkip.code, 3);
  assert.match(selectedSkip.summary.receipts[0].error, /no completed tests/);
  assert.doesNotMatch(selectedSkip.summary.receipts[0].error, /test selection/);
  // microsoft/playwright#43676: test.skip() in an afterEach reports a passed
  // test as skipped. Unpinned, the attempt stays incomplete as for any skip;
  // pinned, it counts as skipped and the receipt says an assertion step had passed.
  const relabeledSkip = invoke('testdata/sdk/tests/after-hook-skip.spec.ts');
  assert.equal(relabeledSkip.code, 3);
  assert.equal(relabeledSkip.summary.complete, false);
  const pinnedRelabeledSkip = invoke('testdata/sdk/tests/after-hook-skip.spec.ts', ['--pin-skip', 'after-hook-skip.spec.ts › relabeled › a passing test an after hook reports as skipped']);
  assert.equal(pinnedRelabeledSkip.code, 0);
  assert.equal(pinnedRelabeledSkip.summary.receipts[0].executedTests, 1);
  assert.equal(pinnedRelabeledSkip.summary.receipts[0].skippedTests, 1);
  assert.equal(pinnedRelabeledSkip.summary.receipts[0].skippedAfterAssertions, 1);
  assert.equal(pinnedRelabeledSkip.summary.receipts[0].runtimeExpectedFailures, undefined);
  assert.match(pinnedRelabeledSkip.summary.receipts[0].validation, /1 skipped test\(s\) had reported a passed assertion step/);
  console.log('SDK checkout: browser assertions, step/artifact metadata and canonical receipts verified; business defect stays red');
  const missingProvider = invoke('testdata/sdk/tests/goal-start-failure.spec.ts');
  assert.equal(missingProvider.code, 3); // a goal that never ran proves no defect
  assert.equal(missingProvider.summary.receipts[0].goalFailed, true);
  assert.equal(missingProvider.summary.receipts[0].failureCount, 0);
  const failedGoalCanonical = JSON.parse(fs.readFileSync(path.join(path.dirname(missingProvider.summary.receipts[0].receiptPath), 'execution-receipt-1.0.json')));
  assert.equal(failedGoalCanonical.verdict, 'failed');
  assert.equal(failedGoalCanonical.failure.code, 'goal.failed');
  assert.equal(failedGoalCanonical.counts.failed, 0);
  for (const caught of [false, true]) {
    process.env.NINELIVES_SMOKE_CATCH_GOAL = caught ? '1' : '0';
    const mixed = invoke('testdata/sdk/tests/goal-mixed-failure.spec.ts', ['--pass-env', 'NINELIVES_SMOKE_CATCH_GOAL']);
    delete process.env.NINELIVES_SMOKE_CATCH_GOAL;
    assert.equal(mixed.code, 1);
    assert.equal(mixed.summary.outcome, 'failed');
    assert.equal(mixed.summary.complete, false);
    assert.equal(mixed.summary.receipts[0].validated, true);
    assert.equal(mixed.summary.receipts[0].goalFailed, true);
    assert.equal(mixed.summary.receipts[0].failureCount, caught ? 1 : 2);
    assert.equal(mixed.summary.receipts[0].nonGoalFailureCount, 1);
  }
  console.log('SDK mixed goal failure: independent browser assertion stays failed with caught and uncaught goal errors');
  process.env.NINELIVES_SMOKE_INVALID_GOAL = '1';
  const invalidGoal = invoke('testdata/sdk/tests/goal-start-failure.spec.ts', ['--goal-script', 'testdata/sdk/click-script.json', '--pass-env', 'NINELIVES_SMOKE_INVALID_GOAL']);
  delete process.env.NINELIVES_SMOKE_INVALID_GOAL;
  assert.equal(invalidGoal.code, 3);
  assert.equal(invalidGoal.summary.receipts[0].goalFailed, true);
  assert.equal(invalidGoal.summary.receipts[0].failureCount, 0);
  const goal = invoke('testdata/sdk/tests/goal.spec.ts', ['--goal-script', 'testdata/sdk/goal-script.json']);
  assert.equal(goal.code, 0);
  assert.equal(goal.summary.receipts[0].goals[0].status, 'completed');
  const decisions = goal.summary.receipts[0].goals[0].decisions;
  assert(decisions.some(decision => decision.action === 'wait'));
  assert.deepEqual(decisions.filter(decision => ['fill', 'click'].includes(decision.action)).map(decision => decision.action), ['fill', 'click', 'click']);
  assert(!JSON.stringify(goal.summary).includes('Fixture Person'));
  process.env.NINELIVES_SMOKE_DEFECT = '1';
  const defect = invoke('testdata/sdk/tests/goal.spec.ts', ['--goal-script', 'testdata/sdk/goal-script.json', '--pass-env', 'NINELIVES_SMOKE_DEFECT']);
  delete process.env.NINELIVES_SMOKE_DEFECT;
  assert.equal(defect.code, 1);
  assert.equal(defect.summary.outcome, 'failed');
  assert.equal(defect.summary.receipts[0].status, 'failed');
  assert.equal(defect.summary.receipts[0].goals[0].status, 'completed');
  const policy = invoke('testdata/sdk/tests/goal-policy.spec.ts', ['--goal-script', 'testdata/sdk/policy-script.json']);
  assert.equal(policy.code, 3);
  assert.equal(policy.summary.receipts[0].goals[0].status, 'policy_blocked');
  const redactedPolicy = invoke('testdata/sdk/tests/goal-redaction-policy.spec.ts', ['--goal-script', 'testdata/sdk/redaction-policy-script.json']);
  assert.equal(redactedPolicy.code, 3);
  assert.equal(redactedPolicy.summary.receipts[0].goals[0].status, 'policy_blocked');
  const cuePolicy = invoke('testdata/sdk/tests/goal-cue-policy.spec.ts', ['--goal-script', 'testdata/sdk/click-script.json']);
  assert.equal(cuePolicy.code, 3);
  assert.equal(cuePolicy.summary.receipts[0].goals[0].status, 'policy_blocked');
  // A generic control inside a risky named form is blocked by its context.
  const contextPolicy = invoke('testdata/sdk/tests/goal-context-policy.spec.ts', ['--goal-script', 'testdata/sdk/click-script.json']);
  assert.equal(contextPolicy.code, 3);
  assert.equal(contextPolicy.summary.receipts[0].goals[0].status, 'policy_blocked');
  // Identical controls are told apart by their form, or the goal stops.
  const distinct = invoke('testdata/sdk/tests/goal-ambiguous-distinct.spec.ts', ['--goal-script', 'testdata/sdk/ambiguous-distinct-script.json']);
  assert.equal(distinct.code, 0);
  assert.equal(distinct.summary.receipts[0].goals[0].status, 'completed');
  const namedForms = invoke('testdata/sdk/tests/goal-ambiguous-forms.spec.ts', ['--goal-script', 'testdata/sdk/ambiguous-distinct-script.json']);
  assert.equal(namedForms.code, 0);
  assert.equal(namedForms.summary.receipts[0].goals[0].status, 'completed');
  const identical = invoke('testdata/sdk/tests/goal-ambiguous-identical.spec.ts', ['--goal-script', 'testdata/sdk/ambiguous-identical-script.json']);
  assert.equal(identical.code, 3);
  assert.equal(identical.summary.receipts[0].goals[0].status, 'ambiguous_target');
  assert(!identical.summary.receipts[0].goals[0].decisions.some(decision => decision.action === 'click'));
  const deadlineGoal = invoke('testdata/sdk/tests/goal-deadline.spec.ts', ['--goal-script', 'testdata/sdk/click-script.json']);
  assert.equal(deadlineGoal.code, 3);
  assert.equal(deadlineGoal.summary.receipts[0].goals[0].status, 'budget_exhausted');
  assert(readEvents(deadlineGoal.summary.receipts[0]).some(event => event.type === 'test_end' && event.status === 'passed'));
  const abortedGoal = invoke('testdata/sdk/tests/goal-abort.spec.ts', ['--goal-script', 'testdata/sdk/click-script.json']);
  assert.equal(abortedGoal.code, 3);
  assert.equal(abortedGoal.summary.receipts[0].goals[0].status, 'interrupted');
  assert(abortedGoal.summary.receipts[0].goals[0].decisions.some(decision => decision.action === 'click' && decision.outcome === 'pending'));
  assert(readEvents(abortedGoal.summary.receipts[0]).some(event => event.type === 'test_end' && event.status === 'passed'));
  const counter = path.join(work, 'goal-clicks.txt');
  process.env.NINELIVES_SMOKE_COUNTER = counter;
  const retriedGoal = invoke('testdata/sdk/tests/goal-retry.spec.ts', ['--goal-script', 'testdata/sdk/click-script.json', '--pass-env', 'NINELIVES_SMOKE_COUNTER']);
  delete process.env.NINELIVES_SMOKE_COUNTER;
  assert.equal(retriedGoal.code, 3);
  assert.equal(fs.readFileSync(counter, 'utf8'), 'click\n');
  assert.equal(retriedGoal.summary.receipts[0].goals.length, 1);
  // Page text reaching the provider: a value padded to straddle the old
  // 1000-character cut, and one split by whitespace, must both be redacted.
  const {chromium} = require('@playwright/test');
  const {observeState, valueRedactor} = require(path.join(root, 'packages/playwright/dist/goal.js'));
  smokeCase = 'goal-state-redaction';
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage();
    await page.setContent(`<h1>${' \n'.repeat(490)}Welcome, Fixture Person</h1><p role="status">Order for Fixture\n   Person</p>`);
    const state = await observeState(page, valueRedactor({name: 'Fixture Person'}));
    assert.deepEqual(state, ['Welcome, [redacted]', 'Order for [redacted]']);
  } finally {
    await browser.close();
  }
  console.log('Goals: real Chromium multi-step execution, delayed controls, style drift, policy rejection and state redaction verified');
  await independentVerification();
  await interrupted('timeout');
  await interrupted('cancel');
  await interrupted('timeout', true);
  await interrupted('cancel', true);
}
main().catch(error => {
  const kind = error instanceof assert.AssertionError ? 'assertion' : error instanceof SyntaxError ? 'invalid-json' : error instanceof TypeError ? 'invalid-result' : 'execution';
  const line = error.stack?.match(/sdk-smoke\.cjs:(\d+):\d+/)?.[1];
  console.error(`SDK smoke failed: ${smokeCase} (${kind}${line ? `, line ${line}` : ''})`);
  process.exitCode = 1;
}).finally(() => fs.rmSync(work, {recursive: true, force: true}));
