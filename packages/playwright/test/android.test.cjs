const {test} = require('node:test');
const assert = require('node:assert/strict');

// An owned emulator's configuration that has finished changing. Open waits
// for it before the launch; the host's own AVDs never decide a test.
const configurationReplies = [];
const settledConfiguration = '  mGlobalConfiguration={1.0 310mcc260mnc [en_US] port finger winConfig={ mRotation=ROTATION_0} as.3 s.9 fontWeightAdjustment=0}\n9l-overlay';
process.env.ANDROID_AVD_HOME = require('node:path').join(require('node:os').tmpdir(), '9l-no-avd-home');
// Settling is exercised in android-device.test.cjs; driver tests only need a settled read.
Object.assign(require('../dist/android').launchSettle, {quietMs: 0, pollMs: 1});
const {validAndroidRuntime, androidVersions} = require('../dist/android-runtime');

test('native metadata rejects unknown fields, content, missing identity and unsupported versions', () => {
  const runtime = {appPackage:'dev.ninelives.fixture',apkSHA256:'a'.repeat(64),api:'35',release:'15',abi:'arm64-v8a',emulator:'36.4.9',...androidVersions,worker:'b'.repeat(64),display:'4619827259835644672',displayWidth:'1080',displayHeight:'2340',density:'420',posture:'flat',versionCode:'28',versionName:'1.4.0',signer:'d'.repeat(64)};
  assert.equal(validAndroidRuntime(runtime), true);
  const {appium, uiautomator2, ...base} = runtime;
  const agent = {...base, deviceProtocol:'9l.device/1', agentSHA256:'e'.repeat(64)};
  assert.equal(validAndroidRuntime(agent), true);
  for (const change of [{appium}, {uiautomator2}, {deviceProtocol:null}, {deviceProtocol:'9l.device/2'},
    {agentSHA256:'bad'}, {agentSHA256:undefined}, {device:'physical', deviceHash:'d'.repeat(64)}]) {
    assert.equal(validAndroidRuntime({...agent, ...change}), false);
  }
  const {emulator, ...other} = agent;
  assert.equal(validAndroidRuntime({...other, device:'physical', deviceHash:'d'.repeat(64)}), false);
  for (const key of Object.keys(runtime)) {
    assert.equal(validAndroidRuntime({...runtime,[key]:'synthetic page content'}),false,key);
    const missing = {...runtime};delete missing[key];
    assert.equal(validAndroidRuntime(missing),false,key);
  }
  assert.equal(validAndroidRuntime({...runtime,screen:'synthetic'}),false);
  assert.equal(validAndroidRuntime({...runtime,appium:'3.8.1'}),false);
  assert.equal(validAndroidRuntime({...runtime,uiautomator2:'8.7.1'}),false);
  assert.equal(validAndroidRuntime(null),false);
  assert.equal(validAndroidRuntime({...runtime,display:'unknown',displayWidth:'0',displayHeight:'0',density:'0',posture:'unknown'}),true);
  assert.equal(validAndroidRuntime({...runtime,posture:'half-opened'}),true);
  assert.equal(validAndroidRuntime({...runtime,display:'Built-in Screen'}),false);
  assert.equal(validAndroidRuntime({...runtime,posture:"DeviceState{name='OPENED'}"}),false);
  assert.equal(validAndroidRuntime({...runtime,versionCode:'unknown',versionName:'unknown',signer:'unknown'}),true);
  assert.equal(validAndroidRuntime({...runtime,versionName:'1.4.0 (debug build for user@host)'}),false);
  assert.equal(validAndroidRuntime({...runtime,signer:'CN=9l Synthetic Fixture'}),false);
});

test('physical metadata is distinct from emulator identity and excludes raw serials', () => {
  const runtime = {appPackage:'dev.ninelives.fixture',apkSHA256:'a'.repeat(64),api:'37',release:'17',abi:'arm64-v8a',device:'physical',deviceHash:'c'.repeat(64),...androidVersions,worker:'b'.repeat(64),display:'4619827259835644672',displayWidth:'1812',displayHeight:'2176',density:'374',posture:'opened',versionCode:'29',versionName:'1.4.0',signer:'unknown'};
  assert.equal(validAndroidRuntime(runtime), true);
  for (const key of Object.keys(runtime)) {
    const missing = {...runtime}; delete missing[key];
    assert.equal(validAndroidRuntime(missing), false, key);
  }
  for (const extra of [{emulator:'36.4.9'},{serial:'private'},{device:'emulator'},{deviceHash:'private'}]) {
    assert.equal(validAndroidRuntime({...runtime,...extra}), false);
  }
});

test('attached phone verifies the build, preserves app data and restores owned automation on close and cancellation', async () => {
  const cp = require('node:child_process');
  const {EventEmitter} = require('node:events');
  const fs = require('node:fs/promises');
  const path = require('node:path');
  const os = require('node:os');
  const {randomUUID} = require('node:crypto');
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), '9l-phone-test-'));
  const original = {execFile: cp.execFile, spawn: cp.spawn, fetch: global.fetch, scratch:process.env.NINELIVES_TARGET_SCRATCH_DIR, tmpdir:process.env.TMPDIR};
  const commands = [], requests = [];
  let installedHash = 'a'.repeat(64), elements = 1, holdClick = false, physicalQemu = '';
  const policies = new Map([['hidden_api_policy_pre_p_apps','null'],['hidden_api_policy_p_apps','2'],['hidden_api_policy','0']]);
  const initialPolicies = [...policies];
  let mockPermission = 'deny', mockStore = 'original synthetic helper index', backup;
  const serial = `test-${randomUUID()}`;
  let driver;
  try {
    for (const [name, version] of Object.entries({appium:androidVersions.appium,'appium-uiautomator2-driver':androidVersions.uiautomator2})) {
      await fs.mkdir(path.join(dir,'node_modules',name),{recursive:true});
      await fs.writeFile(path.join(dir,'node_modules',name,'package.json'), JSON.stringify({version}));
    }
    process.env.NINELIVES_TARGET_SCRATCH_DIR = dir;
    process.env.TMPDIR = path.join(dir,'tmp-a');
    await fs.mkdir(process.env.TMPDIR);
    cp.execFile = (file,args,options,callback) => {
      commands.push(args);
      const command = args.slice(2);
      let result = '';
      if (command[0] === 'get-state') result = 'device';
      else if (command[1] === 'getprop') result = ({'ro.kernel.qemu':physicalQemu,'ro.build.version.sdk':'37','ro.build.version.release':'17','ro.product.cpu.abi':'arm64-v8a'})[command[2]];
      else if (command[1] === 'pm' && command[2] === 'path') result = command[3] === 'io.appium.settings' ? '' : 'package:/data/app/test/base.apk';
      else if (command[1] === 'sh' && command[3].includes('pm path io.appium.settings')) result = 'present';
      else if (command[1] === 'sh' && command[3].includes('echo present')) { backup = mockStore; result = 'present'; }
      else if (command[1] === 'sh' && command[3].includes('cp /data/local/tmp/9l-')) { mockStore = backup; backup = undefined; }
      else if (command[1] === 'appops') {
        if (command[2] === 'get') result = `MOCK_LOCATION: ${mockPermission}`;
        else mockPermission = command[5];
      }
      else if (command[1] === 'sha256sum') result = `${installedHash}  /data/app/test/base.apk`;
      else if (command[1] === 'settings') {
        const [, , op, , key, value] = command;
        if (op === 'get') result = policies.get(key);
        else policies.set(key, op === 'delete' ? 'null' : value);
      }
      queueMicrotask(() => callback(null,result));
      return new EventEmitter();
    };
    cp.spawn = () => {
      const child = new EventEmitter(); child.pid = 123; child.exitCode = null; child.signalCode = null;
      child.kill = signal => {child.signalCode = signal; queueMicrotask(() => child.emit('exit')); return true;};
      return child;
    };
    global.fetch = async (input, init) => {
      const url = String(input), body = init.body ? JSON.parse(init.body) : undefined;
      requests.push({url,body});
      if (url.endsWith('/click') && holdClick) return new Promise((resolve,reject) => {
        init.signal.addEventListener('abort', () => reject(new Error('aborted')), {once:true});
      });
      let value = null;
      if (url.endsWith('/status')) value = {ready:true};
      else if (url.endsWith('/session')) {
        for (const key of policies.keys()) policies.set(key,'1');
        mockPermission = 'allow'; mockStore = 'automation helper index';
        value = {sessionId:'owned-session',capabilities:{'appium:udid':serial}};
      } else if (url.endsWith('/elements')) value = Array.from({length:elements},(_,i)=>({'element-6066-11e4-a52e-4f735466cecf':`ref-${i}`}));
      else if (url.endsWith('/displayed')) value = true;
      return new Response(JSON.stringify({value}),{status:200});
    };
    const {androidTargetDriver} = require('../dist/android');
    const options = {appId:'phone',sdkRoot:dir,toolsRoot:dir,deviceSerial:serial,apkSHA256:'a'.repeat(64),appPackage:'dev.ninelives.fixture',activity:'.MainActivity',controls:{projects:{accessibilityIdSuffix:', Projects',className:'android.view.View'}}};
    const context = () => ({signal:new AbortController().signal,deadlineMs:Date.now()+30000});
    driver = androidTargetDriver(options);
    await assert.rejects(driver.reset(context()), /reset_unsupported/);
    assert.equal(commands.length,0);
    await driver.open(context());
    assert.equal(validAndroidRuntime(driver.runtime()),true);
    assert.equal(driver.runtime().device,'physical');
    const caps = requests.find(r=>r.url.endsWith('/session')).body.capabilities.alwaysMatch;
    for (const k of ['fullReset','forceAppLaunch','shouldTerminateApp','autoGrantPermissions']) assert.equal(caps[`appium:${k}`],false,k);
    assert.equal(Object.hasOwn(caps,'appium:hideKeyboard'),false);
    for (const k of ['noReset','dontStopAppOnReset','skipUnlock','skipDeviceInitialization']) assert.equal(caps[`appium:${k}`],true,k);
    process.env.TMPDIR = path.join(dir,'tmp-b');
    await fs.mkdir(process.env.TMPDIR);
    const contender = androidTargetDriver(options);
    await assert.rejects(contender.open(context()), /open_failed_device_attach/);
    await contender.close();
    const [handle] = await driver.observeTestId('projects',context());
    assert.equal(await handle.visible(context()), true);
    assert.match(requests.find(r=>r.url.endsWith('/elements')).body.value,/packageName\("dev.ninelives.fixture"\).*descriptionMatches/);
    elements = 2;
    await assert.rejects(handle.tap(context()), /ambiguous_resource_id/);
    assert.equal(requests.filter(r=>r.url.endsWith('/click')).length,0);
    elements = 1;
    await handle.tap(context());
    holdClick = true;
    const pending = assert.rejects(handle.tap(context()),/transport_failed/);
    await new Promise(resolve=>setImmediate(resolve));
    await driver.close();
    await pending;
    // The helper is stopped, never the app. No installation/clear commands.
    assert(commands.some(a=>a.includes('force-stop')&&a.includes('io.appium.uiautomator2.server')));
    assert(!commands.some(a=>a.includes('install')||a.includes('clear')||(a.includes('force-stop')&&a.includes(options.appPackage))));
    assert.deepEqual([...policies],initialPolicies);
    assert.equal(mockPermission,'deny');
    assert.equal(mockStore,'original synthetic helper index');
    assert.equal(backup,undefined);
    for (const [hash,qemu,reason] of [['b'.repeat(64),'',/build-digest/],['a'.repeat(64),'1',/open_failed_device_attach/]]) {
      installedHash=hash; physicalQemu=qemu;
      const before=requests.filter(r=>r.url.endsWith('/session')).length;
      const bad=androidTargetDriver(options);
      await assert.rejects(bad.open(context()),reason);
      await bad.close();
      assert.equal(requests.filter(r=>r.url.endsWith('/session')).length,before);
    }
  } finally {
    await driver?.close();
    cp.execFile=original.execFile;cp.spawn=original.spawn;global.fetch=original.fetch;
    if(original.scratch===undefined) delete process.env.NINELIVES_TARGET_SCRATCH_DIR;
    else process.env.NINELIVES_TARGET_SCRATCH_DIR=original.scratch;
    if(original.tmpdir===undefined) delete process.env.TMPDIR;
    else process.env.TMPDIR=original.tmpdir;
    await fs.rm(dir,{recursive:true,force:true});
  }
});

// A locked phone, state a previous test left behind, and a declared Back
// recovery are classified before any application operation. The driver only
// reads device state; the one mutation is the declared Back press.
test('attached phone classifies a locked device and leaked state as setup, never as an application failure', async () => {
  const cp = require('node:child_process');
  const {EventEmitter} = require('node:events');
  const fs = require('node:fs/promises');
  const path = require('node:path');
  const os = require('node:os');
  const {randomUUID} = require('node:crypto');
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), '9l-phone-setup-'));
  const original = {execFile: cp.execFile, spawn: cp.spawn, fetch: global.fetch, scratch: process.env.NINELIVES_TARGET_SCRATCH_DIR, tmpdir: process.env.TMPDIR};
  const appWindow = '  Window #1 Window{4d5e6f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}:';
  const focus = '  mCurrentFocus=Window{4d5e6f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}';
  const device = {state: 'showing=false\nmInputRestricted=false\nmWakefulness=Awake', windows: [appWindow, focus].join('\n'), ime: 'mInputShown=false'};
  let commands = [], sessions = 0, backPresses = 0, onBack = () => {}, failReads = false, failWindows = false, failBackAfter = Infinity;
  const serial = `test-${randomUUID()}`;
  let opened = [];
  try {
    for (const [name, version] of Object.entries({appium: androidVersions.appium, 'appium-uiautomator2-driver': androidVersions.uiautomator2})) {
      await fs.mkdir(path.join(dir, 'node_modules', name), {recursive: true});
      await fs.writeFile(path.join(dir, 'node_modules', name, 'package.json'), JSON.stringify({version}));
    }
    process.env.NINELIVES_TARGET_SCRATCH_DIR = dir;
    process.env.TMPDIR = dir;
    cp.execFile = (file, args, options, callback) => {
      commands.push(args);
      const command = args.slice(2);
      const script = command[1] === 'sh' ? command[3] : '';
      let result = '';
      if (command[0] === 'get-state') result = 'device';
      else if (command[1] === 'getprop') result = ({'ro.kernel.qemu': '', 'ro.build.version.sdk': '37', 'ro.build.version.release': '17', 'ro.product.cpu.abi': 'arm64-v8a'})[command[2]];
      else if (command[1] === 'pm' && command[2] === 'path') result = 'package:/data/app/test/base.apk';
      else if (script.includes('dumpsys window; dumpsys power')) { if (failReads) { queueMicrotask(() => callback(new Error('device offline'))); return new EventEmitter(); } result = device.state; }
      else if (script.includes('dumpsys window windows')) { if (failWindows) { queueMicrotask(() => callback(new Error('device offline'))); return new EventEmitter(); } result = `${device.windows}\n9l-windows-end`; }
      else if (script.includes('dumpsys input_method')) result = device.ime;
      else if (script.includes('pm path io.appium.settings')) result = 'absent';
      else if (script.includes('echo present')) result = 'absent';
      else if (command[1] === 'input' && command[3] === 'KEYCODE_BACK') { if (backPresses >= failBackAfter) { queueMicrotask(() => callback(new Error('device offline'))); return new EventEmitter(); } backPresses++; onBack(); }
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
    global.fetch = async input => {
      const url = String(input);
      let value = null;
      if (url.endsWith('/status')) value = {ready: true};
      else if (url.endsWith('/session')) { sessions++; value = {sessionId: 'owned-session', capabilities: {'appium:udid': serial}}; }
      else if (url.endsWith('/elements')) value = [{'element-6066-11e4-a52e-4f735466cecf': 'ref-0'}];
      else if (url.endsWith('/displayed')) value = false;
      return new Response(JSON.stringify({value}), {status: 200});
    };
    const {androidTargetDriver, TargetSetupError} = require('../dist/android');
    const base = {appId: 'phone', sdkRoot: dir, toolsRoot: dir, deviceSerial: serial, apkSHA256: 'a'.repeat(64), appPackage: 'dev.ninelives.fixture', activity: '.MainActivity'};
    const context = () => ({signal: new AbortController().signal, deadlineMs: Date.now() + 30000});
    const open = async (options, expectation) => {
      commands = []; sessions = 0; backPresses = 0;
      const driver = androidTargetDriver({...base, ...options});
      opened.push(driver);
      let error;
      try { await driver.open(context()); } catch (e) { error = e; }
      if (expectation === undefined) { assert.equal(error, undefined); return driver; }
      assert(error instanceof TargetSetupError, `expected a setup classification, got ${error?.message}`);
      assert.deepEqual(error.record, expectation);
      await driver.close();
      return driver;
    };
    // Locked before start, or asleep: classified before policies, helpers or a session.
    device.state = 'KeyguardServiceDelegate\n      showing=true occluded=false\n    mInputRestricted=true\nmWakefulness=Awake';
    await open({}, {classification: 'blocked', reason: 'device-locked', stage: 'open'});
    assert.equal(sessions, 0);
    assert(!commands.some(a => a[2] === 'settings' && a[3] === 'put'), 'no policy changed on a locked device');
    device.state = 'showing=false\nmWakefulness=Asleep';
    await open({}, {classification: 'blocked', reason: 'screen-off', stage: 'open'});
    // A phone that cannot be read before the test is unknown, not an open failure.
    failReads = true;
    await open({}, {classification: 'unknown', reason: 'device-state-unknown', stage: 'open'});
    assert.equal(sessions, 0);
    failReads = false;
    // An unrecognized build is unknown, which does not block the test.
    device.state = 'mWakefulness=Awake';
    let driver = await open({});
    assert.equal(sessions, 1);
    await driver.close();
    device.state = 'showing=false\nmInputRestricted=false\nmWakefulness=Awake';
    // State a previous test left: an extra app window, foreign focus or an open keyboard.
    device.windows = [appWindow, appWindow.replace('4d5e6f', '7a8b9c').replace('#1', '#2'), focus].join('\n');
    await open({}, {classification: 'dirty', reason: 'extra-window', stage: 'open'});
    assert.equal(backPresses, 0, 'no recovery without a declaration');
    await open({baseline: {windows: 2}});
    await opened.at(-1).close();
    device.windows = [appWindow, '  mCurrentFocus=Window{aa u0 com.android.systemui/com.android.systemui.Dialog}'].join('\n');
    await open({}, {classification: 'dirty', reason: 'foreign-focus', stage: 'open'});
    device.windows = [appWindow, focus].join('\n');
    device.ime = 'mInputShown=true';
    await open({}, {classification: 'dirty', reason: 'ime-showing', stage: 'open'});
    // A declared Back recovery is bounded and recorded; the test runs only from the restored baseline.
    let remaining = 2;
    onBack = () => { if (--remaining === 0) device.ime = 'mInputShown=false'; };
    driver = await open({recovery: {back: 3}});
    assert.equal(backPresses, 2);
    assert.deepEqual(driver.setup(), {classification: 'dirty', reason: 'ime-showing', stage: 'open', recovery: {method: 'back', presses: 2, restored: true}});
    assert.equal(validAndroidRuntime(driver.runtime()), true);
    // Rechecks read the keyguard after a completed assertion failure.
    assert.equal(await driver.recheck(context()), undefined);
    device.state = 'showing=true\nmInputRestricted=true';
    assert.deepEqual(await driver.recheck(context()), {classification: 'blocked', reason: 'device-locked', stage: 'recheck'});
    device.state = '';
    assert.deepEqual(await driver.recheck(context()), {classification: 'unknown', reason: 'device-state-unknown', stage: 'recheck'});
    device.state = 'showing=false\nmWakefulness=Awake';
    await driver.close();
    device.ime = 'mInputShown=true';
    onBack = () => {};
    await open({recovery: {back: 3}}, {classification: 'dirty', reason: 'ime-showing', stage: 'open', recovery: {method: 'back', presses: 3, restored: false}});
    assert.equal(backPresses, 3);
    // A reading the driver cannot interpret after Back is not a restored baseline.
    onBack = () => { device.ime = 'mInputShown=false'; device.windows = [appWindow, '  mCurrentFocus=null'].join('\n'); };
    await open({recovery: {back: 3}}, {classification: 'dirty', reason: 'ime-showing', stage: 'open', recovery: {method: 'back', presses: 1, restored: false}});
    device.windows = [appWindow, focus].join('\n');
    // A baseline read that fails after Back keeps the recovery it performed.
    device.ime = 'mInputShown=true';
    onBack = () => { failWindows = true; };
    await open({recovery: {back: 3}}, {classification: 'dirty', reason: 'ime-showing', stage: 'open', recovery: {method: 'back', presses: 1, restored: false}});
    failWindows = false;
    onBack = () => {};
    // So does a Back command that fails after an earlier one completed.
    failBackAfter = 1;
    await open({recovery: {back: 3}}, {classification: 'dirty', reason: 'ime-showing', stage: 'open', recovery: {method: 'back', presses: 1, restored: false}});
    failBackAfter = Infinity;
    // Before any Back press, an unreadable baseline classifies nothing.
    device.ime = 'mImeWindowVis=0x0';
    driver = await open({recovery: {back: 3}});
    assert.equal(driver.setup(), undefined);
    assert.equal(backPresses, 0);
    // A phone that cannot be read at a recheck is unknown, not silently unlocked.
    failReads = true;
    assert.deepEqual(await driver.recheck(context()), {classification: 'unknown', reason: 'device-state-unknown', stage: 'recheck'});
    failReads = false;
    await driver.close();
    device.ime = 'mInputShown=true';
    assert(!commands.some(a => a.includes('clear') || a.includes('force-stop') && a.includes(base.appPackage) || a.includes('uninstall')), 'recovery never clears, stops or removes the app');
    // A clean baseline records nothing.
    device.ime = 'mInputShown=false';
    driver = await open({recovery: {back: 3}});
    assert.equal(driver.setup(), undefined);
    assert.equal(backPresses, 0);
    await driver.close();
    // Baseline and recovery are attachment-only and bounded.
    for (const options of [{baseline: {windows: 0}}, {baseline: {windows: 17}}, {baseline: {focus: 'app'}}, {recovery: {back: 0}}, {recovery: {back: 17}}, {recovery: {clear: true}}]) {
      assert.throws(() => androidTargetDriver({...base, ...options}), /invalid_configuration/);
    }
    const emulator = {appId: 'phone', sdkRoot: dir, toolsRoot: dir, avd: 'QualityMax_API_35', apk: path.join(dir, 'x.apk'), apkSHA256: 'a'.repeat(64), appPackage: 'dev.ninelives.fixture', activity: '.MainActivity'};
    assert.throws(() => androidTargetDriver({...emulator, baseline: {windows: 1}}), /invalid_configuration/);
    assert.throws(() => androidTargetDriver({...emulator, recovery: {back: 1}}), /invalid_configuration/);
  } finally {
    for (const driver of opened) await driver.close().catch(() => {});
    cp.execFile = original.execFile; cp.spawn = original.spawn; global.fetch = original.fetch;
    if (original.scratch === undefined) delete process.env.NINELIVES_TARGET_SCRATCH_DIR; else process.env.NINELIVES_TARGET_SCRATCH_DIR = original.scratch;
    if (original.tmpdir === undefined) delete process.env.TMPDIR; else process.env.TMPDIR = original.tmpdir;
    await fs.rm(dir, {recursive: true, force: true});
  }
});

