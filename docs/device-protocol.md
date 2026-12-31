# 9lives device protocol for Android and iOS

The experimental [Android instrumentation agent](../native/android/Agent.java)
and [Swift XCTest runner](../native/ios/Agent.swift) share the
[worker channel](../packages/playwright/src/device-protocol.ts), the
[target API](targets.md), assertion polling and failure classification.
Each uses the device lifecycle of its platform driver. Select a native
factory explicitly. Existing specs keep their current driver. A failed
native session ends the test without switching drivers.

## Clean first launch

To start with clean app data, replace an initial `open()` and `reset()` pair
with one call. Keep the assertion that checks the expected starting screen.

```ts
await app.open({clean: true});
await app.getByTestId('start').toBeVisible();
```

- The native Android driver verifies the installed packages on its disposable
  emulator, then runs `pm clear` for the app under test before launching it.
  It waits for the Android broadcast barrier so a pending data clear cannot
  stop the new process. A failed clear or missing barrier confirmation stops
  the test before launch.
- The native iOS driver installs and launches once on a new Simulator or a
  clone of a verified system-only template. It skips the extra uninstall and
  reinstall.

The receipt records one `open` step under the usual open timeout. This option
covers app data only. It does not erase the entire device or guarantee a
Keychain reset. Regular `open()` and explicit `reset()` keep their behavior.

## Android taps by test ID or label

A visible control may still be disabled or lack its clickable child. Before
sending a click, the Android agent can refresh a partial lookup, a missing
match or a control that is not yet actionable. It checks every 100 ms for
up to two seconds within the operation deadline. An immediately actionable
control needs no delay. Every refresh requires the same app window and
one unambiguous target. A change between a bare and a package-qualified
identifier stops the lookup. The agent sends at most one click, even when
Android cannot confirm its result. If Android refuses the click, the code is
`clickRefused`. A `changed` reply to one of these taps means that nothing was sent.

