// Whether an SDK version is already on the registry, so a rerun of a release
// never tries to publish the same version twice.
const assert = require('node:assert/strict');
const {spawnSync} = require('node:child_process');

const name = '@9l/playwright';

// Registry history can contain prerelease names outside today's release
// channels. Check the version syntax independently of the channel policy.
const number = String.raw`(?:0|[1-9]\d*)`;
const prerelease = `(?:${number}|[0-9]*[A-Za-z-][0-9A-Za-z-]*)`;
const versionSyntax = new RegExp(String.raw`^${number}\.${number}\.${number}(?:-${prerelease}(?:\.${prerelease})*)?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`);

// Exactly this version is on the registry. It reads the package's version
// list, because `npm view name@version` fails the same way for a missing
// version and for an unreachable registry. A failed or malformed read throws:
// it never counts as an unpublished version.
function registryHas(version, run = spawnSync) {
  const view = run('npm', ['view', name, 'versions', '--json'], {encoding: 'utf8', timeout: 60000});
  assert(!view.error && view.status === 0, 'cannot read npm versions');
  let versions;
  try { versions = JSON.parse(view.stdout); } catch { /* rejected below */ }
  // Some npm releases print a single version as a string, not a list.
  if (typeof versions === 'string') versions = [versions];
  assert(Array.isArray(versions) && versions.length > 0 && versions.every(item =>
    typeof item === 'string' && item.length <= 256 && versionSyntax.test(item)), 'invalid npm versions');
  return versions.includes(version);
}

module.exports = {name, registryHas};
