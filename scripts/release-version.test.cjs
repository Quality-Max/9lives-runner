const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const crypto = require('node:crypto');
const {spawnSync} = require('node:child_process');
const {semver, declaredVersions, releaseVersion, releaseChannel, compareVersions, setReleaseVersion, documentation, documentedVersions, documentationDrift, syncDocumentation, launcherPins, syncLauncher} = require('./release-version.cjs');

const root = path.resolve(__dirname, '..');

test('the CLI, SDK, lockfile and SDK fixture declare one release version', () => {
  const versions = declaredVersions();
  assert.equal(releaseVersion(), versions.cli, JSON.stringify(versions));
});

test('a drifted declaration is named', () => {
  const copy = fs.mkdtempSync(path.join(os.tmpdir(), 'release-version-'));
  try {
    for (const file of ['cmd/9l/main.go', 'packages/playwright/package.json', 'package-lock.json', 'testdata/sdk/package.json']) {
      fs.mkdirSync(path.dirname(path.join(copy, file)), {recursive: true});
      fs.copyFileSync(path.join(root, file), path.join(copy, file));
    }
    const manifest = path.join(copy, 'packages/playwright/package.json');
    const sdk = JSON.parse(fs.readFileSync(manifest, 'utf8'));
    sdk.version = '9.9.9';
    fs.writeFileSync(manifest, JSON.stringify(sdk));
    assert.throws(() => releaseVersion(copy), /sdk 9\.9\.9/);
  } finally {
    fs.rmSync(copy, {recursive: true, force: true});
  }
});

test('only stable and beta releases select a publication channel', () => {
  for (const version of ['0.5.5', '1.0.0']) assert.equal(releaseChannel(version), 'latest');
  for (const version of ['0.6.0-beta', '0.6.0-beta.1', '1.0.0-beta.0']) assert.equal(releaseChannel(version), 'beta');
  for (const version of ['0.6.0-beta.01', '0.6.0-', '0.6.0-beta.', '0.6.0-rc.1', '00.6.0', 'v0.6.0', '0.6.0+build', '0.6.0\n']) {
    assert.equal(semver.test(version), false, version);
    assert.throws(() => releaseChannel(version), /unsupported/, version);
  }
});

// Exercise the actual release scripts in an isolated source tree. The preload
// replaces subprocesses, so these tests cannot publish or consult credentials.
function releaseFixture(version, run) {
  const copy = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'release-scripts-')));
  const write = (file, content) => {
    fs.mkdirSync(path.dirname(path.join(copy, file)), {recursive: true});
    fs.writeFileSync(path.join(copy, file), content);
  };
  try {
    for (const file of ['release-version.cjs', 'verify-release.cjs', 'publish-sdk.cjs', 'sdk-registry.cjs']) {
      write(`scripts/${file}`, fs.readFileSync(path.join(root, 'scripts', file)));
    }
    write('cmd/9l/main.go', `var version = "${version}"\n`);
    write('packages/playwright/package.json', JSON.stringify({
      name: '@9l/playwright', version, license: 'Apache-2.0',
      repository: {url: 'git+https://github.com/Quality-Max/9lives-runner.git'},
    }));
    write('package-lock.json', JSON.stringify({packages: {'packages/playwright': {version}}}));
    write('testdata/sdk/package.json', JSON.stringify({devDependencies: {'@9l/playwright': version}}));
    const artifact = Buffer.from('qualified test artifact');
    write(`.context/npm-pack/9l-playwright-${version}.tgz`, artifact);
    write('.context/npm-pack/qualification.json', JSON.stringify({
      name: '@9l/playwright', version, sha256: crypto.createHash('sha256').update(artifact).digest('hex'),
      results: [
        {spec: 'checkout', adapter: 'sdk', status: 'passed', validated: true, executedTests: 1},
        {spec: 'business-failure', adapter: 'sdk', status: 'failed', validated: true, executedTests: 1},
        {spec: 'ordinary', adapter: 'ordinary', status: 'passed', validated: true, executedTests: 1},
      ],
    }));
    write('subprocess.cjs', `const fs = require('node:fs');
require('node:child_process').spawnSync = (command, args) => {
  fs.appendFileSync(${JSON.stringify(path.join(copy, 'calls.jsonl'))}, JSON.stringify({command, args}) + '\\n');
  if (command === 'git') return {status: 0};
  if (command === 'npm' && args[2] === 'dist-tags') return {status: 0, stdout: '{}'};
  if (command === 'npm' && args[2] === 'versions') return {status: 0, stdout: '["0.0.1"]'};
  if (command === 'npm' && args[0] === 'publish') return {status: 0};
  throw new Error('unexpected subprocess');
};\n`);
    run({copy, write, execute: (script, overrides = {}) => spawnSync(process.execPath, ['--require', path.join(copy, 'subprocess.cjs'), path.join(copy, 'scripts', script)], {
      encoding: 'utf8', timeout: 10000,
      env: {GITHUB_REF_TYPE: 'tag', GITHUB_REF_NAME: `v${version}`, GITHUB_REPOSITORY: 'Quality-Max/9lives-runner',
        GITHUB_REPOSITORY_ID: '1410483034', REPOSITORY_PRIVATE: 'false', GITHUB_OUTPUT: path.join(copy, 'outputs'), ...overrides},
    })});
  } finally {
    fs.rmSync(copy, {recursive: true, force: true});
  }
}

