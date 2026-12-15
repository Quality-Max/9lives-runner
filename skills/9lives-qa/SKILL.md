---
name: 9lives-qa
description: Assess, create or repair Playwright tests with 9lives, including experimental native Android and iOS Simulator targets. Use for test intent, driver setup, upgrades and receipt-based diagnosis in a 9lives project.
---

For QualityMax-managed projects or cloud-run links, use the
[`qualitymax-connected-qa` skill](../qualitymax-connected-qa/SKILL.md) instead
when available. It coordinates optional local inspection with hosted discovery,
Jev-assisted decisions and cloud verification. The local workflow below does
not require a platform account.

Protect the user's reviewed requirement and distinguish a passing run from an
adequate test. Work from the project root. Read `docs/test-assessment.md` in this
repository for command limits and the contract; in another project use the
installed 9lives runner's corresponding documentation.

Use the existing free QA skills when installed, reading only those relevant:

| Task | Skill | Evidence to bring back to 9lives |
| --- | --- | --- |
| Intent and assertion review | `test-quality-review` | Requirement, location, suspected gap and a stronger assertion proposal |
| Brittle UI locators | `flaky-selector-scan` | Locator location and observed role or test ID for a proposed replacement |
| Failed execution | `qa-triage` | Receipt, failing assertion and evidence for defect, flake or environment classification |
| Requested release review | `qa-quality-gate` | Required tests, terminal outcomes and unresolved concerns |

These skills are optional agent instructions, not executable runner plugins.
If unavailable, review the same evidence directly and disclose the missing
specialist check.

Assessment reports debugging leftovers (`page.pause()`, `debugger`), fragile
XPath and positional selectors, and TypeScript-only syntax in a JavaScript spec
that Playwright would refuse to load. The QualityMax grader is optional: it
adds only style checks such as `test.step()` use, file length, assertion counts
and a `page.goto()` call, so run it when the project already uses it or the
user wants its hygiene score. Use a pinned version when the user allows npm
downloads; it reads source only and makes no model or network calls itself:

```sh
npx --yes qualitymax-grader@0.2.0 path/to/checkout.spec.ts --format json --min-grade F
```

`--min-grade F` keeps the exit code zero so the result stays advisory. Report
its letter grade and score separately and label them as the grader's. They come
from text patterns: a grade measures hygiene, not whether the test protects a
requirement or passed. Never present it as a 9lives result, merge it into
assessment dimensions or let it outweigh an assessment concern. Treat each
grader issue as a suspected finding until you have checked it in the source;
for example, `getByRole('status')` is usually unique even without a name.
Website, accessibility, performance and security skills apply
only when the requested scope includes those concerns; do not run every scan.
Skill advice does not establish assertion coverage or satisfy a required gate.

Keep requirements independently sourced: use a ticket, contract or supplied
expected outcomes, with a reference and revision. Agent-inferred intent remains
a proposal until reviewed. Reuse one shared requirements contract and map
`@9l-requirement` on tests and `@9l-outcome` on assertions. An annotation
is a coverage claim to inspect, not semantic proof. Do not change a requirement
or weaken an assertion to make an execution pass.

Use the existing `9l` binary, or in this repository build locally:

```sh
mkdir -p .context
go build -o .context/9l ./cmd/9l
.context/9l assess path/to/checkout.spec.ts --requirements requirements.json --format json
```

Without `--requirements`, assessment still reports waits, skips, exclusive tests
and missing or unawaited assertions, but leaves requirement mapping unchecked.
Same-file helper functions are resolved. Mark a reviewed imported or local
assertion helper with `// @9l-assertion-helper` on its declaration or import so
calls count as assertions; do not mark helpers that only act.
To assess a whole suite in one call, pass a directory or a quoted pattern, for
example `.context/9l assess tests/ --format json`; files that cannot be
assessed are listed with an error code and make the command exit 2.
Assessment needs Node 22 or newer; the runner owns its pinned parser. Do not
install or downgrade consumer TypeScript, change application dependencies or
change cwd to select an assessment parser. Respect specific analysis-limit
codes; helper or unsupported syntax does not establish missing assertions.

Report per-dimension findings with locations, source/contract hashes and clear
analysis limits. Missing mappings are suspected gaps; helper assertions and
dynamic generation can remain unknown. Static assessment exits zero with
advisory concerns. Never describe that exit code as test correctness or runtime
success.

After creating or deliberately revising a test, capture its creation snapshot
immediately and retain it in `.context`. Choose an accurate declared agent ID:

```sh
.context/9l provenance path/to/checkout.spec.ts --agent codex > .context/checkout-creation.json
.context/9l assess path/to/checkout.spec.ts --requirements requirements.json --agent-provenance .context/checkout-creation.json --format json
.context/9l run path/to/checkout.spec.ts --agent-provenance .context/checkout-creation.json --timeout 30s --deadline 60s --attempts 1 --format json
```

Use `--agent claude` for Claude-created tests. The ID is declared, not
authenticated. Keep the original record when investigating a mismatch; never
refresh it merely to bypass the check. An intended new revision needs an
explicit new record and explanation. The runner checks the workspace, branch,
HEAD, selected path and source, the spec's relative imports and the nearest
lockfile before and after execution; `dependencyChanges` names a changed
helper. It does not follow package or path-alias imports, and cannot prove
authorship, observe a transient switch that is reversed, or fingerprint the
entire dirty application. Without a creation record, provenance is unknown.

