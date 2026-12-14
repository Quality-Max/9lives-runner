import {createTargetTest} from '@9l/playwright';
import {nativeIOSTargetDriver} from '@9l/playwright/ios';
import {nativeAndroidTargetDriver} from '@9l/playwright/android';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {setTimeout as delay} from 'node:timers/promises';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';

// The synthetic Flutter login (testdata/flutter/main.dart), built for debug,
// through the device agents alone: no Appium, UiAutomator2 server or
// WebDriverAgent. Flutter draws its own widgets and describes them to the OS
// through a semantics bridge, so what the agents meet differs from a native
// app's tree: see docs/device-protocol.md.
const context = resolve(__dirname, '../../../.context');
const fixture = (platform: string) => JSON.parse(readFileSync(resolve(context, `flutter-fixture/${platform}.json`), 'utf8'));
// The smoke names one installed runtime explicitly; nothing selects "latest".
const os = process.env.NINELIVES_IOS_OS ?? '18.6';
if (!/^[0-9]{1,3}(\.[0-9]{1,5}){1,2}$/.test(os)) throw new Error('invalid NINELIVES_IOS_OS');

const buttonLabels = {dismiss: 'Close ✓ 👩‍💻', duplicate: 'Duplicate', partial: 'Close', tab: 'Library\nTab 2 of 5'};
const textLabels = {summary: 'Ready for review', fragment: {contains: 'for review'}, link: 'Show details',
  tabResult: 'Tab opened', linkResult: 'Link opened', twin: 'Close ✓ 👩‍💻'};
let driver: ReturnType<typeof nativeIOSTargetDriver> | ReturnType<typeof nativeAndroidTargetDriver>;
const test = createTargetTest({native: target => {
  if (target.kind === 'ios') {
    const built = fixture('ios');
    return driver = nativeIOSTargetDriver({buttonLabels, textLabels, appId: target.appId, app: built.app, appSHA256: built.appSHA256, bundleId: built.bundleId,
      runtime: `com.apple.CoreSimulator.SimRuntime.iOS-${os.replaceAll('.', '-')}`,
      deviceType: process.env.NINELIVES_IOS_DEVICE_TYPE ?? 'com.apple.CoreSimulator.SimDeviceType.iPhone-16'});
  }
  const built = fixture('android');
  return driver = nativeAndroidTargetDriver({buttonLabels, textLabels, appId: target.appId, avd: process.env.NINELIVES_ANDROID_AVD!,
    apk: built.apk, apkSHA256: built.apkSHA256, appPackage: built.appPackage, activity: built.activity});
}});

