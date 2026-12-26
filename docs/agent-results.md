# Agent-ready Playwright results

A checkout test can fail because the shop saved the wrong total. A job
can also stop before checkout ever opens. Give Codex or Claude Code the
run verdict and the number of tests that ran before asking it for a fix.

## Choose a reporting tool

| Tool | When to use it | What the agent gets |
| --- | --- | --- |
| [Playwright JSON](https://playwright.dev/docs/test-reporters#json-reporter) | You already parse Playwright reports | The built-in suite tree, tests, attempts and errors |
| [Playwright CTRF reporter](https://github.com/ctrf-io/playwright-ctrf-json-reporter) | Your CI collects results from multiple test frameworks | A common JSON format across runners |
| [Playwright Smart Reporter](https://github.com/qa-gary-parker/playwright-smart-reporter#agent-ready-output) | You want a dashboard and a failure export | Enable `exportFailures: true` for a versioned bundle of unexpected failures. Expected failures and flaky passes stay out of that bundle |
| [Playwright Report MCP](https://github.com/hubertgajewski/playwright-report-mcp) | You want to query Playwright JSON reports and attachments | MCP tools for running tests and exploring reports |
| [9lives standalone reporter](#use-plain-playwright) | You want a small stdout summary in an existing suite | Playwright status, outcome counts and up to 100 test records |
| [9lives CLI and MCP](#check-the-run-verdict) | You need to distinguish failed assertions from missing execution evidence | Run verdict, receipt validation and on-demand failure details via MCP |

For a team that needs managed browser execution and shared run history, see
[Local Playwright or QualityMax Cloud?](qualitymax-cloud.md).

## Check the run verdict

Follow the [ticket shop setup](../examples/ticket-shop/README.md#run-the-ticket-shop)
through `9l doctor`. From `examples/ticket-shop`, run one trusted Chromium spec.

```sh
9l run tests/booking.spec.ts --retries 0 --format json
```

Repeat with a broken discount and then with a one-millisecond time limit.
Run these commands separately. Both should exit nonzero.

```sh
SHOP_FAULT=discount 9l run tests/booking.spec.ts --pass-env SHOP_FAULT --retries 0 --format json
9l run tests/booking.spec.ts --timeout 1ms --format json
```

These are selected fields from the three local runs in that order.

```json
{"outcome":"passed","complete":true,"receipts":[{"validated":true,"executedTests":3,"failureCount":0}]}
```

```json
{"outcome":"failed","complete":false,"receipts":[{"validated":true,"executedTests":3,"failureCount":1}]}
```

```json
{"outcome":"incomplete","complete":false,"receipts":[{"validated":false,"executedTests":0,"failureCount":0}]}
```

The shop saved the wrong total in the second run. The third never ran a
test. Check `outcome` first. A validated receipt can record a failure.
A pass still needs a [selection check](which-playwright-tests-ran.md)
if you expected three tests and a filter selected one.

For an interactive session, [connect the MCP server](mcp.md#inspect-one-failure).
Ask the agent to run the spec with `summary_only`, call `list_failures` with
the returned `runId` and use `get_failure` for the first listed ID. If the run
is incomplete, report the reason before proposing any changes to the spec.

## Use plain Playwright

Use this in a trusted Playwright Test project. Keep the existing specs and
replace the path as needed. The standalone reporter works without `9l`.

```sh
npm install --save-dev @9l/playwright
npx playwright test tests/booking.spec.ts --reporter=@9l/playwright/agent-reporter > agent.json
```

Reserve stdout for this reporter. Read the exit code and parse the whole
file as one JSON object. Reject missing or malformed JSON. The reporter
only observes Playwright events. A killed process may leave an empty file.

- `format` is `9lives/playwright` and `version` is `1`. `status` is the
  Playwright run status. `errors` counts reporter `onError` events.
- `selected` counts tests in the suite. `counts` groups all of them by
  `expected`, `unexpected`, `flaky`, `skipped` and `notRun`. A test marked
  as expected to fail can count as `expected`. `notRun` means no attempts.
- `tests` prioritizes unexpected results. `truncated` means more than 100
  tests were selected. Check `outcome`, `expectedStatus`, final `status`,
  `attempts` and declaration `line`. The ID, relative file and in-file
  error line are included when available and within the reporter's limits.

## GitHub Actions example

Commit the dev dependency and lockfile first. Add these steps after checkout
and Node setup on Ubuntu. Change the spec path for your project. This job
expects at least one test with an expected outcome. Adjust that check for
your suite. It keeps the original failing exit code and logs only counts.

```yaml
- run: npm ci
- run: npx playwright install --with-deps chromium
- name: Check the Playwright result
  shell: bash
  run: |
    report="$RUNNER_TEMP/agent.json"
    code=0
    npx playwright test tests/booking.spec.ts --reporter=@9l/playwright/agent-reporter > "$report" || code=$?
    check=0
    node - "$report" <<'NODE' || check=$?
    const fs = require('node:fs')
    const r = JSON.parse(fs.readFileSync(process.argv[2], 'utf8'))
    if (r.format !== '9lives/playwright' || r.version !== 1) process.exit(1)
    console.log(r.counts)
    if (r.status !== 'passed' || r.errors !== 0 || !(r.counts.expected > 0)) process.exit(1)
    NODE
    if [ "$code" -ne 0 ]; then exit "$code"; fi
    exit "$check"
```

The [9lives CI workflow](https://github.com/Quality-Max/9lives-runner/blob/main/.github/workflows/ci.yml)
runs a [clean package check](https://github.com/Quality-Max/9lives-runner/blob/main/scripts/package-smoke.cjs)
against a passing checkout and a deliberately broken one. Keep raw reports
private. File paths can reveal project details.
