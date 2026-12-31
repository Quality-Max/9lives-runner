const assert = require('node:assert/strict');
const crypto = require('node:crypto');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const {ContractError, schemaURL, invocation, checkContract, publicationState} = require('./mcp-registry.cjs');
const {releaseVersion} = require('./release-version.cjs');

const root = path.resolve(__dirname, '..');
const files = ['server.json', 'packages/cli/package.json', 'cmd/9l/main.go', 'packages/playwright/package.json',
  'package-lock.json', 'testdata/sdk/package.json', 'docs/install.md', 'docs/mcp.md'];

// A copy of this repository's declarations, changed by `edit`.
function tree(t, edit = () => {}) {
  const copy = fs.mkdtempSync(path.join(os.tmpdir(), 'mcp-registry-'));
  t.after(() => fs.rmSync(copy, {recursive: true, force: true}));
  for (const file of files) {
    fs.mkdirSync(path.dirname(path.join(copy, file)), {recursive: true});
    fs.copyFileSync(path.join(root, file), path.join(copy, file));
  }
  edit((file, change) => {
    const document = JSON.parse(fs.readFileSync(path.join(copy, file), 'utf8'));
    change(document);
    fs.writeFileSync(path.join(copy, file), JSON.stringify(document));
  }, copy);
  return copy;
}

// Declare one release version everywhere the CLI and SDK do.
function declare(json, copy, version) {
  fs.writeFileSync(path.join(copy, 'cmd/9l/main.go'), `var version = "${version}"\n`);
  json('packages/playwright/package.json', doc => { doc.version = version; });
  json('package-lock.json', doc => { doc.packages['packages/playwright'].version = version; });
  json('testdata/sdk/package.json', doc => { doc.devDependencies['@9l/playwright'] = version; });
}

test('server.json names the launcher, its version and the documented command', () => {
  const entry = checkContract();
  const {name, version} = require('../packages/cli/package.json');
  assert.deepEqual(invocation(entry), ['npx', '-y', `${name}@${version}`, 'mcp']);
  assert.ok(fs.readFileSync(path.join(root, 'docs/mcp.md'), 'utf8').includes(`\`${invocation(entry).join(' ')}\``));
});

test('the pinned schema is the unmodified document server.json names', () => {
  const bytes = fs.readFileSync(path.join(root, 'testdata/mcp-registry/server.schema.json'));
  assert.equal(JSON.parse(bytes).$id, schemaURL);
  const recorded = fs.readFileSync(path.join(root, 'testdata/mcp-registry/README.md'), 'utf8').match(/`([0-9a-f]{64})`/)[1];
  assert.equal(crypto.createHash('sha256').update(bytes).digest('hex'), recorded);
});

test('missing and mismatched declarations are refused', t => {
  const server = change => json => json('server.json', change);
  for (const [edit, reason] of [
    [server(doc => { delete doc.version; }), /server\.json version must be/],
    [server(doc => { doc.version = '0.0.1'; }), /server\.json version must be/],
    [server(doc => { doc.packages[0].version = '0.0.1'; }), /server\.json packages must be/],
    [server(doc => { delete doc.packages[0].version; }), /server\.json packages must be/],
    [server(doc => { doc.packages[0].identifier = '@9l/playwright'; }), /server\.json packages must be/],
    [server(doc => { doc.packages[0].packageArguments = []; }), /server\.json packages must be/],
    [server(doc => { doc.packages.push(doc.packages[0]); }), /server\.json packages must be/],
    [server(doc => { doc.remotes = [{type: 'sse', url: 'https://example.com'}]; }), /server\.json remotes/],
    [server(doc => { doc.name = 'io.github.quality-max/9lives'; }), /server\.json name must be/],
    [server(doc => { doc.repository.url = 'https://github.com/example/other'; }), /server\.json repository url must be/],
    [server(doc => { doc.repository.id = '123'; }), /repository id/],
    [server(doc => { doc.repository.source = 'gitlab'; }), /repository source/],
    [json => {
      json('packages/cli/package.json', doc => { doc.name = '@9l/other'; });
      json('server.json', doc => { doc.packages[0].identifier = '@9l/other'; });
    }, /launcher package name/],
    [json => json('packages/cli/package.json', doc => { delete doc.mcpName; }), /mcpName must be/],
    [json => json('packages/cli/package.json', doc => { doc.version = '0.0.1'; }), /server\.json version must be "0\.0\.1"/],
    [(json, copy) => declare(json, copy, '0.0.1'), /later than the declared 0\.0\.1/],
    [json => json('testdata/sdk/package.json', doc => { doc.devDependencies['@9l/playwright'] = '0.0.1'; }), /release versions differ/],
  ]) assert.throws(() => checkContract({root: tree(t, edit)}), reason);
});

