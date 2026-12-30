'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const {spawnSync} = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {setupPhases} = require('../packages/playwright/dist/target-setup');
const {launchParts} = require('../packages/playwright/dist/open-timings');
const {groups, limits, validRun, record, readRuns, attribution, summarize, markdown, schedule, quietHost, quietRun, outcome, parse} = require('./native-startup.cjs');

// Synthetic durations. They are not measurements.
const digest = letter => letter.repeat(64);
const idle = {loadPerCore: 0.2, devices: 0, memoryPressure: 1, diskMBs: 3.5, wakeTime: 100};
const quiet = {quiet: true, host: {before: idle, after: {...idle, loadPerCore: 3}}};
const busy = {quiet: false, host: {before: {...idle, loadPerCore: 9}, after: idle}};
function android(changes = {}) {
  return {version: 1, platform: 'android', mode: 'cold', order: 1, source: 'a'.repeat(12), fixture: digest('b'), agent: digest('c'), os: '',
    gateway: false, ...quiet, fixtureMs: 4000, wallMs: 40000, status: 'passed', openMs: 30000, controlMs: 33000,
    phases: {artifact: 500, boot: 1000, bootstatus: 13000, install: 3000, 'agent-install': 1000, instrumentation: 500, 'clear-data': 300,
      'broadcast-barrier': 5000, launch: 4500, focus: 200, metadata: 400},
    launch: {settle: 2500, start: 2000}, milestones: {},
    runtime: {api: '35', abi: 'arm64-v8a', emulator: '36.4.9', apkSHA256: digest('b'), agentSHA256: digest('c')}, ...changes};
}
function ios(changes = {}) {
  return {version: 1, platform: 'ios', mode: 'create', order: 1, source: 'a'.repeat(12), fixture: digest('d'), agent: digest('e'), agentBundle: digest('9'), os: '26.5',
    gateway: false, ...quiet, wallMs: 50000, status: 'passed', openMs: 37000, controlMs: 41000,
    phases: {create: 500, boot: 400, bootstatus: 18000, install: 3000, server: 9000, session: 1000, metadata: 5000}, launch: {},
    milestones: {xcodebuild: 20, installed: 4000, connected: 8000, identified: 8900},
    runtime: {os: '26.5', architecture: 'arm64', xcode: '27.3', deviceType: 'com.apple.CoreSimulator.SimDeviceType.iPhone-16',
      appSHA256: digest('d'), agentSHA256: digest('9')}, ...changes};
}

test('every driver phase is counted once on its platform', () => {
  const used = {android: Object.values(groups.android).flat(), ios: Object.values(groups.ios).flat()};
  for (const phases of Object.values(used)) assert.equal(new Set(phases).size, phases.length);
  // `launch` is only ever counted through its parts. `wda` belongs to Appium.
  assert.deepEqual(used.android.filter(name => name.startsWith('launch:')).map(name => name.slice(7)).sort(), [...launchParts].sort());
  const known = new Set([...used.android.filter(name => !name.startsWith('launch:')), ...used.ios, 'launch', 'wda']);
  assert.deepEqual([...known].sort(), [...setupPhases].sort());
});

test('attribution separates the configuration wait from the launch and keeps the remainder visible', () => {
  const costs = attribution(android());
  assert.equal(costs['configuration settle'], 2500);
  assert.equal(costs['app launch'], 2000);
  assert.equal(costs['first frame and focus'], 200);
  assert.equal(costs['device ready'], 14000);
  assert.equal(costs.install, 4000);
  assert.equal(costs.unattributed, 600);
  assert.equal(Object.values(costs).reduce((a, b) => a + b), 30000);
  assert.equal(attribution(ios())['first frame and viewport'], 5000);
  assert.equal(attribution(ios()).unattributed, 100);
});

