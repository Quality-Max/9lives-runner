# Install the CLI and Playwright SDK

The published npm package is [@9l/playwright 0.12.1](https://www.npmjs.com/package/@9l/playwright).
It supplies TypeScript fixtures and the reporter. Install the Go `9l` CLI
separately; the SDK does not bundle the runner or a browser.

## SDK

From your Playwright project, with Node 24 (Node 22 minimum):

```sh
npm install --save-dev @9l/playwright@0.12.1 @playwright/test@1.66.0
npm exec playwright install chromium
```

On Linux use `npm exec -- playwright install --with-deps chromium`.
The SDK accepts `@playwright/test` `>=1.61.1 <2`. Use Playwright 1.61.1
through 1.66.0 with the 0.12.1 CLI and Chromium.
See the [compatibility matrix](compatibility.md)
and [SDK contract](sdk-bridge.md) for the version pairing and limits.
Preserve the existing project configuration and assertions.

## Version-pinned launcher

The source for `@9l/cli` is in [packages/cli](../packages/cli). A maintainer
must approve publishing it. To try the package locally against the official
CLI release, pack it from this checkout and install the tarball in a scratch
project:

```sh
npm pack ./packages/cli
# From a scratch project, using the path to the archive created above
npm install --ignore-scripts /absolute/path/to/9l-cli-0.12.1.tgz
npx -y @9l/cli@0.12.1 --version
```

The package version determines the exact GitHub release tag. The first
invocation downloads and checks the archive against that tag's `SHA256SUMS`,
checks the binary's version and commits it to the cache. Progress goes to
stderr. The npm install itself has no download hook. Node 22+ and native
`tar` are required (Windows uses its bundled `tar.exe`).

Subsequent launches check and use the cached binary without contacting
GitHub. Launching through npm offline also requires the package to be
available locally to npm. Use `npx --offline -y @9l/cli@0.12.1 …` in that case.
The binary cache defaults to `~/.cache/9lives-launcher`. Set
`NINELIVES_LAUNCHER_CACHE_DIR` to an absolute, user-controlled directory to
override it. If the launcher reports an incomplete or modified cache entry,
remove the reported entry and retry. Select upgrades by changing the package
pin in your command or [MCP configuration](mcp.md#use-an-exact-npm-launcher-version).
The launcher's cache is fixed to that pin. The standalone CLI supports `9l update`.

## Pinned shell installers

On macOS or Linux, pass a stable release tag to the existing shell installer:

```sh
curl -fsSL https://9lives.run/install.sh | NINELIVES_VERSION=v0.12.1 sh
```

The shell installer prints the PATH entry to add. If the target directory
contains a binary without a matching installer ownership digest, choose a
new directory with `NINELIVES_INSTALL_DIR`. This includes older installations
that predate the digest and binaries replaced by `9l update`.

On Windows, with PowerShell 7 from a checkout, run:

```powershell
.\install\9l.run.ps1 -Version v0.12.1
```

The Windows installer creates a versioned directory under
`%LOCALAPPDATA%\9lives-runner` by default and prints the PowerShell command
that adds it to the current PATH. Pass `-InstallDir` or set
`NINELIVES_INSTALL_DIR` to use a different absolute parent directory.
Both installers verify the release checksum and binary identity before
installing. The resulting binaries run directly from PATH without the installer.

## CLI from source

With Go 1.27.3 or newer:

```sh
go install github.com/Quality-Max/9lives-runner/cmd/9l@latest
export PATH="$(go env GOPATH)/bin:$PATH"
9l --version
```

If you have set a custom `GOBIN`, add that directory to `PATH` instead.
For an exact reviewed source revision, replace `@latest` with its commit or
published CLI version. The public Go install path has been exercised.

### CLI and SDK from this checkout

Build the CLI and pack the SDK from the runner repository:

```sh
npm ci
npm run build
mkdir -p .context/local-sdk
go build -o .context/local-sdk/9l ./cmd/9l
npm pack --workspace @9l/playwright --pack-destination .context/local-sdk
```

In your Playwright project, use the path to the tarball produced by `npm pack`:

```sh
npm install --save-dev /path/to/packed-sdk.tgz @playwright/test@1.66.0
npm exec playwright install chromium
/path/to/9lives-runner/.context/local-sdk/9l doctor --sdk
```

## Prebuilt CLI releases

The [GitHub Releases page](https://github.com/Quality-Max/9lives-runner/releases)
is the download location. CLI v0.12.1 is published for macOS, Linux and
Windows; releases before v0.2.0 have no Windows assets. Download a
specific version and the matching `SHA256SUMS` file. Go is not needed to run
these executables.

| System | Archive |
| --- | --- |
| macOS, Apple Silicon | `9l-darwin-arm64.tar.gz` |
| macOS, Intel | `9l-darwin-amd64.tar.gz` |
| Linux, x86-64 | `9l-linux-amd64.tar.gz` |
| Linux, ARM64 | `9l-linux-arm64.tar.gz` |
| Windows, x86-64 | `9l-windows-amd64.zip` |
| Windows, ARM64 | `9l-windows-arm64.zip` |

For the published `v0.12.1`, using GitHub CLI, this example installs on Apple
Silicon. Choose your archive from the table:

```sh
mkdir -p /tmp/9l-download
cd /tmp/9l-download
BUNDLE=9l-darwin-arm64
gh release download v0.12.1 --repo Quality-Max/9lives-runner --pattern "$BUNDLE.tar.gz" --pattern SHA256SUMS
grep -Ex "[0-9a-f]{64}  $BUNDLE\.tar\.gz" SHA256SUMS > selected.sha256
test "$(grep -c '' selected.sha256)" = 1
shasum -a 256 -c selected.sha256
tar -xzf "$BUNDLE.tar.gz"
mkdir -p "$HOME/.local/bin"
cp "$BUNDLE/9l" "$HOME/.local/bin/9l"
export PATH="$HOME/.local/bin:$PATH"
9l --version
```

On Linux use `sha256sum -c selected.sha256` for checksum verification. The
selection accepts exactly one line that is a lowercase SHA-256, two spaces and
the archive name, so a line with trailing content, a duplicate entry or a CRLF
line ending stops the install instead of being trimmed. Keep the
included `LICENSE` and `NOTICE`. macOS archives are not Apple notarized; the
checksums verify downloaded bytes against the release's checksum file.

### Verify build provenance

A checksum shows that the archive matches the release's `SHA256SUMS`, but
whoever can change the release can change both files. From v0.5.2, the
release workflow also attests build provenance for every archive and for
`SHA256SUMS`, signed through Sigstore. With GitHub CLI, check the archive you
downloaded before extracting it:

```sh
gh attestation verify "$BUNDLE.tar.gz" --repo Quality-Max/9lives-runner
```

The command fails unless an attestation for the archive's exact SHA-256 was
produced by a GitHub Actions workflow in `Quality-Max/9lives-runner`. To also
require the release workflow and the version's tag, add
`--signer-workflow Quality-Max/9lives-runner/.github/workflows/release.yml`
and `--source-ref refs/tags/<version>`. The same command checks a Windows ZIP
or `SHA256SUMS`. Releases up to and including v0.5.1 have no attestations,
so the command fails for them; verify those with the checksum steps above.
Without `gh`, the checksum steps remain the verification.

### Windows

Choose the Windows ZIP for your CPU, download it with that release's
`SHA256SUMS`, then verify and extract it in PowerShell. Windows assets start
with v0.2.0; this example uses v0.12.1:

```powershell
$Version = 'v0.12.1'
$Bundle = '9l-windows-amd64' # use arm64 for Windows on ARM
New-Item -ItemType Directory -Force 9l-download | Out-Null
Set-Location 9l-download
gh release download $Version --repo Quality-Max/9lives-runner --pattern "$Bundle.zip" --pattern SHA256SUMS
$Lines = @((Get-Content -Raw SHA256SUMS) -split "`n" | Where-Object { $_ -cmatch "^[0-9a-f]{64}  $([regex]::Escape("$Bundle.zip"))$" })
if ($Lines.Count -ne 1) { throw 'Missing or duplicate archive checksum' }
$Expected = ($Lines[0] -split '  ')[0]
if ((Get-FileHash "$Bundle.zip" -Algorithm SHA256).Hash -ne $Expected) { throw 'Archive checksum mismatch' }
Expand-Archive "$Bundle.zip" -DestinationPath . -Force
& ".\$Bundle\9l.exe" --version
```

From v0.5.2, also run `gh attestation verify "$Bundle.zip" --repo Quality-Max/9lives-runner`
before extracting; see [Verify build provenance](#verify-build-provenance).

Keep `LICENSE`, `NOTICE` and `THIRD-PARTY-NOTICES.txt` with the binary. Add its directory to your user
`PATH`, or invoke `9l.exe` by its full path. Install Node 24, project dependencies
and Chromium as above. Native Windows CI covers both architectures with the
workspace Playwright pin (1.66.0 in this checkout). The older Playwright
versions in the compatibility matrix run on Linux CI. Go's race detector runs
on Windows amd64; Windows arm64 runs the same Go tests without it. Provider CLI shell
integrations remain unqualified on Windows. Receipt and evidence files inherit
their directory's Windows ACLs; keep the project and receipt directory under
your user account. POSIX mode bits do not set Windows ACLs.

If Python `9lives` is also installed, it has its own `9l` command. Use an
explicit path such as `$HOME/.local/bin/9l` to select this Go runner.

## Updating the CLI

Self-update is available from 0.5.4. Existing 0.5.3 and earlier installations
need one more upgrade with the installer or a downloaded release before they
can update themselves.

```sh
9l update --check  # show the latest stable release; do not install
9l update          # show the version change and ask for approval
9l update --yes    # explicitly approve installation in a script
```

Approval defaults to no. A completed interactive text `9l run` also checks
once per day and offers installation after its test processes have stopped.
The current invocation's result and exit code stay unchanged; the next
invocation uses the installed version. Checks have a three-second budget and
use the public GitHub release marked Latest, without account credentials or
project data. Offline automatic checks stay silent. CI, JSON runs, redirected
streams, canceled/incomplete runs and MCP do not check or prompt.

Help, `9l version` and a passing `9l doctor` in a terminal end with a
one-line hint to star the repository with `9l star`. Set
`NINELIVES_NO_HINTS=1` to hide it; CI and redirected output never show it.

Set `NINELIVES_NO_UPDATE_CHECK=1` to disable automatic checks. The timestamp
and an advisory lock live in the OS user-cache directory under
`9lives-runner/update-check.json`. Explicit `9l update` bypasses this cache.
If a process is forcibly killed while holding the advisory `.lock` file,
remove that file to restore automatic checks.

Installation requires write access beside the running executable and never
elevates privileges. It verifies the six-archive checksum manifest, rejects
unsafe or incomplete archive members, executes the staged candidate's bounded
version endpoint, and then replaces the CLI. An update lock prevents two
installers from replacing it simultaneously. The on-disk runner must still
match the running version, so an older process cannot replace a newer install.
On Unix, replacement preserves the installed executable's mode bits, including
when the caller uses a restrictive umask.
Failures preserve the previous
executable or report the recovery copy if rollback itself fails. On Windows,
the running image is moved aside before replacement and may remain as
`9l.previous.exe` in the reported release directory until manually removed
after old processes exit. Notices for the new release stay in that directory;
existing unrelated `LICENSE` or `NOTICE` files are not overwritten.

Checksums check consistency with the release served by GitHub. They are not
independent signature verification; [build provenance](#verify-build-provenance)
can also be checked with GitHub CLI. Package-manager installations should be
upgraded through that manager if their installation directory is not writable.

The command updates only the Go runner. For a project using the SDK, install
its matching version separately with the npm command printed after updating;
Playwright configuration and project dependencies are not edited automatically.

### Upgrade a project

1. Run `9l --version` and `9l update --check`. If `9l driver --help` is
   available, record the platforms marked `installed` by
   `9l driver list --format json`. Older CLIs without this command need a
   first install for each desired native platform.
2. With approval, run `9l update` for a standalone installation. For a
   [pinned launcher](#version-pinned-launcher), change the pin instead.
   [Verify the selected CLI](#verify-the-selected-cli) in a new invocation.
   Check any explicit CI and MCP binary paths too.
3. In each SDK project, run the matching npm command printed by the updater
   or use the selected CLI's version below (POSIX shell with `jq`). Review
   the dependency and lockfile changes. Keep ordinary Playwright projects
   without the SDK as they are.

   ```sh
   version=$(9l version --format json | jq -er '.cliVersion') &&
     npm install --save-dev "@9l/playwright@$version" &&
     9l doctor --sdk --format json
   ```

4. Native drivers are built from the new CLI's embedded sources into a
   separate version directory. Use the same cache root and run only the
   lines for platforms you use. Starting with the updater in 0.9.0,
   successful updates suggest these commands for verified installations
   of the outgoing CLI. The updater never runs them for you.

   ```sh
   9l driver install android && 9l driver doctor android
   9l driver install ios && 9l driver doctor ios
   9l driver list --format json
   ```

   Check each selected platform's `drivers[].status` for `installed`.
   Repeat the iOS install after changing Xcode builds. See
   [driver prerequisites and cache recovery](device-protocol.md#install-and-check-drivers).
5. If you copied the [QA skill](agent-setup.md), refresh the whole
   `skills/9lives-qa/` directory from the matching release tag, preserving
   local edits. Restart any running MCP server. Run a known spec on each
   selected target and check the receipt and expected assertions. Use the
   [native agent prompts](agent-prompts.md#native-mobile-tests) for a
   repeatable check. Report anything you could not verify.

## Verify the selected CLI

After installing or upgrading, check which `9l` your shell selects. On macOS
or Linux:

```sh
type -a 9l
command -v 9l
/absolute/path/to/9l --version
/absolute/path/to/9l version --format json
/absolute/path/to/9l --help
```

Replace the absolute path with the Go runner you installed. On Windows,
use PowerShell:

```powershell
Get-Command 9l -All | Select-Object CommandType, Source
& 'C:\path\to\9l.exe' --version
& 'C:\path\to\9l.exe' version --format json
& 'C:\path\to\9l.exe' --help
```

The JSON identifies this CLI with `implementation: "go-runner"`, `cliVersion`
and `contracts.engine: "9l.engine/1"`. An older release may not offer the JSON
command; check `--version` and `--help` before upgrading it. A successful
install does not replace another executable earlier on PATH, an alias or a
shell function. Update that selection, reopen the shell if necessary, then
repeat these checks. The Python `9lives` distribution also installs `9l`.
`9l doctor`, run by its full path, reports the same mismatch: its
`executable` check warns when the `9l` first on PATH is a different file,
when no `9l` is on PATH, or when a relative PATH entry found it, and
`--paths` prints both paths. It never runs the other binary.

For SDK execution, use the [qualified CLI/SDK pair](compatibility.md).
The engine checks protocol and capabilities rather than package semver; a
mixed pair that can handshake still has no release-pair qualification.

An MCP host can inherit a different PATH from your terminal. Configure the
verified absolute binary path, restart its MCP server after an upgrade, and
[verify its server identity and tools](mcp.md#verify-the-server-your-host-launches).

## First run

From the application project, run `9l doctor` (or `9l doctor --sdk` for
SDK specs). Follow only the repairs you intend to apply, then rerun it.
The [setup diagnostics guide](setup-diagnostics.md) explains what it checks,
what remains unverified, and the no-account first scan. This command is
available from CLI v0.4.8.


Use the [local demo](../demo/README.md) without an application or model account,
or follow the [existing-project guide](run-existing-project.md) against your
approved application. Run selected SDK specs with `9l run <spec> --sdk`.