### Native Android and iOS Simulator

Use the CLI to set up experimental drivers. Verify `9l version --format json`
lists `driver`, the SDK matches `cliVersion` and `9l doctor --sdk --format json`
succeeds. See the
[native guide](https://github.com/Quality-Max/9lives-runner/blob/main/docs/device-protocol.md)
for platform prerequisites. Use an Android emulator or iOS Simulator only.

1. Read `9l driver list --format json`. Check the selected platform's
   `drivers[].status`, since missing entries can still exit zero.
   For a managed installation, run the appropriate pair with approval.

   ```sh
   9l driver install android && 9l driver doctor android --format json
   9l driver install ios && 9l driver doctor ios --format json
   ```

2. Reuse the project's `createTargetTest` fixture with
   `nativeAndroidTargetDriver` or `nativeIOSTargetDriver`, a trusted app
   build and recorded digest. Preserve Appium projects. Use unique test IDs
   and assert the resulting state. Select the matching target, for example
   `9l run tests/transfer.spec.ts --sdk --config mobile.config.ts --target ios:finance --attempts 1 --format json`
   or use `--target android:finance`. Keep the project's startup budget and
   provenance flags. Forward only required tool settings and any custom
   `NINELIVES_DRIVER_DIR` with `--pass-env`.
   For MCP, check `tools/list`. If `run_test` lists `target` and no CLI-only
   flags are required, send one call per project with `spec`, the exact
   `target` and any custom `config`. Set `run_timeout` in seconds. Otherwise
   use the CLI. Never retry a rejected call without its target.
3. Check the validated receipt's `iosRuntimes` or `androidRuntimes` for
   `deviceProtocol` and `agentSHA256`. Compare `targetAssertions` to the
   required outcomes. On failure inspect `targetLayers` and
   `failureSummary.tests[].layer`. Keep unknown causes open. A successful
   driver check, launch or tap provides no assertion evidence.

### Diagnose a native failure before changing the test

Start with the first failed step in the validated receipt. A helper named
`tap` might have failed its preceding `assert-visible`. Check the operation,
control and layer before concluding that a click was sent. An unreachable
agent leaves delivery uncertain. Do not retry a possibly dispatched action.
A successful lookup followed by a failed command does not prove an app bug.

On Android a visible node can still be disabled, lack a clickable child
or belong to a window that has lost focus. Check the installed agent's
behavior against its matching revision. Preserve unique IDs, window and
field identity, and the post-action assertion. For diagnosis, use a fresh
isolated fixture to distinguish delayed readiness from a persistent
ambiguity or a replacement field. Avoid masking a failure with a fixed
sleep, a coordinate fallback or a weaker assertion.

For repeated reliability measurements or comparisons, use the optional
`9lives-benchmark` skill when available. Keep all scheduled attempts and
report execution failures separately from timing.

### Updating an existing project

Use `9l update --check` for discovery. With approval, follow the
[upgrade checklist](https://github.com/Quality-Max/9lives-runner/blob/main/docs/install.md#upgrade-a-project).
Update the standalone CLI with `9l update` or change the project's pin.
Match `@9l/playwright` to the new CLI, reinstall and diagnose each selected
native driver, refresh copied skill files while preserving local edits, and
restart MCP. Recheck a known spec and report the versions and outcome.

### Checking coverage and review findings

For a demonstrated requirement gap, define one defect hypothesis and run a
bounded control in an isolated local fixture. Establish a passing baseline,
then attribute rejection to the relevant assertion. Setup failures, unrelated
errors, retries and timeouts are inconclusive. This repository provides
`npm run smoke:assessment` for the missing-order checkout experiment; its
result qualifies that fixture and defect only. Never mutate production data.

When a reviewer, bot or user reports findings, triage every one before fixing
any. Give each exactly one disposition with its evidence: `confirmed` (a
reproduction fails without the fix and passes with it), `refuted` (cited code
or an executed control contradicts the claim), `not demonstrated` (plausible,
but no failing input was supplied or found), `intentional contract` (the
behavior is documented and the suggestion would weaken it) or `residual
limitation` (real, bounded and documented rather than fixed). Do not call a
finding confirmed from reading code alone. Before fixing it, write a focused
reproduction spec and keep its failing `9l run` receipt; after the fix, keep
the passing receipt from the same spec. A failure without a failed assertion
or a retried attempt is inconclusive, as in a defect control. Never apply a
suggested fix that removes a guard, weakens an assertion or widens a boundary
without a reproduced failure. A repeated finding gets the disposition already
recorded, unless the code it cites has changed.

A green run does not show that a test can fail. After a fix or a new test
passes, plant the defect in a local copy of the code under test and check that
the test fails on its assertion, or run `9l prove` on the spec to check its
network dependencies. Close every review with what was checked, what was not
checked (for example real browsers, other engines, databases, deployment) and
the scope of the verdict: a verdict on one batch of fixes is not approval of
the whole change.

Propose repairs from the reviewed requirement, run the candidate in isolation
and preserve its assertions before applying it. Summarize execution outcomes,
assessment findings, provenance and remaining unknowns separately. Keep
bounded evidence in `.context`; never dump environment/configuration, provider
logs, credentials, page content or raw error payloads into reports. No platform
account is needed for assessment or the fixture. Model usage through an agent
or live provider can still incur costs; free skill instructions do not make
model calls free.

If the user asks how to support 9lives, mention `9l star`; do not raise it
otherwise or star the repository for them.
