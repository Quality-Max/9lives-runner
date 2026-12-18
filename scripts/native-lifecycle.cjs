// Exercise the production host transport with deterministic Unix socket peers.
// The separate native smoke jobs qualify device builds and real UI actions.
const {test} = require('node:test');
const assert = require('node:assert/strict');
const {mkdtempSync, readdirSync, rmSync} = require('node:fs');
const {createConnection} = require('node:net');
const {createInterface} = require('node:readline');
const {EventEmitter, once} = require('node:events');
const {connectDeviceAgent} = require('../packages/playwright/dist/device-agent');

function harness(t) {
  const dir = mkdtempSync('/tmp/9l-life-');
  const peers = new Set();
  t.after(() => {
    for (const peer of peers) peer.destroy();
    rmSync(dir, {recursive: true, force: true});
  });
  const clean = () => {
    assert.equal(peers.size, 0);
    assert.deepEqual(readdirSync(dir), []);
  };
  async function session(slot, identity, mode = 'normal', barrier) {
    const controller = new AbortController();
    // Keep the command deadline beyond the test timeout so an ignored
    // disconnect cannot pass by expiring the command.
    t.after(() => controller.abort());
    const c = {signal: controller.signal, deadlineMs: Date.now() + 60000};
    const seen = [];
    let closed;
    const opening = connectDeviceAgent(dir + '/' + slot, identity, 'fixture', c, () => {
      const child = new EventEmitter();
      const peer = createConnection(dir + '/' + slot);
      peers.add(peer);
      closed = once(peer, 'close').then(() => peers.delete(peer));
      createInterface({input: peer}).on('line', line => {
        const [version, id, op] = JSON.parse(line);
        seen.push(op);
        const reply = (...fields) => peer.write(JSON.stringify([version, id, op, 'ok', ...fields]) + '\n');
        if (op === 'hello') {
          if (mode === 'abort') controller.abort();
          else reply(identity, 'fixture');
        } else if (op === 'text') {
          if (mode === 'disconnect') child.emit('exit', 1);
          else reply(identity);
        } else assert.fail('unexpected request');
      });
      return child;
    });
    if (mode === 'abort') {
      await assert.rejects(opening, /connection_closed/);
      assert.deepEqual(seen, ['hello']);
    } else {
      const channel = await opening;
      try {
        if (barrier) await barrier();
        const result = channel.call(c, 'text', 'session');
        if (mode === 'disconnect') {
          await assert.rejects(result, /connection_closed/);
          await assert.rejects(channel.call(c, 'text', 'session'), /unavailable/);
        } else assert.deepEqual(await result, [identity]);
        assert.deepEqual(seen, ['hello', 'text']);
      } finally { channel.close(); }
    }
    await closed;
  }
  return {session, clean};
}

test('100 sequential sessions release the same listener and peer', {timeout: 30000}, async t => {
  const {session, clean} = harness(t);
  for (let i = 0; i < 100; i++) {
    await session(0, 'session-' + i);
    clean();
  }
});

test('eight workers hold independent channels simultaneously', {timeout: 15000}, async t => {
  const {session, clean} = harness(t);
  const ready = Promise.withResolvers();
  let active = 0;
  await Promise.all(Array.from({length: 8}, (_, slot) => session(slot, 'worker-' + slot, 'normal', () => {
    if (++active === 8) ready.resolve();
    return ready.promise;
  })));
  assert.equal(active, 8);
  clean();
});

test('30 interrupted handshakes and a lost transport permit a fresh session', {timeout: 30000}, async t => {
  const {session, clean} = harness(t);
  for (let i = 0; i < 30; i++) {
    await session(0, 'abort-' + i, 'abort');
    clean();
  }
  await session(0, 'lost', 'disconnect');
  clean();
  await session(0, 'fresh');
  clean();
});
