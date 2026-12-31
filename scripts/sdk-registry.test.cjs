const assert = require('node:assert/strict');
const test = require('node:test');
const {registryHas} = require('./sdk-registry.cjs');

const answer = result => () => result;
const listed = versions => answer({status: 0, stdout: `${JSON.stringify(versions)}\n`});

test('only an exact registry match counts as published', () => {
  assert.equal(registryHas('0.2.0', listed(['0.1.0', '0.2.0'])), true);
  assert.equal(registryHas('0.2.0', listed('0.2.0')), true, 'a single version printed as a string');
  assert.equal(registryHas('0.2.0', listed(['0.1.0', '0.2.0-beta.1', '0.2.0-rc', '10.2.0'])), false);
  assert.equal(registryHas('0.2.0', listed('0.1.0')), false);
});

test('a failed or malformed lookup is an error, never an unpublished version', () => {
  for (const [label, result, reason] of [
    ['timeout', {error: new Error('timeout'), status: null, stdout: ''}, /cannot read npm versions/],
    ['unreachable registry', {status: 1, stdout: '{"error": {"code": "E503"}}'}, /cannot read npm versions/],
    ['failure that still names the version', {status: 1, stdout: '["0.2.0"]'}, /cannot read npm versions/],
    ['empty output', {status: 0, stdout: ''}, /invalid npm versions/],
    ['truncated output', {status: 0, stdout: '["0.1.0",'}, /invalid npm versions/],
    ['error object', {status: 0, stdout: '{"error": {}}'}, /invalid npm versions/],
    ['empty list', {status: 0, stdout: '[]'}, /invalid npm versions/],
    ['foreign item', {status: 0, stdout: '["0.1.0", null]'}, /invalid npm versions/],
    ['text in place of a version', {status: 0, stdout: '"unavailable"'}, /invalid npm versions/],
    ['invalid version', {status: 0, stdout: '["0.1.0","0.2.00"]'}, /invalid npm versions/],
  ]) assert.throws(() => registryHas('0.2.0', answer(result)), reason, label);
});
