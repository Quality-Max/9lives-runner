# Move from qmax-mcp to 9lives

`qmax-mcp`, the npm package `@qualitymax/qmax-mcp`, was a separate MCP server
for page scans, page inspection and Playwright reproductions. The same checks
are part of `9l`. An existing `npx -y @qualitymax/qmax-mcp` configuration
selects the standalone package. To switch to `9l`, update the client entry
and check the execution approval mode.

The comparisons on this page were made by running qmax-mcp 0.9.2 and `9l`
against the same local page and spec.

## Before you switch

1. [Install the CLI](install.md) and [check which `9l` is selected](install.md#verify-the-selected-cli).
   qmax-mcp suggests the separate Python `9lives` package, whose command is
   also called `9l`. The options below need Go CLI 0.8.5 or later.
2. Add Playwright to the project. `9l` uses the project's copy. Without it
   `9l scan` exits 3 and says so.

   ```sh
   npm install --save-dev @playwright/test
   npx playwright install chromium
   ```

## Replace the server entry

Remove the `qmax` entry from your MCP client and add `9l mcp`.

> **Execution approval has a different default.** qmax-mcp asked a person
> before every `run_playwright_test` call. Plain `9l mcp` runs tests without
> asking. Pass `--execution-approval=elicit` to keep the prompt.

Use this entry to replace `npx -y @qualitymax/qmax-mcp`.

```json
{
  "mcpServers": {
    "9lives": { "command": "9l", "args": ["mcp", "--execution-approval=elicit", "--allow-env=BASE_URL"] }
  }
}
```

This one replaces `npx -y @qualitymax/qmax-mcp --unattended`, for isolated
automation where nobody can answer a prompt.

```json
{
  "mcpServers": {
    "9lives": { "command": "9l", "args": ["mcp", "--execution-approval=unattended", "--allow-env=BASE_URL"] }
  }
}
```

VS Code uses the key `servers` instead of `mcpServers`. In Codex, put the same
command and arguments under `[mcp_servers.9lives]`. Then restart the client and
[check the server it launched](mcp.md#verify-the-server-your-host-launches).
With `elicit`, a client that does not support MCP form prompts gets an error and
the test does not run. See [execution approval](mcp.md#execution-approval).

`9l mcp` can also heal specs, using an installed agent CLI or a configured API
key when it finds one. Add `--provider=none` to keep healing offline.

## Rename tools and arguments

`scan_url`, `inspect_page` and `generate_playwright_repro` keep their names.
Arguments are now in snake_case. An agent reads the new names from the server,
but saved prompts, rules files and scripts need the change. `9l mcp` refuses an
old argument name with an `invalid arguments` error and the old
`run_playwright_test` tool with `Unknown tool`. Arguments not listed here kept
their names.

| Tool | qmax-mcp argument | `9l mcp` argument |
| --- | --- | --- |
| `scan_url` | `storageStatePath` | `storage_state_path` |
| `scan_url` | `acknowledgePrivateContent` | `acknowledge_private_content` |
| `scan_url` | `maxLinks` | `max_links` |
| `scan_url` | `allowPrivateNetwork` | `allow_private_network` |
| `scan_url` | `minSeverity` | `min_severity` |
| `scan_url` | `weightBudget` | `weight_budget` |
| `scan_url` | `weightBudget.totalBytes` | `weight_budget.total_bytes` |
| `scan_url` | `weightBudget.requestCount` | `weight_budget.request_count` |
| `scan_url` | `weightBudget.renderBlocking` | `weight_budget.render_blocking` |
| `scan_url` | `weightBudget.imageBytes` | `weight_budget.image_bytes` |
| `scan_url` | `weightBudget.scriptBytes` | `weight_budget.script_bytes` |
| `inspect_page` | `includeAccessibilityTree` | `include_accessibility_tree` |
| `inspect_page` | `includeForms` | `include_forms` |
| `inspect_page` | `allowPrivateNetwork` | `allow_private_network` |
| `inspect_page` | `storageStatePath` | `storage_state_path` |
| `inspect_page` | `acknowledgePrivateContent` | `acknowledge_private_content` |
| `generate_playwright_repro` | `testName` | `test_name` |
| `generate_playwright_repro` | `outputPath` | `output_path` |

`generate_playwright_repro` requires a `finding` from `scan_url` and refuses a
`url` or `goal` alone. New reproductions go to the Playwright `testDir`, or to
`.9lives/repros` when the [config does not show it](mcp.md), instead of
`.qmax-mcp/repros`.
`output_path` is relative to the directory the server started in and must name
a `.spec` or `.test` file.

## Replace `run_playwright_test` with `run_test`

qmax-mcp copied a test and ran it with a configuration it generated. `run_test`
runs the spec in place with your project's Playwright configuration, so the
nearest `package.json` must list `@playwright/test` and the configuration must
include the spec.

| Tool | qmax-mcp argument | `9l mcp` argument |
| --- | --- | --- |
| `run_playwright_test` | `testPath` | `spec` |
| `run_playwright_test` | `code` | None. Save the code as a spec file and pass its path |
| `run_playwright_test` | `baseUrl` | `env`, as `{"BASE_URL": "http://127.0.0.1:4123"}` |
| `run_playwright_test` | `browser` | None. Select browsers with `projects` in the Playwright configuration |
| `run_playwright_test` | `headed` | None. Run `9l run <spec> --headed` in a terminal |
| `run_playwright_test` | `timeoutMs` | None. Set `timeout` in the Playwright configuration |
| `run_playwright_test` | `wallClockTimeoutMs` | `run_timeout`, in seconds |
| `run_playwright_test` | `allowedEnv` | `env` |

The server accepts an `env` name only if you started it with `--allow-env` or
`--pass-env` for that name. For `BASE_URL` to have an effect, the configuration
must read it.

```ts
export default { use: { baseURL: process.env.BASE_URL } };
```

Only `status` `passed` is a pass. A spec the configuration does not include
gives `incomplete`. See [the run_test result](mcp.md#the-run_test-result).

## Replace shell and CI commands

| qmax-mcp command | Replacement |
| --- | --- |
| `qmax-mcp scan <url>` | `9l scan <url>` |
| `qmax-mcp inspect <url>` | `9l inspect <url>` |
| `qmax-mcp` or `qmax-mcp serve` | `9l mcp` |
| `qmax-mcp --clients` | None. See the [client examples](mcp.md) |
| `qmax-mcp proxy` | `9l mcp --hosted-qualitymax`, with the same `QUALITYMAX_API_KEY` variable. It offers the hosted tools through [two tools](mcp.md#hosted-qualitymax-tools) beside the local ones. Or connect to [hosted QualityMax MCP](https://docs.qualitymax.io/quickstart-mcp/) directly |

The `scan` and `inspect` options keep their names. A JSON scan saved by
qmax-mcp 0.9.2 can still be read as a `--baseline` for the same URL, because
the finding IDs are the same, and a new finding still exits 1. It does not
record the viewport or session, so a comparison without new findings is
`INCOMPLETE` (exit 3). Save a new baseline with `9l scan` once.

Check any script that tests the exit code.

| Outcome | qmax-mcp | `9l scan` |
| --- | --- | --- |
| Scan finished | 0 | 0 |
| New finding with `--fail-on-new` | 1 | 1 |
| Unknown check name | 1 | 2 |
| `--fail-on-new` without `--baseline` | 2 | 2 |
| No result, such as a refused address or a missing browser | 1 | 3 |

## Check the move

Start your app and use its address in both commands.

```sh
9l scan http://localhost:3000/ --allow-private-network --format json --out scan.json
9l scan http://localhost:3000/ --allow-private-network --baseline scan.json --fail-on-new
```

Then ask your agent to scan the same page. Once both work, remove
`@qualitymax/qmax-mcp` from the client configuration, scripts and rules files.
Delete `.qmax-mcp/` after you have copied any reproduction you want to keep.
