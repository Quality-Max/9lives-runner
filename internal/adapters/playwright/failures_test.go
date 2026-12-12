package playwright

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

func TestFailuresNameEachFailedTestWithLocationErrorAndAttachments(t *testing.T) {
	project := t.TempDir()
	context := filepath.Join(project, "test-results", "login", "error-context.md")
	write(t, context, "# Page snapshot\n- button \"Anmelden\"\n", 0o600)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	write(t, outside, "not part of the project", 0o600)
	spec := filepath.Join(project, "tests", "login.spec.ts")
	report := map[string]any{"suites": []any{map[string]any{
		"title": "tests/login.spec.ts",
		"suites": []any{map[string]any{"title": "login", "specs": []any{map[string]any{
			"title": "renamed button", "file": "tests/login.spec.ts", "line": 4,
			"tests": []any{map[string]any{"status": "unexpected", "projectName": "chromium", "results": []any{
				map[string]any{"status": "failed", "errors": []any{map[string]any{"message": "first attempt"}}},
				map[string]any{"status": "timedOut", "errors": []any{map[string]any{
					"message":  "\x1b[31mTimeoutError\x1b[39m: locator.click: Timeout\nCall log:\n  - waiting for getByRole('button', { name: 'Login' })\n  token=abc123",
					"location": map[string]any{"file": spec, "line": 9},
				}}, "attachments": []any{
					map[string]any{"name": "error-context", "contentType": "text/markdown", "path": context},
					map[string]any{"name": "screenshot", "contentType": "image/png", "path": filepath.Join(project, "test-results", "login", "missing.png")},
					map[string]any{"name": "leak", "contentType": "text/plain", "path": outside},
					map[string]any{"name": "inline", "contentType": "text/plain", "body": "aGk="},
				}},
			}}},
		}}}},
		"specs": []any{map[string]any{"title": "passes", "file": "tests/login.spec.ts", "line": 20,
			"tests": []any{map[string]any{"status": "expected", "results": []any{map[string]any{"status": "passed"}}}}}},
	}}}
	raw, _ := json.Marshal(report)
	failures := New().Failures(raw, project)
	if len(failures) != 1 {
		t.Fatalf("failures=%+v", failures)
	}
	got := failures[0]
	if got.Title != "[chromium] login › renamed button" || got.Location != "tests/login.spec.ts:9" {
		t.Fatalf("title/location=%q %q", got.Title, got.Location)
	}
	if strings.Contains(got.Message, "\x1b") || strings.Contains(got.Message, "abc123") || !strings.HasPrefix(got.Message, "TimeoutError: locator.click") || strings.Contains(got.Message, "first attempt") {
		t.Fatalf("message=%q", got.Message)
	}
	if len(got.Attachments) != 2 || got.Attachments[0].Name != "error-context" || got.Attachments[0].Bytes == 0 || got.Attachments[0].Retained || got.Attachments[1].Name != "screenshot" || got.Attachments[1].Bytes != 0 {
		t.Fatalf("attachments=%+v", got.Attachments)
	}
}

func TestFailuresAreBounded(t *testing.T) {
	var specs []any
	for i := 0; i < 25; i++ {
		specs = append(specs, map[string]any{"title": fmt.Sprintf("t%d", i), "tests": []any{map[string]any{"status": "unexpected", "results": []any{
			map[string]any{"status": "failed", "errors": []any{map[string]any{"message": strings.Repeat("é", 2000)}}},
		}}}})
	}
	raw, _ := json.Marshal(map[string]any{"suites": []any{map[string]any{"title": "f.spec.ts", "specs": specs}}})
	failures := New().Failures(raw, t.TempDir())
	if len(failures) != 20 {
		t.Fatalf("len=%d", len(failures))
	}
	if message := failures[0].Message; len(message) > 1024+len("…") || !strings.HasSuffix(message, "…") {
		t.Fatalf("message not bounded: %d bytes", len(message))
	}
}

