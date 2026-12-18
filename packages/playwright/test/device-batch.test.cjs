const test = require('node:test');
const assert = require('node:assert/strict');
const {DeviceBatch, managed} = require('../dist/device-batch');

function fixture(options = {}) {
  const calls = [];
  const batch = new DeviceBatch({cleanBaseline: {testId: 'session', text: 'empty'}, ...options});
  const candidate = (config = {}, reset) => {
    let state, live = false;
    return managed({
      async openClean() { calls.push('boot'); live = true; state = 'empty'; },
      async mutate() { assert.ok(live); state = 'saved'; calls.push('mutation'); },
      async observeTestId() { return [{visible: async () => true, text: async () => state}]; },
      async deviceSerial() { return 'owned'; },
      async close() { calls.push('close'); live = false; },
    }, config, {
      async prepare() {},
      async reset(c) {
        assert.ok(live);
        calls.push('reset');
        state = reset ? await reset(c) : 'empty';
      },
    });
  };
  const flow = async (driver = candidate(), owner = 'worker', passed = true, signal = new AbortController().signal) => {
    const lease = batch.lease(driver, owner, true);
    try {
      await lease.driver.open({deadlineMs: Date.now() + 5000, signal});
      await lease.driver.mutate();
      if (passed) lease.park();
      return lease;
    } finally { await lease.driver.close(); }
  };
  return {calls, batch, candidate, flow};
}

test('one worker slot, no concurrent or stale actions, no session leak', async () => {
  const {flow, calls, batch, candidate} = fixture();
  const first = await flow();
  assert.throws(() => first.driver.mutate(), /expired/);
  const pending = flow();
  assert.throws(() => batch.lease(candidate(), 'worker', true), /in use/);
  assert.equal((await pending).decision(), 'reused');
  assert.equal((await flow()).decision(), 'reused');
  await batch.dispose();
  assert.deepEqual(calls, ['boot', 'mutation', 'reset', 'mutation', 'reset', 'mutation', 'close']);
  assert.throws(() => batch.lease({kind: 'android'}, 'worker', true), /owned native/);
});

for (const [decision, reset] of [
  ['reset-failed', async () => { throw Error('dead transport'); }],
  ['baseline-failed', async () => 'saved'],
]) test(decision + ' discards before the next flow and never retries a mutation', async () => {
  const {flow, calls, candidate, batch} = fixture();
  await flow(candidate({}, reset));
  assert.equal((await flow()).decision(), decision);
  await batch.dispose();
  assert.deepEqual(calls, ['boot', 'mutation', 'reset', 'close', 'boot', 'mutation', 'close']);
});

test('different configuration, ownership or failed test cannot transfer a device', async () => {
  const {flow, calls, candidate, batch} = fixture();
  await flow(candidate({build: 1}));
  assert.equal((await flow(candidate({build: 2}))).decision(), 'incompatible');
  assert.equal((await flow(candidate({build: 2}), 'second', false)).decision(), 'incompatible');
  assert.equal((await flow(candidate({build: 2}), 'second')).decision(), 'first');
  await batch.dispose();
  assert.deepEqual(calls, Array(4).fill(['boot', 'mutation', 'close']).flat());
});

test('missing baseline and external state require a fresh device', async () => {
  const {flow, calls} = fixture({cleanBaseline: undefined});
  assert.equal((await flow()).decision(), 'unverified');
  await flow();
  assert.deepEqual(calls, ['boot', 'mutation', 'close', 'boot', 'mutation', 'close']);
  const other = fixture();
  const lease = other.batch.lease(other.candidate(), 'worker', true);
  await lease.driver.open({deadlineMs: Date.now() + 5000, signal: new AbortController().signal});
  await lease.driver.deviceSerial();
  lease.park();
  await lease.driver.close();
  assert.equal((await other.flow()).decision(), 'external-state');
  await other.batch.dispose();
});

