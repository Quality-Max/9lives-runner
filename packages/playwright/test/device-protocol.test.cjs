const {test} = require('node:test');
const assert = require('node:assert/strict');
const {EventEmitter} = require('node:events');
const {DeviceChannel, deviceProtocol} = require('../dist/device-protocol');
const {deviceAgentActions} = require('../dist/device-agent');
const {connectIOSAgent} = require('../dist/ios-agent');
const {classifyLayer, layerEvidence, validTargetLayerEvidence} = require('../dist/target-setup');

class Peer extends EventEmitter {
  destroyed = false;
  sent = [];
  write(line) { this.sent.push(JSON.parse(line)); }
  destroy() { this.destroyed = true; }
  data(line) { this.emit('data', Buffer.from(line)); }
  answer(...fields) { this.data(JSON.stringify([...this.sent.at(-1).slice(0, 3), ...fields]) + '\n'); }
}
const context = (ms = 8000, signal = new AbortController().signal) => ({signal, deadlineMs: Date.now() + ms});
async function connected() {
  const peer = new Peer(), channel = new DeviceChannel(peer);
  const c = context();
  const first = channel.call(c, 'hello');
  assert.deepEqual(peer.sent, [['9l.device/1', '1', 'hello', String(c.deadlineMs)]]);
  peer.data('["9l.device/1","1","hello"');
  peer.data(',"ok","device","app"]\n');
  assert.deepEqual(await first, ['device', 'app']);
  return {peer, channel};
}

test('iOS digest availability and results require exact wire replies', async () => {
  const {peer, channel} = await connected();
  const supported = channel.call(context(), 'supports', 'screen-digest');
  assert.deepEqual(peer.sent.at(-1).slice(4), ['screen-digest']);
  peer.answer('ok', 'true');
  assert.deepEqual(await supported, ['true']);
  const digest = channel.call(context(), 'screen-digest');
  peer.answer('ok', 'a'.repeat(64));
  assert.deepEqual(await digest, ['a'.repeat(64)]);
  channel.close();
  for (const [request, result] of [
    [['supports', 'screen-digest'], ['yes']], [['screen-digest'], ['A'.repeat(64)]],
    [['screen-digest'], ['a'.repeat(63)]], [['screen-digest'], ['a'.repeat(64), 'extra']],
  ]) {
    const {peer, channel} = await connected();
    const read = channel.call(context(), ...request);
    peer.answer('ok', ...result);
    await assert.rejects(read, /connection_closed/);
    assert.equal(peer.destroyed, true);
  }
});

test('gateway classification keeps local errors distinct from missing replies', {skip: process.platform === 'win32'}, async () => {
  const {execFileSync} = require('node:child_process');
  const {hostGatewayProbe, waitForHostGateway} = require('../dist/android-agent');
  // Run the device script against stub commands. No network or emulator.
  const probe = (body, route = 'return 0') => execFileSync('/bin/sh', ['-c',
    `ping() { ${body}; }\nip() { ${route}; }\n${hostGatewayProbe}`], {encoding:'utf8'}).trim();
  assert.equal(probe('echo reply; return 0'), 'ready');
  assert.equal(probe('echo "0 received"; return 1'), 'no-reply');
  assert.equal(probe('return 2', 'echo "Network is unreachable" >&2; return 2'), 'no-reply');
  assert.equal(probe('return 2', 'echo "RTNETLINK answers: Network is unreachable" >&2; return 2'), 'no-reply');
  for (const tail of ['return 0', 'return 143', 'exit 2', 'printf "%2048s" x >&2; return 2']) {
    assert.equal(probe('return 2', 'echo "Network is unreachable" >&2; ' + tail), 'unknown', tail);
  }
  assert.equal(probe('return 2'), 'unknown');
  assert.equal(probe('echo "ping: recvmsg: error" >&2; return 2',
    'echo "Network is unreachable" >&2; return 2'), 'ping-error');
  // A route the lookup finds right after ping found none.
  assert.equal(probe('echo "connect: Network is unreachable" >&2; return 2',
    'echo "10.0.2.2 dev eth0 src 10.0.2.15 uid 2000"; return 0'), 'route-changed');
  for (const [body, answer, reason] of [
    ['echo "ping: sendmsg: Operation not permitted" >&2; return 1', 'ping-error', 'gateway-ping-error'],
    ['echo "ping: recvmsg: local error" >&2; return 2', 'ping-error', 'gateway-ping-error'],
    ['printf "%2048s" x >&2; return 1', 'unknown', 'gateway-reply-unrecognized'],
    ['return 127', 'unknown', 'gateway-reply-unrecognized'],
  ]) {
    const reply = probe(body);
    assert.equal(reply, answer);
    const record = {classification: 'unknown', reason, stage: 'open', phase: 'gateway'};
    await assert.rejects(waitForHostGateway(context(1500), async () => reply), {record});
    // A reset clears the app's data next. It stops as before, without a setup record.
    await assert.rejects(waitForHostGateway(context(1500), async () => reply, 'reset'),
      {message: '9lives Android: gateway_probe_failed'});
  }
});

test('an unclear gateway answer is asked again and the last answer decides', async () => {
  const {waitForHostGateway} = require('../dist/android-agent');
  const {validTargetSetup} = require('../dist/target-setup');
  // The third answer breaks the first pair: only two replies in a row count.
  for (const passing of ['ping-error', 'route-changed', 'adb-failed', 'unknown']) {
    const answers = [passing, 'ready', passing, 'ready', 'ready'];
    let asked = 0;
    await waitForHostGateway(context(), async () => answers[asked++]);
    assert.equal(asked, answers.length, passing);
  }
  for (const [first, last, record] of [
    ['ping-error', 'no-reply', {classification: 'blocked', reason: 'host-gateway-unreachable'}],
    ['no-reply', 'adb-failed', {classification: 'unknown', reason: 'gateway-adb-failed'}],
    ['no-reply', 'route-changed', {classification: 'unknown', reason: 'gateway-route-changed'}],
  ]) {
    let asked = 0;
    await assert.rejects(waitForHostGateway(context(2100), async () => asked++ ? last : first),
      {record: {...record, stage: 'open', phase: 'gateway'}});
    assert.ok(asked > 1);
  }
  const setup = {classification: 'unknown', reason: 'gateway-ping-error', stage: 'open', phase: 'gateway'};
  assert.equal(validTargetSetup(setup), true);
  for (const change of [{phase: 'boot'}, {phase: undefined}, {classification: 'blocked'}])
    assert.equal(validTargetSetup({...setup, ...change}), false);
});

test('an opted-in emulator waits for a host reply within one fixed startup budget', async () => {
  const {waitForHostGateway} = require('../dist/android-agent');
  const c = context(120000);
  const calls = [];
  const start = Date.now();
  await waitForHostGateway(c, async budget => {
    calls.push(budget);
    return calls.length === 2 ? 'no-reply' : 'ready';
  });
  assert.equal(calls.length, 4);
  assert.equal(new Set(calls.map(c => c.deadlineMs)).size, 1);
  assert.equal(calls[0].signal, c.signal);
  assert.equal(calls[0].deadlineMs, calls[1].deadlineMs);
  assert.ok(calls[0].deadlineMs >= start + 30000 && calls[0].deadlineMs < c.deadlineMs);
  await assert.rejects(waitForHostGateway(context(1500), async () => 'no-reply'), {
    record: {classification: 'blocked', stage: 'open', phase: 'gateway', reason: 'host-gateway-unreachable'},
  });
  await assert.rejects(waitForHostGateway(context(1500), async () => 'no-reply', 'reset'), /reset_gateway_unreachable/);
  await assert.rejects(waitForHostGateway(context(1500), async () => 'ready'), {message:'9lives Android: gateway_deadline'});
  await assert.rejects(waitForHostGateway(context(), async () => { throw Error('adb failed'); }), /adb failed/);
  await assert.rejects(waitForHostGateway(context(-1), async () => assert.fail('expired probe')), /gateway_deadline/);
  const controller = new AbortController();
  await assert.rejects(waitForHostGateway(context(5000, controller.signal), async () => {
    controller.abort();
    return 'ready';
  }), {name: 'AbortError'});
});

test('explicit button labels are bounded, isolated from test IDs and never replay a tap', async () => {
  for (const platform of ['android', 'ios']) {
    const {peer, channel} = await connected();
    const make = labels => deviceAgentActions(() => channel, async () => 'running', platform, labels);
    for (const invalid of [null, [], {x: 1}, {x: ' '}, {x: 'line\rbreak'}, {x: '\ud800'}, {x: 'é'.repeat(129)},
      {'bad id': 'OK'}, Object.fromEntries(Array.from({length: 129}, (_, i) => ['b' + i, 'OK']))]) {
      assert.throws(() => make(invalid), /invalid_button_labels/);
    }
    const labels = {close: 'Close ✓'};
    const actions = make(labels);
    labels.close = 'Changed';
    const lookup = actions.observeTestId('close', context());
    assert.deepEqual(peer.sent.at(-1).slice(4), ['Close ✓']);
    assert.equal(peer.sent.at(-1)[2], 'button-count');
    peer.answer('ok', '1');
    const [handle] = await lookup;
    await assert.rejects(handle.fill('ignored', context()), /unsupported/);
    await assert.rejects(handle.text(context()), /unsupported/);
    await assert.rejects(handle.state('checked', context()), /unsupported/);
    const tap = handle.tap(context());
    assert.equal(peer.sent.at(-1)[2], 'button-tap');
    peer.answer('error', 'ambiguous');
    await assert.rejects(tap, {code: 'ambiguous'});
    const ordinary = actions.observeTestId('toString', context());
    peer.answer('ok', '0');
    assert.deepEqual(await ordinary, []);
    assert.deepEqual(peer.sent.map(r => r[2]), ['hello', 'button-count', 'button-tap', 'count']);
  }
});

