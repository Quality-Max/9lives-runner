# Read a test result

A runner can tell you exactly which checks executed. You still decide whether those checks cover the behavior that matters. Start with a simple example. A transfer of $5 should display a receipt for $5. A test that checks only that a receipt appears could miss a transfer of $999.

## Check the run and its receipts

Run one existing spec from the project root and save the JSON report. Replace the path with your own test. Keep reports in a private location.

```sh
9l run tests/checkout.spec.ts --attempts 1 --format json > result.json
```

Record the command’s exit code before running other commands. If you have jq, use it to inspect a small set of fields.

```sh
jq '{outcome, complete, receipts: [.receipts[] | {
  target, status, validated, executedTests, skippedTests, targetAssertions
}]}' result.json
```

| Check | What to look for |
| --- | --- |
| Overall result | Exit code 0, `outcome` equal to `passed` and `complete` equal to `true`. |
| Required work | Match the targets and executed test counts against your plan. Review any skips. |
| Evidence | Each required result should have a validated receipt. A failure can also be validated. |
| Assertions | Read the spec. On shared targets, `targetAssertions` counts target checks. Ordinary Playwright runs do not inventory every assertion. |

## Locate the failure

```sh
jq '.receipts[] | {target, status,
  failures: [.failureSummary.tests[]? | {operation, class, layer}]}' result.json
```

- **Wrong result.** The app opened and an assertion failed. In the [transfer demo](../demo/transfer/README.md), look for `assert-text` on the receipt. Compare the expected amount and the observed amount.
- **Setup stopped.** Inspect the [driver startup phase](device-protocol.md#native-startup-diagnostics) and run `9l driver doctor` for the relevant platform. The test might never have reached the receipt.
- **Incomplete evidence.** Look for interrupted workers, missing tests and invalid reports. Resolve these before declaring the behavior correct.

Use the [local dashboard](cli.md#local-dashboard) to inspect saved runs. When building an integration, use the [CLI contract](contracts.md) for field meanings and exit codes.

## Strengthen a passing test

Try the [interactive receipt example](https://9lives.run/transfer-demo) to see how a visibility check can miss the wrong amount. Then choose the question you need to answer.

- Would the spec catch a failed network request? Try [fault testing](prove.md).
- Did the reproduction fail before the fix and pass afterward? [Compare revisions](confirm.md).
- Does the application expose the expected stored state? Configure an independent [HTTP postcondition](verify.md).

These three checks are experimental. Each answers a different question about the evidence.
