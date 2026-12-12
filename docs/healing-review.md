# Reviewing a locator repair

Run `9l heal tests/records.spec.ts --format text` to see the source diff and
the candidate's observed target before interactive approval. In JSON, the
CLI and MCP `heal_test` expose `verified.targetReview` and the review in
the corresponding `attemptHistory` entry. MCP also returns the diff for a
saved or applied repair. The original locator in the diff expresses source
intent. Its last successful target is unknown.

The native Playwright verifier observes the element handle at the pre-input
hook of the isolated candidate's repaired action. The run, job and attempt
IDs, action method and source location bind the observation to its exact
verification receipt. The observed tag and key describe the resolved
element. A nested span may inherit its *description* from a containing
control, in which case `semanticAncestor` is true. The nearest containing
row, form or dialog may provide a unique local `id` or `data-testid` and a
bounded row-header or accessible label. Missing context is reported as
`unavailable`. A successful action can be observed even if a later
assertion fails.

The CLI built from this checkout can capture the in-process Chromium
pointer-action hook on Playwright 1.65.1 and 1.66.0. Capture requires a
successful, non-forced, non-trial action with a single matching invocation
and input hook. Other transports,
unsupported actions or versions, repeated actions, and missing or rejected
records may report `unavailable`. Review evidence leaves the verification
verdict and approval rules alone.

Use `--review-trace` in the CLI or `"review_trace": true` in MCP to save an
optional SVG of the pre-input box and pointer position relative to the box.
The diagram contains only geometry and fixed labels. It contains zero page
pixels. The evidence JSON and optional SVG are private local files in the
corresponding attempt's receipt directory. Delete that attempt directory
to remove its persisted evidence. Finished attempts have no automatic
review artifact expiry. Temporary observation files are removed at the end
of verification. The review capture adds no network request and does not
send files to a proposal provider. The project still controls its ordinary
Playwright recording settings.

Metadata is limited to role, tag, accessible label, the containing region
and short unique keys. Labels that could incorporate live form values are
omitted, and recognizable credential, URL and email patterns are redacted.
Add `data-9l-mask` to sensitive targets or their containing subtrees to
suppress their observation, or to sensitive labels to omit those labels.
Use this control for sensitive values in names or IDs whose format is
indistinguishable from ordinary application labels.

## Comparing observations across candidate runs

Treat two observations as evidence of different application targets when
each is bound to its own comparable verification, both are in the same
audited application and page scope and reset state, and they have different
values for the same app-defined stable, unique control key. Different stable
row keys can establish different targets when the app contract guarantees
one corresponding control per row. The `main_document` scope only reports
where a key was unique within its run. Cross-run provenance and key
stability must come from the application or fixture. A `local_root` key
also needs reliable evidence of the same frame or shadow-root scope.

Role, name, selector spelling, relative row order, box position, and
different resolved tags such as a button and its span can all vary without
identifying a different application target. Treat identity as unknown when
the stable-key and provenance requirements cannot be established. A
matching key supports identity only under the same application contract.

## Checking for a competing passing repair

Use `9l heal tests/records.spec.ts --check-competition --format text` or
`"check_competition": true` in MCP `heal_test`. Enable this only for an
audited test fixture. By opting in you attest to both of these conditions:

- Each independent spec invocation recreates the same test state before
  the action, including browser, server and persistent state. Use a fixture
  that rebuilds this state inside the spec or its setup hooks. Starting a
  fresh browser or copying the spec does not reset a shared backend. Keep
  production, shared or non-resettable data out of this mode.
- Both actions run in the same fixture application and main-document
  page scope. The clicked controls use unique, stable keys of the same
  kind (`data-testid` or `id`). Keys identify application controls across
  runs, including when the DOM order changes. Use synthetic locator
  arguments and keys that are safe to report.

The verifier runs existing setup and assertions in each independent
attempt. It cannot certify backend resets or key stability from DOM
evidence. Leave the option off if you cannot establish the fixture
contract. The comparison accepts only receipt-bound click observations of
the control itself with compatible main-document keys. Missing, masked,
frame-local and ancestor-only observations are inconclusive.

After the first verified candidate, the check allows at most one extra
Tier 2 provider call and one additional isolated verification of an exact
locator-only edit against the original source. Extra work shares a
30-second deadline and respects tighter session and run limits. The extra
call is separate from the initial `max_proposals` budget and uses the
primary provider without fallback. With no provider or no usable first
observation, no additional verification runs. A different locator argument
can only be confirmed to select a different control after observing the
action. Equal stable control keys indicate equivalent targets.

Two distinct passing targets produce `ambiguous`. Every other completed
competition outcome is `inconclusive`, including a failed assertion, a
timeout, an unavailable or rejected proposal, or a passing alternative
with unknown identity. These outcomes require human review. They leave
the source untouched and do not write a `.healed` file, even with CLI
`--yes` or MCP `apply: true`. Normal healing remains first-pass when the
option is omitted.

The report gives the first attempt ID and locator argument plus the
alternative locator argument, disposition, receipt and action observation
when available. `competition.providerCalls` and
`competition.candidateRuns` count extra provider invocations and started
runner processes with execution evidence. The first passing candidate's verification is in `verified`. A timeout or canceled
provider request is recorded in `competition.outcome`. CLI interruption
reports the canceled session. On MCP protocol cancellation the server
stops the work and suppresses the response under the existing cancellation
policy. Started runner attempts still have terminal receipts when the
engine can persist them.