test('text aliases keep substring matches read-only and preserve multiline labels on the wire', async () => {
  for (const platform of ['android', 'ios']) {
    const {channel, peer} = await connected();
    const make = texts => deviceAgentActions(() => channel, async () => 'running', platform, {tab: 'Library\nTab 2 of 5'}, texts);
    for (const bad of [null, [], {tab: 'conflict'}, {link: '\n'}, {link: {contains: ''}},
      {link: {contains: 'text', extra: true}}, {link: {contains: 1}}, {x: {prefix:''}}, {x:{prefix:'a',contains:'b'}}, {link: 'bad\tlabel'}, {link: 'x'.repeat(257)}]) {
      assert.throws(() => make(bad), /invalid_text_labels/);
    }
    assert.throws(() => make({link: 'private\rvalue'}), {message: '9lives device: invalid_text_labels: link'});
    const texts = {hint: {contains: 'sample'}, prefix: {prefix: 'Enter '}, link: 'Open'};
    const actions = make(texts);
    texts.hint.contains = 'changed';
    for (const [id, op, label] of [['tab', 'button', 'Library\nTab 2 of 5'], ['hint', 'contains', 'sample'], ['prefix', 'prefix', 'Enter '], ['link', 'text', 'Open']]) {
      const lookup = actions.observeTestId(id, context());
      assert.equal(peer.sent.at(-1)[2], op + '-count');
      assert.deepEqual(peer.sent.at(-1).slice(4), [label]);
      peer.answer('ok', '1');
      const [handle] = await lookup;
      const visible = handle.visible(context());
      assert.equal(peer.sent.at(-1)[2], op + '-visible');
      peer.answer('ok', 'true');
      assert.equal(await visible, true);
      const before = peer.sent.length;
      await assert.rejects(handle.fill('ignored', context()), /unsupported/);
      if (op === 'contains' || op === 'prefix') {
        await assert.rejects(handle.tap(context()), /unsupported/);
        assert.equal(peer.sent.length, before);
      } else {
        const tap = handle.tap(context());
        assert.equal(peer.sent.at(-1)[2], op + '-tap');
        peer.answer('error', 'ambiguous');
        await assert.rejects(tap, {code: 'ambiguous'});
        assert.equal(peer.sent.length, before + 1);
      }
    }
    channel.close();
  }
});

test('a stale observation needs a fresh result, and an ambiguous read or failed input stops immediately', async () => {
  for (const platform of ['android', 'ios']) {
    const {channel, peer} = await connected();
    const actions = deviceAgentActions(() => channel, async () => 'running', platform);
    const lookup = actions.observeTestId('hint', context());
    peer.answer('ok', '1');
    const [handle] = await lookup;
    let attempts = 0;
    peer.write = line => {
      Peer.prototype.write.call(peer, line);
      if (attempts++ === 0) peer.answer('error', 'changed');
      else if (attempts === 2) peer.answer('ok', 'false');
      else if (attempts === 3) peer.answer('error', 'ambiguous');
      else peer.answer('error', 'changed');
    };
    assert.equal(await handle.visible(context()), false);
    await assert.rejects(handle.visible(context()), {code:'ambiguous'});
    await assert.rejects(handle.tap(context()), {code:'changed'});
    await assert.rejects(actions.fillOnlyField('example', context()), {code:'changed'});
    const started = Date.now();
    await assert.rejects(handle.visible(context()), {code:'changed'});
    const took = Date.now() - started;
    const sent = peer.sent.slice(2).map(r => r[2]);
    assert.deepEqual(sent.slice(0, 5), ['visible', 'visible', 'visible', 'tap', 'fill-only']);
    // iOS reads three more times. Android reads on for two seconds, as its agent does before a tap.
    const reads = sent.slice(5);
    assert.ok(reads.every(op => op === 'visible'));
    if (platform === 'ios') assert.equal(reads.length, 4);
    else assert.ok(reads.length > 4 && took >= 1950 && took < 4000, `${reads.length} reads in ${took} ms`);
    channel.close();
  }
});

test('an enabled or checked read survives a changing screen, a refused click does not repeat', async () => {
  for (const platform of ['android', 'ios']) {
    const {channel, peer} = await connected();
    const actions = deviceAgentActions(() => channel, async () => 'running', platform, {save: 'Save'}, {done: 'Done'});
    for (const [id, prefix] of [['save', 'button-'], ['done', 'text-'], ['agree', '']]) {
      const lookup = actions.observeTestId(id, context());
      peer.answer('ok', '1');
      const [handle] = await lookup;
      const replies = [['error', 'changed'], ['ok', 'true'], ['error', 'unsupported']];
      const from = peer.sent.length;
      peer.write = line => {
        Peer.prototype.write.call(peer, line);
        peer.answer(...replies.shift());
      };
      assert.equal(await handle.state('enabled', context()), true);
      // Another code stops at once.
      await assert.rejects(handle.state('enabled', context()), {code: 'unsupported'});
      assert.deepEqual(peer.sent.slice(from).map(r => r[2]), Array(3).fill(prefix + 'enabled'));
      replies.push(['error', 'clickRefused']);
      await assert.rejects(handle.tap(context()), {code: 'clickRefused'});
      assert.equal(peer.sent.at(-1)[2], prefix + 'tap');
      assert.equal(peer.sent.length, from + 4);
      if (id === 'agree') {
        // More changed replies than three further reads cover: only Android still gets its answer.
        replies.push(...Array(6).fill(['error', 'changed']), ['ok', 'true']);
        if (platform === 'android') assert.equal(await handle.state('checked', context()), true);
        else await assert.rejects(handle.state('checked', context()), {code: 'changed'});
        // A missing control keeps the shorter bound on Android and gets none on iOS.
        replies.splice(0, Infinity, ...Array(6).fill(['error', 'missing']));
        await assert.rejects(handle.state('checked', context()), {code: 'missing'});
        assert.equal(replies.length, platform === 'android' ? 2 : 5);
      }
      delete peer.write;
    }
    channel.close();
  }
});

test('native screen projection rejects incomplete nodes, invalid bounds and invalid booleans', async () => {
  const valid = ['Button', 'add', 'Add', '10', '-12', '80', '24', 'true', 'false', 'true'];
  for (const node of [valid, valid.slice(1), valid.with(3, '1.5'), valid.with(5,'-1'), valid.with(7,'yes')]) {
    const {channel, peer} = await connected();
    const actions = deviceAgentActions(() => channel, async () => 'running', 'ios');
    const result = actions.screenElements(context());
    peer.answer('ok', ...node);
    if (node !== valid) await assert.rejects(result, /connection_closed/);
    else assert.deepEqual(await result, [{kind:'Button', id:'add', label:'Add', x:10, y:-12, width:80, height:24,
      enabled:true, scrollable:false, clickable:true}]);
    channel.close();
  }
});

test('a screen that changes during its projection is read again within the bound of every other read', async () => {
  const node = ['Button', 'add', 'Add', '10', '-12', '80', '24', 'true', 'false', 'true'];
  for (const platform of ['android', 'ios']) {
    const {channel, peer} = await connected();
    const actions = deviceAgentActions(() => channel, async () => 'running', platform);
    const replies = [['error', 'changed'], ['ok', ...node], ['error', 'unsupported']];
    peer.write = line => {
      Peer.prototype.write.call(peer, line);
      peer.answer(...(replies.shift() ?? ['error', 'changed']));
    };
    assert.deepEqual((await actions.screenElements(context())).map(e => e.id), ['add']);
    // Another code stops at once.
    await assert.rejects(actions.screenElements(context()), {code: 'unsupported'});
    assert.deepEqual(peer.sent.slice(1).map(r => r[2]), Array(3).fill('elements'));
    const started = Date.now(), from = peer.sent.length;
    await assert.rejects(actions.screenElements(context()), {code: 'changed'});
    const took = Date.now() - started, reads = peer.sent.length - from;
    if (platform === 'ios') assert.equal(reads, 4);
    else assert.ok(reads > 4 && took >= 1950 && took < 4000, `${reads} reads in ${took} ms`);
    channel.close();
  }
});

test('single-field writes, checkbox reads and gestures stay explicit and bounded', async () => {
  const {channel, peer} = await connected();
  const actions = deviceAgentActions(() => channel, async () => 'running', 'ios');
  const lookup = actions.observeTestId('agree', context());
  peer.answer('ok', '1');
  const [handle] = await lookup;
  const checked = handle.state('checked', context());
  peer.answer('ok', 'true');
  assert.equal(await checked, true);
  await assert.rejects(actions.fillOnlyField('x\n', context()), /invalid_value/);
  const write = actions.fillOnlyField('example', context(), true);
  peer.answer('error', 'ambiguous');
  await assert.rejects(write, {code:'ambiguous'});
  await assert.rejects(actions.touch({x:-1,y:0}, context()), /invalid_value/);
  const drag = actions.touch({x:4,y:300}, context(), {x:4,y:120});
  peer.answer('ok');
  await drag;
  assert.deepEqual(peer.sent.slice(2).map(r => [r[2], ...r.slice(4)]),
    [['checked','agree'], ['fill-only-submit','example'], ['drag','4,300','4,120']]);
  channel.close();
});

test('system controls use platform-specific commands and reject malformed reads before accepting a link', async () => {
  for (const platform of ['android', 'ios']) {
    const {channel,peer} = await connected();
    const actions = deviceAgentActions(() => channel, async () => 'running', platform);
    if (platform === 'android') {
      await assert.rejects(actions.browserAddress(context(), 'bad name'), /invalid_value/);
      await assert.rejects(actions.tapNotification('', context()), /invalid_value/);
      const allowed = actions.allowNotifications(context());
      peer.answer('ok','false');
      assert.equal(await allowed, false);
      const pending = actions.tapNotification('Example', context());
      peer.answer('error','ambiguous');
      await assert.rejects(pending, {code:'ambiguous'});
      assert.deepEqual(peer.sent.slice(1).map(r=>r[2]), ['allow-notifications','notification-tap']);
      assert.equal(actions.focusAddress, undefined);
      assert.equal(actions.keyboardDone, undefined);
    } else {
      assert.equal(actions.tapNotification, undefined);
      const done = actions.keyboardDone(context());
      peer.answer('ok','false');
      assert.equal(await done, false);
      const state = actions.browserState(context());
      peer.answer('ok','browser');
      assert.equal(await state, 'browser');
    }
    const result = actions.browserAddress(context(), 'dev.example.fixture');
    if (platform === 'ios') peer.answer('ok', 'random field', 'text');
    else peer.answer('ok', 'not a link');
    await assert.rejects(result, /connection_closed/);
  }
});

