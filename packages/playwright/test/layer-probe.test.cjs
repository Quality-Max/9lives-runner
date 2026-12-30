const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {EventEmitter} = require('node:events');
const {classifyLayer, validTargetLayer, validTargetLayerEvidence, failureLayers, layerEvidence, agentFailureCodes} = require('../dist/target-setup');
const {vmServiceAddress, dumpHasIdentifier, flutterHasIdentifier} = require('../dist/flutter-semantics');
const cases = JSON.parse(fs.readFileSync(path.join(__dirname, '../../../testdata/target-layer/cases.json'), 'utf8'));
const elementKey = 'element-6066-11e4-a52e-4f735466cecf';
const context = (ms = 10000) => ({signal: new AbortController().signal, deadlineMs: Date.now() + ms});

// The engine runs the same cases (internal/adapters/playwrightsdk): a record
// one side accepts and the other rejects would be invalid evidence.
test('a layer follows from its evidence, by one rule shared with the engine', () => {
  for (const {name, evidence, layer} of cases.classified) {
    assert.equal(validTargetLayerEvidence(evidence), true, name);
    assert.equal(classifyLayer(evidence), layer, name);
    assert.equal(validTargetLayer({operation: 'tap', reason: 'operation_failed', layer, probeMs: 12, ...evidence}), true, name);
    for (const other of failureLayers.filter(value => value !== layer))
      assert.equal(validTargetLayer({operation: 'tap', reason: 'operation_failed', layer: other, probeMs: 12, ...evidence}), false, `${name}: ${other}`);
  }
  assert.deepEqual([...new Set(cases.classified.map(c => c.layer))].sort(), [...failureLayers].sort(), 'every layer has a case');
});

test('a layer record is closed: tokens only, nothing missing, nothing extra', () => {
  for (const {name, record} of cases.invalid) assert.equal(validTargetLayer(record), false, name);
  const valid = {operation: 'assert-text', reason: 'assertion_failed', layer: 'app', probeMs: 0, ...cases.classified[0].evidence};
  assert.equal(validTargetLayer(valid), true);
  for (const key of Object.keys(layerEvidence)) {
    assert.equal(validTargetLayer({...valid, [key]: 'private screen content'}), false, key);
    assert.equal(validTargetLayer({...valid, [key]: undefined}), false, key);
  }
  for (const value of [null, [], 'app', 7]) assert.equal(validTargetLayer(value), false);
});