// Each added operation maps to one supported Appium command with fixed
// arguments; the keyboard is read back from the device, never assumed.
test('attached phone dispatches back, keyboard, scroll, touch, geometry and lifecycle through supported commands only', async () => {
  const cp = require('node:child_process');
  const {EventEmitter} = require('node:events');
  const fs = require('node:fs/promises');
  const path = require('node:path');
  const os = require('node:os');
  const {randomUUID} = require('node:crypto');
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), '9l-phone-ops-'));
  const original = {execFile: cp.execFile, spawn: cp.spawn, fetch: global.fetch, scratch: process.env.NINELIVES_TARGET_SCRATCH_DIR, tmpdir: process.env.TMPDIR};
  const requests = [];
  let ime = 'mInputShown=false', backs = 0, hideOnBack = true, rectValue = {x: 12.4, y: 160, width: 1080, height: 600}, pidChecks = 0;
  const adbCommands = [];
  const serial = `test-${randomUUID()}`;
  let driver;
  try {
    for (const [name, version] of Object.entries({appium: androidVersions.appium, 'appium-uiautomator2-driver': androidVersions.uiautomator2})) {
      await fs.mkdir(path.join(dir, 'node_modules', name), {recursive: true});
      await fs.writeFile(path.join(dir, 'node_modules', name, 'package.json'), JSON.stringify({version}));
    }
    process.env.NINELIVES_TARGET_SCRATCH_DIR = dir;
    process.env.TMPDIR = dir;
    cp.execFile = (file, args, options, callback) => {
      const command = args.slice(2);
      const script = command[1] === 'sh' ? command[3] : '';
      let result = '';
      if (command[0] === 'get-state') result = 'device';
      else if (command[1] === 'getprop') result = ({'ro.kernel.qemu': '', 'ro.build.version.sdk': '37', 'ro.build.version.release': '17', 'ro.product.cpu.abi': 'arm64-v8a'})[command[2]];
      else if (command[1] === 'pm' && command[2] === 'path') result = 'package:/data/app/test/base.apk';
      else if (script.includes('dumpsys window; dumpsys power')) result = 'showing=false\nmWakefulness=Awake';
      else if (script.includes('dumpsys window windows')) result = '  Window #1 Window{4d5e6f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}:\n  mCurrentFocus=Window{4d5e6f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}\n9l-windows-end';
      else if (script.includes('dumpsys input_method')) result = ime;
      else if (script.includes('pm path io.appium.settings') || script.includes('echo present')) result = 'absent';
      // The process lingers for two checks after the force-stop.
      else if (script.includes('pidof dev.ninelives.fixture')) result = ++pidChecks <= 2 ? '4242' : '';
      else if (command[1] === 'am' && command[2] === 'force-stop') adbCommands.push(command.join(' '));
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
    global.fetch = async (input, init) => {
      const url = String(input), body = init.body ? JSON.parse(init.body) : undefined;
      requests.push({path: url.replace(/^.*\/session\/owned-session/, ''), method: init.method ?? 'GET', body});
      let value = null;
      if (url.endsWith('/status')) value = {ready: true};
      else if (url.endsWith('/session')) value = {sessionId: 'owned-session', capabilities: {'appium:udid': serial}};
      else if (url.endsWith('/elements')) value = [{'element-6066-11e4-a52e-4f735466cecf': 'ref-0'}];
      else if (url.endsWith('/window/rect')) value = {x: 0, y: 0, width: 1080, height: 2340};
      else if (url.endsWith('/rect')) value = rectValue;
      else if (url.endsWith('/back')) { backs++; if (hideOnBack) ime = 'mInputShown=false'; }
      else if (url.endsWith('/execute/sync')) value = true;
      return new Response(JSON.stringify({value}), {status: 200});
    };
    const {androidTargetDriver} = require('../dist/android');
    const context = (ms = 30000) => ({signal: new AbortController().signal, deadlineMs: Date.now() + ms});
    driver = androidTargetDriver({appId: 'phone', sdkRoot: dir, toolsRoot: dir, deviceSerial: serial, apkSHA256: 'a'.repeat(64), appPackage: 'dev.ninelives.fixture', activity: '.MainActivity'});
    await driver.open(context());
    requests.length = 0;
    await driver.back(context());
    assert.deepEqual(requests.at(-1), {path: '/back', method: 'POST', body: {}});
    assert.equal(await driver.keyboardShown(context()), false);
    await driver.hideKeyboard(context());
    assert.equal(backs, 1, 'a hidden keyboard is not dismissed again');
    ime = 'mInputShown=true';
    assert.equal(await driver.keyboardShown(context()), true);
    await driver.hideKeyboard(context());
    assert.equal(backs, 2);
    assert.equal(await driver.keyboardShown(context()), false);
    ime = 'mImeWindowVis=0x0';
    await assert.rejects(driver.keyboardShown(context()), /unavailable_state/);
    ime = 'mInputShown=true'; hideOnBack = false;
    await assert.rejects(driver.hideKeyboard(context(400)), /keyboard_not_hidden/);
    // A wait that overruns the bound, as on a loaded host, still ends on the
    // last reading: the keyboard was up, so keyboard_not_hidden, not deadline.
    const stall = setTimeout(() => { const until = Date.now() + 250; while (Date.now() < until); }, 150);
    await assert.rejects(driver.hideKeyboard(context(300)), /keyboard_not_hidden/);
    clearTimeout(stall);
    assert(!requests.some(r => r.path.includes('hide_keyboard')), 'no Appium keyboard capability or endpoint');
    const [handle] = await driver.observeTestId('list', context());
    await handle.scroll('down', 0.5, context());
    assert.deepEqual(requests.at(-1), {path: '/execute/sync', method: 'POST', body: {script: 'mobile: scrollGesture', args: [{elementId: 'ref-0', direction: 'down', percent: 0.5}]}});
    assert.deepEqual(await handle.bounds(context()), {x: 12, y: 160, width: 1080, height: 600});
    // A malformed rectangle is never coerced to zeros; a scrolled-out origin is geometry.
    for (const bad of [{x: null, y: null, width: null, height: null}, {x: '12', y: 160, width: 1080, height: 600}, {x: true, y: 0, width: 1, height: 1}, {x: 0, y: 0, width: -1, height: 1}, null]) {
      rectValue = bad;
      await assert.rejects(handle.bounds(context()), /invalid_property/);
    }
    rectValue = {x: -40, y: -200.4, width: 300, height: 80};
    assert.deepEqual(await handle.bounds(context()), {x: -40, y: -200, width: 300, height: 80});
    rectValue = {x: 12.4, y: 160, width: 1080, height: 600};
    assert.deepEqual(await driver.viewport(context()), {width: 1080, height: 2340});
    await driver.tapAt({x: 900, y: 1200}, context());
    const actions = requests.at(-1);
    assert.equal(actions.path, '/actions');
    assert.deepEqual(actions.body.actions[0].parameters, {pointerType: 'touch'});
    assert.deepEqual(actions.body.actions[0].actions.map(a => a.type), ['pointerMove', 'pointerDown', 'pause', 'pointerUp']);
    assert.deepEqual([actions.body.actions[0].actions[0].x, actions.body.actions[0].actions[0].y], [900, 1200]);
    await assert.rejects(driver.tapAt({x: -1, y: 0}, context()), /invalid_point/);
    // Terminate force-stops the configured package itself and returns once no
    // process of it is left; no Appium terminate command is sent.
    const before = requests.length;
    await driver.terminate(context());
    assert.deepEqual(adbCommands, ['shell am force-stop dev.ninelives.fixture']);
    assert.equal(pidChecks, 3);
    assert.equal(requests.length, before, 'terminate sends no Appium request');
    // A process that never exits fails the operation at its deadline.
    pidChecks = -1000;
    await assert.rejects(driver.terminate({signal: new AbortController().signal, deadlineMs: Date.now() + 600}), /terminate_failed/);
    await driver.activate(context());
    assert.deepEqual(requests.at(-1).body, {script: 'mobile: activateApp', args: [{appId: 'dev.ninelives.fixture'}]});
    assert(!requests.some(r => r.path.includes('/appium/device/') || r.path.includes('reset')), 'no reset, clear or device endpoints');
  } finally {
    await driver?.close();
    cp.execFile = original.execFile; cp.spawn = original.spawn; global.fetch = original.fetch;
    if (original.scratch === undefined) delete process.env.NINELIVES_TARGET_SCRATCH_DIR; else process.env.NINELIVES_TARGET_SCRATCH_DIR = original.scratch;
    if (original.tmpdir === undefined) delete process.env.TMPDIR; else process.env.TMPDIR = original.tmpdir;
    await fs.rm(dir, {recursive: true, force: true});
  }
});

// Opt-in diagnostics read the app's windows before each gesture and after a
// failure, and classify a hidden assertion the window manager contradicts.
test('attached phone diagnostics are metadata only and classify observer staleness', async () => {
  const cp = require('node:child_process');
  const {EventEmitter} = require('node:events');
  const fs = require('node:fs/promises');
  const path = require('node:path');
  const os = require('node:os');
  const {randomUUID} = require('node:crypto');
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), '9l-phone-diag-'));
  const original = {execFile: cp.execFile, spawn: cp.spawn, fetch: global.fetch, scratch: process.env.NINELIVES_TARGET_SCRATCH_DIR, tmpdir: process.env.TMPDIR};
  const activity = '  Window #1 Window{4d5e6f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}:';
  const dialog = '  Window #2 Window{7a8b9c u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}:';
  const focus = '  mCurrentFocus=Window{4d5e6f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}';
  let windows = [activity, dialog, focus].join('\n'), windowReads = 0, truncated = false, absent = false;
  const serial = `test-${randomUUID()}`;
  let driver, plain;
  try {
    for (const [name, version] of Object.entries({appium: androidVersions.appium, 'appium-uiautomator2-driver': androidVersions.uiautomator2})) {
      await fs.mkdir(path.join(dir, 'node_modules', name), {recursive: true});
      await fs.writeFile(path.join(dir, 'node_modules', name, 'package.json'), JSON.stringify({version}));
    }
    process.env.NINELIVES_TARGET_SCRATCH_DIR = dir;
    process.env.TMPDIR = dir;
    cp.execFile = (file, args, options, callback) => {
      const command = args.slice(2);
      const script = command[1] === 'sh' ? command[3] : '';
      let result = '';
      if (command[0] === 'get-state') result = 'device';
      else if (command[1] === 'getprop') result = ({'ro.kernel.qemu': '', 'ro.build.version.sdk': '37', 'ro.build.version.release': '17', 'ro.product.cpu.abi': 'arm64-v8a'})[command[2]];
      else if (command[1] === 'pm' && command[2] === 'path') result = 'package:/data/app/test/base.apk';
      else if (script.includes('dumpsys window; dumpsys power')) result = 'showing=false\nmWakefulness=Awake';
      else if (script.includes('dumpsys window windows')) { windowReads++; result = truncated ? windows : `${windows}\n9l-windows-end`; }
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
    global.fetch = async input => {
      const url = String(input);
      let value = null;
      if (url.endsWith('/status')) value = {ready: true};
      else if (url.endsWith('/session')) value = {sessionId: 'owned-session', capabilities: {'appium:udid': serial}};
      else if (url.endsWith('/elements')) value = absent ? [] : [{'element-6066-11e4-a52e-4f735466cecf': 'ref-0'}];
      else if (url.endsWith('/window/rect')) value = {x: 0, y: 0, width: 1080, height: 2340};
      else if (url.endsWith('/rect')) value = {x: 0, y: 0, width: 200, height: 80};
      else if (url.endsWith('/displayed')) value = true;
      else if (url.endsWith('/text')) value = '7';
      return new Response(JSON.stringify({value}), {status: 200});
    };
    const {androidTargetDriver} = require('../dist/android');
    const context = () => ({signal: new AbortController().signal, deadlineMs: Date.now() + 30000});
    const base = {appId: 'phone', sdkRoot: dir, toolsRoot: dir, deviceSerial: serial, apkSHA256: 'a'.repeat(64), appPackage: 'dev.ninelives.fixture', activity: '.MainActivity', baseline: {windows: 2}};
    assert.throws(() => androidTargetDriver({...base, diagnostics: {screenshots: true}}), /invalid_configuration/);
    driver = androidTargetDriver({...base, diagnostics: {gestures: true}});
    await driver.open(context());
    const afterOpen = windowReads;
    // The dialog is open (2 windows) when the outside touch is sent; the
    // window manager then drops it while the snapshot still shows the element.
    await driver.tapAt({x: 1000, y: 2300}, context());
    assert.equal(windowReads, afterOpen + 1, 'one window read before the gesture');
    windows = [activity, focus].join('\n');
    assert.deepEqual(await driver.recheck(context(), {operation: 'assert-hidden'}), {classification: 'observer', reason: 'window-gone-element-displayed', stage: 'recheck'});
    assert.equal(await driver.recheck(context(), {operation: 'assert-visible'}), undefined, 'only a hidden assertion can be stale this way');
    const record = await driver.diagnose({operation: 'assert-hidden', reason: 'assertion_failed', elapsedMs: 10000}, context());
    // The hidden assertion's record keeps the touch it follows.
    assert.deepEqual(record, {operation: 'assert-hidden', reason: 'assertion_failed', elapsedMs: 10000, x: 1000, y: 2300, point: true, windowsBefore: 2, windowsAfter: 1, focusBefore: 'app', focusAfter: 'app', viewportWidth: 1080, viewportHeight: 2340});
    const tap = await driver.diagnose({operation: 'tap-at', reason: 'deadline', elapsedMs: 5000, point: {x: 1000, y: 2300}}, context());
    assert.deepEqual([tap.x, tap.y, tap.point], [1000, 2300, true]);
    assert(!JSON.stringify(record).includes('MainActivity') && !JSON.stringify(record).includes('Window{'), 'no window titles or hierarchy');
    // The dialog still open: a real failure, not observer staleness.
    windows = [activity, dialog, focus].join('\n');
    await driver.tapAt({x: 1000, y: 2300}, context());
    assert.equal(await driver.recheck(context(), {operation: 'assert-hidden'}), undefined);
    // A dump cut at its byte bound is unobserved: windows pushed past the cap
    // never look like a window that disappeared.
    windows = [activity, focus].join('\n');
    truncated = true;
    assert.equal(await driver.recheck(context(), {operation: 'assert-hidden'}), undefined);
    assert.equal((await driver.diagnose({operation: 'assert-hidden', reason: 'assertion_failed', elapsedMs: 1}, context())).windowsAfter, -1);
    truncated = false;
    // An unavailable dump after the gesture is unobserved, never zero windows.
    windows = '';
    assert.equal(await driver.recheck(context(), {operation: 'assert-hidden'}), undefined);
    assert.equal((await driver.diagnose({operation: 'assert-hidden', reason: 'assertion_failed', elapsedMs: 1}, context())).windowsAfter, -1);
    // Another operation between the gesture and the hidden assertion disarms the heuristic.
    windows = [activity, dialog, focus].join('\n');
    await driver.tapAt({x: 1000, y: 2300}, context());
    const [field] = await driver.observeTestId('amount', context());
    await field.text(context());
    windows = [activity, focus].join('\n');
    assert.equal(await driver.recheck(context(), {operation: 'assert-hidden'}), undefined);
    // Disarming keeps the pre-gesture observation as diagnostic metadata.
    assert.deepEqual(await driver.diagnose({operation: 'assert-text', reason: 'assertion_failed', elapsedMs: 1}, context()),
      {operation: 'assert-text', reason: 'assertion_failed', elapsedMs: 1, x: 1000, y: 2300, point: true, windowsBefore: 2, windowsAfter: 1, focusBefore: 'app', focusAfter: 'app', viewportWidth: 1080, viewportHeight: 2340});
    // So do keyboard, geometry and viewport reads.
    for (const between of [c => driver.keyboardShown(c), c => field.bounds(c), c => driver.viewport(c)]) {
      windows = [activity, dialog, focus].join('\n');
      await driver.tapAt({x: 1000, y: 2300}, context());
      await between(context());
      windows = [activity, focus].join('\n');
      assert.equal(await driver.recheck(context(), {operation: 'assert-hidden'}), undefined);
    }
    // Another input drops the touch's point even when it fails before it is
    // sent; a failed read (the control case) still reports the touch.
    for (const [operation, act, kept] of [
      ['query-text', c => field.text(c), true], ['tap', c => field.tap(c), false], ['fill', c => field.fill('1', c), false],
      ['submit', c => field.submit(c), false], ['scroll', c => field.scroll('down', 1, c), false],
    ]) {
      await driver.tapAt({x: 1000, y: 2300}, context());
      absent = true;
      await assert.rejects(act(context()), /missing_resource_id/, operation);
      absent = false;
      const failed = await driver.diagnose({operation, reason: 'operation_failed', elapsedMs: 1}, context());
      assert.deepEqual([failed.x, failed.y, failed.point], kept ? [1000, 2300, true] : [undefined, undefined, undefined], operation);
    }
    // A visibility read alone keeps the dismissal sequence armed.
    windows = [activity, dialog, focus].join('\n');
    await driver.tapAt({x: 1000, y: 2300}, context());
    await field.visible(context());
    windows = [activity, focus].join('\n');
    assert.equal((await driver.recheck(context(), {operation: 'assert-hidden'}))?.classification, 'observer');
    await driver.close();
    assert.equal((await driver.diagnose({operation: 'tap', reason: 'deadline', elapsedMs: 1}, context())).windowsAfter, -1, 'a closed driver answers with what it knows');
    // Without the opt-in, nothing is read or recorded.
    windowReads = 0;
    plain = androidTargetDriver(base);
    await plain.open(context());
    const reads = windowReads;
    await plain.tapAt({x: 1, y: 1}, context());
    assert.equal(windowReads, reads);
    assert.equal(await plain.diagnose({operation: 'tap-at', reason: 'deadline', elapsedMs: 1}, context()), undefined);
    windows = [activity, focus].join('\n');
    assert.equal(await plain.recheck(context(), {operation: 'assert-hidden'}), undefined);
  } finally {
    await driver?.close(); await plain?.close();
    cp.execFile = original.execFile; cp.spawn = original.spawn; global.fetch = original.fetch;
    if (original.scratch === undefined) delete process.env.NINELIVES_TARGET_SCRATCH_DIR; else process.env.NINELIVES_TARGET_SCRATCH_DIR = original.scratch;
    if (original.tmpdir === undefined) delete process.env.TMPDIR; else process.env.TMPDIR = original.tmpdir;
    await fs.rm(dir, {recursive: true, force: true});
  }
});

