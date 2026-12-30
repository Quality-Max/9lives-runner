#!/usr/bin/env node
// Measures repeated clean native opens by phase and summarizes them (#430).
//
//   node scripts/native-startup.cjs run <android|ios> --out <new directory>
//     [--modes cold,snapshot | create,clone] [--rounds 3]
//     [--preparation-ms <n>] [--reuse-builds <earlier directory>] [--allow-busy]
//   node scripts/native-startup.cjs summary <runs.jsonl...>
//
// See docs/native-startup.md. A run is one device, one attempt, one clean open
// and one visible control. Nothing is retried or dropped: a failed open is a
// record too. Records hold fixed names, digests, versions and numbers only.
'use strict';
const assert = require('node:assert/strict');
const {spawn, spawnSync} = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {setTimeout: delay} = require('node:timers/promises');
const {setupPhases} = require('../packages/playwright/dist/target-setup');
const {agentMilestones} = require('../packages/playwright/dist/ios-agent');
const {launchParts} = require('../packages/playwright/dist/open-timings');

// What each driver phase is spent on. Android splits its launch phase with
// launchTimings(); on iOS the viewport read in `metadata` waits for the first
// frame. The test requires every phase to have a place on each platform.
const groups = {
  android: {
    'device ready': ['boot', 'bootstatus', 'snapshot-boot', 'snapshot-packages', 'emulator-root', 'displays'],
    'build checks': ['artifact', 'agent-artifact', 'build-identity'],
    install: ['install', 'agent-install'],
    'host gateway': ['gateway'],
    'agent connection': ['instrumentation'],
    'clean app data': ['clear-data', 'broadcast-barrier'],
    'configuration settle': ['launch:settle'],
    'app launch': ['launch:start'],
    'first frame and focus': ['launch:late-frame', 'focus'],
    'runtime identity': ['metadata'],
  },
  ios: {
    'device ready': ['runtime', 'create', 'boot', 'bootstatus', 'architecture'],
    'build checks': ['tools', 'artifact'],
    install: ['install'],
    'agent connection': ['server'],
    'app launch': ['session'],
    'first frame and viewport': ['metadata'],
  },
};
const modes = {android: ['cold', 'snapshot'], ios: ['create', 'clone']};
const statuses = ['passed', 'control-failed', 'open-failed', 'invalid-evidence'];
// The fields fixed before a run starts. Runs that differ in any never share a row.
const settings = ['platform', 'mode', 'source', 'fixture', 'agent', 'os', 'gateway', 'quiet'];
const runtimeFields = {
  android: ['api', 'abi', 'emulator', 'apkSHA256', 'agentSHA256'],
  ios: ['os', 'architecture', 'xcode', 'deviceType', 'appSHA256', 'agentSHA256'],
};

const duration = value => Number.isSafeInteger(value) && value >= 0 && value <= 3_600_000;
const sum = values => values.reduce((total, value) => total + value, 0);
function durations(value, allowed) {
  return !!value && typeof value === 'object' && !Array.isArray(value) &&
    Object.entries(value).every(([key, ms]) => allowed.includes(key) && duration(ms));
}
// A phase total can round up once per boundary, never by more.
const slackMs = 50;

function validRun(run) {
  if (!run || typeof run !== 'object' || run.version !== 1 || !Object.hasOwn(modes, run.platform) ||
      !modes[run.platform].includes(run.mode) || !statuses.includes(run.status) ||
      typeof run.quiet !== 'boolean' || typeof run.gateway !== 'boolean' || !duration(run.wallMs)) return false;
  if (!/^[a-f0-9]{12}(-dirty)?$/.test(run.source) || ![run.fixture, run.agent].every(v => /^[a-f0-9]{64}$/.test(v)) ||
      !/^[0-9.]{0,16}$/.test(run.os ?? '-')) return false;
  for (const key of ['preparationMs', 'fixtureMs', 'openMs', 'controlMs']) if (run[key] !== undefined && !duration(run[key])) return false;
  if (run.failedPhase !== undefined && !setupPhases.includes(run.failedPhase)) return false;
  if (!durations(run.phases, setupPhases) || !durations(run.launch, launchParts) || !durations(run.milestones, agentMilestones)) return false;
  if (run.status !== 'passed') return true;
  const runtime = run.runtime;
  return run.openMs !== undefined && run.controlMs !== undefined && run.controlMs >= run.openMs && run.openMs <= run.wallMs &&
    !!runtime && typeof runtime === 'object' && runtimeFields[run.platform].every(key => /^[A-Za-z0-9_.-]{1,128}$/.test(runtime[key])) &&
    Object.keys(run.phases).length > 0 && sum(Object.values(run.phases)) <= run.openMs + slackMs &&
    (run.platform === 'android' ? Math.abs(sum(Object.values(run.launch)) - (run.phases.launch ?? 0)) <= slackMs
      : Object.keys(run.launch).length === 0);
}

