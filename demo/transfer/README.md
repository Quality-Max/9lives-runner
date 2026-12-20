# Check a $5 transfer across web and native mobile

[Watch the healthy run](https://9lives.run/transfer/healthy.mp4) ·
[Watch the defect run](https://9lives.run/transfer/defect.mp4) ·
[Read the spec](transfer.spec.ts)

One test uses the [shared target API](../../docs/targets.md) to submit a
transfer and check its receipt. The web fixture runs in Chromium. The
native drivers exercise Android Views and UIKit. These are local test
fixtures with no bank connection. The Android app also takes a recipient
and sets a confirmation checkbox before the receipt is checked.

## Start with Chromium

Use a checkout containing this demo, Node 24 and the [9l CLI](../../docs/install.md)
matching the workspace SDK. Run from the repository root. The recordings
used the 0.11.0 CLI and SDK. The commands below build the workspace SDK.

```sh
npm ci
npm run build
npm exec playwright install chromium
9l --version
9l doctor --sdk --format json
9l run demo/transfer/transfer.spec.ts --sdk --config demo/transfer/playwright.config.ts \
  --target web:finance --attempts 1 --format json
```

## Add native targets

Follow the [driver prerequisites](../../docs/device-protocol.md#install-and-check-drivers).
Use a configured API 35 AVD with `ANDROID_HOME` and `JAVA_HOME` set.
Set `NINELIVES_ANDROID_AVD` to its name. For iOS, use Apple silicon,
full Xcode, the iPhone 16 device type and a matching Simulator runtime.
Set `NINELIVES_IOS_OS` to its version, for example `27.0`.
Use only trusted local builds. The build scripts write the app paths and
digests consumed by the spec under `.context/`.

```sh
# Android
9l driver install android
9l driver doctor android
node scripts/build-android-fixture.cjs healthy
node scripts/build-android-fixture.cjs defect

# iOS Simulator
9l driver install ios
9l driver doctor ios
node scripts/build-ios-fixture.cjs

9l driver list --format json
```

## Run the same assertion twice

On a Mac with both platforms ready, use the function below. Remove target
flags for any platforms you did not set up. One worker boots devices in
sequence. Each invocation gets its own receipts. The broken run should exit 1.

```sh
run_transfer() {
  TRANSFER_CASE="$1" 9l run demo/transfer/transfer.spec.ts --sdk \
    --config demo/transfer/playwright.config.ts \
    --target web:finance --target android:finance --target ios:finance \
    --workers 1 --attempts 1 --timeout 13m --deadline 35m \
    --pass-env TRANSFER_CASE,NINELIVES_DRIVER_DIR,NINELIVES_ANDROID_AVD,ANDROID_HOME,ANDROID_AVD_HOME,JAVA_HOME,NINELIVES_IOS_OS,DEVELOPER_DIR \
    --receipt-dir ".context/transfer-$1" --format json
}
run_transfer healthy > .context/healthy.json
run_transfer defect > .context/defect.json  # expected exit 1
```

## What the agent should check

| Target | Expected and healthy | Observed on defect |
| --- | --- | --- |
| `web:finance` | Sent $5 | Sent $6 |
| `android:finance` | Sent $5 to Ada | Sent $6 to Ada |
| `ios:finance` | Sent $5 | Sent $999 |

Check `outcome` and one validated receipt per selected target. Each should
have one executed test. The healthy run passes. For the defect run look in
`failureSummary.tests` for operation `assert-text` and class `assertion`.
Both native receipts should identify the `app` layer. A timeout opening a
device is a different failure. A nonzero exit alone cannot demonstrate
detection of the wrong amount.

For a quick summary with `jq`, compare the failed operations in the two runs.

```sh
jq '.receipts[] | {target, status, validated, executedTests,
  failures: [.failureSummary.tests[]? | {operation, class, layer}]}' \
  .context/healthy.json .context/defect.json
```

### Run from an MCP client

After building the fixtures, start the server in the repository root.
Forward only the settings for the platforms you plan to use.

```sh
9l mcp --execution-approval=elicit --allow-env TRANSFER_CASE \
  --pass-env NINELIVES_DRIVER_DIR,NINELIVES_ANDROID_AVD,ANDROID_HOME,ANDROID_AVD_HOME,JAVA_HOME,NINELIVES_IOS_OS,DEVELOPER_DIR
```

If `tools/list` includes `target` on [`run_test`](../../docs/mcp.md#run-one-sdk-target),
pass these arguments to run the healthy iOS fixture.

```json
{"spec":"demo/transfer/transfer.spec.ts","target":"ios:finance","config":"demo/transfer/playwright.config.ts","env":{"TRANSFER_CASE":"healthy"},"run_timeout":780}
```

Repeat with `web:finance` and `android:finance`. Change `TRANSFER_CASE` to
`defect` and check the same operation and class as above for each project.
Use the CLI commands above if the server lacks `target`. To attach
`--agent-provenance`, select one job per CLI invocation and follow the
[agent guide](../../docs/agent-setup.md).

## About the recordings

The clips combine screenshots taken after opening each fixture, filling
the fields and tapping Send. Capture used a separate instrumented copy of
the test, a narrow Chromium viewport, an Android API 35 emulator and iPhone
16 Simulator on iOS 27.0. The frames are cropped, aligned by step and paced
for reading. The [six saved results](../../website/app/transfer-demo/runs.json) come from
separate executions of the original spec. The captions summarize those results. Timing and device
startup are omitted. See the [qualification limits](../../docs/compatibility.md)
before using the experimental drivers on other apps or devices.
