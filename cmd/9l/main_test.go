package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

func TestFlagsFirstAllowsFlagsAfterSpecs(t *testing.T) {
	got := flagsFirst([]string{"a.spec.ts", "--workers", "3", "b.spec.ts", "--format=json"}, map[string]bool{"--workers": true, "--format": true})
	want := []string{"--workers", "3", "--format=json", "a.spec.ts", "b.spec.ts"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v want %#v", got, want)
	}
}

func TestRunRejectsMissingSpecs(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"plan"}, &stdout, &stderr); code != 2 {
		t.Fatalf("code=%d stderr=%s", code, stderr.String())
	}
}

func TestPreviewDiffDoesNotUseJSONWriter(t *testing.T) {
	var preview, result bytes.Buffer
	previewDiff(&preview)("line\n", "changed\n")
	if preview.Len() == 0 || result.Len() != 0 || !bytes.Contains(preview.Bytes(), []byte("+++ verified candidate")) {
		t.Fatalf("preview=%q result=%q", preview.String(), result.String())
	}
}

func TestNativeRunTimeoutReadsPositiveEnvironmentOverride(t *testing.T) {
	t.Setenv("NINELIVES_RUN_TIMEOUT", "17")
	if got := nativeRunTimeout(); got.String() != "17s" {
		t.Fatalf("timeout=%s", got)
	}
	t.Setenv("NINELIVES_RUN_TIMEOUT", "not-a-duration")
	if got := nativeRunTimeout(); got.String() != "5m0s" {
		t.Fatalf("fallback=%s", got)
	}
}

type nonInterruptibleReader struct{ release <-chan struct{} }

func (r nonInterruptibleReader) Read([]byte) (int, error) {
	<-r.release
	return 0, io.EOF
}

func TestReadTerminalApprovalSelectsCancellationWhenReaderCannotBeClosed(t *testing.T) {
	release := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan bool, 1)
	go func() { result <- readTerminalApproval(ctx, nonInterruptibleReader{release: release}, io.Discard) }()
	cancel()
	select {
	case approved := <-result:
		if approved {
			t.Fatal("canceled approval accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("canceled approval waited for non-interruptible reader")
	}
	close(release)
}

func TestReadTerminalApprovalCancelsBlockedRead(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan bool, 1)
	go func() { result <- readTerminalApproval(ctx, reader, io.Discard) }()
	cancel()
	select {
	case approved := <-result:
		if approved {
			t.Fatal("canceled approval accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("canceled approval remained blocked")
	}
}

func TestReadTerminalApprovalAcceptsOnlyYOrYes(t *testing.T) {
	for input, want := range map[string]bool{"y\n": true, "yes\n": true, "n\n": false} {
		t.Run(input, func(t *testing.T) {
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(writer, input); err != nil {
				t.Fatal(err)
			}
			_ = writer.Close()
			if got := readTerminalApproval(context.Background(), reader, io.Discard); got != want {
				t.Fatalf("got=%v want=%v", got, want)
			}
		})
	}
}

func TestRejectInvalidGoalConfigurationBeforeExecution(t *testing.T) {
	for _, args := range [][]string{
		{"run", "fixture.spec.ts", "--goal-provider", "openai"},
		{"run", "fixture.spec.ts", "--sdk", "--goal-provider", "other"},
		{"run", "fixture.spec.ts", "--sdk", "--goal-provider", "openai", "--goal-script", "fixture.json"},
		{"run", "fixture.spec.ts", "--sdk", "--goal-provider", "openai", "--goal-max-actions", "0"},
		{"run", "fixture.spec.ts", "--sdk", "--goal-provider", "openai", "--goal-max-cost-micros", "1"},
		{"run", "fixture.spec.ts", "--sdk", "--goal-model", "fixture"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 2 || stdout.Len() != 0 {
			t.Fatalf("invalid goal config executed: code %d", code)
		}
	}
}

func TestRejectInvalidSkipPinsBeforeExecution(t *testing.T) {
	for _, args := range [][]string{
		{"run", "fixture.spec.ts", "--pin-skip", "tests/a.spec.ts › skipped"},
		{"run", "fixture.spec.ts", "--sdk", "--pin-skip", "no separator"},
		{"run", "fixture.spec.ts", "--sdk", "--pin-skip", "tests/a.spec.ts › two\nlines"},
		{"run", "fixture.spec.ts", "--sdk", "--pin-skip", " tests/a.spec.ts › padded"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "pin-skip") {
			t.Fatalf("invalid skip pin executed: code %d %q", code, stderr.String())
		}
	}
}

func TestPrintResultShowsWhyAJobDidNotPass(t *testing.T) {
	var out bytes.Buffer
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomeIncomplete, Errors: 2, Receipts: []runner.Receipt{
		{Status: runner.StatusPassed, Spec: "tests/ok.spec.ts"},
		{Status: runner.StatusError, Spec: ".context/a.spec.ts", Error: "Playwright found no tests in this spec\n\x1b[31mtestDir"},
		{Status: runner.StatusError, Spec: "tests/long.spec.ts", Error: strings.Repeat("x", 400)},
	}})
	text := out.String()
	if !strings.Contains(text, "  ERROR    .context/a.spec.ts\n           Playwright found no tests in this spec  [31mtestDir\n") ||
		!strings.Contains(text, "           "+strings.Repeat("x", 299)+"…\n") || strings.Count(text, "\n") != 7 {
		t.Fatalf("text summary:\n%s", text)
	}
}

func TestPrintResultShowsTheFailureSummaryWithoutDetails(t *testing.T) {
	id := strings.Repeat("c2", 32)
	var out bytes.Buffer
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomeFailed, Failed: 1, Complete: true, Receipts: []runner.Receipt{{
		Status: runner.StatusFailed, Spec: "tests/pay.spec.ts", FailureCount: 22,
		FailureSummary: &runner.FailureSummary{Stop: runner.StopTestFailed, FailedTests: 22, TestsTruncated: true, Tests: []runner.FailedTestSummary{
			{TestID: id, Class: runner.FailureSetup, Status: "failed", Step: "assertion", Operation: "assert-text", Reason: "assertion_failed", Setup: runner.SetupBlocked},
			{TestID: id, Class: runner.FailureActionTimeout, Status: "failed", Step: "action", Operation: "open", Reason: "operation_timeout", Setup: runner.SetupUnknown, SetupPhase: "gateway"},
			{TestID: id, Class: runner.FailureTimeout, Status: "timedOut", Step: "browser"},
			{Class: runner.FailureAssertion, Status: "failed", Step: "assertion"},
		}},
	}}})
	want := "  FAILED   tests/pay.spec.ts\n" +
		"           ✗ test c2c2c2c2c2c2 [setup] in assert-text: assertion_failed (setup blocked)\n" +
		"           ✗ test c2c2c2c2c2c2 [action-timeout] in open: operation_timeout (setup unknown) in phase gateway\n" +
		"           ✗ test c2c2c2c2c2c2 [timeout] timed out in a failed browser step\n" +
		"           ✗ test [assertion] in a failed assertion step\n" +
		"           … 18 more failed test(s) not listed\n"
	tip := "           --failure-details adds each failed test's title, line and error\n"
	// Captured output ends with the facts. The tip is for a terminal.
	if !strings.HasSuffix(out.String(), want+"  FAILED: every planned job ran and at least one test failed\n") || strings.Contains(out.String(), tip) {
		t.Fatalf("text summary:\n%s", out.String())
	}
	atTerminal(t)
	out.Reset()
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomeFailed, Failed: 1, Complete: true, Receipts: []runner.Receipt{{
		Status: runner.StatusFailed, Spec: "tests/pay.spec.ts", FailureCount: 22,
		FailureSummary: &runner.FailureSummary{Stop: runner.StopTestFailed, FailedTests: 22, TestsTruncated: true, Tests: []runner.FailedTestSummary{
			{Class: runner.FailureAssertion, Status: "failed", Step: "assertion"},
		}},
	}}})
	if !strings.Contains(out.String(), "           … 21 more failed test(s) not listed\n"+tip) {
		t.Fatalf("terminal summary:\n%s", out.String())
	}
	// Detailed failures already name each test; the summary is not repeated.
	out.Reset()
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomeFailed, Failed: 1, Complete: true, Receipts: []runner.Receipt{{
		Status: runner.StatusFailed, Spec: "tests/pay.spec.ts", FailureCount: 1,
		Failures:       []runner.TestFailure{{Title: "pays", Class: runner.FailureAssertion}},
		FailureSummary: &runner.FailureSummary{Stop: runner.StopTestFailed, FailedTests: 1, Tests: []runner.FailedTestSummary{{TestID: id, Class: runner.FailureAssertion}}},
	}}})
	if strings.Contains(out.String(), "c2c2c2") || strings.Contains(out.String(), "--failure-details") {
		t.Fatalf("summary repeated beside details:\n%s", out.String())
	}
}

