// The CLI and @9l/playwright share one version and are released together
// from one v<version> tag. These are every place that version is declared.
const fs = require('node:fs');
const path = require('node:path');

// Stable releases and explicit beta prereleases are the supported channels.
const semver = /^(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)(?:-beta(?:\.(?:0|[1-9]\d*))?)?$/;

function releaseChannel(version) {
  if (!semver.test(version)) throw new Error('unsupported release version');
  return version.includes('-') ? 'beta' : 'latest';
}

function compareVersions(left, right) {
  releaseChannel(left);
  releaseChannel(right);
  const parts = version => version.split(/[-.]/).map(part => part === 'beta' ? part : BigInt(part));
  const a = parts(left), b = parts(right);
  for (let i = 0; i < 3; i++) {
    if (a[i] !== b[i]) return a[i] > b[i] ? 1 : -1;
  }
  if (a.length === 3 || b.length === 3) return Math.sign(b.length - a.length);
  const an = a[4] ?? -1n, bn = b[4] ?? -1n;
  return an === bn ? 0 : an > bn ? 1 : -1;
}

function declaredVersions(root = path.resolve(__dirname, '..')) {
  const source = fs.readFileSync(path.join(root, 'cmd/9l/main.go'), 'utf8');
  const read = file => JSON.parse(fs.readFileSync(path.join(root, file), 'utf8'));
  const lock = read('package-lock.json');
  return {
    cli: source.match(/^var version = "([^"]+)"$/m)?.[1],
    sdk: read('packages/playwright/package.json').version,
    lockfile: lock.packages?.['packages/playwright']?.version,
    fixture: read('testdata/sdk/package.json').devDependencies?.['@9l/playwright'],
  };
}

// The one release version, or an error naming the declarations that differ.
function releaseVersion(root) {
  const versions = declaredVersions(root);
  const distinct = new Set(Object.values(versions));
  if (distinct.size !== 1 || !semver.test(versions.cli || '')) {
    throw new Error(`release versions differ: ${Object.entries(versions).map(([where, version]) => `${where} ${version}`).join(', ')}`);
  }
  return versions.cli;
}

// The source files that declare the version, each with the one exact text
// that holds it. A file whose text is not found exactly once is not changed.
const declarations = [
  {file: 'cmd/9l/main.go', text: version => `var version = "${version}"`, anchored: true},
  {file: 'packages/playwright/package.json', text: version => `"version": "${version}"`},
  {file: 'testdata/sdk/package.json', text: version => `"@9l/playwright": "${version}"`},
];

// The documentation that names a release by number, by channel: `latest`
// mentions name the current stable release, `beta` mentions the current beta.
// In a mention, {version} stands for the version and * for other text on the
// same line. Each must be found exactly once in its file, so reworded
// documentation stops the update instead of keeping an old version. Versions
// that are history ("since 0.7.0") and the @playwright/test versions are not
// listed and stay manual. The @9l/cli launcher follows a release instead of
// preparing it; see syncLauncher.
const documentation = {
  latest: [
    {file: 'README.md', mentions: [
      '| CLI and `@9l/playwright` | {version}, released together',
      '| `@playwright/test` | * with {version} |',
    ]},
    {file: 'docs/compatibility.md', mentions: [
      'Install the matching {version} CLI and SDK together',
      '| `@playwright/test` | * with the {version} release |',
      '| CLI | {version} on macOS',
      '| SDK | `@9l/playwright` {version}, released with the CLI',
    ]},
    {file: 'docs/contracts.md', mentions: ['"cliVersion": "{version}"']},
    {file: 'docs/install.md', mentions: [
      '[@9l/playwright {version}](https://www.npmjs.com/package/@9l/playwright)',
      'npm install --save-dev @9l/playwright@{version} @playwright/test@',
      'with the {version} CLI and Chromium',
      'CLI v{version} is published for',
      'For the published `v{version}`',
      'gh release download v{version} --repo',
      'this example uses v{version}:',
      "$Version = 'v{version}'",
      'NINELIVES_VERSION=v{version} sh',
      '9l.run.ps1 -Version v{version}',
    ]},
    {file: 'docs/sdk-bridge.md', mentions: ['npm workspace at version `{version}`']},
    {file: 'docs/android-driver.md', mentions: ['Install the matching {version} CLI and `@9l/playwright` together']},
    {file: 'packages/playwright/README.md', mentions: [
      'npm install --save-dev @9l/playwright@{version} @playwright/test@',
      'With the {version} CLI',
      'Install the matching {version} CLI and `@9l/playwright` together',
    ]},
    {file: 'docs/releases.md', mentions: [
      'git tag -s v{version} -m "9lives {version}" origin/main',
      'git tag -v v{version}',
      'git push origin v{version}',
      'The commands above release CLI and SDK {version};',
    ]},
  ],
  beta: [
    {file: 'docs/releases.md', mentions: [
      'npm install --save-dev @9l/playwright@{version} @playwright/test@',
      'For the CLI, download `v{version}` with',
    ]},
  ],
};

