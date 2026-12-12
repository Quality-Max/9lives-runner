const assert = require('node:assert/strict');
const {test} = require('node:test');
const {smokeCases, installDriver, checkedReceipt} = require('./native-agent-smoke.cjs');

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
  const unexpected = failure => {
    const receipt = {
      attempt: 1, validated: true, agentProvenance: {status: 'matched'}, verifiedAssertions: 0,
      iosRuntimes: [{deviceProtocol: '9l.device/1'}], durationMs: 412000, failureSummary: {tests: [failure]},
    };
    checkedReceipt({status: 1, stdout: JSON.stringify({outcome: 'failed', receipts: [receipt]})}, 'ios', 'healthy');
  };
  assert.throws(() => unexpected({operation: 'fill', reason: 'operation_timeout', layer: 'automation'}),
    /healthy unexpected result \(fill \/ operation_timeout \/ automation, 412000 ms\)/);
  assert.throws(() => unexpected({operation: 'field contents', reason: 'untrusted text', layer: 'other'}),
    error => {
      assert.match(error.message, /healthy unexpected result \(unknown \/ unknown \/ unknown, 412000 ms\)/);
      assert.doesNotMatch(error.message, /field contents|untrusted text|other/);
      return true;
    });
});

test('a seeded defect requires a first-attempt failure in a live session', () => {
  const receipt = {
    attempt: 1, validated: true, agentProvenance: {status: 'matched'}, verifiedAssertions: 0,
    iosRuntimes: [{deviceProtocol: '9l.device/1'}],
  };
  const check = (status, receipts, outcome = 'failed') =>
    checkedReceipt({status, stdout: JSON.stringify({outcome, receipts})}, 'ios', 'defect');
  assert.deepEqual(check(1, [receipt]), receipt);
  assert.throws(() => check(2, [receipt]), assert.AssertionError);
  assert.throws(() => check(1, [receipt], 'cancelled'), assert.AssertionError);
  assert.throws(() => check(1, [receipt, receipt]), /no retries/);
  assert.throws(() => check(1, [{...receipt, iosRuntimes: [], targetSetup: [{phase: 'bootstatus', reason: 'device-state-unknown'}]}]),
    /bootstatus \/ device-state-unknown/);
  const stopped = {...receipt, iosRuntimes: [], durationMs: 317000};
  assert.throws(() => check(1, [{...stopped, failureSummary: {tests: [{reason: 'operation_timeout'}]}}]),
    /unknown \/ operation_timeout, 317000 ms/);
  assert.throws(() => check(1, [{...stopped, failureSummary: {tests: [{reason: 'arbitrary text'}]}}]),
    /unknown \/ unknown, 317000 ms/);
});
