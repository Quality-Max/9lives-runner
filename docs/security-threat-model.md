# 9lives security threat model

This model covers local CLI and stdio MCP execution, Playwright and its SDK,
web scans and inspection, healing, goal providers, and release distribution.
It protects the operator's credentials and workspace, limits unintended
application effects, and preserves the integrity and confidentiality of
execution evidence. The operator trusts the local workspace's runnable code,
dependencies, and installed tools. Treat MCP arguments, page content, model
decisions, and incoming evidence as untrusted inputs. Other processes running
as the same OS user share that user's privileges.

## Agent reporting

The standalone reporter emits selected test metadata to stdout. Relative
filenames may disclose sensitive project details. Reserve stdout for JSON,
keep redirected files private and reject malformed or absent output. The
reporter omits titles, messages and attachments. It cannot validate receipts.

`list_failures` and `get_failure` read only the last eight indexed `run_test`
results in this MCP process. They accept IDs and never resolve those IDs as
paths, reopen attachments or send network requests. Restarting clears the
index. Use a separate process per trust boundary. Anyone with access to that
process and a run ID can retrieve details even after `summary_only`. Treat
titles, paths and diagnostics as untrusted data that may contain sensitive
text or instructions. Review them before sharing with a model.

## Assets and trust boundaries

The transfer demo serves its poster, video and captions from the site itself.
The optional YouTube link opens an external site without a referrer. The
player does not embed YouTube or send viewer data to it during playback.

