const {test} = require('node:test');
const assert = require('node:assert/strict');
const {EventEmitter, once} = require('node:events');
const {createConnection} = require('node:net');
const {createInterface} = require('node:readline');
const {existsSync, mkdtempSync, rmSync} = require('node:fs');
const {connectDeviceAgent} = require('../dist/device-agent');

const unix = {skip: process.platform === 'win32', timeout: 15000};

function fixture(t) {
  const dir = mkdtempSync('/tmp/9l-race-');
  const socket = dir + '/peer';
  t.after(() => rmSync(dir, {recursive: true, force: true}));
  return async function start(identity = 'first') {
    const controller = new AbortController();
    // A command timeout also closes the channel. Only the injected fault
    // should be able to do that before the test times out.
    t.after(() => controller.abort());
    const c = {signal: controller.signal, deadlineMs: Date.now() + 30000};
    const child = new EventEmitter();
    const ready = Promise.withResolvers();
    const opening = connectDeviceAgent(socket, identity, 'app', c, () => {
      const peer = createConnection(socket);
      t.after(() => peer.destroy());
      const lines = createInterface({input: peer})[Symbol.asyncIterator]();
      const closed = once(peer, 'close');
      async function receive(op) {
        const {value} = await lines.next();
        const header = JSON.parse(value).slice(0, 3);
        assert.equal(header[2], op);
        return (...fields) => peer.write(JSON.stringify([...header, 'ok', ...fields]) + '\n');
      }
      ready.resolve({peer, receive, closed});
      return child;
    });
    const connection = await Promise.race([ready.promise, opening]);
    const hello = await connection.receive('hello');
    return {opening, hello, child, controller, c, socket, ...connection};
  };
}

test('abort during identification releases the listener and rejects a late previous identity', unix, async t => {
  const start = fixture(t);
  const old = await start();
  old.controller.abort();
  await assert.rejects(old.opening, /connection_closed/);
  await old.closed;
  assert.equal(existsSync(old.socket), false);
  const late = await start('next');
  late.hello('first', 'app');
  await assert.rejects(late.opening, /foreign_session/);
  await late.closed;
  const fresh = await start('next');
  fresh.hello('next', 'app');
  const channel = await fresh.opening;
  old.child.emit('exit', 1);
  const ping = channel.call(fresh.c, 'ping');
  (await fresh.receive('ping'))();
  assert.deepEqual(await ping, []);
  channel.close();
  await fresh.closed;
});

for (const fault of ['clock abort', 'transport exit', 'peer disconnect', 'local close']) {
  test('pending native command is terminal after ' + fault, unix, async t => {
    const session = await fixture(t)();
    session.hello('first', 'app');
    const channel = await session.opening;
    const clock = fault === 'clock abort';
    const pending = clock ? channel.syncClock(session.c) : channel.call(session.c, 'activate');
    await session.receive(clock ? 'clock' : 'activate');
    if (clock) session.controller.abort();
    else if (fault === 'transport exit') session.child.emit('exit', 1);
    else if (fault === 'peer disconnect') session.peer.destroy();
    else channel.close();
    await assert.rejects(pending, /connection_closed/);
    // A fresh signal makes this probe independent of the canceled clock request.
    const probe = {deadlineMs: Date.now() + 1000, signal: new AbortController().signal};
    // A closed channel must refuse the call before another I/O turn.
    await assert.rejects(Promise.race([
      channel.call(probe, 'ping'),
      new Promise(resolve => setImmediate(resolve)),
    ]), /unavailable/);
    assert.equal(channel.locallyClosed, clock || fault === 'local close');
    await session.closed;
    assert.equal(existsSync(session.socket), false);
  });
}
