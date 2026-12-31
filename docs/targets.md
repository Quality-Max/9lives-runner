# Shared target contract (experimental)

Use `createTargetTest` to write one TypeScript test for Chromium, an Android
emulator and iOS Simulator. The [transfer example](../demo/transfer/README.md)
runs the same receipt check on all three. It uses the opt-in 9lives
[Android instrumentation](android-driver.md) and [XCTest](ios-driver.md)
drivers. See [compatibility](compatibility.md) for the separate Appium
options and the limits of each experimental driver. Existing Playwright
specs and project configuration keep their existing behavior.

The contract fixture below uses Chromium and a **fake native worker**.
The fake runs in memory and needs no emulator. It cannot qualify a native
driver or device.

## Run the local contract fixture

From a source checkout after `npm ci`, `npm run build` and
`npm exec playwright install chromium`:

```sh
go run ./cmd/9l run testdata/sdk/targets/shared.spec.ts --sdk \
  --config testdata/sdk/targets.config.ts \
  --target web:finance --target android-fake:finance \
  --grep 'one deterministic scenario' --format json
npm run smoke:targets
```

Each target is also a project name in the selected Playwright configuration.
The part after `:` is a public app alias of 1–64 letters, digits, `_` or `-`;
never put a URL, device serial, credential or user data there. Targets must
be distinct and cannot be combined with `--project`. A target exists only in
the SDK engine, so `--target` selects it: `--sdk` may be typed with it and
need not be. `--config` is needed only when the configuration is not the
[nearest one enclosing the spec](sdk-bridge.md).

