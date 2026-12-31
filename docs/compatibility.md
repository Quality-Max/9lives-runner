# Compatibility

Install the matching 0.12.1 CLI and SDK together. If your project already
uses a qualified Playwright version, you can keep it.

## CLI and browser tests

| Component | Qualified | Boundary |
| --- | --- | --- |
| `@playwright/test` | 1.61.1, 1.62.0, 1.62.1, 1.63.0, 1.64.0, 1.64.1, 1.65.0, 1.65.1, 1.65.2, 1.66.0 with the 0.12.1 release | The SDK peer range is `>=1.61.1 <2` |
| `9l assess` matchers | Playwright 1.61.1 through 1.66.0 | The async matchers are identical across that range. A matcher outside it is reported as an `unknown-matcher` limit, not guessed |
| Browser | Chromium | Other engines are unqualified |
| `9l scan` and `9l inspect` | Linux amd64, macOS arm64, Windows amd64 and arm64 | See the [platform list](cli.md) for what ran on each |
| Node | 24 | 22 minimum |
| CLI | 0.12.1 on macOS, Linux and Windows, amd64 and arm64 | Provider CLI shell integrations on Windows are unqualified |
| SDK | `@9l/playwright` 0.12.1, released with the CLI | Installing the SDK does not install the CLI or browsers |

## Mobile drivers

All five drivers are experimental and opt-in. The native Android and iOS
drivers first shipped in 0.9.0. The Appium drivers date to 0.6.0 on Android
and 0.7.0 on iOS. Each row covers only the fixtures and environments tested
with that SDK factory.

| Driver and SDK factory | Tested environments | Limits |
| --- | --- | --- |
| [9lives Android](device-protocol.md#android-instrumentation) · `nativeAndroidTargetDriver` | Android Views on API 35 emulators, arm64 on one Mac and x86_64 on Ubuntu 24.04 in CI. A debug Flutter login on the same API level on one Mac | Attached phones, Compose, split APKs and Flutter beyond [that login](device-protocol.md#flutter-semantics) are unqualified |
| [9lives Android simulator](apksim.md) · `nativeApksimTargetDriver` (unreleased) | Android Views and one release-mode Flutter login on Android CLI 1.1.17205650, API 37, on one Apple silicon Mac | Undocumented upstream. Debug Flutter builds crash. Linux, Compose, WebView, split APKs and hosted CI are unqualified. Never evidence for an emulator or phone |
| [9lives iOS](device-protocol.md#ios-simulator) · `nativeIOSTargetDriver` | UIKit on iPhone 16 Simulator. CI uses iOS 18.5 with Xcode 16.4 on macOS 15. One Apple silicon Mac ran iOS 27.0 with Xcode 27.1, and a debug Flutter login on iOS 18.6 and 26.5 with Xcode 27.2 | Other runtime and Xcode combinations, other UI frameworks, Flutter beyond [that login](device-protocol.md#flutter-semantics) and physical iPhones are unqualified |
| [Appium Android](android-driver.md) · `androidTargetDriver` | Appium 3.8.0 with UiAutomator2 8.7.0 on API 35 emulators (arm64 on macOS, x86_64 in Linux CI) and one attached Android 17 foldable | Other phones and Android versions, fold transitions, cancellation on a phone and Windows hosts are unqualified |
| [Appium iOS](ios-driver.md) · `iosTargetDriver` | Appium 3.8.0 with XCUITest 10.43.1 on iPhone 16 Simulator, iOS 18.6 and Xcode 27.2 on one Apple silicon Mac | Requires a source checkout. Hosted CI and physical iPhones are unqualified |

[Native driver CI](device-protocol.md#native-driver-ci) runs the transfer
fixtures without Appium. It checks a successful transfer and a deliberately
wrong amount on both platforms, plus an incorrect checked state on Android.
Use [driver install and doctor](device-protocol.md#install-and-check-drivers)
to prepare the native drivers for your CLI version.

## SDK handshake

Use a matching CLI and SDK from the same release or source checkout. The
runtime validates `9l.engine/1` and the exact capabilities `steps`,
`artifact-metadata`, `terminal-outcomes`, `declared-outcomes` (in that order), then validates the
execution evidence. It does not compare package versions or enforce a
same-minor rule. The shared target contract is `9l.target/7`; older target
contracts are rejected at the handshake. Mixed package versions are unqualified even when
their contracts match; update both distributions together before diagnosing
a bridge failure. See the [SDK contract](sdk-bridge.md).

The 9lives native drivers use `9l.device/1` between the worker and device
agent. The engine validates the protocol version and the digest format for
the XCTest plug-in or Android instrumentation APK.

## Saved scans and inspections

Scan and inspection JSON states its `version` and the `9l` that wrote it. A
baseline or inspected screen saved by a release that stated no version is
still read; one with another version is refused with exit 2, never read as
empty. [Scan and inspection documents](contracts.md#scan-and-inspection-documents)
has the rules and schemas. `9l version --format json` lists the versions a
binary writes.

## Appium target operations

An experimental [shared target contract](targets.md) (`9l.target/7`)
dispatches one deterministic scenario to web and to native targets with the
same `app` fixture. The [Appium Android target](android-driver.md)
drives an owned local emulator, or an installed app on an explicitly selected
phone, through Appium and UiAutomator2. It supports:

- **Native operations:** tap, fill, touch at a point, Back, scroll, bounds,
  viewport, keyboard, terminate and activate, with visible, hidden, text,
  state and invalid-state assertions. Controls are reached by resource ID
  (prefixed or bare, as Flutter reports them) or by text, description, hint
  and label aliases.
- **Queries that keep the session:** `isVisible()` for a screen that may or
  may not appear, and `foreground()` to tell a system window from the app;
  both are recorded as actions, never as assertions.
- **Reading a value:** `text()` returns a shown control's text for a later
  step, such as a code the app displays; recorded as an action, and the
  text is never recorded.
- **Fingerprint sign-in (opt-in):** on an owned emulator booted from a
  prepared snapshot, `fingerprint()` or the portable `biometric()` touches
  the virtual sensor; the driver never sees a PIN, and phones have no such
  operation. On an owned iOS Simulator, `biometric()` presents Face ID or
  Touch ID ([iOS biometrics](ios-driver.md#biometrics-on-the-owned-simulator)).
- **Setup classification:** a locked device, a screen that is off, state a
  previous test left behind, or a posture, width or build that doesn't match
  is reported as a setup problem, not an application failure.
- **Identity and evidence:** the installed build identity, the active display
  and fold posture, and opt-in metadata-only gesture diagnostics.
- **Which layer failed:** after a failed operation the Android and iOS
  drivers probe the automation server, the device agent and the
  accessibility tree, read-only, and the receipt names the layer
  (`automation`, `app-accessibility`, `test`, `app` or `unknown`) with what
  each probe observed; for a Flutter debug or profile build, optionally
  against the app's own semantics tree
  ([which layer failed](targets.md#which-layer-failed)).

`9l doctor --android` checks Java, the SDK, AVDs, devices and the pinned
Appium tooling. Every emulator case runs nightly in CI on hosted Linux, three
times, with a pass rate per case; pull requests run a fast subset. The
attached-device cases passed on one Android 17 foldable. Target assertions are
reported by the worker and are not independently verified.

To check a release locally, see the [development guide](development.md).
