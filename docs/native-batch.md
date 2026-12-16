# Experimental native device reuse

A batch is one spec running on one native target in one Playwright worker.
Use the instrumentation or XCTest driver from [the agent guide](device-protocol.md).
The default is a fresh device per test. Separate CLI invocations, specs,
projects and worker processes never share a device. Appium, attached phones
and arbitrary custom drivers cannot join a batch.

## Replace a shell loop

Convert the loop's inputs into rows and its body into an imported function.
Register one ordinary Playwright test per row. Use default execution mode
with one worker. A serial describe group skips later tests after a failure.
Keep the config's retries at zero. The CLI target adapter also disables retries.

```ts
import {createTargetTest} from '@9l/playwright';
import {nativeAndroidTargetDriver} from '@9l/playwright/android';
import {build, transfer} from './fixture';

const test = createTargetTest({
  deviceReuse: 'batch',
  cleanBaseline: {testId: 'session.status', text: 'Signed out'},
  native: ({appId}) => nativeAndroidTargetDriver({...build, appId}),
});

const rows = [
  {id: 'A', env: {REGION: 'east'}, amount: '5', timeout: 240_000},
  {id: 'B', env: {REGION: 'west'}, amount: '9', timeout: 260_000},
];
for (const row of rows) test(row.id, async ({app}, info) => {
  info.setTimeout(row.timeout);
  await app.open({clean: true, timeoutMs: 180_000});
  await transfer(app, row.env, row.amount, info.outputPath('events.json'));
  await app.getByTestId('receipt').toHaveText('Sent $' + row.amount);
});
```

Pass a row's environment explicitly to the flow or its subprocess. Use
`--pass-env` with distinct names for runtime inputs and select the right
value per row. Avoid mutating `process.env`, import-time configuration,
shared mutable objects and repeated output paths. All rows trust the same
worker. If they require confidential process isolation, different host
environments or different app builds, keep separate jobs. Use opaque titles.
Playwright's private native output is deleted at job end. For lasting
non-sensitive fixture metrics use a run-specific local directory.

## Run the repository example

The [spec](../testdata/sdk/batch/isolation.spec.ts) uses the offline
Android SharedPreferences fixture or the iOS defaults and Keychain fixture.
Each test checks the signed-out state, signs in once and checks the result.
From a source checkout with installed matching drivers, a dedicated clean
API 35 AVD and the respective toolchains configured, run the applicable build
and command below. The iOS example uses iPhone 16 and iOS 26.5. Forward
`BATCH_RUNTIME` for another exact runtime identifier.

```sh
mkdir -p .context
go build -o .context/9l ./cmd/9l
npm ci
npm run build
node scripts/build-android-fixture.cjs isolation
node scripts/build-ios-fixture.cjs

.context/9l run testdata/sdk/batch/isolation.spec.ts --sdk \
  --config testdata/sdk/batch.config.ts --target android:finance \
  --device-reuse batch --workers 1 --attempts 1 --timeout 15m --deadline 16m \
  --pass-env ANDROID_HOME,JAVA_HOME,ANDROID_AVD_HOME,NINELIVES_ANDROID_AVD,EXPECT_A,EXPECT_C,BATCH_CASE \
  --receipt-dir .context/android --junit .context/android.xml --format json

.context/9l run testdata/sdk/batch/isolation.spec.ts --sdk \
  --config testdata/sdk/batch.config.ts --target ios:finance \
  --device-reuse batch --workers 1 --attempts 1 --timeout 15m --deadline 16m \
  --pass-env DEVELOPER_DIR,BATCH_RUNTIME,EXPECT_A,EXPECT_C,BATCH_CASE \
  --receipt-dir .context/ios --junit .context/ios.xml --format json
```

Set `NINELIVES_ANDROID_AVD` to the clean AVD name first. Add
`--pass-env NINELIVES_DRIVER_DIR` for a custom driver location.
Replace `batch` with `fresh` for the control. The CLI setting overrides
the SDK setting and fixes Playwright to one worker per job with no failure
cutoff. Go's `--workers` limits concurrent jobs. Give `--timeout` enough
time for the **whole spec**, including possible cold replacements and teardown.
Each test still has its own Playwright timeout and operation bounds.

Set `BATCH_CASE=failure` for a deliberately wrong second assertion. Expect
A passed, B failed, C passed in a new worker. Set `BATCH_CASE=change` to
change the label table before C and require a second device. With both
`--failure-details --keep-attachments` the example's `failureScreenshot: true`
also requests one bounded PNG per failed test while the session is live.
Keep these files private. No capture is guaranteed after cancellation.

