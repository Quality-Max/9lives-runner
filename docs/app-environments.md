# Application environments

This page defines how to describe, approve and track an application under
test, independently of who runs it. It is a contract with a validating
library. The experimental [`9l env inspect`](#inspect-a-checkout) drafts or
checks a recipe. **Nothing in 9lives builds or starts an application from a
recipe.** The local lifecycle and provider adapters are separate, planned work.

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
  the previous one to be `stopped`. Events that name another environment or
  generation are refused.
- **Cancellation** is a stop request plus the reason `canceled`. A resource
  that appears later is still recorded, and withdraws an earlier `stopped`.
- **Lifetime.** An environment is unusable from `expiresAt`, whether or not
  cleanup has run. Test runs borrow it; they neither extend nor stop it.
- **Use.** Before each borrow, a consumer checks the stored record against the
  recipe again: the exact services, steps and endpoints, the smoke, and the
  deadlines its limits give. A well-formed record that names fewer is not
  usable. It can still be stopped and cleaned up.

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
