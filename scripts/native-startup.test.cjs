'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const {spawnSync} = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {setupPhases} = require('../packages/playwright/dist/target-setup');
const {launchParts} = require('../packages/playwright/dist/open-timings');
const {groups, validRun, readRuns, attribution, summarize, markdown, schedule, quietHost, quietRun, outcome, parse} = require('./native-startup.cjs');

// Synthetic durations. They are not measurements.
const digest = letter => letter.repeat(64);
function android(changes = {}) {
  return {version: 1, platform: 'android', mode: 'cold', order: 1, source: 'a'.repeat(12), fixture: digest('b'), agent: digest('c'), os: '',
    gateway: false, quiet: true, fixtureMs: 4000, wallMs: 40000, status: 'passed', openMs: 30000, controlMs: 33000,
    phases: {artifact: 500, boot: 1000, bootstatus: 13000, install: 3000, 'agent-install': 1000, instrumentation: 500, 'clear-data': 300,
      'broadcast-barrier': 5000, launch: 4500, focus: 200, metadata: 400},
    launch: {settle: 2500, start: 2000}, milestones: {},
    runtime: {api: '35', abi: 'arm64-v8a', emulator: '36.4.9', apkSHA256: digest('b'), agentSHA256: digest('c')}, ...changes};
}
function ios(changes = {}) {
  return {version: 1, platform: 'ios', mode: 'create', order: 1, source: 'a'.repeat(12), fixture: digest('d'), agent: digest('e'), os: '26.5',
    gateway: false, quiet: true, wallMs: 50000, status: 'passed', openMs: 37000, controlMs: 41000,
    phases: {create: 500, boot: 400, bootstatus: 18000, install: 3000, server: 9000, session: 1000, metadata: 5000}, launch: {},
    milestones: {xcodebuild: 20, installed: 4000, connected: 8000, identified: 8900},
    runtime: {os: '26.5', architecture: 'arm64', xcode: '27.3', deviceType: 'com.apple.CoreSimulator.SimDeviceType.iPhone-16',
      appSHA256: digest('d'), agentSHA256: digest('e')}, ...changes};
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
  const variants = [android(), android({mode: 'snapshot', preparationMs: 37290}), android({fixture: digest('f')}), android({agent: digest('f')}),
    android({source: 'a'.repeat(12) + '-dirty'}), android({quiet: false}), android({gateway: true}), ios(), ios({mode: 'clone'}), ios({os: '27.2'})];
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
  const failed = android({status: 'open-failed', failedPhase: 'gateway', openMs: 1000, controlMs: undefined, runtime: undefined, phases: {boot: 1000}, launch: {}});
  const [row] = summarize([android(), android({openMs: 32000, controlMs: 34000}), slow, failed, android({status: 'invalid-evidence', runtime: undefined})]);
  assert.deepEqual([row.runs, row.passed], [5, 3]);
  assert.deepEqual(row.failed, ['open-failed in gateway', 'invalid-evidence']);
  assert.deepEqual(row.open, {median: 32000, min: 30000, max: 50000});
  assert.deepEqual(row.control, {median: 3000, min: 2000, max: 3000});
  assert.deepEqual(row.slowest, {excessMs: 18000, group: 'clean app data', groupExcessMs: 18000});
  const text = markdown([row], 0);
  assert.match(text, /3\/5 runs passed/);
  assert.match(text, /Not in the times below: open-failed in gateway; invalid-evidence\./);
  assert.match(text, /18\.00 s in clean app data/);
  // Two runs cannot say what is usual, and none can give a time.
  assert.equal(summarize([android(), slow])[0].slowest, undefined);
  assert.doesNotMatch(markdown(summarize([failed]), 0), /Clean open/);
});

