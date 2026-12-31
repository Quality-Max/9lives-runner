const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const {canary, render} = require('./fresh-install-canary.cjs');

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
    if (args[0] === 'run') return receipt(args[1].includes('business-failure') ? 'failed' : 'passed');
    return {status: 0, stdout: ''};
  };
  return {work, calls, call};
}

function receipt(status, change = {}) {
  const passed = status === 'passed';
  return {status: passed ? 0 : 1, stdout: JSON.stringify({complete: passed, receipts: [{status, validated: true, executedTests: 1, failureCount: passed ? 0 : 1, ...change}]})};
}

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
  ['a passing exit without a receipt', '9l run checkout', line => line.startsWith('9l run tests/checkout') && {status: 0, stdout: '{"complete":true,"receipts":[]}'}],
  ['a receipt for no tests', '9l run ordinary', line => line.startsWith('9l run tests/ordinary') && receipt('passed', {executedTests: 0})],
  ['a business failure reported as passed', '9l run business-failure', line => line.includes('business-failure') && receipt('passed')],
  ['a business failure without a failed assertion', '9l run business-failure', line => line.includes('business-failure') && receipt('failed', {failureCount: 0})],
];
for (const [name, stage, override] of failures) {
  test(`fails on ${name} and stops there`, async t => {
    const {work, calls, call} = fixture(t, override);
    const result = await canary({work, call});
    assert.equal(result.ok, false);
    assert.equal(result.stage, stage);
    assert(override(calls.at(-1).line), 'nothing runs after the failed stage');
    assert.match(render(result), new RegExp(`^Fresh install canary: FAIL at ${stage} \\(`));
  });
}
