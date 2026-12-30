const {test} = require('node:test');
const assert = require('node:assert/strict');
const {test: base} = require('@playwright/test');
const {TargetApp, targetCapabilities} = require('../dist/targets');
const {deviceAgentActions} = require('../dist/device-agent');
const {DeviceChannel, DeviceReplyError} = require('../dist/device-protocol');
const {validTargetLayer} = require('../dist/target-setup');
const {targetVersion} = require('../dist/protocol');
const {EventEmitter} = require('node:events');

const platforms = ['android', 'ios'];
const unsupported = ['error', 'unsupported'], yes = ['ok', 'true'], no = ['ok', 'false'];

function record(t) {
  const layers = [];
  t.mock.method(base, 'step', (_, body) => body());
  t.mock.method(base, 'info', () => ({attach: async (name, value) => {
    if (name === '9l.target-layer') layers.push(JSON.parse(value.body));
  }}));
  return layers;
}

// The real driver actions over the real wire protocol, with a scripted agent.
// The last scripted reply repeats. 'lost' drops the connection, 'stall' never
// answers.
async function session(platform, states, {counts = [['ok', '1']], deadlineMs = 20_000} = {}) {
  const sent = [];
  const peer = new EventEmitter();
  peer.destroyed = false;
  peer.destroy = () => { peer.destroyed = true; };
  const next = list => list.length > 1 ? list.shift() : list[0];
  peer.write = line => {
    const frame = JSON.parse(line), op = frame[2];
    sent.push(op);
    const reply = op === 'hello' ? ['ok', 'device', 'app'] : op === 'ping' ? ['ok'] : op === 'snapshot' ? yes : op === 'label' ? no :
      op.endsWith('count') ? next(counts) : next(states);
    if (reply === 'stall') return;
    if (reply === 'lost') return void peer.emit('close');
    if (typeof reply === 'function') reply();
    peer.emit('data', Buffer.from(JSON.stringify([...frame.slice(0, 3), ...(typeof reply === 'function' ? unsupported : reply)]) + '\n'));
  };
  const channel = new DeviceChannel(peer);
  await channel.call({signal: new AbortController().signal, deadlineMs: Date.now() + 5000}, 'hello');
  const actions = deviceAgentActions(() => channel, async () => 'running', platform, {save: 'Save'}, {details: 'Details'});
  const driver = {version: targetVersion, kind: platform, appId: 'test', capabilities: targetCapabilities, ...actions, async close() { channel.close(); }};
  return {sent, app: new TargetApp(driver, driver, {deadlineMs: Date.now() + deadlineMs})};
}
const stop = async promise => {
  let error;
  await assert.rejects(promise, e => { error = e; return true; });
  return error;
};
const reads = sent => sent.filter(op => op.endsWith('enabled') || op.endsWith('checked')).length;

test('an explicit agent refusal of a state is unsupported_state, never a mismatch or the app', async t => {
  const layers = record(t);
  for (const platform of platforms) for (const [id, name] of [['agree', 'checked'], ['agree', 'enabled'], ['save', 'enabled'], ['details', 'enabled']]) {
    for (const value of [true, false]) {
      const label = `${platform} ${id} ${name} ${value}`;
      const {app} = await session(platform, [unsupported]);
      try {
        const error = await stop(app.getByTestId(id).toHaveState(name, value, 300));
        assert.equal(error.message, '9lives target stopped: unsupported_state', label);
        // The wire error stays what it was, as the local cause.
        assert.ok(error.cause instanceof DeviceReplyError && error.cause.code === 'unsupported', label);
        assert.deepEqual(layers, [], label);
      } finally { await app.close(); }
    }
  }
});

