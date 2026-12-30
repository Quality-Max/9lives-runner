# Measuring native startup

How long a clean native open takes, which part of it takes the time, and how
to repeat the measurement. Both native drivers are experimental. For what
each driver phase does, see
[native startup diagnostics](device-protocol.md#native-startup-diagnostics).

## What is known

One exploratory series exists: 15 passed runs on one Mac on 2026-12-14, three
per mode, with one unrelated emulator active. The
[full comment](https://github.com/Quality-Max/9lives-runner/issues/430) has
the method. Times are medians in seconds.

| Mode | Clean open | Start to first verified control | OS readiness | Template preparation, not included |
| --- | ---: | ---: | ---: | ---: |
| Android 35, existing AVD, cold | 35.43 | 39.10 | not published | — |
| Android 35, dedicated AVD, cold | 23.66 | 26.65 | 13.16 | — |
| Android 35, same dedicated AVD, snapshot | 14.78 | 17.99 | 2.45 | 37.29, shared with the AVD |
| iOS 26.5, fresh Simulator | 37.35 | 41.32 | 18.73 | — |
| iOS 26.5, system-only clone | 24.17 | 28.26 | 4.46 | 28.07 |

- OS readiness was about half of a cold open on the dedicated AVD (13.16 of
  23.66 s) and the fresh Simulator (18.73 of 37.35 s). With a snapshot or
  clone it fell by 10.71 and 14.27 s. The whole open fell by less, 8.88 and
  13.18 s, so other parts took 1 to 2 s longer in those runs.
- The first control was verified about 3 to 4 s after open returned.
- The Android broadcast barrier ranged from 1.61 to 6.24 s on the existing AVD.
- An older iOS series had a slow half in the interval that covers installation
  and XCTest startup. It did not recur, and its cause is not established.

These numbers do not describe the current driver. Since
[#481](https://github.com/Quality-Max/9lives-runner/pull/481) (2026-12-19) an
Android open waits until the emulator's configuration has been unchanged for
at least 1.5 s before it launches the app. That wait is part of the `launch`
phase, and it can only be told apart with `launchTimings()`.

## What is not known

- The current time per phase on a quiet host, on either platform.
- How long the configuration wait takes, cold or from a snapshot, or what it
  adds to an open.
- Whether slow iOS opens spend their time installing the runner, launching it
  or connecting to it. `agentTimings()` now records these steps, but no slow
  run has been captured with it.
- The cost for a real app. The script opens a small fixture, so installation,
  the first frame and the first control can take longer in yours.
- Anything about a second host. No default is proposed for a change until the
  dominant part is known.

## Take a measurement

Use a source checkout with a clean Git tree, the toolchains from
[the agent guide](device-protocol.md) and a host with nothing else running.
Close other emulators, Simulators, builds and agents. Keep a Mac on AC power.

```sh
npm ci
export NINELIVES_ANDROID_AVD=clean35
npm run measure:startup -- run android --out .context/startup-android --rounds 5

export NINELIVES_IOS_OS=26.5
npm run measure:startup -- run ios --out .context/startup-ios --rounds 5
```

Each run boots its own device, opens the repository's fixture app clean,
checks that the first control is visible, and removes the device. There is
one attempt and one worker. A failed open is recorded and never repeated.

Compare modes in one series. The order alternates between rounds. Prepare the
[Android snapshot](device-protocol.md#android-clean-snapshots) or the
[iOS template](device-protocol.md#ios-simulator-templates) first and
time that yourself.

```sh
npm run measure:startup -- run android --out .context/startup-android-modes \
  --modes cold,snapshot --rounds 5 --preparation-ms 37290
npm run measure:startup -- run ios --out .context/startup-ios-modes \
  --modes create,clone --rounds 5 --preparation-ms 28070
```

| Option | Meaning |
| --- | --- |
| `--modes` | Android `cold`, `snapshot`. iOS `create`, `clone`. The default is the first. |
| `--rounds` | Runs per mode, 1 to 50. The default is 3. |
| `--preparation-ms` | What the snapshot or template took to prepare. It is printed beside the opens and never added to them. |
| `--reuse-builds` | An earlier `--out` directory. Uses its driver and the fixture already built. Every Android build is signed anew and has a new digest, so only this can extend an earlier series. |
| `--allow-busy` | Run on a busy host as a functional check. |

The script pins one engine, driver and fixture for the series and records their
digests. It starts only on a quiet host: a 1-minute load of at most 0.5 per
core, no other emulator or Simulator, and normal memory pressure. Between runs
it waits up to five minutes for that state. On macOS it also prevents sleep
while on AC power and notices one that happened anyway. A run
that began or ended on a busy host, or during which the Mac slept, is kept and
labeled `BUSY OR SLEEPING HOST, not comparable`. Another job that starts and
ends within one run can go unnoticed.

On 2026-12-30 one Android 35 cold run and one iOS 26.5 fresh run passed through
this script on a heavily loaded Mac. That checked the script, not the drivers'
speed, so no times are given. The `snapshot` and `clone` modes have not been run
through it yet.

## Read the result

The summary separates every combination of platform, mode, source commit,
fixture, driver, iOS version, gateway setting and host state. Runs whose
receipts name different runtimes cannot share a row.

| Part | Android | iOS |
| --- | --- | --- |
| Device ready | boot, guest boot, snapshot checks, root, displays | runtime check, create or clone, boot, architecture |
| Install | app and agent | app |
| Agent connection | instrumentation | XCTest server, including the runner's installation |
| Clean app data | clear, broadcast barrier | — (the device is new) |
| Configuration settle | wait before the launch | — |
| App launch | activity start | `simctl launch` |
| First frame | late frame, input focus | viewport read, which waits for the first frame |
| Unattributed | open time outside any phase | same |

Fixture builds, template preparation, worker startup and teardown have their
own entries. Medians cover passed runs only, and every other run is listed with
the phase it stopped in. With three or more passed runs, the summary names the
part in which the slowest open exceeded the median most. That locates a delay.
It does not explain it.

Summarize again, or combine series, from the records:

```sh
node scripts/native-startup.cjs summary .context/startup-android/runs.jsonl
```

`runs.jsonl` holds fixed names, digests, versions, durations, and the host's
load, disk throughput, memory pressure, device count and last wake time. The other files in the
directory include receipts and local paths. Publish the summary only, with the
number of runs and the host. Do not state a speedup from a busy host, from
different sources, or from a few runs on one Mac.
