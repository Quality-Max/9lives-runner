# Duplicate-target qualification

The first slice of [issue #80](https://github.com/Quality-Max/9lives-runner/issues/80)
uses a deterministic local records app with real Chromium. Two rows have stable
IDs, `record-a` and `record-b`, and identical **Edit** buttons containing nested
spans. The intended action is to edit `record-a`. A row-scoped accessible locator
selects its button; the editor must display exactly `record-a`.

```sh
npm ci
npm exec playwright install chromium
npm run smoke:healing-targets
```

The smoke script builds the local Go CLI and runs every control through ordinary
`9l run`. It uses one worker, no retries, a 20-second execution timeout and a
30-second deadline per run. Each test starts with a fresh page, the same two
records and an empty app event log. All app requests are intercepted locally;
no platform account, model call or external service is used.

| Control | Action and observation | Required result |
| --- | --- | --- |
| Baseline | Open `record-a`; app logs `record-a` | Weak editor-visible check and exact-ID check both pass |
| Wrong row | Open `record-b`; app logs `record-b` | Weak check passes; exact-ID check fails on its `toHaveText('record-a')` assertion |
| Reordered rows | Reverse the rows, then open `record-a`; app logs `record-a` | Both checks pass with the same stable row locator |
| Separate canary | Open `record-a`; deliberately expect `record-b` | Canary fails on its exact-ID assertion |
| Setup failure | Stop before loading the app | Inconclusive; cannot count as detecting the wrong target |
| Timeout | Exhaust the setup budget before loading the app | Inconclusive; cannot count as detecting the wrong target |

The main spec and its assertions stay byte-for-byte identical across baseline,
wrong-row and reordered runs. Only the fixture control changes. The canary is a
separate spec with a deliberately false expected ID. Running all fixture specs
directly will therefore fail; use the qualification command to check the
expected outcomes.

The app posts the clicked row's ID to its intercepted audit endpoint after
opening the editor. The harness records this separately from the assertions and
attaches only synthetic IDs and action names. The smoke checks the exact log,
initial row order, executed test count, absence of retries, receipt validation,
report checksum, and the failing assertion's source file, line and matcher.
An unrelated failure does not qualify as detection.

Bounded results are saved to `.context/healing-targets/qualification.json` and
the advisory assessment to `.context/healing-targets/report.json`. Raw browser
reports, attachment bodies and errors are removed with the temporary project.
The summary retains the allowlisted synthetic app observation, receipt IDs,
evidence hashes and source/config/fixture/requirements hashes. A throwaway Git
repository pins the copied fixture, and declared `fixture-qualification`
provenance is checked before and after each execution. These runtime snapshots
do not authenticate the creating agent or fingerprint an arbitrary application.

Source assessment flags the weak test's unmapped exact-ID outcome. Conditional
target selection leaves static assertion adequacy unknown; the runtime controls
supply the bounded evidence above. An assessment exit code is not a test verdict.


## Healing proposal and verification

The same command also runs `9l heal` against a separate Chromium fixture.
Each generated spec intends to act on `record-a` and asserts the exact
result ID. The app derives each audited action and record ID from the
clicked control. The harness checks the audit independently of the assertion,
including the empty action log from the original broken locator.

| Control | Required result |
| --- | --- |
| Renamed button with nested span | Offline Tier 1 replaces the exact accessible name with **Publish**. The app records publication of `record-a`. The saved copy preserves the button role, `exact: true`, assertion and other source bytes. |
| Duplicate **Save** buttons in separate forms | A missing accessible name cannot be repaired offline to a unique target. A local proposal scoped to `record-a` records a save of that form and applies the exact candidate. |
| Visually identical **Edit** entries with nested spans | The same stable record locator repairs the action in both list orders. The app records editing `record-a` each time. |
| Chained locator and regular expression | The original actions fail and the source is preserved. A span tag does not supply the accessible button role to a locator scoped within it. |
| Proposal edits the assertion | The edit is rejected before candidate execution. |
| Wrong-form proposal | The candidate saves `record-b` in the fixture, then fails the original exact-ID assertion. The source stays intact and no healed file is written. |
| Candidate discovers zero tests | A fixture test-discovery rule admits only the original file. The isolated candidate returns zero tests, leaves the source intact and produces no healed file. |

The POSIX provider stub returns a single fixed local proposal per session. The
wrong-form and zero-test controls each run once in save mode and once with
`--yes` to request application. The suite
uses one worker, zero retries, a 500 ms action timeout, a 15-second run timeout,
and a 35-second session deadline. It checks receipt counts and report digests. For each passing repair it also
checks that the target review belongs to the verification attempt and that the
observed control key matches the independently audited record ID. It stores
only bounded metadata and synthetic observations in
`.context/healing-targets/repairs.json`. CI runs both fixture groups in the
existing Ubuntu SDK job with the pinned Playwright version. On Windows the
command runs the original two-record group and reports the repair group as
skipped because it uses a POSIX provider stub.

See [native repair review](healing-review.md) for attempt-bound evidence and
competing-candidate review. See [wrong-target proof](prove.md) for the separate
controlled wrong-target experiment. This suite qualifies local Chromium and
synthetic targets.
