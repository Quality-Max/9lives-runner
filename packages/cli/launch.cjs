#!/usr/bin/env node
'use strict';

const { spawn, spawnSync } = require('node:child_process');
const { createHash } = require('node:crypto');
const fs = require('node:fs/promises');
const { homedir } = require('node:os');
const { isAbsolute, join } = require('node:path');
const { Readable, Transform } = require('node:stream');
const { pipeline } = require('node:stream/promises');
const { version } = require('./package.json');

const repository = 'https://github.com/Quality-Max/9lives-runner';
const notices = ['LICENSE', 'NOTICE', 'THIRD-PARTY-NOTICES.txt'];
const binaryLimit = 64 * 1024 * 1024;
const sha256 = bytes => createHash('sha256').update(bytes).digest('hex');

function platformAsset() {
  const platform = { darwin: 'darwin', linux: 'linux', win32: 'windows' }[process.platform];
  const arch = { x64: 'amd64', arm64: 'arm64' }[process.arch];
  if (!platform || !arch) {
    throw new Error(`unsupported platform ${process.platform}/${process.arch}`);
  }
  const bundle = `9l-${platform}-${arch}`;
  return platform === 'windows'
    ? { bundle, archive: `${bundle}.zip`, binary: '9l.exe' }
    : { bundle, archive: `${bundle}.tar.gz`, binary: '9l' };
}

async function download(name, directory, limit) {
  try {
    let url = new URL(`${repository}/releases/download/v${version}/${name}`);
    const signal = AbortSignal.timeout(120_000);
    let response;
    for (let redirects = 0; ; redirects++) {
      if (url.protocol !== 'https:' ||
          (url.hostname !== 'github.com' && !url.hostname.endsWith('.githubusercontent.com'))) {
        throw new Error('release download redirected outside GitHub HTTPS');
      }
      response = await fetch(url.href, { signal, redirect: 'manual' });
      if (![301, 302, 303, 307, 308].includes(response.status)) break;
      await response.body?.cancel();
      const location = response.headers.get('location');
      if (!location || redirects === 4) throw new Error('invalid release download redirect');
      url = new URL(location, url);
    }
    if (!response.ok || !response.body) {
      throw new Error(`HTTP ${response.status}`);
    }
    let size = 0;
    await pipeline(Readable.fromWeb(response.body), new Transform({
      transform(chunk, encoding, callback) {
        size += chunk.length;
        if (size > limit) return callback(new Error('download exceeds size limit'));
        callback(null, chunk);
      },
    }), (await fs.open(join(directory, name), 'wx', 0o600)).createWriteStream());
  } catch (error) {
    throw new Error(`could not download ${name} for v${version}: ${error.message}`);
  }
}

function tar(args, maxBuffer) {
  const environment = { ...process.env };
  delete environment.TAR_OPTIONS;
  const result = spawnSync(
    process.platform === 'win32' ? join(process.env.SystemRoot || 'C:\\Windows', 'System32', 'tar.exe') : 'tar',
    args, { env: environment, maxBuffer, timeout: 30_000, windowsHide: true },
  );
  if (result.error || result.status !== 0) {
    throw new Error(`could not read release archive with tar: ${result.error?.code || 'invalid archive'}`);
  }
  return result.stdout;
}

function lines(bytes) {
  return bytes.toString().split(/\r?\n/).filter(Boolean);
}

