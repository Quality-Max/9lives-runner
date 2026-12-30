import {createTargetTest} from '@9l/playwright';
import {nativeAndroidTargetDriver} from '@9l/playwright/android';
import {nativeIOSTargetDriver} from '@9l/playwright/ios';
import {readFileSync, writeFileSync} from 'node:fs';
import {resolve} from 'node:path';

// One clean open and one assertion that the first control is visible, for
// scripts/native-startup.cjs. Nothing is typed, tapped or reset, so the whole
// run is startup. Only fixed names and milliseconds are written.
const scratch = resolve(__dirname, '../../../.context');
const out = process.env.NINELIVES_STARTUP_OUT;
if (!out) throw new Error('run through scripts/native-startup.cjs');
const os = process.env.NINELIVES_IOS_OS ?? '27.0';
let driver: ReturnType<typeof nativeAndroidTargetDriver> | ReturnType<typeof nativeIOSTargetDriver>;
const test = createTargetTest({
  native: ({kind, appId}) => {
    const fixture = JSON.parse(readFileSync(resolve(scratch, kind + '-fixture/healthy/build.json'), 'utf8'));
    if (kind === 'android') return driver = nativeAndroidTargetDriver({
      appId, avd: process.env.NINELIVES_ANDROID_AVD!, apk: fixture.apk, apkSHA256: fixture.apkSHA256,
      appPackage: fixture.appPackage, activity: fixture.activity,
      requireHostGateway: process.env.NINELIVES_ANDROID_REQUIRE_HOST_GATEWAY === '1',
      snapshot: process.env.NINELIVES_ANDROID_SNAPSHOT
        ? {name: process.env.NINELIVES_ANDROID_SNAPSHOT, bootIdSHA256: process.env.NINELIVES_ANDROID_BOOT_SHA256!} : undefined,
    });
    return driver = nativeIOSTargetDriver({
      appId, app: fixture.app, appSHA256: fixture.appSHA256, bundleId: fixture.bundleId,
      templateUDID: process.env.NINELIVES_IOS_TEMPLATE_UDID,
      runtime: `com.apple.CoreSimulator.SimRuntime.iOS-${os.replaceAll('.', '-')}`,
      deviceType: 'com.apple.CoreSimulator.SimDeviceType.iPhone-16',
    });
  },
});

test('a clean open reaches the first control', async ({app}, info) => {
  const android = info.project.name === 'android:finance';
  const started = performance.now();
  const elapsed = () => Math.round(performance.now() - started);
  let openMs = 0, opened = false, controlMs: number | undefined;
  try {
    try {
      await app.open({clean: true, timeoutMs: android ? 180_000 : 600_000});
      opened = true;
    } finally { openMs = elapsed(); }
    await app.getByTestId(android ? 'recipient' : 'amount').toBeVisible(60_000);
    controlMs = elapsed();
  } finally {
    writeFileSync(out, JSON.stringify({opened, openMs, controlMs, phases: driver.openTimings?.() ?? {},
      launch: driver.launchTimings?.() ?? {}, agent: driver.agentTimings?.() ?? {}}), {mode: 0o600});
  }
});
