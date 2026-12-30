'use strict';
const assert = require('node:assert/strict');
const {createHash} = require('node:crypto');
const fs = require('node:fs');
const {setTimeout: delay} = require('node:timers/promises');

function identity({runId, jobId, attemptId}) {
  assert([runId, jobId, attemptId].every(id => typeof id === 'string' && /^[a-zA-Z0-9_-]{1,128}$/.test(id)), 'invalid attempt identity');
  return JSON.stringify({runId, jobId, attemptId});
}

// The engine discards interrupted streams. After app.open() returns, wait
// for the reporter in the other process to record this test's passed step.
// Only the attempt identity leaves the private stream.
async function recordOpen(events, marker, testId) {
  const id = createHash('sha256').update(testId).digest('hex');
  const buffer = Buffer.alloc(64 * 1024);
  const file = await fs.promises.open(events, 'r');
  try {
    for (let i = 0; i < 100; i++) {
      const {bytesRead} = await file.read(buffer, 0, buffer.length, 0);
      assert(bytesRead < buffer.length, 'unexpected smoke evidence size');
      if (buffer[bytesRead - 1] === 10) {
        const steps = buffer.toString('utf8', 0, bytesRead - 1).split('\n').map(JSON.parse)
          .filter(frame => frame.type === 'step_end' && frame.operation);
        if (steps.length) {
          const [step] = steps;
          assert(steps.length === 1 && step.testId === id && step.retry === 0 && step.operation === 'open' && step.status === 'passed',
            'expected one passed open');
          fs.writeFileSync(marker, identity(step), {flag: 'wx', mode: 0o600});
          return;
        }
      }
      await delay(20);
    }
    assert.fail('missing open evidence');
  } finally {
    await file.close();
  }
}

function checkOpen(marker, receipt) {
  const expected = identity(receipt);
  const file = fs.lstatSync(marker, {throwIfNoEntry: false});
  assert(file?.isFile() && file.size === expected.length &&
    fs.readFileSync(marker, 'utf8') === expected, 'hang: timed out without a passed open for this attempt');
}

module.exports = {recordOpen, checkOpen};
