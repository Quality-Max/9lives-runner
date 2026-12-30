import {createTargetTest} from '@9l/playwright';
import {nativeApksimTargetDriver} from '@9l/playwright/android';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';
import {recordOpen} from '../../../scripts/apksim-open.cjs';

const scenario = process.env.NINELIVES_APKSIM_CASE ?? 'healthy';
if (!['healthy', 'defect', 'reset', 'missing', 'hang'].includes(scenario)) throw new Error('invalid fixture');
const mode = scenario === 'defect' || scenario === 'missing' ? scenario : 'healthy';
const fixture = JSON.parse(readFileSync(resolve(__dirname, '../../../.context/android-fixture', mode, 'build.json'), 'utf8'));
const test = createTargetTest({native: target => nativeApksimTargetDriver({
  appId: target.appId, apk: fixture.apk, apkSHA256: fixture.apkSHA256, appPackage: fixture.appPackage, activity: fixture.activity,
})});

test('the simulator transfers the requested amount to the specified recipient', async ({app}, testInfo) => {
  await app.open({clean: true, timeoutMs: 60000});
  // Never settles: the engine's timeout must stop the app and the simulator.
  if (scenario === 'hang') {
    await recordOpen(process.env.NINELIVES_ENGINE_EVENTS, process.env.NINELIVES_SMOKE_MARKER, testInfo.testId);
    await new Promise(() => setInterval(() => {}, 1000));
  }
  const transfer = async () => {
    await app.getByTestId('confirmed').toHaveState('checked', false);
    await app.getByTestId('recipient').fill('Ada');
    await app.getByTestId('amount').fill('5');
    await app.getByTestId('send').tap();
    await app.getByTestId('confirmed').toHaveState('checked', true);
    await app.getByTestId('receipt').toHaveText('Sent $5 to Ada', undefined, {poll: scenario !== 'defect'});
  };
  await transfer();
  if (scenario === 'reset') {
    // The transfer above checked the box, so a reset that kept the running
    // app would fail the first assertion of the second transfer.
    await app.reset();
    await transfer();
  }
  if (app.supports('screenDigest') || app.supports('back') || app.supports('terminate')) throw new Error('unexpected driver support');
});