func TestFailuresDoNotFollowSymlinkedDirectoriesOutOfTheProject(t *testing.T) {
	project, elsewhere := t.TempDir(), t.TempDir()
	write(t, filepath.Join(elsewhere, "id_rsa"), "key", 0o600)
	if err := os.Symlink(elsewhere, filepath.Join(project, "test-results")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	raw, _ := json.Marshal(map[string]any{"suites": []any{map[string]any{"title": "f.spec.ts", "specs": []any{map[string]any{"title": "t", "tests": []any{map[string]any{"status": "unexpected", "results": []any{
		map[string]any{"status": "failed", "attachments": []any{map[string]any{"name": "x", "path": filepath.Join(project, "test-results", "id_rsa")}}},
	}}}}}}}})
	if failures := New().Failures(raw, project); len(failures) != 1 || len(failures[0].Attachments) != 0 {
		t.Fatalf("followed a symlink out of the project: %+v", failures)
	}
}

// A native target writes Playwright output to private scratch outside the
// project. Only FailuresWithin names files there, and only inside the roots
// it is given.
func TestFailuresWithinReportsOnlyTheGivenRoots(t *testing.T) {
	project, scratch, elsewhere := t.TempDir(), t.TempDir(), t.TempDir()
	captured := filepath.Join(scratch, "attachments", "9l.failure-screenshot-1.png")
	write(t, captured, "\x89PNG synthetic", 0o600)
	foreign := filepath.Join(elsewhere, "id_rsa")
	write(t, foreign, "key", 0o600)
	raw, _ := json.Marshal(map[string]any{"suites": []any{map[string]any{"title": "f.spec.ts", "specs": []any{map[string]any{"title": "t", "tests": []any{map[string]any{"status": "unexpected", "results": []any{
		map[string]any{"status": "failed", "attachments": []any{
			map[string]any{"name": "9l.failure-screenshot", "contentType": "image/png", "path": captured},
			map[string]any{"name": "x", "path": foreign},
		}},
	}}}}}}}})
	if failures := New().Failures(raw, project); len(failures) != 1 || len(failures[0].Attachments) != 0 {
		t.Fatalf("scratch referenced without being asked: %+v", failures)
	}
	failures := New().FailuresWithin(raw, project, []string{scratch})
	if len(failures) != 1 || len(failures[0].Attachments) != 1 || failures[0].Attachments[0].Path != captured || failures[0].Attachments[0].Bytes == 0 {
		t.Fatalf("attachments=%+v", failures)
	}
}

func TestPageSnapshotReadsTheAriaBlockOfErrorContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "error-context.md")
	write(t, path, "# Error details\n\n```\nTimeoutError\n```\n\n# Page snapshot\n\n```yaml\n- button \"Einloggen\" [ref=e2]\n- status\n```\n\n# Test source\n", 0o600)
	failures := []runner.TestFailure{{Attachments: []runner.TestAttachment{{Name: "screenshot", Path: "x.png"}, {Name: "error-context", Path: path, Bytes: 10}}}}
	if got := PageSnapshot(failures); got != "- button \"Einloggen\" [ref=e2]\n- status" {
		t.Fatalf("snapshot=%q", got)
	}
	if got := PageSnapshot(nil); got != "" {
		t.Fatalf("no failures: %q", got)
	}
}

