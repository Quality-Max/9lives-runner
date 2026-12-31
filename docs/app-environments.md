# Application environments

This page defines how to describe, approve and track an application under
test, independently of who runs it. It is a contract with a validating
library. The experimental [`9l env inspect`](#inspect-a-checkout) drafts or
checks a recipe, and the experimental [local lifecycle](#run-it-locally) builds
and starts an approved one with Docker on macOS and Linux. Adapters for hosted
providers are separate, planned work.

The environment is separate from the test runtime. Specs, browsers, attempts
and receipts stay with the runner. A recipe touches them once: it names one
ordinary Playwright spec as its smoke.

## Documents

| Document | Says | Schema |
| --- | --- | --- |
| Recipe | How to prepare the application | [recipe](contracts/app-environment-recipe.schema.json) |
| Approval | Which exact inputs a reviewer accepted, for which provider and tenant, until when | [approval](contracts/app-environment-approval.schema.json) |
| Preparation | Which immutable artifacts were built under that approval | [preparation](contracts/app-environment-preparation.schema.json) |
| Environment | State, ownership and readiness evidence of one generation | [lifecycle record](contracts/app-environment.schema.json) |

The schemas give the structure. The rules on this page are part of the
contract too, and the [compatibility kit](../testdata/app-environment/README.md)
marks the cases a schema cannot decide.

## Recipe

See the [complete example](../testdata/app-environment/recipe.json): a web
application built from a Dockerfile, PostgreSQL, one migration, one seed and a
signed-in smoke. Paths are relative to the repository root. Every member is
required unless listed as optional here.

- **`services`** run from exactly one of `image` and `build`. An image needs a
  `sha256` digest. A build names its `context`, a `dockerfile` and `lockfiles`
  inside it, literal `args` and an optional `target`. `lockfiles` may be empty
  but not absent. `start` is optional and replaces the image's command.
- **Commands** are argument lists. Nothing splits, joins or expands them.
- **`environment`** entries take exactly one source: a literal `value`, a
  declared `secret`, or the origin assigned to a declared `endpoint`.
- **`steps`** are one-off commands in a fresh container of a service's
  artifact: `migrate` or `seed`. Each runs once per generation, without
  retries. A seed names its `fixtures`.
- **`dependsOn`** may name services and steps. A service satisfies it when
  healthy, a step when it exits 0. Every seed must follow every migration.
- **`health`** is a `command` or an `http` request with an expected 2xx
  status.
- **`smoke`** is a spec that signs in with a declared secret and asserts
  something only a signed-in user sees. It needs the endpoint's origin. The
  engine cannot judge the assertions; the reviewer does.
- **`fixtures`** are committed files with a revision, declared `synthetic`.
- **`volumes`** are fresh storage of one generation. There are no host mounts.
- **`limits`** and `resources` bound time, memory, CPU, disk and retained
  diagnostics. A provider that cannot meet one refuses the recipe.

### Secrets

A secret has a name, a purpose, a reference (`env:NAME`, a variable of the
operator who starts the environment) and the exact list of `consumers`:
service names, step names or `smoke`. A use outside the list and a list wider
than the use are both rejected.

Values never appear in a recipe, build argument, image, record or receipt.
The library rejects credential-shaped text, literal values for names such as
`API_TOKEN`, and references to credentials of 9lives, its providers and common
developer tools. This also refuses a harmless literal such as
`TOKEN_TTL=60`; pass it as a secret or rename it.

Recipes and build contexts may not include `.env` files, private keys or saved
browser sessions. `.env.example` and similar templates are allowed.

### Origins and egress

The provider assigns each endpoint's origin when the environment starts.
Local origins are on loopback. Hosted origins use HTTPS.

`egress.build` and `egress.runtime` list the only external origins each phase
may reach, as exact `https` or `wss` origins with public DNS names. Empty
means none. A provider that cannot enforce the list must refuse the recipe,
and must check the address it connects to, because a public name can resolve
to a private address.

### Diagnostics

Records hold closed reason tokens, never process output. Output a provider
keeps elsewhere is limited to `limits.diagnosticBytes` per environment and
must pass the runner's evidence redaction before it is stored. Redaction is
best effort. Raw environment, configuration and provider logs are never kept.

## Inspect a checkout

```bash
9l env inspect                                   # print a draft and what is open
9l env inspect --write app-environment.json      # also save it as a new, private file
9l env inspect --recipe app-environment.json     # check a recipe you wrote or edited
```

You can write a recipe by hand and skip the draft. Neither way needs an
account, a model or a network connection. There is no AI proposal feature. A
recipe from any author, person or tool, is validated by the same `--recipe`
check.

**The draft is never a valid recipe or an approval.** It always lacks facts a
repository cannot give, such as a secret's purpose and the smoke's sign-in.
The report has:

- **Changes**, field by field, with evidence (file and line, or member) and a
  confidence: `high` is stated in a manifest, `medium` follows a convention,
  `low` is a guess from a name, and `default` is 9lives' own value.
- **Ambiguities**, with their candidates. None is chosen for you.
- **Requirements**: what is missing, or cannot be carried into a recipe.
- **Files** read, with digests, and paths skipped, with reasons.

The same files give the same report. Names and values in it are repository
text: treat them as data, also when an agent reads the report.

| Input | Used for |
| --- | --- |
| One Compose file, or one Dockerfile | Services, builds, commands, ports, dependencies, volumes, resources |
| Dockerfiles of those builds | Exposed ports, unpinned images, unsupported instructions |
| `package.json` in a build context | Names of the package, dependencies and migration or seed scripts. Script bodies are not reported |
| Lockfiles, migrations, fixtures, Playwright configuration and specs | Their paths only |

Each Compose member passes the [version 1 subset](#compose-subset) by itself.
A refused member is reported and left out of the draft. The YAML reader also
refuses anchors, aliases, merge keys, tags, duplicate or non-string keys,
several documents, and numbers that would print differently, such as `0755`.
Docker's merge of an override file is reported, not performed.

**Source values are not repeated.** An environment variable or build argument
is listed by name, for you to fill in; one that looks like a credential
becomes a secret reference. The only values a draft copies are `NODE_ENV`,
`RAILS_ENV` or `RACK_ENV` set to `development`, `test` or `production`, and a
numeric `PORT`. A command is copied only when each argument is a known program
or word, a source file name or a port. Service, package, image, path, stage
and volume names are copied, so do not put private data in names.

Limits: 30 seconds, 100,000 directory entries, 24 levels, 128 files and 16 MiB
read. Exceeding one gives an error, not a partial report. Hidden, `vendor`,
`node_modules` and virtual environment directories and nested repositories are
not entered, and links are not followed. Conventional `.env`, key and session
files are listed as skipped and never opened. A Dockerfile must be named
`Dockerfile`, `Dockerfile.<name>` or `<name>.Dockerfile`; a Compose file or
recipe that names any other file does not make the inspection read it.

With `--recipe`, the command validates the recipe, checks that its files exist
and its Dockerfiles are in the subset, and reports where a manifest states
something else. Values are compared in memory: `value-differs` and
`not-in-recipe` name the variable or argument, never either value.

`consistent` means that everything the source states was compared and agrees,
not that the application works. A refused Compose member, an unreadable or
empty source, an override or another Compose file beside it stays a
requirement even when the recipe is complete, because it was not compared. The
recipe does settle what only it can say, such as pinned digests, health
deadlines, a health check where the source has none, secrets, egress and the
smoke. Its extra settings
are not reported, and a removal is never proposed.

Recipe files, for `--recipe` and `--write`, are named `recipe.json` or
`app-environment.json`, optionally with a prefix or suffix such as
`shop-recipe.json` or `app-environment.staging.json`. Other names, and hidden
or dependency directories, are refused before anything is read. A saved draft
is readable by its owner only.

The drafted slice is a web application with PostgreSQL; other images are
marked `unverified-service`. Migration and seed commands are found only as
`package.json` scripts with common names. The rules for finding files are this
command's own: a shared capability-discovery interface does not exist yet, and
adopting one is an open integration point.

## Identity and approval

A capture reads the checkout without running anything from it and lists:

- the engine version, platform, commit and recipe digest;
- for each build, a digest over the path, mode, size and content of every
  file in its context;
- Dockerfiles, lockfiles, fixtures, the smoke spec and Playwright
  configuration, and their static local imports;
- the pinned service images and every external image a Dockerfile reads;
- relevant files that differ from the commit.

The commit alone is not enough. Files are compared with the commit by content,
so a change hidden from `git status` still counts. Modified, added and deleted
inputs are **refused by default**. A caller can ask to list them instead, with
their digests; only the `local` provider accepts such an approval.

Files excluded by a `.gitignore` are not inputs. A provider must send the
builder exactly the captured files, never the directory, or an ignored `.env`
would reach the image. Symlinks, submodules and embedded repositories are
refused.

Dockerfiles are read as a subset. Every base, `COPY --from` image and
`# syntax=` frontend needs a digest. Build secrets, SSH forwarding, host
networking, remote `ADD`, `ONBUILD`, here-documents and unknown flags are
refused.

A build runs repository code, so approval comes first and cannot know the
result. The order is:

1. **Capture** the inputs.
2. **Approve** them for one target for at most 30 days.
3. **Prepare**: capture again, check the approval, build, and record one
   digest per service. A service that runs a published image keeps the
   approved digest.
4. **Start**: capture again and check the approval and the preparation.

Start and every later use take the recipe as it was parsed. Its digest
identifies the source bytes; a copy edited in memory is refused.

Any difference makes the approval stale and names what changed. An approval
for one provider or tenant is never valid for another, so local success does
not admit a recipe to a hosted service.

Approvals are not signed and do not name the reviewer. The service that
stores them authenticates reviewers and protects the records.

### Digests

A record's digest is SHA-256 over a domain line, a newline and the record as
compact JSON with sorted member names and unescaped UTF-8. The domains are
`9l.app-environment-inputs/1`, `9l.app-environment-approval/1` and
`9l.app-environment-preparation/1`.

A context's digest is SHA-256 over the line `9l.app-environment-context/1` and
one `<mode> <size> <sha256> <path>` line per file, in byte order of the
repository path. The mode is `100644` or `100755`. The recipe's digest covers
its exact bytes.

## Lifecycle

| State | Established |
| --- | --- |
| `requested` | Start was authorized. The provider was asked for nothing |
| `provisioning` | Provider resources may exist |
| `ready` | Every service was healthy, every step exited 0, every endpoint has an origin, and the smoke passed with at least one executed test |
| `failed` | It will not become ready. Its resources may still exist |
| `stopped` | After a stop request, the provider answered a complete listing for this owner, and it was empty |
| `cleanup_unknown` | A stop was requested and deletion is not confirmed |

A timeout, a refused call and an accepted delete request do not confirm
deletion. An open port or a healthy response does not make an environment
ready.

| Operation | Contract |
| --- | --- |
| Inspect | Reads the checkout and reports identities. Runs no repository code and needs no approval |
| Prepare | Builds under a current approval within `buildSeconds`. Starts nothing |
| Start | Creates a record with a random ID and generation 1 before any provider call, then provisions within `startSeconds` |
| Status | Reads. A provider that does not answer changes nothing |
| Stop | Idempotent. Records the request first, which ends use at once, then deletes the owner's exact resources and lists what remains within `stopSeconds` |
| Reconcile | After a crash or `cleanup_unknown`, loads the record and lists by owner. Interrupted provisioning becomes `failed` with `interrupted`, then follows stop |

- **Ownership.** Every resource carries the label `9l-env-<id>-<generation>`
  and is recorded as soon as it exists. A provider deletes only recorded or
  labelled resources and never prunes.
- **Generations.** A restart is a new generation with fresh state. It needs
  the previous one to be `stopped`. Resources of earlier generations can still
  appear late, so a provider keeps looking for them while the record exists. Events that name another environment or
  generation are refused.
- **Cancellation** is a stop request plus the reason `canceled`. A resource
  that appears later is still recorded, and withdraws an earlier `stopped`.
- **Lifetime.** An environment is unusable from `expiresAt`, whether or not
  cleanup has run. Test runs borrow it; they neither extend nor stop it.
- **Use.** Before each borrow, a consumer checks the stored record against the
  recipe again: the exact services, steps and endpoints, the smoke, and the
  deadlines its limits give. A well-formed record that names fewer is not
  usable. It can still be stopped and cleaned up.

## Run it locally

```bash
9l env approve --recipe app-environment.json                  # prints what would run, and a digest
9l env approve --recipe app-environment.json --inputs DIGEST  # approves exactly that
9l env prepare --recipe app-environment.json                  # builds the images
9l env start   --recipe app-environment.json                  # prints the ID and the endpoints
9l env status ID                                              # exits 0 while a test may use it
9l env stop ID                                                # deletes it
9l env reconcile                                              # after a crash or an expiry
9l env discard PREPARATION                                    # deletes the built images
```

This needs Docker Engine 28 or later behind a local Unix socket, `buildx`,
and a daemon that can limit memory, swap, CPU and processes. The Docker and
Playwright lifecycle tests passed on one arm64 Mac with Docker Desktop
(Engine 29.7.2) and on a clean Ubuntu 26.04 GitHub Actions runner.
Engine 28 has not been tested separately. Windows is not supported.

**Approval.** The first `approve` prints the services, commands, literal
values, secret names, limits and uncommitted inputs, and exits 3. The second
one succeeds only if a new capture still has that digest. Approvals last 7
days unless `--valid-for` says otherwise. `prepare` and `start` capture again
and refuse any difference by name. Test output that Git does not ignore, such
as `test-results/` in a build context of `.`, is a difference too.

**Tests borrow the environment.** Give a run the endpoint and leave the
environment alone:

```bash
BASE_URL=http://127.0.0.1:PORT 9l run tests/checkout.spec.ts --pass-env BASE_URL
```

Each `start` is a new, independent environment. `start --restart ID` begins
the next generation of a stopped one with fresh state.

### What the local provider does

| Rule of the contract | Local implementation |
| --- | --- |
| Egress | Denied. A recipe with a nonempty `egress.build` or `egress.runtime` is refused, because an allowlist cannot be enforced here. Build steps have no network: use a base image that has the dependencies, or commit them |
| Network | One internal network per environment without a gateway to the host. Services reach each other by service name |
| Endpoints | One small forwarder per endpoint publishes a random port on `127.0.0.1`. An HTTP health check of another port gets one too. They close when the lifetime ends |
| Storage | The root file system is read-only. Volumes, `/tmp` and `/run` are in memory with fixed sizes that add up to `diskMiB`. `/run` gets an eighth, at most 16 MiB. `/tmp` gets an eighth, at most 64 MiB, or the rest when there is no volume. Volumes share what is left equally |
| Memory | The container's limit is `memoryMiB` plus `diskMiB`, without swap: stored data counts as memory, so unused storage can serve as memory. The sum over all services must fit the daemon |
| Volumes | A step also gets the volumes of its service. An image that declares a volume the recipe does not list is refused |
| Commands | `start` replaces the image's `CMD` and keeps its entry point. A step's `args` are the whole process, without the entry point |
| Builds | The builder gets a checked archive of the captured files, never the directory. BuildKit cache mounts are private to one preparation. Only `buildSeconds` limits a build |
| Secrets | Read from the operator's environment at `start`, one printable line each, and given to their consumers only. They pass to Docker through standard input and are not stored by 9lives. Anyone who can use the Docker daemon can read them from a container |
| Registries | Pinned images are pulled without credentials, during `prepare`. Pull a private one yourself first. Pulled images are shared with you and never deleted |

A step or build that fails is not tried again. `start` that fails, is
interrupted or passes `startSeconds` deletes what it created before it
returns. `--show-output` prints the redacted end of the failed output; without
it nothing is read or kept.

`--show-output` also streams the smoke's output. The exact values of the
recipe's secrets are removed from each whole line before it is prefixed or
split. For that, a line appears once it is complete, and one longer than
64 KiB is withheld with a note. The stream never holds the smoke back: output
that does not fit is dropped and counted, together with the rest of a line
that lost a part. If a line or diagnostic tail contains more than 4096
matches of scoped values, 9l withholds it in full to bound redaction memory.
An encoded or reformatted secret is not recognized.

**The smoke** runs like `9l run`, on your machine with your account. The
approved inputs are captured again before it is handed to the runner, again
immediately before Playwright starts, and once more after it ended. A changed
spec, configuration, static local import, recipe or build context therefore
stops `start` before the changed code runs. The result counts only if it is
complete evidence for the run that was planned: matching run, job, attempt,
spec and adapter, consistent times and counts, and a validated receipt with an
executed test. It is kept without test titles, messages, annotations or
attachments: a parameterized title can hold a secret. A test's digest stays
where the runner has one, and would confirm a correct guess of its title.

This still relies on a checkout you trust. The checks do not cover:

- a change in the moment between the last capture and Playwright reading the
  files, or one that is undone before the capture after the run;
- `node_modules`, `package.json` and `tsconfig.json`, unless they are inputs
  for another reason. The Playwright that runs is the installed one;
- files the configuration or spec loads in another way than a static relative
  import: a `globalSetup`, reporter or `webServer` named by a string, path
  aliases, computed imports and data files.

Do not let another process or person write to the checkout during `start`.

### Ownership and recovery

Everything created carries the owner's label, and only labelled objects are
deleted. 9lives never prunes, and never deletes an ID just because a record
names it. The build cache stays: Docker does not say whose it is.

A restart does not forget earlier generations. `stop`, `reconcile` and
`start --restart` look for resources of generation 1 up to the current one,
by the exact label. A restart is refused with `cleanup_unknown` until the
earlier ones are confirmed gone. While a later generation is usable,
`reconcile` deletes only what belongs to earlier ones; if it cannot confirm
that, it reports an error and leaves the environment usable. Once the record
is gone, 9lives no longer looks for its resources.

Approvals and records are private files in the user's configuration directory
(`9lives/environments`; `NINELIVES_ENV_STATE` selects another). It must be
outside the checkout. `9l env status` lists what is there. Records of stopped
environments go a week later, with the next `reconcile`.

`stop` waits for another process that is still starting the environment. If a
process was killed, `reconcile` marks its environment `failed` with
`interrupted` and deletes it. If a restart publishes the next generation while
`stop` waits, `stop` ends that one. `reconcile` also cleans up expired environments, those
whose services died, unfinished builds, and anything Docker created late. It
leaves usable environments alone. **Nothing cleans up by itself**: after the
lifetime the endpoints are closed, but services keep running until `stop` or
`reconcile`.

An interrupted build may still finish inside Docker, so an empty listing does
not prove that no image will appear. `reconcile` and `discard` delete what
they find, keep the ID and report `cleanup-unknown` with exit 3 for seven days
from the first of these calls. The first call after that forgets the build, if
Docker confirms that no image is left. A finished preparation, or a build that
was refused or failed, is forgotten as soon as its images are gone.
If a preparation record exists but cannot be read or validated, both commands
report `cleanup-unknown` and preserve the ID and images. Restore access or
repair the record before retrying cleanup.

| Exit | Meaning |
| --- | --- |
| 0 | The requested state was reached; for `status ID`, usable now |
| 1 | A build failed, or `start` failed and nothing is left |
| 2 | Refused: arguments, approval, recipe, secrets or an unsuitable daemon |
| 3 | No result: only reviewed, not usable, `cleanup_unknown`, stopped build, Docker unavailable or in use by another process |

`start`, `stop`, `status` and `reconcile` print lifecycle records with
`--format json`, and `approve --inputs` prints an approval. A list is one
record per line. `prepare` prints an envelope with the ID that `discard` takes
and the [preparation](contracts/app-environment-preparation.schema.json):

```json
{"id": "0f2c…32 hexadecimal digits", "preparation": {"version": 1, "…": "…"}}
```

Validate the `preparation` member with the schema, not the envelope. Ignore
envelope members you do not know.

## Compose subset

A Compose file can inform a recipe. It is never executed, so only the recipe
decides what runs. Version 1 accepts:

- top level: `name`, `version`, `services`, and `volumes` without options;
- services: `image` or `build` (`context`, `dockerfile`, `target`, `args`),
  `command` and `entrypoint` as lists, `working_dir`, `user`, `init`,
  `environment`, `depends_on`, `healthcheck` with a `CMD` list, TCP `ports`
  and `expose`, named `volumes`, `cpus`, `mem_limit` and `restart: "no"`.

Everything else is rejected, not ignored. That includes host networking,
custom networks, privileged settings, devices, host namespaces, bind mounts
and the Docker socket, `env_file`, secrets, `include`, `extends`, extension
members, variables copied from the host, and any `$`. Published host ports are
read but not kept; the provider assigns them.

The check takes the file's JSON form. A YAML reader in front of it must refuse
duplicate keys, anchors, merge keys and custom tags, as `9l env inspect` does. Do not use
`docker compose config`: it reads `.env` and expands variables.

## Local Docker is not a sandbox

Containers share the host's kernel, and a build runs whatever the repository
says. The rules here prevent accidental exposure and make changes visible.
They do not contain a hostile repository. Run code you do not trust in a
disposable virtual machine or a hosted sandbox without your credentials.
See the [threat model](security-threat-model.md#application-environment-contract).

## Versions

Each document has an integer `version`; version 1 is the only one.

- Documents are closed. An unknown, missing, null, duplicate or differently
  cased member is an error, so any new or changed member needs a new version.
  So does accepting something version 1 rejects.
- An engine refuses a version it does not know with `unsupported-version`,
  before it reads anything else. It never guesses or downgrades.
- There is no automatic migration. A new recipe version comes with documented
  edits, and the edited recipe has a new digest and needs a new approval.
- Approvals, preparations and environments are never migrated. Stop an
  environment with an engine that reads its record.

## Rejections

A rejection has a stable code and a location: contract member names, indexes,
and service names or repository paths that passed their own check. It repeats
no other input, and withholds a location that looks like a credential. File
names come from the repository, so treat them as untrusted text. The kit's cases
give the codes for recipes, Compose files, Dockerfiles and lifecycle events.
Adding a code is not a version change.
