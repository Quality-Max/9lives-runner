import assert from 'node:assert/strict';
import {spawnSync} from 'node:child_process';

const cases = {
  discount: 'discount applies to the saved total',
  duplicate: 'retry after a lost response keeps the original booking',
  oversell: 'two buyers compete for the last seat',
};

// Keep the spec fixed. Change just the server behavior on each run.
for (const fault of ['healthy', ...Object.keys(cases)]) {
  const result = spawnSync('9l', [
    'run', 'tests/booking.spec.ts', '--pass-env', 'SHOP_FAULT',
    '--attempts', '1', '--retries', '0', '--timeout', '1m', '--format', 'json',
  ], {env: {...process.env, SHOP_FAULT: fault}, encoding: 'utf8', timeout: 90_000});
  if (result.error) throw result.error;
  const healthy = fault === 'healthy';
  assert.equal(result.status, healthy ? 0 : 1, fault + ': unexpected runner exit');
  const run = JSON.parse(result.stdout);
  assert.equal(run.outcome, healthy ? 'passed' : 'failed', fault);
  assert.equal(run.receipts.length, 1, fault);
  const [receipt] = run.receipts;
  assert.equal(receipt.validated, true, fault);
  assert.equal(receipt.executedTests, Object.keys(cases).length, fault);
  assert.equal(receipt.skippedTests, 0, fault);
  assert.equal(receipt.tests.length, receipt.executedTests, fault);
  for (const [name, title] of Object.entries(cases)) {
    const test = receipt.tests.find(test => test.title === title);
    assert.equal(test?.status, name === fault ? 'failed' : 'passed', fault + ': ' + title);
    if (name === fault) assert.equal(test.class, 'assertion', fault);
  }
  console.log(healthy ? 'Healthy shop passed all three tests' : 'Caught ' + fault + ' — ' + cases[fault]);
}