function readRuns(files) {
  const runs = [];
  let invalid = 0;
  for (const file of files) for (const line of fs.readFileSync(file, 'utf8').split('\n')) {
    if (!line.trim()) continue;
    let run;
    try { run = JSON.parse(line); } catch { /* counted below */ }
    if (validRun(run)) runs.push(run); else invalid++;
  }
  return {runs, invalid};
}

function median(values) {
  const sorted = [...values].sort((a, b) => a - b), middle = sorted.length >> 1;
  return sorted.length % 2 ? sorted[middle] : (sorted[middle - 1] + sorted[middle]) / 2;
}

// Milliseconds per group, plus the part of the open no phase accounts for.
function attribution(run) {
  const parts = {...run.phases, ...Object.fromEntries(Object.entries(run.launch).map(([part, ms]) => ['launch:' + part, ms]))};
  const costs = Object.fromEntries(Object.entries(groups[run.platform]).map(([name, phases]) =>
    [name, sum(phases.map(phase => parts[phase] ?? 0))]));
  costs.unattributed = Math.max(0, run.openMs - sum(Object.values(costs)));
  return costs;
}

function summarize(runs) {
  const rows = new Map();
  for (const run of runs) {
    const key = JSON.stringify(settings.map(name => run[name]));
    if (!rows.has(key)) rows.set(key, []);
    rows.get(key).push(run);
  }
  return [...rows.values()].map(all => {
    const [first] = all, passed = all.filter(run => run.status === 'passed');
    const row = {...Object.fromEntries(settings.map(name => [name, first[name]])), runs: all.length, passed: passed.length,
      failed: all.filter(run => run.status !== 'passed').map(run => run.failedPhase ? `${run.status} in ${run.failedPhase}` : run.status),
      preparationMs: [...new Set(all.map(run => run.preparationMs).filter(ms => ms !== undefined))],
      fixtureMs: [...new Set(all.map(run => run.fixtureMs).filter(ms => ms !== undefined))]};
    if (!passed.length) return row;
    const {platform} = first;
    // Settings are what was requested. The runtime is what the receipts saw.
    const runtime = run => JSON.stringify(runtimeFields[platform].map(key => run.runtime[key]));
    assert(passed.every(run => runtime(run) === runtime(passed[0])), `${platform} ${first.mode}: runs on different builds or devices cannot share a row`);
    const spread = values => ({median: median(values), min: Math.min(...values), max: Math.max(...values)});
    const costs = passed.map(attribution);
    const phase = names => names.map(name => [name, passed.map(run => run.phases[name]).filter(ms => ms !== undefined)])
      .filter(([, values]) => values.length).map(([name, values]) => [name, {...spread(values), seen: values.length}]);
    row.runtime = passed[0].runtime;
    row.open = spread(passed.map(run => run.openMs));
    row.control = spread(passed.map(run => run.controlMs - run.openMs));
    row.total = spread(passed.map(run => run.controlMs));
    row.outside = spread(passed.map(run => run.wallMs - run.controlMs));
    row.costs = Object.fromEntries(Object.keys(costs[0]).map(name => [name, spread(costs.map(cost => cost[name]))]));
    row.phases = Object.fromEntries(phase(setupPhases));
    row.milestones = Object.fromEntries(agentMilestones.map(name => [name, passed.map(run => run.milestones[name]).filter(ms => ms !== undefined)])
      .filter(([, values]) => values.length).map(([name, values]) => [name, {...spread(values), seen: values.length}]));
    // Where the slowest open spent more than this row usually does. With one
    // or two runs the median says nothing about "usually".
    if (passed.length >= 3) {
      const slowest = passed.reduce((a, b) => b.openMs > a.openMs ? b : a);
      const excess = Object.entries(attribution(slowest)).map(([name, ms]) => [name, ms - row.costs[name].median]).sort((a, b) => b[1] - a[1])[0];
      row.slowest = {excessMs: slowest.openMs - row.open.median, group: excess[0], groupExcessMs: excess[1]};
    }
    return row;
  });
}

