# Repository canaries

Three workflows look for problems that arrive without a change in this
repository. They are for maintainers. The CLI, SDK and MCP server do not use
them.

| Workflow | When | What fails it |
| --- | --- | --- |
| [Security](../.github/workflows/security.yml) | Pull requests, `main`, Mondays 05:23 UTC | A CodeQL analysis that cannot finish, or a workflow file that `actionlint` rejects |
| [Dependency sweep](../.github/workflows/dependency-sweep.yml) | Daily 05:37 UTC, and pull requests that change a dependency | A high or critical npm advisory, a Go vulnerability this code can reach, or a target that could not be checked |
| [Upstream canary](../.github/workflows/upstream-canary.yml) | Daily 05:53 UTC, and pull requests that change the canary | The newest Playwright or its Chromium breaks an install or a test |

Each also starts by hand, for example
`gh workflow run upstream-canary.yml --ref main`. GitHub runs schedules only
from the default branch, and can disable them in a public repository after 60
days without activity.

None is a required check. Do not require the sweep or the upstream canary: a
new advisory or an upstream release would block unrelated pull requests.

## Read a result

**CodeQL** covers Go, JavaScript and TypeScript, Python, Java and the workflow
files. Findings appear under the repository's code scanning alerts and do not
fail the analysis job. The Swift agent is not analyzed. Leave GitHub's default
CodeQL setup off, because it conflicts with this workflow.

**The dependency sweep** reads every committed `package-lock.json` with
`npm audit` and checks the Go module, including the standard library of the
release Go version, for Linux, macOS and Windows. The job summary ends in one
of three results:

- `PASS`: every target was checked and nothing reached the threshold.
- `FAIL`: the listed advisories need an update or a decision.
- `INCOMPLETE`: at least one target was not checked, usually because an
  advisory source did not answer. Output that is malformed or contradicts
  itself, and more than 40 targets, count the same way. This is not a clean
  result.

Names in the report show every unusual byte as `%XX`. Names longer than 120
characters are cut and end in a digest.

Python packages installed in workflows, Flutter fixtures and the Android and
Xcode toolchains have no lockfile here and are not covered.

**The upstream canary** has two jobs. One installs the published CLI and SDK
with the newest Playwright in an empty project, then runs plain Playwright, two
passing tests and one test that must fail. The failure counts only if the
receipt shows the planned test failing its order assertion, not a setup error
or another test. The summary names the stage that stopped. The other runs this source against the same Playwright release. If
only the first fails, users have the problem now and need a release. If
`Playwright without 9l` fails, start with the upstream release notes. After a
new version passes, add it to `playwright-compat` in
[CI](../.github/workflows/ci.yml) to keep it qualified.

Both jobs use Linux and the Chromium that Playwright installs.

## Time and retry budgets

Every job has a time limit except those that publish a release or deploy
Pages. The CI limits are at least 1.7 times the longest successful run among
37 sampled CI runs in December 2026. The demo smoke has 10 seconds per action,
2 minutes in total and a 5-minute step limit.

Tests and smokes run once. The upstream canary lets npm repeat a failed
download twice. No job uses `continue-on-error`. If a canary fails, read the
result before rerunning it, and record an intermittent failure in an issue.

## Rules the tests enforce

[Workflow policy tests](../internal/workflowpolicy/workflows_test.go) run in
the required `test` jobs. They check that:

- every action is pinned to a full commit, and every permission beyond
  `contents: read` is on a reviewed list
- each required check name on `main` is reported by exactly one workflow
- canaries read no secret, keep no checkout token and share no dependency
  cache, since a cache saved on `main` can reach a release build
- jobs have time limits and do not hide failures
- a Go test that needs a browser is named in a CI step that has one, and every
  test name in such a step exists; `go test -run` ignores a missing name
- `npm test` lists every `scripts/*.test.cjs` file

Thirteen browser tests were already unselected when the last check was added.
They are listed in
[selection_test.go](../internal/workflowpolicy/selection_test.go) and can still
skip in CI.

To rename a required job, change the ruleset for `main` and these tests in the
same step.
