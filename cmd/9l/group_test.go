package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

const groupedConfig = `module.exports = {
  testDir: './tests', workers: 2, fullyParallel: true,
  globalSetup: './setup.cjs', globalTeardown: './teardown.cjs',
};`

// groupedSuite is a project with three specs, one holding a real failed
// assertion, whose globalSetup and globalTeardown count their own runs.
func groupedSuite(t *testing.T) {
	t.Helper()
	t.Chdir(browserProject(t))
	writeTestFile(t, "package.json", `{"devDependencies":{"@playwright/test":"*"}}`)
	writeTestFile(t, "playwright.config.cjs", groupedConfig)
	writeTestFile(t, "setup.cjs", `module.exports = async () => require('node:fs').appendFileSync(__dirname + '/setup.log', 'x');`)
	writeTestFile(t, "teardown.cjs", `module.exports = async () => {
  require('node:fs').appendFileSync(__dirname + '/teardown.log', 'x');
  if (require('node:fs').existsSync(__dirname + '/break-teardown')) throw new Error('sweep failed');
};`)
	writeTestFile(t, "tests/cart.spec.cjs", `const {test, expect} = require('@playwright/test');
test('total', async ({page}) => {
  await page.setContent('<output>12</output>');
  await expect(page.locator('output')).toHaveText('12');
});
test.skip('later', () => {});`)
	writeTestFile(t, "tests/discount.spec.cjs", `const {test, expect} = require('@playwright/test');
test('total', async ({page}) => {
  await page.setContent('<output>12</output>');
  await expect(page.locator('output')).toHaveText('10', {timeout: 200});
});
test('currency', () => expect('EUR').toBe('EUR'));`)
	writeTestFile(t, "tests/login.spec.cjs", `const {test, expect} = require('@playwright/test');
test('name', () => expect('ada').toBe('ada'));`)
}

func groupRun(t *testing.T, args ...string) (runner.RunSummary, int, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	receipts := filepath.Join(t.TempDir(), "receipts")
	code := run(append([]string{"run", "--format", "json", "--workers", "2", "--receipt-dir", receipts}, args...), &stdout, &stderr)
	var result runner.RunSummary
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("code=%d err=%v stderr=%s", code, err, stderr.String())
	}
	// Whatever a run saved, the dashboard shows it with the same outcome.
	if saved, _, err := runner.LoadDashboardRun(receipts, result.RunID); err != nil || saved.Result == nil || saved.Result.Outcome != result.Outcome {
		t.Fatalf("the dashboard does not show this run: err=%v outcome=%s", err, result.Outcome)
	}
	return result, code, stderr.String()
}

func specStatuses(result runner.RunSummary) map[string]runner.ReceiptStatus {
	statuses := map[string]runner.ReceiptStatus{}
	for _, receipt := range result.Receipts {
		for _, part := range receipt.PerSpec() {
			statuses[filepath.Base(part.Spec)] = part.Status
		}
	}
	return statuses
}

func wantSpecs(t *testing.T, result runner.RunSummary, want map[string]runner.ReceiptStatus) {
	t.Helper()
	got := specStatuses(result)
	if len(got) != len(want) {
		t.Fatalf("specs=%v want=%v", got, want)
	}
	for spec, status := range want {
		if got[spec] != status {
			t.Fatalf("specs=%v want=%v", got, want)
		}
	}
}

func counted(t *testing.T, name string) int {
	t.Helper()
	raw, err := os.ReadFile(name)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return len(raw)
}

