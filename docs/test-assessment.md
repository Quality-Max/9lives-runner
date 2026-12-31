# Test assessment

Status: local advisory source assessment and opt-in creation provenance are
implemented. One isolated checkout defect is qualified with real Chromium.
General semantic review, automatic repair, arbitrary mutation controls and MCP
packaging remain planned.

A passing run establishes only the behavior asserted in that attempt. It does
not establish that a test protects the right requirement. `9l assess` reports
purpose, intent alignment, assertion adequacy, runtime evidence and engineering
quality separately, using `supported`, `concern` or `unknown`. No overall score
or model opinion upgrades unknown coverage.

## Local assessment

```sh
mkdir -p .context
go build -o .context/9l ./cmd/9l
.context/9l assess testdata/assessment/tests/checkout.spec.ts --requirements testdata/assessment/requirements.json --format json
.context/9l assess testdata/assessment/tests/checkout.spec.ts --titles
```

`--requirements` is optional. Without it, the code-level checks still run
(fixed waits, exclusive, disabled and conditionally skipped tests, missing and
unawaited assertions, early exits that bypass assertions, debugging leftovers, fragile selectors,
analysis limits). Requirement references are not
checked, `purpose` and `intentAlignment` stay unknown, `requirementsSHA256` is
omitted and the report lists the missing contract as a limit. An empty
`--requirements` value is a usage error rather than a silent skip. The text
report ends with a per-rule summary in which findings at the same location,
such as one suite modifier applying to several tests or one wait inside a
helper several tests call, count once, and an outcome unmapped in the file
counts once per requirement and outcome. `--titles` adds literal test titles (first 200
characters; computed titles are omitted) to the text and JSON report for local
use. Text output quotes them so control characters are not written raw.
Each test's line shows only the dimensions the assessment could judge; one
whose dimensions are all `unknown`, as they are without a requirements
contract, provenance or a run, shows its location alone. The JSON report
always carries all five.

Analysis limits repeat for every test that calls the same unresolved helper
or passes the same callback, so on a large suite they would crowd out the
rule findings. The text report therefore leaves `analysis-limit` findings out
of the test lines and sums them in one unindented line after the file's
tests, one count per limit code by descending count, for example
`analysis limits in this file: unresolved-helper ×37, nested-function ×12 (--limits lists them)`.
The line belongs to the file, not to the test printed above it. It counts
limits with the same rule as the per-rule summary: a location counts once
however many tests report it, and the call site is not part of the count, so
a limit inside a helper counts once for the helper's own line rather than once
per calling test. The per-file counts therefore add up to the summary's.
`--limits` restores one line per limit finding under its test, as for other
rules. Both are text options only: the JSON report lists every limit finding
either way and is identical with and without `--limits`.

Only `test` imported by name from `@playwright/test` or `@9l/playwright` is
recognised. A file that imports `test` only from another module, such as a
fixture file that re-exports it or another test runner's package, reports no
tests and says so: `unrecognizedTestImports` names the modules (package-like
names only; anything else is `(unnamed module)`), and an
`unrecognized-test-import` limit explains that its tests were not assessed,
instead of a silent "0 tests, 0 findings".

### Compare findings with a baseline

```sh
9l assess tests/ --write-baseline assess-baseline.json
9l assess tests/ --baseline assess-baseline.json
9l assess tests/ --baseline assess-baseline.json --since origin/main --fail-on-new
```

Every finding has a `fingerprint` and an `origin` with its path, starting line
and column, and ending line. The fingerprint includes the rule and code, the
origin path, a hash of the parser's source span with normalized line endings
and trimmed outer whitespace, and any requirement or outcome IDs. For helper
findings, the origin is in the helper. An early return or break is diagnosed
at the exit, with an origin spanning its enclosing control flow through the exit.
Adding unrelated lines above a finding moves its coordinates while preserving
its fingerprint. Editing the span or
renaming its file can change its fingerprint. Paths are relative to the
working directory except on Windows when a file is on another volume, where
its path is absolute. Use the same directory relative to the checkout each time.

`--write-baseline` saves a versioned, checksummed inventory of current findings.
Review it before accepting the findings in source control. The baseline binds
the policy, single-file or suite mode, input selectors, and the supplied
requirements and screen contents. Use the same selectors and assessment
inputs to read it. Directory and glob selections can gain or lose spec files.
The inventory counts a shared helper finding once across callers and counts
identical spans at distinct locations separately. Its checksum detects
accidental edits and truncation. Baseline writing and comparison require
all selected files to be assessed and the finding inventory to be complete.
Otherwise no report or baseline is written, and stderr counts the files that
failed per error code, such as `timeout: 2`.

`--baseline` marks current findings `new` or `persisting` and lists baseline
entries no longer found as `resolved`. Adding `--fail-on-new` makes new
non-informational findings exit 1. Assessment remains advisory and exits 0
by default. Invalid inputs, incomplete baseline inventories, incompatible
baselines and Git failures exit 2.

`--since <ref>` limits the report's findings to origin spans intersecting
added or modified lines between the Git commit and the working tree. This
includes staged and unstaged changes and unignored new files. A caller edit
alone does not include a finding inside an unchanged helper. Git index
exclusions and line separators that Git and the parser count differently
cause an error. Test information
and assessment dimensions still describe the analyzed source. Baseline
matching uses the complete inventory before applying the line filter. Resolved
entries have no current span and are shown only in unfiltered comparisons.
Save baselines from an unfiltered assessment with `--write-baseline` alone.

### Test IDs against inspected screens

A spec can name a test ID the app doesn't have, or one that several elements
share, and that only shows at run time as a missing or ambiguous control.
Save what the app's screens hold with `9l inspect` and check the specs
against it:

```sh
9l inspect --android --format json --out screens/bookings.json
9l inspect --ios --format json --out screens/login.json
.context/9l assess tests/ --screens 'screens/*.json'
```

`--screens` takes a saved `9l inspect --android` or `--ios` JSON result, or a
glob of them, and can be repeated (at most 64 screens, 4 MiB each). The MCP
`assess_test` tool takes the same as `screens`, paths inside the server's
working directory. Each literal test ID a target test passes to
`app.getByTestId(...)` (not an Android `controls` alias, nor a template or
variable) is looked up in every screen's `testIds`, which counts every element
carrying the ID, interactive or not:

- `screen-test-id/unobserved-test-id` (informational): no screen holds the
  ID. It may be on a screen that wasn't inspected, so it is never a concern on
  its own.
- `screen-test-id/repeated-test-id` (suspected): a screen holds the ID on more
  than one element, so `getByTestId` refuses it as ambiguous while they are
  all shown.

The report's `screens` lists each screen's path, SHA-256, platform, app and
number of test IDs, and names them in the text report, so a finding can be
traced to what it was computed from. A screen with more test IDs than inspect
keeps (`testIdsTruncated`) adds a limit, since an ID missing from it may still
be on it. Only IDs and counts are read; labels and copy are not. A result
without `testIds`, from a 9l before this policy, is refused: inspect the
screen again. Findings are advisory and change no verdict.

