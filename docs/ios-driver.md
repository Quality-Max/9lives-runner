# iOS Simulator (experimental)

This page describes the Appium driver, `iosTargetDriver`. A separate
[9lives XCTest agent](device-protocol.md) uses `9l driver install ios` and
`nativeIOSTargetDriver`. It has its own [native driver CI](device-protocol.md#native-driver-ci)
and a smaller set of operations.
The qualification results below apply to Appium.

A deterministic iOS driver, first released in 0.7.0-beta.1 and included since
0.7.0; 0.6.x does not include it. It is qualified from a source checkout on one host
only; unit tests use a synthetic transport and do not establish iOS support by
themselves. The package ships the driver, but setup needs this repository's
pinned tools (`tools/ios`) and `scripts/build-ios-wda.cjs`.

| Qualified | Not qualified |
| --- | --- |
| iOS 18.6 iPhone 16 Simulator on an Apple silicon Mac (M5 Pro, macOS 26.6.2, Xcode 27.2), with Appium 3.8.0 and XCUITest driver 10.43.1 | GitHub-hosted macOS runners, Intel Macs, other Xcode or iOS versions, other device types, real iPhones, goals, healing and verified replay |

On that host all twelve smoke cases qualified: the healthy transfer passed with
three target assertions in 39 seconds, a new simulator was usable 15 to 30
seconds after boot, and every owned device was removed, by its worker or,
when the worker was stopped first, by the engine. The smoke records the
host's Xcode version and requires the receipt to match it. This is the owned
Simulator foundation of
[QUA-2167](https://linear.app/quality-max/issue/QUA-2167), using build identity,
strict assertions and cleanup requirements from
[QUA-2108](https://linear.app/quality-max/issue/QUA-2108). Neither umbrella issue
is completed by this slice.

## Run from source

Install full Xcode with the iOS 18.6 Simulator runtime. Command Line Tools alone
are insufficient. The driver never downloads a runtime or selects a latest
runtime automatically.

```sh
npm ci
npm ci --prefix tools/ios --ignore-scripts
npm run smoke:ios
```

The smoke records `9l provenance`, which needs a branch. A release tag checkout
is a detached HEAD: run `git switch -c <name>` at the same commit first.

Before any case the smoke compiles the pinned WebDriverAgent for the Simulator
once (`scripts/build-ios-wda.cjs`, reused while the tools and Xcode are
unchanged), outside every open bound. That took 20 seconds on the qualified
host and 53 to 260 seconds on hosted runners. The step's duration and outcome
are kept in `host-preparation.json`. `NINELIVES_IOS_OS` names another installed
runtime for a comparison run; nothing selects a latest runtime.

### GitHub-hosted macOS runners are unqualified

No case has passed on a hosted runner. Every new simulator pays its own first
boot inside `open`, and there it took most of the 300-second bound:

| Runner | Boot until usable | Install | Open stopped in |
| --- | --- | --- | --- |
| `macos-15-intel`, Xcode 16.4 | 238 s | cut off after 57 s | install |
| `macos-15` (ARM), Xcode 16.4 | 180 s | 31 s | session creation |
| `macos-15` (ARM), Xcode 16.4, headless sessions | 263 s | cut off after 34 s | install |

Booting another simulator of the same runtime beforehand did not shorten the
next one's first boot (254 s, then 205 s). Headless sessions removed a second
boot that the pinned driver was adding, but the first boot alone still leaves
too little of the bound, and it varied from 180 to 263 seconds on the same
runner type. The `iOS Simulator` workflow is therefore manual and qualifies
nothing. Expect `open` to time out on these runners.

The smoke then builds an isolated UIKit fixture and runs twelve cases. Nine end
inside a worker that finishes its own teardown: a healthy transfer, a
deliberately wrong receipt, missing and duplicate controls, a label-only decoy,
a changed build digest, an unavailable runtime, cancellation, and a held
response that reaches its operation timeout. Cancellation and timeout must
start the actual native mutation, dispatch it once and remove the owned device.

Three stop the worker from outside while it holds a booted device, so its
teardown never runs: the engine is interrupted (`runner-cancel`), the attempt
reaches its timeout (`attempt-timeout`), and the worker process is killed
(`worker-kill`). Each requires the receipt to say the engine removed the
device, the device and every process of that attempt to be gone, and the run
not to pass. Every case checks that an unrelated simulator survives. A healthy run
must have three successful target assertions; the defect must fail the exact
receipt assertion. Sanitized receipts and probe facts live under
`.context/ios-qualification/`. A setup failure does not qualify the scenario.

For your own source-checkout spec:

```ts
import {createTargetTest} from '@9l/playwright';
import {iosTargetDriver, iosAppDigest} from '@9l/playwright/ios';

const app = '/absolute/path/Finance.app';
const test = createTargetTest({native: target => iosTargetDriver({
  appId: target.appId,
  app,
  appSHA256: iosAppDigest(app),
  bundleId: 'dev.example.finance',
  runtime: 'com.apple.CoreSimulator.SimRuntime.iOS-18-6',
  deviceType: 'com.apple.CoreSimulator.SimDeviceType.iPhone-16',
  toolsRoot: '/absolute/path/9lives-runner/tools/ios',
  // The "products" path in .context/ios-wda/build.json, written by
  // scripts/build-ios-wda.cjs.
  wdaProducts: '/absolute/path/ios-wda/derived/Build/Products',
})});

test('transfer receipt', async ({app}) => {
  await app.open();
  await app.reset();
  await app.getByTestId('amount').fill('5');
  await app.getByTestId('send').tap();
  await app.getByTestId('receipt').toHaveText('Sent $5');
});
```

Name the Playwright project `ios:finance`, then use
`9l run path/to/spec.ts --sdk --config path/to/config.ts --target ios:finance`.
Go supplies the private scratch directory and attempt identity. The driver
requires that engine context. For repeatable build selection, record the digest
when producing the app artifact and supply that recorded value to the test.
Computing it at test startup binds that run to the current local artifact.

`wdaProducts` is optional. With it, the driver checks the runner's bundle
identifier and platform before creating a device, copies the products into its
private scratch and has xcodebuild run them without compiling. Build them with
`node scripts/build-ios-wda.cjs` after installing the pinned tools, and rebuild
when those tools or Xcode change. Without it, WebDriverAgent is compiled inside
`open`, which needs a warm build machine to finish within the bound; that path
is not qualified.

Sessions are headless. The simulator is booted without a window and the pinned
driver is told to keep it that way; by default it would shut the device down
and boot it again through the Simulator app. In headless mode that driver
closes a Simulator app window that is already open on the Mac, so expect an
open Simulator window to close when a test starts. WebDriverAgent listens on
`127.0.0.1` only.

## Supported boundary

- An unpacked, signed Simulator `.app` with `DTPlatformName=iphonesimulator`.
  The bounded tree digest includes names, executable bits and bytes. Symlinks,
  special files, more than 4,096 entries or more than 512 MiB are refused. IPA
  files and physical-device builds are unsupported. The copied artifact and
  installed tree must match the declared digest, including after reset.
- One newly created Simulator, Appium process group and private automation home
  per driver. No attachment to an existing device, onboarding recovery or reuse
  of another session, and no automatic permission grants except Face ID for
  the app under test when `biometrics: {enrolled: true}` is declared (see
  [biometrics](#biometrics-on-the-owned-simulator)). Reset uninstalls and installs
  the frozen build again; it does not preserve app data.
- Tap, fill (with `submit` for the Return key), visibility, text equality and
  `enabled` state through the shared target API, plus `toHaveKeyboard()`,
  `hideKeyboard()` and `answerAlert()` (see
  [keyboard and system alerts](#keyboard-and-system-alerts)). Each action
  re-observes its control and requires one match. Mutations have no driver
  retries. Back, gestures, lifecycle commands outside reset, screenshots,
  bounds and coordinate actions are not implemented; optional operations stop
  as unsupported.
- Controls use exact accessibility identifiers restricted to the shared test-ID
  alphabet. WDA exposes `name = identifier || label`, without a raw identifier
  attribute. The predicate also excludes matching labels, so a label-only decoy
  cannot match. **An identifier equal to its label is unsupported**, even if a
  real identifier is present. Give controls distinct identifiers and labels.
- Native lifecycle operations have finite bounds (open defaults to 300 seconds;
  reset defaults to 60 seconds). In-worker abort stops the owned server process group and
  shuts down/deletes the owned Simulator. Cleanup bounds each command on its
  own: 15 seconds for shutdown, 30 for deletion and 30 for the inventory that
  must confirm the device is gone. The device is removed by the identifier
  `create` returned, so a slow inventory cannot cost deletion its turn; an
  inventory locates the device only when that identifier was lost. A cleanup
  failure fails the test; it cannot produce a passing receipt.
- A failed open records which phase failed in the receipt's `targetSetup`
  (`phase`, e.g. `install` or `session`). When an SDK timer interrupts
  startup, the driver reports the active phase with classification `unknown`.
  The failed operation keeps its `operation_timeout` or `deadline` reason.
  A rejected app reads as `mismatch`
  with a closed reason: `build-digest` (the copy differs from `appSHA256`),
  `build-installed` (the installed tree's names or bytes differ from that
  copy), `build-tree` (unsupported entries or over the 4,096-entry/512 MiB
  limits), `build-platform` (wrong bundle identifier or not a Simulator build)
  or `runtime-metadata` (version, build or runtime outside the recorded shape).
  These come only from the phases that handle the app (`artifact`, `install`,
  `metadata`). Prebuilt WebDriverAgent products retain their own limits of
  4,096 entries and 256 MiB. Exceeding either is a `wda` failure.
  Anything else in open is `unknown` /
  `device-state-unknown` with its phase.
- A Simulator is registered with CoreSimulator, outside the worker's process
  tree, so stopping the worker does not remove it. Before `simctl create` the
  driver writes a small ownership record (the unguessable device name, runtime
  and device type) into the attempt's private scratch, and deletes it once the
  device is confirmed gone. When the worker's process tree has stopped, after
  a normal finish, a cancellation, an attempt timeout or a killed worker, the
  engine reads any record that is left and removes exactly that device: one
  device with the recorded name, in the recorded runtime, of the recorded
  type, never a device chosen by its state. A fresh inventory decides the
  result, which the receipt lists as `targetCleanup` with `removed`, `absent`
  or `unconfirmed`. An unconfirmed device may still exist; that attempt cannot
  pass, and a record the engine cannot trust is never acted on. Removal uses
  the same per-command bounds within a two-minute budget for all records, and
  the engine stops waiting for a `simctl` that has not exited two seconds after
  its bound (its device is then `unconfirmed`), so a stopped attempt can take up
  to about two minutes longer to return when `simctl` hangs. Its status is decided when its
  worker stops, so that time never turns a finished attempt into a timeout. A
  scratch directory that cannot be read counts as unconfirmed.
- The engine itself must survive to do this. If the `9l` process is killed
  outright (`SIGKILL`, a crash or a host shutdown), the device stays
  registered; remove it with `xcrun simctl delete <udid>`. Owned devices are
  named `9l-ios-<uuid>`.

The receipt's closed `iosRuntimes` metadata records bundle/build version, app
digest, runtime and device type, OS, preferred architecture advertised by the
Simulator (ARM first when both slices are available), Xcode, pinned automation
versions, viewport and a hashed worker identity, attributed to the test and
attempt. Missing, stale, duplicate, malformed or cross-platform metadata cannot
pass. These are worker-reported facts, not independent behavior verification.
By default this driver retains no app content, device UUID, Appium log,
hierarchy or attachment body. The owned XCTest fixture supports
[opt-in device reuse and failure PNGs](native-batch.md). Provider credentials are not passed to the native server.

## Keyboard and system alerts

The keyboard stays up after a fill and can cover controls at the bottom of
the screen, and system alerts (a permission request, iOS offering to save a
password) appear over the app. WebDriverAgent taps a control's hit point even
when one of them lies over it, so the tap lands on the keyboard or the alert
and is still reported done. The driver handles both explicitly:

- **Submit.** `fill(value, {submit: true})` types the field's Return key once
  after the value. What Return does is the app's choice: it may log in, move
  to the next field, or leave the keyboard up.
- **Keyboard state.** `toHaveKeyboard(boolean)` reads whether the app's
  hierarchy holds a keyboard.
- **Hiding it.** An iPhone keyboard has no key that only closes it, and
  WebDriverAgent knows no general way to close one. `hideKeyboard()` tries
  WebDriverAgent's own dismissal, which works where the keyboard has a hide
  key (iPad), and fails as `keyboard_not_hidden` when the keyboard is still up
  two seconds later. It never taps a control of the app to close it; use
  `submit` or the app's own control instead.
- **Covered taps are refused.** Before a tap, a control WebDriverAgent reports
  as not hittable is checked for the two covers: the keyboard over its
  rectangle fails the tap as `covered_by_keyboard`, a system alert in front as
  `covered_by_system_alert`, before any click is sent. A control that is not
  hittable for another reason is tapped as before.
- **Answering an alert.** `app.answerAlert('Allow')` waits within its bound
  for a system alert, reads its buttons, requires the named button among them
  exactly, taps it once and waits for the alert to close. A missing alert
  fails as `missing_alert`, a button the alert does not offer as
  `missing_alert_button`, an alert that stays as `alert_not_answered`. Nothing
  is dismissed automatically, and the button text is not recorded.

Three smoke cases qualify this on the host above, with an `iOS login` test in
the fixture app's `login` variant: `login` (Return logs in, the keyboard is
read, a notification permission alert is answered with `Allow`; four target
assertions), `login-covered` (a tap on a button under the keyboard is refused
as `covered_by_keyboard` with no click sent) and `login-hide` (hiding an
iPhone keyboard fails as `keyboard_not_hidden` with no click sent):

```sh
node scripts/ios-smoke.cjs login login-covered login-hide
```

### The Save Password sheet

iOS offers to save a password after a login in an app with an associated
domain. The `save-password` case reproduces that offer with a synthetic app:

```sh
NINELIVES_IOS_OS=27.2 node scripts/ios-smoke.cjs save-password        # Appium
NINELIVES_IOS_OS=27.2 npm run smoke:ios-agent -- save-password        # native agent
```

The fixture is signed ad hoc, without a team, identity or profile. It carries
simulated entitlements in its binary: a made-up application identifier and the
domain `ninelives-fixture.invalid`, a reserved name that is never registered
publicly. iOS may still try to look it up. Code
that could present a similar sheet is compiled out, and the build fails if the
text "Save Password" is in the binary, so an answered sheet came from iOS. The
case first names a button the sheet does not offer (`Not now`), which must be
refused, then declines with `Not Now` and taps a button behind the sheet.
It never presses the save button, and the account and password are synthetic.
After every outcome the script searches the case's evidence for the typed
values, sheet text and images; on a hit it deletes that evidence and fails.
Each run uses a new Simulator, never a template. See the
[threat model](security-threat-model.md#assets-and-trust-boundaries) for the
limits.

| Simulator | Native agent, `declineSavePassword()` | Appium, `answerAlert('Not Now')` |
| --- | --- | --- |
| iOS 27.2 | declined | declined |
| iOS 26.5 | declined | not run |
| iOS 26.0 | iOS showed no sheet; nothing to answer | not run |
| iOS 18.6 | iOS showed no sheet; nothing to answer | not run |

These are runs on one Mac with Xcode 27.3, in English on an iPhone 16
Simulator. They predate the agent change that delivers foreground changes
before each request, and were not repeated with it. The case runs only by name, because whether iOS makes the offer for
a domain it cannot verify depends on the runtime. On 18.6 and 26.0 the case
therefore fails, and the sheet there remains unverified. A team-signed app with a
verified domain, other languages and real iPhones were not checked.

## A switch that keeps moving after a scroll

After a scroll, a row can keep moving after it first enters the viewport.
Adapter code that reads one accessibility snapshot, then a second, and
requires the switch to stay within a few points will stop before input while
the gesture is still settling. That stop says nothing about whether the app
accepts input. A coordinate tap aimed from the first snapshot can instead land
on the row's old position, or on a fixed footer that now covers it.

`setSwitchWhenStable(driver, options, context)` from `@9l/playwright/ios` is
an opt-in, bounded alternative for this case. It needs a native driver built
with the installed agent (`screenElements`, `touch`, `viewport` and
`observeTestId`), and it leaves `tapAt` and `getByTestId().tap()` unchanged.

```ts
import {setSwitchWhenStable} from '@9l/playwright/ios';

await setSwitchWhenStable(driver, {id: 'notify-switch', to: true, occluders: ['form-footer']},
  {signal: AbortSignal.timeout(8000), deadlineMs: Date.now() + 8000});
await app.getByTestId('notify-switch').toHaveState('checked', true);
```

For a composite control, `waitForStableSwitchBounds(driver, options, context)`
performs only the observation. Supply the same options except `to` and
`verifyMs`. The result includes `rect`, `enabled`, `checked`, `reads` and
`waitedMs`. A disabled accessibility row remains marked disabled. The
rectangle describes the row and cannot establish the location of a separate
gesture target. The helper sends no input.

1. The setter reads the switch's initial checked state. A switch already at `to` fails
   as `already_in_state` and is not touched.
2. It refreshes the screen elements until `stableReads` consecutive snapshots
   (default 3, every pair within `tolerance`, default 1 point) place the same
   switch. Exactly one element may carry the identifier and it must be a
   `Switch`. Its kind and label must stay the same across reads.
3. The settled switch must lie wholly inside the viewport, outside the
   keyboard and outside every identifier listed in `occluders`. It must be
   enabled. The setter reads the checked state again and fails with
   `state_changed` if it changed while the switch settled.
4. Immediately before the touch it checks the settle bound again. The
   snapshot it is aimed from must be at most `maxAgeMs` old (default 500 ms,
   measured from the start of that read, so the state read counts too).
5. It touches the centre of that snapshot once, then reads the checked state
   until it equals `to` within `verifyMs` (default 2000 ms). Each read also
   checks that the identifier still matches a single switch with the same
   label. A missing, ambiguous or replaced switch fails immediately with
   `missing_control`, `ambiguous_control` or `changed_identity` and `touched: true`.

Each refusal before the touch has a closed `StableSwitchError` code and
`touched: false`: `missing_control`, `ambiguous_control`, `changed_identity`,
`disabled_control`, `occluded`, `state_changed`, `stale_geometry` and
`geometry_unstable`. The last one means the geometry had not settled when
`settleMs` (default 3000 ms) or the context deadline arrived. The wait always
leaves `verifyMs` before the deadline. Every read while settling carries that
bound in its context and signal. A read that completes after the bound
decides nothing and fails as `geometry_unstable`. A state that never reaches
`to` fails as `state_not_verified` with `touched: true`. So does a state read
that answers only after `verifyMs` has passed. The touch is never repeated, so a failure is never hidden
by a second tap. A driver error from the touch itself propagates unchanged,
and the touch may or may not have reached the device.

The result returns the read count, the wait, the touch point and the states
before and after. The label is compared in memory and never returned. This
is a direct driver call outside the `TargetApp` step recorder, like the other
[explicit native operations](device-protocol.md#explicit-native-operations).
Follow it with an assertion on the app. Occlusion is judged only against the
keyboard and the overlays you name. A cover the snapshot does not report, or
one you do not list, is not detected.

Deterministic tests with a synthetic form cover this helper. The row moves
from under a fixed footer and settles above it. A never-stable control,
covered, ambiguous, changed and stale cases and an ignored touch are refused.
So are hanging or late reads and a state changed while settling
(`packages/playwright/test/stable-switch.test.cjs`). A local iOS 26.5
Simulator check also exercised a UIKit switch in a scrolling form with a
fixed footer and verified its checked state after one touch.

## Biometrics on the owned simulator

Apps that sign in with Face ID or Touch ID can be tested on the owned
simulator. The policy:

- **Opt-in.** The driver declares `biometrics: {enrolled: boolean}`; without
  it nothing changes and `app.biometric()` fails as `unsupported_operation`.
- **Set before the app runs, on that device only.** After the app is
  installed and before the session launches it, and again after `reset()`
  reinstalls it, the driver sets the simulator's biometric enrollment with
  the notification Simulator's Features menu posts
  (`com.apple.BiometricKit.enrollmentChanged`). When enrolled, it also
  records Face ID permission for `bundleId` in that simulator's privacy
  database (`kTCCServiceFaceID` in `Library/TCC/TCC.db`, read back before
  the session starts) and restarts its privacy daemon, because
  `simctl privacy` has no Face ID service and the first-use alert would
  otherwise stand in front of the prompt. The simulator was created for
  this test and is deleted after it; no other device is touched. A grant
  that does not read back fails open in the `install` phase.
- **Recorded, not hidden.** `app.biometric('match' | 'nomatch')` waits,
  within its bound, until two display captures 250 ms apart are equal (a
  prompt drops a presentation that arrives while it is still animating in;
  each capture is hashed and deleted at once), then posts the Face ID and
  the Touch ID match or non-match notification once; only the sensor the
  device type has responds. It is recorded as an executed `biometric`
  action, never as an assertion, so the sign-in still needs one.

A face that is not enrolled does not end the request: as on a device, the
system prompt offers another attempt, so the app's sign-in assertion fails
on its bound rather than on an error.

Three smoke cases qualify this on the host above, with an `iOS biometrics`
test in the fixture app's `biometric` variant: `biometric` (the enrolled face
signs in, two target assertions), `biometric-nomatch` and
`biometric-unenrolled` (the sign-in assertion fails):

```sh
node scripts/ios-smoke.cjs biometric biometric-nomatch biometric-unenrolled
```

Real iPhones, passcode fallback and the first-use permission alert itself
are not covered.

## Restarting the app

To stop the app and start it again in the same test (for example after
signing out), use the native agent's own lifecycle operations and then assert
the screen you expect:

```ts
await app.terminate();
await app.activate();
await app.getByTestId('sign-in').toBeVisible();
```

`terminate()` stops the app through XCTest and keeps its data. `activate()`
asks XCTest to activate the app, which launches it when it is not running,
then waits until it reports a frame: a Flutter debug build is in the
foreground before it has one. A UIKit app reports its launch screen's frame,
so its own first window can still be missing when `activate()` returns. Both waits run inside the operation's own bound (60
seconds by default) and keep up to a quarter of it, at most 5 seconds, for a
diagnosis, so a failure is named within the original deadline rather than
after it. Nothing is retried and no second launch is made.

The foreground is not an assertion. A restart that succeeds says only that
the app is in front and has a frame; the following assertion decides whether
it shows the expected screen. Assert a control that only the signed-out screen
has. `toBeHidden()` on a signed-in control also holds on a launch screen.

When the restart does not finish, the driver reads the app's process on the
Mac (see [the app's process](#the-apps-process)) within the kept share and
the operation fails with a local cause that names what was observed:

| Cause | Observation |
| --- | --- |
| `restart_launch_failed` | XCTest never reported the app in front and no process of it is running: it did not launch, or exited before XCTest saw it. When XCTest gave no answer in time, the agent's own process was still working. |
| `restart_exited` | XCTest reported the app in front, then its process was gone. |
| `restart_background` | XCTest answered that the app is not in front while its process is alive. |
| `restart_stopped` | The app's process is suspended. |
| `restart_no_frame` | The app was in front and alive but drew no frame within the bound. |
| `restart_observer_unavailable` | The agent gave no answer in time, so the foreground is unknown while the process is alive or unread; or the app is not running, and the agent is gone, suspended or disconnected and may never have launched it. |
| `restart_unknown` | The observations do not settle it, for example the agent answered but the app's process could not be read. |

XCTest reports a launch that keeps failing only after about 60 seconds, so
with the default bound the wait runs out first. The cause is the same, but
an operation without an answer closes the agent's session. Give `activate()` a
longer `timeoutMs` (120 seconds in the smoke) to keep the session usable.

These causes stay local, like other driver causes; the receipt records the
failed operation and, as usual, [which layer failed](#which-layer-failed).
They carry no process ID, bundle ID, address, screen text or device log.

Terminating the app outside the agent and relaunching it with
`xcrun simctl launch` is not the supported path. Up to 0.12.1, the agent's
later `browserState()` reads could then answer `other` for as long as a test
polled, with the app running in front, and `app` for one that had been
terminated. XCTest delivers these changes through the agent's run loop, which
did not run while the agent waited for its next request. The agent now lets it
run before each request, so both changes arrive. `other` still covers every
state except the app or Safari in front, and an external relaunch still gets
no diagnosis when it fails; `activate()` does both. `reset()` relaunches the
reinstalled app with `simctl` and then waits for its first frame.

`npm run smoke:ios-restart` checks this on new Simulators with a synthetic
app, and removes them. It covers a restart that keeps the session, sign-out, a
late first window, a launch blocked for six seconds, an exit at launch and
one in front, a frozen agent and external relaunches. A seeded defect claims
to be signed out but keeps its session: the restart passes and the assertion
after it fails. All five cases passed on 2026-12-30 with the iPhone 16
Simulator on iOS 26.5 and 27.2 (Xcode 27.3, one Apple silicon Mac). The other
causes are covered only by unit tests with a scripted agent. Hosted macOS
runners and real iPhones are not qualified.

## Which layer failed

When an operation fails, the driver probes the live session and the receipt
names the layer, as described for the
[shared contract](targets.md#which-layer-failed). On this driver:

- `server` is Appium's `/status`; `agent` is WebDriverAgent's own `/status`
  on its loopback port, asked directly. Each has 3 seconds.
- `control` repeats the operation's own lookup, within 3 seconds; a lookup
  that is only slower than that stays `unread`. With the control absent,
  `twin` is `label` when the identifier matches an element only as its label
  (the lookup this driver deliberately refuses, see
  [supported boundary](#supported-boundary)); otherwise the driver looks for
  an element with the rectangle the control had when it was last found in
  this test and compares its type. The session asks WebDriverAgent to answer
  each lookup with the match's type and rectangle
  (`shouldUseCompactResponses: false`, `elementResponseAttributes:
  type,rect`), so this costs no request before a failure. Neither leaves the
  driver.
- `snapshot` is one page-source request whose body is cancelled unread.
- `appTree` is read only with `appTree: 'flutter'`.
- `appProcess` is read on the Mac, beside the other probes: a Simulator's
  processes are the host's. See [the app's process](#the-apps-process).

The pinned Appium answers a lookup with no matches once WebDriverAgent is
gone, so an operation after the agent died stops as `missing_test_id`, the
same as a control the app does not show. The record tells them apart:

```text
layer automation (tap missing_test_id): the device agent did not answer; server alive, agent unreachable, last lookup before the failure ok, control unread, tree snapshot unread, app's process running
```

### The app's process

WebDriverAgent reads the app's tree through the app's main thread. An app
that stops running therefore stops the agent too: every operation ends as
`operation_timeout`, and while a lookup is pending the agent does not answer
its own status call either. To tell that from an agent that died, the driver
reads three things with the host's own tools:

1. `xcrun simctl spawn <udid> launchctl list` for the job launchd named after
   the bundle identifier. No such job, or one without a process: `gone`.
2. `/bin/ps -o stat= -p <pid>`: a state that begins with `T` is a suspended
   process, `stopped`.
3. `/usr/bin/sample <pid> 1 1`, one second of the process's call stacks at
   1 ms. Only the main thread is read: `running` if any sample reached the
   run loop's wait for events (`__CFRunLoopServiceMachPort`), `blocked` if at
   least 95 % of the samples end in one and the same call, `busy` otherwise.
   Fewer than 100 samples, or no main thread in the output, is `unread`.

The sample is written to a file in the driver's private directory, read once
for those counts and removed; nothing of it leaves the driver. Sampling
pauses the process for an instant at each sample, as a profiler does, and
changes nothing in it. The read takes 1.5 to 2.8 s here, inside the probe's
8-second bound and beside its other requests.

The host's first sample of a Simulator runtime it has not sampled before
resolves that runtime's symbols and took 11.3 s on this Mac (1.5 s the
second time), longer than the bound. So `open` samples the Simulator's own
SpringBoard once in the background after boot: the app is not touched, the
output is removed unread, and a failed warm-up only leaves `appProcess`
`unread` for a probe that comes too soon.

```text
layer app (tap operation_timeout): the app's process is suspended; server alive, agent unreachable, the operation ended on a failed command, last lookup before the failure failed, control unread, tree snapshot unread, app's process stopped
```

### A Flutter app's own tree

```ts
iosTargetDriver({/* ... */ appTree: 'flutter'})
```

Flutter draws its own widgets and describes them to iOS through a semantics
tree. With this option, when a control is absent from the OS tree the driver
asks the app for that tree and looks for the same identifier
(`Semantics(identifier: ...)`): present there means the app has the control
and iOS does not carry it (`app-accessibility`); absent there means the app
does not have it either (`app`).

The driver finds the app's Dart VM service from the line the Flutter engine
writes to the device log (`xcrun simctl spawn <udid> log show`, filtered to
the app's own process and that one line), connects to it on loopback and
calls `ext.flutter.debugDumpSemanticsTreeInTraversalOrder`. The dump is
searched in memory for `identifier: "<id>"` and dropped; no part of it is
kept. This works for **debug and profile builds only**: a release build has
no VM service, and the token is then `unavailable` and the layer `unknown`.
The option reads `CFBundleExecutable` from the app when it opens and refuses
a name it cannot put in a log filter. Without the option nothing of this
runs.

### Qualified

On the Mac described above (Xcode 27.2), on an iOS 18.6 Simulator with the
UIKit fixture, `node scripts/ios-smoke.cjs` checks the record of every
failing case: a wrong receipt, a failed Face ID sign-in and a tap refused
under the keyboard are `app` with the control present; a missing control is
`unknown`; a duplicated identifier and a label-only decoy are `test`;
`agent-lost`, which stops WebDriverAgent under a live session, is
`automation` with `agent unreachable` and the app's process `running`;
`app-stopped`, which suspends the app before a tap, ends as
`operation_timeout` and is `app` with `agent unreachable` and the app's
process `stopped`; a tap that runs out of its own time on an app that runs
(`blocked`) is `unknown` with the control present; and a passed test, a
failed open and a cancel leave no record.

The app's own tree is checked by `node scripts/flutter-layer-smoke.cjs ios`,
which is opt-in because it needs a Flutter SDK (3.47.7 here). It builds
`testdata/flutter/main.dart` for debug and runs it on an iOS 18.6 and, with
`NINELIVES_IOS_OS=27.2`, an iOS 27.2 Simulator. On both: the sign-in passes
and leaves no record; a control that neither tree has is `app` with
`appTree absent`; an identifier equal to its label is `test`, and the app's
tree is not read for it; and `app-accessibility` is reached by fault
injection, because this app's OS tree is intact: the test replaces the OS
tree's answer for the password field with "no matches" while the app is
untouched, and the record is `app-accessibility` with `twin same-type` and
`appTree present`. Two more cases stall the app, on both versions: a
button that puts the main thread to sleep (`app-blocked`) and a suspended
process (`app-stopped`). Each ends the next assertion as `operation_timeout`
with `agent unreachable`, and the record is `app` with the app's process
`blocked` or `stopped`. In one run on each version, a probe took 1.6 to
1.9 s on iOS 18.6 and 3.5 to 5.4 s on iOS 27.2, and 3.0 to 3.8 s for a
stalled app; before the app's process was read these probes took 0.2 to
1.3 s and 0.5 to 2.7 s.

Not covered: real iPhones, a release build's own tree, an app whose OS
tree loses a control by itself (only the injected fault above), a main
thread that is `busy` (only a synthetic sample in the unit tests), and the
first sample on a Mac that has never sampled the runtime, which the warm-up
is there for and which this Mac can no longer show.

## Reuse assessment

The platform reference was assessed at commit
`1eccc34477ee3df9cf2554f57a1165b65295e6b0` of `qa-rag-app`:
`services/mobile_flow_compiler.py`,
`services/ai_crawl/mobile_discovery_crawler.py` and
`services/flutter_appium_runtime.py`. The useful contracts are finite grounded
controls, exact unique matches, matching build/platform, and an owned loopback
Appium session with cancellation and cleanup. This implementation applies those
contracts to the existing `9l.target/7` fixtures and receipt validator. It does
not duplicate the hosted mobile DSL, discovery/planning or provider engine, and
does not require a platform account.