// The runtime names the display the session targets and the fold posture, a
// declared posture or width is checked before any application operation, and
// a screen digest names that display and never keeps the image.
test('attached phone records its active display and posture, checks declared requirements and digests screenshots in memory', async () => {
  const cp = require('node:child_process');
  const {EventEmitter} = require('node:events');
  const fs = require('node:fs/promises');
  const path = require('node:path');
  const os = require('node:os');
  const {randomUUID, createHash} = require('node:crypto');
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), '9l-phone-display-'));
  const original = {execFile: cp.execFile, spawn: cp.spawn, fetch: global.fetch, scratch: process.env.NINELIVES_TARGET_SCRATCH_DIR, tmpdir: process.env.TMPDIR};
  const inner = 'DisplayDeviceInfo{"Built-in Screen": uniqueId="local:4619827259835644672", 1812 x 2176, density 374, state ON}';
  const cover = 'DisplayDeviceInfo{"Built-in Screen": uniqueId="local:4619827259835644673", 904 x 2316, density 420, state OFF}';
  const device = {displays: [inner, cover].join('\n'), posture: "  Committed state: DeviceState{identifier=2, name='OPENED'}", truncated: false, holdCapture: false};
  const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGOQiFL+DwACuAGVNOvCSgAAAABJRU5ErkJggg==', 'base64'); // 1x1 RGBA
  const screencaps = [];
  let sessions = 0;
  const serial = `test-${randomUUID()}`;
  const opened = [];
  try {
    for (const [name, version] of Object.entries({appium: androidVersions.appium, 'appium-uiautomator2-driver': androidVersions.uiautomator2})) {
      await fs.mkdir(path.join(dir, 'node_modules', name), {recursive: true});
      await fs.writeFile(path.join(dir, 'node_modules', name, 'package.json'), JSON.stringify({version}));
    }
    process.env.NINELIVES_TARGET_SCRATCH_DIR = dir;
    process.env.TMPDIR = dir;
    cp.execFile = (file, args, options, callback) => {
      const command = args.slice(2);
      const script = command[1] === 'sh' ? command[3] : '';
      let result = '';
      if (command[0] === 'exec-out') {
        screencaps.push(command);
        // A held capture answers only when its signal aborts it.
        if (device.holdCapture) options.signal.addEventListener('abort', () => callback(new Error('aborted')), {once: true});
        else queueMicrotask(() => callback(null, device.capture ?? png));
        return new EventEmitter();
      }
      if (command[0] === 'get-state') result = 'device';
      else if (command[1] === 'getprop') result = ({'ro.kernel.qemu': '', 'ro.build.version.sdk': '37', 'ro.build.version.release': '17', 'ro.product.cpu.abi': 'arm64-v8a'})[command[2]];
      else if (command[1] === 'pm' && command[2] === 'path') result = 'package:/data/app/test/base.apk';
      else if (script.includes('dumpsys window; dumpsys power')) result = 'showing=false\nmWakefulness=Awake';
      else if (script.includes('dumpsys window windows')) result = '  Window #1 Window{4d5e6f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}:\n  mCurrentFocus=Window{4d5e6f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}\n9l-windows-end';
      else if (script.includes('dumpsys input_method')) result = 'mInputShown=false';
      else if (script.includes('dumpsys display')) result = device.truncated ? device.displays : `${device.displays}\n9l-displays-end`;
      else if (script.includes('dumpsys device_state')) result = device.posture;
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
    global.fetch = async input => {
      const url = String(input);
      let value = null;
      if (url.endsWith('/status')) value = {ready: true};
      else if (url.endsWith('/session')) { sessions++; value = {sessionId: 'owned-session', capabilities: {'appium:udid': serial}}; }
      return new Response(JSON.stringify({value}), {status: 200});
    };
    const {androidTargetDriver, TargetSetupError} = require('../dist/android');
    const context = () => ({signal: new AbortController().signal, deadlineMs: Date.now() + 30000});
    const base = {appId: 'phone', sdkRoot: dir, toolsRoot: dir, deviceSerial: serial, apkSHA256: 'a'.repeat(64), appPackage: 'dev.ninelives.fixture', activity: '.MainActivity'};
    const open = async (options, expectation) => {
      sessions = 0;
      const driver = androidTargetDriver({...base, ...options});
      opened.push(driver);
      let error;
      try { await driver.open(context()); } catch (e) { error = e; }
      if (expectation === undefined) { assert.equal(error, undefined); return driver; }
      assert(error instanceof TargetSetupError, `expected a setup classification, got ${error?.message}`);
      assert.deepEqual(error.record, expectation);
      await driver.close();
    };
    let driver = await open({requires: {posture: 'opened', minWidthDp: 640}});
    const runtime = driver.runtime();
    assert.equal(validAndroidRuntime(runtime), true);
    assert.deepEqual([runtime.display, runtime.displayWidth, runtime.displayHeight, runtime.density, runtime.posture], ['4619827259835644672', '1812', '2176', '374', 'opened']);
    assert.equal(await driver.screenDigest(context()), createHash('sha256').update(png).digest('hex'));
    assert.deepEqual(screencaps.at(-1), ['exec-out', 'screencap', '-p', '-d', '4619827259835644672'], 'the active display is named explicitly');
    device.capture = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAAAklEQVR4nGKkkSsAAAALSURBVGOQiFL+DwACuAGVkxfShgAAAABJRU5ErkJggg==', 'base64');
    assert.equal(await driver.screenDigest(context()), createHash('sha256').update(device.capture).digest('hex'));
    for (device.capture of [png.subarray(0, -1), png.subarray(1), Buffer.from('private bytes'),
      Buffer.from('iVBORw0KGgoAAAAASUVORK5CYII=', 'base64'), // missing image
      Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAAAAAABCAYAAADw16+3AAAADUlEQVR4nGOQiFL+DwACuAGVNOvCSgAAAABJRU5ErkJggg==', 'base64'), // zero width
      Buffer.from('iVBORw0KGgoAAAANSUhEUv////8AAAABCAYAAAAAXBbKAAAADUlEQVR4nGOQiFL+DwACuAGVNOvCSgAAAABJRU5ErkJggg==', 'base64'), // oversized output
      Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAAA0lEQVRhYmMzr9ZyAAAAAElFTkSuQmCC', 'base64'), // bad compression
      Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAACklEQVR4nGNgBAAAAwACS/Xd6gAAAABJRU5ErkJggg==', 'base64'), // short row
      Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nONkYGRiBgAAPAAQX3rShgAAAABJRU5ErkJggg==', 'base64'), // bad filter
      Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADklEQVR4nGOQiFL+DwACuAGVIQhWvJ8AAAAASUVORK5CYII=', 'base64'), // trailing data
      Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAAAElEQVQ1rwYeAAAAAElFTkSuQmCC', 'base64'), // empty data
      Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGOQiFL+DwACuAGVNOvCSgAAAABJRU5ErkJgAA==', 'base64'), // invalid CRC
      Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJ/////wAAAABJRU5ErkJggg==', 'base64'), // truncated chunk
    ]) {
      await assert.rejects(driver.screenDigest(context()), /screenshot_failed$/);
    }
    delete device.capture;
    await driver.close();
    // 1812 px at 374 dpi is 775 dp: a wider requirement is a mismatch, not an app failure.
    await open({requires: {minWidthDp: 800}}, {classification: 'mismatch', reason: 'display-width', stage: 'open'});
    await open({requires: {posture: 'closed'}}, {classification: 'mismatch', reason: 'posture', stage: 'open'});
    // Rotated to landscape with a density override: the logical layout, not
    // the physical metrics, decides the width requirement and is recorded.
    const landscape = '    mOverrideDisplayInfo=DisplayInfo{"Built-in Screen", displayId 0", real 2176 x 1812, rotation 1, state ON, uniqueId "local:4619827259835644672", app 2176 x 1812, density 400 (400.0 x 400.0) dpi}';
    device.displays = [inner, cover, landscape].join('\n');
    driver = await open({requires: {minWidthDp: 800}});
    assert.deepEqual([driver.runtime().displayWidth, driver.runtime().displayHeight, driver.runtime().density], ['2176', '1812', '400']);
    await driver.close();
    assert.equal(sessions, 1);
    // A mismatch is found before the session that would auto-launch the app.
    await open({requires: {posture: 'closed'}}, {classification: 'mismatch', reason: 'posture', stage: 'open'});
    assert.equal(sessions, 0, 'no session, so no app launch, on a mismatch');
    // Folded: the cover display is the powered one.
    device.displays = [inner.replace('state ON', 'state OFF'), cover.replace('state OFF', 'state ON')].join('\n');
    device.posture = "  Committed state: DeviceState{identifier=0, name='CLOSED'}";
    await open({requires: {minWidthDp: 640}}, {classification: 'mismatch', reason: 'display-width', stage: 'open'});
    driver = await open({});
    assert.deepEqual([driver.runtime().display, driver.runtime().displayWidth, driver.runtime().posture], ['4619827259835644673', '904', 'closed']);
    await driver.close();
    // Unreadable display or posture is recorded as unknown, and a digest then
    // takes the device default without inventing an id.
    device.displays = ''; device.posture = '';
    driver = await open({});
    assert.deepEqual([driver.runtime().display, driver.runtime().displayWidth, driver.runtime().density, driver.runtime().posture], ['unknown', '0', '0', 'unknown']);
    await driver.screenDigest(context());
    assert.deepEqual(screencaps.at(-1), ['exec-out', 'screencap', '-p']);
    await driver.close();
    await open({requires: {minWidthDp: 1}}, {classification: 'mismatch', reason: 'display-width', stage: 'open'});
    // A dump cut at its byte bound names no display, even when what survived
    // holds a single wide one: the powered cover display may be what was cut.
    device.displays = inner.replace('state ON', 'state OFF'); device.truncated = true;
    await open({requires: {minWidthDp: 640}}, {classification: 'mismatch', reason: 'display-width', stage: 'open'});
    driver = await open({});
    assert.equal(driver.runtime().display, 'unknown');
    // Closing the driver cancels a capture still in flight.
    device.truncated = false; device.holdCapture = true;
    const pending = driver.screenDigest(context());
    pending.catch(() => {});
    await driver.close();
    await assert.rejects(Promise.race([pending, new Promise(resolve => setTimeout(resolve, 1000, 'still pending'))]), /screenshot_failed/);
    device.holdCapture = false;
    for (const requires of [{}, {posture: 'OPENED'}, {minWidthDp: 0}, {minWidthDp: 1.5}, {width: 640}]) {
      assert.throws(() => androidTargetDriver({...base, requires}), /invalid_configuration/);
    }
  } finally {
    for (const driver of opened) await driver.close().catch(() => {});
    cp.execFile = original.execFile; cp.spawn = original.spawn; global.fetch = original.fetch;
    if (original.scratch === undefined) delete process.env.NINELIVES_TARGET_SCRATCH_DIR; else process.env.NINELIVES_TARGET_SCRATCH_DIR = original.scratch;
    if (original.tmpdir === undefined) delete process.env.TMPDIR; else process.env.TMPDIR = original.tmpdir;
    await fs.rm(dir, {recursive: true, force: true});
  }
});

