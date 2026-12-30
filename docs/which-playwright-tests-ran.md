# Which Playwright tests actually ran?

Ask the coding agent for two lists, the tests you expected and the results it recorded.
A successful command can cover only one of three required tests.
The quickest way to see the difference is to compare a filtered run with a full run.

## Establish the expected selection first

Use the [local ticket shop](../examples/ticket-shop/README.md#run-the-ticket-shop)
after setup. From `examples/ticket-shop`, list the spec without a title filter.
The [Playwright CLI](https://playwright.dev/docs/test-cli) discovers tests
with `--list`. Discovery alone executes no assertions.

```sh
npm exec -- playwright test tests/booking.spec.ts --list
9l run tests/booking.spec.ts --grep discount --retries 0 --format json
9l run tests/booking.spec.ts --retries 0 --format json
```

These are the results we observed in Chromium with 9lives 0.11.1.

| Test in the file | Filtered | Full file |
| --- | --- | --- |
| Discount applies to the saved total | Passed | Passed |
| Retry after a lost response keeps the original booking | Outside selection | Passed |
| Two buyers compete for the last seat | Outside selection | Passed |
| Exit code | 0 | 0 |

## Read the receipt without guessing

In the CLI JSON, inspect `outcome` and `complete`, then each receipt’s `spec`,
`validated`, `executedTests`, `skippedTests` and `tests`. In this example,
`tests` has a `title` and `status` for each observed test. The filtered run
has one executed test and zero skips. Excluded tests do not count as skips.

For a larger suite, keep the same revision, configuration and project selection
when comparing results. Match by project, file and test identity. When titles
repeat, resolve them against the original Playwright report and source.
Count retries separately. A total alone can hide a missing test and a duplicate.

## What should the agent say?

> The discount test passed. The filter excluded retry safety and last-seat
> inventory. I cannot mark the three-test checkout requirement complete.

Through MCP, record `runId` and read the [saved result](mcp.md#the-run_test-result)
if the tool summary lacks individual titles. If a report never arrived,
[diagnose the missing evidence](missing-playwright-report.md).