func TestPageSnapshotReadsOnlyTheFirstAssertionsMatcherSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "error-context.md")
	const first = "Error: expect(locator).toHaveText(expected) failed\n\nExpected: \"Sent\"\nReceived: \"Queued\""
	const heading = "# Error details\n\n"
	const second = "```\nError: later failure\n```\n\n```yaml\n- status: later failure\n```\n"
	failure := runner.TestFailure{Class: runner.FailureAssertion, Message: first, Attachments: []runner.TestAttachment{{Name: "error-context", Path: path}}}
	for _, tc := range []struct{ name, body, want string }{
		{"first matcher", "```\n" + first + "\n```\n\n```yaml\n- status: Queued\n- textbox \"Key\": typed\n```\n\n" + second, "- status: Queued\n- textbox \"Key\""},
		{"later matcher only", "```\n" + first + "\n```\n\n" + second, ""},
		{"wrong error", second, ""},
		{"fence inside error", "```\n" + first + "\n```\n\n```yaml\n- status: fake\n```\n\nmore error text\n```\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := failure
			if tc.name == "fence inside error" {
				f.Message += "\n```\n\n```yaml\n- status: fake\n```\n\nmore error text"
			}
			write(t, path, heading+tc.body, 0o600)
			if got := PageSnapshot([]runner.TestFailure{f}); got != tc.want {
				t.Fatalf("snapshot = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFailureContextKeepsOneCleanCopyOfEachError(t *testing.T) {
	message := "TimeoutError: locator.fill: Timeout 1500ms exceeded.\nCall log:\n\x1b[2m  - waiting for locator('#emailAddress')\x1b[22m"
	raw, _ := json.Marshal(map[string]any{"suites": []any{map[string]any{"specs": []any{map[string]any{"tests": []any{map[string]any{"results": []any{
		map[string]any{"status": "failed", "error": map[string]any{"message": message}, "errors": []any{map[string]any{"message": message}}},
	}}}}}}}})
	want := "TimeoutError: locator.fill: Timeout 1500ms exceeded.\nCall log:\n  - waiting for locator('#emailAddress')"
	for i := 0; i < 5; i++ {
		if got := FailureContext(raw); got != want {
			t.Fatalf("context=%q", got)
		}
	}
}

func TestPageSnapshotDropsTypedValuesAndRedacts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "error-context.md")
	write(t, path, "# Page snapshot\n\n```yaml\n- textbox \"API token\" [ref=e2]: sk-live-123\n- textbox [ref=e3]: typed\n- combobox \"Land\": Deutschland\n- combobox \"Country\" [ref=e5]:\n  - option \"DE\" [selected]\n- textbox \"Notes\" [active] [ref=e6]: \"private note: x\"\n- text: password=hunter2\n- button \"Save\" [ref=e4]\n```\n", 0o600)
	got := PageSnapshot([]runner.TestFailure{{Attachments: []runner.TestAttachment{{Name: "error-context", Path: path, Bytes: 10}}}})
	want := "- textbox \"API token\" [ref=e2]\n- textbox [ref=e3]\n- combobox \"Land\"\n- combobox \"Country\" [ref=e5]:\n  - option \"DE\" [selected]\n- textbox \"Notes\" [active] [ref=e6]\n- text: password=[REDACTED]\n- button \"Save\" [ref=e4]"
	if got != want {
		t.Fatalf("snapshot=%q", got)
	}
}

func TestReadAttachmentRefusesNonRegularAndOversizedFiles(t *testing.T) {
	dir := t.TempDir()
	big := filepath.Join(dir, "big.md")
	write(t, big, strings.Repeat("x", 2048), 0o600)
	if _, err := ReadAttachment(big, 1024); err == nil {
		t.Fatal("oversized attachment read")
	}
	if _, err := ReadAttachment(dir, 1024); err == nil {
		t.Fatal("directory read")
	}
	if raw, err := ReadAttachment(big, 4096); err != nil || len(raw) != 2048 {
		t.Fatalf("regular file: %d %v", len(raw), err)
	}
}

func TestAnnotationsComeFromTheLastAttemptBoundedAndRedacted(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"suites": []any{map[string]any{"title": "f.spec.ts", "suites": []any{map[string]any{"title": "icons", "specs": []any{
		map[string]any{"title": "returns early", "tests": []any{map[string]any{"status": "expected", "projectName": "chromium",
			"annotations": []any{map[string]any{"type": "static", "description": "only static"}},
			"results": []any{
				map[string]any{"status": "failed", "annotations": []any{map[string]any{"type": "icon-font", "description": "first attempt"}}},
				map[string]any{"status": "passed", "annotations": []any{
					map[string]any{"type": "icon-font", "description": "0 visible icon(s)\n\x1b[31mtoken=abc123\x1b[0m\x1b]8;;https://example.test\x07\x1b]8;;\x07"},
					map[string]any{"type": strings.Repeat("t", runner.MaxAnnotationTypeBytes+10), "description": strings.Repeat("é", 400)},
					map[string]any{"type": "", "description": "untyped"},
				}},
			}}}},
	}}}}}})
	got, truncated := New().Annotations(raw)
	if truncated || len(got) != 2 || got[0].Test != "[chromium] icons › returns early" || got[0].Type != "icon-font" || got[0].Description != "0 visible icon(s) token=[REDACTED]" {
		t.Fatalf("annotations=%+v", got)
	}
	if len(got[1].Type) > runner.MaxAnnotationTypeBytes || !utf8.ValidString(got[1].Type) {
		t.Fatalf("type not bounded: %d bytes", len(got[1].Type))
	}
	if len(got[1].Description) > runner.MaxAnnotationDescriptionBytes || !utf8.ValidString(got[1].Description) {
		t.Fatalf("description not bounded: %d bytes", len(got[1].Description))
	}
	if got, truncated := New().Annotations([]byte("not json")); got != nil || truncated {
		t.Fatal("invalid report produced annotations")
	}
}

