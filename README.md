# 9lives

**One TypeScript test for web, Android and iOS.**

Write a test once. Run it in Chromium and native mobile apps.
Get structured results your AI agents can act on.

**Native mobile — Experimental** · [Android emulators and iOS Simulator](docs/compatibility.md#mobile-drivers)

9lives is an open-source Playwright E2E testing framework. Use the
[shared `app` fixture](#one-spec-three-targets) and matching test IDs to
run the same scenario locally without an account or an Appium server.

The CLI and MCP server return a result for each platform. Your agent can
tell a failed assertion from a device that never started. A missing
required report makes the run `incomplete`.

[Run your first test](#install-and-run) · [Connect your agent](docs/agent-setup.md) · [Try the $5 demo](https://9lives.run/transfer-demo)

## Agent-ready Playwright results

Can a coding agent tell the difference between three passing tests and zero
tests run? [Install 9lives](docs/install.md) and try this in the
[ticket shop](examples/ticket-shop/README.md#run-the-ticket-shop) or substitute your own spec.

```sh
9l run tests/booking.spec.ts --retries 0 --format json
```

Here are selected fields from three Chromium runs, in order — a clean shop,
a broken discount and a timeout. Check `outcome` first. Both the first and
last runs have zero failures.

```json
{"outcome":"passed","complete":true,"receipts":[{"validated":true,"executedTests":3,"failureCount":0}]}
```

```json
{"outcome":"failed","complete":false,"receipts":[{"validated":true,"executedTests":3,"failureCount":1}]}
```

```json
{"outcome":"incomplete","complete":false,"receipts":[{"validated":false,"executedTests":0,"failureCount":0}]}
```

[Reproduce all three runs and compare reporters](docs/agent-results.md).
Already using `npx playwright test`? Install `@9l/playwright` and add
`--reporter=@9l/playwright/agent-reporter` for compact JSON without a CLI.
With [MCP](docs/mcp.md), use `run_test`, `list_failures` and `get_failure`
to inspect one failure at a time.

### Need shared runs?

[QualityMax Cloud](https://docs.qualitymax.io/qualitymax-cloud/) can generate
a Playwright test from a staging URL, run it in a managed sandbox and keep
results in a team project. Connect [Codex or Claude Code](https://docs.qualitymax.io/quickstart-mcp/)
to investigate a specific execution. Local 9lives works without an account.
[Compare the workflows](docs/qualitymax-cloud.md). Or [try the three checkout controls](https://github.com/Quality-Max/qualitymax/tree/main/examples/checkout) with Playwright and inspect the assertion that catches a lost discount.

## Mobile performance

In our Android tests, median cold-run time was **23.94 s** with 9lives and
**42.56 s** with [Maestro](#how-did-9lives-compare-with-maestro) over 19 complete pairs.
In a separate [Appium study](#how-did-the-typescript-sdk-compare-with-appium),
both tools verified 100 journeys. Median in-app time was **6.53 s** with
9lives and **11.99 s** with Appium and WebdriverIO.

## Every tap worked. The amount was wrong.

[![We sent $5 in three simulated transfers. Chromium and Android showed $6 and iOS showed $999. The same test caught each wrong amount.](docs/assets/wrong-amount.gif)](https://9lives.run/transfer/defect.mp4)

We sent **$5**. Chromium and Android showed **$6**, and iOS showed **$999**.
The final `toHaveText` check caught the bug on all three platforms.
On each target, the agent gets `status: failed` and `validated: true`. The report is
valid even when the assertion fails. If the device never starts, the amount stays unchecked.

[Compare the passing run](https://9lives.run/transfer/healthy.mp4) · [Read the test](demo/transfer/transfer.spec.ts) · [Reproduce locally](demo/transfer/README.md)

| I want to… | Start here |
| --- | --- |
| Run a Chromium spec I already have | [Install the CLI](#install-and-run) and use your existing Playwright project. |
| Let Codex or Claude Code check a change | [Connect the MCP server](#give-it-to-your-coding-agent) and inspect the result for each target. |
| Give Codex or Claude Code structured results from existing Playwright specs | [Compare Playwright JSON and 9lives on the same checkout](docs/agent-setup.md#compare-playwright-json-and-9lives). |
| Find out what a green run covered | [Check the executed tests](docs/which-playwright-tests-ran.md), [review the checkout total](docs/checkout-total-assertion.md) or [browse all seven agent guides](docs/agent-setup.md#playwright-guides-for-coding-agents). |
| Catch a duplicate order after a retry | [Run the ticket shop](examples/ticket-shop/README.md) with [GitHub Actions](.github/workflows/ticket-shop.yml), [GitLab CI](examples/ticket-shop/.gitlab-ci.yml) or [VS Code](examples/ticket-shop/.vscode/tasks.json). |
| Share checks across web and mobile | [Use the shared fixture](#one-spec-three-targets) with matching controls in each app. |
| Port an Appium flow written in WebdriverIO | [Try the experimental NativeSteps adapter](docs/native-steps.md) to reuse supported calls such as `setValue()` and `click()` with mapped test IDs. |

[![npm version](https://img.shields.io/npm/v/@9l/playwright?cacheSeconds=3600)](https://www.npmjs.com/package/@9l/playwright)
[![CI](https://github.com/Quality-Max/9lives-runner/actions/workflows/ci.yml/badge.svg)](https://github.com/Quality-Max/9lives-runner/actions/workflows/ci.yml)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

## Install and run

```sh
site=https://9lives.run
curl -fsSL \
  "$site/install.sh" | sh
prefix="$HOME/.local/share"
bin="$prefix/9lives-runner"
export PATH="$bin/bin:$PATH"
9l doctor
9l assess 'tests/**/*.spec.ts'
9l run \
  tests/checkout.spec.ts \
  --timeout 2m --attempts 1
```

Run from your project root with your own specs. Your project supplies
Playwright, browsers and configuration. The optional SDK is
[`@9l/playwright`](packages/playwright/README.md). Windows ZIPs, `go install`
and `9l update` are in the [install guide](docs/install.md). See the
[quickstart](https://docs.9lives.run/docs/quickstart) for prerequisites and troubleshooting.
When changing versions, [upgrade the CLI, SDK, native drivers and agent
instructions together](docs/install.md#upgrade-a-project).

### Try a checkout failure

A buyer sees a $20 confirmation. The shop saves $25. [Run three Playwright
tests](examples/ticket-shop/README.md) against a local ticket shop, then use
`npm run test:faults` in that project to catch the wrong total, a duplicate
booking after a lost response and two buyers getting the last seat.

[Browse web and mobile examples](https://9lives.run/examples) · [Set up CI reports](docs/ci.md)

### Run a native test

Install matching CLI and SDK versions. Follow the [driver guide](docs/device-protocol.md)
for the Android SDK and AVD or Xcode and Simulator prerequisites. Build only
the drivers you need and check each installation.

```sh
9l driver install android
9l driver doctor android
9l driver install ios
9l driver doctor ios
9l driver list --format json
```

After upgrading the CLI and SDK, reinstall the native agents you use. For
repeat runs, Android can [resume a prepared clean snapshot](docs/device-protocol.md#android-clean-snapshots)
and iOS can [clone a prepared Simulator template](docs/device-protocol.md#ios-simulator-templates).
Use [`app.open({clean: true})`](docs/device-protocol.md#clean-first-launch)
when the test needs fresh app data.

Run all three projects with `9l run --sdk` and one `--target` per project.
If the MCP server lists `target` on [`run_test`](docs/mcp.md#run-one-sdk-target),
agents can also run one project per call. The [shared example](demo/transfer/README.md)
includes the build steps and project configuration, and shows how to verify
each receipt.

## Give it to your coding agent

The `9l mcp` command starts a local Model Context Protocol server over
stdio. It ships with the CLI. Use it in a trusted workspace. By default,
the server can execute project code without a separate approval prompt.
Choose the command for your client.

```sh
# Codex
codex mcp add 9lives -- 9l mcp

# Claude Code
claude mcp add 9lives -- \
  9l mcp
```

See [agent setup](docs/agent-setup.md) for Codex, Claude and the optional
[QA skill](skills/9lives-qa/SKILL.md). The [MCP tools](docs/mcp.md#tools)
give an agent a way to check its work at each step.

1. **Find a control.** Use `inspect_screen` on Android or iOS Simulator,
   or `inspect_page` on the web, to look up a locator in the running UI.
2. **Check the test.** Use `assess_test` to flag problems such as a
   missing assertion before spending time on an emulator run.
3. **Run one target.** If the server advertises `target`, call [`run_test`](docs/mcp.md#run-one-sdk-target)
   with the spec, config and project name, such as `android:finance`.
   Otherwise use `9l run --sdk --target`. Repeat for each target. Each targeted call runs once without retries.
4. **Read the receipt.** Check `status`, `validated` and `executedTests`.
   On failure, inspect `failureSummary.tests` for the operation and class.
   A failed text assertion calls for checking the app’s output. A device
   startup failure leaves the amount unchecked.

In the [Chromium transfer test](cmd/9l/mcp_target_test.go), the agent
gets these fields back from `run_test` with the same assertion in both runs.

Both runs used `web:finance` and returned `validated: true` with
`executedTests: 1`.

| Build | Status | Checks passed |
| --- | --- | ---: |
| Healthy | `passed` | 3 |
| Wrong amount | `failed` | 2 |

`validated` means the execution report passed validation.
`targetAssertions` counts successful instrumented checks. In the second
run the final amount check failed. The agent can report that failure
without changing the expected amount.

For clients that support MCP form elicitation, start the server with
`9l mcp --execution-approval=elicit` to require approval before `run_test`,
`heal_test`, or `confirm_finding` launches a worker. See
[MCP execution approval](docs/mcp.md#execution-approval). Add
`--approval-reuse=inputs` to be asked once per set of
[unchanged inputs](docs/mcp.md#approval-reuse).

The server needs no account. If you have a QualityMax account,
`9l mcp --hosted-qualitymax` adds two tools that
[send data to it](docs/mcp.md#hosted-qualitymax-tools). It is off by default.

Try this prompt for the [shared example](demo/transfer/README.md).

> Run the transfer spec once per configured target. Use run_test if its
> schema lists target, otherwise use the CLI. Check each receipt. Compare
> the healthy and defect fixtures. Report the failed operation and class,
> and flag missing or unvalidated evidence. Keep the expected amount and
> assertions unchanged.

For browser testing, try these prompts.

> **Write a test.** Use the 9lives MCP tools to write a Playwright test for {behavior} from
> {acceptance criteria}. Build locators from inspect_page {url}, map every
> criterion to an expect() assertion, resolve every assess_test concern,
> then run_test it. Report the status, run ID and any criterion left
> unchecked. It is not done unless run_test returned passed.

> **Debug a failure.** {spec} is failing. run_test it and show me the failure class. If an
> assertion failed, stop and show me expected versus actual; do not change
> the assertion. If a locator broke, run heal_test without apply and show
> me the diff. Do not add retries, waits or skips.

More for reviews, bug-fix confirmation and finding triage are in
[agent prompts](docs/agent-prompts.md).

## One spec, three targets

The [transfer demo](demo/transfer/transfer.spec.ts) checks the amount shown
after a payment in Chromium, on an Android emulator and in iOS Simulator.
It uses `createTargetTest` from [`@9l/playwright`](packages/playwright/README.md)
to provide the same `app` fixture on all three targets. Each app exposes
matching test IDs. Android also asks who should receive the transfer.
The spec sets `android` from the project name and checks the receipt text.

```ts
const expected = android
  ? 'Sent $5 to Ada'
  : 'Sent $5';

await app
  .getByTestId('receipt')
  .toHaveText(
    expected, 15_000,
    { poll: false }
  );
```

Use the full spec on a cold emulator or Simulator. It allows more time for
mobile actions and gives iOS startup up to ten minutes.

The [shared API](docs/targets.md) covers actions and checks on controls.
Browser APIs such as `page.route()` stay in web tests. Local execution
needs no platform account.

[![The same test sends $5 in Chromium, on an Android emulator and in iOS Simulator. The final text check passes on all three.](docs/assets/transfer.gif)](https://9lives.run/transfer/healthy.mp4)

[Mobile testing guide](https://9lives.run/playwright-mobile-testing) · [Native drivers](docs/device-protocol.md#install-and-check-drivers) · [Compatibility](#compatibility)

## Catch a wrong track in Mosaicast

[Replay a native music player test](https://9lives.run/mosaicast). Choose
**Last light** on page two of an album and return to the player. The Pause
button appears even when we deliberately break the displayed title. One
extra assertion catches the mistake.

```ts
await app
  .getByTestId(
    'now-playing-title'
  )
  .toHaveText('Last light');
```

[![Mosaicast replay showing a passing Pause check and a failing title check on the deliberately altered build](website/public/mosaicast/preview.png)](https://9lives.run/mosaicast)

The [same TypeScript test](demo/mosaicast/demo.spec.ts) passed on iOS
Simulator and an Android emulator. The altered iOS build failed at
`assert-text`. [Inspect the results and reproduce both outcomes](demo/mosaicast/README.md)
using Mosaicast’s offline demo. No receiver is needed.

## Why 9lives?

Choose 9lives when you want a developer and an AI agent to run the same
test and agree on the result. In the transfer example, both can tell
whether the app showed the wrong amount, the device failed to start or
the test never finished. You can [try this with a broken build](demo/transfer/README.md)
before moving any existing tests.

| Tool | When it fits | When to choose 9lives |
| --- | --- | --- |
| [e2e.com](https://e2e.com/) | You want to mix scripted steps with natural-language instructions and replay cached agent actions. | You already have Playwright Test specs and want an agent to run them through MCP and inspect the validated results. |
| [Appium](https://appium.io/docs/en/latest/ecosystem/clients/) | Your team relies on WebDriver clients such as Java, Python or WebdriverIO. | You want to use Playwright Test with native Android and iOS Simulator drivers without running an Appium server. |
| [Detox](https://wix.github.io/Detox/) | Your React Native tests benefit from monitoring asynchronous work inside the app. | You want to run the same TypeScript assertion against a React Native build and a Chromium web app. |
| [Maestro](https://docs.maestro.dev/) | Your team prefers to read and edit user journeys as YAML flows. | You want typed helpers, fixtures and assertions in the same TypeScript project as your web tests. |
| [Patrol](https://patrol.leancode.co/) | You write Flutter tests in Dart and need to interact with native UI such as permission dialogs. | You can expose [Flutter semantics](docs/device-protocol.md#flutter-semantics) and want to check the built app from your TypeScript suite. |

Compare [9lives and Appium](https://9lives.run/compare/appium) for device support.
Check the [device and platform limits](#compatibility) before choosing a runner.

## Which business logic bugs did the browser tests catch?

In [QualityMax’s Cedar v2 benchmark](https://9lives.run/research/cedar-v2),
two separate Codex sessions each wrote one local test suite for five synthetic
apps. The 9lives suite caught **97 of 100** hidden bugs and the e2e.com suite
caught **96**. Both missed the same three. Leave out the shop and both scored
77/80. One suite per tool gives us no estimate of how often that gap repeats.

[Explore the 100 cases](https://9lives.run/research/cedar-v2#results) ·
[Read the scoring rules](https://9lives.run/research/cedar-v2#scoring)

## How did 9lives compare with Maestro?

We ran matching synthetic transfer checks on one Mac with an Android 15 Pixel 6
emulator and an iOS 18.6 iPhone 16 Simulator. Times are medians in seconds for
pairs where both tools verified the transfer. Cold runs include device startup,
app installation and teardown.

| Median | 9lives | Maestro |
| --- | ---: | ---: |
| Android cold | 23.94 s | 42.56 s |
| Android in-app | 1.37 s | 14.16 s |
| iOS cold | 34.37 s | 41.60 s |
| iOS in-app | 4.34 s | 4.16 s |

We verified 19 of 20 Android pairs and all 20 iOS pairs.

One 9lives Android run was interrupted and remains in the scheduled total.
See the [per-run data](docs/benchmarks/2026-12-19/maestro-timing.json).
The [full Maestro comparison](https://9lives.run/compare/maestro) includes
per-tool completion, p90, example assertions and the study data.

## How did the TypeScript SDK compare with Appium?

Both tools verified **100/100 journeys without retries** on one React Native
APK. A [local 9lives SDK build](https://github.com/Quality-Max/9lives-runner/commit/87596eb69cb14236e8588d604448dfa720b66e8c)
finished sooner in all 100 pairs. Its median in-app time was **45.5% lower**.
We maintain 9lives.

On Android 15 with SwiftShader, we compared `@9l/playwright` with
Appium 3.8.0 and WebdriverIO 10.2.0.

| Journey | 9lives | Appium |
| --- | ---: | ---: |
| Verified journeys | 100/100 | 100/100 |
| Median journey | 6.53 s | 11.99 s |
| Journey p90 | 9.11 s | 14.96 s |
| First journey after boot, median | 8.29 s | 14.69 s |
| Later journeys, median | 6.06 s | 11.72 s |

Each tool ran two scenarios 50 times each across 25 cold starts. We timed
each journey from email focus to the return of the sign-in form after
HTTP 401. The median time saved within a pair was **5.51 s**. Both tools
made the same 750 required requests to a local backend. Background request
counts differed. In the 39 pairs with matching request mixes, 9lives also
finished sooner every time.

**What did the visibility change save?** On a stationary screen, the median
Android `toBeVisible` call fell from 82.96 to 41.40 ms. During a screen
transition the new SDK was faster in only four of eight pilot pairs.
The full comparison with Appium measures the two stacks together.

[Method and interactive results](https://9lives.run/research/android-visibility) ·
[All 200 journeys](website/public/research/android-visibility-paired.csv) ·
[Earlier study with an interruption](https://9lives.run/research/android-stability)

Use the [benchmark skill](skills/9lives-benchmark/SKILL.md) to plan a study
or [recompute these measurements offline](docs/agent-setup.md#repeated-measurements).

## Four Android runs at real speed

<a href="https://youtube.com/shorts/1byQEvxdytQ"><img src="website/public/android/real-time.webp" width="360" alt="Watch 9lives rerun a failed React Native test and recover from HTTP 503 on Android 15"></a>

[Watch on YouTube](https://youtube.com/shorts/1byQEvxdytQ) ·
[Play on 9lives.run](https://9lives.run/#android-demo) ·
[Download MP4](https://9lives.run/android/real-time.mp4)

This separate recording shows four passing runs with 42 text checks and 71 HTTP requests. The median was
5.96 seconds from email focus until the sign-in form returned. This recording
starts after setup and uses a development build of the experimental driver,
an Android 15 emulator with host GPU rendering and a local HTTP service.

## Watch runs in the local dashboard

Run `9l dashboard` from your project and open the URL it prints. Start
`9l run` in another terminal. The dashboard refreshes as jobs run and lets
you open saved runs to inspect their timelines, attempts, and test outcomes.

![The 9lives dashboard lists a passing checkout run and a failed run with a View failures link.](website/public/dashboard/runs.webp)

- Click **View failures** on a failed run, then select a test to jump to its
  details. For SDK tests, add `--failure-details` to `9l run --sdk` to collect
  test titles and assertion messages.
- The dashboard is read-only and available on your machine while the command
  runs. It reads `.9lives/receipts` by default. Pass `--receipt-dir` if your
  runs save receipts somewhere else.
- Add `--view report.html` to `9l run` for a standalone HTML report, or export
  an existing run with `9l result <run-id> --view report.html`.

[See the dashboard walkthrough](https://9lives.run/#dashboard) ·
[Dashboard CLI reference](docs/cli.md#local-dashboard)

## Check that a test tells broken from fixed (experimental)

The reproduction spec must import `test` from `@9l/playwright`. In this
example, `HEAD` still has the bug and the working tree contains the
uncommitted fix.

```sh
spec=order-count.spec.ts
9l confirm \
  "tests/repro/$spec" \
  --unfixed HEAD
```

`confirm` compares Git revisions or runs the working-tree reproduction against
two explicit environment variants. It reports `confirmed`, `not-reproduced`, `fix-ineffective`, `regressed` or
`inconclusive`. It is qualified on one synthetic repository in Chromium. See
[confirm](docs/confirm.md), and [prove](docs/prove.md) for fault injection.

## What an agent can learn beyond the Playwright exit code

Playwright's exit code reports Playwright's verdict. When an agent wrote the
test, that verdict can be wrong in ways you will not see:

- **A failing run can report green.** On Playwright 1.61.1 through 1.66.0,
  `test.fail()` in an after hook turns a failed test into an expected
  failure, so the summary says it passed and the process exits 0, and
  `test.skip()` in an after hook reports a test that ran and passed as
  skipped ([microsoft/playwright#43676](https://github.com/microsoft/playwright/issues/43676),
  [microsoft/playwright#43738](https://github.com/microsoft/playwright/issues/43738)).
  `9l assess` flags `test.fail()` in after hooks, and `9l run --sdk` counts
  `runtimeExpectedFailures` and `skippedAfterAssertions` in the receipt.
  Without `--sdk`, Playwright's JSON report cannot tell these apart.
- **Incomplete is never passed.** A passing run requires a validated
  passing receipt for each selected job. Missing or invalid evidence,
  cancellation and run timeouts give exit 3 (`incomplete`). With
  `--changed-since`, use `--allow-empty` to accept a selection of zero
  tests. It returns exit 0 with the distinct outcome `empty`.
- **Weak passes are labelled.** Receipts count tests that passed only on a
  Playwright retry and, with `--sdk`, tests that passed without reporting an
  assertion step.
- **Failures are classified** as `assertion`, `timeout`, `action-timeout`,
  `environment`, `unexpected-pass`, `setup` or `other`.
- **The test itself is reviewed.** `9l assess` flags fixed sleeps, "nothing
  happened" checks after a sleep, unawaited and swallowed assertions and
  conditional skips, and maps assertions to a requirements contract.

A validated report only describes what ran. Review the assertions against
the requirement. [Reproduce a false green](demo/readme) or
[try the browser game](https://9lives.run/hunt.html) to see a scoring bug.

## What does a test run cost an agent in tokens?

An agent pays for the command it writes and for everything it reads back.
The experimental [token meter](docs/meter.md) estimates both for `9l`, its
MCP server and any other command or stdio MCP server. Give two tools the
same task and compare. The ledger is local and holds counts only.

```sh
meter=.9lives/meter.jsonl
export NINELIVES_METER=$meter
9l run \
  tests/transfer.spec.ts \
  --sdk \
  --target android:finance
9l meter run --label maestro \
  -- maestro test flow.yaml
9l meter report
```

`9l version --format json` lists `meter` under `commands` when your CLI
has it.

We gave 9lives, Maestro 2.11.0 and Appium 3.8.0 the same tasks on the
[transfer example](demo/transfer/README.md) and one Android emulator, one
run each. Numbers are estimated tokens, written + read, and not a
provider's billed usage. We maintain 9lives.

**Command line** · Estimated tokens written + read

| Tool | Healthy | Wrong amount |
| --- | ---: | ---: |
| 9lives | 30 + 71 | 34 + 161 |
| Maestro | 16 + 89 | 16 + 217 |
| Appium | 8 + 261 | 8 + 528 |

**MCP** · Estimated tokens written + read

| Tool | Run flow | Read screen |
| --- | ---: | ---: |
| 9lives | 25 + 46 | 28 + 370 |
| Maestro | 28 + 419 | 14 + 1,883 |
| Appium | 385 + 511 | 4 + 1,508 |

The flow took 1 call with 9lives, 2 with Maestro and 12 with Appium.
Server instructions and tool definitions added an estimated 2,635,
2,883 and 9,961 tokens to context, respectively.

- **The passing command-line runs of 9lives and Maestro are level.** Their
  totals are within the estimate's margin of each other, and so are the two
  servers' definitions. With its target and environment names in
  [`.9lives/config.json`](docs/cli.md#project-settings), `9l run <spec>`
  wrote 12 and read 99. Without its device flag, Maestro's command is
  shorter still.
- **Appium ran through other tools.** The command line is WebdriverIO 10.2.0
  with `logLevel: 'error'`; at its default log level the same run read
  3,397. The MCP rows are `appium-mcp` 3.1.0, which has no test of its own,
  so a script made each call in place of a model.
- **The screen rows leave out session setup.** Maestro first listed devices
  (4 + 336) and `appium-mcp` opened and closed a session (86 + 59).
- **This is a small study.** It covers one five-control screen on one Mac.
  Espresso and Detox were not measured, and two 9lives runs that failed at
  their first `fill` were left out and [reported](https://github.com/Quality-Max/9lives-runner/issues/477).

[Method, every row and the limits](docs/meter.md#one-measured-study) ·
[Counts per operation](docs/benchmarks/2026-12-18/token-study.json)

## QTML and locator repair

Two records have an **Edit** button. A repaired test clicks B and passes
because an editor opened. The requirement was to edit A.

[QTML (Quality Testing Meta Language)](https://github.com/Quality-Max/qtml)
lets you write down the intended action, the required outcome and which
repairs are allowed. In the [record A contract](https://github.com/Quality-Max/qtml/blob/master/examples/9lives/open.qtml.json),
the test must click `edit-a` and `editor-a` must appear. A digest can show
that the contract stayed the same. Only execution evidence can show which
record opened.

[Reproduce the wrong-target experiment](docs/prove.md#wrong-target-fixture-experiment)
in Chromium to see which assertion catches the redirected click.
The QTML integration is experimental. The [Chromium, Android and iOS examples](https://github.com/Quality-Max/qtml/tree/master/examples/9lives)
describe the research prototype. Ordinary `9l heal` does not require QTML.

## Evidence

An [independent field report](docs/reviews/field-report-2026-10-09.md) on CLI
0.1.0 ran `9l assess` over 87 spec files (760 tests) in 2.7 s, and tests
written through the assess-and-run loop failed on 3 of 3 planted defects. The
same report found false positives (fixed in 0.1.1), did not yet recommend
`assess` as a CI gate, and found little extra value in `9l run` where CI
already keeps reports and traces. The [interactive demo](https://9lives.run/demo.html#proof)
shows recorded before/after receipts on one synthetic app.

## Also included

- Optional SDK steps and bounded goals: [SDK bridge](docs/sdk-bridge.md), [goals](docs/goals.md)
- Locator healing verified in isolation: [Tier 1](docs/native-tier1.md), [Tier 2](docs/native-tier2.md)
- Page checks, `9l scan` and `9l inspect`: [page checks](docs/scan.md)
- Engine-observed HTTP postconditions, experimental `9l run --verify`: [verify](docs/verify.md)
- Estimated tokens an agent writes and reads, experimental `9l meter`: [token meter](docs/meter.md)
- Experimental Appium drivers for [Android](docs/android-driver.md) and [iOS Simulator](docs/ios-driver.md).
- [Native Android and iOS drivers](docs/device-protocol.md#install-and-check-drivers) (experimental).
- Hosted sessions in QualityMax Cloud: [integration contract](docs/qualitymax-coding-sessions.md)
- What is shipped, experimental and planned: [documentation index](docs/README.md#what-is-available)

## Compatibility

| Component | Qualified |
| --- | --- |
| CLI and `@9l/playwright` | 0.12.1, released together. Install matching versions |
| `@playwright/test` | 1.61.1 through 1.66.0 with 0.12.1 |
| Browser | Chromium only |
| Node | 24 tested, 22 minimum |
| CLI platforms | macOS, Linux and Windows on amd64 and arm64 |

Mobile drivers are experimental and opt-in. The table shows where each driver
has run the test fixtures.

| Target | [9lives native drivers](docs/device-protocol.md) | Appium drivers |
| --- | --- | --- |
| Android | Android Views on API 35 emulators on macOS and Linux | [API 35 emulators and one attached Android 17 foldable](docs/android-driver.md) |
| iOS | UIKit on iPhone 16 Simulator with iOS 18.5 in CI and 27.0 locally | [iPhone 16 Simulator with iOS 18.6 on one Mac](docs/ios-driver.md) |

The native drivers also passed one [synthetic Flutter login](docs/device-protocol.md#flutter-semantics)
on an Android 15 emulator and iOS 18.6 and 26.5 Simulators.

See the [full compatibility matrix](docs/compatibility.md) for exact versions,
device limits and the SDK handshake.

## More

[9lives by QualityMax](https://9lives.run/) · [Documentation](https://docs.9lives.run/) ·
[Research](https://9lives.run/research) · [Press kit](https://9lives.run/press) ·
[MCP results](https://docs.9lives.run/docs/mcp) · [Token cost](#what-does-a-test-run-cost-an-agent-in-tokens)

[Docs in this repository](docs/README.md) · [CLI reference](docs/cli.md) ·
[JSON contract](docs/contracts.md) · [Architecture](docs/architecture.md) ·
[Changelog](CHANGELOG.md) · [Contributing](CONTRIBUTING.md) ·
[Discussions](https://github.com/Quality-Max/9lives-runner/discussions) ·
[Support](SUPPORT.md) · [Security](SECURITY.md)

If 9lives caught a test that should have failed, a star helps other teams
find it: star the repository on GitHub, or run `9l star --gh` with the
GitHub CLI.

Apache-2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE). Third-party
components retain their own licenses and notices.