const seconds = ms => (ms / 1000).toFixed(2);
const range = value => seconds(value.median) + (value.min === value.max ? '' : ` (${seconds(value.min)}–${seconds(value.max)})`);
function markdown(rows, invalid) {
  const lines = ['## Native startup by phase', '',
    'Seconds, as median (minimum–maximum) of passed runs. Group medians need not add up to the open median.', ''];
  if (invalid) lines.push(`**${invalid} malformed record(s) were not counted.**`, '');
  for (const row of rows) {
    lines.push(`### ${row.platform} ${row.mode}${row.quiet ? '' : ' — BUSY OR SLEEPING HOST, not comparable'}`, '',
      `${row.passed}/${row.runs} runs passed. Source ${row.source}, fixture ${row.fixture.slice(0, 12)}, driver ${row.agent.slice(0, 12)}` +
      `${row.gateway ? ', host gateway required' : ''}.`);
    if (row.failed.length) lines.push(`Not in the times below: ${row.failed.join('; ')}.`);
    lines.push(`Before the runs, not included: fixture build ${row.fixtureMs.map(seconds).join(', ') || 'reused'}; ` +
      `${row.mode === 'cold' || row.mode === 'create' ? 'no template' : `template ${row.preparationMs.map(seconds).join(', ') || 'not measured'}`}.`, '');
    if (!row.open) continue;
    const runtime = Object.entries(row.runtime).filter(([key]) => !key.endsWith('SHA256')).map(([key, value]) => `${key} ${value}`);
    lines.push(`Runtime: ${runtime.join(', ')}.`, '', '| Part | Seconds |', '| --- | ---: |', `| **Clean open** | ${range(row.open)} |`,
      ...Object.entries(row.costs).map(([name, value]) => `| ${name} | ${range(value)} |`),
      `| **Open returned to first verified control** | ${range(row.control)} |`, `| **Start to first verified control** | ${range(row.total)} |`,
      `| Worker startup, teardown and reporting | ${range(row.outside)} |`, '');
    const detail = values => Object.entries(values).map(([name, value]) => `${name} ${range(value)}${value.seen < row.passed ? ` in ${value.seen}` : ''}`).join(', ');
    lines.push(`Driver phases: ${detail(row.phases)}.`, '');
    if (Object.keys(row.milestones).length) lines.push(`Inside \`server\`, from its start: ${detail(row.milestones)}.`, '');
    if (row.slowest) lines.push(`The slowest open took ${seconds(row.slowest.excessMs)} s more than the median. ` +
      `Its largest excess was ${seconds(row.slowest.groupExcessMs)} s in ${row.slowest.group}.`, '');
  }
  return lines.join('\n').trimEnd() + '\n';
}

// Alternate the order so a drifting host does not favour one mode.
function schedule(selected, rounds) {
  return Array.from({length: rounds}, (_, round) => round % 2 ? [...selected].reverse() : selected).flat();
}