test('tag checks bind both repository names to the runner ID and matching SDK source', () => {
  releaseFixture('0.5.5', ({copy, write, execute}) => {
    const verify = overrides => execute('verify-release.cjs', overrides).status;
    const renamed = {GITHUB_REPOSITORY: 'Quality-Max/9lives'};
    assert.equal(verify(renamed), 1, 'stale SDK URL');
    assert.equal(verify({GITHUB_REPOSITORY_ID: undefined}), 1, 'missing identity');
    assert.equal(verify({GITHUB_REPOSITORY_ID: '12345'}), 1, 'reused original name');

    const file = 'packages/playwright/package.json';
    const manifest = JSON.parse(fs.readFileSync(path.join(copy, file)));
    manifest.repository.url = 'git+https://github.com/Quality-Max/9lives.git';
    write(file, JSON.stringify(manifest));
    assert.equal(verify({...renamed, GITHUB_REPOSITORY_ID: '1292043859'}), 1, 'Python project');
    assert.equal(verify(renamed), 0);

    manifest.repository.url = 'git+https://github.com/Quality-Max/other.git';
    write(file, JSON.stringify(manifest));
    assert.equal(verify({GITHUB_REPOSITORY: 'Quality-Max/other'}), 1, 'unexpected name');
  });
});

for (const [version, channel] of [['0.5.5', 'latest'], ['0.6.0-beta', 'beta']]) {
  test(`${version} verifies its tag and publishes the qualified bytes on ${channel}`, () => {
    releaseFixture(version, ({copy, execute}) => {
      const verified = execute('verify-release.cjs');
      assert.equal(verified.status, 0, verified.stderr);
      assert.equal(fs.readFileSync(path.join(copy, 'outputs'), 'utf8'), `version=${version}\nprerelease=${channel === 'beta'}\n`);
      const published = execute('publish-sdk.cjs');
      assert.equal(published.status, 0, published.stderr);
      const calls = fs.readFileSync(path.join(copy, 'calls.jsonl'), 'utf8').trim().split('\n').map(JSON.parse);
      assert.deepEqual(calls.filter(c => c.command === 'npm' && c.args[0] === 'publish'), [{
        command: 'npm', args: ['publish', path.join(copy, '.context/npm-pack', `9l-playwright-${version}.tgz`), '--access', 'public', '--tag', channel],
      }]);
    });
  });
}

test('a beta artifact with altered bytes is rejected before publication', () => {
  releaseFixture('0.6.0-beta', ({copy, write, execute}) => {
    write('.context/npm-pack/9l-playwright-0.6.0-beta.tgz', 'altered artifact');
    assert.notEqual(execute('publish-sdk.cjs').status, 0);
    assert.equal(fs.existsSync(path.join(copy, 'calls.jsonl')), false);
  });
});

