const assert = require('node:assert/strict');
const {execFileSync, spawnSync} = require('node:child_process');
const fs = require('node:fs');
const http = require('node:http');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const {sweep, render, exitCode, readNpmAudit, readGovulncheck} = require('./dependency-sweep.cjs');

const audit = (findings, change = {}) => {
  const counts = {info: 0, low: 0, moderate: 0, high: 0, critical: 0, total: findings.length};
  for (const [, severity] of findings) counts[severity]++;
  return JSON.stringify({auditReportVersion: 2, vulnerabilities: Object.fromEntries(findings.map(([name, severity]) => [name, {name, severity}])), metadata: {vulnerabilities: counts}, ...change});
};
const messages = (...items) => items.map(item => `${JSON.stringify(item, null, 2)}\n`).join('');
const config = {config: {scanner_name: 'govulncheck', scan_level: 'symbol'}};
const finding = (osv, frame) => ({finding: {osv, trace: [frame]}});

function repository(t, files) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), '9l-sweep-test-'));
  t.after(() => fs.rmSync(root, {recursive: true, force: true}));
  for (const [name, text] of Object.entries(files)) {
    fs.mkdirSync(path.dirname(path.join(root, name)), {recursive: true});
    fs.writeFileSync(path.join(root, name), text);
  }
  execFileSync('git', ['init', '-q'], {cwd: root});
  execFileSync('git', ['add', '-A'], {cwd: root});
  return root;
}

test('npm audit separates findings from an audit that did not happen', () => {
  assert.deepEqual(readNpmAudit(0, audit([])), []);
  assert.deepEqual(readNpmAudit(1, audit([['left', 'high'], ['right', 'moderate']])).map(item => item.failing), [true, false]);
  for (const [status, stdout] of [
    [1, '{"message":"request failed","error":{"summary":"x"}}'],
    [1, ''],
    [0, '{}'],
    [null, audit([])],
    [1, audit([])],
    [0, audit([['left', 'high']])],
    [1, audit([['left', 'severe']])],
    [1, audit([['left', 'high']], {metadata: {vulnerabilities: {info: 0, low: 0, moderate: 0, high: 0, critical: 0}}})],
  ]) assert.throws(() => readNpmAudit(status, stdout), /npm audit/);
});

test('govulncheck fails on reachable code and reports the rest', () => {
  assert.deepEqual(readGovulncheck(0, messages(config, {progress: {message: 'x'}})), []);
  const found = readGovulncheck(0, messages(config,
    finding('GO-2026-0001', {module: 'm'}), finding('GO-2026-0001', {module: 'm', package: 'p', function: 'F'}),
    finding('GO-2026-0002', {module: 'm', package: 'p'})));
  assert.deepEqual(found.map(item => [item.id, item.failing]), [['GO-2026-0001', true], ['GO-2026-0002', false]]);
  for (const [status, stdout] of [
    [1, messages(config)],
    [null, messages(config)],
    [0, ''],
    [0, messages({config: {scan_level: 'module'}})],
    [0, messages(config).slice(0, -4)],
    [0, messages(config, {finding: {osv: 'GO-2026-0001', trace: []}})],
  ]) assert.throws(() => readGovulncheck(status, stdout), /govulncheck/);
});

test('covers every committed lockfile and each shipped Go system', async t => {
  const root = repository(t, {'package-lock.json': '{}', 'tools/a/package-lock.json': '{}', 'go.mod': 'module x\n'});
  fs.mkdirSync(path.join(root, 'untracked'));
  fs.writeFileSync(path.join(root, 'untracked/package-lock.json'), '{}');
  const systems = [];
  const runTool = async (command, args, {cwd, env}) => {
    if (command === 'npm') {
      assert(args.includes('--package-lock-only') && args.includes('--registry=https://registry.npmjs.org/'));
      return path.basename(cwd) === 'a' ? {status: 1, stdout: audit([['left', 'critical']])} : {status: 0, stdout: audit([])};
    }
    systems.push(env.GOOS);
    return {status: 0, stdout: messages(config)};
  };
  const results = await sweep({root, govulncheck: 'govulncheck', runTool});
  assert.deepEqual(results.map(result => result.target), ['package-lock.json', 'tools/a/package-lock.json', 'go.mod (linux)', 'go.mod (darwin)', 'go.mod (windows)']);
  assert.deepEqual(systems, ['linux', 'darwin', 'windows']);
  assert.equal(exitCode(results), 1);
  assert.match(render(results), /FAIL: left \(critical\) in tools\/a\/package-lock\.json/);
});