// A declared artifact, version or signer that differs from the installed
// build is a setup mismatch before any session; the signer is read by pulling
// the installed APK only when declared, and the in-place installer refuses a
// different signer before touching the device.
test('attached phone verifies the installed build against declared identity and installInPlace refuses a foreign signer', async () => {
  const cp = require('node:child_process');
  const {EventEmitter} = require('node:events');
  const fs = require('node:fs/promises');
  const path = require('node:path');
  const os = require('node:os');
  const {randomUUID, createHash} = require('node:crypto');
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), '9l-phone-build-'));
  const original = {execFile: cp.execFile, spawn: cp.spawn, fetch: global.fetch, scratch: process.env.NINELIVES_TARGET_SCRATCH_DIR, tmpdir: process.env.TMPDIR};
  const artifact = path.join(dir, 'build-28.apk');
  await fs.writeFile(artifact, 'synthetic artifact bytes');
  const artifactDigest = createHash('sha256').update('synthetic artifact bytes').digest('hex');
  const device = {digest: artifactDigest, version: '    versionCode=28 minSdk=24 targetSdk=35\n    versionName=1.4.0', installedSigner: 'a1'.repeat(32), installed: true};
  const commands = [];
  let sessions = 0, onInspect = () => {}, installedBytes;
  const serial = `test-${randomUUID()}`;
  const opened = [];
  try {
    for (const [name, version] of Object.entries({appium: androidVersions.appium, 'appium-uiautomator2-driver': androidVersions.uiautomator2})) {
      await fs.mkdir(path.join(dir, 'node_modules', name), {recursive: true});
      await fs.writeFile(path.join(dir, 'node_modules', name, 'package.json'), JSON.stringify({version}));
    }
    process.env.NINELIVES_TARGET_SCRATCH_DIR = dir;
    process.env.TMPDIR = dir;
    cp.execFile = (file, args, options, callback) => {
      // The SDK names Windows tools adb.exe, aapt2.exe and apksigner.bat.
      const tool = path.basename(file).replace(/\.(exe|bat)$/, '');
      commands.push([tool, ...args]);
      if (tool === 'apksigner') {
        const target = args[2];
        const signer = target.endsWith('installed.apk') ? device.installedSigner : require('node:fs').readFileSync(target, 'utf8') === 'synthetic artifact bytes' ? 'a1'.repeat(32) : 'b2'.repeat(32);
        queueMicrotask(() => callback(null, `Signer #1 certificate DN: CN=9l\nSigner #1 certificate SHA-256 digest: ${signer}\n`));
        return new EventEmitter();
      }
      if (tool === 'aapt2') { onInspect(); queueMicrotask(() => callback(null, "package: name='dev.ninelives.fixture' versionCode='28' versionName='1.4.0'")); return new EventEmitter(); }
      const command = args.slice(2);
      const script = command[1] === 'sh' ? command[3] : '';
      let result = '';
      if (command[0] === 'get-state') result = 'device';
      else if (command[0] === 'pull') { require('node:fs').writeFileSync(command[2], 'synthetic artifact bytes'); result = ''; }
      else if (command[1] === 'getprop') result = ({'ro.kernel.qemu': '', 'ro.build.version.sdk': '37', 'ro.build.version.release': '17', 'ro.product.cpu.abi': 'arm64-v8a'})[command[2]];
      else if (command[1] === 'pm' && command[2] === 'path') { if (!device.installed) { queueMicrotask(() => callback(new Error('exit 1'))); return new EventEmitter(); } result = 'package:/data/app/test/base.apk'; }
      else if (script.includes('pm path dev.ninelives.fixture')) result = device.installed ? 'package:/data/app/test/base.apk' : '';
      else if (command[0] === 'install') { device.installed = true; installedBytes = require('node:fs').readFileSync(command.at(-1), 'utf8'); result = 'Success'; }
      else if (script.includes('dumpsys window; dumpsys power')) result = 'showing=false\nmWakefulness=Awake';
      else if (script.includes('dumpsys window windows')) result = '  Window #1 Window{4d5e6f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}:\n  mCurrentFocus=Window{4d5e6f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}';
      else if (script.includes('dumpsys input_method')) result = 'mInputShown=false';
      else if (script.includes('dumpsys package')) result = device.version;
      else if (script.includes('pm path io.appium.settings') || script.includes('echo present')) result = 'absent';
      else if (command[1] === 'sha256sum') result = `${device.digest}  /data/app/test/base.apk`;
      else if (command[1] === 'settings') result = command[2] === 'get' ? '0' : '';
      queueMicrotask(() => callback(null, result));
      return new EventEmitter();
    };
    cp.spawn = () => {
      const child = new EventEmitter(); child.pid = 123; child.exitCode = null; child.signalCode = null;
      child.kill = signal => { child.signalCode = signal; queueMicrotask(() => child.emit('exit')); return true; };
      return child;
    };
    global.fetch = async input => {
      const url = String(input);
      let value = null;
      if (url.endsWith('/status')) value = {ready: true};
      else if (url.endsWith('/session')) { sessions++; value = {sessionId: 'owned-session', capabilities: {'appium:udid': serial}}; }
      return new Response(JSON.stringify({value}), {status: 200});
    };
    const {androidTargetDriver, TargetSetupError, installInPlace, androidLeasePath} = require('../dist/android');
    const context = () => ({signal: new AbortController().signal, deadlineMs: Date.now() + 30000});
    const base = {appId: 'phone', sdkRoot: dir, toolsRoot: dir, deviceSerial: serial, appPackage: 'dev.ninelives.fixture', activity: '.MainActivity'};
    const open = async (options, expectation) => {
      commands.length = 0; sessions = 0;
      const driver = androidTargetDriver({...base, ...options});
      opened.push(driver);
      let error;
      try { await driver.open(context()); } catch (e) { error = e; }
      if (expectation === undefined) { assert.equal(error, undefined, error?.message); return driver; }
      if (expectation instanceof RegExp) { assert.match(String(error?.message), expectation); await driver.close(); return; }
      assert(error instanceof TargetSetupError, `expected a setup classification, got ${error?.message}`);
      assert.deepEqual(error.record, expectation);
      assert.equal(sessions, 0, 'no session on a wrong build');
      await driver.close();
    };
    // The declared artifact replaces apkSHA256; versions and signer are recorded.
    let driver = await open({expected: {apk: artifact, versionCode: '28', versionName: '1.4.0', signerSHA256: 'a1'.repeat(32)}});
    assert.equal(validAndroidRuntime(driver.runtime()), true);
    assert.deepEqual([driver.runtime().apkSHA256, driver.runtime().versionCode, driver.runtime().versionName, driver.runtime().signer], [artifactDigest, '28', '1.4.0', 'a1'.repeat(32)]);
    assert(commands.some(c => c[0] === 'adb' && c[3] === 'pull'), 'the installed APK is pulled for the declared signer');
    assert.equal(await fs.access(path.join(dir, 'installed.apk')).then(() => true, () => false), false, 'the pulled APK does not stay in the scratch root');
    await driver.close();
    // Without a declared signer nothing is pulled and the signer is unknown.
    driver = await open({apkSHA256: artifactDigest});
    assert.equal(driver.runtime().signer, 'unknown');
    assert(!commands.some(c => c[3] === 'pull' || c[0] === 'apksigner'));
    await driver.close();
    // EAS auto-incremented to 29: a stale declaration is a mismatch, not an app failure.
    device.version = '    versionCode=29 minSdk=24 targetSdk=35\n    versionName=1.4.0';
    await open({apkSHA256: artifactDigest, expected: {versionCode: '28'}}, {classification: 'mismatch', reason: 'build-version', stage: 'open'});
    await open({apkSHA256: artifactDigest, expected: {versionName: '1.5.0'}}, {classification: 'mismatch', reason: 'build-version', stage: 'open'});
    device.installedSigner = 'c3'.repeat(32);
    await open({apkSHA256: artifactDigest, expected: {signerSHA256: 'a1'.repeat(32)}}, {classification: 'mismatch', reason: 'build-signer', stage: 'open'});
    device.digest = 'd4'.repeat(32);
    await open({expected: {apk: artifact}}, {classification: 'mismatch', reason: 'build-digest', stage: 'open'});
    await open({apkSHA256: 'e5'.repeat(32), expected: {apk: artifact}}, /open_failed_configuration/);
    for (const options of [{}, {expected: {}}, {apkSHA256: artifactDigest, expected: {versionCode: 'v28'}}, {apkSHA256: artifactDigest, expected: {signerSHA256: 'CN=9l'}}, {apkSHA256: artifactDigest, expected: {clearData: true}}]) {
      assert.throws(() => androidTargetDriver({...base, ...options}), /invalid_configuration/);
    }
    // installInPlace: a foreign signer refuses before install; a matching one installs with -r only.
    device.digest = artifactDigest; device.installedSigner = 'c3'.repeat(32);
    commands.length = 0;
    await assert.rejects(installInPlace({sdkRoot: dir, deviceSerial: serial, apk: artifact}), /signer_mismatch/);
    assert(!commands.some(c => c.includes('install') || c.includes('uninstall') || c.includes('clear')), 'nothing changed on a signer mismatch');
    device.installedSigner = 'a1'.repeat(32);
    commands.length = 0;
    assert.deepEqual(await installInPlace({sdkRoot: dir, deviceSerial: serial, apk: artifact}), {appPackage: 'dev.ninelives.fixture', apkSHA256: artifactDigest, signer: 'a1'.repeat(32), versionCode: '29', versionName: '1.4.0'});
    const install = commands.find(c => c.includes('install'));
    assert.deepEqual(install.slice(3, 6), ['install', '--no-streaming', '-r']);
    assert(install[6] !== artifact && path.basename(path.dirname(install[6])).startsWith('9l-install-'), 'the private snapshot is installed, not the caller\'s path');
    assert.equal(await fs.access(install[6]).then(() => true, () => false), false, 'the snapshot is removed');
    assert(!commands.some(c => c.includes('uninstall') || c.includes('clear')));
    // A build replacing the caller's file after it was read changes nothing:
    // the inspected, verified and installed bytes are the snapshot's.
    onInspect = () => { require('node:fs').writeFileSync(artifact, 'replaced by a concurrent build'); };
    assert.deepEqual(await installInPlace({sdkRoot: dir, deviceSerial: serial, apk: artifact}), {appPackage: 'dev.ninelives.fixture', apkSHA256: artifactDigest, signer: 'a1'.repeat(32), versionCode: '29', versionName: '1.4.0'});
    assert.equal(installedBytes, 'synthetic artifact bytes');
    onInspect = () => {};
    await fs.writeFile(artifact, 'synthetic artifact bytes');
    assert.equal(await fs.access(androidLeasePath(serial)).then(() => true, () => false), false, 'the installer releases its lease');
    // A first installation: no package yet, nothing to pull or compare, install proceeds.
    device.installed = false;
    commands.length = 0;
    assert.deepEqual(await installInPlace({sdkRoot: dir, deviceSerial: serial, apk: artifact}), {appPackage: 'dev.ninelives.fixture', apkSHA256: artifactDigest, signer: 'a1'.repeat(32), versionCode: '29', versionName: '1.4.0'});
    assert(!commands.some(c => c[3] === 'pull'), 'first install pulls nothing');
    assert(commands.some(c => c.includes('install')));
    // The device lease a running test holds blocks the installer before any device command.
    const held = androidTargetDriver({...base, apkSHA256: artifactDigest});
    opened.push(held);
    await held.open(context());
    commands.length = 0;
    await assert.rejects(installInPlace({sdkRoot: dir, deviceSerial: serial, apk: artifact}), /device_in_use/);
    assert.equal(commands.filter(c => c[0] === 'adb').length, 0, 'no adb command while the device is leased');
    await held.close();
    assert.equal(await fs.access(androidLeasePath(serial)).then(() => true, () => false), false, 'the installer never removes a lease it did not create');
    await assert.rejects(installInPlace({sdkRoot: dir, deviceSerial: 'emulator-5554', apk: artifact}), /invalid_configuration/);
    // Omitted roots come from the discovery doctor reports; explicit ones win.
    const discovered = path.join(dir, 'discovered-sdk'), files = [], mock = cp.execFile;
    const saved = {home: process.env.ANDROID_HOME, root: process.env.ANDROID_SDK_ROOT, tools: process.env.NINELIVES_ANDROID_TOOLS};
    cp.execFile = (file, ...rest) => { files.push(file); return mock(file, ...rest); };
    process.env.ANDROID_HOME = discovered; delete process.env.ANDROID_SDK_ROOT; process.env.NINELIVES_ANDROID_TOOLS = dir;
    try {
      const {sdkRoot, toolsRoot, ...portable} = base;
      const located = androidTargetDriver({...portable, apkSHA256: artifactDigest});
      opened.push(located);
      await located.open(context());
      await located.close();
      assert(files.length > 0 && files.every(file => file.startsWith(`${discovered}${path.sep}`)), 'the driver runs the discovered SDK tools');
      files.length = 0;
      assert.equal((await installInPlace({deviceSerial: serial, apk: artifact})).apkSHA256, artifactDigest);
      assert(files.length > 0 && files.every(file => file.startsWith(`${discovered}${path.sep}`)), 'the installer runs the discovered SDK tools');
      files.length = 0;
      await installInPlace({sdkRoot: dir, deviceSerial: serial, apk: artifact});
      assert(files.length > 0 && files.every(file => !file.startsWith(discovered)), 'an explicit sdkRoot wins over discovery');
    } finally {
      cp.execFile = mock;
      for (const [key, value] of [['ANDROID_HOME', saved.home], ['ANDROID_SDK_ROOT', saved.root], ['NINELIVES_ANDROID_TOOLS', saved.tools]]) {
        if (value === undefined) delete process.env[key]; else process.env[key] = value;
      }
    }
  } finally {
    for (const driver of opened) await driver.close().catch(() => {});
    cp.execFile = original.execFile; cp.spawn = original.spawn; global.fetch = original.fetch;
    if (original.scratch === undefined) delete process.env.NINELIVES_TARGET_SCRATCH_DIR; else process.env.NINELIVES_TARGET_SCRATCH_DIR = original.scratch;
    if (original.tmpdir === undefined) delete process.env.TMPDIR; else process.env.TMPDIR = original.tmpdir;
    await fs.rm(dir, {recursive: true, force: true});
  }
});

// Flutter-shaped controls: a test ID also matches the bare resource-id a
// framework reports, aliases reach a hint-only field and parts of a merged
// multi-line label, and the invalid state is read from content-invalid.
// Every query is generated, package-scoped and strict.
test('attached phone builds strict package-scoped queries for bare ids, hints, merged labels and the invalid state', async () => {
  const cp = require('node:child_process');
  const {EventEmitter} = require('node:events');
  const fs = require('node:fs/promises');
  const path = require('node:path');
  const os = require('node:os');
  const {randomUUID} = require('node:crypto');
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), '9l-phone-semantics-'));
  const original = {execFile: cp.execFile, spawn: cp.spawn, fetch: global.fetch, scratch: process.env.NINELIVES_TARGET_SCRATCH_DIR, tmpdir: process.env.TMPDIR};
  const appFocus = '  mCurrentFocus=Window{4d5e6f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}';
  let focusLine = appFocus;
  const finds = [];
  // Each find answers with element IDs: a control query from `found`
  // (consumed in order when it is a list of answers), a flag query from `flagged`.
  let found = ['ref-0'], flagged = [];
  const answer = value => Array.isArray(value[0]) ? (value.length > 1 ? value.shift() : value[0]) : value;
  const serial = `test-${randomUUID()}`;
  let driver;
  try {
    for (const [name, version] of Object.entries({appium: androidVersions.appium, 'appium-uiautomator2-driver': androidVersions.uiautomator2})) {
      await fs.mkdir(path.join(dir, 'node_modules', name), {recursive: true});
      await fs.writeFile(path.join(dir, 'node_modules', name, 'package.json'), JSON.stringify({version}));
    }
    process.env.NINELIVES_TARGET_SCRATCH_DIR = dir;
    process.env.TMPDIR = dir;
    cp.execFile = (file, args, options, callback) => {
      const command = args.slice(2);
      const script = command[1] === 'sh' ? command[3] : '';
      let result = '';
      if (command[0] === 'get-state') result = 'device';
      else if (command[1] === 'getprop') result = ({'ro.kernel.qemu': '', 'ro.build.version.sdk': '37', 'ro.build.version.release': '17', 'ro.product.cpu.abi': 'arm64-v8a'})[command[2]];
      else if (command[1] === 'pm' && command[2] === 'path') result = 'package:/data/app/test/base.apk';
      else if (script.includes('dumpsys window; dumpsys power')) result = 'showing=false\nmWakefulness=Awake';
      else if (script.includes('dumpsys window windows')) result = `  Window #1 Window{4d5e6f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}:\n${focusLine}\n9l-windows-end`;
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
    global.fetch = async (input, init) => {
      const url = String(input), body = init.body ? JSON.parse(init.body) : undefined;
      let value = null;
      if (url.endsWith('/status')) value = {ready: true};
      else if (url.endsWith('/session')) value = {sessionId: 'owned-session', capabilities: {'appium:udid': serial}};
      else if (url.endsWith('/elements')) {
        finds.push(body);
        value = answer(body.value.endsWith('[@content-invalid="true"]') ? flagged : found).map(ref => ({'element-6066-11e4-a52e-4f735466cecf': ref}));
      } else if (url.endsWith('/displayed')) value = true;
      return new Response(JSON.stringify({value}), {status: 200});
    };
    const {androidTargetDriver} = require('../dist/android');
    const context = () => ({signal: new AbortController().signal, deadlineMs: Date.now() + 30000});
    const base = {appId: 'phone', sdkRoot: dir, toolsRoot: dir, deviceSerial: serial, apkSHA256: 'a'.repeat(64), appPackage: 'dev.ninelives.fixture', activity: '.MainActivity'};
    // One matcher per alias; the UiSelector matchers refuse a backslash,
    // which the selector parser would pass through unescaped.
    for (const control of [{text: 'A', hint: 'B'}, {accessibilityIdContains: 'A', accessibilityIdSuffix: 'B'}, {className: 'android.widget.EditText'}, {hint: ''}, {hint: 'A\nB'},
      {text: 'C:\\path'}, {accessibilityIdSuffix: 'a\\Eb'}, {accessibilityIdContains: 'a\\'}, {placeholder: 'Email'}]) {
      assert.throws(() => androidTargetDriver({...base, controls: {field: control}}), /invalid_controls/, JSON.stringify(control));
    }
    assert.throws(() => androidTargetDriver({...base, controls: {'-field': {hint: 'Email'}}}), /invalid_controls/);
    driver = androidTargetDriver({...base, controls: {
      email: {hint: 'Email "work" address', className: 'android.widget.EditText'},
      path: {hint: 'C:\\Users'},
      quoted: {hint: `Say "it's" here`},
      unread: {accessibilityIdContains: '3 "unread"'},
      inbox: {accessibilityIdSuffix: 'Tab 2 of 4 (new)?', selected: true},
      'sign-in.title': {text: 'Sign in'},
    }});
    assert.equal(driver.deviceSerial(), undefined, 'no serial before the session opens');
    await driver.open(context());
    // The focused window's package, read-only; an unreadable dump is no state.
    assert.equal(await driver.foreground(context()), 'app');
    focusLine = '  mCurrentFocus=Window{9a8b7c u0 com.android.settings/com.android.settings.Settings}';
    assert.equal(await driver.foreground(context()), 'foreign');
    focusLine = '  mCurrentFocus=null';
    assert.equal(await driver.foreground(context()), 'none');
    focusLine = '';
    await assert.rejects(driver.foreground(context()), /unavailable_state/);
    focusLine = appFocus;
    assert.equal(driver.deviceSerial(), serial);
    const query = async id => { finds.length = 0; await driver.observeTestId(id, context()); return finds[0]; };
    // A test ID matches the prefixed or the bare resource-id, literally.
    assert.deepEqual(await query('login-button'), {using: '-android uiautomator',
      value: 'new UiSelector().packageName("dev.ninelives.fixture").resourceIdMatches("(?:\\Qdev.ninelives.fixture:id/\\E)?\\Qlogin-button\\E")'});
    assert.match((await query('form.email_2')).value, /\\Qform\.email_2\\E"\)$/);
    assert.match((await query('9lives')).value, /\\Q9lives\\E/);
    for (const id of ['-x', '.x', 'a b', 'a"b', 'a/b', 'a:b', 'x'.repeat(129)]) await assert.rejects(driver.observeTestId(id, context()), /invalid_resource_id/, id);
    assert.deepEqual(await query('email'), {using: 'xpath', value: '//*[@package="dev.ninelives.fixture"][@hint=\'Email "work" address\'][@class="android.widget.EditText"]'});
    assert.equal((await query('path')).value, '//*[@package="dev.ninelives.fixture"][@hint="C:\\Users"]');
    assert.equal((await query('quoted')).value, `//*[@package="dev.ninelives.fixture"][@hint=concat("Say ", '"', "it's", '"', " here")]`);
    // Quotes are escaped for the selector parser; metacharacters stay literal.
    assert.equal((await query('unread')).value, 'new UiSelector().packageName("dev.ninelives.fixture").descriptionContains("3 \\"unread\\"")');
    assert.equal((await query('inbox')).value, 'new UiSelector().packageName("dev.ninelives.fixture").descriptionMatches("(?s).*\\QTab 2 of 4 (new)?\\E").selected(true)');
    assert.equal((await query('sign-in.title')).value, 'new UiSelector().packageName("dev.ninelives.fixture").text("Sign in")');
    // invalid: the control resolves to one element, the same criteria are
    // checked for a node flagged content-invalid, and the control resolves
    // to that same element again.
    const [email] = await driver.observeTestId('email', context());
    finds.length = 0;
    assert.equal(await email.invalid(context()), false);
    assert.deepEqual(finds.map(f => f.value), [finds[0].value, `${finds[0].value}[@content-invalid="true"]`, finds[0].value]);
    flagged = ['ref-0'];
    assert.equal(await email.invalid(context()), true);
    const [inbox] = await driver.observeTestId('inbox', context());
    finds.length = 0;
    assert.equal(await inbox.invalid(context()), true);
    assert.equal(finds[1].value, `//*[@package="dev.ninelives.fixture"][substring(@content-desc, string-length(@content-desc) - string-length("Tab 2 of 4 (new)?") + 1) = "Tab 2 of 4 (new)?"][@selected="true"][@content-invalid="true"]`);
    const [bare] = await driver.observeTestId('login-button', context());
    finds.length = 0;
    await bare.invalid(context());
    assert.equal(finds[1].value, '//*[@package="dev.ninelives.fixture"][@resource-id="login-button" or @resource-id="dev.ninelives.fixture:id/login-button"][@content-invalid="true"]');
    // Between the requests the control vanished, became ambiguous or was
    // replaced, or another matching node is the flagged one: no state is
    // reported, in either direction.
    for (const [label, sequence, flags, reason] of [
      ['vanished', [['ref-0'], []], [], /missing_resource_id/],
      ['newly ambiguous', [['ref-0'], ['ref-0', 'ref-1']], ['ref-0'], /ambiguous_resource_id/],
      ['replaced by another node', [['ref-0'], ['ref-7']], [], /stale_element_reference/],
      ['another node flagged', [['ref-0'], ['ref-0']], ['ref-1'], /stale_element_reference/],
      ['two nodes flagged', [['ref-0'], ['ref-0']], ['ref-0', 'ref-1'], /stale_element_reference/],
    ]) {
      found = sequence.slice(); flagged = flags;
      await assert.rejects(email.invalid(context()), reason, label);
    }
    found = []; flagged = ['ref-0'];
    finds.length = 0;
    await assert.rejects(email.invalid(context()), /missing_resource_id/);
    assert.equal(finds.length, 1, 'no state read without a resolved control');
    found = ['ref-0', 'ref-1'];
    await assert.rejects(email.invalid(context()), /ambiguous_resource_id/);
    // A control that vanished between its lookup and its visibility read is
    // not visible; one that became ambiguous still fails.
    found = ['ref-0'];
    const [shown] = await driver.observeTestId('email', context());
    assert.equal(await shown.visible(context()), true);
    found = [];
    assert.equal(await shown.visible(context()), false);
    found = ['ref-0', 'ref-1'];
    await assert.rejects(shown.visible(context()), /ambiguous_resource_id/);
    await driver.close();
    assert.equal(driver.deviceSerial(), undefined, 'no serial after close');
  } finally {
    await driver?.close();
    cp.execFile = original.execFile; cp.spawn = original.spawn; global.fetch = original.fetch;
    if (original.scratch === undefined) delete process.env.NINELIVES_TARGET_SCRATCH_DIR; else process.env.NINELIVES_TARGET_SCRATCH_DIR = original.scratch;
    if (original.tmpdir === undefined) delete process.env.TMPDIR; else process.env.TMPDIR = original.tmpdir;
    await fs.rm(dir, {recursive: true, force: true});
  }
});

