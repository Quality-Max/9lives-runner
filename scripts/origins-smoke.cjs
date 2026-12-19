const assert = require('node:assert/strict');
const {spawn, spawnSync} = require('node:child_process');
const {createHash} = require('node:crypto');
const {existsSync, readdirSync, readFileSync, writeFileSync, mkdirSync, mkdtempSync, rmSync} = require('node:fs');
const http = require('node:http');
const https = require('node:https');
const path = require('node:path');
const {tmpdir} = require('node:os');
const readline = require('node:readline');

const root = path.resolve(__dirname, '..');
const binary = path.resolve(process.argv[2] || path.join(root, '.context/9l-issue-115'));
const fixtureDir = 'testdata/sdk/origins';
const config = fixtureDir + '/playwright.config.ts';
const browserSpec = fixtureDir + '/browser.spec.ts';
const env = Object.fromEntries(['PATH', 'HOME', 'TMPDIR', 'PLAYWRIGHT_BROWSERS_PATH']
  .filter(key => process.env[key] !== undefined).map(key => [key, process.env[key]]));
const flags = ['--pass-env', 'ORIGIN_FIXTURE_MAIN,ORIGIN_FIXTURE_OTHER,ORIGIN_FIXTURE_BLOCK'];
let destination;
const hits = {main: [], other: [], tls: []};
const connections = {main: 0, other: 0, tls: 0};

