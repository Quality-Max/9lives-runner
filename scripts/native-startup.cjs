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
const {iosAppDigest} = require('../packages/playwright/dist/ios');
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
const statuses = ['passed', 'failed-after-control', 'control-failed', 'open-failed', 'invalid-evidence'];
// The fields fixed before a run starts. Runs that differ in any never share a row.
const settings = ['platform', 'mode', 'source', 'fixture', 'agent', 'agentBundle', 'os', 'gateway', 'quiet'];

const sha256 = /^[a-f0-9]{64}$/, version = /^[0-9]{1,3}(\.[0-9]{1,12}){0,3}$/;
const text = pattern => value => typeof value === 'string' && value.length <= 128 && pattern.test(value);
const number = (value, max) => typeof value === 'number' && Number.isFinite(value) && value >= 0 && value <= max;
// A week: a run that spans a night's sleep still has to be recorded.
const maxMs = 604_800_000;
const duration = value => Number.isSafeInteger(value) && value >= 0 && value <= maxMs;
const sum = values => values.reduce((total, value) => total + value, 0);
// Every stored value is copied or printed by these names, never by iterating
// over whatever a record happens to contain.
const runtimeFields = {
  android: {api: text(/^[0-9]{1,3}$/), abi: text(/^(arm64-v8a|x86_64)$/), emulator: text(version), apkSHA256: text(sha256), agentSHA256: text(sha256)},
  ios: {os: text(version), architecture: text(/^(arm64|x86_64)$/), xcode: text(version),
    deviceType: text(/^com\.apple\.CoreSimulator\.SimDeviceType\.[A-Za-z0-9-]{1,80}$/), appSHA256: text(sha256), agentSHA256: text(sha256)},
};
const appDigest = {android: 'apkSHA256', ios: 'appSHA256'};
const hostFields = {loadPerCore: value => number(value, 100_000), memoryPressure: value => value === null || [1, 2, 4].includes(value),
  diskMBs: value => value === null || number(value, 1_000_000), devices: value => Number.isSafeInteger(value) && value >= 0 && value <= 100_000,
  wakeTime: value => value === null || (Number.isSafeInteger(value) && value >= 0)};
const runFields = ['version', 'platform', 'mode', 'order', 'source', 'fixture', 'agent', 'os', 'gateway', 'quiet', 'host', 'wallMs', 'status',
  'phases', 'launch', 'milestones'];
const optionalFields = ['agentBundle', 'fixtureMs', 'preparationMs', 'openMs', 'controlMs', 'failedPhase', 'runtime'];
const platformPhases = Object.fromEntries(Object.entries(groups).map(([platform, parts]) =>
  [platform, new Set(Object.values(parts).flat().map(name => name.startsWith('launch:') ? 'launch' : name))]));

const object = value => !!value && typeof value === 'object' && !Array.isArray(value);
// Own fields only: all of `required`, and nothing outside both lists.
const closed = (value, required, optional = []) => object(value) && required.every(key => Object.hasOwn(value, key)) &&
  Object.keys(value).every(key => required.includes(key) || optional.includes(key));
const matches = (value, fields, optional) => closed(value, Object.keys(fields).filter(key => !optional?.includes(key)), optional) &&
  Object.keys(value).every(key => fields[key](value[key]));
const durations = (value, allowed) => closed(value, [], allowed) && Object.values(value).every(duration);
// A phase total can round up once per boundary, never by more.
const slackMs = 50;

