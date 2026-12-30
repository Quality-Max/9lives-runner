// The MCP Registry contract: what server.json must say about the @9l/cli
// launcher, and whether a version may still be published. Nothing here
// publishes, signs in or writes; publication needs a maintainer's approval
// and a workflow that does not exist yet (docs/releases.md).
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {isDeepStrictEqual} = require('node:util');
const {releaseVersion, releaseChannel, compareVersions, launcherPins} = require('./release-version.cjs');

const schemaURL = 'https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json';
const serverName = 'io.github.Quality-Max/9lives';
const npmBase = 'https://registry.npmjs.org';
const registryBase = 'https://registry.modelcontextprotocol.io';
const official = 'io.modelcontextprotocol.registry/official';
const bodyLimit = 1 << 20;

class ContractError extends Error {}
const refuse = message => { throw new ContractError(message); };
const same = (actual, expected, what) => {
  if (!isDeepStrictEqual(actual, expected)) refuse(`${what} must be ${JSON.stringify(expected)}`);
};

// The command a registry client starts: runtime, its arguments, the exact
// package, then the package's arguments.
function invocation(entry) {
  const [item] = entry.packages;
  // checkContract admits positional arguments only.
  const values = list => list.map(arg => arg.value);
  return [item.runtimeHint, ...values(item.runtimeArguments), `${item.identifier}@${item.version}`, ...values(item.packageArguments)];
}

// Check server.json against the launcher it names, offline. The launcher pin
// follows a published release, so it may be behind the declared version;
// `release` requires them to be equal, as a publication must.
function checkContract({root = path.resolve(__dirname, '..'), release = false} = {}) {
  const read = file => JSON.parse(fs.readFileSync(path.join(root, file), 'utf8'));
  const entry = read('server.json'), manifest = read('packages/cli/package.json');
  const version = manifest.version, declared = releaseVersion(root);
  same(entry.$schema, schemaURL, 'server.json $schema');
  same(entry.name, serverName, 'server.json name');
  same(manifest.name, '@9l/cli', 'launcher package name');
  // The registry proves ownership by reading mcpName from the npm package.
  same(manifest.mcpName, entry.name, 'packages/cli/package.json mcpName');
  same(entry.version, version, 'server.json version');
  same(entry.repository?.source, 'github', 'server.json repository source');
  same(entry.repository?.id, '1410483034', 'server.json repository id');
  same(entry.repository?.url, manifest.repository.url.replace(/^git\+/, '').replace(/\.git$/, ''), 'server.json repository url');
  same(entry.repository.subfolder, manifest.repository.directory, 'server.json repository subfolder');
  same(entry.packages, [{
    registryType: 'npm', registryBaseUrl: npmBase, identifier: manifest.name, version, runtimeHint: 'npx',
    runtimeArguments: [{type: 'positional', value: '-y'}],
    packageArguments: [{type: 'positional', value: 'mcp'}],
    transport: {type: 'stdio'},
  }], 'server.json packages');
  same(entry.remotes, undefined, 'server.json remotes');
  if (releaseChannel(version) !== 'latest') refuse(`the registry entry names a stable release, not ${version}`);
  if (compareVersions(version, declared) > 0) refuse(`the registry entry names ${version}, later than the declared ${declared}`);
  if (release) {
    if (version !== declared) refuse(`the registry entry names ${version}, not the release version ${declared}`);
    const {drift} = launcherPins(root);
    if (drift.length) refuse(`launcher pins differ: ${drift.join(', ')}`);
  }
  return entry;
}

