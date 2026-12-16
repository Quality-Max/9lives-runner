import {createTargetTest} from '@9l/playwright';
import {appendFileSync} from 'node:fs';
import {managed} from '../../../packages/playwright/dist/device-batch';
import {fakeFinance} from './fake-finance';

// Synthetic transport, real Playwright worker loss. No emulator or app build.
const test = createTargetTest({
  deviceReuse: 'batch',
  cleanBaseline: {testId: 'amount', text: '5'},
  native: (target, info) => {
    if (process.env.NINELIVES_DEVICE_REUSE !== undefined) throw Error('expected SDK-only mode');
    const driver = fakeFinance(target, 'healthy');
    const exit = (phase: string) => {
      appendFileSync(process.env.NINELIVES_TARGET_EFFECTS!, phase + '\n');
      process.exit(2);
    };
    return managed({
      ...driver,
      async openClean(c) {
        if (info.title === 'exit during open') exit('open');
        await driver.open(c);
        await (await driver.observeTestId('amount', c))[0].fill('5', c);
      },
      runtime: () => ({
        appPackage: 'dev.ninelives.fixture', apkSHA256: 'a'.repeat(64), versionCode: '1', versionName: '1', signer: 'unknown',
        api: '35', release: '15', abi: 'arm64-v8a', display: 'unknown', displayWidth: '0', displayHeight: '0', density: '0',
        posture: 'unknown', emulator: '36.4.9', deviceProtocol: '9l.device/1', agentSHA256: 'b'.repeat(64),
        worker: info.workerIndex.toString(16).padStart(64, '0'),
      }),
    }, target, {
      async prepare() {},
      async reset() { exit('reset'); },
      async screenshot() { throw Error('unexpected capture'); },
    });
  },
});

for (const title of ['exit during open', 'seed', 'exit during reset', 'recovery']) {
  test(title, async ({app}) => {
    await app.open();
    await app.getByTestId('send').tap();
    await app.getByTestId('receipt').toHaveText('Sent $5');
  });
}
