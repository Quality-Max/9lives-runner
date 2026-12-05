// Qualify `9l confirm` with real Chromium. A throwaway Git repository holds
// an app with a buggy commit, a fixing commit and an unrelated commit; an
// untracked reproduction spec asserts the fixed behavior. Confirm must say
// confirmed across the fix, not-reproduced across the unrelated change, and
// confirmed again with the fix uncommitted in the working tree. CLI and MCP
// then compare variants against a loopback service owned by this smoke.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const http = require('node:http');
const {once} = require('node:events');
const {createInterface} = require('node:readline');
const os = require('node:os');
const path = require('node:path');
const {execFile, spawn, spawnSync} = require('node:child_process');

const root = path.resolve(__dirname, '..');
const work = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), '9lives-confirm-smoke-')));
const engine = path.join(work, process.platform === 'win32' ? '9l.exe' : '9l');
const repo = path.join(work, 'repo');
const receipts = path.join(work, 'receipts');
let stage = 'engine-build';

function runtimeEnv() {
  const env = {};
  for (const key of ['PATH', 'HOME', 'TMPDIR', 'TEMP', 'TMP', 'SystemRoot', 'USERPROFILE', 'LOCALAPPDATA', 'APPDATA', 'PLAYWRIGHT_BROWSERS_PATH']) {
    if (process.env[key] !== undefined) env[key] = process.env[key];
  }
  return env;
}

function invoke(command, args, cwd = root) {
  const result = spawnSync(command, args, {cwd, env: runtimeEnv(), encoding: 'utf8', timeout: 300000, maxBuffer: 4 << 20});
  assert(!result.error, 'owned invocation failed or timed out');
  return result;
}

function git(...args) {
  const result = invoke('git', ['-C', repo, '-c', 'user.name=9lives', '-c', 'user.email=9lives@example.invalid', '-c', 'commit.gpgsign=false', ...args]);
  assert.equal(result.status, 0, `git ${args[0]} failed`);
  return result.stdout.trim();
}

function write(relative, content) {
  const file = path.join(repo, relative);
  fs.mkdirSync(path.dirname(file), {recursive: true});
  fs.writeFileSync(file, content);
}

const buggy = 'export const count = (items: string[]) => items.length - 1;\n';
const fixedApp = 'export const count = (items: string[]) => items.length;\n';

function confirm(...args) {
  const result = invoke(engine, ['confirm', 'tests/repro.spec.ts', '--format', 'json', '--timeout', '60s', '--receipt-dir', receipts, ...args], repo);
  return {status: result.status, report: result.stdout ? JSON.parse(result.stdout) : undefined};
}

function receiptsValidated(report) {
  for (const runId of [report.unfixed.runId, report.fixed.runId]) {
    const result = invoke(engine, ['result', runId, '--receipt-dir', receipts]);
    assert.equal(result.status === 0 || result.status === 1, true);
    const [receipt] = JSON.parse(result.stdout).receipts;
    assert.equal(receipt.validated, true);
    assert.equal(receipt.executedTests, 1);
  }
}