func TestPrintResultNamesEachFailedTestAndItsContext(t *testing.T) {
	errorContext := filepath.Join(t.TempDir(), "test-results", "login", "error-context.md")
	var out bytes.Buffer
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomeFailed, Failed: 1, Complete: true, Receipts: []runner.Receipt{{
		Status: runner.StatusFailed, Spec: "tests/login.spec.ts", FailureCount: 1,
		Failures: []runner.TestFailure{{
			Title: "login › renamed button", Location: "tests/login.spec.ts:9", Class: runner.FailureActionTimeout,
			Message:     "TimeoutError: locator.click: Timeout 1500ms exceeded.\nCall log:\n  - waiting for getByRole('button', { name: 'Login' })\n  - second\n  - third",
			Attachments: []runner.TestAttachment{{Name: "error-context", Path: errorContext}},
		}, {Title: "login › other", Class: runner.FailureOther, Message: "Error: boom"}, {
			Title: "cart › count", Class: runner.FailureAssertion,
			Message: "Error: expect(locator).toHaveText(expected) failed\n\nLocator: getByRole('status')\nExpected: \"3 items\"\nReceived: \"2 items\"\nTimeout: 5000ms\n\nCall log:\n  - Expect \"toHaveText\" with timeout 5000ms\n  - waiting for getByRole('status')",
		}},
	}}})
	want := "  FAILED   tests/login.spec.ts\n" +
		"           ✗ login › renamed button  tests/login.spec.ts:9  [action-timeout]\n" +
		"             TimeoutError: locator.click: Timeout 1500ms exceeded.\n" +
		"             - waiting for getByRole('button', { name: 'Login' })\n" +
		"             - second\n" +
		"             context: " + displayPath(errorContext) + "\n" +
		"           ✗ login › other\n" +
		"             Error: boom\n" +
		"           ✗ cart › count  [assertion]\n" +
		"             Error: expect(locator).toHaveText(expected) failed\n" +
		"             Locator: getByRole('status')\n" +
		"             Expected: \"3 items\"\n" +
		"             Received: \"2 items\"\n" +
		"  Attachments are Playwright's own files; the project's next run may delete them. --keep-attachments copies them into the receipt.\n"
	if !strings.Contains(out.String(), want) {
		t.Fatalf("text summary:\n%s", out.String())
	}
}