// The host's 1-minute load per core, memory pressure and other devices.
// Our own device does not exist yet, or is already gone.
function hostState() {
  const read = (file, args) => {
    const result = spawnSync(file, args, {encoding: 'utf8', timeout: 10000, maxBuffer: 8 << 20});
    return result.status === 0 ? result.stdout : '';
  };
  const processes = read('ps', ['-Ao', 'comm=']);
  assert(processes, 'cannot read the process list');
  const mac = process.platform === 'darwin';
  const pressure = mac ? Number(read('/usr/sbin/sysctl', ['-n', 'kern.memorystatus_vm_pressure_level'])) : 0;
  const disk = mac ? Number(read('/usr/sbin/iostat', ['-d', '-c', '2', '-w', '1', '-n', '1', 'disk0']).trim().split('\n').at(-1)?.trim().split(/\s+/).at(-1)) : NaN;
  // Changes whenever this Mac wakes. A sleep would read as one very slow phase.
  const wake = mac ? /sec = ([0-9]+)/.exec(read('/usr/sbin/sysctl', ['-n', 'kern.waketime'])) : null;
  return {wakeTime: wake ? Number(wake[1]) : null, loadPerCore: Math.round(os.loadavg()[0] / os.cpus().length * 100) / 100, memoryPressure: pressure || null,
    diskMBs: Number.isFinite(disk) ? disk : null,
    devices: processes.split('\n').filter(line => /qemu-system|launchd_sim/.test(line)).length};
}
const maxLoadPerCore = 0.5;
const quietRun = (before, after) => quietHost(before) && after.devices === 0 && (after.memoryPressure ?? 1) === 1 && before.wakeTime === after.wakeTime;
const quietHost = state => state.loadPerCore <= maxLoadPerCore && state.devices === 0 && (state.memoryPressure === null || state.memoryPressure === 1);

// One attempt's status from the engine's own result. A timing file alone
// never makes a run count: the receipt has to be complete and validated.
function outcome(platform, result, timing) {
  const receipt = result?.receipts?.length === 1 ? result.receipts[0] : undefined;
  if (!receipt || receipt.attempt !== 1) return {status: 'invalid-evidence'};
  const failedPhase = receipt.targetSetup?.map(setup => setup.phase).find(phase => setupPhases.includes(phase));
  const runtimes = receipt[platform + 'Runtimes'] ?? [];
  if (result.outcome === 'passed') {
    if (result.complete !== true || receipt.validated !== true || receipt.targetAssertions !== 1 || runtimes.length !== 1 ||
        !timing?.opened || timing.controlMs === undefined) return {status: 'invalid-evidence'};
    return {status: 'passed', runtime: Object.fromEntries(runtimeFields[platform].map(key => [key, runtimes[0][key]]))};
  }
  if (timing?.opened) return {status: 'control-failed'};
  // With neither a timing nor a phase, nothing shows that an open began.
  if (!timing && !failedPhase) return {status: 'invalid-evidence'};
  return {status: 'open-failed', ...(failedPhase ? {failedPhase} : {})};
}

