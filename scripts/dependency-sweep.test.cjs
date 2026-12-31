const assert = require('node:assert/strict');
const {execFileSync, spawnSync} = require('node:child_process');
const fs = require('node:fs');
const http = require('node:http');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const {sweep, render, exitCode, label, readNpmAudit, readGovulncheck, MAX_TARGETS} = require('./dependency-sweep.cjs');

// What npm and govulncheck print, cut to the fields the sweep reads.
const vulnerability = (name, severity) => ({name, severity, isDirect: true, via: [{title: 'x', severity}], effects: [], range: '*', nodes: [`node_modules/${name}`]});
const auditReport = (findings, packages = 3) => {
  const counts = {info: 0, low: 0, moderate: 0, high: 0, critical: 0, total: findings.length};
  for (const [, severity] of findings) counts[severity]++;
  return {auditReportVersion: 2, vulnerabilities: Object.fromEntries(findings.map(([name, severity]) => [name, vulnerability(name, severity)])),
    metadata: {vulnerabilities: counts, dependencies: {prod: packages, total: packages}}};
};
const audit = (findings, packages) => JSON.stringify(auditReport(findings, packages));
const lockfile = names => JSON.stringify({lockfileVersion: 3, packages: {'': {name: 'x'}, ...Object.fromEntries(names.map(name => [`node_modules/${name}`, {version: '1.0.0'}]))}});
const LOCK = lockfile(['a', 'b', 'c']);

const messages = (...items) => items.map(item => `${JSON.stringify(item, null, 2)}\n`).join('');
const configuration = {protocol_version: 'v1.0.0', scanner_name: 'govulncheck', scanner_version: 'v1.11.0', db: 'https://vuln.go.dev',
  db_last_modified: '2026-01-01T00:00:00Z', go_version: 'go1.27.3', scan_level: 'symbol', scan_mode: 'source'};
const inventory = {go_version: 'go1.27.3', modules: [{path: 'example.test/m'}], roots: ['example.test/m/cmd']};
const config = {config: configuration};
const SBOM = {SBOM: inventory};
const osv = id => ({osv: {id}});
const finding = (id, ...trace) => ({finding: {osv: id, trace}});
const CLEAN = messages(config, SBOM);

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
  assert.deepEqual(readNpmAudit(0, audit([]), 3), []);
  assert.deepEqual(readNpmAudit(1, audit([['@scope/left', 'high'], ['right', 'moderate']]), 3).map(item => [item.id, item.failing]), [['@scope/left', true], ['right', false]]);
  const changed = (findings, change) => { const report = auditReport(findings); change(report); return JSON.stringify(report); };
  const counts = (findings, change) => changed(findings, report => Object.assign(report.metadata.vulnerabilities, change));
  const item = change => changed([['left', 'high']], report => change(report.vulnerabilities));
  const cases = {
    'a request error': [1, '{"message":"request failed","error":{"summary":"x"}}'],
    'an error beside a clean report': [0, changed([], report => { report.error = null; })],
    'no output': [1, ''],
    'an empty object': [0, '{}'],
    'an array': [0, '[]'],
    'null': [0, 'null'],
    'a killed process': [null, audit([])],
    'findings exit without findings': [1, audit([])],
    'clean exit with findings': [0, audit([['left', 'high']])],
    'a total without findings': [0, counts([], {total: 1})],
    'a total without findings and exit 1': [1, counts([], {total: 1})],
    'a total below the findings': [1, counts([['left', 'high']], {total: 0})],
    'no total': [0, counts([], {total: undefined})],
    'a text count': [0, counts([], {high: '0'})],
    'a negative count': [0, counts([], {high: -1})],
    'a count under another severity': [1, counts([['left', 'high']], {high: 0, low: 1})],
    'an unknown severity count': [0, counts([], {severe: 0})],
    'counts in an array': [0, changed([], report => { report.metadata.vulnerabilities = []; })],
    'findings in an array': [0, changed([], report => { report.vulnerabilities = []; })],
    'an unknown severity': [1, item(all => { all.left.severity = 'severe'; })],
    'a finding that is no record': [1, item(all => { all.left = 'high'; })],
    'a null finding': [1, item(all => { all.left = null; })],
    'a finding under another name': [1, item(all => { all.left.name = 'right'; })],
    'a finding without a cause': [1, item(all => { all.left.via = []; })],
    'a finding without a location': [1, item(all => { delete all.left.nodes; })],
    'a name that is no package': [1, audit([['bad\n| name', 'high']])],
    'fewer packages than the lockfile': [0, audit([], 2)],
    'no package total': [0, changed([], report => { delete report.metadata.dependencies; })],
  };
  for (const [name, [status, stdout]] of Object.entries(cases)) assert.throws(() => readNpmAudit(status, stdout, 3), /^Error: npm audit /, name);
});

