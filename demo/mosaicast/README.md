# Does Mosaicast show the song you picked?

[Replay the recorded steps](https://9lives.run/mosaicast) · [Read the test](demo.spec.ts) · [Inspect the run summaries](results.json)

[Mosaicast](https://github.com/Desperado/mosaicast) is a mobile remote for
Yamaha MusicCast. This example uses its offline demo. A clean install opens
in English, enters the demo, opens **Low tide hours**, goes to page two,
taps **Last light** and returns to the player.

| Run | Pause visible | Displayed title | Test |
| --- | --- | --- | --- |
| iOS 27.0 Simulator, iPhone 16 | Yes | Last light | Pass |
| Android 15 emulator, API 35 | Yes | Last light | Pass |
| iOS with a deliberate change to demo data | Yes | Wrong selection | Expected failure |

The first check below succeeds in all three runs. Only the last one tells
us whether the player shows the requested track.

```ts
await app.getByTestId('pause').toBeVisible();
await app.getByTestId('now-playing-title').toBeVisible();
await app.getByTestId('now-playing-title').toHaveText('Last light');
```

The failed receipt identifies an app assertion on `now-playing-title`
with operation `assert-text`. A timeout during startup would not demonstrate
this bug. The test checks the UI only. It does not assess sound, physical
receivers, local network access or store builds.

## Prepare a local app

Use a fresh checkout of [the tested revision](https://github.com/Desperado/mosaicast/tree/0842f7bcb1dba452cccbed36646e810b0d0a2007).
Start in the root of this 9lives repository. The first patch exposes the
player title through a test ID and leaves playback behavior unchanged.

```sh
example="$PWD/demo/mosaicast"
git clone https://github.com/Desperado/mosaicast.git ../mosaicast-example
cd ../mosaicast-example
git checkout --detach 0842f7bcb1dba452cccbed36646e810b0d0a2007
git apply "$example/player.patch"
npm ci
cd apps/mobile
export APP_VARIANT=development
```

Follow the [native build guide](https://github.com/Desperado/mosaicast/blob/0842f7bcb1dba452cccbed36646e810b0d0a2007/docs/native-builds.md).
Build locally with bundled JavaScript and identifier
`io.github.desperado.mosaicast.dev`. Choose one or both platforms.

- **iOS** — On a Mac with full Xcode and CocoaPods, run
  `npx expo prebuild --platform ios`. Open the generated workspace in
  Xcode and build the Release configuration for an iPhone simulator.
  Locate the .app under Release-iphonesimulator in the build products.
- **Android** — With the Android SDK and JDK 17 installed, run
  `npx expo prebuild --platform android`, then
  `(cd android && ./gradlew :app:assembleRelease)`. Use the installable
  APK under `android/app/build/outputs/apk/release` for the emulator ABI.

Use trusted local builds. The spec computes digests of the files you
supply. Keep the two iOS builds in separate directories for comparison.

## Run the spec

We used 9lives CLI and SDK 0.10.1 with the experimental native drivers.
[Install the CLI](../../README.md#install-and-run) and use the matching
SDK. From the 9lives repository root build the workspace packages.

```sh
npm ci
npm run build
cd demo/mosaicast
9l --version
9l doctor
```

Run the following commands from this directory. Replace the sample paths
and AVD name. Each invocation gets one attempt and a disposable target.

### iOS Simulator

The default is an iPhone 16 with iOS 27.0. Set `MOSAICAST_RUNTIME` for a
different installed runtime identifier.

```sh
export MOSAICAST_IOS_APP=/absolute/path/to/MosaicastDev.app
9l driver install ios
9l driver doctor ios
9l run demo.spec.ts --sdk --target ios:mosaicast \
  --pass-env MOSAICAST_IOS_APP,MOSAICAST_RUNTIME,DEVELOPER_DIR \
  --workers 1 --attempts 1 --timeout 300s --deadline 360s --failure-details --format json
```

### Android emulator

Set `ANDROID_HOME` to the SDK directory. Choose a dedicated AVD from
`emulator -list-avds`. For system Back the 0.10.1 example calls adb
only on the emulator serial supplied by the active 9lives session.

```sh
export MOSAICAST_APK=/absolute/path/to/app-release.apk
export MOSAICAST_AVD=QualityMax_API_35
9l driver install android
9l driver doctor android
9l run demo.spec.ts --sdk --target android:mosaicast \
  --pass-env MOSAICAST_APK,MOSAICAST_AVD,ANDROID_HOME \
  --workers 1 --attempts 1 --timeout 300s --deadline 360s --failure-details --format json
```

## Prove the check catches a mistake

In the root of the disposable Mosaicast checkout, run
`git apply "$example/wrong-song.patch"` using the path set above. This
changes only the simulated track title. Rebuild the simulator app, point
`MOSAICAST_IOS_APP` at that copy and repeat the same iOS command. Expect
a nonzero exit and the title assertion failure. Reverse the change with
`git apply -R "$example/wrong-song.patch"` in the same checkout.

[Results](results.json) contain selected receipt fields from one attempt
per build. The replay uses separate iOS capture runs with waits for
screenshots. It shares the first four frames across both builds, then
shows each build’s own final frame. Timing is illustrative. The website
does not launch a device or execute tests.

Mosaicast code excerpts and screenshots are credited to the
[Mosaicast contributors](MOSAICAST-LICENSE.txt).
