# Quickstart: review and run your existing Playwright specs

Start in your application's repository. Review your specs first, then run one
you already trust. Keep its imports, assertions, dependencies and Playwright
configuration. Neither step needs the SDK, a model key or a QualityMax account.

## 1. Check prerequisites

- Use Node 24 (Node 22 minimum) and your project's installed Playwright.
  Check the [compatibility matrix](compatibility.md) for your CLI pairing.
- Install your application's dependencies using its existing lockfile and setup
  instructions. Start its local or approved staging server, or let its existing
  Playwright `webServer` configuration start it.
- Install the browser in that project: `npm exec playwright install chromium`.
  On Linux, use `npm exec -- playwright install --with-deps chromium` if needed.
- Select a spec with explicit assertions and controlled test data. Check that it
  already works with your project's normal Playwright command.

## 2. Install the native CLI

On macOS or Linux:

```sh
curl -fsSL https://9lives.run/install.sh | sh
export PATH="$HOME/.local/share/9lives-runner/bin:$PATH"
9l --version
```

Use the [Windows ZIP instructions](install.md#windows) on Windows. See
[installation](install.md) for source builds and release verification. If you
also have the Python `9lives` package, invoke the native executable by its full
path: the two packages share the `9l` command name.

## 3. Review your specs

`9l assess` reads your specs without loading them, starting your app or
launching a browser:

```sh
9l doctor
9l assess 'tests/**/*.spec.ts'
```

`9l doctor` checks Node, Playwright and Chromium first. The assessment lists
each test with what it found and ends with a per-rule summary. Read the rules
that describe a weak test first: `fixed-wait`, `absence-after-wait`,
`no-direct-assertion`, `unawaited-assertion`, `caught-assertion`,
`disabled-test` and `conditional-skip`. Analysis limits say what the static
reading could not see inside, such as an unresolved helper; they are not
problems in the test. The assessment is advisory and exits zero; it does not
run the spec or prove its assertions protect a requirement. See the
[assessment guide](test-assessment.md) for every rule and for mapping tests to
a requirements contract.

## 4. Plan, then run one spec

From your application's project root, replace `tests/checkout.spec.ts` with an
existing spec path. These commands use ordinary Playwright, without `--sdk`:

```sh
9l plan tests/checkout.spec.ts --format json
9l run tests/checkout.spec.ts --timeout 2m --attempts 1 --format json
```

The plan lists the selected jobs and budgets; it does not execute assertions.
The run uses your installed Playwright and detected configuration. For a custom
config or a named project, pass the same selection explicitly:

```sh
9l run tests/checkout.spec.ts --config playwright.config.ts --project chromium --timeout 2m --attempts 1 --format json
```

Application environment settings are not inherited automatically. If your
configuration reads `BASE_URL`, configure it in your terminal and name it:

```sh
9l run tests/checkout.spec.ts --pass-env BASE_URL --timeout 2m --attempts 1 --format json
```

Forward only the keys your test needs. Do not print credential values or forward
model-provider credentials to browser workers. The CLI adds its JSON evidence
reporter; configured reporters are replaced unless added with `--reporter`.
Existing configuration settings for traces and screenshots still apply.

## 5. Read the outcome

A successful one-spec run exits zero and reports `outcome: "passed"`, with a
validated receipt whose `status` is `passed`. Check `executedTests` against what
you expected to run. A spec can contain several tests; the ordinary adapter
records test outcomes, not an inventory of individual assertions.

Options the project always needs, such as the environment names its specs
read, its parallelism and its per-job timeout, can be committed once in
`.9lives/config.json`; see [Project settings](cli.md#project-settings).

Receipts are saved under `.9lives/receipts/`. Inspect a saved run using the
`runId` returned by the command:

```sh
9l result <run-id>
```

A test assertion failure reports `failed` and a nonzero exit.
Missing tests, interrupted workers, or invalid evidence cannot establish a pass.
Review skipped tests and annotations too: a passing test may not exercise every
required behavior. See the [JSON and exit-code contract](contracts.md).

By default each spec file is its own Playwright invocation. For a whole suite
with an expensive `globalSetup`, `9l run tests/ --group config --timeout 30m`
uses one invocation per config and still reports every spec; see the
[CLI reference](cli.md).

## 6. Check that a failure is detectable

Run a known business failure in a disposable local fixture and check that the
expected assertion fails. A setup error or timeout does not demonstrate that
your test protects the requirement.

The [runnable first-run example](../demo/first-run/README.md) provides a local
shop, a passing ordinary test, and experimental HTTP-500 fault tests. It shows
both a missing assertion and the stronger test that catches the same fault.
It uses synthetic data and makes no model calls.

## Troubleshooting

| Symptom | Next check |
| --- | --- |
| `9l` is missing or shows the Python CLI | Add the installation directory to `PATH`, or invoke the native binary by its full path. |
| Playwright or Node cannot be found | Install the project's locked dependencies and run from its project root with Node 22 or newer. |
| Browser executable missing | Install Chromium in the same user/runtime environment that runs the test. |
| Connection refused or wrong application | Start the app, check the existing `baseURL`/`webServer` settings, and forward required settings with `--pass-env`. |
| No matching tests or wrong project | Inspect the plan, spec path, config `testDir`, and project name. Use `--config`/`--project` when needed. |
| Test failed | Inspect the failing assertion and receipt; preserve the intended behavior when fixing it. |
| Run timed out or was interrupted | Inspect application state before rerunning a test that mutates data. Review both Playwright's timeout and the CLI budget. |

On Unix the runner needs `ps` on `PATH` to clean up Playwright's detached
`webServer` processes; see [process cleanup](architecture.md#process-cleanup-on-unix).

## Optional next steps

Add the [SDK](sdk-bridge.md) only when you want step/assertion evidence or
experimental fault testing. For bounded natural-language actions, use the
separate [login goal example](login-goal-example.md), which requires a matching
application fixture. Keep explicit assertions after every goal; completion of
the goal itself is unverified.

This guide qualifies a local Chromium workflow. It does not establish production
coverage, live-provider correctness, or support for other browser engines.
