# Android GPU benchmark setup

The measurements were collected on December 17–18, 2026 on an Apple M2 Pro
with Android Emulator 37.1.11.0 and an Android 15 (API 35) Google APIs ARM64
system image. Each session used a separate headless, read-only boot with
snapshots disabled. The native adapter skipped the boot animation. The Appium
adapter used its default boot animation behavior. Before the first reset, the
harness checked the active GLES renderer through SurfaceFlinger and rejected
any mismatch with the scheduled renderer.

## Driver versions

- Both backends used the 9lives 0.10.3 CLI and its MCP server, with Playwright
  1.66.0. The CLI source is pinned by [v0.10.3](https://github.com/Quality-Max/9lives-runner/tree/6130b35c88ea569a4681e8a13d8f49a36482c62a).
- The native path used the candidate Android adapter shipped in [PR #469](https://github.com/Quality-Max/9lives-runner/pull/469).
  The measured compiled Android module SHA-256 was
  `ba3a9de7e75e7d13160a0ac76556fa47e87c20d2f1ae31fdbec3aa835dc5eb2d`.
  The 0.10.3 native agent APK SHA-256 was
  `48a42d9ec7a6ac3eda52bc5b449655d3174a7a385f6a05bc727658e97344e3e1`.
- The baseline used Appium 3.8.0 with UiAutomator2 8.7.0. The SwiftShader
  condition used the 0.10.3 Appium adapter in its default configuration. The
  host condition overrode the emulator launch flag with `-gpu host`.

The local harness ran the two workload specs through MCP. For identifying
that harness revision, the MCP caller (`bench.py`) SHA-256 was
`998d94457382c8ab5e525b84a8a2d084c1546e409e5f93fd5cab0e7acfe935ca`
and the scheduler (`series.py`) SHA-256 was
`f3ed1fbb1e642be725e10e28cf111c5a4c086f16007548a14c087d74f63ab1f8`.

## Schedule and workloads

Run 25 blocks for each app and renderer. Rotate the renderer order and
alternate which driver goes first. Use one worker and no retries. Within each
session, open the emulator and reuse it for four reset-and-journey cycles.
Reset app data before each journey, including the first. The open timeout was
180 seconds, the reset timeout was 60 seconds, the Playwright test timeout
was 480 seconds and the MCP run timeout was 540 seconds.

- [Mosaicast offline player demo](https://github.com/Quality-Max/9lives-runner/blob/d8f9271b19f7b8c0c504ea22aaa8e3e0477d49e7/demo/mosaicast/demo.spec.ts).
  Select English and start the demo. Check that Play is visible, browse to the
  album and the next page, check the last track is visible, and select it. Send
  Android Back and check that Pause and the player title are visible and that
  the title is “Last light.” Each journey has five assertions. The language
  selection allowed 20 seconds and the Play check allowed 15 seconds. The
  local demo APK SHA-256 was
  `ce78f9400a2266cae2b21635d6308b85e9a5a876c4051374d8a54bc2877d0909`.
- QM-Lynx used a React Native release build with test selectors on the two
  existing sign-in fields. Each journey asserted visibility of both fields,
  with a 15-second wait for each, without submitting the form. Repeating this
  workload on the exact build requires access to the private fixture.

## What this manifest does not pin

These details are missing, so the setup cannot be reproduced exactly from this
page alone:

- The SHA-256 of the QM-Lynx APK. That app is a private fixture.
- The revision and build fingerprint of the Android 15 system image.
- The harness source. The SHA-256 values above identify `bench.py` and
  `series.py`, but the files are not published.

## Recomputing results

Use the [session ledger](android-gpu-sessions.csv) and [journey ledger](android-gpu-journeys.csv).
Match sessions by app, renderer and block. Add slot to the key for journeys.
Keep rows with `matched = 1` for driver timing and `both_gpu = 1` for renderer
timing. Use one `suite_s` value per session from MCP request to response,
including cleanup. Calculate the 90th percentile with nearest rank and
calculate time saved from the ratio of summed times. Round timings to two
decimal places, rounding ties up. Keep all scheduled rows
when calculating completion rates.

Sum `request` and `response` for matched sessions, then divide by the number
of matched journeys for each driver. The ledger records tokens counted with
`o200k_base`. Each MCP call covers all four journeys of a session.
Initialization, discovery, assessment and model usage are outside this metric.