const stableVersion = String.raw`(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)`;
const versionPattern = {
  // Not the first part of a longer version, of a beta or of a version with
  // build metadata, which no release uses: that mention is refused.
  latest: `${stableVersion}(?![\\w+-]|\\.\\d)`,
  beta: `${stableVersion}-beta(?:\\.(?:0|[1-9]\\d*))?(?![\\w+-]|\\.\\d)`,
};

// A mention as a pattern whose groups are, in order, its versions and its *
// texts, with the kind of each group.
function mentionPattern(mention, channel) {
  const kinds = [];
  const source = mention.split(/(\{version\}|\*)/).map(part => {
    if (part === '{version}') { kinds.push('version'); return `(${versionPattern[channel]})`; }
    if (part === '*') { kinds.push('text'); return '([^\\n]*?)'; }
    return part.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  }).join('');
  return {pattern: new RegExp(source, 'g'), kinds};
}

// Every documented mention with the versions it names now. A mention that
// is not found exactly once is an error naming the file and the mention.
function documentedVersions(root = path.resolve(__dirname, '..'), docs = documentation) {
  const found = [];
  for (const channel of ['latest', 'beta']) {
    for (const {file, mentions} of docs[channel] ?? []) {
      const source = fs.readFileSync(path.join(root, file), 'utf8');
      for (const mention of mentions) {
        const {pattern, kinds} = mentionPattern(mention, channel);
        const matches = [...source.matchAll(pattern)];
        if (matches.length !== 1) throw new Error(`${file}: expected the release mention ${mention} exactly once, found ${matches.length}`);
        found.push({channel, file, mention, versions: matches[0].slice(1).filter((_, i) => kinds[i] === 'version')});
      }
    }
  }
  return found;
}

// The files that name the release in `channel`, rewritten to name `version`.
// Nothing is written here. A mention of a later release than `version` is
// refused: the documentation would move backwards.
function documentationEdits(version, {root = path.resolve(__dirname, '..'), docs = documentation} = {}) {
  const channel = releaseChannel(version);
  for (const {channel: where, file, mention, versions} of documentedVersions(root, docs)) {
    const later = where === channel && versions.find(named => compareVersions(named, version) > 0);
    if (later) throw new Error(`${file}: the release mention ${mention} names ${later}, later than ${version}`);
  }
  const edits = [];
  for (const {file, mentions} of docs[channel] ?? []) {
    const source = fs.readFileSync(path.join(root, file), 'utf8');
    let content = source;
    for (const mention of mentions) {
      const {pattern, kinds} = mentionPattern(mention, channel);
      const parts = mention.split(/\{version\}|\*/);
      content = content.replace(pattern, (...match) => parts.map((part, i) => i === 0 ? part : (kinds[i - 1] === 'version' ? version : match[i]) + part).join(''));
    }
    if (content !== source) edits.push({file, content});
  }
  return edits;
}

