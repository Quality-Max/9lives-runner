const {test} = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const {agentReport} = require('@9l/playwright/agent-reporter');
const root = path.resolve('tests');
const file = path.join(root, 'cart.spec.ts');
function sample(outcome, ...statuses) {
  return {id: 'abc-123', title: 'private text', location: {file, line: 12},
    outcome: () => outcome, expectedStatus: 'passed',
    results: statuses.map(status => ({status, error: {message: 'private text', location: {file, line: 15}}}))};
}
test('reports final outcomes, keeps expected failures distinct and omits raw data', () => {
  const report = agentReport(root, [
    {...sample('expected', 'failed'), expectedStatus: 'failed'},
    sample('flaky', 'failed', 'passed'), sample('skipped', 'skipped'), sample('skipped'),
    {...sample('unexpected', 'passed'), expectedStatus: 'failed'},
  ], 'failed', 1);
  assert.deepEqual(report.counts, {expected: 1, unexpected: 1, flaky: 1, skipped: 1, notRun: 1});
  assert.equal(report.tests[0].expectedStatus, 'failed');
  assert.equal(report.tests[0].status, 'passed');
  assert.equal(report.tests[2].attempts, 2);
  assert.equal(report.tests[4].status, 'notRun');
  assert.equal(report.errors, 1);
  assert(!JSON.stringify(report).includes('private text'));
});
test('limits rows, prioritizes unexpected results and preserves interrupted status', () => {
  const tests = Array.from({length: 110}, () => sample('expected', 'passed'));
  const failure = sample('unexpected', 'failed');
  tests.push(failure);
  const report = agentReport(root, tests, 'interrupted', 0);
  assert.equal(report.tests.length, 100);
  assert.equal(report.truncated, true);
  assert.equal(report.status, 'interrupted');
  assert.equal(report.counts.expected, 110);
  assert.equal(report.tests[0].errorLine, 15);
  assert.equal(agentReport(root, [], 'timedout', 0).selected, 0);
  failure.location.file = path.resolve('outside.spec.ts');
  assert.equal(agentReport(root, [failure], 'failed', 0).tests[0].file, undefined);
});
