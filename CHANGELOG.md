# Changelog

From 0.2.0 the CLI and `@9l/playwright` share one version and are released
together by one `v<version>` tag. Earlier entries keep their separate CLI and
SDK versions.

## Unreleased

### Added

- Repository checks: CodeQL, a daily sweep of the committed lockfiles and Go
  module for published vulnerabilities, and a daily canary that installs the
  newest Playwright and Chromium with the published CLI and SDK and with this
  source. Browser and demo jobs have explicit time limits. See
  [repository canaries](docs/repository-canaries.md) (#90). The CLI and SDK
  are unchanged.
- `9l scan --json`, `--junit` and `--sarif <file>` write the JSON result, a
  JUnit XML report and a SARIF 2.1.0 log of one page load. The JSON result is
  now a versioned contract with a
  [published schema](docs/contracts/scan-result.schema.json): it adds
  `version`, `tool`, `scope`, `summary`, `limitations`, `policy.violations`
  and a stable `rule` for every finding, also in `scan_url`. Finding IDs do not
  change; `policy.violations` and JUnit test names use the `instance`. The Markdown report leads with new, fixed, accepted and not compared
  findings and unfinished checks, and escapes page text. Both `scan` and
  `inspect` protect the `--storage-state` file from report writes.
  Only a JSON result may replace the baseline, and
  new report files, including those of `--out`, have mode 0600. See
  [reports for CI](docs/scan.md#reports-for-ci) (#82).
- `9l inspect --format json` and the `inspect_page` and `inspect_screen` tools
  return versioned documents with published schemas for a
  [page](docs/contracts/inspect-result.schema.json) and a
  [screen](docs/contracts/inspect-screen-result.schema.json). They add
  `version`, `tool` and `scope`, and for a page `coverage`: which parts were
  read, and how many controls the list leaves out. The `scan_url` result has a
  [schema](docs/contracts/scan-observation.schema.json) and `tool` as well. A
  result without the published shape is an error. `9l version --format json`
  lists these contracts, the browser helper's protocol version and `mcpTools`,
  and `9l assess --screens` refuses a screen of another version. See
  [scan and inspection documents](docs/contracts.md#scan-and-inspection-documents)
  (#102).
- `9l scan --fail-on <severity>` exits 1 when any finding is at or above the
  severity, with or without a baseline. It is independent of
  `--fail-on-new`. Every scan report now states `PASS`, `FAIL` or
  `INCOMPLETE`, and scan results, including `scan_url`, carry `coverage`:
  what happened to each requested check. See
  [gate a pipeline](docs/scan.md#gate-a-pipeline) (#81).
- Experimental `9l faults <origin> --scenarios FILE` checks how an application
  recovers when a request fails, comes back empty or takes long. A scenario
  declares the fault, the steps and the expected behavior, and optionally the
  recovery once the fault is lifted. A fault that no request received, an
  unread expectation, a timeout or a cancellation is `INCOMPLETE`, never a
  pass. It writes Markdown, versioned JSON, JUnit and a Playwright reproduction
  of the failed scenarios. See [faults](docs/faults.md) and
  `npm run demo:recovery` (#87).
- `9l scan --map NAME=URL` declares which application an address serves, so
  scans of two preview deployments compare without reporting every finding as
  fixed and new. `--route` names a page its path does not identify and
  `--auth-context` labels a session; `scan_url` takes `environment`, `route`
  and `auth_context`. Findings have a `rule` and an `instance` that do not
  depend on wording, counts, severity or the mapped host, and
  `delta.changed` lists unchanged findings that now read differently. The
  comparison is stated in the JSON, Markdown, JUnit and SARIF reports, and
  `coverage.page.document` names the page when the address led to another one. See
  [compare previews](docs/scan.md#compare-previews) (#92).
- `9l baseline` keeps the findings a project has accepted for a page in
  `.9lives/memory/baselines/`, and `9l scan --accepted-baseline` compares with
  them. `create` and `promote` take a reviewed, complete `PASS` result;
  `suppress` accepts one finding with a reason and a last day, after which it
  counts as new again. Accepted debt is reported apart from regressions and the
  score still counts it. The files hold no page text and are readable as MCP
  resources; no scan or MCP tool writes them. `--measured-on` compares metrics
  between scans with an equal label, without judging them. See
  [accept a baseline](docs/scan.md#accept-a-baseline) (#84).
- The opt-in `save-password` smoke checks the sheet iOS presents after login.
  The native agent's `declineSavePassword()` and Appium's
  `answerAlert('Not Now')` both declined it on an iOS 27.2 Simulator
  with a synthetic app (#292). See the
  [commands and tested runtimes](docs/ios-driver.md#the-save-password-sheet).
- Native Android drivers expose `launchTimings()`. It separates the wait for
  the emulator's configuration from the activity start and a late first frame,
  which `openTimings()` reports as one `launch` phase. A new source-checkout
  script, `npm run measure:startup`, repeats clean Android and iOS opens and
  summarizes them by phase and boot mode. See
  [measuring native startup](docs/native-startup.md) (#430). Startup behavior,
  receipts and defaults are unchanged.
- A proposed MCP Registry entry, `server.json`, with offline checks that it
  matches the `@9l/cli` launcher, satisfies the registry's schema and starts a
  server that answers `initialize` and `tools/list`. Neither the entry nor the
  launcher is published. See
  [MCP Registry entry](docs/releases.md#mcp-registry-entry) (#114).
- `9l mcp --hosted-qualitymax` (experimental, off by default) adds two tools,
  `qualitymax_hosted_list_tools` and `qualitymax_hosted_call_tool`, for people
  with a QualityMax account. They read `QUALITYMAX_API_KEY` in Go and send
  requests only to `https://app.qualitymax.io/api/mcp/`, only when called.
  Without the flag nothing is sent, and the local tools are the same either
  way. With `--execution-approval=elicit` every hosted call asks for consent.
  See [what is sent](docs/mcp.md#what-is-sent) (#106).
- A manual, opt-in [adoption scorecard](docs/adoption-scorecard.md) for
  maintainers defines cohort denominators and consent, proposes draft retention
  limits for approval, and counts useful scans apart from useful runs.
  `scripts/adoption-scorecard.cjs` prints aggregate counts from a local file.
  It ships with invented demonstration data only. 9lives collects and sends
  nothing for it (#96).
- Native iOS drivers expose `agentTimings()` for the start of `xcodebuild`,
  runner installation and launch observations, connection and identification.
  The iOS smoke prints these milestones to show how far startup progressed
  inside the `server` phase (#443). Deadlines and results are unchanged.
- Experimental: run an Android spec without an emulator.
  `nativeApksimTargetDriver` uses Google's `android apksim`, which runs a
  trusted APK as a process on an Apple silicon Mac. Receipts record
  `device: "apksim"` and never an emulator. See the
  [guide](docs/apksim.md) for its limits.
- `9l mcp --execution-approval=elicit --approval-reuse=inputs` asks once for a
  launch and runs it again without a form while its approved inputs are
  unchanged. Receipts record `approvedAt` and `reused`. Healing candidates
  and commit comparisons always ask. See
  [approval reuse](docs/mcp.md#approval-reuse).

- `9l run --group config` runs all selected specs of a Playwright config in
  one invocation, with the config's own `workers` and `fullyParallel` and one
  `globalSetup` and `globalTeardown`. The receipt lists the outcome of every
  spec in `specs` and names the spec of every test. `--timeout` then bounds
  the whole group, and `9l plan` prints that bound. The default stays one
  invocation per spec. See the [CLI reference](docs/cli.md) (#384).

- A [guide for moving from qmax-mcp](docs/migrate-from-qmax-mcp.md) maps the
  standalone server's configuration, tool arguments, commands and exit codes
  to `9l`. It covers the different default for execution approval. Tests check
  it against the tools and a scan recorded from qmax-mcp 0.9.2 (#100).

- Contract only: a versioned recipe for preparing an application under test,
  with approval, preparation and lifecycle records, published schemas and a
  data-only compatibility kit. Nothing builds or starts an application. See
  [application environments](docs/app-environments.md) (#153).

- Experimental: `9l env approve`, `prepare`, `start`, `status`, `stop`,
  `reconcile` and `discard` run an approved application recipe in local Docker
  (Engine 28 or later, macOS and Linux). Any change after the review needs a
  new approval. Each environment has its own closed network, in-memory storage
  and loopback endpoints; a recipe that needs external traffic is refused.
  Tests borrow the environment and only `stop` or `reconcile` deletes it. See
  [run it locally](docs/app-environments.md#run-it-locally) (#155).
- Experimental: `9l env inspect [DIR]` reads a checkout's Compose file or
  Dockerfile and related files, and drafts a recipe for review. It names the
  evidence and confidence of each field, and leaves ambiguous or missing ones
  open. `--recipe` compares an existing recipe instead; `--write` saves the
  draft as one new private file. Environment values and build arguments are
  named, not repeated. It executes nothing, opens no connection and does not
  read `.env`, key or session files. See
  [inspecting a checkout](docs/app-environments.md#inspect-a-checkout) (#154).

### Changed

- `9l scan --storage-state` and `scan_url` with `storage_state_path` no longer
  check links by default. A link is requested as the signed-in user, which can
  sign them out or change their data. Name `links` in `--checks` or `checks` to
  allow it. Otherwise the check is `not_run` with that reason, and link findings
  of a baseline are listed as not compared, so the scan is `INCOMPLETE` until
  you name `links` or save a new baseline. Anonymous scans are unchanged. See
  [links of a signed-in page](docs/scan.md#links-of-a-signed-in-page).
- MCP `generate_playwright_repro` asserts what the `scan_url` finding observed,
  such as the missing header, the cookie flag or the exceeded budget. It has
  templates for every scan category and refuses a finding none of them can
  assert, and a `url` or `goal` without a finding, instead of writing a spec
  that passes on the broken page. `finding` is now required. Without
  `output_path` the spec goes into the project's Playwright `testDir`, read
  from the config as text, and falls back to `.9lives/repros` when the text
  does not tell the directory. A failed request is matched by URL and method,
  and one that a finding does not tell apart from others is refused. Neither
  the spec nor its failure output holds the queries a scan removes from console
  text. The result adds the spec's `assessment`. See
  [reproduce a finding](docs/scan.md#reproduce-a-finding) (#103).
- `9l scan`, `9l inspect`, `scan_url` and `inspect_page` no longer report on a
  page that answers HTTP 401 or 403, on the first load or on the reload a scan
  reports on. Denied subresources and links are still findings. Such a page could score an A, and
  `--fail-on-new` could pass on it after a session expired. They now end
  with access guidance. The CLI exits 3 and a scan reports INCOMPLETE (#94).
- `9l scan` exits 3 with an `INCOMPLETE` report when a requested check did
  not finish, also without a policy: the target answered with an HTTP error,
  the page never loaded, a check stopped or the browser gave no value for
  CLS, TTFB or FCP. Error pages used to be scanned as if they were the
  target, and one stopped check used to discard the whole report. A scan
  without a usable result now also writes an `INCOMPLETE` report to stdout or
  `--out`. An unusable `--baseline` file is refused with exit 2 before a
  browser starts, instead of exit 3 after the page load. A scan with
  incomplete coverage never overwrites its own baseline (#81).
- `9l scan --baseline` checks that both scans looked at the same page in the
  same way. A baseline from another page, viewport, weight budget, session or
  rule version, or one that ran other checks, is `INCOMPLETE` (exit 3) instead
  of being compared. **Baselines saved by an earlier version record none of
  this:** new findings on the same address still exit 1, but any other scan
  now exits 3 until you save a new baseline once. An address that leads to
  another page than in the baseline, such as a sign-in page, is `INCOMPLETE`
  too, and a missing link finding is fixed only if every link gave an answer. A page with a query or fragment needs `--map`
  and `--route`, and a scan with a session needs `--auth-context` (#92).
- `9l scan` lists up to 20 distinct failed requests. When others are
  summarized, the console check is incomplete because their individual
  identities cannot be compared. Baseline findings of a check that did not fully run are listed
  as not compared instead of fixed (#81).
- The `@9l/cli` launcher source and its MCP client examples now pin 0.12.1
  instead of 0.8.3. The package also carries its license, notice and README,
  and the metadata a public npm package needs. It is still not published to
  npm. `node scripts/release-version.cjs --launcher` moves the pin after each
  stable release, and `npm test` fails when the examples and the package
  differ (#101).
- A refused native Android `fill` still fails as `operation_failed`. Receipts
  now include the agent's reason in `targetLayers` and `failureSummary` as
  `agentCode`. A field that loses focus before the write now reports
  `focusLost`. Update the CLI and `@9l/playwright` together. See
  [why the agent refused a fill](docs/targets.md#why-the-agent-refused-a-fill)
  (#477).
- The Android agent source changed. Run `9l driver install android` after
  upgrading.
- A native driver whose factory rejects its options, such as an invalid
  button label, is recorded as setup `mismatch` with the new reason
  `driver-configuration`. Before, the receipt showed only an `other` failure
  in the `fixture` step. Update the CLI and `@9l/playwright` together. An
  older CLI rejects the new reason and the run ends incomplete (#392).
- The iOS agent source changed. Run `9l driver install ios` after upgrading.
- `9l assess` tells the step of a bounded polling loop from a sleep. A
  `waitForTimeout` that leads to another iteration of a loop ended by a finite
  `Date.now()` deadline is now the informational `fixed-wait/poll-step`. An
  absence check after the loop gets no `absence-after-wait` when every exit
  except a throw follows a successful page read. The warning remains when
  the deadline alone can end the loop. Unclear exits get the new
  `analysis-limit/poll-exit`. Bare sleeps keep both findings. See
  [polling loops](docs/test-assessment.md#polling-loops). Policy is
  `assessment-source-v24` and the analyzer helper version is 21. Save a new
  assessment baseline after upgrading (#382).
- `9l scan` and `scan_url` list every distinct failed request. Resources that
  answered with an HTTP error used to share one console finding without a
  URL, and requests that differ only in the query string shared another. Such
  pages can score lower. Old baselines report these findings, console messages
  with a URL query and telemetry findings with a credential as new once:
  save a new scan baseline after upgrading (#88).

### Fixed

- `9l-prepare-biometric-avd` stops as soon as its emulator exits or fails to
  start, instead of polling for the full boot limit, and that limit is now
  elapsed time even when a device command hangs. It sends no further command
  to a port whose emulator is gone.
- Android gesture diagnostics no longer give a failed tap, fill, submit or
  scroll the coordinates of an earlier `tapAt()`.
- With `--sdk`, a declared `test.fail('title', ...)`, a suite-level
  `test.fail()` and `test.fail(true)` are no longer counted in
  `runtimeExpectedFailures`. Playwright keeps them as annotations until the
  test starts, so the reporter took them for a `test.fail()` that ran during
  the test. A condition function and a call in the body or a hook still count.
- With `--sdk`, a spec in which Playwright finds no test, such as one no
  `--grep` title matches, says so and names the selection. It was reported as
  an incompatible CLI and SDK pair. The run stays incomplete.
- `--keep-attachments` applies its limits of 32 MiB per file and 128 MiB per
  attempt to the redacted copy too. Redaction can lengthen text, so a copy
  could exceed them. Such an attachment stays a reference.
- `9l meter run` and `9l meter mcp` pass on an interrupt or a termination
  request that arrives while the command is starting. It ended the wrapper
  and left the command running.
- The line for `skippedAfterAssertions` no longer says that the test body ran.
  A passed assertion step can come from a hook or fixture.
- When `links` is named for a scan with a session, `9l scan` also skips links whose
  name is a data change written as one word (`/deleteAccount`), an OIDC
  `endsession`, or an action segment such as `/user/update` or
  `/orders/7/cancel`. They are listed as not requested.
- Page checks of a plain-HTTP site no longer fail when its cookies exceed
  16 KiB together. The local proxy now accepts 1 MiB of request headers and
  256 KiB of response headers, enough for what Chromium itself allows.
- `9l inspect --android` reports a failed `adb devices` with adb's reason
  instead of "no device is attached", and refuses a time limit that is not a
  number. Handles are counted once per screen, so a dump of 20,000 controls is
  ranked in well under a second instead of several; `--ios` counts the same
  way. Rankings do not change.
- On Windows, a directory junction inside the project could lead
  `generate_playwright_repro` to write outside it. `output_path`,
  `storage_state_path` and `baseline` now follow junctions before the check and
  refuse drive-relative, rooted and network paths without contacting a server.
  On every platform, a refused `output_path` no longer creates directories
  behind a link, and a link that appears during the write cannot redirect it
  (#105).
- On Windows, `9l mcp` follows directory junctions when it checks that a spec,
  config or assessed path is inside its working directory, and refuses network
  paths there without contacting a server. `NINELIVES_MCP_UNRESTRICTED=1` is
  unchanged (#105).
- A stopped `9l scan` or `9l inspect` page check no longer leaves its browser
  profile in the temporary directory when the helper is killed (#105).
- `generate_playwright_repro` no longer writes TypeScript annotations into a
  `.js`, `.mjs` or `.cjs` file, and creates no directories outside the project
  when `output_path` crosses a symbolic link (#103).
- `9l assess` with `--baseline` or `--write-baseline` prints how many files
  failed per error code, such as `timeout: 2`, when an incomplete assessment
  stops it. It printed no cause before. Exit codes, budgets and retries are
  unchanged (#232).
- `9l scan` and `scan_url` report one failed request as one finding, one score
  penalty and one exported issue. The failed-request event, the console
  entries and a CORS or content security policy message about it are joined
  and kept in `evidence.observations`. Absolute URLs in console messages and
  page errors lose their query, fragment and userinfo, and a real telemetry
  key is no longer shown, also when it is part of the path. Failures left over
  from the first of the two loads a scan makes are no longer counted. See
  [failed requests](docs/scan.md#failed-requests) (#88).
- First-run errors name their next step, with the same text in the CLI and
  MCP. A missing or too old Node is named by `scan`, `inspect` and `run`, which
  reported a JSON parse error before. An installed browser that does not start
  is explained without Playwright's launch log. Timeouts, TLS failures, refused
  redirects and unknown hosts each say what to check. See
  [first-run diagnostics](docs/setup-diagnostics.md#get-a-useful-result-without-an-account)
  (#94).
- `9l doctor` gives its full report on a Node too old for the installed
  Playwright instead of stopping without one. An unqualified or mismatched
  Playwright gets a step that can repair it, and a report that is not ready
  ends by saying to apply the steps and run doctor again (#94).
- Native iOS `browserState()` no longer keeps answering `other` after the app
  was relaunched outside the agent, or `app` after it was terminated there.
  The agent never let XCTest deliver the change while it waited for requests
  (#432).
- A native iOS restart whose agent is frozen or gone is reported as
  `restart_observer_unavailable`, not `restart_launch_failed` (#432).

- A call that a native driver refuses without asking the device now stops as
  `unsupported_operation`, `unsupported_state` or `invalid_value`. Examples
  include tapping a substring label and passing a line break to `fill`.
  Previously a layer probe of the healthy screen could blame the app.
  Unsupported assertions now fail immediately. See
  [which layer failed](docs/targets.md#which-layer-failed) (#392).
- `toHaveState` reports `unsupported_state` when the native agent refuses to
  read the state, such as the checked state of a control that has none.
  Before, it was `operation_failed`, or `assertion_failed` if the control
  appeared late. A custom driver's answer that is not a boolean is now
  `invalid_property`; it could count as a failed comparison before (#392).
- When an assertion, tap or fill shares its deadline with a native device
  request, it now reports `deadline` or `operation_timeout` even if the request
  timer fires a tick early. This used to look like a lost connection and give
  `operation_failed`. The time limits are unchanged (#392).
- Agent provenance starts Git once per capture instead of three times, so a
  heavily loaded machine is less likely to use up the capture's five seconds
  and report a valid checkout as unavailable (#232).
- `9l mcp` verifies and unpacks the bundled assessment parser once per process
  instead of on every assessment. It keeps about 9 MB in memory after the
  first one.
- On an owned emulator, the Appium driver's `open()` and `activate()` now wait
  until Android can deliver a tap, as `reset()` does. They could return while
  no window had input focus: the next tap was reported done but never reached
  the app. If focus never comes they fail as `open_failed_input_focus` or
  `relaunch_focus_none`, and as `relaunch_focus_unknown` when it could not be
  read in time. A permission dialog in front does not fail them, and
  attached phones are not affected (#276).

## 0.12.1 — 2026-12-30

Update the CLI and `@9l/playwright` to 0.12.1 together, then run
`9l driver install android` again: the Android agent changed. This patch
stops Android runs from failing while the emulator or the screen is still
settling. It adds four setup reasons to the
[host-gateway check](docs/device-protocol.md#android-instrumentation) and
the device failure code `clickRefused`.

### Fixed

- With `requireHostGateway`, one unclear answer while the emulator's network
  settles no longer fails `open`. The driver asks again within the check's
  30 seconds. If the check still fails without a clear answer, the receipt
  names the last one: `gateway-ping-error`, `gateway-route-changed`,
  `gateway-adb-failed` or `gateway-reply-unrecognized` (#500). The step's stop
  reason is then `setup_unknown` instead of `operation_failed`.
- A native Android tap by button or text label waits up to two seconds for
  its control while the screen changes, as a tap by test ID does. It still
  sends at most one click. Count, visibility, enabled and checked reads keep
  reading for the same two seconds while the screen changes. Before, they
  gave up after three more reads, and enabled and checked reads were not
  repeated at all (#501).
- A click that Android refuses is reported as `clickRefused`. Before, it was
  `changed`, the same as a control that moved before the click (#501).

### Documentation

- [Local Playwright or QualityMax Cloud?](docs/qualitymax-cloud.md) explains
  when to run a spec with local 9lives and when to use the hosted service,
  with one checkout failure followed through both (#498, #499).

## 0.12.0 — 2026-12-25

Update the CLI and `@9l/playwright` to 0.12.0 together. The standalone
[Playwright reporter](docs/agent-results.md) also works without the CLI.
It writes version 1 JSON with outcome counts and up to 100 test records.

- [MCP](docs/mcp.md) adds `summary_only` to `run_test` and two read-only
  tools, `list_failures` and `get_failure`. Existing callers keep the
  default version 2 run result. The lookup tools return version 1.
- Added a CI example and a packed-package check for passing and failing
  Playwright specs using the standalone reporter.
- Updated the mobile quickstart, native timing setup and shared transfer
  examples. Added coding agent guides, checkout setup, a seasonal homepage
  and the interactive Cedar V2 local comparison.

## 0.11.1 — 2026-12-21

Upgrade the 9lives CLI and `@9l/playwright` to 0.11.1 together. This patch
fixes a race in SDK control lookups and adds a failure reason to the
[Android launch diagnostics](docs/device-protocol.md#android-launch-diagnostics).

### Fixed

- When a control lookup finds nothing and the SDK timer expires between
  reads, the failure now stays `missing_test_id`. A stalled read or action
  still reports `operation_timeout`. A control found after the deadline
  can no longer trigger an action.
- On emulators that 9lives starts, the Android driver waits for the system
  configuration to settle before opening the app. This prevents a late
  configuration change from recreating the activity during the first fill.
  If the driver cannot read the configuration or it fails to settle within
  60 seconds, setup reports `launch-configuration-unsettled`. This wait
  does not apply to phones.

### Examples and documentation

- Run the [Playwright ticket shop](examples/ticket-shop/README.md) in
  GitHub Actions, GitLab CI or VS Code. Its tests catch an incorrect
  discount, a duplicate order on retry and two buyers getting the last seat.
- Follow a [coding agent](docs/agent-setup.md) through the same
  [$5 transfer](demo/transfer/README.md) on Chromium, Android and iOS
  Simulator. The walkthrough shows each step on both native targets.
- Compare [9lives and Maestro](https://9lives.run/compare/maestro) on
  paired mobile runs. The timing tables now fit narrow screens.

## 0.11.0 — 2026-12-19

Upgrade the CLI and `@9l/playwright` to 0.11.0 together. This release adds
the experimental token meter and changes the MCP `run_test` result contract
to version 2; hosts parsing that result must adapt as described below.

### Added

- Estimate what a task costs an agent in tokens with the experimental
  [token meter](docs/meter.md). Set `NINELIVES_METER=FILE` to have every `9l`
  command and the MCP server record what the agent wrote and read. Wrap any
  other command with `9l meter run` or any stdio MCP server with
  `9l meter mcp` to count it the same way, then compare labels with
  `9l meter report`. The ledger holds counts only. Tokens are estimates
  under the named estimator `9l-est/1`, not a provider's billed usage. The
  guide records [one measured study](docs/meter.md#one-measured-study) of
  the same three tasks with 9lives, Maestro and Appium.
- `9l run --paths` and `9l result --paths` print each job's receipt path in
  the text report.
- `--target` selects the SDK engine by itself, so `9l run <spec> --target
  android:<alias>` no longer needs `--sdk` typed beside it. `--sdk --target`
  still works.
- `.9lives/config.json` accepts `run.targets`, the target projects `9l run`
  and `9l plan` use when the command line names no project. With the
  project's environment names in `passEnv`, its usual command is
  `9l run <spec>`. A `--target` or `--project` on the command line replaces
  the list, and `9l doctor` prints it. An older `9l` rejects a file that
  has the member.

### Changed

- The text report of `9l run` and `9l result` is shorter. Its header lists
  only the counts that are not zero, paths are shown below the working
  directory, and a job's receipt path needs `--paths`. A `--pass-env` name
  forwarded as typed is no longer echoed; a name that was not set, withheld
  or overridden still is. Captured output keeps the `run <id> started` line
  and drops the cancel command and the `--failure-details` tip, which a
  terminal still gets. `--format json` is unchanged. See the
  [CLI guide](docs/cli.md#build-and-use).
- The MCP server's instructions and tool definitions state what changes a
  call or how to read a result and leave the rest to the
  [MCP guide](docs/mcp.md). The advertised `env` schema no longer repeats
  the name pattern and size limits, which the server still enforces. Tool
  names, arguments and result fields are unchanged.
- MCP messages and tool results are encoded on one line without HTML
  escapes. Except for `run_test`, a result decodes to the same JSON as
  before.
- **Breaking for hosts that parse it:** the MCP `run_test` result is now
  `version: 2`. It returns `runId` in place of the echoed `spec`, `target`
  and `receipt` path, leaves out `failureCount` and `skippedTests` when they
  are zero, returns `passEnv` only for names that did not arrive as given
  and `approval` only for a call that was approved, and summarizes each
  failed test without the fields its receipt repeats. The receipt and the
  saved result the run ID names carry everything version 1 returned. See
  [the run_test result](docs/mcp.md#the-run_test-result).

### Fixed

- Android semantics qualification uses the standard native lifecycle budget
  for reset, matching the other native scenarios; assertions and mutation
  retry behavior are unchanged.

- Fresh MCP tool listings remove stale definitions from token totals, and
  enabling metering preserves terminal hints.
- Native sessions stop closed leases before baseline reads; lifecycle tests
  cover cleanup, isolation and transport recovery.
- Android cleanup verifies ADB forward targets before removing forwards.
- Android benchmark reporting and reset-failure handling have additional
  behavioral verification.

### Documentation

- Explain QTML with the wrong-record example in the README and website.
- Publish the token-meter guide and measured comparisons, and build Vercel
  previews when the previously deployed commit is absent from the clone.

## 0.10.4 — 2026-12-18

Upgrade the 9lives CLI and `@9l/playwright` to 0.10.4 together. The native
Android driver now accepts an explicit GPU mode for owned emulators.

### Added

- Choose host rendering, SwiftShader, or emulator auto-selection with the
  [Android GPU option](docs/android-driver.md). SwiftShader is the default.
- The [Android benchmark](https://9lives.run/research/android-gpu) compares
  9lives and Appium on Mosaicast and QM-Lynx, with downloadable session and
  journey data.

### Changed

- Native Android reset sends force-stop and data clear in one ADB call. It
  still checks clear success, waits for the broadcast barrier, and verifies
  launch and input focus.

### Documentation

- Search the [9lives documentation](https://9lives.run/docs) by command or
  topic, follow the native XCTest and Android instrumentation quickstarts,
  and compare recorded results for the same transfer test on three platforms.

## 0.10.3 — 2026-12-17

Upgrade the 9lives CLI and `@9l/playwright` to 0.10.3 together. The SDK
and CLI now report individual flow outcomes in a native batch and give
specific reasons for Android launch failures. Tests still get a fresh
device by default.

### Added

- Opt in to [native device reuse](docs/native-batch.md) with
  `--device-reuse batch`. Tests in one Playwright worker can share an
  owned Android emulator or iOS Simulator when the driver can reset the
  app and verify its clean baseline. Each test keeps its own result (#460).
- The iOS smoke reports the phases and timing of each open, including
  the last observed phase when an attempt times out (#445).
- The website adds Playwright guides, search metadata and an interactive
  transfer example. Switch assertions to see which ones catch an incorrect
  receipt on web, iOS and Android (#458, #461, #462, #463).

### Fixed

- A clean Android launch can now recover when Android reports a timeout
  before the first frame appears. The driver checks the activity, focus
  and app window within the original deadline without launching twice.
  See [Android launch diagnostics](docs/device-protocol.md#android-launch-diagnostics)
  for the failure reasons (#464).

### Changed

- The installer and CLI updater can follow a repository rename. CI and
  the website link directly to the renamed Python project (#459).

## 0.10.2 — 2026-12-16

Upgrade the 9lives CLI and `@9l/playwright` to 0.10.2 together. Reinstall
the native agents you use with `9l driver install android` or
`9l driver install ios`. The new device commands extend `9l.device/1`.
Existing tests can keep using ordinary ID-based actions.

### Added

- Check `app.supports(name)` after opening a target. Native Android and
  iOS Simulator now support in-memory `app.screenDigest()`. A matching
  pair of digests can help detect a settled screen. Keep a separate
  assertion for the expected outcome.
- The experimental [NativeSteps adapter](docs/native-steps.md) lets teams
  port selected WebdriverIO-style helpers to the 9lives app fixture.
  Register exact labels once on the native driver. Conditional taps
  recheck the requested state on the device before sending input.
- On an owned Android emulator, the native driver can terminate and
  reactivate the app while preserving data, and send system Back when
  the app has focus. See [Android restart and Back](docs/device-protocol.md#android-restart-and-back).
- The [Mosaicast example](demo/mosaicast/README.md) shows how a title
  assertion catches a wrong track even when playback controls look right.
  The [README](README.md) also explains how agents can use MCP to inspect
  verified results and compares the available testing workflows.

## 0.10.1 — 2026-12-15

Android can now check a test ID’s visibility and uniqueness in one read.
The SDK adds an optional `TargetDriver.observeTestIdVisibility` hook.
Drivers without the hook keep their existing lookup path. Upgrade the
9lives CLI and `@9l/playwright` to 0.10.1 together and reinstall the
native agents you use to pick up the new commands.

### Added

- MCP `run_test` accepts one SDK `target` per call and an optional Playwright
  `config`. Agents can select web, Android or iOS Simulator projects and
  check validated assertion counts and structured failures.
- [9lives Research](https://9lives.run/research) shares native driver case
  studies with interactive Flutter timings, a reproducible transfer demo
  and a [React Native comparison](https://9lives.run/research/android-visibility)
  against Appium and WebdriverIO. Download all 100 pairs and the separate
  visibility experiments. The earlier interrupted run remains available.
- The [benchmark skill](skills/9lives-benchmark/SKILL.md) checks completion
  and computes paired time differences from local CSVs. The QA skill now
  covers diagnosis of failed native steps (#444, #447).
- The iOS [stable switch helper](docs/ios-driver.md#a-switch-that-keeps-moving-after-a-scroll)
  waits for a unique switch to settle after scrolling, touches it once and
  verifies its new state (#431).
- Native Android and iOS support [accessible text aliases](docs/device-protocol.md#text-without-identifiers),
  literal prefix and substring checks and multiline button labels. Reinstall
  the agents to use these operations (#392).
- Native iOS adds [`answerAlertIfShown()`](docs/device-protocol.md#submitting-a-field-and-answering-an-alert)
  for optional dialogs. It and `declineSavePassword()` accept `waitMs`
  to control polling for appearance. Reinstall the iOS agent to use the
  new commands (#392).
- The experimental native drivers can read a bounded set of screen elements,
  fill a single editable field and tap coordinates. Android adds notification
  controls and opt-in `emulatorRoot` on disposable emulators. iOS adds drag
  gestures, activation, a keyboard action and Safari address checks (#392).
- Native iOS offers `terminate()` and a supported restart: `activate()`
  launches the stopped app through XCTest in the same session and waits for
  its first frame. A restart that does not finish is diagnosed within the
  original bound as a failed launch, an exit, a live background process, a
  missing frame or an unavailable observer
  ([restarting the app](docs/ios-driver.md#restarting-the-app), #432).

### Fixed

- Android `toBeVisible`, `toBeHidden` and `isVisible` skip a redundant
  count request for test IDs. Ambiguous matches still fail, and taps
  and fills still look up their own target (#449).
- Android waits for a unique actionable control before tapping by test ID
  and checks focus before writing to a field. Each action is sent at most
  once. A late observation cannot pass after the deadline (#439).
- Local protocol shutdown during a failure probe now leaves native agent
  health unread. A disconnect or process exit still reports the agent
  as unreachable (#448).
- Native Android cold starts skip the boot animation. Native Android and
  iOS drivers expose local per-phase startup times through `openTimings()`.
  Android reports data clearing and the broadcast barrier separately (#430).
- Native Android startup failures and timeouts now report the last observed
  [phase](docs/device-protocol.md#native-startup-diagnostics) in receipts
  and agent summaries. An interrupted gateway check leaves reachability
  unknown. Android and iOS startup timeouts retain their timeout class (#429).
- A stale count or visibility read can now recover during UI transitions.
  Android waits for Flutter input controls to become ready and reports
  failures when a write does not persist. Inputs are never replayed (#392).
- The iOS agent's foreground wait before a first frame no longer outlasts
  the request's deadline, which closed the session and hid the app's
  state (#432).

## 0.10.0 — 2026-12-14

This release adds clean single-launch startup, reusable emulator state and
Flutter input support to the experimental native drivers. Update the CLI
and `@9l/playwright` together and reinstall the native agents you use.
The wire versions stay at `9l.target/7` and `9l.device/1`. The new device
commands and the `host-gateway-unreachable` setup reason require matching
components.

### Added

- On native iOS, [`app.declineSavePassword()`](docs/device-protocol.md#submitting-a-field-and-answering-an-alert)
  can dismiss an optional English password sheet in the foreground app.
  It taps **Not Now** once after checking the title and both choices (#424).
- The [compatibility matrix](docs/compatibility.md#mobile-drivers) lists
  native and Appium driver coverage separately.

- Native Android emulator and iOS Simulator tests can use
  [`app.open({clean: true})`](docs/device-protocol.md#clean-first-launch)
  to start with clean app data in one launch.
- Native iOS tests can [clone a prepared Simulator](docs/device-protocol.md#ios-simulator-templates)
  by UDID. Each attempt boots and deletes its own copy.
- The iOS agent can submit a field with Return and answer a Simulator alert
  by its exact button label. Both require an explicit request (#392).
- Native drivers accept explicit [button labels](docs/device-protocol.md#buttons-without-identifiers)
  for buttons without IDs. Only one exact match can take the tap (#392).
- Native Android tests can [resume a dedicated clean snapshot](docs/device-protocol.md#android-clean-snapshots)
  read-only. A different boot stops setup before app installation.
- Android native tests can opt into `requireHostGateway` to check the
  emulator's route to its host before app launch. An unanswered ping can
  now block setup instead of surfacing later as a missing control (#392).
- The [shared transfer example](demo/transfer/README.md) shows one test passing
  on Chromium, Android and iOS Simulator, then catching a wrong amount on all
  three targets. The README and website include recordings from 0.9.0.
- The native Android and iOS agents sign in to a Flutter app. Android finds
  a `Semantics(identifier:)` reported as a bare name, acts on the one
  descendant that takes the click or the text when the identifier has a node
  of its own, reads a label from the node's description and waits a frame
  for focus and text. iOS types into the secure field Flutter puts in place
  of a password field once it has the focus, and `open` waits for the app's
  first frame. Both agents now fill a password field and compare only the
  length of its mask; reading one stays `unsupported`. Checked on the
  synthetic Flutter login by the opt-in `scripts/flutter-agent-smoke.cjs` on
  an Android 15 emulator and iOS 18.6 and 26.5 Simulators. See
  [Flutter semantics](docs/device-protocol.md#flutter-semantics) (#392).

### Fixed

- A disappearing control during an iOS visibility check no longer ends
  the XCTest session. A failed snapshot cannot establish absence.
  Assertion polling stops on a closed native connection (#423).
- The Android agent checks that a Flutter fill survives input method
  attachment. The iOS agent waits for a stable frame before tapping.
  A control that disappears between lookup and visibility in a readable
  app now answers invisible on both platforms (#392).

## 0.9.0 — 2026-12-13

9lives adds experimental native Android and iOS Simulator drivers, reports
which layer a failed mobile operation reached, and qualifies Playwright
1.66.0 with Chromium. Update the CLI and `@9l/playwright` together. Target
runs now require `9l.target/7`. The new agents use `9l.device/1`, while
the engine stays at `9l.engine/1` and receipts and run results stay at
version 2.

### Added

- After a successful CLI update, `9l update` suggests how to
  [refresh the SDK and native drivers](docs/install.md#upgrade-a-project)
  for platforms installed with the previous CLI. These steps remain opt-in.
- [Native driver CI](docs/device-protocol.md#native-driver-ci) exercises
  Android instrumentation and iOS XCTest on relevant pull requests and
  pushes to main. Nightly and manual runs add fault injection.
- `9l driver install android`, `ios` or `--all` builds and caches the
  [experimental device agents](docs/device-protocol.md#install-and-check-drivers).
  `9l driver list` checks installed files and `9l driver doctor` checks the
  host. The native SDK factories discover matching installations automatically.

- An opt-in [Android instrumentation agent](docs/device-protocol.md#android-instrumentation)
  uses the same device protocol on a disposable emulator. It checks both
  installed APK digests, targets exact resource IDs and reads checked state.
  Run `npm run smoke:android-agent` with an installed AVD to exercise it.
- An opt-in [9lives XCTest agent for iOS Simulator](docs/device-protocol.md).
  The SDK can now drive a transfer over a private device socket, check the
  receipt and probe failures without installing Appium. The runtime record
  includes the device protocol version and test bundle digest. Use the CLI
  and SDK from the same release. Older CLIs reject the new runtime fields.
- A failed operation on a native target now says which layer it stopped at.
  While the session is still up, the iOS and Android drivers ask the
  automation server and the device agent for their status, look the control
  up again, look for an element where it last was, and take one tree
  snapshot. The receipt keeps the answers as closed tokens in `targetLayers`
  with one classification: `automation`, `app-accessibility`, `test`, `app`
  or `unknown`. `9l run` and `9l result` print it under the job, and
  `failureSummary.tests[].layer` names it beside the failed step. The probes
  only read, share one 8-second bound, never repeat the operation and leave
  the test's outcome unchanged. On iOS this separates an agent that stopped
  answering from a control the app does not show: the pinned Appium reports
  both as `missing_test_id`. See
  [which layer failed](docs/targets.md#which-layer-failed) (#392).
- A project can commit its defaults in `.9lives/config.json`: the
  environment names its specs read (`passEnv`, used by `run`, `plan`,
  `diagnose`, `heal`, `prove`, `confirm` and `mcp`) and `run`'s workers and
  per-job timeout. Flags on the command line win and `--pass-env` adds
  names. The schema is closed and holds names only; an invalid file stops
  the command with a usage error. A run records the file's path and SHA-256
  as `projectSettings`, and `9l doctor` prints the effective values and
  where each came from (#383).
- The failure layer also covers an app that stopped running. Such an app takes
  the device agent's answers with it, so every operation ended as
  `operation_timeout` and nothing told it from a dead agent. An operation
  that runs out of its own time is now probed before its driver is released,
  and the drivers read the app's own process beside the automation
  (`appProcess`): a suspended process or a main thread that stayed in one
  call is `app`, also when the agent did not answer; a main thread that
  worked without a pause is `unknown`. On an iOS Simulator this is the
  host's `ps` and one second of `sample`; on Android only a suspended or
  ended process is read. A timed-out operation on a native target is
  therefore reported up to 8 seconds later than before (#392).
- `--allow-empty` for `9l plan` and `9l run` with `--changed-since`: a run
  that selects no spec ends with the new outcome `empty` and exit 0 instead
  of incomplete. The text result says `EMPTY`, the run page draws it
  neutral, and the JSON never says `passed`, because no test ran (#385).
- `appTree: 'flutter'` on `iosTargetDriver` and `androidTargetDriver`: when a
  control is absent from the OS accessibility tree, the driver reads the
  app's own semantics tree through its Dart VM service and looks for the
  same identifier, so a control the app has and the OS tree lost is
  `app-accessibility`, and one neither tree has is `app`. Debug and profile
  builds only; the tree is searched in memory and not kept. Checked with a
  debug Flutter build on iOS 18.6 and iOS 27.2 Simulators and an Android 15
  emulator by the opt-in `scripts/flutter-layer-smoke.cjs` (#392).
- A run whose failed tests mostly ran out of time while jobs ran at once
  says so: the text result adds `Load: N of M failed test(s) ran out of time
  while K jobs ran at once` with the advice to rerun them with `--workers 1`
  or `--isolation-check`, and the JSON result carries `parallelTimeouts`.
  Test, action and navigation timeouts and retrying assertions that ran out
  count; the verdict and exit code are unchanged (#381).

### Changed

- Updated the dashboard guides in the README and on the website, and
  refreshed the homepage (#388, #390).
- `9l run --changed-since` no longer counts a deleted spec as a skipped
  input: the plan and result list it under `notSelected`, and it does not
  make the run incomplete. A changed spec in which the Playwright config
  and its projects select no test, such as one a second config owns, ends
  with the receipt status `not_selected` instead of `error` when its own
  report shows no test found and nothing failing to load, so the verdict
  comes from the specs the config runs. Explicitly named specs, title and
  line filters that match nothing, and `--sdk` runs keep today's rule
  (#385).
- The shared target contract is `9l.target/7`, for the new `target_layer`
  frame. Update the CLI and `@9l/playwright` together: a target run that
  mixes this version with 0.8.6 or earlier (`9l.target/6`) is rejected when
  its evidence is validated after the run, so it ends incomplete, never
  green. Receipt, run result and run status stay version 2 and gain the
  optional `targetLayers` and `failureSummary.tests[].layer`.
- The iOS Simulator driver accepts unpacked apps up to 512 MiB so larger
  Flutter debug builds can run. Both build digests read files in 1 MiB
  chunks. Prebuilt WebDriverAgent products keep their 256 MiB limit (#392).
- iOS and Android sessions ask the device agent to answer each element
  lookup with the match's type (class) and rectangle
  (`shouldUseCompactResponses: false`). The drivers use them only to find
  where a control last was; neither is kept or sent anywhere.
- Run pages link a failed test's kept attachments. `9l dashboard` serves a
  copy `--keep-attachments` made as a download below the run's address,
  only while the receipt lists it and its size and SHA-256 still match.
  A page from `--view` links it relatively when written inside the receipt
  directory or a directory containing it (#387).

### Compatibility

- Playwright 1.66.0 is the workspace default. `9l doctor` recognizes its
  Chromium builds, and `9l heal` can capture the target of a repaired
  pointer action. CI also checks earlier versions through 1.65.2.

### Fixed

- Android qualification checks the live diagnostic record after a blocked
  tap times out. The transfer fixture allows the full native reset timeout
  for the app to regain input focus. Both Android drivers' wrong-amount
  cases wait for confirmation and compare the final receipt once. The native
  Android and iOS checks report validated probe details on failure.
- Native Android diagnostics can discard an incomplete accessibility tree
  and read the same window once more within the original time and node
  limits. A confirmed mismatch no longer needs a concurrent adb process check.
- After observing a hidden or absent control, `isVisible({timeoutMs})`
  leaves time to return `false` and keep the session open. A failed or
  stalled read still stops the session.
- The native Android driver isolates concurrent listeners and rechecks
  focus before filling a field. XCTest rejects ambiguous placeholder
  values before typing. The iOS driver checks whether the server group
  exited when macOS denies a cleanup signal.
- The SDK package check covers the Flutter semantics module. Failure
  probes bound the evidence they keep and wait for Flutter port
  forwarding to close during cleanup.
- iOS startup timeouts now keep the active phase in the receipt. The native
  smoke test allows up to ten minutes for a cold Simulator to start, install
  the app and open a session. The SDK default remains five minutes. Native
  iOS distinguishes XCTest connection, app launch and viewport failures.
  XCTest can use the remaining startup time to connect. Each device
  request still has a five-minute limit.
  Extended CI runs start at most two Simulators per Mac.
- The iOS transfer smoke uses `toHaveText` with `{poll: false}` to check
  the synchronous receipt once and keep the agent available for diagnosis.
  Native probe reads share the existing eight-second deadline. The macOS
  process check gets five seconds to leave time to report the agent's
  observations. When the live agent confirms an iOS mismatch, the driver
  returns the evidence
  without waiting for a macOS process sample. The native smoke checks
  report the probe count if a receipt is missing evidence.
- The native iOS driver can confirm a stopped app directly on the Mac
  when the Simulator's job list is slow. It checks the current process
  state and the executable path for the verified installation together.
- A run page no longer names an attachment file the project's next run
  deleted or rewrote as if it were still the run's own: it says the
  attachment was not kept and to rerun with `--keep-attachments` (#387).
- An owned Android emulator boots from macOS's default temporary directory.
  The emulator's console socket path there was 103 bytes, which Node binds
  but the emulator cannot connect to, so `open()` failed every time with
  `open_failed_emulator_boot`. The engine now gives an Android worker a
  short socket directory it owns and removes (under `/tmp` when the
  temporary path is long), the driver refuses console paths over 102 bytes,
  and a failed open keeps the driver's specific reason, such as
  `emulator_exited_before_console` or `scratch_path_too_long`, as the
  error's cause (#389).
- A test keeps the title Playwright reports in the receipt's test list,
  JUnit and the run page. Titles were redacted like process output, so
  `no token: 401` became `no token: [REDACTED]` there but not in the
  receipt's `failures` or the terminal, and the JUnit report could not be
  joined with Playwright's by name. Every output now uses one rule: control
  characters removed, one line, at most 512 bytes, and only a URL's
  password hidden. JUnit still pairs a failure with its test in receipts
  written by earlier versions (#391).

## 0.8.6 — 2026-12-08

9lives adds local HTML run reports and a dashboard, and qualifies Playwright
1.65.2. Update the CLI and `@9l/playwright` together. The engine protocol
stays at `9l.engine/1`, and the receipt and run result contracts keep their
versions.

### Added

- Run pages in the dashboard and static HTML export link directly to failed
  tests, jobs, and attempts. The dashboard index links to failure navigation
  for runs that did not pass (#377).
- `9l dashboard` serves an optional read-only index of local runs with live
  progress and receipt-backed detail pages. It binds to loopback and runs
  until interrupted (#376).
- `9l run --view FILE` and `9l result <run-id> --view FILE` write one
  self-contained HTML page of a run: the outcome, a timeline with one bar
  per attempt, every planned job with its tests, failed tests and notes, the
  skipped inputs and the progress events. A planned job without a receipt
  is called out and an incomplete result is never drawn as passed.
  The page has no script and loads nothing; its text is redacted again and
  escaped, and the file is written with mode 0600. It is a view of the
  saved files, not evidence and not a contract (#375).

### Fixed

- `9l assess` no longer credits an assertion on the right of `||=`, `&&=` or
  `??=` as one that always runs. That side runs only for some values of the
  left, so when it holds a call, `new`, tagged template, `await` or `yield`
  the test now gets `analysis-limit/conditional-flow`, as it does for `||`,
  `&&` and `??`. `n ||= 1` and other assignments between reads and literals
  are no limit. Policy is `assessment-source-v23`; the analyzer helper
  version stays 20 (#357, #374).
- Give the parallel live-output regression test more time to finish draining
  output on slow hosted runners (#373).
- Stabilize the live-output receipt comparison when Windows records
  successful process job cleanup in only one of the two runs.

### Compatibility and documentation

- Qualify Playwright 1.65.2 in CI, including `9l doctor`, Chromium execution,
  and packed SDK consumption. The workspace and install examples pin 1.65.1
  (#378).
- Document MCP execution approval and automate release version updates in the
  install and compatibility documentation (#369, #370, #371).

## 0.8.5 — 2026-12-05

9lives adds MCP execution approval, browser origin controls and confirmation
against two environments. Update the CLI and `@9l/playwright` together. The
engine protocol stays at `9l.engine/1`. SDK receipts can include optional
`browserOrigins` summaries, and MCP execution results can include approval
and environment metadata.

### Added

- Use `9l mcp --execution-approval=elicit` to require client consent before
  `run_test`, `heal_test` or `confirm_finding` launches a worker. Approval binds
  the resolved inputs and refuses launch when those inputs change. Existing
  MCP startup keeps its legacy behavior (#111, #367).
- SDK browser receipts summarize observed HTTP, HTTPS and WebSocket origins.
  Use `--allow-origin` with SDK runs, proofs or MCP startup to enforce an
  origin allowlist in SDK-owned Chromium contexts, including redirects
  (#115, #367).
- Use `9l mcp --allow-env NAME` to permit a per-call environment value.
  `--pass-env` also supplies an ambient default. Tool results report the
  forwarded names (#135, #367).
- CLI and MCP confirmation can run the same spec against two environment
  variants. Saved variant receipts omit observed origins and worker
  diagnostics (#136, #367).
- Document the runner's trust boundaries, verified controls and coverage
  limits in the [security threat model](docs/security-threat-model.md)
  (#113, #367).

## 0.8.4 — 2026-12-04

9lives adds target evidence for locator repairs and can withhold a repair
when two passing candidates select different records. Update the CLI and
`@9l/playwright` together. The engine protocol stays at `9l.engine/1`.
Healing results add optional review and competition fields.

### Added

- Native Playwright healing shows the candidate source diff and the observed
  target, linked to the isolated verification attempt. Opt in to a local
  pointer geometry diagram with `--review-trace` (#77, #365).
- Use `--check-competition` on an audited, resettable fixture to check one
  additional locator repair. If both candidates pass and select different
  controls with stable keys, healing leaves the source untouched. CLI and
  MCP report the result (#78, #365).
- `9l prove --wrong-target` and MCP `prove_wrong_target` use a bundled
  Chromium fixture to check whether an assertion catches a click on the
  wrong record (#79, #365).
- The shell installer accepts an exact stable release pin. The repository
  also includes a PowerShell installer and the source for a version-pinned,
  checksum-verified npm launcher (#101, #365).

### Fixed

- JUnit reports preserve SDK per-test durations (#363, #364).

### Validation

- Chromium fixtures exercise reordered or repeated controls, failed
  assertions, zero-test runs, timeouts, and cancellation before a repair
  can change source or be saved (#80, #365).

## 0.8.3 — 2026-12-02

This release includes the changes listed under the unpublished 0.8.2 tag
below. Update the CLI and `@9l/playwright` together. The scratch cleanup fix
adds no contract changes beyond those listed for 0.8.2.

### Fixed

- On macOS and Linux, startup cleanup and `9l gc` skip scratch directories
  until the allocator has written the owner marker. Concurrent
  cleanup can no longer make a new goal fail with `goal transport unavailable`
  by taking its socket directory lease before the allocator does.

## 0.8.2 — 2026-12-02

9lives adds assessment baselines, changed-spec runs, authored partial outcomes
and advisory isolation checks. Update the CLI and `@9l/playwright` together.
The engine (`9l.engine/1`), target (`9l.target/6`) and version 2 receipt,
run result and run status contracts retain their versions. Receipt job status
adds `partial`, and the new diagnostic fields are optional. Assessment keeps
report version 3 and suite version 1 and uses policy `assessment-source-v22`.
Opt-in version 3 provenance snapshots require a reader that supports v3.

### Added

- Assessment attributes assertions in supported imported helpers and page
  objects to the originating file and the test's call site. It also reports
  definite assertion-free early returns and breaks as `vacuous-path`
  findings (#4, #40).
- `9l assess --write-baseline` saves finding fingerprints. `--baseline`
  classifies new, known and resolved findings, `--since` filters by changed
  origin lines, and `--fail-on-new` makes new findings fail the command (#44).
- Repeatable `9l provenance --include` binds workspace-relative files outside
  the primary spec to an opt-in v3 snapshot. The runner continues to read v1
  and v2 snapshots (#22).
- `--changed-since` selects changed spec files by literal path in `9l plan`
  and `9l run`. `9l run --events ndjson` emits sanitized progress, and
  goal runs persist the provider egress diagnostic (#27, #359).
- A passing Playwright attempt marked `9l-partial` produces a partial job
  and an incomplete run (exit 3). SDK runs need `--failure-details` to
  detect the annotation. JUnit retains per-test outcomes and timings
  (#39, #359).
- Startup cleanup and `9l gc` reclaim eligible scratch data and finalize
  interrupted run records. Failure screenshots can expire while their
  receipt metadata stays available (#47).
- `9l run --isolation-check` compares grouped and solo Playwright outcomes
  and records differences without changing the grouped verdict (#48).
- CLI and MCP native healing results include bounded, redacted attempt
  history and identify the accepted attempt when verification succeeds (#76).

### Fixed

- Run results now report how `--pass-env` names were handled. They list
  forwarded and unset names, service credentials withheld from workers, and
  names overridden by job, service, or runner settings. The diagnostic is
  available in text and JSON for `9l run`, `9l result`, and `9l run --repeat`.
  It appears under `result.passEnv` in `9l status --format json` after the run
  finishes, and in the MCP tool results for `run_test`, `heal_test`, and
  `confirm_finding`. The lists are bounded and contain only names. The
  optional field leaves the run outcome and contract versions unchanged
  (#135). [Controlled environment](docs/cli.md)
- `9l assess` now credits outcome mappings across successfully assessed files
  in a suite. Enabled tests that reference the same requirement can cover
  each other's missing outcomes. Remaining suite gaps use `unmapped-in-suite`
  and count once per requirement and outcome. Single-file assessment keeps
  its file-scoped checks (#20).
- Android: `app.reset()` on an owned emulator no longer passes when the app
  did not come back. It now requires `am start -W` to report the relaunch and
  waits, within its bound, until the input dispatcher focuses the app's
  window. Otherwise it fails as `relaunch_failed`, or as
  `relaunch_focus_other`, `relaunch_focus_none` or `relaunch_focus_unknown`
  for what the dispatcher last showed. On a slow emulator a relaunch that
  never happened, or a window that was drawn but never focused, let reset
  pass while the app was not in front or every later tap went nowhere,
  though the driver reported the taps done; the test then failed at a later
  assertion for the wrong reason (#276, #244).
- `9l run` and `9l result` no longer print a `note … — serial` line for
  every test of a serial block: Playwright 1.64 and later annotate those
  tests with `serial`, which is now treated as built-in like `skip`, `fixme`,
  `fail` and `slow`. The receipt also keeps the tests' own annotations first
  within its 100 per job, so a large serial suite's built-in annotations no
  longer push out a test's note that it returned early. A receipt whose
  annotations were cut at 100 now says so with the optional
  `annotationsTruncated` field, additive in receipt version 2; when the
  tests' own annotations alone fill such a list, the summary says that more
  may have been left out (#39).
- `9l assess` no longer reports `analysis-limit/conditional-flow` for flow
  that cannot skip an assertion: a `try` with only a `finally` (unless that
  block holds a `return`, `break`, `continue` or `throw`), and a `?:`, `&&`,
  `||` or `??` whose side that may be skipped holds no call, `new`, tagged
  template, `await` or `yield`, such as `days.find((d) => d !== a && d > 0)`.
  A `try` with a `catch`, `cond && expect(x).toBe(1)` and
  `x ?? await helper()` remain limits. An analysis limit found inside an
  inlined same-file helper now carries the test's call site as `site` (`via`
  in text output), as assertions and waits do (#141).
- Android qualification records app-handled taps and the stopping point for
  each case. CI also fixes a hanging test and a Chromium install failure
  (#341, #353).

### Documentation and demos

- The README demonstrates a Playwright run that exits green after skipping a
  required assertion. The project site features The Great Little Hunt, which
  adds timed rooms, moving targets and a public leaderboard
  (#348, #349, #350, #352).

## 0.8.0 — 2026-11-27

9lives adds optional, experimental Jev assistance for explaining failures, repairing renamed
Playwright locators and choosing the next action in a test goal. Ordinary
Playwright runs remain provider-free. Update the CLI and `@9l/playwright`
together. The engine (`9l.engine/1`), target (`9l.target/6`), and version 2
receipt, run result and run status contracts keep their versions. The new JSON
fields are optional.

### Diagnose a failure

Run `9l diagnose <spec>` to run one spec and report the failure class,
locator and evidence references from the receipt. Add `--jev` to use one
bounded request with fresh evidence and classify what to investigate. A
supported assertion mismatch can be routed to application investigation
locally with `--jev`. Diagnosis keeps the original result and exit code
and writes a separate `diagnosis.json` beside the receipts. [Jev guide](docs/jev.md#diagnose-a-failed-step)

- Playwright assertion evidence includes the matcher, value kind and
  mismatch for supported text, equality, count and visibility assertions.
  Jev can receive expected and observed booleans, visibility states and
  counts. Arbitrary assertion text and scalar numbers stay local. Assertion
  failures are ineligible for repair. (#344)
- Playwright attachments now survive when the project path is a symlink, such
  as macOS temporary directories. The runner still rejects traversal and
  symlink escapes. This restores snapshots used by diagnosis and healing.
  (#266)
- `9l doctor --jev` checks local configuration and credential presence,
  without contacting TypeSafe. Each Jev feature is opt-in and uses bounded,
  attempt-specific evidence. The key stays in the runner and screenshots
  default to off. (#179)

### Repair a renamed locator

`9l heal <spec> --jev` can compare a failed `getByRole` or `getByLabel` name
against observed controls when offline healing cannot pick a replacement.
Jev can use the label of the next field the test fills to identify the
intended form. The runner changes only the locator name literal and replays
the original assertions in isolation. It saves a verified candidate as
`<spec>.healed`. Pass `--yes` to apply it after verification. Missing or
ambiguous candidates can leave the test unresolved. (#266, #343)
[Grounded locator repair](docs/jev.md#grounded-locator-repair)

### Use Jev for a goal and see its cost

- `9l run <spec> --sdk --goal-provider jev` chooses among observed controls
  and bounded actions. The engine retains its limits and stop policies.
  Playwright assertions still decide whether the test passes. Goal decisions
  record the provider request count and model when available. OpenAI and Anthropic can also report these fields.
  An absent count means the runner could not determine it. (#266, #342)
- Jev-enabled runs, diagnoses and repairs report requests, input and
  output tokens, estimated Jev cost and input-rate comparisons. The JSON
  field is `jevUsage`. Saved results, repeated runs and the qualification
  harness carry the totals. Comparisons cover GPT-6 Luna, Gemini 3.1
  Flash-Lite, GPT-6 Sol and Claude Opus 5.5 at standard uncached input rates
  for the same reported input count. They exclude baseline output and
  discounts and represent pricing estimates for equal token volume. (#346)
  [Usage and pricing details](docs/jev.md#token-usage-and-estimated-savings)

### Playwright compatibility and examples

- The workspace now pins Playwright **1.65.1**. Chromium qualification and
  setup diagnostics cover 1.65.0 and 1.65.1 alongside the earlier versions
  in the matrix. The SDK's minimum stays 1.61.1. (#339)
  [Compatibility matrix](docs/compatibility.md)
- The copy-paste agent prompts cover installing 9lives, assessing existing
  tests and running common workflows. (#338) [Agent prompts](docs/agent-prompts.md)
- Try the local checkout and picture-hunt demo with `npm run demo:jev`.
  It defaults to offline mode. The public picture hunt replays recorded
  synthetic test runs without making live requests. (#179)
  [Demo guide](demo/jev/README.md)

### What the held-out run verified

The local build of `529ac36` passed deterministic validation on all 16
frozen synthetic Chromium cases. With `jev-1.14.0`, one attempt per case
and screenshots off, the live run produced usable evidence for all 16 cases
and zero false passes. Three of four repairable locators were recovered,
and the removed target was correctly left unrepaired. The nested-name
case was missed. Six of eight diagnoses and two of three goal statuses
matched their labels. All three independent test verdicts matched.

All 20 Jev requests reported usage, totaling 16,233 input and 1,910 output
tokens.
The tracker estimated $0.00068 for Jev and input-rate savings of $0.0318
against GPT-6 Sol and $0.0643 against Claude Opus 5.5. The results describe
this synthetic run. [Corpus and scoring](testdata/jev-corpus/README.md)

## 0.7.3 — 2026-11-26

A patch on the 0.7.x line. iOS gains keyboard handling and answering system
alerts, target controls gain `toHaveError`, and Android can attach an opt-in
failure screenshot and view tree. `9l assess --screens` checks target tests'
test IDs against saved `9l inspect` screens (policy `assessment-source-v18`),
and `9l run --repeat` measures a job's pass rate without retrying a run. The
new `answer-alert` action and `assert-error` assertion make the shared target
contract `9l.target/6`; receipt, run result and run status stay version 2.
Update the CLI and `@9l/playwright` together: a target run that mixes 0.7.2
or earlier (`9l.target/5`) with 0.7.3 is rejected when its evidence is
validated after the run, so it ends incomplete, never green.

### Added

- Android failure capture (experimental, opt-in). With
  `androidTargetDriver({..., diagnostics: {failureCapture: true}})` a test
  that failed attaches, once and before the driver closes, a PNG of the
  target display (`9l.failure-screenshot`, at most 8 MiB) and the
  UiAutomator2 view hierarchy (`9l.failure-view-tree`, at most 2 MiB),
  within at most 10 seconds and half the test's timeout. It is taken only in
  a run that keeps it, `9l run --sdk --failure-details --keep-attachments`
  on an `android:` target, which the engine signals to the worker per
  attempt; otherwise nothing is read from the device. An attached phone also
  needs `onPhone: true`. A part that fails, times out or is too large is
  skipped and never changes the outcome; passed, skipped and interrupted
  tests read nothing. Both files are screen content and can hold personal
  data. They are the only files ever copied out of a native target's
  private Playwright output; a trace, error context or video there is still
  deleted with it. The view tree is redacted like other text; the receipt
  only references them. The names `9l.failure-screenshot` and
  `9l.failure-view-tree` are now reserved: the engine reporter rejects them
  on a web target, on a test that did not fail, twice or as inline bodies.
  The `failure-capture` emulator case qualified in three of three runs on
  the documented API 35 emulator; an attached phone is not qualified. The
  web keeps using Playwright's `screenshot: 'only-on-failure'`; iOS is
  unchanged (#271).
- iOS keyboard and system alerts (experimental). `fill(value, {submit: true})`
  presses Return in the field, `toHaveKeyboard()` reads the keyboard, and
  `hideKeyboard()` closes a keyboard that has a hide key (iPad); an iPhone
  keyboard that stays up fails as `keyboard_not_hidden` instead of being
  closed through a control of the app. The new `app.answerAlert(button)`
  answers the system alert in front of the app (a permission request, a
  save-password sheet) with the button named exactly as shown, once; nothing
  is dismissed automatically and the button text is not recorded. Qualified
  on the iOS 18.6 iPhone 16 Simulator with the `login`, `login-covered` and
  `login-hide` smoke cases; the save-password sheet itself was not
  reproduced (#292).
- `9l assess --screens <file|glob>` (and `screens` on the MCP `assess_test`
  tool) checks the literal test IDs target tests pass to `app.getByTestId`
  against saved `9l inspect` results: an ID no screen holds is
  `screen-test-id/unobserved-test-id` (informational), one a screen holds on
  several elements `screen-test-id/repeated-test-id` (suspected). The report
  names each screen by path and SHA-256. `9l inspect` JSON gains `testIds`,
  the count of every test ID on the window, interactive or not. Policy
  `assessment-source-v18`, analyzer helper version 15 (#316).
- `9l run --repeat <n> --deadline <d> [--label <name>]` measures how often a
  job passes: n complete runs one after another, each with its own run ID
  and receipts, and an aggregate with the pass rate, each member's outcome
  and failure category, and a category histogram built from failure-summary
  metadata. Repeats never retry: `--attempts` above 1 is refused and
  Playwright runs with `--retries 0` unless `--retries` is given. The
  aggregate is `passed` only when every member ran and passed. It is a new
  machine-readable output, `runRepeat` version 1, with a published schema
  (#214).
- `toHaveError(text, timeoutMs?)` on a target control asserts the
  validation error it reports, exactly: on Android the field's
  accessibility error (Flutter's `errorText`, `TextView.setError`), which
  UiAutomator2 exposes as the hierarchy's `error` attribute, and on the web
  the text of the element an invalid control's `aria-errormessage` names,
  or its constraint-validation message. The driver compares; only pass or
  fail is kept, never the text. iOS has no such read and fails it as
  `unsupported_state`. A new `assert-error` assertion in `9l.target/6`
  (#270).

### Fixed

- Android `hideKeyboard()` on a keyboard that stayed up could report
  `deadline` instead of `keyboard_not_hidden` when a wait between its reads
  overran the bound on a loaded host. It now reads again only while a wait
  and a read still fit, and a wait that overruns ends on the last reading.
- `9l assess` gave each spec's analysis 10 s, which a loaded machine could
  exceed, failing a healthy spec with `timeout`. One spec now gets 30 s and
  each file of a suite 20 s, before a timed-out suite file is retried alone.
  The analyzer only parses source; nothing else changes.
- An iOS tap on a control under the keyboard or a system alert landed on the
  keyboard or the alert and was reported done. A control WebDriverAgent
  reports as not hittable is now checked for those covers and the tap is
  refused before any click as `covered_by_keyboard` or
  `covered_by_system_alert`; other taps are unchanged.

### Changed

- The shared target contract is `9l.target/6`, for the new `answer-alert`
  action and `assert-error` assertion. Update the CLI and `@9l/playwright`
  together.

## 0.7.2 — 2026-11-26

A patch on the 0.7.x line with testability checks for native screens and
biometric sign-in on the iOS Simulator. `9l inspect --android` and `--ios`
rank the controls on a device screen by the test ID the driver would find
them with, and `9l mcp` offers the same as `inspect_screen` for coding
agents. `9l assess` reports native locators tied to on-screen copy or
position (policy `assessment-source-v17`). An owned iOS Simulator can sign in
with Face ID or Touch ID through the new portable `app.biometric()`. The new
`biometric` action makes the shared target contract `9l.target/5`; receipt,
run result and run status stay version 2. Update the CLI and `@9l/playwright`
together: a run that mixes 0.7.1 or earlier (`9l.target/4`) with 0.7.2 is
rejected when its evidence is validated after the run, so it ends
incomplete, never green.

### Added

- `9l inspect --android` reports which controls on an attached Android
  device's screen have a unique test ID, which share one (and so fail
  `getByTestId` as ambiguous), which are reachable only by their copy (with
  the `controls` alias that would reach them) and which only by coordinates,
  with a testability score. It reads the active window with one
  `uiautomator dump` over adb and changes nothing on the device. Checked
  against a Flutter app on a local API 35 emulator.
- `9l inspect --ios` ranks the controls of the app in front on a booted iOS
  Simulator by the accessibility identifiers the iOS driver matches
  (experimental). It reads one WebDriverAgent page source through a private
  Appium session that names no app, so the app is not launched, reset or
  terminated; WebDriverAgent stays installed on the simulator. Checked on
  the iOS 18.6 iPhone 16 Simulator of the qualified host.
- `9l mcp` gains `inspect_screen` (`platform: "android"` or `"ios"`), the
  same screen ranking for coding agents, with optional `serial`, `package`,
  `udid`, `format` and `timeout`. It taps and types nothing.
- `9l assess` reports native locators tied to on-screen copy or position as
  `fragile-selector` (suspected). A target test's `app.getByTestId(name)`
  that resolves through an Android `controls` alias is `copy-alias` (exact
  text, description or hint), `partial-copy-alias` (a description suffix or
  substring) or `data-alias` (copy containing a number, such as a count,
  date or position), whether the alias is declared in the spec or in the
  fixture module it imports `test` from. `app.tapAt` with a literal `x` or
  `y` is `literal-coordinates`; a point computed from a control's `bounds()`
  is not reported. Findings are advisory and change no verdict. Policy
  `assessment-source-v17`, analyzer helper version 14; report version 3 and
  suite version 1 are unchanged.
- Biometric sign-in on an owned iOS Simulator (experimental). An iOS driver
  that declares `biometrics: {enrolled: boolean}` sets the simulator's
  Face ID / Touch ID enrollment and, when enrolled, allows Face ID for the
  app under test before it is launched and again after `reset()`.
  `app.biometric('match' | 'nomatch')` then presents the enrolled face or
  finger, or one that is not enrolled, at the system prompt. It is
  recorded as an executed action; the sign-in still needs an assertion.
  Qualified on the iOS 18.6 iPhone 16 Simulator of the iOS host with the
  `biometric`, `biometric-nomatch` and `biometric-unenrolled` smoke cases.
- `app.biometric()` is portable: on an owned Android emulator with declared
  biometrics it touches enrolled finger 1 or unenrolled finger 2, as
  `fingerprint()` does; elsewhere, including the web, it fails as
  `unsupported_operation`.

### Changed

- The shared target contract is `9l.target/5`, for the new `biometric`
  action. Update the CLI and `@9l/playwright` together: a run that mixes
  `9l.target/4` with `9l.target/5` is rejected when its evidence is
  validated, so it ends incomplete, never green.

## 0.7.1 — 2026-11-23

A patch on the 0.7.0 line from running a real Flutter app on the Android
target. Target controls gain `text()` to read a value from the screen,
`hideKeyboard()` on an owned emulator no longer sends Back to the app, and
`9l assess` credits target tests whose fixture is imported from a local
module. The shared target contract is `9l.target/4`; receipt, run result and
run status stay version 2. Update the CLI and `@9l/playwright` together: a
run that mixes 0.7.0 (`9l.target/3`) with 0.7.1 is rejected when its evidence
is validated after the run, with the upgrade message, so it ends incomplete,
never green.

### Added

- Target controls gain `text({timeoutMs}?)`, which returns the text a user
  reads in a control, for a value a later step needs, such as an activation
  code the app shows. It waits for the control to be shown, like an action
  (absent or hidden is `missing_test_id`, ambiguity fails), answers at most
  4 KiB, and is recorded as the executed action `query-text`, never as an
  assertion. On the web it reads a field's current value, a select's chosen
  option or visible text, and refuses a password field; `toHaveText` is
  unchanged. Qualified on the web and the documented Android emulator; the
  iOS driver supports it through its existing text read, not yet run on a
  Simulator. 9lives never records the text, but a spec that prints it, as a
  failed `expect(text).toBe(...)` does, makes it part of
  `--failure-details`.

### Fixed

- Android: on an owned emulator, `hideKeyboard()` after `fill` no longer
  sends Back to the app. The emulator runs Appium's empty input method, which
  draws no window; with a field focused Android reports it as shown, so the
  driver pressed Back, which nothing consumed, and the app left the screen.
  That input method now reads as hidden: `hideKeyboard()` sends nothing and
  `toHaveKeyboard(false)` holds. Phones keep their own keyboard and are
  unchanged. Qualified on the documented API 35 emulators; the renamed API 36
  field is read too.
- `9l assess` recognizes target tests whose `test` is imported from a
  relative fixture module that declares it with `createTargetTest`, as
  `import {test} from './fixtures'`. It reads that module, credits the spec's
  target assertions, and names the module and its SHA-256 in the report.
  Before, such a spec's tests were an unrecognized import unless the fixture
  was declared in the spec itself. The credit holds only while the spec loads
  no other local code and the fixture module loads none and exports its
  fixture only as `test`, since local code could replace `app`.

## 0.7.0 — 2026-11-22

The first stable release of the 0.7.0 line. It becomes GitHub's Latest
release and npm `latest`, so installers and `9l update` select it. It
includes the experimental iOS Simulator target first released in
0.7.0-beta.1, and adds JUnit reports from validated receipts, a live view of
test output, experimental engine-observed HTTP postconditions (`--verify`)
and an assessment-first start. Receipts gain additive fields (`tests`,
`testsTruncated`, `verifications`, `verificationSha256`, and `phase` with new
`mismatch` reasons in iOS `targetSetup`); the receipt version stays 2 and the
target contract stays `9l.target/3`. Update the CLI and `@9l/playwright`
together: an older CLI rejects the new iOS setup fields and reasons as invalid
evidence, and a 0.6.x CLI rejects `ios:` targets.

### iOS Simulator (experimental)

- `open` accepts real app version and build numbers, such as
  `CFBundleVersion` 1234 or `2026.11.0`: up to four period-separated integers
  of at most ten digits (#294).
- An app that embeds frameworks or dylibs installs: the installed tree is
  compared with the verified copy by names and bytes, because the Simulator
  installer rewrites file modes. Both digests come from one read of each
  file. Declared `appSHA256` values are unchanged (#293).
- A failed `open` names its phase in the receipt's `targetSetup`, and a
  rejected app reads as `mismatch` with a closed reason: `build-installed`,
  `build-tree`, `build-platform` or `runtime-metadata`. A refused
  WebDriverAgent tree is a `wda` failure, not a rejected app. Before this,
  every open failure read `unknown`/`device-state-unknown` (#289).
- Removing a Simulator left by a stopped worker has one two-minute budget for
  every record and stops waiting for a `simctl` that does not return, so a
  stuck CoreSimulator can no longer hold an attempt past its timeout,
  deadline or interrupt. An unremoved device still fails the attempt (#291).
- `npm run smoke:ios` and the Android smokes say that they need a branch
  before any slow setup, instead of failing later on a detached checkout
  such as a release tag (#290).

### Added

- Experimental: `9l run <one spec> --verify <checks.json>` adds
  engine-observed HTTP postconditions, a first slice of independent
  behavioral verification. After the test process tree has stopped, the
  `9l` process probes the `GET` or `HEAD` checks declared in a closed,
  versioned checks file outside the spec (exact status, and optionally an
  exact JSON value at a JSON Pointer, polled for at most `withinMs`) and
  records each in the receipt's additive `verifications` as `verified`,
  `contradicted`, `unreachable` or `not_run`, with `observedBy: engine`.
  Nothing about the checks reaches the test process, redirects are not
  followed, and no URL, header, expected value or response body is
  persisted. A test that reported itself passed is `failed` (exit 1, stop
  `verification_contradicted`) when a check is contradicted, and incomplete
  (exit 3) when a check could not be completed or the checks file's digest
  changed during the attempt; a failing test stays failed.
  `verifiedAssertions` counts the verified checks and `assertionCoverage`
  stays `unknown`. Text output, `9l result` and `--junit` name each check.
  The run must plan exactly one job, and a malformed checks file exits 2
  before anything runs. It covers only state reachable over HTTP, not UI-only
  or native app state, state removed by teardown, requirement coverage or
  whether the checks themselves are right. Without `--verify` nothing
  changes; with it, `outcome` `failed` no longer implies a failed test. See
  [docs/verify.md](docs/verify.md).
- `9l run --junit <file>` writes a JUnit XML report of the run for CI
  dashboards, and `9l result <run-id> --junit <file>` rebuilds it from a
  stored run (#272). Failed tests are `<failure>`, skipped tests
  `<skipped>`, and everything that leaves a result unproven is `<error>`:
  setup- and environment-classed failures, a goal that did not complete, an
  attempt that did not validate or was canceled or timed out, and skipped
  inputs. An incomplete run always contains an `<error>` and an attempt
  without validated evidence shows no passing testcase. A bad path exits 2
  before any test process starts; a report that cannot be written after the
  run turns exit 0 into 3 and never changes a non-zero exit code. See
  [docs/cli.md](docs/cli.md).
- Validated receipts list each test's terminal outcome in `tests` (at most
  2000, with `testsTruncated`): status, failure class, and for plain
  Playwright runs the title and duration. With `--sdk` an entry is the
  test's digest and outcome, without a duration; titles are added only with
  `--failure-details`. The field is additive, so the receipt version stays
  2.
- `9l run --show-output` streams each test process's stdout and stderr,
  such as a spec's `console.log`, to 9l's stderr while it runs, with or
  without `--sdk` (#269). Lines are prefixed with job and stream, stripped
  of terminal escapes and redacted best effort; `--format json` stdout is
  unchanged. It is off by default, also in CI, and is never persisted:
  receipts, logs, events, run results and MCP responses are the same with
  and without it. A slow or failing stderr drops output with a marker and
  never changes a result. Treat the stream as private. With `--sdk`, a
  spec's `console.log` needs a terminal reporter:
  `9l run <spec> --sdk --reporter list --show-output`. See
  [docs/cli.md](docs/cli.md).

### Changed

- `9l doctor` ends by suggesting `9l assess` on your specs, which needs no
  app or browser, then one `9l run`, instead of `9l scan`. The quickstart
  gains a step that reviews specs with `9l assess` before running one.
- `9l assess` text output shows only the dimensions it could judge on each
  test line. A test whose five dimensions were all `unknown`, the usual case
  without a requirements contract, used to print them all; it now prints its
  location alone. JSON output is unchanged.

### Fixed

- `9l run` with more than one job gives each Playwright job its own output
  directory, `test-results/9l-<job id>` in the job's project. The jobs used
  to share the project's `outputDir`, which every Playwright process clears
  when it starts, so a job starting later deleted the traces of one still
  running: a passing test failed in teardown with `ENOENT`, passed on its
  retry and was counted in `flakyTests`, or failed outright with
  `retries: 0`. A run of one job keeps the project's own `outputDir`.
  Android and iOS jobs already had a private directory. Collect traces from
  `test-results/` as before, or use `--keep-attachments`
  ([#268](https://github.com/Quality-Max/9lives-runner/issues/268)).
- A spec that fails to load now names the error in the receipt and in the
  text output, for example `Error: Cannot find module '@acme/helpers'`.
  `9l run` used to say only that Playwright reported an error before finding
  any test, and the cause had to be found in the attempt's `stdout.log`. Only
  the first line is kept, without the require stack or source frames,
  redacted and at most 300 bytes, as for a test runner that printed no
  report. Runs with `--sdk` are unchanged: the engine protocol carries no
  error text.
- The text output of a failed assertion shows the `Received:` line. It
  stopped after three lines, which for a matcher are the error, the locator
  and the expected value.

## 0.7.0-beta.1 — 2026-11-20

The first beta of the 0.7.0 line adds an experimental iOS Simulator target.
It is a prerelease: GitHub's Latest release and npm `latest` stay at 0.6.1,
and installers and `9l update` keep selecting 0.6.1. Web and Android drivers
are unchanged; the engine's new timing rule below applies to every target.
Receipts gain `iosRuntimes` and `targetCleanup`; both are
additive, so the receipt version is unchanged, and the target contract stays
`9l.target/3`. Update the CLI and `@9l/playwright` together for iOS: a 0.6.1
CLI rejects `ios:` targets and the SDK's iOS runtime evidence.

### iOS Simulator (experimental)

- `9l run --sdk --target ios:<alias>` with `@9l/playwright/ios`
  (`iosTargetDriver`, `iosAppDigest`). Each test gets its own new Simulator
  and a pinned Appium 3.8.0 and XCUITest driver 10.43.1 session. Tap, fill,
  visibility, text and `enabled` work through exact accessibility
  identifiers; a label never stands in for an identifier. The unpacked
  Simulator `.app` must match its declared digest before and after install.
- Receipts carry closed `iosRuntimes` metadata (build, runtime, device type,
  OS, architecture, Xcode, pinned tool versions, viewport), bound to the test
  and attempt. Missing, stale or cross-platform metadata cannot pass.
- Sessions are headless, and the pinned driver closes a Simulator window that
  is already open when a test starts. WebDriverAgent can run from products
  built beforehand (`wdaProducts`) and listens on `127.0.0.1` only.
- Qualified only from a source checkout on one Mac: Apple silicon, macOS
  26.6.2, Xcode 27.2 and an iOS 18.6 iPhone 16 Simulator, where all twelve
  cases of `npm run smoke:ios` qualified. Setup needs full Xcode, the pinned
  tools in `tools/ios` and `scripts/build-ios-wda.cjs` from this repository;
  installing the package does not provide them.
- GitHub-hosted macOS runners are unqualified. A new Simulator needed 180 to
  263 seconds there before it could be used, so `open` reached its
  300-second bound before a session existed. See
  [the iOS guide](docs/ios-driver.md).

### Engine

- When an iOS worker is canceled, reaches its attempt timeout or is killed
  before its teardown runs, the engine removes the Simulator it had created.
  It acts only on the record the driver wrote for that device, and a fresh
  inventory decides the result, listed in the receipt as `targetCleanup`
  (`removed`, `absent` or `unconfirmed`). An attempt with an unconfirmed
  entry cannot pass. If the `9l` process itself is killed, the device stays;
  remove it with `xcrun simctl delete`.
- An attempt's canceled or timed-out status is decided when its worker
  stops. Work the engine does afterwards, such as removing a native device or
  closing the goal service, can no longer turn an attempt that finished in
  time into a timeout and discard its validated report.

### Android qualification (repository)

- The `isolation-defect` smoke case keeps the ordinary five-second bound for
  its final assertion, which can only fail. Waiting out the 90-second
  relaunch allowance ran into the test budget on a slow hosted emulator.
- Every Android smoke case reports bounded facts (read counts and timings,
  in-flight marker checks, the focused window) and its duration, also when
  it does not qualify.

## 0.6.1 — 2026-11-18

A patch on the 0.6.0 line from a second field report on the experimental
Android target. Android specs see behavior changes: `fill` focuses the field
(on a phone that opens the keyboard) and refuses a control that is not a text
field, and actions wait within their bound for their control to appear. The
target contract stays `9l.target/3`. Update the CLI and `@9l/playwright`
together: a 0.6.0 CLI rejects the new `build-sdk` and `build-abi` setup
reasons as invalid evidence.

### Android (experimental)

- `fill` focuses the field before setting its text, as a user's tap would.
  Setting text alone never focused it, so checks an app runs when a field
  gains or loses focus (an e-mail check, for example) never ran. On a phone
  the keyboard now opens on `fill`; `hideKeyboard()` closes it. A `fill`
  whose control is not a text field (an EditText class, or an input type
  on that element) fails as `not_editable` before anything touches it, so
  a selector that names a button never presses it.
- `fill(value, {submit: true})` then presses the keyboard's action key in
  the field: the input method's done action on Android, sent only while the
  field reports focus, and Enter on the web. A driver whose handles cannot
  press it refuses with `unsupported_operation` before filling.
- On an owned emulator, an APK whose minimum SDK or native code the emulator
  cannot run stops the test as `setup mismatch` (`build-sdk`, `build-abi`)
  before install. A newer or differently signed build already in the AVD is
  uninstalled and the declared APK installed fresh (the AVD is unchanged), so
  a downgrade no longer fails with a generic install error. Other install
  failures are named by adb's failure code. The `install-fail` smoke case is
  now a `build-sdk` setup mismatch.
- The biometric AVD preparation ships with `@9l/playwright` as
  `npx 9l-prepare-biometric-avd --avd <dedicated AVD> --wipe`, so
  `fingerprint()` can be used outside this repository;
  `scripts/prepare-biometric-avd.cjs` runs the same code here. A missing AVD
  is now a clear refusal instead of a file error.

### Target contract

- An action on a control (`tap`, `fill`, `scroll`, `bounds`) waits within its
  own bound for the control to appear, then acts once, as Playwright's web
  actions do. A `fill` right after a navigating tap failed with
  `missing_test_id` and needed a `toBeVisible` first. Only the read-only
  lookup repeats; ambiguity fails at once, and a control still absent when
  the action's own bound runs out is `missing_test_id`, as before, rather
  than a timeout. A wait cut short by Go's worker deadline is `deadline`.

## 0.6.0 — 2026-11-07

The first stable release of the 0.6.0 line includes all changes from
0.6.0-beta through 0.6.0-beta.4, plus the Android qualification below.
Android remains experimental and opt-in, qualified only on the emulators
and phone documented in [the Android guide](docs/android-driver.md).

Update the CLI and `@9l/playwright` together to 0.6.0. Compared with 0.5.5,
receipts, run results and run status use version 2, provenance snapshots use
version 2, and the shared target contract is `9l.target/3`; older target
contracts are rejected at the handshake. `9l.engine/1` is unchanged.
This release adds metadata-only failure summaries, imported-helper
provenance, Android native operations and Flutter control support, bounded
readiness queries and optional emulator fingerprint sign-in. The beta
entries below retain the detailed changes and qualification boundaries.

### Android qualification

- The semantics smoke gives its first assertion after reset a 90-second
  cold-relaunch allowance. A delayed-render fixture checks that reset can
  finish before asynchronous content appears; later assertions keep their
  ordinary bounds.
- A two-test session fixture checks cleanup after an intentionally failed
  test, separate runtime workers, and private app-data clearing by reset.
  A negative control disables reset and must fail the persisted-session
  assertion after its successful prerequisites and final reset. Qualification
  rejects earlier assertion failures and failed fixture teardown. This does
  not qualify server-side session cleanup or resolve
  the customer app's retained-login report.

## 0.6.0-beta.4 — 2026-11-04

Continues the 0.6.0-beta line on the beta channel with no change to the CLI
or `@9l/playwright` behavior: it includes everything in 0.6.0-beta.3 plus
release-process changes. Its npm publication is the first under the channel
rollback guard and the shared publication queue below. The target contract
stays `9l.target/3`, so a 0.6.0-beta.3 CLI or SDK still passes the handshake
with this release's, though only matching versions are a qualified pairing.
Stable installs stay on 0.5.5.

### Release process

- The `npm` release job refuses to publish a version older than the one its
  channel (`latest` or `beta`) already holds, so an older tag published late
  can no longer move npm's channels backwards. Unreadable or unsupported
  registry metadata also stops publication, the refusal names its reason, and
  a rerun of an identical, already published tarball still skips. The `npm`
  jobs of all tags share one concurrency group, so the check and the
  publication of two release runs cannot interleave; qualification and
  packaging still run in parallel. GitHub keeps one pending job per group, so
  a third tag queuing meanwhile cancels the waiting one, which then needs a
  rerun of its failed jobs.
- A [release runbook](docs/releases.md#release-runbook) gives the release
  steps in order with their commands: the starting-state check, the
  preparation pull request, waiting for `main`, the signed tag, following
  the release run, what each job failure means and what to do, and the
  post-release verification. `AGENTS.md` gains the rules agents follow for
  releases.

## 0.6.0-beta.3 — 2026-11-04

Continues the 0.6.0-beta line on the beta channel: it includes everything in
0.6.0-beta.2 plus the changes below. Stable installs stay on 0.5.5. It
answers a field report from a Flutter app on the Android target: Flutter's
controls are reachable, specs can handle optional screens and system
windows, failures name the control, bounds are sized for emulators, and
fingerprint sign-in works on an owned emulator. The target contract is
`9l.target/3`: update the CLI and `@9l/playwright` together, since either
on `9l.target/2` is rejected at the handshake. Receipt, run result and run
status stay version 2.

### CLI

- `9l star` prints the GitHub repository URL and, in a terminal, opens it in
  the browser; `9l star --gh` stars `Quality-Max/9lives-runner` through the
  user's own `gh` login. 9l never stars on its own.
- Help, `9l version` and a passing text `9l doctor` end with a one-line hint
  to run `9l star`. It goes to stderr only when stdout and stderr are both
  terminals and `CI` is unset, never into JSON, receipts, MCP responses or piped output. Set
  `NINELIVES_NO_HINTS=1` to turn it off. `9l version --format json` lists
  `star` among its commands.

### Android (experimental)

- `getByTestId` reaches the controls a Flutter app reports (#238). A test ID
  matches the app's prefixed resource name or the same name reported bare,
  as `Semantics(identifier:)` produces, in one package-scoped query, and IDs
  may contain `.` and `-`. Before, only `<package>:id/<id>` was queried, so no
  Flutter identifier was reachable.
- Two control aliases: `hint` addresses a field that has only an input hint,
  and `accessibilityIdContains` addresses part of a merged multi-line label.
- `accessibilityIdSuffix` now matches a suffix containing regex
  metacharacters such as `(`, `.` or `?`. The selector parser passes
  backslashes through unescaped, so the escaped suffix never matched. Alias
  text and description values may no longer contain a backslash (they never
  matched either).
- `toHaveState('invalid', boolean)` reads the accessibility error a field
  reports (`content-invalid`), on Android and on the web (`aria-invalid` or a
  failed constraint validation). On Android the flag is read between two
  resolutions of the control, which must be the same single element, so a
  control that disappears or becomes ambiguous meanwhile never passes. A
  custom driver whose handles have no `invalid()` fails it as
  `unsupported_state`.
- The emulator smoke gained a Flutter-shaped fixture (`semantics`) and a
  control that never reports the field error (`semantics-defect`).

### Documentation

- `docs/cli.md` says that `--timeout` and `--deadline` count time the host is
  awake, while receipt durations are wall-clock, so a run that spanned host
  sleep can report a `durationMs` longer than its deadline (#246).
- An Android quickstart in the npm package README and at the top of
  `docs/android-driver.md`: the pinned tooling install, `9l doctor
  --android`, the fixture, the `android:<alias>` project, the run command
  and the `--pass-env` list (#245). It also notes that the driver holds the
  device's only UI-automation connection, so a spec-side
  `uiautomator dump` returns nothing.

### Target contract

- The shared target contract is `9l.target/3`: it adds the `query-visible`,
  `foreground` and `fingerprint` operations, the `foreground`,
  `device-serial` and `fingerprint` driver capabilities and the
  `operation_timeout` reason. A CLI or SDK on
  `9l.target/2` is rejected at the handshake with the upgrade message, so
  update the CLI and `@9l/playwright` together.
- Fingerprint sign-in on an owned emulator (#240). `androidTargetDriver`
  accepts `biometrics: {snapshot}` for an AVD that
  `scripts/prepare-biometric-avd.cjs` prepared (a random, never printed lock
  PIN, an enrolled fingerprint, saved unlocked as a snapshot); the driver
  boots that snapshot read-only and never sees a PIN. `app.fingerprint(finger)`
  touches the virtual sensor once, after the display settles, and is recorded
  as an action, not an assertion. A snapshot that resumes locked or
  unenrolled is `setup mismatch` (`biometrics-unavailable`). Attached phones
  are unchanged: no PIN, no sensor, `unsupported_operation`. The
  `fingerprint` capability and operation are part of `9l.target/3`.

- A failed target operation on a control names it (#243). The failure
  summary gains an optional `control`: the test ID the operation addressed,
  when that is an identifier (letters, digits, `_`, `.`, `-`, at most 64),
  and the text summary reads `in tap on login-button: missing_test_id`.
  Only failed steps carry it, so passing evidence still holds no test ID.
  It travels in the `9l.target/3` stream; receipt, run result and run status
  stay version 2 (an added optional field keeps the version).
- `getByTestId(id).isVisible({timeoutMs}?)` answers whether a control is
  shown without ending the session, for a screen that may or may not appear
  (#239). One observation by default, a bounded poll with `timeoutMs`; absent
  is `false`. It answers only from completed reads: ambiguity and any failed
  read end it, and a poll cut short by Go's worker deadline stops as
  `deadline` instead of answering `false`. `app.foreground()` reads whether the
  app, another package's window (a system dialog, permission prompt or
  Settings) or nothing has input focus, without relaxing package scoping.
  Both are recorded as executed actions (`query-visible`, `foreground`),
  never as assertions.
- `app.deviceSerial()` returns the serial of the device the session targets,
  for adb commands a spec issues itself (#241). It is not recorded and never
  enters a receipt.
- A bound that runs out names itself (#242): the call's own `timeoutMs` is
  now `operation_timeout`, and `deadline` means only Go's worker deadline.
  Both classify as `action-timeout`. Consumers that matched `deadline` for a
  per-call timeout should also accept `operation_timeout`. `invalid_timeout`
  errors name the accepted range locally.
- Android bounds are sized for emulators (#242): `reset`, `terminate` and
  `activate` default to 60 seconds, and Android operations and assertions
  accept up to 180 seconds (the web keeps 60).

## 0.6.0-beta.2 — 2026-11-02

Continues the 0.6.0-beta line on the beta channel: it includes everything in
0.6.0-beta.1 plus the changes below. Stable installs stay on 0.5.5. The
Android target is still experimental, but it is now qualified on real
devices: every emulator case passes on macOS (API 35 arm64) and in a new
hosted-Linux CI workflow (API 35 x86_64), and attached-device mode passes on
an Android 17 foldable. Receipt, run result and run status are version 2 and
the target contract is `9l.target/2`: update the CLI and `@9l/playwright`
together.

### Contracts

- Receipt, run result and run status are version 2, and the shared target
  contract is `9l.target/2`. The experimental Android runtime record gained
  required fields (the targeted display, posture and installed build
  identity), which a version 1 validator would reject, and `9l.target/2` adds
  the native operations and the `target_setup` and `target_diagnostic`
  frames. A driver or SDK that declares `9l.target/1` is rejected with the
  upgrade message: update the CLI and `@9l/playwright` together. Plan,
  progress event and `9l version` stay at version 1; `9l.engine/1` is
  unchanged. Version 2 receipts also carry this release's `failureSummary`
  and provenance `dependencyChanges`.
### Receipts

- Every receipt that did not pass now keeps a bounded, metadata-only
  `failureSummary`, with or without `--failure-details` (#213), so the
  reason for an earlier failed attempt is not lost when the project's own
  output is overwritten. `stop` names why the attempt ended
  (`test_failed`, `goal_failed`, `deadline`, `canceled`,
  `invalid_evidence`, `evidence_truncated`, `exit_without_failure`,
  `provenance_changed`, `not_started` or `infrastructure`), `failedTests`
  counts the failed tests in validated evidence, and `tests` describes up to
  20 of them (`testsTruncated` when more failed): with `--sdk`, the engine's
  SHA-256 test ID (the one `targetSetup` and `targetDiagnostics` use), the
  failure `class`, the `status` of the last completed Playwright attempt,
  the category of the failed `step` it is attributed to (the first failed
  target operation, else assertion, else step), the target `operation` and
  its stop `reason`, an unrecovered `setup` classification, and
  `failedSteps` and `attempts` counts. The class comes from structured
  facts only: a target stop reason `assertion_failed` or a failed `expect`
  is `assertion`, `deadline` is `action-timeout`, a `setup_*` reason or an
  unrecovered setup record is `setup`, a timed-out test is `timeout`. For
  plain Playwright runs the entries keep only the class and status of the
  report's failures. The summary never holds titles, locations, error
  messages, stack frames, page or app text, URLs, selector values,
  environment values or credentials; Go validates it as a closed record
  and drops any entry outside it, keeping the count. `9l run` and
  `9l result` print the entries under a failed job when no detailed
  failures are listed. To carry the reason, a failed typed target step's
  `step_end` frame gains an optional `reason` token (`[a-z_]{1,64}`, from
  the fixture's own `9lives target stopped: <reason>`); no other error text
  crosses the bridge. Go still accepts frames without it, but an older CLI
  rejects a stream that carries it, so update the CLI and `@9l/playwright`
  together. The receipt field is additive and ships with the receipt
  version change of the next beta; the published schemas are regenerated.
  The spec location of an SDK failure is not in the summary: the engine
  stream carries no locations, and `--failure-details` still adds titles,
  lines and errors.

### Provenance

- Imported local helpers are part of agent provenance (#215). `9l
  provenance` writes snapshot version 2, which adds `dependencies` (the
  repo-relative path, kind and SHA-256 of every module the spec reaches
  through relative `import`, `export … from`, `import('…')` and
  `require('…')`, plus the lockfile nearest the spec) and
  `dependenciesSHA256`; file contents are never stored. Editing an imported
  helper after the snapshot was a `matched` spec before; it is now a
  mismatch, `assess` and `run` report `dependencies: "mismatch"` with
  `dependencyChanges` naming the modified, added or removed path, and `run`
  refuses or invalidates the attempt. Capture parses source lexically and
  never executes it. An import that cannot be resolved, resolves outside the
  repository (including through a symlink), is absolute (`/`, `\`, a drive
  letter or UNC path, on every OS) or has a non-literal argument,
  and a graph over 256 local modules, 1 MiB per module, 8 MiB together or
  64 MiB per lockfile, fails capture, so provenance stays unknown instead of
  matching. Package, built-in and path-alias imports are not followed and
  `node_modules` is not read; installed packages are covered only through
  the lockfile digest, and files read at runtime are not covered. The scan
  is not a full parser, so unusual syntax can hide an import on the same
  line. Version 1 snapshots are still accepted and compared with
  `scope: "spec"`; the assessment and receipt schemas gain the optional
  fields, and older CLIs reject version 2 snapshots. The snapshot size limit
  is 256 KiB, up from 4 KiB.

### Android (experimental)

- A failing target assertion now stops polling while the next read, half
  again as slow as the slowest so far, would still finish in time. Budgeting
  on the last read alone let a slow read on a loaded CI emulator overrun the
  bound, which releases the Android driver before diagnostics can read the
  device.

- The emulator's version is read from both output streams (Linux prints it on
  stderr) within 10 s, falling back to the emulator package's
  `Pkg.Revision`; on hosted Linux runners `open` failed at the runtime
  identity before.

- Real-device qualification. `npm run smoke:android` gains native operations,
  opt-in diagnostics and display-width/build-version mismatch cases, and the
  healthy case checks the recorded display, posture, version and signer; a new
  `Android` workflow runs it on an API 35 emulator on hosted Linux runners.
  `scripts/android-phone-smoke.cjs` qualifies attached-device mode on an
  authorized phone. Running both on an API 35 emulator and an API 37 foldable
  found and fixed:
  - the driver's own `am start -n` stacked a second instance of a
    standard-launch activity on the one the session started, so every
    attached-device test failed as `dirty` `extra-window`; the app is now
    brought forward with the launcher intent;
  - API 35 and later print the focused window only in `dumpsys window
    displays`, one line per display, with a powered-off display's `null`
    first; focus is read there, and the app's focus on any display wins;
  - a failing assertion whose last native read overran its bound ended by its
    deadline, which on Android releases the driver before diagnostics or the
    recheck; polling now stops while the next read, as slow as the last,
    would still finish in time;
  - `terminate()` failed on a slow emulator because the driver's 500 ms
    process-exit check expired; it now waits up to 5 s within the operation.
- Android setup outside this repository. `9l doctor --android` checks Java
  (17 or newer, from `JAVA_HOME` or `PATH`), the SDK root, `adb` (with its
  version), the emulator, `build-tools/35.0.0` `aapt2` and `apksigner`, the
  AVD names, the number of attached emulators and physical devices by state,
  and the pinned Appium 3.8.0 and UiAutomator2 8.7.0 packages, each with a
  fix command; a missing prerequisite exits 2 like any other. It runs only
  `java -version`, `adb version` and `emulator -list-avds`, counts devices
  through an adb server that is already running (it never starts one), and
  prints no serials, and paths only with `--paths`. `androidTargetDriver`'s
  `sdkRoot` and `toolsRoot` and `installInPlace`'s `sdkRoot` become optional:
  omitted, they come from the new `androidDefaults()` in
  `@9l/playwright/android`, which doctor runs too: `ANDROID_HOME`, then
  `ANDROID_SDK_ROOT`, then the Homebrew command-line tools location
  (`HOMEBREW_PREFIX`, `/opt/homebrew`, `/usr/local`) and the Android Studio
  default, and for tooling `NINELIVES_ANDROID_TOOLS`, else
  `~/.9l/android-tools`. Explicit options still win and nothing is
  downloaded. The pinned tooling installs with `npm install --prefix
  ~/.9l/android-tools --save-exact --ignore-scripts appium@3.8.0
  appium-uiautomator2-driver@8.7.0`. A spec that imports
  `@9l/playwright/android` gets a `spec/android` hint under `doctor --sdk`.
  The qualification scripts use the same discovery instead of a fixed
  `/usr/local` SDK path, and the fixture build requires `JAVA_HOME`. Doctor
  is tested against fake SDK trees; the discovery has not been tried on
  Linux or Windows hosts.

- Installed-app identity (#217). The Android runtime receipt gains
  `versionCode`, `versionName` (from the device's package manager) and
  `signer` (the SHA-256 of the first signing certificate, read with the
  local `apksigner`), or `unknown` when not read; `apkSHA256` is the
  verified digest of the installed base APK. `androidTargetDriver` accepts
  `expected: {apk, versionCode, versionName, signerSHA256}`: a declared
  artifact's digest (or `apkSHA256`), version or signer that differs from
  the installed build stops the test as `setup mismatch` (`build-digest`,
  `build-version`, `build-signer`) before any application operation, where
  a digest mismatch was an opaque attach failure before. The signer of an
  installed app is read by pulling its base APK into the attempt's private
  scratch directory only when declared. `installInPlace({sdkRoot,
  deviceSerial, apk})` from `@9l/playwright/android` updates an app with
  `adb install -r` after checking the new APK's signer against the
  installed one through `apksigner`, under the same exclusive device lease
  a test takes; a different signer refuses before any device change, a
  missing package is a first installation, and it never uninstalls or
  clears data. The runtime
  schema is closed, so CLI and `@9l/playwright` must be updated together.
  Version and signer parsing are unit-tested against tool output; the
  install helper is tested against a fake adb and remains unqualified on
  a device.

- Multi-display devices (#216). At attachment the driver reads the physical
  displays from `dumpsys display` and the fold posture from
  `dumpsys device_state`, and the Android runtime receipt gains `display`
  (the id of the powered display the session targets, or `unknown`),
  `displayWidth`, `displayHeight`, `density` and `posture` (`opened`,
  `half-opened`, `closed`, `flat` for a device without a fold, or
  `unknown`). The runtime schema is closed, so CLI and `@9l/playwright`
  must be updated together. A new portable `app.screenDigest()` returns the
  SHA-256 of a screenshot of that display, computed in memory and never
  written, attached or returned as an image; on Android it names the display
  explicitly, so the capture no longer depends on the device default or
  carries a multiple-displays warning. A spec can declare what it needs with
  `requires: {posture, minWidthDp}`; another posture or a narrower active
  display stops the test as `setup mismatch` (`posture`, `display-width`)
  before any application operation. The readers are unit-tested against
  dumpsys excerpts; no foldable or two-display device was available, so
  display selection and posture names remain unqualified.

- Opt-in, metadata-only failure diagnostics for native gestures (#211).
  With `diagnostics: {gestures: true}` the Android driver reads the app's
  window count and focus before each gesture (tap, scroll, back, touch) and
  again when an operation fails, and attaches one record per failed test:
  operation, its stop reason, elapsed time, the requested coordinates of a
  touch, the viewport and the window counts before and after. It crosses the
  engine stream as one `target_diagnostic` frame, lands in the receipt as
  `targetDiagnostics` and is printed under the job. No screenshot,
  hierarchy, text, log or device identifier is captured, nothing is retried,
  and the record claims no cause. With it, a `toBeHidden()` that fails while
  the window manager shows the app lost a window since the last gesture is
  classified `setup observer` (`window-gone-element-displayed`): the
  accessibility snapshot disagreeing with the window manager, as the field
  investigation established, rather than an application or gesture failure.
  The classification is a heuristic, made only for a hidden assertion that
  directly follows the gesture, only with the opt-in, and the diagnostic
  keeps the counts; screenshot capture is not offered. Exercised by the
  offline target smoke through the fake driver; the window readers are
  unit-tested against dumpsys excerpts and remain unqualified on a device.

- The shared target fixture gains the operations an attached-app suite
  needed beyond tap and fill, so projects no longer have to bridge into the
  runner-owned Appium session themselves (#209). Portable on web and
  Android: `app.back()`, `app.tapAt({x, y})` (one touch down/up at device
  coordinates), `app.viewport()`, `getByTestId(id).bounds()`,
  `getByTestId(id).scroll(direction, {percent})` (one bounded gesture inside
  that control) and `toBeHidden()` (absent or not displayed). Android only:
  `app.toHaveKeyboard(visible)`, `app.hideKeyboard()` (Back while the
  keyboard shows, read back from the device, never changing the input
  method), `app.terminate()` and `app.activate()` (force-stop and relaunch
  of the configured package, keeping its data). A driver without an
  operation fails it with the stable reason `unsupported_operation`. Each
  operation is one supported Appium command with fixed arguments; nothing
  is retried. The engine accepts the new typed steps (`back`,
  `hide-keyboard`, `scroll`, `tap-at`, `bounds`, `viewport`, `terminate`,
  `activate`, `assert-hidden`, `assert-keyboard`); an older CLI rejects them
  as unknown operations, so update the CLI and `@9l/playwright` together.
  The offline target smoke runs the portable operations on both targets and
  the native-only ones on the fake driver; the Android commands are
  unit-tested against a fake transport and remain unqualified on a device.

- A native driver can classify the device or app state instead of letting an
  environment problem read as an application failure. The attached-device
  adapter reads the keyguard and wakefulness before any application
  operation and reports `device-locked` or `screen-off` as `setup blocked`;
  after a completed assertion failure it rechecks, so a phone that locked
  during a readiness poll is classified too, and a build whose state it
  cannot read is reported as `unknown`, never inferred. It never requests,
  stores or bypasses a PIN and never changes lock settings (#208). After
  launching the activity it compares the app's window count, focus and
  keyboard visibility with a declared baseline (`baseline: {windows}`,
  default one window) and reports `extra-window`, `foreign-focus` or
  `ime-showing` as `setup dirty`: state a previous test left behind. An
  opt-in `recovery: {back: N}` presses Back up to N times until the baseline
  returns and is recorded either way; it never clears data, force-stops or
  changes settings (#212). The classification crosses the engine stream as
  a `target_setup` frame (closed enums, no content; at most one made before
  the test ran and one from a recheck per attempt) and lands in the receipt
  as `targetSetup`; `9l run` and `9l result` print it under
  the job, and a `--failure-details` failure carries class `setup`. A test
  with an unrecovered classification cannot pass; a recovered one runs from
  the restored baseline with the record kept. The shared target fixture
  exposes `TargetSetupError` and the optional driver hooks `setup()` and
  `recheck()`, exercised by the offline target smoke; the device readers
  are unit-tested against dumpsys excerpts and remain unqualified on
  arbitrary phones.

### Assessment

- `9l assess` recognizes target tests (#210). A file-level
  `const test = createTargetTest(...)` from `@9l/playwright`, under any import
  alias and optionally followed by `.extend(...)`, declares tests. In them, a
  `toBeVisible`, `toBeHidden`, `toHaveText` or `toHaveState` call on a control
  from `app.getByTestId(...)` (directly, through a `const` or a same-file
  helper), and `app.toHaveKeyboard(...)`, are credited as asynchronous
  assertions named `target:<matcher>`, with the usual await, catch, outcome and
  absence rules (`toBeHidden` and `toHaveKeyboard(false)` are absence checks).
  The `app` fixture is the target app only when no `.extend(...)` or
  `test.use(...)` can redefine it and it is never written; names resolve to
  their innermost declaration in scope. A factory from another module, a `let`
  binding or an unreadable extension stays unrecognized. Recognition is source evidence only: a target test's
  runtime `targetAssertions` stay worker-reported and `verifiedAssertions`
  stays 0. Policy is `assessment-source-v16`; the analyzer helper version is
  13; report version 3 and suite version 1 are unchanged.

## 0.6.0-beta.1 — 2026-10-29

Continues the 0.6.0-beta line on the beta channel: it includes everything
in 0.6.0-beta plus the changes below. Stable installs stay on 0.5.5.

### Evidence

- Results Playwright relabels after a test body has run are visible in
  `--sdk` receipts. Qualifying Playwright's modifiers for 9l found two
  upstream defects, reported as microsoft/playwright#43676 and
  microsoft/playwright#43738: on 1.61.1 through 1.64.1, `test.skip()` in an
  `afterEach` hook reports a test that ran and passed as skipped, and
  `test.fail()` in an after hook or fixture teardown turns a failed test into
  an expected failure, so the summary says `1 passed` and the process exits 0.
  The engine reporter now sends, on `test_begin`, the expected status
  Playwright knew before any attempt ran, and Go compares it with the status
  the attempt ended with. Receipts gain `runtimeExpectedFailures`, failed
  tests that count as expected only because `test.fail()` ran during the
  test (in the body, a suite-level condition function or an after hook; the
  reporter cannot tell which), and `skippedAfterAssertions`, skipped tests
  whose final attempt had already reported a passed assertion step. `9l run` and
  `9l result` print both under the job. Neither changes the status:
  Playwright's semantics for expected failures and pinned skips are kept, and
  an unpinned skip still makes the attempt incomplete. The counts are the
  worker's report, not verified outcomes. The `9l.engine/1` capability list
  is now `steps`, `artifact-metadata`, `terminal-outcomes`,
  `declared-outcomes`; an SDK without it is rejected at the handshake and
  `9l doctor` reports the pair as incompatible, so update the CLI and
  `@9l/playwright` together. Regression fixtures for both defects run in
  `npm run smoke`.

### Assessment

- `9l assess` reports `test.fail()` in an `afterEach`/`afterAll` hook as
  `after-hook-fail`: demonstrated only for an unconditional `afterEach` call;
  suspected with a condition, under a branch, or in an `afterAll` hook, which
  follows only the group's last test. The declaration and body-level forms are
  not reported. Policy is `assessment-source-v15`; the analyzer helper version
  is 12 and facts carry `afterHookFails`; report version 3 and suite version 1
  are unchanged.

## 0.6.0-beta — 2026-10-28

### Android (experimental)

- Add the opt-in `@9l/playwright/android` adapter using pinned Appium 3.8.0
  and UiAutomator2 8.7.0. Run native assertions on an owned Android emulator
  or attach explicitly to an installed app on a connected device. Ordinary
  Playwright execution remains separate. Android tooling is installed separately.
- Require exact resource IDs, reject missing or ambiguous controls, check APK
  identity, and keep mutations to one attempt. Runtime metadata is bounded;
  screenshots, page source, device logs and private application content are
  excluded from execution receipts.
- Add cancellation, deadline, device lease and cleanup controls. Reject late
  transport completions even when they run before an overdue timer. Installed-device
  attachment remains experimental: physical disconnect and outer process hard-kill
  cleanup, arbitrary phones, software keyboards and fold layouts are unqualified.
- Target assertions are executed but not independently verified. Semantic screen
  checks, a live combined reporter, the shared finance demo and full epic
  qualification remain later milestones.

### Releases

- Support explicit beta tags through the same CLI and SDK release gates.
  GitHub beta releases are prereleases; npm uses the `beta` dist-tag. Stable
  default installs stay on the current stable release.

## 0.5.5 — 2026-10-28

### Security

- `9l scan`, `9l inspect` and the `scan_url` and `inspect_page` MCP tools no
  longer let a redirect inside the browser reach a destination the network
  policy refuses. Chromium follows redirects without asking the browser
  context's route handler again, so a navigation, image, script, in-page
  fetch or same-origin link check whose first URL passed the policy could be
  redirected to a private, link-local or another loopback address (a cloud
  metadata endpoint, for example) and was requested. A navigation redirected
  that way loaded, and `inspect` could return what it showed. The browser now
  reaches the network only through a local proxy in the helper, which checks
  every hop of every request and connects only to an address that passed the
  policy when it resolved the name. This also pins the browser's connections
  against DNS rebinding, closing the browser half of #108. A hop the proxy
  refuses, or cannot connect to, ends as a network failure in the page:
  `net::ERR_TUNNEL_CONNECTION_FAILED` for HTTPS, which goes through a CONNECT
  tunnel, and `net::ERR_EMPTY_RESPONSE` for plain HTTP, rather than the
  browser's own connection error. A first URL the policy refuses is still
  blocked before it leaves the browser, as before.
- `golang.org/x/net` is 0.62.0, which fixes GO-2026-6860 (quadratic time
  coalescing text nodes when parsing HTML, reachable through the page snapshot
  healing parses) and GO-2026-6866. The HTTP/2 advisories fixed in 0.60.0 did
  not reach code 9l calls.

## 0.5.4 — 2026-10-28

### CLI

- `9l update` checks the stable release marked Latest and asks before
  replacing the running CLI. `--check` checks without installing, and `--yes`
  explicitly approves a non-interactive update. Downloads, checksums, archive
  contents and the candidate's runner/version identity are bounded and
  validated before replacement. Project SDK dependencies are left to the
  project's developer.
- After an interactive text `9l run` finishes, the CLI checks for updates at
  most once per day and offers installation for future runs. CI, JSON output,
  redirected streams, canceled/incomplete runs and MCP do not prompt or check.
  `NINELIVES_NO_UPDATE_CHECK=1` disables automatic checks; explicit `9l update`
  remains available. Update failure does not change the test run's result.

## 0.5.3 — 2026-10-27

### CLI

- A Windows output drain no longer hangs when its initial wait ends while
  another goroutine is reading a synchronous pipe. After stopping the owned
  process job, Windows drains to end of file without inspecting the pipe;
  the byte and time bounds remain as backstops (#198).
- A run deadline reached during `--wait-for` is reported as the run's
  deadline, rather than as an environment failure saying the target was not
  ready. The run remains `timed_out` (#190).
- Output a command wrote before it exited is no longer lost when the machine
  is busy. Test-runner stdout and stderr, healing provider CLIs and the
  helper processes the runner owns used to drop output the runner had not yet
  read 50 ms after the process exited: a failing provider then reported no
  reason (`codex provider failed (exit 1)`), and a successful exit could
  return truncated output as complete. Output is now read until the process
  group has been stopped and every byte already written has reached its
  destination, however slowly. Only a pipe that a writer outside the group
  still holds open, with nothing left unread, is closed after 5 s. After that
  the runner reads at most what an exited writer can have left in a pipe
  (1 MiB) for at most 30 s, so a writer outside the group that never stops
  writing cannot keep the command from returning. Cancelling the run or
  reaching its deadline ends the 5 s wait at once and fails the command. A
  destination that rejects output, or a pipe the runner had to close without
  showing it was drained, fails an otherwise successful command.
- `9l doctor --sdk <spec>` no longer reports `spec/import` as `missing`, and
  so exits 2, for a valid spec that registers its tests through a named
  import from a fixtures module, such as `import { it } from './fixtures'`
  where the module exports `base.extend(…)` from `@9l/playwright`, beside an
  unused `test` from `@playwright/test`. A named import the spec uses the way
  a test function is used (called with a title and a callback outside any
  test or hook body, or through `describe`, a hook, `extend` or `only`) is
  now a warning that the module is not followed. Helpers called any other
  way, such as `login(page)`, a member call `api.it(…)` or a `step('x', fn)`
  wrapper inside a test, do not count, so a plain spec that uses them is
  still `missing`; a local alias or extension of the plain test, such as
  `const t = test.extend({})`, is the plain test. The callback may be a
  function the spec declares once and passes by name, `it('x', body)`,
  typed or not; a named function expression's own name declares nothing
  outside it. A function passed by name to the plain test or a hook,
  `test('x', body)` or `test.beforeEach(seed)`, is a test body, so a step
  wrapper in it does not count either. `spec/fixtures` reads the callbacks
  of such a test function too. Type arguments are read in balance, so
  `base.extend<{ values: Array<string> }>(…)` from a fixtures module may
  register tests, and `test.extend<{ get: () => string }>(…)` is still the
  plain test. Every declarator of a `const`, `let` or `var` list is read, so
  `const other = 1, body = async ({ page }) => {}` declares `body` and
  `const other = 1, t = test.extend({})` is still the plain test. A callback
  may declare type parameters, inline, `it('x', async <T,>({ page }) => {})`,
  or by name, `async function body<T extends Record<string, unknown>>(…)`.
  Doctor reads call arguments, annotations, type arguments and a declared
  callback's head only within a bound; a call or callback it reads only in
  part, such as one behind a 5,000-character comment or a 600-character one
  between `async` and its parameters, is not verified and counts as a
  possible test registration rather than as proof that there is none.

### SDK

- Qualified with `@playwright/test` 1.64.1, which fixes Chromium 155 and
  later aborting a preflighted cross-origin redirect with `net::ERR_ABORTED`
  whenever any route is registered. The `playwright-compat` CI job runs the
  unit, browser, assessment and packed-consumer checks on it, and install
  examples and `9l doctor` repair commands now name 1.64.1. 1.64.0 stays
  qualified; the peer range is unchanged (`>=1.61.1 <2`).

### Release process

- SDK qualification publishes worker and server readiness records by rename,
  so the smoke cannot parse a partially written PID record while checking
  owned timeout and cancellation. A controlled subprocess test checks that
  readiness stays unpublished until its JSON is complete.
- `curl -fsSL https://9lives.run/install.sh | sh` installs the release GitHub
  marks Latest instead of a version pinned in the script, so a release no
  longer needs an installer or website change. The release workflow creates
  each release without marking it Latest and marks it only after the
  published archives, checksums and provenance attestations were verified and
  the SDK was published, and only if it is the highest stable version; a run
  that fails earlier leaves installs on the previous release. The installer
  follows the github.com redirect, not the GitHub API, and accepts only a
  stable tag of this repository; `NINELIVES_VERSION=vX.Y.Z` still installs a
  specific release. The homepage no longer names a CLI version.

## 0.5.2 — 2026-10-27

### CLI

- On Unix, owned process cleanup tracks detached Playwright `webServer`
  descendants as well as the original process group. Deadline, cancellation
  and normal completion stop observed owned children before returning, so
  the server does not retain its listening port for the next run. Process
  observations run every 500 ms during execution and every 50 ms during
  cleanup. Temporary inspection failures can recover; startup and cleanup
  still require fresh successful snapshots and persistent failures remain
  unsuccessful. Tracking is sampled, not kernel containment: a process that
  detaches and loses its parent entirely between observations can escape it
  (#191).
- `9l assess` reads a matcher whose failure is caught as a conditional
  probe, not an assertion: one consumed through `.catch(handler)`, a `.then`
  rejection handler, `Promise.allSettled`, a `.catch` on the `Promise.all`,
  `race` or `any` call carrying it, or awaited inside a `try` block whose
  `catch` does not rethrow, including through a helper called that way. Such a
  matcher cannot fail the test, so it no longer satisfies
  `no-direct-assertion`, counts toward outcome mapping or acts as the positive
  completion signal that clears `absence-after-wait`. It gets the new
  `caught-assertion` finding (informational, assertion adequacy) at the
  matcher. Promise handlers catch only an asynchronous matcher's rejection,
  not a synchronous matcher's throw, which a `try` block catches with or
  without `await`; a promise returned from a `try` block without `await`, by
  a matcher or a helper, is not caught there. `expect.soft` matchers, and
  those through `expect.configure` whose outermost `soft` option is `true`,
  are never probes, since Playwright records their failure on the test either
  way; a caught matcher whose `soft` option cannot be read (a variable, a
  spread, a computed key or a non-literal value) stays an assertion and gives
  the new `possibly-soft` limit. A call made on `expect.configure(...)`, such
  as `.configure(...)` or `.soft(...)`, is no longer counted as a matcher. A
  matcher of unknown timing, or a marked helper not declared `async`, caught
  for only one of a throw and a rejection stays an assertion and gives
  `unknown-matcher`. A chain ending only in `.then(onFulfilled)` or
  `.finally`, a `.catch()` with no handler, a handler that is not a function
  (a literal of any kind, an array or object literal, a template, `null`,
  `undefined`, `void`, `typeof` or a prefix operator), or a handler that
  throws or returns `Promise.reject`, including through parentheses or type
  wrappers, still rejects and stays an assertion. A matcher on
  `expect.poll(...)` is asynchronous however it is spaced and also on an
  `expect.configure(...)` chain, so a caught poll is a probe. Policy
  `assessment-source-v14`; the analyzer helper version is 11, and report
  version 3 and suite version 1 are unchanged (#21).
- `9l assess` no longer reports a plain `for`, `for…of`, `for…in`, `while`
  or `do` loop as `analysis-limit/conditional-flow`, which stays for
  branches that can skip an assertion (`if`, `switch`, `try`, `?:`, `&&`,
  `||`, `??`). A loop gives no limit of its own unless it repeats a fixed
  wait in its body or in a condition or update, directly or through an
  inlined helper (a wait in a `for` initializer or a `for…of` or `for…in`
  input runs once and does not count); that gives the new
  `analysis-limit/loop`, since the order of waits and assertions across
  iterations is not analyzed. Whether a loop runs at all is not evaluated
  (#141).
- Each test in the `9l assess` JSON report lists the assertions it is
  credited with, as `assertions: {"count", "matchers"}`, whatever its limits:
  recognized matchers in its body and resolved same-file helpers, and marked
  helper calls, excluding caught probes. Matcher names come from the pinned
  Playwright API; anything else is `custom` or `assertion-helper`. The text
  report prints `recognized assertions: 2 (toBe, toEqual)` under such a
  test, so direct assertions beside an unresolved helper call are visible
  while the `unresolved-helper` limit stays at that call. No dimension
  changes: static rules still never mark assertion adequacy or runtime
  evidence `supported` (#141).
- A file in which no test declaration is recognized, such as a helper module
  passed as a path, is no longer counted as assessed. Suite summaries count
  it in the new `noTests` field and the text summary as `N with no tests`;
  the file is listed as `file "<path>": no tests`, and its report, like a
  single-file report, carries a `no-tests` limit. Exit codes are unchanged
  (#141).
- The `assess` and `assess-suite` schemas add the test `assertions` summary
  and the summary's `noTests` count (additive).
- `9l scan` and the `scan_url` MCP tool apply the network policy to the
  address a Node-side link check connects to, not only to the answer seen
  before the request. Links to another origin, and same-origin links the page
  could not fetch itself, are requested with `node:http`/`node:https` and a
  lookup that resolves the name again at connect time and refuses the
  connection unless every answer passes, on each redirect hop. A hostname
  whose DNS answer changes between the check and the connection (DNS
  rebinding) can no longer reach a private, link-local or loopback address,
  or a second loopback origin under `--allow-private-network`; the refusal
  reads as before and names no address. Redirect re-validation, the response
  size limit and the 10 s timeout are unchanged, and the timeout now also
  ends a response body nobody reads. The browser's navigation, subrequests
  and WebSockets are not yet pinned (#108).

### Release process

- The release workflow attests SLSA build provenance for every CLI archive
  and for `SHA256SUMS` before publishing them, then downloads the published
  assets, requires the bytes it attested and checks each with
  `gh attestation verify`; a mismatch stops the run before npm publication.
  Only the GitHub Release job gains `attestations: write` and
  `id-token: write`; no permission is added at the workflow level. [Installation](docs/install.md#verify-build-provenance)
  shows the `gh attestation verify` command; the checksum steps remain for
  users without `gh`, and releases up to 0.5.1 have no attestations (#112).
- Every action in the repository's workflows is pinned to a full commit SHA
  with its version in a comment, including CI, which the release runs as its
  qualification gate, and the Pages deployment.

## 0.5.1 — 2026-10-26

### SDK

- A retrying assertion (`expect.poll`, `toPass`, a custom matcher that calls
  `expect`) counts once in `reportedAssertions`, including the assertions it
  runs inside it on every retry, even inside a `test.step`. Previously each
  passing inner assertion was counted as well, and failed retries were
  reported as failed assertion steps. The count is of top-level assertion
  steps, not of every `expect` in the source.
- The prove channel applies two more opt-in faults. `redirect-cross-origin`
  answers 302 with `Location: http://redirect.invalid/`, a reserved name that
  never resolves, so the browser's redirect fails without contacting an
  application host (DNS may still be asked for the name). `delay` holds the
  real response for 35 s, longer than Playwright's default test and `expect`
  timeouts, then lets it through; it is credited when the hold starts and the
  hold ends as soon as the context closes, so a fault run never outlives its
  test. A redirect is held as the server sent it and Chromium follows it
  itself, so the page sees the same redirect as without the fault; one close
  listener per context serves every hold, however often the page polls. The
  manifest's `"9l".faults` lists both.
- When the upstream request of an `empty-json`, `malformed-json` or `delay`
  fault fails in a fault run, the request is now aborted after the
  `not-applicable` (`unreachable`) record instead of being sent a second time,
  which could repeat a request the application had already acted on.

### CLI

- `9l run --wait-for <url|host:port>` (repeatable) and `--wait-timeout` (1s
  to 30m, default 1m) wait, inside the started run and before any test
  process starts, until an http(s) target answers without a server error
  (5xx or 429) or a host:port accepts connections. A target still not ready
  leaves the run incomplete (exit 3) with an error receipt per job reading
  `not started: --wait-for target not ready (environment): …`, instead of a
  test failure against an application that never came up; `9l result` and
  `9l status` read the run back. The wait counts against `--deadline`, and
  `9l cancel` or Ctrl-C during it reports the run canceled. Targets are
  named only as `scheme://host:port` or `host:port`, never with a path,
  query, fragment or credentials. A self-signed https target is reported as
  `certificate not trusted`; wait for its `host:port` instead.
- Agent provenance assessments carry `scope: "spec"` and the text output says
  what a `matched` status compared: the selected spec, its path, branch,
  commit and workspace root. Imported modules are not compared, and the
  wording no longer invites reading `matched` as unchanged dependencies.
- `9l prove --faults` accepts `redirect-cross-origin` and `delay`, planned
  after the existing kinds for every observed request. Defaults stay
  `abort,http-500,empty-json`. An installed SDK that does not report the new
  kinds is refused for them after the baseline with exit 2, as before, and
  `9l doctor --sdk` names them under `sdk/faults`. Reports use policy
  `prove-network-v4`; the rules are unchanged from `v3`. The text output
  widens the kind column so every kind aligns. The real Chromium smoke
  qualifies both kinds on the shop fixture (#43).
- `9l doctor` adds an `executable` check: it compares the file it runs from
  with the `9l` first on PATH, without running either, and warns when they
  differ, since terminals, scripts and MCP hosts start the one on PATH unless
  configured with a full path. It also warns when no `9l` is on PATH, or
  when a relative PATH entry found it. The paths appear only with the new
  `--paths` flag, which is for local reading and never persisted, and then
  in every case, including when the two are the same file.
  `9l doctor --sdk <spec>` reads one spec as text and adds `spec/import`
  (`missing`, so exit 2, only when the binding `test` comes from
  `@playwright/test` and nothing else could provide it; a `test` from a local
  fixtures module, or a package default or namespace import the spec takes
  `.test` from, is a warning, and so is a spec that takes the SDK but also
  registers tests with the plain `test`), `spec/fixtures` (whether a `test`
  or hook callback destructures `page` or `context`) and `spec/config` (the
  nearest `playwright.config.*` and, for a single literal `testDir` in a
  config that neither names `projects` nor spreads or merges other values,
  whether the spec lies under it). In spec mode the
  workspace and package checks describe the project `prove` would use for
  the spec. Neither the spec nor the config is executed; basenames only
  unless `--paths`. (#165)
- `9l assess` text output no longer lists every `analysis-limit` finding
  under its test. After a file's tests, one unindented line counts the limits
  per code (`analysis limits in this file: unresolved-helper ×37,
  nested-function ×12 (--limits lists them)`), counted as in the per-rule
  summary so the two agree; rule findings keep their per-location lines.
  `--limits` restores the per-location listing. The JSON report is unchanged
  and identical with and without `--limits` (#23).

## 0.5.0 — 2026-10-23

### SDK

- `package.json` declares the engine protocol, capabilities and prove fault
  kinds the build implements under `"9l"`, so `9l doctor` can compare an
  installed SDK with the CLI without loading it. A test keeps the field equal
  to the constants the bridge and prove channel send.

### CLI

- `9l run --retries <n>` passes Playwright's own per-test retries to every
  job, replacing the project's setting, so `--retries 0 --attempts N` lets 9l
  own all retries and their evidence. The `--attempts` help says that
  Playwright's configured retries still apply inside each attempt. Receipts
  record `flakyTests`, the tests that failed and then passed on a Playwright
  retry inside the attempt, with or without `--sdk`, and `9l run` / `9l
  result` print `N test(s) passed only on a Playwright retry inside this
  attempt` under the job (additive).
- With `--sdk`, receipts record `reportedAssertions`, the assertion steps the
  worker reported as passed in each executed test's last completed attempt,
  and `passedWithoutAssertions`, the tests that passed while reporting none.
  `9l run` and `9l result` print `N passed test(s) reported no assertion
  step` under such a job, so a green test that asserted nothing is visible.
  These are the worker's report, not verified coverage; `assertionCoverage`
  stays `unknown`. Without `--sdk` the counts are absent, because Playwright's
  JSON reporter serializes only `test.step` steps. Receipt, run-result and
  run-status contracts gain the two optional fields (additive).
- Receipts record `keepAttachments` when `--keep-attachments` was given,
  `failureAttachments` for the attachment files the listed failures
  reference and `retainedAttachments` for those copied into the receipt
  directory. A request that found nothing to copy prints `--keep-attachments:
  the listed failures referenced no attachment files` under the job instead
  of silently doing nothing (additive).
- Each failed test in a receipt carries a `class`: `assertion`, `timeout`,
  `action-timeout`, `environment` (a connection, name-resolution or
  certificate error on navigation, by Chromium or Firefox error code),
  `unexpected-pass` or `other`. It comes from Playwright's structured status
  and its own error prefixes, never from message text, so a test quoting
  those words is still `other`. `9l run` and `9l result` show it after the
  failing line, so a target that never came up is not read as a broken test
  (additive).
- `9l scan --format json` adds `scoring` to the result: the 0–100 scale, the
  points each severity costs (35 critical, 20 high, 10 medium, 4 low, 0 info),
  the grade thresholds (A 90, B 75, C 60, D 40) and the grade. The Markdown
  report prints the same rule under the score, and `docs/cli.md` and the
  `scan_url` description state it, so a `score` of 0 on a page with ten
  medium findings can be checked rather than guessed at.
- `9l scan` reports the page's own aborted prefetch and RSC requests as one
  `info` finding per page, with `occurrences` and up to five distinct `urls`
  (`omittedUrls` counts the rest), instead of one finding per URL. Other
  failed requests stay one finding per URL. The grouped finding has no `url`,
  so its `id` no longer depends on which prefetch was aborted first; against a
  baseline from an earlier release the per-URL findings show as fixed and the
  grouped one as new, once.
- `9l doctor` judges the SDK pair by the protocol and capabilities the
  installed `@9l/playwright` declares, the contract `run --sdk` checks in the
  handshake, instead of by version string. A different release that this CLI
  admits is reported as admitted but unqualified, with the install command
  for the matching release; a different protocol or capability set is
  incompatible and, under `--sdk`, a missing prerequisite. Under `--sdk`, a
  new `sdk/faults` check lists the prove fault kinds the SDK applies. An SDK
  that predates the declaration is reported as such.
- `9l doctor` no longer tells a Node release above the qualified 24 to
  install Node 24. Below 22 stays missing with the install step; any other
  supported release is a warning without one.
- `9l prove` accepts `--config <file>` and `--project <name>` (repeatable),
  applied to the baseline and every fault run as `9l run` applies them. A spec
  outside the nearest config's `testDir` no longer has to move to be proved.
- When `9l run --sdk`, `9l prove` or `9l confirm` cannot run a spec, the
  reason names only the missing package: `@9l/playwright`, `@playwright/test`
  or a `package.json` that declares it. Previously it asked for both packages
  even when one was installed.
- `9l heal` says when Tier 1 and verification were not attempted. In the
  session JSON, and in the MCP `heal_test` result, `tier1` and `verified` are
  `null` when the session ended before that stage ran (the original passed,
  ran zero tests or failed an assertion, or no candidate was proposed);
  previously both read as a failed zero-test run. `9l heal` accepts
  `--format json` (the default, the session JSON) and `--format text` (the
  state and reason, one line per run with `not attempted`, and the verified
  candidate's diff; no JSON). An unknown option is reported as such; only a
  Python-only option such as `--framework` is referred to `9lives heal`.

## 0.4.9 — 2026-10-22

### Security

- Rebuild all native CLI archives with Go 1.27.3 so `crypto/x509` rejects the
  compromised emSign root certificates covered by GO-2026-6809.

### SDK

- No runtime changes; `@9l/playwright` 0.4.9 is released with CLI 0.4.9.

### CLI

- A missing Playwright browser in an ordinary `9l run` is reported as an
  incomplete run (exit 3, `outcome: incomplete`) instead of a validated test
  failure, whether it fails in a test, a persistent-context fixture or global
  setup. The reason names the missing build and the install command to run
  from the Playwright project directory, without the Playwright banner or the
  cache path. Native healing proposes no repair for it and MCP confirmation is
  inconclusive. A `test.fail()` expectation cannot turn it into a pass. SDK
  runs are unchanged.
- `inspect` takes each control's `accessibleName` from Chromium's
  accessibility tree, the name its tree node carries, instead of estimating
  it from the DOM; the estimate remains only as a fallback, with a warning,
  when the tree cannot be read or a control cannot be matched to it. A
  control the page does not render, such as a hidden input, has no tree
  node and keeps its estimate without a warning. A `<select>`'s option text
  is no longer taken as its name, so an unlabelled select found by an id
  gets the "easy to locate, not accessible" caveat, and an
  `<input type="submit">` is named by its value. Locator names follow the
  same rules: input buttons are named by their value and image inputs by
  their alt text, and content names a control only for roles that take
  their name from content.
- The Markdown report adds `(no accessible name)` only for roles that need
  a name; an unnamed `list` or `group`, or a hidden input, is no longer
  flagged. The report, the "easy to locate, not accessible" caveat and the
  accessibility tree's `unnamed` flag share one list of roles that require
  a name, which now also covers roles such as `progressbar`, `meter`,
  `heading`, `table` and `region`.

## 0.4.8 — 2026-10-20

### SDK

- No runtime changes; `@9l/playwright` 0.4.8 is released with CLI 0.4.8.

### CLI

- Add `9l doctor [--sdk] [--format text|json]`, a read-only first-run check
  of Node, the workspace manifest, the locally resolved `@playwright/test`
  and optional SDK versions, and the Chromium and headless-shell files of
  both the test and scan runtimes. It prints repair commands without
  downloading, launching a browser, loading project config or writing project
  files. Exit 0 means no required prerequisite is missing; exit 2 means setup
  is missing or diagnostics could not complete. `--sdk` makes the SDK
  required. Browser files are checked only for the qualified Playwright
  1.61.1 through 1.64.0 registries.
- A missing-browser error from `9l scan`, `9l inspect` and the MCP browser
  tools names the install command pinned to the project's resolved Playwright
  version, with `--with-deps` guidance for Linux.
- An unreachable scan or inspect target from the CLI or MCP reports shared
  guidance about starting the application, its published port and
  `--allow-private-network`, and no longer echoes the navigation URL, query
  string or Playwright call log.
- `9l version` lists the `scan`, `inspect` and `doctor` commands (additive).

### Qualification

- CI runs the doctor and unreachable-target checks in real Chromium on Linux
  and Windows, and the doctor check on every qualified Playwright version.
- Add `npm run demo:first-run`: an ordinary Playwright run on the release
  lab's synthetic shop, then HTTP-500 faults that a weaker test partly misses
  and a stronger test catches. It rejects incomplete or unexpected results and
  makes no model calls.

### Website and documentation

- Make one ordinary Playwright spec the default first-run path in the
  README, existing-project guide and homepage; the login harness moves to a
  separate optional [login goal example](docs/login-goal-example.md).
- Add the [setup diagnostics guide](docs/setup-diagnostics.md).
- Document requirement contracts with an annotated-test example, explain
  that SDK admission checks protocol and capabilities rather than package
  versions, and describe selecting the right `9l` executable on POSIX and
  PowerShell plus MCP server identity and tool discovery.
- Add the `qualitymax-connected-qa` skill for coding agents using QualityMax
  MCP, routed from the existing `9lives-qa` skill.
- The default installer, homepage and overview install verified v0.4.7.

## 0.4.7 — 2026-10-15

### SDK

- No runtime changes; `@9l/playwright` 0.4.7 is released with CLI 0.4.7.

### Assess

Policy `assessment-source-v13`; the analyzer helper version is 10 and report
version 3 is unchanged.

- Parse `.js`, `.mjs`, `.cjs` and `.jsx` specs as Playwright loads them:
  JavaScript with JSX and no TypeScript transform. Type annotations, `as`,
  `interface`, `enum`, `import type`, non-null `!` and other TypeScript-only
  syntax in such a file now fail with the new `typescript-in-javascript`
  diagnostic (exit 2, or the file's `error` in a suite) instead of a clean
  report for a spec Playwright refuses to load. TypeScript specs and sources
  with no known extension still parse as TSX. The check builds a program over
  the single in-memory file; no library, module or type root is resolved.

### CLI

- `9l run`, `9l result` and the MCP `run_test` tool tell an unexpected pass
  apart from a broken test. A `test.fail()` test that passed is still a
  failure, but it is listed with `⚠`, the message `Expected to fail, but
  passed.` and, in the receipt's `failures`, Playwright's `expectedStatus`
  and the last attempt's `status`; the receipt's `validation` text counts
  such tests. Previously it was a bare `✗` with no error text.
- Failure diagnostics come from each test's final completed attempt only. A
  `test.fail()` test that timed out and then passed on retry no longer
  inherits the earlier attempt's error, failing line or attachments. The
  failure context passed to healing and returned by `run_test` drops tests
  with an expected, skipped or flaky outcome and keeps top-level errors such
  as a failed global teardown, so an expected failure's error is no longer
  attributed to the run.
- `9l prove` and `9l confirm` report why a spec cannot run, such as a missing
  `@9l/playwright` build, instead of `prove requires exactly one spec file`
  or `not a Playwright spec this runner can execute`. The help text states
  that both need `@9l/playwright` and that `prove` reaches only fetch and XHR
  requests made through its `page` or `context` fixtures.
- Receipt, run-result and run-status contracts gain the optional
  `expectedStatus` and `status` fields on each failure (additive).

### Website and documentation

- Link the 60-second launch film from the homepage and GitHub overview.

## 0.4.6 — 2026-10-14

### SDK

- No runtime changes; `@9l/playwright` 0.4.6 is released with CLI 0.4.6.

### Qualification

- Add a deterministic duplicate-target fixture with two records sharing an
  Edit button label. Through ordinary Playwright and `9l run`, verify that a
  visibility-only assertion misses a wrong-record defect, while a visible
  editor plus exact record-ID assertion catches it. Reordered rows preserve
  the stable-ID target, and a deliberately wrong expected-ID canary must fail
  at its assertion. CI checks six attributable receipts; this qualifies the
  fixture and assertions, not automatic locator healing.
- Stabilize the heartbeat deadline test on loaded runners by synchronizing
  executor termination and observing heartbeat updates before release.

### Website and documentation

- Align the homepage and GitHub overview with the recorded agent experiment,
  before/after confirmation and controlled-fault evidence; add original
  QualityMax branding, light/dark themes and a Memes gallery.
- Restore the npm downloads badge and SDK link. Add consent-gated analytics
  and document the demo's permitted QualityMax embedding.

## 0.4.5 — 2026-10-13

### SDK

- No runtime changes; `@9l/playwright` 0.4.5 is released with CLI 0.4.5.

### Assess

Policy `assessment-source-v12`; the analyzer helper version is 9 and report
version 3 is unchanged.

- `debugging-leftover` reports `page.pause()` on a browser fixture and
  `debugger` statements (codes `page-pause`, `debugger-statement`).
- `fragile-selector` reports XPath selectors, positional CSS such as
  `:nth-child`, and `first()`, `last()`, `nth(<literal>)`, `nth=` and
  `:nth-match()` (codes `xpath`, `positional-css`, `position`). Values typed
  into locators and key presses are not read as selectors.
- Remove the noisy `unnamed-role` advisory introduced in unreleased policy
  v11. A unique role such as `status`, `alert` or `button` needs no name.
- These findings have their own budget of 512 per file, so they never cut
  assertion analysis short; a report that reaches it says so in its limits.

### Skill

- The `9lives-qa` skill can run the pinned QualityMax grader
  (`qualitymax-grader@0.2.0`) as an advisory hygiene pass. It reports the grade
  separately and never as a 9lives result or as coverage evidence.

## 0.4.0 — 2026-10-13

### SDK

- No changes; `@9l/playwright` 0.4.0 is released with CLI 0.4.0.

### CLI

- `9l scan <url>` and `9l inspect <url>` bring the qmax-mcp page checks into
  the runner, relicensed under Apache-2.0: console errors and failed requests,
  broken links, accessibility, Core Web Vitals, SEO, security headers,
  cookies and trackers, mixed content and page weight from one Chromium page
  load, findings with stable ids, `--baseline` comparison with
  `--fail-on-new`, Markdown and tracker-issue reports, and ranked locators
  with a testability verdict. They run in a Node helper embedded in the
  binary with the project's own Playwright; the helper inherits only what it
  needs to find Node and the browser. Exit 3 means no result was produced.
- `9l mcp` adds `scan_url`, `inspect_page` and `generate_playwright_repro`,
  with snake_case arguments like the other tools. Reproductions are written
  by Go inside the working directory, only as `.spec`/`.test` files and
  never over an existing file without `overwrite`; `sdk: true` targets
  `confirm_finding`. qmax-mcp's `run_playwright_test` and its hosted-account
  proxy are not carried over: `run_test` executes a generated reproduction.
- `9l scan` and `9l inspect` accept `--storage-state` with
  `--acknowledge-private-content` and `--viewport`, and `scan` accepts
  `--weight-budget`, matching the MCP tools.
- `inspect` no longer presents a control's `name` attribute as its accessible
  name: each control gains `accessibleName`, and an unnamed control found by
  a test id or id keeps its stable rating with an "easy to locate, not
  accessible" caveat.
- A refused destination says which rule applied: a loopback target without
  consent names `--allow-private-network`, and with consent a second local
  origin or a private host name (such as a Docker Compose service) is
  explained without disclosing what it resolved to. A missing browser names
  `npx playwright install chromium` instead of Playwright's banner.
- An authenticated scan no longer requests same-origin links that look like
  they sign out or change data (`logout`, `sign_out`, `delete`, `remove`,
  `unsubscribe` and similar); each is reported as a skipped `info` finding.
  Redaction also covers `id_token`, `refresh_token`, session ids, `Basic`
  credentials and JSON Web Tokens.

## 0.3.0 — 2026-10-11

### SDK

- Goal observation sends `context` and `ordinal` for controls that share
  role and label (#46). An older CLI rejects those fields, so with it a goal
  on a page with such duplicates stops as an invalid request instead of
  acting; pages without duplicates are unaffected. Use the matching CLI.
- The goal stop policy also checks the raw name of a control's form,
  fieldset, dialog or landmark, so a generic "Continue" inside a form named
  "Delete account" is blocked.

### CLI

- SDK goals run on a subscription: `--goal-provider claude`, `codex` or
  `opencode` uses that CLI's own login, with no API key and no fallback.
  Each decision runs the CLI in a decision-only mode (Claude Code with no
  tools, MCP servers, user settings or saved session; Codex read-only with
  the decision schema; OpenCode's read-only plan agent), and its reported
  usage is checked against a reservation that includes the CLI's fixed
  input overhead. A CLI answer without reported usage is refused, and an
  OpenCode error event keeps its message, redacted.
- Goal prompts list the goal's earlier actions (typed action, target role
  and label, parameter name, outcome; never values) and say when to `wait`
  for a control that has not appeared. Before, a model could not see that a
  fill had happened and repeated it until the budget ran out.
- `9l run --config <file>` and `--project <name>` (repeatable) choose the
  Playwright config and projects, recorded in each job's `selection` and
  the receipt's evidence command (#38). A spec the config finds no tests in
  now names the config file and its `testDir`, and a run whose test runner
  exits before writing a report, such as for an unknown project, carries
  the runner's own `Error:` line.
- Goals tell apart controls that share role and label: such controls carry
  the name of their form, fieldset, dialog or landmark (`context`) and an
  `ordinal`, and a choice the engine still cannot distinguish stops the
  goal as `ambiguous_target` instead of guessing (#46). The engine also
  applies the stop policy to that context. Scripted goal steps accept
  `context` and `ordinal`.
- Receipts carry each test's annotations (`annotations`, additive), and
  `9l run`/`9l result` print the non-built-in ones under the job, so a test
  that recorded why it returned early is no longer an unexplained green
  (#39, part 1).
- Evidence and diagnostics are cleaner and safer: redaction now covers
  `Authorization: Bearer|Basic|Token …` and bare `Bearer <token>` values;
  terminal escapes are stripped including OSC sequences such as hyperlinks;
  heal failure text is redacted before it is clipped to 3,000 bytes; MCP
  `failureContext` drops values typed into fields like the provider prompt
  does; failed-test titles are capped at 512 bytes; and heal refuses a
  whitespace-only `getBy` name, which would match nearly every control.

### Assess

Policy `assessment-source-v10` covers all of the changes below; report version
3 is unchanged.

- Conditional pre-execution skips no longer lend outcome coverage to sibling
  tests; modifiers in after hooks still do because the test body ran, and
  they are reported as such.
- Outcome mapping no longer credits disabled or unrelated tests: only an
  enabled test that references the same requirement covers a sibling test's
  outcome (#31). `unmapped-outcome` findings carry the code
  `maps-no-outcome` (counted per test) or `unmapped-in-file` (counted once
  per requirement and outcome), so summaries count
  `unmapped-outcome/maps-no-outcome` and `unmapped-outcome/unmapped-in-file`.
- `await Promise.all([expect(a)…, expect(b)…])` and the other Promise
  combinators no longer report their matchers as `unawaited-assertion` or
  count as unresolved helpers, and a matcher whose promise is dropped by
  `[…].map(l => expect(l)…);` or a parenthesized `forEach` callback is now
  reported (#30).

## 0.2.5 — 2026-10-10

### SDK

- Release alongside CLI 0.2.5. SDK runtime behavior and protocols are
  unchanged from 0.2.0.

### CLI

- `9l heal --provider claude` works on a Claude subscription. Provider CLIs
  now receive the user name (`USER`, `LOGNAME`, `USERNAME`), temp, locale,
  Windows profile, proxy and CA-certificate variables. Without `USER`,
  Claude Code could not find a macOS keychain login and every call failed
  as logged out. API keys are still not inherited.
- `--provider codex` and `--provider opencode` heal on a ChatGPT or OpenCode
  subscription through the CLI's own login; `CODEX_HOME`,
  `CLAUDE_CONFIG_DIR`, `OPENCODE_CONFIG` and `OPENCODE_CONFIG_DIR` now reach
  the CLI. Codex runs with `--sandbox read-only --color never` and OpenCode
  with its read-only `plan` agent.
- Provider use is explicit: `9l heal` prints the resolved provider and how
  it is reached before healing starts, `--provider none` /
  `NINELIVES_PROVIDER=none` keeps healing offline with an agent CLI
  installed, and the session JSON and MCP `heal_test` result record
  `provider` and `providerCalls`. `9l mcp` names its heal provider in its
  `initialize` instructions. Auto-detection of an installed CLI or API key
  stays on by default; the setting `NINELIVES_AUTODETECT_PROVIDER=off` turns
  it (and a named CLI's API-key fallback) off, so only a named provider is
  used.
- A failed provider call records why: the session's `providerDiagnostic` and
  `reason` carry the exit code and the last output lines, redacted and capped
  at 512 bytes, instead of "provider did not return a usable candidate". A
  named CLI that is not installed is named ("claude CLI was not found on
  PATH") instead of failing without a reason. The OpenCode prompt is a
  command-line argument and therefore visible in the local process list to
  other users of the machine; the docs now say so (Claude and Codex read the
  prompt on stdin).
- Refusals name the boundary: "not an editable locator action" now says
  what the call log waited for (or how the failure was classified) and which
  call shapes healing repairs. `9l heal` prints the reason of an
  `unverified` or `needs_human` session on stderr.
- Heal failure text (`original.failure` and the others in the session JSON,
  and the Tier 2 prompt) keeps one copy of each Playwright error, without
  terminal escapes and in a stable order. Before, each error appeared twice
  with ANSI codes, using half of the 4 KiB failure budget.
- A refused provider answer says why: the parse error (for example "must
  return exactly one fenced complete file", with the response's first 160
  characters as `providerDiagnostic`), or the lines it changed beyond the
  failed locator's literal.
- Healing edits `getByRole` and other `getBy*` locators. A renamed button,
  `page.getByRole('button', { name: 'Anmelden' })` failing in the call log,
  can be repaired by changing only the name literal; the role, `exact`
  option and everything else must stay the same. Before, such failures were
  refused as "not an editable locator action" before any provider call.
  Chained and regular-expression locators are still not edited.
- Offline Tier 1 re-finds a renamed `getByRole` or `getByLabel` name from
  the ARIA snapshot in the failed run's `error-context.md`, when exactly one
  matching element remains (or exactly one shares a word with the old name).
  A renamed button now heals with no provider at all. The `9l tier1` request
  gains an optional `ariaSnapshot` field. The same snapshot, with values typed
  into fields dropped, redacted and bounded to 3,000 bytes, is the page
  state in the Tier 2 prompt.
- Healing accepts the `page.fill('#id', …)` / `page.click('#id')` shorthand
  for the repairable actions. A correct provider answer for that shape used
  to be paid for and then discarded.
- Native healing skips Tier 1's `#id` -> `[id="id"]` rewrite, which selects
  the same missing element, instead of spending a verification run on it.
  `9l tier1` still reports it.
- Tier 2 no longer asks a provider when the spec has no source shape a
  proposal could be admitted for, such as a locator stored in a variable,
  a locator used twice or an action sharing its line. Those sessions end
  `unverified` with a reason naming the boundary and make no provider call;
  before, the call was made and its answer always discarded.

- `9l run` without `--sdk`, `9l heal` and MCP `run_test`/`heal_test` find a
  workspace-hoisted Playwright in an ancestor `node_modules/.bin`, as the
  SDK adapter already did. In an npm-workspace monorepo they used to skip
  every spec with "local binary is missing".
- `9l --help` lists `confirm_finding` among the MCP tools, and the run and
  heal options added in this release; a test keeps the MCP line in sync
  with the advertised tools.
- `9l run` selects tests: `spec.ts:LINE` inputs and `--grep` /
  `--grep-invert` pass Playwright's filters through, recorded in each job's
  `selection` (plan, additive) and the receipt's evidence command. A
  selection that matches nothing stays incomplete and says so.
- `9l run --reporter html` (comma-separated) runs the project's reporters
  beside 9l's evidence reporter, so the HTML report is still produced;
  `json` is reserved for evidence.
- `9l run` and `9l result` name each failed test below its job: title,
  failing line, the first lines of the error, and Playwright's
  `error-context.md`, screenshot and trace paths. Receipts carry the same as
  `failures` (additive; receipt version 1). MCP `run_test` returns
  `failures` and the first failure's `error-context.md` as `failureContext`.
- `9l run --sdk --failure-details` reports the same per-test failures. The
  engine protocol still carries no titles or errors; they come from
  Playwright's JSON reporter, written to a separate private file beside the
  evidence stream that never validates the attempt.
- `9l run --keep-attachments` copies those attachments into the receipt
  directory with SHA-256 digests, so the project's next run cannot delete
  them. Without it they are only referenced.

- `9l run` and `9l result` list each skipped input with its reason
  (`SKIP <input> — <reason>`), and the run result carries them as `skipped`.
  A run that is incomplete only because inputs were skipped now says so
  instead of blaming planned jobs.

### Assess

- A file that imports `test` only from a module assess does not recognise
  (a fixture file or another test runner) now names it: the report carries
  `unrecognizedTestImports` and an `unrecognized-test-import` limit, and
  suite summaries count it as `unrecognized` and "not assessed" instead of
  assessed with 0 tests. Exit codes are unchanged.

## 0.2.0 — 2026-10-10

### Release process

- One `v<version>` tag and one `Release` workflow release both
  distributions: CI qualifies the commit once, the CLI archives are published
  as a GitHub Release, and then the SDK tarball that run qualified is
  published to npm. `npm-release.yml` is removed; the SDK is no longer
  published on a push to `main`, and no `sdk-v` tags are created.
- The workflow refuses a tag unless the CLI source version, the SDK manifest,
  the lockfile and the SDK test fixture all declare it, and `npm test` fails
  as soon as those declarations drift apart.
- Rerunning a failed `npm` job skips publication when npm already holds the
  identical tarball and fails when it holds different contents.

### SDK

- 0.2.0 has the same runtime, protocols and fault kinds as 0.1.3; only the
  version changes, to match the CLI.

### CLI

- Add Windows amd64 and arm64 ZIP packaging, with `9l.exe`, legal files and
  SHA-256 checksums. v0.2.0 is the first release with Windows assets.
- Own Windows launcher and descendant processes through kill-on-close Job
  Objects; launch the installed Playwright JavaScript CLI with Node directly.
  Goals use an owner-restricted Windows named pipe with the existing SDK protocol.
  Native CI covers real Chromium execution, timeout/cancel cleanup and isolated
  consumers on both Windows architectures. Windows arm64 tests omit `-race`.
- Clarify the README comparison with qmax-code's broader terminal agent.
- Experimental `9l confirm <spec> --unfixed REV [--fixed REV]` runs a
  reproduction spec on the revision a finding was reported against and on
  the fixing revision (default: the working tree), each as an ordinary SDK
  run in its own detached Git worktree with hooks disabled, and classifies
  each test and the pair as `confirmed`, `not-reproduced`, `fix-ineffective`,
  `regressed` or `inconclusive` (policy `confirm-v1`). The spec comes from
  the working tree, so both sides run identical bytes; `node_modules` is
  linked from the working tree, and a revision whose manifest or lockfile
  differs is flagged. Exit 0 only for confirmed, 1 for another conclusive
  verdict, 2 for usage or setup errors and 3 when inconclusive. Finding text
  is stored only as its SHA-256. `9l mcp` serves it as `confirm_finding`.
  A revision that commits a link or file in place of one of the spec's
  parent directories is refused before anything is written, and a run whose
  goal failed counts as incomplete on either side.
  `npm run smoke:confirm` qualifies it with real Chromium (#42).
- `9l prove --faults` selects fault kinds. New opt-in kinds: `http-401`,
  `http-403`, `http-429` (with `Retry-After: 1`) and `malformed-json` (a
  successful JSON body cut to its first half, so it no longer parses). The
  default is still `abort,http-500,empty-json`. Selecting a kind the installed
  SDK does not report exits 2 after the baseline, before any fault run.
  Reports gain `faultKinds` and use policy `prove-network-v3`. The real
  Chromium smoke qualifies the new kinds on the shop fixture (#43).

Fixes from a CLI 0.1.5 trial on an 87-file suite:

- `9l assess` reports a nested function as a `nested-function` limit only
  when it holds a recognized assertion or wait, once, at the outermost such
  function. Projections such as `(f) => f.token` no longer are; calls and
  branches inside any nested function remain limits of their own. Functions
  passed to `evaluate`, `$eval`, `waitForFunction`, `addInitScript` and the
  other page-function methods on a browser fixture chain run in the browser
  and are not scanned. On the trial suite, `nested-function` findings fell
  from 280 to 79 with no other rule changing. Policy `assessment-source-v8`.
- `9l run` text output prints each unsuccessful receipt's reason under it.
  A spec Playwright's configuration does not select, such as one outside
  `testDir`, now says so instead of only "no completed tests", and a spec
  that fails to load says that instead; the run stays incomplete (exit 3).
- `9l heal` is native and no longer needs Python: it runs the verified
  selector-healing session of `heal-native`, which stays as an alias. Without
  a provider it heals with offline Tier 1 only instead of refusing to start.
  `--run-timeout` also accepts whole seconds, as the Python CLI did. Output is
  the native JSON session result. Python-only options such as `--framework`
  exit 2 and name `9lives heal`; Cypress, Selenium, watch and report remain in
  the Python package. Heal session run results now use lowercase JSON keys
  (`passed`, `executedTests`, `failure`, `receipt`).
- `9l mcp` is a native MCP stdio server with `run_test`, `heal_test` and
  `assess_test`, so MCP hosts configured with `9l mcp` work without Python.
  Paths stay inside the server's working directory, test processes receive
  only `--pass-env` names, calls (including queued heals and assessments) are
  cancellable, and `heal_test` applies only with `apply: true`. A heal that
  verifies a candidate but cannot save or apply it, or whose provider fails,
  is an error result that keeps its evidence. See [MCP server](docs/mcp.md).

Validator audit (#50): inputs that were accepted too generously now fail.

- SDK evidence frames and prove records must be exactly one JSON object per
  LF-terminated line. A CRLF stream, or whitespace before or after a valid
  object, is malformed instead of being trimmed.
- Playwright JSON reports without a per-test `status` take Playwright's own
  outcome precedence over every attempt instead of the last one. A failed
  attempt followed by a skipped or interrupted retry is a failure, not a
  skip, and a failure followed by a pass is flaky.
- A structured report cut at the capture limit is invalid for every adapter
  ("structured report exceeded capture limit"), even if the prefix parses.
- The persisted output's recorded size describes the redacted file that its
  SHA-256 covers. The largest SDK stream the validator accepts is tested to
  persist unchanged, so `prove` and `confirm` read back what was validated.
- The install guide's checksum selection accepts exactly one line made of a
  lowercase SHA-256, two spaces and the archive name. The shell and PowerShell
  commands are tested as documented against trailing content, duplicates,
  CRLF and wrong digests.

## SDK 0.1.3 — 2026-10-10

- The prove channel applies `http-401`, `http-403`, `http-429` and
  `malformed-json` faults. When the engine sets
  `NINELIVES_PROVE_CAPABILITIES=1`, a baseline reports the kinds this build
  applies; older engines never ask and never receive the record.

## SDK 0.1.2 — 2026-10-10

- Refresh the npm package and installation examples from current main. SDK
  runtime behavior and protocol are unchanged from 0.1.1.
- Release qualification now covers native Windows amd64 and arm64, including
  real Chromium assertions, timeout/cancel cleanup and isolated consumers;
  Windows relies on inherited directory ACLs rather than POSIX mode bits.

## CLI 0.1.5 — 2026-10-09

A machine-readable contract for host integrations such as qmax-code (#27).

- `9l run` exits 3 when the run is incomplete: skipped inputs, cancellation,
  timeouts, infrastructure errors, missing or invalid evidence, or a goal
  that did not complete. Exit 1 now means only that every planned job ran and
  a test failed. Scripts that treat any nonzero exit as not green are
  unaffected; scripts that compare with 1 should also accept 3.
- The run result (`run`/`result --format json`) gains `version: 1`,
  `outcome` (`passed`, `failed`, `incomplete`), `plannedJobs` and
  `skippedInputs`. `complete` is unchanged. `9l status` JSON gains
  `version: 1`. Results from earlier CLIs are upgraded when read.
- The text summary of a failed run says `FAILED` instead of `INCOMPLETE`.
- `9l version --format json` reports the implementation, CLI version and the
  version of every machine-readable output.
- JSON Schemas for every output under `docs/contracts/`, generated from the
  output types and checked in tests; real CLI documents are independently
  validated by `npm run smoke:contracts` in CI; see `docs/contracts.md`.
- Goal-failure classification is per test: a failed or caught goal in one
  test cannot hide an unexpected failure in a sibling test. SDK receipts add
  `nonGoalFailureCount`; old receipts without attribution stay conservative.
- Setup validation errors exit 2 without a result or startup/cancel hint.
  Operational storage errors remain exit 3; dependency-blocked plans remain
  incomplete because their descendants never ran.

- Visual mode: `9l run --headed` passes Playwright's `--headed` flag to every
  job, for both adapters, and runs one job at a time unless `--workers` is
  given. On Linux without `DISPLAY` or `WAYLAND_DISPLAY` the run is refused
  before planning, pointing at `xvfb-run`; `9l plan --headed` needs no display.
  `npm run smoke:visual` verifies from inside the page that the browser was
  headed, with a headless control that must fail.
- Experimental `9l prove <spec>`: a passing baseline records the spec's
  fetch/XHR requests, then each request is re-run under `abort`, `http-500`
  and, for successful JSON responses, `empty-json` faults, one receipted run
  per fault with the project's Playwright retries disabled. Each test is
  judged on its own evidence, so a fault is `caught` only when every test it
  reached failed on an assertion and `survived` when any passed; a test that
  Playwright retried inside the run (`test.describe.configure({retries})`)
  gives `retried`, never `survived`. The other inconclusive results are
  `failed-without-assertion`, `not-exercised`, `not-applicable` (with the
  reason `not-json` or `unreachable`) and `incomplete`; faults beyond
  `--max-faults` are `not-run`. A proof is complete only when every planned
  fault ran with valid evidence and at least one was applied; an incomplete
  proof names its reason and exits 1. The report (version 1, policy
  `prove-network-v2`) is saved under `<receipt-dir>/proofs/` without request
  URLs; `--paths` prints them locally. Prove needs `@9l/playwright` 0.1.1.
- `npm run smoke:prove` qualifies the command against a synthetic shop with
  real Chromium: 6 faults caught on asserted requests, 3 survived on an
  unasserted one.

## SDK 0.1.1 — 2026-10-09

- Published automatically: merging an SDK version bump to `main` now runs the
  full qualification and publishes the qualified tarball with npm trusted
  publishing, then pushes the matching `sdk-v<version>` tag with the release
  deploy key. Pushing the tag by hand still works, and a tag for a version
  already on the registry is skipped rather than published twice.
- `@9l/playwright` overrides the `context` fixture: outside `9l prove` it
  passes the context through unchanged; under it, it records requests or
  applies the one named fault through a private `9l.prove/1` channel, separate
  from `9l.engine/1`, naming each test attempt by the engine's hashed test ID.
  This is the first release the experimental `9l prove` command can use.
- Qualified with every published `@playwright/test` release from 1.61.1
  through 1.64.0: 1.61.1, 1.62.0, 1.62.1, 1.63.0 and 1.64.0. A new
  `playwright-compat` CI job runs the unit, browser, assessment and
  packed-consumer checks on each release, after
  `scripts/select-playwright.cjs` repins every workspace and fixture and
  verifies that each resolves exactly that release. The peer range is
  unchanged (`>=1.61.1 <2`); later releases install but are unqualified.

## CLI 0.1.1 — 2026-10-08

`9l assess` changes from the second external trial, on the same 87-file suite
and a new helper-function spec.

- A matcher whose `then`/`catch`/`finally` chain is awaited or returned is no
  longer `unawaited-assertion`, and the chained call is no longer counted as a
  second matcher.
- A nested function that returns the matcher, such as `() => expect(...)` in
  a map of checks, is no longer `unawaited-assertion`; it stays a
  `nested-function` limit. A callback passed directly to `forEach` still is.
- Parentheses around a matcher or its `then`/`catch`/`finally` chain, as in
  `await (expect(...).toHaveURL(...))` or `() => (expect(...))`, no longer
  hide that it is awaited or returned.
- Assertions and waits inside a resolved helper keep the helper's own
  location and carry the test's call site as `site` (`via` in text output).
  One wait in a shared helper therefore counts once in the summary, not once
  per calling test.
- `toEqual([])` and `toStrictEqual([])` are absence checks for
  `absence-after-wait`.
- `unmapped-outcome` is checked per file: an outcome mapped by any test in
  the file covers it for every test that references the requirement and maps
  at least one of its outcomes. A test mapping none of them is still reported
  for every outcome. The finding counts once per requirement and outcome.
- The async matcher list is checked against Playwright 1.61.1 through 1.64.0,
  whose matchers are identical, and `unknown-matcher` names that range.
- Helper facts version 6, policy `assessment-source-v7`; report version 3 gains
  the optional finding `site`.

## SDK 0.1.0 — 2026-10-08

- `@9l/playwright` peer range is `@playwright/test` `>=1.61.1 <2`, so projects
  on later Playwright 1.x releases can install it; 1.61.1 remains the only
  qualified version (#9).

## CLI 0.1.0 — 2026-10-08

`9l assess` changes from an external trial on an 87-file Playwright suite.

- `--requirements` is optional. Code-level checks run without a contract;
  requirement mapping is reported as not run. An empty value is a usage
  error (#5).
- Suites: several specs, a directory or a quoted pattern (`**` supported)
  give one combined report with per-file reports or error codes and a suite
  summary. A file that cannot be assessed does not stop the others; the
  command then exits 2. At most half the CPUs analyze at once, and a file
  whose analyzer timed out is retried once on its own (#6).
- Helpers: same-file helper functions are resolved, attributing their
  assertions, waits and limits to the calling test. `// @9l-assertion-helper`
  on a function or import declaration counts calls as reviewed assertions.
  Imports into other files are not followed yet (#4).
- Skip guards: file- and `describe`-level `test.skip(condition, reason)`/
  `test.fixme` modifiers are no longer parsed as tests. Unconditional ones
  give `disabled-test`; conditional and after-hook ones give informational
  `conditional-skip`; conditions reading `process.env` give suspected
  `environment-skip`. Calls that could be declarations, such as
  `test.skip(name, run)`, stay disabled tests (#7).
- New finding `absence-after-wait` (suspected) when the first assertion after
  a fixed wait only checks that something is absent or did not happen (#8).
- Unawaited `resolves`/`rejects` matchers are flagged; unawaited matchers
  outside the pinned Playwright API give an `unknown-matcher` limit.
- Every finding carries `code` (#10). Text output omits empty fields, ends with
  a per-rule summary and shows literal test titles with opt-in `--titles` (#11).
- Report version 3, policy `assessment-source-v6`. Consumers must accept the
  `informational` classification, the new rules and limit code, an absent
  `requirementsSHA256` and an optional test `title`.

## CLI 0.0.0 — 2026-10-08

- Consumer installation, checkout demo, documentation index, contribution and
  security guides.
- CLI release gate with full CI qualification, native version/startup checks,
  four platform archives, license files and SHA-256 checksums.
- CLI source version aligned to 0.0.0; release builds embed the validated tag.

## SDK 0.0.0 — 2026-10-08

- First public `@9l/playwright` npm publication under Apache-2.0.
- Opt-in `n9l` fixtures, named steps and bounded goal contracts through
  `9l.engine/1`, with ordinary Playwright assertions retained.
- Qualified packed-artifact checkout success, business failure and ordinary
  Playwright execution. SDK smoke also covers worker/browser timeout and cancel.
- Independent behavioral verification, verified replay and native mobile
  support remain planned; live provider accuracy and cost remain unqualified.