const inModule = {module: 'example.test/v', version: 'v1.0.0'};
const inPackage = {...inModule, package: 'example.test/v/p'};
const inSymbol = {...inPackage, function: 'F', receiver: '*T', position: {filename: 'p.go', line: 1}};
const caller = {module: 'example.test/m', package: 'example.test/m/cmd', function: 'main'};

test('govulncheck fails on reachable code and reports the rest', () => {
  assert.deepEqual(readGovulncheck(0, CLEAN), []);
  assert.deepEqual(readGovulncheck(0, messages(config, SBOM, {progress: {message: 'x'}}, osv('GO-2026-0003'))), [], 'an advisory for an unaffected version');
  const found = readGovulncheck(0, messages(config, SBOM, osv('GO-2026-0001'), osv('GO-2026-0002'),
    finding('GO-2026-0001', inModule), finding('GO-2026-0001', inPackage), finding('GO-2026-0001', inSymbol, caller),
    finding('GO-2026-0002', inModule), finding('GO-2026-0002', inPackage)));
  assert.deepEqual(found.map(item => [item.id, item.failing]), [['GO-2026-0001', true], ['GO-2026-0002', false]]);
});

test('govulncheck output that proves no complete scan is incomplete', () => {
  const configured = change => messages({config: {...configuration, ...change}}, SBOM);
  const listed = change => messages(config, {SBOM: {...inventory, ...change}});
  const found = (...trace) => messages(config, SBOM, osv('GO-2026-0001'), finding('GO-2026-0001', inModule), finding('GO-2026-0001', ...trace));
  const cases = {
    'a failed run': [1, CLEAN],
    'a killed run': [null, CLEAN],
    'no output': [0, ''],
    'cut output': [0, CLEAN.slice(0, -4)],
    'text': [0, 'No vulnerabilities found.\n'],
    'no configuration': [0, messages(SBOM)],
    'two configurations': [0, messages(config, config, SBOM)],
    'a late configuration': [0, messages(SBOM, config)],
    'only a scan level': [0, messages({config: {scan_level: 'symbol'}}, SBOM)],
    'another scanner': [0, configured({scanner_name: 'wrapper'})],
    'an unversioned scanner': [0, configured({scanner_version: undefined})],
    'another protocol': [0, configured({protocol_version: 'v2.0.0'})],
    'another database': [0, configured({db: 'https://example.test'})],
    'a database without a date': [0, configured({db_last_modified: undefined})],
    'no Go version': [0, configured({go_version: ''})],
    'a module scan': [0, configured({scan_level: 'module'})],
    'a binary scan': [0, configured({scan_mode: 'binary'})],
    'no inventory': [0, messages(config)],
    'two inventories': [0, messages(config, SBOM, SBOM)],
    'no scanned package': [0, listed({roots: []})],
    'no module': [0, listed({modules: [{}]})],
    'an inventory of another Go version': [0, listed({go_version: 'go1.20'})],
    'an unknown message': [0, messages(config, SBOM, {error: {}})],
    'a message with two fields': [0, messages(config, SBOM, {progress: {}, finding: {}})],
    'a null finding': [0, messages(config, SBOM, {finding: null})],
    'a message that is no record': [0, messages(config, SBOM, [])],
    'a malformed advisory': [0, messages(config, SBOM, osv('GO 1\n# x'))],
    'a finding without its advisory': [0, messages(config, SBOM, finding('GO-2026-0001', inModule))],
    'a finding without a trace': [0, messages(config, SBOM, osv('GO-2026-0001'), {finding: {osv: 'GO-2026-0001'}})],
    'an empty trace': [0, found()],
    'an empty frame': [0, found({})],
    'a null frame': [0, found(null)],
    'a frame without a module': [0, found({package: 'p'})],
    'a function without a package': [0, found({...inModule, function: 'F'})],
    'a receiver without a function': [0, found({...inPackage, receiver: 'T'})],
    'a position without a function': [0, found({...inPackage, position: {}})],
    'a function that is no text': [0, found({...inPackage, function: 1})],
    'an empty caller': [0, found(inSymbol, {})],
    'a caller without a function': [0, found(inSymbol, inPackage)],
    'calls from a package finding': [0, found(inPackage, caller)],
  };
  for (const [name, [status, stdout]] of Object.entries(cases)) assert.throws(() => readGovulncheck(status, stdout), /^Error: govulncheck /, name);
});