test('Flutter login through the device agent', async ({app}, testInfo) => {
  // Each driver bounds its own open: an emulator's is shorter than a Simulator's.
  await app.open({clean: true, timeoutMs: testInfo.project.name.startsWith('android:') ? 180000 : 300000});
  await app.getByTestId('login.status').toHaveText('Signed out', 30000);
  if (testInfo.project.name.startsWith('android:')) {
    // Check the rejection directly so the test can continue on this channel.
    const request = {signal: AbortSignal.timeout(15000), deadlineMs: Date.now() + 15000};
    const [field] = await driver.observeTestId('username', request);
    await assert.rejects(field.fill('transient-input', request), {code: 'notPersisted'});
  }
  await app.getByTestId('username').fill('ada@example.com', {timeoutMs: 15000});
  // A password of the right length and the wrong content: the agent can
  // compare only the mask's length, so the app's own verdict is the check
  // that what was typed is what was asked for.
  await app.getByTestId('password').fill('correct-house', {timeoutMs: 15000});
  // The reply code is read directly: a failed target operation would end the
  // attempt. A password field is written, never read.
  const context = {signal: AbortSignal.timeout(15000), deadlineMs: Date.now() + 15000};
  const [password] = await driver.observeTestId('password', context);
  await assert.rejects(password.text(context), {code: 'unsupported'});
  await app.getByTestId('login').tap({timeoutMs: 15000});
  await app.getByTestId('login.status').toHaveText('Rejected', 15000);
  // The second fill replaces the first in a field that already has the focus.
  const submit = testInfo.project.name.startsWith('ios:');
  await app.getByTestId('password').fill('correct-horse', {timeoutMs: 15000, submit});
  if (!submit) await app.getByTestId('login').tap({timeoutMs: 15000});
  // @9l-outcome signed-in
  await app.getByTestId('home.title').toHaveText('Welcome', 15000);
  await app.getByTestId('dismiss').toBeVisible(15000);
  const request = () => ({signal: AbortSignal.timeout(15000), deadlineMs: Date.now() + 15000});
  await app.getByTestId('summary').toBeVisible(15000);
  await app.getByTestId('fragment').toBeVisible(15000);
  const [fragment] = await driver.observeTestId('fragment', request());
  await assert.rejects(fragment.tap(request()), /unsupported_operation/);
  const twins = await driver.observeTestId('twin', request());
  assert.equal(twins.length, 2);
  await assert.rejects(twins[0].tap(request()), {code: 'ambiguous'});
  await app.getByTestId('tab').tap({timeoutMs: 15000});
  await app.getByTestId('tabResult').toBeVisible(15000);
  await app.getByTestId('fragment').toBeHidden(15000);
  await app.getByTestId('link').tap({timeoutMs: 15000});
  await app.getByTestId('linkResult').toBeVisible(15000);
  assert.equal((await driver.observeTestId('partial', request())).length, 0);
  const duplicates = await driver.observeTestId('duplicate', request());
  assert.equal(duplicates.length, 2);
  await assert.rejects(duplicates[0].tap(request()), {code: 'ambiguous'});
  const [close] = await driver.observeTestId('dismiss', request());
  await app.getByTestId('dismiss').toHaveState('enabled', true);
  await app.getByTestId('dismiss').tap({timeoutMs: 15000});
  await app.getByTestId('home.title').toHaveText('Closed', 15000);
  await app.getByTestId('dismiss').toBeHidden(15000);
  assert.equal(await close.visible(request()), false);
  assert.equal(await password.visible(request()), false);

  if (testInfo.project.name.startsWith('android:')) {
    const serial = app.deviceSerial();
    assert.match(serial, /^emulator-[0-9]+$/);
    const shell = (...args: string[]) => execFileSync(resolve(process.env.ANDROID_HOME!, 'platform-tools/adb'),
      ['-s', serial, 'shell', ...args], {timeout: 10000, stdio: 'ignore'});
    const until = async (probe: () => Promise<boolean>) => {
      const end = Date.now() + 15000;
      do {
        if (await probe()) return;
        await delay(250);
      } while (Date.now() < end);
      assert.fail('Device state did not settle');
    };

    // Rotate only this disposable phone. A landscape-only coordinate must
    // be accepted even though the recorded launch geometry was portrait.
    const portrait = await driver.viewport!(request());
    assert(portrait.height > portrait.width);
    shell('wm', 'user-rotation', 'lock', '1');
    await until(async () => (await driver.viewport!(request())).width > portrait.width);
    const {width, height} = await driver.viewport!(request());
    assert(width > height);
    await assert.rejects(driver.tapAt!({x: 10, y: height}, request()), /invalid_point/);
    await driver.tapAt!({x: width - 80, y: Math.floor(height / 2)}, request());
    shell('wm', 'user-rotation', 'lock', '0');
    await until(async () => (await driver.viewport!(request())).width === portrait.width);

    // Both strings are visible in one System UI row. Only the title can
    // select it. A body match must never authorize a tap.
    shell('cmd', 'notification', 'post', '-t', 'FixtureTitle', 'fixture', 'FixtureBody');
    shell('cmd', 'statusbar', 'expand-notifications');
    await until(async () => {
      try { return await driver.notificationVisible!('FixtureTitle', request()); }
      catch (error) {
        if ((error as {code?: string}).code === 'changed') return false;
        throw error;
      }
    });
    assert.equal(await driver.notificationVisible!('FixtureBody', request()), false);
    await assert.rejects(driver.tapNotification!('FixtureBody', request()), {code: 'missing'});
    assert.equal(await driver.notificationVisible!('FixtureTitle', request()), true);
    shell('cmd', 'statusbar', 'collapse');
  }
});