// Biometrics are an owned-emulator opt-in: a phone never gets a sensor to
// touch, and the snapshot name is checked before anything starts.
test('biometrics are declared on an owned emulator only and offer the sensor only there', () => {
  const {androidTargetDriver} = require('../dist/android');
  const owned = {appId: 'bio', sdkRoot: '/tmp', toolsRoot: '/tmp', avd: '9l_biometric_API_35', apk: '/tmp/app.apk', apkSHA256: 'a'.repeat(64), appPackage: 'dev.ninelives.fixture', activity: '.MainActivity'};
  const phone = {appId: 'bio', sdkRoot: '/tmp', toolsRoot: '/tmp', deviceSerial: 'R5CT1234', apkSHA256: 'a'.repeat(64), appPackage: 'dev.ninelives.fixture', activity: '.MainActivity'};
  assert.equal(typeof androidTargetDriver({...owned, biometrics: {snapshot: '9l-biometric'}}).fingerprint, 'function');
  assert.equal(androidTargetDriver(owned).fingerprint, undefined, 'no sensor without the opt-in');
  assert.equal(androidTargetDriver(phone).fingerprint, undefined, 'no sensor on a phone');
  // The portable biometric() is offered exactly where the sensor is.
  assert.equal(typeof androidTargetDriver({...owned, biometrics: {snapshot: '9l-biometric'}}).biometric, 'function');
  assert.equal(androidTargetDriver(owned).biometric, undefined, 'no biometric without the opt-in');
  assert.equal(androidTargetDriver(phone).biometric, undefined, 'no biometric on a phone');
  for (const biometrics of [{snapshot: ''}, {snapshot: 'a b'}, {snapshot: '../x'}, {snapshot: '..'}, {snapshot: '.'}, {snapshot: '-x'}, {snapshot: 'x'.repeat(65)}, {snapshot: '9l', pin: '1111'}, {}, true, null]) {
    assert.throws(() => androidTargetDriver({...owned, biometrics}), /invalid_configuration/, JSON.stringify(biometrics));
  }
  assert.throws(() => androidTargetDriver({...phone, biometrics: {snapshot: '9l-biometric'}}), /invalid_configuration/, 'a phone cannot declare biometrics');
});

// The owned emulator boots the declared snapshot read-only, and a snapshot
// that resumes locked or without an enrolled fingerprint stops the test as
// a setup mismatch before the APK is installed or a session starts.
// Owned emulators bind their console handshake to a Unix socket, which the
// driver does not support on Windows hosts (Android on Windows is unqualified).
test('owned emulator verifies snapshots before any install or session', {skip: process.platform === 'win32' && 'owned emulators use a Unix-socket console handshake; Windows hosts are unqualified'}, async t => {
  const cp = require('node:child_process');
  const net = require('node:net');
  const {EventEmitter} = require('node:events');
  const fs = require('node:fs/promises');
  const path = require('node:path');
  const os = require('node:os');
  const {createHash} = require('node:crypto');
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), '9l-bio-'));
  const original = {execFile: cp.execFile, spawn: cp.spawn, fetch: global.fetch, scratch: process.env.NINELIVES_TARGET_SCRATCH_DIR};
  const apk = path.join(dir, 'app.apk');
  await fs.writeFile(apk, 'synthetic apk bytes');
  const apkSHA256 = createHash('sha256').update('synthetic apk bytes').digest('hex');
  let device = {state: 'showing=false\nmWakefulness=Awake', fingerprint: '{"prints":[{"id":0,"count":1}]}'};
  const commands = [], spawned = [];
  let sessions = 0;
  try {
    for (const [name, version] of Object.entries({appium: androidVersions.appium, 'appium-uiautomator2-driver': androidVersions.uiautomator2})) {
      await fs.mkdir(path.join(dir, 'node_modules', name), {recursive: true});
      await fs.writeFile(path.join(dir, 'node_modules', name, 'package.json'), JSON.stringify({version}));
    }
    process.env.NINELIVES_TARGET_SCRATCH_DIR = dir;
    cp.execFile = (file, args, options, callback) => {
      commands.push(args.join(' '));
      const script = args[2] === 'shell' && args[3] === 'sh' ? args[5] : '';
      let result = '';
      if (/aapt2(\.exe)?$/.test(file)) result = args.at(-1).endsWith('agent.apk') ?
        "package: name='dev.ninelives.agent'" : "package: name='dev.ninelives.fixture' versionCode='7'";
      else if (args.includes('sys.boot_completed')) result = '1';
      else if (args.at(-1)?.includes('mGlobalConfiguration')) result = configurationReplies.shift() ?? settledConfiguration;
      else if (args.includes('/proc/sys/kernel/random/boot_id')) result = device.boot;
      else if (args.includes('id') && args.includes('-u')) result = device.user;
      else if (args.includes('packages')) result = device.packages;
      else if (script.includes('dumpsys window; dumpsys power')) result = device.state;
      else if (script.includes('dumpsys fingerprint')) result = device.fingerprint;
      queueMicrotask(() => callback(null, result, ''));
      return new EventEmitter();
    };
    cp.spawn = (file, args) => {
      spawned.push([path.basename(file).replace(/\.exe$/, ''), ...args]);
      const child = new EventEmitter(); child.pid = 4321; child.exitCode = null; child.signalCode = null;
      child.kill = signal => { child.signalCode = signal; queueMicrotask(() => child.emit('exit')); return true; };
      // The emulator reports its console port to the private handshake socket.
      const report = args.indexOf('-report-console');
      if (report >= 0) setImmediate(() => { const socket = net.connect(args[report + 1].slice('unix:'.length), () => socket.end('5554')); });
      return child;
    };
    global.fetch = async () => { sessions++; return new Response(JSON.stringify({value: {ready: true}}), {status: 200}); };
    const {androidTargetDriver} = require('../dist/android');
    const options = {appId: 'bio', sdkRoot: dir, toolsRoot: dir, avd: '9l_biometric_API_35', apk, apkSHA256, appPackage: 'dev.ninelives.fixture', activity: '.MainActivity', biometrics: {snapshot: '9l-biometric'}};
    const context = () => ({signal: new AbortController().signal, deadlineMs: Date.now() + 30000});
    for (const [label, state] of [
      ['locked', {state: 'showing=true\nmWakefulness=Awake', fingerprint: '{"prints":[{"id":0,"count":1}]}'}],
      ['unenrolled', {state: 'showing=false\nmWakefulness=Awake', fingerprint: '{"prints":[{"id":0,"count":0}]}'}],
      ['no fingerprint service', {state: 'showing=false\nmWakefulness=Awake', fingerprint: "Can't find service: fingerprint"}],
    ]) {
      device = state; commands.length = 0; spawned.length = 0; sessions = 0;
      const driver = androidTargetDriver(options);
      await assert.rejects(driver.open(context()), error => error.record?.classification === 'mismatch' && error.record?.reason === 'biometrics-unavailable', label);
      await driver.close();
      const emulator = spawned.find(args => args[0] === 'emulator');
      assert(emulator && emulator.includes('-read-only') && emulator.join(' ').includes('-snapshot 9l-biometric -no-snapshot-save') && !emulator.includes('-no-snapshot'), `${label}: boots the snapshot read-only`);
      assert(!commands.some(command => / install /.test(` ${command} `)), `${label}: nothing installed`);
      assert(!spawned.some(args => args[0] !== 'emulator'), `${label}: no Appium server started`);
      assert.equal(sessions, 0, `${label}: no session`);
    }
    // An unlocked, enrolled snapshot gets past the check to the install.
    device = {state: 'showing=false\nmWakefulness=Awake', fingerprint: '{"prints":[{"id":0,"count":1}]}'};
    commands.length = 0;
    const driver = androidTargetDriver(options);
    await driver.open({signal: new AbortController().signal, deadlineMs: Date.now() + 3000}).catch(() => {});
    await driver.close();
    assert(commands.some(command => command.includes(' install ')), 'a usable snapshot proceeds to the install');

    await t.test('native snapshots must resume the pinned boot without the app or agent', async () => {
      const {nativeAndroidTargetDriver} = require('../dist/android');
      const boot = '00112233-4455-6677-8899-aabbccddeeff';
      const snapshot = {name: 'clean', bootIdSHA256: createHash('sha256').update(boot).digest('hex')};
      const {toolsRoot, biometrics, ...base} = options;
      const config = {...base, agentAPK: apk, agentSHA256: apkSHA256};
      for (const gpu of [null, [], 'host -wipe-data', 'swiftshader_indirect', false])
        assert.throws(() => nativeAndroidTargetDriver({...config, gpu}), /invalid_configuration/);
      assert.throws(() => androidTargetDriver({...base, snapshot}), /invalid_configuration/);
      for (const bad of [null, [], 'clean', {}, {...snapshot, name:'../a'}, {...snapshot, name:'-wipe-data'},
        {...snapshot, unknown:true}, {...snapshot, name:'x'.repeat(65)}, {...snapshot, bootIdSHA256:'short'}]) {
        assert.throws(() => nativeAndroidTargetDriver({...config, snapshot:bad}), /invalid_configuration/);
      }
      for (const user of ['0', '2000']) {
        device = {boot, user};
        commands.length = 0;
        const instance = nativeAndroidTargetDriver({...config, emulatorRoot:true});
        try {
          // The fake signer stops the successful root case at build identity.
          await assert.rejects(instance.open(context()));
        } finally { await instance.close(); }
        const root = commands.findIndex(cmd => cmd.endsWith(' root'));
        const reconnect = commands.findIndex(cmd => cmd.endsWith(' wait-for-device'));
        assert(root >= 0 && reconnect > root);
        assert.equal(commands.filter(cmd => cmd.includes('boot_id')).length, 2);
        assert.equal(commands.some(cmd => cmd.includes(' install ')), user === '0');
      }
      const clean = 'package:android\npackage:com.android.settings';
      for (const [saved, packages, stage, gpu] of [
        [boot.replace('0', '1'), clean, 'snapshot_boot'], ['', clean, 'snapshot_boot'],
        [boot, '', 'snapshot_packages'], [boot, clean + '\nunreadable', 'snapshot_packages'],
        [boot, clean + '\npackage:dev.ninelives.fixture', 'snapshot_packages'],
        [boot, clean + '\npackage:dev.ninelives.agent', 'snapshot_packages'],
        [boot, clean, 'build_identity'], [undefined, '', 'build_identity'],
        ...['host', 'auto', 'swiftshader'].map(gpu => [undefined, '', 'build_identity', gpu]),
      ]) {
        device = {boot:saved, packages};
        commands.length = 0;
        spawned.length = 0;
        const chosen = saved === undefined ? undefined : {...snapshot};
        const instance = nativeAndroidTargetDriver({...config, snapshot: chosen, gpu});
        if (chosen) chosen.name = 'changed-after-creation';
        try {
          // The fake SDK cannot identify the app signer after installation.
          await assert.rejects(instance.open(context()), e => e.message.endsWith('open_failed_' + stage));
        } finally { await instance.close(); }
        const emulator = spawned[0];
        assert.ok(emulator.includes('-read-only'));
        assert.equal(emulator.includes('-no-snapshot'), !chosen);
        assert.equal(emulator.includes('-no-boot-anim'), !chosen);
        assert.equal(emulator.filter(arg => arg === '-gpu').length, 1);
        assert.equal(emulator[emulator.indexOf('-gpu') + 1], !gpu || gpu === 'swiftshader' ? 'swiftshader_indirect' : gpu);
        assert.equal(emulator.join(' ').includes('-snapshot clean -no-snapshot-save'), !!chosen);
        assert.equal(commands.some(cmd => cmd.includes('boot_id')), !!chosen);
        assert.equal(commands.some(cmd => cmd.endsWith(' root')), false);
        assert.equal(commands.some(cmd => cmd.includes(' install ')), stage === 'build_identity');
        assert.equal(commands.some(cmd => cmd.includes('am start')), false);
      }
    });
  } finally {
    cp.execFile = original.execFile; cp.spawn = original.spawn; global.fetch = original.fetch;
    if (original.scratch === undefined) delete process.env.NINELIVES_TARGET_SCRATCH_DIR; else process.env.NINELIVES_TARGET_SCRATCH_DIR = original.scratch;
    await fs.rm(dir, {recursive: true, force: true});
  }
});

// fill focuses the field with a touch before replacing its text, and submit
// sends the done action only while that field reports focus.
test('fill focuses the field and submit sends the done action only to the focused field', async () => {
  const cp = require('node:child_process');
  const {EventEmitter} = require('node:events');
  const fs = require('node:fs/promises');
  const path = require('node:path');
  const os = require('node:os');
  const {randomUUID} = require('node:crypto');
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), '9l-fill-'));
  const original = {execFile: cp.execFile, spawn: cp.spawn, fetch: global.fetch, scratch: process.env.NINELIVES_TARGET_SCRATCH_DIR, tmpdir: process.env.TMPDIR};
  const requests = [];
  let focused = 'true', kind = 'android.widget.EditText', found = ['ref-0'], typed = ['ref-0'];
  const serial = `test-${randomUUID()}`;
  let driver;
  try {
    for (const [name, version] of Object.entries({appium: androidVersions.appium, 'appium-uiautomator2-driver': androidVersions.uiautomator2})) {
      await fs.mkdir(path.join(dir, 'node_modules', name), {recursive: true});
      await fs.writeFile(path.join(dir, 'node_modules', name, 'package.json'), JSON.stringify({version}));
    }
    process.env.NINELIVES_TARGET_SCRATCH_DIR = dir;
    process.env.TMPDIR = dir;
    cp.execFile = (file, args, options, callback) => {
      const command = args.slice(2);
      const script = command[1] === 'sh' ? command[3] : '';
      let result = '';
      if (command[0] === 'get-state') result = 'device';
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
    global.fetch = async (input, init) => {
      const url = String(input), body = init.body ? JSON.parse(init.body) : undefined;
      let value = null;
      if (url.endsWith('/status')) value = {ready: true};
      else if (url.endsWith('/session')) value = {sessionId: 'owned-session', capabilities: {'appium:udid': serial}};
      else if (url.endsWith('/elements')) value = (body.using === 'xpath' && body.value.endsWith('[@input-type and @input-type!="0"]') ? typed : found).map(ref => ({'element-6066-11e4-a52e-4f735466cecf': ref}));
      else if (url.endsWith('/attribute/focused')) value = focused;
      else if (url.endsWith('/attribute/class')) value = kind;
      requests.push({path: url.replace(/^.*\/session\/owned-session/, ''), body});
      return new Response(JSON.stringify({value}), {status: 200});
    };
    const {androidTargetDriver} = require('../dist/android');
    const context = () => ({signal: new AbortController().signal, deadlineMs: Date.now() + 30000});
    driver = androidTargetDriver({appId: 'phone', sdkRoot: dir, toolsRoot: dir, deviceSerial: serial, apkSHA256: 'a'.repeat(64), appPackage: 'dev.ninelives.fixture', activity: '.MainActivity'});
    await driver.open(context());
    const [field] = await driver.observeTestId('email-field', context());
    requests.length = 0;
    await field.fill('ada@example.test', context());
    // A text field's class is read, then it is touched and its text replaced;
    // the value never leaves the request body.
    assert.deepEqual(requests.filter(r => !r.path.endsWith('/elements')).map(r => r.path), ['/element/ref-0/attribute/class', '/element/ref-0/click', '/element/ref-0/clear', '/element/ref-0/value']);
    assert.deepEqual(requests.at(-1).body, {text: 'ada@example.test'});
    // submit uses the element the fill resolved, without looking the alias
    // up again: a text alias no longer matches after the fill.
    requests.length = 0; found = [];
    await field.submit(context());
    assert(!requests.some(r => r.path.endsWith('/elements')), 'submit after fill does not look the control up again');
    assert.deepEqual(requests.at(-1), {path: '/execute/sync', body: {script: 'mobile: performEditorAction', args: [{action: 'done'}]}});
    found = ['ref-0'];
    // A control that is not a text field is never touched: a tap on a button
    // a selector wrongly named would run its action.
    kind = 'android.widget.Button'; typed = [];
    const [button] = await driver.observeTestId('send', context());
    requests.length = 0;
    await assert.rejects(button.fill('5', context()), /not_editable/);
    assert(!requests.some(r => /\/(click|clear|value)$/.test(r.path)), 'no touch, clear or text on a non-editable control');
    // A custom view that reports an input type on this element is a field;
    // an input type on another element is not.
    kind = 'com.example.CustomField'; typed = ['ref-0'];
    await button.fill('5', context());
    typed = ['ref-9'];
    await assert.rejects(button.fill('5', context()), /not_editable/);
    kind = 'android.widget.EditText'; typed = ['ref-0'];
    for (const value of ['false', false, null, 'yes']) {
      focused = value; requests.length = 0;
      await assert.rejects(field.submit(context()), /field_not_focused/, String(value));
      assert(!requests.some(r => r.path === '/execute/sync'), `${value}: no done action without focus`);
    }
  } finally {
    await driver?.close();
    cp.execFile = original.execFile; cp.spawn = original.spawn; global.fetch = original.fetch;
    if (original.scratch === undefined) delete process.env.NINELIVES_TARGET_SCRATCH_DIR; else process.env.NINELIVES_TARGET_SCRATCH_DIR = original.scratch;
    if (original.tmpdir === undefined) delete process.env.TMPDIR; else process.env.TMPDIR = original.tmpdir;
    await fs.rm(dir, {recursive: true, force: true});
  }
});