### Suites

```sh
.context/9l assess tests/ --format json
.context/9l assess 'tests/**/*.spec.ts' tests/smoke.ts --requirements requirements.json
```

A single regular file gives the single-file report described below. Several
inputs, a directory or a quoted pattern give one combined suite report
(`version` 1) with the shared `policy`, `requirementsSHA256`, `execution` and
`completeness`, one `files` entry per file holding its single-file `report` or
an `error` code, a `summary` (files, assessed, failed, unrecognized, noTests,
tests, findings and per-rule counts) and the union of limits. Older version 1
reports can omit `summary.unrecognized`. A missing count means the tool did
not report this distinction. Current reports include zero when no imports
were unrecognised. A file with an
unrecognised `test` import counts as `unrecognized`, not `assessed`, and the
text summary lists it as not assessed; unlike a failed file it does not make
the command exit 2. A file in which no test declaration is recognized, such as
a helper module given as a path, counts as `noTests`, not `assessed`: the text
report prints `file "<path>": no tests`, the summary reads, for example,
`2 files (1 assessed, 1 with no tests, 0 not assessed)`, and its report carries
a `no-tests` limit. It does not change the exit code. Its assertions are not
attributed to the specs that import it. A directory contributes files named
like Playwright's default `testMatch` (`*.spec.*`/`*.test.*` with `js`, `ts`,
`jsx`, `tsx`, `mjs`, `cjs`, `mts` or `cts`). A pattern matches path segments,
with `**` matching any number of directories, and takes every matching file. A
named file is taken as given. Walks skip `node_modules`, hidden directories and
symbolic links; repeated files are assessed once and listed in path order.

Each file keeps the single-file budgets. A suite is limited to 2,048 files and
64 MiB of source, which are checked before analysis, and to ten minutes
overall. At most four files, and at most half the CPUs, are analyzed at a
time. A file whose own analyzer timed out is retried once on its own after the
others, within the suite deadline. A file that cannot be assessed is
recorded with its code (the diagnostics below, or `source-limit`,
`suite-timeout`), and the other files are still assessed. The suite report is
then still written, with a limit noting the missing files, and the command
exits 2 with the count on stderr. `--agent-provenance` applies to a single spec
and is rejected for suites.

Assessment needs Node 22 or newer. A plain Go build includes the qualified
TypeScript 5.9.3 parser; it does not need npm, consumer TypeScript, a separate
parser installation or a runtime download. The parser is extracted into a
private temporary directory per assessment and removed after the owned helper
stops. Consumer `node_modules`, `NODE_PATH` and `NODE_OPTIONS` do not choose or
preload code. This also works when the consuming TypeScript package has no
JavaScript parser API. It parses source without importing the spec,
configuration or application. A spec is read as Playwright loads it: `.ts`,
`.tsx`, `.mts` and `.cts` files, and a source with no known extension, parse as
TSX, while `.js`, `.mjs`, `.cjs` and `.jsx` files parse as JavaScript with JSX,
where type annotations, `as`, `interface`, `enum`, `import type`, non-null `!`
and other TypeScript-only syntax fail as `typescript-in-javascript` because
Playwright applies no TypeScript transform to them and refuses to load the
file. Go owns the
helper's ten-second budget, cancellation, output limits and report validation.
Source is limited to 1 MiB, requirements to 256 KiB, recognized tests to 256
and combined assertions/waits/limit reasons plus distinct conditional suite
modifiers to 2,048, with at most 16 conditional modifiers applying to one test. Malformed, unavailable or over-limit
analysis exits 2; advisory findings exit 0. This is not a gate. Failures write
fixed diagnostics on stderr and no partial report on stdout: `node-unavailable`,
`parser-unavailable`, `syntax`, `typescript-in-javascript`, `annotation`, `limit`,
`output-limit`, `timeout`, `cancelled`, `helper-failed` or `invalid-evidence`. Raw helper errors and source
are suppressed. Newer syntax unsupported by the pinned parser remains a syntax
failure; independence from consumer TypeScript is not support for every future
language feature.

When you check requirements, use a shared contract, not a document per test:

```json
{
  "version": 1,
  "requirements": [{
    "id": "checkout-order",
    "reference": "requirements/checkout",
    "revision": "1",
    "expectedOutcomes": [{"id": "order-count", "description": "Checkout creates exactly one order."}]
  }]
}
```

Reference independently reviewed intent from a ticket, contract or supplied
outcomes. A requirement's outcomes may be spread over the tests in the
selected file or across the successfully assessed files in a suite. An
outcome mapped by an enabled test that references the same requirement covers
it for every test in scope that references the requirement and maps at least
one of its outcomes. Disabled tests, pre-execution conditional skips and
tests without the matching requirement reference cannot cover other tests.
A gap is reported on each affected test as `unmapped-in-file` for a single
file or `unmapped-in-suite` for a suite, and counted once per requirement and
outcome in the corresponding summary. A test that references a requirement
but maps none of its outcomes is reported for every outcome with code
`maps-no-outcome`, counted for each such test. Agent-inferred intent remains
a proposal until reviewed. The command
records the supplied contract hash; it does not retrieve or authenticate the
referenced requirement. Outcome IDs must be unique across the entire contract,
because outcome annotations have no requirement namespace. Requirement IDs must
also be unique. Both kinds of ID contain 1–80 ASCII letters, digits, `_`, `.` or
`-`, starting with a letter or digit. Place the requirement comment immediately
before the test statement and the outcome comment immediately before the
assertion statement:

```ts
import {test, expect} from '@playwright/test';

// @9l-requirement checkout-order
test('checkout creates an order', async ({page}) => {
  await page.getByRole('button', {name: 'Place order'}).click();
  // @9l-outcome order-count
  expect(await ordersForThisCheckout()).toHaveLength(1);
});
```

Named `test`/`expect` imports from Playwright or the local SDK, including aliases,
and inline block callbacks are recognized regardless of whether the title is
a literal, template or expression. A declaration inside a loop or generation
callback is inspected once; its runtime expansion is never guessed or executed.
Helpers, custom fixtures, branches, dynamic callbacks and shadowed bindings can
prevent complete analysis. Every report is explicitly partial. Test locations
identify recognized syntax; this inventory is not authoritative runtime
discovery. Limit findings carry one bounded code and location per reason:
`dynamic-callback`, `declaration-generation`, `nested-function`,
`conditional-flow`, `loop`, `poll-exit`, `shadowed-binding`, `runtime-skip`,
`unresolved-helper`, `unknown-matcher` and `possibly-soft`. `conditional-flow` marks a branch
that can skip an assertion: every `if` and `switch`; a `try` with a `catch`
clause, or one whose `finally` block holds a `return`, `break`, `continue` or
`throw` outside nested functions (any of which can discard a failure or leave
the block early); and a `?:`, `&&`, `||`, `??`, `&&=`, `||=` or `??=` whose
operand that may be skipped, a branch of `?:` or the right side of the
others, holds a call, a `new`, a tagged template, an `await` or a `yield`,
nested functions included, since only those can run a recognized assertion,
a wait or a helper. A `try`
with only `finally` catches nothing: a failure in it still fails the test
after the `finally` block runs, so it is no limit. A short circuit between
reads, comparisons and literals, such as `days.find((d) => d !== a && d > 0)`,
skips nothing that is analyzed and is no limit either; `cond &&
expect(x).toBe(1)`, `x ?? await helper()` and `ok ||= await
expect(status).toHaveText('Saved')` are limits. The condition
itself and the left side always run and do not count.