func TestPrintResultExplainsSkippedInputs(t *testing.T) {
	var out bytes.Buffer
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomeIncomplete, PlannedJobs: 1, Passed: 1, SkippedInputs: 1,
		Skipped:  []runner.Skipped{{Input: "tests/missing.spec.ts", Reason: "no matching files"}},
		Receipts: []runner.Receipt{{Status: runner.StatusPassed, Spec: "tests/ok.spec.ts"}}})
	if !strings.Contains(out.String(), "  SKIP     tests/missing.spec.ts — no matching files\n  INCOMPLETE: 1 input(s) were skipped and not run; a skipped input is never a pass\n") {
		t.Fatalf("text summary:\n%s", out.String())
	}
}

func TestProviderNoneKeepsHealingOfflineWithAnAgentCLIInstalled(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell stand-in for an agent CLI")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("NINELIVES_PROVIDER", "")
	if provider, err := resolveHealProvider("", "", ""); err != nil || provider == nil || provider.Name() != "claude" {
		t.Fatalf("auto-detection: %v %v", provider, err)
	}
	if provider, err := resolveHealProvider("none", "", ""); err != nil || provider != nil {
		t.Fatalf("--provider none: %v %v", provider, err)
	}
	t.Setenv("NINELIVES_PROVIDER", "none")
	if provider, err := resolveHealProvider("", "", ""); err != nil || provider != nil {
		t.Fatalf("NINELIVES_PROVIDER=none: %v %v", provider, err)
	}
	if provider, err := resolveHealProvider("claude", "", ""); err != nil || provider == nil {
		t.Fatalf("an explicit flag overrides the environment: %v %v", provider, err)
	}
}

func TestPrintPlanShowsTheTestSelection(t *testing.T) {
	var out bytes.Buffer
	printPlan(&out, runner.Plan{RunID: "run-x", Jobs: []runner.Job{{Spec: "tests/a.spec.ts", Adapter: "playwright", Selection: `line 12, --grep "login"`}}}, "text")
	if !strings.Contains(out.String(), "  RUN  tests/a.spec.ts [playwright] (line 12, --grep \"login\")\n") {
		t.Fatalf("plan:\n%s", out.String())
	}
}

func TestReporterListKeepsJSONForEvidence(t *testing.T) {
	if got, err := reporterList("html, list, ./reporters/slack.ts, @acme/reporter"); err != nil || strings.Join(got, ",") != "html,list,./reporters/slack.ts,@acme/reporter" {
		t.Fatalf("got=%v err=%v", got, err)
	}
	for _, bad := range []string{"json", "html,json", "html --grep x", "../reporter.js", ""} {
		got, err := reporterList(bad)
		if bad == "" {
			if err != nil || got != nil {
				t.Fatalf("empty: %v %v", got, err)
			}
			continue
		}
		if err == nil {
			t.Errorf("%q accepted as %v", bad, got)
		}
	}
}

func TestUsageNamesEveryMCPTool(t *testing.T) {
	var out bytes.Buffer
	usage(&out)
	for _, tool := range mcpTools {
		if name := tool["name"].(string); !strings.Contains(out.String(), name) {
			t.Errorf("usage omits MCP tool %s", name)
		}
	}
}

func TestAutoDetectSettingKeepsHealingOfflineUnlessAProviderIsNamed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell stand-in for an agent CLI")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("NINELIVES_PROVIDER", "")
	t.Setenv("NINELIVES_AUTODETECT_PROVIDER", "off")
	if provider, err := resolveHealProvider("", "", ""); err != nil || provider != nil {
		t.Fatalf("auto-detected with the setting off: %v %v", provider, err)
	}
	if notice := offlineNotice(""); !strings.Contains(notice, "auto-detection is off") {
		t.Fatalf("notice=%q", notice)
	}
	if provider, err := resolveHealProvider("claude", "", ""); err != nil || provider == nil {
		t.Fatalf("named provider: %v %v", provider, err)
	}
	t.Setenv("NINELIVES_AUTODETECT_PROVIDER", "sometimes")
	if _, err := resolveHealProvider("", "", ""); err == nil {
		t.Fatal("invalid setting accepted")
	}
}