// On an owned emulator, an APK the device cannot run is a setup mismatch
// read from the APK before install; a build already in the AVD that blocks
// an in-place update is uninstalled and the declared APK installed fresh;
// any other install failure is named by adb's code only.
test('owned emulator checks the APK against the device, replaces a blocking installed build and names install failures', {skip: process.platform === 'win32' && 'owned emulators use a Unix-socket console handshake; Windows hosts are unqualified'}, async t => {
  const cp = require('node:child_process');
  const net = require('node:net');
  const {EventEmitter} = require('node:events');
  const fs = require('node:fs/promises');
  const path = require('node:path');
  const os = require('node:os');
  const {createHash} = require('node:crypto');
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), '9l-install-'));
  const original = {execFile: cp.execFile, spawn: cp.spawn, fetch: global.fetch, scratch: process.env.NINELIVES_TARGET_SCRATCH_DIR};
  const apk = path.join(dir, 'app.apk');
  await fs.writeFile(apk, 'synthetic apk bytes');
  const apkSHA256 = createHash('sha256').update('synthetic apk bytes').digest('hex');
  let badging = '', installs = [], commands = [];
  try {
    for (const [name, version] of Object.entries({appium: androidVersions.appium, 'appium-uiautomator2-driver': androidVersions.uiautomator2})) {
      await fs.mkdir(path.join(dir, 'node_modules', name), {recursive: true});
      await fs.writeFile(path.join(dir, 'node_modules', name, 'package.json'), JSON.stringify({version}));
    }
    process.env.NINELIVES_TARGET_SCRATCH_DIR = dir;
    cp.execFile = (file, args, options, callback) => {
      commands.push(args.slice(2).join(' '));
      let result = '', error = null, stderr = '';
      if (/aapt2(\.exe)?$/.test(file)) result = badging;
      else if (args.includes('sys.boot_completed')) result = '1';
      else if (args.at(-1)?.includes('mGlobalConfiguration')) result = configurationReplies.shift() ?? settledConfiguration;
      else if (args.includes('ro.build.version.sdk')) result = '35';
      else if (args.includes('ro.product.cpu.abilist')) result = 'arm64-v8a';
      else if (args[2] === 'install') {
        const next = installs.shift() ?? {ok: true};
        if (next.ok) result = 'Success';
        else { error = Object.assign(new Error('Command failed'), {code: 1}); result = next.stdout ?? ''; stderr = next.stderr ?? ''; }
      } else if (args[2] === 'uninstall') result = 'Success';
      queueMicrotask(() => callback(error, result, stderr));
      return new EventEmitter();
    };
    cp.spawn = (file, args) => {
      const child = new EventEmitter(); child.pid = 4321; child.exitCode = null; child.signalCode = null;
      child.kill = signal => { child.signalCode = signal; queueMicrotask(() => child.emit('exit')); return true; };
      const report = args.indexOf('-report-console');
      if (report >= 0) setImmediate(() => { const socket = net.connect(args[report + 1].slice('unix:'.length), () => socket.end('5554')); });
      return child;
    };
    global.fetch = async () => new Response(JSON.stringify({value: {ready: true}}), {status: 200});
    const {androidTargetDriver} = require('../dist/android');
    const options = {appId: 'own', sdkRoot: dir, toolsRoot: dir, avd: 'QualityMax_API_35', apk, apkSHA256, appPackage: 'dev.ninelives.fixture', activity: '.MainActivity'};
    const context = () => ({signal: new AbortController().signal, deadlineMs: Date.now() + 30000});
    const open = async () => { const driver = androidTargetDriver(options); try { await driver.open(context()); } finally { await driver.close(); } };
    const base = "package: name='dev.ninelives.fixture' versionCode='7'\n";
    const ran = name => commands.filter(command => command.startsWith(name)).length;
    // A minimum SDK or native code the device lacks: classified before install.
    for (const [label, apkBadging, reason] of [
      ['min sdk', `${base}minSdkVersion:'99'\n`, 'build-sdk'],
      ['min sdk, older aapt', `${base}sdkVersion:'99'\n`, 'build-sdk'],
      ['abi', `${base}sdkVersion:'26'\nnative-code: 'x86' 'armeabi-v7a'\n`, 'build-abi'],
    ]) {
      badging = apkBadging; commands = []; installs = [];
      await assert.rejects(open(), error => error.record?.classification === 'mismatch' && error.record?.reason === reason, label);
      assert.equal(ran('install'), 0, `${label}: nothing installed`);
    }
    // An unreadable device API or ABI list decides nothing: the install runs.
    badging = `${base}sdkVersion:'99'\nnative-code: 'x86'\n`; commands = []; installs = [{ok: true}];
    const real = cp.execFile;
    cp.execFile = (file, args, options, callback) => args.includes('ro.build.version.sdk') || args.includes('ro.product.cpu.abilist')
      ? (queueMicrotask(() => callback(null, '', '')), new EventEmitter()) : real(file, args, options, callback);
    await assert.rejects(open(), /open_failed_build_identity/);
    cp.execFile = real;
    assert.equal(ran('install'), 1, 'unreadable device facts: install attempted');
    // A matching ABI among several, and no native code at all, both install.
    for (const apkBadging of [`${base}sdkVersion:'26'\nnative-code: 'x86_64' 'arm64-v8a'\n`, `${base}sdkVersion:'26'\n`]) {
      badging = apkBadging; commands = []; installs = [{ok: true}];
      await assert.rejects(open(), /open_failed_build_identity/);
      assert.equal(ran('install'), 1);
    }
    badging = `${base}sdkVersion:'26'\n`;
    // A newer or differently signed build in the AVD: uninstall, then install once more.
    for (const code of ['INSTALL_FAILED_VERSION_DOWNGRADE', 'INSTALL_FAILED_UPDATE_INCOMPATIBLE']) {
      commands = []; installs = [{ok: false, stdout: `Performing Push Install\nFailure [${code}: Package dev.ninelives.fixture new version code 7 is older than installed 8]`}, {ok: true}];
      await assert.rejects(open(), /open_failed_build_identity/, code);
      assert.deepEqual(commands.filter(command => /^(install|uninstall) /.test(command)).map(command => command.split(' ')[0]), ['install', 'uninstall', 'install'], code);
    }
    // Still refused after the replacement: named, never retried again.
    commands = []; installs = [{ok: false, stdout: 'Failure [INSTALL_FAILED_VERSION_DOWNGRADE]'}, {ok: false, stdout: 'Failure [INSTALL_FAILED_VERSION_DOWNGRADE]'}];
    await assert.rejects(open(), /open_failed_apk_install_version_downgrade$/);
    assert.equal(ran('install'), 2);
    // Another failure is named by its code alone, without an uninstall.
    commands = []; installs = [{ok: false, stderr: 'Failure [INSTALL_FAILED_INSUFFICIENT_STORAGE: /data/app/private path]'}];
    await assert.rejects(open(), error => /open_failed_apk_install_insufficient_storage$/.test(error.message) && !error.message.includes('/data'));
    assert.equal(ran('uninstall'), 0);
    // No code at all (a package manager exception): the generic stage.
    commands = []; installs = [{ok: false, stderr: 'Exception occurred while executing install: java.lang.IllegalArgumentException'}];
    await assert.rejects(open(), /open_failed_apk_install$/);

    await t.test('native clean open clears verified app data before the only launch', async t => {
      const {nativeAndroidTargetDriver} = require('../dist/android');
      const {toolsRoot, ...emulator} = options;
      const previous = process.env.NINELIVES_TARGET_SOCKET_DIR;
      process.env.NINELIVES_TARGET_SOCKET_DIR = dir;
      t.after(() => {
        if (previous === undefined) delete process.env.NINELIVES_TARGET_SOCKET_DIR;
        else process.env.NINELIVES_TARGET_SOCKET_DIR = previous;
      });
      t.mock.method(require('../dist/android-agent'), 'connectAndroidAgent', async () => ({close() {}}));
      let clearReply, barrierReply, digest, gateway = [];
      t.mock.method(cp, 'execFile', (file, args, opts, callback) => {
        const cmd = args.slice(2).join(' ');
        let result;
        if (cmd.includes('10.0.2.2')) {
          commands.push('gateway');
          const reply = gateway.length > 1 ? gateway.shift() : gateway[0];
          queueMicrotask(() => reply === 'fails' ? callback(Error('private adb detail'), '', '') : callback(null, reply, ''));
          return new EventEmitter();
        }
        if (args.at(-1)?.endsWith('agent.apk') && /aapt2$/.test(file)) result = "package: name='dev.ninelives.agent'";
        else if (/apksigner$/.test(file)) result = 'Signer #1 certificate SHA-256 digest: ' + apkSHA256;
        else if (cmd.startsWith('shell pm path ')) result = 'package:/data/app/test/base.apk';
        else if (cmd.startsWith('shell sha256sum ')) result = digest;
        else if (cmd.startsWith('shell pm clear ')) result = clearReply;
        else if (cmd === 'shell am wait-for-broadcast-barrier --flush-broadcast-loopers') result = barrierReply;
        // A failed launch must never cause a retry or relaunch.
        else if (cmd.startsWith('shell am start ')) result = 'Status: timeout';
        else return real(file, args, opts, callback);
        commands.push(cmd);
        queueMicrotask(() => callback(null, result, ''));
        return new EventEmitter();
      });
      // Only a completed mismatch can name an incompatible build. A package
      // manager code or free-form detail must stay out of the public phase.
      const nativeOptions = {...emulator, agentAPK: apk, agentSHA256: apkSHA256};
      badging = `${base}sdkVersion:'99'\n`;
      const incompatible = nativeAndroidTargetDriver(nativeOptions);
      try {
        await assert.rejects(incompatible.open(context()), e => {
          assert.deepEqual(e.record, {classification: 'mismatch', reason: 'build-sdk', stage: 'open', phase: 'install'});
          return true;
        });
      } finally { await incompatible.close(); }
      badging = `${base}sdkVersion:'26'\n`;
      installs = [{ok: false, stderr: 'Failure [INSTALL_FAILED_INSUFFICIENT_STORAGE: synthetic detail]'}];
      const refused = nativeAndroidTargetDriver(nativeOptions);
      try {
        await assert.rejects(refused.open(context()), /open_failed_apk_install_insufficient_storage$/);
        assert.deepEqual(refused.setup(), {stage: 'open', phase: 'install', classification: 'unknown', reason: 'device-state-unknown'});
      } finally { await refused.close(); }
      // A failed adb command is one unclear answer of the gateway check, not
      // the end of it. The app starts only after two replies in a row.
      installs = [{ok: true}]; digest = apkSHA256;
      commands = []; gateway = ['fails', 'ping-error', 'ready', 'ready'];
      const settled = nativeAndroidTargetDriver({...nativeOptions, requireHostGateway: true});
      try {
        await assert.rejects(settled.open(context()), /open_failed_app_launch$/);
        assert.equal(ran('gateway'), 4);
        assert.equal(ran('shell am start '), 1);
      } finally { await settled.close(); }
      commands = []; gateway = ['fails'];
      const unclear = nativeAndroidTargetDriver({...nativeOptions, requireHostGateway: true});
      try {
        await assert.rejects(unclear.open({...context(), deadlineMs: Date.now() + 3000}), e => {
          assert.deepEqual(e.record, {classification: 'unknown', reason: 'gateway-adb-failed', stage: 'open', phase: 'gateway'});
          return !e.message.includes('private');
        });
        assert.ok(ran('gateway') > 1);
        assert.equal(ran('shell am start '), 0);
      } finally { await unclear.close(); }
      for (const [clean, reply, hash, stage, clears, launches, barrier = 'Test barrier passed'] of [
        [true, 'Success', 'f'.repeat(64), 'agent_install', 0, 0],
        [true, 'Failed', apkSHA256, 'clear_app_data', 1, 0],
        [true, '', apkSHA256, 'clear_app_data', 1, 0],
        [true, 'Success', apkSHA256, 'clear_app_data', 1, 0, ''],
        [true, 'Success', apkSHA256, 'clear_app_data', 1, 0, 'Unknown command'],
        [true, 'Success', apkSHA256, 'app_launch', 1, 1],
        [false, 'Failed', apkSHA256, 'app_launch', 0, 1],
      ]) {
        commands = []; clearReply = reply; barrierReply = barrier; digest = hash;
        const native = nativeAndroidTargetDriver(nativeOptions);
        const phase = stage === 'clear_app_data' && reply === 'Success' ? 'broadcast-barrier' : {agent_install: 'agent-install', clear_app_data: 'clear-data', app_launch: 'launch'}[stage];
        try {
          assert.equal(native.setup(), undefined);
          await assert.rejects(clean ? native.openClean(context()) : native.open(context()), e => e.message.endsWith('open_failed_' + stage));
          assert.deepEqual(native.setup(), {stage: 'open', phase, classification: 'unknown', reason: phase === 'launch' ? 'launch-invalid-report' : 'device-state-unknown'});
        } finally { await native.close(); }
        const durations = native.openTimings();
        assert.equal(Object.keys(durations).at(-1), phase);
        assert.equal('broadcast-barrier' in durations, !!clears && reply === 'Success');
        assert.equal('clear-data' in durations, !!clears);
        assert.equal(ran('shell pm clear '), clears);
        assert.equal(ran('shell am wait-for-broadcast-barrier'), Number(clears && reply === 'Success'));
        assert.equal(ran('shell am start '), launches);
        assert.equal(ran('shell am force-stop'), 0);
        if (clears) {
          const index = commands.indexOf('shell pm clear dev.ninelives.fixture');
          assert.equal(commands.slice(0, index).filter(cmd => cmd.startsWith('shell sha256sum ')).length, 2);
          assert.notEqual(index, -1);
          if (reply === 'Success') {
            const wait = commands.findIndex(cmd => cmd.startsWith('shell am wait-for-broadcast-barrier'));
            assert.ok(index < wait);
            if (launches) assert.ok(wait < commands.findIndex(cmd => cmd.startsWith('shell am start ')));
          }
        }
      }
      // An owned emulator launches only once its configuration has settled:
      // the profile's overlay enabled and two equal reads. An unreadable
      // configuration is named and nothing is launched.
      const avdHome = path.join(dir, 'avd-home'), avdDir = path.join(avdHome, 'q.avd');
      await fs.mkdir(avdDir, {recursive: true});
      await fs.writeFile(path.join(avdHome, 'QualityMax_API_35.ini'), `path=${avdDir}\n`);
      await fs.writeFile(path.join(avdDir, 'config.ini'), 'hw.device.manufacturer=Google\nhw.device.name=pixel_6\n');
      const line = sequence => settledConfiguration.split('\n')[0].replace('s.9 ', `s.${sequence} `);
      const overlay = on => `\n9l-overlay\n${on ? '[x]' : '[ ]'} com.android.internal.emulation.pixel_6`;
      const reads = () => commands.filter(cmd => cmd.includes('mGlobalConfiguration'));
      digest = apkSHA256; clearReply = 'Success'; barrierReply = 'Test barrier passed';
      for (const [label, home, replies, configurationReads, reason] of [
        ['unreadable', undefined, ['  mGlobalConfiguration={1.0}\n9l-overlay'], 1, 'launch-configuration-unsettled'],
        ['changing', undefined, [line(10) + '\n9l-overlay', line(11) + '\n9l-overlay'], 4, 'launch-invalid-report'],
        ['overlay pending', avdHome, [line(9) + overlay(false), line(9) + overlay(false), line(9) + overlay(true), line(9) + overlay(true)], 4, 'launch-invalid-report'],
      ]) {
        commands = []; configurationReplies.splice(0, Infinity, ...replies);
        const previousHome = process.env.ANDROID_AVD_HOME;
        if (home) process.env.ANDROID_AVD_HOME = home;
        const native = nativeAndroidTargetDriver(nativeOptions);
        try {
          await assert.rejects(native.openClean(context()), e => e.message.endsWith('open_failed_app_launch'), label);
          assert.deepEqual(native.setup(), {stage: 'open', phase: 'launch', classification: 'unknown', reason}, label);
        } finally { await native.close(); process.env.ANDROID_AVD_HOME = previousHome; }
        assert.equal(configurationReplies.length, 0, label);
        // The wait for the emulator is told apart from Android's own start.
        const parts = native.launchTimings();
        assert.deepEqual(Object.keys(parts), reason === 'launch-configuration-unsettled' ? ['settle'] : ['settle', 'start'], label);
        assert.ok(Math.abs(Object.values(parts).reduce((sum, ms) => sum + ms, 0) - native.openTimings().launch) <= 1, label);
        assert.equal(reads().length, configurationReads, label);
        assert.equal(reads().every(cmd => cmd.includes('emulation\\.pixel_6') === !!home), true, label);
        const launch = commands.findIndex(cmd => cmd.startsWith('shell am start '));
        assert.equal(ran('shell am start '), reason === 'launch-configuration-unsettled' ? 0 : 1, label);
        if (launch >= 0) assert.ok(commands.findLastIndex(cmd => cmd.includes('mGlobalConfiguration')) < launch, label);
      }
    });

    // The barrier prints a "Test barrier failed due to <queue>" progress line
    // about once a second while any broadcast queue is behind, naming device
    // processes. Only a final "Test barrier passed" lets the app start; a
    // barrier that errors, is interrupted or ends on anything else stops the
    // open before launch, is never retried, and no device text is surfaced.
    await t.test('native clean open launches only after a final barrier confirmation', async t => {
      const {nativeAndroidTargetDriver} = require('../dist/android');
      const {toolsRoot, ...emulator} = options;
      const previous = process.env.NINELIVES_TARGET_SOCKET_DIR;
      process.env.NINELIVES_TARGET_SOCKET_DIR = dir;
      t.after(() => {
        if (previous === undefined) delete process.env.NINELIVES_TARGET_SOCKET_DIR;
        else process.env.NINELIVES_TARGET_SOCKET_DIR = previous;
      });
      t.mock.method(require('../dist/android-agent'), 'connectAndroidAgent', async () => ({close() {}}));
      const progress = 'Test barrier failed due to 1234:com.example.private.queue/u0a99 runnable';
      let barrier, held;
      t.mock.method(cp, 'execFile', (file, args, opts, callback) => {
        const cmd = args.slice(2).join(' ');
        let result;
        if (args.at(-1)?.endsWith('agent.apk') && /aapt2$/.test(file)) result = "package: name='dev.ninelives.agent'";
        else if (/apksigner$/.test(file)) result = 'Signer #1 certificate SHA-256 digest: ' + apkSHA256;
        else if (cmd.startsWith('shell pm path ')) result = 'package:/data/app/test/base.apk';
        else if (cmd.startsWith('shell sha256sum ')) result = apkSHA256;
        else if (cmd.startsWith('shell pm clear ')) result = 'Success';
        else if (cmd.startsWith('shell am wait-for-broadcast-barrier')) {
          commands.push(cmd);
          if (barrier === 'hold') {
            // Like execFile with a signal: the child ends only when aborted.
            opts.signal.addEventListener('abort', () => callback(Object.assign(new Error('aborted'), {name: 'AbortError', code: 'ABORT_ERR'}), '', ''), {once: true});
            held();
          } else if (barrier instanceof Error) queueMicrotask(() => callback(barrier, 'Error: Unknown command: wait-for-broadcast-barrier', ''));
          else queueMicrotask(() => callback(null, barrier, ''));
          return new EventEmitter();
        }
        else if (cmd.startsWith('shell am start ')) result = 'Status: timeout';
        else return real(file, args, opts, callback);
        commands.push(cmd);
        queueMicrotask(() => callback(null, result, ''));
        return new EventEmitter();
      });
      const exitError = Object.assign(new Error('Command failed'), {code: 255});
      for (const [label, reply, stage] of [
        ['progress, then passed', `${progress}\n${progress}\nTest barrier passed`, 'app_launch'],
        ['CRLF progress, then passed', `${progress}\r\nTest barrier passed\r\n`, 'app_launch'],
        ['passed, then progress', `Test barrier passed\n${progress}`, 'clear_app_data'],
        ['progress only', progress, 'clear_app_data'],
        ['passed with trailing text', 'Test barrier passed early', 'clear_app_data'],
        ['idle, not barrier', 'All broadcast queues are idle!', 'clear_app_data'],
        ['command exits nonzero', exitError, 'clear_app_data'],
        ['interrupted while waiting', 'hold', undefined],
      ]) {
        commands = []; barrier = reply;
        const controller = new AbortController();
        held = () => setImmediate(() => controller.abort());
        const native = nativeAndroidTargetDriver({...emulator, agentAPK: apk, agentSHA256: apkSHA256});
        let error;
        try {
          await assert.rejects(native.openClean({signal: controller.signal, deadlineMs: Date.now() + 30000}), e => (error = e, true), label);
        } finally { await native.close(); }
        assert.equal(native.setup().phase, stage === 'app_launch' ? 'launch' : 'broadcast-barrier', label);
        if (stage) assert.ok(error.message.endsWith('open_failed_' + stage), `${label}: ${error.message}`);
        if (reply === exitError) assert.match(String(error.cause?.message ?? ''), /device_command_failed/, label);
        for (const leaked of ['com.example.private', 'Unknown command', 'u0a99']) {
          assert.ok(!error.message.includes(leaked) && !String(error.cause?.message ?? '').includes(leaked), `${label}: no device text`);
        }
        assert.equal(ran('shell pm clear '), 1, `${label}: one clear`);
        assert.equal(ran('shell am wait-for-broadcast-barrier'), 1, `${label}: barrier never retried`);
        assert.equal(ran('shell am start '), stage === 'app_launch' ? 1 : 0, `${label}: launch only after a final confirmation`);
        assert.equal(ran('shell am force-stop'), 0, label);
        const wait = commands.findIndex(cmd => cmd.startsWith('shell am wait-for-broadcast-barrier'));
        assert.ok(commands.indexOf('shell pm clear dev.ninelives.fixture') < wait, `${label}: clear precedes barrier`);
        assert.ok(commands.slice(wait + 1).every(cmd => !cmd.startsWith('shell pm clear ')), `${label}: nothing clears after the barrier`);
      }
    });

    // Reset repeats the clean start on an open driver: force-stop, clear,
    // barrier, then relaunch. A clear or barrier that fails, errors or is
    // interrupted rejects the reset by name before any relaunch, is never
    // retried, and surfaces no device text.
    await t.test('native emulator lifecycle and Back', async t => {
      const {nativeAndroidTargetDriver} = require('../dist/android');
      const {toolsRoot, ...emulator} = options;
      const previous = process.env.NINELIVES_TARGET_SOCKET_DIR;
      process.env.NINELIVES_TARGET_SOCKET_DIR = dir;
      t.after(() => {
        if (previous === undefined) delete process.env.NINELIVES_TARGET_SOCKET_DIR;
        else process.env.NINELIVES_TARGET_SOCKET_DIR = previous;
      });
      let owned = true, probe;
      t.mock.method(require('../dist/android-agent'), 'connectAndroidAgent', async () => ({
        close() { if (probe) probe.closed = true; },
        async call(_context, op) {
          assert.equal(op, 'snapshot');
          if (probe) probe.snapshots++;
          return [String(owned)];
        },
      }));
      const progress = 'Test barrier failed due to 1234:com.example.private.queue/u0a99 runnable';
      const focused = "  FocusedWindows:\n    displayId=0, name='a1b2 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity'\n9l-input-end";
      const props = {'ro.build.version.sdk': '35', 'ro.build.version.release': '15', 'ro.product.cpu.abi': 'x86_64', 'ro.product.cpu.abilist': 'x86_64'};
      const success = 'Status: ok\nActivity: dev.ninelives.fixture/.MainActivity\nComplete';
      let launchReply = success, focus = focused, running = false;
      const stopClear = "shell sh -c 'am force-stop dev.ninelives.fixture && pm clear dev.ninelives.fixture'";
      let clearReply = 'Success', barrier = 'Test barrier passed', held = () => {};
      t.mock.method(cp, 'execFile', (file, args, opts, callback) => {
        const cmd = args.slice(2).join(' ');
        let result;
        if (/emulator$/.test(file) && args[0] === '-version') result = 'Android emulator version 35.2.10.0 (build_id 1)';
        else if (args.at(-1)?.endsWith('agent.apk') && /aapt2$/.test(file)) result = "package: name='dev.ninelives.agent'";
        else if (/apksigner$/.test(file)) result = 'Signer #1 certificate SHA-256 digest: ' + apkSHA256;
        else if (cmd.startsWith('shell getprop ') && Object.hasOwn(props, args.at(-1))) result = props[args.at(-1)];
        else if (cmd.startsWith('shell pm path ')) result = 'package:/data/app/test/base.apk';
        else if (cmd.startsWith('shell sha256sum ')) result = apkSHA256;
        else if (cmd === stopClear || cmd.startsWith('shell pm clear ')) {
          if (clearReply instanceof Error) {
            commands.push(cmd);
            queueMicrotask(() => callback(clearReply, 'Success', 'Error: com.example.private'));
            return new EventEmitter();
          }
          result = clearReply;
        }
        else if (cmd.startsWith('shell am wait-for-broadcast-barrier')) {
          commands.push(cmd);
          if (barrier === 'hold') {
            opts.signal.addEventListener('abort', () => callback(Object.assign(new Error('aborted'), {name: 'AbortError', code: 'ABORT_ERR'}), '', ''), {once: true});
            held();
          } else if (barrier instanceof Error) queueMicrotask(() => callback(barrier, 'Error: Unknown command: wait-for-broadcast-barrier', ''));
          else queueMicrotask(() => callback(null, barrier, ''));
          return new EventEmitter();
        }
        else if (cmd.startsWith('shell am start ')) {
          commands.push(cmd);
          queueMicrotask(() => callback(probe?.label === 'nonzero' ? new Error('private') : null, launchReply,
            probe?.label === 'stderr' ? 'Error: private' : ''));
          return new EventEmitter();
        } else if (cmd.includes('dumpsys activity activities')) {
          probe.budgets.push(opts.timeout);
          result = probe.reads.shift();
          assert.ok(result, probe.label);
          if (probe.label === 'aborted') probe.controller.abort();
          if (probe.label === 'no budget') probe.expire();
        }
        else if (cmd.includes('pidof dev.ninelives.fixture')) result = running ? '123' : '';
        else if (cmd === 'shell input keyevent KEYCODE_BACK') result = '';
        else if (cmd.startsWith('shell am force-stop ')) result = '';
        else if (cmd.includes('dumpsys input')) result = focus;
        else return real(file, args, opts, callback);
        commands.push(cmd);
        queueMicrotask(() => callback(null, result, ''));
        return new EventEmitter();
      });
      await t.test('only a clean, matching late frame may complete an expired Android wait', async t => {
        const late = 'Starting: Intent { synthetic }\r\nStatus: timeout\r\nLaunchState: UNKNOWN (-1)\r\nActivity: dev.ninelives.fixture/.MainActivity\r\nWaitTime: 10500\r\nComplete';
        const record = 'ActivityRecord{abc u0 dev.ninelives.fixture/.MainActivity t8}';
        const pending = [
          'topResumedActivity=' + record, 'Hist  #0: ' + record,
          'app=ProcessRecord{def 123:dev.ninelives.fixture/u0a123}', 'state=RESUMED',
          'reportedDrawn=false', 'reportedDrawn=true', '9l-draw-end',
        ].join('\n');
        const drawn = pending.replace('false', 'true');
        for (const [label, report, reads, expected, clean = true] of [
          ['draw after focus', late, [pending, drawn, drawn], undefined],
          ['not clean', late, [], 'launch-am-timeout', false],
          ['truncated', late.slice(0, -1), [], 'launch-invalid-report'],
          ['duplicate', late + '\nStatus: ok', [], 'launch-invalid-report'],
          ['wrong activity', late.replace('MainActivity', 'Other'), [], 'launch-activity-mismatch'],
          ['stderr', success, [], 'launch-rejected'],
          ['nonzero', success, [], 'launch-command-failed'],
          ['same package, other activity', late, [drawn.replaceAll('MainActivity', 'Other')], 'launch-activity-unverified'],
          ['missing marker', late, [drawn.slice(0, -1)], 'launch-activity-unverified'],
          ['different task', late, [drawn.replace('t8', 't9')], 'launch-activity-unverified'],
          ['stopped', late, [drawn.replace('RESUMED', 'STOPPED')], 'launch-activity-unverified'],
          ['replaced process', late, [drawn, drawn.replace('123:', '124:')], 'launch-activity-unverified'],
          ['lost window', late, [drawn], 'launch-window-unverified'],
          ['foreign focus', late, [drawn], 'launch-window-unverified'],
          ['short deadline', late, [pending], 'launch-am-timeout'],
          ['aborted', late, [pending], 'launch-am-timeout'],
          ['no budget', late, [pending], 'launch-am-timeout'],
        ]) {
          const controller = new AbortController();
          const c = {...context(), signal: controller.signal};
          commands = []; launchReply = report; owned = label !== 'lost window';
          const instance = nativeAndroidTargetDriver({...emulator, agentAPK: apk, agentSHA256: apkSHA256});
          const now = Date.now();
          const clock = t.mock.method(Date, 'now', () => now);
          const short = label === 'short deadline' || label === 'foreign focus';
          if (short) c.deadlineMs = now + 80;
          focus = label === 'foreign focus' ? focused.replaceAll('dev.ninelives.fixture', 'other.app') : focused;
          const count = reads.length;
          probe = {label, reads, controller, budgets: [], snapshots: 0, closed: false,
            expire: () => clock.mock.mockImplementation(() => now + 10001)};
          try {
            const opened = clean ? instance.openClean(c) : instance.open(c);
            if (expected) {
              await assert.rejects(opened, error => /open_failed_app_launch$/.test(error.message) &&
                !String(error.cause).includes('private'), label);
              assert.equal(instance.runtime(), undefined);
              assert.deepEqual(instance.setup(), {classification: 'unknown', stage: 'open', phase: 'launch', reason: expected}, label);
              assert.ok(probe.closed);
            } else {
              await opened;
              assert.ok(instance.runtime());
              assert.equal(instance.setup(), undefined);
              assert.equal(probe.snapshots, 1);
            }
            assert.deepEqual(probe.budgets, Array(count).fill(short ? 80 : 10000), label);
            assert.deepEqual(Object.keys(instance.launchTimings()), count ? ['settle', 'start', 'late-frame'] : ['settle', 'start'], label);
            assert.equal(reads.length, 0, label);
            if (label === 'foreign focus') assert.equal(probe.snapshots, 0);
            assert.equal(ran('shell am start -W '), 1, label);
            assert.equal(ran('shell pm clear '), Number(clean), label);
            assert.equal(ran('shell am force-stop'), 0, label);
          } finally {
            await instance.close();
            clock.mock.restore();
            probe = undefined;
          }
        }
        launchReply = success;
        focus = focused;
        owned = true;
      });
      const native = nativeAndroidTargetDriver({...emulator, agentAPK: apk, agentSHA256: apkSHA256});
      t.after(() => native.close());
      await assert.rejects(native.activate(context()), /session_unavailable$/);
      await native.openClean(context());
      const settledParts = native.launchTimings();
      assert.deepEqual(Object.keys(settledParts), ['settle', 'start']);
      // Focus has its own phase and restarts are not part of the open.
      assert.ok('focus' in native.openTimings());
      t.after(() => assert.deepEqual(native.launchTimings(), settledParts));
      await t.test('restart preserves data and Back requires our focused window', async () => {
        commands = [];
        await native.terminate(context());
        await native.activate(context());
        assert.equal(ran('shell am force-stop dev.ninelives.fixture'), 1);
        assert.equal(ran('shell pm clear '), 0);
        assert.equal(ran('shell am start '), 1);
        assert.ok(commands.some(cmd => cmd.includes('pidof dev.ninelives.fixture')));
        assert.ok(commands.at(-1).includes('dumpsys input'));
        await native.back(context());
        assert.equal(ran('shell input keyevent KEYCODE_BACK'), 1);
        focus = focused.replaceAll('dev.ninelives.fixture', 'other.app');
        await assert.rejects(native.back(context()), /window_changed$/);
        assert.equal(ran('shell input keyevent KEYCODE_BACK'), 1);
        focus = focused;
        owned = false;
        await assert.rejects(native.back(context()), /window_changed$/);
        assert.equal(ran('shell input keyevent KEYCODE_BACK'), 1);
        owned = true;
      });
      await t.test('an unsuccessful restart never repeats a mutation', async t => {
        // Keep the remaining budget below one polling interval without a wall-clock race.
        const now = Date.now();
        t.mock.method(Date, 'now', () => now);
        commands = [];
        running = true;
        await assert.rejects(native.terminate({...context(), deadlineMs: Date.now() + 200}), /terminate_failed$/);
        assert.equal(ran('shell am force-stop '), 1);
        running = false;
        launchReply = 'Error: activity not started';
        await assert.rejects(native.activate(context()), /relaunch_failed$/);
        assert.equal(ran('shell am start '), 1);
        launchReply = 'Status: ok';
        focus = focused.replaceAll('dev.ninelives.fixture', 'other.app');
        await assert.rejects(native.activate({...context(), deadlineMs: Date.now() + 80}), /relaunch_focus_other$/);
        assert.equal(ran('shell am start '), 2);
        focus = focused;
      });
      const exitError = Object.assign(new Error('Command failed'), {code: 255});
      for (const [label, clear, reply, outcome] of [
        ['passed', 'Success', 'Test barrier passed', undefined],
        ['progress, then passed', 'Success', `${progress}\r\n${progress}\r\nTest barrier passed`, undefined],
        ['passed, then progress', 'Success', `Test barrier passed\n${progress}`, /clear_barrier_failed$/],
        ['progress only', 'Success', progress, /clear_barrier_failed$/],
        ['idle, not barrier', 'Success', 'All broadcast queues are idle!', /clear_barrier_failed$/],
        ['empty barrier output', 'Success', '', /clear_barrier_failed$/],
        ['command exits nonzero', 'Success', exitError, /device_command_failed$/],
        ['interrupted while waiting', 'Success', 'hold', /./],
        ['clear refused', 'Failed', 'Test barrier passed', /reset_failed$/],
        ['clear unanswered', '', 'Test barrier passed', /reset_failed$/],
        ['stop and clear exits nonzero', exitError, 'Test barrier passed', /device_command_failed$/],
        // A failed reset leaves nothing behind: the next one starts over.
        ['passed again', 'Success', 'Test barrier passed', undefined],
      ]) {
        commands = []; clearReply = clear; barrier = reply;
        const controller = new AbortController();
        held = () => setImmediate(() => controller.abort());
        const reset = native.reset({signal: controller.signal, deadlineMs: Date.now() + 30000});
        if (outcome) {
          let error;
          await assert.rejects(reset, e => (error = e, true), label);
          assert.match(error.message, outcome, label);
          for (const leaked of ['com.example.private', 'Unknown command', 'u0a99']) assert.ok(!error.message.includes(leaked), `${label}: no device text`);
        } else await reset;
        const cleared = clear === 'Success';
        assert.equal(ran(stopClear), 1, `${label}: stop and clear in one call`);
        assert.equal(ran('shell am force-stop ') + ran('shell pm clear '), 0);
        assert.equal(ran('shell am wait-for-broadcast-barrier --flush-broadcast-loopers'), Number(cleared), `${label}: barrier only after a successful clear, never retried`);
        assert.equal(ran('shell am start '), Number(!outcome), `${label}: relaunch only after a final confirmation`);
        const order = [stopClear, 'shell am wait-for-broadcast-barrier', 'shell am start ']
          .map(prefix => commands.findIndex(cmd => cmd.startsWith(prefix))).filter(index => index >= 0);
        assert.deepEqual(order, [...order].sort((a, b) => a - b), `${label}: force-stop, clear, barrier, relaunch in order`);
      }
    });
  } finally {
    cp.execFile = original.execFile; cp.spawn = original.spawn; global.fetch = original.fetch;
    if (original.scratch === undefined) delete process.env.NINELIVES_TARGET_SCRATCH_DIR; else process.env.NINELIVES_TARGET_SCRATCH_DIR = original.scratch;
    await fs.rm(dir, {recursive: true, force: true});
  }
});

