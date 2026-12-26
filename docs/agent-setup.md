# Coding agent setup

Run a trusted Playwright spec locally and give your coding agent a result
for each target. No platform account or model provider is required for
ordinary tests.

## Playwright guides for coding agents

- [Get agent-ready Playwright results](agent-results.md)
- [Explain a single failing Playwright spec](run-one-playwright-spec.md)
- [Verify which tests actually ran](which-playwright-tests-ran.md)
- [Choose a local Playwright MCP server](playwright-mcp-options.md)
- [Distinguish a missing CI report from an assertion failure](missing-playwright-report.md)
- [Check whether checkout asserts the saved total](checkout-total-assertion.md)
- [Run local regression tests with Codex or Claude Code](local-browser-regression.md)
- [Compare evidence on AI-written browser tests](ai-browser-test-benchmarks.md)

## Connect Codex or Claude Code

[Install the CLI](install.md) and run `9l doctor` in your project. For shared
web and native tests, install the matching `@9l/playwright` SDK and run
`9l doctor --sdk`. Check [execution approval](mcp.md#execution-approval)
before connecting an agent. The default server can execute project code
without a separate prompt.

Choose the command for your client in a trusted workspace.

```sh
# Codex
codex mcp add 9lives -- 9l mcp

# Claude Code
claude mcp add 9lives -- 9l mcp
```

Check that the client lists `assess_test` and `run_test` from the local
[MCP server](mcp.md). Diagnostics do not verify which executable the MCP
host launches. See [setup diagnostics](setup-diagnostics.md) for details.

## Try a first request

Replace the path with one of your Chromium specs.

> Assess tests/checkout.spec.ts, then run that spec once. Tell me what
> actually ran, which check failed, and what remains untested. Keep the
> assertions intact. If a required report is missing, report the run as
> incomplete.

For the [shared transfer demo](../demo/transfer/README.md), follow the
[native setup](#native-android-and-ios-simulator) below. Run one project
per call. Inspect `status`, `validated`, `executedTests` and `targetAssertions`.
A valid report can describe a failed test. Check `failureSummary.tests` to
distinguish a wrong receipt (`assert-text`) from a device startup failure
that left the amount unchecked.

## Compare Playwright JSON and 9lives

Playwright’s JSON reporter already gives you individual test results. If you
want Codex or Claude Code to run an existing Chromium spec over local MCP,
9lives also checks whether the run produced the required evidence. You can
try the same spec with both tools before connecting your agent.

Follow the [ticket shop setup](../examples/ticket-shop/README.md#run-the-ticket-shop)
through `9l doctor`. From `examples/ticket-shop`, run these commands individually
in a POSIX shell. The last three deliberately return nonzero exit codes.

```sh
npm exec -- playwright test tests/booking.spec.ts --reporter=json
9l run tests/booking.spec.ts --format json
SHOP_FAULT=discount npm exec -- playwright test tests/booking.spec.ts --reporter=json
SHOP_FAULT=discount 9l run tests/booking.spec.ts --pass-env SHOP_FAULT --format json
9l run tests/booking.spec.ts --timeout 1ms --format json
```

The healthy shop passes all three tests. In the 9lives CLI output, read
`outcome` for the whole run and `receipts[0].executedTests` for the test
count in this single job. Here is what we observed with 9lives 0.11.1.

| Shop run | Outcome | Tests executed | Exit |
| --- | --- | ---: | ---: |
| Healthy | `passed` | 3 | 0 |
| Wrong saved total | `failed` | 3 | 1 |
| Forced timeout before the report | `incomplete` | 0 | 3 |

The broken shop confirms $20 but saves $25. Both runners catch it because
[the spec](../examples/ticket-shop/tests/booking.spec.ts) checks the stored
`totalCents` against `2000`. Checking only the confirmation would miss the bug.
The timeout leaves the price unchecked.

With [MCP](mcp.md#the-run_test-result), ask the agent to read `status` and
`executedTests` from `run_test` and show the assertion behind its conclusion.
For a separate study of test authoring, see [Cedar v2](https://9lives.run/research/cedar-v2).
It used two Codex sessions and evaluated one suite per tool. Claude Code was
outside that study.

## Add the optional QA skill

Copy the repository's `skills/9lives-qa/` directory into your project's
`.agents/skills/9lives-qa/` for Codex or `.claude/skills/9lives-qa/` for Claude
Code, following your client's project-skill conventions. The skill includes
its supporting files; copy the directory rather than only `SKILL.md`.
Keep your existing agent instructions and Playwright configuration.

Ask the agent to map the requested behavior to explicit assertions, record
source provenance before creation or repair, review assessment findings, and
run the exact selected spec. Report failures, skips and unverified behavior
alongside the execution receipt. A green result does not establish complete
requirement coverage. Ready-made prompts for these tasks are in
[agent prompts](agent-prompts.md).

To review findings reported by a reviewer or bot, ask the agent to follow the
skill's triage workflow: one disposition per finding, a failing and then
passing receipt from a reproduction spec before a finding is called
confirmed, and a closing note on what was and was not checked.

The skill can use additional QA skills when installed; this repository does
not install them automatically. Live goals require a separately configured
provider. The local demo and ordinary assertion execution do not.

## Repeated measurements

The optional [9lives benchmark skill](../skills/9lives-benchmark/SKILL.md)
covers paired comparisons and repeatability checks. Copy the full
`skills/9lives-benchmark/` directory, including its offline CSV helper, into
`.agents/skills/` or `.claude/skills/` alongside any existing skills.
For example, ask it to compare two test runners on the same scenarios,
separate cold starts from later flows and count every interrupted run.
Use `9lives-qa` for diagnosing a single failed test.

From the repository root, run the Python 3 helper on the Android
datasets separately. It reads the CSVs offline and requires no emulator.

```sh
python3 skills/9lives-benchmark/scripts/summarize.py \
  website/public/research/android-visibility-paired.csv --tools sdk wdio --blocks 25 --slots 4
python3 skills/9lives-benchmark/scripts/summarize.py \
  website/public/research/android-stability-paired.csv --tools sdk wdio --blocks 25 --slots 4
python3 skills/9lives-benchmark/scripts/summarize.py \
  website/public/research/android-stability-confirmation.csv --tools sdk --blocks 25 --slots 4
```

The first command compares 100 pairs from the visibility study. The median
saving was 5.51 s per pair and 22.55 s per four-journey block.

The second command counts all slots in the earlier study and compares
96 pairs across 24 complete blocks. Subtract the SDK time from the WDIO
time within each pair before taking the median (4.95 s). For the block
metric, sum the four differences in each block first, then take the
median of those 24 sums (19.95 s). Both use in-app times. The separate
`suite_s` column includes setup. The third command checks the 100 runs
of the revised driver alone. These CSVs support recalculation of the
reported numbers. They do not contain the private app or raw receipts.

To compare what the same task costs an agent in tokens, use the experimental
[token meter](meter.md). Set `NINELIVES_METER` for `9l` and its MCP server,
wrap any other tool with `9l meter run` or `9l meter mcp`, and read both with
`9l meter report`. Its counts are estimates and its ledger holds no command
output. The guide's [measured study](meter.md#one-measured-study) lists what
one run each of 9lives, Maestro and Appium wrote and read, and what it did
not measure.

## Native Android and iOS Simulator

Use the CLI to manage the experimental drivers. For execution, check
`tools/list` for the `target` property on [`run_test`](mcp.md#run-one-sdk-target).
If present, pass one project per call. Otherwise use `9l run --sdk --target`.
Start with `9l version --format json`,
`9l doctor --sdk --format json` and `9l driver list --format json`.
Follow the [native setup guide](device-protocol.md#install-and-check-drivers)
for the selected platform, then use the [mobile prompts](agent-prompts.md#native-mobile-tests).

On upgrades, [refresh the matching SDK, drivers and copied skills](install.md#upgrade-a-project).
An agent can check with `9l update --check` without installing anything.
Have it report proposed changes before modifying a pinned project.

## QualityMax-connected projects

For tests managed in QualityMax, use the
[QualityMax connected QA skill](../skills/qualitymax-connected-qa/SKILL.md).
Copy `skills/qualitymax-connected-qa/` into
`.claude/skills/qualitymax-connected-qa/` or
`.agents/skills/qualitymax-connected-qa/` using the same convention as above.
The connected skill is self-contained; the local QA skill is optional.

[Compare 9lives and QualityMax Cloud](qualitymax-cloud.md) to choose where to run and store the evidence.
Connect the customer's QualityMax MCP server separately using the
[QualityMax MCP setup guide](https://docs.qualitymax.io/quickstart-mcp/).
Native `9l mcp` provides local tools; it does not proxy the hosted account.
Cloud-only investigation can begin without local browsers or the 9lives SDK.
For optional local assessment or reproduction, install the CLI and connect
`9l mcp` as described above.

For a one-off session, point Claude directly at the skill instead of installing
it. With QualityMax MCP already connected, give it this instruction:

```text
Read https://raw.githubusercontent.com/Quality-Max/9lives-runner/main/skills/qualitymax-connected-qa/SKILL.md and follow it for this QualityMax run: {run URL}.
Improve the test while preserving its requirements. Keep execution in QualityMax's cloud and report the exact revision and run evidence.
```

Inside a QualityMax coding session, QualityMax installs a pinned `9l`, starts
`9l mcp` offline and collects its receipts after every turn; see
[QualityMax coding sessions](qualitymax-coding-sessions.md).

The skill routes multi-page discovery and generation to QualityMax, local
source inspection to the coding agent and available 9lives tools, and final
verification to the hosted runner. Jev stays within the project's existing
platform settings and policy checks. Loading the skill does not connect either
MCP server or change those settings.