function validRun(run) {
  if (!closed(run, runFields, optionalFields) || run.version !== 1 || typeof run.platform !== 'string' || !Object.hasOwn(modes, run.platform)) return false;
  const {platform, status, host, phases, launch, milestones, openMs, controlMs, wallMs, runtime} = run;
  const android = platform === 'android', has = key => Object.hasOwn(run, key);
  if (!modes[platform].includes(run.mode) || !statuses.includes(status) || typeof run.quiet !== 'boolean' || typeof run.gateway !== 'boolean' ||
      !Number.isSafeInteger(run.order) || run.order < 1 || run.order > 100 || !text(/^[a-f0-9]{12}(-dirty)?$/)(run.source) ||
      !text(sha256)(run.fixture) || !text(sha256)(run.agent) || (has('agentBundle') && (android || !text(sha256)(run.agentBundle))) ||
      (android ? run.os !== '' : !text(version)(run.os) || run.gateway)) return false;
  if (!duration(wallMs) || !['fixtureMs', 'preparationMs', 'openMs', 'controlMs'].every(key => !has(key) || duration(run[key])) ||
      (has('preparationMs') && run.mode !== modes[platform][1])) return false;
  // Early failed records have no wake time. Without one a run is not quiet.
  if (!closed(host, ['before', 'after']) || !Object.values(host).every(state => matches(state, hostFields, ['wakeTime'])) ||
      run.quiet !== quietRun(host.before, host.after)) return false;
  if (!durations(phases, [...platformPhases[platform]]) || !durations(launch, android ? launchParts : []) ||
      !durations(milestones, android ? [] : agentMilestones)) return false;
  // Time inside the open, the open inside the run. This holds for failures too.
  if ((has('openMs') ? openMs > wallMs || sum(Object.values(phases)) > openMs + slackMs : Object.keys(phases).length > 0) ||
      (has('controlMs') && (!has('openMs') || controlMs < openMs || controlMs > wallMs)) ||
      Math.abs(sum(Object.values(launch)) - (android ? phases.launch ?? 0 : 0)) > slackMs ||
      Object.values(milestones).some(ms => ms > (phases.server ?? 0) + slackMs)) return false;
  if (has('failedPhase') && (status !== 'open-failed' || !platformPhases[platform].has(run.failedPhase))) return false;
  if (status === 'control-failed' ? !has('openMs') || has('controlMs') : status === 'open-failed' ? has('controlMs')
    : status === 'failed-after-control' && !has('controlMs')) return false;
  if (status !== 'passed') return !has('runtime');
  return has('controlMs') && Object.keys(phases).length > 0 && matches(runtime, runtimeFields[platform]) &&
    // The receipt's app is the one this series built.
    runtime[appDigest[platform]] === run.fixture &&
    // The Android driver digest is the agent APK's, as in the receipt. On iOS
    // it covers the whole Products directory and the receipt's covers the
    // XCTest bundle inside it, so only `agentBundle` can be compared.
    (android ? runtime.agentSHA256 === run.agent : runtime.os === run.os && (!has('agentBundle') || runtime.agentSHA256 === run.agentBundle));
}

// A series is at most 100 short lines. Anything far beyond that is not one.
const limits = {files: 20, fileBytes: 4 << 20, lineBytes: 16 << 10, records: 1000, rows: 100, timingBytes: 16 << 10};
function readBounded(file, max) {
  // O_NONBLOCK: opening a pipe must not wait for a writer.
  const fd = fs.openSync(file, fs.constants.O_RDONLY | (fs.constants.O_NONBLOCK ?? 0));
  try {
    assert(fs.fstatSync(fd).isFile(), 'not a regular file');
    const buffer = Buffer.alloc(max + 1);
    let size = 0;
    for (let count; size <= max && (count = fs.readSync(fd, buffer, size, max + 1 - size, null)) > 0;) size += count;
    assert(size <= max, `larger than ${max} bytes`);
    return buffer.toString('utf8', 0, size);
  } finally { fs.closeSync(fd); }
}

