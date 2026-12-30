# Android without an emulator (experimental)

`nativeApksimTargetDriver` runs a Playwright Test spec against an app on
Google's `android apksim`, which runs an APK as a process on your computer
instead of booting a virtual machine. Use it for quick local feedback. Keep
an [emulator](native-android.md) or a [phone](android-driver.md) for the
result you rely on.

The simulator is an experimental, undocumented part of the Android CLI. Any
CLI update can change or remove it. The driver has run on one Apple silicon
Mac with Android CLI 1.1.17205650 (Android 17, API 37). It accepts Linux
x86_64 hosts, where it is untested.

> [!WARNING]
> The app runs as an ordinary process of your user account. Unlike on an
> emulator, nothing isolates its code from your files or network. Run only
> APKs you built or trust.

## Set up

You need the [Android instrumentation tools](native-android.md#prepare-an-emulator),
without the emulator or a virtual device, plus `/usr/bin/zip`, `/usr/bin/unzip` and the
Android CLI. The first command below downloads the simulator pack, about
280 MB. The driver never downloads it and stops if it is missing.

```sh
ANDROID_CLI_APKSIM=1 android --no-metrics apksim -- version
9l driver install android
```

## Select it in a spec

The factory is explicit. No existing driver switches to it.

```ts
import { createTargetTest } from '@9l/playwright';
import { nativeApksimTargetDriver } from '@9l/playwright/android';

const test = createTargetTest({
  native: ({ appId }) => nativeApksimTargetDriver({
    appId, apk: build.apk, apkSHA256: build.apkSHA256,
    appPackage: build.appPackage, activity: build.activity,
  }),
});
```

Use an `android:<alias>` project and pass `ANDROID_HOME`, `JAVA_HOME` and
any `NINELIVES_DRIVER_DIR` with `--pass-env`, as for the emulator.

## What works

| Operation | Support |
| --- | --- |
| `open`, `open({clean: true})`, `reset` | Every open starts an empty simulator, so both forms of `open` are clean. `reset` ends the app, clears its data and starts it again. |
| `getByTestId` with fill, tap, text, visible, enabled and checked | The same agent code and matching rules as on the [emulator](device-protocol.md#android-instrumentation) |
| `buttonLabels`, `textLabels` | Supported |
| Back, keyboard, terminate, activate, screenshots, coordinates, notifications, biometrics | Not available. They fail as `unsupported_operation`. Check `app.supports(name)`. |

An Android Views transfer and a Flutter login built in release mode have
run. A debug build of the same Flutter login crashes at launch. Compose, WebView
and split APKs are untested. Others report missing Play services and gaps
in deep links, offline mode and background behavior.

## Read the receipt

A receipt records `"device": "apksim"` with the Android CLI version in
`simulator`. It has no `emulator` field, so a pass here cannot be read as an
emulator or phone pass.

The agent runs inside the app's process. If the app crashes, the agent
ends with it and the failure cannot be placed as precisely as on an emulator,
where the agent outlives the app. `agentSHA256` is the digest of the installed
agent. The driver repackages that agent's code for each attempt with a manifest
that names your app, and signs the copy with a temporary key.

App data and app logs stay in the attempt's private directory and are
removed when it ends.

## Check it from source

```sh
npm ci
npm run smoke:apksim
```

The smoke runs five cases at once, each in its own simulator:

| Case | What it requires |
| --- | --- |
| `healthy` | The transfer passes. |
| `defect` | The wrong-amount build fails on its final text assertion. |
| `missing` | An absent ID stops the tap as `missing_test_id`. |
| `reset` | A second transfer passes after `reset`, starting from an unchecked box. |
| `hang` | The reporter records a passed `open` for this attempt before the engine times out the hanging test. A startup timeout fails the smoke. |

It then requires that no simulator process is left. It is not part of CI.
