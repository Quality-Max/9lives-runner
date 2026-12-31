# MCP server

`9l mcp` serves the runner to coding agents over the MCP stdio transport:
newline-delimited JSON-RPC 2.0, one message per line. It needs no Python,
account or network beyond what a heal provider uses. Tools for a hosted
QualityMax account are [off unless you turn them on](#hosted-qualitymax-tools). Start it in the project
root:

```bash
claude mcp add 9lives -- 9l mcp
claude mcp add 9lives -- 9l mcp --pass-env BASE_URL,TEST_USER
```

Other hosts use the same command and arguments, for example
`{"mcpServers": {"9lives": {"command": "9l", "args": ["mcp"]}}}`. If the
Python `9lives` package is also installed, its `9l` command may come first on
PATH; use the Go binary's absolute path in the host configuration.

Replacing the earlier `@qualitymax/qmax-mcp` server? Tool arguments and the
default execution approval differ. See [Move from qmax-mcp](migrate-from-qmax-mcp.md).

## Use an exact npm launcher version

These examples use the proposed `@9l/cli@0.12.1` package. They require a
maintainer-approved package release or a local installation of the packed
launcher. Use Node 22 or later. Each example starts the same stdio command,
`npx -y @9l/cli@0.12.1 mcp`, which runs the CLI release with
the same version.

**Claude Code** ([stdio configuration](https://code.claude.com/docs/en/mcp))

```sh
claude mcp add --transport stdio 9lives -- npx -y @9l/cli@0.12.1 mcp
```

**Cursor** ([MCP configuration](https://cursor.com/guides/coding-agent-mcp))
uses `.cursor/mcp.json` in the project or `~/.cursor/mcp.json` for the user.

```json
{
  "mcpServers": {
    "9lives": { "command": "npx", "args": ["-y", "@9l/cli@0.12.1", "mcp"] }
  }
}
```

**Codex** ([MCP configuration](https://learn.chatgpt.com/docs/extend/mcp?surface=cli))
uses `~/.codex/config.toml`.

```toml
[mcp_servers.9lives]
command = "npx"
args = ["-y", "@9l/cli@0.12.1", "mcp"]
startup_timeout_sec = 150
```

**VS Code** ([stdio configuration](https://code.visualstudio.com/docs/agents/reference/mcp-configuration))
uses `.vscode/mcp.json`.

```json
{
  "servers": {
    "9lives": { "type": "stdio", "command": "npx", "args": ["-y", "@9l/cli@0.12.1", "mcp"] }
  }
}
```

On native Windows, if your client needs a command that can start `npx.cmd`,
use `cmd.exe` with arguments `["/d", "/c", "npx", "-y", "@9l/cli@0.12.1", "mcp"]`.
If the first download exceeds your client's startup timeout, run
`npx -y @9l/cli@0.12.1 --version` in the same user environment to fill the cache.

## Verify the server your host launches

For the npm launcher, run the same pinned command with `--version` in place
of `mcp`, then compare with the response below. For an installed binary,
follow the [CLI selection checks](install.md#verify-the-selected-cli)
with the absolute Go binary path. Its `--help` should include `scan` and
`inspect` on releases with the browser tools. Configure that same path in
your host, for example (replace the placeholder):

```json
{
  "mcpServers": {
    "9lives": {"command": "/absolute/path/to/9l", "args": ["mcp"]}
  }
}
```

Restart the host's MCP server after changing the path or replacing the binary.
In the host's MCP inspector, compare the `initialize` response's
`serverInfo.version` with that binary's `--version`; `serverInfo.name` is
`9lives` and `serverInfo.title` is `9lives Go runner`. Then refresh its tool
list (`tools/list`). Go runner releases from 0.4.0 expose these seven tools:
`run_test`, `heal_test`, `assess_test`, `confirm_finding`, `scan_url`,
`inspect_page`, `generate_playwright_repro`. Releases from 0.7.2 add an eighth,
`inspect_screen`, and releases from 0.8.4 a ninth, `prove_wrong_target`.
Releases from 0.12.0 also expose `list_failures` and `get_failure`.

If only four appear, the host may still be running a Go release from before
0.4.0 or displaying cached discovery. Recheck the configured absolute path,
restart the server and refresh discovery. If the identity differs, check for
the separate Python CLI. A terminal's `9l --version` alone does not establish
which executable an already running GUI host selected. `9l doctor` checks
local prerequisites and warns when the `9l` first on PATH is not the
executable it runs from; it cannot inspect the binary a running host
selected or its tool cache.

## Inspect one failure

1. Call `run_test` with `{"spec":"tests/booking.spec.ts","summary_only":true}`.
   Check `status` and `reason` first. This option omits inline failures and
   page context for ordinary specs. SDK targets keep their existing summary.
2. Call `list_failures` with `{"runId":"<returned runId>"}`. An incomplete
   run can have an empty list. When `truncated` is true the list is partial.
3. For an ID of 1, send `{"runId":"<returned runId>","id":1}` to `get_failure`.
   Ordinary failures include the error and test status. Target diagnostics
   come from the target failure summary. No attachment contents are returned.

Reuse the same server process. It remembers the last eight `run_test` results
with a run ID in memory. An unknown or expired ID returns a tool error. These
tools cannot open a saved report. [Compare reporting options](agent-results.md).

## Tools

| Tool | Arguments | Result |
| --- | --- | --- |
| `list_failures` | `runId` from `run_test` | Run status, failure count, `truncated` and a compact list of failure IDs |
| `get_failure` | `runId` and integer `id` from the list | The corresponding `failure` diagnostic |
| `run_test` | `spec`, optional `summary_only`, `target`, `config` (requires `target`), `env` and `run_timeout` (seconds) | The [run result](#the-run_test-result), `version: 2`: `status` `passed`, `failed` or `incomplete`; `runId`, test counts and `reason`. [Target runs](#run-one-sdk-target) add `validated`, `targetAssertions` and a `failureSummary`. Ordinary runs add `failures` (each failed test's title, failing line, error start, `expectedStatus`, last `status` and attachments; a `test.fail()` test that passed has `status` `passed` and the message `Expected to fail, but passed.`) and `failureContext` (the first failure's Playwright `error-context.md`, redacted, at most 8 KiB) |
| `heal_test` | `spec`, optional `env`, `apply` (default false), `max_proposals` (1–5, default 1), `run_timeout`, `review_trace` (default false), [`check_competition`](healing-review.md#checking-for-a-competing-passing-repair) (default false) | Native healing session: `state`, run results (`original`, `tier1`, `verified`), `attemptHistory`, `attemptHistoryTruncated`, `acceptedAttempt` when verified, [target review evidence](healing-review.md), `savedPath` or `applied`, `diff`, a `note` for `needs_human`, and `passEnv` |
| `assess_test` | `path` (spec or directory), optional `requirements`, `screens` (saved inspect results to [check test IDs against](test-assessment.md#test-ids-against-inspected-screens)) | The [assessment](test-assessment.md) report under `report`; a suite with unassessed files also carries `error` |
| `confirm_finding` | `spec`, either `unfixed` (Git revision) with optional `fixed` (default the working tree), or both `unfixed_env` and `fixed_env` (allowlisted objects), plus optional `finding_id`, `finding`, `run_timeout` (seconds, per run) | The [confirmation](confirm.md) report under `report` and its `reportPath`; only `verdict` `confirmed` means the reproduction failed before and passed after |
| `prove_wrong_target` | `profile`, `action`, `alternative`, optional `run_timeout` | The [wrong-target proof](prove.md#wrong-target-fixture-experiment) with receipt paths, observed injection and assertion result |
| `scan_url` | `url`, optional `checks`, `max_links` (0–250, default 50), `baseline` (a previous result or a path to one) or `accepted_baseline: true`, `environment` (application name to base address), `route` and `auth_context` to [compare previews](scan.md#compare-previews), `weight_budget`, `viewport`, `screenshot`, `allow_private_network`, `storage_state_path` with `acknowledge_private_content: true`, `format` (`json`, `markdown`, `issue`), `min_severity`, `timeout` (seconds) | The [scan](cli.md) result: `score` with `scoring` (scale, severity weights, grade thresholds and grade), `findings` with a `rule` and a stable `instance`, reproduction steps and fixes, `metrics`, `coverage` (`complete: false` means a requested check did not finish, so missing findings prove nothing), and with a baseline a `delta` of `new`, `fixed` and `unchanged`, or `comparison.baseline.reasons` why the two cannot be compared. `markdown` and `issue` return the rendered text instead of JSON |
| `inspect_page` | `url`, optional `include_accessibility_tree`, `include_forms`, `viewport`, `allow_private_network`, `storage_state_path` with `acknowledge_private_content: true`, `format` (`json`, `markdown`), `timeout` | Title, headings, forms and `interactive` controls with ranked `recommendedLocator`, `stability` and the page testability verdict; optionally Chromium's accessibility tree |
| `inspect_screen` | `platform` (`android` or `ios`); for Android optional `serial` (required when several devices are attached) and `package`; for iOS optional `udid` (required when several simulators are booted); optional `format` (`json`, `markdown`), `timeout` (seconds) | `controls` ranked by handle (`stable`, `repeated`, `copy`, `none`; Android copy controls carry their `controls` alias), `apps`, `testability` with the share of controls that have a unique test ID, and `warnings`. Android reads the active window with one `uiautomator dump`; iOS reads the booted Simulator's foreground app through a private Appium session that names no app, and needs `NINELIVES_IOS_TOOLS` and, to start in seconds, `NINELIVES_IOS_WDA_PRODUCTS`. See [page checks](scan.md#test-ids-on-an-android-screen) |
| `generate_playwright_repro` | `url` and `finding` (a `scan_url` finding), optional `test_name`, `goal` (a title), `output_path`, `overwrite`, `sdk` | `filePath` (relative), `code`, `assumptions` and `assessment`. Nothing is run; a finding without a template is refused |

Each result is the JSON text content of the tool result, encoded on one
line and with `<`, `>` and `&` written as themselves. A `run_test` result
has `version: 2`; every other result, and every error, has `version: 1`.
The JSON of `scan_url`, `inspect_page` and `inspect_screen` has a
[published schema](contracts.md#scan-and-inspection-documents), and the two
inspection results are the documents `9l inspect --format json` prints.
`9l version --format json` lists these versions and the tools.
Only `run_test` status `passed` means the spec passed with complete,
validated evidence; `incomplete` is never a pass. Errors in the arguments,
such as a missing or out-of-root path, return `isError: true` with an
`error` message. By default, run and heal use the ordinary Playwright
adapter and the project's own Playwright configuration.

`heal_test` is the [native healing session](native-tier2.md): one offline
Tier 1 attempt, then Tier 2 proposals from the provider `9l mcp` was started
with (`--provider`, `NINELIVES_PROVIDER`, an installed agent CLI or a
configured API key; no provider, or `--provider none`, means Tier 1 only;
`NINELIVES_AUTODETECT_PROVIDER=off` in the server's environment disables the
installed-CLI and API-key detection).
The server names that provider in its `initialize` instructions, and each
result records `provider` and `providerCalls`; a failed call carries
`providerDiagnostic`. The ordered, redacted attempt history uses the same
fields as the [CLI session](native-tier2.md). Every admitted candidate runs in an
isolated copy first. Without `apply`, a verified candidate is saved as
`<spec>.healed`; `apply: true` requests an in-place write after verification,
which requires the original spec to be unchanged. An assertion failure returns
`needs_human` because it may indicate a real bug. A session that ends in an error, such as a provider
failure or a verified candidate that could not be saved or applied, returns
`isError: true` with its evidence and an `error` message; only `savedPath` or
`applied` means something was written. Heal calls run one at a time; a heal
waiting for its turn can be cancelled.

With `storage_state_path`, `scan_url` checks links only when `checks` names
`links`. They are requested as the signed-in user and can change that
account, so ask the person first. Otherwise `coverage` lists `links` as
`not_run` with the reason; `coverage.complete` stays `true`, because it
covers the checks that ran. See
[links of a signed-in page](scan.md#links-of-a-signed-in-page).

`scan_url` and `inspect_page` are observations of one cold page load, not
authorization to change a site and not field data. They run in the same Node
helper as [`9l scan` and `9l inspect`](cli.md), with the project's Playwright
and Chromium, and share their network policy: private, link-local and
loopback destinations are refused, through DNS, redirects and subrequests,
and `allow_private_network: true` permits only a loopback target's origin.
Each connection is checked for the address it is made to as well, on every
redirect and in the browser too, so a hostname whose DNS answer changes after
the first check (DNS rebinding) is still refused.
`storage_state_path` loads a Playwright storage-state file inside the working
directory into a throwaway browser context; its credentials are not returned,
but findings and inspected structure may reflect private account data, so
`acknowledge_private_content: true` is required. Each finding has a stable
`rule` and an `instance` beside its `id` ([reports](scan.md#reports-for-ci)). A `markdown` or `issue`
`format` returns the report as text instead of the versioned JSON.

### Accepted baselines

The files `9l baseline` writes are readable as resources. `resources/list` names
each one as `9lives://baselines/<key>` and says how much of its debt has
expired; `resources/read` returns its JSON. `scan_url` with
`accepted_baseline: true` and `environment` compares with the one for the page.
No tool creates, promotes, suppresses or removes anything: ask a person to run
[`9l baseline`](scan.md#accept-a-baseline).

`generate_playwright_repro` writes a spec for one `scan_url` finding and runs
nothing. The spec loads the page and applies the scan's own rule to what the
finding observed, so it fails while the page has the finding and passes once
it does not. Pass the finding object unchanged; its `message`, `evidence`,
`url` and `selector` choose and fill the template. The
[table of templates](scan.md#reproduce-a-finding) lists what each one asserts
and which findings are refused. A `goal` or a `url` alone is refused too,
because a spec that only opens the page would pass without reproducing
anything. A refusal writes no file.

`output_path` is relative to the working directory and must name a `.spec` or
`.test` file. Without it a new file goes into the project's Playwright
`testDir`, where `run_test` finds it. The directory is read from
`playwright.config.*` as text; the config is never executed. The config must
export one object literal, directly, through `defineConfig` from
`@playwright/test` or through a variable used for nothing else, and its
`testDir` must be a plain string. Only the `testDir` of the config and of its
`projects` entries counts. The directory stays unknown when the config
computes, imports or merges these values, when projects set different
directories, when a config, `package.json` or directory on the path is a
symbolic link, when a file is over 256 KiB, or when the working directory does
not declare `@playwright/test`. The file is then written below
`.9lives/repros`, and `assumptions` says why.
An existing file is replaced only with `overwrite: true`, never through a
symbolic link. `sdk: true` imports `test` and `expect` from `@9l/playwright`,
which `confirm_finding` requires.

The result's `assessment` holds what `assess_test` finds in the new spec:
`findings`, the number of `assertions`, and `analysisLimits`, the number of
places the analyzer does not follow. Use `run_test` to execute a generated
reproduction; there is no separate tool that runs inline code.

## Hosted QualityMax tools

Experimental and off by default. If you have a QualityMax account, this mode
lets an agent reach its hosted tools through the same `9l mcp` server. No
local tool needs it or behaves differently with it.

Create an API key in the QualityMax settings, set `QUALITYMAX_API_KEY` in the
environment that starts the server, and add the flag:

```bash
9l mcp --hosted-qualitymax
```

Only this startup flag turns the mode on. A key in the environment, a tool
argument or `.9lives/config.json` does not. The server then lists two more
tools after the local ones.

| Tool | Arguments | Result |
| --- | --- | --- |
| `qualitymax_hosted_list_tools` | optional `tool` | `tools` with the `name`, shortened `description` and `readOnlyHint` of each hosted tool; with `tool`, that tool's full definition and `inputSchema` |
| `qualitymax_hosted_call_tool` | `tool`, optional `arguments` (an object) | `text` from the hosted tool, or its `structuredContent` when it sent no text; `omittedContent` counts images and other content that is not returned |

The [QualityMax MCP reference](https://docs.qualitymax.io/reference/mcp/)
describes the hosted tools. What the key's account may do is decided there.

### What is sent

Requests go only to `https://app.qualitymax.io/api/mcp/`. No option or
variable changes the address, and a redirect is refused. Starting the server
and listing its tools send nothing. One call of a hosted tool sends:

- the API key, as the `Authorization` header;
- the client name `9lives` and the `9l` version;
- MCP protocol messages, with the session ID the service issued;
- for `qualitymax_hosted_call_tool`, the hosted tool's name and all of
  `arguments`, exactly as the agent wrote them.

9lives adds no files, receipts, test results, paths or environment values. An
agent can put any of these in `arguments`, so review what it sends.
QualityMax keeps what it receives under its own terms. Go's standard proxy
variables, such as `HTTPS_PROXY`, apply; the proxy sees the host name.

### Key and consent

The server reads the key once and removes the variable from its environment,
so test processes, the browser helper and provider CLIs do not inherit it.
Naming it in `--pass-env`, `--allow-env` or the project settings stops the
server with a usage error. The key is replaced with `[REDACTED]` if the service
returns it.

With `--execution-approval=elicit`, every `qualitymax_hosted_call_tool` call
asks for consent. The form shows the destination, the hosted tool, a SHA-256
of the arguments and their first 4 KiB. Approval reuse does not apply.
Reading the catalog does not ask. In the other modes calls run without a form.

### Failures

- Without a usable key the server starts, the local tools work and each hosted
  tool returns an error that names the variable. Nothing is sent. A key the
  service refuses gives an error with HTTP 401.
- Arguments are limited to 256 KiB, each response to 1 MiB and each call to
  60 seconds. The four-call limit covers local and hosted calls together.
- A hosted call whose message or `arguments` repeat a member name at any level,
  spell `tool` or `arguments` in another case, or nest more than 100 levels is
  refused before consent. Nothing is sent. Names inside `arguments` may differ
  only by case. This does not apply to local tools.
- A response that is not valid MCP is an error, never a success. Examples are
  a repeated member, a field of the wrong type (including `null`), another
  spelling of a field name, a text block without text, or both a result and an
  error. `structuredContent` must be an object; its members may be `null`.
- Errors never quote the call, the response or the service's error message;
  they give the HTTP status or the JSON-RPC error code.
- Nothing is retried. When the hosted tool may have run although no result
  arrived, the error says so. Check the account before calling it again.
- Cancelling a call stops waiting for it. It does not stop work the service
  has started.
- `isError: true` with `text` is the hosted tool's own failure.

A hosted result has no 9lives receipt. It is never evidence that a local spec
passed.

## The run_test result

An agent pays for every token of a result, so version 2 says what the caller
does not already know and leaves the rest to the files the run saved.

```json
{"version":2,"status":"failed","runId":"run-20261218T120442Z-b3bc590071b8","executedTests":1,"failureCount":1,"validated":true,"targetAssertions":3,"failureSummary":{"stop":"test_failed","tests":[{"class":"assertion","operation":"assert-text","control":"receipt","reason":"assertion_failed","layer":"app"}]}}
```

- `runId` names the run. Its receipt is
  `<receipt-dir>/<runId>/job-001/job-001-attempt-001/receipt.json` and its
  saved result `<receipt-dir>/<runId>/result.json`, where the receipt
  directory is `.9lives/receipts` unless the server was started with
  `--receipt-dir`. `9l result <runId>` prints the saved result.
- `executedTests` is always present. `failureCount` and `skippedTests` are
  present when they are not zero.
- `passEnv` is present only when a listed name did not reach the test as
  given, and then holds `unset`, `withheld`, `overridden` or `omitted`. The
  saved result lists the forwarded names.
- `approval` is present when the call was authorized by a form or by the
  unattended flag. A call accepted without either has none; its receipt
  records `mechanism: legacy`.
- `failureSummary.tests` holds for each failed test its `class` and, when
  known, `operation`, `control`, `reason`, `setup`, `setupPhase`, `layer` and
  `agentCode`.
  `step` appears when no target operation was named, `status` when it is
  not `failed`, `attempts` when there was more than one, and `test` (the
  first twelve characters of the test digest the receipt uses) when several
  tests are listed. The receipt's `failureSummary` has every field.
- `failure`, the error read from the run's output, appears only when no
  failed test was parsed to carry it.

Version 1 also returned `spec`, `target`, `receipt`, `passEnv.forwarded`,
the legacy `approval`, zero counts and the receipt's whole `failureSummary`.
A host that read those reads them from the receipt and the saved result.

## Run one SDK target

Check `tools/list` for `target` under `run_test.inputSchema.properties`.
When present, pass a single exact Playwright project to `run_test`. For
example, after [setting up the transfer demo](../demo/transfer/README.md),
use these arguments for Android.

```json
{
  "spec": "demo/transfer/transfer.spec.ts",
  "target": "android:finance",
  "config": "demo/transfer/playwright.config.ts",
  "run_timeout": 780
}
```

Each call runs one [SDK target](targets.md) with one attempt and no
Playwright retries. Select `web:<alias>`, `android:<alias>` or `ios:<alias>`.
The `android-fake:<alias>` fixture is synthetic. The optional `config`
selects a Playwright configuration file inside the workspace. An invalid
target or a config without a target is rejected before execution. Use
`9l run --sdk --target` if the server lacks this option or if you need to
run several projects together.

For each result, check `status`, `validated`, `executedTests` and
`targetAssertions`. The last field counts successful instrumented checks.
The receipt names the `target` that ran. A validated failure still fails. On failure, inspect
`failureSummary.tests` for the operation, class and layer when available.
The target result omits raw Playwright failure text and page snapshots.
If the worker exits before reporting evidence, the result and receipt
explain the missing evidence without quoting worker startup errors.
See [driver setup](device-protocol.md#install-and-check-drivers) for
prerequisites. Forward the required driver settings with `--pass-env`
when starting the server.

## Execution approval

Configure the mode in the client’s server startup arguments. It applies to
`run_test`, `heal_test`, and `confirm_finding` for the lifetime of that server.
The tools advertise destructive and open-world behavior. `elicit` also covers
[hosted calls](#key-and-consent).

| Startup arguments | How execution is authorized |
| --- | --- |
| `9l mcp --execution-approval=elicit` | Requires a client advertising MCP form elicitation. The server shows the workspace, spec, effects, and digest, and starts only after the form is accepted with approval checked. A missing capability, decline, cancel, or two-minute prompt timeout refuses the execution. |
| `9l mcp --execution-approval=elicit --approval-reuse=inputs` | As above for the first execution of a launch digest. Later executions with the same digest run without a form until the server stops. See [approval reuse](#approval-reuse). |
| `9l mcp --execution-approval=unattended` | The process-start flag authorizes calls without a prompt. The mode is announced in `initialize` and on stderr. |
| `9l mcp` | Legacy compatibility. Successful tool admission authorizes execution without prompting or requiring elicitation. This mode is disclosed in `initialize` and the result and receipt carry the `legacy` mechanism without a bound digest. Existing client configurations keep working. |

Each explicit-mode approval binds the actual launch plans, including the
workspace, target when selected, spec and config paths and contents, bounded local import and
lockfile provenance, runtime entry points, effective adapter, configured SDK origin policy, timeout
and other resolved options. The prompt can show passed environment names
and configured browser origins.
The runner freezes the effective values for each launch plan, commits them with
a server-local key, and omits them from approval prompts and approval metadata.
Form approval applies to one call unless the server was started with
`--approval-reuse=inputs`. Healing can ask
again for each exact candidate it will run. Confirmation shows both resolved
commits or working-tree environment variants and gates the pair before running
either side. Each launch also
rechecks its own inputs, so a change while the first side runs can prevent the
second launch. A drift refusal yields an incomplete run or an inconclusive
comparison. Receipts record the approval mechanism and, for the explicit
modes, its digest and any client name supplied at initialization. Results
carry the same record, except that a `run_test` result omits the `legacy`
one.

The client presents and reports consent. Its self-reported name does not
establish the approver’s identity. An approved spec, its config, and installed
dependencies run unsandboxed with the user’s permissions and network reach.
Provenance follows the runner’s bounded static local-import and lockfile
contract. Runtime resolution through aliases, computed imports, external
services, and arbitrary code in installed dependencies remains outside that
closure. The check runs before launch against files on a mutable filesystem.

### Approval reuse

`--approval-reuse=inputs` is for an agent that runs one unchanged spec many
times. It requires `--execution-approval=elicit`; any other combination stops
the server with a usage error. Only the startup arguments turn it on. No tool
argument and no `.9lives/config.json` setting can.

- The form states that acceptance also covers later calls with the same digest
  and names the inputs the digest does not cover. Each call captures its inputs
  again, and an equal digest runs without a form. The launch is still rechecked
  against that capture.
- A change to anything the digest binds asks again: the spec, a local import,
  the lockfile, the config, the Git commit or branch, the tool, an option or a
  forwarded value. Restoring inputs that were approved earlier does not ask.
- A decline, cancellation or timeout is not remembered. The next call asks.
- Identical calls that arrive while the form is open wait for it, for at most
  their own two-minute window. Acceptance covers them; otherwise each asks for
  itself with a full window, and a call whose wait runs out is refused.
- Every healing candidate asks, even one with the same content as an earlier
  candidate. Only the run of the original spec can reuse an approval.
- `confirm_finding` can reuse an approval when it compares environment
  variants in the working tree. A comparison that involves a commit always
  asks, and its approval is not kept.
- Approvals stay in the server's memory. A restarted server asks again.

The `approval` record in receipts and results keeps `mechanism: elicit` and
adds `approvedAt`, the time the form was accepted. A launch that ran without a
new form also has `reused: true` and carries the original time.

Inputs outside the digest, listed above, can change between reused runs without
a form. Examples are modules imported through a path alias, data files the test
reads, and the contents of installed packages. Leave reuse off when an agent
can edit those and each run needs a person.

## Boundaries

- Every path must resolve, after symbolic links, inside the directory the
  server started in, because running or healing a spec executes it. Set
  `NINELIVES_MCP_UNRESTRICTED=1` to lift this for the test tools; files read
  by `scan_url` and `inspect_page` and written by
  `generate_playwright_repro` stay inside that directory regardless.
- Use `--pass-env NAME` to forward a startup value and permit a per-call
  override. Use `--allow-env NAME` to permit a per-call value without
  forwarding the startup value. Both flags accept repetitions or comma-separated
  names. If a name appears in both, its startup value is forwarded by default.
- `run_test` and `heal_test` accept an optional `env` object, for example
  `{"spec":"checkout.spec.ts","env":{"BASE_URL":"http://127.0.0.1:4123"}}`.
  Each key must exactly match an enabled name and use ASCII letters, digits
  and underscores, starting with a letter or underscore (128 bytes maximum).
  Up to 64 keys are allowed. Values must be strings with no NUL bytes, at most
  8 KiB each and 32 KiB across keys and values. Runner and Playwright
  transport, loader and other process-control names such as `CI`,
  `NINELIVES_RUN_ID`, `PATH` and `NODE_OPTIONS` are reserved. Overrides
  apply only to that call, including healing verification. The same rules
  apply independently to the two `confirm_finding` variant objects.
- `heal_test` and `confirm_finding` return `passEnv` when names were
  configured for the execution; `run_test` returns it only for names that
  did not arrive as given (see [the run_test result](#the-run_test-result)).
  The `forwarded` and `unset` lists contain
  names only, as in the [`9l run` result](cli.md). An empty string counts as
  forwarded. A configured name with no value remains unset, which can cause a
  test to use its own defaults. Revision confirmation returns startup settings
  in the top-level `passEnv`. Variant confirmation returns effective names in
  each side's `environment.passEnv` and omits worker diagnostics and observed
  browser origins from saved runner evidence. The configured browser origin
  policy still applies to both variants. Test code can read its worker
  environment and write its own output.
- Up to four tool calls run at once; more are refused rather than queued.
  `notifications/cancelled` stops the named call, including a queued heal and
  the analysis helper of an assessment, along with its test processes, and
  that call gets no response. Closing stdin cancels running calls, waits for
  them and exits 0.
- Stdout carries only protocol messages. Returned failure context and reasons
  are limited to 4 KiB each with terminal escapes removed. Receipts and heal
  verification receipts are written under `--receipt-dir` (default
  `.9lives/receipts`) and `--heal-receipt-dir` (default
  `.9lives/healing-receipts`).
- Protocol versions `2025-06-18`, `2025-03-26` and `2024-11-05` are accepted;
  the server offers tools only.
- With `NINELIVES_METER=FILE` in the server's environment, the server
  appends estimated token counts for its instructions, tool definitions, call
  arguments and result text to that local file. It records counts only and
  changes no message. See the [token meter](meter.md).

### `prove_wrong_target`

Run a passing baseline and redirect the selected `open-editor` click in the
built-in disposable two-record fixture. Pass `profile` (`weak` or `strong`),
`action` (`open-editor`), and `alternative` (`record-b` or the missing-target
control `record-missing`). The optional `run_timeout` is capped at 30 seconds
per run and defaults to 20. The host needs local Playwright and Chromium.

The report links the baseline and mutant receipts and records observed
injection separately from assertion failure. `caught` and `survived` describe
only the selected fixture mutation. See [the prove guide](prove.md#wrong-target-fixture-experiment).

### Browser origin policy

Start the server with repeated `--allow-origin` options to apply the SDK
browser-origin policy to `run_test` and `confirm_finding`. With a policy
configured, `run_test` runs through the SDK and returns validated
`browserOrigins` summaries. The policy is fixed at startup and tool arguments
cannot set or override it. Only `web:` targets are allowed with this policy.
Without a policy or an explicit target, `run_test` uses ordinary Playwright.
While the policy is active, `heal_test` and the bundled `prove_wrong_target`
are unavailable because their execution paths cannot
apply this policy. The browser scan and inspection tools use their own
policies. See the [SDK browser origin contract](sdk-bridge.md#browser-origins)
for the scope of Chromium routing and redirects.
