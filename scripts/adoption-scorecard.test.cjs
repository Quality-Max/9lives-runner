'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {spawnSync} = require('node:child_process');
const {validate, summarize, markdown, read, MAX_BYTES} = require('./adoption-scorecard.cjs');

const script = path.join(__dirname, 'adoption-scorecard.cjs');
const docs = path.join(__dirname, '..', 'docs', 'adoption');
const load = name => JSON.parse(fs.readFileSync(path.join(docs, name), 'utf8'));
const cli = (...args) => spawnSync(process.execPath, [script, ...args], {encoding: 'utf8'});

const notReached = {result: 'not-reached', profile: null, minutes: null};
const active = (alias, changes = {}) => ({
  alias, consent: true, day: 28,
  setup: {result: 'succeeded', minutes: 10, reason: null},
  firstScan: {result: 'useful', profile: 'clean', minutes: 4}, firstRun: notReached,
  ci: 'activated', week1: 'retained', week4: 'retained',
  findings: {actionable: 1, false: 0, noisy: 0, unreviewed: 0},
  gate: {state: 'enabled', reason: null}, dropout: null, ...changes,
});
const failedSetup = (alias, changes = {}) => active(alias, {
  setup: {result: 'failed', minutes: null, reason: 'install'},
  firstScan: notReached,
  ci: 'not-attempted', week1: 'not-retained', week4: 'not-retained',
  findings: {actionable: 0, false: 0, noisy: 0, unreviewed: 0},
  gate: {state: 'never-enabled', reason: null}, ...changes,
});
const pilot = (projects, changes = {}) => ({version: 1, kind: 'pilot', withdrawn: 0, projects, ...changes});
const report = card => markdown(summarize(validate(card)));

