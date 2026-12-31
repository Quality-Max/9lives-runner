# Releasing 9lives

The Go CLI and `@9l/playwright` are separate distributions; installing the SDK
does not install the CLI. From 0.2.0 they share one version and are released
together by one `v<version>` tag.

The SDK 0.0.0 publication is complete. Its exact CI-qualified tarball was
published manually with npm two-factor authentication, and verified through
anonymous registry download and a clean Chromium consumer run. That bootstrap
publication has no GitHub Actions provenance. Its source commit is
`4cbe5fc7b6402e0b296c2903adb667e92286f62d`. Do not republish 0.0.0.

## Release the CLI and SDK

Releases use stable `v<major.minor.patch>` tags or beta tags such as
`v0.6.0-beta` and `v0.6.0-beta.1`. In one reviewed change, set
the version in `cmd/9l/main.go` (`var version`), `packages/playwright/package.json`
and the `@9l/playwright` dependency of `testdata/sdk/package.json`, regenerate
`package-lock.json` with `npm install --package-lock-only`, and update the docs
and changelog. `npm test` fails if those declarations differ, or if the
documentation that names the release names another version. Merge it to
`main` and ensure CI passes before tagging the reviewed main commit:

```sh
git fetch origin
git tag -s v0.12.1 -m "9lives 0.12.1" origin/main
git tag -v v0.12.1
git push origin v0.12.1
```

The commands above release CLI and SDK 0.12.1; choose the matching version for
a later release. Never move a published tag to different source. The tag
starts one workflow, `release.yml`, which runs in this order:

1. `check-tag` checks the public runner repository ID and name against the
   allowed identities and the SDK repository URL. It rejects a tag outside
   main's history or one that differs from any declared CLI or SDK version.
2. `qualification` runs the entire reusable CI workflow once; its `sdk` job
   packs and qualifies the SDK tarball.
3. `binaries` builds and exercises the six CLI archives on native runners.
4. `github-release` validates the archives, writes `SHA256SUMS`, attests
   build provenance for both, publishes the GitHub Release, then downloads
   the published assets and verifies their bytes and attestations.