test('modes, builds, hosts and gateway settings never share a row', () => {
  const variants = [android(), android({mode: 'snapshot', preparationMs: 37290}), android({fixture: digest('f'), runtime: {...android().runtime, apkSHA256: digest('f')}}),
    android({agent: digest('f'), runtime: {...android().runtime, agentSHA256: digest('f')}}),
    android({source: 'a'.repeat(12) + '-dirty'}), android(busy), android({gateway: true}), ios(), ios({mode: 'clone'}),
    ios({os: '27.2', runtime: {...ios().runtime, os: '27.2'}}), ios({agentBundle: digest('8'), runtime: {...ios().runtime, agentSHA256: digest('8')}})];
  assert(variants.every(validRun));
  const rows = summarize(variants);
  assert.equal(rows.length, variants.length);
  assert(rows.every(row => row.runs === 1));
  const text = markdown(rows, 0);
  assert.match(text, /### android cold — BUSY OR SLEEPING HOST, not comparable/);
  // Template and fixture time are reported beside the open, never inside it.
  assert.match(text, /fixture build 4\.00; template 37\.29\./);
  assert.match(text, /fixture build reused; template not measured\./);
  assert.equal(rows[1].open.median, 30000);
});

test('a row refuses runs whose receipts saw different runtimes', () => {
  assert.throws(() => summarize([android(), android({runtime: {...android().runtime, emulator: '37.0.0'}})]), /different builds or devices/);
});

test('medians use passed runs only and every failure stays counted', () => {
  const slow = android({openMs: 50000, controlMs: 53000, wallMs: 60000,
    phases: {...android().phases, 'broadcast-barrier': 23000, bootstatus: 15000}});
  const failed = android({status: 'open-failed', failedPhase: 'gateway', openMs: 1000, phases: {boot: 1000}, launch: {}});
  delete failed.controlMs;
  delete failed.runtime;
  assert.equal(validRun(failed), true);
  const [row] = summarize([android(), android({openMs: 32000, controlMs: 34000}), slow, failed, failed, android({status: 'invalid-evidence', runtime: undefined})]);
  assert.deepEqual([row.runs, row.passed], [6, 3]);
  assert.deepEqual(row.failed, {'open-failed in gateway': 2, 'invalid-evidence': 1});
  assert.deepEqual(row.open, {median: 32000, min: 30000, max: 50000});
  assert.deepEqual(row.control, {median: 3000, min: 2000, max: 3000});
  assert.deepEqual(row.slowest, {excessMs: 18000, group: 'clean app data', groupExcessMs: 18000});
  const text = markdown([row], 0);
  assert.match(text, /3\/6 runs passed/);
  assert.match(text, /Not in the times below: 2× open-failed in gateway; 1× invalid-evidence\./);
  assert.match(text, /18\.00 s in clean app data/);
  // Two runs cannot say what is usual, and none can give a time.
  assert.equal(summarize([android(), slow])[0].slowest, undefined);
  assert.doesNotMatch(markdown(summarize([failed]), 0), /Clean open/);
});

test('malformed and inconsistent records are rejected and reported', () => {
  assert.equal(validRun(android()), true);
  assert.equal(validRun(ios()), true);
  const without = (run, ...keys) => { const copy = {...run}; for (const key of keys) delete copy[key]; return copy; };
  const failed = (run, changes = {}) => ({...without(run, 'controlMs', 'runtime'), status: 'open-failed', ...changes});
  for (const [platform, make, other] of [['android', android, ios], ['ios', ios, android]]) {
    const run = make(), {runtime} = run, app = platform === 'ios' ? 'appSHA256' : 'apkSHA256';
    // Each field is required, typed and the record's own, at every level.
    for (const key of ['version', 'platform', 'mode', 'order', 'source', 'fixture', 'agent', 'os', 'gateway', 'quiet', 'host', 'wallMs', 'status',
      'phases', 'launch', 'milestones', 'openMs', 'controlMs', 'runtime']) assert.equal(validRun(without(run, key)), false, `${platform} without ${key}`);
    for (const key of Object.keys(runtime)) {
      for (const value of [undefined, null, 35, [runtime[key]], '', runtime[key] + '\n', 'a | b']) {
        assert.equal(validRun({...run, runtime: {...runtime, [key]: value}}), false, `${platform} runtime ${key} ${JSON.stringify(value)}`);
      }
      assert.equal(validRun({...run, runtime: without(runtime, key)}), false, `${platform} runtime without ${key}`);
    }
    for (const [label, changes] of Object.entries({
      'empty runtime': {runtime: {}}, 'inherited runtime': {runtime: Object.create(runtime)}, 'runtime list': {runtime: [runtime]},
      'extra runtime field': {runtime: {...runtime, note: 'private'}}, 'foreign runtime': {runtime: other().runtime},
      'extra field': {note: 'private'}, 'extra host field': {host: {...run.host, name: 'private'}},
      'extra state field': {host: {...run.host, after: {...idle, name: 'private'}}},
      'other app': {runtime: {...runtime, [app]: digest('0')}}, 'other agent': {runtime: {...runtime, agentSHA256: digest('0')}},
      'control after the run': {controlMs: run.wallMs + 1}, 'control before open': {controlMs: run.openMs - 1},
      'open beyond the run': {wallMs: run.openMs - 1}, 'phases beyond the open': {openMs: 20000},
      'no phases': {phases: {}, launch: {}, milestones: {}}, 'foreign phase': {phases: {...run.phases, ...(platform === 'ios' ? {focus: 1} : {server: 1})}},
      'unknown phase': {phases: {...run.phases, 'com.example.private': 1}}, 'negative': {phases: {boot: -1}}, 'fraction': {openMs: run.openMs + 0.5},
      'foreign mode': {mode: other().mode}, 'inherited platform': {platform: 'constructor'}, 'other version': {version: 2}, 'order': {order: 0},
      'unpinned fixture': {fixture: 'latest'}, 'a pass with a failed phase': {failedPhase: 'boot'},
      'template time without a template': {preparationMs: 1}, 'quiet on a busy host': {...busy, quiet: true},
      'quiet without a wake time': {host: {before: without(idle, 'wakeTime'), after: without(idle, 'wakeTime')}},
      'text as load': {host: {before: {...idle, loadPerCore: 'private'}, after: idle}, quiet: false},
    })) assert.equal(validRun({...run, ...changes}), false, `${platform} ${label}`);
    // A failure's times have to be possible too. Its phase has to exist here.
    assert.equal(validRun(failed(run, {failedPhase: 'boot'})), true);
    for (const [label, changes] of Object.entries({'open beyond the run': {openMs: run.wallMs + 1}, 'a verified control': {controlMs: run.controlMs},
      'a runtime': {runtime}, 'unknown phase': {failedPhase: 'screen'}, 'foreign phase': {failedPhase: platform === 'ios' ? 'focus' : 'server'}})) {
      assert.equal(validRun(failed(run, changes)), false, `${platform} failure with ${label}`);
    }
  }
  assert.equal(validRun(android({launch: {}})), false);
  assert.equal(validRun(ios({launch: {start: 1}})), false);
  assert.equal(validRun(ios({milestones: {connected: 9051}})), false);
  assert.equal(validRun(android({agentBundle: digest('c')})), false);
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'native-startup-'));
  try {
    const file = path.join(dir, 'runs.jsonl');
    fs.writeFileSync(file, [JSON.stringify(android()), '{"cut', 'null', JSON.stringify(android({openMs: -1}))].join('\n') + '\n');
    const {runs, invalid} = readRuns([file]);
    assert.deepEqual([runs.length, invalid], [1, 3]);
    const result = spawnSync(process.execPath, [path.join(__dirname, 'native-startup.cjs'), 'summary', file], {encoding: 'utf8'});
    assert.equal(result.status, 1);
    assert.match(result.stdout, /3 malformed or repeated record\(s\) were not counted/);
    fs.writeFileSync(file, '\n');
    const empty = spawnSync(process.execPath, [path.join(__dirname, 'native-startup.cjs'), 'summary', file], {encoding: 'utf8'});
    assert.equal(empty.status, 1);
    assert.match(empty.stderr, /no valid records/);
  } finally { fs.rmSync(dir, {recursive: true, force: true}); }
});

