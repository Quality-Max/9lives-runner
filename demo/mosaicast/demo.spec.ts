import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { createTargetTest } from '@9l/playwright';
import { nativeIOSTargetDriver, iosAppDigest } from '@9l/playwright/ios';
import { androidDefaults, androidToolPaths, nativeAndroidTargetDriver } from '@9l/playwright/android';

const inputs = {
  MOSAICAST_IOS_APP: process.env.MOSAICAST_IOS_APP,
  MOSAICAST_APK: process.env.MOSAICAST_APK,
  MOSAICAST_AVD: process.env.MOSAICAST_AVD,
};

function required(name: keyof typeof inputs) {
  const value = inputs[name];
  if (!value) throw new Error('Provide ' + name + ' to the native test process');
  return value;
}

const bundleId = 'io.github.desperado.mosaicast.dev';
const buttonLabels = {
  english: 'English', demo: 'Try the demo', play: 'Play', pause: 'Pause',
  browse: 'Browse source', album: 'Open: Low tide hours', nextPage: 'Next page',
  lastTrack: 'Play: Last light', back: 'Back',
};

const test = createTargetTest({
  native({ appId, kind }) {
    if (kind === 'ios') {
      const app = resolve(required('MOSAICAST_IOS_APP'));
      return nativeIOSTargetDriver({
        appId, app, bundleId, buttonLabels, appSHA256: iosAppDigest(app),
        runtime: process.env.MOSAICAST_RUNTIME || 'com.apple.CoreSimulator.SimRuntime.iOS-27-0',
        deviceType: 'com.apple.CoreSimulator.SimDeviceType.iPhone-16',
      });
    }
    if (kind !== 'android') throw new Error('Choose an iOS or Android target');
    const apk = resolve(required('MOSAICAST_APK'));
    return nativeAndroidTargetDriver({
      appId, apk, buttonLabels, appPackage: bundleId, activity: '.MainActivity',
      apkSHA256: createHash('sha256').update(readFileSync(apk)).digest('hex'),
      avd: required('MOSAICAST_AVD'), headless: true,
    });
  },
});

test.setTimeout(240_000);

// 9l 0.10.1 exposes the native emulator serial but lacks lifecycle and system Back actions.
function androidBack(serial: string) {
  if (!/^emulator-\d+$/.test(serial)) throw new Error('Expected the disposable emulator');
  const { sdkRoot } = androidDefaults();
  if (!sdkRoot) throw new Error('Android SDK required');
  execFileSync(androidToolPaths(sdkRoot).adb, ['-s', serial, 'shell', 'input', 'keyevent', 'KEYCODE_BACK'], {
    timeout: 20_000, stdio: 'ignore',
  });
}

test('English · play the last track on page two and return to the player', async ({ app }) => {
  await app.open({ clean: true, timeoutMs: 150_000 });
  await app.getByTestId('english').tap({ timeoutMs: 20_000 });
  await app.getByTestId('demo').tap();
  await app.getByTestId('play').toBeVisible(15_000);
  await app.getByTestId('browse').tap();
  await app.getByTestId('album').tap();
  await app.getByTestId('nextPage').tap();
  await app.getByTestId('lastTrack').toBeVisible();
  await app.getByTestId('lastTrack').tap();
  if (test.info().project.name === 'android:mosaicast') {
    androidBack(app.deviceSerial());
  } else {
    await app.getByTestId('back').tap();
  }
  await app.getByTestId('pause').toBeVisible();
  await app.getByTestId('now-playing-title').toBeVisible();
  await app.getByTestId('now-playing-title').toHaveText('Last light');
});
