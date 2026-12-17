# iOS Simulator with XCTest

Drive a Simulator app from a Playwright Test spec. The experimental native driver builds an XCTest agent from the CLI, creates a disposable Simulator, installs your app and reads its accessibility tree. You can run it locally without an Appium server or a cloud account.

## Prepare a Mac

Use Apple silicon, full Xcode and an installed iOS Simulator runtime. The example uses iPhone 16 and iOS 26.5. Select a runtime installed on your Mac that can run the fixture. The driver targets Simulator builds. Real iPhones are outside its scope.

[Install the CLI](install.md), then run these checks. If Xcode Command Line Tools is active, point `DEVELOPER_DIR` at the full Xcode app’s `Contents/Developer` directory first.

```sh
xcodebuild -version
xcrun simctl list runtimes
9l driver install ios
9l driver doctor ios
```

Look for `installed` and an available runtime. Doctor checks prerequisites. The transfer below checks that the agent can launch and interact with an app. Reinstall the driver after switching Xcode builds.

## Run a UIKit transfer

Use a [source checkout](../) matching `9l --version` and Node 24. From the repository root, build the SDK and the local fixture. No money changes hands.

```sh
npm ci
npm run build
node scripts/build-ios-fixture.cjs
export NINELIVES_IOS_OS=26.5
9l run demo/transfer/transfer.spec.ts --sdk \
  --config demo/transfer/playwright.config.ts --target ios:finance \
  --attempts 1 --timeout 13m --deadline 15m --format json \
  --pass-env NINELIVES_IOS_OS,DEVELOPER_DIR,NINELIVES_DRIVER_DIR
```

The [test](../demo/transfer/transfer.spec.ts) enters 5, taps Send and expects the receipt to read **Sent $5**. Look for one executed test and a validated, passing receipt. To see the assertion fail, run the command again with `TRANSFER_CASE=defect` before `9l` and add `TRANSFER_CASE` to the forwarded names. The broken fixture displays **Sent $999**. Check for `assert-text` on the app layer.

## Connect your own app

Install the [matching SDK](install.md#sdk) in your project. Supply a trusted Simulator `.app`, its [iosAppDigest](device-protocol.md#ios-simulator) and its bundle identifier. Use the Simulator runtime and device type identifiers from `xcrun simctl list`. This excerpt shows how the transfer fixture wires its build metadata into the target.

```ts
import { createTargetTest } from '@9l/playwright';
import { nativeIOSTargetDriver } from '@9l/playwright/ios';

const test = createTargetTest({
  native: ({ appId }) => nativeIOSTargetDriver({
    appId, app: build.app, appSHA256: build.appSHA256,
    bundleId: build.bundleId,
    runtime: 'com.apple.CoreSimulator.SimRuntime.iOS-26-5',
    deviceType: 'com.apple.CoreSimulator.SimDeviceType.iPhone-16',
  }),
});
```

Give the relevant controls unique accessibility identifiers. Replace the example’s `build` with your own trusted metadata and declare the corresponding [Playwright project](../demo/transfer/playwright.config.ts). For a button with only a title, register an [exact label](device-protocol.md#buttons-without-identifiers). Use [explicit alert handling](device-protocol.md#submitting-a-field-and-answering-an-alert) for system prompts.

## Diagnose a slow open

Inspect [startup phases](device-protocol.md#native-startup-diagnostics) before increasing a timeout. The Simulator must boot, install the app and connect XCTest before the first assertion. A failure during setup leaves the receipt text untested. The example allows up to ten minutes for the iOS open.

For repeated flows, compare [Simulator templates](device-protocol.md#ios-simulator-templates) with [batch reuse](native-batch.md). Teams already using WebDriverAgent can review the separate [Appium setup and qualification](ios-driver.md).