test('cancel in a reset stops before fallback or dispatch', async () => {
  const {flow, calls, candidate, batch} = fixture();
  const cancel = new AbortController();
  await flow(candidate({}, async () => { cancel.abort(); throw Error('closed'); }));
  await assert.rejects(flow(candidate(), 'worker', true, cancel.signal), /canceled/);
  await batch.dispose();
  assert.deepEqual(calls, ['boot', 'mutation', 'reset', 'close']);
});

test('the decision reaches the reporter before user actions even without teardown', async () => {
  const {flow, batch, candidate} = fixture();
  await flow();
  const published = [];
  const lease = batch.lease(candidate(), 'worker', true, async decision => published.push(decision));
  await lease.driver.open({deadlineMs: Date.now() + 5000, signal: new AbortController().signal});
  assert.deepEqual(published, ['reused']);
  await batch.dispose();
});

test('close during reset prevents a late baseline read or a replacement boot', async t => {
  const {flow, calls, candidate, batch} = fixture();
  const started = Promise.withResolvers();
  const finish = Promise.withResolvers();
  const first = candidate({}, () => { started.resolve(); return finish.promise; });
  const observe = first.observeTestId;
  first.observeTestId = (...args) => { calls.push('read'); return observe(...args); };
  await flow(first);
  // Only closing the lease may prevent the next baseline read.
  const now = Date.now();
  t.mock.method(Date, 'now', () => now);
  const lease = batch.lease(candidate(), 'worker', true);
  const open = lease.driver.open({signal: new AbortController().signal, deadlineMs: Date.now() + 5000});
  await started.promise;
  await lease.driver.close();
  finish.resolve('empty');
  await assert.rejects(open, /canceled/);
  assert.throws(() => lease.driver.mutate(), /expired/);
  assert.deepEqual(calls, ['boot', 'read', 'mutation', 'reset', 'close']);
});

for (const stage of ['open', 'prepare']) test('closing during ' + stage + ' stops acquisition', async t => {
  const now = Date.now();
  t.mock.method(Date, 'now', () => now);
  const {batch} = fixture();
  const calls = [];
  const started = Promise.withResolvers();
  const finish = Promise.withResolvers();
  const step = async name => {
    calls.push(name);
    if (stage === name) { started.resolve(); await finish.promise; }
  };
  const lease = batch.lease(managed({
    openClean: () => step('open'),
    async observeTestId() {
      await step('read');
      return [{visible: async () => true, text: async () => 'empty'}];
    },
    close: () => step('close'),
  }, {}, {prepare: () => step('prepare')}), 'worker', true);
  const open = lease.driver.open({signal: new AbortController().signal, deadlineMs: Date.now() + 5000});
  await started.promise;
  await lease.driver.close();
  finish.resolve();
  await assert.rejects(open, /canceled/);
  assert.deepEqual(calls, stage === 'open' ? ['open', 'close'] : ['open', 'prepare', 'close']);
});

for (const stage of ['retry', 'lookup', 'visible']) test('closing during baseline ' + stage + ' stops further reads', async t => {
  const now = Date.now();
  t.mock.method(Date, 'now', () => now);
  const {batch} = fixture();
  const calls = [];
  const started = Promise.withResolvers();
  const finish = Promise.withResolvers();
  const pause = async () => { started.resolve(); await finish.promise; };
  const lease = batch.lease(managed({
    async openClean() {},
    async observeTestId() {
      calls.push('lookup');
      if (stage === 'retry' && calls.length === 1) { started.resolve(); return []; }
      if (stage === 'lookup') await pause();
      return [{
        async visible() { calls.push('visible'); if (stage === 'visible') await pause(); return true; },
        async text() { calls.push('text'); return 'empty'; },
      }];
    },
    async close() { calls.push('close'); },
  }, {}, {async prepare() {}}), 'worker', true);
  const open = lease.driver.open({signal: new AbortController().signal, deadlineMs: now + 5000});
  await started.promise;
  // Let the empty lookup resume and schedule its retry before closing.
  if (stage === 'retry') await Promise.resolve();
  await lease.driver.close();
  finish.resolve();
  await assert.rejects(open, /canceled/);
  assert.deepEqual(calls, stage === 'visible' ? ['lookup', 'visible', 'close'] : ['lookup', 'close']);
});