// A serial block gives every test a built-in serial annotation. However many
// there are, they must not crowd a test's own note out of the receipt.
func TestBuiltinAnnotationsNeverCrowdOutTheTestsOwn(t *testing.T) {
	serialSuite := func(serial, authored int) []byte {
		specs := []any{}
		for i := 0; i < serial; i++ {
			specs = append(specs, map[string]any{"title": fmt.Sprintf("step %d", i), "tests": []any{map[string]any{"status": "expected",
				"results": []any{map[string]any{"status": "passed", "annotations": []any{map[string]any{"type": "serial"}}}}}}})
		}
		for i := 0; i < authored; i++ {
			specs = append(specs, map[string]any{"title": fmt.Sprintf("returns early %d", i), "tests": []any{map[string]any{"status": "expected",
				"results": []any{map[string]any{"status": "passed", "annotations": []any{
					map[string]any{"type": "serial"},
					map[string]any{"type": "returned-early", "description": "feature flag off"},
				}}}}}})
		}
		raw, _ := json.Marshal(map[string]any{"suites": []any{map[string]any{"title": "f.spec.ts", "suites": []any{map[string]any{"title": "checkout", "specs": specs}}}}})
		return raw
	}
	count := func(annotations []runner.TestAnnotation) (builtin, own int) {
		for _, annotation := range annotations {
			if runner.BuiltinAnnotation(annotation.Type) {
				builtin++
			} else {
				own++
			}
		}
		return builtin, own
	}

	got, truncated := New().Annotations(serialSuite(runner.MaxReportedAnnotations+50, 1))
	builtin, own := count(got)
	if !truncated || len(got) != runner.MaxReportedAnnotations || own != 1 || builtin != runner.MaxReportedAnnotations-1 {
		t.Fatalf("kept %d annotations, %d built-in, %d own, truncated %v", len(got), builtin, own, truncated)
	}
	last := got[len(got)-1]
	if last.Test != "checkout › returns early 0" || last.Type != "returned-early" || last.Description != "feature flag off" {
		t.Fatalf("own annotation not kept in report order: %+v", last)
	}

	// More of the tests' own annotations than the cap: none of the
	// built-in ones is kept.
	got, truncated = New().Annotations(serialSuite(10, runner.MaxReportedAnnotations+5))
	if builtin, own := count(got); !truncated || len(got) != runner.MaxReportedAnnotations || builtin != 0 || own != runner.MaxReportedAnnotations {
		t.Fatalf("kept %d annotations, %d built-in, %d own, truncated %v", len(got), builtin, own, truncated)
	}

	// Exactly the cap is complete: nothing was left out. The authored test
	// is in the serial block too, so it carries a serial annotation as well.
	got, truncated = New().Annotations(serialSuite(runner.MaxReportedAnnotations-2, 1))
	if truncated || len(got) != runner.MaxReportedAnnotations {
		t.Fatalf("kept %d annotations, truncated %v", len(got), truncated)
	}

	// Under the cap everything is kept, in report order.
	got, truncated = New().Annotations(serialSuite(2, 1))
	if truncated || len(got) != 4 || got[0].Type != "serial" || got[3].Type != "returned-early" {
		t.Fatalf("annotations=%+v truncated=%v", got, truncated)
	}
}

func TestFailureContextIsRedactedBeforeClipping(t *testing.T) {
	// The context leaves the machine in provider prompts, MCP results and
	// session JSON: secrets in error text must be redacted, and the 3,000-byte
	// clip must not cut a pair in half and dodge the patterns.
	message := "Error: request failed\nAuthorization: Bearer sk-live-abcdef123456\napi_key=AKIA1234ABCD in body\n" + strings.Repeat("é", 3000)
	raw, _ := json.Marshal(map[string]any{"suites": []any{map[string]any{"specs": []any{map[string]any{"tests": []any{map[string]any{"results": []any{
		map[string]any{"status": "failed", "error": map[string]any{"message": message}},
	}}}}}}}})
	got := FailureContext(raw)
	if strings.Contains(got, "sk-live-abcdef123456") || strings.Contains(got, "AKIA1234ABCD") {
		t.Fatalf("context leaked a secret: %q", got[:min(200, len(got))])
	}
	if !strings.Contains(got, "Bearer [REDACTED]") || !strings.Contains(got, "api_key=[REDACTED]") {
		t.Fatalf("context lost the redaction markers: %q", got[:min(200, len(got))])
	}
	if !utf8.ValidString(got) {
		t.Fatal("context is not valid UTF-8 after the clip")
	}
}

