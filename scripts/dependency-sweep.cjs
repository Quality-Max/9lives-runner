// Check every committed lockfile and Go module for published vulnerabilities.
//
//   node scripts/dependency-sweep.cjs --govulncheck <path> [--root <dir>]
//
// Exit 0: every target was checked and nothing reached the failure threshold.
// Exit 1: a vulnerability did. Exit 2: at least one target was not checked,
// so the sweep says nothing about it. An unreachable or malformed advisory
// source is never a clean result.
//
// Output holds counts, package names, severities and advisory IDs only. Tool
// output is parsed here and never printed.
const {execFile} = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');

const SEVERITIES = ['critical', 'high', 'moderate', 'low', 'info'];
const FAILING = new Set(['critical', 'high']);
// The Go code ships for these systems and compiles different files on each.
const GO_SYSTEMS = ['linux', 'darwin', 'windows'];
const REGISTRY = 'https://registry.npmjs.org/';
const LISTED = 40;

class Incomplete extends Error {}

function run(command, args, {cwd, env, timeout}) {
  return new Promise(resolve => {
    execFile(command, args, {cwd, env: {...process.env, ...env}, timeout, killSignal: 'SIGKILL', maxBuffer: 64 << 20, encoding: 'utf8'},
      (error, stdout) => resolve({status: error ? (typeof error.code === 'number' ? error.code : null) : 0, stdout}));
  });
}

const known = (value, pattern) => typeof value === 'string' && pattern.test(value) ? value : '(unprintable name)';
const packageName = value => known(value, /^[@A-Za-z0-9._~/-]{1,214}$/);

// npm exits 1 both for findings and for a failed request, so only a complete
// report counts. Its totals must agree with the packages it lists.
function readNpmAudit(status, stdout) {
  let report;
  try { report = JSON.parse(stdout); } catch { throw new Incomplete('npm audit did not return JSON'); }
  const counts = report?.metadata?.vulnerabilities;
  const listed = report?.vulnerabilities;
  if (![0, 1].includes(status) || report.error || report.auditReportVersion !== 2 || !counts || !listed || typeof listed !== 'object') {
    throw new Incomplete('npm audit did not return a complete report');
  }
  const findings = Object.values(listed).map(item => {
    if (!SEVERITIES.includes(item?.severity)) throw new Incomplete('npm audit reported an unknown severity');
    return {id: packageName(item.name), severity: item.severity, failing: FAILING.has(item.severity)};
  });
  for (const severity of SEVERITIES) {
    if (counts[severity] !== findings.filter(item => item.severity === severity).length) {
      throw new Incomplete('npm audit totals disagree with its findings');
    }
  }
  if ((status === 0) !== (findings.length === 0)) throw new Incomplete('npm audit exit status disagrees with its findings');
  return findings;
}

// govulncheck's JSON mode exits 0 with or without findings and prints one
// indented object per message. A finding whose first frame names a function is
// reachable from this code; others are only required or imported.
function readGovulncheck(status, stdout) {
  if (status !== 0) throw new Incomplete('govulncheck did not finish');
  let messages;
  try {
    // Only a message's own closing brace starts a line.
    messages = stdout.split(/(?<=^\})\r?\n/m).filter(part => part.trim()).map(part => JSON.parse(part));
  } catch { throw new Incomplete('govulncheck did not return JSON'); }
  if (!messages.some(message => message.config?.scan_level === 'symbol')) throw new Incomplete('govulncheck did not report a symbol scan');
  const reachable = new Map();
  for (const {finding} of messages) {
    if (!finding) continue;
    if (typeof finding.osv !== 'string' || !Array.isArray(finding.trace) || !finding.trace.length) throw new Incomplete('govulncheck returned a malformed finding');
    reachable.set(finding.osv, reachable.get(finding.osv) || Boolean(finding.trace[0].function));
  }
  return [...reachable].map(([osv, called]) => ({
    id: known(osv, /^[A-Z]+-[A-Za-z0-9-]{1,40}$/), severity: called ? 'reachable' : 'not called', failing: called,
  }));
}

async function tracked(root, name) {
  const {status, stdout} = await run('git', ['ls-files', '-z', '--', name, `**/${name}`], {cwd: root, timeout: 30_000});
  const files = status === 0 ? stdout.split('\0').filter(Boolean).sort() : [];
  if (!files.length) throw new Incomplete(`no committed ${name} was found`);
  return files;
}

async function sweep({root, govulncheck, registry = REGISTRY, goDatabase, runTool = run}) {
  const results = [];
  const check = async (target, work) => {
    try {
      results.push({target, state: 'checked', findings: await work()});
    } catch (error) {
      if (!(error instanceof Incomplete)) throw error;
      results.push({target, state: 'incomplete', reason: error.message, findings: []});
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
  for (const file of lists['package-lock.json']) {
    // The lockfile alone is read: nothing is installed and no script runs.
    await check(file, async () => {
      const args = ['audit', '--package-lock-only', '--ignore-scripts', '--json', '--audit-level=info', `--registry=${registry}`];
      const {status, stdout} = await runTool('npm', args, {cwd: path.join(root, path.dirname(file)), timeout: 120_000});
      return readNpmAudit(status, stdout);
    });
  }
  for (const file of lists['go.mod']) {
    for (const system of GO_SYSTEMS) {
      await check(`${file} (${system})`, async () => {
        const args = ['-format', 'json', ...(goDatabase ? ['-db', goDatabase] : []), './...'];
        const {status, stdout} = await runTool(govulncheck, args, {cwd: path.join(root, path.dirname(file)), env: {GOOS: system, CGO_ENABLED: '0'}, timeout: 300_000});
        return readGovulncheck(status, stdout);
      });
    }
  }
  return results;
}

function exitCode(results) {
  if (!results.length || results.some(result => result.state !== 'checked')) return 2;
  return results.some(result => result.findings.some(finding => finding.failing)) ? 1 : 0;
}

function render(results) {
  const verdict = ['PASS', 'FAIL', 'INCOMPLETE'][exitCode(results)];
  const lines = [`## Dependency sweep: ${verdict}`, '', '| Target | Result |', '| --- | --- |'];
  for (const {target, state, reason, findings} of results) {
    const failing = findings.filter(finding => finding.failing).length;
    lines.push(`| ${target} | ${state === 'checked' ? `${failing} failing, ${findings.length - failing} below the threshold` : `not checked: ${reason}`} |`);
  }
  const all = results.flatMap(({target, findings}) => findings.map(finding => ({target, ...finding})));
  all.sort((a, b) => Number(b.failing) - Number(a.failing));
  if (all.length) lines.push('');
  for (const {target, id, severity, failing} of all.slice(0, LISTED)) lines.push(`- ${failing ? 'FAIL' : 'note'}: ${id} (${severity}) in ${target}`);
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

module.exports = {sweep, render, exitCode, readNpmAudit, readGovulncheck};

if (require.main === module) {
  main(process.argv.slice(2)).then(code => { process.exitCode = code; }, error => {
    console.error(error.message === 'usage' ? 'usage: dependency-sweep.cjs --govulncheck <path> [--root <dir>]' : 'The dependency sweep could not run.');
    process.exitCode = 2;
  });
}