func TestProjectNamesAreBounded(t *testing.T) {
	var names projectNames
	for _, bad := range []string{"", "  ", "a\nb", strings.Repeat("x", 129)} {
		if names.Set(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for i := 0; i < 16; i++ {
		if err := names.Set(fmt.Sprintf("p%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if names.Set("one too many") == nil {
		t.Fatal("17th project accepted")
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"run", "x.spec.ts", "--config", "missing.config.ts"}, &stdout, &stderr); code != exitUsage || !strings.Contains(stderr.String(), "--config must name an existing") {
		t.Fatalf("missing config: %d %q", code, stderr.String())
	}
}

func TestPrintResultShowsTestAnnotationsButNotBuiltinPins(t *testing.T) {
	var out bytes.Buffer
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomePassed, Complete: true, Passed: 1, Receipts: []runner.Receipt{{
		Status: runner.StatusPassed, Spec: "tests/icons.spec.ts",
		Annotations: []runner.TestAnnotation{{Test: "known bug", Type: "fail"}, {Test: "returns early", Type: "icon-font", Description: "0 visible icon(s)"}},
	}}})
	if !strings.Contains(out.String(), "  PASSED   tests/icons.spec.ts\n           note  returns early — icon-font: 0 visible icon(s)\n") || strings.Contains(out.String(), "known bug") {
		t.Fatalf("text summary:\n%s", out.String())
	}
}

// Playwright 1.64 annotates every test of a serial block with serial; a
// serial suite must not print a note per test. abort carries the author's
// message, so it is still shown.
func TestPrintResultHidesSerialAnnotations(t *testing.T) {
	var out bytes.Buffer
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomePassed, Complete: true, Passed: 3, Receipts: []runner.Receipt{{
		Status: runner.StatusPassed, Spec: "tests/checkout.spec.ts",
		Annotations: []runner.TestAnnotation{
			{Test: "checkout › add to cart", Type: "serial"},
			{Test: "checkout › pay", Type: "serial"},
			{Test: "checkout › pay", Type: "abort", Description: "payment sandbox down"},
		},
	}}})
	if strings.Contains(out.String(), "serial") || !strings.Contains(out.String(), "note  checkout › pay — abort: payment sandbox down\n") {
		t.Fatalf("text summary:\n%s", out.String())
	}
	if strings.Contains(out.String(), "more may have been left out") {
		t.Fatalf("cap notice without a full receipt:\n%s", out.String())
	}
}

// Built-in annotations give way to the tests' own, so only a truncated
// receipt full of the tests' own annotations may have left some out, and
// says so; one that lists every annotation says nothing.
func TestPrintResultSaysWhenTheTestsOwnAnnotationsFillTheCap(t *testing.T) {
	notice := "the receipt keeps at most 100 of the tests' own annotations per job; more may have been left out\n"
	summary := func(builtin, own int, truncated bool) string {
		annotations := []runner.TestAnnotation{}
		for i := 0; i < builtin; i++ {
			annotations = append(annotations, runner.TestAnnotation{Test: fmt.Sprintf("step %d", i), Type: "serial"})
		}
		for i := 0; i < own; i++ {
			annotations = append(annotations, runner.TestAnnotation{Test: fmt.Sprintf("returns early %d", i), Type: "returned-early"})
		}
		var out bytes.Buffer
		printResult(&out, runner.RunSummary{Outcome: runner.OutcomePassed, Complete: true, Passed: 1, Receipts: []runner.Receipt{{
			Status: runner.StatusPassed, Spec: "tests/checkout.spec.ts", Annotations: annotations, AnnotationsTruncated: truncated,
		}}})
		return out.String()
	}
	if got := summary(0, runner.MaxReportedAnnotations, true); !strings.Contains(got, notice) || !strings.Contains(got, "… 80 more annotation(s) in the receipt\n") {
		t.Fatalf("full receipt:\n%s", got)
	}
	if got := summary(0, runner.MaxReportedAnnotations, false); strings.Contains(got, notice) {
		t.Fatalf("complete receipt:\n%s", got)
	}
	if got := summary(runner.MaxReportedAnnotations-1, 1, true); strings.Contains(got, notice) {
		t.Fatalf("receipt filled by built-ins:\n%s", got)
	}
}

// --keep-attachments that found nothing to copy says so; without the flag,
// or when the failures are not listed, nothing is claimed.
func TestPrintResultSaysWhenKeepAttachmentsFoundNothing(t *testing.T) {
	line := "           --keep-attachments: the listed failures referenced no attachment files\n"
	var out bytes.Buffer
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomeFailed, Failed: 1, Complete: true, Receipts: []runner.Receipt{
		{Status: runner.StatusFailed, Spec: "tests/pin.spec.ts", FailureCount: 1, KeepAttachments: true, Failures: []runner.TestFailure{{Title: "pinned", ExpectedStatus: "failed", Status: "passed"}}},
		{Status: runner.StatusFailed, Spec: "tests/engine.spec.ts", FailureCount: 1, KeepAttachments: true},
		{Status: runner.StatusFailed, Spec: "tests/plain.spec.ts", FailureCount: 1, Failures: []runner.TestFailure{{Title: "plain"}}},
	}})
	if strings.Count(out.String(), line) != 1 || !strings.Contains(out.String(), "tests/pin.spec.ts\n           ⚠") {
		t.Fatalf("text summary:\n%s", out.String())
	}
}

// A passed job whose tests reported no assertion step says so in the text
// output; a job whose tests all asserted something adds nothing.
func TestPrintResultFlagsPassedTestsWithoutAssertionSteps(t *testing.T) {
	var out bytes.Buffer
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomePassed, Complete: true, Passed: 2, Receipts: []runner.Receipt{
		{Status: runner.StatusPassed, Spec: "tests/api.spec.ts", ExecutedTests: 3, ReportedAssertions: 4, PassedWithoutAssertions: 1},
		{Status: runner.StatusPassed, Spec: "tests/shop.spec.ts", ExecutedTests: 1, ReportedAssertions: 2},
	}})
	if !strings.Contains(out.String(), "  PASSED   tests/api.spec.ts\n           1 passed test(s) reported no assertion step") || strings.Count(out.String(), "reported no assertion step") != 1 {
		t.Fatalf("unexpected output:\n%s", out.String())
	}
}

