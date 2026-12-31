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
const checkout = text => `<button onclick="document.querySelector('[role=status]').textContent='${text}'">Place order</button><p role="status">Cart: 1 item</p>`;
const spec = (module, fixtures, text) => `import {test, expect} from '${module}';
test('checkout confirms one order', async ({${fixtures}}) => {
  await page.setContent(${JSON.stringify(checkout(text))});
  ${fixtures.includes('n9l') ? "await n9l.step('place order', async () => { await page.getByRole('button', {name: 'Place order'}).click(); });" : "await page.getByRole('button', {name: 'Place order'}).click();"}
  await expect(page.getByRole('status')).toHaveText('Order confirmed: 1 item', {timeout: 2000});
});
`;
const SPECS = {
  'checkout': {text: spec('@9l/playwright', 'page, n9l', 'Order confirmed: 1 item'), sdk: true, expected: 'passed'},
  'business-failure': {text: spec('@9l/playwright', 'page, n9l', 'Order missing'), sdk: true, expected: 'failed'},
  'ordinary': {text: spec('@playwright/test', 'page', 'Order confirmed: 1 item'), sdk: false, expected: 'passed'},
};

function run(command, args, {cwd, env}) {
  return new Promise(resolve => {
    execFile(command, args, {cwd, env, timeout: STAGE_TIMEOUT, killSignal: 'SIGKILL', maxBuffer: 4 << 20, encoding: 'utf8'},
      (error, stdout) => resolve({status: error ? (typeof error.code === 'number' ? error.code : null) : 0, stdout}));
  });
}

function checkRun(stdout, expected) {
  const summary = JSON.parse(stdout);
  assert.equal(summary.receipts.length, 1);
  const [receipt] = summary.receipts;
  assert.equal(receipt.status, expected);
  assert.equal(receipt.validated, true);
  assert.equal(receipt.executedTests, 1);
  assert.equal(summary.complete, expected === 'passed');
  if (expected === 'failed') assert(receipt.failureCount > 0);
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
    for (const [name, {sdk, expected}] of Object.entries(SPECS)) {
      checkRun(await step(`9l run ${name}`, cli, ['run', `tests/${name}.spec.ts`, ...(sdk ? ['--sdk'] : []), '--format', 'json', '--timeout', '60s', '--attempts', '1',
        '--receipt-dir', path.join(work, `receipts-${name}`)], expected === 'passed' ? 0 : 1), expected);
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
