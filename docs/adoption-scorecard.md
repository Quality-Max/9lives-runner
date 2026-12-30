# Adoption scorecard

A manual scorecard for the proposed 10-project adoption pilot
([#95](https://github.com/Quality-Max/9lives-runner/issues/95)). It asks one
question: does useful, low-noise verification become a habit?

**No pilot has run and no adoption has been observed.** The only numbers in
this repository are invented [demonstration data](adoption/demo-summary.md).

The scorecard is a local JSON file that a maintainer fills in from what
participants choose to tell them. 9lives does not collect or send any of these
fields, and the summary script opens no network connection.

**Draft policy.** The [retention and deletion](#retention-and-deletion) periods
and the five-project publication limit are proposals. A maintainer must approve
or change them before any pilot starts. Until then, do not enrol anyone or
record any participant's data.

## Use it

1. Check that a maintainer has approved the draft policy above.
2. Get [consent](#consent) before you create a row.
3. Copy the [template](adoption/scorecard-template.json) to a private place
   outside any repository. In this checkout, use the ignored `.context/`
   directory. Add one row per project and set `consent` to `true`.
4. Update the rows once a week, then print the aggregate summary:

```sh
node scripts/adoption-scorecard.cjs .context/scorecard.json
```

The summary contains counts, medians and fixed reason words, never an alias.
The script refuses incomplete or contradictory rows, and its errors never
repeat a value from the file. The exit code is 0 for a summary, 1 for a refused
scorecard and 2 for wrong usage. See the
[demonstration input](adoption/demo-scorecard.json) for a complete file.

## Cohort

**Enrolled** means every project whose owner consented. Setup failures,
dropouts and projects that stop answering stay enrolled, so they stay in every
denominator of enrolled projects. Always report the number enrolled beside the
target of 10.

- `alias`: `P01` to `P99`, assigned in order. Never a project or person's name.
- `day`: full days from enrolment (day 0) to the summary date. Keep counting
  after a dropout; otherwise the project would leave the week-four denominator.

Each project has exactly one status, so these add up to the number enrolled:

| Status | Meaning |
| --- | --- |
| Set up and participating | Setup succeeded and the project has not left |
| Still setting up | Setup is `pending` and the project has not left |
| Setup failed | Setup was tried and did not work, whether or not the project then left |
| Dropped out | The owner said they stopped, and setup had not failed |
| Missing data | Nobody knows whether setup worked |

A project that does not reply is **missing**, not a dropout. A project that
withdraws consent is neither: see [retention](#retention-and-deletion).

## Measures

| Measure | Counts as a success | Denominator |
| --- | --- | --- |
| Setup | The published CLI is installed and can start its first command | Enrolled |
| First useful scan, clean profile (`firstScan`) | On a machine or profile without an earlier 9lives install, at least one `9l scan` finished and its report was useful to the participant | Enrolled |
| First useful run, clean profile (`firstRun`) | The same for a `9l run` that ended with a complete result | Enrolled |
| CI activated | A `9l` command in the project's own CI ended with a complete result. A failed test counts; an incomplete run does not | Enrolled |
| Week one retained | `9l` ran on at least one of the project's own changes on days 1 to 7, and the project had not left by day 7 | Enrolled projects at day 7 or later |
| Week four retained | The same for days 22 to 28 | Enrolled projects at day 28 or later |
| Actionable finding | The project recorded at least one finding it fixed or plans to fix | Enrolled |
| Gate ever enabled | The project enabled a `9l` check on its changes, in CI or before merge | Enrolled |
| Gate disabled | A check the project had enabled on its changes, in CI or before merge, is now off | Projects known to have enabled a gate |

The scan measure is the pilot's first-value measure. A useful run never counts
towards it, even when the project has no scan; the run measure stands beside
it. A useful report or result can be good or bad news; the participant decides.
Use `not-useful` when reports or results came back but none has been useful so
far, and `not-reached` when the project has not run that command or it has not
finished.

For each command, the median time runs from the first command after the
prerequisites to the first useful scan or run. It covers clean profiles only, and
the summary says how many were timed. Setup time includes downloads and is
separate.

Findings have their own denominator, all findings recorded. Count a finding
once, however often it is reported:

| Class | Meaning |
| --- | --- |
| `actionable` | Correct, and the project fixed it or plans to |
| `false` | Wrong |
| `noisy` | Correct, but not worth acting on |
| `unreviewed` | Nobody has judged it yet |

One project can supply most findings, so read the shares together with the
number of projects that had an actionable one.

### Missing data

Write `"missing"` when you do not know. A missing answer never counts as a
success or as zero, and it stays in every denominator of enrolled projects. The
summary shows how many answers were recorded for each measure and how many are
missing. A useful scan or run with no recorded profile counts as missing. A
week that has not ended is `"not-due"` and joins the denominator when it ends.
With an empty denominator the summary prints `not measured`.

Two denominators cannot include missing projects:

- **Gate disabled** covers projects known to have enabled a gate. When the gate
  history is unknown, nobody knows whether there was a gate to disable, so
  including the project would make the rate look better than it is. The
  summary reports the unknown projects separately, and they do stay in the
  denominator of "Gate ever enabled".
- **Finding shares** cover recorded findings. The summary says how many
  projects have no findings data.

### Reasons

Reasons are fixed words, because free text can identify a project:

- Setup failure: `install`, `browser`, `project-config`, `network-policy`,
  `authentication`, `app-start`, `unsupported-platform`, `other`, `missing`
- Gate disabled: `false-findings`, `noisy-findings`, `slow`, `unreliable`,
  `no-value`, `priorities`, `other`, `missing`
- Dropout: any gate reason, `setup` or `project-ended`

## Consent

Participation is opt-in. Before enrolment, tell the project owner:

- which fields are recorded: those in the template and nothing else
- why: to decide what to change in 9lives
- who can read the rows, and that aggregate counts may be published
- how long the rows are kept, and how to see, correct or delete them
- that they can skip any question or leave without giving a reason

Record a row only after a clear yes from someone who may answer for the
project. Quotes, case studies and project names need separate permission.

Do not ask for or record target URLs, page content, source, credentials,
screenshots, prompts, logs, receipts, or a repository, company or person's
name. If a participant sends any of these, do not copy it into the scorecard.

## Retention and deletion

These periods are a draft for maintainer approval. Deletion is a manual task
for the maintainer who keeps the file: the script cannot delete data or check
that it was deleted.

- Keep the rows, and the separate list that links an alias to a contact, only
  where the people named in the consent can read them. Never commit either one.
- Delete both within 30 days of the final summary, and at the latest 90 days
  after the last enrolment. Include copies and backups you control.
- When a project withdraws consent, delete its row and contact within 7 days
  and add one to `withdrawn`. The summary says only that these projects are
  excluded. It shows the number because each withdrawal makes the denominators smaller.
- A published aggregate cannot be taken back for one project. Say so when you
  ask for consent.

Before you publish a summary, check that it cannot point to one project. The
script marks a pilot with fewer than five projects, a draft limit, as not
publishable. In a
larger one, a single unusual reason, or the difference between two weekly
summaries, can still identify a participant to people who know the cohort.

## What the results can decide

| Result | Decision it informs |
| --- | --- |
| Setup failures by reason | Which setup problem to fix first |
| Few useful first scans, or slow ones | Whether to change `9l scan` and its output |
| Useful first runs without useful scans | Whether to lead with `9l run` instead |
| CI not activated | Whether the CI examples need work |
| Many false or noisy findings, or gates disabled for them | Which checks to correct or make optional before adding any |
| Useful at first, but not retained | Whether 9lives fits the project's routine at all |
| Many missing answers | Whether the pilot can support a decision; follow up first |

The numbers are self-reported by a small, invited group. They do not estimate
wider demand. The pilot's SCALE, ITERATE or STOP verdict belongs to #95 and
needs actual results.

## Out of scope

- **Hosted conversion.** Sign-ups and hosted upgrades are later launch
  research. They are not in this scorecard, and nothing here depends on them.
- **Telemetry.** The scorecard needs none. A future proposal must be off by
  default, document each field with its purpose, retention and deletion, let
  users inspect and disable it, never delay or fail a command when sending
  fails, and update the [threat model](security-threat-model.md) in the same
  pull request.