test('the published demonstration summary is what the script prints, and says it is invented', () => {
  const run = cli(path.join(docs, 'demo-scorecard.json'));
  assert.equal(run.status, 0, run.stderr);
  assert.equal(run.stdout, fs.readFileSync(path.join(docs, 'demo-summary.md'), 'utf8').replaceAll('\r\n', '\n'));
  assert.match(run.stdout, /^# DEMONSTRATION DATA/);
  assert.match(run.stdout, /DEMONSTRATION DATA: do not cite these numbers\.\n$/);
  assert.doesNotMatch(run.stdout, /\bP\d\d\b/, 'no alias reaches the summary');
});

test('setup failures, dropouts and missing answers stay in the enrolled denominators', () => {
  const summary = summarize(validate(pilot([
    active('P01'),
    failedSetup('P02', {dropout: {day: 1, reason: 'setup'}}),
    active('P03', {week1: 'not-retained', week4: 'not-retained', gate: {state: 'disabled', reason: 'noisy-findings'}, dropout: {day: 5, reason: 'noisy-findings'}}),
    active('P04', {week4: 'missing', findings: 'missing', gate: {state: 'missing', reason: null}}),
    active('P05', {day: 27, week4: 'not-due'}),
  ])));
  assert.deepEqual(summary.status, {participating: 3, setupFailed: 1, droppedOut: 1});
  assert.equal(summary.dropouts, 2, 'the dropout after a failed setup is still a dropout');
  const text = markdown(summary);
  assert.match(text, /\| Setup succeeded \| 4\/5 \(80%\) \| enrolled \| 5\/5 \| 0 \|/);
  assert.match(text, /\| Week one retained \| 3\/5 \(60%\) \|.* 0 not due \| 5\/5 \| 0 \|/);
  assert.match(text, /\| Week four retained \| 1\/4 \(25%\) \|.* 1 not due \| 3\/4 \| 1 \|/);
  assert.match(text, /\| Projects with an actionable finding \| 3\/5 \(60%\) \| enrolled \| 4\/5 \| 1 \|/);
});

test('false, noisy and unreviewed findings are counted apart from actionable ones', () => {
  const text = report(pilot([active('P01', {findings: {actionable: 1, false: 2, noisy: 3, unreviewed: 4}})]));
  for (const [name, value] of [['Actionable', '1/10 (10%)'], ['False', '2/10 (20%)'], ['Noisy', '3/10 (30%)'], ['Unreviewed', '4/10 (40%)']]) {
    assert.ok(text.includes(`| ${name} | ${value} |`), name);
  }
});

test('a useful run alone never counts as a useful scan', () => {
  const run = {result: 'useful', profile: 'clean', minutes: 2};
  const text = report(pilot([
    active('P01', {firstScan: notReached, firstRun: run}),
    active('P02', {firstScan: {result: 'missing', profile: null, minutes: null}, firstRun: run}),
    active('P03', {firstScan: {result: 'not-useful', profile: 'clean', minutes: null}, firstRun: run}),
  ]));
  assert.match(text, /\| First useful `9l scan`, clean profile \| 0\/3 \(0%\) \| enrolled \| 2\/3 \| 1 \|/);
  assert.match(text, /\| First useful `9l run`, clean profile \| 3\/3 \(100%\) \| enrolled \| 3\/3 \| 0 \|/);
  assert.match(text, /useful `9l scan`, clean profile: not measured \(0 of 0 timed\)/);
  const {firstRun, ...withoutRun} = active('P01');
  assert.throws(() => validate(pilot([withoutRun])), /firstRun is required/);
  assert.throws(() => validate(pilot([{...withoutRun, firstValue: firstRun}])), /firstRun is required/);
});

test('a first scan outside a clean profile does not count or set the median', () => {
  const at = (alias, profile, minutes) => active(alias, {firstScan: {result: 'useful', profile, minutes}});
  const text = report(pilot([at('P01', 'clean', 4), at('P02', 'clean', 8), at('P03', 'clean', 'missing'), at('P04', 'existing', 1), at('P05', 'missing', 1)]));
  assert.match(text, /\| First useful `9l scan`, clean profile \| 3\/5 \(60%\) \| enrolled \| 4\/5 \| 1 \|/);
  assert.match(text, /useful `9l scan`, clean profile: 6 min median \(2 of 3 timed\)/);
  assert.match(text, /`9l scan` answers: 1 useful outside a clean profile, 1 useful with no profile recorded, 0 not useful, 0 not reached, 0 missing/);
});

test('unknown gate history is reported and left out of the disabled rate only', () => {
  const gate = (alias, state, reason = null) => active(alias, {gate: {state, reason}});
  const text = report(pilot([gate('P01', 'enabled'), gate('P02', 'disabled', 'slow'), gate('P03', 'never-enabled'), gate('P04', 'missing'), gate('P05', 'missing')]));
  assert.match(text, /\| Gate ever enabled \| 2\/5 \(40%\) \| enrolled \| 3\/5 \| 2 \|/);
  assert.match(text, /\| Gate disabled \| 1\/2 \(50%\) \| known to have enabled a gate \| 2\/2 \| 0 \|/);
  assert.match(text, /exception: 2 project\(s\) with unknown gate history are left out/);
});

test('withdrawn projects are reported as excluded, without a claim of deletion', () => {
  const text = report(pilot([active('P01')], {withdrawn: 2}));
  assert.match(text, /2 withdrew consent and are excluded from every count below\. Deleting their data is a manual task that this script cannot check\./);
  assert.doesNotMatch(text, /deleted/);
  assert.match(text, /limits are a draft\. A maintainer must approve them before any pilot/);
});

test('an empty cohort reports nothing measured instead of a rate', () => {
  const text = report(pilot([]));
  assert.doesNotMatch(text, /%|NaN|null|undefined/);
  assert.match(text, /\| Setup succeeded \| not measured \|/);
});

test('a small pilot is marked as not publishable', () => {
  const rows = [1, 2, 3, 4, 5].map(i => active(`P0${i}`));
  assert.match(report(pilot(rows.slice(0, 4), {withdrawn: 1})), /Do not publish: fewer than 5 projects/);
  const five = report(pilot(rows));
  assert.doesNotMatch(five, /Do not publish|DEMONSTRATION/);
  assert.match(five, /Not independently verified/);
});

test('contradictory or incomplete rows are refused', () => {
  const refused = [
    ['consent', active('P01', {consent: false}), /consent must be true/],
    ['ended week left open', active('P01', {week4: 'not-due'}), /week4 must be one of: retained, not-retained, missing/],
    ['week answered early', active('P01', {day: 27}), /week4 must be one of: not-due/],
    ['retained after dropout', active('P01', {gate: {state: 'missing', reason: null}, dropout: {day: 20, reason: 'slow'}}), /week4 must be not-retained after a dropout/],
    ['dropout in the future', active('P01', {dropout: {day: 29, reason: 'slow'}}), /dropout\.day/],
    ['enabled after dropout', active('P01', {week4: 'not-retained', dropout: {day: 20, reason: 'slow'}}), /cannot be enabled/],
    ['failed setup recorded as missing use', failedSetup('P01', {week1: 'missing'}), /week1 must be not-retained/],
    ['use without setup', failedSetup('P01', {ci: 'activated'}), /setup\.result must be succeeded/],
    ['finding without setup', failedSetup('P01', {findings: {actionable: 1, false: 0, noisy: 0, unreviewed: 0}}), /setup\.result must be succeeded/],
    ['failure without reason', failedSetup('P01', {setup: {result: 'failed', minutes: null, reason: null}}), /setup\.reason must be one of/],
    ['disabled gate without reason', active('P01', {gate: {state: 'disabled', reason: null}}), /gate\.reason must be one of/],
    ['reason for an enabled gate', active('P01', {gate: {state: 'enabled', reason: 'slow'}}), /gate\.reason must be null/],
    ['unrecorded time', active('P01', {firstScan: {result: 'useful', profile: 'clean', minutes: null}}), /firstScan\.minutes must be a time/],
    ['negative count', active('P01', {findings: {actionable: -1, false: 0, noisy: 0, unreviewed: 0}}), /findings\.actionable/],
    ['project name as alias', active('acme'), /alias must be P01 to P99/],
    ['alias P00', active('P00'), /alias must be P01 to P99/],
  ];
  for (const [name, row, message] of refused) assert.throws(() => validate(pilot([row])), message, name);
  validate(pilot([active('P01'), active('P99')]));
  assert.throws(() => validate(pilot([active('P01'), active('P01')])), /projects\[1\]\.alias is used twice/);
  assert.throws(() => validate(pilot([], {kind: undefined})), /kind must be one of/);
  assert.throws(() => validate(pilot([], {version: 2})), /version must be 1/);
});

test('private text is refused without being repeated', () => {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'adoption-'));
  const file = path.join(directory, 'private-name.json');
  const secret = 'private.example';
  const cards = [
    JSON.stringify(pilot([active('P01', {url: secret})])),
    JSON.stringify(pilot([active('P01', {[secret]: true})])),
    JSON.stringify(pilot([active(secret)])),
    JSON.stringify(pilot([active('P01', {dropout: {day: 1, reason: secret}})])),
    `{"version": ${secret}}`,
  ];
  try {
    for (const card of cards) {
      fs.writeFileSync(file, card);
      const run = cli(file);
      assert.equal(run.status, 1);
      assert.equal(run.stdout, '');
      assert.match(run.stderr, /^scorecard refused: .+\n$/);
      assert.ok(!run.stderr.includes(secret) && !run.stderr.includes('private-name'), run.stderr);
    }
    assert.match(cli(path.join(directory, 'absent')).stderr, /cannot be read/);
    assert.equal(cli().status, 2);
  } finally { fs.rmSync(directory, {recursive: true}); }
});

