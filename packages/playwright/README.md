# @9l/playwright

Use Playwright Test to check a shared workflow in Chromium, an Android
emulator and iOS Simulator. The [9lives runner](https://github.com/Quality-Max/9lives-runner)
selects the target and validates one execution receipt per job.

## Agent-ready Playwright results

Run ordinary Playwright specs with a standalone reporter. Replace the spec
path with yours. No 9lives CLI, account or fixture change is required.

```sh
npm install --save-dev @9l/playwright
npx playwright test tests/booking.spec.ts --reporter=@9l/playwright/agent-reporter > agent.json
```

The reporter writes a single JSON object to stdout with Playwright's final
status, counts for every selected test and up to 100 test records, unexpected
outcomes first. Keep the command's exit code. Missing JSON means you have no
report. For validated receipts and the `incomplete` verdict, use the CLI.

[See the schema, GitHub Actions example and comparison](https://docs.9lives.run/docs/agent-results)
or [inspect failures via MCP](https://docs.9lives.run/docs/mcp).

## Share a TypeScript test

Use `createTargetTest` to configure the web page and the native driver for
each target. These lines come from the [transfer spec](https://github.com/Quality-Max/9lives-runner/blob/main/demo/transfer/transfer.spec.ts).

```ts
await app.getByTestId('amount').fill('5', {timeoutMs: 60_000});
await app.getByTestId('send').tap({timeoutMs: 15_000});
await app.getByTestId('receipt').toBeVisible(10_000);
```

The full test also checks the receipt text and handles an Android-only
recipient. Match your test IDs across builds and keep browser-specific
operations on `page`. The two experimental native drivers work without
an Appium server. Follow the [shared demo guide](https://github.com/Quality-Max/9lives-runner/blob/main/demo/transfer/README.md)
to run the passing and broken builds.

After `await app.open()`, use `app.supports('screenDigest')` before an
optional read. Both native drivers can return
a SHA-256 digest of the current screen without saving the image. Keep the
receipt assertion even when the screen changes.
[Check available operations](https://github.com/Quality-Max/9lives-runner/blob/main/docs/targets.md#check-an-operation-before-calling-it).

## Reuse WebdriverIO-style steps

Import `NativeSteps` from `@9l/playwright/native-steps` to port a helper
one selector at a time. The adapter uses the current target session.

```ts
const steps = new NativeSteps(app, {selectors: {'~amount': 'amount'}});
await steps.driver.$('~amount').setValue('5');
await steps.tap('send');
await app.getByTestId('receipt').toHaveText('Sent $5');
```

[Supported calls and migration limits](https://github.com/Quality-Max/9lives-runner/blob/main/docs/native-steps.md).

## Add steps to a web test

The `n9l` fixture provides `step` and bounded natural-language `goal` methods.
Keep ordinary Playwright assertions to establish the expected behavior. A goal
completing does not verify that behavior.

## Install

Published on [npm](https://www.npmjs.com/package/@9l/playwright):

```sh
npm install --save-dev @9l/playwright@0.12.0 @playwright/test@1.66.0
npm exec playwright install chromium
```

Use Node 24 (Node 22 minimum) and Chromium. With the 0.12.0 CLI, use
Playwright 1.61.1 through 1.66.0.
The SDK accepts `@playwright/test` `>=1.61.1 <2`. Qualified runner targets are
macOS, Linux and Windows on amd64 and arm64.

The Go `9l` executable is also required. Use the
[CLI installation guide](https://github.com/Quality-Max/9lives-runner/blob/main/docs/install.md)
for release availability or install from source with Go 1.27.3 or newer.
This npm package does not install Go or
bundle the runner, browsers or a hosted service. No platform account is needed.

## Use

```ts
import {test, expect} from '@9l/playwright';

test('checkout confirms one order', async ({page, n9l}) => {
  await page.goto('http://localhost:3000/checkout');
  await n9l.step('place order', async () => {
    await page.getByRole('button', {name: 'Place order'}).click();
    await expect(page.getByRole('status')).toHaveText('Order confirmed');
  });
});
```

Start the example application, then run the selected spec through the Go engine:

```sh
9l run tests/checkout.spec.ts --sdk --format json
```

Use `--pass-env NAME` for explicitly approved application settings. Browser
handles and goal parameter values stay in the worker; provider credentials stay
in Go. The `n9l` fixture requires the engine identity supplied by `--sdk`.
Existing Playwright specs and configuration remain usable independently.

Natural-language goals use finite observed controls and typed actions, with
budgets and a conservative stop policy. See the
[goal contract](https://github.com/Quality-Max/9lives-runner/blob/main/docs/goals.md)
and [SDK bridge](https://github.com/Quality-Max/9lives-runner/blob/main/docs/sdk-bridge.md).
The CLI has an experimental first slice of independent behavioral
verification, `9l run --verify`, which checks HTTP postconditions declared
outside the spec from the engine process; this package takes no part in it.
Live provider accuracy, broader independent verification, verified replay,
iOS and Android devices beyond those listed below are not qualified features.

## Native device agents (experimental)

Update the CLI and SDK together for `9l.target/7`. Run `9l driver install android`
or `9l driver install ios`, then `9l driver doctor android` or `9l driver doctor ios`.
Select `nativeAndroidTargetDriver` or `nativeIOSTargetDriver` in your fixture.
Each factory finds its installed agent automatically. Keep supplying your app
and its expected digest. See [installation and examples](https://github.com/Quality-Max/9lives-runner/blob/main/docs/device-protocol.md).
The following sections cover the Appium factories.

## iOS Simulator (experimental)

Since 0.7.0 the package includes an experimental `@9l/playwright/ios` driver.
It is qualified from a source checkout on one Mac only, and its setup needs
the pinned tools and WebDriverAgent build script from the repository. See the
[setup, supported operations and limits](https://github.com/Quality-Max/9lives-runner/blob/main/docs/ios-driver.md).
It is not included in the stable support matrix.

## Android (experimental)

The Android target drives an owned emulator or an attached phone through
Appium 3.8.0 and UiAutomator2 8.7.0, with the same `app` fixture a web
target uses. It is qualified on API 35 emulators and one Android 17 phone;
see [Android setup and qualification limits](https://github.com/Quality-Max/9lives-runner/blob/main/docs/android-driver.md).

1. Install the matching 0.12.0 CLI and `@9l/playwright` together (see
   [installation](https://github.com/Quality-Max/9lives-runner/blob/main/docs/install.md)),
   and the pinned automation tooling once, outside your project:

   ```sh
   npm install --prefix ~/.9l/android-tools --save-exact --ignore-scripts \
     appium@3.8.0 appium-uiautomator2-driver@8.7.0
   ```

   For another location, set `NINELIVES_ANDROID_TOOLS`.

2. Check the host. Doctor reports Java, the SDK, build-tools, AVDs, devices
   and the pinned tooling, each with a fix:

   ```sh
   9l doctor --android
   ```

3. Construct the driver in the shared target fixture and name the Playwright
   project `android:<alias>`:

   ```ts
   import {createTargetTest} from '@9l/playwright';
   import {androidTargetDriver} from '@9l/playwright/android';

   export const test = createTargetTest({
     native: target => androidTargetDriver({
       appId: target.appId, avd: 'Pixel_API_35',
       apk: 'build/app.apk', apkSHA256: '<digest>',
       appPackage: 'com.example.app', activity: '.MainActivity',
     }),
   });
   ```

   ```ts
   // playwright.config.ts
   import {defineConfig} from '@playwright/test';

   export default defineConfig({
     // A cold emulator boot fits in open()'s 180-second bound, which needs
     // a test timeout above Playwright's 30-second default.
     timeout: 240_000,
     // 9l owns attempts: a Playwright retry is refused.
     retries: 0,
     projects: [{name: 'android:app'}],
   });
   ```

4. Run through the engine, forwarding the variables the driver relies on.
   `9l run` passes only a fixed environment to tests:

   ```sh
   9l run tests/login.spec.ts --sdk --target android:app \
     --pass-env ANDROID_HOME,JAVA_HOME,NINELIVES_ANDROID_TOOLS
   ```

   Forward `ANDROID_SDK_ROOT`, `ANDROID_AVD_HOME` or `HOMEBREW_PREFIX` too if
   your SDK or AVDs are found through them. `9l doctor --android` says which.

The driver holds the device's only UI-automation connection while a session
is open, so a spec-side `adb shell uiautomator dump` returns nothing. Use the
fixture's operations instead, and `app.deviceSerial()` for other adb commands.

## License

Apache-2.0. The package includes `LICENSE` and `NOTICE`.
