const assert = require('node:assert/strict');
const {createHash} = require('node:crypto');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {test} = require('node:test');
const {discardContent, smokeCases, installDriver, checkedReceipt, checkedProbe, startupTrace} = require('./native-agent-smoke.cjs');

test('nightly selection includes every declared fault and rejects mixed or unknown cases', () => {
  const cases = args => smokeCases(args, ['healthy', 'defect'], {defect: [], 'agent-lost': []});
  assert.deepEqual(cases([]), ['healthy', 'defect']);
  assert.deepEqual(cases(['--all']), ['healthy', 'defect', 'agent-lost']);
  assert.deepEqual(cases(['agent-lost']), ['agent-lost']);
  assert.throws(() => cases(['--all', 'healthy']), /unknown native agent case/);
  assert.throws(() => cases(['typo']), /unknown native agent case/);
});

test('a different cached driver or a missing device check fails before opening a device', () => {
  function prepare(change) {
    installDriver((_, [, command]) => {
      const driver = {platform: 'android', status: 'installed', sha256: 'a'.repeat(64), checks: [{name: 'avd', ok: true}]};
      change(driver, command);
      return {status: 0, stdout: JSON.stringify({command, deviceProtocol: '9l.device/1', drivers: [driver]})};
    }, '9l', 'android');
  }
  for (const action of ['list', 'doctor']) {
    assert.throws(() => prepare((driver, command) => {
      if (command === action) driver.sha256 = 'b'.repeat(64);
    }), assert.AssertionError);
  }
  assert.throws(() => prepare((driver, command) => {
    if (command === 'doctor') driver.checks = [];
  }), /doctor did not check avd/);
});

test('a failed live transfer reports only bounded diagnostic fields', () => {
  const unexpected = (failure, stop = 'test_failed') => {
    const receipt = {
      attempt: 1, validated: true, agentProvenance: {status: 'matched'}, verifiedAssertions: 0,
      iosRuntimes: [{deviceProtocol: '9l.device/1'}], durationMs: 412000, failureSummary: {stop, tests: [failure]},
    };
    checkedReceipt({status: 1, stdout: JSON.stringify({outcome: 'failed', receipts: [receipt]})}, 'ios', 'healthy');
  };
  assert.throws(() => unexpected({operation: 'fill', reason: 'operation_timeout', layer: 'automation'}),
    /healthy unexpected result \(fill \/ operation_timeout \/ automation, 412000 ms\)/);
  assert.throws(() => unexpected({operation: 'field contents', reason: 'untrusted text', layer: 'other',
    class: 'private-class', step: 'private-step', status: 'private-status'}, 'private-stop'),
    error => {
      assert.match(error.message, /healthy unexpected result \(unknown \/ unknown \/ unknown, 412000 ms\)/);
      assert.match(error.message, /stop=unknown class=unknown status=unknown step=unknown assertions=0 last=unavailable/);
      assert.doesNotMatch(error.message, /field contents|untrusted text|other|private-/);
      return true;
    });
});

test('a fixture failure after the transfer identifies the last target step without printing evidence', t => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'native-smoke-'));
  t.after(() => fs.rmSync(dir, {recursive: true, force: true}));
  const stdoutPath = path.join(dir, 'private-path');
  const raw = [
    {type: 'step_end', operation: 'assert-state', status: 'passed'},
    {type: 'step_end', operation: 'tap', status: 'passed'},
    {type: 'step_end', operation: 'assert-visible', status: 'passed'},
    {type: 'step_end', operation: 'assert-text', status: 'passed', control: 'private-control'},
    {type: 'step_end', category: 'fixture', status: 'failed'},
    {type: 'test_end', status: 'failed'},
  ].map(frame => JSON.stringify(frame)).join('\n') + '\n';
  fs.writeFileSync(stdoutPath, raw);
  const evidence = {stdoutPath, stdoutSha256: createHash('sha256').update(raw).digest('hex')};
  const receipt = {
    attempt: 1, validated: true, agentProvenance: {status: 'matched'}, verifiedAssertions: 0,
    iosRuntimes: [{deviceProtocol: '9l.device/1'}], targetAssertions: 3, evidence,
    failureSummary: {stop: 'test_failed', tests: [{class: 'other', status: 'failed', step: 'fixture'}]},
  };
  const check = () => checkedReceipt({status: 1, stdout: JSON.stringify({outcome: 'failed', receipts: [receipt]})}, 'ios', 'healthy');
  assert.throws(check, error => {
    assert.match(error.message, /stop=test_failed class=other status=failed step=fixture assertions=3 last=assert-text\/passed/);
    assert.doesNotMatch(error.message, /private-/);
    return true;
  });
  fs.appendFileSync(stdoutPath, '{"type":"step_end","operation":"fill","status":"passed"}\n');
  assert.throws(check, /step=fixture assertions=3 last=unavailable/);
  fs.unlinkSync(stdoutPath);
  assert.throws(check, /step=fixture assertions=3 last=unavailable/);
});