for (const [version, tags, allowed] of [
  ['0.5.5', {latest: '0.5.6'}, false],
  ['0.6.0-beta.2', {beta: '0.6.0-beta.10'}, false],
  ['0.6.0-beta.10', {beta: '0.6.0-beta.2'}, true],
  ['0.6.0-beta', {beta: '0.6.0-beta.0'}, false],
  ['0.6.0', {latest: '0.6.0-beta.10'}, true],
  ['0.5.5', {latest: 'invalid'}, false],
]) {
  test(`publication ${version} with channels ${JSON.stringify(tags)} is ${allowed ? 'allowed' : 'rejected'}`, () => {
    releaseFixture(version, ({copy, write, execute}) => {
      const preload = fs.readFileSync(path.join(copy, 'subprocess.cjs'), 'utf8');
      write('subprocess.cjs', preload.replace("stdout: '{}'", `stdout: ${JSON.stringify(JSON.stringify(tags))}`));
      const result = execute('publish-sdk.cjs');
      assert.equal(result.status === 0, allowed, result.stderr);
      // A refused rollback says why; an unreadable channel keeps the generic message.
      if (!allowed && tags[Object.keys(tags)[0]] !== 'invalid') assert.match(result.stderr, /publication would roll back npm channel/);
      const calls = fs.readFileSync(path.join(copy, 'calls.jsonl'), 'utf8').trim().split('\n').map(JSON.parse);
      assert.equal(calls.some(c => c.args[0] === 'publish'), allowed);
    });
  });
}

// Only the version lookup differs; the channel read and publish would succeed.
for (const [label, lookup, reason] of [
  ['an unreachable registry', {status: 1, stdout: ''}, /cannot read npm versions/],
  ['a malformed version list', {status: 0, stdout: '{}'}, /invalid npm versions/],
]) {
  test(`${label} stops publication before the channel read`, () => {
    releaseFixture('0.5.5', ({copy, write, execute}) => {
      const preload = fs.readFileSync(path.join(copy, 'subprocess.cjs'), 'utf8');
      const healthy = `{status: 0, stdout: '["0.0.1"]'}`;
      assert.equal(preload.split(healthy).length, 2);
      write('subprocess.cjs', preload.replace(healthy, JSON.stringify(lookup)));
      const result = execute('publish-sdk.cjs');
      assert.equal(result.status, 1);
      assert.match(result.stderr, reason);
      const calls = fs.readFileSync(path.join(copy, 'calls.jsonl'), 'utf8').trim().split('\n').map(JSON.parse);
      assert.deepEqual(calls.map(({args}) => args), [['view', '@9l/playwright', 'versions', '--json']]);
    });
  });
}

for (const [label, integrity, status] of [['identical', undefined, 0], ['different', 'sha512-other', 1]]) {
  test(`a version already on npm with ${label} contents is never published again`, () => {
    releaseFixture('0.5.5', ({copy, write, execute}) => {
      const held = integrity ?? `sha512-${crypto.createHash('sha512').update('qualified test artifact').digest('base64')}`;
      const preload = fs.readFileSync(path.join(copy, 'subprocess.cjs'), 'utf8');
      write('subprocess.cjs', preload.replace('["0.0.1"]', '["0.0.1", "0.5.5"]')
        .replace("  throw new Error('unexpected", `  if (args[2] === 'dist.integrity') return {status: 0, stdout: ${JSON.stringify(held)}};\n  throw new Error('unexpected`));
      const result = execute('publish-sdk.cjs');
      assert.equal(result.status, status, result.stderr);
      const calls = fs.readFileSync(path.join(copy, 'calls.jsonl'), 'utf8').trim().split('\n').map(JSON.parse);
      assert.deepEqual(calls.map(({args}) => args[2]), ['versions', 'dist.integrity']);
    });
  });
}

// --set moves every declaration and leaves the lockfile to npm.
function versionTree(version, extra = {}) {
  const copy = fs.mkdtempSync(path.join(os.tmpdir(), 'release-set-'));
  const files = {
    'cmd/9l/main.go': `package main\n\n// version is set at release.\nvar version = "${version}"\n`,
    'packages/playwright/package.json': `{\n  "name": "@9l/playwright",\n  "version": "${version}",\n  "license": "Apache-2.0"\n}\n`,
    'testdata/sdk/package.json': `{\n  "private": true,\n  "devDependencies": {"@9l/playwright": "${version}", "@playwright/test": "1.61.1"}\n}\n`,
    'package-lock.json': JSON.stringify({packages: {'packages/playwright': {version}}}),
    ...extra,
  };
  for (const [file, content] of Object.entries(files)) {
    fs.mkdirSync(path.dirname(path.join(copy, file)), {recursive: true});
    fs.writeFileSync(path.join(copy, file), content);
  }
  return copy;
}
// These trees hold the declarations only.
const noDocs = {latest: [], beta: []};
// Stands in for npm: the lockfile follows the SDK manifest.
const fakeNpm = calls => root => {
  calls.push(root);
  const sdk = JSON.parse(fs.readFileSync(path.join(root, 'packages/playwright/package.json'), 'utf8'));
  fs.writeFileSync(path.join(root, 'package-lock.json'), JSON.stringify({packages: {'packages/playwright': {version: sdk.version}}}));
};