func TestGroupConfigRunsGlobalSetupOnceAndNamesEverySpec(t *testing.T) {
	groupedSuite(t)
	specs := map[string]runner.ReceiptStatus{"cart.spec.cjs": "passed", "discount.spec.cjs": "failed", "login.spec.cjs": "passed"}

	separate, code, _ := groupRun(t, "tests")
	if code != exitFailed || len(separate.Receipts) != 3 || counted(t, "setup.log") != 3 || counted(t, "teardown.log") != 3 {
		t.Fatalf("default mode: code=%d receipts=%d setup=%d teardown=%d", code, len(separate.Receipts), counted(t, "setup.log"), counted(t, "teardown.log"))
	}
	wantSpecs(t, separate, specs)
	for _, receipt := range separate.Receipts {
		if len(receipt.Specs) != 0 || slices.ContainsFunc(receipt.Tests, func(test runner.TestOutcome) bool { return test.Spec != "" }) {
			t.Fatal("default receipts changed shape")
		}
	}
	os.Remove("setup.log")
	os.Remove("teardown.log")

	reports := t.TempDir()
	junitPath, viewPath := filepath.Join(reports, "run.xml"), filepath.Join(reports, "run.html")
	grouped, code, _ := groupRun(t, "tests", "--group", "config", "--junit", junitPath, "--view", viewPath)
	if code != exitFailed || grouped.Outcome != runner.OutcomeFailed || len(grouped.Receipts) != 1 {
		t.Fatalf("code=%d outcome=%s receipts=%d", code, grouped.Outcome, len(grouped.Receipts))
	}
	if counted(t, "setup.log") != 1 || counted(t, "teardown.log") != 1 {
		t.Fatalf("setup ran %d times, teardown %d", counted(t, "setup.log"), counted(t, "teardown.log"))
	}
	wantSpecs(t, grouped, specs)
	receipt := grouped.Receipts[0]
	if filepath.Base(receipt.Spec) != "playwright.config.cjs" || receipt.ExecutedTests != 4 || receipt.SkippedTests != 1 || receipt.FailureCount != 1 {
		t.Fatalf("receipt: %s executed=%d skipped=%d failed=%d", receipt.Spec, receipt.ExecutedTests, receipt.SkippedTests, receipt.FailureCount)
	}
	if slices.ContainsFunc(receipt.Evidence.Command, func(arg string) bool { return strings.HasPrefix(arg, "--workers") }) {
		t.Fatal("the config's own workers were replaced")
	}
	// Two specs hold a test named "total"; only one failed.
	failed := map[string]bool{}
	for _, test := range receipt.Tests {
		if test.Title == "total" {
			failed[filepath.Base(test.Spec)] = test.Status == runner.TestFailed
		}
	}
	if len(failed) != 2 || failed["cart.spec.cjs"] || !failed["discount.spec.cjs"] {
		t.Fatalf("same-named tests were not attributed: %v", failed)
	}
	if len(receipt.Failures) != 1 || filepath.Base(receipt.Failures[0].Spec) != "discount.spec.cjs" || receipt.Failures[0].Class != runner.FailureAssertion {
		t.Fatalf("failures=%+v", receipt.Failures)
	}
	xml, err := os.ReadFile(junitPath)
	if err != nil || strings.Count(string(xml), "<testsuite ") != 3 || strings.Count(string(xml), "<failure ") != 1 || strings.Contains(string(xml), "<error ") ||
		!strings.Contains(string(xml), `classname="tests/discount.spec.cjs"`) {
		t.Fatalf("junit err=%v\n%s", err, xml)
	}
	html, err := os.ReadFile(viewPath)
	if err != nil || !strings.Contains(string(html), "Spec files (3)") || !strings.Contains(string(html), "tests/discount.spec.cjs › total") {
		t.Fatalf("the run page does not name the specs (err=%v)", err)
	}
	var text bytes.Buffer
	printResult(&text, grouped)
	for _, line := range []string{"PASSED       tests/cart.spec.cjs (1 passed, 1 skipped)", "FAILED       tests/discount.spec.cjs (1 passed, 1 failed)", "PASSED       tests/login.spec.cjs (1 passed)"} {
		if !strings.Contains(text.String(), line) {
			t.Fatalf("missing %q in\n%s", line, text.String())
		}
	}
}

