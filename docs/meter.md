# Token meter (experimental)

An agent pays for every token it writes to call a tool and every token it
reads back. `9l meter` estimates both for work done through the `9l` CLI and
the `9l mcp` server, and applies the same count to any other command or
stdio MCP server. Use it to compare what the same task costs an agent with
9lives, Appium, Espresso, Detox, Maestro or your own scripts.

The meter is local. It needs no account, sends nothing and stores counts
only. It never changes a result, receipt or exit code. A metered command
writes to a pipe instead of a terminal, so hints and animations meant for a
person at a terminal may not appear. A meter record is not execution
evidence.

## Meter 9lives

Name a ledger file. Every `9l` command and the MCP server then record
themselves under the label `9lives`.

```sh
export NINELIVES_METER=.9lives/meter.jsonl
9l run tests/transfer.spec.ts --sdk --target android:finance
9l inspect --android
9l meter report
```

For an MCP host, set the same variable in the server's environment:

```sh
claude mcp add 9lives -e NINELIVES_METER="$PWD/.9lives/meter.jsonl" -- 9l mcp
```

`NINELIVES_METER_LABEL` changes the label, for example to keep two tasks
apart. Unset `NINELIVES_METER` to stop recording.

## Meter another tool

`9l meter run` runs any command unchanged. It relays standard input, output
and error, returns the command's own exit code and records one line. A
command that cannot be started exits 2 and records nothing.

```sh
9l meter run --label maestro --operation test -- maestro test flow.yaml
9l meter run --label maestro --operation hierarchy -- maestro hierarchy
9l meter run --label espresso --operation test -- ./gradlew connectedDebugAndroidTest
9l meter run --label detox --operation test -- npx detox test -c android.emu.debug
```

`9l meter mcp` relays any stdio MCP server unchanged and meters the session.
Put it in front of the server command in the host's configuration.

```sh
claude mcp add maestro -- 9l meter mcp --label maestro --ledger "$PWD/.9lives/meter.jsonl" -- maestro mcp
```

The wrapped command follows `--`, so its own flags are never read as meter
options. The default label is the command's name. `--operation` is optional
and names the row in the report. The default ledger is `$NINELIVES_METER`,
or `.9lives/meter.jsonl`.

## What is counted

| Surface | Written by the agent | Read by the agent |
| --- | --- | --- |
| Command (`9l ...` or `9l meter run`) | The command line | Standard output and standard error |
| MCP `initialize` | — | The server's `instructions` |
| MCP `tools/list` | — | Every tool definition as the server sent it, each counted once per session even when the list is paged or repeated |
| MCP `tools/call` | The tool name and its arguments | The result's text parts as decoded text, or `structuredContent` when there is no text part; a protocol error's message |

The JSON-RPC envelope, notifications, pings and approval prompts reach no
model and are not counted. Images and other non-text result parts are
tallied separately as items and bytes, never as tokens. An MCP line over
32 MiB is relayed in full and counted as sent under the operation `unparsed`.

A request that is canceled, or that still has no response when its session
ends, is recorded as `unanswered` with what was written for it and nothing
read. A response that arrives after the cancellation is not counted.

Instructions and tool definitions sit in the model's context for the whole
session. The report counts them once per session and shows them as context.
A listing that failed or got no response leaves the context as it was and
is counted as a call.

`9l meter mcp` ends when its server exits. Output that a process started by
the server still holds open is relayed for two more seconds at most.

## Read the report

```sh
9l meter report --ledger 9lives.jsonl --ledger maestro.jsonl
9l meter report --format json
9l meter report --input-usd-per-mtok 3 --output-usd-per-mtok 15
```

The report totals each label, lists its commands and tools, and compares
every label with `--baseline` (default `9lives`). `tokens` is written plus
read. With both rate options it adds an estimated cost: read tokens at your
input price, written tokens at your output price. No price is built in.

`--format json` prints `version: 1` with the same totals: per label `calls`,
`written`, `read`, `tokens`, `context`, `mcpSessions`, `errors`,
`unanswered`, `nonText`, `vsBaseline`, `estimatedCostUSD` and `operations`.

## The estimate

