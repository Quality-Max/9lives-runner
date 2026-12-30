import {NativeSteps} from '@9l/playwright/native-steps';
import {createTargetTest} from '@9l/playwright';
import {nativeAndroidTargetDriver} from '@9l/playwright/android';
import {execFileSync} from 'node:child_process';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';

const scenario = process.env.NINELIVES_ANDROID_CASE ?? 'healthy';
const mode = scenario === 'late-frame' || scenario === 'late-label' ? 'healthy' : scenario;
const fault = mode === 'agent-lost' || mode === 'app-gone';
if (!fault && !['healthy', 'defect', 'state-defect', 'ambiguous', 'missing', 'focus-lost', 'recreated'].includes(mode)) throw new Error('invalid fixture');
const base = resolve(__dirname, '../../../.context');
const fixture = JSON.parse(readFileSync(resolve(base, 'android-fixture', fault ? 'healthy' : scenario, 'build.json'), 'utf8'));
const buttonLabels = {transferButton: 'SEND SYNTHETIC TRANSFER'};
const test = createTargetTest({native: target => nativeAndroidTargetDriver({
  snapshot: process.env.NINELIVES_ANDROID_SNAPSHOT || process.env.NINELIVES_ANDROID_BOOT_SHA256
    ? {name: process.env.NINELIVES_ANDROID_SNAPSHOT!, bootIdSHA256: process.env.NINELIVES_ANDROID_BOOT_SHA256!} : undefined,
  requireHostGateway: process.env.NINELIVES_ANDROID_REQUIRE_HOST_GATEWAY === '1',
  buttonLabels, appId: target.appId, avd: process.env.NINELIVES_ANDROID_AVD!,
  apk: fixture.apk, apkSHA256: fixture.apkSHA256, appPackage: fixture.appPackage, activity: fixture.activity,
})});

// @9l-requirement QUA-2204
test('instrumentation transfers the requested amount to the specified recipient', async ({app}) => {
  await app.open({clean: true, timeoutMs: 180000});
  // Exercise an explicit relaunch only in the lifecycle fault cases.
  if (fault) await app.reset({timeoutMs: 30000});
  await app.getByTestId('recipient').fill('Ada', {timeoutMs: 15000});
  const steps = new NativeSteps(app, {selectors: {'~amount': 'amount'}});
  await steps.driver.$('~amount').setValue('5');
  if (mode === 'healthy') await app.getByTestId('receipt').toHaveText('Recipient checked');
  await app.getByTestId('confirmed').toHaveState('checked', false);
  let before: string | undefined;
  if (mode === 'healthy') {
    if (!app.supports('screenDigest') || app.supports('answerAlert')) throw new Error('unexpected driver support');
    before = await app.screenDigest();
  }
  if (fault) {
    const serial = app.deviceSerial();
    if (!/^emulator-[0-9]+$/.test(serial)) throw new Error('expected owned emulator');
    execFileSync(resolve(process.env.ANDROID_HOME!, 'platform-tools/adb'), ['-s', serial, 'shell', 'am', 'force-stop',
      mode === 'agent-lost' ? 'dev.ninelives.agent' : 'dev.ninelives.fixture'], {timeout: 10000, stdio: 'ignore'});
  }
  if (scenario === 'late-label') {
    // The label is on screen before its button can be tapped.
    await app.getByTestId('open').tap();
    await app.getByTestId('transferButton').tap({timeoutMs: 15000});
  } else if (mode === 'healthy' || mode === 'defect') await steps.tapTextWhenEnabled(buttonLabels.transferButton, 15_000);
  else await app.getByTestId('send').tap({timeoutMs: 15000});
  // @9l-outcome visible-native-receipt
  await app.getByTestId('receipt').toBeVisible();
  // The view starts empty. The wrong-amount build checks the box after
  // writing the final receipt. Compare once to keep the agent available.
  if (mode === 'defect') await app.getByTestId('confirmed').toHaveState('checked', true);
  // @9l-outcome exact-native-transfer
  await app.getByTestId('receipt').toHaveText('Sent $5 to Ada', undefined, {poll: mode !== 'defect'});
  // @9l-outcome completed-native-transfer
  await app.getByTestId('confirmed').toHaveState('checked', true);
  if (before !== undefined && before === await app.screenDigest()) throw new Error('unchanged transfer screen');
});