// Opt-in failure capture: after a failed test only, one PNG of the targeted
// display and one view-tree XML, each bounded, attached by the SDK before the
// driver closes. Without the opt-in nothing is read; a capture that fails,
// stalls or is too large is skipped and never changes the outcome.
test('failure capture is opt-in, failed tests only, bounded, and never changes the outcome', async () => {
  const cp = require('node:child_process');
  const {EventEmitter} = require('node:events');
  const fs = require('node:fs/promises');
  const path = require('node:path');
  const os = require('node:os');
  const {randomUUID} = require('node:crypto');
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), '9l-phone-capture-'));
  const original = {execFile: cp.execFile, spawn: cp.spawn, fetch: global.fetch, scratch: process.env.NINELIVES_TARGET_SCRATCH_DIR, tmpdir: process.env.TMPDIR};
  const png = Buffer.concat([Buffer.from('\x89PNG\r\n\x1a\n', 'latin1'), Buffer.from('synthetic failure image')]);
  const xml = '<?xml version="1.0" encoding="UTF-8"?><hierarchy rotation="0"><node class="android.widget.TextView" text="Synthetic heading" package="dev.ninelives.fixture"/></hierarchy>';
  const display = 'DisplayDeviceInfo{"Built-in Screen": uniqueId="local:4619827259835644672", 1080 x 2340, density 420, state ON}';
  // What the device answers: a value, 'fail', 'hold' (until aborted) or an oversized answer.
  const device = {screen: 'ok', source: 'ok'};
  const screencaps = [], sources = [];
  const serial = `test-${randomUUID()}`;
  const opened = [];
  try {
    for (const [name, version] of Object.entries({appium: androidVersions.appium, 'appium-uiautomator2-driver': androidVersions.uiautomator2})) {
      await fs.mkdir(path.join(dir, 'node_modules', name), {recursive: true});
      await fs.writeFile(path.join(dir, 'node_modules', name, 'package.json'), JSON.stringify({version}));
    }
    process.env.NINELIVES_TARGET_SCRATCH_DIR = dir;
    process.env.TMPDIR = dir;
    cp.execFile = (file, args, options, callback) => {
      const command = args.slice(2);
      const script = command[1] === 'sh' ? command[3] : '';
      let result = '';
      if (command[0] === 'exec-out') {
        screencaps.push({command, maxBuffer: options.maxBuffer});
        if (device.screen === 'hold') options.signal.addEventListener('abort', () => callback(new Error('aborted')), {once: true});
        else if (device.screen === 'fail') queueMicrotask(() => callback(new Error('screencap failed')));
        // execFile ends a child whose output passes maxBuffer with an error.
        else if (device.screen === 'oversized') queueMicrotask(() => callback(Object.assign(new Error('maxBuffer exceeded'), {code: 'ERR_CHILD_PROCESS_STDIO_MAXBUFFER'}), png.subarray(0, 8)));
        else queueMicrotask(() => callback(null, png));
        return new EventEmitter();
      }
      if (command[0] === 'get-state') result = 'device';
      else if (command[1] === 'getprop') result = ({'ro.kernel.qemu': '', 'ro.build.version.sdk': '37', 'ro.build.version.release': '17', 'ro.product.cpu.abi': 'arm64-v8a'})[command[2]];
      else if (command[1] === 'pm' && command[2] === 'path') result = 'package:/data/app/test/base.apk';
      else if (script.includes('dumpsys window; dumpsys power')) result = 'showing=false\nmWakefulness=Awake';
      else if (script.includes('dumpsys window windows')) result = '  Window #1 Window{4d5e6f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}:\n  mCurrentFocus=Window{4d5e6f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}\n9l-windows-end';
      else if (script.includes('dumpsys input_method')) result = 'mInputShown=false';
      else if (script.includes('dumpsys display')) result = `${display}\n9l-displays-end`;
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
    global.fetch = async (input, init) => {
      const url = String(input);
      let value = null;
      if (url.endsWith('/source')) {
        sources.push(url);
        if (device.source === 'hold') return new Promise((_, reject) => init.signal.addEventListener('abort', () => reject(new Error('aborted')), {once: true}));
        if (device.source === 'fail') return new Response(JSON.stringify({value: {error: 'unknown error', message: 'synthetic'}}), {status: 500});
        value = device.source === 'oversized' ? `<hierarchy>${'x'.repeat(2 * 1024 * 1024)}</hierarchy>` : device.source === 'not-xml' ? 'synthetic plain text' : xml;
      } else if (url.endsWith('/status')) value = {ready: true};
      else if (url.endsWith('/session')) value = {sessionId: 'owned-session', capabilities: {'appium:udid': serial}};
      return new Response(JSON.stringify({value}), {status: 200});
    };
    const {androidTargetDriver} = require('../dist/android');
    const {TargetApp, failureCaptureLimits, targetCapabilities} = require('../dist/targets');
    const base = {appId: 'phone', sdkRoot: dir, toolsRoot: dir, deviceSerial: serial, apkSHA256: 'a'.repeat(64), appPackage: 'dev.ninelives.fixture', activity: '.MainActivity'};
    const emulator = {appId: 'phone', sdkRoot: dir, toolsRoot: dir, avd: 'Synthetic_API_35', apk: path.join(dir, 'app.apk'), apkSHA256: 'a'.repeat(64), appPackage: 'dev.ninelives.fixture', activity: '.MainActivity'};
    const context = () => ({signal: new AbortController().signal, deadlineMs: Date.now() + 30000});
    for (const [options, diagnostics] of [
      ...[{}, null, [], {failureCapture: 'yes'}, {failureCapture: 1}, {gestures: 1}, {failureCapture: true, screenshots: true}, {screenshots: true},
        {onPhone: true}, {failureCapture: false, onPhone: true}, {failureCapture: true, onPhone: 'yes'}].map(d => [base, d]),
      // An owned emulator needs no phone confirmation and refuses one.
      [emulator, {failureCapture: true, onPhone: true}], [emulator, {failureCapture: true, onPhone: false}],
    ]) {
      assert.throws(() => androidTargetDriver({...options, diagnostics}), /invalid_configuration/, JSON.stringify(diagnostics));
    }
    assert.doesNotThrow(() => androidTargetDriver({...emulator, diagnostics: {failureCapture: true}}));
    const output = path.join(dir, 'output');
    // The real target fixture, as Playwright would run it: createTargetTest's
    // app fixture is taken from test.extend and given a stand-in TestInfo
    // whose attach copies the file, as Playwright does. The test body opens
    // the driver and then fails (or passes) with the given status.
    const playwright = require('@playwright/test');
    const fixture = native => {
      const extend = playwright.test.extend;
      let fixtures;
      playwright.test.extend = f => { fixtures = f; return {}; };
      try { require('../dist/targets').createTargetTest({native}); } finally { playwright.test.extend = extend; }
      return fixtures.app;
    };
    const engine = {NINELIVES_ENGINE_PROTOCOL: '9l.engine/1', NINELIVES_RUN_ID: 'run-1', NINELIVES_JOB_ID: 'job-001', NINELIVES_ATTEMPT_ID: 'job-001-attempt-001', NINELIVES_TARGET: 'android:phone'};
    const saved = Object.fromEntries([...Object.keys(engine), 'NINELIVES_TARGET_DEADLINE_MS', 'NINELIVES_FAILURE_CAPTURE_KEPT'].map(key => [key, process.env[key]]));
    const run = async (native, {status = 'failed', kept = '1', timeout = 240000, deadline = 60000, body = async () => {}} = {}) => {
      Object.assign(process.env, engine, {NINELIVES_TARGET_DEADLINE_MS: String(Date.now() + deadline)});
      if (kept === 'unset') delete process.env.NINELIVES_FAILURE_CAPTURE_KEPT; else process.env.NINELIVES_FAILURE_CAPTURE_KEPT = kept;
      const attached = [];
      const info = {retry: 0, project: {name: 'android:phone'}, status: 'passed', expectedStatus: 'passed', timeout,
        outputPath: (...segments) => { require('node:fs').mkdirSync(output, {recursive: true}); return path.join(output, ...segments); },
        attach: async (name, options) => { attached.push({name, contentType: options.contentType, body: await fs.readFile(options.path), keys: Object.keys(options).sort()}); }};
      let driver, app;
      const started = Date.now();
      await fixture(target => { driver = native(target); opened.push(driver); return driver; })({}, async given => {
        app = given;
        if (driver.open) await driver.open(context());
        await body(driver, app);
        info.status = status;
      }, info);
      return {attached, app, driver, elapsed: Date.now() - started};
    };
    const android = options => () => androidTargetDriver({...base, ...options});
    const reads = () => screencaps.length + sources.length;
    const on = {diagnostics: {failureCapture: true, onPhone: true}};
    // Without the opt-in, including with gesture diagnostics, and on a phone
    // without its own confirmation: nothing is read or attached.
    for (const options of [{}, {diagnostics: {gestures: true}}, {diagnostics: {failureCapture: false}}, {diagnostics: {failureCapture: true}}, {diagnostics: {failureCapture: true, onPhone: false}}]) {
      const before = reads();
      const {attached, driver} = await run(android(options));
      assert.equal(await driver.captureFailure(context()), undefined, JSON.stringify(options));
      assert.equal(reads(), before, `no screenshot or source request: ${JSON.stringify(options)}`);
      assert.deepEqual(attached, []);
    }
    // Opted in, but the engine does not keep it (no --failure-details
    // --keep-attachments, or no signal at all): nothing is read either.
    for (const kept of ['0', 'unset', 'true']) {
      const before = reads();
      const {attached} = await run(android(on), {kept});
      assert.equal(reads(), before, `no device read when the engine says ${kept}`);
      assert.deepEqual(attached, []);
    }
    // Opted in and kept: a failed test attaches exactly one PNG and one XML.
    let {attached, app} = await run(android(on));
    assert.deepEqual(attached.map(a => [a.name, a.contentType]), [['9l.failure-screenshot', 'image/png'], ['9l.failure-view-tree', 'text/xml']]);
    assert.deepEqual(attached.map(a => a.keys), [['contentType', 'path'], ['contentType', 'path']], 'attached as files, never as inline bodies');
    assert(attached[0].body.equals(png));
    assert.equal(attached[1].body.toString('utf8'), xml);
    assert.deepEqual(screencaps.at(-1).command, ['exec-out', 'screencap', '-p', '-d', '4619827259835644672'], 'the targeted display');
    assert.equal(screencaps.at(-1).maxBuffer, failureCaptureLimits.screenshotBytes, 'the screenshot is bounded while it is read');
    assert.deepEqual(await fs.readdir(output), [], 'the staging copies are removed');
    // Only the fixture can run it: TargetApp has no public or symbol-keyed
    // way to take or suppress a capture, and its declaration names none.
    assert.equal('attachFailureCapture' in app, false);
    assert.deepEqual(Object.getOwnPropertySymbols(Object.getPrototypeOf(app)), []);
    assert.deepEqual(Object.getOwnPropertyNames(TargetApp.prototype).filter(name => /capture/i.test(name)), []);
    const declaration = await fs.readFile(path.join(__dirname, '../dist/targets.d.ts'), 'utf8');
    assert(!/attachFailureCapture|captureFailureOf/.test(declaration), 'not in the published declaration');
    // A test that passed, was skipped or interrupted captures nothing.
    for (const status of ['passed', 'skipped', 'interrupted']) {
      const before = reads();
      ({attached} = await run(android(on), {status}));
      assert.equal(reads(), before, status);
      assert.deepEqual(attached, [], status);
    }
    // A timed-out test is a failure too.
    ({attached} = await run(android(on), {status: 'timedOut'}));
    assert.equal(attached.length, 2);
    // Each item that fails, is too large or is not what it claims is skipped alone.
    for (const [screen, source, names] of [
      ['fail', 'ok', ['9l.failure-view-tree']], ['oversized', 'ok', ['9l.failure-view-tree']],
      ['ok', 'fail', ['9l.failure-screenshot']], ['ok', 'oversized', ['9l.failure-screenshot']], ['ok', 'not-xml', ['9l.failure-screenshot']],
      ['fail', 'fail', []],
    ]) {
      Object.assign(device, {screen, source});
      ({attached} = await run(android(on)));
      assert.deepEqual(attached.map(a => a.name), names, `${screen}/${source}`);
    }
    // A capture that never answers is cut at its bound: at most half the
    // test's timeout, and the attempt deadline.
    Object.assign(device, {screen: 'hold', source: 'hold'});
    for (const [timeout, deadline, limit] of [[2000, 60000, 1000], [240000, 1500, 1500]]) {
      const result = await run(android(on), {timeout, deadline});
      assert(result.elapsed < limit + 1000, `capture bounded near ${limit} ms, took ${result.elapsed} ms`);
      assert.deepEqual(result.attached, []);
    }
    Object.assign(device, {screen: 'ok', source: 'ok'});
    // A driver the test already closed (or a deadline released) is not read.
    let before = reads();
    ({attached} = await run(android(on), {body: driver => driver.close()}));
    assert.equal(reads(), before);
    assert.deepEqual(attached, []);
    // A custom driver's hook is held to the same bounds: one that throws,
    // ignores its signal or answers malformed or out of bounds attaches
    // nothing and adds no teardown error.
    const hostile = new Proxy({}, {get: () => { throw new Error('synthetic getter'); }});
    for (const [label, captureFailure] of [
      ['throws', async () => { throw new Error('synthetic'); }],
      ['stalls', () => new Promise(() => {})],
      ['not a PNG', async () => ({screenshot: Buffer.from('synthetic'), viewTree: 'synthetic plain text'})],
      ['oversized', async () => ({screenshot: Buffer.concat([png, Buffer.alloc(failureCaptureLimits.screenshotBytes)]), viewTree: `<a>${'x'.repeat(failureCaptureLimits.viewTreeBytes)}</a>`})],
      ['wrong types', async () => ({screenshot: png.toString('latin1'), viewTree: Buffer.from(xml)})],
      ['a throwing getter', async () => hostile],
    ]) {
      const custom = target => ({...target, version: require('../dist/protocol').targetVersion, capabilities: targetCapabilities, reset: async () => {}, close: async () => {}, observeTestId: async () => [], captureFailure});
      const result = await run(custom, {timeout: 1000});
      assert(result.elapsed < 1500, `${label}: bounded`);
      assert.deepEqual(result.attached, [], label);
    }
    for (const [key, value] of Object.entries(saved)) if (value === undefined) delete process.env[key]; else process.env[key] = value;
  } finally {
    for (const handle of opened) await handle.close().catch(() => {});
    cp.execFile = original.execFile; cp.spawn = original.spawn; global.fetch = original.fetch;
    if (original.scratch === undefined) delete process.env.NINELIVES_TARGET_SCRATCH_DIR; else process.env.NINELIVES_TARGET_SCRATCH_DIR = original.scratch;
    if (original.tmpdir === undefined) delete process.env.TMPDIR; else process.env.TMPDIR = original.tmpdir;
    await fs.rm(dir, {recursive: true, force: true});
  }
});

