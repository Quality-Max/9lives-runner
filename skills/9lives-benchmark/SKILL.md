---
name: 9lives-benchmark
description: Design, run or audit a repeatable 9lives performance or reliability study. Use for paired runner comparisons, before/after changes, cold starts, medians, p90 and completion rates. Use 9lives-qa for writing or diagnosing an individual test.
---

# Measure the same behavior

First identify the question. A repeated single-runner check can measure
completion. A speed comparison needs comparable work and clocks. When asked
to audit existing data, work offline and identify missing evidence.

## Freeze the plan

- Record the app digest, runner and client versions, test revision, target,
  device image, renderer, host, backend, concurrency, retries and timeouts.
  For a local 9lives build record the commit and actual agent digest. Two
  builds can report the same package version and run different code.
- Name the unit and denominator. For example, 25 boots with four journeys per
  boot yield 100 scheduled journeys per runner and 25 independent starts at
  most. Count started journeys separately. Plan any follow-up attempts as
  a separate series so a failure cannot disappear from the original sample.
- Use matching setup, app state, inputs, selectors, assertions, required network
  effects and reset policy. An intentional service error counts as expected
  only if the scenario checks the error and the intended recovery. Keep the
  same test intent when runner APIs differ. Record implicit waits and polling.
- Define clocks before collecting results. For an in-app interval use two
  markers on the same monotonic clock. For suite time include startup,
  installation and cleanup consistently or disclose the difference. Keep
  the first journey after boot distinct from later journeys.
- For paired runs, give both tools the same ordered scenario slots in each
  block. Alternate which tool goes first and rotate scenario order across
  blocks. Run sequentially on shared hardware unless measuring contention.
  Keep tuning pilots separate. A code, device or wait-policy change starts
  a new series.

## Collect evidence

Reuse the project's test setup and an authorized fixture. For example, from
a 9lives checkout with the transfer demo configured, run one browser check.

```sh
9l run demo/transfer/transfer.spec.ts --sdk --config demo/transfer/playwright.config.ts \
  --target web:finance --attempts 1 --format json
```

Check runner-level and framework retries separately. Capture the effective
configuration. On 9lives check job completeness, validated receipts, target,
executed tests, expected assertions and runtime identity. Reconcile step order,
app markers and required service events for both tools. A successful process
exit alone cannot verify a journey. A failed suite can contain independently
verified earlier journeys. Describe their evidence explicitly.

Distinguish a failed assertion from an input that never ran or a lost agent.
Record the first failed operation and its layer. Preserve skipped slots after
an abort. Never replay a possibly dispatched input just to obtain a time.
Keep raw receipts, accounts and app traces private. Use opaque scenario
codes and export only the fields needed to audit the calculation.

## Calculate and report

For a fixed grid of one or two tools, the bundled Python 3 helper checks
the aggregate CSV and recomputes eligibility. It cannot certify raw evidence.
From a repository checkout, try the existing 16-slot-per-tool dataset. For
a copied skill, adjust both paths to the installed script and your CSV.

```sh
python3 skills/9lives-benchmark/scripts/summarize.py \
  website/public/research/react-native-typescript.csv --tools sdk wdio --blocks 4 --slots 4
```

The example should yield 12 timed pairs, with 13 and 16 verified flows
respectively. Use the planned dimensions even if the last block is missing. For a solo
study pass one tool. Each row represents one scheduled slot.

| CSV fields | Meaning |
| --- | --- |
| `block,tool,slot,scenario` | One-based block and slot, exact tool code, scenario code shared by matching slots |
| `outcome,flow_s` | `pass` with positive seconds, or `incomplete` or `not_run` with blank time |
| `suite_ok` | 1 only for a complete successful suite, otherwise 0, repeated on every row in that suite |
| Optional `suite_s,position` | One duration per suite repeated on each row, and tool order within the block |
| Optional `http_ok,matched` | Binary flags for service evidence and whole-block timing eligibility |

Report scheduled, started, verified, incomplete and unstarted counts per
tool. Include timing only from blocks completed by every tool. Count suite
times once per block. Give matched N, median, nearest-rank p90 and pair wins
including ties. With no comparable blocks, report completion only. Label
the helper's percentage as time saved relative to the second tool, computed
as 100 × (1 − first median / second median). A negative value means longer.
Avoid attributing a difference to one optimization when several inputs
changed. Identify shared-session dependence and platform limits.
