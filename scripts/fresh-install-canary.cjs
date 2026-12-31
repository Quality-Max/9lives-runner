// Install what npm and GitHub serve today, as a new user would, and run it.
//
//   node scripts/fresh-install-canary.cjs [--with-deps]
//
// It uses the published CLI and SDK with the newest Playwright and that
// release's Chromium, in an empty project without a lockfile. Each stage runs
// once: a retry would hide the breakage this looks for. Failures name the
// stage only; package manager and test output is never printed.
const assert = require('node:assert/strict');
const {execFile} = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const PACKAGES = ['@9l/playwright', '@playwright/test'];
const STAGE_TIMEOUT = 180_000;
const CONFIRMED = 'Order confirmed: 1 item';
const LOST = 'Order missing';
const spec = ({module, fixtures, title, result, step}) => `import {test, expect} from '${module}';
test('${title}', async ({${fixtures}}) => {
  await page.setContent(${JSON.stringify(`<button onclick="document.querySelector('[role=status]').textContent='${result}'">Place order</button><p role="status">Cart: 1 item</p>`)});
  await expect(page.getByRole('status')).toHaveText('Cart: 1 item', {timeout: 2000});
  ${step("await page.getByRole('button', {name: 'Place order'}).click();")}
  await expect(page.getByRole('status')).toHaveText('${CONFIRMED}', {timeout: 2000});
});
`;
const sdk = {module: '@9l/playwright', fixtures: 'page, n9l', step: click => `await n9l.step('place order', async () => { ${click} });`};
const plain = {module: '@playwright/test', fixtures: 'page', step: click => click};
// Each spec holds one test, and its title names it in the receipt. The seeded
// failure first passes an assertion and then fails the one about the order.
const SPECS = {
  'checkout': {title: 'checkout confirms one order', adapter: 'playwright-sdk', expected: 'passed'},
  'business-failure': {title: 'checkout loses the order', adapter: 'playwright-sdk', expected: 'failed'},
  'ordinary': {title: 'ordinary checkout confirms one order', adapter: 'playwright', expected: 'passed'},
};
for (const item of Object.values(SPECS)) {
  item.text = spec({...(item.adapter === 'playwright' ? plain : sdk), title: item.title, result: item.expected === 'passed' ? CONFIRMED : LOST});
}

function run(command, args, {cwd, env}) {
  return new Promise(resolve => {
    execFile(command, args, {cwd, env, timeout: STAGE_TIMEOUT, killSignal: 'SIGKILL', maxBuffer: 4 << 20, encoding: 'utf8'},
      (error, stdout) => resolve({status: error ? (typeof error.code === 'number' ? error.code : null) : 0, stdout}));
  });
}

// Accept a run only when its outcome, counts and one receipt all describe the
// planned test. A failure must be the seeded one: a missing browser, a broken
// hook or a thrown error also yields a validated failed receipt.
function checkRun(stdout, {file, title, adapter, expected}) {
  const summary = JSON.parse(stdout);
  const passed = expected === 'passed';
  assert.equal(summary.version, 2);
  assert.equal(summary.outcome, expected);
  assert.equal(summary.complete, passed);
  assert.deepEqual([summary.plannedJobs, summary.skippedInputs, summary.passed, summary.failed, summary.canceled, summary.timedOut, summary.errors],
    [1, 0, passed ? 1 : 0, passed ? 0 : 1, 0, 0, 0]);
  assert.equal(summary.receipts.length, 1);
  const [receipt] = summary.receipts;
  assert(summary.runId && receipt.runId === summary.runId);
  assert.equal(fs.realpathSync(receipt.spec), fs.realpathSync(file));
  assert.equal(receipt.adapter, adapter);
  assert.equal(receipt.attempt, 1);
  assert.equal(receipt.status, expected);
  assert.equal(receipt.exitCode, passed ? 0 : 1);
  assert.equal(receipt.executed, true);
  assert.equal(receipt.validated, true);
  assert.deepEqual([receipt.executedTests, receipt.skippedTests, receipt.failureCount], [1, 0, passed ? 0 : 1]);
  assert.equal(receipt.tests.length, 1);
  const [test] = receipt.tests;
  assert.equal(test.title, title);
  assert.equal(test.status, expected);
  // The engine counts passed assertion steps, which only the SDK reports.
  if (adapter === 'playwright-sdk') assert.equal(receipt.reportedAssertions, passed ? 2 : 1);
  if (passed) {
    assert.equal(test.class, undefined);
    assert.equal(receipt.failures, undefined);
    assert.equal(receipt.failureSummary, undefined);
    return;
  }
  assert.equal(test.class, 'assertion');
  assert.equal(receipt.failureSummary.stop, 'test_failed');
  assert.equal(receipt.failureSummary.failedTests, 1);
  assert.deepEqual(receipt.failureSummary.tests, [{testId: test.testId, class: 'assertion', status: 'failed', step: 'assertion', failedSteps: 1, attempts: 1}]);
  assert.match(test.testId, /^[a-f0-9]{64}$/);
  assert.equal(receipt.failures.length, 1);
  const [failure] = receipt.failures;
  assert.deepEqual([failure.title, failure.class, failure.status, failure.expectedStatus], [title, 'assertion', 'failed', 'passed']);
  assert(failure.message.includes(CONFIRMED) && failure.message.includes(LOST), 'the failed assertion compares the seeded values');
}