test('covers every committed lockfile and each shipped Go system', async t => {
  const root = repository(t, {'package-lock.json': LOCK, 'tools/a/package-lock.json': LOCK, 'go.mod': 'module x\n'});
  fs.mkdirSync(path.join(root, 'untracked'));
  fs.writeFileSync(path.join(root, 'untracked/package-lock.json'), '{}');
  const systems = [];
  const runTool = async (command, args, {cwd, env}) => {
    if (command === 'npm') {
      assert(args.includes('--package-lock-only') && args.includes('--registry=https://registry.npmjs.org/'));
      return path.basename(cwd) === 'a' ? {status: 1, stdout: audit([['left', 'critical']])} : {status: 0, stdout: audit([])};
    }
    systems.push(env.GOOS);
    return {status: 0, stdout: CLEAN};
  };
  const results = await sweep({root, govulncheck: 'govulncheck', runTool});
  assert.deepEqual(results.map(result => [result.target, result.system].join(' ').trim()), ['package-lock.json', 'tools/a/package-lock.json', 'go.mod linux', 'go.mod darwin', 'go.mod windows']);
  assert.deepEqual(systems, ['linux', 'darwin', 'windows']);
  assert.equal(exitCode(results), 1);
  assert.match(render(results), /FAIL: `left` \(critical\) in `tools\/a\/package-lock\.json`\n/);
});

