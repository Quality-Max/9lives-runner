// Check every committed lockfile and Go module for published vulnerabilities.
//
//   node scripts/dependency-sweep.cjs --govulncheck <path> [--root <dir>]
//
// Exit 0: every target was checked and nothing reached the failure threshold.
// Exit 1: a vulnerability did. Exit 2: at least one target was not checked,
// so the sweep says nothing about it. An unreachable or malformed advisory
// source is never a clean result.
//
// Output holds counts, severities and encoded target, package and advisory
// names only. Tool output is parsed here and never printed.
const {execFile} = require('node:child_process');
const {createHash} = require('node:crypto');
const fs = require('node:fs');
const path = require('node:path');

const SEVERITIES = ['critical', 'high', 'moderate', 'low', 'info'];
const FAILING = new Set(['critical', 'high']);
// The Go code ships for these systems and compiles different files on each.
const GO_SYSTEMS = ['linux', 'darwin', 'windows'];
const REGISTRY = 'https://registry.npmjs.org/';
const GO_DATABASE = 'https://vuln.go.dev';
// Together these bound the report. More targets than this are not checked,
// which leaves the sweep incomplete.
const LISTED = 40;
const MAX_TARGETS = 40;
const LABEL = 120;

class Incomplete extends Error {}

function run(command, args, {cwd, env, timeout}) {
  return new Promise(resolve => {
    execFile(command, args, {cwd, env: {...process.env, ...env}, timeout, killSignal: 'SIGKILL', maxBuffer: 64 << 20, encoding: 'utf8'},
      (error, stdout) => resolve({status: error ? (typeof error.code === 'number' ? error.code : null) : 0, stdout}));
  });
}

const record = value => value !== null && typeof value === 'object' && !Array.isArray(value);
const text = value => typeof value === 'string' && value !== '';
const optionalText = value => value === undefined || typeof value === 'string';
const count = value => Number.isSafeInteger(value) && value >= 0;
const PACKAGE = /^(@[A-Za-z0-9._~-]+\/)?[A-Za-z0-9._~-]+$/;
const ADVISORY = /^[A-Z]+-[A-Za-z0-9-]+$/;

// Names come from the repository and from advisory data. Every byte outside a
// plain set becomes %XX, so a name cannot add a line, a table cell, markup or a
// mention, and two names never read the same. A long name keeps its start and a
// digest of the whole; "[" marks it, because the plain set has no "[".
function label(value) {
  const encoded = [...Buffer.from(value)].map(byte => {
    const character = String.fromCharCode(byte);
    return /[A-Za-z0-9@._+/~-]/.test(character) ? character : `%${byte.toString(16).toUpperCase().padStart(2, '0')}`;
  }).join('');
  if (encoded.length <= LABEL) return encoded;
  return `${encoded.slice(0, LABEL - 24)}[sha256:${createHash('sha256').update(value).digest('hex').slice(0, 15)}]`;
}

// npm exits 1 both for findings and for a failed request, so only a complete
// report counts: its totals must agree with the packages it lists, and it must
// have read as many packages as the lockfile holds.
function readNpmAudit(status, stdout, packages) {
  let report;
  try { report = JSON.parse(stdout); } catch { throw new Incomplete('npm audit did not return JSON'); }
  const counts = report?.metadata?.vulnerabilities;
  const listed = report?.vulnerabilities;
  if (![0, 1].includes(status) || !record(report) || 'error' in report || report.auditReportVersion !== 2 || !record(counts) || !record(listed)) {
    throw new Incomplete('npm audit did not return a complete report');
  }
  if (!count(packages) || report.metadata.dependencies?.total !== packages) throw new Incomplete('npm audit did not read the whole lockfile');
  const findings = Object.entries(listed).map(([name, item]) => {
    if (!record(item) || item.name !== name || !PACKAGE.test(name) || !SEVERITIES.includes(item.severity) ||
        !Array.isArray(item.via) || !item.via.length || !item.via.every(via => text(via) || record(via)) ||
        !Array.isArray(item.nodes) || !item.nodes.length || !item.nodes.every(text)) {
      throw new Incomplete('npm audit returned a malformed finding');
    }
    return {id: name, severity: item.severity, failing: FAILING.has(item.severity)};
  });
  if (Object.keys(counts).length !== SEVERITIES.length + 1 || counts.total !== findings.length ||
      !SEVERITIES.every(severity => count(counts[severity]) && counts[severity] === findings.filter(item => item.severity === severity).length)) {
    throw new Incomplete('npm audit totals disagree with its findings');
  }
  if ((status === 0) !== (findings.length === 0)) throw new Incomplete('npm audit exit status disagrees with its findings');
  return findings;
}