test('an agent code is one shared closed token on a refused fill', () => {
  const {record, codes} = cases.agentCodes;
  assert.deepEqual(agentFailureCodes, codes);
  assert.equal(validTargetLayer(record), true, 'a record without a code stays valid');
  for (const agentCode of codes) assert.equal(validTargetLayer({...record, agentCode}), true, agentCode);
  // A code the SDK does not know closes the channel instead of explaining it.
  const agent = fs.readFileSync(path.join(__dirname, '../../../native/android/Agent.java'), 'utf8');
  const sent = [...agent.matchAll(/new Failure\(([^;]*)\);/g)].flatMap(([, value]) => [...value.matchAll(/"([^"]*)"/g)].map(([, code]) => code));
  assert.ok(sent.includes('focusLost') && sent.includes('writeRefused'));
  assert.deepEqual(sent.filter(code => !codes.includes(code)), []);
});

test('the VM service address is the last loopback one in the log, and nothing else', () => {
  const line = (port, code) => `2026-12-11 16:00:00.000 Df Runner[1:2] flutter: The Dart VM service is listening on http://127.0.0.1:${port}/${code}`;
  assert.deepEqual(vmServiceAddress(`${line(50001, 'aaaa=/')}\n${line(50002, 'b_-B9=/')}\n`), {port: 50002, path: 'b_-B9='});
  assert.deepEqual(vmServiceAddress(line(50003, '')), {port: 50003, path: ''});
  for (const log of ['', 'flutter: The Dart VM service is listening on http://10.0.0.7:5000/abc=/', 'listening on http://127.0.0.1:5000/abc=/',
    'The Dart VM service is listening on http://127.0.0.1:0/abc=/', 'The Dart VM service is listening on http://127.0.0.1:99999/abc=/',
    'The Dart VM service is listening on https://127.0.0.1:5000/abc=/', 'The Dart VM service is listening on http://127.0.0.1.example.com:5000/abc=/'])
    assert.equal(vmServiceAddress(log), undefined, log);
});

test('a semantics dump matches an identifier exactly, never a label or a longer identifier', () => {
  const dump = ['SemanticsNode#0', ' └─SemanticsNode#3', '   │ flags: scopesRoute', '   ├─SemanticsNode#5', '   │   flags: isTextField, isObscured',
    '   │   identifier: "password"', '   │   label: "identifier: \\"decoy\\""', '   └─SemanticsNode#8', '       identifier: "login.status"', '       label: "username"'].join('\n');
  assert.equal(dumpHasIdentifier(dump, 'password'), true);
  assert.equal(dumpHasIdentifier(dump, 'login.status'), true);
  for (const id of ['pass', 'password2', 'username', 'decoy', 'login'])
    assert.equal(dumpHasIdentifier(dump, id), false, id);
});

// A stand-in for the Dart VM service: the framework's dump extension on one
// isolate, a system isolate without it, and one request per call.
function vmService({dump, isolates = [{id: 'isolates/1', isSystemIsolate: false}, {id: 'isolates/2', isSystemIsolate: true}], silent = false, refuse = false} = {}) {
  const calls = [];
  class Socket extends EventEmitter {
    constructor(url) {
      super(); calls.push({url});
      queueMicrotask(() => this.emit(refuse ? 'error' : 'open', {}));
    }
    addEventListener(type, listener) { this.on(type, listener); }
    send(data) {
      const {id, method, params} = JSON.parse(data);
      calls.push({method, params});
      if (silent) return;
      const result = method === 'getVM' ? {isolates} : method === 'ext.flutter.debugDumpSemanticsTreeInTraversalOrder' && params.isolateId === 'isolates/1' && dump !== undefined ? {data: dump} : undefined;
      queueMicrotask(() => this.emit('message', {data: JSON.stringify(result ? {jsonrpc: '2.0', id, result} : {jsonrpc: '2.0', id, error: {code: -32601}})}));
    }
    close() { calls.push({closed: true}); }
  }
  return {Socket, calls};
}

test('the app tree read asks only for the semantics dump and keeps only the answer', async () => {
  const original = global.WebSocket;
  const tree = 'SemanticsNode#0\n └─SemanticsNode#4\n     identifier: "password"\n     label: "Secret"';
  try {
    let service = vmService({dump: tree});
    global.WebSocket = service.Socket;
    assert.equal(await flutterHasIdentifier(50001, 'code=', 'password', context()), 'present');
    assert.equal(service.calls[0].url, 'ws://127.0.0.1:50001/code=/ws');
    assert.deepEqual(service.calls.filter(call => call.method).map(call => call.method), ['getVM', 'ext.flutter.debugDumpSemanticsTreeInTraversalOrder']);
    assert.equal(service.calls.at(-1).closed, true, 'the connection is closed');
    assert.equal(await flutterHasIdentifier(50001, '', 'missing', context()), 'absent');
    assert.equal(service.calls.filter(call => call.url).at(-1).url, 'ws://127.0.0.1:50001/ws');
    // Semantics are off: the extension answers with a sentence, not a tree.
    service = vmService({dump: 'Semantics not generated.'}); global.WebSocket = service.Socket;
    assert.equal(await flutterHasIdentifier(50001, 'code=', 'password', context()), 'unavailable');
    // A release build has no such extension; a service that refuses or never
    // answers ends at the bound.
    for (const options of [{}, {refuse: true}, {isolates: 'none'}, {isolates: []}]) {
      service = vmService(options); global.WebSocket = service.Socket;
      assert.equal(await flutterHasIdentifier(50001, 'code=', 'password', context()), 'unavailable', JSON.stringify(options));
    }
    service = vmService({dump: tree, silent: true}); global.WebSocket = service.Socket;
    const started = Date.now();
    assert.equal(await flutterHasIdentifier(50001, 'code=', 'password', context(150)), 'unavailable');
    assert.ok(Date.now() - started < 2000, 'bounded');
    assert.equal(service.calls.at(-1).closed, true);
    // An identifier outside the test-ID alphabet never reaches the service.
    service = vmService({dump: tree}); global.WebSocket = service.Socket;
    assert.equal(await flutterHasIdentifier(50001, 'code=', 'pass"word', context()), 'unavailable');
    assert.equal(service.calls.length, 0);
  } finally { global.WebSocket = original; }
});

// Synthetic transports from here on: they establish what each driver asks
// and how it reads the answers. Real agents are qualified by the smokes.
const {androidVersions} = require('../dist/android-runtime');
const {iosVersions} = require('../dist/ios-runtime');

async function withAndroidProbe(check, gestures = false) {
  const cp = require('node:child_process');
  const {randomUUID} = require('node:crypto');
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), '9l-layer-android-'));
  const original = {execFile: cp.execFile, spawn: cp.spawn, fetch: global.fetch, socket: global.WebSocket, scratch: process.env.NINELIVES_TARGET_SCRATCH_DIR, tmpdir: process.env.TMPDIR};
  const serial = `test-${randomUUID()}`, requests = [], commands = [];
  const state = {matches: 1, agent: true, source: 200, clickFails: false, there: [], logcat: '', lookupFails: false, process: 'state S'};
  const service = vmService({dump: 'SemanticsNode#0\n └─SemanticsNode#2\n     identifier: "amount"'});
  let driver;
  try {
    for (const [name, version] of Object.entries({appium: androidVersions.appium, 'appium-uiautomator2-driver': androidVersions.uiautomator2})) {
      fs.mkdirSync(path.join(dir, 'node_modules', name), {recursive: true});
      fs.writeFileSync(path.join(dir, 'node_modules', name, 'package.json'), JSON.stringify({version}));
    }
    process.env.NINELIVES_TARGET_SCRATCH_DIR = dir; process.env.TMPDIR = dir;
    cp.execFile = (file, args, options, callback) => {
      const command = args.slice(2), script = command[1] === 'sh' ? command[3] : '';
      commands.push(command);
      if (state.remove && command[0] === 'forward' && command[1] === '--remove') {
        state.remove(options.signal, callback, command[2]);
        return new EventEmitter();
      }
      let result = '';
      if (command[0] === 'get-state') result = 'device';
      else if (command[0] === 'forward' && command[1] === '--list') {
        result = `other tcp:40222 tcp:38211\n${serial} tcp:40223 tcp:38211\n${serial} tcp:40123 tcp:38211`;
      } else if (command[0] === 'forward') result = command[1] === '--remove' ? '' : '40123';
      else if (script.includes('logcat')) result = state.logcat;
      else if (script.includes('/proc/$p/stat')) result = state.process;
      else if (command[1] === 'getprop') result = ({'ro.kernel.qemu': '', 'ro.build.version.sdk': '37', 'ro.build.version.release': '17', 'ro.product.cpu.abi': 'arm64-v8a'})[command[2]];
      else if (command[1] === 'pm' && command[2] === 'path') result = 'package:/data/app/test/base.apk';
      else if (script.includes('dumpsys window; dumpsys power')) result = 'showing=false\nmWakefulness=Awake';
      else if (script.includes('dumpsys window windows')) result = '  Window #1 Window{4d5e6f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}:\n  mCurrentFocus=Window{4d5e6f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}\n9l-windows-end';
      else if (script.includes('dumpsys input_method')) result = 'mInputShown=false';
      else if (script.includes('pm path io.appium.settings') || script.includes('echo present')) result = 'absent';
      else if (command[1] === 'sha256sum') result = `${'a'.repeat(64)}  /data/app/test/base.apk`;
      else if (command[1] === 'settings') result = command[2] === 'get' ? '0' : '';
      queueMicrotask(() => callback(null, result));
      return new EventEmitter();
    };
    cp.spawn = () => {
      const child = new EventEmitter(); child.pid = 123; child.exitCode = null; child.signalCode = null;
      child.kill = signal => { child.signalCode = signal; queueMicrotask(() => child.emit('exit')); return true; };
      return child;
    };
    let agentPort = 0;
    global.fetch = async (input, init = {}) => {
      const url = new URL(String(input)), body = init.body ? JSON.parse(init.body) : undefined;
      requests.push({port: Number(url.port), path: url.pathname, method: init.method ?? 'GET', body});
      const answer = (value, status = 200) => new Response(JSON.stringify({value}), {status});
      if (url.pathname === '/status') { agentPort = Number(url.port); if (!state.agent) throw new TypeError('fetch failed'); return answer({ready: true}); }
      if (url.pathname.endsWith('/status')) return answer({ready: true});
      if (url.pathname.endsWith('/session')) return answer({sessionId: 'owned-session', capabilities: {'appium:udid': serial}});
      if (url.pathname.endsWith('/source')) return state.source === 200 ? answer('<hierarchy><node text="private"/></hierarchy>') : answer({error: 'stale element reference', message: 'private'}, state.source);
      if (url.pathname.endsWith('/elements') && body.using === 'xpath' && body.value.includes('@bounds=')) return answer(state.there);
      if (url.pathname.endsWith('/elements')) {
        if (state.lookupFails) return answer({error: 'unknown error', message: 'private'}, 500);
        return answer(Array.from({length: state.matches}, (_, i) => ({[elementKey]: `ref-${i}`, rect: {x: 40, y: 300, width: 600, height: 120}, 'attribute/className': 'android.widget.EditText'})));
      }
      if (url.pathname.endsWith('/window/rect')) return answer({x: 0, y: 0, width: 800, height: 1280});
      if (url.pathname.endsWith('/click') && state.clickFails) return answer({error: 'unknown error', message: 'private'}, 500);
      return answer(null);
    };
    global.WebSocket = service.Socket;
    const {androidTargetDriver} = require('../dist/android');
    const base = {appId: 'phone', sdkRoot: dir, toolsRoot: dir, deviceSerial: serial, apkSHA256: 'a'.repeat(64), appPackage: 'dev.ninelives.fixture', activity: '.MainActivity'};
    assert.throws(() => androidTargetDriver({...base, appTree: 'react-native'}), /invalid_configuration/);
    driver = androidTargetDriver({...base, appTree: 'flutter', diagnostics: {gestures}});
    assert.equal(await driver.probe({operation: 'tap', reason: 'operation_failed', control: 'amount'}, context()), undefined, 'no session, nothing to probe');
    await driver.open(context());
    const settings = requests.find(r => r.path.endsWith('/session')).body.capabilities.alwaysMatch;
    assert.equal(settings['appium:settings[shouldUseCompactResponses]'], false);
    assert.equal(settings['appium:settings[elementResponseAttributes]'], 'rect,attribute/className', 'class and rectangle only: no text');
    const probe = async failure => {
      const from = requests.length, fromCommands = commands.length;
      const evidence = await driver.probe(failure, context());
      // Every probe asks the device once for the app's process; `ran` is the rest.
      const all = commands.slice(fromCommands), reads = all.filter(command => command[3]?.includes('/proc/$p/stat'));
      assert.equal(reads.length, 1);
      return {evidence, asked: requests.slice(from), ran: all.filter(command => !reads.includes(command)), reads};
    };
    const amount = {operation: 'assert-text', reason: 'assertion_failed', control: 'amount'};
    const healthy = {server: 'alive', agent: 'alive', command: 'none', lookupBefore: 'ok', control: 'present', twin: 'unread', snapshot: 'ok', appTree: 'unread', appProcess: 'unread'};

    await check({driver, state, requests, commands, amount, healthy, probe, service, get agentPort() { return agentPort; }});
  } finally {
    await driver?.close();
    cp.execFile = original.execFile; cp.spawn = original.spawn; global.fetch = original.fetch; global.WebSocket = original.socket;
    if (original.scratch === undefined) delete process.env.NINELIVES_TARGET_SCRATCH_DIR; else process.env.NINELIVES_TARGET_SCRATCH_DIR = original.scratch;
    if (original.tmpdir === undefined) delete process.env.TMPDIR; else process.env.TMPDIR = original.tmpdir;
    fs.rmSync(dir, {recursive: true, force: true});
  }
}

