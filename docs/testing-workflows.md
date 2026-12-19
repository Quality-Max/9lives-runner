# What can I do with 9lives?

9lives is an Apache-2.0 test runner with a Go CLI and a TypeScript SDK for Playwright Test. You can run your existing browser specs locally without an account, an AI provider or a change to your imports. Add the SDK when you need named steps, shared mobile checks or bounded goals.

## Choose a starting point

| Your starting point | First task | What you can check |
| --- | --- | --- |
| An existing Playwright project | [Run a known spec](run-existing-project.md) | Compare planned work with executed tests and validated receipts. |
| A blank project | [Try the checkout tutorial](../demo/first-run/README.md) | See which assertion catches a missing order. |
| A mobile app | [Run an iOS](native-ios.md) or [Android](native-android.md) fixture | Inspect setup, actions and assertions on a disposable device. |
| A WebdriverIO suite | [Port one helper](native-steps.md) | Map reviewed selectors to native operations and keep existing test intent. |
| A coding agent | [Connect through MCP](mcp.md) | Prompt the agent to execute a test and cite its result. |
| A page URL | [Scan and inspect](scan.md) | Find candidate problems and rank locators for a reproduction. |

## Keep one business rule across platforms

A shared [target test](targets.md) puts the rule in TypeScript. The browser fixture can still use Playwright locators. The native fixtures talk to an Android instrumentation agent or an iOS XCTest agent built from the CLI. You supply an emulator or Simulator runtime and a trusted app build.

In the [transfer example](../demo/transfer/README.md), the recipient appears in the Android receipt and only the amount appears on iOS. The test adapts the expected strings but checks the amount on every target. [Switch builds in the demo](https://9lives.run/transfer-demo) to see how a visibility check misses the defect.

Both native drivers are experimental. A browser spec that depends on the DOM needs an explicit native implementation. [Check supported operations](device-protocol.md#explicit-native-operations) before porting it. Use [Appium on Android](android-driver.md) or [Appium on iOS](ios-driver.md) when your setup needs the separate WebDriver path.

## Control execution time

Use `9l plan` to see which specs the runner selected. Limit concurrent jobs with `--workers`, bound each attempt with `--timeout` and cap the overall run with `--deadline`. Inspect or cancel active work from another terminal with the [CLI](cli.md).

Repeated mobile boots can dominate short tests. With [device reuse](native-batch.md), tests in one worker can share an owned device if the app can be reset and its baseline verified. Each test still gets its own outcome. Separate CLI calls start separate sessions.

Compare complete runs on the same host, build and target. The [mobile research](https://9lives.run/research) includes recorded comparisons and their limits. An operation timing alone omits device startup and teardown.

## Inspect and challenge a pass

Read the [execution receipts](read-results.md), open the [local dashboard](cli.md#local-dashboard) or export a [CI report](ci.md). A spec can pass while checking the wrong thing. Try the [music player example](https://9lives.run/mosaicast) to see why a Pause button cannot establish which song is playing.

- [Assess tests](test-assessment.md) against requirements and source evidence.
- [Inject request failures](prove.md) and see which ones the assertions detect.
- [Check an HTTP postcondition](verify.md) outside the test process.
- [Compare revisions](confirm.md) to check a reproduction before and after a fix.

Fault injection, independent HTTP checks and revision confirmation are experimental. Each is scoped to the specific behavior exercised.

## Work with agents

Start with [example prompts](agent-prompts.md). A coding agent can inspect a page, generate a reproduction, run a test and return the evidence. Use [execution approval](mcp.md#execution-approval) when the host supports it. For a broken locator, [review the candidate](healing-review.md) and verify the original assertions before applying a change.

[Bounded goals](goals.md) can choose actions from observed controls. Keep the final business assertion explicit. A model reporting completion leaves that assertion unverified. See the [security model](security-threat-model.md) for what crosses a process or provider boundary.

An agent pays for each command it writes and each result it reads. The experimental [token meter](meter.md) estimates both for `9l`, its MCP server and any other tool you wrap, so you can compare the same task across tools.