test('an entry behind the declared version passes between releases and fails the release check', t => {
  const behind = tree(t, (json, copy) => declare(json, copy, '99.0.0'));
  assert.equal(checkContract({root: behind}).version, require('../packages/cli/package.json').version);
  assert.throws(() => checkContract({root: behind, release: true}), /not the release version 99\.0\.0/);

  const pin = (json, copy, version) => {
    declare(json, copy, version);
    json('packages/cli/package.json', doc => { doc.version = version; });
    json('server.json', doc => { doc.version = doc.packages[0].version = version; });
    for (const file of ['docs/install.md', 'docs/mcp.md']) fs.writeFileSync(path.join(copy, file), `@9l/cli@${version}\n`);
  };
  const aligned = tree(t, (json, copy) => pin(json, copy, '99.0.0'));
  assert.equal(checkContract({root: aligned, release: true}).version, '99.0.0');
  assert.equal(releaseVersion(aligned), '99.0.0');
  fs.writeFileSync(path.join(aligned, 'docs/mcp.md'), '@9l/cli@98.0.0\n');
  assert.throws(() => checkContract({root: aligned, release: true}), /launcher pins differ: docs\/mcp\.md/);
  assert.throws(() => checkContract({root: tree(t, (json, copy) => pin(json, copy, '99.0.0-beta.1'))}), /names a stable release/);
});

// Stand-ins for npm and the registry. Each answer is a JSON document, an
// HTTP status, raw text, or an error to throw.
const entry = checkContract();
const npmURL = `https://registry.npmjs.org/@9l%2fcli/${entry.version}`;
const versionsURL = 'https://registry.modelcontextprotocol.io/v0.1/servers/io.github.Quality-Max%2F9lives/versions';
const published = {name: '@9l/cli', version: entry.version, mcpName: entry.name};
const listed = (changes = {}, status = 'active') => ({
  server: {...structuredClone(entry), ...changes}, _meta: {'io.modelcontextprotocol.registry/official': {status}},
});
function state({npm = published, version = 404, latest = 404}) {
  const answers = {[npmURL]: npm, [`${versionsURL}/${entry.version}`]: version, [`${versionsURL}/latest`]: latest};
  const calls = [];
  const fetcher = async (url, options) => {
    calls.push(url);
    assert.equal(options.method ?? 'GET', 'GET');
    assert.equal(options.body, undefined);
    assert.equal(options.headers, undefined, 'the lookups are anonymous');
    assert.equal(options.redirect, 'error');
    assert.ok(options.signal);
    assert.ok(Object.hasOwn(answers, url), `unexpected request ${url}`);
    const answer = answers[url];
    if (answer instanceof Error) throw answer;
    if (typeof answer === 'number') return new Response('unavailable', {status: answer});
    return new Response(typeof answer === 'string' ? answer : JSON.stringify(answer));
  };
  return {calls, result: publicationState(entry, {fetcher})};
}

test('a version npm serves and the registry lacks may be published', async () => {
  for (const latest of [404, listed({version: '0.0.1'})]) {
    const {calls, result} = state({latest});
    assert.equal(await result, 'publish');
    assert.deepEqual(calls, [npmURL, `${versionsURL}/${entry.version}`, `${versionsURL}/latest`]);
  }
});

test('a rerun skips a version the registry already holds unchanged', async () => {
  // The registry does not keep the order of keys.
  const reordered = {server: Object.fromEntries(Object.entries(entry).reverse()), _meta: listed()._meta};
  for (const version of [listed(), reordered]) assert.equal(await state({version}).result, 'skip');
});

test('every other npm or registry state is refused', async () => {
  for (const [answers, reason] of [
    [{npm: 404}, /npm does not serve @9l\/cli@/],
    [{npm: {...published, version: '0.0.1'}}, /another package or version/],
    [{npm: {...published, name: '@9l/playwright'}}, /another package or version/],
    [{npm: {...published, mcpName: undefined}}, /in mcpName/],
    [{npm: {...published, mcpName: 'io.github.example/9lives'}}, /in mcpName/],
    [{npm: 503}, /npm answered HTTP 503/],
    [{npm: new Error('socket detail')}, /npm could not be read$/],
    [{version: listed({packages: [{...entry.packages[0], version: '0.0.1'}]})}, /different contents/],
    [{version: listed({version: '0.0.1'})}, /different contents/],
    [{version: listed({}, 'deleted')}, /status "deleted"/],
    [{version: listed({}, 'deprecated')}, /status "deprecated"/],
    [{version: listed({}, 'unrecognized status')}, /unexpected document/],
    [{version: listed({name: 'io.github.example/9lives'})}, /unexpected document/],
    [{version: {server: entry}}, /unexpected document/],
    [{version: 500}, /MCP Registry answered HTTP 500/],
    [{version: 429}, /MCP Registry answered HTTP 429/],
    [{version: '<html>'}, /did not answer with a JSON object/],
    [{version: 'null'}, /did not answer with a JSON object/],
    [{version: ' '.repeat((1 << 20) + 1)}, /too much data/],
    [{version: new Error('timeout')}, /MCP Registry could not be read$/],
    [{latest: listed({version: '99.0.0'})}, /already lists 99\.0\.0/],
    [{latest: listed()}, /not earlier than/],
    [{latest: listed({version: 'next'})}, /unsupported latest version/],
    [{latest: listed({version: '1'.repeat(129)})}, /unexpected document/],
    [{latest: listed({version: '0.0.1'}, 'deprecated')}, /status "deprecated"/],
    [{latest: listed({version: '0.0.1'}, 'unrecognized status')}, /unexpected document/],
    [{latest: listed({version: '0.0.1'}, 'deleted')}, /status "deleted"/],
    [{latest: 502}, /MCP Registry answered HTTP 502/],
  ]) {
    await assert.rejects(state(answers).result, error => {
      assert.ok(error instanceof ContractError, String(error));
      assert.match(error.message, reason);
      return true;
    });
  }
});