test('Android probe: read-only, asks the agent directly, and finds a control that lost its identifier where it was', () =>
  withAndroidProbe(async fixture => {
    const {driver, state, requests, amount, healthy, probe, service} = fixture;
    // Before any lookup there is none to report.
    let {evidence, asked, ran} = await probe({operation: 'hide-keyboard', reason: 'operation_failed'});
    assert.deepEqual(evidence, {...healthy, lookupBefore: 'none', control: 'none'});
    const [field] = await driver.observeTestId('amount', context());
    ({evidence, asked, ran} = await probe(amount));
    assert.deepEqual(evidence, healthy);
    assert.equal(classifyLayer(evidence), 'app');
    // The agent is asked on its own forwarded port, not through the server.
    const {agentPort} = fixture;
    assert.ok(agentPort > 0 && asked.some(r => r.path === '/status' && r.port === agentPort) && asked.some(r => r.path.endsWith('/status') && r.port !== agentPort));
    assert.deepEqual([...new Set(asked.map(r => `${r.method} ${r.path.split('/').pop()}`))].sort(), ['GET source', 'GET status', 'POST elements'], 'lookups, status and one snapshot only');
    assert.equal(ran.length, 0, 'the device is not touched for a control that is there');
    assert.ok(!JSON.stringify(evidence).includes('private'));

    // The control is gone. Its last class and bounds came with the lookup.
    state.matches = 0;
    ({evidence, asked} = await probe(amount));
    assert.deepEqual(evidence, {...healthy, control: 'absent', twin: 'none', appTree: 'unavailable'}, 'no service address in the log');
    assert.equal(asked.find(r => r.body?.using === 'xpath').body.value, '//*[@package="dev.ninelives.fixture"][@bounds="[40,300][640,420]"]');
    state.there = [{[elementKey]: 'other', rect: {x: 40, y: 300, width: 600, height: 120}, 'attribute/className': 'android.view.View'}];
    state.logcat = 'I/flutter (1234): The Dart VM service is listening on http://127.0.0.1:38211/Zx9_=/';
    ({evidence, ran} = await probe(amount));
    assert.deepEqual(evidence, {...healthy, control: 'absent', twin: 'other-type', appTree: 'present'});
    assert.equal(classifyLayer(evidence), 'app-accessibility');
    // The service port is forwarded for the read and released after it.
    assert.deepEqual(ran.filter(command => command[0] === 'forward'), [['forward', 'tcp:0', 'tcp:38211'], ['forward', '--list'], ['forward', '--remove', 'tcp:40123']]);
    // The log is read for the app's own running process and that one line only.
    assert.equal(ran.find(command => command[3]?.includes('logcat'))[3], `'p=$(pidof -s dev.ninelives.fixture) && logcat -d --pid="$p" -s flutter 2>/dev/null | grep -F "Dart VM service is listening on" | tail -n 1 | head -c 512'`);
    assert.equal(service.calls.find(call => call.url).url, 'ws://127.0.0.1:40123/Zx9_=/ws');
    state.there = [{[elementKey]: 'same', rect: {x: 40, y: 300, width: 600, height: 120}, 'attribute/className': 'android.widget.EditText'}];
    assert.equal((await probe({...amount, control: 'other'})).evidence.twin, 'none', 'a control never seen has no last place');
    assert.equal((await probe(amount)).evidence.twin, 'same-type');

    // A snapshot the agent cannot take, and a lookup it cannot answer.
    state.source = 500;
    ({evidence} = await probe(amount));
    assert.equal(evidence.snapshot, 'failed'); assert.equal(classifyLayer(evidence), 'automation');
    state.source = 200; state.lookupFails = true;
    ({evidence} = await probe(amount));
    assert.deepEqual([evidence.control, evidence.twin, evidence.appTree], ['failed', 'unread', 'unread']);
    assert.equal(evidence.lookupBefore, 'ok', 'the probe never rewrites what happened before it');
    state.lookupFails = false; state.matches = 1;

    // An operation that ended on a failed command says so.
    state.clickFails = true;
    await assert.rejects(field.tap(context()), /driver_command_failed_unknown_error/);
    ({evidence} = await probe({operation: 'tap', reason: 'operation_failed', control: 'amount'}));
    assert.deepEqual(evidence, {...healthy, command: 'failed'});
    assert.equal(classifyLayer(evidence), 'unknown');
    state.clickFails = false;
    await field.tap(context());
    assert.equal((await probe(amount)).evidence.command, 'none');

    // A lookup that failed before the operation's failure.
    state.lookupFails = true;
    await assert.rejects(driver.observeTestId('amount', context()));
    state.lookupFails = false;
    assert.equal((await probe(amount)).evidence.lookupBefore, 'failed');

    // The agent is gone: nothing behind it is asked.
    state.agent = false;
    ({evidence, asked} = await probe(amount));
    assert.deepEqual(evidence, {...healthy, agent: 'unreachable', command: 'failed', lookupBefore: 'failed', control: 'unread', snapshot: 'unread'}, 'the failed lookup is still the last command');
    assert.ok(asked.every(r => r.path.endsWith('/status')));
    assert.equal(classifyLayer(evidence), 'automation');
    // The app's process is asked of the device, not of the agent: a
    // suspended app is the app's even while the agent does not answer.
    state.process = 'state T';
    let reads;
    ({evidence, reads} = await probe(amount));
    assert.equal(evidence.appProcess, 'stopped'); assert.equal(classifyLayer(evidence), 'app');
    assert.equal(reads[0][3], `'p=$(pidof -s dev.ninelives.fixture) || { echo gone; exit 0; }; s=$(cat "/proc/$p/stat" 2>/dev/null) || exit 0; s=\${s##*) }; echo "state \${s%% *}"'`, 'the package\'s own process, its state letter only');
    // No process and no agent: the device itself may be gone.
    state.process = 'gone';
    ({evidence} = await probe(amount));
    assert.equal(evidence.appProcess, 'gone'); assert.equal(classifyLayer(evidence), 'automation');
    state.agent = true;
    // The agent answers and the app has no process: the app ended.
    ({evidence} = await probe(amount));
    assert.equal(evidence.appProcess, 'gone'); assert.equal(classifyLayer(evidence), 'app');
    // What a running process's main thread does is not read on Android, and
    // an answer that is not a state letter is not read as one.
    for (const answer of ['state S', 'state R', 'state D', 'state', '', 'private']) {
      state.process = answer;
      assert.equal((await probe(amount)).evidence.appProcess, 'unread', answer);
    }
    state.process = 'state S';

    // Nothing here acted on the app: one tap failed and one tap passed above.
    assert.equal(requests.filter(r => /\/(click|value|clear|actions|back)$/.test(r.path)).length, 2);
    await driver.close();
    assert.equal(await driver.probe(amount, context()), undefined, 'a closed driver has no session to probe');
  }));