Taps on an exact [button or text label](#buttons-without-identifiers) follow
the same rules. The matching node itself must take the click. Notification
and coordinate taps use separate paths.

## Text operations

Android fill checks that a package-qualified field is in an active,
focused window before requesting input focus. The original field must
still be focused, unique and editable before the single write. Each
readiness check allows up to two seconds inside the caller’s deadline.
A replaced field or a different window stops the operation. A field that
loses focus and does not regain it within that time ends as `focusLost`.
No text is written in any of these cases. The receipt keeps the
[agent's code](targets.md#why-the-agent-refused-a-fill). Moving focus
can trigger validation on the previous field. Fill does not simulate
individual keystrokes or guarantee that the keyboard opens.

iOS reads text fields, search fields and text views through their string value. XCTest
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
  The agent rejects it instead of treating a partial tree as proof of absence
  or uniqueness. An ambiguous actionable descendant fails immediately.
- A Flutter label is the node's content description. `text` returns it
  under a bare name.
- A Flutter field has no focus action: the agent focuses it through its
  click. Focus and new text arrive with a later frame, so under a bare name
  the agent waits up to 3 s for focus. On new focus it allows up to 1.5 s
  for the input method window and 500 ms for attachment. The value must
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
after the control disappears. It also checks static text, a literal substring,
a multiline tab, a link and an ambiguous text match. Scrolling, a keyboard that covers a control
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
app. Both label maps together accept 128 aliases. Each label must be nonblank,
use at most 256 UTF-8 bytes and contain no Unicode control characters (Cc)
except line feed (`\n`), which matches literally. Format
characters such as the zero-width joiner in an emoji sequence are allowed. Only visibility, enabled
state and tap are supported. Failed steps can name the alias. Labels
travel in the private device channel and stay out of receipts. Install
matching agents before use. An older agent rejects the new operations.

## Text without identifiers

For static text, links and other non-editable elements, use `textLabels`
in either native factory. A string requests an exact match. An object
with `contains` or `prefix` requests a case-sensitive literal substring or
start of the label for visibility checks only.

```ts
const textLabels = {
  status: {contains: 'ready for review'},
  hint: {prefix: 'Enter your name'},
  details: 'Show details',
  library: 'Library\nTab 2 of 5',
};
const driver = nativeAndroidTargetDriver({...options, textLabels});
// Inside the target test
await app.getByTestId('status').toBeVisible();
await app.getByTestId('details').tap();
```

Android checks the content description, falling back to text when the
description is empty. iOS checks the XCTest label and excludes text fields,
secure fields, search fields and text views. Neither agent reads passwords
through this lookup. Exact aliases support visibility, enabled state and
tap on the unique matching element itself. Android requires the element
to be clickable. iOS checks its frame and hittability. Use `buttonLabels`
when only a button is acceptable. A static text twin and a button with the
same label make a general text lookup ambiguous. No match authorizes a
tap on a parent. Substring and prefix aliases cannot authorize taps.

An alias must be unique across both maps. Validation errors for invalid
values name the valid alias without quoting the label. Choose opaque aliases
since receipts may include them. Reinstall the native agents before use.

## Android restart and Back

On an owned emulator, the native Android driver supports three recorded
`app` actions through the session's ADB connection. They share the action
deadline and cancellation signal. No Appium server is needed.

- `await app.terminate()` force-stops the configured package and waits
  for its process to exit. App data stays intact.
- `await app.activate()` launches the configured activity and waits for
  Android to report success and give the app input focus. Use this after
  termination to check persisted state. Use `app.reset()` to clear data.
- `await app.back()` sends one system Back key after checking the active
  app window and input focus. If a system dialog or another app has focus,
  the action fails before sending the key. Focus can change after the check.

Assert the expected screen or saved value after each transition. A successful
action alone does not verify the result.

## Explicit native operations

The native factories expose lower-level operations on `TargetDriver`.
Pass the current signal and a bounded deadline in the target context.
These direct driver calls are outside the `TargetApp` step recorder.
Check the resulting state with an assertion on the app.

- [Check support](targets.md#check-an-operation-before-calling-it) with
  `app.supports('screenDigest')` before an optional read. Both native drivers
  implement `await app.screenDigest()`. Android reads the active display
  of the owned emulator with adb. On iOS the XCTest agent hashes the PNG
  in memory and sends only the SHA-256 string. Both reject captures over
  64 MiB and respect the operation deadline. Before hashing, the drivers
  validate PNG chunk boundaries, checksums and decompressed scanlines.
  The supported screenshot profile is non-interlaced 8- or 16-bit grayscale
  or RGB, with optional alpha and at most 128 MiB of filtered scanlines.
  The step records no image
  or digest and contributes no assertion. Check support after `open()`.
  For a previously installed iOS agent, upgrade the CLI and SDK together
  and run `9l driver install ios` to enable this operation.
- `driver.fillOnlyField(value, context)` requires one editable field.
  Android searches visible editable nodes. iOS requires a single matching
  field in the app query and waits for it to be hittable. A third argument
  of `true` explicitly requests Return on iOS. Use a named field whenever
  possible. A different screen with one field also satisfies this selector.
- `driver.screenElements(context)` returns viewport geometry and accessible
  labels for up to 256 elements in the tested app. The agent skips editable
  nodes and their subtrees. It returns keyboard geometry without key labels
  on iOS. A failed traversal, excess elements or oversized frame is an
  error. A visible rectangle alone cannot prove a control is unobstructed.
  Keep identifiers and labels private.
- `app.tapAt({x, y})` records a coordinate action in Android pixels or iOS
  points. For a drag in the Simulator, use `driver.touch(from, context, to)`.
  Android reads the current logical display size on each native viewport
  query and coordinate tap. If unavailable, the operation fails. The runtime
  record keeps its original setup dimensions.
  Verify the destination screen. The UI can move between reading and tapping.
- `setSwitchWhenStable(driver, options, context)` from `@9l/playwright/ios`
  sets a native iOS switch with one touch after its geometry settles. It
  refreshes the same unique switch and rejects ambiguity, a changed identity,
  occlusion and expiry. It then verifies the checked state and never repeats
  the touch. Use `waitForStableSwitchBounds()` to observe geometry and
  state without any input. See [the iOS driver](ios-driver.md#a-switch-that-keeps-moving-after-a-scroll).
- `emulatorRoot: true` in the native Android factory requests a root shell
  on the disposable emulator before installation. It is off by default.
  This requires a debuggable AVD and a trusted adb server. The worker checks
  the guest boot ID and shell UID after reconnecting.
- `driver.allowNotifications(context)` taps the positive button on an English
  Android notification prompt. `notificationVisible(title, context)` and
  `tapNotification(title, context)` require an already open system shade.
  Only an `android:id/title` inside a System UI `expandableNotificationRow`
  can select a notification. A tap targets the row itself. Custom layouts
  without these IDs are unsupported. Matching text cannot authenticate the sender.
- `driver.browserAddress(context, fixturePackage)` reads a URL displayed in
  an Android test browser. On iOS omit the package. `browserState(context)`
  distinguishes Safari from the app and other windows. `focusAddress(context)`
  taps the Safari address field to reveal the link. Treat returned links as
  sensitive and use synthetic accounts on isolated devices.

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
timeout fails the job. If Android or iOS startup fails, the smoke reports the
last known phase when available, the stop or setup reason and elapsed attempt time.
For every iOS case the smoke also prints each open's phase trace: the phases
in the order they began, with the elapsed time at each. When open settles it
adds the totals from `openTimings()`. An open the engine stopped at its
deadline ends with `not settled` after the phase it was in. This tells a slow
phase apart from one that never finished on a hosted runner (#443). The trace
holds only phase and step names and milliseconds. A phase shorter than 100 ms
can be missing from it, but not from the totals. After `agent:` the line lists
what was observed inside the `server` phase, described under
[native startup](#observations-inside-the-ios-server-phase).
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

#### When the hosted iOS job times out before a session

The `ios native driver` job is advisory. It is not a required check on `main`,
and hosted runners do not qualify iOS. A red job is still a failed run: find out
why before merging a change it covers.

Hosted runners sometimes spend minutes in startup and stop at the open's
deadline ([#443](https://github.com/Quality-Max/9lives-runner/issues/443)).
The cause is unknown. Diagnose first, using only the smoke's fixed names and
milliseconds. Keep raw logs out of the evidence. Set `RUN_ID` and `ATTEMPT`
to the failed workflow run and attempt number. Use the job's `databaseId`
as `JOB_ID` for both diagnosis and any permitted rerun.

```sh
gh run view "$RUN_ID" --attempt "$ATTEMPT" --json jobs \
  --jq '.jobs[] | select(.name == "ios native driver") | {name, databaseId, conclusion}'
gh api --allow-escape-sequences "repos/Quality-Max/9lives-runner/actions/jobs/$JOB_ID/logs" |
  grep -oE 'ios driver install, list and doctor passed|iOS [a-z-]+ startup open:[ a-z0-9@=+,():-]*|[a-z-]+ did not reach a live session \([a-z _/-]*, [0-9]+ ms\)|[a-z-]+ passed smoke checks'
```

Rerun that one job once, with `gh run rerun --job "$JOB_ID"`, only if all of
these hold:

- It is the job's first failure on this commit.
- The driver install, list and doctor checks passed.
- The case `did not reach a live session`, with `operation_timeout` in `server`
  or an earlier phase, and the trace has neither `connected` nor
  `xcodebuild-exited`.
- The change under test does not touch the iOS driver or agent, the device
  channel, the fixtures, the smoke or the workflow. Such a change may have
  caused the delay.

Everything else is treated as a defect until shown otherwise:

| Result | What to do |
| --- | --- |
| The rerun fails in the same phase with the same reason | Stop. Do not rerun again. Investigate it as a defect. |
| The rerun fails in another way | Diagnose that failure by itself. The one rerun is used. |
| The agent connected, a session started, or a test step ran | Do not rerun. This includes the `session` and `metadata` phases, `unexpected result` and every failed receipt check. |
| `xcodebuild` exited, or setup was rejected | Do not rerun. It is not a timeout. |

Record both attempts in #443: run, commit, case, phase, reason, elapsed time
and the trace line. Report the outcome as "failed on attempt 1, passed on
attempt 2", never as a plain pass. A passing rerun does not explain the first
failure, and a canceled or skipped one is not a pass. The smoke itself never
retries. Releases follow only the [release runbook](releases.md#release-runbook).

## Native startup diagnostics

When `open` fails, read `targetSetup[].phase` in the receipt or
`failureSummary.tests[].setupPhase` for the failed operation. Match entries
by `testId`. A phase identifies the last step the driver reached. For example,
`instrumentation` covers starting the Android agent and waiting for it to
connect. That observation alone cannot distinguish a slow connection from
a crashed agent.

| Native Android phase | What the driver was doing |
| --- | --- |
| `artifact`, `agent-artifact` | Preparing the app and checking the agent package |
| `boot`, `bootstatus` | Starting the emulator and waiting for Android to finish booting |
| `snapshot-boot`, `snapshot-packages` | Checking the restored boot and installed packages |
| `emulator-root`, `displays` | Checking optional root access and the active display |
| `install`, `build-identity`, `agent-install` | Checking compatibility, installing the app, verifying the build or installing the agent |
| `gateway`, `instrumentation` | Checking the optional host gateway or connecting the agent |
| `clear-data`, `broadcast-barrier` | Clearing app data for a clean open and waiting for pending broadcasts |
| `launch`, `focus` | Waiting for the emulator's system configuration to settle, launching the app or waiting for input focus |
| `metadata` | Reading and validating runtime identity |

On iOS the phases are `tools`, `artifact`, `wda`, `runtime`, `create`, `boot`,
`bootstatus`, `architecture`, `install`, `server`, `session` and `metadata`.
For native iOS, `server` covers the XCTest connection and identity check,
`session` covers app launch and `metadata` covers viewport validation.

If the driver only knows the phase, setup stays `unknown`. The failed step
keeps its reason, such as `operation_failed`, `operation_timeout` or `deadline`.
An explicit block or mismatch retains its own classification and reason.
A worker killed before it reports the phase can leave this field absent.
A phase never establishes a successful launch or a test assertion.

### Android launch diagnostics

On an owned emulator the driver first waits for the system configuration to
settle. After boot completed, Android still applies the network's MCC/MNC and
the device profile's emulation overlay (for example
`com.android.internal.emulation.pixel_6`). Each change relaunches a standard
activity, and a relaunch during a fill replaces the field. The driver reads
the AVD's `hw.device.name`, waits until that overlay is enabled when the
image lists it, and then until the global configuration sequence has not
changed for 1.5 seconds. It never waits on a phone.

On a clean native open the driver sends the launcher intent once after the
broadcast barrier. Android's `am start -W` can report `Status: timeout` while
the caller still has time. On API 35 a delayed first frame can already have
input focus. Only a complete timeout report for the requested component
allows up to ten more seconds of read-only checks within the original
deadline. The driver requires a drawn, resumed top activity, dispatcher
focus and an agent snapshot of the app's active window. It rechecks the
same activity and process after the snapshot. Unsupported dump formats,
other users or custom process names can prevent this confirmation.
Regular opens, resets, batch reuse and activation require `Status: ok`.

For an unsuccessful Android open, `targetSetup[].phase` can be `launch`
with classification `unknown` and one of these observations. The step keeps
its own stop reason. No command output or process identifiers enter the record.

| Reason | Observation |
| --- | --- |
| `launch-command-failed` | The adb command failed. |
| `launch-rejected` | A command stream contained an explicit error. |
| `launch-invalid-report` | The report was incomplete, conflicting or unrecognized. |
| `launch-activity-mismatch` | The report named a different component. |
| `launch-am-timeout` | Android's wait expired without subsequent confirmation of a drawn activity. |
| `launch-activity-unverified` | After Android's timeout the driver could not establish a stable resumed activity and process. |
| `launch-window-unverified` | After a late draw the driver could not confirm the app window and final activity state. |
| `launch-configuration-unsettled` | Before the launch on an owned emulator, the system configuration could not be read or did not settle within 60 seconds. |

### Measuring native startup

After a native Android or iOS open settles, call `driver.openTimings?.()`
on the driver returned by the native factory. It returns a local copy of
elapsed milliseconds by phase, including time spent in a failed phase.
Repeated phases accumulate. A missing phase was never reached. The SDK
uses a monotonic clock and excludes teardown, subsequent resets and test
actions. It does not send these timings to the engine. Measure the first
successful control assertion separately to include UI readiness.

On native Android, `driver.launchTimings?.()` splits the `launch` phase.
`settle` is the wait for the emulator's configuration, `start` is Android's
activity start, and `late-frame` is the read-only confirmation after Android's
own wait expired. A missing part was never entered. The receipt keeps the
single `launch` phase.

On Android, compare `bootstatus`, `clear-data` and `broadcast-barrier`
separately. The barrier waits for pending work across process queues.
A long wait alone cannot identify the responsible process. A progress
message is never sufficient to proceed. The final confirmation is required
before the app starts. Native cold boots skip the emulator boot animation.
The driver still waits for guest boot completion and uses the configured
AVD core count. Snapshot restores use the original launch flags.

To repeat clean opens and compare the phases by boot mode, see
[measuring native startup](native-startup.md).

### Observations inside the iOS server phase

On native iOS, `server` covers several steps in a row. `driver.agentTimings?.()`
returns what the driver observed there. Times are milliseconds since the
driver entered the phase, the point that `openTimings()` also counts `server`
from. It can be read while `open` runs, so an open that never settles still
shows how far it was seen to get.

| Name | Observation |
| --- | --- |
| `xcodebuild` | The `xcodebuild test-without-building` process started. |
| `xcodebuild-exited` | That process ended before the agent was identified. The open fails at once. |
| `installed` | The agent's runner app was first seen in the owned Simulator. |
| `runner` | A process of that runner's executable was first seen. |
| `runner-exited` | A later completed look found no such process. |
| `runner-restarted` | A later look found a runner process with another identifier. |
| `connected` | Something opened the private socket. |
| `identified` | It answered with the expected Simulator and app. |
| `install-checked`, `runner-checked` | When the last look for the installed app, or for its process, completed. |
| `install-incomplete`, `runner-incomplete` | When the last such look did not complete: something was unreadable, there were more than 256 app containers, or it took over five seconds, which a heavily loaded host can cause by itself. |

The driver looks every two seconds until the phase ends, for the installed app
and for its process independently. Once the app was seen, only the process is
looked for. Because these are samples, a time can be late, and a step between
two looks can be missed entirely. A missing name means "not observed". What
that says depends on the rest:

| Seen | What it supports |
| --- | --- |
| `install-checked` without `installed` | The runner app was not there at that moment. If `install-incomplete` is later, or there is no `install-checked`, whether it was installed is unknown. |
| `installed` and `runner-checked` without `runner` | No runner process existed at any completed look. It may not have been launched, or it may have started and ended between looks. |
| `runner` without `installed` | The process is evidence enough that the app was there. The inventory missed it. |
| `runner` without `connected` | A runner process was seen and nothing reached the socket. Whether the process still exists is known only up to `runner-checked`; look for `runner-exited`. A live process can be starting, suspended or blocked. |
| `connected` without `identified` | No acceptable answer arrived. The agent may have been silent, disconnected, sent a malformed answer, or named another Simulator or app. A failure well before the deadline points away from silence. |
| `xcodebuild-exited` | The host process ended. This is not a timeout. The driver does not keep its output or exit status. |

The looks are read-only and follow no links. They never extend the deadline,
restart anything or change the result. Process identifiers and paths are not
returned, and nothing is added to the receipt.

## Android instrumentation

Use a JDK 17 or newer, Android SDK Platform 35, Build Tools 35.0.0, adb,
the emulator and an installed API 35 AVD. Set `JAVA_HOME` and
`ANDROID_HOME`. Replace the AVD name below with one from the list.

```sh
npm ci
"$ANDROID_HOME/emulator/emulator" -list-avds
export NINELIVES_ANDROID_AVD=NineLivesAgent35
npm run smoke:android-agent
npm run smoke:android-agent -- late-frame late-label ambiguous missing agent-lost app-gone focus-lost recreated
```

The [transfer spec](../testdata/sdk/android/agent.spec.ts) opens and
resets a local fixture, fills a recipient and amount, checks the initial
unchecked state, taps Send once, then checks receipt visibility, exact text
and the final checked state. The healthy case also checks that leaving the
recipient field ran validation, for six target assertions in total.
The two defective builds must fail at the wrong receipt
text and missing confirmation respectively. The wrong-amount build sets
the checkbox after writing the receipt. The spec waits for that change
and compares the final text once. The probe must show a successful lookup,
no failed command, a present control and a readable snapshot.
The smoke also checks the device inventory after each run and requires
one attempt even when three are requested.

| Optional case | What the smoke requires |
| --- | --- |
| `late-frame` | The responsive fixture defers drawing for 12.5 seconds and must pass all six healthy transfer assertions. |
| `late-label` | A button addressed by its label is disabled for 1.2 seconds while the screen rebuilds. One tap must wait for it, and the healthy transfer assertions must pass. |
| `ambiguous` | A duplicate resource ID stops the tap before input. The test needs a unique target. |
| `missing` | An absent ID stops the tap. Without independent evidence of the intended control, the cause stays unknown. |
| `focus-lost` | The recipient field hands its focus to the next field. The first fill is refused as `focusLost` and nothing is typed. |
| `recreated` | The app recreates its activity when the recipient gets focus, as a system configuration change does. The first fill is refused as `fieldReplaced` and nothing is typed. |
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
While the network settles, every answer except those two replies is asked
again. The last answer decides how an unsuccessful check ends. A completed
negative probe blocks setup with
`host-gateway-unreachable` in phase `gateway`. The engine also accepts
`boot` from earlier SDKs. An interrupted probe, ADB failure or unsupported
ping result cannot establish an unreachable host. An ADB failure or
unsupported result leaves the classification `unknown` and one of these reasons:

| Reason | Last answer |
| --- | --- |
| `gateway-ping-error` | `ping` printed a local error, such as a packet the emulator refused to send. |
| `gateway-route-changed` | `ping` found no route, and the lookup right after it found one. |
| `gateway-adb-failed` | The adb command failed. |
| `gateway-reply-unrecognized` | Anything else, such as cut output. |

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

### iOS Simulator templates

By default the native driver creates a new Simulator. For repeated runs
on a trusted Mac, supply a dedicated, shut down, system-only template.
Create it once and finish the first boot without installing an app,
signing in or granting any permissions. Use a name beginning with
`9l-template-` followed by 1–64 letters, digits, underscores or hyphens.
For example, with the iOS 26.5 runtime and iPhone 16 device type installed:

```sh
export NINELIVES_IOS_OS=26.5
NINELIVES_IOS_TEMPLATE_UDID=$(xcrun simctl create 9l-template-clean \
  com.apple.CoreSimulator.SimDeviceType.iPhone-16 \
  com.apple.CoreSimulator.SimRuntime.iOS-26-5)
export NINELIVES_IOS_TEMPLATE_UDID
xcrun simctl boot "$NINELIVES_IOS_TEMPLATE_UDID"
xcrun simctl bootstatus "$NINELIVES_IOS_TEMPLATE_UDID" -b
xcrun simctl shutdown "$NINELIVES_IOS_TEMPLATE_UDID"
npm run smoke:ios-agent -- healthy
```

Set `templateUDID: process.env.NINELIVES_IOS_TEMPLATE_UDID` in
`nativeIOSTargetDriver` and pass the variable with `--pass-env` for your
spec. Match the template's runtime and device type exactly. A missing,
busy, unavailable or incompatible template fails setup. Each attempt clones
to its own random name, checks the returned ID against the inventory and
boots only that copy. The driver parses the full app inventory with
`plutil` over standard input. Each entry must identify a system app whose
bundle identifier matches its key. A malformed inventory, an incomplete
entry or a user app stops setup before installation. Use a clean
template even if an old app was uninstalled. Keychain items and settings
can survive removal.

App and agent checks, reset, deadlines and cleanup still apply. The
worker deletes the clone after use. The operator owns the template.
Recreate it after toolchain or runtime changes. To retire it, first verify
the intended ID with `xcrun simctl list devices`, then use
`xcrun simctl delete "$NINELIVES_IOS_TEMPLATE_UDID"`. Unset the variable
to return to ordinary creation.

### Submitting a field and answering an alert

On the iOS agent, `fill(value, {submit: true})` requests a single
`fill-submit` command. The agent checks the written value and resolves
the same field again before pressing Return once. The result of Return
depends on the app. Assert the resulting screen. Return may submit a form,
so the agent never uses it to dismiss the keyboard automatically.

`app.answerAlert('Allow', {timeoutMs: 15000})` waits for an alert or sheet
reported by XCTest, first in the app and then in SpringBoard. It requires
one dialog in the selected host and one button with the exact label,
taps once and waits for the dialog to disappear. Use the Simulator's
language. An absent button, an ambiguous match or a timeout fails. A
regular button behind an alert is ineligible. A dialog presented as some
other element type is unsupported. No permission is granted implicitly.
Install matching drivers before using these operations.

For a prompt that the OS might remember, use
`const answered = await app.answerAlertIfShown('Open', {waitMs: 500})`.
It returns `false` if no alert or sheet appears and `true` after a verified
dismissal. A present dialog with the wrong button, an ambiguous match,
a disconnected agent or a deadline failure still stops the action.
Omit `waitMs` for one check of both hosts. Allow time for delayed prompts
when necessary. Keep using `answerAlert` if absence should fail the test.

After a login, use `const declined = await app.declineSavePassword()` to
decline an optional English password offer in the foreground app. This
native iOS action looks for up to four seconds, returns `false` if no
matching sheet appears and returns `true` after tapping **Not Now** once
and verifying dismissal. It requires a single **Save Password?** sheet
with exactly two buttons, **Not Now** and either **Save Password** or
**Save**. A conflicting dialog, changed controls or a failed dismissal
fails the action. It never searches SpringBoard or taps an ordinary button.
For both optional methods, `waitMs` controls how long to poll for appearance
(0–10,000 integer milliseconds). Use `declineSavePassword({waitMs: 0})`
for one check when the prompt would already be on screen. A prompt appearing
later can still cover the next control. Each XCTest query takes time even
with zero wait. The overall `timeoutMs` (15 seconds by default) includes
observation, action and dismissal. A short deadline can expire during a query.

The receipt records an `answer-alert` action. Assert the next screen
separately. No background handler runs. A matching title and buttons do
not establish which component presented a sheet. Other languages and
non-sheet presentations are outside this helper's scope.

Run `npm run smoke:ios-agent -- login` on an English Simulator to exercise
Return, a password sheet, an unrelated sheet with identical buttons,
a notification request, rejection of an underlying button and
the app's own confirmation. This case is also in the local `--all` set.
Its password sheet is an imitation drawn by the fixture. To decline the sheet
that iOS itself presents, run `npm run smoke:ios-agent -- save-password` with
`NINELIVES_IOS_OS=27.2`; see
[which runtimes were checked](ios-driver.md#the-save-password-sheet).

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
| `supports screen-digest` | iOS only. One boolean during open. Older agents reply `invalid`, which leaves the digest unavailable and the session usable. |
| `screen-digest` | iOS only. Exactly one lowercase 64-character SHA-256 hex string. |
| `viewport` | iOS only. Width and height in points after the app reaches the foreground and draws its first frame. Neither wait outlasts the request's deadline. |
| `activate` | iOS only. Bring the target app to the foreground with XCTest, launching it if it is not running. |
| `terminate` | iOS only. No fields. Stops the app through XCTest: during reset before reinstalling the checked app, and for [the supported restart](ios-driver.md#restarting-the-app). |
| `count id` | `0`, `1` or `2` (two or more) matches by exact iOS accessibility identifier or Android resource ID. |
| `tap id`, `fill id value` | No fields. Recheck uniqueness and platform action preconditions. Fill verifies the resulting value. |
| `text id` | iOS label, plain text field, search field or text view value, or Android node text, up to 4,096 UTF-8 bytes. |
| `enabled id`, `visible id`, `keyboard` | `true` or `false`. iOS checks frame intersection. Android uses visibility reported by accessibility. Neither establishes that the control is unobstructed. |
| `keyboard-done` | iOS only. Tap one keyboard button labeled Done, done or Fertig. False if absent. This explicit action may submit the field. |
| `checked id` | Android checkable node or iOS control with a binary string value. Other nodes return `unsupported`. |
| `matches-state id flags` | One boolean for visibility and both flags on one control. The two characters specify enabled then checked. Use `1` for true, `0` for false or `*` to omit a flag. At least one flag is required. Checked requires an Android checkable node or an iOS switch. |
| `tap-when id flags` | Require one actionable control. Verify the same flags immediately before tapping once. Never downgrade to `tap`. On Android the named node must itself take the click. Success has no result fields. |
| `button-matches-state label flags`, `text-matches-state label flags`, `button-tap-when label flags`, `text-tap-when label flags` | Same checks using an exact button or text label. Partial matches cannot authorize input. |
| `fill-only value`, `fill-only-submit value` | Require one editable field. The latter also presses Return on iOS. |
| `elements` | Flat projection of app elements in the viewport. Each record has ten strings giving type, ID, label, left, top, width, height, enabled, scrollable and clickable. |
| `touch x,y`, `drag x,y x,y` | iOS only. Coordinates in points within the foreground app. |
| `browser-state`, `safari-address`, `focus-address` | iOS only. Report which app is active (app, browser or other), read the Safari address field or tap it once. When a first-run tip obscures the field, the explicit focus command can tap the center of the same stable toolbar field with no Safari alert or sheet present. Read back and verify the full address after focusing. |
| `browser-link package` | Android only. Read one HTTP(S) link shown in a non-editable TextView by the named test browser. |
| `notification-visible title`, `notification-tap title` | Android only. Exact notification title in the open system shade. |
| `allow-notifications` | Android only. Answer a matching English notification permission prompt. Return false when no matching prompt is ready. |
| `fill-submit id value` | iOS only. Verify the fill before pressing Return once. Every iOS fill first deletes the old text, with at most 64 deletions between two reads, and may tap the field again to reach what is behind the caret. It types the new text once, then reads the field for up to two seconds until it shows exactly that text. |
| `answer-alert-if-shown label waitMs` | Native iOS only. Return a boolean after checking for an optional dialog and verifying any dismissal. |
| `decline-save-password [waitMs]` | Native iOS only. Return `true` after declining the matching sheet or `false` when absent. |
| `answer-alert label` | iOS only. Answer an alert or sheet by exact button label (up to 64 UTF-16 units) and verify dismissal. |
| `text-count label`, `text-visible label`, `text-enabled label`, `text-tap label` | Exact accessible text within the app. |
| `contains-count label`, `contains-visible label` | Literal substring, observation only. |
| `prefix-count label`, `prefix-visible label` | Literal prefix, observation only. |
| `button-count label`, `button-visible label`, `button-enabled label`, `button-tap label` | As for the corresponding ID commands, scoped to an exact button label from a declared alias. |
| `label id`, `snapshot` | Diagnostic booleans. A label match never authorizes an action. The tree stays on the device. |

Error codes are `invalid`, `expired`, `missing`, `ambiguous`, `unsupported`,
`notHittable` and `changed`. An Android click can also end in
`clickRefused`. Android fill can also distinguish `focusRefused`,
`focusLost`, `focusDetached`, `fieldChanged`, `windowChanged`, `fieldReplaced`,
`writeRefused`, `readChanged` and `notPersisted`. There is no version downgrade, reconnect or
mutation retry. A malformed response, wrong sequence, wrong operation or
interrupted frame closes the channel. The worker closes an in-flight call
on cancellation or deadline. Each agent checks the deadline and peer before
each input. Input already delivered to the app cannot be undone.

For count, visibility, enabled and checked state and `elements` only, a `changed` reply or an Android `missing`
reply allows up to three further reads, 100 ms apart, within the original
deadline. On Android, `changed` allows further reads for up to two seconds,
the same limit as a tap. No input, ambiguity or transport failure is retried.
Native Android uses one `visible` read per observation for `toBeVisible`,
`toBeHidden` and `isVisible`, including declared label aliases. The agent
checks the active app window, uniqueness and visibility in that read.
An ambiguous match still fails immediately. Taps and fills look up their
own targets again, even after a successful visibility assertion.

A control can disappear between separate `count` and `visible` reads. Both agents answer
`false` on a fresh zero-match lookup in the target app. An unavailable
app, failed lookup or ambiguous result still fails the operation. This
distinction matters for both visibility queries and hidden assertions.

On iOS the agent reads the identifier and frame from one XCTest snapshot.
If the control disappears while XCTest resolves it, the agent returns
`changed`. A polling assertion can make a fresh observation within its
original deadline. The failed snapshot alone cannot satisfy `toBeHidden`.
If the channel closes, assertion polling stops immediately. An earlier
completed mismatch still counts as a failed assertion.

## Evidence and limits

Go accepts either `deviceProtocol` and `agentSHA256` or the two Appium tool
versions in the SDK runtime frame. Mixed frames are rejected. Version 2
CLI receipts keep the required `appium` and platform driver version strings
empty for native runs. The digest identifies the installed Android agent
APK or copied `NineLives.xctest` tree. It does not authenticate the test plan. See the
[trust boundaries](security-threat-model.md#assets-and-trust-boundaries).
Only executed assertions count. A failed operation can add read-only probe
results while the session is live. Server status stays `unread`, and so does
`appTree`: the native drivers do not read a Flutter app's own tree, so they
never report `app-accessibility`, and a control that is absent from the OS
tree leaves the layer `unknown` unless its identifier is on screen as a label
or the app's process explains it. A transport
disconnect or agent process exit before a successful ping records
`unreachable` within the probe budget. If the worker closes the channel
for cancellation, deadline or protocol validation, or cannot complete a
ping for a local reason, agent health stays `unread`. The operation still fails.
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
run on iOS 18.6 and iOS 26.5 Simulators on one Mac. Automatic
keyboard dismissal, automatic alert handling, biometrics, Flutter beyond
[that login](#flutter-semantics) and
physical devices are outside this implementation.