5. `npm` publishes the SDK tarball from step 2 (see
   [trusted publications](#subsequent-trusted-publications)).

The SDK therefore never reaches npm without its CLI release. If a job fails,
rerun the failed jobs of the same run: published GitHub assets are not
overwritten, and the `npm` job skips when npm already holds the identical
tarball (it fails if npm has that version with different contents).

The npm job first reads the package's published versions, then, for a missing
version, its dist-tags, and rejects publication if it would move its channel
backwards. A failed or malformed registry lookup and an unsupported channel
version fail closed: an unreachable registry never counts as an unpublished
version. An older unpublished tag then
requires a new release version; do not remove the guard to rerun it. This
check is serialized with publication: the `npm` job of every tag shares one
concurrency group (`npm-publication`), so two release runs cannot read the
channels and publish interleaved, while their qualification and packaging
still run in parallel. GitHub keeps one pending job per group: if a third
tag's `npm` job queues while one publishes and another waits, the waiting job
is cancelled and its run needs a rerun of its failed jobs. The refusal names
its reason (`publication would roll back npm channel`). Publishers outside
this workflow must coordinate separately.

Each executable is built and exercised on its native macOS/Linux/Windows amd64/arm64
runner. The build embeds the validated tag version, checks `--version`, startup
and fixture planning, and packages the executable with the root `LICENSE` and
`NOTICE` and `THIRD-PARTY-NOTICES.txt` (Go dependencies). Release artifact names are separate from CI's raw binaries and npm
package, so only the six intended CLI archives reach the release.

Before upload, archive validation checks exact member paths, regular file
and executable permissions, and byte-identical legal files. It writes
`SHA256SUMS` for all six archives. Windows uses ZIPs with `9l.exe`; macOS
and Linux use tarballs with executable permissions. Native Windows CI must
pass checkout assertions, business failure, owned timeout/cancel and clean
consumer checks before release packaging. Windows arm64 has no Go race
detector; its Go tests run without `-race`. Windows ZIPs start with
CLI v0.2.0. Only the final publishing job has repository
write permission. Every action in this repository's workflows is pinned to a
full commit SHA with its version in a comment. Archives are not Apple
notarized.
Published assets are not overwritten by a workflow rerun.

From v0.5.2, `github-release` attests SLSA build provenance for every archive
and for `SHA256SUMS` with `actions/attest-build-provenance`, from the files it
uploads, before it publishes them. It is the only job granted
`attestations: write`, and it and the `npm` job are the only ones with
`id-token: write`; neither is granted at the workflow level. After
publication the job downloads the release's assets, requires the same names
and bytes it attested, and runs `gh attestation verify` on each against this
repository, `release.yml` and the tag. A mismatch fails the run before the
`npm` job. Rerunning the failed jobs reuses the run's archives, so the
comparison holds; a rerun of all jobs rebuilds them, and if the release
already holds the earlier, attested assets the comparison fails and the
`npm` job does not run. Releases up to v0.5.1 have no attestations.

After publication, download the matching native archive and checksum file,
verify them and the archive's attestation using the
[installation guide](install.md#verify-build-provenance), inspect `9l --version`,
and execute the checkout demo with the downloaded binary. Cross-compilation
alone is not native runtime qualification. If a release is defective, stop
recommending it and publish a fixed version; do not silently replace its bytes
or reuse a version number.

The release is created without being marked Latest. The workflow's final
`latest` job marks it Latest once the `github-release` job has verified the
published assets and attestations and the `npm` job has published the SDK,
and only if it is the highest stable version, so rerunning an older tag
never moves Latest back. `curl -fsSL https://9lives.run/install.sh | sh`
installs the release marked Latest, so no installer change follows a release;
see [Website and installer](website.md#which-release-the-installer-installs).
If the `latest` job does not run, installs stay on the previous release until
a rerun completes it.

### Beta releases

Beta tags follow the same qualification, native packaging, checksum,
attestation and trusted npm publication steps as stable tags. GitHub marks
them as prereleases, npm publishes them under the `beta` dist-tag, and the
workflow skips promotion to Latest. Default CLI installs and npm's `latest`
dist-tag keep the stable release.

Opt in to the matching beta SDK explicitly:

```sh
npm install --save-dev @9l/playwright@0.7.0-beta.1 @playwright/test@1.64.1
```

For the CLI, download `v0.7.0-beta.1` with `gh release download` and follow the
archive, checksum and provenance checks in [the installation guide](install.md#verify-build-provenance).
The shell installer and `9l update` select stable releases only.

## Release runbook

The steps to cut a release, in order, for maintainers and coding agents. Each
step says what must be true before the next. Replace `<version>` (such as
`0.6.0-beta.4`), `<previous>` and `<sha>`. Stop and report at any step that
does not hold; do not skip ahead.

**1. Check the starting state.**

```sh
git fetch origin --tags
gh release list --limit 5
curl -fsS https://registry.npmjs.org/-/package/@9l%2fplaywright/dist-tags
git log --oneline v<previous>..origin/main
```

`v<version>` must not exist as a tag, a GitHub release or an npm version.
Every change listed should be in the changelog's Unreleased section. The
`curl` line asks the registry itself: `npm view` can answer from its local
cache and name an older version.

**2. Prepare the release in one pull request**, branched from `origin/main`:

- `node scripts/release-version.cjs --set <version>`. It sets `var version`
  in `cmd/9l/main.go`, `version` in `packages/playwright/package.json` and
  `@9l/playwright` in `testdata/sdk/package.json`, then runs
  `npm install --package-lock-only --ignore-scripts` for the lockfile. It
  refuses a version that is not later than the current one or a tree whose
  declarations already differ, and checks every file before writing any.
  `node scripts/release-version.cjs` alone prints the current version.
- The same command moves the documentation that names the release, and
  prints the files it changed. For a stable release that is the version in
  the README compatibility rows, `docs/compatibility.md`, `docs/contracts.md`, `docs/install.md`,
  `docs/sdk-bridge.md`, `docs/android-driver.md`, the SDK package README and
  the tag example above. For a beta it is only the install example under
  [Beta releases](#beta-releases); the other documentation keeps the stable
  release. Each mention is listed in the script and must be found exactly
  once: after rewording one, update the list, or the command stops before
  writing anything. `node scripts/release-version.cjs --docs` alone brings
  the documentation to the declared version.
- `CHANGELOG.md`: rename `## Unreleased` to `## <version> — YYYY-MM-DD` and
  open it with a short summary that names any contract change and whether the
  CLI and SDK must be updated together. Released sections stay as tagged.
- Follow the [release-day README checklist](#release-day-readme-checklist).
- Run `npm test` (it fails when the declared versions differ),
  `go test ./cmd/9l` and `go build -o /tmp/9l ./cmd/9l && /tmp/9l --version`.

Merge it once its CI passes.

**3. Wait for `main` to pass on the merge commit.**

```sh
gh run list --commit <sha> --json name,status,conclusion
```

Every run listed must be `completed` and `success`: at least `CI`, and
`Android` when the change touched its paths. On a push, `Android` runs only
the fast subset of cases.

**When a run on the merge commit fails**, read the failed job's log before
acting. Never tag a commit whose `main` run failed.

- A failure already tracked as a hosted-runner flake is infrastructure:
  #232 for the `CI` workflow's process and timing tests, #276 and #323 for
  the hosted Android emulator. Record the occurrence on that issue, rerun
  the failed jobs (`gh run rerun <run-id> --failed`) and wait for the same
  run to pass.
- Any other failure is a defect, even in code the release did not change.
  Fix it in its own pull request, with an entry in the release's changelog
  section, which is not tagged yet. Wait for `main` to pass on that pull
  request's merge commit and use it as `<sha>` from here on. 0.7.3 was
  tagged this way, on the merge commit of the fix that followed its
  preparation.

Then check the full Android matrix, which runs nightly and repeated:

```sh
gh run list --workflow android.yml --event schedule --limit 1 --json databaseId,headSha,conclusion
gh run view <run-id> --web   # the pass-rate table is in the run's summary
```

The latest nightly run must be on a commit that contains every Android change
in the release, and its pass-rate summary must show every case qualified in at
least two of its three runs. When a case is below that, or the nightly run is
older than the release's Android changes, dispatch the full matrix on the
release-preparation commit (`gh workflow run android.yml --ref main -f scope=full -f repeat=3`)
and apply the same rule. A case that fails the rule is a defect to triage
before tagging, not a run to repeat until green.

**4. Re-check the state, then tag and push.**

```sh
git fetch origin --tags
git tag -s v<version> -m "9lives <version>" <sha>
git tag -v v<version>
git push origin v<version>
```

`git tag -v` must report a good signature for the `<sha>` you checked in
step 3. The push starts `release.yml`.

**5. Follow the release run.**

```sh
gh run list --workflow release.yml --limit 1
gh run view <run-id> --json status,conclusion,jobs \
  --jq '.status, .conclusion, (.jobs[] | "\(.name) \(.conclusion)")'
```

It succeeds when `check-tag`, `qualification`, all six `binaries`,
`github-release` and `npm` succeed. `latest` runs for a stable release and is
skipped for a beta.

**When a job fails**, read its log (`gh run view <run-id> --job <job-id>
--log-failed`) before acting:

| Failure | Meaning | Action |
| --- | --- | --- |
| `check-tag` | The tag differs from a declared version or is not on `main` | Nothing was published. Do not move the tag; fix the declarations and release a new version |
| A `qualification` or `binaries` job, in a test already tracked as a hosted-runner flake (#232) | Infrastructure | `gh run rerun <run-id> --failed`, then follow the same run again |
| Any other `qualification` or `binaries` failure | A real defect | Stop. Nothing was published; fix it and release a new version |
| `github-release` asset or attestation mismatch | Published bytes differ from what the run attested | Stop and investigate. Never rerun all jobs; that rebuilds the archives |
| `npm`: `publication would roll back npm channel` | The channel already holds a newer version | Do not override it; release a newer version |
| `npm`: `npm already has this version with different contents` | The version exists from other source | Stop; the version number is spent |

A rerun of failed jobs reuses the run's archives, and the `npm` job skips a
version npm already holds with identical bytes.

**6. Verify the published release.** In a new, empty directory:

```sh
gh release view v<version> --json isPrerelease,isDraft,assets
gh api repos/Quality-Max/9lives-runner/releases/latest --jq .tag_name
curl -fsS https://registry.npmjs.org/-/package/@9l%2fplaywright/dist-tags
gh release download v<version> -R Quality-Max/9lives-runner
shasum -a 256 -c SHA256SUMS
for f in 9l-* SHA256SUMS; do
  gh attestation verify "$f" -R Quality-Max/9lives-runner \
    --signer-workflow Quality-Max/9lives-runner/.github/workflows/release.yml
done
tar -xzf 9l-darwin-arm64.tar.gz && ./9l-darwin-arm64/9l --version
```

Use the archive for the host's platform in the last line. Expect:

- six archives and `SHA256SUMS`, all checksums `OK` and every attestation
  verified;
- a beta marked as a prerelease, with Latest and npm `latest` unchanged; a
  stable release marked Latest, with npm `latest` at `<version>`;
- npm's channel (`beta` or `latest`) at `<version>`;
- the binary printing `9l <version> (Go runner)`.

The registry can take a few minutes to serve a version after the `npm` job
succeeded; for 0.7.3 it took about four. Until then the `curl` line shows
the previous version, and `npm view` and `npm install` can go on answering
from their local cache after the registry has it, even with
`--prefer-online`. Wait until the `curl` line shows `<version>` before the
next step, and repeat an install that could not find the version. A channel
still at the previous version after the `npm` job succeeded is not yet a
failed check.

Then install the published SDK into a clean project
(`npm install --save-dev @9l/playwright@<version> @playwright/test@1.66.0`)
and run a checkout spec through the downloaded binary with
`9l run <spec> --sdk --format json`. It must pass with a validated receipt,
and a deliberately broken copy of the spec must fail.

**7. Report** the tag and commit, the release run ID (with any rerun and its
reason), and each step 6 check as passed, failed or not run.

After a stable release, [update the launcher pin](#update-the-launcher-pin)
in a separate pull request.

### Release-day README checklist

- [ ] **Every stable release.** `release-version.cjs --set` moves the
  release version in [README Compatibility](../README.md#compatibility) and
  [the full compatibility matrix](compatibility.md). Check that its output
  names both files.
- [ ] **Every beta release.** `release-version.cjs --set` moves the install
  example under [Beta releases](#beta-releases) and leaves the README version
  rows on stable. Its `@playwright/test` version is still set by hand.
- [ ] **When qualification changes.** Update the Playwright range, browser,
  Node, or platform rows when the stable release's qualification changes.
  Label any beta-only results in the full matrix.
- [ ] **When a user workflow changes.** Check the install, `confirm`, and MCP
  examples against the shipped commands and defaults. Update affected examples
  and link to the detailed guide.
- [ ] **When claims or demos change.** Recheck the false-green example if
  Playwright changes its after-hook behavior. Refresh recordings and evidence
  figures when new results support the change. Check links and images you edit.
- [ ] **After publishing.** Use step 6 to check that GitHub Latest and npm
  `latest` point to the new stable release or keep pointing to the existing
  stable release after a beta. The installer follows GitHub Latest, and the
  README npm badge reads the registry.

## Qualify the SDK

From a clean checkout:

```sh
npm ci
npm test
npm exec playwright install chromium
npm run smoke
npm run smoke:assessment
npm run smoke:package
npm run smoke:prove
```

The last command installs the packed SDK in an isolated consumer, exercises
real checkout assertions, rejects a missing-order defect and runs an ordinary
Playwright spec. Only a successful qualification writes the tarball and its
SHA-256 record to `.context/npm-pack/`. The SDK smoke separately verifies
worker and browser cleanup on timeout and cancellation.

Run the Go race tests and vet as well. CI requires the pinned Python
compatibility sources and validators; missing local fixtures are skipped
checks, not passes.

## Bootstrap npm publication (completed)

The first SDK 0.0.0 artifact was published manually after full qualification.
For future bootstrap situations an authorized npm account must authenticate
locally, satisfy npm's two-factor requirements and publish only the qualified
tarball. Keep credentials out of repository files and agent output. Local
publication does not receive GitHub Actions provenance.

## Subsequent trusted publications

The package's npm trusted publisher must name GitHub owner `Quality-Max`,
repository `9lives-runner` and workflow `release.yml`, with both the publish
and stage publish permissions. Through SDK 0.1.3 it named `npm-release.yml`,
which no longer exists. Before the first release from `release.yml`, an npm
owner of `@9l/playwright` moves it (npm 11.5.1 or newer):

```sh
npm trust list @9l/playwright
npm trust revoke @9l/playwright --id=<id of the npm-release.yml entry>
npm trust github @9l/playwright --file release.yml --repository Quality-Max/9lives-runner --allow-publish --allow-stage-publish
```

Without it the `npm` job fails with `ENEEDAUTH` after the GitHub Release is
published; fix the publisher and rerun that job. SDK 0.1.0 was the first
automated publication: tag `sdk-v0.1.0` on `48f9cf3`, with npm provenance.

The workflow runs a direct `npm publish`, so the publisher needs the publish
permission; a stage-only publisher fails with `403 OIDC permission denied`, and
a missing publisher fails with `ENEEDAUTH`. npm accepts one publisher per
matching workflow, so changing permissions means revoking the existing entry
first (`npm trust list`, then `npm trust revoke --id=<id>`) and creating it
again with `--allow-publish --allow-stage-publish`. After a configuration fix,
rerun the failed `npm` job; the qualified tarball artifact is reused.

Publication runs from the `v<version>` tag that also releases the CLI; it no
longer runs on a push to `main`, and no `sdk-v` tags are created. It publishes
the exact tarball the run's CI qualified, using short-lived OIDC
authentication on a GitHub-hosted runner. Public trusted publication
automatically receives npm provenance. SDK 0.1.0 through 0.1.3 were published
from `sdk-v` tags or pushes to `main`; SDK 0.2.0 is the first published from a
shared `v` tag.

The `sdk-release-tag` deploy key and its Actions secret `SDK_RELEASE_TAG_KEY`
only pushed `sdk-v` tags and are no longer used. Remove them:

```sh
gh repo deploy-key list
gh repo deploy-key delete <sdk-release-tag-key-id>
gh secret delete SDK_RELEASE_TAG_KEY
```

Never push a `v<version>` tag for a version npm already has from other source:
npm rejects republishing a version, so the `npm` job fails after the CLI was
released. Binary archives include the root LICENSE and NOTICE.

## Update the launcher pin

The `Verified CLI launcher` workflow downloads the stable release named by the
package. Check that release on GitHub before changing the pin. In a separate
pull request, run `node scripts/release-version.cjs --launcher` to align
`packages/cli/package.json`, `server.json` and the examples in
`docs/install.md` and `docs/mcp.md` with the declared stable version.
If the release added or removed an MCP tool, update `releasedTools` in
`packages/cli/test/mcp-client.cjs` too. The command edits local files
only. Verify the packed launcher on all six platforms in the workflow.

Publishing `@9l/cli` requires separate maintainer approval and a reviewed
publication workflow. The current release workflow does not publish the
launcher. Do not publish it by hand. Keep the examples marked as proposed
until the approved package has been verified from an empty directory and
empty npm cache with the pinned `npx` command in the
[MCP guide](mcp.md#use-an-exact-npm-launcher-version).

## MCP Registry entry

9lives is not in the MCP Registry, and no workflow publishes it there.
[`server.json`](../server.json) is the proposed entry,
`io.github.Quality-Max/9lives`. It names the `@9l/cli` launcher at one exact
version with `mcp` as its argument, so it cannot be published before the
launcher is on npm. These checks need no account and publish nothing:

| Command | Checks |
| --- | --- |
| `node scripts/mcp-registry.cjs` | Offline: the entry's name, version, package and command match the launcher, whose `mcpName` lets the registry prove ownership |
| `node scripts/mcp-registry.cjs --release` | Also that the entry has the declared CLI and SDK version and that every launcher pin agrees |
| `node scripts/mcp-registry.cjs --state` | The `--release` checks, then anonymous reads of npm and the registry. Prints `publish` or `skip`, or fails with the reason |
| `npm run smoke:contracts` | Offline: the entry against a [pinned copy of the registry's schema](../testdata/mcp-registry/README.md), and the launcher answering `initialize` and `tools/list` from a local stand-in release |
| `node packages/cli/test/release-smoke.cjs` | The entry's command against the published CLI release. `launcher.yml` runs it on all six platforms |

`--state` answers `skip` only when the registry holds the same entry and it
is active. It refuses a version npm does not serve, a published package
without the matching `mcpName`, an entry with other contents, an older
version than the registry's latest, an inactive latest entry when the
requested version is absent, and any answer it cannot read.

`npm test` runs the first check, so a pull request or release fails when
the entry and the launcher differ. The entry may be behind the declared
version, because the launcher pin moves only after a release is published.
Right after a release, `--release` therefore fails until the pin is updated.

Publishing the entry needs a maintainer to approve each of these, in order:

1. Publish `@9l/cli` with `mcpName` to npm, from a reviewed workflow.
2. Decide when the pin moves: in the release preparation, so that the release
   run can publish the entry, or after the release, with a separate run. The
   first needs a launcher check that does not require the published release.
3. Add the publication job. It needs `id-token: write` to sign in to the
   registry as the `Quality-Max` GitHub organization, and must run after the
   npm publication, only when `--state` prints `publish`.
4. Install from the published entry on Linux, macOS and Windows, then mark
   the older `io.github.Quality-Max/qmax-mcp` entry as superseded (#100).

## Repository rename checklist

This is preparation for a possible move from `Quality-Max/9lives-runner`
to `Quality-Max/9lives`. It does not authorize a release or a rename.

1. Before the move, follow the [release runbook](#release-runbook) for a
   separately requested stable release containing the compatible updater.
   Confirm that the installer mirror is deployed and check an upgrade from
   an older CLI while the original path still resolves directly. Give users
   time to upgrade. Older binaries may reject the new Latest URL. For recovery,
   use the [installer](install.md) in a fresh directory, verify the binary
   selected on PATH and keep the SDK aligned.
2. Inventory consumers of the old Python name. Reusing it stops the redirect
   to `Quality-Max/9lives-python`. Check Python package metadata, downstream
   Action references and trusted publishers. [GitHub's rename rules](https://docs.github.com/en/repositories/creating-and-managing-repositories/renaming-a-repository)
   exclude Pages URLs and calls to hosted Actions from automatic redirects.
3. At the approved move, verify the runner still has GitHub repository ID
   `1410483034`. Reserve the previous runner name for redirects. Keep the Go
   module path, existing schema IDs, installation directories and caches
   stable. Test a clean Go module fetch with the old import path.
4. Switch the SDK and launcher repository metadata, GitHub links, installer
   entry points, `9l star` and Pages URLs in a coordinated follow-up.
   Check Vercel, Pages, CI, branch rules and npm trusted publishing for the
   new name before any further release. The release guard rejects a stale SDK
   repository URL even when the numeric ID matches.
5. Verify the deployed shell installer, pinned PowerShell and launcher
   downloads, the compatibility CLI's `9l update --check`, archive checksums,
   and provenance for both old and new paths as applicable. Preserve original
   signer identities for historical attestations. Do not rewrite any tags
   or published assets. If an identity check fails, stop and investigate.
