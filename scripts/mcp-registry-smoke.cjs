// Qualify the MCP Registry entry without the network: server.json against the
// registry's own schema with an independent validator, then the launcher it
// names, serving this source as a stand-in release, over MCP stdio.
const assert = require('node:assert/strict');
const crypto = require('node:crypto');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {spawnSync} = require('node:child_process');
const {checkContract, invocation} = require('./mcp-registry.cjs');
const {releasedTools, requests, checkReplies} = require('../packages/cli/test/mcp-client.cjs');

// Tools in this source that the release the launcher pins does not have yet.
const unreleasedTools = [];

const root = path.resolve(__dirname, '..');
const work = fs.mkdtempSync(path.join(os.tmpdir(), '9lives-registry-smoke-'));
const windows = process.platform === 'win32';
const bundle = `9l-${windows ? 'windows' : process.platform}-${process.arch === 'x64' ? 'amd64' : process.arch}`;
const archive = `${bundle}.${windows ? 'zip' : 'tar.gz'}`;
const tar = windows ? path.join(process.env.SystemRoot || 'C:\\Windows', 'System32', 'tar.exe') : 'tar';
let active = 'contract';

function command(binary, args, options = {}) {
  const result = spawnSync(binary, args, {cwd: root, encoding: 'utf8', timeout: 120000, maxBuffer: 4 << 20, ...options});
  assert.ifError(result.error);
  return result;
}

// A release directory holding this source built to report `version`.
function packRelease(directory, version) {
  active = 'fixture-build';
  const source = path.join(directory, bundle);
  fs.mkdirSync(source, {recursive: true});
  assert.equal(command('go', ['build', '-ldflags', `-X main.version=${version}`, '-o', path.join(source, windows ? '9l.exe' : '9l'), './cmd/9l']).status, 0);
  for (const name of ['LICENSE', 'NOTICE', 'THIRD-PARTY-NOTICES.txt']) fs.copyFileSync(path.join(root, name), path.join(source, name));
  active = 'fixture-archive';
  assert.equal(command(tar, [windows ? '-acf' : '-czf', archive, bundle], {cwd: directory, env: {...process.env, COPYFILE_DISABLE: '1'}}).status, 0);
  const digest = crypto.createHash('sha256').update(fs.readFileSync(path.join(directory, archive))).digest('hex');
  fs.writeFileSync(path.join(directory, 'SHA256SUMS'), `${digest}  ${archive}\n`);
  return directory;
}

// Start the launcher with the entry's own arguments. The preload serves only
// `assets`, and fails every request when it is empty.
function launch(args, assets, cache, launcher = path.join(root, 'packages/cli')) {
  return command(process.execPath, ['--require', path.join(launcher, 'test/network.cjs'), path.join(launcher, 'launch.cjs'), ...args], {
    cwd: work, input: requests, env: {...process.env, NINELIVES_TEST_ASSETS: assets, NINELIVES_LAUNCHER_CACHE_DIR: path.join(work, cache)},
  });
}

function refused(result, message) {
  assert.equal(result.status, 1);
  assert.equal(result.stdout, '');
  assert.match(result.stderr, message);
}

try {
  const entry = checkContract();
  const {version} = entry;

  active = 'registry-schema';
  const samples = [{schema: 'mcp-registry', document: entry, valid: true}];
  for (const mutate of [
    doc => { delete doc.version; },
    doc => { doc.name = '9lives'; },
    doc => { doc.description = 'x'.repeat(101); },
    doc => { doc.packages[0].version = 'latest'; },
    doc => { delete doc.packages[0].transport; },
    doc => { doc.packages[0].transport.type = 'pipe'; },
    doc => { delete doc.packages[0].packageArguments[0].value; },
    doc => { delete doc.repository.url; },
  ]) {
    const document = structuredClone(entry);
    mutate(document);
    samples.push({schema: 'mcp-registry', document, valid: false});
  }
  const validation = command(process.env.NINELIVES_CONTRACT_PYTHON || 'python3', ['scripts/validate-cli-contracts.py'], {input: JSON.stringify(samples)});
  assert.equal(validation.status, 0);
  // Only the pinned schema name selects the external draft. Even an alias
  // for the same file must be refused before the validator reads a schema.
  for (const schema of ['../../testdata/mcp-registry/server', './version']) {
    const invalid = command(process.env.NINELIVES_CONTRACT_PYTHON || 'python3', ['scripts/validate-cli-contracts.py'], {
      input: JSON.stringify([{schema, document: entry, valid: schema !== './version'}]),
    });
    refused(invalid, /^CLI schema validation failed\r?\n$/);
  }

  active = 'registry-command';
  const [runtime, yes, pin, ...args] = invocation(entry);
  assert.deepEqual([runtime, yes, pin, args], ['npx', '-y', `@9l/cli@${version}`, ['mcp']]);
  const release = packRelease(path.join(work, 'release'), version);
  const tools = [...releasedTools, ...unreleasedTools];
  for (const [assets, downloads] of [[release, true], ['', false]]) {
    // Keep diagnostics independent of executable paths, MCP replies and stderr.
    const source = downloads ? 'fresh' : 'cached';
    active = `${source}-launch`;
    const result = launch(args, assets, 'cache');
    if (result.status !== 0 && result.stderr?.includes('9l: mcp cannot resolve its working directory')) {
      active = `${source}-workspace`;
    }
    assert.equal(result.status, 0);
    active = `${source}-replies`;
    checkReplies(result.stdout, version, tools);
    active = `${source}-download-check`;
    assert.equal(/downloading and verifying/.test(result.stderr), downloads);
  }

  active = 'missing-version';
  const missing = path.join(work, 'missing');
  fs.mkdirSync(missing);
  refused(launch(args, missing, 'missing-cache'), /could not download SHA256SUMS for v.*HTTP 404/);

  active = 'mismatched-version';
  // A launcher pinned to another version, whose release holds the same binary.
  const other = path.join(work, 'other-launcher');
  fs.mkdirSync(path.join(other, 'test'), {recursive: true});
  for (const file of ['launch.cjs', 'test/network.cjs']) fs.copyFileSync(path.join(root, 'packages/cli', file), path.join(other, file));
  fs.writeFileSync(path.join(other, 'package.json'), JSON.stringify({version: '99.0.0'}));
  refused(launch(args, release, 'mismatched-cache', other), /did not identify itself as 9l 99\.0\.0/);

  console.log(`MCP Registry entry ${version}: schema validated, ${samples.length - 1} invalid mutations rejected; launcher answered initialize and tools/list with ${tools.length} tools, online and from cache; missing and mismatched releases refused`);
} catch (error) {
  // Never echo process output or document bodies.
  console.error(`MCP Registry smoke failed at ${active} (${error instanceof assert.AssertionError ? 'assertion' : 'execution'})`);
  process.exitCode = 1;
} finally {
  fs.rmSync(work, {recursive: true, force: true});
}