## Admission and evidence

- Use only a reviewed, self-contained sandbox app. Its unique visible
  `cleanBaseline` control must report the relevant clean state, including
  authentication and any state the OS reset cannot verify. A matching
  landing-page title alone is insufficient. Without this contract the SDK
  uses fresh devices and records `unverified`. A failed baseline on a new
  device fails setup. This read never counts as a test assertion.
- Android checks the owned child, boot identity, agent connection, APK
  digests and display. It force-stops the app, clears data, drains broadcasts,
  resets app ops, checks runtime grants and notification keys and relaunches
  with input focus. The installation and instrumentation process stay live.
- iOS checks the owned booted UDID, name, model, runtime and build inputs.
  It terminates the app, resets privacy, uninstalls it, resets the disposable
  Simulator's entire Keychain, reinstalls and verifies the app, requires a new
  data container and rechecks the viewport. The XCTest runner stays live.
- These operations cannot establish a clean system browser, IME history,
  clipboard, shared storage, external accounts, notification authorization
  on every OS or backend data. Use fresh devices when those matter. Explicit
  system browser, alert, notification and serial operations retire the slot.
  Use only `app` in flows. Do not retain or operate raw driver references.
- An incompatible configuration, failed reset or dirty baseline retires
  the slot. The next open can provision once within its remaining budget.
  Failed cleanup fails the operation. No test body or mutation is replayed.
  Playwright replaces a worker after failure. Go owns process termination
  and Simulator reclamation after interruption.
- Each validated flow has a `tests[]` entry, a distinct Go-derived
  `attemptId`, target assertion count, decision and JUnit testcase. Find
  `flows/<attemptId>.json` beside the job's `receipt.json`. These local
  projections share the parent evidence digest and require the parent
  receipt. A broken stream never yields a passing test. With the CLI mode
  and a complete manifest, unvalidated flows are marked incomplete and
  reported as JUnit errors. Before discovery only the job can be reported.
- The example writes fixed events in `.context/<runId>-timings.jsonl`.
  Count actual boot phases, compare worker digests and verify every assertion.
  Android uses a pre-created AVD. Its boot phase ends at the console
  handshake, then bootstatus waits for guest readiness. iOS create, boot and
  bootstatus are separate. Open includes other phases. Reset includes
  baseline and any reinstall (`installMs` is a subset). Measure CLI wall
  time separately through exit. These timings are observational.

## Local fixture measurements

One paired block per platform on a single arm64 Mac, 2026-12-16. Three
sequential sign-ins in each invocation, Playwright 1.66.0, local CLI/SDK
build from the 0.10.2 tree, zero retries, no service. The Android emulator
used a dedicated API 35 Google APIs AVD and SwiftShader. The iPhone 16
Simulator used iOS 26.5 and Xcode 27.3. Android ran fresh first, iOS ran
batch first. All 12 scheduled tests started and passed with two target
assertions each. Each mode produced three flow files and three JUnit cases
per platform. Counts agree between startup traces and runtime worker hashes.

| Total seconds across A, B and C | Android fresh | Android batch | iOS fresh | iOS batch |
| --- | ---: | ---: | ---: | ---: |
| Device boots (count) | 3 | 1 | 3 | 1 |
| Create | prebuilt AVD | prebuilt AVD | 0.554 | 0.176 |
| Boot | 1.412 | 0.430 | 1.221 | 0.479 |
| Bootstatus | 43.017 | 14.269 | 48.366 | 17.111 |
| App install during open | 2.711 | 0.747 | 8.786 | 3.310 |
| Agent APK install | 2.096 | 0.418 | — | — |
| Instrumentation or XCTest server startup | 1.004 | 0.562 | 15.746 | 6.600 |
| Full open including baseline | 64.630 | 21.926 | 81.888 | 30.429 |
| Reset including baseline | — | 6.229 | — | 8.056 |
| App reinstall within reset | — | — | — | 0.779 |
| Flow bodies | 0.570 | 0.368 | 3.386 | 3.049 |
| Teardown | 4.839 | 1.603 | 11.304 | 3.690 |
| CLI wall clock | 70.906 | 31.011 | 97.386 | 45.996 |

Wall time includes process and reporting overhead. Full open includes the
startup rows above it. Android avoided two APK and two agent installations.
iOS still installed the app three times. This is a small synthetic observation
during development, before final reporting and runtime-check refinements.
It does not estimate production speedups or qualify other hosts.