test('iOS probe: read-only, asks WebDriverAgent directly, and tells a renamed control from one the OS tree lost', async () => {
  const cp = require('node:child_process');
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), '9l-layer-ios-'));
  const original = {execFile: cp.execFile, spawn: cp.spawn, fetch: global.fetch, socket: global.WebSocket, kill: process.kill,
    platform: Object.getOwnPropertyDescriptor(process, 'platform'), scratch: process.env.NINELIVES_TARGET_SCRATCH_DIR};
  const udid = '12345678-1234-1234-1234-123456789abc', runtimeId = 'com.apple.CoreSimulator.SimRuntime.iOS-18-5', deviceType = 'com.apple.CoreSimulator.SimDeviceType.iPhone-16';
  const requests = [], commands = [];
  // One second of `sample`, as the host prints it: a main thread waiting in
  // its run loop, one that never left a lock, and one that ran throughout.
  const sampled = (total, tree) => `Analysis of sampling Runner (pid 4242) every 1 millisecond\n\nCall graph:\n    ${total} Thread_101   DispatchQueue_1: com.apple.main-thread  (serial)\n${tree}\n    ${total} Thread_102\n    + ${total} start_wqthread  (in libsystem_pthread.dylib) + 8  [0x1042b5a60]\n\nTotal number in stack (recursive counted multiple, when >=5):\n`;
  const top = total => `    + ${total} start  (in dyld) + 6652  [0x104345d7c]\n    +   ${total} UIApplicationMain  (in UIKitCore) + 124  [0x1c543f4d4]\n    +     ${total} _CFRunLoopRunSpecificWithOptions  (in CoreFoundation) + 496  [0x1c01df4d4]`;
  const samples = {
    running: sampled(800, `${top(800)}\n    +       700 __CFRunLoopRun  (in CoreFoundation) + 1100  [0x1c01e4674]\n    +       ! 700 __CFRunLoopServiceMachPort  (in CoreFoundation) + 156  [0x1c01e54a4]\n    +       !   700 mach_msg2_trap  (in libsystem_kernel.dylib) + 8  [0x104244b5c]\n    +       100 __CFRunLoopRun  (in CoreFoundation) + 1768  [0x1c01e4910]\n    +         100 private::Screen::build()  (in Runner.debug.dylib) + 32  [0x109878be0]`),
    blocked: sampled(760, `${top(760)}\n    +       760 __CFRunLoopRun  (in CoreFoundation) + 1768  [0x1c01e4910]\n    +         760 private::Keyboard::show()  (in Runner.debug.dylib) + 32  [0x109878be0]\n    +           760 _os_unfair_lock_lock_slow  (in libsystem_platform.dylib) + 176  [0x1042e1b3c]\n    +             760 __ulock_wait2  (in libsystem_kernel.dylib) + 8  [0x10424a9a8]`),
    busy: sampled(780, `${top(780)}\n    +       780 __CFRunLoopRun  (in CoreFoundation) + 1768  [0x1c01e4910]\n    +         400 private::Screen::layout()  (in Runner.debug.dylib) + 32  [0x109878be0]\n    +         380 private::Screen::paint()  (in Runner.debug.dylib) + 64  [0x109878c00]`),
  };
  const jobs = pid => `PID\tStatus\tLabel\n-\t0\tcom.apple.springboard.services\n61\t0\tcom.apple.SpringBoard\n77\t0\tUIKitApplication:dev.ninelives.fixture.widget[a1b2][rb-legacy]\n${pid}\t0\tUIKitApplication:dev.ninelives.fixture[c3d4][rb-legacy]`;
  const state = {matches: 1, labelled: 0, there: [], agent: true, server: true, source: 200, lookupFails: false, clickFails: false, log: '', executable: 'Runner',
    jobs: jobs(4242), ps: 'Ss', sample: samples.running};
  const field = {type: 'XCUIElementTypeTextField', rect: {x: 24, y: 310, width: 345, height: 48}};
  const service = vmService({dump: 'SemanticsNode#0\n └─SemanticsNode#5\n     flags: isTextField, isObscured\n     identifier: "password"'});
  let owned, installedApp, driver;
  try {
    Object.defineProperty(process, 'platform', {value: 'darwin'});
    process.env.NINELIVES_TARGET_SCRATCH_DIR = dir;
    for (const [name, version] of [['appium', iosVersions.appium], ['appium-xcuitest-driver', iosVersions.xcuitest]]) {
      fs.mkdirSync(path.join(dir, 'node_modules', name), {recursive: true});
      fs.writeFileSync(path.join(dir, 'node_modules', name, 'package.json'), JSON.stringify({version}));
    }
    const source = path.join(dir, 'Fixture.app'); fs.mkdirSync(source);
    fs.writeFileSync(path.join(source, 'Info.plist'), 'fixture'); fs.writeFileSync(path.join(source, 'Fixture'), 'main', {mode: 0o755});
    cp.execFile = (file, args, options, callback) => {
      commands.push(args);
      let output = '';
      const fails = message => { queueMicrotask(() => callback(new Error(message))); return new EventEmitter(); };
      if (file === '/bin/ps') { if (state.ps === undefined) return fails('no such process'); output = state.ps; }
      else if (file === '/usr/bin/sample') { if (state.sample === undefined) return fails('sample failed'); fs.writeFileSync(args[args.indexOf('-file') + 1], state.sample); }
      else if (args[1] === 'spawn' && args[3] === 'launchctl') { if (state.jobs === undefined) return fails('device gone'); output = state.jobs; }
      else if (file.endsWith('PlistBuddy')) output = ({CFBundleIdentifier: 'dev.ninelives.fixture', DTPlatformName: 'iphonesimulator', CFBundleShortVersionString: '1.0', CFBundleVersion: '1', CFBundleExecutable: state.executable})[args[1].slice(7)];
      else if (file.endsWith('xcodebuild')) output = 'Xcode 16.4\nBuild version synthetic';
      else if (args[1] === 'list' && args[2] === 'runtimes') output = JSON.stringify({runtimes: [{identifier: runtimeId, isAvailable: true, version: '18.5'}]});
      else if (args[1] === 'create') { owned = {name: args[2], udid, deviceTypeIdentifier: deviceType, state: 'Shutdown'}; output = udid; }
      else if (args[1] === 'list' && args[2] === 'devices') output = JSON.stringify({devices: {[runtimeId]: owned ? [owned] : []}});
      else if (args[1] === 'delete') owned = undefined;
      else if (args[1] === 'boot') owned.state = 'Booted';
      else if (args[1] === 'getenv') output = 'arm64';
      else if (args[1] === 'spawn' && args[3] === 'log') output = state.log;
      else if (args[1] === 'spawn') throw Error('unexpected spawn');
      else if (args[1] === 'install') {
        installedApp = path.join(dir, 'container', 'Fixture.app');
        fs.rmSync(installedApp, {recursive: true, force: true}); fs.cpSync(args[3], installedApp, {recursive: true});
      }
      else if (args[1] === 'get_app_container') output = installedApp;
      queueMicrotask(() => callback(null, output));
      return new EventEmitter();
    };
    cp.spawn = () => Object.assign(new EventEmitter(), {pid: 2147483647, exitCode: null, signalCode: null});
    process.kill = () => { throw Object.assign(Error('no such group'), {code: 'ESRCH'}); };
    let serverPort = 0, agentPort = 0;
    global.fetch = async (input, init = {}) => {
      const url = new URL(String(input)), body = init.body ? JSON.parse(init.body) : undefined;
      requests.push({port: Number(url.port), path: url.pathname, method: init.method ?? 'GET', body});
      const answer = (value, status = 200) => new Response(JSON.stringify({value}), {status});
      if (url.pathname.endsWith('/status')) {
        if (serverPort && Number(url.port) !== serverPort) { if (!state.agent) throw new TypeError('fetch failed'); return answer({ready: true}); }
        if (!state.server) throw new TypeError('fetch failed');
        return answer({ready: true});
      }
      if (url.pathname.endsWith('/session')) {
        serverPort = Number(url.port); agentPort = body.capabilities.alwaysMatch['appium:wdaLocalPort'];
        return answer({sessionId: 'session-1', capabilities: {udid, platformName: 'iOS'}});
      }
      if (url.pathname.endsWith('/window/rect')) return answer({x: 0, y: 0, width: 390, height: 844});
      if (url.pathname.endsWith('/source')) return state.source === 200 ? answer('<XCUIElementTypeApplication label="private"/>') : answer({error: 'stale element reference', message: 'private'}, state.source);
      if (url.pathname.endsWith('/elements')) {
        if (state.lookupFails) return answer({error: 'unknown error', message: 'private'}, 500);
        const found = (n, shape, prefix) => answer(Array.from({length: n}, (_, i) => ({[elementKey]: `${prefix}-${i}`, ...shape})));
        if (body.using === '-ios class chain') return answer([]);
        if (/^name == "[a-z.]+" AND label != "[a-z.]+"$/.test(body.value)) return found(state.matches, field, 'element');
        if (/^name == "[a-z.]+"$/.test(body.value)) return found(state.labelled, {type: 'XCUIElementTypeStaticText', rect: field.rect}, 'label');
        assert.equal(body.value, 'rect.x == 24 AND rect.y == 310 AND rect.width == 345 AND rect.height == 48');
        return answer(state.there.map((shape, i) => ({[elementKey]: `there-${i}`, ...shape})));
      }
      if (url.pathname.endsWith('/attribute/hittable')) return answer('true');
      if (url.pathname.endsWith('/alert/text')) return answer({error: 'no such alert', message: 'none'}, 404);
      if (url.pathname.endsWith('/click') && state.clickFails) return answer({error: 'unknown error', message: 'private'}, 500);
      return answer(null);
    };
    global.WebSocket = service.Socket;
    delete require.cache[require.resolve('../dist/ios')];
    const {iosTargetDriver, iosAppDigest} = require('../dist/ios');
    const options = {appId: 'finance', app: source, appSHA256: iosAppDigest(source), bundleId: 'dev.ninelives.fixture', runtime: runtimeId, deviceType, toolsRoot: dir};
    assert.throws(() => iosTargetDriver({...options, appTree: 'react-native'}), /invalid_options/);
    // A process name that cannot be put in a log predicate rejects the app before any device exists.
    state.executable = 'Run"ner'; driver = iosTargetDriver({...options, appTree: 'flutter'});
    await assert.rejects(driver.open(context()), e => e.record?.phase === 'artifact');
    await driver.close(); assert.equal(commands.some(args => args[1] === 'create'), false);
    state.executable = 'Runner';

    driver = iosTargetDriver({...options, appTree: 'flutter'});
    const password = {operation: 'fill', reason: 'operation_failed', control: 'password'};
    assert.equal(await driver.probe(password, context()), undefined, 'no session, nothing to probe');
    await driver.open(context());
    // While the session started, the Simulator's own SpringBoard was sampled
    // once, so the host has the runtime's symbols before a probe needs them.
    const warmed = commands.filter(args => args.includes('-mayDie'));
    assert.deepEqual(warmed.map(args => args.slice(0, 5)), [['61', '1', '1', '-mayDie', '-file']], 'SpringBoard, never the app');
    for (let i = 0; i < 100 && fs.existsSync(warmed[0][5]); i++) await new Promise(done => setTimeout(done, 10));
    assert.equal(fs.existsSync(warmed[0][5]), false, 'the warm-up sample is removed unread');
    const settings = requests.find(r => r.path.endsWith('/session')).body.capabilities.alwaysMatch;
    assert.equal(settings['appium:settings[shouldUseCompactResponses]'], false);
    assert.equal(settings['appium:settings[elementResponseAttributes]'], 'type,rect', 'type and rectangle only: no label, no value');
    const probe = async failure => {
      const from = requests.length, fromCommands = commands.length;
      const evidence = await driver.probe(failure, context());
      // Every probe reads the app's process on the host; `ran` is the rest.
      const all = commands.slice(fromCommands), reads = all.filter(args => args[3] === 'launchctl' || args[0] === '-o' || args.includes('-mayDie'));
      return {evidence, asked: requests.slice(from), ran: all.filter(args => !reads.includes(args)), reads};
    };
    const healthy = {server: 'alive', agent: 'alive', command: 'none', lookupBefore: 'ok', control: 'present', twin: 'unread', snapshot: 'ok', appTree: 'unread', appProcess: 'running'};

    let {evidence, asked, ran} = await probe({operation: 'hide-keyboard', reason: 'operation_failed'});
    assert.deepEqual(evidence, {...healthy, lookupBefore: 'none', control: 'none'});
    const [handle] = await driver.observeTestId('password', context());
    ({evidence, asked, ran} = await probe(password));
    assert.deepEqual(evidence, healthy);
    assert.ok(asked.some(r => r.path === '/status' && r.port === agentPort), 'WebDriverAgent is asked on its own port');
    assert.ok(asked.some(r => r.path.endsWith('/status') && r.port === serverPort));
    assert.deepEqual([...new Set(asked.map(r => `${r.method} ${r.path.split('/').pop()}`))].sort(), ['GET source', 'GET status', 'POST elements'], 'lookups, status and one snapshot only');
    assert.equal(ran.length, 0, 'the app tree is not read for a control that is there');
    assert.ok(!JSON.stringify(evidence).includes('private'));

    // The control is gone from the OS tree. No service address in the log: unavailable.
    state.matches = 0;
    ({evidence, ran} = await probe(password));
    assert.deepEqual(evidence, {...healthy, control: 'absent', twin: 'none', appTree: 'unavailable'});
    const read = ran.find(args => args[1] === 'spawn');
    assert.deepEqual(read.slice(0, 5), ['simctl', 'spawn', udid, 'log', 'show']);
    assert.equal(read.at(-1), 'process == "Runner" AND eventMessage CONTAINS "Dart VM service is listening on"', 'only this app, only that line');
    assert.match(read[read.indexOf('--last') + 1], /^[1-9][0-9]{0,2}m$/);
    // The issue's case: the field is where it was with another type, and the
    // app still declares the identifier. The OS tree lost it.
    state.log = '2026-12-11 16:00:00.000 Df Runner[1:2] flutter: The Dart VM service is listening on http://127.0.0.1:50123/Ab9_=/';
    state.there = [{type: 'XCUIElementTypeSecureTextField', rect: field.rect}];
    ({evidence} = await probe(password));
    assert.deepEqual(evidence, {...healthy, control: 'absent', twin: 'other-type', appTree: 'present'});
    assert.equal(classifyLayer(evidence), 'app-accessibility');
    assert.equal(service.calls.find(call => call.url).url, 'ws://127.0.0.1:50123/Ab9_=/ws');
    // The app does not declare it either: something else is at that place.
    ({evidence} = await probe({...password, control: 'username'}));
    assert.deepEqual([evidence.control, evidence.twin, evidence.appTree], ['absent', 'none', 'absent'], 'never seen, so no last place');
    assert.equal(classifyLayer(evidence), 'app');
    state.there = [{type: 'XCUIElementTypeOther', rect: field.rect}, field];
    assert.equal((await probe(password)).evidence.twin, 'same-type');
    // An identifier that only matches a label: the test names a label. The app tree is not read.
    state.labelled = 1;
    ({evidence, ran} = await probe(password));
    assert.deepEqual(evidence, {...healthy, control: 'absent', twin: 'label'});
    assert.equal(ran.length, 0); assert.equal(classifyLayer(evidence), 'test');
    state.labelled = 0;

    // The issue's other symptom: the tree cannot be snapshotted.
    state.source = 500;
    ({evidence} = await probe(password));
    assert.equal(evidence.snapshot, 'failed'); assert.equal(classifyLayer(evidence), 'automation');
    state.source = 200; state.lookupFails = true;
    ({evidence} = await probe(password));
    assert.deepEqual([evidence.control, evidence.twin, evidence.appTree, evidence.lookupBefore], ['failed', 'unread', 'unread', 'ok']);
    state.lookupFails = false; state.matches = 2;
    assert.equal((await probe(password)).evidence.control, 'ambiguous');
    state.matches = 1;

    // A command that failed although the control is there.
    state.clickFails = true;
    await assert.rejects(handle.tap(context()), /transport_or_driver_failed/);
    ({evidence} = await probe({...password, operation: 'tap'}));
    assert.deepEqual(evidence, {...healthy, command: 'failed'});
    state.clickFails = false; await handle.tap(context());
    assert.equal((await probe(password)).evidence.command, 'none');

    // WebDriverAgent is gone while the server still answers; then the server.
    state.agent = false;
    let reads;
    ({evidence, asked, reads} = await probe(password));
    assert.deepEqual(evidence, {...healthy, agent: 'unreachable', control: 'unread', snapshot: 'unread'});
    assert.ok(asked.every(r => r.path.endsWith('/status')), 'nothing is asked through an agent that does not answer');
    assert.equal(classifyLayer(evidence), 'automation');
    // The app's process is read on the host, beside the agent: launchd's job
    // for this bundle identifier and no longer one, its state, one sample.
    const sampleFile = reads[2][reads[2].indexOf('-file') + 1];
    assert.deepEqual(reads, [['simctl', 'spawn', udid, 'launchctl', 'list'], ['-o', 'stat=', '-p', '4242'], ['4242', '1', '1', '-mayDie', '-file', sampleFile]]);
    assert.equal(fs.existsSync(sampleFile), false, 'the sample is removed once read');
    // The issue's own case: the app's main thread never left a lock, so
    // WebDriverAgent, waiting for the app's tree, answers nothing either.
    state.sample = samples.blocked;
    ({evidence} = await probe(password));
    assert.deepEqual(evidence, {...healthy, agent: 'unreachable', control: 'unread', snapshot: 'unread', appProcess: 'blocked'});
    assert.equal(classifyLayer(evidence), 'app');
    assert.ok(!JSON.stringify(evidence).includes('private'));
    // A main thread that ran the whole second decides nothing.
    state.sample = samples.busy;
    ({evidence} = await probe(password));
    assert.equal(evidence.appProcess, 'busy'); assert.equal(classifyLayer(evidence), 'unknown');
    // A suspended process is not sampled: its threads stand wherever they were.
    state.ps = 'Ts';
    ({evidence, reads} = await probe(password));
    assert.equal(evidence.appProcess, 'stopped'); assert.equal(classifyLayer(evidence), 'app');
    assert.equal(reads.length, 2);
    // No job with a process for the app; without the agent the device may be gone.
    for (const listed of [jobs('-'), 'PID\tStatus\tLabel\n77\t0\tUIKitApplication:dev.ninelives.fixture.widget[a1b2][rb-legacy]']) {
      state.jobs = listed;
      ({evidence, reads} = await probe(password));
      assert.equal(evidence.appProcess, 'gone'); assert.equal(classifyLayer(evidence), 'automation');
      assert.equal(reads.length, 1, 'no process, nothing to sample');
    }
    state.agent = true;
    ({evidence} = await probe(password));
    assert.equal(evidence.appProcess, 'gone'); assert.equal(classifyLayer(evidence), 'app');
    // A read that fails, or a sample that says nothing, stays unread.
    state.ps = 'Ss';
    for (const broken of [{jobs: undefined}, {jobs: ''}, {ps: undefined}, {sample: undefined}, {sample: 'private text'}, {sample: sampled(40, top(40))}]) {
      Object.assign(state, {jobs: jobs(4242), ps: 'Ss', sample: samples.running}, broken);
      ({evidence} = await probe(password));
      assert.deepEqual(evidence, {...healthy, appProcess: 'unread'}, JSON.stringify(Object.keys(broken)));
    }
    Object.assign(state, {jobs: jobs(4242), ps: 'Ss', sample: samples.running});
    state.server = false;
    ({evidence} = await probe(password));
    assert.deepEqual([evidence.server, evidence.agent, evidence.control], ['unreachable', 'alive', 'unread']);
    state.server = true;

    // A probe past its bound ends with what it has read.
    const late = await driver.probe(password, context(0));
    assert.ok(late === undefined || validTargetLayerEvidence(late));
    // One tap failed and one passed above: the probes sent no action.
    assert.equal(requests.filter(r => /\/(click|value|clear|actions)$/.test(r.path)).length, 2);
    await driver.close();
    assert.equal(await driver.probe(password, context()), undefined, 'a closed driver has no session to probe');
  } finally {
    await driver?.close().catch(() => {});
    cp.execFile = original.execFile; cp.spawn = original.spawn; global.fetch = original.fetch; global.WebSocket = original.socket; process.kill = original.kill;
    Object.defineProperty(process, 'platform', original.platform);
    if (original.scratch === undefined) delete process.env.NINELIVES_TARGET_SCRATCH_DIR; else process.env.NINELIVES_TARGET_SCRATCH_DIR = original.scratch;
    delete require.cache[require.resolve('../dist/ios')]; fs.rmSync(dir, {recursive: true, force: true});
  }
});