test('a button alias probe repeats the exact lookup without a label fallback', async () => {
  const commands = [];
  const channel = {async call(c, op, ...args) {
    commands.push([op, ...args]);
    return op === 'button-count' ? ['0'] : op === 'snapshot' ? ['true'] : [];
  }};
  const actions = deviceAgentActions(() => channel, async () => 'running', 'ios', {cancel: 'No thanks'});
  const evidence = await actions.probe({control: 'cancel', reason: 'missing_test_id'}, context());
  assert.equal(evidence.control, 'absent');
  assert.deepEqual(commands, [['ping'], ['button-count', 'No thanks'], ['snapshot']]);
  assert(!JSON.stringify(evidence).includes('No thanks'));
});

test('iOS dispatches fill with Return once and answers only explicitly requested alerts', async () => {
  const {channel, peer} = await connected();
  for (const platform of ['android', 'ios']) {
    const actions = deviceAgentActions(() => channel, async () => 'running', platform);
    const lookup = actions.observeTestId('username', context());
    peer.answer('ok', '1');
    const [handle] = await lookup;
    if (platform === 'android') {
      assert.equal(handle.fillAndSubmit, undefined);
      assert.equal(actions.answerAlert, undefined);
      continue;
    }
    await assert.rejects(handle.fillAndSubmit('with\nreturn', context()), /invalid_value/);
    const submit = handle.fillAndSubmit('example', context());
    assert.deepEqual(peer.sent.at(-1).slice(4), ['username', 'example']);
    peer.answer('error', 'changed');
    await assert.rejects(submit, {code: 'changed'});
    for (const label of ['', ' ', '\n', '\u0085control', 'x'.repeat(65)]) await assert.rejects(actions.answerAlert(label, context()), /invalid_value/);
    const answer = actions.answerAlert('Not Now 👩‍💻', context());
    assert.deepEqual(peer.sent.at(-1).slice(4), ['Not Now 👩‍💻']);
    peer.answer('error', 'ambiguous');
    await assert.rejects(answer, {code: 'ambiguous'});
  }
  assert.deepEqual(peer.sent.map(r => r[2]), ['hello', 'count', 'count', 'fill-submit', 'answer-alert']);
});

test('declining password save is an explicit iOS alert action with one boolean reply and no retry', async t => {
  const {test: base} = require('@playwright/test');
  const {TargetApp, targetCapabilities} = require('../dist/targets');
  const {targetVersion} = require('../dist/protocol');
  const titles = [];
  t.mock.method(base, 'step', (title, body) => { titles.push(title); return body(); });
  for (const [platform, reply, expected] of [
    ['ios', ['ok', 'true'], true], ['ios', ['ok', 'false'], false],
    ['ios', ['error', 'changed'], /operation_failed/],
    ['ios', ['ok', 'yes'], /operation_failed/],
    ['android', null, /unsupported_operation/],
  ]) {
    const {peer, channel} = await connected();
    const {declineSavePassword} = deviceAgentActions(() => channel, async () => 'running', platform);
    const driver = {version: targetVersion, kind: platform, appId: 'test', capabilities: targetCapabilities,
      declineSavePassword, async close() { channel.close(); }};
    const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + 20000});
    peer.write = line => {
      Peer.prototype.write.call(peer, line);
      peer.answer(...reply);
    };
    try {
      const result = app.declineSavePassword();
      if (typeof expected === 'boolean') assert.equal(await result, expected);
      else await assert.rejects(result, expected);
      assert.deepEqual(peer.sent.slice(1).map(frame => [frame[2], ...frame.slice(4)]),
        reply ? [['decline-save-password']] : []);
      assert.equal(titles.pop(), '9l target answer-alert');
    } finally { await app.close(); }
  }
});

test('optional alerts preserve the session only after a conclusive observation', async t => {
  const {test: base} = require('@playwright/test');
  const {TargetApp, targetCapabilities} = require('../dist/targets');
  const {targetVersion} = require('../dist/protocol');
  t.mock.method(base, 'step', (title, body) => {
    assert.equal(title, '9l target answer-alert');
    return body();
  });
  const create = async () => {
    const {channel, peer} = await connected();
    const {answerAlertIfShown, declineSavePassword} = deviceAgentActions(() => channel, async () => 'running', 'ios');
    const driver = {version: targetVersion, kind: 'ios', appId: 'test', capabilities: targetCapabilities,
      answerAlertIfShown, declineSavePassword, async close() { channel.close(); }};
    return {peer, app: new TargetApp(driver, driver, {deadlineMs: Date.now() + 20000})};
  };
  for (const waitMs of [-1, 0.1, 10001, null, '0', NaN]) {
    const {app, peer} = await create();
    try {
      await assert.rejects(app.answerAlertIfShown('Open', {waitMs}), /invalid_value/);
      assert.equal(peer.sent.length, 1);
    } finally { await app.close(); }
  }
  for (const reply of [['error', 'missing'], ['error', 'ambiguous'], ['ok', 'unknown']]) {
    const {app, peer} = await create();
    const replies = [['ok', 'false'], ['ok', 'true'], reply];
    peer.write = line => {
      Peer.prototype.write.call(peer, line);
      peer.answer(...replies.shift());
    };
    try {
      assert.equal(await app.answerAlertIfShown('Open'), false);
      assert.equal(await app.declineSavePassword({waitMs: 0}), true);
      await assert.rejects(app.answerAlertIfShown('Open', {waitMs: 500}), /operation_failed/);
      assert.deepEqual(peer.sent.slice(1).map(frame => [frame[2], ...frame.slice(4)]), [
        ['answer-alert-if-shown', 'Open', '0'], ['decline-save-password', '0'], ['answer-alert-if-shown', 'Open', '500'],
      ]);
    } finally { await app.close(); }
  }
});

test('Android reads visibility in one request per observation and still resolves a fresh tap', async t => {
  const {test: base} = require('@playwright/test');
  const {TargetApp, targetCapabilities} = require('../dist/targets');
  const {targetVersion} = require('../dist/protocol');
  t.mock.method(base, 'step', (_, body) => body());
  for (const kind of ['android', 'ios']) {
    const {peer, channel} = await connected();
    const actions = deviceAgentActions(() => channel, async () => 'running', kind,
      {ok: 'OK'}, {name: 'Name', part: {contains: 'text'}, start: {prefix: 'Top'}});
    const driver = {version: targetVersion, kind, appId: 'test', capabilities: targetCapabilities,
      ...actions, async close() { channel.close(); }};
    const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + 10000});
    const answers = ['false', 'true', 'false', 'false', 'true', 'true', 'true', 'true'];
    peer.write = line => {
      Peer.prototype.write.call(peer, line);
      const op = peer.sent.at(-1)[2];
      if (op.endsWith('count')) peer.answer('ok', '1');
      else if (op.endsWith('visible')) peer.answer('ok', answers.shift());
      else if (op === 'tap') peer.answer('ok');
      else channel.close();
    };
    try {
      const tab = app.getByTestId('tab');
      await tab.toBeVisible(2000);
      await tab.tap();
      assert.equal(await tab.isVisible(), false);
      await tab.toBeHidden();
      for (const id of ['ok', 'name', 'part', 'start']) await app.getByTestId(id).toBeVisible();
      const read = prefix => kind === 'android' ? [prefix+'visible'] : [prefix+'count', prefix+'visible'];
      assert.deepEqual(peer.sent.map(f => f[2]), ['hello', ...read(''), ...read(''), 'count', 'tap',
        ...read(''), ...read(''), ...read('button-'), ...read('text-'), ...read('contains-'), ...read('prefix-')]);
      assert.deepEqual(peer.sent.slice(-1)[0].slice(4), ['Top']);
    } finally { await app.close(); }
  }
});

test('Android single-read visibility rejects ambiguity, disconnection and invalid evidence', async t => {
  const {test: base} = require('@playwright/test');
  const {TargetApp, targetCapabilities} = require('../dist/targets');
  const {targetVersion} = require('../dist/protocol');
  t.mock.method(base, 'step', (_, body) => body());
  for (const [mode, reason] of [['ambiguous','ambiguous_test_id'], ['lost','operation_failed'],
    ['malformed','operation_failed'], ['stale',undefined], ['invalid','invalid_property']]) {
    const {peer, channel} = await connected();
    const actions = deviceAgentActions(() => channel, async () => 'running', 'android');
    const driver = {version: targetVersion, kind: 'android', appId: 'test', capabilities: targetCapabilities,
      observeTestId: actions.observeTestId,
      observeTestIdVisibility: mode === 'invalid' ? async () => 'false' : actions.observeTestIdVisibility,
      async close() { channel.close(); }};
    const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + 5000});
    peer.write = line => {
      Peer.prototype.write.call(peer, line);
      if (mode === 'ambiguous') peer.answer('error', 'ambiguous');
      else if (mode === 'stale' && peer.sent.length === 2) peer.answer('error', 'changed');
      else if (mode === 'stale') peer.answer('ok', 'false');
      else if (mode === 'malformed') peer.answer('ok', '1');
      else peer.emit('close');
    };
    try {
      const hidden = app.getByTestId('tab').toBeHidden(800);
      if (reason) await assert.rejects(hidden, new RegExp(reason));
      else await hidden;
      assert.deepEqual(peer.sent.slice(1).map(f => f[2]),
        mode === 'invalid' ? [] : mode === 'stale' ? ['visible','visible'] : ['visible']);
    } finally { await app.close(); }
  }
});

