# Faults: does the application recover?

Status: experimental. Qualified with real Chromium on one synthetic checkout,
[`demo/recovery`](../demo/recovery/recovery.json), in a healthy and a broken
build. No accuracy claim is made for other applications.

`9l faults` makes one request of a page fail, come back empty or take long, and
checks the behavior you declared for that case: the input is still there, an
error with a retry control appears, loading ends. It judges only what you
declare. A missing error banner is not a defect unless a scenario expects one.

```sh
9l faults http://localhost:3000 --scenarios recovery.json --allow-private-network
9l faults http://localhost:3000 --scenarios recovery.json --allow-private-network --repro tests/recovery.spec.ts
9l faults http://localhost:3000 --scenarios recovery.json --allow-private-network --junit faults.xml
```

It checks the application. To ask whether an existing *test* notices a failed
request, use [`9l prove`](prove.md). Playwright's own `page.route` can inject
the same faults; what this command adds is that an injection nobody received,
or an expectation nobody read, cannot pass.

Try both builds from a source checkout with `npm run demo:recovery`.

## The scenario file

```json
{
  "version": 1,
  "scenarios": [
    {
      "name": "A refused order keeps the form and can be retried",
      "page": "/checkout",
      "fault": {"kind": "status", "method": "POST", "path": "/api/orders", "status": 503},
      "steps": [
        {"action": "fill", "target": {"label": "Email"}, "value": "buyer@example.com"},
        {"action": "click", "target": {"role": "button", "name": "Place order"}}
      ],
      "expect": [
        {"target": {"role": "alert"}, "state": "visible"},
        {"target": {"label": "Email"}, "state": "value", "value": "buyer@example.com"}
      ],
      "recovery": {
        "steps": [{"action": "click", "target": {"role": "button", "name": "Retry"}}],
        "expect": [{"target": {"role": "status"}, "state": "text", "value": "Order confirmed"}]
      }
    }
  ]
}
```

A file holds 1 to 20 scenarios and at most 256 KiB
([schema](contracts/fault-scenarios.schema.json)). Unknown members are refused.
Each scenario runs once in its own browser, in this order: open `page`, perform
`steps`, wait for a request that receives the fault, check `expect`, then lift
the fault, perform `recovery.steps` and check `recovery.expect`.

| Fault | What a matching request gets |
| --- | --- |
| `status` | The HTTP `status` (400 to 599) with the body `{}` |
| `empty` | HTTP 200 with an empty `body`: `""` (default), `"[]"` or `"{}"` |
| `abort` | A failed connection |
| `delay` | Held for `delayMs` (1 to 30000), then sent to the server |

A request matches on `method`, `path` and origin. `path` is exact, or a prefix
when it ends with `*`; a query is ignored. The origin is the application's
unless `origin` names another. `times` (1 to 100) injects at most that often,
so an automatic retry can succeed. Without it every match gets the fault until
the recovery begins.

A target is exactly one of `role` (with an optional `name`), `label`, `testId`
(`data-testid`) and `text`, each matched exactly. The steps are `fill` and
`click`. The states are `visible`, `hidden`, `enabled`, `disabled`, `value` (the
exact value of a field) and `text` (contained text); all but `hidden` also need
the target to be visible. Every group needs an expectation other than `hidden`,
which a blank page or a misspelled target also satisfies.

`timeoutMs` (100 to 30000, default 5000) bounds each step, the wait for a
matching request (plus `delayMs` for a `delay`) and each group of expectations.

The expectations of a group must hold together for 500 ms within that time, so
input that is cleared just after the failure does not count as kept. They are
read about every 50 ms. A read in which one of them is not met starts the hold
again, and so does a state that went unread for more than 250 ms. A read that
ends after `timeoutMs` does not count, and the time is never extended. A group
then ends in one of three ways:

- held for 500 ms: met;
- not met when the time ran out: a mismatch, which fails the scenario;
- met too late to hold for 500 ms, or read too slowly to tell: undetermined,
  which is `INCOMPLETE`. A `timeoutMs` of 500 or less can show a mismatch but
  never a pass.

A page that reacts later than that needs an expectation
that is only true once it has reacted, such as its error message.

Do not put real credentials in a scenario. Reports do not repeat the values you
fill or expect, but a `--repro` spec contains them.

## Verdicts

| Verdict | Exit | Meaning |
| --- | --- | --- |
| `PASS` | 0 | In every scenario a request received the fault and every expectation held. With a `recovery`, a matching request was also sent after the fault was lifted |
| `FAIL` | 1 | In at least one scenario a request received the fault and an expectation was read and not met |
| — | 2 | Invalid arguments or scenario file; no browser started |
| `INCOMPLETE` | 3 | No scenario failed, but at least one established nothing |

A scenario is `INCOMPLETE` when no request received the fault, the page did not
answer with a 2xx status, a step could not be performed, a target fits several
elements or cannot be read, the expectations could not be determined in time,
or the command was cancelled or ran out of
`--timeout` (300 s for all scenarios by default). Scenarios that finished before
that keep their results.

The report lists, for every scenario, the injected fault, the requests that
matched and what happened to them, how many steps and expectations were
covered, and each expectation with what was observed. Uncaught page errors and a
page without text are listed as observations and never change the verdict.

`--format json` writes the [versioned result](contracts/fault-result.schema.json),
`--out` puts the report in a file and `--junit` adds a JUnit XML file with a
`<failure>` for `FAIL` and an `<error>` for `INCOMPLETE`. `--repro` writes an
ordinary Playwright spec for the failed scenarios: the same fault, steps and
expectations, one test each, with the same rule for how long they must hold. Each test also needs a 2xx answer for its page. The spec is
TypeScript: `--repro` needs a new `.spec` or `.test` file ending in `.ts`, `.mts`
or `.cts` inside the working directory, and is written only when a scenario
failed. Run it with
Playwright or [`9l run`](cli.md).

## Limits

- Documents never receive a fault, nor do requests reached through a redirect.
- The [network policy of page checks](cli.md) applies first. A loopback
  application needs `--allow-private-network`, which permits its origin only.
  A scenario file cannot grant that, and a request the policy refuses is
  blocked, not counted as a match.
- `steps` act on the application for real, and requests without a fault reach
  its server. Use an environment whose data you may change.
- There is no option for a signed-in session.
- Reported request addresses omit the query and path parameters (`;name=value`),
  and may hide tokens. An address of the form `/array/<token>/config` written
  with other capitals or an encoded slash is reported as `/`; declare its exact
  path, because a `path` ending in `*` is then `INCOMPLETE`.
- After the fault is lifted, any matching request counts as the recovery's. Use
  a path that the page does not also poll in the background.
- A change shorter than the time between two reads can go unnoticed.
- One run in Chromium shows one timing. It does not show that recovery is
  reliable.
