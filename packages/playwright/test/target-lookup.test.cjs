const {test} = require('node:test');
const assert = require('node:assert/strict');
const {test: base} = require('@playwright/test');
const {TargetApp, targetCapabilities} = require('../dist/targets');
const {targetVersion} = require('../dist/protocol');

// Let the SDK finish this turn's work without advancing either timer.
const flush = () => new Promise(resolve => setImmediate(resolve));

function session(t, observe, lifetime = 5000) {
  t.mock.timers.enable({apis: ['Date', 'setTimeout'], now: 10000});
  t.mock.method(base, 'step', (_, body) => body());
  const events = [];
  const driver = {
    version: targetVersion, capabilities: targetCapabilities, kind: 'android', appId: 'demo',
    observeTestId: async (_, context) => { events.push('lookup'); return observe(context); },
    probe: async failure => { events.push(failure.reason); },
    close: async () => { events.push('close'); },
  };
  const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + lifetime});
  t.after(() => app.close());
  return {app, events, control: app.getByTestId('amount')};
}

for (const operation of ['fill', 'text']) {
  test(`${operation} preserves a completed negative lookup when the operation timer wins`, async t => {
    const {control, events} = session(t, () => operation === 'fill' ? [] : [{
      visible: async () => false, text: async () => events.push('read'),
    }]);
    const pending = operation === 'fill' ? control.fill('5', {timeoutMs: 500}) : control.text({timeoutMs: 500});
    await flush();
    // Both timers are due before the polling continuation can run.
    t.mock.timers.tick(500);
    await assert.rejects(pending, /missing_test_id/);
    assert.deepEqual(events, ['lookup', 'missing_test_id', 'close']);
  });
}

test('a late poll wakeup cannot dispatch a lookup or tap after the operation bound', async t => {
  let first = true;
  const {control, events} = session(t, () => {
    if (first) { first = false; return []; }
    return [{tap: async () => events.push('tap')}];
  });
  const pending = control.tap({timeoutMs: 500});
  await flush();
  t.mock.timers.tick(25);
  // The poll resumes at the bound, before the overdue timeout callback.
  t.mock.timers.setTime(10500);
  await assert.rejects(pending, /missing_test_id/);
  assert.deepEqual(events, ['lookup', 'missing_test_id', 'close']);
});

test('a handle returned at the deadline cannot authorize a tap', async t => {
  const {control, events} = session(t, context => {
    t.mock.timers.setTime(context.deadlineMs);
    return [{tap: async () => events.push('tap')}];
  });
  await assert.rejects(control.tap({timeoutMs: 500}), /operation_timeout/);
  assert.deepEqual(events, ['lookup', 'operation_timeout', 'close']);
});

for (const stalled of ['lookup', 'tap']) {
  test(`an empty lookup cannot hide a stalled ${stalled}`, async t => {
    const stall = context => new Promise((_, reject) => {
      context.signal.addEventListener('abort', () => reject(new Error('aborted')), {once: true});
    });
    let first = true;
    const {control, events} = session(t, context => {
      if (first) { first = false; return []; }
      if (stalled === 'lookup') return stall(context);
      return [{tap: context => { events.push('tap'); return stall(context); }}];
    });
    const pending = control.tap({timeoutMs: 500});
    await flush();
    t.mock.timers.tick(25);
    await flush();
    t.mock.timers.tick(475);
    await assert.rejects(pending, /operation_timeout/);
    assert.deepEqual(events, ['lookup', 'lookup', ...(stalled === 'tap' ? ['tap'] : []), 'operation_timeout', 'close']);
  });
}

for (const reason of ['deadline', 'canceled']) {
  test(`${reason} interrupts the wait after a completed empty lookup`, async t => {
    const {app, control, events} = session(t, () => [], 500);
    const pending = control.tap({timeoutMs: 2000});
    await flush();
    if (reason === 'canceled') app.cancel();
    else t.mock.timers.tick(500);
    await assert.rejects(pending, {reason});
    assert.deepEqual(events, ['lookup', 'close']);
  });
}