test('a refused Android fill keeps the agent code and is sent once', async t => {
  const {test: base} = require('@playwright/test');
  const {TargetApp, targetCapabilities} = require('../dist/targets');
  const {targetVersion} = require('../dist/protocol');
  const {validTargetLayer, targetLayerType} = require('../dist/target-setup');
  const attached = [];
  t.mock.method(base, 'step', (_, body) => body());
  t.mock.method(base, 'info', () => ({attach: async (name, value) => { attached.push([name, value]); }}));
  // kind, operation, reply to the operation -> stop reason, code, layer
  for (const [platform, operation, reply, reason, code, layer] of [
    ['android', 'fill', ['error', 'focusLost'], 'operation_failed', 'focusLost', 'unknown'],
    ['android', 'fill', ['error', 'windowChanged'], 'operation_failed', 'windowChanged', 'unknown'],
    ['android', 'fill', ['error', 'notPersisted'], 'operation_failed', 'notPersisted', 'unknown'],
    ['android', 'fill', 'close', 'operation_failed', undefined, 'automation'],
    ['android', 'fill', ['error', 'private field value'], 'operation_failed', undefined, 'unknown'],
    ['android', 'fill', 'absent', 'missing_test_id', undefined, 'unknown'],
    ['android', 'tap', ['error', 'clickRefused'], 'operation_failed', undefined, 'unknown'],
    ['ios', 'fill', ['error', 'changed'], 'operation_failed', undefined, 'unknown'],
  ]) {
    const name = [platform, operation, reply].join(' ');
    const {peer, channel} = await connected();
    const actions = deviceAgentActions(() => channel, async () => 'running', platform);
    const driver = {version: targetVersion, kind: platform, appId: 'test', capabilities: targetCapabilities,
      observeTestId: actions.observeTestId, probe: actions.probe, async close() { channel.close(); }};
    const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + 5000});
    attached.length = 0;
    peer.write = line => {
      Peer.prototype.write.call(peer, line);
      const op = peer.sent.at(-1)[2];
      if (op === 'count') peer.answer('ok', reply === 'absent' ? '0' : '1');
      else if (op === 'ping') peer.answer('ok');
      else if (op === 'snapshot') peer.answer('ok', 'true');
      else if (op === 'label') peer.answer('ok', 'false');
      else if (reply === 'close') peer.emit('close');
      else peer.answer(...reply);
    };
    try {
      const control = app.getByTestId('recipient');
      const options = {timeoutMs: 1000};
      await assert.rejects(operation === 'fill' ? control.fill('Ada', options) : control.tap(options), new RegExp(reason), name);
      assert.equal(peer.sent.filter(frame => frame[2] === operation).length, reply === 'absent' ? 0 : 1, name);
      const layers = attached.filter(([type]) => type === '9l.target-layer');
      assert.equal(layers.length, 1, name);
      assert.equal(layers[0][1].contentType, targetLayerType);
      const record = JSON.parse(layers[0][1].body);
      assert.ok(validTargetLayer(record), name);
      assert.deepEqual([record.operation, record.reason, record.agentCode, record.layer], [operation, reason, code, layer], name);
      assert.ok(!String(layers[0][1].body).includes('private') && !String(layers[0][1].body).includes('Ada'), name);
    } finally { await app.close(); }
  }
});

test('hidden assertions stop on a disconnected device but retry stale snapshots on a live session', async t => {
  const {test: base} = require('@playwright/test');
  const {TargetApp, targetCapabilities} = require('../dist/targets');
  const {targetVersion} = require('../dist/protocol');
  t.mock.method(base, 'step', (_, body) => body());
  for (const [scenario, reason, expected] of [
    ['lost', 'operation_failed', 1],
    ['closed', 'operation_failed', 1],
    ['visible-then-lost', 'assertion_failed', 2],
    ['changed-then-absent', undefined, 2],
  ]) {
    const {peer, channel} = await connected();
    let lookups = 0;
    if (scenario === 'closed') channel.close();
    peer.write = line => {
      Peer.prototype.write.call(peer, line);
      const op = peer.sent.at(-1)[2];
      if (op === 'count') {
        if (scenario === 'lost' || (scenario === 'visible-then-lost' && lookups > 1)) channel.close();
        else peer.answer('ok', lookups === 1 ? '1' : '0');
      } else if (op === 'visible') {
        if (scenario === 'changed-then-absent') peer.answer('error', 'changed');
        else peer.answer('ok', 'true');
      } else channel.close();
    };
    const actions = deviceAgentActions(() => channel, async () => 'running', 'ios');
    const driver = {version: targetVersion, kind: 'ios', appId: 'test', capabilities: targetCapabilities,
      async observeTestId(...args) { lookups++; return actions.observeTestId(...args); },
      async close() { channel.close(); }};
    const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + 5000});
    try {
      const hidden = app.getByTestId('submit').toBeHidden(1000);
      if (reason) await assert.rejects(hidden, new RegExp(reason));
      else await hidden;
      assert.equal(lookups, expected, scenario);
    } finally { await app.close(); }
  }
});

test('clean open never falls back to open or reset and keeps the open deadline', async t => {
  const {test: base} = require('@playwright/test');
  const {TargetApp, targetCapabilities} = require('../dist/targets');
  const {targetVersion} = require('../dist/protocol');
  t.mock.method(base, 'step', (_, body) => body());
  for (const [options, support, reason, expected] of [
    [{}, false, undefined, ['open']],
    [{clean:false}, true, undefined, ['open']],
    [{clean:'yes'}, true, 'invalid_value', []],
    [{clean:null}, true, 'invalid_value', []],
    [{clean:true}, false, 'unsupported_operation', []],
    [{clean:true, timeoutMs:0}, true, 'invalid_timeout', []],
    [{clean:true}, true, 'operation_failed', ['clean']],
    [{clean:true}, true, undefined, ['clean','reset']],
  ]) {
    const calls = [];
    const deadlineMs = Date.now() + 5000;
    const driver = {version:targetVersion, kind:'web', appId:'test', capabilities:targetCapabilities,
      async open() { calls.push('open'); }, async reset() { calls.push('reset'); }, async close() {},
      ...(support && {async openClean(context) {
        calls.push('clean');
        assert.equal(context.deadlineMs, deadlineMs);
        if (reason) throw Error('clean failed');
      }})};
    const app = new TargetApp(driver, driver, {deadlineMs});
    try {
      const opening = app.open({timeoutMs:10000, ...options});
      if (reason) await assert.rejects(opening, new RegExp(reason));
      else {
        await opening;
        if (options.clean) await app.reset();
      }
      assert.deepEqual(calls, expected);
    } finally { await app.close(); }
  }
});

test('a longer Simulator startup budget cannot cross the device channel', async () => {
  const peer = new Peer(), channel = new DeviceChannel(peer);
  await assert.rejects(channel.call(context(420000), 'hello'), /deadline/);
  assert.deepEqual(peer.sent, []);
});

test('the first connection must identify the owned Simulator and app before any UI request',
  {skip: process.platform === 'win32'}, async t => {
    const fs = require('node:fs');
    const path = require('node:path');
    const dir = fs.mkdtempSync('/tmp/9l-agent-');
    t.after(() => fs.rmSync(dir, {recursive: true, force: true}));
    const socket = path.join(dir, 'agent');
    const seen = [], deadlines = [];
    let response, owned;
    t.mock.method(require('node:child_process'), 'spawn', () => {
      const child = new EventEmitter();
      if (!response) {
        process.nextTick(() => child.emit('exit', 1));
      } else {
        const peer = require('node:net').createConnection(socket);
        t.after(() => peer.destroy());
        peer.on('data', data => {
          const [version, seq, op, deadline] = JSON.parse(data);
          seen.push(op);
          deadlines.push(Number(deadline));
          peer.write(JSON.stringify([version, seq, op, 'ok', ...response]) + '\n');
        });
      }
      return child;
    });
    const start = (c = context()) => connectIOSAgent(socket, 'plan', dir, 'owned', 'app', {}, c, child => { owned = child; });
    for (response of [['foreign', 'app'], ['owned', 'foreign'], undefined]) {
      await assert.rejects(start(), response ? /foreign_session/ : {name: 'AbortError'});
      assert.equal(fs.existsSync(socket), false);
    }
    response = ['owned', 'app'];
    for (const ms of [8000, 600000]) {
      const c = context(ms);
      const channel = await start(c);
      const deadline = deadlines.at(-1);
      assert.ok(deadline >= c.deadlineMs - ms + Math.min(ms, 300000));
      assert.ok(deadline <= Math.min(c.deadlineMs, Date.now() + 300000));
      assert.equal(fs.existsSync(socket), false);
      owned.emit('exit', 1);
      await assert.rejects(channel.call(context(), 'tap', 'send'), /unavailable/);
    }
    assert.deepEqual(seen, ['hello', 'hello', 'hello', 'hello']);
  });

// A private directory of app containers and a scripted process search. Only
// the search is a double: every directory read is real.
function startupHost(t) {
  const fs = require('node:fs');
  const path = require('node:path');
  const {AgentStartup} = require('../dist/ios-agent');
  const dir = fs.mkdtempSync('/tmp/9l-agent-');
  const bundles = path.join(dir, 'Application (1)');
  fs.mkdirSync(bundles);
  t.after(() => fs.rmSync(dir, {recursive: true, force: true}));
  const host = {dir, bundles, search: () => '', patterns: []};
  t.mock.method(require('node:child_process'), 'execFile', (file, args, options, done) => {
    assert.equal(file, '/usr/bin/pgrep');
    assert.equal(args[0], '-f');
    host.patterns.push(new RegExp(args[1]));
    const found = host.search(options);
    if (found === '') done(Object.assign(Error('no match'), {code: 1}), '');
    else if (typeof found === 'string') done(null, found);
    else if (found) done(found, '');
  });
  host.add = (container, app = 'Finance.app') => fs.mkdirSync(path.join(bundles, container, app), {recursive: true});
  host.start = options => { const startup = new AgentStartup(() => bundles, options); startup.begin(); return startup; };
  host.look = async () => { const startup = host.start(); await startup.check({}); return startup; };
  host.seen = async () => Object.keys((await host.look()).snapshot()).sort();
  return host;
}
const unixOnly = {skip: process.platform === 'win32' ? 'requires Unix sockets, modes and links' : false};

