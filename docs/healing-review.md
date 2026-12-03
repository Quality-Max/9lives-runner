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

Capture is qualified for the installed Playwright 1.65.1 in-process Chromium
pointer-action hook. It requires a successful, non-forced, non-trial action
with a single matching invocation and input hook. Other transports,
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