A project that always runs the same targets can list them once as
`run.targets` in its [project settings](cli.md#project-settings); `9l run
<spec>` then runs them, and a `--target` or `--project` on the command line
replaces the list.

Go reserves one job per spec/target within the existing job, parallelism,
output and time budgets. A budget that omits a target makes the run incomplete.
Target workers have one attempt, even when Go or Playwright retries are configured.
User-authored loops and retries inside lifecycle/driver functions remain the
author's responsibility; drivers must never retry mutations.

Every input spec runs on every target, so pass only target specs. An ordinary
test without a target assertion, or a project dependency such as a setup project,
makes the attempt invalid. A target test may skip itself (for example on one
platform); as with any SDK skip, the run is complete only with a matching
`--pin-skip "<file> › <title>"`. Target tests cannot use `test.fail()`.

For several independent tests on one owned device, see
[experimental batch reuse](native-batch.md). Fresh devices remain the default.

## API

The mobile examples on this page use Appium. From a source checkout,
`nativeIOSTargetDriver` and `nativeAndroidTargetDriver` use the same
`ios:<alias>` and `android:<alias>` targets through the
[9lives device agents](device-protocol.md). Use `9l driver install android`
or `9l driver install ios` before the first run. Both support open, reset, exact
identifier lookup, tap, plain text fill, keyboard observation, visibility,
text and enabled state. The iOS agent supports explicit Return submission
and a named answer to an XCTest alert or sheet. Android also exposes checked state. Its fill requests
focus and sets text through accessibility without simulating touch or typing.
See the agent guide for limits.

For a clean start on an owned native emulator or Simulator, use
[`await app.open({clean: true})`](device-protocol.md#clean-first-launch).
The default is `false`. A driver without `openClean` rejects a clean start
with `unsupported_operation` before opening. Use `reset()` when the test
needs to discard app data and relaunch during the session.

### Check an operation before calling it

`app.supports(name)` is a synchronous check of the selected driver's methods.
It performs no device I/O, step or assertion. Check after `await app.open()`
to include negotiated operations. Native iOS reports `screenDigest` as
unavailable until the XCTest agent confirms support during open.
Use the public app method name, such as `screenDigest`, `toHaveKeyboard` or
`answerAlertIfShown`. Use `openClean` for `open({clean: true})`.
The SDK exports the names as the TypeScript type `TargetOperation`.
An unsupported operation can still stop the attempt if called directly.

```ts
await app.open();
await app.getByTestId('amount').fill('5');
const before = app.supports('screenDigest') ? await app.screenDigest() : undefined;
await app.getByTestId('send').tap();
await app.getByTestId('receipt').toHaveText('Sent $5');
if (before !== undefined && before === await app.screenDigest()) {
  throw new Error('Expected the transfer screen to change');
}
```

Support describes what the driver implements. Device readiness, permissions,
the current UI and actions on individual element handles can still vary.
Keep required assertions unconditional. A changed image can reflect a clock,
cursor or animation. Equal samples alone cannot establish readiness.

### App and element methods

`createTargetTest({web, native})` returns a Playwright test with an `app` fixture.
The fixture exposes `open({clean, timeoutMs}?)`, `reset({timeoutMs}?)`, `cancel()` and
`getByTestId(id)`. Observed controls expose `tap({timeoutMs, when}?)`,
`fill(value, {submit, timeoutMs}?)` (focus the field and replace its text,
as a user would; with `submit: true`, then press the keyboard's action key in
it: Enter on the web, the input method's done action on Android, Return on
iOS. A driver
whose handles cannot press it refuses with `unsupported_operation` before
filling), `toBeVisible(timeoutMs?)`,
`toHaveText(exactText, timeoutMs?, {poll}?)`,
`toHaveState('enabled' | 'checked' | 'invalid', boolean, timeoutMs?)`,
`toHaveError(text, timeoutMs?)` (the validation error the control reports,
exactly: Android's accessibility error text, such as Flutter's `errorText`
or `TextView.setError`, and on the web the text of the element an invalid
control's `aria-errormessage` names, or its constraint-validation message;
compared by the driver, so only pass or fail is kept, never the text; iOS
and drivers without the read fail it as `unsupported_state`), `toBeHidden(timeoutMs?)`
(absent or not displayed), `bounds({timeoutMs}?)` (the control's rectangle
in device coordinates; the origin may be negative for a control scrolled
partly out of view) and `scroll('up' | 'down' | 'left' | 'right', {percent, timeoutMs}?)`
(one bounded gesture inside that control, by a fraction of its size, 0.5 by
default). `invalid` is a reported validation error: Android's
`content-invalid`, and on the web an `aria-invalid` other than `false` or a
failed constraint validation (`:invalid`). A driver reads it through the
handle's optional `invalid()`; a handle without it fails the assertion as
`unsupported_state` rather than answering another state.

With updated native agents, `toMatchState({enabled, checked}, timeoutMs?)`
requires a visible control with all requested flags in one observation.
Supply at least one boolean. To guard a single input, use
`tap({when: {enabled: true, checked: false}})`. This checks at dispatch.
It does not wait for the flags to become true. The
[NativeSteps adapter](native-steps.md#conditional-input) performs both the
wait and the guarded input. Unsupported handles reject the operation.

The app also exposes `back()` on web and both Android drivers. Use `viewport()`
to get the display size. A single `tapAt({x, y})` uses integer coordinates
in Android pixels, iOS points or CSS pixels in the web viewport. A point
outside the reported viewport is refused before dispatch.

Web, both Android drivers and native iOS
support `screenDigest({timeoutMs}?)`. It returns a lowercase SHA-256 hex
string computed from screenshot bytes in memory. The operation retains no image.
Appium iOS lacks this method. Both mobile platforms offer
`toHaveKeyboard(boolean, timeoutMs?)`. The Appium drivers also provide
`hideKeyboard()` (on iOS `hideKeyboard()` only closes a
keyboard that has a hide key, as on iPad; an iPhone keyboard that stays up
fails as `keyboard_not_hidden` rather than being closed through a control of
the app); `answerAlert(button, {timeoutMs}?)` on iOS, which answers the system
alert in front of the app (a permission request, a save-password sheet) with
the button named exactly as shown, once, and fails when no alert comes within
the bound or the alert offers no such button. The [native iOS agent](device-protocol.md#submitting-a-field-and-answering-an-alert)
also offers `answerAlertIfShown(button, {waitMs, timeoutMs}?)` and
`declineSavePassword({waitMs, timeoutMs}?)`. Each returns whether it handled
the optional dialog. The first checks once by default, the second waits up
to four seconds for an English password offer. `terminate()` and
`activate()` stop and restart the app on Android and on the native iOS agent
(see [restarting the iOS app](ios-driver.md#restarting-the-app)). The
Android-only operations include `foreground({timeoutMs}?)`, `deviceSerial()` and
`fingerprint(finger, {timeoutMs}?)` (a touch of an owned emulator's virtual
fingerprint sensor with finger 1-10, only where the driver declares
biometrics; see [biometrics](android-driver.md#biometrics-on-an-owned-emulator)).
`biometric('match' | 'nomatch', {timeoutMs}?)` is the portable form: it
presents the enrolled face or finger, or one that is not enrolled, at the
system's biometric prompt. It is offered where the driver declares
biometrics, on an owned iOS Simulator (Face ID or Touch ID; see
[iOS biometrics](ios-driver.md#biometrics-on-the-owned-simulator)) and on an
owned Android emulator (finger 1 or 2), and fails as `unsupported_operation`
elsewhere, including the web. Call it once the prompt is on screen. Both are
recorded as executed actions, never as assertions, so a biometric sign-in
still needs an assertion.
Observed controls also expose `isVisible({timeoutMs}?)`, a query for a
screen that may or may not appear (an onboarding sheet, a permission
prompt): without `timeoutMs` it makes one observation, and with it it polls
until the control is shown or the bound would be overrun. It answers `true`
or `false` without ending the session; an absent control, or one that
vanished between its lookup and its read, is `false`. It answers only from
reads that completed: ambiguity, invalid input and any failed read end it,
and a poll that Go's worker deadline cut short stops as `deadline` rather
than answering `false`.
`foreground()` reads which window has input focus: `app`, `foreign` (another
package's window, such as a system dialog, permission prompt or Settings) or
`none`; package scoping of every action is unchanged. Observed controls also
expose `text({timeoutMs}?)`, which returns the text a user reads in a control,
for a value a later step needs, such as a code the app shows. It waits within
its bound, like an action, for the control to be shown: an absent or hidden
control is `missing_test_id`, ambiguity fails, and the answer is a string of at
most 4 KiB (longer is `invalid_property`). On the web it is a field's current
value (not its default), a select's chosen option, or the element's visible
text without scripts or hidden children, and a password field is refused as
`unsupported_state`; `toHaveText` keeps comparing `textContent`. On Android it
is UiAutomator2's text of the control, and on iOS WebDriverAgent's; the iOS
path reuses the read `toHaveText` makes there and has not yet run on a
Simulator for `text()`. 9lives never records the text in its evidence or the
receipt, but the spec holds it: a value it puts into an error, including an
assertion such as `expect(await control.text()).toBe(code)` whose failure
prints the received value, is kept by `--failure-details`, and Playwright's
own traces record what a web read returned when tracing is on. All three
are recorded as executed actions (`query-visible`, `foreground`,
`query-text`), never as assertions, so a spec still needs an assertion to
protect its outcome.
`deviceSerial()` returns the serial of the device the open session targets,
for adb commands a spec issues itself; it is not a device operation, is not
recorded and never enters a receipt, and those commands are outside the
driver's cleanup and evidence. An attached phone's serial is the private
value the receipts replace with a hash: keep it out of messages a spec
throws, since `--failure-details` keeps failure text. A driver without an operation fails it with the stable reason
`unsupported_operation`; it never substitutes another action. Queries such
as `bounds` and `viewport` are recorded as executed actions, not assertions.
Specs load without 9l, so `playwright test --list` and editors can discover
them. To use `app`, select a target with `9l run --sdk --target` or an MCP
server that supports [`run_test` with `target`](mcp.md#run-one-sdk-target).
See [the shared fixture](../testdata/sdk/targets/shared.spec.ts) for one scenario
written once, and [the fake driver](../testdata/sdk/targets/fake-finance.ts) for
the worker-side contract.

A native driver may classify the device or app state instead of letting an
environment problem read as an application failure. Throwing
`TargetSetupError({classification, reason, stage: 'open'})` from `open`
stops the session with reason `setup_<classification>`, where the
classification is `blocked` (a locked device), `dirty` (state a previous
test left behind), `mismatch`, `observer` (the accessibility snapshot
disagreed with the window manager) or `unknown`, and the reason is one of a
closed list the engine checks. An `open` record can include the last observed
[startup phase](device-protocol.md#native-startup-diagnostics).

When the synchronous `native(target)` factory throws on an Android or iOS
target, the SDK records a setup `mismatch` with reason `driver-configuration`.
This identifies where driver construction stopped. Possible causes include
invalid options, a missing installed agent or an error in a custom factory.
The test fails with class `setup` in the `fixture` step, with no operation
or layer. The error text stays in local test output. The receipt contains
only the classification tokens.

The optional `setup()` hook can report the active phase when an Android or
iOS open times out or a native Android open fails. The SDK only accepts
a validated `unknown` observation from this hook on failure. After a successful
open, the hook may only report a declared recovery that restored the baseline.
The optional `recheck(context)` runs after a completed assertion failure while the
driver is still open, returning a `stage: 'recheck'` record when the device
became unavailable meanwhile, or nothing. A recheck only reads state, runs
under its own five-second bound, and its errors or a late result are
ignored. The test still fails; the record is attached as `9l.target-setup`
and reaches Go as a `target_setup` frame: at most one made before the test
ran and one from a recheck per attempt.

The web lifecycle provides `open(page, context)` and `reset(page, context)`;
ordinary Playwright owns the page. `native(target)` synchronously constructs a
`TargetDriver`; resource acquisition belongs in its bounded `open(context)`.
Native fixture resolution has no implicit browser, context or page dependency.
`page` and ordinary `expect` remain available to existing web tests.

Drivers declare `9l.target/7`, the selected kind/app alias, and the exact ordered
`targetCapabilities`. They observe at most two handles for a test ID: zero is
missing, two is ambiguous. Mutations require exactly one observed handle and
never silently select the first match. An action on a control (`tap`, `fill`,
`scroll`, `bounds`) waits within its own bound for that control to appear,
for example on a screen still loading after a navigating tap, then acts once:
only the read-only lookup repeats, never the action. A control still absent
when the action's own bound runs out fails as `missing_test_id`; a wait that
Go's worker deadline cut short stops as `deadline` instead, as a query's
does; ambiguity fails at once. The web driver acts through strict
Playwright locators: a control replaced by re-rendering is followed, and a
second match at action time fails instead of being chosen. Only test-ID lookup is supported; CSS,
XPath, coordinates and role lookup have no API in this contract. Unsupported
states, driver versions and capabilities fail the test.

An operation receives an abort signal and absolute deadline. Operations and
assertions default to 5 seconds and accept up to 60 seconds on the web and
up to 180 seconds on Android and iOS, always capped by Go's worker deadline.
iOS `open` defaults to 300 seconds and accepts an explicit timeout up to
600 seconds for a cold Simulator. iOS `reset` defaults to 60 seconds. Android
`open` defaults to 180 seconds, and `terminate` and `activate` (Android and
native iOS) and Android `reset` default to 60 seconds, since an emulator relaunches or clears an
app in tens of seconds. A timeout outside the accepted range stops the
session as `invalid_timeout`, and the local error names the range.
Assertions make at most 200 observations. For a synchronous result,
`toHaveText('Sent $5', 15000, {poll: false})` makes one observation with
a 15-second limit. A missing control or a mismatch fails immediately.
Omit the option for text that may still change. At their own polling bound, a
completed mismatch reports `assertion_failed`, even if a later read stalls.
A bound that runs out before anything is established names itself: the
call's own `timeoutMs` (or its default) is `operation_timeout`, and Go's
worker deadline is `deadline`. Cancellation keeps its own reason. If every completed
read fails, its operation error is preserved rather than claiming a false
business comparison. There is one operation in flight per app.

Any failure permanently stops the session; catching the error cannot make the
receipt pass. Errors name the reason (`missing_test_id`, `ambiguous_test_id`,
`assertion_failed`, `operation_timeout`, `deadline`, `canceled`...) and keep
the local cause. The exception is a query: `isVisible()` answers false
without stopping the session. When
an operation fails by itself, the driver stays open until fixture teardown, so
Playwright can still capture failure screenshots, traces and error context,
and an opted-in native driver its own failure capture (see below).
An operation is aborted and fails at its deadline, so a late result never
succeeds. Cancellation or a concurrent call closes the driver immediately; an
operation still pending 250 ms after its deadline also closes it to cancel
outstanding work. Driver
`close()` must cancel outstanding transport work and release owned resources.
Go also terminates its owned worker tree on timeout/cancel. Cleanup remains
bounded by that outer process deadline if a driver fails to settle its own
close promise.

## Evidence and limits

The existing `9l.engine/1` stream negotiates the additional `9l.target/7`
capability. Version 2 (0.6.0-beta.2) added the native operations, the
`target_setup` and `target_diagnostic` frames and the Android runtime's display,
posture and build identity. Version 3 adds the `query-visible` and
`foreground` operations, the `foreground` and `device-serial` driver
capabilities and the `operation_timeout` stop reason. Version 4 adds the
`query-text` operation. Version 7 adds the `target_layer` frame (see
[which layer failed](#which-layer-failed)). A driver that declares another version is refused
by the SDK when it opens. A CLI and SDK on different versions are caught when
Go validates the run's evidence, after the tests ran, with the upgrade
message: the run ends incomplete, never green, so the CLI and
`@9l/playwright` are updated together. Every frame carries the selected target's SHA-256 ID (a fixed
digest of the public target name, not a secret) alongside run/job/attempt
identity. Before execution, the reporter declares each test ID it will run; Go
checks every frame against that list and requires a single test attempt,
unique step IDs, terminal test results and a consistent final outcome. The
list comes from the same worker, so it detects inconsistent evidence, not
tests the worker chose to omit. Missing, foreign, duplicate, stale, malformed
and truncated evidence cannot pass.

A driver may also implement `diagnose(failure, context)`, called once per
test when an operation fails, while the driver is still open, to return a
bounded `TargetDiagnostic`: operation, stop reason, elapsed time, the
requested point of a touch, the viewport and the app's window count/focus at
the last gesture and after the failure. A later failed read or assertion keeps
the point of the touch before it; any other input drops it. It is attached as
`9l.target-diagnostic`, reaches Go as one `target_diagnostic` frame per
attempt and is kept as `targetDiagnostics`; a passed test cannot carry one.
`recheck` receives the failed operation, and a driver may answer it with the
`observer` classification (`window-gone-element-displayed`) after a failed
hidden assertion only.

A native driver may implement `probe(failure, context)`; the iOS and Android
drivers do. It is called once per test, after the first operation that
failed for a reason the device can explain, and answers with closed tokens
that become one `target_layer` frame and the receipt's `targetLayers`. See
[which layer failed](#which-layer-failed).

A driver may implement `captureFailure(context)` for an opted-in failure
capture: the Android driver answers only with `diagnostics:
{failureCapture: true}`, and on an attached phone only with `onPhone: true`
as well (see
[Android](android-driver.md#failure-screenshot-and-view-tree-opt-in)). The
SDK calls it only from the target fixture, once, after a test that failed (`failed` or
`timedOut`) ended and before the driver closes, and only when the engine
set `NINELIVES_FAILURE_CAPTURE_KEPT=1` for the attempt (`--failure-details
--keep-attachments` on an `android:` or `ios:` target); never after a pass, skip or
interruption and never once the driver was released. It returns an optional
PNG `screenshot` and an optional XML `viewTree`; the SDK checks each against
`failureCaptureLimits` (8 MiB, 2 MiB, at most 10 s and half the test's
timeout, capped by the attempt deadline), drops what fails a check and
attaches the rest as the files `9l.failure-screenshot` and
`9l.failure-view-tree`. A hook that throws or answers late attaches nothing,
and the test's outcome is unchanged. This is screen content, unlike every
other record on this page: it crosses the engine bridge only as two counted
`artifacts` entries, and from a native target's private output only these
two files are ever retained. The web driver has no such hook: Playwright's own
`screenshot: 'only-on-failure'` covers web failures. The owned instrumentation and XCTest fixtures can opt into a PNG with `failureScreenshot: true`.

A `target_setup` frame carries the classification, reason, stage, an optional
open phase (never with a recheck or a recovery) and, for a declared recovery, its method, press count and whether it restored the
baseline; nothing else. Go accepts one per stage per attempt from a native
target (a recovered baseline before the test and a recheck after a failed
assertion can both be present), rejects a reason outside its classification,
and rejects a passed test with any record that was not recovered. The receipt lists them as `targetSetup`, bound to
the test; `9l run` and `9l result` print each under the job, and with
`--failure-details` the failure's class is `setup`. The record says the
result is inconclusive setup evidence; it does not say the application
behaved correctly.

Typed target steps record only the operation enum, category and outcome, and
for a failed operation the stop reason token it failed with (`[a-z_]{1,64}`,
such as `assertion_failed`, `operation_timeout`, `deadline`,
`operation_failed` or `setup_blocked`), read only from the fixture's own `9lives target stopped:`
error. A failed operation on a control also names the control: its test ID,
only when that is an identifier (`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`), so
a summary reads `tap on login-button: missing_test_id`. Passed steps, app
operations and other test IDs name none, and a test ID is never page
content, but it is spec-authored text a receipt keeps: don't put personal
data in test IDs. The receipt's `failureSummary` keeps them per failed test, with the
test's setup classification and the layer a driver probed for that step, so
an assertion failure, an operation that could not run, a deadline, a locked
device and an automation agent that stopped answering stay distinguishable
without `--failure-details` or a rerun. The
reporter counts only steps created by the SDK's own target module; a user step
titled `9l target ...` is an ordinary step. Passed target tests require at
least one successful target assertion and no failed target operation.
`targetAssertions` counts these worker-reported checks; `verifiedAssertions`
stays 0 and `assertionCoverage` stays `unknown`. This trusts the test worker
and driver: code in the worker can still forge a typed step deliberately. It is
not independent behavioral proof or proof that every business requirement was
asserted.

## Which layer failed

"The control was not found" has several causes that look alike in a log: the
automation agent on the device stopped answering, the operating system's
accessibility tree no longer carries the control although the app still has
it, the test names a control that is not there under that identifier, or the
app really does not show it. When an operation on a native target fails, the
driver asks while the session is still up and the receipt says which it was:

```text
  FAILED   tests/login.spec.ts
           layer app-accessibility (fill missing_test_id): the app has the control and the OS accessibility tree does not carry it under its identifier; server alive, agent alive, last lookup before the failure ok, control absent, an element of another type where the control was, tree snapshot ok, app's own tree: control present
           ✗ test 3fa9c1d2e07b [other] in fill on password: missing_test_id (layer app-accessibility)
```

The probes run once per test, after the first operation that stopped as
`operation_failed`, `assertion_failed`, `missing_test_id`,
`ambiguous_test_id`, `invalid_property` or `operation_timeout`. They only
read: status calls, element lookups, one tree snapshot and the state of the
app's process. The failed operation is never repeated, nothing is tapped or
typed, and the test's outcome is unchanged. All of them share one bound of
8 seconds, capped by the test's deadline; a probe that is late, throws or
answers with anything but the tokens below leaves no record. An operation
that ran out of its own time is probed before its driver is released, so
that failure is reported up to 8 seconds later than it used to be. No probe
runs after a passed test, a failed `open`, a cancellation, an operation
abandoned at Go's deadline (the driver is released then, unprobed), or on a
web target.

A call the driver refuses without asking the device is not probed either.
It stops as `unsupported_operation` (a tap on a substring label, a fill of a
labeled button), `unsupported_state` (the checked state of a label) or
`invalid_value` (a line break in a native `fill`). That is the spec's to
change, and a probe of the healthy screen would point at the app instead.

`toHaveState` also stops as `unsupported_state`, unprobed, when the native
agent itself answers `unsupported`, for example for the checked state of a
control that has none. The screen may still be changing, so the assertion
polls to its bound first. It keeps `assertion_failed` once any read returned
the other value, and a lost agent stays `operation_failed`. A driver answer
that is not a boolean stops as `invalid_property`, also unprobed.

| Evidence | Tokens | What was asked |
| --- | --- | --- |
| `server` | `alive`, `unreachable`, `unread` | The tool's own server (Appium): its status call. |
| `agent` | `alive`, `unreachable`, `unread` | Direct status call to WebDriverAgent or UiAutomator2, or a ping over the 9lives agent socket. The socket driver always leaves `server` unread. |
| `command` | `failed`, `none` | Whether the failed operation ended on a command the agent answered with an error or did not answer. |
| `lookupBefore` | `ok`, `failed`, `none` | The last element lookup that completed before the failure. |
| `control` | `present`, `absent`, `ambiguous`, `failed`, `unread`, `none` | The control by its identifier, looked up again as every operation looks it up. `none`: the operation addressed no control, or one whose test ID is not an identifier (`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`). |
| `twin` | `same-type`, `other-type`, `label`, `none`, `unread` | Only with the control absent: an element where the control was last seen in this test, of the same or another type, or an element that carries the identifier as its label. |
| `snapshot` | `ok`, `failed`, `unread` | One snapshot of the whole tree. Its bytes are dropped unread. |
| `appTree` | `present`, `absent`, `unavailable`, `unread` | Only with the control absent, for an app that declares its own tree: the same identifier in that tree (Flutter semantics). Appium drivers only; the native drivers always leave it `unread`. |
| `appProcess` | `running`, `blocked`, `busy`, `stopped`, `gone`, `unread` | The app's own process, read beside the automation and not through it. `gone`: it has no process. `stopped`: the process is suspended. Where the driver can watch the main thread for a second: `running` if it waited for events in that time, `blocked` if it stayed in one call, `busy` if it worked throughout and never waited. |

A record can also carry an `agentCode`; see
[why the agent refused a fill](#why-the-agent-refused-a-fill).

`unread` means the probe was not made: a later probe is skipped when an
earlier one already decides, or when the bound ran out. The layer follows
from the evidence by one rule, applied by the SDK and again by Go, which
rejects a record whose layer its evidence does not give:

| Layer | When |
| --- | --- |
| `automation` | The server did not answer; or the agent did not answer, the lookup itself failed or the tree could not be snapshotted, and the app's process was not seen stalled. |
| `app` | The process is suspended, its main thread stayed in one call, or the agent answers and the app has no process. A present control points to the app only when the snapshot succeeded and no command failed. A control missing from both the OS and app trees also points to the app. |
| `test` | The identifier matches two controls, or is on screen only as a label. |
| `app-accessibility` | The app's own tree has the control and the OS tree does not carry it under its identifier. |
| `unknown` | The control is present but the command failed or the snapshot is unread. Other inconclusive cases include an absent control with no app tree to check, a busy main thread while the agent failed to get the tree, and probes that ran out of time. |

An element found where the control last was (`twin`) is recorded and decides
nothing. The identifier matched there earlier in the same test, so the test's
address is not simply wrong, and an unrelated element can have the same
place after a navigation. Even a successful snapshot cannot explain why a
command failed on a control that is still present.

The app's process is read because an agent reads the app's tree through the
app's main thread: an app that stops running takes the agent's answers with
it, and the failure then looks like a dead agent. Measured on an iOS 27.2
Simulator, WebDriverAgent did not answer even its own status call while a
lookup was pending against a suspended app. So a process seen suspended or
blocked outranks an agent that did not answer, and a main thread that only
worked without a pause leaves the layer `unknown`, because slow work in the
app and a fault in the agent look the same from there:

```text
           layer app (assert-visible operation_timeout): the app's main thread did not run: it stayed in one call while it was watched; server alive, agent unreachable, the operation ended on a failed command, last lookup before the failure failed, control unread, tree snapshot unread, app's process blocked
```

A server that does not answer still decides first: its status call does
not depend on the app, so that is the tool's fault whatever the app does.

The record holds the operation, its stop reason, the layer, the probe time
and these nine tokens, nothing else: no identifier, type name, rectangle,
tree, text or error message crosses the bridge. Element types and rectangles
are compared inside the driver, and the app's own tree is read into memory,
searched for one identifier and dropped. Go accepts one record per test,
from a native target, on a failed test only. `9l run` and `9l result` print
it under the job; `failureSummary.tests[].layer` names it beside the step it
was probed for.

This is the driver's own account, made after the failure: a control that
appears between the failed operation and the lookup reads `present`, and the
layer says where the evidence points, not what to change. `app-accessibility`
needs the app's own tree, which exists only where the app declares one; see
[iOS](ios-driver.md#which-layer-failed) and
[Android](android-driver.md#which-layer-failed) for what each driver asks
and what was qualified.

Existing size limits and closed schemas apply. IDs and enums cross the bridge;
lookup IDs, fill values, expected/actual text, raw errors, page content and
attachment bodies do not. Explicit existing opt-ins such as `--failure-details`
and `--keep-attachments` retain their documented privacy implications; with an
Android driver's `diagnostics: {failureCapture: true}`, those include a failed
test's screenshot and view hierarchy.

The smoke checks a shared passing scenario, a planted wrong finance result
that fails the exact-text check, missing/ambiguous controls and their reason
codes, a failed native operation's layer record (and none from a probe that
stalls, throws or answers with content), incompatible drivers, a caught failure, a forged step title,
cancellation, a worker-side operation timeout, a driver that ignores the
deadline and Go's deadline during a pending mutation, a locked device before
any operation and during an assertion poll, a recovered dirty baseline,
unpinned and pinned skips, a re-rendered web control,
one-attempt behavior, plain `--list` discovery and ordinary Playwright
compatibility. Bounded receipts
are saved under `.context/target-contract/`. Creation provenance currently
supports one job: single-target controls use it; the two-target baseline does
not claim runtime provenance. `9l assess` recognizes `createTargetTest`
declarations and credits target assertions as `target:<matcher>`; that is
source evidence of what the spec asserts, not verification of what ran.

The experimental [iOS Simulator driver](ios-driver.md), since 0.7.0, uses this same target contract with `ios:<alias>`. It is qualified
from a source checkout on one Mac only, and
only its declared deterministic operations are implemented. Its `iosRuntimes` receipt metadata
is worker-reported attribution and does not count as independent verification.

### Why the agent refused a fill

When the native Android driver's agent answers a `fill` with an error, the
step still stops as `operation_failed`. Its `targetLayers` record and its
`failureSummary` entry then name the agent's code as `agentCode`:

```text
✗ test 3fa9c1d2e07b [other] in fill on recipient: operation_failed (layer unknown, agent code focusLost)
```

| `agentCode` | What the agent found |
| --- | --- |
| `missing`, `ambiguous`, `changed` | The app's window or the field was gone, matched twice or changed under the lookup. With `lookupBefore: failed`, the lookup before the fill was refused and no fill was sent. |
| `notHittable`, `unsupported` | The field or its window could not take input, or the field cannot take this text. |
| `focusRefused`, `focusLost`, `focusDetached` | The field refused focus, did not have it when checked, or lost it while the keyboard attached. |
| `windowChanged`, `fieldReplaced`, `fieldChanged` | Another window was active, or the field was no longer the one the fill began with. An activity that is recreated during the fill ends this way. |
| `writeRefused`, `readChanged`, `notPersisted` | The one write was sent. Android refused it, the field changed before it could be read back, or it did not show the text. |
| `expired`, `invalid` | A bound inside the agent ran out, or the request was not valid. An `expired` fill may have been written. |

It is one word from the agent's closed list, never text from the screen or the
value. It explains the failure and changes neither the layer nor the outcome,
and the fill is not repeated. A fill has no code when the agent did not refuse
it: a lost connection reads `agent: unreachable`, a control that was never
found stops as `missing_test_id`, and an operation out of time stops as
`operation_timeout`. Other operations, iOS, Appium and web targets have none.
