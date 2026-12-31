# CLI reference

- `9l plan`: resolve Playwright specs before launching any process and explain
  every skipped input.
- `9l run`: execute planned jobs with a run-wide budget, bounded concurrency,
  attempt limits, per-job/shared deadlines, and process-tree cancellation.
- `9l status`, `9l result`, and `9l cancel`: inspect or control a foreground
  run from another terminal using its persisted run ID.
- `9l gc [--dry-run] [--receipt-dir DIR]`: reclaim private scratch and mark
  stale runs interrupted. See [Interrupted runs](#interrupted-runs).
- Execution receipts: legacy `receipt.json` plus additive strict
  `execution-receipt-1.0.json`, with redacted stdout/stderr evidence under
  `.9lives/receipts/<run-id>/<job-id>/<attempt-id>/`. `receipt.json` is the
  commit point: if it cannot be written, the canonical export is removed too.
- Controlled environment: test processes inherit only what a browser test
  runner needs to start and reach the network (`PATH`, `HOME`, temp and locale
  variables, `DISPLAY`/`WAYLAND_DISPLAY`, `XDG_*`, `PLAYWRIGHT_BROWSERS_PATH`,
  proxy and CA-certificate variables). Application settings and credentials
  are forwarded only when named: `9l run tests/ --pass-env BASE_URL,TEST_USER`.
  Values are read from the caller's environment and never written to the plan
  or receipts. After a worker environment is prepared, the result records
  the listed names in `passEnv`. The lists are `forwarded` (including empty
  values), `unset`, `withheld` (service credentials and the reserved
  `NINELIVES_DEVICE_REUSE`), and `overridden` (by job, service, or runner
  settings). If workers disagree, each name appears
  once, with precedence in this order: withheld, overridden, unset, forwarded.
  The lists are sorted and capped at 64 names total in that same order.
  `omitted` counts excluded names, including names too long or unsafe to
  display. The record carries only names and has no effect on the verdict.
  `9l run`, `9l result`, and `9l run --repeat` show it in text and JSON.
  A repeat summary uses the first available member record. The JSON from
  `9l status --format json` includes it under `result.passEnv` once the
  terminal result is saved.
- Visual mode: `9l run --headed` shows the browser while tests run (both
  adapters; Playwright's own `--headed` flag, which overrides `headless` in the
  config). Headed runs execute one job at a time unless `--workers` is given,
  so windows do not pile up. Linux needs an X11 or Wayland display; without one
  the run is refused before planning, so use `xvfb-run -a 9l run --headed ...`
  on a headless machine. Headed mode changes only how the browser is shown,
  never what is asserted or how evidence is validated. To slow actions down
  while watching, set `use: {launchOptions: {slowMo: 250}}` in the project's
  Playwright config: a config's `launchOptions` replaces any value a fixture
  library sets, so 9l does not offer a flag that could be silently ignored.
- Test selection: `9l run tests/login.spec.ts:12` runs only the test at that
  line (Playwright's `file:line` filter), and `--grep <regexp>` /
  `--grep-invert <regexp>` pass Playwright's title filters to every job.
  The plan shows each job's `selection`, the receipt's evidence command
  records the filter, and a selection that matches no test leaves the run
  incomplete with a reason naming the selection, never green. With `--sdk`
  the reason also names a spec that failed to load, because the engine
  protocol does not tell the two apart.
- Use `9l plan --changed-since origin/main` or `9l run --changed-since
  origin/main` to select Playwright specs from the Git working tree by
  comparing it with the merge base of the named ref and HEAD. The selection
  includes committed changes, staged and unstaged changes, and untracked
  specs that Git does not ignore. The plan explains skipped specs, such as
  specs over `--max-jobs`, which make the run incomplete. A deleted spec is
  listed as `NOT SELECTED` instead: it has no test left to run and does not
  make the run incomplete. A changed spec in which the Playwright config and
  its projects select no test, such as one a second config owns, runs as a
  job; when its own report shows no test found and no error loading it, the
  job ends `not_selected` instead of `error`, and the verdict comes from the
  other specs. `--config` and `--project` still decide what the config is.
  A title or line filter (`--grep`, `--grep-invert`) that matches nothing in
  a changed spec still leaves the run incomplete, and a spec named
  explicitly keeps that rule as well. A run that selects nothing (no spec
  changed, only deletions, or only specs the config does not select) is
  incomplete (exit 3) by default. Add `--allow-empty` to end it with outcome
  `empty` and exit 0 instead: the text result says `EMPTY: --changed-since
  selected no spec to run`, and the JSON never says `passed`, because no
  test ran. `--allow-empty` requires `--changed-since` and cannot be
  combined with `--repeat` or `--verify`. A skipped input still makes the
  run incomplete with `--allow-empty`. The flag replaces positional specs,
  directories and globs.
- Use `9l run --events ndjson` for live progress from a single executing
  run. Each stdout line is one metadata-only event. Read the persisted
  result with `9l result <run-id> --format json` using the run ID from the
  events and the same receipt directory. See the [machine-readable contract](contracts.md#live-progress).
- Independent postcondition checks (experimental): `9l run <one spec>
  --verify <checks.json>` makes the `9l` process probe the HTTP
  postconditions declared in a reviewed checks file, after the test process
  tree has stopped, and record each as `verified`, `contradicted`,
  `unreachable` or `not_run` in the receipt's `verifications`. Nothing about
  the checks is passed to the test process. A test that reported itself
  passed is `failed` (exit 1) when a check is contradicted and incomplete
  (exit 3) when a check could not be completed or the checks file changed
  during the attempt; a failing test stays failed. The run must plan exactly
  one job, and a malformed checks file is a usage error (exit 2) before
  anything runs. The text output names each check and its result. It covers
  only state an HTTP `GET` or `HEAD` can reach; see [Verify](verify.md) for
  the file format, bounds and limits.
- Readiness: `--wait-for <url|host:port>` (repeatable) waits, inside the
  started run and before any test process starts, until an http(s) target
  answers without a server error (a status below 500 other than 429) or a
  host:port accepts a TCP connection, polling every 500 ms for
  `--wait-timeout` (1s to 30m, default 1m). A target still not ready when
  the wait timeout passes leaves the run incomplete (exit 3): no test
  process starts, and each planned job gets an error receipt reading `not
  started: --wait-for target not ready (environment): <target> was not ready
  after 1m0s: dial: connection refused`, so `9l result` and `9l status` read
  the run back and an application that never came up is not reported as
  failing tests. The wait counts against `--deadline`, and `9l cancel` or
  Ctrl-C during it reports the run canceled, like any canceled run. A
  target is named only as `scheme://host:port` or `host:port`, never with
  its path, query, fragment or credentials; the reason is an HTTP status, a
  network error code, `no such host` (the resolver said the name does not
  exist), `dns lookup timed out`, `dns lookup failed` (any other resolver
  failure, such as SERVFAIL, which does not say whether the name exists),
  `timed out`, `certificate not trusted` or `tls handshake failed`.
  An https target with a self-signed certificate is not trusted and never
  becomes ready; wait for its `host:port` instead, which
  checks only that it accepts connections. The host is a name, an IPv4
  address or a bracketed IPv6 literal (`[::1]:8080`, `http://[fe80::1%25en0]/`);
  any other host with a colon, such as `http://localhost:80:90`, is a usage
  error. `plan` and `--dry-run` validate the targets but do not wait.
- Retries: `--attempts <n>` is 9l's own retry of the whole job, with a receipt
  per attempt. The project's Playwright `retries` still apply inside each
  attempt, so a failing test can run several times within one receipt.
  `--retries <n>` (0–10) replaces that setting for every job; `--retries 0
  --attempts 2` gives Go the whole retry policy and its evidence. Either way
  the receipt records `flakyTests`, the tests that failed and then passed on
  a Playwright retry inside the attempt, and `9l run` / `9l result` print
  `N test(s) passed only on a Playwright retry inside this attempt` under the
  job, so a flaky pass is not read as a clean one. Target jobs (`--target`)
  already run without retries and refuse `--retries`.
- Flake measurement: `--repeat <n>` (1–1000) runs the same job that many
  times, one complete run after another, and reports how often it passed.
  Each member is an ordinary run with its own run ID, result and receipts.
  The batch needs `--deadline`, which bounds it as a whole; each member gets
  what is left, and the deadline or a cancellation ends the batch after the
  member it stopped, with a partial result. Repeats measure single attempts,
  so `--attempts` above 1 is refused, and Playwright runs with `--retries 0`
  unless `--retries` names another count: a retry would hide the failure
  being counted. `--junit`, `--view` and `--verify` describe one run and are
  refused.
  `--label "1s pre-tap wait"` names the batch, to compare experiment arms.
  The aggregate (`--format json`, and `repeats/<batchId>.json` in the receipt
  directory; [schema](contracts/run-repeat.schema.json)) gives the pass rate,
  each member's run ID, outcome and category, and a histogram of categories:
  `passed`, or the failure summary's metadata tokens (stop, class, step,
  operation, reason, `@control`), never messages, titles or app text. Its
  outcome is `passed` only when every requested member ran and passed,
  `failed` when any member failed, otherwise `incomplete`; the exit code
  follows it (0, 1, 3).
- Whole suites: `9l run tests/ --group config --timeout 30m` plans one job
  per Playwright config instead of one per spec. All selected specs of a
  config run in one invocation, so its `globalSetup`, `globalTeardown` and
  `webServer` run once and its own `workers` and `fullyParallel` apply.
  `--workers` still limits how many jobs run at once. Specs share a job when
  their default jobs would use the same project directory and config.
  `--project` narrows the invocation; several projects stay in one job.
  - `--timeout` bounds the whole group, not each spec, so raise it from its
    5m default for a long suite. `9l plan` prints the effective bound: the
    timeout, or `--deadline` when that is shorter. A group that runs out of
    time has no report, so all its specs end `timed_out`. `--attempts` runs
    the whole group again.
  - The job is named by its config file. Its receipt lists every requested
    spec in `specs` with a status, test counts and a reason, and each entry
    of `tests` and `failures` names its `spec`. The text result, `--junit`
    (one suite per spec) and `--view` show the same; the text heading of a
    failure starts with its spec, as in `✗ tests/cart.spec.ts › total`,
    because specs can fail in one shared helper. Files that ran without
    being requested, such as a project dependency's setup file, are listed
    as such.
  - A spec without a complete outcome leaves the run incomplete (exit 3),
    also when a test failed: no test matched, every test was skipped, a
    requested line has no test, or selected tests never ran or finished,
    after `maxFailures` or a failure earlier in their serial block. Such a
    spec is an `error`, or stays `failed` when a test in it failed. The
    receipt then marks it `incomplete` with `notRunTests`, and each of those
    tests `notRun`; JUnit reports them as errors. Tests their author skipped
    stay skipped. Without `--group config`, a failed spec with such tests
    is `failed` (exit 1).
  - A failed `globalTeardown` takes back every pass in the group. A report
    that lists a test twice, or one without its reporter ID, is refused;
    projects and `repeatEach` are not duplicates.
  - Specs in a group affect each other more than separate jobs do. One spec
    that fails to load stops the invocation, and no spec in it gets a test
    outcome. The receipt still lists at most 20 failures with details and
    2000 tests per job. A very large report can exceed `--max-output-bytes`
    (4 MiB by default); the error says so.
  - It runs ordinary Playwright only. `--sdk`, `--target`,
    `--isolation-check`, `--verify` and `--agent-provenance` are refused with
    it (exit 2). MCP runs are not grouped.
- Isolation checks: `9l run tests/ --isolation-check --deadline 2m` runs
  selected specs together under each shared Playwright configuration, then
  runs each eligible spec in a fresh Playwright invocation with one worker.
  Solo runs use one attempt and zero Playwright retries. The grouped run
  uses the requested retry policy. `--timeout` applies to each attempt and
  `--deadline` applies to the whole check.
  The grouped run supplies the exit code, `9l result`, and `--junit`.
  The advisory report is printed with the result and stored as
  `isolation.json` in the grouped run's receipt directory. With
  `--format json`, it appears in the `isolation` field.
  The report gives both receipt paths, Playwright test identifiers hashed
  across both runs, and the observed order in which tests began. A
  `co-location-dependent` result means the test outcome differed between
  the two executions. The report accounts for interrupted observations,
  exhausted budgets, and specs whose declared project dependencies or
  teardown prevent execution alone. Each attempt uses private Playwright
  output. The check uses Playwright's scheduling and records its order.
  Real Android targets use the existing grouped target lease and skip the
  solo phase because compatible initial app state and safe device
  selection cannot be established. Experimental iOS Simulator comparisons
  require an owned simulator and matching recorded app and runtime
  metadata across the pair.
- `--device-reuse fresh|batch` overrides the SDK setting for owned native
  agent targets. One spec declares one test per flow. See [native batch
  reuse](native-batch.md) for admission, deadlines, receipts and migration.
- Config and projects: `--config <file>` runs the specs with that Playwright
  config instead of the one Playwright finds (with `--sdk` it replaces the
  detected config), and `--project <name>` (repeatable, up to 16) runs only
  those configured projects, for example a second instance of the app on
  another `baseURL`. Both are recorded in each job's `selection` and the
  receipt's evidence command. A spec the config finds no tests in is
  incomplete with a reason naming the config file and its `testDir`; an
  unknown project is incomplete with Playwright's own "Available projects"
  line.
- Project reporters: `9l run` reads Playwright's JSON reporter as evidence,
  which replaces the reporters in the project's config. `--reporter html`
  (comma-separated names or module paths, up to 8) adds them back beside the
  evidence reporter, so the HTML report is still written; `json` is reserved.
  Traces and screenshots do not need this: they follow the config's `use`
  settings either way.
- Live output: `9l run --show-output` streams each test process's stdout and
  stderr (a spec's `console.log`, configuration and hook output, Playwright's
  own reporter output) to 9l's stderr while it runs, with or without `--sdk`.
  Each line is prefixed with its job and stream, such as
  `[job-001 stdout] `, so parallel workers stay readable. stdout is untouched,
  so `--format json` still prints only the result there. It is off by
  default, also in CI; only the flag turns it on, and under `CI` 9l prints one
  line saying the stream goes into the CI log. The stream is never persisted:
  receipts, `stdout.log`, `stderr.log`, `events.jsonl`, run results and MCP
  responses are the same with and without it, and it is never evidence.
  Terminal escape sequences and control characters are removed and the
  evidence redaction (tokens, passwords, authorization headers, URL
  credentials) is applied to every line, but that redaction is best effort:
  application data and secrets in other shapes pass through, so treat the
  stream as private and do not publish it or paste it into an issue. A line
  longer than 16 KiB is split, which can also split a secret past redaction.
  The stream never holds a run back: when the terminal or pipe reading 9l's
  stderr falls behind, 9l drops output and prints
  `[job-001] [9l: N bytes of output dropped]`. A line that lost a part is
  dropped as a whole. When an attempt ends and its
  queued lines have not reached stderr within two seconds, the rest of that
  attempt's lines are skipped with
  `[job-001] [9l: the rest of this attempt's output was not shown in time]`,
  and later attempts still stream. A stderr that fails, or a single write to
  it stuck for a second or more, turns the stream off for the rest of the
  run. None of this changes any result. With `--sdk`, 9l's engine reporter keeps
  worker output out of Playwright's own printing, so a spec's `console.log`
  reaches the stream only through a terminal reporter (`list`, `line` or
  `dot`); output from the config, `globalSetup` and a `webServer` shows
  without one, and 9l prints a reminder when none is given. Use
  `9l run tests/login.spec.ts --sdk --reporter list --show-output`, which
  also shows Playwright's per-test lines. Plain runs show a spec's console
  output without an extra reporter. Not available on `plan`, `prove`,
  `confirm`, `heal` or MCP tools.
- Test annotations: receipts carry each test's annotations from its last
  attempt (`annotations`: test title, type, description; up to 100 per job,
  descriptions capped at 256 bytes and redacted), including ones a test pushes
  at run time, such as a note that it returned early on an older build. `9l run`
  and `9l result` print them under the job as `note  <test> — <type>:
  <description>`, except Playwright's own `skip`, `fixme`, `fail`, `slow` and
  `serial` (on every test of a serial block), which stay in the receipt only.
  Within the 100, the tests' own annotations are kept first and built-in ones
  fill only the room left, in report order; `annotationsTruncated` is `true`
  when the report had more and some were left out. When the tests' own
  annotations alone fill a truncated list, the summary says that more may
  have been left out. A passed job with such a note may not have exercised
  everything its tests can check. With `--sdk`, annotations need
  `--failure-details`, because the engine protocol carries no titles.

  Use the exact type `9l-partial` when a test intentionally returns after
  exercising only part of its intended behavior:

  ```ts
  if (visibleIcons === 0) {
    test.info().annotations.push({
      type: '9l-partial',
      description: 'This build has no live icons to check',
    });
    return;
  }
  ```

  A passing final attempt with this marker counts once in the receipt's
  `partialTests`, even if the bounded annotation list omits the marker.
  An otherwise passing job is marked `partial`. A run with a partial job
  and otherwise passing jobs is `incomplete` (exit 3). A real test failure
  still produces a failed receipt and exit 1 when the plan has no other
  reason to be incomplete. The marker leaves Playwright's own statuses,
  retries, skips and expected failures as they were. With `--sdk`, the
  marker is interpreted only with `--failure-details` and a readable,
  untruncated Playwright JSON report that agrees with the engine's test
  counts.
- Assertion steps: with `--sdk`, the receipt records `reportedAssertions`,
  the assertion steps the worker reported as passed in each executed test's
  last completed attempt, and `passedWithoutAssertions`, the tests that passed
  while reporting none. A retrying assertion (`expect.poll`, `toPass`) counts
  once, including the assertions inside it. `9l run` and `9l result` print `N passed test(s)
  reported no assertion step` under such a job. These are the worker's
  report, not verified coverage: `assertionCoverage` stays `unknown`. The
  same stream gives `runtimeExpectedFailures`, failed tests that count as
  expected only because `test.fail()` ran during the test, and
  `skippedAfterAssertions`, skipped tests that had already reported a passed
  assertion step; both are printed under the job and neither changes the
  status. See [results relabeled while the test ran](sdk-bridge.md#results-relabeled-while-the-test-ran). Without
  `--sdk`, Playwright's JSON reporter carries only `test.step` steps, so the
  counts are absent. See [sdk-bridge.md](sdk-bridge.md).
- Native Android and iOS drivers record setup observations in `targetSetup`.
  For example, a locked Android phone produces `setup blocked: device-locked`
  in `9l run` and `9l result`. An explicit `setup_*` stop has class `setup`
  with `--failure-details`. An interrupted startup can include the last
  observed phase even when the device state is unknown. The test has yet to
  establish whether the application works. With the driver's
  opt-in diagnostics, a failed operation also records `targetDiagnostics`
  (timing, requested point, viewport, window counts), printed as
  `diagnostic <operation>: ...`. See [Android](android-driver.md).
- Which layer failed: with `--sdk --target android:<alias>` or
  `ios:<alias>`, after a failed operation the driver probes the automation
  server, the device agent and the accessibility tree while the session is
  still up. The receipt records `targetLayers`, and `9l run` and `9l result`
  print `layer <layer> (<operation> <reason>): ...` under the job with what
  each probe observed: `automation`, `app-accessibility`, `test`, `app` or
  `unknown`. See [which layer failed](targets.md#which-layer-failed).
- Native resources left by a stopped worker: a registered iOS Simulator
  lives outside the worker's process tree. When a worker ends without
  releasing one, the engine removes it and the receipt lists the result as
  `targetCleanup` (`removed`, `absent` or `unconfirmed`). An attempt with an
  unconfirmed entry cannot pass. See [iOS](ios-driver.md).
- Load hint: `9l run` starts up to `min(CPUs, 8)` jobs at once by default.
  When at least two attempts overlapped in time and more than half of the
  run's failed tests ran out of time, the text result adds `Load: N of M
  failed test(s) ran out of time while K jobs ran at once` with the advice
  to rerun the failed specs with `--workers 1` or `--isolation-check`, and
  the JSON result carries `parallelTimeouts` (`failedTests`, `timedOut`,
  `parallelJobs`). A test counts as having run out of time when it hit the
  test timeout, an action or navigation timeout, or a retrying assertion's
  timeout (Playwright's `Timeout: <n>ms` line, or `expect.poll`'s). An
  assertion that compared a value, and a failed test the receipt does not
  list, are not counted. `K` is measured from the receipts' start and finish
  times. The hint changes no verdict or exit code.
- Failed tests: below each failed job, `9l run` and `9l result` name every
  failed test (up to 20 per job) with its failing line, the first lines of its
  error and the files Playwright attached to it, such as `error-context.md`
  (the error, an ARIA snapshot of the page and the source with the failing
  line marked), screenshots and traces. The receipt's `failures` field holds
  the same, with the error capped at 1 KiB and redacted, plus Playwright's
  `expectedStatus` for the test and the `status` of its last attempt. A
  `test.fail()` test that passes is a failure in Playwright's model and in
  9l's counts, but it has no error: it is listed with `⚠` instead of `✗`, the
  message `Expected to fail, but passed.`, `expectedStatus` `failed` and
  `status` `passed`, and the receipt's `validation` text counts such tests.
  A `test.fail()` test that fails is an expected outcome and counts as passed,
  also for `heal` and `confirm`. Each failure carries a `class`, read from
  Playwright's structured status and its own error prefixes, never from the
  message text: `assertion` (an `expect` failed), `timeout` (the test's time
  budget ran out), `action-timeout` (one action or navigation timed out),
  `environment` (navigation failed with a Chromium `net::ERR_*` or Firefox
  `NS_ERROR_*` code: connection refused, name not resolved, certificate
  rejected), `unexpected-pass`, or `other` when the error has no such mark,
  such as a test's own thrown error or a WebKit navigation failure. The text
  output shows the class after the failing line, as `[environment]`, so a
  target that never came up is not read as a broken test. An HTTP error
  status on navigation is not an error to Playwright and is not classed.
  By default the
  attachments are only referenced: they are Playwright's own files, which the
  project's next run may delete, and 9l does not retain page content unless
  asked. `--keep-attachments` copies them into the attempt's receipt
  directory with a SHA-256 digest (text redacted; at most 32 MiB per file and
  128 MiB per attempt, both before and after redaction, which can lengthen
  text; only regular files inside the project, with one exception:
  the two files of an Android driver's opt-in
  [failure capture](android-driver.md#failure-screenshot-and-view-tree-opt-in)
  in a native target's private Playwright output, referenced only when
  copied. Nothing else from that output, which is deleted with the attempt,
  is referenced or copied). The receipt
  records the request as `keepAttachments`, how many attachment files the
  listed failures reference as `failureAttachments` (inline bodies and files
  outside the project are never referenced) and how many were copied as
  `retainedAttachments`; when retention was requested and the listed
  failures reference none, such as a `test.fail()` pin that passed, `9l run`
  and `9l result` say so under the job. A run of one job writes to the
  project's own Playwright `outputDir`. A run of several jobs gives each job
  `test-results/9l-<job id>` in its project instead, because Playwright
  clears its output directory when a run starts and jobs sharing one would
  delete each other's traces; the planned command shows the `--output`
  argument. With `--sdk`
  the engine protocol carries no titles or errors by design, so failures are
  reported only with `--failure-details`: Playwright's JSON reporter then
  writes a separate private report beside the evidence stream, which explains
  failures and never validates the run.
- Failure summary: every receipt that did not pass carries `failureSummary`,
  with or without `--failure-details`. `stop` says why the attempt ended:
  `test_failed`, `goal_failed` (only a goal's own test failed), `deadline`,
  `canceled`, `invalid_evidence`, `evidence_truncated`,
  `exit_without_failure` (the process failed but no test did),
  `provenance_changed`, `not_started` or `infrastructure`, and with
  `--verify` also `verification_contradicted`, `verification_incomplete` or
  `verification_changed` (see [Verify](verify.md)). `failedTests`
  counts the failed tests in validated evidence and `tests` describes up to
  20 of them (`testsTruncated` when more failed). With `--sdk` each entry
  has the engine's SHA-256 `testId` (the one `targetSetup`,
  `targetDiagnostics`, `targetLayers` and `androidRuntimes` use for the same test), the
  failure `class` (the classes above), the `status` of the last completed
  Playwright attempt, the category of the failed `step` the failure is
  attributed to (the first failed target operation, else the first failed
  assertion, else the first failed step), the target `operation`, the
  `control` it addressed (the failed control's test ID, when that is an
  identifier: letters, digits, `_`, `.` and `-`, at most 64), its stop
  `reason` (such as `assertion_failed`, `operation_timeout`, `deadline`,
  `operation_failed`, `setup_blocked`), an unrecovered `setup` classification,
  the last observed [`setupPhase`](device-protocol.md#native-startup-diagnostics)
  when `open` failed, the `layer` a native driver probed for that step, the
  [`agentCode`](targets.md#why-the-agent-refused-a-fill) of a refused Android fill, and the
  `failedSteps` and Playwright `attempts` of the test. The class is derived
  from those facts alone: a stop reason `assertion_failed` or a failed
  `expect` is `assertion`, `operation_timeout` (the operation's own bound)
  and `deadline` (the worker deadline) are `action-timeout` even if the driver
  reported the setup state as `unknown`. A timed-out test is
  `timeout`. A `setup_*` reason or other unrecovered setup record gives
  `setup`. Other stop reasons give `other`. Without `--sdk` an entry
  keeps only the class and status of the report's failure. The summary holds
  closed tokens, counts and digests only, never titles, locations, messages,
  stack frames, page or app text, URLs, selector values, environment values
  or credentials; Go validates it as a closed record and drops an entry
  outside it while keeping the count. When a job lists no detailed failures,
  `9l run` and `9l result` print each entry, as `✗ test 1a2b3c4d5e6f
  [assertion] in assert-text: assertion_failed`. Each attempt has its own
  receipt directory, so a later run never overwrites an earlier summary.
- Test list: a validated receipt lists each test's terminal outcome in
  `tests`, at most 2000 entries (`testsTruncated` when the attempt had more;
  failed tests are kept first). An entry has a `status` (`passed`, `failed`,
  `skipped` or `flaky`: failed, then passed on a Playwright retry inside the
  attempt, which counts as passed), the failure `class` of a failed test,
  and, for a plain Playwright run, the `title` (describe path and name, with
  the project in brackets; one line, at most 512 bytes) and
  `durationMs` over all of the test's Playwright attempts. With `--sdk` the
  engine stream supplies the SHA-256 `testId`. With `--failure-details`,
  the receipt also records the title and any reported duration for tests
  Playwright's own report unambiguously identifies by the same digest.
  A spec merged across several projects in one job keeps only its digests.
  An attempt that did not validate lists no tests. Go
  validates the list as a closed record against the receipt's counts, and
  `9l result` and `9l status` withhold a saved list that is not one.
- Test titles: a test has one name in everything a run writes (the receipt's
  `tests`, `failures` and `annotations`, the terminal, `--junit` and
  `--view`), and it is the title Playwright reports, so reports of the same
  suite can be joined by name. Titles are not redacted like output: they are
  source text, and words after `token:` or `password=` in a title describe
  the test. Terminal escapes and control characters are removed, whitespace
  is collapsed, the title is cut at 512 bytes, and the password of a URL
  with user information (`scheme://user:password@host`) is replaced with
  `[REDACTED]`, the one credential a parameterized title is likely to
  interpolate.
- Run page: `9l run <specs> --view <file>` also writes one HTML page of the
  run for a person to read, and `9l result <run-id> --view <file>` draws it
  from a stored run, including one that failed, timed out or was
  interrupted. The page shows the outcome, a timeline with one bar per
  saved attempt, including earlier retries, every planned job with its
  counts, tests, failed tests and the
  lines the text result prints below it, the inputs that were skipped, the
  `--pass-env` names and the progress events. A planned job without a
  receipt is shown as unconfirmed if progress records an attempt or
  progress cannot establish its state. A result that is not complete is never
  drawn as passed. The page is a view of the saved files, not evidence, and
  not a contract: tools should keep reading `--format json`.
  Use **Failure navigation** to jump to failed tests, attempts that need
  attention, and skipped inputs. The timeline and detail links add URL
  fragments for individual jobs, attempts, and tests. The static export
  and dashboard use the same fragments for the same saved run. The static
  file uses same-document links and loads no scripts or external resources.
  A failed test's attachment that `--keep-attachments` copied is a
  download link when the page is written inside the receipt directory or
  in a directory that contains it, such as the project root; the link is
  relative, so it works while the page stays beside the receipts. A page
  written anywhere else names the copy as text. When the file a receipt
  names no longer exists as the page is drawn, the page says so. A
  framework file the project's next run deleted, or rewrote at the same
  path after the attempt finished, reads "not kept; rerun with
  --keep-attachments" instead of a path to a file that is not this run's.
  All text comes from the saved result, plan and events, is
  redacted again (test titles follow the title rule above), stripped of terminal escapes and control characters,
  shortened and escaped; paths below the working directory are relative to
  it. What a page leaves out (tests beyond 500 per attempt, events beyond
  500) is counted on it. The file is written atomically with mode 0600,
  since it holds test titles and failure messages. Path checks, `9l plan`,
  `--dry-run` and the exit code follow `--junit`: a path that cannot be used
  exits 2 before any test process starts, and a page that cannot be written
  after the run turns exit 0 into 3 and changes no other code. A page draws
  one run, so `--repeat` refuses it. A page is still written when the run's
  `plan.json` or `events.jsonl` cannot be read, and says which is missing.
  Malformed or foreign events are treated as unreadable. Reports over the
  input or 16 MiB HTML budget fail with a report error. When using both
  `--view` and `--junit`, give them different output paths.
- JUnit report: `9l run <specs> --junit <file>` also writes a JUnit XML
  report of the run, and `9l result <run-id> --junit <file>` rebuilds it
  from a stored run. It is written atomically, readable by a CI uploader
  (mode 0644), on every outcome of a run that started; a usage or setup
  error (exit 2), `9l plan` and `--dry-run` write none. The path is checked
  before any test process starts: one that names a directory, lies below a
  file or cannot be written exits 2. Missing parent directories are
  created. If the report cannot be written after the run, `9l` says so on
  stderr and exits 3 where it would have exited 0; a non-zero exit code is
  never changed. The document has one `<testsuite>` per job, from its final
  attempt, with the run, job and attempt IDs, status and counts as
  properties. Suites and classnames are named by the spec, relative to the
  working directory and with forward slashes when the spec is below it, so
  the names are the same on every machine. Each test is reported as:

  | Receipt | JUnit |
  | --- | --- |
  | Passed test | `<testcase>` |
  | Flaky test (passed on a Playwright retry) | passing `<testcase>` with the property `flaky=true` |
  | Skipped test | `<testcase>` with `<skipped>` |
  | Test of a `--group config` run that never ran or finished (`notRun`) | `<error type="not_run">` |
  | Failed test, class `assertion`, `timeout`, `action-timeout`, `unexpected-pass` or `other` | `<failure type="<class>">` |
  | Failed test, class `setup` or `environment` | `<error type="<class>">`: the test could not reach the behavior |
  | Failed test of a job whose only failures belong to a goal that did not complete | `<error type="goal_failed">` |
  | Attempt that did not validate, or ended `canceled`, `timed_out` or `error` | one `<error>` whose `type` is the failure summary's `stop` token, and no test's testcase |
  | `--verify` check, verified | passing `<testcase>` named `verify <id>` with the properties `verification=verified` and `observedBy=engine` |
  | `--verify` check, contradicted | `<failure type="verification_contradicted">` |
  | `--verify` check, unreachable or not run in a validated attempt | `<error type="verification_unreachable">` or `<error type="verification_not_run">` |
  | Input the plan skipped | `<error type="skipped_input">` in the suite `9l skipped inputs` |

  A failure's `message` is the first line of the reported error when the
  receipt has one (a plain run, or `--sdk` with `--failure-details`),
  otherwise the class with the target operation, control and stop reason
  from `failureSummary`; the element text adds the failing line and the
  bounded error. A plain run names testcases by title and reports `time`.
  In an `--sdk` run, each testcase keeps the full digest as the property
  `testId`. With `--failure-details`, matched testcases use their titles
  and report `time` when the receipt has a positive duration. Other SDK
  testcases use `test <first 12 digits of the digest>` as their names. Tests
  a truncated list left out, and the tests of a result written before
  receipts listed them, are accounted for by one testcase per outcome, such
  as `3 more failed test(s), not listed individually` (a `<failure>`), so a
  long list cannot hide a failure. Whenever the run outcome is `incomplete`
  the document contains at least one `<error>`, also when no receipt
  explains why (a run interrupted after its last job, or a planned job
  without a receipt), so a dashboard cannot show an incomplete run green.
  All text is redacted again (testcase names follow the title rule above)
  and stripped of terminal escapes and of characters XML 1.0 forbids. The report holds what the receipts hold and
  nothing more; it is not available through `9l mcp`, `prove`, `confirm` or
  `heal`.
- Honest completeness: execution and report validation are separate;
  unexplained skips, canceled, failed or unvalidated jobs prevent an overall
  green result.
- Exit codes: `run` exits 0 when every planned job passed, 1 when every job
  ran and a test failed, 2 for usage or setup errors and 3 when the run is
  incomplete. The JSON `outcome` field carries the same classification. See
  the [machine-readable contract](contracts.md) for hosts, schemas and
  `9l version --format json`.
- `9l driver install android` or `9l driver install ios` builds an experimental
  agent with your local tools. Use `--all` for both. `9l driver list` checks
  the installed files and `9l driver doctor` also checks host prerequisites.
  Both accept an optional platform. All three support `--format json` and
  `--paths`. See [driver setup and exit codes](device-protocol.md#install-and-check-drivers).
- `9l star`: print the GitHub repository URL and, in an interactive terminal,
  open it in the browser. `9l star --gh` stars `Quality-Max/9lives-runner`
  through the GitHub CLI's own login (`gh api --method PUT /user/starred/...`); nothing else in 9l stars or calls GitHub
  for this. Help, `9l version` and a passing text `9l doctor` end with a
  one-line `9l star` hint on stderr, shown only when both stdout and stderr
  are terminals and `CI` is unset. JSON, receipts, MCP and piped output never carry it; set
  `NINELIVES_NO_HINTS=1` to turn it off.
- `9l assess`: advisory source assessment of a spec, or a combined report for
  several specs, a directory or a quoted pattern, optionally against a shared
  requirements contract (`--requirements`); `--titles` adds literal test titles
  for local use. Text output sums analysis limits in one line per file,
  counted per code; `--limits` lists each limit location instead. Static
  findings do not establish executed assertion coverage.
- Experimental `9l prove`: run one spec, then re-run it once per injected
  network fault (`abort`, `http-500`, `empty-json` by default; `http-401`,
  `http-403`, `http-429`, `malformed-json`, `redirect-cross-origin` and
  `delay` with `--faults`) on each fetch/XHR request it made, and report
  which faults an assertion caught and which survived.
  Requires `@9l/playwright` 0.1.1 or newer, 0.1.3 or newer for the
  `--faults` opt-in kinds and 0.5.1 or newer for `redirect-cross-origin`
  and `delay`; see [Prove](prove.md).
- Experimental `9l confirm`: run one reproduction spec on the revision a
  finding was reported against (`--unfixed`) and on the fixing revision
  (`--fixed`, default the working tree), each in its own Git worktree, and
  report `confirmed`, `not-reproduced`, `fix-ineffective`, `regressed` or
  `inconclusive`. Exits 0 only for confirmed; see [Confirm](confirm.md).
- `9l provenance`: record a declared agent and the current workspace, branch,
  commit and test source for later assessment/execution checks. Snapshot
  version 2 also digests the spec's transitive relative imports (helpers,
  page objects, JSON fixtures) and the nearest lockfile; a `matched`
  assessment then has `scope: "spec-and-local-imports"`, and a mismatch
  names each changed file in `dependencyChanges`. Package and path-alias
  imports and installed packages are not compared. An import that cannot be
  resolved, leaves the repository or is non-literal, or a graph over the
  bounds, fails capture so provenance stays unknown. Version 1 snapshots
  compare only the spec (`scope: "spec"`). Repeat `--include <file>` to
  capture a version 3 snapshot that also binds selected workspace-relative
  files, such as a build manifest. Assessment and execution use the recorded
  input list. See
  [agent provenance](test-assessment.md#agent-creation-and-execution-provenance).
- `9l tier1`: bounded offline healing proposals from a JSON request on stdin;
  proposals remain unverified and require approval.
- `9l heal`: execute a failing Playwright spec, verify a selector-only
  candidate from offline Tier 1 or a Tier 2 provider in isolation, and save it
  or apply it with approval. `heal-native` is an alias. See
  [Native Tier 2](native-tier2.md).
- Experimental `9l diagnose <spec>`: run one spec once and, when a test
  fails, report the observed facts from its receipt (failure class,
  deterministic class, failed locator, snapshot and screenshot hashes). With
  `--jev`, one bounded Jev request within a minute of the run ending maps
  typed answers to a disposition such as `eligible-for-repair` or
  `investigate-app`; an assertion failure is never eligible for repair. The
  receipt is never changed. Exits 0 when the test passed, 1 when a test
  failed, 2 for a usage error and 3 when the run did not complete, as `run`
  does; `diagnosis.json` is saved beside the receipts in
  `.9lives/diagnoses/` (`--receipt-dir`).
  See [Jev](jev.md#diagnose-a-failed-step).
- `9l mcp`: serve `run_test`, `heal_test`, `assess_test`,
  `list_failures`, `get_failure`, `confirm_finding`, `prove_wrong_target`,
  `scan_url`, `inspect_page`, `inspect_screen` and
  `generate_playwright_repro` to coding agents over MCP stdio. See
  [MCP server](mcp.md). `--hosted-qualitymax` adds two tools that send data to
  a [QualityMax account](mcp.md#hosted-qualitymax-tools); it is off by default.
- `9l scan <url>`: load the page once in Chromium and report console errors
  and failed requests, broken links, accessibility, the Core Web Vitals LCP
  and CLS (INP is not measured) with TTFB and FCP, SEO, security headers, cookies and
  trackers, mixed content and page weight, with a 0–100 score. The score is
  100 minus 35 points per critical, 20 per high, 10 per medium, 4 per low and
  0 per info finding after deduplication, floored at 0; the grade is A from
  90, B from 75, C from 60, D from 40 and F below. Ten medium findings alone
  reach 0. The JSON result states this in `scoring` (scale, weights, grade
  thresholds and grade) and the Markdown report prints it under the score. A
  finding seen more than once carries `occurrences`; the page's own aborted
  prefetch and RSC requests are one `info` finding per page listing up to five
  distinct `urls`, with `omittedUrls` counting the rest, rather than one
  finding per URL. Other failed requests are grouped by request identity. A summary
  beyond 20 distinct failures marks the console check incomplete. `--checks`
  selects checks by exact name (an unknown name is refused), `--format`
  is `markdown` (default), `json` or `issue` (one tracker-ready block per
  finding, filtered by `--min-severity`), and `--out` writes the report to a
  file. `--json`, `--junit` and `--sarif <file>` also write the versioned
  JSON result, a JUnit XML report and a SARIF 2.1.0 log of the same page load;
  see [reports for CI](scan.md#reports-for-ci). They must name different files,
  and neither they nor `--out` may name the `--storage-state` file, also
  through a link. Only a JSON result may replace the baseline. New files get
  mode 0600.
  A path that cannot be used exits 2 before a browser starts, and a file that
  cannot be written afterwards turns exit 0 into 3.
  `--baseline <previous.json>` adds the new, fixed and unchanged
  findings, and `--fail-on-new` exits 1 when there is a new one.
  `--fail-on <severity>` exits 1 when any finding, accepted in the baseline
  or not, is at or above that severity. The two policies are independent.
  Each report states `PASS`, `FAIL` or `INCOMPLETE` and what each check
  covered; see [gate a pipeline](scan.md#gate-a-pipeline).
  `--map NAME=URL` (repeatable) says which application a base address serves,
  so that scans of two previews can be compared; `--route` names a page its
  path does not identify and `--auth-context` labels a `--storage-state`
  session. A baseline from another page, viewport, session or rule version is
  `INCOMPLETE`; see [compare previews](scan.md#compare-previews).
  `--accepted-baseline` compares with what `9l baseline` accepted for the page
  instead of a file, and `--measured-on LABEL` compares metrics between scans
  with an equal label.
  `--weight-budget total_bytes=500000,request_count=40` scans against your
  own page-weight budget (also `render_blocking`, `image_bytes`,
  `script_bytes`).
- `9l baseline create|promote [--accept-new] <scan.json>`,
  `9l baseline suppress <scan.json> --finding INSTANCE --reason TEXT --until
  YYYY-MM-DD` and `9l baseline list|show|remove`: keep the findings a project
  accepted for a page in `.9lives/memory/baselines/`. Only a complete `PASS`
  result can be accepted, and only by these commands. They exit 0, or 2 when
  refused. See [accept a baseline](scan.md#accept-a-baseline).
- `9l inspect <url>`: the page's ranked locators (test id, role and label
  before text and position), each control's locator stability and a page
  testability verdict, as Markdown or `--format json`;
  `--accessibility-tree` adds Chromium's accessibility tree. A control is
  quoted by its accessible name only; a `name` attribute is shown as
  `[name=…] (no accessible name)`. The JSON states its version, what was
  requested and what was read; see
  [scan and inspection documents](contracts.md#scan-and-inspection-documents).
- `9l inspect --ios [--udid UDID] [--wda-products DIR]`: the same ranking
  for the app in front on a booted iOS Simulator, by the identifiers the iOS
  driver matches, through a private Appium session that names no app. Needs
  the pinned iOS tools (`NINELIVES_IOS_TOOLS`); `--wda-products` (or
  `NINELIVES_IOS_WDA_PRODUCTS`) skips compiling WebDriverAgent. See
  [page checks](scan.md#test-ids-on-an-ios-simulator-screen).
- `9l inspect --android [--serial SERIAL] [--package PKG]`: the controls
  on the active window of an attached Android device, ranked by the handle
  the Android driver would find them with (a unique resource ID, a shared
  ID, a copy-only `controls` alias or coordinates only), and the share with
  a unique test ID, from one read-only `uiautomator dump`. `--serial` is
  required when several devices are attached; `--package` keeps one app's
  controls. The page flags do not apply. See [page checks](scan.md#test-ids-on-an-android-screen).

- `9l faults <origin> --scenarios FILE` (experimental): inject the declared
  fault into matching requests and check the declared recovery. `--junit` and
  `--repro` write a JUnit report and a Playwright spec of the failed scenarios.
  Exits 0 (PASS), 1 (FAIL), 2 (invalid arguments) or 3 (INCOMPLETE, such as a
  fault that no request received). It uses the network policy described below
  and takes `--viewport` and `--allow-private-network`. See [faults](faults.md).

`scan` and `inspect` take `--viewport WIDTHxHEIGHT` (default 1366x900) and, for a page behind
a login, `--storage-state <file>` with `--acknowledge-private-content`: the
Playwright storage-state file must be inside the working directory, its
cookies and storage are loaded into a throwaway browser context and never
printed, but the report may reflect private account data. Keep that file
out of version control and out of shared artifacts. Credential shapes in
returned text (tokens in URLs, `Bearer`/`Basic` values, JSON Web Tokens) are
redacted on a best-effort basis; that is not a guarantee. A scan with
`--storage-state` checks links only when `--checks` names `links`, and
otherwise reports that check as not run: a link would be requested as the
signed-in user, which can sign them out or change their data. See
[links of a signed-in page](scan.md#links-of-a-signed-in-page).
Destinations are checked before each request and again for the address
each connection is made to, on every redirect, so a hostname whose DNS answer
changes after the first check (DNS rebinding) is still refused. Link checks
requested from Node do this themselves; the browser reaches the network only
through a local proxy in the helper that does the same for its navigation,
subrequests, in-page fetches and WebSockets, so a redirect inside the browser
is checked hop by hop as well.

`scan` and `inspect` are observations from one cold page load on this
machine, not field data. They run in a Node helper embedded in the binary,
with the project's Playwright and its installed Chromium: run them in the
project directory after `npx playwright install chromium`. The helper gets
only the variables it needs to find Node and the browser; credentials and
`--pass-env` values are not passed. Requests to private, link-local and
loopback addresses are refused, including through DNS, redirects and page
subrequests; `--allow-private-network` permits a loopback target such as a
local dev server, and only its origin. A `--baseline` file must be inside the
working directory. `inspect` exits 0 with a result. `scan` exits 0 when every
requested check completed and no policy was violated, and 1 for a finding
that `--fail-on` or `--fail-on-new` refuses. Both exit 2 for invalid
arguments and 3 when no result was produced, such as a refused or unreachable
target, a missing browser or `--timeout` (default 300 s, or
`NINELIVES_RUN_TIMEOUT`). `scan` also exits 3 when a requested check did not
finish or the target answered with an HTTP error.

On Windows, `--storage-state` and `--baseline` also refuse drive-relative
(`C:x`), rooted (`\x`), device and network paths, and a directory junction
that leads out of the working directory.

A platform is qualified for page checks when the checks, their cancellation
and timeout, and the removal of their processes and temporary files have
passed there in real Chromium:

| Platform | Page checks |
| --- | --- |
| Linux amd64 | Qualified in the `sdk` job |
| macOS arm64 | Qualified locally and in the `macos-15` job |
| Windows amd64 | Qualified in the `windows-2022` job |
| Windows arm64 | Qualified in the `windows-11-arm` job |
| Linux arm64, macOS amd64 | Unqualified. The checks do not run there |

```bash
9l scan https://example.com --format markdown
9l scan http://localhost:3000/ --allow-private-network --format json --out scan.json
9l scan http://localhost:3000/ --allow-private-network --fail-on high
9l scan http://localhost:3000/ --allow-private-network --baseline scan.json --fail-on-new
9l inspect http://localhost:3000/login --allow-private-network
9l inspect http://localhost:3000/account --allow-private-network \
  --storage-state playwright/.auth/user.json --acknowledge-private-content
```

Playwright execution supports existing projects with a local
`@playwright/test` dependency. The installed `node_modules/.bin/playwright` is
taken from the package that declares it or, in an npm, pnpm or Yarn workspace
whose dependencies are hoisted, from the nearest ancestor that has one; the
test runs in the declaring package's directory. It never uses `npx` to
download tooling during a run.

Release packaging targets macOS, Linux and Windows on amd64 and arm64.
Windows ZIPs start with CLI v0.2.0. Owned process-tree
cancellation uses Unix process groups or Windows kill-on-close Job Objects;
native CI exercises real Chromium timeout and cancellation cleanup.

`--timeout` (each job) and `--deadline` (the whole run) count time the host
is awake: they run on the monotonic clock, which does not advance while a
macOS or Linux host sleeps. A receipt's `startedAt`, `finishedAt` and
`durationMs` are wall-clock, so a run that spanned host sleep reports a
`durationMs` longer than its deadline without either bound being exceeded.
`pmset -g log` (macOS) or the system journal (Linux) shows whether the host
slept during a run. Keep long local runs, such as the emulator smoke, on a
host that stays awake.

The runner classifies handled interruptions and persists terminal receipts.
When a run is killed, startup cleanup or `9l gc` can mark it interrupted and
reclaim its private scratch.

## Application environment inspection

`9l env inspect [DIR]` is experimental. It reads a checkout and drafts an
[application-environment recipe](app-environments.md#inspect-a-checkout)
without executing anything. `DIR` is the checkout's root and defaults to the
current directory; the other paths are relative to it.

- `--source FILE` chooses the Compose file or Dockerfile when several exist.
- `--recipe FILE` checks and compares an existing recipe instead of drafting.
- `--write FILE` also saves the draft as a new file only its owner can read. It
  never replaces a file or creates a directory.
- Recipe files need a name such as `recipe.json`, `shop-recipe.json` or
  `app-environment.json`.
- `--format text|json`: the JSON follows
  [env-inspect.schema.json](contracts/env-inspect.schema.json).

It exits 0 with a draft or a recipe that agrees with the checkout, 1 when the
recipe needs review, 2 for invalid arguments, an exceeded budget or a refused
output path, and 3 when no recipe could be drafted. Exit 0 with a draft does
not mean the draft is complete.

## Local application environments

`9l env approve`, `prepare`, `start`, `status`, `stop`, `reconcile` and
`discard` are experimental. They run an approved recipe in local Docker,
without an account. See
[run it locally](app-environments.md#run-it-locally) for the steps, limits and
exit codes. `approve`, `prepare` and `start` take `--recipe FILE`, relative to
the checkout's root, and `--directory DIR` when it is not the current one.

## Project settings

A project can commit the options every person and agent would otherwise
have to repeat, in `.9lives/config.json` in the directory 9l runs from:

```json
{
  "version": 1,
  "passEnv": ["API_PORT", "API_URL", "WEB_URL"],
  "run": { "workers": 3, "timeout": "25m", "targets": ["android:finance"] }
}
```

- `passEnv` lists environment variable names, never values, and applies to
  `run`, `plan`, `diagnose`, `heal`, `prove`, `confirm` and `mcp`. A
  `--pass-env` flag adds names to the list; it never removes one. The names
  are forwarded and reported exactly as if they had been given as
  `--pass-env`, so a listed variable that is not set is named in the result.
- `run.workers` (1 to 256) and `run.timeout` (a Go duration such as `25m`,
  at most `24h`) replace `run`'s and `plan`'s built-in defaults
  (`min(CPUs, 8)` jobs and `5m` per job). `--workers` and `--timeout` on the
  command line win. `--headed` still runs one job at a time unless
  `--workers` is given.
- `run.targets` (at most 16 distinct [target projects](targets.md)) is what
  `run` and `plan` use when the command line names no project, so the
  project's usual command is `9l run <spec>`. A `--target` or a `--project`
  on the command line replaces the whole list. A listed target selects the
  SDK engine and its rules exactly as `--target` does, so `--retries` is
  refused while the list applies. `9l mcp` does not read it: a `run_test`
  call names its own `target`.
- The schema is closed and data only: an unknown member (member names are
  case-sensitive), another `version`, a name with `=`, `,` or whitespace,
  an out-of-range value, a file over 64 KiB or anything but a regular file
  stops each of those commands with a usage error (exit 2) naming the
  problem, so a typo never falls back to a default unnoticed. Nothing in the
  file runs.
- A run that read the file records `projectSettings` (`path` and the
  `sha256` of its bytes) in its result, and the text result prints
  `project settings: .9lives/config.json`. With `9l mcp`, the names the
  file adds are part of each call's approval digest like any other
  `--pass-env` name; the server reads the file once, when it starts.
- `9l doctor` prints the file it found (or that there is none), the
  effective `--workers` and `--timeout` with where each came from (`file`
  or `default`), the file's targets and names, and fails on an invalid file.
  `9l doctor --format json` adds the same as `projectSettings`.

The default receipt directory is `.9lives/receipts`. To commit the settings
file while ignoring everything else 9l writes, ignore the directory's
contents rather than the directory:

```gitignore
/.9lives/*
!/.9lives/config.json
```

A rule that ignores `/.9lives/` itself hides the settings file from Git.

## Local dashboard

Run `9l dashboard [--receipt-dir DIR] [--port PORT]` and open the URL
printed in the terminal. The default receipt directory is `.9lives/receipts`.
Start the dashboard in the same project as your runs, or point it at their
custom receipt directory. The default port is chosen automatically.

The index refreshes every five seconds so new runs appear as they start.
Open a run to see its plan and progress. Live detail pages refresh every
two seconds. Use **Pause auto-refresh** to inspect a snapshot. When a
final result is available, the detail page shows its timeline, jobs, test
outcomes and notes. Use **View failures** in the index to jump to the
failure navigation for a run that did not pass. Interrupted runs are
called out separately. The index
considers the 200 most recently modified run directories and identifies
unreadable entries. It reuses compact results for finalized runs while
their plan and result files are unchanged. The index skips finalized
runs' event histories. The dashboard reads plans and event logs up to 8 MiB
each and results up to 32 MiB.

A failed test's attachment that `--keep-attachments` copied into the
receipt directory is a link on the run page. The dashboard serves it below
the run's address as a download (`Content-Disposition: attachment`), only
when the attempt's receipt lists it as kept and the copy still has the
recorded size and SHA-256 digest. Nothing else under the receipt
directory is served. Attachments that were not kept are named as text, or
as not kept once the project's next run deleted them.

The dashboard is read-only and binds to `127.0.0.1`. Its URL grants access
to the reports, and to the kept attachments, which can hold page content
such as traces and screenshots, until you stop the command with Ctrl+C.
Keep the URL private.
Use `--view FILE` for a standalone HTML export or
`9l result <run-id> --format json` for machine-readable results.

## Token meter

`9l meter` is experimental. It estimates the tokens an agent writes and reads
when it works through a command or a stdio MCP server, and keeps the counts
in a local ledger. Set `NINELIVES_METER=FILE` and every `9l` command and
`9l mcp` record themselves. `9l meter run -- <command>` and
`9l meter mcp -- <server command>` apply the same count to any other tool,
and `9l meter report` compares the labels. The ledger holds counts only, the
tokens are estimates and nothing here changes a result, receipt or exit
code. See the [token meter guide](meter.md).

## Interrupted runs

On macOS and Linux, `run`, `prove`, `assess`, `heal` and `mcp` make a bounded
cleanup pass at startup. `9l gc` runs the same cleanup on demand. Preview
eligible paths and terminal records with `9l gc --dry-run`. Use
`--receipt-dir DIR` for a custom receipt directory, including a healing root
with stage directories. Scratch is scoped to the current user and system
temporary directory. Goal sockets, and the Android emulator's console
socket, can also use a private namespace in `/tmp` when the configured
temporary path would make the socket path too long (102 bytes for the
emulator's console, which cannot connect to a longer path on macOS).
Cleanup checks both locations. Each allocation records its identity before
creating its payload and refreshes its activity timestamp while holding an
OS lease.

A run with a recovery record becomes eligible after 10 seconds without
on-disk activity and after its lease is released. Cleanup writes
`interrupted.json` if the run has a valid plan and no terminal result.
`9l status` shows `interrupted`, and `9l result` reports `incomplete`.
The plan, events, existing attempt receipts and copied attachments
stay in the receipt directory. Cleanup never resumes or reruns a job.

Cleanup skips live leases, unknown or older ownership records, and entries
that fail ownership, path or symlink checks. It does not collect arbitrary
Playwright outputs, detached Git worktrees, browser installation caches or
scratch from older runners. Each receipt sweep checks up to 4,096 candidates,
including healing stage directories, and limits the bytes read from plans.
When a sweep reaches a limit, the next sweep resumes from its saved position.
Dry runs preview the current page without advancing that position. The explicit
command reports when it reaches a limit or skips unsafe state.

## Build and use

Go 1.27.3 or newer is required; CI pins 1.27.3. The Go runner and local SDK
do not require a platform account. Python is needed only for the optional
compatibility checks in the [development guide](development.md).

```bash
go build -o 9l ./cmd/9l
./9l plan --format json 'tests/*.spec.ts'
./9l run --workers 4 --timeout 5m tests/login.spec.ts
```

Flags may appear before or after spec arguments. Directories are searched
recursively; shell-style globs use Go's `filepath.Glob` rules.

The text report of `9l run` and `9l result` is written to be read once, by a
person or by an agent that pays for every token of it:

```text
run run-20261218T120250Z-07188c2af2e5 started
run run-20261218T120250Z-07188c2af2e5: 1 passed, 1 failed (1.097s)
  PASSED   tests/login.spec.ts
  FAILED   tests/pay.spec.ts
           ✗ pays an invoice  pay.spec.ts:2  [assertion]
             Error: expect(locator).toHaveText(expected) failed
             Locator:  getByTestId('receipt')
             Expected: "Sent $5 to Ada"
             Received: "Sent $50 to Ada"
             context: test-results/9l-job-002/pay-pays-an-invoice/error-context.md
  Attachments are Playwright's own files; the project's next run may delete them. --keep-attachments copies them into the receipt.
  FAILED: every planned job ran and at least one test failed
```

- The header lists the job and skipped-input counts that are not zero. A
  run with none reads `0 passed`, and its closing line says why that is not
  a pass.
- Paths below the working directory are shown relative to it.
- A job's receipt path is printed only with `--paths`. Receipts stay at
  `<receipt-dir>/<run-id>/<job-id>/<attempt-id>/`, and `--format json`
  always carries each path.
- A `--pass-env` name that was forwarded as typed is not echoed. A name
  that was not set, withheld or overridden is always reported, and a run
  that took names from the project file lists what it forwarded.
- A terminal also gets the command that cancels the run and, after a failed
  engine run, a tip about `--failure-details`. Captured output leaves both
  out. The `started` line is always printed, because `9l status` and
  `9l cancel` need the run ID while the run is going.

The text report is for reading and may change between releases; a host
should parse `--format json`, which is the versioned contract.

```bash
./9l plan --max-jobs 20 tests/
./9l run tests/ --receipt-dir .9lives/receipts --pass-env BASE_URL
./9l status <run-id>
./9l cancel <run-id>
./9l result <run-id> --format json
```

`9l heal` and `9l mcp` are native and need no Python. Healing uses the
provider named with `--provider` or `NINELIVES_PROVIDER`, else an installed
`claude`, `codex` or `opencode` CLI, else a configured API key; with none, or
with `--provider none`, it is offline Tier 1 only. Auto-detection is on by
default; `NINELIVES_AUTODETECT_PROVIDER=off` limits healing to a provider
named with `--provider` or `NINELIVES_PROVIDER`. The resolved provider is
printed before healing starts, and the session JSON records `provider` and
`providerCalls`. `--provider claude`, `codex` or `opencode` uses that
CLI's own login, so a Claude, ChatGPT or OpenCode subscription works without
an API key; see
[native Tier 2](native-tier2.md#healing-on-a-claude-chatgpt-or-opencode-subscription). `--run-timeout` takes a duration or, like the Python CLI,
whole seconds. `--format json` (the default) prints the session result on
stdout; `--format text` prints its state and reason, one line per run
(`original`, `tier1`, `verified`; a run the session never reached is
`not attempted`), where a verified candidate was saved or applied, and the
candidate's diff. In the JSON, `tier1` and `verified` are `null` when that
stage was not attempted. The Python CLI's other healing options, its Cypress
and Selenium adapters and its watch/report commands remain in the Python
package: run them with `9lives`.

```bash
./9l heal tests/login.spec.ts --run-timeout 900 --pass-env BASE_URL
./9l heal tests/login.spec.ts --provider claude --yes
./9l heal tests/login.spec.ts --provider none --format text
```