// The packages a lockfile lists, without its own root entry.
function lockedPackages(file) {
  let lock;
  try { lock = JSON.parse(fs.readFileSync(file, 'utf8')); } catch { throw new Incomplete('the lockfile is not readable JSON'); }
  if (!record(lock?.packages)) throw new Incomplete('the lockfile has no packages section');
  return Object.keys(lock.packages).filter(name => name !== '').length;
}

// A finding names a module, then a package once that is imported, then a
// function and the calls leading to it once that is reachable. A frame that
// skips a level proves nothing about the ones below it.
function frameLevel(frame) {
  if (!record(frame) || !text(frame.module) || ![frame.version, frame.package, frame.function, frame.receiver].every(optionalText)) return null;
  if (frame.position !== undefined && !record(frame.position)) return null;
  if (frame.function) return frame.package ? 'symbol' : null;
  if (frame.receiver || frame.position) return null;
  return frame.package ? 'package' : 'module';
}

// govulncheck's JSON mode exits 0 with or without findings and prints one
// indented object per message, each with exactly one field.
function readGovulncheck(status, stdout, database = GO_DATABASE) {
  if (status !== 0) throw new Incomplete('govulncheck did not finish');
  let messages;
  try {
    // Only a message's own closing brace starts a line.
    messages = stdout.split(/(?<=^\})\r?\n/m).filter(part => part.trim()).map(part => JSON.parse(part));
  } catch { throw new Incomplete('govulncheck did not return JSON'); }
  const kinds = {config: [], SBOM: [], progress: [], osv: [], finding: []};
  for (const message of messages) {
    const [kind, ...others] = record(message) ? Object.keys(message) : [];
    if (others.length || !Object.hasOwn(kinds, kind ?? '') || !record(message[kind])) throw new Incomplete('govulncheck returned an unknown message');
    kinds[kind].push(message[kind]);
  }
  const [config] = kinds.config;
  if (kinds.config.length !== 1 || messages[0].config !== config || config.protocol_version !== 'v1.0.0' || config.scanner_name !== 'govulncheck' ||
      !/^v\d+\.\d+\.\d+$/.test(config.scanner_version) || config.db !== database || !text(config.db_last_modified) || Number.isNaN(Date.parse(config.db_last_modified)) ||
      !/^go\d+\.\d+/.test(config.go_version) || config.scan_level !== 'symbol' || config.scan_mode !== 'source') {
    throw new Incomplete('govulncheck did not describe a symbol scan of the source');
  }
  const [sbom] = kinds.SBOM;
  if (kinds.SBOM.length !== 1 || sbom.go_version !== config.go_version || !Array.isArray(sbom.roots) || !sbom.roots.length || !sbom.roots.every(text) ||
      !Array.isArray(sbom.modules) || !sbom.modules.length || !sbom.modules.every(module => record(module) && text(module.path))) {
    throw new Incomplete('govulncheck did not list the packages it scanned');
  }
  if (!kinds.osv.every(osv => text(osv.id) && ADVISORY.test(osv.id))) throw new Incomplete('govulncheck returned a malformed advisory');
  const advisories = new Set(kinds.osv.map(osv => osv.id));
  const reachable = new Map();
  for (const {osv, trace} of kinds.finding) {
    const levels = Array.isArray(trace) ? trace.map(frameLevel) : [];
    if (!advisories.has(osv) || !levels.length || levels.includes(null) || (levels.length > 1 && levels.some(level => level !== 'symbol'))) {
      throw new Incomplete('govulncheck returned a malformed finding');
    }
    reachable.set(osv, reachable.get(osv) || levels[0] === 'symbol');
  }
  return [...reachable].map(([id, called]) => ({id, severity: called ? 'reachable' : 'not called', failing: called}));
}

async function tracked(root, name) {
  const {status, stdout} = await run('git', ['ls-files', '-z', '--', name, `**/${name}`], {cwd: root, timeout: 30_000});
  const files = status === 0 ? stdout.split('\0').filter(Boolean).sort() : [];
  // git's bytes were decoded as UTF-8; a replaced byte no longer names a file.
  if (files.some(file => file.includes('\uFFFD'))) throw new Incomplete(`a committed ${name} has an unreadable path`);
  if (!files.length) throw new Incomplete(`no committed ${name} was found`);
  return files;
}

