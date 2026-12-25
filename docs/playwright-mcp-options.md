# Which local MCP server fits a Playwright suite?

If the goal is to execute a committed TypeScript spec with its assertions,
evaluate **9lives MCP** on a trusted Chromium project. If the agent only
needs to run a shell command, start with [Playwright Test](https://playwright.dev/docs/test-cli).
Interactive browser control is useful for a different part of the investigation.

## Choose by the evidence you need

| Task | Tool to try | What to bring back |
| --- | --- | --- |
| Run a saved spec and check whether the report arrived | [9lives MCP](mcp.md) | Run ID, status, executed count and failure details when available |
| Explore a page and reproduce a click | [Microsoft Playwright MCP](https://github.com/microsoft/playwright-mcp) | Browser actions and a snapshot of the resulting state |
| Investigate a slow request or console error | [Chrome DevTools MCP](https://github.com/ChromeDevTools/chrome-devtools-mcp) | Network, console or performance diagnostics |

The same incident can need two tools. A trace can help explain why a click
timed out. Run the saved spec again to check the original expectation.

## Try two calls on the same file

[Install 9lives](install.md) and open the [ticket shop](../examples/ticket-shop/README.md#run-the-ticket-shop).
Start in its project directory. The default `9l mcp` server can run project
code without prompting. Review [execution approval](mcp.md#execution-approval)
before connecting. If your client supports form elicitation, use
`9l mcp --execution-approval=elicit` to require approval for execution.

Follow [client setup](agent-setup.md#connect-codex-or-claude-code) and inspect
`tools/list`. These are the argument objects for two separate calls.

**1. Review the source with `assess_test`**

```json
{"path":"tests/booking.spec.ts"}
```

**2. Run the spec with `run_test`**

```json
{"spec":"tests/booking.spec.ts"}
```

On the healthy shop, the second call returned `status: passed` and
`executedTests: 3` with 9lives 0.11.1. Only the second call ran the tests.
For ordinary browser runs, read `failures` when present. SDK target fields
such as `targetAssertions` are a separate contract.

If the client cannot find the tools, check the executable it launches and
its working directory. [Use the local CLI](local-browser-regression.md)
while diagnosing the connection.
