package faults

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

// holdMS is how long expectations must hold together, as HOLD_MS in
// packages/browser-checks/src/fault-scenario.ts.
const holdMS = 500

// Repro writes an ordinary Playwright spec with one test per scenario: the same
// fault, steps and expectations, and the same demand that the fault reached a
// request. It holds the values the scenario file fills and expects.
func Repro(origin string, viewport scanresult.Viewport, scenarios []Scenario) string {
	var out strings.Builder
	fmt.Fprintf(&out, `import { test, expect } from '@playwright/test';

// Written by 9l faults from the failed scenarios. Each test passes once the
// application recovers as declared; do not weaken an expectation to get there.
test.use({ serviceWorkers: 'block', viewport: { width: %d, height: %d } });
test.setTimeout(180_000);
`, viewport.Width, viewport.Height)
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
		line("  await new Promise((resolve) => setTimeout(resolve, %d));", *s.Fault.DelayMS)
		line("  await route.continue().catch(() => undefined); // The page may have given up.")
	}
	line("  injected += 1;")
	line("});")
	line("")
	line("await page.goto(%s, { waitUntil: 'domcontentloaded' });", quote(origin+s.Page))
	steps := func(steps []Step) {
		for _, step := range steps {
			if step.Action == Fill {
				line("await %s.fill(%s, { timeout: %d });", step.Target.locator(), quote(*step.Value), timeout)
			} else {
				line("await %s.click({ timeout: %d });", step.Target.locator(), timeout)
			}
		}
	}
	// Checked twice: a state the page is about to leave does not count.
	expectations := func(name string, expectations []Expectation) {
		line("const %s = async (timeout: number) => {", name)
		for _, each := range expectations {
			for _, assertion := range each.assertions() {
				line("  %s", assertion)
			}
		}
		line("};")
		line("await %s(%d);", name, timeout)
		line("await page.waitForTimeout(%d);", holdMS)
		line("await %s(250);", name)
	}
	steps(s.Steps)
	wait := timeout
	if s.Fault.DelayMS != nil {
		wait += *s.Fault.DelayMS
	}
	line("await expect.poll(() => injected, { message: 'a request received the fault', timeout: %d }).toBeGreaterThan(0);", wait)
	line("")
	expectations("showsTheFailure", s.Expect)
	if s.Recovery != nil {
		line("")
		line("lifted = true;")
		steps(s.Recovery.Steps)
		expectations("recovers", s.Recovery.Expect)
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

func (e Expectation) assertions() []string {
	locator := e.Target.locator()
	if e.State == Hidden {
		return []string{fmt.Sprintf("await expect(%s.filter({ visible: true })).toHaveCount(0, { timeout });", locator)}
	}
	assertions := []string{fmt.Sprintf("await expect(%s).toBeVisible({ timeout });", locator)}
	switch e.State {
	case Enabled:
		assertions = append(assertions, fmt.Sprintf("await expect(%s).toBeEnabled({ timeout });", locator))
	case Disabled:
		assertions = append(assertions, fmt.Sprintf("await expect(%s).toBeDisabled({ timeout });", locator))
	case Value:
		assertions = append(assertions, fmt.Sprintf("await expect(%s).toHaveValue(%s, { timeout });", locator, quote(*e.Value)))
	case Text:
		assertions = append(assertions, fmt.Sprintf("await expect(%s).toContainText(%s, { timeout });", locator, quote(*e.Value)))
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
