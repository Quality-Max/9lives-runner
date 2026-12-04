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
const launcher = join(__dirname, '..', 'launch.cjs');

function fixture(t) {
  const directory = fs.mkdtempSync(join(tmpdir(), '9l-launch-test-'));
  t.after(() => fs.rmSync(directory, { recursive: true, force: true }));
  const cache = join(directory, 'cache');
  const destination = join(cache, `v${version}-${bundle}`);
  const run = (overrides = {}, args = ['--version']) => spawnSync(process.execPath, [
    '--require', join(__dirname, 'network.cjs'), launcher, ...args,
  ], {
    env: { ...process.env, NINELIVES_TEST_ASSETS: directory, NINELIVES_LAUNCHER_CACHE_DIR: cache, ...overrides },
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