test('the runner inventory reports absence only after reading every container', unixOnly, async t => {
  const fs = require('node:fs');
  const path = require('node:path');
  const host = startupHost(t);
  assert.deepEqual(await host.seen(), ['install-checked', 'runner-checked'], 'an empty Simulator was read');
  for (let i = 0; i < 65; i++) host.add(`C${i}`);
  assert.deepEqual(await host.seen(), ['install-checked', 'runner-checked']);
  // Wherever the file system lists it, the runner is found among 65 containers.
  const last = fs.readdirSync(host.bundles).at(-1);
  host.add(last, 'NineLives-Runner.app');
  assert.deepEqual(await host.seen(), ['install-checked', 'installed', 'runner-checked']);
  fs.rmSync(path.join(host.bundles, last, 'NineLives-Runner.app'), {recursive: true});
  // A link is not an installed app, whether to the app or to its container.
  const elsewhere = path.join(host.dir, 'elsewhere');
  fs.mkdirSync(path.join(elsewhere, 'NineLives-Runner.app'), {recursive: true});
  fs.symlinkSync(elsewhere, path.join(host.bundles, 'LINK'));
  fs.symlinkSync(path.join(elsewhere, 'NineLives-Runner.app'), path.join(host.bundles, last, 'NineLives-Runner.app'));
  assert.deepEqual(await host.seen(), ['install-checked', 'runner-checked']);
  fs.rmSync(path.join(host.bundles, last, 'NineLives-Runner.app'));
  fs.rmSync(path.join(host.bundles, 'LINK'));
  // At the bound the inventory is complete. One more container truncates it,
  // and the independent process observation survives.
  for (let i = 65; i < 256; i++) host.add(`C${i}`);
  assert.deepEqual(await host.seen(), ['install-checked', 'runner-checked']);
  host.add('C256');
  host.search = () => '77\n';
  assert.deepEqual(await host.seen(), ['install-incomplete', 'runner', 'runner-checked']);
});

test('an unreadable container or directory is incomplete, never an absent runner',
  {skip: unixOnly.skip || (process.getuid?.() === 0 ? 'root can read every mode' : false)}, async t => {
    const fs = require('node:fs');
    const path = require('node:path');
    const host = startupHost(t);
    host.add('AAAA');
    host.add('BBBB', 'NineLives-Runner.app');
    const locked = path.join(host.bundles, 'BBBB');
    t.after(() => { for (const p of [host.bundles, locked]) try { fs.chmodSync(p, 0o700); } catch {} });
    fs.chmodSync(locked, 0);
    host.search = () => '77\n';
    assert.deepEqual(await host.seen(), ['install-incomplete', 'runner', 'runner-checked']);
    // A runner found elsewhere is still a fact.
    host.add('CCCC', 'NineLives-Runner.app');
    assert.deepEqual(await host.seen(), ['install-checked', 'installed', 'runner', 'runner-checked']);
    fs.rmSync(path.join(host.bundles, 'CCCC'), {recursive: true});
    // A later complete look keeps the earlier incomplete one visible.
    const startup = await host.look();
    fs.chmodSync(locked, 0o700);
    await startup.check({});
    const at = startup.snapshot();
    assert.ok(at.installed !== undefined && at['install-checked'] >= at['install-incomplete']);
    fs.chmodSync(host.bundles, 0);
    assert.deepEqual(await host.seen(), ['install-incomplete', 'runner', 'runner-checked']);
    fs.chmodSync(host.bundles, 0o700);
    fs.renameSync(host.bundles, host.bundles + '-moved');
    fs.symlinkSync(host.bundles + '-moved', host.bundles);
    assert.deepEqual(await host.seen(), ['install-incomplete', 'runner', 'runner-checked'], 'linked directory');
    fs.unlinkSync(host.bundles);
    assert.deepEqual(await host.seen(), ['install-incomplete', 'runner', 'runner-checked'], 'missing directory');
  });

test('runner processes keep failed searches apart from an exit or replacement', unixOnly, async t => {
  const path = require('node:path');
  const host = startupHost(t);
  host.add('BBBB', 'NineLives-Runner.app');
  for (const failure of [Object.assign(Error('private path'), {code: 2}), Object.assign(Error('killed'), {code: null, killed: true}),
    Object.assign(Error('missing'), {code: 'ENOENT'})]) {
    host.search = () => failure;
    assert.deepEqual(await host.seen(), ['install-checked', 'installed', 'runner-incomplete']);
  }
  host.search = () => 'private output\n';
  assert.deepEqual(await host.seen(), ['install-checked', 'installed', 'runner-incomplete']);
  // Each look adds what it saw. A failed one is not an exit.
  const startup = host.start(), added = [];
  for (const found of ['77\n', Error('failed'), '', '78\n']) {
    const before = Object.keys(startup.snapshot());
    host.search = () => found;
    await startup.check({});
    added.push(Object.keys(startup.snapshot()).filter(key => !before.includes(key) && !key.startsWith('install')).join());
  }
  assert.deepEqual(added, ['runner,runner-checked', 'runner-incomplete', 'runner-exited', 'runner-restarted']);
  assert.ok(Object.values(startup.snapshot()).every(Number.isInteger), 'milliseconds only');
  const [pattern] = host.patterns, runner = path.join(host.bundles, 'BBBB-01', 'NineLives-Runner.app/NineLives-Runner');
  for (const line of [runner, runner + ' -flag value']) assert.ok(pattern.test(line), line);
  for (const line of [runner + '-old', runner + '2', runner + '/child', '/bin/sh ' + runner, runner.replace('.app/', 'xapp/'),
    path.join(host.bundles, 'BBBB/Finance.app/Finance'), runner.replace('Application (1)', 'Application 1')]) assert.ok(!pattern.test(line), line);
});

test('the real process search finds the exact runner executable and not its lookalikes',
  {skip: process.platform === 'darwin' ? false : 'requires the macOS pgrep'}, async t => {
    const {spawn} = require('node:child_process');
    const {once} = require('node:events');
    const {AgentStartup} = require('../dist/ios-agent');
    const bundles = `/tmp/9l-agent-${process.pid} (1)`;
    const run = async name => {
      const child = spawn(process.execPath, ['-e', 'console.log(1); setInterval(() => {}, 1000)'],
        {argv0: `${bundles}/0A-1/NineLives-Runner.app/${name}`, stdio: ['ignore', 'pipe', 'ignore']});
      t.after(() => child.kill('SIGKILL'));
      await once(child.stdout, 'data');
      return child;
    };
    const startup = new AgentStartup(() => bundles);
    startup.begin();
    await run('NineLives-Runner-old');
    await startup.check(process.env);
    assert.deepEqual(Object.keys(startup.snapshot()).sort(), ['install-incomplete', 'runner-checked']);
    const runner = await run('NineLives-Runner');
    await startup.check(process.env);
    assert.ok('runner' in startup.snapshot());
    runner.kill('SIGKILL');
    await once(runner, 'exit');
    await startup.check(process.env);
    assert.ok('runner-exited' in startup.snapshot());
  });

test('a stuck observation is bounded, not repeated and never reported as complete', {...unixOnly, timeout: 30000}, async t => {
  const fs = require('node:fs');
  const files = require('node:fs/promises');
  const host = startupHost(t);
  host.add('BBBB', 'NineLives-Runner.app');
  // The limit passes only when ticked, once the look that is not stuck has
  // finished. However slow the disk is, it cannot use up the limit.
  t.mock.timers.enable({apis: ['setTimeout']});
  const expire = async (startup, ready) => {
    const looking = startup.check({});
    while (!ready(startup.snapshot())) {
      t.signal.throwIfAborted();
      await new Promise(setImmediate);
    }
    const before = startup.snapshot();
    t.mock.timers.tick(29);
    await new Promise(setImmediate);
    assert.deepEqual(startup.snapshot(), before, 'still within the limit');
    t.mock.timers.tick(1);
    await looking;
  };
  let reads = 0, searches = 0, finish;
  // The first directory read is stuck. Its late answer lists the runner.
  const entries = fs.readdirSync(host.bundles, {withFileTypes: true}), {opendir} = files;
  t.mock.method(files, 'opendir', path => ++reads > 1 ? opendir(path) : new Promise(done => { finish = () => done(entries); }));
  host.search = () => '77\n';
  const startup = host.start({checkMs: 30});
  await expire(startup, at => reads === 1 && 'runner-checked' in at);
  assert.deepEqual(Object.keys(startup.snapshot()).sort(), ['install-incomplete', 'runner', 'runner-checked']);
  await startup.check({});
  assert.equal(reads, 1, 'one outstanding read');
  const unread = startup.snapshot();
  assert.deepEqual(Object.keys(unread).sort(), ['install-incomplete', 'runner', 'runner-checked']);
  finish();
  await new Promise(setImmediate);
  assert.deepEqual(startup.snapshot(), unread, 'a late listing is not an observation');
  await startup.check({});
  assert.equal(reads, 2, 'read again once the first had ended');
  assert.ok('installed' in startup.snapshot());
  // The same for a process search that outlives its own limit.
  t.mock.method(require('node:child_process'), 'execFile', (file, args, options, done) => {
    searches++;
    assert.equal(options.timeout, 30);
    finish = () => done(null, '78\n');
  });
  const other = host.start({checkMs: 30});
  await expire(other, at => searches === 1 && 'install-checked' in at);
  assert.deepEqual(Object.keys(other.snapshot()).sort(), ['install-checked', 'installed', 'runner-incomplete']);
  await other.check({});
  assert.equal(searches, 1, 'one outstanding search');
  const before = other.snapshot();
  assert.deepEqual(Object.keys(before).sort(), ['install-checked', 'installed', 'runner-incomplete']);
  finish();
  await new Promise(setImmediate);
  assert.deepEqual(other.snapshot(), before, 'a late answer is not an observation');
  await Promise.all([other.check({}), Promise.resolve().then(() => finish())]);
  assert.equal(searches, 2, 'searched again once the first had ended');
  assert.ok('runner' in other.snapshot());
  assert.equal(reads, 3, 'an installed runner is not looked for again');
});