test('--set moves every declaration, keeps the files otherwise unchanged and refreshes the lockfile', () => {
  const copy = versionTree('0.7.0-beta.1');
  try {
    const calls = [];
    const before = fs.readFileSync(path.join(copy, 'packages/playwright/package.json'), 'utf8');
    const result = setReleaseVersion('0.7.0', {root: copy, refreshLockfile: fakeNpm(calls), docs: noDocs});
    assert.deepEqual([result.from, result.to], ['0.7.0-beta.1', '0.7.0']);
    assert.equal(calls.length, 1);
    assert.equal(releaseVersion(copy), '0.7.0');
    assert.equal(fs.readFileSync(path.join(copy, 'packages/playwright/package.json'), 'utf8'), before.replace('0.7.0-beta.1', '0.7.0'));
    assert.match(fs.readFileSync(path.join(copy, 'cmd/9l/main.go'), 'utf8'), /^\/\/ version is set at release\.\nvar version = "0\.7\.0"$/m);
  } finally {
    fs.rmSync(copy, {recursive: true, force: true});
  }
});

test('--set refuses an older, equal or unsupported version, a drifted tree and an ambiguous declaration without writing', () => {
  const refuse = (copy, version, pattern) => {
    const calls = [];
    const snapshot = ['cmd/9l/main.go', 'packages/playwright/package.json', 'testdata/sdk/package.json', 'package-lock.json'].map(file => fs.readFileSync(path.join(copy, file), 'utf8'));
    assert.throws(() => setReleaseVersion(version, {root: copy, refreshLockfile: fakeNpm(calls), docs: noDocs}), pattern);
    assert.equal(calls.length, 0, 'npm must not run after a refusal');
    assert.deepEqual(['cmd/9l/main.go', 'packages/playwright/package.json', 'testdata/sdk/package.json', 'package-lock.json'].map(file => fs.readFileSync(path.join(copy, file), 'utf8')), snapshot);
  };
  let copy = versionTree('0.7.0');
  try {
    refuse(copy, '0.7.0', /not later/);
    refuse(copy, '0.7.0-beta.3', /not later/);
    refuse(copy, '0.6.9', /not later/);
    refuse(copy, 'v0.8.0', /unsupported/);
  } finally {
    fs.rmSync(copy, {recursive: true, force: true});
  }
  copy = versionTree('0.7.0', {'testdata/sdk/package.json': '{"devDependencies": {"@9l/playwright": "0.6.1"}}'});
  try {
    refuse(copy, '0.8.0', /release versions differ: .*fixture 0\.6\.1/);
  } finally {
    fs.rmSync(copy, {recursive: true, force: true});
  }
  // The same text twice, as in a comment, is not guessed at.
  copy = versionTree('0.7.0', {'packages/playwright/package.json': '{"name": "@9l/playwright", "version": "0.7.0", "x": {"version": "0.7.0"}}'});
  try {
    refuse(copy, '0.8.0', /packages\/playwright\/package\.json: expected the version declaration "version": "0\.7\.0" exactly once, found 2/);
  } finally {
    fs.rmSync(copy, {recursive: true, force: true});
  }
});

test('--set from the command line names what it changed and refuses misuse', () => {
  const script = path.join(root, 'scripts', 'release-version.cjs');
  const usage = spawnSync(process.execPath, [script, '--set'], {encoding: 'utf8'});
  assert.equal(usage.status, 2);
  assert.match(usage.stderr, /usage/);
  const older = spawnSync(process.execPath, [script, '--set', '0.0.1'], {encoding: 'utf8', cwd: root});
  assert.equal(older.status, 1);
  assert.match(older.stderr, /not later than the current version/);
  const print = spawnSync(process.execPath, [script], {encoding: 'utf8'});
  assert.equal(print.status, 0);
  assert.equal(print.stdout.trim(), releaseVersion());
});

// The documentation that names the release, in this repository.
const documentedFiles = [...new Set(['latest', 'beta'].flatMap(channel => documentation[channel].map(({file}) => file)))];
const declaredFiles = ['cmd/9l/main.go', 'packages/playwright/package.json', 'testdata/sdk/package.json', 'package-lock.json'];

