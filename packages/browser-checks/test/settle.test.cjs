/** When a group of expectations counts as held, unmet or undetermined, on a synthetic clock (#87). */
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { settle } = require('../dist/settle.js');
const { sampleUrl } = require('../dist/fault-scenario.js');

/** A clock that only moves when everything waits for it. */
function fakeClock() {
  let now = 0;
  const timers = [];
  const clock = { now: () => now, sleep: (ms) => new Promise((resolve) => timers.push({ at: now + ms, resolve })) };
  const drive = async (promise) => {
    let done = false;
    promise.finally(() => { done = true; });
    for (;;) {
      await new Promise(setImmediate);
      if (done) return promise;
      timers.sort((a, b) => a.at - b.at);
      const next = timers.shift();
      now = Math.max(now, next.at);
      next.resolve();
    }
  };
  return { clock, drive };
}

/** Reads a page whose state is a function of time; `cost` is how long the read starting then takes. */
async function run(timeoutMs, stateAt, cost = () => 10) {
  const { clock, drive } = fakeClock();
  const read = async () => {
    const state = stateAt(clock.now());
    await clock.sleep(cost(clock.now()));
    return state;
  };
  const { stability } = await drive(settle(read, (seen) => seen === true, timeoutMs, clock));
  return { stability, at: clock.now() };
}

test('a state held for 500 ms within the time is held, and not before', async () => {
  const seen = await run(2000, () => true);
  assert.equal(seen.stability, 'held');
  assert.ok(seen.at >= 510 && seen.at <= 650, `${seen.at}`);
  assert.equal((await run(2000, (at) => at >= 1200)).stability, 'held');
});

test('no result is later than the timeout', async () => {
  for (const [timeoutMs, state, stability] of [
    [100, () => true, 'undetermined'], [499, () => true, 'undetermined'], [500, () => true, 'undetermined'],
    [2000, (at) => at >= 1700, 'undetermined'], [100, () => false, 'unmet'], [2000, () => false, 'unmet'],
  ]) {
    const seen = await run(timeoutMs, state);
    assert.equal(seen.stability, stability, `${timeoutMs}`);
    assert.ok(seen.at <= timeoutMs, `${seen.at} > ${timeoutMs}`);
  }
});

test('a transient change restarts the hold, and never beyond the timeout', async () => {
  const dip = (at) => at < 300 || at > 380;
  assert.equal((await run(700, dip)).stability, 'undetermined');
  const later = await run(2000, dip);
  assert.equal(later.stability, 'held');
  assert.ok(later.at >= 880, `${later.at}`);
  for (const timeoutMs of [1000, 1100, 1200, 3000]) {
    const flapping = await run(timeoutMs, (at) => Math.floor(at / 100) % 2 === 0);
    assert.notEqual(flapping.stability, 'held');
    assert.ok(flapping.at <= timeoutMs);
  }
});

test('a slow read is not evidence about the time it could not see', async () => {
  const never = () => 1e9;
  assert.deepEqual(await run(1000, () => true, never), { stability: 'undetermined', at: 1000 });
  assert.deepEqual(await run(1000, () => false, never), { stability: 'undetermined', at: 1000 });
  // Unmet early, then nothing readable until the end.
  assert.equal((await run(2000, () => false, (at) => (at < 200 ? 10 : 1e9))).stability, 'undetermined');
  // A read that would end the hold just after the deadline.
  assert.equal((await run(560, () => true, (at) => (at < 480 ? 10 : 200))).stability, 'undetermined');
  // Two met reads far apart do not show what happened between them.
  assert.equal((await run(1500, () => true, () => 400)).stability, 'undetermined');
});

test('a sample holds a URL as Go expects it', () => {
  const vectors = JSON.parse(fs.readFileSync(path.resolve(__dirname, '../../../testdata/faults/sample-urls.json'), 'utf8'));
  const long = (text) => text.replaceAll('LONG', 'a'.repeat(600));
  for (const { url, sample } of vectors) assert.equal(sampleUrl(long(url)), long(sample).slice(0, 512), url);
});