// The emulator cannot connect to a 103-byte console socket path on macOS,
// which the default temporary directory reaches (#389). The engine's short
// socket directory keeps the path short; without it a long path is refused
// before boot, and a boot failure keeps its own reason as the cause.
test('the console socket uses the short socket directory and a boot failure names its cause', {skip: process.platform === 'win32' && 'owned emulators use a Unix-socket console handshake; Windows hosts are unqualified'}, async () => {
  const cp = require('node:child_process');
  const {EventEmitter} = require('node:events');
  const net = require('node:net');
  const fs = require('node:fs/promises');
  const path = require('node:path');
  const os = require('node:os');
  const {createHash} = require('node:crypto');
  const base = await fs.mkdtemp(path.join(os.tmpdir(), '9l-sock-'));
  // A scratch directory whose console socket path would be 103 bytes.
  const dir = path.join(base, 'p'.repeat(103 - base.length - 18));
  const sockets = await fs.mkdtemp(path.join(os.tmpdir(), '9l-gs-'));
  const original = {execFile: cp.execFile, spawn: cp.spawn, fetch: global.fetch, scratch: process.env.NINELIVES_TARGET_SCRATCH_DIR, sockets: process.env.NINELIVES_TARGET_SOCKET_DIR};
  let exitEarly = false;
  // The socket directory's entries when the boot wait starts, right after
  // the handshake and before any failure cleanup could empty it.
  let afterHandshake;
  const spawned = [];
  try {
    await fs.mkdir(dir);
    for (const [name, version] of Object.entries({appium: androidVersions.appium, 'appium-uiautomator2-driver': androidVersions.uiautomator2})) {
      await fs.mkdir(path.join(dir, 'node_modules', name), {recursive: true});
      await fs.writeFile(path.join(dir, 'node_modules', name, 'package.json'), JSON.stringify({version}));
    }
    const apk = path.join(dir, 'app.apk');
    await fs.writeFile(apk, 'synthetic apk bytes');
    const apkSHA256 = createHash('sha256').update('synthetic apk bytes').digest('hex');
    process.env.NINELIVES_TARGET_SCRATCH_DIR = dir;
    cp.execFile = (file, args, options, callback) => {
      let result = '';
      if (/aapt2(\.exe)?$/.test(file)) result = "package: name='dev.ninelives.fixture' versionCode='7'";
      else if (args.includes('sys.boot_completed')) {
        result = '1';
        if (afterHandshake === undefined && process.env.NINELIVES_TARGET_SOCKET_DIR) afterHandshake = require('node:fs').readdirSync(sockets);
      }
      queueMicrotask(() => callback(null, result, ''));
      return new EventEmitter();
    };
    cp.spawn = (file, args) => {
      spawned.push([path.basename(file).replace(/\.exe$/, ''), ...args]);
      const child = new EventEmitter(); child.pid = 4321; child.exitCode = null; child.signalCode = null;
      child.kill = signal => { child.signalCode = signal; queueMicrotask(() => child.emit('exit')); return true; };
      const report = args.indexOf('-report-console');
      if (report >= 0 && exitEarly) setImmediate(() => { child.exitCode = 1; child.emit('exit'); });
      else if (report >= 0) setImmediate(() => { const socket = net.connect(args[report + 1].slice('unix:'.length), () => socket.end('5554')); });
      return child;
    };
    global.fetch = async () => new Response(JSON.stringify({value: {ready: true}}), {status: 200});
    const {androidTargetDriver} = require('../dist/android');
    const options = {appId: 'sock', sdkRoot: dir, toolsRoot: dir, avd: '9l_API_35', apk, apkSHA256, appPackage: 'dev.ninelives.fixture', activity: '.MainActivity'};
    const context = () => ({signal: new AbortController().signal, deadlineMs: Date.now() + 3000});
    const consoleArg = () => spawned.find(args => args[0] === 'emulator')?.find(arg => arg.startsWith('unix:'))?.slice('unix:'.length);

    // An older engine sets no socket directory: 103 bytes is refused before boot.
    delete process.env.NINELIVES_TARGET_SOCKET_DIR;
    let driver = androidTargetDriver(options);
    await assert.rejects(driver.open(context()), error => error.message === '9lives Android: open_failed_emulator_boot' &&
      error.cause?.message === '9lives Android: scratch_path_too_long' && error.cause.stack === `Error: ${error.cause.message}`);
    await driver.close();
    assert.equal(consoleArg(), undefined, 'no emulator started for a path it cannot reach');

    // With the engine's socket directory the path is short, and the
    // handshake's private directory is gone once the emulator reported.
    process.env.NINELIVES_TARGET_SOCKET_DIR = sockets;
    driver = androidTargetDriver(options);
    const past = await driver.open(context()).then(() => 'opened', error => error.message);
    const used = consoleArg();
    assert(used && used.startsWith(sockets + path.sep) && Buffer.byteLength(used) <= 102, `console socket ${used}`);
    assert.deepEqual(afterHandshake, [], 'the handshake directory was removed right after the handshake');
    assert(past !== '9lives Android: open_failed_emulator_boot', `the boot got past the console handshake: ${past}`);
    await driver.close();

    // An emulator that exits before reporting its console names that cause.
    exitEarly = true; spawned.length = 0;
    driver = androidTargetDriver(options);
    await assert.rejects(driver.open(context()), error => error.message === '9lives Android: open_failed_emulator_boot' &&
      error.cause?.message === '9lives Android: emulator_exited_before_console');
    await driver.close();
    assert.deepEqual(await fs.readdir(sockets), [], 'a failed handshake leaves nothing behind');
  } finally {
    cp.execFile = original.execFile; cp.spawn = original.spawn; global.fetch = original.fetch;
    if (original.scratch === undefined) delete process.env.NINELIVES_TARGET_SCRATCH_DIR; else process.env.NINELIVES_TARGET_SCRATCH_DIR = original.scratch;
    if (original.sockets === undefined) delete process.env.NINELIVES_TARGET_SOCKET_DIR; else process.env.NINELIVES_TARGET_SOCKET_DIR = original.sockets;
    await fs.rm(base, {recursive: true, force: true});
    await fs.rm(sockets, {recursive: true, force: true});
  }
});