func TestFailuresBoundTheSpecControlledTitle(t *testing.T) {
	title := strings.Repeat("ü", 1<<10) + strings.Repeat("t", 1<<20)
	raw, _ := json.Marshal(map[string]any{"suites": []any{map[string]any{"title": "f.spec.ts", "specs": []any{map[string]any{
		"title": title, "tests": []any{map[string]any{"status": "unexpected", "results": []any{
			map[string]any{"status": "failed", "errors": []any{map[string]any{"message": "boom"}}},
		}}},
	}}}}})
	failures := New().Failures(raw, t.TempDir())
	if len(failures) != 1 {
		t.Fatalf("len=%d", len(failures))
	}
	if len(failures[0].Title) > 512 || !utf8.ValidString(failures[0].Title) {
		t.Fatalf("title not bounded on a rune boundary: %d bytes", len(failures[0].Title))
	}
}

func TestSanitizeAttachmentTextDropsTypedValuesInWholeFiles(t *testing.T) {
	// firstFailureContext sanitizes the whole error-context.md, not only a
	// extracted snapshot block: snapshot-shaped lines anywhere in the file
	// must lose their typed values.
	file := "# Error details\n\n# Page snapshot\n\n```yaml\n- spinbutton \"Kartennummer\" [ref=e3]: 4111111111111111\n- textbox \"PIN\" [ref=e4]: 9876\n```\n"
	got := SanitizeAttachmentText(file)
	if strings.Contains(got, "4111111111111111") || strings.Contains(got, "9876") {
		t.Fatalf("typed values survived: %q", got)
	}
	if !strings.Contains(got, `- spinbutton "Kartennummer" [ref=e3]`) || !strings.Contains(got, `- textbox "PIN" [ref=e4]`) {
		t.Fatalf("labels lost: %q", got)
	}
}

// A test.fail() pin that passes is unexpected, but it has no error. The
// failure carries the expected and actual statuses and says what happened, so
// "the fix landed" is distinguishable from "a test broke" without the report.
func TestFailuresExplainAnExpectedFailureThatPassed(t *testing.T) {
	report := map[string]any{"suites": []any{map[string]any{"title": "tests/pins.spec.ts", "specs": []any{
		map[string]any{"title": "fix landed", "file": "tests/pins.spec.ts", "line": 15, "tests": []any{map[string]any{
			"status": "unexpected", "expectedStatus": "failed",
			"annotations": []any{map[string]any{"type": "fail"}},
			"results":     []any{map[string]any{"status": "passed"}},
		}}},
		map[string]any{"title": "defect present", "file": "tests/pins.spec.ts", "line": 5, "tests": []any{map[string]any{
			"status": "expected", "expectedStatus": "failed",
			"results": []any{map[string]any{"status": "failed", "errors": []any{map[string]any{"message": "expect(received).toEqual(expected)"}}}},
		}}},
		map[string]any{"title": "broken", "file": "tests/pins.spec.ts", "line": 25, "tests": []any{map[string]any{
			"status": "unexpected", "expectedStatus": "passed",
			"results": []any{map[string]any{"status": "failed", "errors": []any{map[string]any{"message": "boom"}}}},
		}}},
	}}}}
	raw, _ := json.Marshal(report)
	failures := New().Failures(raw, t.TempDir())
	if len(failures) != 2 {
		t.Fatalf("failures=%+v", failures)
	}
	pin, broken := failures[0], failures[1]
	if pin.Title != "fix landed" || pin.Location != "tests/pins.spec.ts:15" || pin.ExpectedStatus != "failed" || pin.Status != "passed" || !pin.UnexpectedPass() || pin.Message != "Expected to fail, but passed." || len(pin.Attachments) != 0 {
		t.Fatalf("unexpected pass=%+v", pin)
	}
	if broken.ExpectedStatus != "passed" || broken.Status != "failed" || broken.UnexpectedPass() || broken.Message != "boom" {
		t.Fatalf("ordinary failure=%+v", broken)
	}
	// The expected failure's error is not the run's failure.
	if got := FailureContext(raw); got != "boom" {
		t.Fatalf("context=%q", got)
	}
	validation, err := New().Validate([]byte(`{"stats":{"duration":1},"suites":` + string(mustJSON(t, report["suites"])) + `}`))
	if err != nil || validation.ExecutedTests != 3 || validation.FailureCount != 2 || !strings.HasSuffix(validation.Description, "; 1 test(s) expected to fail passed") {
		t.Fatalf("validation=%#v err=%v", validation, err)
	}
}

