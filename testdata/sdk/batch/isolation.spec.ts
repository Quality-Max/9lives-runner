import {createTargetTest} from '@9l/playwright';
import {nativeAndroidTargetDriver} from '@9l/playwright/android';
import {nativeIOSTargetDriver} from '@9l/playwright/ios';
import {appendFileSync, readFileSync} from 'node:fs';
import {resolve} from 'node:path';

const scratch = resolve(__dirname, '../../../.context');
const record = (event: object) => appendFileSync(resolve(scratch, process.env.NINELIVES_RUN_ID + '-timings.jsonl'), JSON.stringify(event) + '\n', {mode: 0o600});
const scenario = process.env.BATCH_CASE;
const flows = [
  {id: 'A', timeout: 410_000, expected: process.env.EXPECT_A ?? 'Signed in'},
  {id: 'B', timeout: 420_000, expected: scenario === 'failure' ? 'Signed out' : 'Signed in'},
  {id: 'C', timeout: 430_000, expected: process.env.EXPECT_C ?? 'Signed in'},
];

const test = createTargetTest({
  cleanBaseline: {testId: 'session.status', text: 'Signed out'},
  failureScreenshot: true,
  onDeviceEvent: record,
  native: ({kind, appId}) => {
    const fixture = JSON.parse(readFileSync(resolve(scratch, kind + '-fixture/isolation/build.json'), 'utf8'));
    const buttonLabels = scenario === 'change' && test.info().title === 'C' ? {login: 'Sign in'} : undefined;
    if (kind === 'android') return nativeAndroidTargetDriver({
      appId, buttonLabels, avd: process.env.NINELIVES_ANDROID_AVD!, apk: fixture.apk, apkSHA256: fixture.apkSHA256,
      activity: fixture.activity, appPackage: fixture.appPackage,
    });
    return nativeIOSTargetDriver({
      appId, buttonLabels, ...fixture, deviceType: 'com.apple.CoreSimulator.SimDeviceType.iPhone-16',
      runtime: process.env.BATCH_RUNTIME ?? 'com.apple.CoreSimulator.SimRuntime.iOS-26-5',
    });
  },
});

for (const flow of flows) test(flow.id, async ({app}, info) => {
  info.setTimeout(flow.timeout);
  await app.open({clean: true, timeoutMs: 180_000});
  const start = performance.now();
  try {
    await app.getByTestId('session.status').toHaveText('Signed out');
    await app.getByTestId('sign-in').tap();
    await app.getByTestId('session.status').toHaveText(flow.expected, 10_000, {poll: false});
  } finally { record({event: 'flow', id: flow.id, ms: Math.round(performance.now() - start)}); }
});