// Each case stops at a different step, keeps the original deadline and
// failure, and starts xcodebuild once.
test('a stalled XCTest startup fails at its own deadline and cancels an observation in progress', unixOnly, async t => {
  const fs = require('node:fs');
  const path = require('node:path');
  const {once} = require('node:events');
  const host = startupHost(t), socket = path.join(host.dir, 'agent');
  host.add('AAAA');
  let spawned = 0, onStart;
  t.mock.method(require('node:child_process'), 'spawn', () => {
    spawned++;
    const child = Object.assign(new EventEmitter(), {pid: 4242});
    onStart?.(child);
    return child;
  });
  const connect = async (c, startup) => {
    spawned = 0;
    await assert.rejects(connectIOSAgent(socket, 'plan', host.dir, 'owned', 'app', {}, c, () => {}, startup), {name: 'AbortError'});
    assert.equal(spawned, 1, 'no retry');
    assert.equal(fs.existsSync(socket), false);
    return Object.keys(startup.snapshot()).sort();
  };
  // Observations run until the deadline and do not extend it.
  let startup = host.start({everyMs: 10}), c = context(400);
  assert.deepEqual(await connect(c, startup), ['install-checked', 'runner-checked', 'xcodebuild']);
  assert.ok(Date.now() >= c.deadlineMs - 5, 'not before the deadline');
  // They end with the attempt.
  const searches = host.patterns.length, at = startup.snapshot();
  await new Promise(resolve => setTimeout(resolve, 50));
  await startup.check({});
  startup.mark('runner');
  assert.equal(host.patterns.length, searches);
  assert.deepEqual(startup.snapshot(), at);
  // The caller cancels while both looks are stuck, long before their own
  // limit or the deadline. Neither is waited for.
  const caller = new AbortController(), looking = new EventEmitter();
  let signal, late;
  t.mock.method(require('node:fs/promises'), 'opendir', () => new Promise(() => {}));
  t.mock.method(require('node:child_process'), 'execFile', (file, args, options, done) => {
    signal = options.signal;
    late = () => done(null, '77\n');
    looking.emit('search');
  });
  startup = host.start({everyMs: 1, checkMs: 10000});
  const started = once(looking, 'search');
  const connecting = connect(context(10000, caller.signal), startup);
  await started;
  assert.equal(signal.aborted, false);
  const canceled = Date.now();
  caller.abort();
  assert.deepEqual(await connecting, ['xcodebuild'], 'an interrupted look claims nothing');
  assert.ok(Date.now() - canceled < 5000, 'ended by cancellation');
  assert.equal(signal.aborted, true);
  late();
  await new Promise(setImmediate);
  assert.deepEqual(Object.keys(startup.snapshot()), ['xcodebuild']);
  // xcodebuild itself gave up: fail at once, whatever the deadline.
  onStart = child => process.nextTick(() => child.emit('exit', 65));
  assert.deepEqual(await connect(context(10000), host.start()), ['xcodebuild', 'xcodebuild-exited']);
});

test('a connection that is not identified stays apart from one that never came', unixOnly, async t => {
  const host = startupHost(t), socket = host.dir + '/agent';
  let answer;
  t.mock.method(require('node:child_process'), 'spawn', () => {
    const peer = require('node:net').createConnection(socket);
    t.after(() => peer.destroy());
    peer.on('error', () => {});
    peer.on('data', data => {
      const [version, seq, op] = JSON.parse(data);
      if (answer) peer.write(JSON.stringify([version, seq, op, 'ok', ...answer]) + '\n');
    });
    return Object.assign(new EventEmitter(), {pid: 4242});
  });
  // A wrong identity and silence leave the same steps. Only the failure and its time differ.
  for (answer of [['foreign', 'app'], ['owned', 'other'], undefined]) {
    const startup = host.start();
    await assert.rejects(connectIOSAgent(socket, 'plan', host.dir, 'owned', 'app', {}, context(answer ? 8000 : 300), () => {}, startup),
      answer ? /foreign_session/ : undefined);
    assert.deepEqual(Object.keys(startup.snapshot()), ['xcodebuild', 'connected']);
  }
});

test('a healthy XCTest startup records its connection and identity check',
  {skip: process.platform === 'win32'}, async t => {
    const fs = require('node:fs');
    const {AgentStartup} = require('../dist/ios-agent');
    const dir = fs.mkdtempSync('/tmp/9l-agent-');
    t.after(() => fs.rmSync(dir, {recursive: true, force: true}));
    t.mock.method(require('node:child_process'), 'spawn', () => {
      const peer = require('node:net').createConnection(dir + '/agent');
      t.after(() => peer.destroy());
      peer.on('data', data => {
        const [version, seq, op] = JSON.parse(data);
        peer.write(JSON.stringify([version, seq, op, 'ok', 'owned', 'app']) + '\n');
      });
      return Object.assign(new EventEmitter(), {pid: 4242});
    });
    const startup = new AgentStartup(() => '');
    assert.deepEqual(startup.snapshot(), {});
    const channel = await connectIOSAgent(dir + '/agent', 'plan', dir, 'owned', 'app', {}, context(), () => {}, startup);
    channel.close();
    const at = startup.snapshot();
    assert.deepEqual(Object.keys(at), ['xcodebuild', 'connected', 'identified']);
    assert.ok(Object.values(at).every(ms => Number.isInteger(ms) && ms >= 0));
  });

test('a handle rejects invalid input locally and propagates lost uniqueness without another tap', async () => {
  const {peer, channel} = await connected();
  const actions = deviceAgentActions(() => channel, async () => 'running', 'ios');
  const lookup = actions.observeTestId('send', context());
  peer.answer('ok', '1');
  const [handle] = await lookup;
  for (const value of ['line\nbreak', 'é'.repeat(2049)]) await assert.rejects(handle.fill(value, context()), /invalid_value/);
  await assert.rejects(handle.state('invalid', context()), /unsupported_state/);
  const tap = handle.tap(context());
  peer.answer('error', 'ambiguous');
  await assert.rejects(tap, /ambiguous/);
  assert.deepEqual(peer.sent.map(f => f[2]), ['hello', 'count', 'tap']);
});

test('device framing requires a handshake and one outstanding request', async () => {
  const bare = new Peer();
  await assert.rejects(new DeviceChannel(bare).call(context(), 'tap', 'send'), /handshake/);
  assert.equal(bare.sent.length, 0);
  const {peer, channel} = await connected();
  await assert.rejects(channel.call(context(), 'hello'), /handshake/);
  await assert.rejects(channel.call(context(), 'fill', 'amount', 'x'.repeat(32768)), /request_limit/);
  const pending = channel.call(context(), 'tap', 'send');
  await assert.rejects(channel.call(context(), 'tap', 'send'), /unavailable/);
  assert.equal(peer.sent.length, 2);
  peer.answer('error', 'ambiguous');
  await assert.rejects(pending, /ambiguous/);
  const ping = channel.call(context(), 'ping');
  peer.answer('ok');
  await ping;
  assert.deepEqual(peer.sent.map(f => f[2]), ['hello', 'tap', 'ping']);
});

test('wrong, duplicated, oversized and malformed replies close the channel without disclosing a payload', async () => {
  const ok = [deviceProtocol, '2', 'count', 'ok', '1'];
  const line = fields => JSON.stringify(fields) + '\n';
  for (const bad of [line(['other', ...ok.slice(1)]), line([deviceProtocol, '1', ...ok.slice(2)]),
    line([deviceProtocol, '2', 'text', 'ok', '1']), line([...ok, 'extra']), line([...ok.slice(0, 4), 1]),
    line([...ok.slice(0, 4), '3']), line([...ok.slice(0, 3), 'error', 'private payload']),
    line(ok) + line(ok), '{}\n', 'x'.repeat(32769), Buffer.from([255, 10])]) {
    const {peer, channel} = await connected();
    const pending = channel.call(context(), 'count', 'amount');
    peer.data(bad);
    await assert.rejects(pending, {message: '9lives device: connection_closed'});
    assert.equal(peer.destroyed, true);
    await assert.rejects(channel.call(context(), 'count', 'amount'), /unavailable/);
    const actions = deviceAgentActions(() => channel, async () => 'running', 'android');
    assert.equal((await actions.probe({control: 'amount'}, context())).agent, 'unread');
    assert.equal(peer.sent.length, 2);
  }
});

test('a failed native visibility read distinguishes local shutdown from transport loss', async t => {
  let now = Date.now();
  t.mock.method(Date, 'now', () => now);
  for (const platform of ['android', 'ios']) {
    for (const cause of ['invalid', 'late', 'close', 'error']) {
      const {peer, channel} = await connected();
      const actions = deviceAgentActions(() => channel, async () => 'running', platform);
      const lookup = actions.observeTestId('tab', context());
      peer.answer('ok', '1');
      const [handle] = await lookup;
      const read = handle.visible(context());
      if (cause === 'invalid') peer.answer('ok', '1');
      else if (cause === 'late') { now += 8000; peer.answer('ok', 'true'); }
      else peer.emit(cause);
      await assert.rejects(read, {message: '9lives device: connection_closed'});
      assert.equal(peer.destroyed, true);
      // Socket teardown can deliver a later close after local rejection.
      peer.emit('close');
      const evidence = await actions.probe({control: 'tab'}, context());
      const lost = cause === 'close' || cause === 'error';
      assert.equal(evidence.agent, lost ? 'unreachable' : 'unread', cause);
      assert.equal(classifyLayer(evidence), lost ? 'automation' : 'unknown', cause);
      assert.deepEqual([evidence.command, evidence.lookupBefore, evidence.control, evidence.snapshot],
        ['failed', 'ok', 'unread', 'unread']);
      assert.deepEqual(peer.sent.map(f => f[2]), ['hello', 'count', 'visible']);
    }
  }
});