// Results Playwright relabeled while the test ran are printed under the job:
// a failure that counts as expected only through a runtime test.fail(), and a
// skip after a passed assertion step, which can come from a hook or fixture, so
// the line does not say that the body ran. Clean jobs add nothing.
func TestPrintResultFlagsResultsRelabeledAtRunTime(t *testing.T) {
	var out bytes.Buffer
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomePassed, Complete: true, Passed: 2, Receipts: []runner.Receipt{
		{Status: runner.StatusPassed, Spec: "tests/hooks.spec.ts", ExecutedTests: 2, SkippedTests: 1, RuntimeExpectedFailures: 1, SkippedAfterAssertions: 1},
		{Status: runner.StatusPassed, Spec: "tests/shop.spec.ts", ExecutedTests: 1, ReportedAssertions: 2},
	}})
	want := "  PASSED   tests/hooks.spec.ts\n           1 failed test(s) count as expected only because test.fail() ran during the test; Playwright reports them green\n           1 skipped test(s) had already reported a passed assertion step before the skip\n  PASSED   tests/shop.spec.ts\n"
	if !strings.Contains(out.String(), want) || strings.Count(out.String(), "test.fail() ran") != 1 {
		t.Fatalf("unexpected output:\n%s", out.String())
	}
}

func TestPrintResultMarksAnExpectedFailureThatPassed(t *testing.T) {
	var out bytes.Buffer
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomeFailed, Failed: 1, Complete: true, Receipts: []runner.Receipt{{
		Status: runner.StatusFailed, Spec: "tests/pins.spec.ts", FailureCount: 1,
		Failures: []runner.TestFailure{{Title: "pin: fix landed", Location: "tests/pins.spec.ts:15", Message: "Expected to fail, but passed.", ExpectedStatus: "failed", Status: "passed"}},
	}}})
	want := "  FAILED   tests/pins.spec.ts\n" +
		"           ⚠ pin: fix landed  tests/pins.spec.ts:15\n" +
		"             Expected to fail, but passed.\n"
	if !strings.Contains(out.String(), want) {
		t.Fatalf("text summary:\n%s", out.String())
	}
}

// --retries reaches every planned job as Playwright's own flag, so 0 with
// --attempts gives Go the whole retry policy; target jobs already run without
// retries and refuse it.
func TestPlanPassesRetriesThroughAndRefusesThemWithTargets(t *testing.T) {
	project := proveProject(t)
	spec := filepath.Join(project, "tests/shop.spec.ts")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"plan", "--retries", "0", "--format", "json", spec}, &stdout, &stderr); code != 0 {
		t.Fatalf("plan: code=%d stderr=%s", code, stderr.String())
	}
	var plan runner.Plan
	if err := json.Unmarshal(stdout.Bytes(), &plan); err != nil || len(plan.Jobs) != 1 || !slices.Contains(plan.Jobs[0].Command, "--retries=0") {
		t.Fatalf("plan lacks --retries=0: %s %v", stdout.String(), err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"plan", "--format", "json", spec}, &stdout, &stderr); code != 0 || strings.Contains(stdout.String(), "--retries") {
		t.Fatalf("unset --retries must leave the project's setting: code=%d %s", code, stdout.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"plan", "--sdk", "--target", "web:shop", "--retries", "1", spec}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "cannot be combined with --retries") {
		t.Fatalf("targets with retries: code=%d stderr=%s", code, stderr.String())
	}
	// A target project exists only in the SDK engine, so naming one selects
	// that engine whether or not --sdk is typed.
	for _, flags := range [][]string{{"--sdk", "--target", "web:shop"}, {"--target", "web:shop"}} {
		stdout.Reset()
		stderr.Reset()
		var plan runner.Plan
		if code := run(append(append([]string{"plan", "--format", "json"}, flags...), spec), &stdout, &stderr); code != 0 || json.Unmarshal(stdout.Bytes(), &plan) != nil ||
			len(plan.Jobs) != 1 || plan.Jobs[0].Adapter != "playwright-sdk" || plan.Jobs[0].Target != "web:shop" {
			t.Fatalf("%v: code=%d jobs=%+v stderr=%s", flags, code, plan.Jobs, stderr.String())
		}
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"plan", "--target", "web:shop", "--project", "chromium", spec}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "--target cannot be combined with --project") {
		t.Fatalf("target with project: code=%d stderr=%s", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	for _, value := range []string{"11", "-1", "-2"} {
		stdout.Reset()
		stderr.Reset()
		if code := run([]string{"plan", "--retries=" + value, spec}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "retries must be between 0 and 10") {
			t.Fatalf("retries %s: code=%d stderr=%s", value, code, stderr.String())
		}
	}
}

// A job whose tests passed only on a Playwright retry says so, so a flaky
// pass is not read as a clean one.
func TestPrintResultFlagsFlakyPasses(t *testing.T) {
	var out bytes.Buffer
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomePassed, Complete: true, Passed: 2, Receipts: []runner.Receipt{
		{Status: runner.StatusPassed, Spec: "tests/flaky.spec.ts", ExecutedTests: 2, FlakyTests: 1},
		{Status: runner.StatusPassed, Spec: "tests/clean.spec.ts", ExecutedTests: 2},
	}})
	if !strings.Contains(out.String(), "  PASSED   tests/flaky.spec.ts\n           1 test(s) passed only on a Playwright retry inside this attempt\n") || strings.Count(out.String(), "Playwright retry") != 1 {
		t.Fatalf("unexpected output:\n%s", out.String())
	}
}

