'use strict';

// Qualify the packed npm bin and both installer entry points against a real release.
const assert = require('node:assert/strict');
const { spawnSync } = require('node:child_process');
const fs = require('node:fs');
const { tmpdir } = require('node:os');
const { dirname, join, resolve } = require('node:path');
const { version } = require('../package.json');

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
const initialize = JSON.stringify({
  jsonrpc: '2.0',
  id: 1,
  method: 'initialize',
  params: { protocolVersion: '2025-03-26', capabilities: {}, clientInfo: { name: 'launcher-smoke', version: '1' } },
}) + '\n';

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

function checkInitialize(result) {
  const reply = JSON.parse(result.stdout);
  assert.equal(reply.jsonrpc, '2.0');
  assert.equal(reply.id, 1);
  assert.equal(reply.result.protocolVersion, '2025-03-26');
  assert.deepEqual(reply.result.serverInfo, { name: '9lives', title: '9lives Go runner', version });
}

try {
  // npm 12 keys this report by package name; earlier versions return a list.
  const [packed] = Object.values(JSON.parse(runNpm('npm', ['pack', '--json', '--ignore-scripts', join(root, 'packages', 'cli')]).stdout));
  assert.deepEqual(packed.files.map(file => file.path).sort(), ['LICENSE', 'NOTICE', 'README.md', 'launch.cjs', 'package.json']);
  const pack = `9l-cli-${version}.tgz`;
  runNpm('npm', ['install', '--offline', '--ignore-scripts', `./${pack}`]);

  // Exercise the same npx argument vector shown in the MCP client examples.
  // Local installation from the tarball satisfies the versioned npx request.
  const args = ['--offline', '-y', `@9l/cli@${version}`, 'mcp'];
  const first = runNpm('npx', args, { input: initialize });
  checkInitialize(first);
  assert.match(first.stderr, /downloading and verifying/);
  // NODE_OPTIONS parses quoted backslashes as escapes, including on Windows.
  const preload = JSON.stringify(join(__dirname, 'network.cjs'));
  const second = runNpm('npx', args, {
    input: initialize,
    env: { ...environment, NODE_OPTIONS: `--require=${preload}`, NINELIVES_TEST_ASSETS: '' },
  });
  checkInitialize(second);
  assert.doesNotMatch(second.stderr, /downloading and verifying/);

  const installed = windows
    ? run('pwsh', ['-NoProfile', '-File', join(root, 'install', '9l.run.ps1')])
    : run('sh', [join(root, 'install', '9l.run.sh')]);
  assert.match(installed.stderr, /downloading/);
  const binary = windows
    ? join(environment.NINELIVES_INSTALL_DIR, `v${version}-9l-windows-${process.arch === 'x64' ? 'amd64' : 'arm64'}`, '9l.exe')
    : join(environment.NINELIVES_INSTALL_DIR, '9l');
  assert.equal(run(binary, ['--version']).stdout.trim(), `9l ${version} (Go runner)`);
  checkInitialize(run(binary, ['mcp'], { input: initialize }));
  console.log(`Verified ${process.platform}/${process.arch} v${version}, both MCP initialize paths and the offline npm rerun`);
} finally {
  fs.rmSync(directory, { force: true, recursive: true });
}
