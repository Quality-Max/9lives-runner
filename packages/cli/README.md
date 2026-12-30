# @9l/cli

Launches the [9lives](https://github.com/Quality-Max/9lives-runner) Go runner,
`9l`, from npm. Each package version runs the CLI release with the same
version and never a newer one. Replace `<version>` with an exact version:

```sh
npx -y @9l/cli@<version> --version
npx -y @9l/cli@<version> mcp
```

The second command starts the MCP server over stdio. See the
[client examples](https://github.com/Quality-Max/9lives-runner/blob/main/docs/mcp.md#use-an-exact-npm-launcher-version)
for Claude Code, Cursor, Codex and VS Code.

The package has no install script. The first launch downloads the release
archive for your platform from GitHub, checks it against the release's
`SHA256SUMS` and caches it in `~/.cache/9lives-launcher`. Later launches check
the cached binary and do not contact GitHub. A failed download or check exits
with an error and runs nothing. Progress goes to stderr.

It needs Node 22 or later and `tar`, on macOS, Linux or Windows, x64 or arm64.
The [installation guide](https://github.com/Quality-Max/9lives-runner/blob/main/docs/install.md#version-pinned-launcher)
covers the cache directory, offline use and upgrades.
