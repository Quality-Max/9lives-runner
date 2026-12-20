# Test checkout retries and the last seat with Playwright

A fan buys the last ticket. The server saves the order, but the browser loses
the response. What happens when the fan tries again?

[Read the tests](tests/booking.spec.ts) · [See the shop](shop.ts) · [Run in CI](#github-actions-and-gitlab-ci)

## Run the ticket shop

Use Node 24, Git and the [9lives CLI](https://docs.9lives.run/docs/install)
on your PATH. The CI example pins 9lives 0.11.0. If you have the repository,
start in `examples/ticket-shop`. Otherwise fetch just this project and the
repository’s top-level files.

```sh
git clone --depth 1 --filter=blob:none --sparse https://github.com/Quality-Max/9lives-runner.git
cd 9lives-runner
git sparse-checkout set examples/ticket-shop
cd examples/ticket-shop
```

Install the locked dependencies and run the [same spec](tests/booking.spec.ts)
with ordinary Playwright and with 9lives. On a fresh Linux host, add
`--with-deps` before `chromium`.

```sh
npm ci --ignore-scripts
npm exec -- playwright install chromium
9l doctor
npm run test:playwright
npm test
```

Expect three passes in each run. Open `tickets.html` for the 9lives report
or use `tickets.xml` with a JUnit reader. Each test starts an HTTP server
on a fresh loopback port and discards its orders afterward. The tests use
Chromium, synthetic orders and no external payment service, SDK or model.

## Can the tests catch a broken checkout?

```sh
npm run test:faults
```

The [control script](check-faults.mjs) runs a healthy baseline, then enables
one shop defect at a time. Each broken version must fail the matching assertion
test and pass the other two. A skip, missing result or setup failure stops the
check. The shop implements the defects locally.

| Defect | What the buyer sees | What the test checks |
| --- | --- | --- |
| `discount` | SAVE5 gives a $20 confirmation | The saved total must be 2,000 cents. The broken shop saves 2,500. |
| `duplicate` | Retrying confirms the same booking number | There must be exactly one saved order before and after the retry. |
| `oversell` | Two buyers each get a confirmation | One must see “Sold out” and the shop must save just one order. |

To inspect one failure in a POSIX shell, run the following command.
Expect exit code 1 and a failed discount test. Run `npm test` again for
the healthy shop.

```sh
SHOP_FAULT=discount 9l run tests/booking.spec.ts --pass-env SHOP_FAULT --attempts 1 --retries 0 --timeout 1m
```

## Adapt the tests to your app

- **Saved prices.** Replace `savedOrders` with a read from your sandbox API,
  scoped to a disposable customer. Check the stored currency and amount
  independently of the confirmation text.
- **Idempotency.** [Fetch the first request](https://playwright.dev/docs/api/class-route#route-fetch)
  before dropping the response. Aborting before the server sees it only tests a
  missing submission. Keep the retry inside the user flow so it reuses the same
  idempotency key.
- **Inventory.** Give two isolated browser contexts the same last seat. Load
  both pages before clicking. Either buyer can win. This checks one pair of
  buyers against an in-memory shop. Use separate load tests for distributed
  inventory and database locking.

## GitHub Actions and GitLab CI

Both examples use [ci-linux.sh](ci-linux.sh) on disposable Linux x86-64
runners with Node 24. It verifies the CLI archive by SHA-256, installs Chromium
and runs the spec, reports and fault checks. Browser setup needs permission
to install system packages.

- **GitHub Actions.** The [workflow](../../.github/workflows/ticket-shop.yml)
  runs for changes to this example. In a fork, you can also select
  **Actions → Ticket shop example → Run workflow**. Keep the directory
  layout or adjust the path filters and working directory together.
- **GitLab CI.** Copy this folder, including [`.gitlab-ci.yml`](.gitlab-ci.yml),
  to the root of a GitLab project. The job submits `tickets.xml` as a
  [JUnit report](https://docs.gitlab.com/ci/testing/unit_test_reports/)
  with a one-day expiry. The deliberate failures run separately and leave
  that report intact. Review access and retention before using other data.

## VS Code and coding agents

Open `examples/ticket-shop` as the workspace after installation. Choose
**Tasks: Run Test Task** for the shop or **Tasks: Run Task → 9lives: Check
three faults** for the controls. Both [VS Code tasks](.vscode/tasks.json)
call the npm scripts above.

For an agent, configure [`9l mcp`](https://docs.9lives.run/docs/mcp)
in this trusted directory and give it the following task.

> Use assess_test on tests/booking.spec.ts and explain what the retry checks.
> Then use run_test on that file. Report status, executed tests and skips.
> Require three passes and zero skips. If execution is incomplete, say what
> evidence is missing. Leave the tests unchanged.

The assessment may flag helpers or callbacks it cannot follow. Check the
source and the executed result before drawing conclusions about coverage.
For native examples, try the [shared transfer test](https://9lives.run/playwright-mobile-testing)
or [Mosaicast](https://9lives.run/mosaicast).
