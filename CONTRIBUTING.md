# Contributing

Use [GitHub Issues](https://github.com/Quality-Max/9lives-runner/issues) for
non-sensitive bugs and proposals. Include the CLI/SDK versions, platform,
expected behavior and a minimal reproduction. Sanitize receipts before
sharing; omit credentials, page content and private application data.
Security reports belong in the [private reporting channel](SECURITY.md).

Participation follows the [code of conduct](CODE_OF_CONDUCT.md). For questions
and setup help, see [SUPPORT.md](SUPPORT.md). Accessibility feedback is welcome;
see [ACCESSIBILITY.md](ACCESSIBILITY.md).

Work from current `main` on a focused branch. Preserve existing Playwright
specs, configuration, test intent and assertions. Keep Go scheduling and
receipt ownership separate from TypeScript browser fixtures. Read
[AGENTS.md](AGENTS.md) for the engineering and secret-handling requirements.

Follow the [development guide](docs/development.md). For Go changes run
`gofmt`, focused tests, `go test -race ./...` and `go vet ./...`. For SDK changes
run the Node suite and real Chromium smoke, including business failure and
owned timeout/cancel controls. CI requires pinned Python fixtures; report
missing local checks as skipped. Review the final diff for correctness,
privacy, cleanup and completeness.

Name the branch for its change before the first push: renaming the head
branch of an open pull request closes it. A user-visible change adds an entry
under `## Unreleased` in [CHANGELOG.md](CHANGELOG.md), adding that heading
above the latest release when it is absent; released sections stay as tagged.
Pull requests that each add to that section conflict with one another, so
merge them one at a time and rebase the next on `main` before merging it. A
merged branch is deleted on merge. A branch with unmerged commits worth
keeping is moved under the `archive/` prefix on the remote rather than
deleted.

Describe the concrete before/after behavior and actual validation in your PR.
Keep private evidence in `.context/`. The `Blocked terms` check fails a PR whose
branch name, title, description, commit messages or added lines contain a
name on the maintainers' private list (the `BLOCKED_TERMS` secret); it reports
only where the match is. [Maintainer steps](docs/blocked-terms.md) cover a PR
that the check missed. Do not publish npm packages as part of
routine contributions; releases follow the [release runbook](docs/releases.md).
Contributions use this repository's [Apache-2.0 license](LICENSE).
