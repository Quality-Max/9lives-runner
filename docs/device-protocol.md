# 9lives device protocol for Android and iOS

The experimental [Android instrumentation agent](../native/android/Agent.java)
and [Swift XCTest runner](../native/ios/Agent.swift) share the
[worker channel](../packages/playwright/src/device-protocol.ts), the
[target API](targets.md), assertion polling and failure classification.
Each uses the device lifecycle of its platform driver. Select a native
factory explicitly. Existing specs keep their current driver. A failed
native session ends the test without switching drivers.

## Text operations

Android fill requests input focus, then checks that the original control
is still focused, unique and editable before setting text once. This can
trigger focus-loss validation on the previous field. It does not simulate
individual keystrokes or guarantee that the keyboard opens.

iOS reads text fields and text views through their string value. XCTest
can report a placeholder as the value of an empty field. When the value
matches a nonempty hint, the agent returns `unsupported` even if someone
typed that exact text. Fill rejects clearing a field with a nonempty hint
or entering the hint itself before sending input.

A password field is filled like any other on both platforms and is never
read: `text` on it stays `unsupported`. It shows a mask, so after the write
the agent compares only the length of what the field shows, and on iOS
never accepts the field's hint as that content.

## Flutter semantics

Flutter draws its own widgets and describes them to the OS through a
semantics bridge. The tree the agents meet differs from a native app's, and
they follow it only where it has the Flutter shape:

- Android reports `Semantics(identifier: 'send')` as the bare name `send`
  on a virtual node, which the framework's lookup by view ID never finds.
  When that lookup finds nothing, the agent walks the active window for the
  bare name, 4,096 nodes at most; a larger window is `unsupported`, because
  a walk that stops early cannot say a control is absent. A name with the
  package prefix is always preferred.
- Under a bare name the identifier can sit on a node of its own, above the
  node that takes the click, the text or the check (a button does this, a
  text field does not). The agent acts on the named node if it takes the
  action, else on its only descendant that does. Two candidates are refused,
  and the agent never goes up the tree.
- A missing child during a bare-name traversal makes the read inconclusive.
  The agent fails it instead of treating a partial tree as proof of absence
  or uniqueness. An ambiguous actionable descendant fails immediately.
- A Flutter label is the node's content description. `text` returns it
  under a bare name.
- A Flutter field has no focus action: the agent focuses it through its
  click. Focus and new text arrive with a later frame, so under a bare name
  the agent waits up to 3 s for focus. On new focus it allows up to 1.5 s
  for the input method window and 300 ms for attachment. The value must
  appear within 20 polls 100 ms apart and still match 500 ms later.
  A lost value fails the fill. The agent never sends the write twice. A tap waits up to 2 s for the clickable
  node of a control whose own node is already there.
- Before tapping or focusing a field on iOS, the agent requires an enabled,
  hittable target with a nonempty frame unchanged for at least 300 ms.
  It samples for up to 1.5 s subject to the operation deadline. This also
  applies to UIKit controls. A moving control can fail as `notHittable`.
- On iOS, Flutter replaces a password field with a secure field when it
  takes the focus. After the focusing tap the agent resolves the identifier
  again and types only when exactly one plain or secure field carries it.
- iOS `open` waits, within its own time, until the app reports a frame: an
  app is in the foreground before it has drawn.

The opt-in `node scripts/flutter-agent-smoke.cjs <ios|android>` builds the
synthetic Flutter login (`testdata/flutter/main.dart`) for debug and signs in
through the agent alone: a label read, two fills, one of them a password, a
tap and the text of the screen after it. It needs a Flutter SDK besides what
the platform's agent smoke needs. It also checks an exact button
alias, a partial label, two identical button labels and an old handle
after the control disappears. Scrolling, a keyboard that covers a control
and system sheets are outside this smoke.

## Buttons without identifiers

For a button without an ID, declare the exact localized label up front
in either native factory. Use an alias that carries no app content.

```ts
const buttonLabels = {dismiss: 'Close ✓'};
const driver = nativeIOSTargetDriver({...options, buttonLabels});
// In the target test:
await app.getByTestId('dismiss').tap();
```