test('Android diagnostics preserve a failed command when the control is present', () =>
  withAndroidProbe(async ({driver, state, amount}) => {
    const [field] = await driver.observeTestId('amount', context());
    state.clickFails = true;
    await assert.rejects(field.tap(context()), /driver_command_failed_unknown_error/);
    const failed = {...amount, operation: 'tap', reason: 'operation_failed'};
    const diagnostic = await driver.diagnose({...failed, elapsedMs: 30}, context());
    assert.equal(diagnostic.viewportWidth, 800);
    const evidence = await driver.probe(failed, context());
    assert.equal(evidence.command, 'failed');
    assert.equal(classifyLayer(evidence), 'unknown');
  }, true));

test('Android close waits for the Flutter forward to be removed during a read', {timeout: 5000}, () =>
  withAndroidProbe(async ({driver, state, commands, amount}) => {
    state.matches = 0;
    state.logcat = 'The Dart VM service is listening on http://127.0.0.1:38211/';
    let closing, finished = false, removed = false;
    const service = vmService({dump: ''});
    global.WebSocket = class extends service.Socket {
      send(data) {
        closing ??= driver.close().then(() => { finished = true; });
        super.send(data);
      }
    };
    state.remove = (signal, callback) => {
      setImmediate(() => {
        removed = !signal.aborted && !finished;
        callback(null, '');
      });
    };
    await driver.probe(amount, context());
    await closing;
    assert.ok(finished, 'driver closed during the VM read');
    assert.deepEqual(commands.filter(c => c[0] === 'forward' && c[1] === '--remove'), [['forward', '--remove', 'tcp:40123']]);
    assert.ok(removed, 'removal used an independent signal and finished before close');
  }));

