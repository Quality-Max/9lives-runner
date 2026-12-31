const {test} = require('node:test');
const assert = require('node:assert/strict');
const {EventEmitter} = require('node:events');
const {test: base} = require('@playwright/test');
const {TargetApp, targetCapabilities} = require('../dist/targets');
const {deviceAgentActions} = require('../dist/device-agent');
const {DeviceChannel, DeviceDisconnectedError} = require('../dist/device-protocol');
const {targetVersion} = require('../dist/protocol');

// Node may run a timer up to a tick before Date.now() reaches its deadline.
// Both clocks belong to the test here: the wall clock moves only when told
// to, and a timer runs only when fired by hand. No outcome depends on real time.
const start = 1_800_000_000_000;
function clock(t) {
  const c = {now: start, timers: []};
  t.mock.method(Date, 'now', () => c.now);
  t.mock.method(globalThis, 'setTimeout', (fn, ms) => {
    const timer = {fn, ms, active: true};
    c.timers.push(timer);
    return timer;
  });
  t.mock.method(globalThis, 'clearTimeout', timer => { if (timer) timer.active = false; });
  // In order: the app's worker deadline, the operation, then the pending request.
  c.fire = which => {
    const timer = c.timers.filter(x => x.active).at({worker: 0, operation: 1, request: -1}[which]);
    timer.active = false;
    timer.fn();
  };
  return c;
}

const context = (deadlineMs, signal = new AbortController().signal) => ({signal, deadlineMs});
function wire(reply) {
  const peer = new EventEmitter();
  peer.destroyed = false;
  peer.destroy = () => { peer.destroyed = true; };
  let stalled;
  peer.stalled = new Promise(resolve => { stalled = resolve; });
  peer.write = line => {
    const frame = JSON.parse(line), fields = frame[2] === 'hello' ? ['ok', 'device', 'app'] : reply(frame[2]);
    if (!fields) return stalled();
    peer.emit('data', Buffer.from(JSON.stringify([...frame.slice(0, 3), ...fields]) + '\n'));
  };
  return {peer, channel: new DeviceChannel(peer)};
}

// An app whose agent answers the lookup and then stalls, unless `replies`
// says otherwise. `limit` ends each device request before the operation.
async function session(t, platform, {workerMs = 60_000, limit = 0, replies = {}} = {}) {
  const attached = [];
  t.mock.method(base, 'step', (_, body) => body());
  t.mock.method(base, 'info', () => ({attach: async (name, value) => { attached.push([name, JSON.parse(value.body)]); }}));
  const {peer, channel} = wire(op => replies[op]?.shift() ?? (op === 'count' ? ['ok', '1'] : undefined));
  await channel.call(context(start + 5000), 'hello');
  const limited = limit === 0 ? channel : {
    get locallyClosed() { return channel.locallyClosed; },
    call: (c, ...request) => channel.call({...c, deadlineMs: c.deadlineMs - limit}, ...request),
  };
  const actions = deviceAgentActions(() => limited, async () => 'unread', platform);
  const driver = {version: targetVersion, kind: platform, appId: 'test', capabilities: targetCapabilities, ...actions, async close() { channel.close(); }};
  return {peer, attached, app: new TargetApp(driver, driver, {deadlineMs: start + workerMs})};
}
const reasonOf = promise => promise.then(() => 'passed', error => error.message.replace('9lives target stopped: ', ''));

const operations = {
  'state assertion': (app, ms) => app.getByTestId('agree').toHaveState('checked', true, ms),
  'text assertion': (app, ms) => app.getByTestId('agree').toHaveText('Ada', ms),
  tap: (app, ms) => app.getByTestId('agree').tap({timeoutMs: ms}),
  fill: (app, ms) => app.getByTestId('agree').fill('Ada', {timeoutMs: ms}),
};

