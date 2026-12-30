'use strict';

const assert = require('node:assert/strict');
const { spawnSync } = require('node:child_process');
const { createHash } = require('node:crypto');
const fs = require('node:fs');
const { tmpdir } = require('node:os');
const { join } = require('node:path');
const { test } = require('node:test');
const { version } = require('../package.json');

const platform = { darwin: 'darwin', linux: 'linux', win32: 'windows' }[process.platform];
const arch = { x64: 'amd64', arm64: 'arm64' }[process.arch];
const bundle = `9l-${platform}-${arch}`;
const archive = `${bundle}.${process.platform === 'win32' ? 'zip' : 'tar.gz'}`;
const root = join(__dirname, '..', '..', '..');
const launcher = join(__dirname, '..', 'launch.cjs');

function fixture(t) {
  const directory = fs.mkdtempSync(join(tmpdir(), '9l-launch-test-'));
  t.after(() => fs.rmSync(directory, { recursive: true, force: true }));
  const cache = join(directory, 'cache');
  const destination = join(cache, `v${version}-${bundle}`);
  const run = (overrides = {}, args = ['--version'], input = '') => spawnSync(process.execPath, [
    '--require', join(__dirname, 'network.cjs'), launcher, ...args,
  ], {
    env: { ...process.env, NINELIVES_TEST_ASSETS: directory, NINELIVES_LAUNCHER_CACHE_DIR: cache, ...overrides },
    input,
    encoding: 'utf8',
    timeout: 15_000,
  });
  const manifest = (...records) => fs.writeFileSync(join(directory, 'SHA256SUMS'), records.join('\n') + '\n');
  return { directory, cache, destination, run, manifest };
}

function failed(result, message) {
  assert.ifError(result.error);
  assert.equal(result.status, 1, result.stderr);
  assert.equal(result.stdout, '');
  assert.match(result.stderr, message);
}

test('unsupported platforms fail before network or cache access', t => {
  const { cache, run } = fixture(t);
  failed(run({ NINELIVES_TEST_ARCH: 'ia32' }), /unsupported platform .*\/ia32/);
  assert.equal(fs.existsSync(cache), false);
});

test('pinned launchers reject self-update before accessing the cache or network', t => {
  const { cache, run } = fixture(t);
  failed(run({}, ['update', '--yes']), /change the @9l\/cli version pin/);
  assert.equal(fs.existsSync(cache), false);
});

test('missing checksum, duplicate checksum, failed archive download and byte tampering fail closed', t => {
  const { directory, cache, run, manifest } = fixture(t);
  const record = `${'a'.repeat(64)}  ${archive}`;
  failed(run(), /could not download SHA256SUMS.*HTTP 404/);
  manifest(record.replace(archive, 'unrelated'));
  failed(run(), /exactly one valid checksum/);
  manifest(record, record);
  failed(run(), /exactly one valid checksum/);
  manifest(record);
  failed(run(), /could not download 9l-.*HTTP 404/);
  fs.writeFileSync(join(directory, archive), 'tampered archive');
  failed(run(), /checksum mismatch/);
  assert.deepEqual(fs.readdirSync(cache), []);
});

test('incomplete and tampered caches never spawn a binary', t => {
  const { destination, run } = fixture(t);
  fs.mkdirSync(destination, { recursive: true });
  const binary = process.platform === 'win32' ? '9l.exe' : '9l';
  fs.writeFileSync(join(destination, binary), 'tampered executable');
  failed(run(), /invalid launcher cache/);
  for (const file of ['LICENSE', 'NOTICE', 'THIRD-PARTY-NOTICES.txt', 'verified.sha256']) {
    fs.writeFileSync(join(destination, file), '0'.repeat(64));
  }
  failed(run(), /cached binary checksum mismatch/);
});

// Pack a stand-in release whose binary is a shell script, so the whole path
// from download to launch runs without the network.
function packRelease({ directory, manifest }, reported) {
  const source = join(directory, bundle);
  fs.mkdirSync(source, { recursive: true });
  for (const name of ['LICENSE', 'NOTICE', 'THIRD-PARTY-NOTICES.txt']) fs.writeFileSync(join(source, name), name);
  fs.writeFileSync(join(source, '9l'), `#!/bin/sh
if [ "$1" = --version ]; then echo "9l ${reported} (Go runner)"; exit 0; fi
printf '%s\\n' "$NINELIVES_NO_UPDATE_CHECK" "$@"
cat
exit 7
`, { mode: 0o755 });
  const packed = spawnSync('tar', ['-czf', archive, bundle], {
    cwd: directory, env: { ...process.env, COPYFILE_DISABLE: '1' },
  });
  assert.equal(packed.status, 0, packed.stderr?.toString());
  const digest = createHash('sha256').update(fs.readFileSync(join(directory, archive))).digest('hex');
  manifest(`${digest}  ${archive}`);
}