test('the documentation names the release the declarations hold', () => {
  // After a release preparation, `node scripts/release-version.cjs --docs` fixes this.
  assert.deepEqual(documentationDrift(), []);
});

// A copy of this repository's declarations and release documentation.
function releaseTree() {
  const copy = fs.mkdtempSync(path.join(os.tmpdir(), 'release-docs-'));
  for (const file of [...declaredFiles, ...documentedFiles]) {
    fs.mkdirSync(path.dirname(path.join(copy, file)), {recursive: true});
    fs.copyFileSync(path.join(root, file), path.join(copy, file));
  }
  return copy;
}
// The stable release the documentation names, and the next stable release
// after the declared version. On a beta checkout the two differ from it.
const stableNamed = copy => documentedVersions(copy).find(entry => entry.channel === 'latest').versions[0];
const nextStable = current => {
  const [major, minor, patch] = current.split('-')[0].split('.').map(Number);
  return releaseChannel(current) === 'beta' ? `${major}.${minor}.${patch}` : `${major}.${minor}.${patch + 1}`;
};
const readAll = (copy, files) => Object.fromEntries(files.map(file => [file, fs.readFileSync(path.join(copy, file), 'utf8')]));
// The lines that differ between two texts with the same number of lines.
const changedLines = (before, after) => {
  const a = before.split('\n'), b = after.split('\n');
  assert.equal(a.length, b.length, 'no line was added or removed');
  return a.flatMap((line, i) => line === b[i] ? [] : [[line, b[i]]]);
};

test('--set moves the documentation of the release channel with the declarations, and only its version', () => {
  const copy = releaseTree();
  try {
    const current = releaseVersion(copy), named = stableNamed(copy);
    const [major, minor] = current.split('.').map(Number);
    const before = readAll(copy, documentedFiles);
    const betaBefore = documentedVersions(copy).filter(entry => entry.channel === 'beta');

    // A stable release: every stable mention moves, the beta example stays.
    const stable = nextStable(current);
    const result = setReleaseVersion(stable, {root: copy, refreshLockfile: fakeNpm([])});
    assert.deepEqual([...result.documentation].sort(), documentation.latest.map(({file}) => file).sort());
    for (const {channel, file, mention, versions} of documentedVersions(copy)) {
      if (channel === 'latest') assert.deepEqual([...new Set(versions)], [stable], `${file}: ${mention}`);
    }
    assert.deepEqual(documentedVersions(copy).filter(entry => entry.channel === 'beta'), betaBefore);
    assert.deepEqual(documentationDrift(copy), []);
    const afterStable = readAll(copy, documentedFiles);
    for (const file of documentedFiles) {
      // Putting the old version back restores every changed line: nothing else moved.
      for (const [was, now] of changedLines(before[file], afterStable[file])) assert.equal(now.replaceAll(stable, named), was, file);
    }
    const mentions = documentation.latest.reduce((n, {mentions}) => n + mentions.length, 0);
    assert.equal(documentedFiles.reduce((n, file) => n + changedLines(before[file], afterStable[file]).length, 0), mentions, 'one line per mention');

    // A beta: only the beta example moves; the stable mentions keep the stable release.
    const beta = `${major}.${minor + 2}.0-beta.1`;
    const second = setReleaseVersion(beta, {root: copy, refreshLockfile: fakeNpm([])});
    assert.deepEqual(second.documentation, documentation.beta.map(({file}) => file));
    for (const {channel, file, mention, versions} of documentedVersions(copy)) {
      assert.deepEqual([...new Set(versions)], [channel === 'beta' ? beta : stable], `${file}: ${mention}`);
    }
    assert.deepEqual(documentationDrift(copy), []);
  } finally {
    fs.rmSync(copy, {recursive: true, force: true});
  }
});

test('--docs brings drifted documentation to the declared version and reports what it changed', () => {
  const copy = releaseTree();
  try {
    // On a stable checkout the stable mentions follow the declared version;
    // on a beta checkout the beta example does.
    const current = releaseVersion(copy), beta = releaseChannel(current) === 'beta';
    const [file, mention, text] = beta
      ? ['docs/releases.md', 'For the CLI, download `v{version}` with', version => `For the CLI, download \`v${version}\` with`]
      : ['docs/install.md', 'gh release download v{version} --repo', version => `gh release download v${version} --repo`];
    const old = beta ? '0.1.0-beta.1' : '0.1.0';
    const target = path.join(copy, file);
    fs.writeFileSync(target, fs.readFileSync(target, 'utf8').replace(text(current), text(old)));
    assert.deepEqual(documentationDrift(copy), [`${file}: ${mention} names ${old}, not ${current}`]);
    assert.deepEqual(syncDocumentation({root: copy}), {version: current, files: [file]});
    assert.deepEqual(documentationDrift(copy), []);
    assert.deepEqual(syncDocumentation({root: copy}), {version: current, files: []});
  } finally {
    fs.rmSync(copy, {recursive: true, force: true});
  }
});

