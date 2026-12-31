const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const {canary, render, SPECS} = require('./fresh-install-canary.cjs');

// Stand in for the installers and the CLI. `override` replaces the answer of
// the calls it matches.
function fixture(t, override = () => undefined) {
  const work = fs.mkdtempSync(path.join(os.tmpdir(), '9l-canary-test-'));
  t.after(() => fs.rmSync(work, {recursive: true, force: true}));
  const calls = [];
  const call = async (command, args, {cwd, env}) => {
    const line = [path.basename(command), ...args].join(' ');
    calls.push({line, env});
    const replaced = override(line, cwd);
    if (replaced) return replaced;
    if (args.includes('--version')) return {status: 0, stdout: '9l 1.2.3 (Go runner)\n'};
    if (command === 'npm') {
      for (const name of ['@9l/playwright', '@playwright/test']) {
        const dir = path.join(cwd, 'node_modules', name);
        fs.mkdirSync(dir, {recursive: true});
        fs.writeFileSync(path.join(dir, 'package.json'), JSON.stringify({version: '1.70.0'}));
      }
    }
    if (args[0] === 'run') return result(cwd, line);
    return {status: 0, stdout: ''};
  };
  return {work, calls, call};
}

// The result the released CLI prints for a canary spec, cut to what is read.
// `change` edits it before it is printed.
function result(cwd, line, change = () => {}) {
  const name = /tests\/([a-z-]+)\.spec\.ts/.exec(line)[1];
  const {title, adapter, expected} = SPECS[name];
  const passed = expected === 'passed';
  const sdk = adapter === 'playwright-sdk';
  const testId = 'a'.repeat(64);
  const failure = {title, message: 'Expected: "Order confirmed: 1 item"\nReceived: "Order missing"', expectedStatus: 'passed', status: 'failed', class: 'assertion'};
  const receipt = {
    runId: 'run-1', attempt: 1, spec: path.join(cwd, `tests/${name}.spec.ts`), adapter, status: expected, exitCode: passed ? 0 : 1, executed: true, validated: true,
    executedTests: 1, skippedTests: 0, failureCount: passed ? 0 : 1, ...(sdk ? {reportedAssertions: passed ? 2 : 1} : {}),
    tests: [{...(sdk ? {testId} : {}), title, status: expected, ...(passed ? {} : {class: 'assertion'})}],
    ...(passed ? {} : {failures: [failure], failureSummary: {stop: 'test_failed', failedTests: 1, tests: [{testId, class: 'assertion', status: 'failed', step: 'assertion', failedSteps: 1, attempts: 1}]}}),
  };
  const summary = {version: 2, outcome: expected, runId: 'run-1', complete: passed, plannedJobs: 1, skippedInputs: 0, passed: passed ? 1 : 0, failed: passed ? 0 : 1, canceled: 0, timedOut: 0, errors: 0, receipts: [receipt]};
  change(receipt, summary);
  return {status: passed ? 0 : 1, stdout: JSON.stringify(summary)};
}
const changed = (name, change) => (line, cwd) => line.startsWith(`9l run tests/${name}.spec.ts`) && result(cwd, line, change);

test('passes only after the install, plain Playwright and every 9l run', async t => {
  const {work, calls, call} = fixture(t);
  const result = await canary({work, call});
  assert.deepEqual(result, {ok: true, stage: null, versions: {'9l': '1.2.3', '@9l/playwright': '1.70.0', '@playwright/test': '1.70.0'}});
  const lines = calls.map(({line}) => line);
  assert(lines.some(line => line.startsWith('npm install') && line.includes('--ignore-scripts') && line.endsWith('@9l/playwright@latest @playwright/test@latest')));
  assert.equal(new Set(lines).size, lines.length, 'no stage is repeated');
  assert.equal(lines.filter(line => line.startsWith('9l run')).length, 3);
  for (const {env} of calls) {
    assert(env.NINELIVES_INSTALL_DIR.startsWith(work));
    assert(env.npm_config_cache.startsWith(work));
  }
});

const failures = [
  ['a failed CLI install', 'CLI install', line => line.startsWith('sh ') && {status: 1, stdout: ''}],
  ['a prerelease CLI', 'CLI version', line => line === '9l --version' && {status: 0, stdout: '9l 1.2.3-beta.1 (Go runner)\n'}],
  ['a peer conflict', 'package install', line => line.startsWith('npm install') && {status: 1, stdout: ''}],
  ['a missing browser', 'Chromium install', line => line.endsWith(' install chromium') && {status: 1, stdout: ''}],
  ['a Playwright failure', 'Playwright without 9l', line => line.includes('--reporter=line') && {status: 1, stdout: ''}],
  ['a stage that hits its time limit', '9l run checkout', line => line.startsWith('9l run tests/checkout') && {status: null, stdout: ''}],
  ['a passing exit without a result', '9l run checkout', line => line.startsWith('9l run tests/checkout') && {status: 0, stdout: ''}],
];
for (const [name, stage, override] of failures) {
  test(`fails on ${name} and stops there`, async t => {
    const {work, calls, call} = fixture(t, override);
    const result = await canary({work, call});
    assert.equal(result.ok, false);
    assert.equal(result.stage, stage);
    assert(override(calls.at(-1).line, work), 'nothing runs after the failed stage');
    assert.match(render(result), new RegExp(`^Fresh install canary: FAIL at ${stage} \\(`));
  });
}

