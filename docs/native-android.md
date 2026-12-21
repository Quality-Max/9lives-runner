# Android with instrumentation

Run a Playwright Test spec against an app on an Android emulator. The experimental native driver builds its instrumentation APK locally, owns the emulator and checks the app window before interacting with controls. No Appium server is required.

## Prepare an emulator

[Install the CLI](install.md). Set `ANDROID_HOME` and `JAVA_HOME` to absolute paths. Use JDK 17 or later, SDK Platform 35, Build Tools 35.0.0, adb, emulator tools and `/usr/bin/zip`. Create a dedicated API 35 virtual device. Choose its name from the list below and leave it stopped.

```sh
"$ANDROID_HOME/emulator/emulator" -list-avds
9l driver install android
9l driver doctor android
```

Check for an installed driver and available AVD. Doctor checks tools without booting a device. For the separate attached-phone path, see the [Appium guide](android-driver.md).

## Run an Android Views transfer

Use Node 24 in a [source checkout](../) matching `9l --version`. Replace `YOUR_AVD` with the virtual device name. The fixture runs locally with simulated transfers.

```sh
npm ci
npm run build
node scripts/build-android-fixture.cjs healthy
node scripts/build-android-fixture.cjs defect
export NINELIVES_ANDROID_AVD=YOUR_AVD
9l run demo/transfer/transfer.spec.ts --sdk \
  --config demo/transfer/playwright.config.ts --target android:finance \
  --attempts 1 --timeout 13m --deadline 15m --format json \
  --pass-env NINELIVES_ANDROID_AVD,ANDROID_HOME,ANDROID_AVD_HOME,JAVA_HOME,NINELIVES_DRIVER_DIR
```

The [test](../demo/transfer/transfer.spec.ts) fills Ada and 5, taps Send, checks the confirmation box state and expects **Sent $5 to Ada**. Look for one executed test and a validated, passing receipt. Run again with `TRANSFER_CASE=defect` before `9l` and add `TRANSFER_CASE` to the forwarded names. The broken fixture displays **Sent $6 to Ada**. Expect an app-layer `assert-text` failure.

## Connect your own APK

Use the [matching SDK](install.md#sdk). Supply a trusted APK, its SHA-256, package and launch activity. The following excerpt uses your build metadata and AVD name. Pair it with a named [Playwright project](../demo/transfer/playwright.config.ts).

```ts
import { createTargetTest } from '@9l/playwright';
import { nativeAndroidTargetDriver } from '@9l/playwright/android';

const test = createTargetTest({
  native: ({ appId }) => nativeAndroidTargetDriver({
    appId, avd, apk: build.apk, apkSHA256: build.apkSHA256,
    appPackage: build.appPackage, activity: build.activity,
  }),
});
```

Give controls unique test identifiers. For Flutter, check [semantics and text entry](device-protocol.md#flutter-semantics). For app restarts, navigation and notification flows, check [lifecycle operations](device-protocol.md#android-restart-and-back) and query `app.supports(name)` before relying on an operation.

For quicker local feedback without a virtual device, see the experimental [simulator target](apksim.md).

## Diagnose a launch failure

Find the setup phase in `targetSetup`. On a clean launch, Android can report a timeout while the first frame is still drawing. The driver can verify the resumed activity, focus and app window within the remaining deadline. It sends the launch intent once. See [launch diagnostics](device-protocol.md#android-launch-diagnostics) for the exact reasons.

When several tests use the same build, [batch reuse](native-batch.md) can save repeated boot time. Keep fresh devices if the app cannot prove a clean baseline between tests.