func TestPrintResultExplainsTargetSetupClassifications(t *testing.T) {
	var out bytes.Buffer
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomeFailed, Failed: 1, Passed: 1, Complete: true, Receipts: []runner.Receipt{
		{Status: runner.StatusFailed, Spec: "tests/planner.spec.ts", ExecutedTests: 2, FailureCount: 2, TargetSetup: []runner.TargetSetup{
			{TestID: "a", Classification: runner.SetupBlocked, Reason: "device-locked", Stage: runner.SetupStageRecheck},
			{TestID: "b", Classification: runner.SetupDirty, Reason: "extra-window", Stage: runner.SetupStageOpen, Recovery: &runner.SetupRecovery{Method: "back", Presses: 3, Restored: false}},
		}},
		{Status: runner.StatusPassed, Spec: "tests/coherence.spec.ts", ExecutedTests: 1, TargetSetup: []runner.TargetSetup{
			{TestID: "c", Classification: runner.SetupDirty, Reason: "ime-showing", Stage: runner.SetupStageOpen, Recovery: &runner.SetupRecovery{Method: "back", Presses: 1, Restored: true}},
		}},
	}})
	for _, want := range []string{
		"           setup blocked: device-locked (rechecked after a failed assertion); inconclusive, not an application failure\n",
		"           setup dirty: extra-window (before any application operation); back recovery did not restore the baseline after 3 press(es); inconclusive, not an application failure\n",
		"  PASSED   tests/coherence.spec.ts\n           setup dirty: ime-showing (before any application operation); back recovery restored the baseline after 1 press(es), the test ran from it\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	if got := setupSummary(runner.TargetSetup{Classification: runner.SetupUnknown, Reason: "device-state-unknown", Stage: runner.SetupStageRecheck}); got != "setup unknown: device-state-unknown (rechecked after a failed assertion); the device state could not be determined, so the failure is inconclusive" {
		t.Fatalf("unexpected unknown summary: %s", got)
	}
	for setup, want := range map[runner.TargetSetup]string{
		{Classification: runner.SetupUnknown, Reason: "device-state-unknown", Stage: runner.SetupStageOpen, Phase: "session"}: "setup unknown: device-state-unknown (before any application operation, in the open phase session); the driver could not complete this phase of open, so the failure is inconclusive",
		{Classification: runner.SetupMismatch, Reason: "build-installed", Stage: runner.SetupStageOpen, Phase: "install"}:     "setup mismatch: build-installed (before any application operation, in the open phase install); inconclusive, not an application failure",
	} {
		if got := setupSummary(setup); got != want {
			t.Fatalf("unexpected phase summary: %s", got)
		}
	}
}

func TestPrintResultExplainsObserverClassificationAndDiagnostics(t *testing.T) {
	var out bytes.Buffer
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomeFailed, Failed: 1, Complete: true, Receipts: []runner.Receipt{{
		Status: runner.StatusFailed, Spec: "tests/picker.spec.ts", ExecutedTests: 1, FailureCount: 1,
		TargetSetup:       []runner.TargetSetup{{TestID: "a", Classification: runner.SetupObserver, Reason: "window-gone-element-displayed", Stage: runner.SetupStageRecheck}},
		TargetDiagnostics: []runner.TargetDiagnostic{{TestID: "a", Operation: "assert-hidden", Reason: "assertion_failed", ElapsedMS: 10012, X: 390, Y: 790, Point: true, ViewportWidth: 1080, ViewportHeight: 2340, WindowsBefore: 2, WindowsAfter: 1, FocusBefore: "app", FocusAfter: "app"}},
	}}})
	for _, want := range []string{
		"           setup observer: window-gone-element-displayed (rechecked after a failed assertion); the accessibility snapshot disagreed with the window manager, an observer staleness rather than an application or gesture failure\n",
		"           diagnostic assert-hidden: assertion_failed after 10012 ms; requested point (390, 790) in a 1080x2340 viewport; app windows at the last mutation 2 (focus app), after the failure 1 (focus app)\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	if got := diagnosticSummary(runner.TargetDiagnostic{Operation: "tap-at", Reason: "deadline", ElapsedMS: 5000, WindowsBefore: -1, WindowsAfter: -1}); got != "diagnostic tap-at: deadline after 5000 ms; app windows at the last mutation not observed, after the failure not observed" {
		t.Fatalf("unexpected minimal summary: %s", got)
	}
}

// A run whose failures mostly ran out of time while jobs ran at once says so
// beside its verdict, which stays FAILED (#381).
func TestPrintResultNamesParallelTimeouts(t *testing.T) {
	var out bytes.Buffer
	failed := runner.RunSummary{Outcome: runner.OutcomeFailed, Failed: 2}
	printResult(&out, failed)
	if strings.Contains(out.String(), "ran out of time") {
		t.Fatalf("hint without the record:\n%s", out.String())
	}
	out.Reset()
	failed.ParallelTimeouts = &runner.ParallelTimeouts{FailedTests: 9, TimedOut: 9, ParallelJobs: 8}
	printResult(&out, failed)
	text := out.String()
	if !strings.Contains(text, "Load: 9 of 9 failed test(s) ran out of time while 8 jobs ran at once. Rerun the failed specs with --workers 1 or --isolation-check") ||
		!strings.Contains(text, "FAILED: every planned job ran and at least one test failed") {
		t.Fatalf("result:\n%s", text)
	}
}

