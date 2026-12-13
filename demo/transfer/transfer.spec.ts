import type {Page} from '@playwright/test';
import {createTargetTest} from '@9l/playwright';
import {nativeAndroidTargetDriver} from '@9l/playwright/android';
import {nativeIOSTargetDriver} from '@9l/playwright/ios';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';

const mode = process.env.TRANSFER_CASE ?? 'healthy';
if (mode !== 'healthy' && mode !== 'defect') throw new Error('Unknown transfer fixture');

async function openWeb(page: Page) {
  const html = readFileSync(resolve(__dirname, 'transfer.html'), 'utf8');
  await page.setContent(html);
  if (mode === 'defect') await page.evaluate(() => document.body.dataset.defect = 'true');
}

const test = createTargetTest({
  web: {open: openWeb, reset: openWeb},
  native(target) {
    const file = resolve(__dirname, '../../.context', target.kind + '-fixture', mode, 'build.json');
    const build = JSON.parse(readFileSync(file, 'utf8'));
    if (target.kind === 'android') {
      return nativeAndroidTargetDriver({
        appId: target.appId, avd: process.env.NINELIVES_ANDROID_AVD!,
        apk: build.apk, apkSHA256: build.apkSHA256, appPackage: build.appPackage, activity: build.activity,
      });
    }
    if (target.kind === 'ios') {
      const os = process.env.NINELIVES_IOS_OS ?? '27.0';
      if (!/^[0-9]{1,3}(\.[0-9]{1,5}){1,2}$/.test(os)) throw new Error('Invalid iOS runtime');
      return nativeIOSTargetDriver({
        appId: target.appId, app: build.app, appSHA256: build.appSHA256, bundleId: build.bundleId,
        runtime: 'com.apple.CoreSimulator.SimRuntime.iOS-' + os.replaceAll('.', '-'),
        deviceType: 'com.apple.CoreSimulator.SimDeviceType.iPhone-16',
      });
    }
    throw new Error('Unsupported transfer target');
  },
});

test('the receipt shows the amount sent', async ({app}, info) => {
  const android = info.project.name === 'android:finance';
  const expected = android ? 'Sent $5 to Ada' : 'Sent $5';

  await app.open(info.project.name === 'ios:finance' ? {timeoutMs: 600_000} : {});
  await app.getByTestId('amount').toBeVisible(60_000);
  if (android) await app.getByTestId('recipient').fill('Ada');
  await app.getByTestId('amount').fill('5', {timeoutMs: 60_000});
  await app.getByTestId('send').tap({timeoutMs: 15_000});
  await app.getByTestId('receipt').toBeVisible(10_000);
  // Android shows a focus-change message until the click handler finishes.
  if (android) await app.getByTestId('confirmed').toHaveState('checked', true);
  await app.getByTestId('receipt').toHaveText(expected, 15_000, {poll: false});
});
