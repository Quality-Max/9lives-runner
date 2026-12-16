const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {spawnSync} = require('node:child_process');
const {semver, releaseVersion, releaseChannel} = require('./release-version.cjs');

// Verify a release tag before anything is built or published. One
// v<version> tag releases the CLI and @9l/playwright together, so it must
// equal every declared version. Outputs `version` for the workflow.
try {
  const root = path.resolve(__dirname, '..');
  const tag = process.env.GITHUB_REF_NAME;
  assert.equal(process.env.GITHUB_REF_TYPE, 'tag');
  // A rename keeps the repository ID. Reusing an old name must not
  // authorize a different repository, including the original Python CLI.
  const repository = process.env.GITHUB_REPOSITORY;
  assert.equal(process.env.GITHUB_REPOSITORY_ID, '1410483034');
  assert.ok(['Quality-Max/9lives-runner', 'Quality-Max/9lives'].includes(repository));
  assert.equal(process.env.REPOSITORY_PRIVATE, 'false');
  assert.match(tag, /^v/);
  assert.match(tag.slice(1), semver);
  const version = releaseVersion(root);
  assert.equal(tag, `v${version}`);
  const manifest = JSON.parse(fs.readFileSync(path.join(root, 'packages/playwright/package.json')));
  assert.equal(manifest.name, '@9l/playwright');
  assert.equal(manifest.license, 'Apache-2.0');
  assert.equal(manifest.repository.url, `git+https://github.com/${repository}.git`);
  assert.notEqual(manifest.private, true);
  const ancestor = spawnSync('git', ['merge-base', '--is-ancestor', 'HEAD', 'origin/main'], {cwd: root, stdio: 'ignore'});
  assert.equal(ancestor.status, 0);
  if (process.env.GITHUB_OUTPUT) fs.appendFileSync(process.env.GITHUB_OUTPUT, `version=${version}\nprerelease=${releaseChannel(version) === 'beta'}\n`);
  console.log(`Release ${version}: tag, CLI and SDK versions, public repository and main ancestry verified`);
} catch {
  console.error('Release rejected: require a stable or beta version tag on public main history that equals the CLI and SDK versions');
  process.exitCode = 1;
}