// The layer a driver's probes named is printed under the failed spec in fixed
// words, with what each probe observed, and beside the failed test.
func TestPrintResultNamesTheFailedLayer(t *testing.T) {
	digest := strings.Repeat("a", 64)
	lost := runner.TargetLayer{TestID: digest, Operation: "fill", Reason: "missing_test_id", Layer: runner.LayerAppAccessibility, ProbeMS: 1420,
		Server: "alive", Agent: "alive", Command: "none", LookupBefore: "ok", Control: "absent", Twin: "other-type", Snapshot: "ok", AppTree: "present", AppProcess: "unread"}
	var out bytes.Buffer
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomeFailed, Failed: 1, Complete: true, Receipts: []runner.Receipt{{
		Status: runner.StatusFailed, Spec: "tests/login.spec.ts", ExecutedTests: 1, FailureCount: 1, TargetLayers: []runner.TargetLayer{lost},
		FailureSummary: &runner.FailureSummary{Stop: runner.StopTestFailed, FailedTests: 1, Tests: []runner.FailedTestSummary{{TestID: digest, Class: runner.FailureOther, Status: "failed", Step: "action",
			Operation: "fill", Control: "password", Reason: "missing_test_id", Layer: runner.LayerAppAccessibility, FailedSteps: 1, Attempts: 1}}},
	}}})
	for _, want := range []string{
		"           layer app-accessibility (fill missing_test_id): the app has the control and the OS accessibility tree does not carry it under its identifier; server alive, agent alive, last lookup before the failure ok, control absent, an element of another type where the control was, tree snapshot ok, app's own tree: control present\n",
		"           ✗ test aaaaaaaaaaaa [other] in fill on password: missing_test_id (layer app-accessibility)\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	for _, c := range []struct {
		change func(*runner.TargetLayer)
		want   string
	}{
		{func(l *runner.TargetLayer) {
			l.Agent, l.Control, l.Twin, l.Snapshot, l.AppTree = "unreachable", "unread", "unread", "unread", "unread"
		}, "layer automation (fill missing_test_id): the device agent did not answer; server alive, agent unreachable, last lookup before the failure ok, control unread, tree snapshot unread"},
		{func(l *runner.TargetLayer) { l.Twin, l.Snapshot, l.AppTree = "none", "failed", "unread" }, "layer automation (fill missing_test_id): the device agent answers and could not snapshot the app's tree; server alive, agent alive, last lookup before the failure ok, control absent, nothing where the control was, tree snapshot failed"},
		{func(l *runner.TargetLayer) { l.Twin, l.AppTree = "label", "unread" }, "layer test (fill missing_test_id): the identifier is on screen as a label, not as an identifier; server alive, agent alive, last lookup before the failure ok, control absent, the identifier is on screen as a label, tree snapshot ok"},
		{func(l *runner.TargetLayer) { l.Twin, l.AppTree = "same-type", "unread" }, "layer unknown (fill missing_test_id): the automation answered and the OS tree does not have the control: the app, its accessibility or what the test expected; the probes do not decide which; server alive, agent alive, last lookup before the failure ok, control absent, an element of the same type where the control was, tree snapshot ok"},
		{func(l *runner.TargetLayer) { l.Twin, l.AppTree = "none", "absent" }, "layer app (fill missing_test_id): neither the OS tree nor the app's own tree has the control: the app, or what the test expected of it; server alive, agent alive, last lookup before the failure ok, control absent, nothing where the control was, tree snapshot ok, app's own tree: control absent"},
		{func(l *runner.TargetLayer) {
			l.Command, l.Control, l.Twin, l.AppTree = "failed", "present", "unread", "unread"
		}, "layer unknown (fill missing_test_id): the control is there and the command failed: the agent's error or the control's state; server alive, agent alive, the operation ended on a failed command, last lookup before the failure ok, control present, tree snapshot ok"},
		{func(l *runner.TargetLayer) {
			l.Reason, l.Command, l.Control, l.Twin, l.AppTree, l.AgentCode = "operation_failed", "failed", "present", "unread", "unread", "focusLost"
		}, "layer unknown (fill operation_failed): the control is there and the command failed: the agent's error or the control's state; server alive, agent alive, the operation ended on a failed command, last lookup before the failure ok, control present, tree snapshot ok, agent code focusLost"},
		{func(l *runner.TargetLayer) {
			l.Control, l.Twin, l.AppTree, l.Snapshot = "present", "unread", "unread", "unread"
		}, "layer unknown (fill missing_test_id): the control is there but the tree snapshot was unavailable; server alive, agent alive, last lookup before the failure ok, control present, tree snapshot unread"},
		// An app that does not run is read before the agent that waits for it.
		{func(l *runner.TargetLayer) {
			l.Agent, l.Command, l.Control, l.Twin, l.Snapshot, l.AppTree, l.AppProcess = "unreachable", "failed", "unread", "unread", "unread", "unread", "blocked"
		}, "layer app (fill missing_test_id): the app's main thread did not run: it stayed in one call while it was watched; server alive, agent unreachable, the operation ended on a failed command, last lookup before the failure ok, control unread, tree snapshot unread, app's process blocked"},
		{func(l *runner.TargetLayer) {
			l.Agent, l.Command, l.Control, l.Twin, l.Snapshot, l.AppTree, l.AppProcess = "unreachable", "failed", "unread", "unread", "unread", "unread", "stopped"
		}, "layer app (fill missing_test_id): the app's process is suspended; server alive, agent unreachable, the operation ended on a failed command, last lookup before the failure ok, control unread, tree snapshot unread, app's process stopped"},
		{func(l *runner.TargetLayer) { l.Twin, l.AppTree, l.AppProcess = "none", "unavailable", "gone" }, "layer app (fill missing_test_id): the app has no process: it ended or was ended; server alive, agent alive, last lookup before the failure ok, control absent, nothing where the control was, tree snapshot ok, app's own tree: control unavailable, app's process gone"},
		{func(l *runner.TargetLayer) {
			l.Agent, l.Control, l.Twin, l.Snapshot, l.AppTree, l.AppProcess = "unreachable", "unread", "unread", "unread", "unread", "busy"
		}, "layer unknown (fill missing_test_id): the app's main thread ran the whole time it was watched and the automation did not get its tree: the app's work or the agent; server alive, agent unreachable, last lookup before the failure ok, control unread, tree snapshot unread, app's process busy"},
	} {
		l := lost
		c.change(&l)
		l.Layer = runner.ClassifyLayer(l)
		if got := layerSummary(l); got != c.want {
			t.Fatalf("unexpected layer summary:\n got %s\nwant %s", got, c.want)
		}
	}
}