// The mentions that do not name the release the declarations hold. For a
// beta, the stable mentions keep the last stable release and must agree.
function documentationDrift(root = path.resolve(__dirname, '..'), docs = documentation) {
  const current = releaseVersion(root), channel = releaseChannel(current);
  const found = documentedVersions(root, docs);
  const stable = found.filter(entry => entry.channel === 'latest').flatMap(entry => entry.versions);
  const expected = where => where === channel ? current : where === 'latest' ? stable[0] : undefined;
  return found.flatMap(({channel: where, file, mention, versions}) => versions
    .filter(named => expected(where) !== undefined && named !== expected(where))
    .map(named => `${file}: ${mention} names ${named}, not ${expected(where)}`));
}

// syncDocumentation brings the mentions of the current release's channel to
// the version the declarations hold, and reports the files it changed.
function syncDocumentation({root = path.resolve(__dirname, '..'), docs = documentation} = {}) {
  const version = releaseVersion(root);
  const edits = documentationEdits(version, {root, docs});
  for (const {file, content} of edits) fs.writeFileSync(path.join(root, file), content);
  return {version, files: edits.map(({file}) => file)};
}

// setReleaseVersion moves every declaration from the current release version
// to next and the documentation that names next's channel to next, then
// refreshes the lockfile through npm, so the lockfile is never edited by
// hand. It refuses a version that is not supported, not later than the
// current one, a tree whose declarations already differ, or documentation
// whose mentions are missing or repeated. It checks every file before
// writing any, and checks the result.
function setReleaseVersion(next, {root = path.resolve(__dirname, '..'), refreshLockfile = defaultRefreshLockfile, docs = documentation} = {}) {
  releaseChannel(next);
  const current = releaseVersion(root);
  if (compareVersions(next, current) <= 0) throw new Error(`${next} is not later than the current version ${current}`);
  const edits = declarations.map(({file, text, anchored}) => {
    const source = fs.readFileSync(path.join(root, file), 'utf8');
    const from = text(current);
    const count = anchored ? source.split('\n').filter(line => line === from).length : source.split(from).length - 1;
    if (count !== 1) throw new Error(`${file}: expected the version declaration ${from} exactly once, found ${count}`);
    return {file, content: source.replace(from, text(next))};
  });
  const documented = documentationEdits(next, {root, docs});
  for (const {file, content} of [...edits, ...documented]) fs.writeFileSync(path.join(root, file), content);
  refreshLockfile(root);
  const result = releaseVersion(root);
  if (result !== next) throw new Error(`release version is ${result} after the update, not ${next}`);
  return {from: current, to: next, files: [...declarations.map(({file}) => file), 'package-lock.json'], documentation: documented.map(({file}) => file)};
}

// The @9l/cli launcher downloads the release named by its own version, and its
// CI check runs that release. Its pin can therefore move only after the
// release is published, so --set leaves it alone. Its client examples pin the
// same version, and so does the MCP Registry entry, twice: its own version
// and that of the npm package it runs.
const launcher = {
  manifest: 'packages/cli/package.json',
  registry: 'server.json',
  docs: ['docs/install.md', 'docs/mcp.md'],
  pin: /(@9l\/cli@|9l-cli-)(\d+\.\d+\.\d+(?:-[\w.]*\w)?)/g,
};

// The launcher's version and every documented pin that names another one.
function launcherPins(root = path.resolve(__dirname, '..')) {
  const {version} = JSON.parse(fs.readFileSync(path.join(root, launcher.manifest), 'utf8'));
  const drift = launcher.docs.flatMap(file => {
    const pins = [...fs.readFileSync(path.join(root, file), 'utf8').matchAll(launcher.pin)];
    if (!pins.length) throw new Error(`${file}: expected an @9l/cli pin, found none`);
    return pins.filter(pin => pin[2] !== version).map(pin => `${file}: ${pin[0]}, not ${version}`);
  });
  const entry = JSON.parse(fs.readFileSync(path.join(root, launcher.registry), 'utf8'));
  for (const named of [entry.version, ...entry.packages.map(item => item.version)]) {
    if (named !== version) drift.push(`${launcher.registry}: ${named}, not ${version}`);
  }
  return {version, drift};
}