[`9l driver install`](device-protocol.md#install-and-check-drivers) builds
embedded sources with trusted local SDKs, Xcode and JDK tools. It runs
tools with selected environment keys and discards build output. Android
uses a temporary signing identity, with its randomly generated password
supplied over stdin. The installer removes the private build workspace
on return. A hard kill or cleanup failure can leave temporary build files
including a local keystore. Protect the cache like executable code.

The per-user `~/.9lives/drivers` cache or explicit `NINELIVES_DRIVER_DIR`
holds versioned agent builds and a manifest with the platform, CLI and
protocol versions, Xcode build where applicable, generation name and
source and artifact hashes. A manifest rename publishes each build.
Old generations stay on disk for existing readers. The SDK checks copied
bytes before use and rejects linked artifacts and invalid generation names.
Digests detect damage. Anyone who can replace both the manifest and files
can substitute code. Use a private cache and trusted tools. Explicit SDK
paths bypass cache selection and retain their original trust requirements.
Local paths appear in command reports only with `--paths`.

The [experimental XCTest driver](device-protocol.md) runs a trusted local
Xcode test plan and runner. Treat the whole build products directory as code.
The recorded SHA-256 covers the copied test plug-in only. It cannot establish
trust in the host, test plan, toolchain or another process running as the same
user. The worker edits a scratch copy of the plan to pass the bundle ID and
socket path. A single peer connects inside the engine's private socket
directory. A handshake checks the Simulator ID and bundle before any input.
An unexpected peer can block setup. Matching identities prevent accidental
cross-device use and provide no cryptographic authentication.

An [iOS template](device-protocol.md#ios-simulator-templates) is trusted
operator-managed state on the Mac. Cloning can carry credentials, data
and saved permissions across attempts. Prepare a dedicated Simulator
without private data or test apps. Keep it shut down. The SDK checks
the template's ID, name pattern, type, runtime and state before cloning.
The random destination name is recorded before cloning. The worker
checks its new ID against the inventory before it boots the copy. A
user app in the clone stops setup. The SDK keeps listings and the
source ID out of receipts. These checks cannot prove the absence of
keychain data or protect against a hostile host. The owner removes the
template when retiring the environment.

[Native batch reuse](native-batch.md) trusts all flows in one worker and
their app-owned baseline indicator. Only disposable native agent drivers
participate. The owner checks identity before reset. iOS Keychain reset is
device-wide. Never use a personal image or data. App sandbox resets do not
isolate system apps, external accounts or the worker environment. Use fresh
devices and separate jobs for those boundaries. Flow JSON files alongside
the job receipt contain bounded identifiers, status, counts, timing and
evidence references. Interrupted manifests supply only IDs and incomplete
outcomes. The example's run-scoped timing file contains phase durations and
fixed fixture codes. An explicit failure screenshot option plus retention
flags can copy screen content from either platform. The same native capture
limits and private attachment directory apply. Treat PNGs as sensitive.

The [startup measurement script](native-startup.md) runs from a source checkout
and keeps a local series in the directory given with `--out`. It creates that
directory with mode 0700 and refuses an existing one. `runs.jsonl` and one
timing file per run have mode 0600. They hold phase names, durations, build
digests, tool and OS versions, and the host's load, disk throughput, memory
pressure, device count and last wake time. The same directory holds the engine,
drivers and ordinary receipts, which can contain local paths. The script sends
none of this anywhere and never deletes it. The operator removes it.

The [Android instrumentation agent](device-protocol.md#android-instrumentation)
runs in its own package on a disposable read-only emulator. Trust the SDK,
adb server, AVD image, agent and fixture build inputs. Instrumentation has
broad UI access. The worker pins the APK digests before boot and checks
both installed files on the emulator before starting instrumentation.
The local smoke builds test artifacts with temporary signing material.
Hashes identify those bytes and do not establish publisher trust.

A [native snapshot](device-protocol.md#android-clean-snapshots) is a trusted,
operator-managed copy of guest memory and storage. Use a dedicated fresh
AVD with no private data. Never upload it as a build artifact or share it
between trust domains. The driver resumes read-only, checks the guest
boot against the supplied digest, and rejects an existing app or agent.
The boot check detects a different boot. It cannot authenticate the disk,
distinguish snapshots taken during the same boot, or detect all residual
state. Only the local worker reads the boot ID and package inventory.
The operator owns snapshot retention and removal.

The worker selects its emulator by console handshake. A unique adb reverse
route connects an abstract device socket to a private per-attempt Unix
socket. The agent echoes a session identifier and the expected package
before any UI request. The worker removes the route after the handshake
and discards the emulator on teardown. The identifiers prevent mix-ups.
They do not authenticate a peer against a compromised host or emulator.
The agent requests no Internet permission. With `requireHostGateway`
the worker runs a bounded ICMP check through adb on the owned emulator
before launch. The only destination is the emulator host alias
`10.0.2.2`. No app data is sent and the command discards ping output. It reads the active app's
accessibility tree locally and checks package ownership on every lookup.
The SDK keeps tree contents, adb output and instrumentation logs out of
receipts. Startup diagnostics persist only phase names from the SDK and Go
allowlists. Local exceptions, install error codes and device identifiers
cannot become phase names. System logs and diagnostics can still contain app data.

The [apksim target](apksim.md) has no virtual machine. The app under test
runs as a process of the operator's own account and can read that account's
files and use its network. Run trusted APKs only. The simulator and app get
a minimal environment without the worker's variables. A private home
directory holds app data and logs and is removed with the attempt. It
limits leftovers and does not confine the app. The simulator's adb port
listens on loopback without authentication, so other local processes can
reach it during a run. The worker reads the installed files from its own
directory and checks both digests before it starts the app. The agent copy
is signed with a key generated for the attempt and deleted after signing.
It runs in the app's process, so a hostile app can forge its answers. The
driver uses an installed Android CLI and never downloads the simulator.

The engine uses a private socket directory under `/tmp` if the normal path
is too long or contains characters unsafe to pass through `adb shell`.
The agent accepts only the expected socket path format, without relative
components. For the `hang` smoke, the fixture records the run, job and
attempt IDs of a passed `open` in a private file under `.context/`. The
engine still discards the interrupted stream and reports an incomplete run.

`emulatorRoot: true` gives every adb client with access to the disposable
emulator a root shell until teardown. Use an isolated adb server and a
trusted, debuggable AVD. The worker verifies that the guest boot ID remains
the same across the restart and checks the shell UID before installing
either APK. Physical devices cannot opt in.

An explicit `screenElements` call returns a bounded projection to the local
worker. It skips editable fields and their children. Labels, identifiers and
browser URLs can still contain private data. Keep them out of attachments,
logs and error messages. These commands do not run during failure probes.
Coordinate gestures may strike an overlay or a moving target. Choose them
only when the test can check the resulting state.

Explicit Android notification commands inspect the permission controller
or System UI. A matching title or permission prompt does not authenticate
the sending or requesting app. Run only trusted software on a fresh emulator.
The Android browser command reads a displayed URL in a package named by
the test. The iOS browser commands inspect or focus Safari's URL field on
the disposable Simulator. Test navigation may contact external services.
Point test links at an isolated fixture.

Only an explicit iOS `answerAlert` request may search SpringBoard for an
alert or sheet. The command can grant a Simulator permission. The caller
must trust the test and the app to present the expected dialog. A matching
button label alone does not authenticate the requesting app or permission.
The separate, opt-in `declineSavePassword` action stays in the foreground
app and checks an English password sheet title and both button labels.
It can only tap **Not Now**. The app can imitate that sheet, so the caller
must trust the app and choose when to invoke the action. No background
handler answers prompts.

The source-checkout [`save-password` smoke](ios-driver.md#the-save-password-sheet)
runs only by name. Its fixture carries an Associated Domains entitlement
for `ninelives-fixture.invalid` and a made-up application identifier, under
an ad hoc signature without a team, identity or profile. That proves nothing
about who built an app or owns a domain. iOS on the Simulator may try to look
the domain up. The `.invalid` name is reserved and developer mode requests a
direct lookup instead of Apple's service, but the smoke neither blocks nor
observes that traffic. The Mac's DNS resolver can see the name, and one that
answers for unknown names can direct the request to a host of its choice. The
smoke puts no credential or user data in the name. It types a synthetic
account into a new Simulator, refuses a template and only ever declines the
offer. The Simulator is deleted afterwards; a hard kill can leave it behind
until cleanup. Screenshots, traces and video are off. After every outcome the
script deletes the case's evidence and fails if it finds the typed values,
the sheet's text or an image. That search covers plain text and common image
files, not every encoding, and does not run if the script itself is killed.

The socket carries identifiers, field input, explicit accessibility labels and
assertion text in memory. A button label can authorize a tap only through
a declared alias and a unique button in the target app. A separate exact
text alias allows a tap on a unique matching element in the app, including
non-buttons. The caller must trust that element's label and role. Substring
matches allow visibility checks only. The diagnostic
label probe cannot authorize input. Use opaque aliases as a failed step
may record the alias.
Requests are bounded, sequenced and expire. The worker discards process
output and records only runtime metadata and closed failure categories.
The tree stays in XCTest. Xcode can still write test activity and UI data
under derived data while running. The driver keeps it in attempt scratch
and removes it at teardown. An interrupted cleanup can leave files behind,
and system diagnostics are outside the worker's control. Use synthetic data.

| Boundary | Assets and authority |
| --- | --- |
| MCP client → Go `9l mcp` | Tool requests can cause test execution, application traffic and workspace writes. Server startup establishes the workspace, receipt directories, `--pass-env` and `--allow-env` names, the execution approval mode, and any SDK origin policy. The operator can lift test-tool path confinement through `NINELIVES_MCP_UNRESTRICTED`. Browser-tool file inputs and repro output keep their workspace boundary. Stdio protocol output is separate from diagnostics. [MCP boundaries](mcp.md#boundaries) |
| Go → test process | Playwright specs, configs, imports and dependencies execute as the local user with filesystem and network access. Go constructs an environment from runtime keys and explicitly named application variables. Values reach the test process and the `passEnv` report lists names. Go owns process lifetime using Unix process ownership tracking or Windows Job Objects. [Environment test](../internal/runner/followup_test.go), [Windows ownership test](../internal/runner/process_windows_test.go) |
| Go → embedded Node browser helper → project Playwright and Chromium | Go sends a bounded exchange over stdio and supplies a selected runtime environment. The helper loads project Playwright. Web checks use connection-time destination enforcement. Consented workspace storage-state files give the temporary browser context authenticated cookies and storage. Scan and inspect results may expose private account data. Page checks keep the browser profile in private scratch that is removed after the process tree stops. [Helper implementation](../internal/browsercheck/browsercheck.go), [Page scan guide](scan.md) |
| SDK worker ↔ Go goal listener | Typed requests carry run, job and attempt identity through a private local socket or a user-restricted Windows pipe. The browser worker holds goal parameter values and browser handles. Go owns stop policy, decision validation and budgets. [Goal ownership and transport](goals.md#ownership-and-transport) |
| Go → provider API or installed provider CLI | Tier 2 and goal providers receive task context. HTTP credentials stay in Go's provider transport. Agent CLIs use their own login and run with a selected environment. The provider endpoint, CLI binary, its login state, and any provider-side retention are part of the trust decision. [Tier 2 providers](native-tier2.md), [Goal CLI providers](goals.md#agent-cli-providers) |
| Go `9l mcp` → hosted QualityMax MCP | Off unless the operator starts the server with `--hosted-qualitymax`. Go then holds `QUALITYMAX_API_KEY` in memory and sends it, with MCP messages and the arguments an agent wrote, only to `https://app.qualitymax.io/api/mcp/`. The key carries the authority of its account. The service, its retention and any proxy named in Go's standard proxy variables are part of the trust decision. No local tool uses this path and nothing is persisted locally. [Hosted tools](mcp.md#hosted-qualitymax-tools) |
| Healing and repro → workspace | The input spec and its assertions are integrity assets. Healing can save a verified sibling `.healed` candidate or explicitly apply it to the source. Repro generation writes a template within the workspace, by default into the `testDir` it reads from the Playwright config as text without executing it. That read covers the config and the `package.json` files on the way to the `testDir`, at most 256 KiB each, and refuses symbolic links before opening. The value then gets the same containment and symlink checks as a requested path. A spec holds the caller's page `url` as given, but no credentials, query or fragment from a finding, and its failure output counts console messages without their text. Reviewing code before execution remains the operator's responsibility. [Healing review](healing-review.md), [Repro writer](../internal/repro/repro.go) |
| Scenario file → `9l faults` → application | A scenario file chooses the page path, clicks and typed values that act on the application named on the command line, and the requests that get a synthetic answer. The origin and the loopback consent are command-line arguments; the file cannot set them. Faults are applied only to requests the page-check network policy already permitted, so an `origin` in the file grants no access. The operator reviews the file as they would a test. [Faults](faults.md) |
| Local evidence → shared CI artifacts | Receipts, logs, attachments, scratch, the optional `--junit` and `--view` report files, and the `--json`, `--junit` and `--sarif` files of `9l scan` can contain test or account data. The runner controls its own evidence, including SDK protocol output. Playwright and CI control their own artifact collection, access and retention. Treat opt-in artifacts and diagnostic text as sensitive before sharing. [SDK privacy and artifacts](sdk-bridge.md#privacy-and-artifacts) |
| Any `9l` command, `9l mcp` or a wrapped command → local meter ledger | With `NINELIVES_METER` or `9l meter run` and `9l meter mcp`, the experimental [token meter](meter.md) counts the command line, standard output and error, MCP instructions, tool definitions, call arguments and result text as they pass, in memory, and appends one record per exchange to a ledger file the operator names. A record holds byte and estimated token counts, the label, the executable's base name, a `9l` subcommand or operator-given operation name, the MCP tool name, exit code, error flag, time and duration. It never holds arguments, output, results, paths or environment values, and names that are not short identifiers are stored as `other`. The wrappers relay a command's streams and exit code unchanged and start it with the caller's environment. The meter opens no connection. |
| Pilot participant → maintainer's local adoption scorecard | A maintainer records consented answers by hand in a private JSON file: an alias, elapsed days, fixed words and counts. A separate contact list links aliases to people. A source-checkout script reads the scorecard and prints aggregate counts. It writes no file and opens no connection, and 9lives does not collect these fields. [Adoption scorecard](adoption-scorecard.md) |
| Local run state → browser dashboard | The optional dashboard serves working and saved run summaries over IPv4 loopback while the command runs. A new random address path grants read access for each session. The process opens no outbound connections and exposes only the index, run detail pages and, as downloads, the attachment copies a receipt lists as kept and whose size and SHA-256 still match the receipt. [Local dashboard](cli.md#local-dashboard) |
| Release sources and build jobs → GitHub Releases, npm, Go module consumers | GitHub distributes CLI archives, checksums and workflow attestations. npm distributes the SDK through trusted publishing. `go install` builds from a Go module version using the Go toolchain's module trust settings. These paths have distinct verification; the CLI archive attestation applies to the GitHub archive. [Release workflow](../.github/workflows/release.yml), [Install and verification](install.md) |
| npm launcher → GitHub Releases and the local binary cache | The `@9l/cli` launcher, not published to npm yet, runs with the user's permissions and passes its environment to `9l`. On first launch it downloads `SHA256SUMS` and one archive for its own version over HTTPS, follows redirects only to GitHub hosts, and commits the binary to the cache after the checksum, archive members and reported version match. Later launches compare the binary with the digest stored beside it. That detects damage, not a writer who can change both files. The launcher does not check the archive's attestation, so it trusts the GitHub release for both files. [Launcher tests](../packages/cli/test/launch.test.cjs), [Launcher guide](install.md#version-pinned-launcher) |
| Registry state check → npm registry and MCP Registry | A maintainer can run `node scripts/mcp-registry.cjs --state`. It sends anonymous GET requests that name the public package, server and version to `registry.npmjs.org` and `registry.modelcontextprotocol.io`, refuses redirects, and bounds each answer to 1 MiB and 30 seconds. An unreadable answer is an error, never "not published". It holds no credential and publishes nothing. No workflow runs it, and the `9l` CLI and MCP server never contact the MCP Registry. [Registry tests](../scripts/mcp-registry.test.cjs), [Registry entry](releases.md#mcp-registry-entry) |
| Scheduled repository checks → npm registry, Go vulnerability database, GitHub code scanning | Hosted runners send the public lockfiles' package names and versions to `registry.npmjs.org` and fetch advisories from `vuln.go.dev`. CodeQL stores its results in this repository's code scanning. Another job installs and runs the newest published Playwright, SDK and CLI. None reads a secret, and only CodeQL's token has a write scope, `security-events`. The `9l` CLI and SDK contact none of these for the checks. [Workflow policy tests](../internal/workflowpolicy/workflows_test.go), [Repository canaries](repository-canaries.md) |

## Abuse cases and residual risks

Each evidence link names the observable behavior covered. Residuals describe
the limits an operator must account for at that boundary.

| Abuse case | Control and regression evidence | Residual risk |
| --- | --- | --- |
| MCP or repro paths reach outside the workspace | MCP confines test and explicit target configuration paths by default and checks assessment imports. Test paths, repro generation and the browser tools' file arguments follow links, including Windows junctions, before the check, and refuse Windows network paths before a lookup. Repro directories and files are created through an open workspace root. [Browser path test](../cmd/9l/browser_test.go), [MCP path and imports tests](../cmd/9l/mcp_test.go#L181), [Repro refusal test](../internal/repro/repro_test.go#L68) | Path checks govern tool entry points. On Windows, the check on imports of an assessed spec does not follow junctions. Executed code has local-user access. The unrestricted startup setting extends test-tool paths. |
| A caller executes or heals a spec without human review | Operators can require MCP form consent before launch. The approval digest binds the resolved launch plans, including the effective adapter, explicit SDK target, configuration file, configured SDK origin policy, and private frozen environment values. Refusal or prelaunch drift prevents the affected launch. With the startup flag `--approval-reuse=inputs`, an accepted form also covers later launches with an equal digest. Each call captures and rechecks its inputs, changed inputs, commit comparisons and healing candidates ask again, and receipts mark the reuse with the original approval time. Tool arguments and repository settings cannot enable it. Accepted digests stay in process memory and end with the server. Revision confirmation disables checkout hooks and configured Git filters during preparation. [Target validation and consent tests](../cmd/9l/mcp_target_test.go), [Approval regression tests](../cmd/9l/mcp_approval_test.go), [Git preparation regression tests](../internal/confirm/git_test.go), [Loopback Chromium qualification](../scripts/origins-smoke.cjs) | Legacy startup allows unprompted execution for client compatibility. Explicit unattended startup also authorizes execution without prompts. With approval reuse, inputs outside the digest, such as aliased or computed imports, data files and installed package contents, can change between runs without another form; the form says so. An approval has no expiry before the server stops. The client presents consent, and executed project code has the user's permissions. |
| A worker accidentally inherits unrelated caller credentials | Runner tests assert runtime keys and explicitly named values are forwarded. CLI and MCP tests assert `passEnv` name reporting. [Runner forwarding tests](../internal/runner/followup_test.go#L217), [MCP name-reporting tests](../cmd/9l/passenv_test.go#L131) | Only operator-allowed names can be overridden per MCP call. Each resolved snapshot is private to the call. [Override tests](../cmd/9l/mcp_env_test.go#L10) A forwarded value is available to the test and anything it launches. Hostile same-user code can access other local credential sources. |
| A repository's committed settings ask for the caller's credentials | `.9lives/config.json` can only add environment variable names to `--pass-env`, never values, and name target projects of the Playwright configuration for `run` and `plan` (`run.targets`, never a device, URL or command), and is a closed, bounded schema that executes nothing; an invalid file stops the command. The names it adds go through the same forwarding, reporting and service-credential withholding as names on the command line, and `diagnose` and `heal` still refuse to forward the Jev credential. Each run records the file's path and SHA-256, and MCP approval digests bind the resulting names. [Project settings tests](../cmd/9l/project_settings_test.go) | Running a cloned repository's tests forwards whatever its file names that is set in the caller's environment, without a flag on the command line; the result lists those names only afterwards. The same tests run as the local user and can read local credential files directly, so review a repository's settings and specs before running them. |
| A cancellation leaves owned processes running | MCP cancellation reaches the run. Windows tests verify Job Object ownership, and Unix tests exercise bounded process ownership and output drain. [MCP cancellation test](../cmd/9l/mcp_test.go#L356), [Windows process tree test](../internal/runner/process_windows_test.go#L85), [Unix cancellation test](../internal/runner/process_unix_test.go#L175) | Cleanup applies to processes the runner owns or tracks. Effects already committed by the application remain. |
| A web scan follows DNS changes or redirects to a disallowed address | Node requests and the local Chromium proxy validate the address used for the connection. Each redirect is checked and explicit loopback consent is scoped to the approved origin. [Connect-time and proxy tests](../packages/browser-checks/test/network-pinning.test.cjs), [Chromium redirect tests](../packages/browser-checks/test/browser/redirect-policy.test.cjs), [closed #108](https://github.com/Quality-Max/9lives-runner/issues/108) | Public destinations and the consented loopback origin can still have side effects. Connect-time tests exercise Node and the proxy directly, and Chromium tests cover navigation redirects. Browser-level WebSocket coverage remains a test gap. |
| A link check changes data or signs a user out | With a stored session, both CLI and MCP require the caller to name `links` before checking links. Otherwise the scan reports them as untested. [Session link consent test](../cmd/9l/scan_session_links_test.go) | An explicitly requested check can follow a neutral URL or a redirect that changes the signed-in account. Use a disposable session. |
| An authenticated check discloses storage state or private account data | Loading state requires explicit acknowledgment and a confined path. `9l scan` refuses a report path that names the state file, also through symbolic or hard links and directories that do not exist yet, before it writes anything or starts a browser. New scan and inspection reports have mode 0600. A scan result says only that a state was provided, not that it signed in. [Storage-state path tests](../cmd/9l/scan_safety_test.go). Tests exercise argument refusal, authenticated inspection and bounded link behavior. [MCP input test](../cmd/9l/browser_test.go#L36), [Authenticated inspection test](../packages/browser-checks/test/browser/authenticated-inspect.test.cjs), [Authenticated link tests](../packages/browser-checks/test/browser/authenticated-links.test.cjs) | The state file remains a credential. The path check runs once at the start, so a link changed during the scan is not noticed, and `9l inspect --out` has no such check. `--out` keeps the mode of an existing file. Reports can include private page-derived data. Scan findings omit the query, fragment and userinfo of absolute URLs, also in console messages and page errors, and ids are made without them. Other URL paths and text the page logs are kept, with pattern-based redaction only. [Request correlation tests](../packages/browser-checks/test/browser/request-correlation.test.cjs). Skipping links with mutation-like names is heuristic, and ordinary navigation can have effects. |
| A fault scenario reaches a refused destination, passes without evidence, or its outputs disclose typed values | Policy runs before interception, and a blocked request is not a match. A verdict needs an injected request and determined expectations. Evidence from the helper must be complete and closed, and its request samples must fit the declared origin, method, path and counts; anything else is INCOMPLETE without repeating it. Reports omit filled and expected values and URL queries. `--repro` writes those values to a new spec inside the working directory and never replaces a file; `--out` and `--junit` files have mode 0600 and may not name the scenario file. [Injection tests](../packages/browser-checks/test/browser/fault-scenario.test.cjs), [Command tests](../cmd/9l/faults_test.go) | Steps and unfaulted requests change real application data. Names, targets and URL paths appear in reports. A reproduction spec holds whatever the scenario typed. |
| A scanned page injects markup into a CI summary or report, or a report hides what was not checked | Page text is escaped in the Markdown report and encoded in JSON, JUnit and SARIF, without control characters; JUnit and SARIF text is also bounded and redacted again. Every report is rendered from one result that must have the published shape, and the tests compare verdict, checks, findings and movement across formats. Report paths are checked before a browser starts, only a JSON result may replace the baseline, and an incomplete scan never does. Reasons and limits come from a fixed list; any other text from the browser helper is replaced in every format. [Report tests](../cmd/9l/scan_report_test.go), [Path and wording tests](../cmd/9l/scan_safety_test.go), [Markdown tests](../packages/browser-checks/test/scan-checks.test.cjs) | The files keep page text, URL paths and selectors, and redaction is pattern-based. They are written where the caller names them, with mode 0600, and `9l` never deletes them. A step summary or an uploaded report has the readers and retention of the CI service. |
| A scan baseline from another application, page or session makes a regression look fixed, or its comparison record discloses a secret | Go matches a versioned context before findings and withholds the comparison when it differs or is missing. The page an address led to is part of that match, so a sign-in page that answers 200 is not compared with the page behind it. A baseline without a context can establish a new finding, never a fixed one, and an incomplete comparison does not replace the baseline file. Only addresses the caller maps share an identity, and path case is kept. The record holds no storage-state path, mapped address, query, fragment or path-parameter value, and reasons do not name the page an address led to; labels have a closed form. Instance keys drop queries and recognized credentials before hashing. [Comparison tests](../cmd/9l/scan_comparison_test.go), [Measured page tests](../cmd/9l/scan_document_test.go), [Identity tests](../packages/browser-checks/test/identity.test.cjs) | The caller asserts that two addresses serve one application and which label a session has. A baseline file is unsigned, so anyone who can write it can change the result. URL paths are recorded, also of the page an address led to. A sign-in form shown at the requested address itself, without a change of address, is not noticed. |
| Accepted findings are widened silently, leak page data, or are read or written outside the project | Only `9l baseline` writes `.9lives/memory/baselines/`, from a result file the operator names. An `INCOMPLETE` or `FAIL` result is never accepted, a new, more severe or expired finding needs `--accept-new`, and debt needs a reason and a date within 365 days. Expired debt counts as new. MCP offers the files as read-only resources by key and has no tool that writes them. A file holds instances, ids, rules, severities, the scan context, labels and reasons, and no message, query or selector; recognized credentials in a route or reason are refused. Directories and files that are links are refused, access stays below the working directory, files have mode 0600, and a write is atomic, under a lock, and removes its temporary file. Malformed, foreign or unsupported files are refused, and one with other comparison rules is `INCOMPLETE`. [File and store tests](../internal/acceptedbaseline/baseline_test.go), [Command, expiry and MCP tests](../cmd/9l/baseline_test.go) | Files and scan results are not signed: anyone who can change them, including an agent with shell access, can change what is accepted. Review commits to them. Routes, labels, reasons and the address of another page a redirect led to can name private things, and an unrecognized secret in a path is stored. Expiry follows the machine's clock. Instances and ids are truncated digests, so guessable wording can be confirmed. A killed 9l can leave a lock directory, which the next command names. |
| Foreign evidence or an unsafe decision steers a goal | The listener scope and attempt identity scope requests to the owning attempt. Go validates typed decisions, preserves raw stop signals, and stops when an issued action has unknown effect. [Goal validation tests](../internal/goals/engine_test.go#L49), [Raw policy test](../internal/goals/engine_test.go#L294), [Windows pipe test](../internal/goals/transport_windows_test.go#L21) | Page text and provider output can steer choices among admissible actions; a typed action can have an application effect the policy cannot infer. Same-user test code retains its ordinary access. |
| Untrusted page text asks a provider to read local data | Codex runs in empty scratch with user configuration and rules ignored, MCP servers cleared and local tools, apps, hooks, subagents and web search disabled. Goal decisions reject unexpected tool items and keep their reported usage. [CLI checks](../internal/healing/tier2/decision_cli_test.go) | The installed CLI, login and managed policy are trusted. A built-in interaction such as `message_user` may still be available. |
| A provider response leaks diagnostics or escapes request boundaries | The tested HTTP transport rejects redirects, bounds response bytes and omits error bodies. CLI adapter tests cover prompt delivery on stdin and bounded, sanitized diagnostics. [HTTP transport tests](../internal/providerhttp/http_test.go), [CLI provider tests](../internal/healing/tier2/provider_test.go#L54) | Providers see the context intentionally sent to them and can retain it. Sanitization covers known forms. Installed CLI behavior and provider-side retention depend on the chosen provider. |
| Hosted mode is on by accident, exposes its key, or contacts another host | Only the startup flag enables it; a key alone, tool arguments and repository settings cannot. The address is a constant, redirects are refused, and startup and discovery send nothing. The variable is removed from the process environment before any child starts, and forwarding it by name is a usage error. The key is redacted from decoded responses, also when escaped or, for a key of digits only, sent as a number. Tests run the server behind a counting local proxy with the mode off and on, and search standard output, standard error, a crash dump, the worker environment and every saved file for a canary. [Server tests](../cmd/9l/mcp_hosted_test.go), [Client tests](../internal/hostedmcp/client_test.go) | An encoded or partial copy of the key in a response is not recognized. On Linux, same-user processes, including test code, can read the server's initial environment through `/proc`. A trusted proxy or an added root certificate can observe traffic as for any HTTPS client. No test contacts the real service. |
| An agent sends private data to the hosted service or acts on hosted text | Hosted tools are separate, and their names and descriptions say what leaves the machine. With `--execution-approval=elicit` each hosted call needs its own form, which shows the destination, tool and arguments and is never reused. Requests, responses, nesting and time are bounded. A call message with repeated or case-aliased members is refused before consent, and a response with repeated, aliased, conflicting or wrongly typed protocol fields is an error, so it cannot hide a failure. Nothing is retried, and an error says when the hosted tool may have run. Results are labeled as hosted, and no receipt is written for them. [Consent and result tests](../cmd/9l/mcp_hosted_test.go), [Response validation tests](../internal/hostedmcp/json_test.go) | In legacy and unattended modes an agent can send whatever it can read, and one tool covers hosted reads and writes, so a client that allows it by name allows both. A form shows only the first 4 KiB of longer arguments and says so. Hosted text can carry instructions to the agent. Cancellation does not stop work the service has started. |
| Missing, foreign or malformed SDK evidence produces a passing receipt | The protocol validates attempt identity, stream structure and required outcomes. [Attempt binding and rejection tests](../internal/adapters/playwrightsdk/protocol_test.go#L47) | This evidence depends on trusted runner, reporter, and project code. A passing assertion or a completed goal alone cannot establish independently verified application state. |
| Published artifacts contain private diagnostics or attachment bodies | Copying ordinary attachment bodies into receipts is opt-in. SDK protocol output is validated before persistence. Generic output strips recognized credentials and terminal escapes. [Attachment retention tests](../internal/runner/attachments_test.go), [Persisted output redaction test](../internal/runner/fake_adapter_test.go#L320), [SDK stream persistence test](../internal/runner/sdk_redaction_test.go#L19), [Terminal sanitization tests](../internal/runner/terminal_test.go) | Redaction is best effort. Opted-in failure details and retained files can contain private material. Playwright-owned outputs and external artifact upload rules are outside the receipt policy. |
| A run page built from saved files runs markup, loads a remote resource or shows an unfinished run as passed | `--view` draws the page from the saved result, plan, identity-checked progress events and bounded attempt receipts beneath the run directory. The final result supplies the verdict. The renderer escapes and redacts text and bounds report construction and output. Generated links point to fragments within the static page. A content security policy blocks scripts and remote resources, and the file is written with mode 0600. [Page tests](../internal/report/view/view_test.go), [CLI tests](../cmd/9l/view_test.go) | The page holds test titles, failure messages and local paths, like the receipts it is drawn from. Redaction is pattern-based. Sharing the file is the operator's decision. |
| A native failure probe acts on the app, reads another app, or keeps what it read | After a failed operation the iOS and Android drivers send status calls, element lookups and one tree snapshot whose body is cancelled unread; they send no action. They also read the state of the app's own process: on Android the state letter of the package's `/proc/<pid>/stat` through `adb shell`; on an owned iOS Simulator the launchd job of the bundle identifier, the process state from `ps`, and one second of the host's `sample` of that process, written to a file in the driver's private directory, read for sample counts on the main thread and removed. Only with `appTree: 'flutter'` a driver also reads the app's semantics dump from the app's own Dart VM service over loopback. The service address comes from the device log of the app's own process (iOS: an owned Simulator; Android: `logcat --pid` of the running app, reached through an `adb forward` removed after the read, including on cancellation). The dump is searched in memory for one identifier and dropped. The record that leaves the worker holds closed tokens only, validated by the reporter and again by Go. [Driver probe tests](../packages/playwright/test/layer-probe.test.cjs), [Engine record tests](../internal/adapters/playwrightsdk/layer_test.go), [Which layer failed](targets.md#which-layer-failed) | A Dart VM service exists in debug and profile builds only and gives whoever holds its address control of that app; the driver sends it two fixed read requests. The logged address includes the service's authentication code: it is parsed in memory and never written, but it is in the device log for any local reader. On Android the forwarded host port is open to other local processes during the read. Teardown waits for bounded removal and retries failed removal on an attached phone only if the device and both ports still match. A force-killed worker or unavailable ADB server can leave the forward in place. Lookup answers now carry element types and rectangles into the worker's memory. A sample holds the app's function names and binary paths and is on disk, in a directory only the driver's user can read, for the moment between its writing and its removal; a worker killed in that moment leaves it there until the directory is removed. Sampling pauses the app's threads for an instant at each sample. The classification is the driver's account, not independent evidence. |
| A startup series hides a failure, counts a contradictory run or prints injected text | A run passes only with one validated receipt, attempt 1, one test and one assertion, consistent status fields and matching build digests. Any other run is still recorded. Records and timing files have closed fields, typed values and consistent times. The summary reads bounded regular files, prints allowlisted fields only and exits with 1 after a malformed or repeated record. [Startup record tests](../scripts/native-startup.test.cjs) | The series is unsigned: anyone who can write it can forge a valid record, so it is not evidence like a receipt. Wake time and load hint at host activity. A path passed to `--out` outside `.context/` can be committed or shared by mistake. |
| An adoption scorecard or its summary identifies a participant, or presents invented numbers as adoption | The schema is closed: aliases have a fixed form, reasons are fixed words and there is no free text. Rows without consent are refused. The summary omits aliases, and errors never repeat a value or an unknown field name. Demonstration data is marked at the top and bottom, and a pilot of fewer than five projects, a draft limit, is marked as not publishable. Input is read up to a fixed size from one opened regular file. [Scorecard tests](../scripts/adoption-scorecard.test.cjs) | Consent, access control and deletion are manual; the retention periods are a draft for maintainer approval, and the script cannot check that withdrawn data was deleted. Small counts, or the difference between two summaries, can identify a project to someone who knows the cohort. Answers are self-reported, and anyone who can edit the file can change them or its `kind`. |
| The token meter stores what it counted, overwrites another file, or changes what a command returns | The ledger is created with mode 0600 in a directory with mode 0700 and is appended to only when its path is a regular file; a directory, link or device is refused. Records are built from counters and closed or pattern-checked names. Reading skips any line with another schema or estimator, an unsafe name or impossible counts before it reaches the terminal. A failed ledger write prints one line and leaves the exit code alone. [Ledger tests](../internal/meter/ledger_test.go), [session tests](../internal/meter/mcp_test.go), [relay and count-only tests](../cmd/9l/meter_test.go) | The ledger shows which tools and `9l` subcommands were used, when, for how long and how much text moved, which can hint at activity. `9l meter run` and `9l meter mcp` execute the command the operator names with the operator's permissions and full environment, like running it directly; they add no confinement, approval or redaction. The link check and the append are separate steps, so another process running as the same user can swap the path between them. Counts are estimates and can be forged by anyone who can write the ledger; they are not evidence. |
| A candidate changes test intent or writes after failed verification | Tier 1 refuses unsupported edits including assertion edits; the verification gate refuses to save failed candidates. [Tier 1 refusal tests](../internal/healing/healing_test.go#L29), [Healing verification tests](../internal/healing/tier2/verification_regression_test.go#L13) | Passing a candidate run can miss a semantic change or depend on test data. Review the diff and use isolated targets because verification executes the tests. |
| A killed process leaves sensitive scratch or cleanup deletes unrelated files | Bounded macOS/Linux recovery checks leases, identity, path and symlinks. Eligible incomplete runs get an interrupted record. [Scratch ownership tests](../internal/reclaim/scratch_test.go), [Receipt recovery tests](../internal/runner/recovery_test.go), [closed #47](https://github.com/Quality-Max/9lives-runner/issues/47) | A later eligible sweep is required. Windows, unsafe or untracked paths, Playwright output and retained receipts are outside automatic reclamation. [Interrupted runs](cli.md#interrupted-runs) |
| Release bytes are corrupted or substituted | The release job attests archives and checksum manifest and verifies published bytes and workflow provenance. Local updater tests enforce checksums, archive structure and binary identity. [Release workflow](../.github/workflows/release.yml#L102), [Updater tests](../internal/selfupdate/update_test.go#L217), [closed #112](https://github.com/Quality-Max/9lives-runner/issues/112) | Checksum-only install and self-update rely on GitHub serving authentic release assets. Provenance verification is a separate consumer step for attested archives. A compromised trusted build can still produce attested bytes. [Verify build provenance](install.md#verify-build-provenance) |

## Local dashboard

The dashboard checks the HTTP host and session path, accepts GET and
HEAD, and sets no-cache, no-referrer and no-framing policies. It uses
root-confined, size-limited reads of run state and displays references to
logs as text. It checks the identities of the run and its receipts, and
displays live events as progress. A failed test's attachment is served
only when that attempt's receipt lists it as kept: the file name must be
the one 9l gave the copy in the attempt's own attachments directory, the
file must be a regular file opened inside the receipt directory, not a
symlink, and its size and SHA-256 must match the receipt. It is sent as
`application/octet-stream` with `Content-Disposition: attachment`,
`nosniff` and a sandboxing content security policy, so the browser
downloads it and never renders or runs it. Kept attachments can hold page
content such as traces and screenshots; `--keep-attachments` remains
opt-in. The session URL can remain in browser history and terminal
scrollback. Anyone who can reach the listener and has that URL can see the
reports and download the kept attachments while the dashboard runs.
[Dashboard tests](../cmd/9l/dashboard_test.go)

## Application environment contract

The [application-environment contract](app-environments.md) is a library, its
schemas and a test kit. `9l env inspect` drafts or checks a recipe and starts
no process. The other experimental `9l env` commands are the
[local provider](app-environments.md#run-it-locally), the only one so far.
There is no MCP tool: an agent can use them only through a shell its operator
gave it. The local provider adds:

- **Processes.** Git listings, the Docker CLI and the approved smoke. The
  Docker CLI gets `PATH`, a private configuration directory and a local Unix
  socket. It does not get registry credentials, proxies or other variables.
- **Persistence.** Approvals, preparations, lifecycle records, recipes and
  smoke results without test titles or worker diagnostics, as mode 0600 files in a private
  directory outside the checkout. Secret values are not stored there.
- **Destinations.** Registries of the pinned images, contacted by the daemon
  during `prepare`. This includes Docker's official BusyBox image, pinned in
  the source, which `start` fetches again if it was deleted.
- **Credential source.** The environment variables a recipe's secrets name,
  read at `start`.

Recipes, Compose files, Dockerfiles and stored records are untrusted input.
An approved recipe is executable input: its build, services and smoke spec
run repository code.

| Abuse case | Control and regression evidence | Residual risk |
| --- | --- | --- |
| Repository content or configuration injects behavior into preparation | Documents are bounded, closed and decoded strictly. Commands are argument lists and `$` is rejected everywhere, so nothing is left to expand. A capture runs no hook, filter, file-system monitor or package script. [Recipe cases](../testdata/app-environment/recipe-cases.json), [Capture tests](../internal/appenv/capture_test.go) | An approved command can still start a shell inside its container. Review the Dockerfile and commands as code. |
| A Compose file includes, extends or interpolates something the reviewer did not see | A Compose file is never executed. The subset check rejects includes, `extends`, `env_file`, valueless variables, `$`, bind mounts, volume driver options, host namespaces and unlisted members. [Compose cases](../testdata/app-environment/compose-cases.json) | The check takes JSON. The inspection's YAML reader refuses anchors, aliases, merge keys, duplicate keys and tags first. [YAML tests](../internal/appenv/inspect_test.go). Any other reader must do the same. |
| A symlink or path leads outside the build context | Paths must be clean and relative. Links, submodules and embedded repositories in a context are refused, and files are read below an opened root without following links. [Capture tests](../internal/appenv/capture_test.go) | A same-user process can change files after the capture. A provider must send the bytes it hashed, not the directory. |
| An approval is reused for other source, artifacts, provider or tenant | The approval digest covers engine, platform, commit, recipe, contexts, lockfiles, fixtures, smoke inputs, images and uncommitted files. Target and expiry are checked again at build and start. Artifacts are bound to that approval. [Approval tests](../internal/appenv/approval_test.go) | Records are not signed. Whoever can write the store can forge one, so a hosted service must authenticate reviewers and keep approvals outside the repository. An approval in a repository authorizes nothing. |
| A tag resolves to another image after approval | Service images, Dockerfile bases, `COPY --from` images and the BuildKit frontend need a digest. [Dockerfile cases](../testdata/app-environment/dockerfile-cases.json) | `RUN` can download mutable content. The build egress list and the artifact digest bound it; they do not make a build reproducible. |
| A secret reaches a recipe, image, receipt or the wrong workload | Recipes name secrets with a purpose and an exact consumer list. Build arguments cannot take one. Credential-shaped literals, engine and provider credential names, and conventional `.env`, key and session files are refused. Rejections repeat only checked names and paths, and withhold credential-shaped ones. [Recipe cases](../testdata/app-environment/recipe-cases.json) | Detection covers known names and shapes. A secret in an ordinary source file is not found. Fixtures are declared synthetic by their author; the engine cannot recognize production data. |
| Another environment's evidence or a timeout is taken for success | Events carry the environment and generation. Ready needs every service, step and endpoint and a passing smoke. Stopped needs a complete, empty provider listing after a stop request; anything else is `cleanup_unknown`. A stored record is checked against the unedited recipe again before use. [Lifecycle cases](../testdata/app-environment/lifecycle-cases.json), [Binding tests](../internal/appenv/binding_test.go) | The record is as honest as the provider adapter that reports events. Adapters need their own tests. |
| Inspecting a checkout executes it, or its text steers the reader | Inspection only lists directories and reads named kinds of files as data. No project configuration, package script, Git or Docker process runs. Prose, comments and script bodies are not reported, and messages are fixed text. [Inspection tests](../internal/appenv/inspect_test.go) | Checked names, paths and ordinary values are repeated and can be misleading. An agent that reads the report must treat them as data. A draft is a proposal: its commands run repository code once someone approves and starts them. |
| An inspection reads or reveals a credential | Conventional `.env`, key and session files are never opened, `env_file` is not followed, and links are refused. Only named kinds of files are opened: neither a Compose file, a recipe nor an option can add another. Environment values, build arguments and command arguments are not repeated, apart from a short list of conventional ones, on either side of a comparison. [Inspection tests](../internal/appenv/inspect_test.go) | Names of services, packages, images, stages, paths and variables are repeated, so a secret inside a name that has no credential shape is reported and can be saved with `--write`. Reported SHA-256 digests let someone confirm a guess of a whole file. |
| An inspection exhausts the host or writes outside the checkout | Time, entries, depth, files and bytes are bounded, and an exceeded bound gives no report. `--write` creates one new recipe-named file with mode 0600 below an opened root. It refuses existing files, links, `.git`, hidden and credential paths. [Inspection tests](../internal/appenv/inspect_test.go) | Bounds are per run. The mode does not protect the file on Windows or once it is committed, and a build context can include it. |
| A comparison reports agreement about something it did not see | An open point stays open unless its code is on a closed list of questions a valid recipe answers. Refused members, unreadable or empty sources and unread Compose files are never settled. [Comparison tests](../internal/appenv/inspect_test.go) | `consistent` covers what the source states. It does not cover extra settings of the recipe or whether the application works. |
| A local environment attaches to, or deletes, somebody else's Docker objects | Names contain a random ID, networks and volumes are new, and there are no host mounts, so no container has the Docker socket. Deletion selects by the exact label of the record's own ID and generations 1 to the current one; a record cannot add a target, and nothing is pruned. [Lifecycle tests](../internal/localenv/localenv_test.go), [generation tests](../internal/localenv/generations_test.go), [failure tests](../internal/localenv/failure_test.go), [Docker tests](../internal/localenv/docker_test.go) | Anyone who can use the daemon can copy the label or change the objects. |
| A workload reaches the internet, the host or another environment | Services share one internal network in isolated gateway mode, and builds have none. Recipes with an egress list are refused. Published ports are on `127.0.0.1`. [Docker tests](../internal/localenv/docker_test.go) | Every local process and user can reach a loopback endpoint while it is open. The kernel and the daemon are shared. |
| A killed or canceled start leaves resources behind, or cleanup is overstated | Resources are recorded before use, creates run to completion, and a process lease separates a live start from a dead one. `stopped` needs an empty listing and no unanswered create. `stop`, `reconcile` and a restart find late objects of every generation by label, and a restart waits for a confirmed cleanup. [Failure tests](../internal/localenv/failure_test.go), [generation tests](../internal/localenv/generations_test.go). A stop applies the recipe of the generation it finds under the lock, also after a concurrent restart. An interrupted build stays tracked, and its cleanup unknown, for seven days from the first recovery. | Nothing reconciles by itself. An image that an interrupted build publishes after that is not found. An object that appears after its record was removed, a week after the stop at the earliest, is not found. After the lifetime only the endpoints close; services run until `stop` or `reconcile`. |
| Code changed after the approval runs as the smoke, or a contradictory result makes an environment ready | The approved inputs are captured again right before the worker starts and after it ended. The result must agree with the plan made in this process in identities, attempt limit, times, counts and a validated receipt. [Smoke tests](../internal/localenv/smoke_test.go) | A write between the last capture and Playwright's read is not seen. Installed packages, `package.json`, `tsconfig.json` and files loaded other than by static relative import are trusted. A smoke that lies in its own report is not detected. |
| A secret leaks through the local provider | Values go to declared consumers through standard input, not arguments or files. Output is read only with `--show-output`, then bounded and redacted by exact value and shape. The smoke's live lines are redacted whole, before they are split; oversized lines and lines that lost a part are withheld. The kept smoke result has no test titles. [Confinement and diagnostics tests](../internal/localenv/localenv_test.go), [smoke tests](../internal/localenv/smoke_test.go), [live output tests](../internal/runner/live_secrets_test.go) | `docker inspect` shows a container's environment to every user of the daemon until it is deleted. An encoded secret in output is not recognized, nor one a test splits over lines. A test's digest can confirm a guess of its title. The smoke runs as the operator and can read what they can. |
| A hostile repository escapes local Docker | Out of scope. Local Docker orchestration is not a security sandbox. | Run untrusted repositories in a disposable virtual machine or hosted isolation, away from credentials. |

## SDK origin policy and environment confirmation

- SDK workers record bounded per-test HTTP(S) and WS(S) origins. An optional
  launch policy enforces canonical origins for SDK-owned Chromium contexts,
  including redirects and prove traffic. The loopback fixture checks denied
  HTTP and HTTPS redirects against destination connection counters and checks
  that origin summaries omit URL paths and query strings. Ordinary SDK
  receipts and Git-mode confirmation can disclose the origin of a destination
  supplied through an environment value. Node traffic, manually created
  contexts, and other local-user code remain outside this browser
  boundary. [SDK scope and evidence](sdk-bridge.md), [Origin smoke](../scripts/origins-smoke.cjs)
- Environment confirmation runs one working-tree spec twice with separate
  resolved environments. MCP restricts overrides to the startup allowlist
  and approval binds both snapshots before either side starts. Confirmation
  compares executed assertions and records environment names and comparison-local
  digests. Environment confirmation omits observed browser origins and
  worker diagnostics from its receipts. Configured browser policy still applies
  to both variants, and approval prompts can show the operator's configured
  allowlist. Conventional Playwright diagnostics can echo forwarded values
  outside environment confirmation. The same application state or external side effects may persist
  between runs. [Environment comparison tests](../cmd/9l/confirm_env_test.go#L19),
  [MCP allowlist test](../cmd/9l/confirm_env_test.go#L134),
  [Loopback Chromium qualification](../scripts/origins-smoke.cjs)

## Repository rename

GitHub currently redirects the short name to the Python project. The Go
updater and shell installer always start at the runner URL and never fall
back to the short name on lookup failure. For Latest they accept a stable tag
only at the exact HTTPS GitHub path of `Quality-Max/9lives-runner` or
`Quality-Max/9lives`. Download requests start at the original runner path
even after a renamed tag is observed. These clients trust GitHub redirects
and organization control of the original path. They do not authenticate a
repository ID at runtime. Reusing the runner name could break updates or
redirect clients to a different source. Reserve that path indefinitely.

The [release check](../scripts/verify-release.cjs) requires GitHub repository
ID `1410483034`, an allowed name and the matching SDK repository URL.
This stops a differently identified project from passing that workflow's
check by occupying either name. It cannot change existing binaries or the
trust rules configured outside GitHub. See the [migration checklist](releases.md#repository-rename-checklist),
[offline installer cases](../install/test_installer.py) and
[updater fixtures](../internal/selfupdate/update_test.go).

## Public search pages

The guides and structured data are public build inputs. Keep examples synthetic
and exclude private receipts, local paths and credentials. The comparison links
to Maestro documentation are user-initiated navigation. No external code or
data from that site is loaded by the guide. The search smoke test resolves
sitemap paths and preview images against the site under test and checks the
declared production origin before requesting an image.

The documentation site at `https://docs.9lives.run/` shares a Vercel deployment
with `https://9lives.run/`. Legacy guide redirects use a fixed HTTPS destination
and preserve the query string. Do not put credentials in guide URLs. IndexNow
checks the deployment revision and ownership proof on each of these two hosts
before submitting that host’s sitemap. It rejects foreign hosts and redirects.

When Vercel omits the repository root, the website build reads public guide
sources and the SDK manifest over HTTPS from `raw.githubusercontent.com`.
Paths come from the reviewed catalog and the revision is the full deployment
commit SHA. The build sends no credentials, rejects redirects and fails when
a source is unavailable. It trusts GitHub for those bytes. The renderer
disables raw HTML. Reader searches stay in the browser.

## Picture hunt leaderboard

The website hunt keeps a public top ten in private Vercel Blob storage. The
stored rows hold a random player id, the chosen nickname, the time, the score
and the finish time; only nicknames and scores are returned. Storage also holds
the signing key and one finish time per completed round.

The server signs each checkpoint and round, checks every find against
the round it issued, and measures the time itself. A finish without its finds,
an altered checkpoint or a find from another round is refused. The first
accepted finish time of a round is kept, so a retry returns the same result.
Conditional writes merge concurrent winners, and other storage errors are
reported. [Game tests](../website/app/api/hunt-board/game.test.ts),
[Storage tests](../website/app/api/hunt-board/store.test.ts)

The scores do not prove that a person played. The browser must know where the
targets are, so a script that follows the same requests can earn a high score
and displace players. Wrong-spot penalties are applied in the browser only.
Nicknames are not verified, and round records have no automatic expiry. Do not
use the ranking for prizes or as evidence.

## Ticket shop example

The example serves a fixed page and synthetic orders on an ephemeral IPv4
loopback port for each test. Other local processes could read or change those
orders. Use an isolated runner and keep real customer data out of the shop.
The browser calls only the local server. The retry key identifies a synthetic
order and grants no access. The test process receives the selected fault
through the explicit `SHOP_FAULT` allowlist.

The Linux job downloads a pinned CLI from GitHub Releases and checks its SHA-256
before extraction. Review digest changes alongside the version and run untrusted
changes on disposable hosts without secrets. GitHub Actions uses read-only
checkout permissions and leaves reports on the runner. The optional GitLab
example sends JUnit results to the project's artifact store, with a one-day
expiry subject to GitLab retention settings. Reports can include assertion
details. Review project visibility, retention and output before adapting the
job to other applications.

### Blocked terms workflows

Two workflows read the `BLOCKED_TERMS` secret. One runs on
`pull_request_target`, the other is started by hand from `main` for a pull
request the first one missed. Both run the base branch's script with a
read-only token and treat the pull request as data. The step that reads the
secret receives no token. Output names where a match is, never the term.
[Failure tests](../scripts/check-blocked-terms.test.cjs) cover both paths.

The checks do not contain someone with write access: a workflow on their own
branch can read repository secrets or report a job under the required name.
See the [maintainer steps](blocked-terms.md).

### Scheduled canaries

The upstream canary runs package versions nobody here has reviewed, so a
compromised release would execute on its runner. The runner is disposable, the
checkout keeps no token, and the job has read-only access and no secret. It
neither restores nor saves a dependency cache, because a cache written on
`main` can reach a release build. It still has open network access, as every
hosted job does. A vulnerability without a published advisory, and code CodeQL
has no query for, pass unnoticed.

## Review trigger

Update this model in the same PR that adds persistence, an MCP tool, an
outbound destination, or a credential source. Recheck affected trust
boundaries, regression evidence and residual risks during review. Link open
control gaps to their tracking issues.