test('the driver digest pins the agent on Android and the XCTest bundle has its own pin on iOS', () => {
  // On iOS `agent` covers the whole Products directory, so it never equals
  // the receipt's digest of the bundle. That difference is not a failure.
  assert.notEqual(ios().agent, ios().runtime.agentSHA256);
  assert.equal(validRun(ios({agent: digest('7')})), true);
  assert.equal(validRun(ios({agentBundle: digest('7')})), false);
  assert.equal(validRun(android({agent: digest('7')})), false);
  // The first records had no bundle pin. The summary says so.
  const unpinned = ios();
  delete unpinned.agentBundle;
  assert.equal(validRun(unpinned), true);
  assert.match(markdown(summarize([unpinned]), 0), /did not pin the XCTest bundle/);
  assert.doesNotMatch(markdown(summarize([ios(), android()]), 0), /did not pin/);
});

test('nothing outside the fixed fields reaches the summary', () => {
  const leaky = android({note: 'PRIVATE'});
  leaky.runtime.note = 'PRIVATE';
  assert.doesNotMatch(markdown(summarize([leaky]), 0), /PRIVATE/);
});

test('huge, repeated and special inputs are bounded', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'native-startup-'));
  try {
    const file = path.join(dir, 'private-name.jsonl');
    const refused = expected => assert.throws(() => readRuns([file]), error => expected.test(error.message) && !error.message.includes('private'));
    // A repeated record, in one file or by naming a file twice, is one run.
    fs.writeFileSync(file, (JSON.stringify(android()) + '\n').repeat(2));
    assert.deepEqual([readRuns([file]).runs.length, readRuns([file]).invalid], [1, 1]);
    assert.deepEqual([readRuns([file, file]).runs.length, readRuns([file, file]).invalid], [1, 3]);
    // Exporting the same observation with different key order does not
    // turn it into another measurement.
    const reordered = android();
    reordered.runtime = Object.fromEntries(Object.entries(reordered.runtime).reverse());
    fs.writeFileSync(file, JSON.stringify(android()) + '\n' + JSON.stringify(reordered) + '\n');
    const duplicate = readRuns([file]);
    assert.deepEqual([duplicate.runs.length, duplicate.invalid], [1, 1]);
    fs.writeFileSync(file, JSON.stringify(android()) + ' '.repeat(limits.lineBytes) + '\n');
    assert.deepEqual(readRuns([file]), {runs: [], invalid: 1});
    fs.writeFileSync(file, '{}\n'.repeat(limits.records));
    assert.equal(readRuns([file]).invalid, limits.records);
    fs.appendFileSync(file, '{}\n');
    refused(/more than 1000 records/);
    fs.writeFileSync(file, Buffer.alloc(limits.fileBytes + 1, 10));
    refused(/^cannot read input 1: larger than/);
    fs.rmSync(file);
    refused(/^cannot read input 1: ENOENT$/);
    fs.mkdirSync(file);
    refused(/^cannot read input 1: (not a regular file|E[A-Z]+)$/);
    if (process.platform !== 'win32') {
      fs.rmdirSync(file);
      assert.equal(spawnSync('mkfifo', [file]).status, 0);
      refused(/not a regular file/);
    }
    assert.throws(() => readRuns(Array(limits.files + 1).fill(file)), /at most 20 files/);
  } finally { fs.rmSync(dir, {recursive: true, force: true}); }
  const rows = Array.from({length: limits.rows + 1}, (_, i) => android({source: i.toString(16).padStart(12, '0')}));
  assert.throws(() => summarize(rows), /more than 100 different settings/);
  // The largest accepted input still gives a short summary.
  const phases = android().phases;
  const many = Array.from({length: limits.records}, (_, i) => android({source: (i % limits.rows).toString(16).padStart(12, '0'), fixtureMs: i, phases}));
  assert(Buffer.byteLength(markdown(summarize(many), 0)) < 512 * 1024);
});

