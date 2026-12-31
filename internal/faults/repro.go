package faults

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

// holdMS is how long expectations must hold together, as HOLD_MS in settle.ts.
const holdMS = 500

// settleSource is packages/browser-checks/src/settle.ts, copied and compared by
// scripts/bundle-browser-checks.cjs: a reproduction settles as the helper does.
//
//go:embed settle.ts
var settleSource string

// checkSource fails with the unmet assertion itself. A group that could not be
// determined fails too, and says so.
const checkSource = `
type Expectation = () => Promise<void>;

async function check(expectations: Expectation[], timeoutMs: number) {
  const { stability, last } = await settle(
    async () => (await Promise.allSettled(expectations.map((each) => each()))).find((each) => each.status === 'rejected'),
    (failed) => failed === undefined,
    timeoutMs
  );
  if (stability === 'unmet') throw last?.reason;
  expect(stability, ` + "`the expectations hold together for ${HOLD_MS} ms within ${timeoutMs} ms`" + `).toBe('held');
}

const collapse = (text: string | null) => (text ?? '').replace(/\s+/g, ' ').trim();
`

// loadMS bounds the page load and what Playwright does around a test.
const loadMS = 60_000

// Repro writes an ordinary Playwright spec with one test per scenario: the same
// fault, steps and expectations, and the same demand that the fault reached a
// request. It holds the values the scenario file fills and expects.
func Repro(origin string, viewport scanresult.Viewport, scenarios []Scenario) string {
	var out strings.Builder
	fmt.Fprintf(&out, `import { test, expect } from '@playwright/test';

// Written by 9l faults from the failed scenarios. Each test passes once the
// application recovers as declared; do not weaken an expectation to get there.
test.use({ serviceWorkers: 'block', viewport: { width: %d, height: %d } });

`, viewport.Width, viewport.Height)
	out.WriteString(strings.ReplaceAll(settleSource, "export ", "") + checkSource)
	for _, scenario := range scenarios {
		out.WriteString("\n" + scenario.repro(origin))
	}
	return out.String()
}

func (s Scenario) repro(origin string) string {
	timeout := s.timeoutMS()
	var out strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&out, "  "+format+"\n", args...) }
	fmt.Fprintf(&out, "test(%s, async ({ page }) => {\n", quote(s.Name))
	wait := timeout
	if s.Fault.DelayMS != nil {
		wait += *s.Fault.DelayMS
	}
	budget := loadMS + wait + (len(s.Steps)+1)*timeout
	if s.Recovery != nil {
		budget += (len(s.Recovery.Steps) + 1) * timeout
	}
	line("test.setTimeout(%d);", budget)
	line("let started = 0;")
	line("let injected = 0;")
	if s.Recovery != nil {
		line("let lifted = false;")
		line("let afterLift = 0;")
	}
	target := s.Fault.Origin
	if target == "" {
		target = origin
	}
	path := "url.pathname === " + quote(s.Fault.Path)
	if prefix, found := strings.CutSuffix(s.Fault.Path, "*"); found {
		path = "url.pathname.startsWith(" + quote(prefix) + ")"
	}
	line("await page.route((url) => url.origin === %s && %s, async (route) => {", quote(target), path)
	line("  const request = route.request();")
	line("  if (request.isNavigationRequest() || request.method() !== %s) return route.fallback();", quote(s.Fault.Method))
	if s.Recovery != nil {
		line("  if (lifted) {")
		line("    afterLift += 1;")
		line("    return route.fallback();")
		line("  }")
	}
	line("  started += 1;")
	if s.Fault.Times != nil {
		line("  if (started > %d) return route.fallback();", *s.Fault.Times)
	}
	switch s.Fault.Kind {
	case Status:
		line("  await route.fulfill({ status: %d, contentType: 'application/json', body: '{}' });", *s.Fault.Status)
	case Empty:
		body := ""
		if s.Fault.Body != nil {
			body = *s.Fault.Body
		}
		line("  await route.fulfill({ status: 200, contentType: 'application/json', body: %s });", quote(body))
	case Abort:
		line("  await route.abort('failed');")
	case Delay:
		line("  await Promise.race([")
		line("    new Promise((resolve) => setTimeout(resolve, %d)),", *s.Fault.DelayMS)
		line("    new Promise<void>((resolve) => page.on('requestfailed', (failed) => failed === request && resolve())),")
		line("  ]);")
		line("  await route.continue().catch(() => undefined); // The page may have given up.")
	}
	line("  injected += 1;")
	line("});")
	line("")
	line("const response = await page.goto(%s, { waitUntil: 'domcontentloaded' });", quote(origin+s.Page))
	line("expect(response?.ok(), 'the page answered with a 2xx status').toBe(true);")
	steps := func(steps []Step) {
		for _, step := range steps {
			if step.Action == Fill {
				line("await %s.fill(%s, { timeout: %d });", step.Target.locator(), quote(*step.Value), timeout)
			} else {
				line("await %s.click({ timeout: %d });", step.Target.locator(), timeout)
			}
		}
	}
	expectations := func(expectations []Expectation) {
		line("await check([")
		for _, each := range expectations {
			line("  async () => {")
			for _, assertion := range each.assertions() {
				line("    %s", assertion)
			}
			line("  },")
		}
		line("], %d);", timeout)
	}
	steps(s.Steps)
	line("await expect.poll(() => injected, { message: 'a request received the fault', timeout: %d }).toBeGreaterThan(0);", wait)
	line("")
	expectations(s.Expect)
	if s.Recovery != nil {
		line("")
		line("lifted = true;")
		steps(s.Recovery.Steps)
		expectations(s.Recovery.Expect)
		line("expect(afterLift, 'the recovery sent the request again').toBeGreaterThan(0);")
	}
	out.WriteString("});\n")
	return out.String()
}

