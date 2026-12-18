const {test} = require('node:test');
const assert = require('node:assert/strict');
const {allocatedPort, releaseForward} = require('../dist/android-forward');

test('only a single valid ADB allocation identifies a Flutter forward', () => {
  assert.equal(allocatedPort('daemon started\r\n 65432\r\n'), '65432');
  for (const output of ['', '0', '65536', '123x', '123\n456']) assert.equal(allocatedPort(output), undefined);
});

for (const remote of ['tcp:6790', 'tcp:42101']) {
  test('cleanup rechecks the device and both endpoints for ' + remote, async () => {
    const forward = {local: 'tcp:8200', remote};
    const c = {signal: new AbortController().signal, deadlineMs: Date.now() + 5000};
    const calls = [];
    let list = '';
    const release = () => releaseForward(async args => {
      calls.push(args);
      if (args[1] === '--list') {
        if (calls.length === 1 || list === null) throw Error('offline');
        return list;
      }
    }, c, 'device', forward);
    list = 'other tcp:8200 ' + remote + '\ndevice tcp:8200 tcp:5050\ndevice tcp:8201 ' + remote;
    await release();
    assert.deepEqual(calls, Array(2).fill(['forward', '--list']));
    calls.length = 0;
    list = null;
    await assert.rejects(release(), /offline/);
    assert.deepEqual(calls, Array(2).fill(['forward', '--list']));
    list = 'device tcp:8200 ' + remote + '\r\n';
    await release();
    assert.deepEqual(calls.slice(2), [['forward', '--list'], ['forward', '--remove', 'tcp:8200']]);
  });
}
