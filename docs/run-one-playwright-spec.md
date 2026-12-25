# Ask a coding agent to explain one failing Playwright spec

Give the agent one file and a question it can answer from the failure.
For the [ticket shop](../examples/ticket-shop/README.md#run-the-ticket-shop),
the question is “Did the buyer see the wrong price, or did the shop save the wrong price?”
Playwright can answer that with its [JSON reporter](https://playwright.dev/docs/test-reporters#json-reporter).
Use 9lives when you also want a local agent to check the run evidence and return a verdict.

## Select one file from the suite

In your own trusted Chromium project, replace the path with one exact spec.
For this reproduction, complete the shop setup through `9l doctor` and work
from `examples/ticket-shop`. Run the commands separately in a POSIX shell.
The second deliberately exits with code 1.

```sh
9l run tests/booking.spec.ts --retries 0 --format json
SHOP_FAULT=discount 9l run tests/booking.spec.ts --pass-env SHOP_FAULT --retries 0 --format json
```

Both commands run three tests in one file. The second injects a defect only
in the example shop. With 9lives 0.11.1 the first receipt in `receipts`
reported `executedTests: 3`, `failureCount: 1` and `validated: true` on the
faulty run. The overall `outcome` was `failed`.

## Follow the assertion back to the source

Read `receipts[0].failures[0]`. Its title is “discount applies to the saved total”,
its class is `assertion` and its location points to the
[saved order check](../examples/ticket-shop/tests/booking.spec.ts#L28).
The earlier confirmation check passed. The shop displayed $20, then returned
2500 cents from `/orders` where the test expected 2000. That narrows the
investigation to the saved order or its retrieval. It does not identify the faulty line in the app.

## Give the agent a stopping rule

> Run only tests/booking.spec.ts. Keep the spec unchanged. Name the failing test,
> file and line. Show the expected and observed values and the last check that
> passed. If the run is incomplete, say which evidence is missing. Do not retry
> or edit the assertion.

For a local tool call, use [run_test](mcp.md#the-run_test-result).
If the agent reports success, [check which tests ran](which-playwright-tests-ran.md).
