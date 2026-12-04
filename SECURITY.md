# Security policy

## Report a vulnerability

Use [GitHub private vulnerability reporting](https://github.com/Quality-Max/9lives-runner/security/advisories/new).
Do not post vulnerabilities, credentials or sensitive receipts in public issues.
Include affected CLI/SDK versions, platform, a minimal reproduction, impact
and a proposed fix when available. Use synthetic data and redact secret values.

## Supported versions

This early project focuses fixes on current `main` and the
[latest release](https://github.com/Quality-Max/9lives-runner/releases/latest).
The CLI and `@9l/playwright` share one version. Older releases and development
snapshots have no separate security maintenance commitment.

## Local execution boundaries

The runner executes test code with the local user's permissions. It is not a
sandbox for untrusted tests. Browser activity can reach the network and mutate
the selected application; use approved targets and isolated test data.

Only explicitly named application environment keys are forwarded with
`--pass-env`. Provider credentials belong in Go's calling environment, never
in browser settings, command arguments, goal text or published evidence.
Diagnostics and receipts are bounded and sanitized; page content and attachment
bodies are omitted by default. See the [SDK evidence contract](docs/sdk-bridge.md)
and [goal policy](docs/goals.md) for the exact boundaries.

See the [security threat model](docs/security-threat-model.md) for assets, trust
boundaries, regression evidence and residual risks.

### SDK browser-origin allowlists

`9l run --sdk --allow-origin` and the matching MCP startup option filter
Chromium HTTP destinations, including redirect hops, through a local
connection proxy. The SDK also checks page WebSocket origins. The policy
applies to the SDK browser fixtures. Node code and Playwright's API
request fixtures have independent networking.
See [SDK browser origins](docs/sdk-bridge.md#browser-origins).
