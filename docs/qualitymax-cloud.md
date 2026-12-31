# Local Playwright or QualityMax Cloud?

Use 9lives for an existing Playwright spec in your workspace. Choose
[QualityMax Cloud](https://docs.qualitymax.io/qualitymax-cloud/) when your
team needs a hosted test project, generated Playwright scripts, managed
browser execution and a shared record of what ran.

## Pick an execution path

| Task | Start with | Evidence to inspect |
| --- | --- | --- |
| Explain one failing spec | [9lives CLI](run-one-playwright-spec.md) | The local run outcome, test counts and failing assertion |
| Get compact JSON from your existing CI job | [Standalone reporter](agent-results.md) | Playwright status and per-test outcomes |
| Turn a reachable staging URL into a managed regression test | [QualityMax Cloud web app](https://docs.qualitymax.io/quickstart-web-app/) | Reviewed script and the project execution record |
| Investigate a team run from Codex or Claude Code | [QualityMax MCP](https://docs.qualitymax.io/quickstart-mcp/) | Project, execution ID, status and available artifacts |
| Run inside your network and keep results in a team project | [Connected local agent](https://docs.qualitymax.io/quickstart-cli/) | The run and artifacts sent back to QualityMax |

## Follow one failure across environments

Choose the evidence you need. The [standalone Playwright example](https://github.com/Quality-Max/qualitymax/tree/main/examples/checkout)
changes the current cart and reopens Order 41 in the same tab. It catches
a wrong value in the history view. The [9lives ticket shop](checkout-total-assertion.md)
also reads a separate orders endpoint. Use that approach to check the stored record.

Suppose checkout displays the discounted price but a reopened order shows
the original price. Start with the [local ticket shop](../examples/ticket-shop/README.md#run-the-ticket-shop).
In the example directory, run the broken version. Expect a nonzero exit.

```sh
SHOP_FAULT=discount 9l run tests/booking.spec.ts --pass-env SHOP_FAULT --retries 0 --format json
```

Read the assertion before changing selectors. Which amount came from
the fixture? Which came from the application? Keep that distinction when
writing a test for your team's own staging environment.

In [QualityMax Cloud](https://app.qualitymax.io), select the correct Web
project and use a staging address the runner can reach. A sandbox cannot
reach your laptop's localhost through its own loopback address. Review
the generated test, run it and open **Runs → Test results**. Use dedicated
test data and test payments. Check plan allowances before starting.

[Review a discovery proposal](https://docs.qualitymax.io/discovery-generation/) against the offer terms.
For a completed execution, [inspect the existing result](https://docs.qualitymax.io/execution/#inspect-a-saved-run-with-mcp)
before you let an agent retry checkout.

Give an agent connected to the hosted project this question.

> For the selected checkout run, identify the assertion that checked the
> reopened order. Show its expected value, observed value and execution ID.
> If the test stopped earlier, say what remains unchecked. Do not retry
> the order or change the assertion.

## Keep the evidence separate

A standalone `9l mcp` server has no access to your hosted project unless you
start it with [`--hosted-qualitymax`](mcp.md#hosted-qualitymax-tools).
A local pass does not create a cloud execution. Record each run's environment,
revision and ID separately. [Hosted coding sessions](qualitymax-coding-sessions.md)
can show local receipts alongside managed results and use their own qualified
runner version. The connected local agent sends results back to QualityMax.

For the full example, read [how to test a saved checkout total](https://qualitymax.io/blog/qualitymax-cloud-playwright).