`vacuous-path/early-return-skips-assertions` identifies a conditional
`return` from the test callback that can bypass recognized assertions in
following statements. `vacuous-path/early-break-skips-assertions` identifies
the same risk within the loop a conditional `break` exits. Each finding
identifies the exit's location, a bounded description of the controlling
condition with comments and literal payloads redacted, and the number of
recognized assertions it can bypass. Assertions in other arms of the same
branch, in an enclosing `finally`, or following the loop a break exits do
not contribute to that count. Exits in nested functions and helpers do not
exit the test. The count uses structural control flow and resolved assertion
facts. Condition evaluation is limited to boolean literals and their
negations. The count treats switch cases separately and counts each loop
assertion once. Use
`test.skip(condition, reason)` when the test cannot run, or record a
[`9l-partial` annotation](cli.md) when it intentionally
checks only part of its behavior.

A `for`, `for…of`, `for…in`, `while` or `do` loop is not a branch. A loop
whose body holds assertions, actions and calls gives no limit of its own;
each assertion in it is recorded once, and whether or how often the loop runs
is not evaluated, so a loop over an empty list runs none of them. Branches,
calls and nested functions inside the loop remain limits of their own. A loop
that repeats a fixed wait in its body or in a condition or update, directly
or through an inlined helper, gives the `loop` limit; a wait in a `for`
initializer or a `for…of` or `for…in` input runs once and is read in order
without that limit. The limit is given because the order of waits and
assertions across iterations, which `absence-after-wait` depends on, is not
analyzed; it stays on a [recognized polling loop](#polling-loops) too. A nested function, such as a callback, is a
`nested-function` limit only when it holds a recognized assertion or wait,
directly or through an inlined helper, because how often and when it runs is
unknown; it is reported once, at the outermost such function. Calls, branches
and shadowed bindings inside any nested function remain limits of their own, so
a projection such as `(f) => f.token` adds none. A function passed to
`evaluate`, `evaluateHandle`, `evaluateAll`, `$eval`, `$$eval`,
`waitForFunction` or `addInitScript` on a browser fixture chain runs in the
page, where no test assertion or helper is reachable, and is not scanned.

Calls to helpers in the same file are resolved. A call to a non-generator
function declaration or `const` function is inlined when that name is bound
exactly once in the file, in a scope enclosing the call and outside the
function being scanned; any other binding of the name, in any scope, leaves
the call unresolved. The helper's direct `expect` facts, waits and limits are
attributed to the calling test, in execution order, up to four levels deep and
64 inlined calls per test. Each fact keeps the helper's own location and, for
assertions, waits and analysis limits, carries the test's call site as `site`
(`via` in text output), so a wait in a shared helper is listed under every
calling test but counted once in the summary, and a limit inside a helper
names the call in the test that reached it. A test reports each limit code
once, at the first place it is found, with that place's `site`. Inlining also stops before it could exhaust
the fact limit left after the file's own matcher and wait calls, or a fixed
work budget; an abandoned call is rolled back
and reported as `unresolved-helper` rather than failing the file. A
parameter given a browser fixture value (`page`, `request`, `context`,
`browser` or a chain on one) is a fixture inside the helper. When an `async`
helper's call is neither awaited nor returned, every assertion in it is
unawaited. Outcome annotations inside a helper apply to every test that calls
it. Recursion, deeper calls, `let`/`var` functions, parameters used as
callees and custom fixtures stay `unresolved-helper`.

A spec can also call a named or default export from a relative JS or TS
file. The analyzer follows ordinary imports into helper functions and into
methods on a `const` page object constructed from an imported class. A page
object can keep a fixture parameter or a locator built from it in a
constructor-initialized field and call its own methods. Class inheritance,
custom constructors, re-exports, dynamic loading, escaping instances and
ambiguous module paths leave the affected calls unresolved. The analyzer
reads source only. It follows at most four import edges per path, checks up
to 16 files and 64 import edges, and reads up to 1 MiB per file and 2 MiB in
total. The same inlining limits apply across files. Imported facts have a
256 KiB output budget. In restricted MCP sessions, relative source imports
must resolve inside the server's working directory.

Imported assertions require a straight-line call from the test. Conditional
calls, unresolved arguments, unknown calls before the helper, and uncertain
control flow in the helper leave its assertions unknown. The JSON report lists
the parsed dependency files and their SHA-256 digests in `helperSources`. Each
credited imported assertion in `assertions.helpers` carries its `source` path
relative to the spec directory, its line and column, the matcher, and the
outermost call `site` in the spec. Findings from those files use the same
locations.

A `// @9l-assertion-helper` comment, or a JSDoc line consisting of the tag,
directly before a function declaration, a `const` function or an import
declaration marks those bindings as reviewed assertion helpers. Only the last
comment before the declaration counts, and a mention of the tag inside other
comment text marks nothing. Each call counts as one attributable assertion at the call site,
taking `@9l-outcome` annotations from the calling statement; the helper body is
not inferred. A marker on an import applies to every binding it imports, so
split imports to mark only some. A marked `async` function whose call is
neither awaited nor returned is an unawaited assertion; any other unconsumed
marked helper gives `unknown-matcher`, because whether it returns a promise is
unknown. Like outcome annotations, the marker is a
reviewed claim, not proof. Other calls outside the imported test/expect chains and built-in
browser fixture chains can produce `unresolved-helper`; this can include
harmless utility calls. A shadowed expect binding's matcher
calls are excluded conservatively. A call through a test binding redeclared in
an enclosing scope, such as a parameter or loop variable named `test`, is not a
declaration and adds nothing to the inventory. Limit findings retain independently visible
waits, exclusive/disabled syntax and recognized asynchronous matcher findings.
Unsupported analysis never produces `no-direct-assertion`; a supported body
with no recognized assertion still produces a suspected absence finding.

Target tests are recognized too. A file-level `const` initialized with
`createTargetTest(...)` imported from `@9l/playwright`, under any alias and
optionally followed by `.extend(...)` calls, declares tests like `test`. A
spec may also import `test` from a relative module (as
`import {test} from './fixtures'`, or `'./fixtures.js'` for `fixtures.ts`);
`9l assess` then reads that module, and when it declares and exports `test`
that way (`export const test = ...` or an export list naming such a `const`),
the spec's tests are target tests too. Because any local module a spec loads
can replace a shared fixture's `app` with a top-level `test.use`, the credit
holds only while the spec loads local code through named fixture imports or
passive helper modules. These helper modules can declare functions and simple
classes and import other passive dependencies without running top-level user
code. The fixture module itself must load no local code and export its fixture
only as `test`; otherwise its tests are
recognized without target credit. The module is only read and analysed for its
exports, within the source limit and the file's time budget; the report names
each module read and its SHA-256 as a `target-fixture-module` limit. One that
cannot be resolved, read or recognized leaves the import unrecognized. In
such a test the `app` fixture (also when renamed, as in `{app: phone}`) is the
target app, and these calls are asynchronous assertions with the same await,
catch, outcome and absence rules as a Playwright matcher: `toBeVisible`,
`toBeHidden`, `toHaveText`, `toHaveState` and `toHaveError` on a control from
`app.getByTestId(...)`, whether written directly, held in a `const` or passed
to a resolved helper, and `app.toHaveKeyboard(...)`. `toBeHidden` and
`toHaveKeyboard(false)` are absence checks. Actions such as `tap`, `fill` or
`back` are not assertions, so a target test with only actions receives
`no-direct-assertion`. The app is not treated as a target app when an
`.extend(...)` or `test.use(...)` argument may define `app` (an `app` key, a
computed key, or a spread or value the analyzer cannot read); a factory from
another module or a `let` binding is not recognized. Each use of a name is
resolved to its innermost declaration in scope, so a control declared in a
block does not leak out of it and a parameter that shadows `app` is not the
app; a name that is ever written (also by a `for…of`/`for…in` header), or
declared with `var` or as a function, is neither the app nor a control, and a
`const` in a `case` clause is scoped to the whole `switch`. Nothing in a
function is credited once it assigns a property named like a target matcher or
`getByTestId`, nothing is passed to a helper at or after a spread argument, and
a target promise handed to `expect(...)` is that matcher's subject rather than
an assertion. A target test binding that is used other than by calling it or
reading a property (an alias, `test['use']`, an argument) is not trusted. Recognition is source evidence only: at run time a
target assertion is reported by the worker (`targetAssertions`) and is never
independently verified.

Each test lists the assertions it is credited with as
`assertions: {"count": N, "matchers": [...]}`: every recognized matcher in its
body and in the helpers resolved from it, and every marked helper
call, whatever limits the test also has. `matchers` holds the distinct names,
sorted: names from the pinned Playwright API, `custom` for any other matcher
`assertion-helper` for a marked helper call and `target:<matcher>` for a
target assertion; other source identifiers are not reported. Caught probes are not counted. The text report prints
`recognized assertions: 2 (toBe, toEqual)` under a test with any. A test whose
direct assertions sit beside one unresolved helper call therefore no longer
reads like a test with no visible assertion, while the `unresolved-helper`
limit stays at that call and covers only what the helper itself asserts.
The list records what the source contains, not what runs: an assertion inside
a loop, a branch or a nested function is listed even though it may run any
number of times, including none, and the limits say so. It changes no
dimension. Assertion adequacy still becomes only `concern` or `unknown`, as
static rules cannot show that assertions are adequate, and runtime evidence
stays `unknown` because nothing is executed.

| Finding | Classification | Meaning |
| --- | --- | --- |
| Required outcome lacks an assertion annotation | suspected | No test in the file maps it, or this test maps none of the requirement's outcomes; helpers may protect it. |
| No direct expect matcher in a supported body | suspected | No recognized direct assertion; unsupported bodies keep adequacy unknown. |
| Async matcher neither directly awaited nor returned | suspected | Inspect how its promise is consumed. |
| Matcher whose failure is caught (`caught-assertion`) | informational | A conditional probe that cannot fail the test; it is not counted as an assertion. |
| `waitForTimeout` or `test.only` syntax | demonstrated | That syntax exists; runtime effect still needs context. |
| `waitForTimeout` that is the step of a bounded polling loop (`fixed-wait/poll-step`) | informational | Not a sleep before a check; see [polling loops](#polling-loops). |
| Absence assertion first after a fixed wait (`absence-after-wait`) | suspected | A slow application also passes it; assert a positive completion signal first. |
| `test.skip`/`test.fixme` declaration, unconditional suite modifier or enclosing suite | demonstrated | Disabled syntax is present; review before relying on this test. |
| Conditional or after-hook `test.skip(condition, reason)`/`test.fixme(...)` suite modifier | informational | Whether it skips this test is not evaluated; no concern is raised. |
| `test.fail()` in an `afterEach`/`afterAll` hook (`after-hook-fail`) | demonstrated only for an unconditional `afterEach` call; suspected otherwise | Playwright 1.61.1 through 1.66.0 count a failed test as an expected failure and exit 0; a real failure reports green. |
| Suite modifier whose condition reads `process.env` | suspected | The test may not run in some environments, such as CI; confirm a required run still executes it. |
| Unknown requirement or unsupported analysis | unsupported | Supply reviewed intent or inspect manually. |

A known requirement mapping supports **purpose** only. Even complete outcome
annotations leave semantic alignment and assertion adequacy unknown. Static
assessment always says execution `not_run` and runtime evidence `unknown`.
Suite modifiers (`test.skip()`, `test.skip(condition, reason)` or the fixture
callback form, at file or `describe` level or in a `beforeEach`/`beforeAll`/
`afterEach`/`afterAll` hook) are not test declarations. They apply to every
recognized test in that suite, including tests declared before them.
`test.skip()` and `test.skip(true, ...)` disable those tests; `false` is
ignored; any other condition, a modifier under a branch, or one in an
`afterEach`/`afterAll` hook produces `conditional-skip` at the modifier's
location. After hooks run once test bodies have run: Playwright 1.61.1 through
1.66.0 report a passing test skipped from `afterEach` and only some results
skipped from `afterAll`, so neither disables the suite. Modifiers inside other functions
cannot be attributed from source and are ignored. A `test.fail()` modifier
with the same call shapes is reported only in an `afterEach`/`afterAll` hook,
as `after-hook-fail` at the call: Playwright 1.61.1 through 1.66.0 apply it to
the test that has just run ([microsoft/playwright#43738](https://github.com/microsoft/playwright/issues/43738)),
so a failed body becomes an expected failure and the run exits 0. Unconditional
(`test.fail()`, `test.fail(true, reason)`) in an `afterEach` hook it is
demonstrated; with a condition, under a branch, or in an `afterAll` hook it is
suspected, as whether it applies to this test is not evaluated — an `afterAll`
hook follows only the group's last test; `false` is ignored. The documented forms, a `test.fail('title', ...)` declaration and a
body-level `test.fail(condition)`, are not reported. Playwright treats a string
followed by a function as a declaration at runtime, so only calls that cannot
be one are modifiers: no arguments, one non-title argument, a fixture callback
or syntactically boolean first argument (`true`, `!x`, a comparison), or a
non-title condition followed by a literal reason. Ambiguous calls such as
`test.skip(name, run)` stay disabled declarations; `test.skip(isMobile,
REASON)` is therefore misread as a disabled test. Body-level conditional skip/fixme calls remain
unsupported; their conditions are not evaluated. A modifier whose condition
argument, or an enclosing `if`, conditional or logical expression, reads
`process.env` gives `environment-skip` instead of `conditional-skip`; values
copied out of `process.env` first are not traced.
Every `waitForTimeout` gives `fixed-wait`, or the informational
`fixed-wait/poll-step` in a [polling loop](#polling-loops). When the first recognized assertion
after a wait, in execution order through resolved helpers, checks that something is absent or did not happen, the test also
gets `absence-after-wait` at that assertion, which raises an assertion adequacy
concern: if the application is merely slow, the check still passes. Absence
assertions are `toBeHidden`, `toBeFalsy`, `toBeNull`, `toBeUndefined`,
`toHaveCount(0)`, `toHaveLength(0)`, `toBe`/`toEqual`/`toStrictEqual` with `0`
or `false`, `toEqual`/`toStrictEqual` with `[]`, `toBeVisible({visible: false})`,
`toBeAttached({attached: false})`
and any other matcher negated with `.not`; negating an absence matcher, such as
`not.toBeHidden()`, makes it a presence check. A recognized positive assertion
between the wait and the absence check counts as a completion signal. An
unresolved helper in between might be one too, so the finding stays suspected.
Async matcher detection follows the Playwright 1.61.1 API, whose matchers are
unchanged through 1.66.0 (CI checks each release's type declarations),
including locator, page, API-response and function assertions, any
matcher chained through `resolves` or `rejects`, and any matcher on
`expect.poll(...)`, including one called on an `expect.configure(...)` chain.
These are read from the syntax tree, so spacing and line breaks do not hide
them. Generic and snapshot matchers are synchronous. A matcher is consumed when it, or a `then`/`catch`/`finally`
chain on it, is awaited or returned by the function being scanned; the chained
promise methods are not themselves matchers. A matcher that is an element of
an array literal passed to `Promise.all`, `allSettled`, `race` or `any` is
consumed when that call (or a chain on it) is awaited or returned, so
`await Promise.all([expect(a).toBeVisible(), expect(b).toBeVisible()])` is not
reported, and these combinators are not unresolved helpers. A nested
function's concise body or `return` passes the promise to a caller the
analysis cannot see, so it is not reported as unawaited and the
`nested-function` limit stands, except when the caller discards it: a callback
passed to `forEach`, or to `map`/`flatMap` whose resulting array of promises
is dropped as an expression statement, looking through parentheses in both
cases. Any other matcher, such as a custom `expect.extend` matcher or
one added in a later Playwright release, that is neither awaited nor returned
gives the `unknown-matcher` limit, because whether it returns a promise is
unknown.
A matcher whose failure is caught cannot fail the test, so it is read as a
conditional probe, such as
`await expect(heading).not.toContainText('May').catch(() => next.click())`,
not as an assertion. A failure takes one of two forms. An asynchronous
matcher (above) rejects its promise; a synchronous one throws while the
expression is evaluated, before any promise exists. A rejection is caught by
`.catch(handler)` or `.then(onFulfilled, onRejected)` on the matcher, by
`Promise.allSettled` holding it, or by such a handler on the `Promise.all`,
`race` or `any` call holding it. None of these catches a throw, so
`await Promise.allSettled([expect(a).toEqual(b)])` stays an assertion. A
`try` block of the same function whose `catch` does not rethrow catches a
throw, and a rejection only when it is awaited inside the block:
`try { return await check(page); } catch {}` catches it, while
`try { return check(page); } catch {}` lets the returned promise reject after
the block. A failure leaves a resolved helper when the helper's own body
throws it, or awaits or returns the rejecting promise; it reaches the call
site as a rejection if the helper is `async` and in its own form otherwise,
and is caught or not there by the same rules, through every level of
inlining. A failure inside a function nested in the helper goes to that
function's caller and is not traced to the call site. A marked helper is
caught when its call is: a rejection if it is a same-file `async` function,
otherwise both a throw and a rejection. A matcher outside the pinned API,
whose form is unknown, is likewise caught only when both forms are; when just
one is, it stays an assertion and gives the `unknown-matcher` limit. A soft
matcher, `expect.soft(...)` or one through `expect.configure(...)` whose
`soft` option is `true`, records its failure on the test whether or not
anything catches it, so it is never a probe. Each `expect.configure` call
merges its options over the ones it was called on, so the outermost call that
sets `soft` decides, and within one object the last property does. When that
cannot be read, because the options are a variable, a spread, a computed key
or a `soft` value other than `true` or `false`, a caught matcher stays an
assertion and gives the `possibly-soft` limit rather than being credited
silently or read as a probe. A call made on `expect.configure(...)` itself,
such as `.configure(...)` or `.soft(...)`, is not a matcher. A handler is
read through parentheses, `as`, `satisfies` and a non-null `!`. A handler rethrows when
its own body, outside nested functions, has a `throw` statement or a
`Promise.reject` call; any other handler, including a named function whose
body is not visible, is taken to swallow the failure. A promise ignores a
handler that is not a function, so a `.catch()` with no handler, a handler
that is a literal of any kind (such as `false`, `0` or `'x'`), an array or
object literal, a template, `null`, `undefined`, `void`, `typeof` or a prefix
operator such as `!` or `-`, a chain ending only in
`.then(onFulfilled)` or `.finally`, and a `try` with only `finally` still
reject, so those matchers stay assertions. A probe gets `caught-assertion`
(informational) at the matcher and does not count as an assertion for
`no-direct-assertion`, for outcome mapping or as the positive completion
signal between a fixed wait and an absence check. Rejections caught further
away, such as by a caller of an unresolved helper or around a nested
function, are not traced.
Debugging leftovers and locators tied to page structure or element order are
engineering-quality findings, reported once per test at their location, with
`site` when they are in a helper the test calls. They are found wherever test
bodies and resolved helpers are scanned, including nested functions, and add no
`nested-function` limit; hooks, unresolved helpers and page functions are not
scanned. `debugging-leftover` (demonstrated) has the codes `page-pause`, for a
`pause()` call on a browser fixture chain, and `debugger-statement`.
`fragile-selector` (suspected) has the codes `xpath`, `positional-css` and
`position`. It checks literal selectors passed to `locator`, `frameLocator`,
`$`, `$$`, `$eval`, `$$eval`, `waitForSelector` and the page actions that take
a selector first. `fill`, `type`, `press`, `selectOption`, `setInputFiles`,
`getAttribute`, `dispatchEvent` and `dragAndDrop` are checked only in their page
form with a second argument that is not an options object, so a value typed
into a locator, such as `fill('//example.com')`, is not a selector. A part of a
`>>` chain is XPath when it starts with `xpath=`, `//` or `..`, optionally after
opening parentheses. CSS order pseudo-classes such as `:nth-child`,
`:first-child` and `:last-of-type` are `positional-css`; `nth=`,
`:nth-match()`, `first()`, `last()` and `nth()` with a literal index are
`position`. Template selectors with substitutions are not checked.
In target tests, four more codes mark native locators tied to on-screen copy
or position. `app.getByTestId(name)` whose name is an Android `controls`
alias (declared under an `androidTargetDriver` call from
`@9l/playwright/android`, in the spec or in the fixture module it imports
`test` from, directly or through a top-level const) is `copy-alias` for an
exact `text`, `accessibilityId` or `hint`, `partial-copy-alias` for an
`accessibilityIdSuffix` or `accessibilityIdContains`, and `data-alias` when
the copy contains a digit, such as a count, date or tab position; an alias
declared with several matchers carries the most fragile one. `app.tapAt` with
a numeric literal `x` or `y` is `literal-coordinates`; a point computed from a
control's `bounds()` is not. Aliases behind spreads or computed names, and a
driver imported from elsewhere, are not read. `9l inspect --android` shows
which controls on a screen lack a resource ID.
Role locators without a `name` are not findings: the role can be unique by
design. Debugging and selector findings have their own budget of 512 per file,
separate from assertion and wait facts. Beyond it, the rest are dropped and the report
lists a limit. A markdown fence outside a string or comment is a `syntax`
failure, not a finding.

Findings carry locations, requirement/outcome IDs, rationale and suggested
action. Reports bind source, contract, TypeScript and policy versions; changed
inputs invalidate prior assessments. Policy `assessment-source-v24` adds the
informational `fixed-wait/poll-step` code and the `poll-exit` limit for
[polling loops](#polling-loops); helper version 21 adds `poll` to each wait,
and report version 3 and suite version 1 are unchanged. Save a new baseline
after upgrading. Policy `assessment-source-v23` reports
a `&&=`, `||=` or `??=` whose right side holds a call, `new`, tagged
template, `await` or `yield` as `conditional-flow`, as it does for `&&`,
`||` and `??`; helper version 20, report version 3 and suite version 1 are
unchanged. Policy `assessment-source-v22` adds
`vacuous-path` findings and source span positions and digests for finding
fingerprints. Helper version 20 carries `earlyExits` with controlling paths
and finding origin spans. Report version 3 and suite version 1 are unchanged.
Policy `assessment-source-v20` adds
bounded attribution across relative imports and exposes `helperSources`,
`assertions.helpers` and `source` on findings from imported files. Its helper
version is 17.
Suite assessment also checks mappings across successfully
assessed files and introduces the code `unmapped-in-suite`. Report version 3
and suite version 1 are unchanged. Policy `assessment-source-v19` no longer
reports a `try` with only a `finally` that cannot end it early, or a `?:`,
`&&`, `||` or `??` whose skippable side holds no call, `new`, tagged
template, `await` or `yield`, as `conditional-flow`, and gives an analysis
limit inside an inlined helper the test's call site as the finding's
optional `site`; the helper version is 16 and its limits gain that optional
`site`, report version 3 and suite version 1 are unchanged, as finding `site`
was already optional. Policy `assessment-source-v18` adds the
`screen-test-id` rule (`unobserved-test-id`, `repeated-test-id`) for
`--screens`, the per-test `testIds` fact and the report's optional `screens`;
the helper version is 15, report version 3 and suite version 1 are unchanged.
Policy `assessment-source-v17` adds the
`copy-alias`, `partial-copy-alias`, `data-alias` and `literal-coordinates`
codes of `fragile-selector` for target tests, and a fixture module's
`aliases` in the analyzer's exports; the helper version is 14, report
version 3 and suite version 1 are unchanged. Policy `assessment-source-v16` recognizes
`createTargetTest` declarations and credits target assertions as
`target:<matcher>`; the helper version is 13, report version 3 and suite
version 1 are unchanged. Policy `assessment-source-v15` adds the
`after-hook-fail` rule and the `afterHookFails` fact; the helper version is
12, report version 3 and suite version 1 are unchanged. Policy
`assessment-source-v14` reads a
matcher whose failure is caught as a probe with the informational
`caught-assertion` rule (with the `possibly-soft` limit for a caught matcher
whose `soft` option cannot be read), no longer reports a plain loop as `conditional-flow`
(only a loop repeating a fixed wait gives the new `loop` limit), lists each
test's credited `assertions`, and counts a file with no tests as `noTests`
with a `no-tests` limit instead of as assessed. The helper version is 11;
report version 3 and suite version 1 are unchanged, as the new fields are
additive. Policy `assessment-source-v13` parses
`.js`, `.mjs`, `.cjs` and `.jsx` specs as JavaScript, so TypeScript-only syntax
in them is a `typescript-in-javascript` failure instead of a clean report; the
helper version was 10 and report version 3 is unchanged. Policy
`assessment-source-v12` removes
the noisy `unnamed-role` advisory introduced in v11. The `debugging-leftover` and `fragile-selector` rules and
`hazardsTruncated` limit remain; the helper version was 9 and report version 3
is unchanged. Policy `assessment-source-v10` excludes
pre-execution conditional skips from outcome coverage lenders while retaining
after-hook tests whose bodies ran. Policy `assessment-source-v9` counts
outcome mapping only from enabled tests that reference the requirement and
gives `unmapped-outcome` findings the codes `maps-no-outcome` and
`unmapped-in-file`, so summaries count them as
`unmapped-outcome/maps-no-outcome` and `unmapped-outcome/unmapped-in-file`.
It also follows a matcher's promise into `Promise.all`-style combinators and
through `forEach`/`map` callbacks, as described above.
Policy `assessment-source-v8` narrowed the `nested-function` limit as described
above; report and helper versions were 3 and 6. This update increments the helper
version to 7 for after-hook attribution; report version 3 is unchanged. Policy
`assessment-source-v7` replaced version 2/source-v3. Every finding now carries
`code`: the limit reason for `analysis-limit` findings, the case for
`unmapped-outcome` findings (from v9), and the rule name for all others, so `rule` is the finding family and `code` the specific reason.
Consumers must also accept the `informational` classification, the
`conditional-skip`, `environment-skip`, `after-hook-fail`, `absence-after-wait`,
`debugging-leftover`, `fragile-selector` and `caught-assertion` rules, the
`unknown-matcher`, `loop`, `poll-exit` and `possibly-soft` limit codes, an absent `requirementsSHA256`, an
optional test `title`, an optional finding `site`, the test `assertions`
summary and the suite summary's `noTests` count before upgrading. The requirement
contract version remains 1. Agent provenance snapshots are version 2, which
adds the local import graph; version 1 snapshots are still accepted, and the
report's `agentProvenance` may carry the optional `dependencies` and
`dependencyChanges` fields (see
[agent provenance](#agent-creation-and-execution-provenance)). Reports omit source, requirement prose and raw diagnostic
payloads, and omit titles unless `--titles` is given.

### Polling loops

A `waitForTimeout` gives the informational `fixed-wait/poll-step` instead of
`fixed-wait` when it only advances a bounded poll. All of this must be
readable in the function that holds the loop:

- A deadline ends the loop. Once it has passed, either the loop condition cannot
  hold or no path through the loop body reaches another iteration. The deadline compares `Date.now()`, read
  in the loop, with a value set before it: `Date.now() < deadline`, where
  `deadline` is `Date.now() + ms`, or `Date.now() - start > ms`. A duration
  that source shows to be infinite, not a number, zero, negative or 2^31 ms or
  more, such as `1 / 0` or `1e999`, is not a deadline. A duration passed to the
  helper that holds the loop is read in the scope of the call, through further
  helpers too. A name that is assigned again, or a local or argument that cannot
  be followed, such as a `var`, an omitted argument without a default or a
  spread, is not one either.
- The deadline is what ends it. Before it has passed, a path leads from the wait
  to another iteration: `if (found) return; else throw` after the wait leaves
  none, whatever deadline the loop also mentions. Complementary checks of the
  same value or locator count as one check. A wait known to be as long as the
  deadline, an attempt count, a list the loop runs over, or an exit on something
  the loop cannot change can also allow a single iteration, so none of these
  is a poll.
- Something else can end it too: a call, or state that a call result or an
  event handler changes. `while (Date.now() < deadline)` alone is a sleep.
- The wait is a directly awaited statement of that loop. Only the last wait
  that can lead to another iteration is the step; another one is a sleep.

Any other loop keeps `fixed-wait`, including one with a deadline passed in as a
parameter, moved in the loop or tested in a helper, one that ends in an
unconditional `return`, and a wait inside a helper that the loop calls. A
duration source does not show, such as an option, a fixture, an import or an
environment value, is taken to be finite, and conditions on different values or locators are taken to
be independent.

How the loop ends decides what an absence check after it gets:

| Ways out of the loop, other than a throw | First assertion after it checks an absence |
| --- | --- |
| Each follows a page read that found something | No finding. |
| The deadline alone can end it | `absence-after-wait`, suspected: the loop may only have waited. |
| Anything else | `analysis-limit/poll-exit`: review the loop. |

A page read is an awaited `isVisible`, `isEnabled`, `isDisabled`, `isEditable`,
`isChecked`, `isHidden`, `count`, `textContent`, `innerText` or `inputValue` on
a browser fixture chain, used directly or through a `const` of the same
iteration. It must have found something: visible, a count of at least one, a
given text. A zero count or a hidden element is also what a slow application
gives. `every` over `await Promise.all(list.map(...))` counts only when the list
is known to have an element, as an array literal in the call does. No action may
run between the read and the exit, and none in a `finally` block that runs on
the way out: in the loop, around it or around the call, unless an assertion
comes first. A call other than a page read, `console`, `off` or
`removeListener` counts as an action there, `page.unroute` included, and gives
`poll-exit`. A poll whose failure is caught, or that is
not directly awaited, gives `poll-exit`, since the test can go on without the
observation. So does a timed-out poll followed by an `if` that throws and tests
a name the loop uses, because that check is not evaluated. A fixed wait before
the loop, or a second one in it, keeps `absence-after-wait`.

## Maintaining the bundled parser

The compressed parser, Apache license and SHA-256 manifest live in
`internal/assessment/parser/` and are embedded into the binary. The Go helper
verifies the compressed asset, decompressed code and license before use. To
reproduce assets from the locked dependency:

```sh
npm ci
node scripts/bundle-assessment-parser.cjs
npm run parser:check
npm run smoke:assessment-portability
```

CI checks decompressed source and license bytes against the locked package,
and verifies the committed compressed stream's checksum. Gzip encodings may
differ between Node/zlib releases without changing the parser. CI exercises an actual Go-built binary
from consumer directories with no TypeScript and a controlled incompatible
package. Changing the pin requires changing the bundler/analyzer/Go version
checks, updating the locked npm dependency and manifest, and running syntax,
portability and browser qualification again. The asset adds approximately
1.6 MiB to the Go artifact; Node remains a runtime prerequisite.

See the [assessment validation and handoff](validation/assessment-and-efficiency-2026-10-08.md)
for prior review fixes, consumer review boundaries and measured runner costs.

## Agent creation and execution provenance

Capture a snapshot immediately after an agent creates or deliberately revises
the selected spec:

```sh
.context/9l provenance path/to/checkout.spec.ts --agent codex > .context/checkout-creation.json
.context/9l assess path/to/checkout.spec.ts --requirements requirements.json --agent-provenance .context/checkout-creation.json --format json
.context/9l run path/to/checkout.spec.ts --agent-provenance .context/checkout-creation.json --timeout 30s --deadline 60s --attempts 1 --format json
```

Use `claude` or another declared agent ID as appropriate. The snapshot
contains declared agent, branch, HEAD, selected source digest, relative-path
digest and workspace-root digest. No Git remote URLs, configuration contents or
credentials are collected. An attached branch and one exact spec are required. Identifiers
and branch names use a bounded ASCII allowlist; unsupported names and detached
HEAD fail capture.

Snapshot version 2 also covers the spec's local import graph. Capture scans
the spec and every local module it reaches, without executing them, for
`import … from`, `export … from`, side-effect `import '…'`, and
`import('…')` or `require('…')` with one literal argument. Relative
specifiers (`./`, `../`, and `.\`/`..\` where backslash is a path separator)
are resolved as the Playwright loader does: the exact
file, then `.js`→`.jsx`/`.ts`/`.tsx`, `.jsx`→`.tsx`, `.cjs`→`.cts`,
`.mjs`→`.mts`, an extensionless name with `.js`, `.ts`, `.jsx`, `.tsx`,
`.cjs`, `.mjs`, `.cts` or `.mts`, then a directory's `index` file. Script and
TypeScript modules are followed transitively; other files, such as JSON
fixtures, are digested but not parsed. The lockfiles (`package-lock.json`,
`npm-shrinkwrap.json`, `pnpm-lock.yaml`, `yarn.lock`, `bun.lock`,
`bun.lockb`) in the nearest directory between the spec and the repository
root are digested too. Each entry in `dependencies` is a repo-relative `path`,
a `kind` (`import` or `lockfile`) and a `sha256` of its bytes; contents are
never stored. `dependenciesSHA256` digests the sorted list, and an empty list
is omitted. Modules are identified by their real repo-relative path, so a hard
link reached from two directories is followed from each, and a lockfile the
spec also imports is recorded once as a lockfile. A leading UTF-8 byte order
mark is skipped when scanning and kept in the digest.

Package, built-in and path-alias imports (`@playwright/test`, `node:fs`,
`@/helpers`, `#internal`) are not followed, and files under `node_modules`
are not read: installed packages are left to the lockfile. Capture fails,
so provenance stays unknown rather than matching, when a local import cannot
be resolved, resolves outside the repository (including through a symlink),
is a `file:` URL or uses escape sequences other than `\\` and quotes, when a
specifier is absolute (a leading `/` or `\`, a drive letter such as `C:` or a
UNC path, treated as outside the repository on every OS, even when it names a
file inside it), when `import()` or `require()` has
a non-literal argument, or when the graph exceeds 256 local modules, 1 MiB per
module, 8 MiB together or 64 MiB per lockfile. `9l provenance` then exits 2
with the reason, `assess` warns with it, and `run` refuses execution with it
in the error receipt. The scan is lexical rather than a full parse. It skips
comments, strings, templates and regular expressions, but unusual syntax, such
as a regular expression directly after `)` or `}` or a quote in JSX text, can
be misread and hide an import later on the same line. The import scan does
not cover files read at runtime or modules reached through TypeScript
`paths` aliases.

Use the repeatable `--include` option to bind individual files outside that
graph, such as a build manifest or reviewed application inputs:

```sh
.context/9l provenance tests/checkout.spec.ts --agent codex \
  --include build/manifest.json --include app/checkout.ts > .context/checkout-creation.json
```

Paths are relative to the selected spec's Git worktree root, regardless of
the current directory. Use clean slash-separated paths to regular files,
without `.` or `..` segments, symlinks, or `.git` components. Directories
and duplicate paths are rejected. The option accepts up to 32 files, with
paths up to 512 bytes, files up to 8 MiB each and 32 MiB total.

An included file is hashed without scanning or executing it. With this
option the snapshot is version 3 and `scope` on comparison is
`"spec-local-imports-and-explicit-inputs"`. Included files appear in
`dependencies` with `kind: "input"`, alongside any graph entry for the same
path. Snapshots and receipts contain these relative paths and digests, so
choose inputs whose names can be shared and keep credentials out of the
selected files. Assessment and execution recapture the inputs named in the
snapshot. A changed input is a dependency mismatch. If any included file
disappears or becomes unreadable, capture is unavailable and provenance is
unknown.

A version 2 comparison has `scope: "spec-and-local-imports"` and a
`dependencies` status. In versions 2 and 3, when that status is `mismatch`,
`dependencyChanges` names each `modified`, `added` or `removed` path, and the
text output prints one line per change. Version 1 snapshots are still accepted
and compared with `scope: "spec"`: `assess` and both `run` checks capture the
checkout without scanning or comparing its imports. An import a version 2
capture would refuse does not make the comparison unknown. Capture a new
snapshot to cover imports.

Assessment compares the supplied snapshot with the current checkout; mismatches
remain advisory and unavailable capture remains unknown, with a generic warning
on stderr when capture was explicitly requested (it names the reason when the
import graph could not be captured). Raw Git errors are not emitted.
It also rejects a source change between reading input and capturing provenance.
Execution checks before launching the worker and again after it completes.
A mismatch or unavailable capture prevents success, records an error receipt
and is not retried.
Plan/dry-run do not execute these checks. Existing runs without the flag are
unchanged; absent provenance means unknown.

These checks use point-in-time snapshots and cannot detect changes reverted
between captures, hash the whole working tree or installed packages, verify a
remote deployment or prove the named agent wrote the spec. Separate worktrees
and a recorded application build are needed for stronger isolation. Do not
replace a mismatched record just to obtain green; explain a deliberate
revision and retain its old record.

## Checkout qualification

The independent fixture requirements are: checkout creates exactly one order
with selected items and quantities; separately, checkout shows confirmation.
The three fixture tests check a banner against the order requirement, a banner
against the confirmation requirement, and order count/items against checkout.

```sh
npm exec playwright install chromium
npm run smoke:assessment
```

The script copies the fixture into a temporary isolated project and executes it
through the ordinary Go/Playwright adapter with real Chromium, finite budgets
and retries disabled. It checks receipt validation, test completeness, evidence
checksum and exact assertion attribution. No model or account is required.

| Control | Order-requirement banner | Confirmation banner | Count/items test |
| --- | --- | --- | --- |
| Baseline | passes | passes | passes |
| Success shown, order discarded | misses defect | passes confirmation requirement | detects at order-count assertion |
| Setup failure | inconclusive | inconclusive | inconclusive |
| Test timeout | inconclusive | inconclusive | inconclusive |

Only rejection at the fixture's count matcher/source location qualifies as
detected. Setup errors, unrelated assertions and timeouts never qualify. The
selected-item assertion has a passing baseline but no independent defect
control. This experiment supports one synthetic defect hypothesis, not general
correctness, real-provider accuracy or a production benchmark. It does not
upgrade the static report's runtime dimension.

Bounded assessment and qualification summaries are written to
`.context/assessment/`. Temporary raw reports are removed; the summary retains
their digests and attempt IDs, not replayable raw evidence. CI runs this smoke
in its Chromium SDK job.

## Combining the free QA skills

The repository [9lives-qa skill](../skills/9lives-qa/SKILL.md) coordinates available
`test-quality-review`, `flaky-selector-scan`, `qa-triage` and, when release review
is requested, `qa-quality-gate`. They propose findings and repairs while 9lives
owns bounded execution, provenance and receipts. Missing specialist skills are
disclosed; direct review still works. Broader website audits apply only when
requested. These are optional instructions, not runner plugins or an automatic
quality gate. They require no platform account; agent/model usage may cost money.

The skill can also run the
[QualityMax grader](https://github.com/Quality-Max/qualitymax-grader)
(`npx --yes qualitymax-grader@0.2.0 <spec> --format json --min-grade F`) when
a project already uses it or wants its hygiene score. It grades source A–F
from text patterns. Assessment reports the grader's defect checks itself: pause
and debugger leftovers, XPath and positional selectors, broken syntax and
markdown fences, missing assertions, `.only`/`.skip`, fixed waits and
TypeScript-only syntax in a JavaScript spec; the grader adds only style checks
such as `test.step()` use, file length, a minimum assertion count and a
`page.goto()` call. Its grade stays separate from this report. It is not a
dimension, a gate or evidence of coverage: it gave
`testdata/assessment/tests/checkout.spec.ts` a B (89/100), while assessment with
the fixture's requirements reports a test that maps none of its requirement's
outcomes. 9lives does not bundle or install the grader; `npx` downloads it from
npm.

One canonical skill is linked into `.agents/skills/9lives-qa` and
`.claude/skills/9lives-qa`, the documented project discovery locations for
[Codex](https://learn.chatgpt.com/docs/build-skills) and
[Claude Code](https://code.claude.com/docs/en/skills). Both document support for
symlinked skill folders. Packaging is validated locally; automatic agent
selection has not been qualified in a separate live harness session.

Repairs must preserve reviewed intent and assertions and run in isolation before
application. Future gates need independently demonstrated accuracy for each
required check, and unknown evidence cannot satisfy a required dimension.
