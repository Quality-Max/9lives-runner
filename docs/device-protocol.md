# 9lives device protocol for Android and iOS

The experimental Android instrumentation and iOS XCTest agents use
`9l.device/1`. Installation builds the agents on the local host. The SDK
integration and its execution checks follow separately.

## Text operations

Android fill requests input focus, then checks that the original control
is still focused, unique and editable before setting text once. This can
trigger focus-loss validation on the previous field. It does not simulate
individual keystrokes or guarantee that the keyboard opens.

iOS reads text fields and text views through their string value. XCTest
can report a placeholder as the value of an empty field. When the value
matches a nonempty hint, the agent returns `unsupported` even if someone
typed that exact text. Fill rejects clearing a field with a nonempty hint
or entering the hint itself before sending input. Secure fields cannot be
read or filled.

## Install and check drivers

Use the CLI built from this branch. In the repository root, run
`go build -o 9l ./cmd/9l`, then use `./9l`
for the commands below.

The CLI embeds the native sources. Once built, it can install the agents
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
Use a private absolute `NINELIVES_DRIVER_DIR` to override the root.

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
including the launch plan. Exit 0 means the request completed successfully. A list
can succeed with missing or damaged entries. Failed checks or installation
return 1, and invalid arguments return 2.
