# Page checks: scan and inspect

Before a coding agent calls a web change done, give it evidence from the page
itself. `9l scan` loads the page once in Chromium with the project's own
Playwright and reports graded findings with reproduction steps and suggested
fixes:

```sh
9l scan https://your-app.dev --format markdown
9l scan http://localhost:3000/ --allow-private-network --format json --out scan.json
9l scan http://localhost:3000/ --allow-private-network --fail-on high
9l scan http://localhost:3000/ --allow-private-network --baseline scan.json --fail-on-new
9l inspect http://localhost:3000/login --allow-private-network
```

| Check | What it reports |
| --- | --- |
| `console` | JavaScript errors, warnings and failed requests |
| `links` | Broken and redirecting links, up to `--max-links`. With `--storage-state` only when [named in `--checks`](#links-of-a-signed-in-page) |
| `accessibility` | Missing alt text, unlabelled controls, nameless interactive elements, heading structure |
| `performance` | Core Web Vitals LCP and CLS, plus TTFB and FCP load timings (INP, the third Core Web Vital, needs real interaction and is not measured) |
| `seo` | Title and meta description |
| `security_headers` | CSP, HSTS, `X-Content-Type-Options`, `Referrer-Policy` |
| `cookies` | Missing `Secure`/`HttpOnly`/`SameSite`, third-party cookies, known trackers, tracking before consent |
| `mixed_content` | HTTP subresources and form actions on an HTTPS page |
| `weight` | Transfer bytes, request count, render-blocking resources, oversized and uncompressed assets |

The Markdown report opens with the verdict. With a baseline it then lists new,
fixed, accepted and not compared findings, and then every check that did not
finish. The grade and the categories to fix first follow:

> **Grade: 🔴 F  (0 / 100)**   ·   15 issues found
>
> | Category | Issues | Worst |
> |----------|--------|:-----:|
> | Console errors | `██████████` 4 | 🔴 high |
> | Accessibility | `████████░░` 3 | 🔴 high |
> | Security headers | `██████████` 4 | 🟠 medium |

`--baseline` compares against an earlier JSON result and reports new, fixed
and accepted findings (in the baseline and still there), so a pipeline can fail only on regressions.
`9l inspect` returns the page's ranked locators (test id, role and label
before text and position), each control's stability and a testability
verdict. A page behind a login is checked with a Playwright storage-state
file and `--acknowledge-private-content`. Loopback targets need
`--allow-private-network`; other private addresses stay blocked. A page that
answers 401 or 403 is not graded: the command exits 3 and names the
[next step](setup-diagnostics.md#get-a-useful-result-without-an-account). Scans are
observations from one cold page load, not test results.

### Links of a signed-in page

With `--storage-state`, a default scan runs every check except `links`. A
same-origin link would be requested as the signed-in user, and its address
does not show whether a GET signs them out or changes data. The report lists
the check as not run, with the reason, and claims nothing about the links.

To check them, name the check. That is your consent to these requests:

```sh
9l scan http://localhost:3000/account --allow-private-network \
  --storage-state playwright/.auth/user.json --acknowledge-private-content \
  --checks links,seo,accessibility
```

In MCP, put `links` in the `checks` of `scan_url`. Name every check you want,
because the list replaces the default one.

Links whose path or query names a sign-out or a data change, such as `logout`,
`deleteAccount`, `unsubscribe` or `/user/update`, are still not requested and
are reported as `info` findings. That goes by the name only. A link with a
neutral name that changes data on a GET is requested, and a redirect is
followed, also to a sign-out. Use a disposable account whose data may change.
Links to other origins are requested without the session.

A baseline that checked links cannot be fully compared with a scan that did not:
its link findings are listed as not compared, never as fixed, and the scan is
`INCOMPLETE`. Name `links` again, or save a new baseline without it.

## Gate a pipeline

Two opt-in policies decide whether findings fail the scan. Without either,
findings are reported and not judged.

```sh
# No baseline yet: fail on any high or critical finding.
9l scan http://localhost:3000/ --allow-private-network --fail-on high

# Fail only on regressions against an accepted scan.
9l scan http://localhost:3000/ --allow-private-network --baseline baseline.json --fail-on-new

# Both: no regression of any severity, and nothing high or critical at all.
9l scan http://localhost:3000/ --allow-private-network --baseline baseline.json --fail-on-new --fail-on high
```

- `--fail-on <severity>` is absolute. It counts every finding at or above
  `critical`, `high`, `medium`, `low` or `info`, including findings already
  in `--baseline`. Accepting a finding in a baseline does not exempt it.
- `--fail-on-new` is regression-only. It counts every finding absent from
  `--baseline`, whatever its severity. A finding keeps its identity when its
  severity, count or wording changes, so a finding that became more severe is
  not new. The report states it; add `--fail-on` to fail on it.
- Together they are independent, and violating either one fails the scan.
  There is no "new and at least high" rule.
- Only [accepted debt](#accept-a-baseline) exempts a finding from either
  policy, for a stated reason and until a date. `--min-severity` only filters what
  `--format issue` prints and never changes the verdict.

Every report states one verdict, and the exit code follows it:

| Verdict | Exit | Meaning |
| --- | --- | --- |
| `PASS` | 0 | Every requested check completed and no policy was violated |
| `FAIL` | 1 | A policy was violated, even if another check did not finish |
| none | 2 | Invalid arguments, including an unknown severity or an unusable baseline; no browser started |
| `INCOMPLETE` | 3 | No policy violation was found, but a requested check did not finish, or there is no result |

Every check that runs is required: all nine by default (all but `links` with
`--storage-state`), or those named by `--checks`. `INCOMPLETE` applies with or without a policy, when:

- the target is unreachable or refused, the browser is missing, or
  `--timeout` passed. The report then has no findings or score;
- the target answered with HTTP 400 or above. The findings describe an error
  page, so this is `INCOMPLETE` even when they would violate a policy;
- the page did not finish loading in 30 seconds. A page that keeps polling
  but has loaded is checked normally;
- a check stopped, or the console check summarized failures beyond the
  first 20 distinct requests. A summary cannot establish which individual
  requests are new or fixed. The other checks still run and are reported;
- the browser gave no value for CLS, TTFB or FCP. A page that never paints
  text, an image, a canvas or an SVG has no FCP; leave `performance` out of
  `--checks` for it. A page with an FCP but no LCP candidate, such as one
  canvas, is a listed limit instead;
- the result contradicts itself or the request. The report then has no
  findings or score.

The JSON result has `verdict`, `verdictReasons`, `policy` with the violating
counts, and `coverage`: whether the page was `served` and `loaded`, and the
`status` of each check (`completed`, `incomplete` with a `reason`, or
`not_run` with a `reason` for `links` with `--max-links 0`, or with
`--storage-state` when `--checks` does not name it). `limits` lists declared bounds
that do not change the verdict, such as links beyond `--max-links`, links
that gave no HTTP answer (reported as medium findings) or responses that hid
their size. Read them before treating `PASS` as full coverage.

A baseline must be a complete scan result. A file that is not one, is
truncated, contradicts itself, repeats a field, comes from an unsupported
version or records an incomplete scan is refused with exit 2. Baseline findings
of a check that did not fully run this time are listed in `delta.notCompared`,
not as fixed. So are absent links when any link gave no answer, because that
link may still be broken. A baseline that is about another page or was made in
another way is `INCOMPLETE`, as described [below](#compare-previews). With
`--out` or `--json` naming the baseline file, a scan with incomplete coverage
or an incomplete comparison leaves that file unchanged, also when its verdict
is `FAIL`. Reports name the kind of failure only; the full error text goes to
stderr.

## Compare previews

Two deployments of one application have different addresses, and 9l never
assumes that two hosts are the same application. Say so with `--map NAME=URL`
in both scans:

```sh
# Accept a scan of one preview, then compare the next one with it.
9l scan https://pr-1.example.test/orders --map shop=https://pr-1.example.test --format json --out baseline.json
9l scan https://pr-2.example.test/orders --map shop=https://pr-2.example.test --baseline baseline.json --fail-on-new

# A page chosen by its query or hash needs a route, because neither is recorded.
9l scan 'https://pr-2.example.test/?view=orders' --map shop=https://pr-2.example.test --route /orders --baseline baseline.json --fail-on-new

# INCOMPLETE: nothing says that this host serves the same application.
9l scan https://pr-2.example.test/orders --baseline baseline.json --fail-on-new
```

The scanned URL must be inside a mapped address. The rest of its path is the
route, compared with its letter case. Repeat `--map` for other services whose
address also changes, such as `--map api=https://api-pr-2.example.test`; both
scans must map the same names. A URL outside every mapped address keeps its
host. In MCP, `scan_url` takes the same as `environment`, `route` and
`auth_context`.

Every JSON result records what it looked at in `comparison.context`: the
application and route or the page, the viewport, `http` or `https`, the
requested limits, the 9l version, and a `version` and `rules` number for the
format and the rules. Without a baseline nothing is judged from it. With one,
`comparison.baseline` is `compared` or `incomplete` with `reasons`. The scan is
then `INCOMPLETE`, with or without `--fail-on-new`, unless a policy is violated.

| Difference | Result |
| --- | --- |
| Application, route, page or mapped names | No `delta` |
| A query or fragment without `--route` | No `delta`, because it can choose another page. Its value is never recorded |
| The page the address led to, such as a sign-in page that answers 200 | No `delta`. See below |
| Viewport, weight budget when `weight` ran in both, or `http` against `https` when a header, cookie or mixed-content check did | No `delta` |
| Session: only one scan used `--storage-state`, or `--auth-context` differs or is missing | No `delta` |
| `version` or `rules` | No `delta`. The 9l version alone does not matter |
| A check that only one of the scans ran | A `delta` for the rest. Findings of a check the baseline did not run count as new |
| Fewer links examined in the baseline than on the page | Compared; `limits` says so |

`--auth-context admin` labels who is signed in. It is a name you choose, never
a credential, and applies only with `--storage-state`. Both the CLI and
`scan_url` check the labels before giving the browser a baseline. Use a
different label for each role. The scanner cannot tell that two sessions
have different permissions if you give them the same label. You can still
scan once without a label. The CLI warns that the session cannot be
compared. In MCP JSON, `auth.state` is `session` with no label.

The comparison also omits path parameters and telemetry configuration
identifiers. To compare a page selected by such a value, declare a mapped
application and a safe route label. A label must not contain the value.

Each finding has a [`rule`](#reports-for-ci), such as `links/http-error`, and
an `instance`: the element, request or message it is about. Severity, counts,
measured values and other wording are in neither. An unchanged finding that
reads differently is listed in `delta.changed` with its earlier severity and message. A finding
about a group, such as `3 cookies are missing HttpOnly`, is one instance, so a
fourth cookie is a change and not a new finding. `id` still depends on the
wording and ignores letter case.

A baseline saved by qmax-mcp or by 9l before `comparison` existed does not say
how the page was looked at. For the same URL, without a query, fragment,
session or redirect in the new scan, its findings are still matched by `id`:

- a new finding fails `--fail-on-new` with exit 1, as before;
- a finding that is gone is listed as not compared, never as fixed;
- without a new finding the scan is `INCOMPLETE`, never `PASS`.

The old result cannot say whether its own scan used a query, a session or was
redirected, so check that before you act on such a new finding.

In every other case nothing is compared. **Save a new baseline** once, with a
scan that has no `--baseline`, and review it before you use it:

```sh
9l scan http://localhost:3000/ --allow-private-network --format json --out new-baseline.json
```

Use a new file name. A comparison that is incomplete does not replace the file
given as `--baseline`, even when a policy failed, so the only record of what
you accepted stays until you replace it.

### Redirects

The address is what you ask for, and the page it leads to is what is measured.
When a redirect, a script or a changed query or fragment leads elsewhere,
`coverage.page.document` names that page by application and route, or by
address, and `limitations` says so. Two scans are compared only when both
measured the same page:

- `/` that leads to `/home` in both scans is compared as before;
- `/orders` that leads to a sign-in page in one of them is `INCOMPLETE`
  without a `delta`, so findings of the orders page are not called fixed;
- a page that leads to an address with a query, a fragment or a path parameter
  such as `;jsessionid=`, or that changes its address again during the checks,
  is `INCOMPLETE`: only the kind of part is recorded, never its value. Scan the
  address it leads to, with `--map` and `--route`.

Reasons never quote the page an address led to. A scan without a baseline keeps
its verdict, so read `limitations` before you accept it as a baseline.

## Accept a baseline

`--baseline FILE` compares with a file you keep. `9l baseline` keeps what a
project has accepted instead, one small file per page in
`.9lives/memory/baselines/`. Nothing is accepted by a scan, an MCP tool or a
passing pipeline: every change is a command that names a scan result.

Treat these files as part of your CI policy. Anyone who can replace one can
also grant exemptions from `--fail-on`. The project and session labels select
a file and do not authenticate its author. To gate an untrusted pull request,
run the scan from a clean checkout of the trusted base revision with reviewed
baseline files. Point the scan at the preview URL. Keep that checkout separate
from the build and its writable artifacts. If you cannot trust the files, omit
`--accepted-baseline` and use `--fail-on` alone to enforce the severity limit.

```sh
# 1. Scan the page, with the application named, and review the result.
9l scan https://pr-2.example.test/orders --map shop=https://pr-2.example.test --json scan.json

# 2. Accept it.
9l baseline create scan.json

# 3. In CI, fail only on what is not accepted.
9l scan https://pr-2.example.test/orders --map shop=https://pr-2.example.test --accepted-baseline --fail-on-new --json scan.json
```

The file is chosen by the application, route, session label and viewport of the
scan. The [comparison rules](#compare-previews) then apply as for a file, so a
difference in rules, mapped names, weight budget or the page an address led to
is `INCOMPLETE`. Without an accepted baseline for the page the scan exits 2.

After the page changed, `promote` replaces what is accepted:

```sh
9l baseline promote scan.json
```

| Result given to `create` or `promote` | Outcome |
| --- | --- |
| `INCOMPLETE`, or a check that did not finish | Refused |
| `FAIL` | Refused. Fix or suppress the finding, or scan again without the policy |
| No application, an unnamed query, an unlabelled session, or a `scan_url` result | Refused, because a later scan could not be matched, or it states no verdict |
| `promote` with a finding that is new, more severe or expired debt | Refused and listed, unless `--accept-new` is given |
| `promote` of a scan that ran fewer checks or examined fewer links | Refused |
| `promote` of a scan that is not comparable | Refused. Remove the accepted baseline and create one |

A refused command exits 2 and changes nothing.

### Accept one finding for a while

Accepted debt is one finding with a reason and a last day, at most 365 days
ahead. Take the `instance` from the scan result, which may be a `FAIL`:

```sh
9l baseline suppress scan.json --finding 0123456789abcdef --reason 'Vendor fix is due in March' --until 2030-03-31
```

- While it applies, neither `--fail-on-new` nor `--fail-on` counts the finding.
  It is still reported, in `policy.exempted` and
  `comparison.baseline.debt`, in the Markdown and JUnit reports, and as a
  SARIF suppression. **The score still counts it.**
- After its last day, in UTC, the finding counts as new again and the reports
  say that its entry expired. It is never accepted for good because time
  passed, also not by `promote`.
- An entry covers the severity that was accepted. When the finding becomes more
  severe, `--fail-on` counts it, and the reports say so.
- When the comparison is incomplete no entry is applied.

### See and remove what is accepted

```sh
9l baseline list
9l baseline show shop-0123456789abcdef
9l baseline remove shop-0123456789abcdef --finding 0123456789abcdef
9l baseline remove shop-0123456789abcdef
```

`remove --finding` makes one finding new again; without it the whole file is
deleted. Agents can read the same files as [MCP resources](mcp.md#accepted-baselines).

A [file](contracts/accepted-baseline.schema.json) holds what a comparison
needs: the scan's context, the completed checks, and for each finding its
instance, `id`, rule and severity; with `--measured-on` also the metrics. It
holds no message, URL query, selector or
time. Because wording is not kept, `delta.changed` lists only findings whose
severity changed. The route, the labels and your reasons are stored, so keep
private data out of them. Order is stable, so a commit shows only real changes.
To share the files, commit them:

```gitignore
/.9lives/*
!/.9lives/memory/
```

Someone who can change these files, or the scan result you name, can change
what is accepted. Review such a commit like a change to a test.

### Compare metrics

LCP, FCP, TTFB, CLS, bytes and request count depend on the machine, its load and
the browser. They are put side by side only when both scans carry the same
`--measured-on` label, for a machine and browser you consider equal:

```sh
9l scan https://pr-2.example.test/orders --map shop=https://pr-2.example.test --accepted-baseline --measured-on ci-large
```

`comparison.baseline.metrics` then holds both values, also with `--baseline`.
With different labels, 9l versions or network states it says why nothing was
compared. Each value is from one cold load on one machine, and 9l does not
measure how much it varies. So a difference can be noise, and **no policy
judges it**. Only the fixed thresholds of the performance and weight checks
give findings.

## Reports for CI

One scan can write every report, so all of them describe the same page load:

```sh
9l scan http://localhost:3000/ --allow-private-network --fail-on high --json scan.json --junit scan.xml --sarif scan.sarif
```

`--json`, `--junit` and `--sarif` are written next to the `--format` output.
In GitHub Actions, append the Markdown report to the job summary. The step
still fails with the scan's exit code, and the summary is kept:

```sh
9l scan http://localhost:3000/ --allow-private-network --fail-on high --json scan.json --junit scan.xml >> "$GITHUB_STEP_SUMMARY"
```

The JSON result is the contract
([schema](contracts/scan-result.schema.json), version 1), and the other files
are rendered from it. Beside the verdict, coverage and findings it has:

- `tool`: the `9l` version and the browser helper's protocol version;
- `scope`: what was asked for: viewport, link limit, weight budget, and
  whether a storage state (`storageStateProvided`) or a baseline
  (`baselineProvided`) was given. Neither says that a login or a comparison
  succeeded; `comparison.baseline` does for the latter;
- `summary`: how many checks completed, did not finish or were not run, and
  how many findings are new, accepted, changed, fixed or not compared;
  changed findings are accepted ones that read differently;
- `comparison`: what was looked at and, with a baseline, whether it could be
  compared ([compare previews](#compare-previews));
- `policy.violations`: the `instance` of each finding that breaks a policy;
- `limitations`: what the result does not establish, in words. It says that
  a page load was observed only when the page was served and loaded.

The report files and `--out` must name different files. Both `scan` and
`inspect` refuse to write a report to the `--storage-state` file.
Only a JSON result may replace the baseline
(`--format json --out` or `--json`). Links, `..` and directories that do not
exist yet are resolved first, and a conflict exits 2 before anything is
written or a browser starts. New files are readable by their owner only (mode
0600). `--json`, `--junit` and `--sarif` always replace the file with such a
file, while `--out` keeps the mode of an existing one.

A `reason` or `limits` text that this `9l` does not know is replaced in every
format, because it could quote an error message.

Every finding has a `rule`, the kind of problem, such as
`security_headers/content-security-policy`. It is the same on every page. The
`instance` names one occurrence of it and is what baselines compare. Two
findings can share an `id`, which ignores letter case. Accepted findings are
not suppressed: they stay in every report, and `--fail-on` still counts them.

| | JUnit | SARIF 2.1.0 |
| --- | --- | --- |
| Check completed | passing testcase `<check> check` | nothing, or a `note` for each limit |
| Links excluded with `--max-links 0`, or by a storage state without `--checks links` | `<skipped>` | `note` notification |
| Check does not apply, such as mixed content on an HTTP page | `<skipped>` | `note` result |
| Check did not finish | `<error>` | `error` notification, `executionSuccessful: false` |
| Comparison with the baseline incomplete | suite `9l scan baseline` with an `<error>` | `error` notification for `baseline`, `executionSuccessful: false` |
| Finding that breaks a policy | its own `<failure>` | result with `violatesPolicy: true` |
| Any other finding | listed in the check's `<system-out>` | result with `violatesPolicy: false` |
| Fixed finding | not listed | counted in the run's `summary` |

A JUnit file has a `<failure>` exactly when the verdict is `FAIL`, and an
`INCOMPLETE` scan always has an `<error>`. SARIF maps `critical` and `high` to
`error`, `medium` to `warning`, `low` and `info` to `note`, and keeps the
original in `properties.severity`. `ruleId` is the rule,
`partialFingerprints["9livesInstance/v1"]` the finding's `instance`,
`partialFingerprints["9livesFinding/v1"]` its `id`, and `baselineState` is
`new`, `unchanged` or `updated` with a baseline. An `updated` result has the
earlier severity and message in `properties`. JUnit uses the rule and
`instance` as the test name. Changes to the host, count or message appear
in the failure details and keep the same test history.

SARIF results have only logical locations, the URL and the element, because a
scan does not know the source file or line. GitHub code scanning
[requires a `physicalLocation`](https://docs.github.com/en/code-security/reference/code-scanning/sarif-files/sarif-support),
so do not upload this file there. Use the job summary or the JUnit file.

On 2026-12-31 one `FAIL` scan with an unfinished, an excluded and an
inapplicable check was read locally by these consumers, which counted what the
JSON result states:

| File | Consumer | Read |
| --- | --- | --- |
| JUnit | `mikepenz/action-junit-report` 6.7.1, its published bundle without a GitHub connection | 6 tests: 2 passed, 2 skipped, 2 failed (it counts errors as failed) |
| JUnit | `junitparser` 4.0.2 | 6 tests, 1 failure, 1 error, 2 skipped |
| SARIF | Microsoft SARIF Multitool 5.10.0, `validate` | no error or warning |
| SARIF | `sarif-tools` 3.0.5, `summary` | 1 error, 2 notes |

No upload to a hosted service was tested. The reports quote page text with
known credential shapes removed; treat them like a screenshot of the page
before you share them.

## Failed requests

Chromium can report one failed request several times: a failed-request event,
one or two console entries, and a CORS or content security policy message.
The `console` check joins them while it still has the full URL, so one failed
request is one finding, one score penalty and one block in `--format issue`.

- `evidence.observations` keeps what each source said, with `method`,
  `resourceType` and the HTTP `status` when there was one.
- A request the console also reported is `high`; one seen only as a
  failed-request event is `medium`. Telemetry SDK requests stay `medium` in
  the `telemetry` category, one finding per endpoint and credential.
- `occurrences` counts requests in the reported page load, not observations.
- Requests to different URLs or with different methods stay separate, also
  when they differ only in the query string. Each has its own `id`. The method
  is part of it, so the id does not depend on which request fails first.
- Findings show URLs without the query, and no `id` is made from it. When only
  the query or a hidden credential differs, the reproduction steps say
  `request 1 of 2`. When one of several such requests is fixed, the baseline
  comparison reports the right number, but not which one.
- At most 20 distinct failed requests are listed. One more finding counts the
  rest.

A message the page's own code logs about a failure is a separate finding.
Absolute URLs in console messages and page errors are also reduced to scheme,
host and path. Credentials that a recognized telemetry SDK sends are quoted
only when they are placeholders.

## Screenshots

`9l scan --screenshot` saves a PNG in a private temporary directory and
reports its path. On macOS and Linux, `9l gc` can reclaim that temporary
copy seven days after capture. Copy the PNG to your own evidence directory
if you need longer retention.

## Test IDs on an Android screen

`9l inspect --android` asks the same question of a native screen: which
controls a test can find by a test ID, and which only by their copy or
their position. It reads the active window of an attached device or
emulator with one `uiautomator dump` through adb. It installs nothing and
does not tap, type or write to the device.

```sh
9l inspect --android                                    # the only attached device
9l inspect --android --serial emulator-5554 --package com.example.app --format json
```

Each tappable, checkable or editable control gets the handle the
[Android driver](android-driver.md) would use for it:

| Handle | Meaning |
| --- | --- |
| 🟢 stable | A resource ID no other node has: `app.getByTestId("save")`. A Flutter `Semantics(identifier:)` is reported bare; `<package>:id/` is removed. |
| 🟡 repeated ID | A resource ID other nodes on the screen share, such as one per list item. `getByTestId` fails as ambiguous while they are all shown. |
| 🟠 copy only | No ID, but a unique text, description or hint, or that of a label inside the control. The report gives the `controls` alias that would reach it, such as `{accessibilityId: "Alerts", className: "android.widget.Switch"}`. A copy edit or another device language breaks it. |
| 🔴 none | No ID and no label that resolves to it alone, so only coordinates (`tapAt`) reach it. |

The JSON result also carries `testIds`: every test ID on the window,
interactive or not, with the number of elements carrying it (at most 2,000
distinct IDs, then `testIdsTruncated`). `9l assess --screens` checks specs
against it ([test IDs against inspected screens](test-assessment.md#test-ids-against-inspected-screens)).

The score is the share of controls with a stable ID, and the weakest
handles come first. Matching follows the driver: package-scoped, exact
values, unique among all nodes. The dump covers only what is on screen; a
list scrolled out of view or a screen that is still loading is not
counted, and a screen that keeps animating can refuse the dump. The dump
also fails while an Appium or UiAutomator2 session holds uiautomator, so run
it between tests. The report quotes on-screen text; treat it like a
screenshot of that screen.

## Test IDs on an iOS Simulator screen

`9l inspect --ios` does the same for the app in front on a booted iOS
Simulator (experimental, checked on the iOS 18.6 iPhone 16 Simulator of the
[qualified host](ios-driver.md)). It starts the pinned Appium and XCUITest
driver privately, opens a session that names no app, reads one
WebDriverAgent page source and ends the session. Your app is not launched,
reset or terminated and nothing is tapped or typed, but WebDriverAgent is
installed on the simulator and stays there, as after any Appium session.

```sh
npm ci --prefix tools/ios --ignore-scripts      # the pinned tools, in a 9lives checkout
node scripts/build-ios-wda.cjs                  # WebDriverAgent once, about 30 s
export NINELIVES_IOS_TOOLS="$PWD/tools/ios"
9l inspect --ios --wda-products .context/ios-wda/derived/Build/Products
9l inspect --ios --udid <UDID> --format json    # when several simulators are booted
```

With prebuilt WebDriverAgent the inspection took 9 to 14 seconds; without
`--wda-products` (or `NINELIVES_IOS_WDA_PRODUCTS`) WebDriverAgent is
compiled first, which can take minutes. Xcode must be selected
(`DEVELOPER_DIR` or `xcode-select`).

The handles follow the [iOS driver](ios-driver.md), which matches
accessibility identifiers only (`name == id AND label != id`):

| Handle | Meaning |
| --- | --- |
| 🟢 stable | An accessibility identifier no other element has: `app.getByTestId("save")`. |
| 🟡 repeated ID | An identifier other elements share, such as one per list row. |
| 🟠 label only | An accessibility label and no identifier, or an identifier equal to the label, which WebDriverAgent cannot tell apart. A 9l iOS test cannot reach it, and label-based locators in other tools break with copy or language. |
| 🔴 none | No identifier and no label of its own. |

A row or wrapper with no name of its own that holds other controls is not
counted; the controls inside it are. Hidden elements and keyboard keys are
skipped, and a field is named by its label or placeholder, never its value.

## Reproduce a finding

Over MCP, `generate_playwright_repro` turns one finding into a Playwright spec
that applies the scan's rule to a fresh page load:

| Category | The spec asserts | Refused |
| --- | --- | --- |
| `console` | The reported message is not logged. Numbers and long hexadecimal IDs outside URLs may differ, and URLs may carry the credentials, query or fragment the scan removed | Text that is only a redaction |
| `console` for a failed resource, `network`, `telemetry` | No request with the reported URL and method fails or answers 400 or above. `telemetry` covers every method | Superseded prefetches; the count of unlisted requests; a redacted URL; requests that differ only in a hidden query or credential |
| `links` | The page's links to the reported URL answer below 400 | Links the scan did not request |
| `accessibility` | The element at the reported selector has its alt text, label, name or keyboard access; exactly one `h1` | |
| `seo` | Title of 10 and description of 50 characters or more | |
| `security_headers` | The response has the missing header | HSTS on an HTTP page |
| `cookies` | No cookie breaks the reported `Secure` or `HttpOnly` rule; no cookie from the reported third parties; no request to the reported trackers before any click | Both `SameSite` findings: Chromium and Playwright hide what they report |
| `mixed_content` | No active, passive or form URL over HTTP | HTTP pages |
| `performance` | CLS is 0.1 or less | LCP, FCP and TTFB: a time depends on the machine, so compare scans |
| `weight` | The reported budget, compression or third-party share holds | |

Pass the finding object unchanged. Its `id` marks the message as the scan's
own text; without one, a `console` finding is not matched literally and any
console message of that level fails the spec, and a `links` finding becomes one
GET request to its `url`.

A finding's URLs have no credentials, query or fragment, and a spec does not
add them: URLs in a message are reduced the same way. A failing spec reports
how many console messages matched, not their text. The `url` argument is
different. It is the page to open and is written as given, so do not pass one
with a secret in its query.

To take a finding from scan to confirmed fix:

1. `scan_url` the running page and pick one finding.
2. `generate_playwright_repro` with that `finding`, the same `url` and
   `sdk: true`. Review the spec; the scan's rule is a heuristic, and the spec
   repeats it.
3. `run_test` the returned `filePath`. It must fail on the finding's assertion.
4. Fix the page without committing, then `confirm_finding` with that spec and
   `unfixed: "HEAD"`. Each side runs in its own checkout, so the project must
   start the page itself, for example with Playwright's `webServer`.

The spec opens the page as a new visitor. A finding behind a login needs the
project's own `storageState`. The page has ten seconds to become idle, and a
finding that appears later is not seen. Because the scan hides queries, a
request to the same URL and method with another query that still fails keeps
the spec red.

## Agents

Coding agents get the same checks from `9l mcp` as `scan_url`,
`inspect_page` and `inspect_screen` (`platform: "android"` or `"ios"`), plus `generate_playwright_repro`, which writes a [spec for a
finding](#reproduce-a-finding) that `run_test` executes and `confirm_finding`
checks across a fix.
The standalone qmax-mcp npm server offered these checks.
See [Move from qmax-mcp](migrate-from-qmax-mcp.md) to switch.

See the [CLI reference](cli.md) for every flag and the
[MCP server](mcp.md) for the agent tools.