function fixture(name, tls) {
  const server = tls ? https.createServer(tls) : http.createServer();
  server.on('request', (request, response) => {
    hits[name].push(request.url.split('?')[0]);
    response.setHeader('Access-Control-Allow-Origin', '*');
    if (request.url === '/redirect') {
      response.writeHead(302, {Location: destination + '/redirect-landing?synthetic-private-query'});
      response.end();
    } else if (request.url === '/redirect-chain') {
      response.writeHead(302, {Location: '/redirect'});
      response.end();
    } else if (request.url === '/https-redirect') {
      response.writeHead(302, {Location: destination.replace(/^http:/, 'https:') + '/redirect-landing'});
      response.end();
    } else if (request.url === '/post-redirect') {
      response.writeHead(307, {Location: destination + '/post-landing'});
      response.end();
    } else if (request.url === '/post-landing') {
      let body = '';
      request.on('data', chunk => { body += chunk; });
      request.on('end', () => response.end(request.method + ' ' + body));
    } else if (request.url === '/same-origin-redirect') {
      response.writeHead(302, {Location: '/redirect-same-landing'});
      response.end();
    } else if (request.url.startsWith('/variant/')) {
      response.setHeader('Content-Type', 'text/html');
      response.end('<p role="status">' + (request.url.endsWith('/fixed') ? '2' : '1') + '</p>');
    } else if (request.url === '/proof-endpoint') {
      response.setHeader('Content-Type', 'application/json');
      response.end(JSON.stringify({ok: true}));
    } else if (request.url === '/sw.js') {
      response.setHeader('Content-Type', 'text/javascript');
      response.end('self.addEventListener("install", () => self.skipWaiting());');
    } else {
      response.setHeader('Content-Type', 'text/html');
      response.end('fixture');
    }
  });
  const sockets = new Set();
  server.on('connection', socket => {
    connections[name]++;
    sockets.add(socket);
    socket.on('close', () => sockets.delete(socket));
  });
  server.on('upgrade', (request, socket) => {
    hits[name].push('/ws');
    const accept = createHash('sha1')
      .update(request.headers['sec-websocket-key'] + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest('base64');
    socket.write('HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n' +
      'Sec-WebSocket-Accept: ' + accept + '\r\n\r\n');
    socket.once('data', () => socket.end());
  });
  return {
    listen: () => new Promise(resolve => server.listen(0, '127.0.0.1',
      () => resolve((tls ? 'https' : 'http') + '://127.0.0.1:' + server.address().port))),
    close: () => { for (const socket of sockets) socket.destroy(); server.close(); },
  };
}

function launch(args, block) {
  return spawn(binary, args, {cwd: root, env: {...env, ORIGIN_FIXTURE_BLOCK: block ? 'yes' : 'no'},
    stdio: ['pipe', 'pipe', 'pipe'], timeout: 180_000});
}

function invoke(args, block) {
  return new Promise((resolve, reject) => {
    const child = launch(args, block);
    let output = '';
    let errors = '';
    child.stdin.end();
    child.stdout.on('data', data => { output += data; });
    child.stderr.on('data', data => { errors += data; });
    child.on('error', reject);
    child.on('close', code => resolve({code, output, errors}));
  });
}

function receipts(directory) {
  return readdirSync(directory, {recursive: true})
    .filter(name => path.basename(name) === 'receipt.json')
    .map(name => JSON.parse(readFileSync(path.join(directory, name), 'utf8')));
}

async function mcp(directory, policy, spec, block, options = {}) {
  const {tool = 'run_test', args = {}, approve, legacyOnly = false} = options;
  const child = launch(['mcp', '--provider', 'none', '--receipt-dir', directory, ...(legacyOnly ? [] : flags),
    ...policy, ...(approve ? ['--execution-approval=elicit'] : [])], block);
  let stderr = '';
  child.stderr.setEncoding('utf8');
  child.stderr.on('data', chunk => {
    stderr += chunk;
    if (stderr.length > 64 * 1024) child.kill();
  });
  const exit = new Promise((resolve, reject) => { child.once('close', resolve); child.once('error', reject); });
  const lines = readline.createInterface({input: child.stdout})[Symbol.asyncIterator]();
  const send = message => child.stdin.write(JSON.stringify({jsonrpc: '2.0', ...message}) + '\n');
  async function response(id) {
    for (;;) {
      const {value, done} = await lines.next();
      if (done) throw new Error('MCP closed before replying');
      const message = JSON.parse(value);
      if (message.id === id) return message.result;
      if (message.method === 'elicitation/create') {
        assert.ok(approve, 'unexpected approval prompt');
        const action = approve(message.params.message);
        send({id: message.id, result: {action, content: {approved: action === 'accept'}}});
      }
    }
  }
  try {
    send({id: 1, method: 'initialize', params: {protocolVersion: approve ? '2025-06-18' : '2024-11-05', capabilities: approve ? {elicitation: {}} : {}, clientInfo: {name: 'origin-smoke', version: '1'}}});
    assert.ok((await response(1)).serverInfo);
    send({method: 'notifications/initialized'});
    send({id: 2, method: 'tools/call', params: {name: tool, arguments: {spec, ...args}}});
    const result = await response(2);
    if (options.inspect) return result;
    assert.equal(result.isError, false, 'MCP tool returned an error');
    return JSON.parse(result.content[0].text);
  } finally {
    child.stdin.end();
    await exit;
    options.checkPrivate?.(stderr);
  }
}

async function main() {
  const context = path.join(root, '.context');
  mkdirSync(context, {recursive: true});
  const evidence = mkdtempSync(path.join(context, 'origins-smoke-'));
  const server = fixture('main');
  const other = fixture('other');
  try {
    const mainOrigin = await server.listen();
    destination = await other.listen();
    env.ORIGIN_FIXTURE_MAIN = mainOrigin;
    env.ORIGIN_FIXTURE_OTHER = destination;
    const mainSocket = mainOrigin.replace(/^http:/, 'ws:');
    const otherSocket = destination.replace(/^http:/, 'ws:');
    const policy = ['--allow-origin', mainOrigin, '--allow-origin', mainSocket];
    const cli = async (label, mode, spec, extra = [], block = false) => {
      const directory = path.join(evidence, label);
      const result = await invoke([mode, spec, '--config', config, '--receipt-dir', directory, ...flags, ...extra], block);
      assert.equal(result.code, 0, label + ': ' + (result.errors || result.output).slice(0, 1000));
      return {directory, receipt: receipts(directory)[0]};
    };
    const seen = await cli('observed', 'run', browserSpec, ['--sdk']);
    const [observed] = seen.receipt.browserOrigins;
    assert.equal(observed.blocked, false);
    for (const origin of [mainOrigin, destination, mainSocket, otherSocket]) {
      assert.ok(observed.origins.some(entry => entry.origin === origin && entry.count > 0), 'missing observed origin');
    }
    assert.ok(hits.main.includes('/sw.js'));
    hits.main.length = hits.other.length = 0;
    const checked = await cli('enforced', 'run', browserSpec, ['--sdk', ...policy], true);
    assertPolicy(checked.receipt);
    assert.ok(hits.main.includes('/ws'));
    assert.equal(hits.main.includes('/sw.js'), false);
    assert.deepEqual(hits.other, []);

    const redirectSpec = fixtureDir + '/redirect.spec.ts';
    const priorConnections = connections.other;
    const redirect = await cli('redirect-blocked', 'run', redirectSpec, ['--sdk', ...policy], true);
    assert.deepEqual(hits.other, []);
    assert.ok(hits.main.includes('/redirect-same-landing'));
    assert.equal(connections.other, priorConnections);
    for (const origin of [destination, destination.replace(/^http:/, 'https:')]) {
      assert.ok(redirect.receipt.browserOrigins[0].origins.some(entry => entry.origin === origin && entry.blocked > 0));
    }
    const listedRedirect = await cli('redirect-listed', 'run', redirectSpec, ['--sdk', ...policy, '--allow-origin', destination]);
    assert.ok(hits.other.includes('/redirect-landing'));
    assert.ok(hits.other.includes('/post-landing'));
    assert.equal(listedRedirect.receipt.browserOrigins[0].blocked, false);

    const proof = await cli('proof', 'prove', fixtureDir + '/prove.spec.ts', ['--faults', 'http-500,empty-json', ...policy]);
    const proofDir = path.join(proof.directory, 'proofs');
    const [report] = readdirSync(proofDir).map(file => JSON.parse(readFileSync(path.join(proofDir, file), 'utf8')));
    assert.equal(report.complete, true);
    assert.ok(report.faults.some(fault => fault.kind === 'http-500' && fault.result === 'caught' && fault.applied > 0));
    assert.ok(report.faults.some(fault => fault.kind === 'empty-json' && fault.result === 'caught' && fault.applied > 0));
    const plain = await cli('plain', 'run', browserSpec);
    assert.equal(plain.receipt.browserOrigins, undefined);

    const mcpReceipt = await mcp(path.join(evidence, 'mcp'), policy, browserSpec, true);
    assertPolicy(mcpReceipt);
    assert.equal(mcpReceipt.status, 'passed');
    const ordinarySpec = 'testdata/sdk/tests/nested/config.spec.ts';
    const mcpPlain = await mcp(path.join(evidence, 'mcp-plain'), [], ordinarySpec, false, {legacyOnly: true});
    assert.equal(mcpPlain.status, 'passed');
    assert.equal(mcpPlain.browserOrigins, undefined);
    assert.equal(mcpPlain.approval, undefined); // a call nobody approved carries none; its receipt says legacy
    await approvedComposition(evidence, policy, mainOrigin);
    await secureOrigins(evidence);
    const uninstrumented = await mcp(path.join(evidence, 'mcp-uninstrumented'), policy, ordinarySpec, true);
    assert.equal(uninstrumented.status, 'incomplete');
    assert.equal(uninstrumented.browserOrigins, undefined);

    const result = await invoke(['result', checked.receipt.runId, '--receipt-dir', checked.directory, '--format', 'text']);
    assert.equal(result.code, 0);
    assert.match(result.output, /browser origins.*\[blocked\]/);

    const rejected = await invoke(['run', browserSpec, ...policy]);
    assert.notEqual(rejected.code, 0);
    assert.match(rejected.errors, /requires --sdk/);
    const privateURL = await invoke(['run', browserSpec, '--sdk', '--allow-origin', mainOrigin + '/synthetic-private-path']);
    assert.notEqual(privateURL.code, 0);
    assert.doesNotMatch(privateURL.errors, /synthetic-private-path/);
    for (const {receipt} of [seen, checked, redirect, listedRedirect]) {
      assert.ok(!/private|canary|storageState/.test(JSON.stringify(receipt.browserOrigins)));
      const frames = readFileSync(receipt.evidence.stdoutPath, 'utf8').trimEnd().split('\n')
        .map(line => JSON.parse(line)).filter(frame => frame.type === 'test_origins');
      assert.equal(frames.length, receipt.browserOrigins.length);
      assert.ok(!/private|canary|storageState/.test(JSON.stringify(frames)));
    }
    console.log('Chromium origin observation, routing, redirect enforcement, prove, MCP and ordinary path passed.');
    console.log(path.relative(root, evidence));

    function assertPolicy(receipt) {
      const [summary] = receipt.browserOrigins;
      assert.equal(summary.blocked, true);
      assert.equal(summary.truncated, false);
      for (const origin of [destination, otherSocket]) {
        assert.ok(summary.origins.some(entry => entry.origin === origin && entry.blocked === 1), 'missing blocked origin');
      }
    }
  } finally {
    server.close();
    other.close();
  }
}

async function approvedComposition(evidence, policy, mainOrigin) {
  const project = path.join(evidence, 'approval-project');
  mkdirSync(project);
  const marker = path.join(project, 'starts');
  const configPath = path.join(project, 'playwright.config.ts');
  const configSource = readFileSync(path.join(root, config), 'utf8');
  writeFileSync(configPath, `import {appendFileSync} from 'node:fs';
appendFileSync(${JSON.stringify(marker)}, 'start\\n');
${configSource}`);
  const redirect = path.join(project, 'redirect.spec.ts');
  const redirectSource = readFileSync(path.join(root, fixtureDir, 'redirect.spec.ts'), 'utf8');
  writeFileSync(redirect, redirectSource);
  const variants = path.join(project, 'variants.spec.ts');
  writeFileSync(variants, `import {test, expect} from '@9l/playwright';
test('the checkout confirms two items', async ({page}) => {
  console.error(process.env.APPROVAL_LABEL);
  await page.goto(process.env.APPROVAL_URL!);
  const connected = await page.evaluate(async url => {
    try { await fetch(url, {mode: 'no-cors'}); return true; }
    catch { return false; }
  }, ${JSON.stringify(destination)});
  expect(connected).toBe(false);
  await expect(page.getByRole('status'), process.env.APPROVAL_LABEL).toHaveText('2', {timeout: 1000});
});
`);
  const unfixed = {APPROVAL_URL: mainOrigin + '/variant/unfixed', APPROVAL_LABEL: 'private-unfixed-canary'};
  const fixed = {APPROVAL_URL: mainOrigin + '/variant/fixed', APPROVAL_LABEL: 'private-fixed-canary'};
  const privateValues = [...Object.values(unfixed), ...Object.values(fixed), 'synthetic-private-query'];
  function checkPrivate(text) {
    for (const value of privateValues) assert.ok(!text.includes(value), 'evidence disclosed a fixture value');
  }
  const startup = [...policy, '--allow-env', 'APPROVAL_URL,APPROVAL_LABEL'];
  const directory = label => path.join(evidence, 'approval-' + label);
  const launches = () => existsSync(marker) ? readFileSync(marker, 'utf8').trim().split('\n').length : 0;
  let digest;
  function verifyPrompt(prompt, names, count) {
    checkPrivate(prompt);
    assert.equal((prompt.match(/adapter: playwright-sdk/g) || []).length, count);
    for (const name of names) assert.ok(prompt.includes(name), 'prompt omitted a forwarded name');
    for (const origin of policy.filter(arg => arg !== '--allow-origin')) {
      assert.ok(prompt.includes(origin), 'prompt omitted an allowed browser origin');
    }
    digest = /SHA-256: ([0-9a-f]{64})$/.exec(prompt)?.[1];
    assert.ok(digest, 'prompt omitted the approval digest');
  }
  const call = (label, approve, extra = {}) => mcp(directory(label), startup, redirect, true,
    {args: {env: {ORIGIN_FIXTURE_MAIN: mainOrigin}}, approve, checkPrivate, ...extra});
  // Override an explicitly forwarded wrong default. A passing first
  // navigation proves the execution used the resolved call value.
  const baseline = env.ORIGIN_FIXTURE_MAIN;
  env.ORIGIN_FIXTURE_MAIN = destination;
  const priorConnections = connections.other;
  try {
    const declined = await call('declined', prompt => {
      verifyPrompt(prompt, ['ORIGIN_FIXTURE_MAIN'], 1);
      return 'decline';
    }, {inspect: true});
    assert.ok(declined.isError && /declined/.test(declined.content[0].text));
    assert.equal(launches(), 0, 'declined execution launched Playwright');
    const drift = await call('drift', prompt => {
      verifyPrompt(prompt, ['ORIGIN_FIXTURE_MAIN'], 1);
      writeFileSync(redirect, redirectSource + '\n// changed after approval prompt\n');
      return 'accept';
    }, {inspect: true});
    assert.match(drift.content[0].text, /digest mismatch/);
    assert.equal(launches(), 0, 'changed execution launched Playwright');
    writeFileSync(redirect, redirectSource);

    const passed = await call('passed', prompt => {
      verifyPrompt(prompt, ['ORIGIN_FIXTURE_MAIN'], 1);
      return 'accept';
    });
    checkPrivate(JSON.stringify(passed));
    assert.equal(passed.status, 'passed');
    assert.equal(passed.approval.digest, digest);
    assert.ok(launches() > 0);
    const [summary] = passed.browserOrigins;
    assert.ok(summary.origins.some(entry => entry.origin === mainOrigin && entry.count > 0));
    for (const origin of [destination, destination.replace(/^http:/, 'https:')]) {
      assert.ok(summary.origins.some(entry => entry.origin === origin && entry.blocked > 0));
    }
    assert.equal(connections.other, priorConnections, 'unlisted redirect connected upstream');
  } finally {
    env.ORIGIN_FIXTURE_MAIN = baseline;
  }

  const before = launches();
  const comparison = await mcp(directory('confirm'), startup, variants, false, {
    tool: 'confirm_finding', args: {unfixed_env: unfixed, fixed_env: fixed}, checkPrivate,
    approve(prompt) {
      verifyPrompt(prompt, ['APPROVAL_URL', 'APPROVAL_LABEL'], 2);
      assert.equal(launches(), before, 'a variant launched before pair approval');
      return 'accept';
    },
  });
  const {report} = comparison;
  checkPrivate(JSON.stringify(comparison));
  assert.equal(report.verdict, 'confirmed');
  assert.equal(report.approval.digest, digest);
  assert.deepEqual([report.unfixed.status, report.fixed.status], ['failed', 'passed']);
  assert.notEqual(report.unfixed.environment.digest, report.fixed.environment.digest);
  for (const side of [report.unfixed, report.fixed]) {
    assert.equal(side.executedTests, 1);
    assert.ok(['APPROVAL_URL', 'APPROVAL_LABEL'].every(name => side.environment.passEnv.forwarded.includes(name)));
  }
  assert.deepEqual(hits.main.filter(hit => hit.startsWith('/variant/')), ['/variant/unfixed', '/variant/fixed']);
  assert.equal(connections.other, priorConnections, 'private variant connected to an unlisted origin');
  const pair = receipts(directory('confirm'));
  assert.equal(pair.length, 2);
  for (const receipt of pair) {
    assert.equal(receipt.validated, true);
    assert.equal(receipt.approval.digest, digest);
    assert.equal(receipt.browserOrigins, undefined);
  }
  for (const label of ['declined', 'drift', 'passed', 'confirm']) {
    const dir = directory(label);
    if (!existsSync(dir)) continue;
    for (const name of readdirSync(dir, {recursive: true})) {
      if (/\.(json|txt|ndjson|jsonl|log)$/.test(name)) {
        const text = readFileSync(path.join(dir, name), 'utf8');
        checkPrivate(text);
        if (label === 'confirm') {
          assert.ok(!text.includes(mainOrigin) && !text.includes(destination), 'private receipt disclosed an observed origin');
        }
      }
    }
  }
  console.log('MCP approval, frozen override, two private variants, and blocked/observed redirects passed.');
}

async function secureOrigins(evidence) {
  // Trust a freshly generated local certificate only in this test context.
  const certDir = mkdtempSync(path.join(tmpdir(), '9lives-origin-tls-'));
  let server;
  try {
    const key = path.join(certDir, 'key.pem');
    const cert = path.join(certDir, 'cert.pem');
    const generated = spawnSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes',
      '-keyout', key, '-out', cert, '-days', '1', '-subj', '/CN=127.0.0.1'],
    {env, stdio: 'ignore', timeout: 10_000});
    assert.equal(generated.status, 0, 'could not generate loopback certificate');
    server = fixture('tls', {key: readFileSync(key), cert: readFileSync(cert)});
  } finally {
    rmSync(certDir, {recursive: true, force: true});
  }
  try {
    const origin = await server.listen();
    const socketOrigin = origin.replace(/^https:/, 'wss:');
    const spec = path.join(evidence, 'approval-project', 'secure.spec.ts');
    writeFileSync(spec, `import {test, expect} from '@9l/playwright';
test.use({ignoreHTTPSErrors: true});
test('opens approved HTTPS and WSS', async ({page}) => {
  await page.goto(${JSON.stringify(origin)});
  await expect(page.locator('body')).toHaveText('fixture');
  expect(await page.evaluate(url => new Promise(resolve => {
    const socket = new WebSocket(url);
    socket.onopen = () => { resolve(true); socket.close(); };
    socket.onerror = () => resolve(false);
  }), ${JSON.stringify(socketOrigin + '/private-socket?canary')})).toBe(true);
});
`);
    const receipt = await mcp(path.join(evidence, 'secure'), ['--allow-origin', origin, '--allow-origin', socketOrigin], spec, false);
    assert.equal(receipt.status, 'passed');
    assert.ok(hits.tls.includes('/ws') && hits.tls.includes('/'));
    const [summary] = receipt.browserOrigins;
    assert.equal(summary.blocked, false);
    for (const target of [origin, socketOrigin]) {
      assert.ok(summary.origins.some(entry => entry.origin === target && entry.count > 0));
    }
    assert.ok(!JSON.stringify(summary).includes('canary'));
    console.log('Allowed loopback HTTPS and WSS passed.');
  } finally {
    server.close();
  }
}

main().catch(error => {
  console.error('Origin smoke failed at ' + (error.stack?.split('\n').find(line => line.includes('origins-smoke.cjs:')) || error.name));
  process.exitCode = 1;
});
