# Working on 9lives

Read and follow [AGENTS.md](AGENTS.md) for architecture, delivery, validation and
mandatory secret-handling rules. They apply to every coding agent in this repo.

Our intention is a developer-first testing framework: ordinary assertions,
bounded goal-driven execution, independently verified outcomes, deterministic
replay of verified actions and trustworthy healing. It must run locally without
an account and integrate with the QualityMax platform through shared contracts.

The Go core owns execution policy and evidence. `@9l/playwright` owns the
TypeScript fixtures and browser work. Browser handles stay in Playwright workers;
attempt identity, budgets and process-tree cancellation stay in Go. Maintain
strict versioned boundaries and preserve existing specs.

The current SDK supports `n9l.step` and bounded `n9l.goal` with
`9l run --sdk`, an explicit HTTP, agent CLI, Jev or offline scripted provider, and ordinary
Playwright assertions. Named values stay in browser workers; credentials and
attempt budgets stay in Go. Model completion never proves a test passed.
Android execution is experimental and ships in stable releases since 0.6.0: the shared
target fixture drives an owned emulator or an attached phone through Appium
and UiAutomator2, qualified only on the documented emulators and one phone
(see docs/android-driver.md); `npm run smoke:android` and
`scripts/android-phone-smoke.cjs` are its qualification. iOS Simulator
execution is experimental and ships since 0.7.0, qualified from a
source checkout on one Mac only (see docs/ios-driver.md); `npm run smoke:ios`
is its qualification and GitHub-hosted runners do not qualify it. An
experimental first slice of independent behavioral verification exists:
`9l run --verify` has the engine probe HTTP postconditions declared outside
the spec (see docs/verify.md). Broader independent verification, verified
replay, iOS on hosted CI and real iPhones, broader device qualification and
production benchmark qualification remain roadmap work. Do not describe proposed capabilities as shipped. Reuse the platform's
grounding, generation, healing and mobile contracts rather than rebuilding them.

Since 0.8.0 the following also ship, all optional and experimental. Jev
assistance explains a failed step (`9l diagnose --jev`), proposes a locator
repair (`9l heal --jev`) and chooses goal actions (`--goal-provider jev`);
ordinary runs stay provider-free and a diagnosis never changes a receipt
(see docs/jev.md). Native healing shows each candidate's target evidence and,
with `--check-competition` on an audited, resettable fixture, withholds a
repair when two passing candidates select different records (see
docs/healing-review.md). `9l mcp --execution-approval=elicit` requires client
consent for `run_test`, `heal_test` and `confirm_finding` (see docs/mcp.md).
The version-pinned `@9l/cli` launcher exists as source in `packages/cli` only: it is not
published to npm, and publishing it needs a maintainer's approval.

For what the latest release is, check `gh release list` and the npm registry;
do not rely on a version named in this file. `CHANGELOG.md` records what each
release contains.

Deliver changes with observable execution evidence. Incomplete or unverified
runs must stay unsuccessful; healing must preserve intent and assertions.
Protocol step categories do not prove assertion coverage. New AI or replay
paths must earn correctness, latency and cost claims through measured runs.

Useful checks:

```sh
go test -race ./...
go vet ./...
npm ci
npm test
npm exec playwright install chromium
npm run smoke
```

Use the current Conductor branch and `origin/main`. Do not publish packages,
merge or deploy merely to complete local implementation work. Save local
review evidence in `.context/` and update Linear with accurate progress.