// A report without per-test outcomes, such as the fixtures above, keeps
// every error in the failure context.
func TestFailureContextKeepsEveryErrorWithoutOutcomes(t *testing.T) {
	raw := []byte(`{"suites":[{"specs":[{"tests":[{"results":[{"errors":[{"message":"first"}]}]},{"results":[{"errors":[{"message":"second"}]}]}]}]}]}`)
	if got := FailureContext(raw); got != "first\nsecond" {
		t.Fatalf("context=%q", got)
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// A test.fail() pin that timed out and then passed on retry is an unexpected
// pass. Its failure must not inherit the earlier attempt's timeout, failing
// line or attachments, and the failure context must not contain the timeout.
func TestUnexpectedPassDoesNotInheritAnEarlierAttemptsFailure(t *testing.T) {
	project := t.TempDir()
	context := filepath.Join(project, "test-results", "pins", "error-context.md")
	write(t, context, "# Page snapshot\n", 0o600)
	spec := filepath.Join(project, "tests", "pins.spec.ts")
	report := map[string]any{"suites": []any{map[string]any{"title": "tests/pins.spec.ts", "specs": []any{
		map[string]any{"title": "fix landed", "file": "tests/pins.spec.ts", "line": 15, "tests": []any{map[string]any{
			"status": "unexpected", "expectedStatus": "failed",
			"results": []any{
				map[string]any{"status": "timedOut", "errors": []any{map[string]any{"message": "Test timeout of 30000ms exceeded.", "location": map[string]any{"file": spec, "line": 19}}},
					"attachments": []any{map[string]any{"name": "error-context", "contentType": "text/markdown", "path": context}}},
				map[string]any{"status": "passed"},
			},
		}}},
	}}}}
	raw, _ := json.Marshal(report)
	failures := New().Failures(raw, project)
	if len(failures) != 1 {
		t.Fatalf("failures=%+v", failures)
	}
	got := failures[0]
	if got.Status != "passed" || got.Location != "tests/pins.spec.ts:15" || got.Message != "Expected to fail, but passed." || len(got.Attachments) != 0 {
		t.Fatalf("unexpected pass inherited an earlier attempt: %+v", got)
	}
	if context := FailureContext(raw); context != "" {
		t.Fatalf("context=%q", context)
	}
}

// An ordinary failure after a retry reports its final attempt, not the first.
func TestFailuresReadTheFinalCompletedAttempt(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"suites": []any{map[string]any{"specs": []any{map[string]any{"title": "t", "file": "a.spec.ts", "line": 1, "tests": []any{map[string]any{
		"status": "unexpected", "expectedStatus": "passed",
		"results": []any{
			map[string]any{"status": "failed", "errors": []any{map[string]any{"message": "first"}}},
			map[string]any{"status": "failed", "errors": []any{map[string]any{"message": "final"}}},
			map[string]any{"status": "interrupted"},
		},
	}}}}}}})
	failures := New().Failures(raw, t.TempDir())
	if len(failures) != 1 || failures[0].Message != "final" || failures[0].Status != "failed" {
		t.Fatalf("failures=%+v", failures)
	}
	if context := FailureContext(raw); context != "final" {
		t.Fatalf("context=%q", context)
	}
}

// An expected failure's error is never the run's failure, even when no test
// is unexpected; a top-level error, such as a global teardown failure, is.
func TestFailureContextDropsExpectedFailuresAndKeepsTopLevelErrors(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"suites": []any{map[string]any{"specs": []any{
			map[string]any{"tests": []any{map[string]any{"status": "expected", "expectedStatus": "failed", "results": []any{map[string]any{"status": "failed", "errors": []any{map[string]any{"message": "expect(received).toEqual(expected)"}}}}}}},
			map[string]any{"tests": []any{map[string]any{"status": "flaky", "results": []any{map[string]any{"status": "failed", "errors": []any{map[string]any{"message": "flaky first attempt"}}}, map[string]any{"status": "passed"}}}}},
			map[string]any{"tests": []any{map[string]any{"status": "skipped", "results": []any{map[string]any{"status": "skipped", "errors": []any{map[string]any{"message": "skipped"}}}}}}},
		}}},
		"errors": []any{map[string]any{"message": "Error: global teardown failed"}},
	})
	if got := FailureContext(raw); got != "Error: global teardown failed" {
		t.Fatalf("context=%q", got)
	}
}