test('a request timer that fires a tick early still reports the bound that ran out', async t => {
  for (const platform of ['android', 'ios']) for (const [name, act] of Object.entries(operations)) {
    for (const [workerMs, ms, reason] of [[300, 5000, 'deadline'], [60_000, 300, 'operation_timeout']]) {
      for (const early of [1, 0]) for (const first of ['request', 'operation', ...(reason === 'deadline' ? ['worker'] : [])]) await t.test(`${platform} ${name}: ${reason}, ${first} timer, ${early} ms early`, async t => {
        const time = clock(t), {app, peer} = await session(t, platform, {workerMs});
        const result = reasonOf(act(app, ms));
        await peer.stalled;
        time.now = start + 300 - early;
        time.fire(first);
        assert.equal(await result, reason);
        await app.close();
      });
    }
  }
});

test('a compared value or a completed absence outlives an early request timer', async t => {
  for (const platform of ['android', 'ios']) for (const [name, replies] of [
    ['compared value', {checked: [['ok', 'false']]}], ['absence', {count: [['ok', '0']]}],
  ]) await t.test(`${platform}: ${name}`, async t => {
    const time = clock(t), {app, peer} = await session(t, platform, {replies});
    // Polling reads again after a short real pause; its length decides nothing.
    const result = reasonOf(app.getByTestId('agree').toHaveState('checked', true, 300));
    await peer.stalled;
    time.now = start + 299;
    time.fire('request');
    assert.equal(await result, 'assertion_failed');
    await app.close();
  });
});

test('what is not the operation\'s own bound keeps its reason a tick before it', async t => {
  for (const platform of ['android', 'ios']) for (const [name, options, act, reason] of [
    ['a lost agent', {}, ({peer}) => peer.emit('close'), 'operation_failed'],
    ['a request limit before the operation', {limit: 50}, ({time}) => { time.now -= 50; time.fire('request'); }, 'operation_failed'],
    ['a cancellation', {}, ({app}) => app.cancel(), 'canceled'],
    ['a reply outside the protocol', {}, ({peer}) => peer.emit('data', Buffer.from('[]\n')), 'operation_failed'],
  ]) {
    for (const workerMs of [300, 60_000]) await t.test(`${platform}: ${name}, worker ${workerMs} ms`, async t => {
      const time = clock(t), s = await session(t, platform, {workerMs, ...options});
      const result = reasonOf(s.app.getByTestId('agree').toHaveState('checked', true, 300));
      await s.peer.stalled;
      time.now = start + 299;
      act({...s, time});
      assert.equal(await result, reason);
      await s.app.close();
    });
  }
});

test('only the deadline of the request marks the closed connection', async t => {
  for (const [name, act, expired] of [
    ['early timer', ({time}) => { time.now = start + 299; time.fire('request'); }, start + 300],
    ['reply after the deadline', ({time, reply}) => { time.now = start + 300; reply(); }, start + 300],
    ['transport loss', ({peer}) => peer.emit('close'), undefined],
    ['abort', ({ctl}) => ctl.abort(), undefined],
    ['local close', ({channel}) => channel.close(), undefined],
  ]) await t.test(name, async t => {
    const time = clock(t), {peer, channel} = wire(() => undefined), ctl = new AbortController();
    await channel.call(context(start + 5000), 'hello');
    const pending = channel.call(context(start + 300, ctl.signal), 'ping');
    const reply = () => peer.emit('data', Buffer.from('["9l.device/1","2","ping","ok"]\n'));
    act({time, peer, channel, ctl, reply});
    await assert.rejects(pending, error => {
      assert.ok(error instanceof DeviceDisconnectedError);
      assert.equal(error.message, '9lives device: connection_closed');
      assert.equal(error.expiredDeadlineMs, expired);
      return true;
    });
    assert.equal(peer.destroyed, true);
    assert.equal(channel.locallyClosed, name !== 'transport loss');
    await assert.rejects(channel.call(context(start + 5000), 'ping'), error => error.expiredDeadlineMs === undefined && /unavailable/.test(error.message));
  });
});