async function measure(platform, options) {
  const root = path.resolve(__dirname, '..');
  const {out, rounds, selected} = options;
  assert(!fs.existsSync(out), '--out must not exist: a series never appends to another');
  const accelerated = selected.includes(modes[platform][1]);
  if (platform === 'android') {
    assert(process.env.ANDROID_HOME && process.env.JAVA_HOME, 'set ANDROID_HOME and JAVA_HOME');
    assert.match(process.env.NINELIVES_ANDROID_AVD || '', /^[a-zA-Z0-9_.-]{1,100}$/, 'set NINELIVES_ANDROID_AVD to an installed AVD');
    if (accelerated) assert(process.env.NINELIVES_ANDROID_SNAPSHOT && process.env.NINELIVES_ANDROID_BOOT_SHA256, 'snapshot mode needs NINELIVES_ANDROID_SNAPSHOT and NINELIVES_ANDROID_BOOT_SHA256');
  } else {
    assert.equal(process.platform, 'darwin', 'requires Xcode and an installed iOS Simulator runtime');
    if (accelerated) assert(process.env.NINELIVES_IOS_TEMPLATE_UDID, 'clone mode needs NINELIVES_IOS_TEMPLATE_UDID');
  }
  const iosVersion = platform === 'ios' ? process.env.NINELIVES_IOS_OS || '27.0' : '';
  assert.match(iosVersion, /^([0-9]{1,3}(\.[0-9]{1,5}){1,2})?$/);
  const busy = state => `load ${state.loadPerCore} per core (limit ${maxLoadPerCore}), ${state.devices} other device(s), memory pressure ${state.memoryPressure ?? 'unknown'}`;
  const initial = hostState();
  assert(options.allowBusy || quietHost(initial), `the host is busy: ${busy(initial)}. Measure later, or use --allow-busy for a functional check`);

  const command = (file, args, extra = {}) => spawnSync(file, args, {cwd: root, encoding: 'utf8', timeout: 900000, maxBuffer: 16 << 20, ...extra});
  const prepare = (file, args, extra) => {
    const result = command(file, args, extra);
    assert(!result.error && result.status === 0, `${path.basename(file)} ${args[0]} failed`);
    return result.stdout;
  };
  // Prevent idle and, on AC power, maintenance sleep until this process ends.
  if (process.platform === 'darwin') spawn('/usr/bin/caffeinate', ['-i', '-s', '-w', String(process.pid)], {stdio: 'ignore'}).on('error', () => {}).unref();
  fs.mkdirSync(out, {recursive: true, mode: 0o700});
  const engine = path.join(out, '9l'), env = {...process.env, NINELIVES_DRIVER_DIR: path.join(options.reuseBuilds ?? out, 'drivers'), NINELIVES_IOS_OS: iosVersion || '27.0'};
  const source = prepare('git', ['rev-parse', 'HEAD']).trim().slice(0, 12) + (prepare('git', ['status', '--porcelain']).trim() ? '-dirty' : '');
  prepare('go', ['build', '-o', engine, './cmd/9l']);
  const driver = JSON.parse(prepare(engine, ['driver', options.reuseBuilds ? 'list' : 'install', platform, '--format', 'json'], {env})).drivers[0].sha256;
  assert.match(driver || '', /^[a-f0-9]{64}$/, 'no installed driver to measure');
  let fixtureMs;
  if (!options.reuseBuilds) {
    const started = performance.now();
    prepare(process.execPath, [`scripts/build-${platform}-fixture.cjs`, 'healthy']);
    fixtureMs = Math.round(performance.now() - started);
  }
  const fixture = JSON.parse(fs.readFileSync(path.join(root, `.context/${platform}-fixture/healthy/build.json`), 'utf8'));
  const digest = platform === 'android' ? fixture.apkSHA256 : fixture.appSHA256;
  const file = path.join(out, 'runs.jsonl');
  const order = schedule(selected, rounds);
  for (const [index, mode] of order.entries()) {
    // Let the previous device's load drain. A host that stays busy is
    // recorded as busy; the run is neither skipped nor repeated.
    let before = hostState();
    for (let waited = 0; !options.allowBusy && !quietHost(before) && waited < 300_000; waited += 10_000) {
      await delay(10_000);
      before = hostState();
    }
    const scratch = path.join(out, `run-${index + 1}`), timingFile = scratch + '-timing.json';
    const child = {...env, NINELIVES_STARTUP_OUT: timingFile};
    if (mode === 'cold') { delete child.NINELIVES_ANDROID_SNAPSHOT; delete child.NINELIVES_ANDROID_BOOT_SHA256; }
    if (mode === 'create') delete child.NINELIVES_IOS_TEMPLATE_UDID;
    const names = ['NINELIVES_STARTUP_OUT', 'NINELIVES_DRIVER_DIR', ...(platform === 'android'
      ? ['ANDROID_HOME', 'ANDROID_AVD_HOME', 'JAVA_HOME', 'NINELIVES_ANDROID_AVD', 'NINELIVES_ANDROID_REQUIRE_HOST_GATEWAY',
        'NINELIVES_ANDROID_SNAPSHOT', 'NINELIVES_ANDROID_BOOT_SHA256']
      : ['DEVELOPER_DIR', 'NINELIVES_IOS_OS', 'NINELIVES_IOS_TEMPLATE_UDID'])];
    const started = performance.now();
    const result = command(engine, ['run', 'testdata/sdk/startup/open.spec.ts', '--sdk', '--config', 'testdata/sdk/startup.config.ts',
      '--target', `${platform}:finance`, '--attempts', '1', '--workers', '1', '--timeout', '13m', '--deadline', '14m',
      '--receipt-dir', scratch, '--format', 'json', '--pass-env', names.join(',')], {env: child});
    const wallMs = Math.round(performance.now() - started);
    let parsed, timing;
    try { parsed = JSON.parse(result.stdout); } catch { /* invalid evidence */ }
    try { timing = JSON.parse(fs.readFileSync(timingFile, 'utf8')); } catch { /* the worker was stopped */ }
    const after = hostState();
    const run = {version: 1, platform, mode, order: index + 1, source, fixture: digest, agent: driver, os: iosVersion,
      gateway: platform === 'android' && process.env.NINELIVES_ANDROID_REQUIRE_HOST_GATEWAY === '1',
      quiet: quietRun(before, after), host: {before, after}, fixtureMs,
      preparationMs: mode === modes[platform][1] ? options.preparationMs : undefined, wallMs,
      openMs: timing?.openMs, controlMs: timing?.controlMs, phases: timing?.phases ?? {}, launch: timing?.launch ?? {},
      milestones: timing?.agent ?? {}, ...outcome(platform, parsed, timing)};
    assert(validRun(run), `run ${index + 1} produced a malformed record`);
    fs.appendFileSync(file, JSON.stringify(run) + '\n', {mode: 0o600});
    console.error(`${index + 1}/${order.length} ${platform} ${mode}: ${run.status}${run.failedPhase ? ` in ${run.failedPhase}` : ''}` +
      `${run.openMs === undefined ? '' : `, open ${seconds(run.openMs)} s`}${run.quiet ? '' : before.wakeTime === after.wakeTime ? ' (busy host)' : ' (the host slept)'}`);
    // Another open next to an abandoned device would measure that device too.
    assert(!result.error && parsed?.receipts?.every(receipt => receipt.targetCleanup === undefined), 'the worker did not remove its device; the series stops');
  }
  return file;
}