func TestGroupConfigNeverPassesASpecWithoutAnOutcome(t *testing.T) {
	groupedSuite(t)
	if err := os.Remove("tests/discount.spec.cjs"); err != nil {
		t.Fatal(err)
	}

	result, code, _ := groupRun(t, "tests", "--group", "config")
	if code != exitPassed || !result.Complete {
		t.Fatalf("the passing control did not pass: code=%d", code)
	}

	// A title filter that matches nothing in one spec is an error for it.
	result, code, _ = groupRun(t, "tests", "--group", "config", "--grep", "name")
	if code != exitIncomplete || result.Receipts[0].Status != runner.StatusError {
		t.Fatalf("code=%d status=%s", code, result.Receipts[0].Status)
	}
	wantSpecs(t, result, map[string]runner.ReceiptStatus{"cart.spec.cjs": "error", "login.spec.cjs": "passed"})

	// So is a requested line without a test, beside one that has one.
	result, code, _ = groupRun(t, "tests/cart.spec.cjs:2", "tests/cart.spec.cjs:99", "tests/login.spec.cjs", "--group", "config")
	if code != exitIncomplete || result.Receipts[0].ExecutedTests != 2 {
		t.Fatalf("code=%d executed=%d", code, result.Receipts[0].ExecutedTests)
	}
	wantSpecs(t, result, map[string]runner.ReceiptStatus{"cart.spec.cjs": "error", "login.spec.cjs": "passed"})

	// A failed globalTeardown belongs to no spec, so none can pass.
	writeTestFile(t, "break-teardown", "")
	result, code, _ = groupRun(t, "tests", "--group", "config")
	if code != exitIncomplete {
		t.Fatalf("code=%d", code)
	}
	wantSpecs(t, result, map[string]runner.ReceiptStatus{"cart.spec.cjs": "error", "login.spec.cjs": "error"})
	os.Remove("break-teardown")

	// Playwright stops at maxFailures and never starts the last spec.
	writeTestFile(t, "playwright.config.cjs", `module.exports = {testDir: './tests', workers: 1, maxFailures: 1};`)
	writeTestFile(t, "tests/a.spec.cjs", `const {test, expect} = require('@playwright/test');
test('fails', () => expect(1).toBe(2));`)
	junitPath := filepath.Join(t.TempDir(), "run.xml")
	result, code, _ = groupRun(t, "tests", "--group", "config", "--junit", junitPath)
	if code != exitIncomplete || result.Outcome != runner.OutcomeIncomplete || result.Receipts[0].Status != runner.StatusFailed || result.Receipts[0].FailureCount != 1 {
		t.Fatalf("code=%d outcome=%s status=%s", code, result.Outcome, result.Receipts[0].Status)
	}
	wantSpecs(t, result, map[string]runner.ReceiptStatus{"a.spec.cjs": "failed", "cart.spec.cjs": "error", "login.spec.cjs": "error"})
	if xml, err := os.ReadFile(junitPath); err != nil || strings.Count(string(xml), "<error ") != 2 || strings.Count(string(xml), "<failure ") != 1 {
		t.Fatalf("junit err=%v\n%s", err, xml)
	}

	// A spec that does not load stops the invocation; the result names it.
	writeTestFile(t, "tests/a.spec.cjs", `require('./missing.cjs');`)
	result, code, _ = groupRun(t, "tests", "--group", "config")
	if code != exitIncomplete || result.Receipts[0].Validated {
		t.Fatalf("code=%d validated=%t", code, result.Receipts[0].Validated)
	}
	wantSpecs(t, result, map[string]runner.ReceiptStatus{"a.spec.cjs": "error", "cart.spec.cjs": "error", "login.spec.cjs": "error"})
	for _, spec := range result.Receipts[0].Specs {
		if strings.Contains(spec.Reason, "failed to load") != (filepath.Base(spec.Spec) == "a.spec.cjs") {
			t.Fatalf("%s: %q", spec.Spec, spec.Reason)
		}
	}
}