test('only complete, validated evidence makes a run count', () => {
  for (const [platform, make] of [['android', android], ['ios', ios]]) {
    const {runtime, status, phases, launch, milestones, openMs, controlMs, ...base} = make();
    const receipt = {version: 2, runId: 'r1', attempt: 1, target: platform + ':finance', status: 'passed', exitCode: 0, executed: true, validated: true,
      failureCount: 0, executedTests: 1, skippedTests: 0, targetAssertions: 1, [platform + 'Runtimes']: [{...runtime, bundle: 'private'}]};
    const result = {version: 2, runId: 'r1', outcome: 'passed', complete: true, plannedJobs: 1, skippedInputs: 0, passed: 1, failed: 0,
      canceled: 0, timedOut: 0, errors: 0, receipts: [receipt]};
    const timing = {opened: true, openMs, controlMs, phases, launch, agent: milestones};
    // The recorded pass is exactly the valid record: no other receipt field.
    assert.deepEqual(record(base, result, timing), make());
    const invalid = (label, value, times = timing) => {
      const run = record(base, value, times);
      assert.equal(run.status, 'invalid-evidence', `${platform} ${label}`);
      // Still a record the summary accepts and shows.
      assert.equal(validRun(run), true, label);
    };
    for (const [label, changes] of Object.entries({
      'no receipt': {receipts: []}, 'the same receipt twice': {receipts: [receipt, receipt]},
      'a failed and a passed receipt': {receipts: [{...receipt, status: 'failed'}, receipt]}, 'receipts by name': {receipts: {0: receipt, length: 1}},
      'an empty receipt': {receipts: [null]}, 'incomplete': {complete: false}, 'incomplete as text': {complete: 'true'}, 'a failure count': {failed: 1},
      'an error count': {errors: 1}, 'no pass counted': {passed: 0}, 'two passes': {passed: 2}, 'two jobs': {plannedJobs: 2}, 'a skipped input': {skippedInputs: 1},
      'another version': {version: 1}, 'no run': {runId: undefined},
    })) invalid(label, {...result, ...changes});
    for (const [label, changes] of Object.entries({
      'attempt 0': {attempt: 0}, 'attempt 2': {attempt: 2}, 'attempt as text': {attempt: '1'}, 'no attempt': {attempt: undefined}, 'another run': {runId: 'r2'},
      'another target': {target: 'web:finance'}, 'another version': {version: 1},
      'failed': {status: 'failed'}, 'timed out': {status: 'timed_out'}, 'an exit code': {exitCode: 1}, 'not executed': {executed: false},
      'unvalidated': {validated: false}, 'a failure': {failureCount: 1}, 'a failure summary': {failureSummary: {}}, 'an error': {error: 'x'},
      'a skip': {skippedTests: 1}, 'a flaky pass': {flakyTests: 1}, 'a partial pass': {partialTests: 1}, 'two tests': {executedTests: 2},
      'no assertion': {targetAssertions: 0}, 'two assertions': {targetAssertions: 2}, 'setup trouble': {targetSetup: [{phase: 'boot'}]},
      'unremoved device': {targetCleanup: [{}]}, 'no runtime': {[platform + 'Runtimes']: undefined}, 'two runtimes': {[platform + 'Runtimes']: [runtime, runtime]},
      'both platforms': {[platform === 'ios' ? 'androidRuntimes' : 'iosRuntimes']: [runtime]},
      'an empty runtime': {[platform + 'Runtimes']: [{}]},
      'another app': {[platform + 'Runtimes']: [{...runtime, [platform === 'ios' ? 'appSHA256' : 'apkSHA256']: digest('0')}]},
    })) invalid(label, {...result, receipts: [{...receipt, ...changes}]});
    for (const [label, times] of Object.entries({'unreadable': null, 'a list': [], 'extra field': {...timing, note: 'private'}, 'not opened': {...timing, opened: false},
      'opened as text': {...timing, opened: 'true'}, 'no control': {opened: true, openMs, phases, launch, agent: milestones},
      'control after the run': {...timing, controlMs: base.wallMs + 1}, 'unknown phase': {...timing, phases: {...phases, private: 1}}})) invalid(label, result, times);
    invalid('no result', undefined);
    assert.equal(record(base, result, undefined).status, 'invalid-evidence');

    const failure = (changes, times) => record(base, {...result, outcome: 'failed', passed: 0, failed: 1, complete: true,
      receipts: [{...receipt, status: 'failed', exitCode: 1, ...changes}]}, times);
    const {controlMs: _, ...noControl} = timing;
    assert.equal(failure({}, noControl).status, 'control-failed');
    assert.equal(failure({}, noControl).openMs, openMs);
    assert.equal(failure({}, timing).status, 'failed-after-control');
    const stopped = {opened: false, openMs: 1000, phases: {boot: 900}, launch: {}, agent: {}};
    const open = failure({targetSetup: [{phase: 'boot'}]}, stopped);
    assert.deepEqual([open.status, open.failedPhase, open.openMs, open.phases], ['open-failed', 'boot', 1000, {boot: 900}]);
    // The worker was killed before it could write its timing.
    assert.deepEqual([failure({targetSetup: [{phase: 'boot'}]}, undefined)].map(run => [run.status, run.failedPhase, run.openMs]), [['open-failed', 'boot', undefined]]);
    assert.equal(failure({targetSetup: [{phase: 'private'}]}, undefined).status, 'invalid-evidence');
    // A finished open and a failed one contradict each other, as do a failed run and a passed receipt.
    assert.equal(failure({targetSetup: [{phase: 'boot'}]}, noControl).status, 'invalid-evidence');
    assert.equal(failure({status: 'passed'}, noControl).status, 'invalid-evidence');
    for (const run of [open, failure({}, noControl), failure({}, timing)]) assert.equal(validRun(run), true);
    const [row] = summarize([make(), open, failure({}, timing), record(base, undefined, undefined)]);
    assert.deepEqual([row.runs, row.passed, row.failed], [4, 1, {'open-failed in boot': 1, 'failed-after-control': 1, 'invalid-evidence': 1}]);
  }
  assert.deepEqual(outcome('android', undefined, undefined), {status: 'invalid-evidence'});
});