test('--set refuses reworded, repeated or later documentation before writing anything', () => {
  const refuse = (change, pattern) => {
    const copy = releaseTree();
    try {
      change(copy, stableNamed(copy));
      const snapshot = readAll(copy, [...declaredFiles, ...documentedFiles]);
      const calls = [];
      assert.throws(() => setReleaseVersion(nextStable(releaseVersion(copy)), {root: copy, refreshLockfile: fakeNpm(calls)}), pattern);
      assert.equal(calls.length, 0, 'npm must not run after a refusal');
      assert.deepEqual(readAll(copy, [...declaredFiles, ...documentedFiles]), snapshot);
    } finally {
      fs.rmSync(copy, {recursive: true, force: true});
    }
  };
  const edit = (copy, file, from, to) => {
    const source = fs.readFileSync(path.join(copy, file), 'utf8');
    assert.equal(source.split(from).length, 2, `${file} holds ${from} once`);
    fs.writeFileSync(path.join(copy, file), source.replace(from, to));
  };
  // Reworded: the mention is gone, so its version would have stayed behind.
  refuse((copy, v) => edit(copy, 'docs/sdk-bridge.md', `npm workspace at version \`${v}\``, `the workspace is at \`${v}\``),
    /docs\/sdk-bridge\.md: expected the release mention npm workspace at version `\{version\}` exactly once, found 0/);
  // Repeated: not guessed at.
  refuse((copy, v) => edit(copy, 'docs/install.md', `$Version = 'v${v}'`, `$Version = 'v${v}'\n$Version = 'v${v}'`),
    /docs\/install\.md: expected the release mention \$Version = 'v\{version\}' exactly once, found 2/);
  // Later than the release being set: the documentation would move backwards.
  refuse((copy, v) => edit(copy, 'README.md', `| CLI and \`@9l/playwright\` | ${v}, released`, '| CLI and `@9l/playwright` | 99.0.0, released'),
    /README\.md: the release mention .* names 99\.0\.0, later than /);
});

test('a mention with build metadata is refused in both channels, not partially rewritten', () => {
  for (const [channel, named, next] of [['latest', '0.7.0', '0.7.1'], ['beta', '0.7.0-beta.1', '0.7.0-beta.2'], ['beta', '0.7.0-beta', '0.7.0-beta.1']]) {
    const docs = {latest: [], beta: [], [channel]: [{file: 'doc.md', mentions: ['git tag -v v{version}']}]};
    for (const [suffix, accepted] of [['', true], ['+build', false], ['+1', false]]) {
      const text = `git tag -v v${named}${suffix}\n`;
      const copy = versionTree(named, {'doc.md': text});
      try {
        const calls = [];
        const set = () => setReleaseVersion(next, {root: copy, refreshLockfile: fakeNpm(calls), docs});
        if (accepted) {
          assert.deepEqual(documentationDrift(copy, docs), []);
          set();
          assert.equal(fs.readFileSync(path.join(copy, 'doc.md'), 'utf8'), `git tag -v v${next}\n`);
          continue;
        }
        const refused = /doc\.md: expected the release mention git tag -v v\{version\} exactly once, found 0/;
        assert.throws(() => documentationDrift(copy, docs), refused);
        assert.throws(set, refused);
        assert.equal(calls.length, 0, 'npm must not run after a refusal');
        assert.equal(releaseVersion(copy), named);
        assert.equal(fs.readFileSync(path.join(copy, 'doc.md'), 'utf8'), text);
      } finally {
        fs.rmSync(copy, {recursive: true, force: true});
      }
    }
  }
});

test('the launcher examples pin the launcher version, which is no later than the release', () => {
  const {version, drift} = launcherPins();
  assert.deepEqual(drift, []);
  assert.equal(releaseChannel(version), 'latest');
  assert.ok(compareVersions(version, releaseVersion()) <= 0, `launcher ${version} names an unprepared release`);
});

