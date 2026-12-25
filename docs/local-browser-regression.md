# Local browser regression testing with Codex and Claude Code

Both agents can run the same Playwright tests locally when they have permission
to execute commands. Use Playwright Test directly for a shell workflow.
Choose 9lives for a local MCP tool or a CLI that validates execution reports
and saves a result for each run. Neither path requires a hosted testing account.

The agent itself can still require a login, network access and a paid model.
Your application may also depend on remote services. The example below uses
a synthetic shop that starts on your machine.

## Start in a terminal

Use a trusted project with Node 24, Playwright Test and Chromium.
For a working example, follow the [ticket shop setup](../examples/ticket-shop/README.md#run-the-ticket-shop)
through `9l doctor` and work from `examples/ticket-shop`.
The shop uses ordinary Playwright specs without a 9lives SDK import.

```sh
npm exec -- playwright test tests/booking.spec.ts --reporter=json
9l run tests/booking.spec.ts --retries 0 --format json
```

Both commands ran the same three tests successfully on the healthy example.
If you need just one report, the [built-in JSON reporter](https://playwright.dev/docs/test-reporters#json-reporter)
may be enough. For 9lives, check `outcome`, the receipt and the selected
test titles. Browser qualification here covers Chromium.

## Connect the client you use

The default MCP server can execute project code without a separate confirmation.
Review [execution approval](mcp.md#execution-approval) and use only a trusted
workspace. Run the command for your client if the server is not already registered.

**Codex**

```sh
codex mcp add 9lives -- 9l mcp
```

**Claude Code**

```sh
claude mcp add 9lives -- 9l mcp
```

Verify [the two tools and their inputs](playwright-mcp-options.md)
in each client. If the CLI works and the client cannot find `9l`, use
the absolute path to the executable and check the project directory.

## Compare the runs fairly

> Run tests/booking.spec.ts once with run_test. Return the run ID, status,
> executed count, skips and any failed check. Leave the source unchanged.

Use the same commit, browser build, target, data reset and retry settings.
A matching [three-test selection](which-playwright-tests-ran.md) lets you compare
execution. It says nothing about which model writes better tests.