test('a refusal on a changing screen can still resolve, and a compared value outlives it', async t => {
  const layers = record(t);
  const absent = {counts: [['ok', '0'], ['ok', '1']]};
  for (const platform of platforms) for (const [name, states, options, reason, layer] of [
    ['refused, then the expected value', [unsupported, yes], {}, undefined],
    ['refused, then another value', [unsupported, no], {}, 'assertion_failed', 'app'],
    ['another value, then refused', [no, unsupported], {}, 'assertion_failed', 'unknown'],
    ['absent, then refused', [unsupported], absent, 'unsupported_state'],
    ['refused, then absent', [unsupported], {counts: [['ok', '1'], ['ok', '0']]}, 'assertion_failed', 'unknown'],
  ]) {
    layers.length = 0;
    const {app} = await session(platform, [...states], {...options, ...(options.counts ? {counts: [...options.counts]} : {})});
    try {
      const check = app.getByTestId('agree').toHaveState('checked', true, 600);
      if (reason === undefined) await check;
      else assert.equal((await stop(check)).message, '9lives target stopped: ' + reason, `${platform}: ${name}`);
      assert.deepEqual(layers.map(l => l.layer), layer ? [layer] : [], `${platform}: ${name}`);
      assert.ok(layers.every(validTargetLayer));
    } finally { await app.close(); }
  }
});

test('a real mismatch, a lost agent and other agent errors keep their own evidence', async t => {
  const layers = record(t);
  for (const platform of platforms) for (const [name, states, options, reason, layer, agent] of [
    ['mismatch', [no], {}, 'assertion_failed', 'app', 'alive'],
    ['lost agent', ['lost'], {}, 'operation_failed', 'automation', 'unreachable'],
    ['refused, then lost', [unsupported, 'lost'], {}, 'operation_failed', 'automation', 'unreachable'],
    ['ambiguous reply', [['error', 'ambiguous']], {}, 'operation_failed', 'unknown', 'alive'],
    ['reply outside the protocol', [['ok', 'maybe']], {}, 'operation_failed', 'unknown', 'unread'],
    // The lookup was refused, not the state.
    ['refused lookup', [yes], {counts: [unsupported]}, 'operation_failed', 'automation', 'alive'],
  ]) {
    layers.length = 0;
    const {app} = await session(platform, [...states], options);
    try {
      const error = await stop(app.getByTestId('agree').toHaveState('checked', true, 400));
      assert.equal(error.message, '9lives target stopped: ' + reason, `${platform}: ${name}`);
      assert.deepEqual(layers.map(l => [l.layer, l.agent]), [[layer, agent]], `${platform}: ${name}`);
    } finally { await app.close(); }
  }
});

test('cancellation and both deadlines win over an earlier refusal', async t => {
  const layers = record(t);
  for (const platform of platforms) {
    for (const [name, options, timeout, reason] of [
      ['own bound', {}, 300, 'operation_timeout'], ['worker deadline', {deadlineMs: 300}, 5000, 'deadline'],
    ]) {
      const {app} = await session(platform, [unsupported, 'stall'], options);
      try {
        assert.equal((await stop(app.getByTestId('agree').toHaveState('checked', true, timeout))).message, '9lives target stopped: ' + reason, `${platform}: ${name}`);
      } finally { await app.close(); }
    }
    let app;
    const canceled = await session(platform, [unsupported, () => app.cancel()]);
    app = canceled.app;
    layers.length = 0;
    try {
      assert.equal((await stop(app.getByTestId('agree').toHaveState('checked', true, 2000))).message, '9lives target stopped: canceled', platform);
      assert.equal(reads(canceled.sent), 2, 'no read after a cancellation');
      assert.deepEqual(layers, []);
    } finally { await app.close(); }
  }
});

test('a driver answer that is not a boolean is invalid evidence, not a mismatch', async t => {
  const layers = record(t);
  const alive = {server: 'alive', agent: 'alive', command: 'none', lookupBefore: 'ok', control: 'present', twin: 'unread', snapshot: 'ok', appTree: 'unread', appProcess: 'running'};
  for (const kind of [...platforms, 'android-fake', 'web']) for (const name of ['enabled', 'checked', 'invalid']) {
    for (const answer of ['true', 'false', 0, 1, null, undefined, {}]) for (const expected of [true, false]) {
      let count = 0;
      const read = async () => { count++; return answer; };
      const driver = {version: targetVersion, kind, appId: 'test', capabilities: targetCapabilities,
        observeTestId: async () => [{state: read, invalid: read}], probe: async () => alive, async close() {}};
      const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + 5000});
      const label = `${kind} ${name} ${String(answer)} ${expected}`;
      try {
        assert.equal((await stop(app.getByTestId('agree').toHaveState(name, expected, 1000))).message, '9lives target stopped: invalid_property', label);
        assert.equal(count, 1, label);
        assert.deepEqual(layers, [], label);
      } finally { await app.close(); }
    }
  }
});