async function confirmEnvironments() {
  const marker = 'synthetic-136-marker';
  const hits = [];
  const server = http.createServer((request, response) => {
    const broken = request.url === '/broken';
    hits.push(broken ? 'broken' : 'fixed');
    response.setHeader('content-type', 'text/html');
    response.end('<p role="status">Order confirmed: ' + (broken ? '1' : '2') + ' items</p>');
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  try {
    const base = `http://127.0.0.1:${server.address().port}`;
    const unfixed = {CONFIRM_SMOKE_URL: base + '/broken', CONFIRM_SMOKE_LABEL: marker};
    const fixed = {CONFIRM_SMOKE_URL: base + '/fixed', CONFIRM_SMOKE_LABEL: ''};
    const privateReceipts = path.join(work, 'variant-receipts');
    write('tests/variants.spec.ts', `import {test, expect} from '@9l/playwright';
test('the service confirms two items', async ({page}) => {
  console.error(process.env.CONFIRM_SMOKE_LABEL);
  await page.goto(process.env.CONFIRM_SMOKE_URL!);
  await expect(page.getByRole('status'), process.env.CONFIRM_SMOKE_LABEL).toHaveText('Order confirmed: 2 items', {timeout: 2000});
});
`);
    const unfixedPath = path.join(work, 'unfixed.json');
    const fixedPath = path.join(work, 'fixed.json');
    fs.writeFileSync(unfixedPath, JSON.stringify(unfixed), {mode: 0o600});
    fs.writeFileSync(fixedPath, JSON.stringify(fixed), {mode: 0o600});

    const cli = await new Promise((resolve, reject) => {
      execFile(engine, ['confirm', 'tests/variants.spec.ts', '--unfixed-env', unfixedPath, '--fixed-env', fixedPath,
        '--receipt-dir', privateReceipts, '--format', 'json'], {cwd: repo, env: runtimeEnv(), timeout: 150000}, (error, stdout, stderr) => {
        if (error) reject(new Error('variant CLI execution failed'));
        else resolve(stdout + '\n' + JSON.stringify({stderr}));
      });
    });
    const [reportLine] = cli.split('\n');
    const fromCLI = JSON.parse(reportLine);

    stage = 'compare variants over MCP';
    const child = spawn(engine, ['mcp', '--provider', 'none', '--allow-env', 'CONFIRM_SMOKE_URL', '--allow-env',
      'CONFIRM_SMOKE_LABEL', '--receipt-dir', privateReceipts], {cwd: repo, env: runtimeEnv(), stdio: ['pipe', 'pipe', 'pipe']});
    const closed = once(child, 'close');
    const lines = createInterface({input: child.stdout});
    let mcpStderr = '';
    child.stderr.setEncoding('utf8');
    child.stderr.on('data', chunk => {
      mcpStderr += chunk;
      if (mcpStderr.length > 64 * 1024) child.kill();
    });
    const timer = setTimeout(() => child.kill(), 150000);
    let response;
    try {
      await childMessage(child, lines, {id: 1, method: 'initialize', params: {protocolVersion: '2025-03-26', capabilities: {}, clientInfo: {name: 'confirm-smoke', version: '1'}}});
      child.stdin.write(JSON.stringify({jsonrpc: '2.0', method: 'notifications/initialized'}) + '\n');
      response = await childMessage(child, lines, {id: 2, method: 'tools/call',
        params: {name: 'confirm_finding', arguments: {spec: 'tests/variants.spec.ts', unfixed_env: unfixed, fixed_env: fixed}}});
    } finally {
      clearTimeout(timer);
      lines.close();
      child.stdin.end();
      await closed;
    }
    assert.equal(response.result?.isError, false);
    const fromMCP = JSON.parse(response.result.content[0].text).report;
    for (const report of [fromCLI, fromMCP]) {
      assert.equal(report.verdict, 'confirmed');
      assert.deepEqual([report.unfixed.ref, report.fixed.ref], ['working-tree', 'working-tree']);
      for (const side of [report.unfixed, report.fixed]) {
        assert.equal(side.executedTests, 1);
        assert.deepEqual(side.environment.passEnv.forwarded, ['CONFIRM_SMOKE_LABEL', 'CONFIRM_SMOKE_URL']);
        const stored = invoke(engine, ['result', side.runId, '--receipt-dir', privateReceipts]);
        const [receipt] = JSON.parse(stored.stdout).receipts;
        assert.equal(receipt.validated, true);
        assert.equal(receipt.executedTests, 1);
      }
    }
    assert.deepEqual(hits, ['broken', 'fixed', 'broken', 'fixed']);
    for (const output of [cli, JSON.stringify(response), mcpStderr]) {
      assert(!output.includes(marker) && !output.includes(base), 'tool output exposed a variant value');
    }
    for (const file of fs.readdirSync(privateReceipts, {recursive: true})) {
      const artifact = path.join(privateReceipts, file);
      if (fs.statSync(artifact).isFile()) {
        const bytes = fs.readFileSync(artifact);
        assert(!bytes.includes(marker) && !bytes.includes(base), 'saved evidence exposed a variant value');
      }
    }
    console.log('Confirm variants: CLI and MCP each confirmed against the owned loopback service in Chromium; four validated receipts, no variant values in tool output or receipts');
  } finally {
    server.close();
    await once(server, 'close');
  }
}

async function childMessage(child, lines, request) {
  const reply = once(lines, 'line');
  child.stdin.write(JSON.stringify({jsonrpc: '2.0', ...request}) + '\n');
  const [line] = await Promise.race([reply, once(lines, 'close').then(() => { throw new Error('MCP output closed early'); })]);
  const message = JSON.parse(line);
  assert.equal(message.id, request.id);
  return message;
}

async function main() {
  assert.equal(invoke('go', ['build', '-o', engine, './cmd/9l']).status, 0, 'engine build failed');
  stage = 'repository';
  const version = JSON.parse(fs.readFileSync(path.join(root, 'package.json'), 'utf8')).devDependencies['@playwright/test'];
  write('package.json', JSON.stringify({private: true, devDependencies: {'@playwright/test': version}}) + '\n');
  write('.gitignore', 'node_modules/\n');
  write('app/shop.ts', buggy);
  git('init', '--quiet');
  git('add', '.');
  git('commit', '--quiet', '-m', 'buggy');
  const c1 = git('rev-parse', 'HEAD');
  write('app/shop.ts', fixedApp);
  git('commit', '--quiet', '-am', 'fix');
  const c2 = git('rev-parse', 'HEAD');
  write('README.md', 'Unrelated change.\n');
  git('add', 'README.md');
  git('commit', '--quiet', '-m', 'docs');
  const c3 = git('rev-parse', 'HEAD');
  // The workspace's installed dependencies, including the built SDK.
  fs.symlinkSync(path.join(root, 'node_modules'), path.join(repo, 'node_modules'), 'junction');
  write('tests/repro.spec.ts', `import {test, expect} from '@9l/playwright';
import {count} from '../app/shop';

test('an order of two items confirms two items', async ({page}) => {
  await page.setContent('<p role="status">Order confirmed: ' + count(['Book', 'Pen']) + ' items</p>');
  await expect(page.getByRole('status')).toHaveText('Order confirmed: 2 items', {timeout: 2000});
});
`);

  stage = 'confirm across the fix';
  const fix = confirm('--unfixed', c1, '--fixed', c2, '--finding-id', 'smoke-1');
  assert.equal(fix.status, 0);
  assert.equal(fix.report.verdict, 'confirmed');
  assert.equal(fix.report.policy, 'confirm-v1');
  assert.equal(fix.report.unfixed.status, 'failed');
  assert.equal(fix.report.fixed.status, 'passed');
  assert.equal(fix.report.unfixed.spec, 'absent');
  assert.deepEqual(fix.report.tests.map(test => `${test.unfixed}/${test.fixed}:${test.result}`), ['assertion-failed/passed:confirmed']);
  receiptsValidated(fix.report);

  stage = 'unrelated change';
  const unrelated = confirm('--unfixed', c2, '--fixed', c3);
  assert.equal(unrelated.status, 1);
  assert.equal(unrelated.report.verdict, 'not-reproduced');
  receiptsValidated(unrelated.report);

  stage = 'fix in the working tree';
  git('checkout', '--quiet', c1);
  write('app/shop.ts', fixedApp);
  const uncommitted = confirm('--unfixed', 'HEAD');
  assert.equal(uncommitted.status, 0);
  assert.equal(uncommitted.report.verdict, 'confirmed');
  assert.equal(uncommitted.report.fixed.ref, 'working-tree');
  assert.equal(uncommitted.report.fixed.dirty, true);
  receiptsValidated(uncommitted.report);

  stage = 'compare variants with CLI';
  await confirmEnvironments();

  stage = 'cleanup';
  assert.equal((git('worktree', 'list', '--porcelain').match(/^worktree /gm) || []).length, 1, 'a revision checkout was left registered');
  assert(fs.existsSync(path.join(root, 'node_modules', '@playwright', 'test', 'package.json')), 'cleanup reached the installed dependencies');
  const saved = fs.readdirSync(path.join(receipts, 'confirmations'));
  assert.equal(saved.length, 3);
  console.log('Confirm: real Chromium; confirmed across the fix (assertion failed, then passed), not-reproduced across an unrelated commit, confirmed with the fix uncommitted; 6 validated receipts, no checkout left behind');
}

main().catch(error => {
  const kind = error instanceof assert.AssertionError ? 'assertion' : error instanceof SyntaxError ? 'invalid-json' : 'execution';
  console.error(`Confirm smoke failed: ${stage} (${kind})`);
  if (process.env.NINELIVES_SMOKE_DEBUG) console.error(error);
  process.exitCode = 1;
}).finally(() => {
  // Remove the dependency link first, so the removal below never follows it.
  try { fs.unlinkSync(path.join(repo, 'node_modules')); } catch {}
  fs.rmSync(work, {recursive: true, force: true});
});