func TestGroupConfigTimeoutBoundsTheWholeGroup(t *testing.T) {
	groupedSuite(t)
	writeTestFile(t, "tests/login.spec.cjs", `const {test} = require('@playwright/test');
test('waits', async () => { test.setTimeout(0); await new Promise(resolve => setTimeout(resolve, 60000)); });`)
	result, code, _ := groupRun(t, "tests", "--group", "config", "--timeout", "4s")
	if code != exitIncomplete || len(result.Receipts) != 1 || result.TimedOut != 1 || result.DurationMS > 30000 {
		t.Fatalf("code=%d timedOut=%d duration=%d", code, result.TimedOut, result.DurationMS)
	}
	wantSpecs(t, result, map[string]runner.ReceiptStatus{"cart.spec.cjs": "timed_out", "discount.spec.cjs": "timed_out", "login.spec.cjs": "timed_out"})
	if !strings.Contains(result.Receipts[0].Error, "whole group of 3 specs") || len(result.Receipts[0].Tests) != 0 {
		t.Fatalf("error=%q tests=%d", result.Receipts[0].Error, len(result.Receipts[0].Tests))
	}

	for _, bound := range []struct {
		args []string
		want string
	}{{nil, "5m0s"}, {[]string{"--timeout", "20m"}, "20m0s"}, {[]string{"--timeout", "20m", "--deadline", "3m"}, "3m0s"}} {
		var stdout, stderr bytes.Buffer
		if code := run(append([]string{"plan", "tests", "--group", "config"}, bound.args...), &stdout, &stderr); code != 0 {
			t.Fatalf("code=%d stderr=%s", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "one invocation for 3 spec(s), at most "+bound.want+" for all of them") {
			t.Fatalf("the plan does not state the bound %s:\n%s", bound.want, stdout.String())
		}
	}
}

func TestGroupConfigKeepsConfigsAndProjectsApart(t *testing.T) {
	groupedSuite(t)
	// A second package has its own config; both hold a cart.spec.cjs.
	writeTestFile(t, "shop/package.json", `{"devDependencies":{"@playwright/test":"*"}}`)
	writeTestFile(t, "shop/setup.cjs", `module.exports = async () => require('node:fs').appendFileSync(__dirname + '/setup.log', 'x');`)
	writeTestFile(t, "shop/playwright.config.cjs", `module.exports = {testDir: './e2e', globalSetup: './setup.cjs', projects: [
  {name: 'auth', testMatch: /.*\.setup\.cjs/},
  {name: 'desktop', dependencies: ['auth'], testMatch: /.*\.spec\.cjs/},
  {name: 'phone', testMatch: /cart\.spec\.cjs/},
]};`)
	writeTestFile(t, "shop/e2e/auth.setup.cjs", `const {test} = require('@playwright/test'); test('sign in', () => {});`)
	writeTestFile(t, "shop/e2e/cart.spec.cjs", `const {test, expect} = require('@playwright/test');
test('mode', ({}, info) => expect(info.project.name).toBe('desktop'));`)
	writeTestFile(t, "shop/e2e/offer.spec.cjs", `const {test, expect} = require('@playwright/test');
test('offer', () => expect(1).toBe(1));`)

	result, code, _ := groupRun(t, "tests/cart.spec.cjs", "tests/login.spec.cjs", "shop/e2e", "--group", "config")
	if code != exitFailed || len(result.Receipts) != 2 || result.Passed != 1 || result.Failed != 1 {
		t.Fatalf("code=%d receipts=%d passed=%d failed=%d", code, len(result.Receipts), result.Passed, result.Failed)
	}
	if counted(t, "setup.log") != 1 || counted(t, "shop/setup.log") != 1 {
		t.Fatalf("setups ran %d and %d times", counted(t, "setup.log"), counted(t, "shop/setup.log"))
	}
	shop := result.Receipts[1]
	if len(shop.Specs) != 3 || !shop.Specs[2].Unrequested || filepath.Base(shop.Specs[2].Spec) != "auth.setup.cjs" || shop.Specs[0].Status != runner.StatusFailed ||
		shop.Specs[0].ExecutedTests != 2 || shop.Specs[0].FailureCount != 1 || shop.Specs[1].Status != runner.StatusPassed {
		t.Fatalf("specs=%+v", shop.Specs)
	}
	if len(shop.Failures) != 1 || shop.Failures[0].Title != "[phone] mode" {
		t.Fatalf("failures=%+v", shop.Failures)
	}

	// Selected projects narrow the one invocation.
	result, code, _ = groupRun(t, "shop/e2e", "--group", "config", "--config", "shop/playwright.config.cjs", "--project", "desktop")
	if code != exitPassed || len(result.Receipts) != 1 || result.Receipts[0].ExecutedTests != 3 {
		t.Fatalf("code=%d receipts=%+v", code, result.Receipts)
	}
	result, code, _ = groupRun(t, "shop/e2e", "--group", "config", "--project", "desktop", "--project", "phone")
	if code != exitFailed || len(result.Receipts) != 1 || result.Receipts[0].ExecutedTests != 4 || counted(t, "shop/setup.log") != 3 {
		t.Fatalf("code=%d executed=%d setups=%d", code, result.Receipts[0].ExecutedTests, counted(t, "shop/setup.log"))
	}
	// A project that does not select one of the specs leaves it unproven.
	result, code, _ = groupRun(t, "shop/e2e/offer.spec.cjs", "tests/login.spec.cjs", "--group", "config", "--config", "shop/playwright.config.cjs", "--project", "desktop")
	if code != exitIncomplete {
		t.Fatalf("code=%d", code)
	}
	if got := specStatuses(result); got["login.spec.cjs"] != runner.StatusError {
		t.Fatalf("specs=%v", got)
	}
}

func TestGroupConfigListsUnselectedChangedSpecs(t *testing.T) {
	groupedSuite(t)
	git := func(args ...string) {
		t.Helper()
		command := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		if err := command.Run(); err != nil {
			t.Fatalf("git %s: %v", args[0], err)
		}
	}
	writeTestFile(t, ".gitignore", "node_modules\n*.log\ntest-results\n")
	git("init", "-q")
	git("add", ".")
	git("commit", "-qm", "base")
	writeTestFile(t, "tests/login.spec.cjs", `const {test, expect} = require('@playwright/test');
test('name', () => expect('ada').toBe('ada'));
`)
	writeTestFile(t, "other/extra.spec.cjs", `require('@playwright/test').test('outside testDir', () => {});`)
	result, code, _ := groupRun(t, "--changed-since", "HEAD", "--group", "config")
	if code != exitPassed || len(result.NotSelected) != 1 || filepath.Base(result.NotSelected[0].Input) != "extra.spec.cjs" {
		t.Fatalf("code=%d notSelected=%+v", code, result.NotSelected)
	}
	wantSpecs(t, result, map[string]runner.ReceiptStatus{"login.spec.cjs": "passed", "extra.spec.cjs": "not_selected"})
}

func TestGroupConfigRefusesSingleSpecEvidence(t *testing.T) {
	t.Chdir(t.TempDir())
	writeTestFile(t, "a.spec.cjs", "")
	for _, args := range [][]string{
		{"--sdk"}, {"--target", "web:shop"}, {"--isolation-check"}, {"--verify", "checks.json"}, {"--agent-provenance", "record.json"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(append([]string{"run", "a.spec.cjs", "--group", "config"}, args...), &stdout, &stderr); code != exitUsage || !strings.Contains(stderr.String(), "--group config") {
			t.Fatalf("%v: code=%d stderr=%s", args, code, stderr.String())
		}
	}
	writeTestFile(t, ".9lives/config.json", `{"version":1,"run":{"targets":["web:shop"]}}`)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"plan", "a.spec.cjs", "--group", "config"}, &stdout, &stderr); code != exitUsage || !strings.Contains(stderr.String(), "run.targets") {
		t.Fatalf("code=%d stderr=%s", code, stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"plan", "a.spec.cjs", "--group", "folder"}, &stdout, &stderr); code != exitUsage || !strings.Contains(stderr.String(), "spec or config") {
		t.Fatalf("code=%d stderr=%s", code, stderr.String())
	}
}

