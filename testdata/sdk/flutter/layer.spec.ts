import {createTargetTest} from '@9l/playwright';
import {iosTargetDriver} from '@9l/playwright/ios';
import {androidTargetDriver} from '@9l/playwright/android';
import {readFileSync, writeFileSync} from 'node:fs';
import {resolve} from 'node:path';

// A real Flutter app, built for debug, on an owned Simulator or emulator:
// what the layer probe reads from the app's own semantics tree when a
// control is not found. See docs/targets.md#which-layer-failed.
const mode = process.env.NINELIVES_FLUTTER_CASE ?? 'login';
const context = resolve(__dirname, '../../../.context');
const fixture = (platform: string) => JSON.parse(readFileSync(resolve(context, `flutter-fixture/${platform}.json`), 'utf8'));
// The smoke names one installed runtime explicitly; nothing selects "latest".
const os = process.env.NINELIVES_IOS_OS ?? '18.6';
if (!/^[0-9]{1,3}(\.[0-9]{1,5}){1,2}$/.test(os)) throw new Error('invalid NINELIVES_IOS_OS');
const facts = {stopReason: '', replaced: 0};
const persist = () => { if (process.env.NINELIVES_FLUTTER_PROBE) writeFileSync(process.env.NINELIVES_FLUTTER_PROBE, JSON.stringify(facts)); };

const test = createTargetTest({native: target => {
  if (target.kind === 'ios') {
    const built = fixture('ios'), wda = JSON.parse(readFileSync(resolve(context, 'ios-wda/build.json'), 'utf8'));
    return iosTargetDriver({appId: target.appId, app: built.app, bundleId: built.bundleId, appSHA256: built.appSHA256,
      runtime: `com.apple.CoreSimulator.SimRuntime.iOS-${os.replaceAll('.', '-')}`, deviceType: 'com.apple.CoreSimulator.SimDeviceType.iPhone-16',
      toolsRoot: resolve(__dirname, '../../../tools/ios'), wdaProducts: wda.products, appTree: 'flutter'});
  }
  const built = fixture('android');
  return androidTargetDriver({appId: target.appId, toolsRoot: resolve(__dirname, '../../../tools/android'),
    avd: process.env.NINELIVES_ANDROID_AVD ?? 'QualityMax_API_35', apk: built.apk, apkSHA256: built.apkSHA256,
    appPackage: built.appPackage, activity: built.activity, appTree: 'flutter'});
}}).extend({
  page: async () => { throw new Error('native requested a browser page'); },
  context: async () => { throw new Error('native requested a browser context'); },
  browser: async () => { throw new Error('native requested a browser'); },
});

test('Flutter login and the layer of a control that is not found', async ({app}, testInfo) => {
  const originalFetch = globalThis.fetch;
  let lost = false;
  // os-tree-lost is fault injection: from the moment `lost` is set, the OS
  // tree's answer to a lookup of the password field by its identifier is
  // replaced with "no matches". The app is untouched and still declares the
  // identifier, so only its own tree can say that the control exists. Every
  // other request, including the lookup by position, reaches the device.
  globalThis.fetch = async (input, init) => {
    const response = await originalFetch(input, init);
    if (!lost || !String(input).endsWith('/elements') || init?.method !== 'POST') return response;
    const lookup = JSON.parse(String(init.body)) as {using?: string; value?: string};
    if (lookup.using === 'xpath' || !lookup.value?.includes('password') || lookup.value.startsWith('rect.')) return response;
    facts.replaced++;
    return new Response(JSON.stringify({value: []}), {status: 200, headers: {'content-type': 'application/json'}});
  };
  try {
    // Each driver bounds its own open: an emulator's is shorter than a Simulator's.
    await app.open({timeoutMs: testInfo.project.name.startsWith('android:') ? 180000 : 300000});
    await app.getByTestId('username').fill('ada@example.com', {timeoutMs: 20000});
    // Neither the OS tree nor the app's own tree has this control.
    if (mode === 'absent') await app.getByTestId('no.such.control').tap({timeoutMs: 3000});
    // An identifier equal to its label, which the iOS driver refuses.
    if (mode === 'label') await app.getByTestId('twin.note').tap({timeoutMs: 3000});
    if (mode === 'os-tree-lost') {
      await app.getByTestId('password').toBeVisible(10000);
      lost = true;
    }
    await app.getByTestId('password').fill('correct-horse', {timeoutMs: mode === 'os-tree-lost' ? 3000 : 20000});
    await app.getByTestId('login').tap();
    // @9l-outcome flutter-signed-in
    await app.getByTestId('home.title').toBeVisible(15000);
  } catch (error) {
    const reason = (error as {reason?: unknown}).reason;
    if (typeof reason === 'string' && /^[a-z_]{1,64}$/.test(reason)) facts.stopReason = reason;
    throw error;
  } finally {
    globalThis.fetch = originalFetch;
    try { await app.close(); } finally { persist(); }
  }
});
