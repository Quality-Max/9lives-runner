const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const {join} = require('node:path');
const {tmpdir} = require('node:os');
const {createHash} = require('node:crypto');
const {version} = require('../package.json');
const {installedDriver} = require('../dist/installed-driver');
const {nativeAndroidTargetDriver} = require('../dist/android');
const {nativeIOSTargetDriver} = require('../dist/ios');

function cache(t, platform) {
  const root = fs.mkdtempSync(join(tmpdir(), '9l-drivers-'));
  const original = process.env.NINELIVES_DRIVER_DIR;
  process.env.NINELIVES_DRIVER_DIR = root;
  t.after(() => {
    fs.rmSync(root, {recursive: true, force: true});
    if (original === undefined) delete process.env.NINELIVES_DRIVER_DIR;
    else process.env.NINELIVES_DRIVER_DIR = original;
  });
  const dir = join(root, platform, version), build = 'build-123';
  const base = {version: 1, platform, cliVersion: version, deviceProtocol: '9l.device/1',
    build, sha256: 'a'.repeat(64), sourceSHA256: 'b'.repeat(64), ...(platform === 'ios' && {xcodeBuild: '27A'})};
  fs.mkdirSync(join(dir, build), {recursive: true});
  const artifact = join(dir, build, platform === 'android' ? 'agent.apk' : 'Products');
  const write = data => fs.writeFileSync(join(dir, 'manifest.json'), JSON.stringify({...base, ...data}));
  return {root, artifact, write};
}

test('installed driver lookup rejects stale, missing and escaping manifests', t => {
  const {artifact, write} = cache(t, 'ios');
  const lookup = () => installedDriver('ios');
  assert.throws(lookup, /9l driver install ios/);
  write({});
  assert.throws(lookup, /9l driver install ios/);
  fs.mkdirSync(artifact);
  assert.equal(lookup().path, artifact);
  for (const change of [{version: 2}, {cliVersion: 'other'}, {platform: 'android'}, {build: '../build-123'},
    {sha256: []}, {sourceSHA256: ''}, {deviceProtocol: 'other'}, {xcodeBuild: undefined}, {extra: 'a'.repeat(4096)}]) {
    write(change);
    assert.throws(lookup, /9l driver install ios/);
  }
  write({});
  const driver = nativeIOSTargetDriver({appId: 'finance', app: 'Finance.app', appSHA256: 'c'.repeat(64),
    bundleId: 'dev.ninelives.fixture', runtime: 'com.apple.CoreSimulator.SimRuntime.iOS-27-0',
    deviceType: 'com.apple.CoreSimulator.SimDeviceType.iPhone-16'});
  assert.equal(typeof driver.answerAlert, 'function');
  assert.equal(driver.hideKeyboard, undefined);
});

test('installed Android agent is pinned before any device starts and partial overrides are rejected', async t => {
  const {root, artifact, write} = cache(t, 'android');
  const previous = process.env.NINELIVES_TARGET_SCRATCH_DIR;
  process.env.NINELIVES_TARGET_SCRATCH_DIR = root;
  t.after(() => {
    if (previous === undefined) delete process.env.NINELIVES_TARGET_SCRATCH_DIR;
    else process.env.NINELIVES_TARGET_SCRATCH_DIR = previous;
  });
  const apk = join(root, 'fixture.apk');
  fs.writeFileSync(apk, 'fixture');
  fs.writeFileSync(artifact, 'altered');
  write({});
  const options = {appId: 'finance', sdkRoot: root, avd: 'owned', apk,
    appPackage: 'dev.ninelives.fixture', activity: '.MainActivity',
    apkSHA256: createHash('sha256').update('fixture').digest('hex')};
  for (const partial of [{agentAPK: apk}, {agentSHA256: 'a'.repeat(64)}]) {
    assert.throws(() => nativeAndroidTargetDriver({...options, ...partial}), /invalid_configuration/);
  }
  const driver = nativeAndroidTargetDriver(options);
  await assert.rejects(driver.open({signal: new AbortController().signal, deadlineMs: Date.now() + 5000}),
    error => /agent_digest_mismatch/.test(error.cause?.message));
  await driver.close();
});