func TestGroupConfigIsIncompleteWhenTestsOfAFailedSpecNeverRan(t *testing.T) {
	groupedSuite(t)
	writeTestFile(t, "tests/login.spec.cjs", `const {test, expect} = require('@playwright/test');
test('fails', () => expect(1).toBe(2));
test('pending', () => expect(1).toBe(1));
test.skip('explicit', () => {});`)
	stopping := `module.exports = {testDir: './tests', workers: 1, maxFailures: 1};`
	serial := `const {test, expect} = require('@playwright/test');
test.describe.serial('order', () => {
  test('fails', () => expect(1).toBe(2));
  test('pending', () => {});
  test.skip('explicit', () => {});
});`
	for _, mode := range []string{"maxFailures", "serial"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "maxFailures" {
				writeTestFile(t, "playwright.config.cjs", stopping)
			} else {
				writeTestFile(t, "playwright.config.cjs", groupedConfig)
				writeTestFile(t, "tests/login.spec.cjs", serial)
			}
			junitPath, viewPath := filepath.Join(t.TempDir(), "run.xml"), filepath.Join(t.TempDir(), "run.html")
			result, code, _ := groupRun(t, "tests/cart.spec.cjs", "tests/login.spec.cjs", "--group", "config", "--junit", junitPath, "--view", viewPath)
			if code != exitIncomplete || result.Outcome != runner.OutcomeIncomplete || result.Failed != 1 {
				t.Fatalf("code=%d outcome=%s failed=%d", code, result.Outcome, result.Failed)
			}
			wantSpecs(t, result, map[string]runner.ReceiptStatus{"cart.spec.cjs": "passed", "login.spec.cjs": "failed"})
			receipt := result.Receipts[0]
			login := receipt.Specs[1]
			if receipt.FailureCount != 1 || len(receipt.Failures) != 1 || receipt.Failures[0].Spec != login.Spec ||
				login.FailureCount != 1 || login.SkippedTests != 2 || login.NotRunTests != 1 || !login.Incomplete || receipt.Specs[0].Incomplete {
				t.Fatalf("failures=%+v specs=%+v", receipt.Failures, receipt.Specs)
			}
			for _, test := range receipt.Tests {
				if test.NotRun != strings.HasSuffix(test.Title, "pending") {
					t.Fatalf("%s: notRun=%t", test.Title, test.NotRun)
				}
			}
			// The failure, the test without an outcome and the author's two
			// skips stay three different things.
			raw, err := os.ReadFile(junitPath)
			xml := string(raw)
			if err != nil || strings.Count(xml, "<failure ") != 1 || strings.Count(xml, "<error ") != 1 || strings.Count(xml, `<error type="not_run"`) != 1 || strings.Count(xml, "<skipped>") != 2 {
				t.Fatalf("junit err=%v\n%s", err, xml)
			}
			if html, err := os.ReadFile(viewPath); err != nil || strings.Count(string(html), ">did not run<") != 1 {
				t.Fatalf("the run page does not mark the test that did not run (err=%v)", err)
			}
			var text bytes.Buffer
			printResult(&text, result)
			if !strings.Contains(text.String(), "tests/login.spec.cjs (1 failed, 1 skipped, 1 did not run)") || !strings.Contains(text.String(), "INCOMPLETE:") {
				t.Fatalf("text:\n%s", text.String())
			}
		})
	}

	// A requested line without a test, beside a proven failure.
	junitPath := filepath.Join(t.TempDir(), "run.xml")
	result, code, _ := groupRun(t, "tests/discount.spec.cjs:2", "tests/discount.spec.cjs:99", "--group", "config", "--junit", junitPath)
	if code != exitIncomplete || result.Receipts[0].Specs[0].Status != runner.StatusFailed || !result.Receipts[0].Specs[0].Incomplete {
		t.Fatalf("code=%d specs=%+v", code, result.Receipts[0].Specs)
	}
	if xml, err := os.ReadFile(junitPath); err != nil || strings.Count(string(xml), "<failure ") != 1 || !strings.Contains(string(xml), "requested line 99") {
		t.Fatalf("junit err=%v\n%s", err, xml)
	}
}