// A failure is classed by Playwright's structured status and its own error
// prefixes, never by what a test's message says.
func TestFailuresAreClassedFromStructuredErrors(t *testing.T) {
	cases := []struct{ status, message, class string }{
		{"failed", "Error: \x1b[2mexpect(\x1b[22m\x1b[31mreceived\x1b[39m\x1b[2m).\x1b[22mtoBe\x1b[2m(\x1b[22mexpected) // Object.is equality\n\nExpected: 2", runner.FailureAssertion},
		{"failed", "Error: expect(locator).toBeVisible() failed\n\nLocator: locator('#nope')", runner.FailureAssertion},
		{"failed", "Error: expect.soft(received).toBe(expected)", runner.FailureAssertion},
		{"failed", "TimeoutError: locator.click: Timeout 500ms exceeded.\nCall log:\n  - waiting for locator('#nope')", runner.FailureActionTimeout},
		{"failed", "Error: page.goto: net::ERR_CONNECTION_REFUSED at http://127.0.0.1:3000/\nCall log:", runner.FailureEnvironment},
		{"failed", "Error: page.goto: net::ERR_NAME_NOT_RESOLVED at http://app.invalid/", runner.FailureEnvironment},
		{"failed", "Error: page.goto: NS_ERROR_CONNECTION_REFUSED at http://127.0.0.1:3000/", runner.FailureEnvironment},
		{"timedOut", "\x1b[31mTest timeout of 3000ms exceeded.\x1b[39m", runner.FailureTimeout},
		{"failed", "Error: boom", runner.FailureOther},
		// A test quoting Playwright's words is not Playwright reporting them.
		{"failed", "Error: the page said expect(received).toBe(expected)", runner.FailureOther},
		{"failed", "Error: fetch failed: net::ERR_CONNECTION_REFUSED", runner.FailureOther},
	}
	var specs []any
	for i, c := range cases {
		specs = append(specs, map[string]any{"title": fmt.Sprintf("case %d", i), "tests": []any{map[string]any{"status": "unexpected", "results": []any{
			map[string]any{"status": c.status, "errors": []any{map[string]any{"message": c.message}}},
		}}}})
	}
	specs = append(specs, map[string]any{"title": "pin", "tests": []any{map[string]any{"status": "unexpected", "expectedStatus": "failed", "results": []any{map[string]any{"status": "passed"}}}}})
	raw, _ := json.Marshal(map[string]any{"suites": []any{map[string]any{"title": "f.spec.ts", "specs": specs}}})
	failures := New().Failures(raw, t.TempDir())
	if len(failures) != len(cases)+1 {
		t.Fatalf("len=%d", len(failures))
	}
	for i, c := range cases {
		if failures[i].Class != c.class {
			t.Errorf("case %d (%q): class %q, want %q", i, c.message, failures[i].Class, c.class)
		}
	}
	if failures[len(cases)].Class != runner.FailureUnexpectedPass {
		t.Errorf("unexpected pass: class %q", failures[len(cases)].Class)
	}
}

func TestAssertionTimeoutBeyondMessageLimit(t *testing.T) {
	for _, waited := range []bool{false, true} {
		message := "Error: expect(locator).toBeVisible() failed\nLocator: " + strings.Repeat("x", runner.MaxFailureMessageBytes+80)
		if waited {
			message += "\nTimeout: 15000ms\n"
		}
		encoded, _ := json.Marshal(message)
		raw := []byte(`{"suites":[{"specs":[{"id":"unique","title":"long","tests":[{"status":"unexpected","results":[{"status":"failed","errors":[{"message":` + string(encoded) + `}]}]}]}]}]}`)
		failures := New().Failures(raw, t.TempDir())
		if len(failures) != 1 || failures[0].Class != runner.FailureAssertion || strings.Contains(failures[0].Message, "Timeout:") {
			t.Fatal("expected a clipped assertion")
		}
		if _, ok := TestDetails(raw)[failures[0].TestID]; !ok {
			t.Fatal("failure did not match the engine digest")
		}
		data, err := json.Marshal(failures[0])
		if err != nil || strings.Contains(string(data), `"assertionTimedOut":true`) != waited {
			t.Errorf("lost bounded timeout indicator, waited=%t", waited)
		}
	}
}