// atTerminal makes the commands under test print what a person at a terminal
// gets, until the test ends.
func atTerminal(t *testing.T) {
	t.Helper()
	previous := hintsFor
	hintsFor = func(io.Writer) bool { return true }
	t.Cleanup(func() { hintsFor = previous })
}

// The text report is read once by a person or an agent. It leaves out counts
// that are zero, shows paths below the working directory and names a
// receipt path only on request; the run ID finds the rest.
func TestTextResultNamesNothingTwice(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	receipt := func(status runner.ReceiptStatus, name string) runner.Receipt {
		return runner.Receipt{Status: status, Spec: filepath.Join(root, "tests", name+".spec.ts"),
			ReceiptPath: filepath.Join(root, ".9lives", "receipts", "run-7", name, "receipt.json")}
	}
	passed := runner.RunSummary{RunID: "run-7", Outcome: runner.OutcomePassed, Complete: true, Passed: 2, DurationMS: 1500,
		Receipts: []runner.Receipt{receipt(runner.StatusPassed, "pay"), receipt(runner.StatusPassed, "login")}}
	var out bytes.Buffer
	printResult(&out, passed)
	if want := "run run-7: 2 passed (1.5s)\n  PASSED   " + filepath.Join("tests", "pay.spec.ts") + "\n  PASSED   " + filepath.Join("tests", "login.spec.ts") + "\n"; out.String() != want {
		t.Fatalf("passing report:\n%q\nwant\n%q", out.String(), want)
	}
	out.Reset()
	writeResult(&out, passed, true)
	if want := "  PASSED   " + filepath.Join("tests", "pay.spec.ts") + "  " + filepath.Join(".9lives", "receipts", "run-7", "pay", "receipt.json") + "\n"; !strings.Contains(out.String(), want) {
		t.Fatalf("report with paths:\n%s", out.String())
	}

	mixed := runner.RunSummary{RunID: "run-8", Outcome: runner.OutcomeIncomplete, Passed: 1, Failed: 2, Canceled: 1, TimedOut: 3, Errors: 4, Partial: 5,
		Skipped: []runner.Skipped{{Input: "c", Reason: "not a spec"}}, NotSelected: []runner.Skipped{{Input: "a"}, {Input: "b"}}, Receipts: []runner.Receipt{receipt(runner.StatusFailed, "pay")}}
	out.Reset()
	printResult(&out, mixed)
	if !strings.HasPrefix(out.String(), "run run-8: 1 passed, 2 failed, 1 canceled, 3 timed out, 4 errors, 5 partial, 1 skipped, 2 not selected (0s)\n  FAILED   "+filepath.Join("tests", "pay.spec.ts")+"\n") ||
		strings.Contains(out.String(), "receipt.json") {
		t.Fatalf("mixed report:\n%s", out.String())
	}
	out.Reset()
	printResult(&out, runner.RunSummary{RunID: "run-9", Outcome: runner.OutcomeFailed, Complete: true, Failed: 1})
	if !strings.HasPrefix(out.String(), "run run-9: 1 failed (0s)\n") {
		t.Fatalf("failed report:\n%s", out.String())
	}
	out.Reset()
	printResult(&out, runner.RunSummary{RunID: "run-9", Outcome: runner.OutcomeIncomplete, Errors: 1})
	if !strings.HasPrefix(out.String(), "run run-9: 1 error (0s)\n") {
		t.Fatalf("error report:\n%s", out.String())
	}
	// A run in which nothing reached an outcome still states a count, and
	// its closing line still says it is not a pass.
	out.Reset()
	printResult(&out, runner.RunSummary{RunID: "run-0", Outcome: runner.OutcomeIncomplete})
	if !strings.HasPrefix(out.String(), "run run-0: 0 passed (0s)\n  INCOMPLETE: ") {
		t.Fatalf("empty report:\n%q", out.String())
	}
}

// A run that is still going is found by its ID, so every run names itself as
// it starts; only a terminal is also told the command that cancels it.
func TestStartedLineAlwaysNamesTheRun(t *testing.T) {
	if got := startedLine("run-7", ".9lives/receipts", false); got != "run run-7 started\n" {
		t.Fatalf("captured: %q", got)
	}
	if got := startedLine("run-7", ".9lives/receipts", true); got != "run run-7 started; use `9l cancel run-7 --receipt-dir .9lives/receipts` to cancel\n" {
		t.Fatalf("terminal: %q", got)
	}
}