test('reads a bounded amount of one regular file and always closes it', t => {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'adoption-'));
  t.after(() => fs.rmSync(directory, {recursive: true}));
  const file = path.join(directory, 'private-name.json');
  const card = JSON.stringify(pilot([active('P01')]));
  const opened = t.mock.method(fs, 'openSync');
  const closed = t.mock.method(fs, 'closeSync');
  const reads = t.mock.method(fs, 'readSync');
  // Every outcome must close exactly the descriptor it opened.
  const outcome = check => {
    for (const mock of [opened, closed, reads]) mock.mock.resetCalls();
    check();
    assert.equal(opened.mock.callCount(), 1);
    assert.deepEqual(closed.mock.calls.map(call => call.arguments[0]), opened.mock.calls.filter(call => !call.error).map(call => call.result));
    return reads.mock.calls.reduce((total, call) => total + (call.result ?? 0), 0);
  };
  const write = text => { const fd = fs.openSync(file, 'w'); fs.writeSync(fd, text); fs.closeSync(fd); };

  write(card.padEnd(MAX_BYTES));
  assert.equal(outcome(() => assert.equal(read(file).projects[0].alias, 'P01')), MAX_BYTES);

  // Valid JSON far over the cap: only the cap can refuse it.
  write(card.padEnd(MAX_BYTES * 3));
  assert.equal(outcome(() => assert.throws(() => read(file), {message: `the scorecard must be at most ${MAX_BYTES} bytes`})), MAX_BYTES + 1);
  const run = cli(file);
  assert.deepEqual([run.status, run.stdout, run.stderr], [1, '', `scorecard refused: the scorecard must be at most ${MAX_BYTES} bytes\n`]);

  // Windows cannot open a directory at all.
  outcome(() => assert.throws(() => read(directory), {message: /^the scorecard (must be a regular file|cannot be read)$/}));

  write('{');
  outcome(() => assert.throws(() => read(file), {message: 'the scorecard is not valid JSON'}));
  reads.mock.mockImplementation(() => { throw new Error('private.example'); });
  outcome(() => assert.throws(() => read(file), {message: 'the scorecard cannot be read'}));
});

test('a named pipe is refused without waiting for a writer', {skip: process.platform === 'win32' && 'no named pipe files'}, t => {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'adoption-'));
  t.after(() => fs.rmSync(directory, {recursive: true}));
  const pipe = path.join(directory, 'pipe');
  assert.equal(spawnSync('mkfifo', [pipe]).status, 0);
  const run = spawnSync(process.execPath, [script, pipe], {encoding: 'utf8', timeout: 20000});
  assert.deepEqual([run.status, run.stderr], [1, 'scorecard refused: the scorecard must be a regular file\n']);
});

test('the template is refused until consent is recorded', () => {
  const template = load('scorecard-template.json');
  assert.throws(() => validate(template), /consent must be true/);
  template.projects[0].consent = true;
  assert.equal(summarize(validate(template)).status.settingUp, 1);
});
