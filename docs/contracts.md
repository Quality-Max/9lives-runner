# Machine-readable CLI contract

Hosts such as qmax-code run `9l` as a subprocess, without a shell, and decode
its JSON output. This page is the contract they can rely on. Text output is for
people and may change in any release.

## Find the Go runner

The Python `9lives` package also installs a `9l` command. Confirm the Go
runner and its contract versions before decoding anything else:

```sh
9l version --format json
```

```json
{
  "version": 1,
  "name": "9l",
  "implementation": "go-runner",
  "cliVersion": "0.12.1",
  "contracts": {
    "driver": 1, "plan": 1, "runResult": 2, "runStatus": 2, "receipt": 2,
    "progressEvent": 1, "assess": 3, "assessSuite": 1, "runRepeat": 1, "faultResult": 1, "scanResult": 1, "scanObservation": 1,
    "inspectResult": 1, "inspectScreenResult": 1, "mcpResult": 1, "mcpRunResult": 2,
    "browserCheckProtocol": 1, "acceptedBaseline": 1, "envInspect": 1,
    "executionReceipt": "execution-receipt/1.0", "engine": "9l.engine/1"
  },
  "commands": [
    "plan", "run", "status", "result", "cancel", "assess", "provenance", "prove",
    "confirm", "tier1", "heal-native", "heal", "mcp", "scan", "baseline", "inspect", "faults", "env",
    "doctor", "driver", "version", "update", "star", "meter"
  ],
  "mcpTools": [
    "prove_wrong_target", "run_test", "heal_test", "assess_test", "confirm_finding",
    "scan_url", "inspect_page", "inspect_screen", "generate_playwright_repro",
    "list_failures", "get_failure"
  ]
}
```

`mcpTools` are the tools this binary's `9l mcp` offers, in the order of
`tools/list`. `browserCheckProtocol` is the protocol between the binary and the
browser helper embedded in it. It identifies the pair in a report, and a host
never speaks it. An older release lists fewer members: a missing one means the
output has no published contract there.

`implementation` must be `go-runner`. Treat a missing or failing
`version --format json` as an older or different `9l`. `9l --version` keeps
its one-line text output.

## Exit codes of `9l run`

