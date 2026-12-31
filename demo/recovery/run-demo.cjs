// The same declared faults against a healthy and a broken build, then the
// generated reproduction as an ordinary Playwright test against both.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {spawn, execFileSync} = require('node:child_process');
const {createApp} = require('./server.cjs');

const root = path.resolve(__dirname, '../..');
fs.mkdirSync(path.join(root, '.context'), {recursive: true});
// Inside the repository, so its Playwright and Chromium are found.
const work = fs.mkdtempSync(path.join(root, '.context/recovery-'));
const engine = path.join(work, process.platform === 'win32' ? '9l.exe' : '9l');
const children = new Set();

function run(command, args) {
  return new Promise((resolve, reject) => {
    const child = spawn(command, args, {cwd: work, stdio: ['ignore', 'pipe', 'ignore'], timeout: 180_000});
    children.add(child);
    let stdout = '';
    child.stdout.on('data', chunk => { stdout += chunk; });
    child.on('error', reject);
    child.on('close', code => { children.delete(child); resolve({code, stdout}); });
  });
}

async function serve(build, port = 0) {
  const server = createApp(build);
  await new Promise((resolve, reject) => server.once('error', reject).listen(port, '127.0.0.1', resolve));
  return {port: server.address().port, close: () => new Promise(resolve => { server.closeAllConnections(); server.close(resolve); })};
}

async function check(port, ...more) {
  const {code, stdout} = await run(engine, ['faults', `http://127.0.0.1:${port}`, '--scenarios', path.join(__dirname, 'recovery.json'),
    '--allow-private-network', '--format', 'json', '--timeout', '120s', ...more]);
  return {code, result: JSON.parse(stdout)};
}

const playwright = () => run(process.execPath, [require.resolve('@playwright/test/cli'), 'test', 'recovery.spec.ts', '--reporter=json', '--workers=2']);

async function main() {
  execFileSync('go', ['build', '-o', engine, './cmd/9l'], {cwd: root, stdio: 'ignore'});

  let app = await serve('healthy');
  const healthy = await check(app.port);
  await app.close();
  assert.equal(healthy.code, 0);
  assert.deepEqual(healthy.result.summary, {declared: 4, passed: 4, failed: 0, incomplete: 0});
  console.log('1/3 Healthy build: PASS, every fault reached a request and every expectation held.');

  app = await serve('broken');
  const {port} = app;
  const broken = await check(port, '--repro', 'recovery.spec.ts');
  assert.equal(broken.code, 1);
  assert.deepEqual(broken.result.summary, {declared: 4, passed: 0, failed: 4, incomplete: 0});
  for (const scenario of broken.result.scenarios) {
    assert.ok(scenario.requests.injected > 0);
    console.log(`    ${scenario.name}: ${scenario.reasons[0]}`);
  }
  console.log('2/3 Broken build: FAIL, with the unmet expectation of each scenario.');

  fs.writeFileSync(path.join(work, 'playwright.config.ts'), 'export default { testDir: ".", retries: 0 };\n');
  const failing = JSON.parse((await playwright()).stdout).stats;
  await app.close();
  assert.equal(failing.unexpected, 4);
  assert.equal(failing.expected, 0);
  app = await serve('healthy', port);
  const passing = JSON.parse((await playwright()).stdout).stats;
  await app.close();
  assert.equal(passing.expected, 4);
  assert.equal(passing.unexpected, 0);
  console.log('3/3 Generated Playwright reproduction: 4 tests fail on the broken build and pass on the healthy one.');
}

main().catch(error => {
  console.error('Recovery demo failed:', error instanceof assert.AssertionError ? error.message : error.code || error.name);
  process.exitCode = 1;
}).finally(() => {
  for (const child of children) child.kill();
  fs.rmSync(work, {recursive: true, force: true});
  setImmediate(() => process.exit());
});