// syncLauncher moves the launcher, its registry entry and its documented pins to the declared
// stable release. It checks every file before writing any. It cannot tell
// whether that release is published: the launcher workflow does.
function syncLauncher(root = path.resolve(__dirname, '..')) {
  const version = releaseVersion(root);
  if (releaseChannel(version) !== 'latest') throw new Error(`the launcher pins stable releases, not ${version}`);
  const {version: from} = launcherPins(root);
  if (compareVersions(from, version) > 0) throw new Error(`the launcher names ${from}, later than ${version}`);
  const declaration = `"version": "${from}"`;
  const edits = [[launcher.manifest, 1, 'once'], [launcher.registry, 2, 'twice']].map(([file, count, times]) => {
    const source = fs.readFileSync(path.join(root, file), 'utf8');
    if (source.split(declaration).length !== count + 1) throw new Error(`${file}: expected ${declaration} exactly ${times}`);
    return {file, source, content: source.replaceAll(declaration, `"version": "${version}"`)};
  });
  for (const file of launcher.docs) {
    const source = fs.readFileSync(path.join(root, file), 'utf8');
    edits.push({file, source, content: source.replace(launcher.pin, `$1${version}`)});
  }
  const changed = edits.filter(({source, content}) => source !== content);
  for (const {file, content} of changed) fs.writeFileSync(path.join(root, file), content);
  return {from, to: version, files: changed.map(({file}) => file)};
}

function defaultRefreshLockfile(root) {
  const {spawnSync} = require('node:child_process');
  const npm = process.platform === 'win32' ? 'npm.cmd' : 'npm';
  const run = spawnSync(npm, ['install', '--package-lock-only', '--ignore-scripts', '--no-audit', '--no-fund'], {cwd: root, stdio: 'inherit', shell: process.platform === 'win32'});
  if (run.status !== 0) throw new Error('npm install --package-lock-only failed; the version declarations were already updated');
}

module.exports = {semver, declaredVersions, releaseVersion, releaseChannel, compareVersions, setReleaseVersion, documentation, documentedVersions, documentationDrift, syncDocumentation, launcherPins, syncLauncher};

// node scripts/release-version.cjs          prints the release version
// node scripts/release-version.cjs --set V  sets every declaration, and the
//                                           documentation that names the release, to V
// node scripts/release-version.cjs --docs   brings that documentation to the declared version
// node scripts/release-version.cjs --launcher  moves the @9l/cli pin and server.json to the
//                                           declared version, after that release is published
if (require.main === module) {
  const args = process.argv.slice(2);
  const named = files => files.length ? files.join(', ') : 'no file (already current)';
  try {
    if (args.length === 0) {
      console.log(releaseVersion());
    } else if (args.length === 2 && args[0] === '--set') {
      const {from, to, files, documentation: documented} = setReleaseVersion(args[1]);
      console.log(`Release version ${from} -> ${to} in ${files.join(', ')}.`);
      console.log(`Documentation naming the ${releaseChannel(to) === 'beta' ? 'beta' : 'stable'} release: ${named(documented)}.`);
      console.log('Still by hand: the CHANGELOG.md section and summary, and the rest of the release-day README checklist in docs/releases.md.');
    } else if (args.length === 1 && args[0] === '--docs') {
      const {version, files} = syncDocumentation();
      console.log(`Documentation naming release ${version}: ${named(files)}.`);
    } else if (args.length === 1 && args[0] === '--launcher') {
      const {from, to, files} = syncLauncher();
      console.log(`Launcher ${from} -> ${to}: ${named(files)}.`);
    } else {
      console.error('usage: node scripts/release-version.cjs [--set <version> | --docs | --launcher]');
      process.exit(2);
    }
  } catch (error) {
    console.error(`release-version: ${error.message}`);
    process.exit(1);
  }
}
