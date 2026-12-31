# Application-environment compatibility kit

Data-only cases for the [application-environment contract](../../docs/app-environments.md).
Nothing here starts a container or contacts a provider. Every image digest and
name is synthetic.

| File | Each case gives |
| --- | --- |
| `recipe-cases.json` | A change to `recipe.json`, the expected rejection `code` (empty when accepted) and whether the published schema alone accepts it (`schemaValid`) |
| `compose-cases.json` | A change to `compose.json` and the expected `code` |
| `dockerfile-cases.json` | A Dockerfile, an optional build `target`, and the external `images` it reads or the `code` |
| `lifecycle-cases.json` | `events` applied in order to a new local environment of `recipe.json`, and the final `state`. `code` is the rejection of the last event; `resources`, when present, is the final list |

Apply `remove` first, then `set`. Both use JSON Pointers; a `set` pointer one
past the end of a list appends. `raw` replaces the whole document.

Lifecycle events belong to the current environment and generation unless they
say otherwise. `at` is in seconds after the request; without it, event *n*
happens after *n* seconds. A refused event leaves the record unchanged.

`go test ./internal/appenv` runs the kit against this repository's
implementation. It also checks the schemas and record digests with Python.
