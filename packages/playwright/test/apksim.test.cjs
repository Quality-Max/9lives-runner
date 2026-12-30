const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const {join} = require('node:path');
const {createHash} = require('node:crypto');
const {nativeApksimTargetDriver, validAndroidRuntime, TargetSetupError} = require('../dist/android');
const {apksimAgentManifest} = require('../dist/apksim');

const digest = bytes => createHash('sha256').update(bytes).digest('hex');
const base = {appId: 'finance', apk: '/app.apk', apkSHA256: 'a'.repeat(64), appPackage: 'dev.ninelives.fixture', activity: '.MainActivity',
  sdkRoot: '/sdk', agentAPK: '/agent.apk', agentSHA256: 'b'.repeat(64)};
const context = () => ({signal: new AbortController().signal, deadlineMs: Date.now() + 10000});

test('apksim runtime evidence never doubles as an emulator, a phone or an Appium session', () => {
  const runtime = {appPackage: 'dev.ninelives.fixture', apkSHA256: 'a'.repeat(64), api: '37', release: '17', abi: 'arm64-v8a', worker: 'c'.repeat(64),
    display: 'unknown', displayWidth: '1080', displayHeight: '2400', density: '420', posture: 'unknown', versionCode: '7', versionName: '1.4.0', signer: 'unknown',
    device: 'apksim', simulator: '1.1.17205650', deviceProtocol: '9l.device/1', agentSHA256: 'b'.repeat(64)};
  assert.equal(validAndroidRuntime(runtime), true);
  for (const change of [{emulator: '37.1.11'}, {deviceHash: 'd'.repeat(64)}, {device: 'physical'}, {device: 'emulator'}, {simulator: '/Users/private'}, {simulator: ''}, {appium: '3.8.0'}]) {
    assert.equal(validAndroidRuntime({...runtime, ...change}), false, JSON.stringify(change));
  }
  for (const key of ['device', 'simulator', 'deviceProtocol', 'agentSHA256']) {
    const {[key]: _, ...missing} = runtime;
    assert.equal(validAndroidRuntime(missing), false, key);
  }
});

test('apksim accepts only its own options and offers no operation it cannot perform', () => {
  const driver = nativeApksimTargetDriver(base);
  assert.equal(driver.kind, 'android');
  for (const operation of ['screenDigest', 'back', 'terminate', 'activate', 'keyboardShown', 'hideKeyboard', 'tapAt', 'viewport', 'foreground',
    'fingerprint', 'biometric', 'deviceSerial', 'notificationTap', 'allowNotifications', 'captureFailure']) assert.equal(driver[operation], undefined, operation);
  assert.equal(driver.runtime(), undefined);
  for (const change of [{avd: 'Pixel'}, {deviceSerial: 'phone'}, {snapshot: {}}, {apkSHA256: 'A'.repeat(64)}, {apkSHA256: undefined}, {apk: ''},
    {appPackage: 'dev.ninelives.agent'}, {appPackage: 'x" /><evil'}, {activity: '.Main; rm'}, {activity: '..Main'}, {agentAPK: 'agent.apk'}, {agentSHA256: undefined}]) {
    assert.throws(() => nativeApksimTargetDriver({...base, ...change}), /invalid_configuration$/, JSON.stringify(change));
  }
});

test('the repackaged agent instruments the app and keeps its own package', () => {
  const manifest = apksimAgentManifest('dev.ninelives.fixture');
  assert.match(manifest, /<manifest [^>]*package="dev\.ninelives\.agent"/);
  assert.match(manifest, /<instrumentation android:name="dev\.ninelives\.agent\.Agent" android:targetPackage="dev\.ninelives\.fixture" \/>/);
  assert.doesNotMatch(manifest, /uses-permission/);
});

const supported = (process.platform === 'darwin' && process.arch === 'arm64') || (process.platform === 'linux' && process.arch === 'x64');
test('apksim setup stops before starting anything and removes its scratch', {skip: !supported}, async t => {
  const root = fs.mkdtempSync('/tmp/9l-apksim-');
  const keys = ['HOME', 'NINELIVES_TARGET_SCRATCH_DIR', 'NINELIVES_TARGET_SOCKET_DIR'];
  const previous = keys.map(key => process.env[key]);
  t.after(() => {
    fs.rmSync(root, {recursive: true, force: true});
    keys.forEach((key, i) => { if (previous[i] === undefined) delete process.env[key]; else process.env[key] = previous[i]; });
  });
  for (const name of ['home', 'scratch', 'sockets', 'sdk/build-tools/35.0.0', 'sdk/platform-tools']) fs.mkdirSync(join(root, name), {recursive: true});
  [process.env.HOME, process.env.NINELIVES_TARGET_SCRATCH_DIR, process.env.NINELIVES_TARGET_SOCKET_DIR] = ['home', 'scratch', 'sockets'].map(name => join(root, name));
  const tool = (path, body) => { fs.mkdirSync(join(root, path, '..'), {recursive: true}); fs.writeFileSync(join(root, path), `#!/bin/sh\n${body}\n`, {mode: 0o755}); };
  tool('sdk/build-tools/35.0.0/aapt2', `echo "package: name='dev.ninelives.fixture' versionCode='7'"`);
  tool('sdk/platform-tools/adb', `touch "${root}/adb-ran"`);
  const apk = join(root, 'app.apk'), agent = join(root, 'agent.apk');
  fs.writeFileSync(apk, 'app'); fs.writeFileSync(agent, 'agent');
  const options = {...base, sdkRoot: join(root, 'sdk'), apk, apkSHA256: digest('app'), agentAPK: agent, agentSHA256: digest('agent')};
  const failed = async (change, check) => {
    const driver = nativeApksimTargetDriver({...options, ...change});
    await assert.rejects(driver.open(context()), check);
    await driver.close();
    assert.equal(driver.runtime(), undefined);
    for (const name of ['scratch', 'sockets']) assert.deepEqual(fs.readdirSync(join(root, name)), [], name);
    assert.equal(fs.existsSync(join(root, 'adb-ran')), false, 'no device command before setup is complete');
  };
  const cause = reason => error => { assert.equal(error.cause?.message, `9lives Android: ${reason}`); return true; };
  for (const unsafe of ['a+b', 'a b', 'aé', 'a$b', '../sockets']) {
    process.env.NINELIVES_TARGET_SOCKET_DIR = join(root, 'sockets') + '/' + unsafe;
    await failed({}, cause('missing_owned_scratch'));
  }
  process.env.NINELIVES_TARGET_SOCKET_DIR = join(root, 'sockets');
  await failed({apkSHA256: 'c'.repeat(64)}, error => error instanceof TargetSetupError && error.record.reason === 'build-digest');
  await failed({appPackage: 'dev.ninelives.other'}, cause('apk_package_mismatch'));
  await failed({}, cause('android_cli_not_installed'));
  // An installed CLI without the simulator pack would download it on use.
  tool('home/.android/bin/android-cli', `case "$*" in *apksim*) touch "${root}/downloaded";; *--version) echo 1.1.17205650;; esac`);
  await failed({}, cause('apksim_pack_not_installed'));
  assert.equal(fs.existsSync(join(root, 'downloaded')), false);
  tool('home/.android/cli/packs/1.1.17205650/apksim/bin/apksim', '');
  await failed({agentSHA256: 'd'.repeat(64)}, cause('agent_digest_mismatch'));
});
