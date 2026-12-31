'use strict';

// Qualify the packed npm bin and both installer entry points against a real release.
const assert = require('node:assert/strict');
const { spawnSync } = require('node:child_process');
const fs = require('node:fs');
const { tmpdir } = require('node:os');
const { dirname, join, resolve } = require('node:path');
const { version } = require('../package.json');
const { requests, checkReplies } = require('./mcp-client.cjs');
const { checkContract, invocation } = require('../../../scripts/mcp-registry.cjs');

const architecture = process.argv[2];
assert.equal(process.arch, architecture || process.arch, 'native Node architecture must match the CI runner');
const directory = fs.mkdtempSync(join(tmpdir(), '9l-release-smoke-'));
const windows = process.platform === 'win32';
const root = resolve(__dirname, '../../..');
const environment = {
  ...process.env,
  NINELIVES_LAUNCHER_CACHE_DIR: join(directory, 'launcher-cache'),
  NINELIVES_VERSION: `v${version}`,
  NINELIVES_INSTALL_DIR: join(directory, 'installed'),
  npm_config_cache: join(directory, 'npm-cache'),
};

function run(command, args, options = {}) {
  const result = spawnSync(command, args, {
    cwd: directory, env: environment, encoding: 'utf8', timeout: 240_000, ...options,
  });
  assert.ifError(result.error);
  assert.equal(result.status, 0, `${command} exited with ${result.status ?? result.signal}: ${result.stderr}`);
  return result;
}

function runNpm(command, args, options) {
  if (!windows) return run(command, args, options);
  const entry = join(dirname(process.execPath), 'node_modules', 'npm', 'bin', `${command}-cli.js`);
  return run(process.execPath, [entry, ...args], options);
}

try {
  // npm 12 keys this report by package name; earlier versions return a list.
  const [packed] = Object.values(JSON.parse(runNpm('npm', ['pack', '--json', '--ignore-scripts', join(root, 'packages', 'cli')]).stdout));
  assert.deepEqual(packed.files.map(file => file.path).sort(), ['LICENSE', 'NOTICE', 'README.md', 'launch.cjs', 'package.json']);
  const pack = `9l-cli-${version}.tgz`;
  runNpm('npm', ['install', '--offline', '--ignore-scripts', `./${pack}`]);

  // Exercise the command a client builds from server.json, which is also the
  // one shown in the MCP client examples. Local installation from the tarball
  // satisfies the versioned npx request.
  const [runtime, ...registryArgs] = invocation(checkContract());
  assert.deepEqual([runtime, ...registryArgs], ['npx', '-y', `@9l/cli@${version}`, 'mcp']);
  const args = ['--offline', ...registryArgs];
  const first = runNpm('npx', args, { input: requests });
  checkReplies(first.stdout, version);
  assert.match(first.stderr, /downloading and verifying/);
  // NODE_OPTIONS parses quoted backslashes as escapes, including on Windows.
  const preload = JSON.stringify(join(__dirname, 'network.cjs'));
  const second = runNpm('npx', args, {
    input: requests,
    env: { ...environment, NODE_OPTIONS: `--require=${preload}`, NINELIVES_TEST_ASSETS: '' },
  });
  checkReplies(second.stdout, version);
  assert.doesNotMatch(second.stderr, /downloading and verifying/);

  const installed = windows
    ? run('pwsh', ['-NoProfile', '-File', join(root, 'install', '9l.run.ps1')])
    : run('sh', [join(root, 'install', '9l.run.sh')]);
  assert.match(installed.stderr, /downloading/);
  const binary = windows
    ? join(environment.NINELIVES_INSTALL_DIR, `v${version}-9l-windows-${process.arch === 'x64' ? 'amd64' : 'arm64'}`, '9l.exe')
    : join(environment.NINELIVES_INSTALL_DIR, '9l');
  assert.equal(run(binary, ['--version']).stdout.trim(), `9l ${version} (Go runner)`);
  checkReplies(run(binary, ['mcp'], { input: requests }).stdout, version);
  console.log(`Verified ${process.platform}/${process.arch} v${version}, initialize and tools/list on both MCP paths, and the offline npm rerun`);
} finally {
  fs.rmSync(directory, { force: true, recursive: true });
}
