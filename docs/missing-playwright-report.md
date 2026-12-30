# Missing Playwright report or failed assertion?

When a CI job finishes without a report, the first question is whether the test ever
reached the assertion. A failure with an expected value and a different actual value
is actionable. An absent report leaves the behavior unknown.

## Reproduce both outcomes locally

Finish the [ticket shop setup](../examples/ticket-shop/README.md#run-the-ticket-shop)
and run each command separately from `examples/ticket-shop` in a POSIX shell.
The last two commands return nonzero exit codes on purpose.

```sh
9l run tests/booking.spec.ts --retries 0 --format json
SHOP_FAULT=discount 9l run tests/booking.spec.ts --pass-env SHOP_FAULT --retries 0 --format json
9l run tests/booking.spec.ts --timeout 1ms --format json
```

We observed these results with 9lives 0.11.1 and Chromium. The tiny timeout
is a demonstration of interrupted execution. Leave normal time budgets in CI.

| Shop | CLI outcome | Exit | Validated receipt | Executed | Failures |
| --- | --- | ---: | --- | ---: | ---: |
| Healthy | passed | 0 | Yes | 3 | 0 |
| Saves the wrong price | failed | 1 | Yes | 3 | 1 |
| Timeout before the report | incomplete | 3 | No | 0 | 0 |

## Decide what the job can claim

1. Preserve the runner exit code before any upload or formatting command.
   Keep the JSON and receipts for this run in a private, job-specific directory.
2. Check `outcome`. In the failed example, `receipts[0].failures[0].class`
   is `assertion`. Other failures can involve setup, so inspect the details.
3. Treat `incomplete`, a missing file, an invalid report or a killed job as
   insufficient evidence. The runner itself might never have returned an exit code.
   Check the worker deadline and artifact upload separately.
4. Require the [intended tests](which-playwright-tests-ran.md) before approving a pass.
   A validated report can describe a failed test. Zero failures can also mean zero tests.

## When the dashboard is empty

If 9lives saved the run, use `9l result <run-id> --format json` in the same workspace
with the same receipt directory. Compare that result with the uploaded artifact.
If only the upload failed, preserve the original verdict and report the upload problem
separately. Never substitute yesterday’s report for today’s job.

See the [CLI exit codes](contracts.md) and [CI examples](ci.md) for JUnit and GitHub Actions.