test('late native probe evidence is rejected even before the abort timer runs', async t => {
  const {test: base} = require('@playwright/test');
  const {TargetApp, targetCapabilities} = require('../dist/targets');
  const {targetVersion} = require('../dist/protocol');
  const attachments = [];
  t.mock.method(base, 'step', (_, body) => body());
  t.mock.method(base, 'info', () => ({attach: async name => attachments.push(name)}));
  let now = Date.now();
  t.mock.method(Date, 'now', () => now);
  for (const late of [false, true]) {
    const driver = {version: targetVersion, kind: 'android', appId: 'native', capabilities: targetCapabilities,
      open: async () => { throw new Error('failed'); }, close: async () => {},
      probe: async (_, c) => {
        if (late) now = c.deadlineMs;
        return cases.classified[0].evidence;
      }};
    const app = new TargetApp(driver, driver, {deadlineMs: now + 30000});
    try { await assert.rejects(app.open(), /operation_failed/); } finally { await app.close(); }
    assert.deepEqual(attachments, ['9l.target-layer']);
  }
});

test('Android close retries failed Flutter cleanup only for its own mapping', {timeout: 5000}, () =>
  withAndroidProbe(async ({driver, state, amount}) => {
    state.logcat = 'The Dart VM service is listening on http://127.0.0.1:38211/';
    state.matches = 0;
    const silent = vmService({silent: true});
    const reading = new Promise(resolve => {
      global.WebSocket = class extends silent.Socket {
        send(data) { super.send(data); resolve(); }
      };
    });
    const pending = driver.probe(amount, context(2000));
    await Promise.race([reading, pending.then(() => assert.fail('Flutter read did not start'))]);
    const removals = [];
    state.remove = (signal, callback, local) => {
      removals.push([local, signal.aborted]);
      setImmediate(() => callback(removals.length === 1 ? new Error('adb failed') : null, ''));
    };
    await driver.close();
    assert.deepEqual(removals, [['tcp:40123', false], ['tcp:40123', false]]);
    assert.deepEqual(silent.calls.at(-1), {closed: true});
    await pending;
  }));