test('a malformed ping or rejected probe cannot establish agent loss', async () => {
  for (const cause of ['invalid', 'busy', 'rejected', 'close']) {
    const {peer, channel} = await connected();
    const actions = deviceAgentActions(() => channel, async () => 'running', 'android');
    const pending = cause === 'busy' ? channel.call(context(), 'count', 'tab') : undefined;
    const probe = actions.probe({control: 'tab'}, context());
    if (cause === 'invalid') peer.answer('ok', 'unexpected');
    else if (cause === 'rejected') peer.answer('error', 'unsupported');
    else if (cause === 'close') peer.emit('close');
    else { peer.answer('ok', '1'); await pending; }
    const evidence = await probe;
    assert.equal(evidence.agent, cause === 'close' ? 'unreachable' : 'unread', cause);
    assert.equal(evidence.appProcess, 'running');
    assert.deepEqual(peer.sent.map(f => f[2]), ['hello', cause === 'busy' ? 'count' : 'ping']);
    channel.close();
  }
});

test('an aborted or expired input closes the stream, ignores late success and leaves agent health unread', async () => {
  for (const abort of [true, false]) {
    const {peer, channel} = await connected();
    const ctl = new AbortController();
    const actions = deviceAgentActions(() => channel, async () => 'stopped', 'ios');
    const lookup = actions.observeTestId('send', context());
    peer.answer('ok', '1');
    const [handle] = await lookup;
    const pending = handle.tap(context(abort ? 5000 : 20, ctl.signal));
    if (abort) ctl.abort();
    await assert.rejects(pending, /connection_closed/);
    peer.answer('ok');
    const evidence = await actions.probe({control: 'send'}, context());
    assert.equal(evidence.agent, 'unread');
    assert.equal(evidence.command, 'failed');
    assert.equal(classifyLayer(evidence), 'app');
    assert.deepEqual(peer.sent.map(f => f[2]), ['hello', 'count', 'tap']);
    assert.equal(peer.destroyed, true);
  }
});

test('an interrupted stream cannot accept a partial response or unsolicited data', async () => {
  const {peer, channel} = await connected();
  const pending = channel.call(context(), 'tap', 'send');
  peer.data('["9l.device/1","2","tap","ok"]');
  peer.emit('close');
  await assert.rejects(pending, /connection_closed/);
  const idle = await connected();
  idle.peer.answer('ok');
  assert.equal(idle.peer.destroyed, true);
});

test('the agent probe reads only liveness, identifier, label and snapshot status', async () => {
  for (const [count, snapshot, layer] of [['0','true','test'], ['2','true','test'], ['1','false','automation'], ['1','true','app']]) {
    const {peer, channel} = await connected();
    const actions = deviceAgentActions(() => channel, async () => 'running', 'ios');
    peer.write = function(line) {
      this.sent.push(JSON.parse(line));
      const answer = {ping: [], count: [count], label: ['true'], snapshot: [snapshot]};
      this.answer('ok', ...answer[this.sent.at(-1)[2]]);
    };
    const evidence = await actions.probe({control: 'send'}, context());
    assert.ok(validTargetLayerEvidence(evidence));
    assert.equal(classifyLayer(evidence), layer);
    assert.deepEqual(peer.sent.map(f => f[2]), ['hello','ping','count', ...count === '0' ? ['label'] : [], 'snapshot']);
  }
});

test('slow device reads can finish within the shared probe deadline', async t => {
  const {peer, channel} = await connected();
  let now = Date.now();
  t.mock.method(Date, 'now', () => now);
  const actions = deviceAgentActions(() => channel, async () => 'running', 'ios');
  peer.write = function(line) {
    this.sent.push(JSON.parse(line));
    const op = this.sent.at(-1)[2];
    now += op === 'count' ? 3000 : 2000;
    this.answer('ok', ...{ping: [], count: ['1'], snapshot: ['true']}[op]);
  };
  const c = context(8000);
  const evidence = await actions.probe({control: 'receipt'}, c);
  assert.equal(classifyLayer(evidence), 'app');
  assert.deepEqual([evidence.agent, evidence.control, evidence.snapshot], ['alive', 'present', 'ok']);
  assert.ok(peer.sent.slice(1).every(frame => Number(frame[3]) < c.deadlineMs));
});

test('explicit probe errors preserve independent reads and process attribution', async () => {
  for (const [platform, state, count, snapshot, control, tree, layer] of [
    ['android', 'unread', ['error','changed'], ['ok','true'], 'failed', 'ok', 'automation'],
    ['ios', 'running', ['ok','1'], ['error','missing'], 'present', 'failed', 'automation'],
    ['android', 'unread', ['ok','2'], ['error','changed'], 'ambiguous', 'failed', 'automation'],
    ['ios', 'busy', ['error','missing'], ['ok','true'], 'failed', 'ok', 'unknown'],
    ['android', 'gone', ['error','missing'], ['error','missing'], 'failed', 'failed', 'app'],
    ['ios', 'running', ['ok','0'], ['ok','true'], 'absent', 'ok', 'unknown'],
    ['ios', 'running', ['error','expired'], ['ok','true'], 'unread', 'ok', 'unknown'],
    ['android', 'running', ['ok','1'], ['error','expired'], 'present', 'unread', 'unknown'],
  ]) {
    const {peer, channel} = await connected();
    const actions = deviceAgentActions(() => channel, async () => state, platform);
    peer.write = function(line) {
      this.sent.push(JSON.parse(line));
      const replies = {ping: ['ok'], count, label: ['error','changed'], snapshot};
      this.answer(...replies[this.sent.at(-1)[2]]);
    };
    const evidence = await actions.probe({control: 'send'}, context());
    assert.ok(validTargetLayerEvidence(evidence));
    assert.deepEqual([evidence.agent, evidence.control, evidence.snapshot], ['alive', control, tree]);
    assert.equal(classifyLayer(evidence), layer);
    assert.deepEqual(peer.sent.map(f => f[2]), ['hello','ping','count', ...control === 'absent' ? ['label'] : [], 'snapshot']);
  }
});

test('canceling a probe leaves interrupted reads unread and stops further requests', async () => {
  for (const op of ['ping', 'count', 'snapshot']) {
    const {peer, channel} = await connected();
    const ctl = new AbortController();
    const actions = deviceAgentActions(() => channel, async () => 'running', 'ios');
    peer.write = function(line) {
      this.sent.push(JSON.parse(line));
      const request = this.sent.at(-1)[2];
      if (request === op) ctl.abort();
      else if (request === 'ping') this.answer('ok');
      else this.answer('ok', '1');
    };
    const evidence = await actions.probe({control: 'send'}, context(8000, ctl.signal));
    assert.equal(evidence.agent, op === 'ping' ? 'unread' : 'alive');
    assert.equal(evidence.control, op === 'snapshot' ? 'present' : 'unread');
    assert.equal(evidence.snapshot, 'unread');
    assert.equal(peer.sent.at(-1)[2], op);
    assert.equal(classifyLayer(evidence), 'unknown');
  }
});

for (const platform of ['ios', 'android']) test(`a confirmed ${platform} mismatch needs no process sample but an inconclusive snapshot still does`, async () => {
  for (const snapshot of ['true', 'false']) {
    const {peer, channel} = await connected();
    peer.write = function(line) {
      this.sent.push(JSON.parse(line));
      const reply = {ping: [], count: ['1'], text: ['wrong'], snapshot: [snapshot]};
      this.answer('ok', ...reply[this.sent.at(-1)[2]]);
    };
    let samples = 0;
    const actions = deviceAgentActions(() => channel, async () => { samples++; return 'stopped'; }, platform);
    const [handle] = await actions.observeTestId('receipt', context());
    assert.equal(await handle.text(context()), 'wrong');
    const evidence = await actions.probe({operation: 'assert-text', reason: 'assertion_failed', control: 'receipt'}, context());
    assert.equal(samples, snapshot === 'true' ? 0 : 1);
    assert.equal(evidence.appProcess, snapshot === 'true' ? 'unread' : 'stopped');
    if (snapshot === 'true') {
      for (const appProcess of layerEvidence.appProcess) assert.equal(classifyLayer({...evidence, appProcess}), 'app');
    }
    assert.equal(classifyLayer(evidence), 'app');
    assert.deepEqual(peer.sent.map(f => f[2]), ['hello', 'count', 'text', 'ping', 'count', 'snapshot']);
  }
});

test('a late macOS sample leaves time to report an ambiguous control', async t => {
  const {peer, channel} = await connected();
  let now = Date.now();
  t.mock.method(Date, 'now', () => now);
  const actions = deviceAgentActions(() => channel, ({deadlineMs}) => new Promise(resolve => {
    // Simulate a loaded Mac resuming a second after the sampler timed out.
    setImmediate(() => { now = deadlineMs + 1000; resolve('running'); });
  }), 'ios');
  peer.write = function(line) {
    const frame = JSON.parse(line);
    this.sent.push(frame);
    this.answer('ok', ...{ping: [], count: ['2'], snapshot: ['true']}[frame[2]]);
  };
  const c = context();
  const evidence = await actions.probe({operation: 'assert-state', reason: 'ambiguous_test_id', control: 'send'}, c);
  assert.ok(Date.now() < c.deadlineMs);
  assert.equal(evidence.appProcess, 'unread');
  assert.equal(evidence.control, 'ambiguous');
  assert.equal(evidence.snapshot, 'ok');
  assert.equal(classifyLayer(evidence), 'test');
});