| Code | Outcome | Meaning |
| --- | --- | --- |
| 0 | `passed` | Every planned job has a validated passing receipt, apart from jobs that ended `not_selected` |
| 0 | `empty` | Only with `--changed-since` and `--allow-empty`: no spec was selected to run, and nothing was skipped or interrupted. No test ran; it is not a pass |
| 1 | `failed` | Every planned job ran to a validated receipt and at least one reported a test failure |
| 2 | — | Usage or setup error before execution: invalid flags, no specs, an unavailable provider, invalid provenance, provenance selecting several specs, or an invalid/over-budget supplied plan |
| 3 | `incomplete` | The run proves neither: author-marked partial results without a failure, skipped inputs, cancellation, run or job timeouts, infrastructure errors, missing or invalid evidence, provenance drift, a goal that did not complete, or a `--wait-for` target not ready (each job's receipt is an error reading `not started: --wait-for target not ready (environment): …`) |

A goal that is policy-blocked, out of budget, interrupted or without a
provider does not establish a defect in the test that called it. Failures in
that test remain inconclusive even if a later assertion failed because the
goal did not act. An unexpected failure in a sibling test with no failed goal
still establishes `failed`, including when the first test caught the goal
error and passed. Receipts carry `nonGoalFailureCount`, derived from the
attempt-bound SDK test events; older goal-failure receipts without this field
remain conservative and incomplete.

In ordinary Playwright execution, a missing managed browser is an
infrastructure error: `9l run` exits 3 with `outcome: incomplete`, names the
missing build and gives the install command to run from the Playwright project
directory (for example, `npx playwright install chromium`; on Linux use
`npx playwright install --with-deps chromium`). It does not establish a test
failure, and native healing proposes no repair. Other Playwright test timeouts
and hook errors are reported by Playwright as test failures, and 9l counts them
as failures.

Dependency plans are currently available only through the Go API. If a failed
prerequisite blocks descendants, the plan remains `incomplete`: those jobs
never ran and have no validated evidence. The prerequisite's failing receipt
and the run's `failed` count remain available to a host. Blocked receipts are
never promoted to executed or validated outcomes.

Setup errors exit 2 with a diagnostic and leave stdout empty. The startup
message follows run storage initialization. Storage failures remain
operational errors (exit 3).

`9l plan` and `9l run --dry-run` exit 0 or 2. `9l status` and `9l result`
exit 0 whenever they could read the run, whatever its outcome, and 2
otherwise; read `outcome` from their JSON. `9l result --junit` exits 3 when
it read the run and could not write the report. `9l assess` exits 0 with advisory
findings and 2 when any input could not be assessed.

## Changed-spec selection

`9l plan --changed-since <ref>` and `9l run --changed-since <ref>` resolve
the ref locally and compare the working tree against its merge base with
HEAD. They work from any subdirectory of the working tree. The plan includes
tracked changes and non-ignored untracked specs using the selected
Playwright adapter. A spec renamed to a supported path is selected at the
destination. A deleted spec or a spec renamed away from a supported path
appears in `skipped`. Unrunnable specs and specs beyond the job limit use the
same skip accounting. Paths outside the adapter's spec extensions are out
of scope. Invalid refs, missing merge bases and positional inputs combined
with the flag are usage errors (exit 2).

A spec deleted from the working tree appears in the plan's and the run
result's `notSelected` (input and reason, reason starting `deleted:`)
instead of `skipped`, and does not make the run incomplete. Every job the
flag selects carries `changed: true`. When such a job has no `selection`
and its Playwright report shows that no test was found in the spec and no
error loading it, its receipt status is `not_selected` instead of `error`:
the receipt keeps the reason in `error`, has no failure summary, is not
retried, and is also listed in the result's `notSelected`. Receipts with
`not_selected` are not counted in `passed`, `failed` or `errors`, and do
not affect `outcome`. With the `playwright-sdk` adapter (`--sdk`), such a
spec remains an error.

A selection with zero jobs, or whose jobs all ended `not_selected`,
produces a valid plan and an incomplete run (exit 3). With `--allow-empty`
the plan and result carry `allowEmpty: true` and that run ends with
`outcome: "empty"`, `complete: false` and exit 0. Skipped inputs,
interruption and a missing receipt still make it incomplete.
`--allow-empty` without `--changed-since`, or with `--repeat` or
`--verify`, is a usage error (exit 2).

## Live progress

`9l run --events ndjson` writes only newline-delimited version 1 progress
events to stdout, regardless of `--format`. It accepts a single executing
run, including a run with zero planned jobs. Read stdout continuously while
the process runs. The runner mirrors each line from its persisted
`events.jsonl` in sequence order. Diagnostics and opt-in worker output go
to stderr. Events contain the run ID, sequence, timestamp and event type.
Attempt events also contain the job and attempt IDs, and `attempt_finished`
includes the receipt status in `detail`. Progress carries no spec paths,
test output, provider payload or page content.

`run_started` identifies the run after its plan is stored.
`run_finished` is the terminal event. It follows a successful write of
`result.json` for any outcome. Use the same receipt directory and
`9l result <run-id> --format json` to retrieve that result. The run exit
codes are unchanged. Early failures can leave stdout empty, and storage
failures can leave a stream without `run_finished`. If stdout closes early,
the runner continues persisting events and the result and reports the
stream failure on stderr.

## Run result

With the default output mode, `9l run --format json` writes one run result
to stdout. `9l result <run-id> --format json` reads the same object back.
The cancel hint goes to stderr.

- `outcome` (`passed`, `failed`, `incomplete`, `empty`) is the normative
  classification. The exit code is derived from it. `empty` occurs only
  with `--changed-since --allow-empty` (see
  [changed-spec selection](#changed-spec-selection)); it exits 0 but is not
  a pass.
- `complete` is kept for compatibility. It is true only when `outcome` is
  `passed`, so it cannot separate a failure from an incomplete run.
- `plannedJobs` and `skippedInputs` come from the plan. A run with skipped
  inputs or fewer receipts than planned jobs is incomplete.
- `parallelTimeouts` (`failedTests`, `timedOut`, `parallelJobs`) is present
  when at least two attempts overlapped and more than half of the failed
  tests ran out of time (see the load hint in [the CLI reference](cli.md)).
  It is additive in run result version 2 and run status 2, absent otherwise
  and in results written before it, and does not affect `outcome`.
- With `--pass-env`, `passEnv` names the listed variables: `forwarded`
  (set in the caller's environment) and `unset` (not forwarded), both
  sorted, never values, at most 64 names together, with `omitted` counting
  the rest. It is additive in run result version 2 (and in run status 2 and
  run repeat 1), absent without `--pass-env` and in results written before
  it, and does not affect `outcome`. A saved record that is not this
  bounded name list is withheld when read back.
- `projectSettings` (`path`, `sha256`) identifies the committed project
  settings file whose defaults the run used (see
  [Project settings](cli.md#project-settings)). It is additive in run result
  version 2 and run status 2, absent when the project has no such file and
  in results written before it, and does not affect `outcome`.
- Results written by CLI 0.1.1 or earlier have no `version`; `9l result`
  fills in version 1 fields from the persisted plan and receipts.
- For [9lives device agents](device-protocol.md), `iosRuntimes` and
  `androidRuntimes` entries include `deviceProtocol` and `agentSHA256`.
  Version 2 receipts keep the required `appium` and platform driver
  (`xcuitest` or `uiautomator2`) strings empty on these runs. The SDK
  runtime frame must supply exactly one driver identity. Native Android
  accepts only emulator records.
- Each receipt that did not pass carries `failureSummary`: a `stop` token
  for why the attempt ended, the `failedTests` count and up to 20 metadata
  entries (class, status, failed step, target operation and stop reason,
  setup classification, hashed test ID). It never holds titles or error
  text and is present without `--failure-details`; receipts written before
  it have none. See [cli.md](cli.md).

- Each validated receipt lists its tests in `tests` (status, failure
  class, and where available the hashed test ID, title and duration), at
  most 2000 with `testsTruncated`. It is additive in receipt version 2;
  receipts written before it, and attempts that did not validate, have
  none. Hosts must read counts from `executedTests`, `failureCount`,
  `skippedTests` and `flakyTests`, not from the length of the list. See
  [cli.md](cli.md).

- `9l run --group config` plans jobs with `group: "config"`, the requested
  files in `specs` (`spec`, `input`, `lines`) and `timeoutMs`, the bound of
  the whole invocation. For these jobs and their receipts, `spec` names the
  config file, or the project directory when it has none, not a test file.
  The receipt's `specs` holds one entry per requested spec whatever happened
  to the attempt (`status`, `executedTests`, `skippedTests`, `failureCount`,
  and where they apply `partialTests`, `flakyTests`, `notRunTests`,
  `incomplete` and `reason`), and
  entries marked `unrequested` for other files Playwright ran. `tests` and
  `failures` entries carry `spec`. The counters of the run result count
  jobs, so read `specs` for the number of files. A `failed` receipt with a
  requested spec in `error`, or marked `incomplete`, makes the run
  `incomplete`. `tests` entries with `status` `skipped` and `notRun` have no
  outcome: no skip explains them. All of these fields
  are additive in plan version 1 and receipt version 2 and absent without
  `--group config`.

- A validated receipt lists its tests' annotations in `annotations` (`test`,
  `type`, `description`), at most 100, the tests' own before Playwright's
  built-in ones (`skip`, `fixme`, `fail`, `slow`, `serial`).
  `annotationsTruncated` is `true` when the report had more and some were
  left out; it is additive in receipt version 2, and receipts written
  before it never set it, even when their list was cut. See
  [cli.md](cli.md).

- An authored `9l-partial` on a passing final Playwright attempt contributes
  to the optional receipt count `partialTests`, independently of any
  annotation or test-list cap. An otherwise passing job has `status: "partial"`
  and `failureSummary.stop: "authored_partial"`; it contributes to the optional
  run counter `partial` instead of `passed`. The process exit code and
  `validated` still describe the underlying evidence. An otherwise passing
  run with a partial job has `outcome: "incomplete"` and `complete: false`.
  A proven test failure still yields `outcome: "failed"` when every planned
  job ran and there is no other reason for the run to be incomplete.
  These fields and the opt-in receipt status extend version 2. Per-test
  `tests[].status` continues to describe Playwright's own outcome. The
  portable execution receipt uses verdict `unknown` for a partial job
  and counts partial passes under `counts.errors`.

- With `9l run --verify`, a receipt lists the engine's independent
  postcondition checks in `verifications` (`id`, `outcomeId`, `method`,
  `result`, `reason`, `httpStatus` and `observedBy`, always `engine`) and
  the checks file's digest in `verificationSha256`. `result` is `verified`,
  `contradicted`, `unreachable` or `not_run`. Both fields are additive in
  receipt version 2 and absent without `--verify`. `verifiedAssertions`,
  which was always 0, is then the number of verified checks;
  `assertionCoverage` stays `unknown`. See [verify.md](verify.md).
- `--verify` is opt-in and widens two meanings only for runs that use it. A
  receipt with `status` `failed` may have `failureCount` 0 and no failed
  goal: its `failureSummary.stop` is `verification_contradicted`, and the
  run's `outcome` is `failed` (exit 1), because the engine observed an
  answer that contradicts a declared postcondition of a test that reported
  itself passed. A validated receipt may have `status` `error` with exit
  code 0 and no failed test: its stop is `verification_incomplete` or
  `verification_changed`, and the run is `incomplete` (exit 3). Hosts that
  never pass `--verify` see no change, so the versions stay 2. A host that
  passes it must not assume that `outcome` `failed` implies a failed test.

### Goal-provider egress

Runs configured with a real `--goal-provider` include an optional
`goalProviderEgress` record in the persisted result. The run ID binds it to
its attempt receipts. The record includes the selected provider and the
configured hostname and model when known. A unique provider-reported model
can supply the model when there is no configured model. Agent CLIs own their
routing, so their host is omitted. Individual decision receipts can record
the models and request counts reported by the provider.

`decisionCount` counts decisions reserved for the provider, including failed
and interrupted decisions. A decision can make zero or multiple requests.
`decisionsWithUsage` counts decisions with a complete usage record.
`inputTokens` and `outputTokens` sum those known decision counts. A zero
total with zero metered decisions means usage was unavailable. Jev also
reports request-level coverage separately in `jevUsage`.

`estimatedCostMicros` is the input and output estimate for metered
decisions when both caller-supplied rates are available. Otherwise, Jev
reports `estimatedInputCostNanoUSD` when its published input rate can be
applied. Estimates cover measured usage and can be partial. The record
omits prompts, answers, page content, and request URLs. Scripted goals
produce no egress record. Goal completion remains unverified.

## JUnit report

`9l run --junit <file>` and `9l result <run-id> --junit <file>` write a JUnit
XML document built only from the run result. It is for CI dashboards and is
not a versioned contract: hosts that decide on a run should read `outcome`
and the exit code. What a consumer can rely on:

- `<failure>` is a failed test that reached the behavior, `<skipped>` a
  skipped test, and `<error>` anything that left the result unproven: a
  setup- or environment-classed failure, a goal that did not complete, an
  attempt without validated evidence, a canceled or timed-out attempt, a
  test of a grouped run that never ran, or an input the plan skipped.
- An attempt that did not validate contributes no passing testcase.
- A partial job contributes a job-level `<error>` with type
  `authored_partial`. A failed job with partial passes also includes a
  job-level error for those passes alongside its failed test cases.
- With `--verify`, each independent check is a testcase named `verify <id>`:
  passing when verified, `<failure>` when contradicted, `<error>` when
  unreachable or not run.
- A run whose `outcome` is `incomplete` always contains at least one
  `<error>`; a run whose `outcome` is `passed` contains none, and no
  `<failure>`.
- A spec `--changed-since` did not select is a `<skipped>` testcase whose
  message starts `not selected:`: in its own testsuite when its job ran,
  and in a `9l not selected` testsuite when it was deleted. A run whose
  `outcome` is `empty` contains no `<error>` and no `<failure>`; when
  nothing else is listed, it holds one skipped `run outcome` testcase.
- The file is replaced atomically. A path that cannot be used exits 2
  before any test process starts. A report that cannot be written after the
  run turns exit 0 into 3 and leaves exit 1, 2 and 3 as they are;
  `9l result --junit` likewise exits 3 instead of 0.

The mapping is in [cli.md](cli.md).

## Run page

`9l run --view <file>` and `9l result <run-id> --view <file>` write an HTML
page of one run for a person to read. It is not a contract: its markup and
wording can change in any release, and a host must not parse it. It follows
the JUnit report's rules for the path and the exit code, and it never shows
a result that is not complete as passed. See [cli.md](cli.md).

## Schemas and versioning

JSON Schemas (draft 2020-12) are generated from the Go output types and
checked by `go test ./cmd/9l`. Separately, `npm run smoke:contracts` uses
Python `jsonschema==4.26.0` to validate real CLI, receipt and event documents
against the schemas below except `run-repeat`. Screen inspections come from a
stand-in `adb` and a recorded iOS page source, not a device, and are not checked
on Windows. It validates `9l scan --sarif`
against the OASIS SARIF 2.1.0 schema and rejects invalid version, outcome, required
field, receipt status and attribution-count mutations and mistyped goal
decision `requests` and `model` fields. CI requires this
independent validation in the SDK job:

| Output | Schema |
| --- | --- |
| `9l version --format json` | [version.schema.json](contracts/version.schema.json) |
| `9l driver install`, `list` or `doctor` with `--format json` | [driver.schema.json](contracts/driver.schema.json) |
| `9l plan --format json` | [plan.schema.json](contracts/plan.schema.json) |
| `9l run` / `9l result --format json` | [run-result.schema.json](contracts/run-result.schema.json) |
| `9l status --format json` | [run-status.schema.json](contracts/run-status.schema.json) |
| `receipt.json` | [receipt.schema.json](contracts/receipt.schema.json) |
| `events.jsonl` line | [progress-event.schema.json](contracts/progress-event.schema.json) |
| `9l run --repeat N --format json`, and `repeats/<batchId>.json` in the receipt directory | [run-repeat.schema.json](contracts/run-repeat.schema.json) |
| `9l faults --scenarios <file>` (input) | [fault-scenarios.schema.json](contracts/fault-scenarios.schema.json) |
| `9l faults --format json` | [fault-result.schema.json](contracts/fault-result.schema.json) |
| `9l scan --format json` or `--json <file>` | [scan-result.schema.json](contracts/scan-result.schema.json) |
| `scan_url` MCP tool | [scan-observation.schema.json](contracts/scan-observation.schema.json) |
| `9l inspect <url> --format json`, and the `inspect_page` MCP tool | [inspect-result.schema.json](contracts/inspect-result.schema.json) |
| `9l inspect --android` or `--ios` with `--format json`, and the `inspect_screen` MCP tool | [inspect-screen-result.schema.json](contracts/inspect-screen-result.schema.json) |
| `.9lives/memory/baselines/<key>.json`, and `9l baseline show` | [accepted-baseline.schema.json](contracts/accepted-baseline.schema.json) |
| `9l assess` on one spec | [assess.schema.json](contracts/assess.schema.json) |
| `9l assess` on several specs, a directory or a pattern | [assess-suite.schema.json](contracts/assess-suite.schema.json) |
| `9l env inspect --format json` (experimental) | [env-inspect.schema.json](contracts/env-inspect.schema.json) |

Four more schemas describe documents of the
[application-environment contract](app-environments.md). `9l env inspect`
drafts and reads recipes, and the experimental
[local lifecycle](app-environments.md#run-it-locally) prints the other three
with `--format json`; `9l env prepare` puts the preparation in the
`preparation` member of an envelope, beside the `id` for `9l env discard`.
`9l version` lists none of them:
[recipe](contracts/app-environment-recipe.schema.json),
[approval](contracts/app-environment-approval.schema.json),
[preparation](contracts/app-environment-preparation.schema.json) and
[lifecycle record](contracts/app-environment.schema.json). Unlike the outputs
above they are closed: an unknown member is an error, and any new field needs
a new version.

### Scan and inspection documents

These four documents are closed too, so a misspelled or foreign member is an
error. Validate a document with the schema of the release in its `tool.version`: a
later release may add an optional member and keep the version. `evidence`,
`metrics`, `scoring` and the baseline's own findings in `delta.fixed` and
`delta.notCompared` stay open. The schema also ties members to the verdict: a
`PASS` has complete coverage, a complete comparison if a baseline was given and
no violation, a `FAIL` names its violations, and `delta` is present exactly when
`comparison.baseline.matchedBy` is not `none`.
An [accepted baseline](scan.md#accept-a-baseline) is closed as well. 9l also
refuses one whose key does not match its context, or whose debt has no valid
reason or date, which the schema does not state.
`--baseline` accepts version 1 and results written before the version existed,
and refuses any other version with exit 2 rather than treating it as empty.

| Document | Listed as | Compatibility |
| --- | --- | --- |
| Scan result | `scanResult` | Accepted by `--baseline` when it has the version of this `9l` or, saved by an older release, none. `comparison.context` has its own `version` and `rules`: when they differ the file is read, but the comparison is [incomplete](scan.md#compare-previews) and no finding is called fixed |
| `scan_url` result | `scanObservation` | The evidence of a scan without `scope`, `summary`, `limitations`, `policy` or a verdict; `comparison.context` holds the viewport and limits. Accepted by `--baseline` like a scan result |
| Page inspection | `inspectResult` | Read by no `9l` command. Refused as a baseline |
| Screen inspection | `inspectScreenResult` | Read by [`9l assess --screens`](test-assessment.md#test-ids-against-inspected-screens), which accepts this version and files from before it was stated, and refuses any other with exit 2 |

Each has `tool`: the `9l` version and the browser helper's protocol version. An
inspection also has:

- `scope`: what was asked for. For a page that is the viewport, whether forms
  and the accessibility tree were requested, and whether a storage state was
  given; for a screen, the Android package. It names no device or file;
- for a page, `coverage`: `domSettled`, and the `status` of the `headings`,
  `controls`, `forms` and `accessibility_tree` parts (`completed`,
  `incomplete` with a `reason`, or `not_run` when not requested). `complete` is
  false when a requested part is incomplete, for example because Chromium's
  accessibility tree could not be read and names are estimates. At most 250
  controls and 300 tree nodes are listed; `total` above `examined` says that
  more exist, and does not make a part incomplete;
- for a screen, `truncated` and `testIdsTruncated` when more exists than is
  listed.

A page inspection does not record the HTTP status, so an error page is
inspected like any other. A result that does not have the published shape, or
whose counts disagree, is not returned in any format: `9l inspect` exits 3 and
an MCP tool returns an error.

Every top-level object carries an integer `version`, pinned with `const` in
its schema and listed under `contracts` in `9l version --format json`.

- Required fields are always present. Optional fields may be absent.
  Arrays, maps and objects without `omitempty` in Go may be `null`; the
  schemas say so.
- Adding a field, or a value to an open string field, keeps the version.
  Removing or renaming a field, changing its type, adding a value to a closed
  `enum`, or changing a field's meaning increments the version.
- Consumers should ignore unknown fields and reject versions they do not know.

Receipt, run result and run status are version 2 from 0.6.0-beta.2: the
experimental Android runtime record gained required fields (the targeted
display, posture and installed build identity), so a version 1 validator
would reject them. A run result or status embeds receipts, so all three move
together. Plan, progress event and version stay at 1.

The portable `execution-receipt-1.0.json` beside each receipt follows the
platform's `execution-receipt/1.0` schema, and `9l.engine/1` is the SDK bridge
protocol in [SDK bridge](sdk-bridge.md); neither is redefined here.

After an intended change to an output type, regenerate the schemas:

```sh
NINELIVES_UPDATE_CONTRACTS=1 go test ./cmd/9l -run TestPublishedContractSchemasMatchOutputTypes
```