Counts use the estimator `9l-est/1`. It reads each stream once and keeps no
text. A word costs one token per 16 letters and splits where a lower-case
letter meets an upper-case one. Digits cost one token per two. A run of
punctuation costs one per four characters. A non-ASCII or control character
costs one. Whitespace costs one token when it holds a line break or more than
one blank, and nothing for a single blank. A punctuation or non-ASCII
character that repeats the one before it, as in a ruled line or a drawn box,
counts as an eighth of a character.

These rules approximate byte-pair tokenizers without shipping a vocabulary.
They are an estimate, not any provider's billed usage. Every record and
report names the estimator, and records from another estimator are skipped
rather than summed. See [the local check](#local-check) for how far the
estimate was from a reference tokenizer on recorded tool output.

### Local check

On 2026-12-18 the estimate was compared with two public vocabularies,
`o200k_base` and `cl100k_base`, on 19 texts the meter counted in one local
run: `9l` command output and MCP results, Maestro 2.11.0 command output and
MCP results, and one Appium 3.8.0 UiAutomator2 page source. The texts ranged
from 83 to 9,649 estimated tokens.

| Compared with | Mean absolute difference | Largest difference | All texts pooled |
| --- | ---: | ---: | ---: |
| `o200k_base` | 3.3% | +9.7% | +2.3% |
| `cl100k_base` | 3.1% | +13.3% | +3.1% |

On the same texts, bytes divided by four differed from `o200k_base` by 17.0%
on average, from -33.8% to +25.2%. The per-text numbers are in
[token-estimator.json](benchmarks/2026-12-18/token-estimator.json).

This is a small check on one synthetic five-control Android screen and one
flow, one run each, on one Mac. The constants were chosen on 18 repository
files. The repeated-character rule was added after an earlier pass
over-counted one boxed banner by 54%, so these texts are not independent of
the rules. No tokenizer without a local vocabulary was compared, including
Claude models. Expect larger differences on other text, and treat a gap
between two tools smaller than about 15% as no finding.

## The ledger

The ledger is a JSON Lines file, one `9l.meter/1` record per command, MCP
`initialize`, `tools/list` or `tools/call`. 9l creates it with mode 0600 in a
directory with mode 0700 and appends one line per record, so several commands
can share it. A path that is a directory, a link or a device is refused. If
the ledger cannot be written, the command prints one `9l: meter:` line on
standard error and continues with its own exit code.

A record holds the time, label, surface, session ID for MCP, the executable's
base name, the `9l` subcommand or your `--operation`, the MCP tool name, byte
and token counts, exit code or error flag, and duration. It never holds
arguments, output, tool results, paths or environment values. A command or
tool name that is not a short identifier is stored as `other`.

```json
{"schema":"9l.meter/1","at":"2026-12-18T10:56:30Z","label":"9lives","surface":"cli","command":"9l","operation":"run","estimator":"9l-est/1","written":{"bytes":96,"tokens":31},"read":{"bytes":412,"tokens":118},"stdout":{"bytes":412,"tokens":118},"stderr":{"bytes":0,"tokens":0},"exitCode":0,"durationMs":70906}
```

Delete the file to reset it. `9l gc` does not remove it.

## Compare fairly

- Give every tool the same task on the same app build and device, and check
  that each run reached the same outcome. A shorter output from a run that
  did less is not a saving.
- Run each tool the way an agent would: without a terminal, with the flags
  its documentation recommends. `9l meter run` gives the command a pipe, not
  a terminal, so progress animations and colors usually turn off.
- Include failures. Failure output is often the largest thing an agent
  reads, and a tool that hides the cause costs more turns later.
- Count turns as well as tokens. The meter records one exchange at a time.
  It does not model how a host re-sends earlier results on later turns,
  caches them or truncates them.
- State what you did not measure. A label with no records has no result.

## Limits

- The meter sees a tool's own traffic. It does not see the agent's
  reasoning, the files it opens to read a report, or the host's system
  prompt.
- A host may render tool definitions and results differently from the text
  counted here, and may truncate long output before the model reads it.
- Image and audio results have provider-specific token costs. They are
  reported as bytes only.
- MCP metering covers tools. Resources and prompts are not counted.
