'use strict';
const {test} = require('node:test');
const assert = require('node:assert/strict');
const {androidVersions} = require('../dist/android-runtime');
const {inputFocusWait} = require('../dist/android');

const pkg = 'dev.ninelives.fixture';
const dump = owner => (owner ? `  FocusedWindows:\n    displayId=0, name='a1b2 ${owner}'` : '  FocusedWindows: <none>\n  FocusRequests: <none>') + '\n9l-input-end';
const answers = {app: dump(`${pkg}/${pkg}.MainActivity`), other: dump('com.android.permissioncontroller/x.GrantActivity'), none: dump(), unreadable: '',
  malformed: "  FocusedWindows:\n    displayId=0, name='dev.ninel\n9l-input-end"};

// #276: Appium reports a session or activateApp done without reading the input
// dispatcher. A tap sent while it focuses no window goes nowhere.
test('an owned Appium emulator returns from open and activate only once a tap can land', {skip: process.platform === 'win32' && 'owned emulators use a Unix-socket console handshake; Windows hosts are unqualified'}, async t => {
  const cp = require('node:child_process');
  const net = require('node:net');
  const {EventEmitter} = require('node:events');
  const fs = require('node:fs/promises');
  const path = require('node:path');
  const os = require('node:os');
  const {createHash} = require('node:crypto');
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), '9l-focus-'));
  const scratch = process.env.NINELIVES_TARGET_SCRATCH_DIR;
  const wait = {...inputFocusWait};
  t.after(async () => {
    Object.assign(inputFocusWait, wait);
    if (scratch === undefined) delete process.env.NINELIVES_TARGET_SCRATCH_DIR; else process.env.NINELIVES_TARGET_SCRATCH_DIR = scratch;
    await fs.rm(dir, {recursive: true, force: true});
  });
  Object.assign(inputFocusWait, {boundMs: 600, settleMs: 250});
  process.env.NINELIVES_TARGET_SCRATCH_DIR = dir;
  const apk = path.join(dir, 'app.apk');
  await fs.writeFile(apk, 'synthetic apk bytes');
  const apkSHA256 = createHash('sha256').update('synthetic apk bytes').digest('hex');
  for (const [name, version] of Object.entries({appium: androidVersions.appium, 'appium-uiautomator2-driver': androidVersions.uiautomator2})) {
    await fs.mkdir(path.join(dir, 'node_modules', name), {recursive: true});
    await fs.writeFile(path.join(dir, 'node_modules', name, 'package.json'), JSON.stringify({version}));
  }
  // execFile's own error for a command it ended at its timeout.
  const killed = () => Object.assign(new Error('private adb detail'), {killed: true, code: null, signal: 'SIGTERM'});
  // A scripted clock: the last value stays, earlier ones are read once each.
  const realNow = Date.now;
  let clock;
  t.mock.method(Date, 'now', () => clock === undefined ? realNow() : clock.length > 1 ? clock.shift() : clock[0]);
  let focus = [], reads = 0, requests = [], commands = [], onRead = () => {}, timeouts = [];
  t.mock.method(cp, 'execFile', (file, args, options, callback) => {
    const cmd = args.slice(2).join(' ');
    commands.push(cmd);
    let result = '';
    if (/aapt2$/.test(file)) result = `package: name='${pkg}' versionCode='7'`;
    else if (/apksigner$/.test(file)) result = `Signer #1 certificate SHA-256 digest: ${'a1'.repeat(32)}`;
    else if (args[0] === '-version') result = 'Android emulator version 36.1.9.0';
    else if (cmd.includes('sys.boot_completed')) result = '1';
    else if (cmd.includes('ro.product.cpu.abilist')) result = 'arm64-v8a';
    else if (args[2] === 'install') result = 'Success';
    else if (cmd.includes('dumpsys input ')) {
      reads++; timeouts.push(options.timeout);
      const state = focus.length > 1 ? focus.shift() : focus[0];
      onRead();
      if (typeof state === 'object') {
        queueMicrotask(() => { clock = state.clock; callback(state.error ?? null, state.error ? '' : answers[state.answer ?? 'app'], ''); });
        return new EventEmitter();
      }
      if (state === 'offline') { queueMicrotask(() => callback(new Error('private adb detail'), '', '')); return new EventEmitter(); }
      // Like execFile: a read that outlasts its timeout is killed, an abort ends it.
      if (state === 'hangs') {
        const timer = setTimeout(() => callback(killed(), '', ''), options.timeout);
        options.signal.addEventListener('abort', () => { clearTimeout(timer); callback(new Error('aborted'), '', ''); }, {once: true});
        return new EventEmitter();
      }
      // An answer that reaches the driver only after the read's time ran out.
      if (state === 'late') { setTimeout(() => callback(null, answers.app, ''), options.timeout + 30); return new EventEmitter(); }
      result = answers[state];
    }
    queueMicrotask(() => callback(null, result, ''));
    return new EventEmitter();
  });
  t.mock.method(cp, 'spawn', (file, args) => {
    const child = new EventEmitter(); child.pid = 4321; child.exitCode = null; child.signalCode = null;
    child.kill = signal => { child.signalCode = signal; queueMicrotask(() => child.emit('exit')); return true; };
    const report = args.indexOf('-report-console');
    if (report >= 0) setImmediate(() => { const socket = net.connect(args[report + 1].slice('unix:'.length), () => socket.end('5554')); });
    return child;
  });
  t.mock.method(global, 'fetch', async (input, init) => {
    const url = String(input);
    if (init?.method === 'POST') requests.push(url.endsWith('/session') ? 'session' : JSON.parse(init.body).script);
    const value = url.endsWith('/status') ? {ready: true} : url.endsWith('/session') ? {sessionId: 'owned', capabilities: {'appium:udid': 'emulator-5554'}} : null;
    return new Response(JSON.stringify({value}), {status: 200});
  });
  const {androidTargetDriver} = require('../dist/android');
  const context = (signal = new AbortController().signal) => ({signal, deadlineMs: Date.now() + 30000});
  const start = async (...states) => {
    focus = states; reads = 0; timeouts = []; requests = []; commands = []; onRead = () => {};
    const driver = androidTargetDriver({appId: 'own', sdkRoot: dir, toolsRoot: dir, avd: '9l_API_35', apk, apkSHA256, appPackage: pkg, activity: '.MainActivity'});
    t.after(() => driver.close());
    return driver;
  };
  const activations = () => requests.filter(script => script === 'mobile: activateApp').length;

  await t.test('open waits while no window has focus and starts nothing again', async () => {
    const driver = await start('none', 'none', 'app');
    await driver.open(context());
    assert.equal(reads, 3);
    assert.deepEqual(requests, ['session']);
    assert.ok(!commands.some(cmd => cmd.includes('am start')));
  });
  await t.test('open fails by name when no window ever gets focus', async () => {
    const driver = await start('none');
    await assert.rejects(driver.open(context()), error => error.message === '9lives Android: open_failed_input_focus' &&
      error.cause?.message === '9lives Android: relaunch_focus_none');
    assert.ok(reads > 1);
    assert.deepEqual(requests.filter(script => script !== undefined && script !== 'session'), []);
  });
  // A permission dialog at launch is the test's to answer, and a dump that
  // cannot be read proves nothing: neither fails an open that used to pass.
  for (const state of ['other', 'unreadable', 'malformed']) await t.test(`open proceeds when focus stays ${state}`, async () => {
    const driver = await start('none', state);
    await driver.open(context());
    assert.ok(reads > 2, 'the state had to hold');
  });
  await t.test('a launcher that loses focus to nothing is not a settled window', async () => {
    const driver = await start('other', 'none');
    await assert.rejects(driver.open(context()), /open_failed_input_focus$/);
  });
  await t.test('activate waits for focus, sends one activation and fails by name', async () => {
    const driver = await start('app');
    await driver.open(context());
    focus = ['none', 'app']; reads = 0;
    await driver.activate(context());
    assert.equal(reads, 2);
    assert.equal(activations(), 1);
    focus = ['none'];
    await assert.rejects(driver.activate(context()), error => error.message === '9lives Android: relaunch_focus_none');
    assert.equal(activations(), 2);
  });
  // The operation has 30 s; the focus phase has 600 ms, and each read only
  // what is left of it.
  await t.test('every read is bounded by the focus phase, not by the operation', async () => {
    const driver = await start('none');
    await assert.rejects(driver.open(context()), /open_failed_input_focus$/);
    assert.ok(timeouts.length > 1 && timeouts.every(ms => ms > 0 && ms <= 600), String(timeouts));
    for (let i = 1; i < timeouts.length; i++) assert.ok(timeouts[i] < timeouts[i - 1]);
  });
  const opened = async () => { const driver = await start('app'); await driver.open(context()); reads = 0; timeouts = []; return driver; };
  for (const [label, states, count] of [
    ['a slow first read', ['hangs'], 1],
    ['a slow read after focus was read as none', ['none', 'hangs'], 2],
    ['focus that is first answered after the phase', ['late'], 1],
  ]) await t.test(`${label} ends the phase unread, with one activation`, async () => {
    const driver = await opened();
    focus = states;
    const started = Date.now();
    await assert.rejects(driver.activate(context()), error => error.message === '9lives Android: relaunch_focus_unknown');
    assert.ok(Date.now() - started < 5000);
    assert.equal(reads, count);
    assert.equal(activations(), 1);
  });
  await t.test('an adb failure keeps its own reason and is never an absence of focus', async () => {
    const driver = await opened();
    focus = ['none', 'offline'];
    await assert.rejects(driver.activate(context()), error => error.message === '9lives Android: device_command_failed');
    assert.equal(activations(), 1);
    const failing = await start('offline');
    await assert.rejects(failing.open(context()), error => error.message === '9lives Android: open_failed_input_focus' &&
      error.cause?.message === '9lives Android: device_command_failed');
  });
  await t.test('an operation shorter than the phase bounds the reads and keeps its deadline', async () => {
    const driver = await opened();
    focus = ['hangs'];
    await assert.rejects(driver.activate({signal: new AbortController().signal, deadlineMs: Date.now() + 200}), error => error.message === '9lives Android: deadline');
    assert.ok(timeouts[0] <= 200);
    assert.equal(reads, 1);
    assert.equal(activations(), 1);
  });
  // A timer counts its own milliseconds and can fire before the wall clock
  // reaches the deadline, so the clock alone cannot say why a read ended or
  // whose bound it was. Each case fixes the clock at the read's answer.
  const deadline = '9lives Android: deadline', unknown = '9lives Android: relaunch_focus_unknown', offline = '9lives Android: device_command_failed';
  const base = 1_800_000_000_000;
  for (const [bound, operationMs, endMs, ranOut] of [
    ['a shorter operation', 200, 200, deadline],
    ['an operation as long as the phase', 600, 600, deadline],
    ['the phase', 30000, 600, unknown],
  ]) await t.test(`${bound} names how a read near the boundary ended`, async () => {
    const adb = () => new Error('private adb detail'), actual = {}, wanted = {};
    for (const [label, left, error, expected] of [
      ['timed out 20 ms early', [20], killed, ranOut],
      ['timed out 1 ms early', [1], killed, ranOut],
      ['timed out on time', [0], killed, ranOut],
      ['timed out late', [-1], killed, ranOut],
      ['adb failed 1 ms before the end', [1], adb, offline],
      ['adb failed after the end', [-1], adb, ranOut === deadline ? deadline : offline],
      ['focus 1 ms before the end', [1], undefined, 'returned'],
      ['focus at the end', [0], undefined, ranOut],
      ['focus after the end', [-1], undefined, ranOut],
      ...(ranOut === deadline ? [['the clock reaches the end while focus is checked', [1, 0], undefined, deadline]] : []),
      ['canceled as the read timed out 1 ms early', [1], killed, 'canceled'],
      ['canceled as the read timed out late', [-1], killed, 'canceled'],
      ['canceled as focus was answered', [1], undefined, 'canceled'],
    ]) {
      const driver = await opened();
      const controller = new AbortController();
      clock = [base];
      focus = [{clock: left.map(ms => base + endMs - ms), error: error?.()}];
      if (expected === 'canceled') onRead = () => controller.abort(new Error('canceled'));
      let result = 'returned';
      try { await driver.activate({signal: controller.signal, deadlineMs: base + operationMs}); } catch (thrown) { result = thrown.message; } finally { clock = undefined; }
      actual[label] = result; wanted[label] = expected;
      assert.deepEqual(timeouts, [endMs], label);
      assert.equal(activations(), 1, label);
      await driver.close();
    }
    assert.deepEqual(actual, wanted);
  });
  await t.test('an operation that ends during the pause between reads keeps its deadline', async () => {
    const driver = await opened(), end = base + 200;
    clock = [base];
    focus = [{answer: 'none', clock: [base, base, end - 1, end]}];
    let result;
    try { await driver.activate({signal: new AbortController().signal, deadlineMs: end}); } catch (thrown) { result = thrown.message; } finally { clock = undefined; }
    assert.equal(result, deadline);
    assert.equal(reads, 1);
    assert.equal(activations(), 1);
  });
  await t.test('cancellation ends a read in flight', async () => {
    const driver = await opened();
    Object.assign(inputFocusWait, {boundMs: 20000});
    const controller = new AbortController();
    focus = ['hangs']; onRead = () => setTimeout(() => controller.abort(), 20);
    const started = Date.now();
    await assert.rejects(driver.activate(context(controller.signal)), error => !/relaunch_focus/.test(error.message));
    assert.ok(Date.now() - started < 5000);
    assert.equal(activations(), 1);
    Object.assign(inputFocusWait, {boundMs: 600});
  });
  await t.test('cancellation ends the wait', async () => {
    const driver = await start('app');
    await driver.open(context());
    Object.assign(inputFocusWait, {boundMs: 20000});
    const controller = new AbortController();
    focus = ['none']; onRead = () => controller.abort();
    const started = Date.now();
    await assert.rejects(driver.activate(context(controller.signal)));
    assert.ok(Date.now() - started < 5000);
  });
});