function readRuns(files) {
  assert(files.length <= limits.files, `at most ${limits.files} files`);
  const runs = [], seen = new Set();
  let invalid = 0, records = 0;
  for (const [index, file] of files.entries()) {
    let content;
    // Name the argument by position: a path can be private.
    try { content = readBounded(file, limits.fileBytes); } catch (error) {
      throw new Error(`cannot read input ${index + 1}: ${error.syscall ? error.code : error.message}`);
    }
    for (const line of content.split('\n')) {
      if (!line.trim()) continue;
      assert(++records <= limits.records, `more than ${limits.records} records`);
      let run;
      if (Buffer.byteLength(line) <= limits.lineBytes) try { run = JSON.parse(line); } catch { /* counted below */ }
      // Object key order can change when a series is re-exported. Compare
      // the same validated fields in a fixed order, including nested fields.
      const key = validRun(run) ? JSON.stringify(run, (_, value) => object(value)
        ? Object.fromEntries(Object.keys(value).sort().map(name => [name, value[name]])) : value) : undefined;
      if (key && !seen.has(key)) { seen.add(key); runs.push(run); } else invalid++;
    }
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
  assert(rows.size <= limits.rows, `more than ${limits.rows} different settings`);
  return [...rows.values()].map(all => {
    const [first] = all, passed = all.filter(run => run.status === 'passed');
    const row = {...Object.fromEntries(settings.map(name => [name, first[name]])), runs: all.length, passed: passed.length,
      failed: {}};
    for (const run of all) if (run.status !== 'passed') {
      const name = run.failedPhase ? `${run.status} in ${run.failedPhase}` : run.status;
      row.failed[name] = (row.failed[name] ?? 0) + 1;
    }
    const spread = values => ({median: median(values), min: Math.min(...values), max: Math.max(...values)});
    for (const name of ['preparationMs', 'fixtureMs']) {
      const values = all.map(run => run[name]).filter(ms => ms !== undefined);
      if (values.length) row[name] = spread(values);
    }
    if (!passed.length) return row;
    const {platform} = first;
    // Settings are what was requested. The runtime is what the receipts saw.
    const runtime = run => JSON.stringify(Object.keys(runtimeFields[platform]).map(key => run.runtime[key]));
    assert(passed.every(run => runtime(run) === runtime(passed[0])), `${platform} ${first.mode}: runs on different builds or devices cannot share a row`);
    const costs = passed.map(attribution);
    const phase = names => names.map(name => [name, passed.map(run => run.phases[name]).filter(ms => ms !== undefined)])
      .filter(([, values]) => values.length).map(([name, values]) => [name, {...spread(values), seen: values.length}]);
    row.runtime = Object.fromEntries(Object.keys(runtimeFields[platform]).map(key => [key, passed[0].runtime[key]]));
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
  if (invalid) lines.push(`**${invalid} malformed or repeated record(s) were not counted.**`, '');
  for (const row of rows) {
    lines.push(`### ${row.platform} ${row.mode}${row.quiet ? '' : ' — BUSY OR SLEEPING HOST, not comparable'}`, '',
      `${row.passed}/${row.runs} runs passed. Source ${row.source}, fixture ${row.fixture.slice(0, 12)}, driver ${row.agent.slice(0, 12)}` +
      `${row.gateway ? ', host gateway required' : ''}.`);
    if (row.platform === 'ios' && !row.agentBundle) lines.push('These records did not pin the XCTest bundle.');
    const failed = Object.entries(row.failed).map(([name, count]) => `${count}× ${name}`);
    if (failed.length) lines.push(`Not in the times below: ${failed.join('; ')}.`);
    lines.push(`Before the runs, not included: fixture build ${row.fixtureMs ? range(row.fixtureMs) : 'reused'}; ` +
      `${row.mode === 'cold' || row.mode === 'create' ? 'no template' : `template ${row.preparationMs ? range(row.preparationMs) : 'not measured'}`}.`, '');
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
// The load afterwards is not a criterion: most of it is our own device's.
const quietRun = (before, after) => quietHost(before) && after.devices === 0 && (after.memoryPressure ?? 1) === 1 &&
  before.wakeTime !== undefined && before.wakeTime === after.wakeTime;
const quietHost = state => state.loadPerCore <= maxLoadPerCore && state.devices === 0 && (state.memoryPressure === null || state.memoryPressure === 1);

// One attempt's status from the engine's own result. A timing file alone
// never makes a run count, and every field that states the result has to agree.
function outcome(platform, result, timing) {
  const invalid = {status: 'invalid-evidence'};
  const receipts = Array.isArray(result?.receipts) ? result.receipts : [], [receipt] = receipts;
  if (receipts.length !== 1 || !object(receipt) || result.version !== 2 || receipt.version !== 2 || receipt.attempt !== 1 ||
      result.plannedJobs !== 1 || result.skippedInputs !== 0 || typeof result.runId !== 'string' || receipt.runId !== result.runId ||
      receipt.target !== `${platform}:finance`) return invalid;
  const list = key => receipt[key] === undefined ? [] : Array.isArray(receipt[key]) ? receipt[key] : [undefined];
  const setups = list('targetSetup'), none = value => value === undefined || value === 0;
  if (result.outcome === 'passed') {
    const runtimes = list(platform + 'Runtimes'), other = list((platform === 'android' ? 'ios' : 'android') + 'Runtimes');
    const consistent = result.complete === true && result.passed === 1 &&
      ['failed', 'canceled', 'timedOut', 'errors', 'partial'].every(key => none(result[key])) &&
      receipt.status === 'passed' && receipt.exitCode === 0 && receipt.executed === true && receipt.validated === true &&
      receipt.executedTests === 1 && ['failureCount', 'skippedTests', 'partialTests', 'flakyTests'].every(key => none(receipt[key])) &&
      receipt.targetAssertions === 1 && receipt.failureSummary === undefined && !receipt.error &&
      !setups.length && !list('targetCleanup').length && runtimes.length === 1 && object(runtimes[0]) && !other.length;
    if (!consistent || timing?.opened !== true || timing.controlMs === undefined) return invalid;
    return {status: 'passed', runtime: Object.fromEntries(Object.keys(runtimeFields[platform]).map(key => [key, runtimes[0][key]]))};
  }
  if (receipt.status === 'passed' || !none(result.passed)) return invalid;
  const failedPhase = setups.map(setup => setup?.phase).find(phase => platformPhases[platform].has(phase));
  if (timing?.opened === true) return failedPhase ? invalid : {status: timing.controlMs === undefined ? 'control-failed' : 'failed-after-control'};
  // With neither a timing nor a phase, nothing shows that an open began.
  if (!timing && !failedPhase) return invalid;
  return {status: 'open-failed', ...(failedPhase ? {failedPhase} : {})};
}

// `base` holds what this script itself knows. Whatever the worker and engine
// wrote is copied by name and has to validate. Otherwise the run is still
// recorded, as invalid evidence and without its times.
function record(base, result, timing) {
  const timed = closed(timing, ['opened', 'openMs', 'phases', 'launch', 'agent'], ['controlMs']) && typeof timing.opened === 'boolean' ? timing : undefined;
  const run = JSON.parse(JSON.stringify({...base, openMs: timed?.openMs, controlMs: timed?.controlMs,
    phases: timed?.phases ?? {}, launch: timed?.launch ?? {}, milestones: timed?.agent ?? {},
    ...(timing !== undefined && !timed ? {status: 'invalid-evidence'} : outcome(base.platform, result, timed))}));
  return validRun(run) ? run : JSON.parse(JSON.stringify({...base, status: 'invalid-evidence', phases: {}, launch: {}, milestones: {}}));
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
  const installed = JSON.parse(prepare(engine, ['driver', options.reuseBuilds ? 'list' : 'install', platform, '--paths', '--format', 'json'], {env})).drivers[0];
  const driver = installed.sha256;
  assert.match(driver || '', sha256, 'no installed driver to measure');
  // What an iOS receipt calls agentSHA256, see validRun.
  const agentBundle = platform === 'ios'
    ? iosAppDigest(path.join(installed.path, 'Debug-iphonesimulator/NineLives-Runner.app/PlugIns/NineLives.xctest')) : undefined;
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
    const wallMs = Math.min(maxMs, Math.round(performance.now() - started));
    let parsed, timing;
    try { if (!result.error) parsed = JSON.parse(result.stdout); } catch { /* invalid evidence */ }
    if (fs.existsSync(timingFile)) {
      // A file that cannot be read as a timing is not the same as none.
      try { timing = JSON.parse(readBounded(timingFile, limits.timingBytes)); } catch { timing = null; }
    }
    const after = hostState();
    const run = record({version: 1, platform, mode, order: index + 1, source, fixture: digest, agent: driver, agentBundle, os: iosVersion,
      gateway: platform === 'android' && process.env.NINELIVES_ANDROID_REQUIRE_HOST_GATEWAY === '1',
      quiet: quietRun(before, after), host: {before, after}, fixtureMs,
      preparationMs: mode === modes[platform][1] ? options.preparationMs : undefined, wallMs}, parsed, timing);
    fs.appendFileSync(file, JSON.stringify(run) + '\n', {mode: 0o600});
    console.error(`${index + 1}/${order.length} ${platform} ${mode}: ${run.status}${run.failedPhase ? ` in ${run.failedPhase}` : ''}` +
      `${run.openMs === undefined ? '' : `, open ${seconds(run.openMs)} s`}${run.quiet ? '' : before.wakeTime === after.wakeTime ? ' (busy host)' : ' (the host slept)'}`);
    // Another open next to an abandoned device would measure that device too.
    assert(Array.isArray(parsed?.receipts) && parsed.receipts.length === 1 && parsed.receipts[0]?.targetCleanup === undefined,
      'nothing shows that the worker removed its device; the series stops');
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
  assert(runs.length, `no valid records${invalid ? `, ${invalid} malformed` : ''}`);
  process.stdout.write(markdown(summarize(runs), invalid));
  if (invalid) process.exitCode = 1;
}
if (require.main === module) main().catch(error => { console.error(error.message); process.exitCode = 1; });

module.exports = {groups, limits, validRun, record, readRuns, attribution, summarize, markdown, schedule, quietHost, quietRun, outcome, parse};
