# DEMONSTRATION DATA: adoption scorecard

> Invented numbers that show the format. No project took part, and nothing here is observed adoption.

10 enrolled project(s). 1 withdrew consent and are excluded from every count below. Deleting their data is a manual task that this script cannot check.

## Where the enrolled projects are

| Status (one per project) | Projects |
| --- | --- |
| Set up and participating | 5 |
| Still setting up | 1 |
| Setup failed | 2 |
| Dropped out, setup not failed | 1 |
| Missing data | 1 |

## Measures

| Measure | Result | Denominator | Answers recorded | Missing |
| --- | --- | --- | --- | --- |
| Setup succeeded | 6/10 (60%) | enrolled | 9/10 | 1 |
| First useful `9l scan`, clean profile | 3/10 (30%) | enrolled | 9/10 | 1 |
| First useful `9l run`, clean profile | 2/10 (20%) | enrolled | 8/10 | 2 |
| CI activated | 4/10 (40%) | enrolled | 9/10 | 1 |
| Week one retained | 5/9 (56%) | enrolled, week ended; 1 not due | 8/9 | 1 |
| Week four retained | 2/7 (29%) | enrolled, week ended; 3 not due | 5/7 | 2 |
| Projects with an actionable finding | 4/10 (40%) | enrolled | 8/10 | 2 |
| Gate ever enabled | 4/10 (40%) | enrolled | 8/10 | 2 |
| Gate disabled | 1/4 (25%) | known to have enabled a gate | 4/4 | 0 |

A missing answer is never counted as a success. It stays in every denominator of enrolled projects.
The gate disabled rate is the exception: 2 project(s) with unknown gate history are left out, because nobody knows whether they had a gate to disable.

## Findings

26 finding(s) from 8 project(s); 2 project(s) have no findings data.

| Finding | Share of all findings |
| --- | --- |
| Actionable | 8/26 (31%) |
| False | 3/26 (12%) |
| Noisy | 12/26 (46%) |
| Unreviewed | 3/26 (12%) |

## Times and reasons

- Setup: 18 min median (5 of 6 timed)
- First command to useful `9l scan`, clean profile: 3.5 min median (2 of 3 timed)
- Other first `9l scan` answers: 1 useful outside a clean profile, 0 useful with no profile recorded, 1 not useful, 4 not reached, 1 missing
- First command to useful `9l run`, clean profile: 7.5 min median (2 of 2 timed)
- Other first `9l run` answers: 1 useful outside a clean profile, 0 useful with no profile recorded, 0 not useful, 5 not reached, 2 missing
- CI tried without a complete result: 1; not tried: 4
- Setup failures: 2 (1 browser, 1 network-policy)
- Dropouts, including after a failed setup: 2 (1 no-value, 1 setup)
- Gates disabled: 1 (1 noisy-findings); never enabled: 4

DEMONSTRATION DATA: do not cite these numbers.