function parse(args) {
  const [action, ...rest] = args;
  if (action === 'summary' && rest.length && rest.every(arg => !arg.startsWith('-'))) return {action, files: rest};
  assert(action === 'run' && Object.hasOwn(modes, rest[0]), 'usage: native-startup.cjs run <android|ios> --out <directory> [options] | summary <runs.jsonl...>');
  const platform = rest.shift();
  const options = {action, platform, selected: [modes[platform][0]], rounds: 3};
  while (rest.length) {
    const flag = rest.shift();
    if (flag === '--allow-busy') { options.allowBusy = true; continue; }
    const value = rest.shift();
    assert(value, `${flag} needs a value`);
    if (flag === '--out') options.out = path.resolve(value);
    else if (flag === '--reuse-builds') options.reuseBuilds = path.resolve(value);
    else if (flag === '--modes') options.selected = value.split(',');
    else if (flag === '--rounds') options.rounds = Number(value);
    else if (flag === '--preparation-ms') options.preparationMs = Number(value);
    else assert.fail(`unknown option ${flag}`);
  }
  assert(options.out, '--out is required');
  assert(new Set(options.selected).size === options.selected.length && options.selected.every(mode => modes[platform].includes(mode)),
    `${platform} modes are ${modes[platform].join(' and ')}`);
  assert(Number.isInteger(options.rounds) && options.rounds >= 1 && options.rounds <= 50, '--rounds must be 1 to 50');
  assert(options.preparationMs === undefined || duration(options.preparationMs), '--preparation-ms must be milliseconds');
  return options;
}

async function main() {
  const options = parse(process.argv.slice(2));
  const files = options.action === 'summary' ? options.files : [await measure(options.platform, options)];
  const {runs, invalid} = readRuns(files);
  assert(runs.length, 'no valid records');
  process.stdout.write(markdown(summarize(runs), invalid));
  if (invalid) process.exitCode = 1;
}
if (require.main === module) main().catch(error => { console.error(error.message); process.exitCode = 1; });

module.exports = {groups, validRun, readRuns, attribution, summarize, markdown, schedule, quietHost, quietRun, outcome, parse};