test('a stalled process check cannot discard a completed agent probe', async () => {
  const {peer, channel} = await connected();
  peer.write = function(line) {
    this.sent.push(JSON.parse(line));
    const reply = {ping: [], count: ['1'], snapshot: ['true']};
    this.answer('ok', ...reply[this.sent.at(-1)[2]]);
  };
  let aborted = false;
  const actions = deviceAgentActions(() => channel, ({signal}) => new Promise(() => {
    signal.addEventListener('abort', () => { aborted = true; }, {once: true});
  }), 'ios');
  const c = context(600);
  let timer;
  try {
    const evidence = await Promise.race([
      actions.probe({control: 'receipt'}, c),
      new Promise((_, reject) => { timer = setTimeout(() => reject(new Error('probe expired')), 600); }),
    ]);
    assert.equal(aborted, true);
    assert.equal(evidence.appProcess, 'unread');
    assert.equal(evidence.agent, 'alive');
    assert.equal(evidence.control, 'present');
    assert.equal(evidence.snapshot, 'ok');
    assert.equal(classifyLayer(evidence), 'app');
  } finally { clearTimeout(timer); }
});

test('Android maps deadlines to the emulator clock without extending the host deadline', async t => {
  const host = Date.now();
  t.mock.method(Date, 'now', () => host);
  for (const offset of [-500, 300]) {
    const {peer, channel} = await connected();
    const sync = channel.syncClock(context());
    assert.equal(peer.sent.at(-1)[2], 'clock');
    peer.answer('ok', String(host + offset));
    await sync;
    const c = context(1500);
    const read = channel.call(c, 'count', 'send');
    assert.equal(peer.sent.at(-1)[3], String(host + 1500 + offset));
    assert.equal(c.deadlineMs, host + 1500);
    peer.answer('ok', '0');
    await read;
    channel.close();
  }
});

test('Android refuses malformed or excessive clock offsets before input', async () => {
  for (const value of ['not-a-time', String(Date.now() - 6000), String(Date.now() + 6000)]) {
    const {peer, channel} = await connected();
    const sync = channel.syncClock(context());
    peer.answer('ok', value);
    await assert.rejects(sync, /clock_skew|connection_closed/);
    assert.equal(peer.destroyed, true);
    await assert.rejects(channel.call(context(), 'tap', 'send'), /unavailable/);
  }
});

test('Android reads checked state with a typed reply and drops a forged non-boolean', async () => {
  const {peer, channel} = await connected();
  const actions = deviceAgentActions(() => channel, async () => 'unread', 'android');
  const lookup = actions.observeTestId('confirmed', context());
  peer.answer('ok', '1');
  const [handle] = await lookup;
  for (const value of [false, true]) {
    const read = handle.state('checked', context());
    assert.equal(peer.sent.at(-1)[2], 'checked');
    peer.answer('ok', String(value));
    assert.equal(await read, value);
  }
  const invalid = handle.state('checked', context());
  peer.answer('ok', '0');
  await assert.rejects(invalid, /connection_closed/);
  assert.equal(peer.destroyed, true);
});

test('native Android refuses phone and Appium options and rejects an unpinned agent before boot', async t => {
  const fs = require('node:fs');
  const path = require('node:path');
  const {createHash} = require('node:crypto');
  const {androidTargetDriver, nativeAndroidTargetDriver} = require('../dist/android');
  const dir = fs.mkdtempSync(path.join(require('node:os').tmpdir(), '9l-agent-'));
  const original = process.env.NINELIVES_TARGET_SCRATCH_DIR;
  process.env.NINELIVES_TARGET_SCRATCH_DIR = dir;
  t.after(() => {
    fs.rmSync(dir, {recursive: true, force: true});
    if (original === undefined) delete process.env.NINELIVES_TARGET_SCRATCH_DIR;
    else process.env.NINELIVES_TARGET_SCRATCH_DIR = original;
  });
  const apk = path.join(dir,'fixture.apk');
  fs.writeFileSync(apk, 'fixture');
  const options = {appId:'finance', sdkRoot:dir, avd:'owned', apk,
    appPackage:'dev.ninelives.fixture', activity:'.MainActivity',
    apkSHA256:createHash('sha256').update('fixture').digest('hex'),
    agentAPK:apk, agentSHA256:'a'.repeat(64)};
  for (const change of [{agentAPK:'relative'}, {agentSHA256:undefined}, {appPackage:'dev.ninelives.agent'},
    {deviceSerial:'device'}, {emulatorRoot:'true'}, {emulatorRoot:1}, {appTree:'flutter'}, {toolsRoot:dir}, {avd:undefined}, {controls:{}}]) {
    assert.throws(() => nativeAndroidTargetDriver({...options,...change}), /invalid_configuration/);
  }
  assert.throws(() => androidTargetDriver(options), /invalid_configuration/);
  const driver = nativeAndroidTargetDriver(options);
  await assert.rejects(driver.tapAt({x:1, y:1}, context()), /invalid_point|session_unavailable/);
  await assert.rejects(driver.viewport(context()), /session_unavailable/);
  await assert.rejects(driver.screenDigest(context()), /session_unavailable/);
  assert.equal(driver.fingerprint, undefined);
  assert.equal(driver.setup(), undefined);
  await assert.rejects(driver.open(context()), e => /open_failed_agent_artifact/.test(e.message) && /agent_digest_mismatch/.test(e.cause?.message));
  await driver.close();
  assert.deepEqual(driver.setup(), {stage:'open', phase:'agent-artifact', classification:'unknown', reason:'device-state-unknown'});
  assert.deepEqual(fs.readdirSync(dir), ['fixture.apk']);
});

test('overlapping Android handshakes use private sockets and remove their own routes on exit',
    {skip: process.platform === 'win32'}, async t => {
  const fs = require('node:fs');
  const {androidAgentSocket, connectAndroidAgent} = require('../dist/android-agent');
  const dir = fs.mkdtempSync('/tmp/9l-android-');
  t.after(() => fs.rmSync(dir, {recursive: true, force: true}));
  const starts = new Map();
  t.mock.method(require('node:child_process'), 'spawn', (file, args) => {
    starts.set(args[1], [file, ...args]);
    const child = new EventEmitter();
    process.nextTick(() => child.emit('exit', 1));
    return child;
  });
  const sockets = await Promise.all(['emulator-5554', 'emulator-5556'].map(async serial => {
    const calls = [], socket = androidAgentSocket(dir);
    await assert.rejects(connectAndroidAgent(socket, 'adb', serial, 'dev.ninelives.fixture', {},
      context(), async args => { calls.push(args); return ''; }, () => {}), {name:'AbortError'});
    const route = calls[0][2];
    assert.match(route, /^localabstract:9l-[0-9a-f-]{36}$/);
    assert.deepEqual(calls, [['reverse', '--no-rebind', route, 'localfilesystem:' + socket], ['reverse', '--remove', route]]);
    const started = starts.get(serial);
    assert.deepEqual(started.slice(0,7), ['adb','-s',serial,'shell','am','instrument','-w']);
    assert.ok(started.includes(route.slice('localabstract:'.length)));
    assert.equal(started.at(-1), 'dev.ninelives.agent/.Agent');
    return socket;
  }));
  assert.notEqual(sockets[0], sockets[1]);
  assert.deepEqual(fs.readdirSync(dir), []);
});

test('Android closes an accepted peer if it cannot remove the reverse route',
    {skip: process.platform === 'win32', timeout: 5000}, async t => {
  const fs = require('node:fs');
  const {connectAndroidAgent} = require('../dist/android-agent');
  const dir = fs.mkdtempSync('/tmp/9l-android-');
  t.after(() => fs.rmSync(dir, {recursive: true, force: true}));
  const app = 'dev.ninelives.fixture';
  const seen = [];
  let closed;
  t.mock.method(require('node:child_process'), 'spawn', (_file, args) => {
    const peer = require('node:net').createConnection(dir + '/agent');
    t.after(() => peer.destroy());
    closed = require('node:events').once(peer, 'close');
    peer.on('data', bytes => {
      const [version, seq, op] = JSON.parse(bytes);
      seen.push(op);
      peer.write(JSON.stringify([version, seq, op, 'ok', args[args.indexOf('session') + 1], app]) + '\n');
    });
    return new EventEmitter();
  });
  await assert.rejects(connectAndroidAgent(dir + '/agent', 'adb', 'emulator-1234', app, {}, context(), async args => {
    if (args[1] === '--remove') throw Error('remove failed');
    return '';
  }, () => {}), /remove failed/);
  await closed;
  assert.deepEqual(seen, ['hello']);
});

test('open timings accumulate repeated work without counting teardown or sharing mutable data', () => {
  const {OpenTimings} = require('../dist/open-timings');
  let now = 500;
  const times = new OpenTimings(() => now);
  assert.deepEqual(times.snapshot(), {});
  times.enter('artifact');
  now += 20;
  times.enter('agent-artifact');
  now += 10;
  times.enter('artifact');
  now += 15;
  times.enter('clear-data');
  now += 55;
  times.enter('broadcast-barrier');
  now += 3220;
  times.finish();
  now += 2000;
  times.snapshot().artifact = 42;
  assert.deepEqual(times.snapshot(), {artifact: 35, 'agent-artifact': 10, 'clear-data': 55, 'broadcast-barrier': 3220});
});

test('state matches require one boolean and guarded taps require an empty acknowledgement', async () => {
  for (const prefix of ['', 'button-', 'text-']) {
    for (const [action, result] of [['matches-state', []], ['matches-state', ['1']],
      ['matches-state', ['true', 'false']], ['tap-when', ['true']]]) {
      const {peer, channel} = await connected();
      const request = channel.call(context(), prefix + action, 'control', '1*');
      peer.answer('ok', ...result);
      await assert.rejects(request, /connection_closed/);
      assert.equal(peer.destroyed, true);
    }
  }
});