test('a process failure without a failed test still reports the runner stop and rejects an incomplete pass', () => {
  const receipt = {
    attempt: 1, validated: true, agentProvenance: {status: 'matched'}, verifiedAssertions: 0,
    androidRuntimes: [{deviceProtocol: '9l.device/1'}], targetAssertions: 4,
    failureSummary: {stop: 'exit_without_failure'},
  };
  const check = (status, outcome) => checkedReceipt({status, stdout: JSON.stringify({outcome, complete: false,
    receipts: [receipt]})}, 'android', 'healthy');
  assert.throws(() => check(2, 'incomplete'), /exit=2 outcome=incomplete complete=false stop=exit_without_failure/);
  delete receipt.failureSummary;
  assert.throws(() => check(0, 'passed'), /exit=0 outcome=passed complete=false/);
});

test('a wrong receipt needs a successful read and reports only validated probe fields', t => {
  const lines = [];
  t.mock.method(console, 'log', line => lines.push(line));
  const failure = {operation: 'assert-text', reason: 'assertion_failed', layer: 'app'};
  const probe = {...failure, testId: 'private-test-name', probeMs: 111, server: 'unread', agent: 'alive',
    command: 'none', lookupBefore: 'ok', control: 'present', twin: 'unread', snapshot: 'ok',
    appTree: 'unread', appProcess: 'unread'};
  const check = changes => checkedProbe({targetLayers: [{...probe, ...changes}], failureSummary: {tests: [failure]}},
    'defect', 'assert-text', ['assertion_failed', 'app', 'present']);
  assert.throws(() => check({agent: 'untrusted text'}), /invalid target layer/);
  assert.deepEqual(lines, []);
  assert.equal(check({}).layer, 'app');
  assert.deepEqual(lines, ['defect probe (111 ms) agent=alive command=none lookup=ok control=present snapshot=ok process=unread']);
  assert.throws(() => check({command: 'failed', layer: 'unknown'}), assert.AssertionError);
  assert.match(lines.at(-1), /command=failed/);
  // A stopped process can also classify as app. That alone cannot prove
  // the text read completed.
  assert.throws(() => check({command: 'failed', appProcess: 'stopped'}), assert.AssertionError);
  assert.throws(() => check({lookupBefore: 'failed'}), assert.AssertionError);
});

test('an Android open failure reports its phase and original stop reason', () => {
  const receipt = {
    attempt: 1, validated: true, agentProvenance: {status: 'matched'}, durationMs: 317000,
    targetSetup: [{phase: 'instrumentation', reason: 'device-state-unknown'}],
    failureSummary: {tests: [{reason: 'operation_failed'}]},
  };
  const stdout = JSON.stringify({outcome: 'failed', receipts: [receipt]});
  assert.throws(() => checkedReceipt({status: 1, stdout}, 'android', 'healthy'), /instrumentation \/ operation_failed, 317000 ms/);
  receipt.targetSetup = [{phase: 'launch', reason: 'launch-rejected'}];
  const check = () => checkedReceipt({status: 1, stdout: JSON.stringify({outcome: 'failed', receipts: [receipt]})}, 'android', 'healthy');
  assert.throws(check, /launch \/ operation_failed \/ launch-rejected/);
  receipt.targetSetup[0].reason = 'launch-private';
  assert.throws(check, error => !error.message.includes('private') && /launch \/ operation_failed,/.test(error.message));
});