test('--launcher moves the manifest and every pin to the declared release, and refuses otherwise without writing', () => {
  const files = ['packages/cli/package.json', 'server.json', 'docs/install.md', 'docs/mcp.md'];
  const entry = (...versions) => JSON.stringify({version: versions[0], packages: [{version: versions[1]}]}, null, 2);
  const tree = (declared, pinned, mcp = `npx @9l/cli@${pinned} mcp\n@9l/cli@${pinned}\n`, registry = entry(pinned, pinned)) => versionTree(declared, {
    [files[0]]: `{\n  "name": "@9l/cli",\n  "version": "${pinned}"\n}\n`,
    [files[1]]: registry,
    [files[2]]: `9l-cli-${pinned}.tgz since 0.6.0\n`,
    [files[3]]: mcp,
  });
  const check = (copy, run) => {
    try { run(copy); } finally { fs.rmSync(copy, {recursive: true, force: true}); }
  };
  check(tree('0.7.1', '0.6.9'), copy => {
    // Preparing a release leaves the pin on the published one.
    const pinned = readAll(copy, files);
    setReleaseVersion('0.8.0', {root: copy, refreshLockfile: fakeNpm([]), docs: noDocs});
    assert.deepEqual(readAll(copy, files), pinned);

    assert.deepEqual(syncLauncher(copy), {from: '0.6.9', to: '0.8.0', files});
    assert.deepEqual(launcherPins(copy), {version: '0.8.0', drift: []});
    assert.equal(fs.readFileSync(path.join(copy, files[1]), 'utf8'), entry('0.8.0', '0.8.0'));
    assert.equal(fs.readFileSync(path.join(copy, files[2]), 'utf8'), '9l-cli-0.8.0.tgz since 0.6.0\n');
    assert.deepEqual(syncLauncher(copy).files, []);
    fs.appendFileSync(path.join(copy, files[3]), '@9l/cli@0.7.1\n');
    fs.writeFileSync(path.join(copy, files[1]), entry('0.8.0', '0.7.1'));
    assert.deepEqual(launcherPins(copy).drift, ['docs/mcp.md: @9l/cli@0.7.1, not 0.8.0', 'server.json: 0.7.1, not 0.8.0']);
  });
  for (const [args, reason] of [
    [['0.8.0-beta.1', '0.7.1'], /pins stable releases/],
    [['0.7.1', '0.8.0'], /names 0\.8\.0, later than 0\.7\.1/],
    [['0.8.0', '0.7.1', 'no example\n'], /docs\/mcp\.md: expected an @9l\/cli pin/],
    [['0.8.0', '0.7.1', undefined, entry('0.7.1', '0.7.0')], /server\.json: expected "version": "0\.7\.1" exactly twice/],
  ]) check(tree(...args), copy => {
    const before = readAll(copy, files);
    assert.throws(() => syncLauncher(copy), reason);
    assert.deepEqual(readAll(copy, files), before);
  });
});

test('a stable mention does not take the first part of a beta or of a longer version, and * stays on its line', () => {
  const copy = versionTree('0.7.0', {
    'doc.md': 'install x@0.7.0-beta.1 now\ninstall x@0.7.0 now\ninstall x@0.7.01 now\n| row | a, b with 0.7.0 |\n| other |\n with 0.6.0 |\n',
  });
  try {
    const docs = {latest: [{file: 'doc.md', mentions: ['install x@{version} now', '| row | * with {version} |']}], beta: [{file: 'doc.md', mentions: ['install x@{version} now']}]};
    assert.deepEqual(documentedVersions(copy, docs).map(({channel, versions}) => [channel, ...versions]), [['latest', '0.7.0'], ['latest', '0.7.0'], ['beta', '0.7.0-beta.1']]);
    setReleaseVersion('0.7.1', {root: copy, refreshLockfile: fakeNpm([]), docs});
    assert.equal(fs.readFileSync(path.join(copy, 'doc.md'), 'utf8'),
      'install x@0.7.0-beta.1 now\ninstall x@0.7.1 now\ninstall x@0.7.01 now\n| row | a, b with 0.7.1 |\n| other |\n with 0.6.0 |\n');
    assert.equal(compareVersions('0.7.1', releaseVersion(copy)), 0);
  } finally {
    fs.rmSync(copy, {recursive: true, force: true});
  }
});