// The mocks above rely on this: execFile says itself that it ended a command
// at its timeout, and a command that failed alone is told apart from it.
test('a command that ran out of time is told apart from one that failed', async () => {
  const {command, ranOutOfTime} = require('../dist/android-process');
  const run = (code, ms, signal = new AbortController().signal) => command(process.execPath, ['-e', code], {signal, deadlineMs: Date.now() + ms}, process.env).then(() => assert.fail('must fail'), error => error);
  const expired = await run('setInterval(() => {}, 1000)', 300);
  assert.equal(expired.message, '9lives Android: device_command_failed');
  assert.equal(ranOutOfTime(expired), true);
  const failed = await run('process.exit(1)', 30000);
  assert.equal(failed.message, '9lives Android: device_command_failed');
  assert.equal(ranOutOfTime(failed), false);
  assert.equal(ranOutOfTime(await run("process.stdout.write('x'.repeat(1 << 17)); setInterval(() => {}, 1000)", 30000)), false, 'overlong output');
  assert.equal(ranOutOfTime(await run('', -1)), true, 'no time left to start it');
  const controller = new AbortController();
  setTimeout(() => controller.abort(), 50);
  assert.equal(ranOutOfTime(await run('setInterval(() => {}, 1000)', 30000, controller.signal)), false);
});