test('a seeded defect requires a first-attempt failure in a live session', () => {
  const receipt = {
    attempt: 1, validated: true, agentProvenance: {status: 'matched'}, verifiedAssertions: 0,
    iosRuntimes: [{deviceProtocol: '9l.device/1'}], durationMs: 412000,
    targetLayers: [{operation: 'assert-text', reason: 'assertion_failed', layer: 'app'}],
    failureSummary: {tests: [{operation: 'assert-text', reason: 'assertion_failed', layer: 'app'}]},
  };
  const check = (status, receipts, outcome = 'failed') =>
    checkedReceipt({status, stdout: JSON.stringify({outcome, receipts})}, 'ios', 'defect');
  assert.deepEqual(check(1, [receipt]), receipt);
  for (const targetLayers of [undefined, [], [...receipt.targetLayers, ...receipt.targetLayers]]) {
    assert.throws(() => check(1, [{...receipt, targetLayers}]),
      /defect unexpected result \(assert-text \/ assertion_failed \/ app, 412000 ms\).*probes=(0|2)/);
  }
  const early = {operation: 'fill', reason: 'operation_timeout', layer: 'automation'};
  assert.throws(() => check(1, [{...receipt, failureSummary: {tests: [early]}}]),
    /defect unexpected result \(fill \/ operation_timeout \/ automation, 412000 ms\)/);
  assert.throws(() => check(2, [receipt]), assert.AssertionError);
  assert.throws(() => check(1, [receipt], 'cancelled'), assert.AssertionError);
  assert.throws(() => check(1, [receipt, receipt]), /no retries/);
  assert.throws(() => check(1, [{...receipt, iosRuntimes: [], targetSetup: [{phase: 'bootstatus', reason: 'device-state-unknown'}]}]),
    /bootstatus \/ device-state-unknown/);
  const stopped = {...receipt, iosRuntimes: [], durationMs: 317000};
  for (const reason of ['operation_timeout', 'deadline']) {
    const timedOut = {...stopped, targetSetup: [{phase: 'session', reason: 'device-state-unknown'}],
      failureSummary: {tests: [{reason}]}};
    assert.throws(() => check(1, [timedOut]), new RegExp(`session / ${reason}, 317000 ms`));
  }
  assert.throws(() => check(1, [{...stopped, targetSetup: [{phase: 'arbitrary text', reason: 'arbitrary text'}]}]),
    /unknown \/ unknown, 317000 ms/);
  assert.throws(() => check(1, [{...stopped, failureSummary: {tests: [{reason: 'operation_timeout'}]}}]),
    /unknown \/ operation_timeout, 317000 ms/);
  assert.throws(() => check(1, [{...stopped, failureSummary: {tests: [{reason: 'arbitrary text'}]}}]),
    /unknown \/ unknown, 317000 ms/);
});

test('a startup trace names the phase an unsettled open stopped in', () => {
  const lines = entries => entries.map(entry => JSON.stringify(entry)).join('\n');
  // A worker stopped at its deadline during the server phase.
  assert.deepEqual(startupTrace(lines([{ms: 0, event: 'open'}, {ms: 0, event: 'phase', phase: 'tools'},
    {ms: 41000, event: 'phase', phase: 'boot'}, {ms: 98000, event: 'phase', phase: 'server'}])),
  ['open: tools@0ms boot@41000ms server@98000ms not settled']);
  // A settled open, then a second attempt that failed.
  assert.deepEqual(startupTrace(lines([{ms: 0, event: 'open'}, {ms: 0, event: 'phase', phase: 'tools'},
    {ms: 52000, event: 'opened', phases: {tools: 900, boot: 30000, session: 21100}},
    {ms: 0, event: 'open'}, {ms: 5, event: 'phase', phase: 'metadata'}, {ms: 335406, event: 'failed', phases: {}}])),
  ['open: tools@0ms opened after 52000ms (tools=900, boot=30000, session=21100)',
    'open: metadata@5ms failed after 335406ms (no totals)']);
  // An interrupted open followed by a retry stays marked as interrupted.
  assert.deepEqual(startupTrace(lines([{ms: 0, event: 'open'}, {ms: 100, event: 'phase', phase: 'server'},
    {ms: 0, event: 'open'}, {ms: 7, event: 'opened', phases: {session: 7}}])),
  ['open: server@100ms not settled', 'open: opened after 7ms (session=7)']);
});