async function stageRelease(stage, directory, asset) {
  const { archive, bundle, binary } = asset;
  await download('SHA256SUMS', stage, 64 * 1024);
  const manifest = await fs.readFile(join(stage, 'SHA256SUMS'), 'utf8');
  const matches = manifest.split('\n').filter(line => line.split(/\s+/)[1] === archive);
  const expected = matches[0]?.slice(0, 64);
  if (matches.length !== 1 || !/^[0-9a-f]{64}$/.test(expected) || matches[0] !== `${expected}  ${archive}`) {
    throw new Error(`release must contain exactly one valid checksum for ${archive}`);
  }
  await download(archive, stage, binaryLimit);
  const archivePath = join(stage, archive);
  if (sha256(await fs.readFile(archivePath)) !== expected) {
    throw new Error(`release checksum mismatch for ${archive}`);
  }

  const files = [binary, ...notices];
  const members = lines(tar(['-tf', archivePath], 64 * 1024));
  const types = lines(tar(['-tvf', archivePath], 64 * 1024));
  const required = new Set(files.map(name => `${bundle}/${name}`));
  let sawDirectory = false;
  if (members.length !== types.length) throw new Error('invalid release archive listing');
  for (const [index, member] of members.entries()) {
    if (member === `${bundle}/` && !sawDirectory && types[index].startsWith('d')) {
      sawDirectory = true;
    } else if (!types[index].startsWith('-') || !required.delete(member)) {
      throw new Error('unexpected, duplicate or unsafe release archive member');
    }
  }
  if (required.size) throw new Error('release archive is incomplete');

  await fs.mkdir(directory, { mode: 0o700 });
  let binaryHash;
  for (const name of files) {
    // Stream a named member to stdout. Archive paths never become filesystem paths.
    const bytes = tar(['-xOf', archivePath, `${bundle}/${name}`], name === binary ? binaryLimit : 1024 * 1024);
    if (!bytes.length) throw new Error(`empty release artifact: ${name}`);
    await fs.writeFile(join(directory, name), bytes, { flag: 'wx', mode: name === binary ? 0o700 : 0o600 });
    if (name === binary) binaryHash = sha256(bytes);
  }
  const probe = spawnSync(join(directory, binary), ['--version'], {
    encoding: 'utf8', timeout: 10_000, maxBuffer: 64 * 1024, windowsHide: true,
  });
  if (probe.status !== 0 || probe.stdout?.trim() !== `9l ${version} (Go runner)`) {
    throw new Error(`verified release binary did not identify itself as 9l ${version}`);
  }
  await fs.writeFile(join(directory, 'verified.sha256'), binaryHash, { flag: 'wx', mode: 0o600 });
}

async function cacheHit(directory, binary) {
  try {
    if (!(await fs.lstat(directory)).isDirectory()) throw new Error('cache path is not a directory');
  } catch (error) {
    if (error.code === 'ENOENT') return false;
    throw error;
  }
  try {
    for (const name of [binary, ...notices, 'verified.sha256']) {
      const file = await fs.lstat(join(directory, name));
      if (!file.isFile() || !file.size || file.size > binaryLimit) throw new Error('invalid cache file');
    }
    const marker = join(directory, 'verified.sha256');
    if ((await fs.stat(marker)).size !== 64 ||
        await fs.readFile(marker, 'utf8') !== sha256(await fs.readFile(join(directory, binary)))) {
      throw new Error('cached binary checksum mismatch');
    }
    return true;
  } catch (error) {
    throw new Error(`invalid launcher cache at ${directory}; remove that directory and retry (${error.message})`);
  }
}

async function main() {
  const args = process.argv.slice(2);
  if (args[0] === 'update') {
    throw new Error('update is unavailable for a pinned launcher; change the @9l/cli version pin');
  }
  const asset = platformAsset();
  const root = process.env.NINELIVES_LAUNCHER_CACHE_DIR || join(homedir(), '.cache', '9lives-launcher');
  if (!isAbsolute(root)) throw new Error('NINELIVES_LAUNCHER_CACHE_DIR must be absolute');
  const cache = join(root, `v${version}-${asset.bundle}`);
  if (!await cacheHit(cache, asset.binary)) {
    process.stderr.write(`9lives: downloading and verifying v${version} (${asset.archive})\n`);
    await fs.mkdir(root, { recursive: true, mode: 0o700 });
    const stage = await fs.mkdtemp(join(root, '.download-'));
    const candidate = join(stage, 'verified');
    try {
      await stageRelease(stage, candidate, asset);
      try {
        await fs.rename(candidate, cache);
      } catch (error) {
        // Another first launch may have finished the same pin while we downloaded.
        if (!await cacheHit(cache, asset.binary)) throw error;
      }
    } finally {
      await fs.rm(stage, { recursive: true, force: true });
    }
  }

  const executable = join(cache, asset.binary);
  const environment = { ...process.env, NINELIVES_NO_UPDATE_CHECK: '1' };
  const execve = process.execve;
  if (execve && process.platform !== 'win32') {
    execve(executable, [executable, ...args], environment);
  } else {
    const child = spawn(executable, args, { stdio: 'inherit', env: environment, windowsHide: true });
    const signals = ['SIGINT', 'SIGTERM'];
    const forward = signal => child.kill(signal);
    for (const signal of signals) process.on(signal, forward);
    child.on('error', error => {
      process.stderr.write(`9lives: could not launch 9l: ${error.message}\n`);
      process.exitCode = 1;
    });
    child.on('close', (code, signal) => {
      for (const event of signals) process.off(event, forward);
      process.exitCode = code ?? (signal === 'SIGINT' ? 130 : 143);
    });
  }
}

main().catch(error => {
  process.stderr.write(`9lives: ${error.message}\n`);
  process.exitCode = 1;
});