// Windows needs a native executable; release-smoke.cjs covers it there.
const posix = { skip: process.platform === 'win32' && 'the stand-in binary is a shell script' };

test('a verified release gets the arguments and stdio, returns its exit code and relaunches offline', posix, t => {
  const { cache, destination, directory, manifest, run } = fixture(t);
  packRelease({ directory, manifest }, version);
  const launch = overrides => {
    const result = run(overrides, ['mcp', '--pass-env', 'A B'], 'request\n');
    assert.ifError(result.error);
    assert.equal(result.status, 7, result.stderr);
    assert.equal(result.stdout, '1\nmcp\n--pass-env\nA B\nrequest\n');
    return result.stderr;
  };
  assert.match(launch(), /downloading and verifying/);
  assert.deepEqual(fs.readdirSync(cache), [`v${version}-${bundle}`]);
  // An empty value makes any request fail.
  assert.doesNotMatch(launch({ NINELIVES_TEST_ASSETS: '' }), /downloading/);
  fs.appendFileSync(join(destination, '9l'), '# changed\n');
  failed(run({ NINELIVES_TEST_ASSETS: '' }), /cached binary checksum mismatch/);
});

test('a release whose binary reports another version is never cached or launched', posix, t => {
  const { cache, directory, manifest, run } = fixture(t);
  packRelease({ directory, manifest }, '0.0.1');
  failed(run({}, ['mcp']), /did not identify itself/);
  assert.deepEqual(fs.readdirSync(cache), []);
});

test('every documented MCP client example runs the exact command the release smoke qualifies', () => {
  const guide = fs.readFileSync(join(root, 'docs', 'mcp.md'), 'utf8').replaceAll('\r\n', '\n');
  const section = guide.split('## Use an exact npm launcher version\n')[1].split('\n## ')[0];
  const example = (client, language) => {
    const block = section.split(`**${client}**`)[1]?.match(new RegExp('```' + language + '\\n([^`]*)```'));
    assert.ok(block, `${client} example`);
    return block[1];
  };
  const codex = example('Codex', 'toml');
  const cursor = JSON.parse(example('Cursor', 'json')).mcpServers['9lives'];
  const vscode = JSON.parse(example('VS Code', 'json')).servers['9lives'];
  const windows = JSON.parse(section.match(/`cmd\.exe` with arguments `(\[.*?\])`/)[1]);
  assert.equal(vscode.type, 'stdio');
  const expected = ['npx', '-y', `@9l/cli@${version}`, 'mcp'];
  assert.deepEqual({
    claude: example('Claude Code', 'sh').trim().split(' -- ')[1].split(' '),
    cursor: [cursor.command, ...cursor.args],
    codex: [JSON.parse(codex.match(/^command = (.*)$/m)[1]), ...JSON.parse(codex.match(/^args = (.*)$/m)[1])],
    vscode: [vscode.command, ...vscode.args],
    windows,
  }, { claude: expected, cursor: expected, codex: expected, vscode: expected, windows: ['/d', '/c', ...expected] });
});

test('the package is publishable: public, licensed, attributable and free of install hooks', () => {
  const manifest = require('../package.json');
  const sdk = require('../../playwright/package.json');
  assert.deepEqual(manifest.publishConfig, { access: 'public' });
  assert.equal(manifest.repository.url, sdk.repository.url);
  assert.equal(manifest.repository.directory, 'packages/cli');
  assert.notEqual(manifest.private, true);
  assert.deepEqual(Object.keys(manifest.scripts), ['test']);
  for (const name of ['dependencies', 'optionalDependencies']) assert.equal(manifest[name], undefined);
  for (const file of manifest.files) assert.ok(fs.statSync(join(__dirname, '..', file)).size, file);
  for (const file of ['LICENSE', 'NOTICE']) {
    assert.deepEqual(fs.readFileSync(join(__dirname, '..', file)), fs.readFileSync(join(root, file)), file);
  }
});

test('matching checksum cannot commit unsafe archive members', t => {
  const { directory, cache, manifest, run } = fixture(t);
  const source = join(directory, bundle);
  fs.mkdirSync(source);
  fs.writeFileSync(join(source, 'NOTICE'), 'notice');
  const windows = process.platform === 'win32';
  if (windows) {
    fs.writeFileSync(join(source, 'unexpected.exe'), 'unexpected archive member');
  } else {
    fs.symlinkSync('NOTICE', join(source, '9l'));
  }
  const packed = spawnSync('tar', [windows ? '-acf' : '-czf', archive, bundle], { cwd: directory });
  assert.equal(packed.status, 0, packed.stderr?.toString());
  const digest = createHash('sha256').update(fs.readFileSync(join(directory, archive))).digest('hex');
  manifest(`${digest}  ${archive}`);
  failed(run(), /unsafe release archive member/);
  assert.deepEqual(fs.readdirSync(cache), []);
});