test('a startup trace ends with the last observations inside the iOS server phase', () => {
  const lines = entries => entries.map(e => JSON.stringify(e)).join('\n');
  const open = [{ms: 0, event: 'open'}, {ms: 134235, event: 'phase', phase: 'server'},
    {ms: 134300, event: 'agent', at: {xcodebuild: 8}},
    {ms: 140300, event: 'agent', at: {'install-incomplete': 2004, xcodebuild: 8, 'runner-checked': 6010, 'install-checked': 6009, installed: 6009}}];
  // Installed, but no runner process in the last completed look; the settled and interrupted forms.
  assert.deepEqual(startupTrace(lines([...open, {ms: 602513, event: 'failed', phases: {server: 468257}}])),
    ['open: server@134235ms failed after 602513ms (server=468257) agent: xcodebuild+8ms installed+6009ms install-incomplete+2004ms install-checked+6009ms runner-checked+6010ms']);
  assert.deepEqual(startupTrace(lines(open)),
    ['open: server@134235ms not settled agent: xcodebuild+8ms installed+6009ms install-incomplete+2004ms install-checked+6009ms runner-checked+6010ms']);
  // The steps belong to their own open, and unknown names or values are dropped.
  assert.deepEqual(startupTrace(lines([...open, {ms: 0, event: 'open'},
    {ms: 5, event: 'agent', at: {xcodebuild: 5, '/Users/someone': 1, runner: 'pid 77', connected: -1}}])).at(-1),
  'open: not settled agent: xcodebuild+5ms');
});

test('a startup trace prints only known phases and integer milliseconds', () => {
  const text = ['not json', JSON.stringify({ms: 1, event: 'phase', phase: 'tools'}), JSON.stringify({ms: 0, event: 'open'}),
    JSON.stringify({ms: 2, event: 'phase', phase: '/Users/someone/App.app'}), JSON.stringify({ms: -1, event: 'phase', phase: 'boot'}),
    JSON.stringify({ms: 3, event: 'phase', phase: 'boot', extra: 'private'}),
    JSON.stringify({ms: 4, event: 'opened', phases: {boot: 3, secret: 9, server: 'slow', session: 1.5}})].join('\n');
  assert.deepEqual(startupTrace(text), ['open: boot@3ms opened after 4ms (boot=3)']);
  assert.deepEqual(startupTrace(''), []);
});

test('save-password evidence with login or screen content is removed whatever the outcome', t => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), '9l-save-password-'));
  t.after(() => fs.rmSync(root, {recursive: true, force: true}));
  const evidence = path.join(root, 'case'), log = path.join(evidence, 'run/stdout.log'), report = path.join(root, 'case.json');
  const write = (file, body) => {
    fs.mkdirSync(path.dirname(log), {recursive: true});
    fs.writeFileSync(log, '{"operation":"answer-alert","status":"failed"}\n');
    fs.writeFileSync(report, '{"outcome":"failed"}');
    fs.writeFileSync(file, body);
  };
  discardContent([evidence, report]); // nothing was written before the run stopped
  write(report, '{"outcome":"failed"}');
  discardContent([evidence, report]);
  assert.ok(fs.existsSync(log) && fs.existsSync(report), 'clean evidence of a failed run is kept');
  const png = Buffer.from('\x89PNG\r\n\x1a\n', 'latin1');
  for (const [file, body] of [[log, 'typed ada@example.com'], [log, 'typed synthetic-only'], [report, 'label Not Now'],
    [log, 'title Save Password?'], [path.join(evidence, 'run/capture.bin'), png], [path.join(evidence, 'run/screen.png'), ''],
    [path.join(evidence, 'run/video.webm'), '']]) {
    write(file, body);
    assert.throws(() => discardContent([evidence, report]), /the evidence was removed/);
    assert.ok(!fs.existsSync(evidence) && !fs.existsSync(report), file);
  }
  write(report, '{}');
  fs.symlinkSync(__filename, path.join(evidence, 'link'));
  assert.throws(() => discardContent([evidence, report]), /the evidence was removed/);
  assert.ok(fs.existsSync(__filename), 'a link is removed, never its target');
});