// The JSON at url, or undefined for a 404. Anything else is an error: an
// unreachable registry is never read as "not published".
async function lookup(url, what, fetcher) {
  let response, text = '';
  try {
    response = await fetcher(url, {redirect: 'error', signal: AbortSignal.timeout(30_000)});
    if (response.status === 404) {
      await response.body?.cancel();
      return undefined;
    }
    if (response.status === 200) {
      const chunks = [];
      let size = 0;
      for await (const chunk of response.body) {
        if ((size += chunk.length) > bodyLimit) refuse(`${what} answered with too much data`);
        chunks.push(chunk);
      }
      text = Buffer.concat(chunks).toString();
    }
  } catch (error) {
    if (error instanceof ContractError) throw error;
    refuse(`${what} could not be read`);
  }
  if (response.status !== 200) {
    await response.body?.cancel();
    refuse(`${what} answered HTTP ${response.status}`);
  }
  try {
    const document = JSON.parse(text);
    assert(document && typeof document === 'object' && !Array.isArray(document));
    return document;
  } catch {
    return refuse(`${what} did not answer with a JSON object`);
  }
}

// A registry answer's entry and status, with the identity it must have.
function registered(document, entry, what) {
  const {server, _meta} = document, meta = _meta?.[official];
  if (server?.name !== entry.name || typeof server.version !== 'string' || server.version.length > 128 ||
      !['active', 'deprecated', 'deleted'].includes(meta?.status)) {
    refuse(`${what} answered with an unexpected document`);
  }
  return {server, status: meta.status};
}

// Decide what a publication of `entry` would have to do, from anonymous
// reads only: 'publish' when npm serves the package and the registry has no
// such version, 'skip' when the registry already holds this entry. Every
// other state is refused with its reason.
async function publicationState(entry, {fetcher = fetch} = {}) {
  const {identifier, version} = entry.packages[0];
  const npm = await lookup(`${npmBase}/${identifier.replace('/', '%2f')}/${version}`, 'npm', fetcher);
  if (!npm) refuse(`npm does not serve ${identifier}@${version}`);
  if (npm.name !== identifier || npm.version !== version) refuse('npm answered with another package or version');
  if (npm.mcpName !== entry.name) refuse(`the published ${identifier}@${version} does not name ${entry.name} in mcpName`);

  const versions = `${registryBase}/v0.1/servers/${encodeURIComponent(entry.name)}/versions`;
  const existing = await lookup(`${versions}/${encodeURIComponent(entry.version)}`, 'the MCP Registry', fetcher);
  if (existing) {
    const {server, status} = registered(existing, entry, 'the MCP Registry');
    // A published version is immutable, so other contents need a new version.
    if (!isDeepStrictEqual(server, entry)) refuse(`the MCP Registry already has ${entry.version} with different contents`);
    if (status !== 'active') refuse(`the MCP Registry has ${entry.version} with status ${JSON.stringify(status)}`);
    return 'skip';
  }
  const newest = await lookup(`${versions}/latest`, 'the MCP Registry', fetcher);
  if (newest) {
    const {server, status} = registered(newest, entry, 'the MCP Registry');
    if (status !== 'active') refuse(`the MCP Registry has latest status ${JSON.stringify(status)}`);
    let order;
    try { order = compareVersions(server.version, entry.version); } catch { refuse('the MCP Registry names an unsupported latest version'); }
    if (order >= 0) refuse(`the MCP Registry already lists ${server.version}, not earlier than ${entry.version}`);
  }
  return 'publish';
}

module.exports = {ContractError, serverName, schemaURL, invocation, checkContract, publicationState};

// node scripts/mcp-registry.cjs            checks server.json, offline
// node scripts/mcp-registry.cjs --release  also requires the release version
// node scripts/mcp-registry.cjs --state    also reads npm and the registry and
//                                          prints publish or skip; publishes nothing
if (require.main === module) {
  (async () => {
    const args = process.argv.slice(2);
    if (args.length > 1 || (args.length === 1 && !['--release', '--state'].includes(args[0]))) {
      console.error('usage: node scripts/mcp-registry.cjs [--release | --state]');
      process.exitCode = 2;
      return;
    }
    const entry = checkContract({release: args.length === 1});
    console.log(`${entry.name} ${entry.version}: ${invocation(entry).join(' ')}`);
    if (args[0] === '--state') console.log(`Publication state: ${await publicationState(entry)}`);
  })().catch(error => {
    console.error(`mcp-registry: ${error.message}`);
    process.exitCode = 1;
  });
}