// Two specs that share a title and an assertion helper fail at one location,
// so only the spec tells their failures apart.
func TestGroupedFailureHeadingsNameTheirSpec(t *testing.T) {
	groupedSuite(t)
	// Locations are given only for files below the working directory as
	// Playwright spells it, without the links of a temporary directory.
	directory, err := os.Getwd()
	if err == nil {
		directory, err = filepath.EvalSymlinks(directory)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(directory)
	writeTestFile(t, "tests/helper.cjs", `const {expect} = require('@playwright/test');
exports.total = value => {
  expect(value).toBe(12);
};`)
	for _, name := range []string{"cart", "login"} {
		writeTestFile(t, "tests/"+name+".spec.cjs", `const {test} = require('@playwright/test');
const {total} = require('./helper.cjs');
test('total', () => total(10));`)
	}
	headings := func(group string) []string {
		t.Helper()
		result, code, _ := groupRun(t, "tests/cart.spec.cjs", "tests/login.spec.cjs", "--group", group)
		if code != exitFailed {
			t.Fatalf("%s: code=%d", group, code)
		}
		var text bytes.Buffer
		printResult(&text, result)
		var found []string
		for _, line := range strings.Split(text.String(), "\n") {
			if strings.Contains(line, "✗") {
				found = append(found, strings.TrimSpace(line))
			}
		}
		slices.Sort(found)
		return found
	}
	const failure = "total  tests/helper.cjs:3  [assertion]"
	if got := headings("config"); !slices.Equal(got, []string{"✗ tests/cart.spec.cjs › " + failure, "✗ tests/login.spec.cjs › " + failure}) {
		t.Fatalf("grouped: %q", got)
	}
	if got := headings("spec"); !slices.Equal(got, []string{"✗ " + failure, "✗ " + failure}) {
		t.Fatalf("default: %q", got)
	}
}

func TestGroupConfigAcceptsRepeatedTests(t *testing.T) {
	groupedSuite(t)
	writeTestFile(t, "playwright.config.cjs", `module.exports = {testDir: './tests', projects: [
  {name: 'auth', testMatch: /sign-in\.setup\.cjs/},
  {name: 'one', dependencies: ['auth'], repeatEach: 2}, {name: 'two'},
]};`)
	writeTestFile(t, "tests/sign-in.setup.cjs", `require('@playwright/test').test('sign in', () => {});`)
	writeTestFile(t, "tests/login.spec.cjs", `const {test} = require('@playwright/test');
test.describe('all', () => { for (const n of [1, 2]) test.describe('row', () => { test('row ' + n, () => {}); }); });`)
	result, code, _ := groupRun(t, "tests/login.spec.cjs", "--group", "config")
	if code != exitPassed || result.Receipts[0].ExecutedTests != 7 || result.Receipts[0].Specs[0].ExecutedTests != 6 {
		t.Fatalf("code=%d receipts=%+v", code, result.Receipts)
	}
}