test('malformed and inconsistent records are rejected and reported', () => {
  assert.equal(validRun(android()), true);
  assert.equal(validRun(ios()), true);
  for (const [label, run] of Object.entries({
    'unknown phase': android({phases: {...android().phases, 'com.example.private': 1}}),
    'fraction': android({openMs: 1.5}),
    'negative': android({phases: {boot: -1}}),
    'phases beyond the open': android({openMs: 20000}),
    'control before open': android({controlMs: 29000}),
    'open beyond the run': android({wallMs: 20000}),
    'launch without its parts': android({launch: {}}),
    'launch parts on iOS': ios({launch: {start: 1}}),
    'no phases': ios({phases: {}}),
    'no runtime': android({runtime: undefined}),
    'text in the runtime': android({runtime: {...android().runtime, emulator: 'a | b'}}),
    'foreign mode': android({mode: 'clone'}),
    'inherited platform': android({platform: 'constructor'}),
    'other version': android({version: 2}),
    'unpinned fixture': android({fixture: 'latest'}),
    'unknown failure phase': android({status: 'open-failed', failedPhase: 'screen'}),
  })) assert.equal(validRun(run), false, label);
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'native-startup-'));
  try {
    const file = path.join(dir, 'runs.jsonl');
    fs.writeFileSync(file, [JSON.stringify(android()), '{"cut', 'null', JSON.stringify(android({openMs: -1}))].join('\n') + '\n');
    const {runs, invalid} = readRuns([file]);
    assert.deepEqual([runs.length, invalid], [1, 3]);
    const result = spawnSync(process.execPath, [path.join(__dirname, 'native-startup.cjs'), 'summary', file], {encoding: 'utf8'});
    assert.equal(result.status, 1);
    assert.match(result.stdout, /3 malformed record\(s\) were not counted/);
    fs.writeFileSync(file, '\n');
    const empty = spawnSync(process.execPath, [path.join(__dirname, 'native-startup.cjs'), 'summary', file], {encoding: 'utf8'});
    assert.equal(empty.status, 1);
    assert.match(empty.stderr, /no valid records/);
  } finally { fs.rmSync(dir, {recursive: true, force: true}); }
});

test('only complete, validated evidence makes a run count', () => {
  const runtime = {...android().runtime, bundle: 'private'};
  const receipt = {attempt: 1, validated: true, targetAssertions: 1, androidRuntimes: [runtime]};
  const result = {outcome: 'passed', complete: true, receipts: [receipt]};
  const timing = {opened: true, openMs: 1, controlMs: 2};
  assert.deepEqual(outcome('android', result, timing), {status: 'passed', runtime: android().runtime});
  for (const [label, value, times] of [
    ['no result', undefined, timing], ['no timing', result, undefined], ['incomplete', {...result, complete: false}, timing],
    ['unvalidated', {...result, receipts: [{...receipt, validated: false}]}, timing],
    ['a retry', {...result, receipts: [{...receipt, attempt: 2}]}, timing], ['two receipts', {...result, receipts: [receipt, receipt]}, timing],
    ['no assertion', {...result, receipts: [{...receipt, targetAssertions: 0}]}, timing],
    ['no runtime', {...result, receipts: [{...receipt, androidRuntimes: []}]}, timing],
    ['a spec that never opened', {outcome: 'failed', receipts: [receipt]}, undefined],
  ]) assert.deepEqual(outcome('android', value, times), {status: 'invalid-evidence'}, label);
  const failed = extra => ({outcome: 'failed', receipts: [{...receipt, ...extra}]});
  assert.deepEqual(outcome('android', failed(), timing), {status: 'control-failed'});
  assert.deepEqual(outcome('android', failed({targetSetup: [{phase: 'gateway'}]}), {opened: false}), {status: 'open-failed', failedPhase: 'gateway'});
  // The worker was killed before it could write its timing.
  assert.deepEqual(outcome('android', failed({targetSetup: [{phase: 'server'}]}), undefined), {status: 'open-failed', failedPhase: 'server'});
});

test('the order alternates and a busy host is recognized', () => {
  assert.deepEqual(schedule(['cold', 'snapshot'], 3), ['cold', 'snapshot', 'snapshot', 'cold', 'cold', 'snapshot']);
  const idle = {loadPerCore: 0.2, devices: 0, memoryPressure: 1};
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