test('one unchecked target keeps the sweep incomplete, even beside findings', async t => {
  const root = repository(t, {'package-lock.json': '{}', 'go.mod': 'module x\n'});
  const runTool = async command => command === 'npm' ? {status: 1, stdout: audit([['left', 'high']])} : {status: 1, stdout: 'secret detail'};
  const results = await sweep({root, govulncheck: 'govulncheck', runTool});
  assert.equal(exitCode(results), 2);
  assert.match(render(results), /INCOMPLETE/);
  assert.doesNotMatch(render(results), /secret detail/);
});

test('a repository without lockfiles is incomplete, not clean', async t => {
  const root = repository(t, {'README.md': 'x'});
  const results = await sweep({root, govulncheck: 'govulncheck', runTool: async () => assert.fail('no target to check')});
  assert.equal(exitCode(results), 2);
  assert.equal(exitCode([]), 2);
});

test('the report is bounded and never repeats an unexpected name', () => {
  const findings = readNpmAudit(1, audit([['bad\n| name', 'low'], ...Array.from({length: 60}, (_, i) => [`p${i}`, 'high'])]));
  const report = render([{target: 'package-lock.json', state: 'checked', findings}]);
  assert.match(report, /21 more not listed/);
  assert.doesNotMatch(report, /bad/);
});

test('the command reports a missing scanner as incomplete', t => {
  const root = repository(t, {'go.mod': 'module x\n'});
  const {status, stdout} = spawnSync(process.execPath, [path.join(__dirname, 'dependency-sweep.cjs'), '--root', root, '--govulncheck', path.join(root, 'absent')], {encoding: 'utf8', env: {...process.env, GITHUB_STEP_SUMMARY: ''}});
  assert.equal(status, 2);
  assert.match(stdout, /not checked: govulncheck did not finish/);
  assert.equal(spawnSync(process.execPath, [path.join(__dirname, 'dependency-sweep.cjs')]).status, 2);
});

// The real npm client against a local advisory endpoint.
test('reads what npm audit really prints for a finding and for a failed request', {skip: process.platform === 'win32' && 'npm is not directly executable'}, async t => {
  let advisories = {};
  const server = http.createServer((request, response) => {
    request.resume().on('end', () => {
      if (!advisories) return response.writeHead(503).end();
      response.writeHead(200, {'content-type': 'application/json'});
      response.end(JSON.stringify(request.method === 'POST' ? advisories : {name: 'left', 'dist-tags': {latest: '1.0.0'}, versions: {'1.0.0': {name: 'left', version: '1.0.0'}}}));
    });
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  t.after(() => server.close());
  const registry = `http://127.0.0.1:${server.address().port}/`;
  const lock = {name: 'x', version: '1.0.0', lockfileVersion: 3, requires: true, packages: {
    '': {name: 'x', version: '1.0.0', dependencies: {left: '1.0.0'}},
    'node_modules/left': {version: '1.0.0', resolved: `${registry}left/-/left-1.0.0.tgz`, integrity: 'sha512-AA=='},
  }};
  const root = repository(t, {'package.json': '{"name":"x","version":"1.0.0","dependencies":{"left":"1.0.0"}}', 'package-lock.json': JSON.stringify(lock), '.npmrc': 'fetch-retries=0\n'});
  const lockResult = async () => (await sweep({root, registry, govulncheck: path.join(root, 'absent')})).find(result => result.target === 'package-lock.json');

  assert.deepEqual(await lockResult(), {target: 'package-lock.json', state: 'checked', findings: []});
  advisories = {left: [{id: 1, url: 'https://example.test/1', title: 'x', severity: 'high', vulnerable_versions: '<2.0.0', cwe: [], cvss: {score: 0, vectorString: null}}]};
  assert.deepEqual((await lockResult()).findings, [{id: 'left', severity: 'high', failing: true}]);
  advisories = null;
  assert.equal((await lockResult()).state, 'incomplete');
});