// Returns {ok, stage, versions}; stage names where a failed canary stopped.
async function canary({work, withDeps = false, call = run}) {
  const consumer = path.join(work, 'consumer');
  const bin = path.join(work, 'bin');
  const env = {...process.env, NINELIVES_INSTALL_DIR: bin, NINELIVES_VERSION: '', npm_config_cache: path.join(work, 'npm-cache'), npm_config_fetch_retries: '2'};
  const versions = {};
  let stage;
  const step = async (name, command, args, accepted = 0) => {
    stage = name;
    const {status, stdout} = await call(command, args, {cwd: consumer, env});
    assert.equal(status, accepted);
    return stdout;
  };
  try {
    fs.mkdirSync(path.join(consumer, 'tests'), {recursive: true});
    fs.writeFileSync(path.join(consumer, 'package.json'), JSON.stringify({name: 'fresh-install-canary', private: true}));
    fs.writeFileSync(path.join(consumer, 'playwright.config.ts'), "import {defineConfig} from '@playwright/test';\nexport default defineConfig({testDir: './tests', workers: 1, retries: 0, timeout: 15000, use: {headless: true}});\n");
    for (const [name, {text}] of Object.entries(SPECS)) fs.writeFileSync(path.join(consumer, `tests/${name}.spec.ts`), text);

    await step('CLI install', 'sh', [path.resolve(__dirname, '../install/9l.run.sh')]);
    const cli = path.join(bin, '9l');
    versions['9l'] = /^9l (\d+\.\d+\.\d+) \(Go runner\)\s*$/.exec(await step('CLI version', cli, ['--version']))[1];
    await step('package install', 'npm', ['install', '--save-dev', '--ignore-scripts', '--no-audit', '--no-fund', ...PACKAGES.map(name => `${name}@latest`)]);
    for (const name of PACKAGES) {
      const {version} = JSON.parse(fs.readFileSync(path.join(consumer, 'node_modules', name, 'package.json'), 'utf8'));
      assert.match(version, /^\d+\.\d+\.\d+$/);
      versions[name] = version;
    }
    const playwright = path.join(consumer, 'node_modules/@playwright/test/cli.js');
    await step('Chromium install', process.execPath, [playwright, 'install', ...(withDeps ? ['--with-deps'] : []), 'chromium']);
    // Plain Playwright first, so an upstream failure is told apart from ours.
    await step('Playwright without 9l', process.execPath, [playwright, 'test', 'tests/ordinary.spec.ts', '--reporter=line']);
    for (const [name, item] of Object.entries(SPECS)) {
      const stdout = await step(`9l run ${name}`, cli, ['run', `tests/${name}.spec.ts`, ...(item.adapter === 'playwright-sdk' ? ['--sdk', '--failure-details'] : []),
        '--format', 'json', '--timeout', '60s', '--attempts', '1', '--receipt-dir', path.join(work, `receipts-${name}`)], item.expected === 'passed' ? 0 : 1);
      checkRun(stdout, {...item, file: path.join(consumer, `tests/${name}.spec.ts`)});
    }
    return {ok: true, stage: null, versions};
  } catch {
    return {ok: false, stage, versions};
  }
}

function render({ok, stage, versions}) {
  const found = Object.entries(versions).map(([name, version]) => `${name} ${version}`).join(', ') || 'none resolved';
  return `Fresh install canary: ${ok ? 'PASS' : `FAIL at ${stage}`} (${found})\n`;
}

module.exports = {canary, render, SPECS};

if (require.main === module) {
  const args = process.argv.slice(2);
  if (args.some(arg => arg !== '--with-deps')) {
    console.error('usage: fresh-install-canary.cjs [--with-deps]');
    process.exitCode = 2;
  } else {
    const work = fs.mkdtempSync(path.join(os.tmpdir(), '9l-fresh-install-'));
    canary({work, withDeps: args.length > 0}).then(result => {
      const report = render(result);
      process.stdout.write(report);
      if (process.env.GITHUB_STEP_SUMMARY) fs.appendFileSync(process.env.GITHUB_STEP_SUMMARY, report);
      if (!result.ok) process.exitCode = 1;
    }).finally(() => fs.rmSync(work, {recursive: true, force: true}));
  }
}