test('the order alternates and a busy host is recognized', () => {
  assert.deepEqual(schedule(['cold', 'snapshot'], 3), ['cold', 'snapshot', 'snapshot', 'cold', 'cold', 'snapshot']);
  assert.equal(quietHost(idle), true);
  assert.equal(quietHost({...idle, memoryPressure: null}), true);
  for (const change of [{loadPerCore: 0.51}, {devices: 1}, {memoryPressure: 2}]) assert.equal(quietHost({...idle, ...change}), false);
  // Our own device's load is expected afterwards. Another device, memory
  // pressure or a sleep in between is not.
  const before = {...idle, wakeTime: 100};
  assert.equal(quietRun(before, {...before, loadPerCore: 3}), true);
  for (const change of [{devices: 1}, {memoryPressure: 4}, {wakeTime: 200}]) assert.equal(quietRun(before, {...before, ...change}), false);
  assert.equal(quietRun({...before, loadPerCore: 2}, before), false);
});

test('arguments that would mislabel a series are refused', () => {
  assert.deepEqual(parse(['run', 'ios', '--out', '/tmp/x', '--modes', 'create,clone', '--rounds', '5']).selected, ['create', 'clone']);
  for (const args of [[], ['summary'], ['run', 'web', '--out', 'x'], ['run', 'ios'], ['run', 'ios', '--out', 'x', '--modes', 'cold'],
    ['run', 'ios', '--out', 'x', '--modes', 'clone,clone'], ['run', 'ios', '--out', 'x', '--rounds', '0'],
    ['run', 'ios', '--out', 'x', '--preparation-ms', '1.5'], ['run', 'ios', '--out', 'x', '--retries', '1']]) assert.throws(() => parse(args), undefined, args.join(' '));
});