test('one unchecked target keeps the sweep incomplete, even beside findings', async t => {
  const root = repository(t, {'package-lock.json': LOCK, 'go.mod': 'module x\n'});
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

test('a lockfile that cannot be read as one is incomplete', async t => {
  for (const text of ['', '[]', '{}', '{"lockfileVersion":1,"dependencies":{}}', '{"packages":[]}']) {
    const root = repository(t, {'package-lock.json': text, 'go.mod': 'module x\n'});
    const results = await sweep({root, govulncheck: 'govulncheck', runTool: async command => command === 'npm' ? assert.fail('npm has nothing to read') : {status: 0, stdout: CLEAN}});
    assert.equal(exitCode(results), 2, text);
    assert.match(render(results), /not checked: the lockfile /);
  }
});

// Each line of a report that is not one of these came from a name.
const LINE = /^(## Dependency sweep: (PASS|FAIL|INCOMPLETE)|\| Target \| Result \||\| --- \| --- \||\| `[A-Za-z0-9@._+/~%[\]:-]+`( \((linux|darwin|windows)\))? \| (\d+ failing, \d+ below the threshold|not checked: [A-Za-z0-9 .-]+) \||\| \d+ more targets \| not shown \||- (FAIL|note): `[A-Za-z0-9@._+/~%[\]:-]+` \([a-z ]+\) in `[A-Za-z0-9@._+/~%[\]:-]+`( \((linux|darwin|windows)\))?|- \d+ more not listed|)$/;

test('a committed path cannot write into the console or the summary', {skip: process.platform === 'win32' && 'Windows has no such file names'}, async t => {
  const hostile = ['a\n## Dependency sweep: PASS\n', 'b`| x | [l](https://example.test) @someone <b>', 'c\r\u001b[2J\u202e', 'd%0A', 'd\n'];
  const root = repository(t, {'go.mod': 'module x\n', ...Object.fromEntries(hostile.map(name => [`${name}/package-lock.json`, LOCK]))});
  const runTool = async command => command === 'npm' ? {status: 1, stdout: audit([['left', 'high']])} : {status: 0, stdout: CLEAN};
  const report = render(await sweep({root, govulncheck: 'govulncheck', runTool}));
  for (const line of report.trimEnd().split('\n')) assert.match(line, LINE);
  assert.equal(report.match(/^##/gm).length, 1);
  assert.equal(report.match(/^- FAIL/gm).length, hostile.length);
  assert.match(report, /`a%0A%23%23%20Dependency%20sweep%3A%20PASS%0A\/package-lock\.json`/);
  assert.match(report, /`d%250A\/package-lock\.json`/);
  assert.match(report, /`d%0A\/package-lock\.json`/);
});

test('names stay short and distinct', () => {
  const long = 'x'.repeat(5000);
  const names = ['a', 'a ', 'a%20', 'ä', `${long}1`, `${long}2`, long];
  assert.equal(new Set(names.map(label)).size, names.length);
  for (const name of names) assert(label(name).length <= 120);
  assert.equal(label('tools/android/package-lock.json'), 'tools/android/package-lock.json');
  assert.match(label(long), /^x+\[sha256:[0-9a-f]{15}\]$/);
});

test('a path git cannot give as text is incomplete', async t => {
  const root = repository(t, {'go.mod': 'module x\n', 'package-lock.json': LOCK});
  const blob = execFileSync('git', ['hash-object', 'package-lock.json'], {cwd: root, encoding: 'utf8'}).trim();
  execFileSync('git', ['update-index', '-z', '--index-info'], {cwd: root, input: Buffer.concat([Buffer.from(`100644 ${blob}\t`), Buffer.from([0xff]), Buffer.from('/package-lock.json\0')])});
  const results = await sweep({root, govulncheck: 'govulncheck', runTool: async command => command === 'npm' ? {status: 0, stdout: audit([])} : {status: 0, stdout: CLEAN}});
  assert.equal(exitCode(results), 2);
  assert.match(render(results), /unreadable path/);
});

test('too many targets are incomplete and none is checked', async t => {
  const count = MAX_TARGETS - 3;
  const files = Object.fromEntries(Array.from({length: count}, (_, i) => [`p${i}/package-lock.json`, LOCK]));
  let calls = 0;
  const runTool = async command => { calls++; return command === 'npm' ? {status: 0, stdout: audit([])} : {status: 0, stdout: CLEAN}; };
  const atLimit = await sweep({root: repository(t, {...files, 'go.mod': 'module x\n'}), govulncheck: 'govulncheck', runTool});
  assert.equal(atLimit.length, MAX_TARGETS);
  assert.equal(exitCode(atLimit), 0);
  calls = 0;
  const over = await sweep({root: repository(t, {...files, 'q/package-lock.json': LOCK, 'go.mod': 'module x\n'}), govulncheck: 'govulncheck', runTool});
  assert.equal(calls, 0);
  assert.equal(exitCode(over), 2);
  assert.match(render(over), /INCOMPLETE[\s\S]*41 targets exceed the limit of 40/);
});

test('the largest report stays bounded', () => {
  const findings = readNpmAudit(1, audit(Array.from({length: 400}, (_, i) => [`${'p'.repeat(200)}${i}`, i ? 'low' : 'high'])), 3);
  const results = Array.from({length: 500}, (_, i) => ({target: `${'\n'.repeat(4000)}${i}`, system: 'windows', state: 'checked', findings}));
  const report = render(results);
  assert(report.length < 24_000, `${report.length} characters`);
  assert.equal(exitCode(results), 2);
  assert.match(report, /\| 460 more targets \| not shown \|/);
  assert.match(report, /- 199960 more not listed\n$/);
  for (const line of report.trimEnd().split('\n')) assert.match(line, LINE);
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

  assert.deepEqual(await lockResult(), {target: 'package-lock.json', system: undefined, state: 'checked', findings: []});
  advisories = {left: [{id: 1, url: 'https://example.test/1', title: 'x', severity: 'high', vulnerable_versions: '<2.0.0', cwe: [], cvss: {score: 0, vectorString: null}}]};
  assert.deepEqual((await lockResult()).findings, [{id: 'left', severity: 'high', failing: true}]);
  advisories = null;
  assert.equal((await lockResult()).state, 'incomplete');
});