func (t Target) locator() string {
	switch {
	case t.Role != "" && t.Name != "":
		return fmt.Sprintf("page.getByRole(%s, { name: %s, exact: true })", quote(t.Role), quote(t.Name))
	case t.Role != "":
		return fmt.Sprintf("page.getByRole(%s)", quote(t.Role))
	case t.Label != "":
		return fmt.Sprintf("page.getByLabel(%s, { exact: true })", quote(t.Label))
	case t.TestID != "":
		return fmt.Sprintf("page.getByTestId(%s)", quote(t.TestID))
	}
	return fmt.Sprintf("page.getByText(%s, { exact: true })", quote(t.Text))
}

// assertions read the page once each, as the helper does: a waiting assertion
// would hide a state that comes and goes. The message never holds a value.
func (e Expectation) assertions() []string {
	locator := e.Target.locator()
	about := func(what string) string { return quote(e.Target.String() + " " + what) }
	if e.State == Hidden {
		return []string{fmt.Sprintf("expect(await %s.filter({ visible: true }).count(), %s).toBe(0);", locator, about("is hidden"))}
	}
	assertions := []string{fmt.Sprintf("expect(await %s.isVisible(), %s).toBe(true);", locator, about("is visible"))}
	switch e.State {
	case Enabled:
		assertions = append(assertions, fmt.Sprintf("expect(await %s.isEnabled({ timeout: 1000 }), %s).toBe(true);", locator, about("is enabled")))
	case Disabled:
		assertions = append(assertions, fmt.Sprintf("expect(await %s.isEnabled({ timeout: 1000 }), %s).toBe(false);", locator, about("is disabled")))
	case Value:
		assertions = append(assertions, fmt.Sprintf("expect(await %s.inputValue({ timeout: 1000 }), %s).toBe(%s);", locator, about("has the declared value"), quote(*e.Value)))
	case Text:
		assertions = append(assertions, fmt.Sprintf("expect(collapse(await %s.textContent({ timeout: 1000 })), %s).toContain(collapse(%s));", locator, about("contains the declared text"), quote(*e.Value)))
	}
	return assertions
}

// quote returns a JavaScript string literal: JSON with U+2028 and U+2029
// escaped, which encoding/json always does.
func quote(value string) string {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
	return strings.TrimSuffix(out.String(), "\n")
}