// A run that is not the planned one, whatever its exit status says.
const rejected = {
  checkout: {
    'no receipt': (_, summary) => { summary.receipts = []; },
    'a second receipt': (receipt, summary) => { summary.receipts.push(receipt); },
    'another outcome': (_, summary) => { summary.outcome = 'incomplete'; },
    'an incomplete run': (_, summary) => { summary.complete = false; },
    'a second planned job': (_, summary) => { summary.plannedJobs = 2; },
    'a skipped input': (_, summary) => { summary.skippedInputs = 1; },
    'an error beside the pass': (_, summary) => { summary.errors = 1; },
    'a receipt of another run': receipt => { receipt.runId = 'run-2'; },
    'a receipt for another spec': receipt => { receipt.spec = receipt.spec.replace('checkout', 'ordinary'); },
    'a receipt from another adapter': receipt => { receipt.adapter = 'playwright'; },
    'a failed receipt': receipt => { receipt.status = 'failed'; },
    'an unvalidated receipt': receipt => { receipt.validated = false; },
    'a failed process': receipt => { receipt.exitCode = 1; },
    'no executed test': receipt => { receipt.executedTests = 0; },
    'a skipped test': receipt => { receipt.skippedTests = 1; },
    'a counted failure': receipt => { receipt.failureCount = 1; },
    'a listed failure': receipt => { receipt.failures = [{}]; },
    'another test': receipt => { receipt.tests[0].title = 'other'; },
    'a second test': receipt => { receipt.tests.push(receipt.tests[0]); },
    'a missing assertion': receipt => { receipt.reportedAssertions = 1; },
  },
  ordinary: {
    'no executed test': receipt => { receipt.executedTests = 0; },
    'another test': receipt => { receipt.tests[0].title = 'other'; },
    'the SDK adapter': receipt => { receipt.adapter = 'playwright-sdk'; },
  },
  'business-failure': {
    'an incomplete outcome': (_, summary) => { summary.outcome = 'incomplete'; },
    'an errored job': (_, summary) => { summary.failed = 0; summary.errors = 1; },
    'a complete run': (_, summary) => { summary.complete = true; },
    'a timed-out receipt': receipt => { receipt.status = 'timed_out'; },
    'an unvalidated receipt': receipt => { receipt.validated = false; },
    'no failure': receipt => { receipt.failureCount = 0; },
    'a second failure': receipt => { receipt.failureCount = 2; receipt.failures.push(receipt.failures[0]); },
    'another spec': receipt => { receipt.spec = receipt.spec.replace('business-failure', 'checkout'); },
    'another test': receipt => { receipt.tests[0].title = receipt.failures[0].title = 'other'; },
    'a summary of another test': receipt => { receipt.failureSummary.tests[0].testId = 'b'.repeat(64); },
    'a setup failure': receipt => { receipt.tests[0].class = receipt.failures[0].class = receipt.failureSummary.tests[0].class = 'other'; receipt.failureSummary.tests[0].step = 'other'; delete receipt.reportedAssertions; },
    'a thrown error after the first assertion': receipt => { receipt.tests[0].class = receipt.failures[0].class = receipt.failureSummary.tests[0].class = 'other'; delete receipt.failureSummary.tests[0].step; receipt.failures[0].message = 'Error: x'; },
    'an earlier assertion': receipt => { delete receipt.reportedAssertions; },
    'a second failed step': receipt => { receipt.failureSummary.tests[0].failedSteps = 2; },
    'an assertion about something else': receipt => { receipt.failures[0].message = 'Expected: "Order confirmed: 1 item"\nReceived: "Cart: 1 item"'; },
    'no failure summary': receipt => { delete receipt.failureSummary; },
  },
};
for (const [spec, changes] of Object.entries(rejected)) {
  test(`rejects a ${spec} run that is not the planned one`, async t => {
    for (const [name, change] of Object.entries(changes)) {
      const {work, call} = fixture(t, changed(spec, change));
      const {ok, stage} = await canary({work, call});
      assert.deepEqual({ok, stage}, {ok: false, stage: `9l run ${spec}`}, name);
    }
  });
}