async function sweep({root, govulncheck, registry = REGISTRY, goDatabase, runTool = run}) {
  const results = [];
  const check = async (target, work, system) => {
    try {
      results.push({target, system, state: 'checked', findings: await work()});
    } catch (error) {
      if (!(error instanceof Incomplete)) throw error;
      results.push({target, system, state: 'incomplete', reason: error.message, findings: []});
    }
  };
  const lists = {};
  for (const name of ['package-lock.json', 'go.mod']) {
    try { lists[name] = await tracked(root, name); } catch (error) {
      if (!(error instanceof Incomplete)) throw error;
      lists[name] = [];
      results.push({target: name, state: 'incomplete', reason: error.message, findings: []});
    }
  }
  const planned = results.length + lists['package-lock.json'].length + lists['go.mod'].length * GO_SYSTEMS.length;
  if (planned > MAX_TARGETS) {
    return [{target: 'all-targets', state: 'incomplete', reason: `${planned} targets exceed the limit of ${MAX_TARGETS}`, findings: []}];
  }
  for (const file of lists['package-lock.json']) {
    // The lockfile alone is read: nothing is installed and no script runs.
    await check(file, async () => {
      const packages = lockedPackages(path.join(root, file));
      const args = ['audit', '--package-lock-only', '--ignore-scripts', '--json', '--audit-level=info', `--registry=${registry}`];
      const {status, stdout} = await runTool('npm', args, {cwd: path.join(root, path.dirname(file)), timeout: 120_000});
      return readNpmAudit(status, stdout, packages);
    });
  }
  for (const file of lists['go.mod']) {
    for (const system of GO_SYSTEMS) {
      await check(file, async () => {
        const args = ['-format', 'json', ...(goDatabase ? ['-db', goDatabase] : []), './...'];
        const {status, stdout} = await runTool(govulncheck, args, {cwd: path.join(root, path.dirname(file)), env: {GOOS: system, CGO_ENABLED: '0'}, timeout: 300_000});
        return readGovulncheck(status, stdout, goDatabase);
      }, system);
    }
  }
  return results;
}

function exitCode(results) {
  if (!results.length || results.length > MAX_TARGETS || results.some(result => result.state !== 'checked')) return 2;
  return results.some(result => result.findings.some(finding => finding.failing)) ? 1 : 0;
}

// The console and the job summary get the same text. Code spans keep encoded
// names literal in Markdown; everything else printed here is fixed wording.
function render(results) {
  const verdict = ['PASS', 'FAIL', 'INCOMPLETE'][exitCode(results)];
  const name = ({target, system}) => `\`${label(target)}\`${system ? ` (${system})` : ''}`;
  const lines = [`## Dependency sweep: ${verdict}`, '', '| Target | Result |', '| --- | --- |'];
  for (const result of results.slice(0, MAX_TARGETS)) {
    const {state, reason, findings} = result;
    const failing = findings.filter(finding => finding.failing).length;
    lines.push(`| ${name(result)} | ${state === 'checked' ? `${failing} failing, ${findings.length - failing} below the threshold` : `not checked: ${reason}`} |`);
  }
  if (results.length > MAX_TARGETS) lines.push(`| ${results.length - MAX_TARGETS} more targets | not shown |`);
  const all = results.flatMap(result => result.findings.map(finding => ({...finding, name: name(result)})));
  all.sort((a, b) => Number(b.failing) - Number(a.failing));
  if (all.length) lines.push('');
  for (const {name, id, severity, failing} of all.slice(0, LISTED)) lines.push(`- ${failing ? 'FAIL' : 'note'}: \`${label(id)}\` (${severity}) in ${name}`);
  if (all.length > LISTED) lines.push(`- ${all.length - LISTED} more not listed`);
  return `${lines.join('\n')}\n`;
}

async function main(argv) {
  const options = {root: path.resolve(__dirname, '..')};
  for (let i = 0; i < argv.length; i += 2) {
    const name = {'--root': 'root', '--govulncheck': 'govulncheck'}[argv[i]];
    if (!name || !argv[i + 1]) throw new Error('usage');
    options[name] = path.resolve(argv[i + 1]);
  }
  if (!options.govulncheck) throw new Error('usage');
  const results = await sweep(options);
  const report = render(results);
  process.stdout.write(report);
  if (process.env.GITHUB_STEP_SUMMARY) fs.appendFileSync(process.env.GITHUB_STEP_SUMMARY, report);
  return exitCode(results);
}

module.exports = {sweep, render, exitCode, label, readNpmAudit, readGovulncheck, MAX_TARGETS};

if (require.main === module) {
  main(process.argv.slice(2)).then(code => { process.exitCode = code; }, error => {
    console.error(error.message === 'usage' ? 'usage: dependency-sweep.cjs --govulncheck <path> [--root <dir>]' : 'The dependency sweep could not run.');
    process.exitCode = 2;
  });
}