A configured alias always means a button with that label. It shadows the
same ID, even when no button matches. Other IDs keep their usual lookup.
The agent counts all matches before a tap, rejects ambiguity and checks
the button itself. It never clicks a parent or a static text twin.
Android matches an `android.widget.Button` by content description or,
when empty, its text. iOS matches an XCTest button by label within the
app. The mapping is limited to 128 entries, with a nonblank label of at
most 256 UTF-8 bytes and no Unicode control characters (Cc). Format
characters such as the zero-width joiner in an emoji sequence are allowed. Only visibility, enabled
state and tap are supported. Failed steps can name the alias. Labels
travel in the private device channel and stay out of receipts. Install
matching agents before use. An older agent rejects the new operations.

## Install and check drivers

[Install the matching CLI and SDK](install.md) for `9l.target/7`.
For an existing project, follow the [upgrade checklist](install.md#upgrade-a-project).
The CLI embeds the native sources and can install the agents
from any directory without a repository checkout, Appium, a platform
account or an artifact download. You supply the platform tools. Run the
commands for the platform you need.

```sh
9l driver install android
9l driver doctor android
9l driver install ios
9l driver doctor ios
9l driver list --format json
```

- Android needs a JDK 17+, Android SDK Platform 35, Build Tools 35.0.0
  and `/usr/bin/zip`. Set `JAVA_HOME` and `ANDROID_HOME` to absolute paths.
  The installer builds and signs a local instrumentation APK for a fresh
  emulator. Doctor also checks adb and looks for an AVD.
- iOS needs full Xcode on Apple silicon. The installer uses
  `xcodebuild build-for-testing` for the Simulator. Doctor also checks for
  an available iOS runtime. Rerun install after changing Xcode builds.
- `9l driver install --all` attempts both platforms. A failure on one leaves
  the other result available. Run `9l driver list` or `9l driver doctor`
  without a platform to check both. Neither command boots a device, launches
  the app or verifies a test assertion. Doctor checks for an available
  emulator profile or runtime. Your specific AVD or Simulator still needs
  to match the test setup.

### Cache and command results

The default directory is `~/.9lives/drivers/<platform>/<CLI version>/`.
Use a private absolute `NINELIVES_DRIVER_DIR` to override the root. When
using that override, include `--pass-env NINELIVES_DRIVER_DIR` on `9l run`.
Pass any custom platform tool locations the same way.

`list` reads only the cache for the current CLI. An entry can be
`installed`, `missing`, `corrupt`, `incompatible` or `unavailable`.
It verifies the source identity, protocol and artifact digest offline.
Doctor and install additionally check the selected Xcode build.
Repeat install to reuse a matching build or replace a missing, damaged or
incompatible one. A new manifest becomes visible only after a successful
build. Older build directories stay available for workers already using
them. You can remove an unused version directory when no tests use it.

All three commands accept `--paths` to show installed artifacts and
`--format json` for a [versioned report](contracts/driver.schema.json).
Each driver has a cache status. Failed checks include a suggested fix.
The Android SHA-256 covers the APK. The iOS SHA-256 covers all products
including the launch plan, while the execution receipt identifies the
test plug-in. Exit 0 means the request completed successfully. A list
can succeed with missing or damaged entries. Failed checks or installation
return 1, and invalid arguments return 2.

### Testing the installers from source

Both smoke scripts need a branch checkout, Go, Node and local platform
tools. They build the CLI and SDK together, install into a private
test cache, compare the digests from `install`, `list` and `doctor`, then
check the recorded agent digest against that installation.
Run one smoke at a time in a given checkout because the fixture build
directories are shared.

### Native driver CI

The [Native drivers workflow](../.github/workflows/native-drivers.yml)
runs both jobs for changes to the drivers, runner, SDK or smoke fixtures
on pull requests and pushes to `main`. Neither job needs Appium.

| Job | Pull requests and main | Additional cases nightly and on manual dispatch |
| --- | --- | --- |
| Android API 35, x86_64 emulator on Ubuntu 24.04 | Healthy transfer, wrong amount, wrong checked state | Ambiguous ID, missing ID, agent loss, app exit |
| iPhone 16 Simulator, iOS 18.5 on [macOS 15](https://github.com/actions/runner-images/blob/main/images/macos/macos-15-arm64-Readme.md) with Xcode 16.4 | Healthy transfer, wrong amount | Ambiguous ID, label without ID, agent loss, suspended app |

Use the platform setup below and run `npm run smoke:android-agent -- --all`
or `npm run smoke:ios-agent -- --all` for full coverage. For iOS,
set `NINELIVES_IOS_OS=18.5` to select the CI runtime on a Mac that has it.
Extended CI runs use a fresh Mac for each pair of Simulators. Reproduce
the transfer job with `npm run smoke:ios-agent`, the controls job with
`npm run smoke:ios-agent -- ambiguous label-only`, and the fault injection
job with `npm run smoke:ios-agent -- agent-lost app-stopped`.

Every case must reach a live session, produce one validated receipt on
the first attempt and restore the device inventory. A seeded failure must
stop at the expected operation with the expected reason and layer. A boot
timeout fails the job. If iOS startup times out, the smoke reports the
last known phase, timeout reason and elapsed attempt time. On native iOS,
`server` covers the XCTest connection and identity check, `session` covers
the app launch, and `metadata` covers the viewport read and validation.
If a live transfer exits unexpectedly, including a wrong-amount case that stops
before its text assertion, the smoke reports the runner stop,
the first failed test's classification and step,
and the number of successful target assertions. It reports the last target
operation and its status only when the evidence matches the receipt digest.
When checking a seeded failure, both smokes print the validated probe
duration, agent, command, lookup, control, snapshot and process states.
The workflow leaves raw receipts and device files on the ephemeral runner.
Hosted runs are experimental and separate from
the Appium qualification matrix and release checks.

## Android instrumentation

Use a JDK 17 or newer, Android SDK Platform 35, Build Tools 35.0.0, adb,
the emulator and an installed API 35 AVD. Set `JAVA_HOME` and
`ANDROID_HOME`. Replace the AVD name below with one from the list.

```sh
npm ci
"$ANDROID_HOME/emulator/emulator" -list-avds
export NINELIVES_ANDROID_AVD=NineLivesAgent35
npm run smoke:android-agent
npm run smoke:android-agent -- ambiguous missing agent-lost app-gone
```

The [transfer spec](../testdata/sdk/android/agent.spec.ts) opens and
resets a local fixture, fills a recipient and amount, checks the initial
unchecked state, taps Send once, then checks receipt visibility, exact text
and the final checked state. The healthy case also checks that leaving the
recipient field ran validation, for five target assertions in total.
The two defective builds must fail at the wrong receipt
text and missing confirmation respectively. The wrong-amount build sets
the checkbox after writing the receipt. The spec waits for that change
and compares the final text once. The probe must show a successful lookup,
no failed command, a present control and a readable snapshot.
The smoke also checks the device inventory after each run and requires
one attempt even when three are requested.

| Optional case | What the smoke requires |
| --- | --- |
| `ambiguous` | A duplicate resource ID stops the tap before input. The test needs a unique target. |
| `missing` | An absent ID stops the tap. Without independent evidence of the intended control, the cause stays unknown. |
| `agent-lost` | The spec stops the agent before the tap. The worker reports an unreachable agent and an automation failure. |
| `app-gone` | The spec stops the app. A live agent and a missing app process together point to the app. |

Configure the `android:<alias>` project as in the [Android guide](android-driver.md).
Supply the app APK and its expected digest. To use a custom agent, pass both
the absolute `agentAPK` path and its trusted `agentSHA256`. The factory rejects
a partial override.

```ts
import {createTargetTest} from '@9l/playwright';
import {nativeAndroidTargetDriver} from '@9l/playwright/android';

const test = createTargetTest({native: target => nativeAndroidTargetDriver({
  appId: target.appId, avd, apk, apkSHA256, appPackage, activity,
})});
```

The worker starts its own read-only emulator, installs both pinned APKs
and checks the installed files before launching instrumentation. The
agent runs in a separate package so it can still answer after the app
exits. A temporary adb reverse route connects a unique abstract device
socket to a per-driver Unix socket in the shared attempt directory. The
worker removes the route after the handshake.
Reset clears the app's data and checks input focus after relaunch.

For an app that depends on a service running on the emulator host, set
`requireHostGateway: true` in `nativeAndroidTargetDriver`. After installation
and before starting the agent or launching the app, the driver requires
two consecutive ICMP echo replies one second apart from the emulator's
fixed host alias `10.0.2.2`. It repeats this check before clearing app
data on reset. Each check gets up to 30 seconds within its caller's deadline.
A completed series of negative probes blocks setup with
`host-gateway-unreachable` in phase `boot`. An interrupted probe, ADB
failure or unsupported ping result cannot establish an unreachable host.
A local read error can share the exit code for a missing reply. The worker
checks bounded diagnostics on the emulator and receives only the outcome.
The probe does not test DNS, a service port, the Internet or continued
availability after a check. A failure during reset stops the operation
before it clears app data. Leave it off (the default) for offline tests
or hosts that filter ICMP. No app action is retried. To exercise the check
on a local AVD run
`NINELIVES_ANDROID_REQUIRE_HOST_GATEWAY=1 npm run smoke:android-agent -- healthy`.

If a child disappears during an Android diagnostic tree walk, the agent
discards the partial tree. It can start one fresh walk of the same app
window under the original deadline and shared 2,048-node limit. A second
incomplete tree, changed window or exhausted node limit fails the snapshot.
No node data leaves the device.

`getByTestId('send')` requires exactly one `<appPackage>:id/send` in the
active app's accessibility tree, or exactly one node with the bare name
`send` when no prefixed one exists ([Flutter](#flutter-semantics)). Input uses `ACTION_CLICK`, `ACTION_FOCUS`
and `ACTION_SET_TEXT` on visible, enabled nodes. The agent refreshes the
field and checks the resulting value. These semantic actions do not test
touch hit areas, occlusion or keyboard events. Text
labels never authorize input by default. An explicit [button alias](#buttons-without-identifiers) selects buttons only. The Android Views fixture has run on Android
15 (API 35, arm64-v8a) on one Mac and on the [CI emulator](#native-driver-ci).
The Flutter login has run on the same API level on one Mac only.
Attached phones, Compose and split APKs are unqualified, as is Flutter
beyond [that login](#flutter-semantics).

### Android clean snapshots

The native driver normally cold boots. To resume an already booted OS,
prepare a new dedicated AVD once on a trusted host. Keep it free of accounts,
credentials, apps and agents. Match the test's keyboard, graphics, API and ABI.
The following example assumes a new AVD named `clean35`. Run the emulator
in a separate terminal and let the home screen settle.

```sh
emulator -avd clean35 -no-snapshot-load -no-snapshot-save -no-audio -no-window -gpu swiftshader_indirect
```

Check `adb devices`, set `SERIAL` to that emulator, and verify its name with
`adb -s "$SERIAL" emu avd name`. Use a new snapshot name. Wait until
`adb -s "$SERIAL" shell getprop sys.boot_completed` returns `1`. Record the
SHA-256 of the trimmed guest boot ID and save the snapshot from that boot.

```sh
export NINELIVES_ANDROID_AVD=clean35
export NINELIVES_ANDROID_SNAPSHOT=clean
NINELIVES_ANDROID_BOOT_SHA256=$(adb -s "$SERIAL" shell cat /proc/sys/kernel/random/boot_id | tr -d '\r\n' | shasum -a 256 | cut -d' ' -f1)
export NINELIVES_ANDROID_BOOT_SHA256
adb -s "$SERIAL" emu avd snapshot save "$NINELIVES_ANDROID_SNAPSHOT"
```

Confirm the save with `adb -s "$SERIAL" emu avd snapshot list`, then shut
down that emulator and wait for exit. From a source checkout, run
`npm run smoke:android-agent -- healthy` in the same shell. In a spec, add
the following option to `nativeAndroidTargetDriver` and explicitly pass
both environment variables to the test with `--pass-env`.

```ts
snapshot: {
  name: process.env.NINELIVES_ANDROID_SNAPSHOT!,
  bootIdSHA256: process.env.NINELIVES_ANDROID_BOOT_SHA256!,
},
```

The driver uses `-read-only -snapshot <name> -no-snapshot-save`. It rejects
a different guest boot (including silent cold fallback), unreadable package
inventory or an existing target or agent before installing either APK.
The ordinary build, launch, optional gateway and reset checks still apply.
Each attempt owns its own emulator. No automatic snapshot creation, rewrite
or retry occurs. Omit the option for cold boot. This option is separate
from the biometric fixture.

A boot ID identifies a boot, not the snapshot contents. Keep snapshots
private and rebuild after SDK, image, AVD or graphics changes. Test restore
on each runner, especially with software rendering. See
[Android snapshot compatibility](https://developer.android.com/studio/run/emulator-snapshots).

## iOS Simulator

Use full Xcode and an installed iOS 27.0
Simulator runtime with iPhone 16 support. Point `DEVELOPER_DIR` at Xcode's
`Contents/Developer` if Command Line Tools is the active developer directory.

```sh
npm ci
npm run smoke:ios-agent
npm run smoke:ios-agent -- ambiguous label-only agent-lost app-stopped
```

The script builds the SDK, Go CLI, local UIKit fixtures and XCTest agent.
It allows up to ten minutes for a fresh Simulator to boot, install the
app and open a session. The SDK still defaults to five minutes for iOS
`open`. Waiting for XCTest to connect and launching the app use the time
left in `open`. Each device request, including the identity check and
viewport read, gets at most five minutes and cannot outlive `open` during setup.
The [transfer spec](../testdata/sdk/ios/agent.spec.ts) waits up to a minute
for the amount field to be visible and allows a minute for a single fill
including keyboard startup. It checks that Send is enabled, taps once,
then checks receipt visibility and the exact amount. The tap handler sets
the receipt synchronously, so the spec compares the text once. Repeating
a mismatched read until timeout could close the channel needed to diagnose
the failure. The healthy case
also checks a text view's contents and
the preserved field value after a rejected clear, for six target assertions.
Separate protocol checks require `unsupported` for ambiguous placeholder
reads and writes. The smoke also requires a failed text assertion attributed to the app
when the fixture returns the wrong amount. Each run checks the Simulator
inventory after teardown.

| Optional case | What the smoke requires |
| --- | --- |
| `ambiguous` | Two controls share an identifier. The test stops before tapping. |
| `label-only` | The identifier appears only as a label. The test stops before tapping. |
| `agent-lost` | After reset and a successful state check, the fixture terminates the agent. The tap fails in the automation layer. |
| `app-stopped` | The same test suspends the app instead. The host observes the stopped process and attributes the failure to the app. |

For a native launch, the driver first checks the process ID returned by
the Simulator against the Mac's process table. A stop requires a live
stopped state and the exact executable path in the verified installation.
Reset discards the old launch. If the check is inconclusive, the driver
uses the Simulator's job list within the same probe deadline.

Supply a trusted Simulator `.app` and its declared `iosAppDigest`. To use
a custom XCTest build, pass its absolute `Build/Products` directory as
`agentProducts`. The worker copies the products into private scratch
before editing the `.xctestrun` file. For managed installs it verifies the
entire copy and requires the same Xcode build used by the installer.

```ts
import {createTargetTest} from '@9l/playwright';
import {nativeIOSTargetDriver} from '@9l/playwright/ios';

const test = createTargetTest({native: target => nativeIOSTargetDriver({
  appId: target.appId, app, appSHA256, bundleId,
  runtime: 'com.apple.CoreSimulator.SimRuntime.iOS-27-0',
  deviceType: 'com.apple.CoreSimulator.SimDeviceType.iPhone-16',
})});
```

## Wire contract

The [worker channel](../packages/playwright/src/device-protocol.ts) accepts
one connection per session over a private Unix socket. The worker sends one
request at a time. Both directions use UTF-8 JSON arrays of strings, each
ending in LF and limited to 32,768 bytes including the LF. A request carries
the version, consecutive decimal sequence starting at 1, operation, absolute
Unix deadline in milliseconds and positional arguments. The reply echoes
the first three fields followed by `ok` and the result, or `error` and a
single code.

```text
["9l.device/1","2","count","<deadlineMs>","send"]
["9l.device/1","2","count","ok","1"]
```

| Request | Successful result |
| --- | --- |
| `hello` (first request only) | Simulator UDID and bundle ID on iOS, per-attempt session ID and app package on Android. Both fields must match. |
| `clock` | Android only. Current Unix time in milliseconds. After the handshake the worker uses one sample to translate subsequent deadlines into emulator time. An offset over five seconds in either direction stops setup. The host deadline is unchanged. |
| `ping` | No fields. Tests the agent independently of the app. |
| `viewport` | iOS only. Width and height in points after the app reaches the foreground. |
| `terminate` | iOS only. No fields. Used during reset before reinstalling the checked app. |
| `count id` | `0`, `1` or `2` (two or more) matches by exact iOS accessibility identifier or Android resource ID. |
| `tap id`, `fill id value` | No fields. Recheck uniqueness and platform action preconditions. Fill verifies the resulting value. |
| `text id` | iOS label, plain text field or text view value, or Android node text, up to 4,096 UTF-8 bytes. |
| `enabled id`, `visible id`, `keyboard` | `true` or `false`. iOS checks frame intersection. Android uses visibility reported by accessibility. Neither establishes that the control is unobstructed. |
| `checked id` | Android only. A boolean for a checkable node. Other nodes return `unsupported`. |
| `button-count label`, `button-visible label`, `button-enabled label`, `button-tap label` | As for the corresponding ID commands, scoped to an exact button label from a declared alias. |
| `label id`, `snapshot` | Diagnostic booleans. A label match never authorizes an action. The tree stays on the device. |

Error codes are `invalid`, `expired`, `missing`, `ambiguous`, `unsupported`,
`notHittable` and `changed`. There is no version downgrade, reconnect or
mutation retry. A malformed response, wrong sequence, wrong operation or
interrupted frame closes the channel. The worker closes an in-flight call
on cancellation or deadline. Each agent checks the deadline and peer before
each input. Input already delivered to the app cannot be undone.

A control can disappear between `count` and `visible`. Both agents answer
`false` on a fresh zero-match lookup in the target app. An unavailable
app, failed lookup or ambiguous result still fails the operation. This
distinction matters for both visibility queries and hidden assertions.

## Evidence and limits

Go accepts either `deviceProtocol` and `agentSHA256` or the two Appium tool
versions in the SDK runtime frame. Mixed frames are rejected. Version 2
CLI receipts keep the required `appium` and platform driver version strings
empty for native runs. The digest identifies the installed Android agent
APK or copied `NineLives.xctest` tree. It does not authenticate the test plan. See the
[trust boundaries](security-threat-model.md#assets-and-trust-boundaries).
Only executed assertions count. A failed operation can add read-only probe
results while the session is live. Server status stays `unread`. A channel
closed by the worker's own deadline leaves agent health `unread` too.
After a successful ping, an explicit lookup or snapshot error records
`failed` for that read. Cancellation and expiry leave the interrupted read
`unread`. The worker still probes the snapshot after a lookup or label
error while the connection and time budget allow it.
These serial reads share the remaining eight-second probe budget, capped
by the attempt deadline, with 250 ms reserved to report the result.

For a native assertion mismatch after a successful lookup and command, the
driver checks the live agent first. If the control is still present and
the snapshot succeeds, the layer is `app` for every possible process
state. The driver reports `appProcess: unread` immediately. Otherwise it
uses the remaining time to sample the process. Timeouts and failed commands
still start the process check in parallel with the agent reads. The macOS
process check gets up to five seconds from the start of the probe. A late
sample leaves the process state `unread` so completed XCTest observations
can still be reported within the eight-second limit.

The first local transfer ran on one arm64 Mac with Xcode 27.1, an iPhone 16
Simulator and iOS 27.0. The [CI Simulator](#native-driver-ci) runs the same
UIKit fixture. Broader compatibility and real devices remain unqualified.
Fill accepts a plain or secure text
field and control-free text up to 4,096 UTF-8 bytes. The Flutter login has
run on iOS 18.6 and iOS 26.5 Simulators on one Mac. Return
submission, keyboard dismissal, alerts, biometrics, Flutter beyond
[that login](#flutter-semantics) and
physical devices are outside this implementation.
