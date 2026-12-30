# Can AI-written browser tests catch business logic bugs?

In [Cedar v2](https://9lives.run/research/cedar-v2), two Codex-written suites
caught 97 and 96 of the same 100 seeded bugs. Both missed three.
QualityMax builds 9lives and designed and scored this study.
The one-point gap comes from one shop defect. Excluding Shop, both suites
caught 77 of 80. We cannot predict a winner for a new app from these results.

## Three studies, three different questions

| Evidence | What the researchers evaluated | Limit on the comparison |
| --- | --- | --- |
| [Cedar v2 paired results](https://9lives.run/research/cedar-v2#results) | Whether two fixed suites still detected each seeded business error after a layout change | One suite per tool, five synthetic apps, exact Codex builds unrecorded |
| [WebTestBench](https://arxiv.org/abs/2603.25226) | How computer-use agents generate checklists and detect defects through interactions | A missed defect can begin with a missing checklist item. A frozen suite removes that authoring step during replay. |
| [SWEeper-Bench](https://arxiv.org/abs/2610.14096) | How agents uncover bugs using tasks derived from real web application fixes | Exploration and recognition of a bug differ from replaying a known assertion against a seeded change. |

The two external papers provide independent examples of benchmark design.
Neither validates the 9lives comparison. Read the underlying task definition
before comparing any percentages.

## Recalculate the Cedar result

Open the [interactive bug map](https://9lives.run/research/cedar-v2#results).
Each defect gets one vote. A matching check must expose the same wrong value
in both layouts. The scoring rules also require clean controls and stable
expectations. Here is the full paired count.

| | e2e.com caught it | e2e.com missed it |
| --- | ---: | ---: |
| 9lives caught it | 96 | 1 |
| 9lives missed it | 0 | 3 |

Add the top row for 9lives and the first numeric column for e2e.com.
Each suite also passed 20 clean controls. The 440 executions reuse the two
suites. They provide no estimate of variation across fresh authors.
[Inspect the scoring rules](https://9lives.run/research/cedar-v2#scoring)
or [check the paired data](https://9lives.run/research/cedar-v2#data).

## Try a smaller experiment on your own tests

Choose a business rule before asking the agent to write a test. Keep the faulty
version hidden, freeze the test, run a clean control, then inject one local
defect. Require the relevant assertion to fail. Count setup errors separately.
Repeat with fresh authors to see how much the result changes.

The [ticket shop exercise](checkout-total-assertion.md) demonstrates why checking
a saved amount can catch a defect that a correct-looking confirmation hides.
It is a teaching example outside the scored Cedar cases.
