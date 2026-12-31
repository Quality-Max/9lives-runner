package playwrightsdk

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/adapters/playwright"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

var owner = runner.AttemptIdentity{RunID: "run-1", JobID: "job-001", AttemptID: "job-001-attempt-001"}
var testKey = strings.Repeat("a", 64)

func passingFrames() []map[string]any {
	return []map[string]any{
		{"type": "hello", "capabilities": []string{"steps", "artifact-metadata", "terminal-outcomes", "declared-outcomes"}, "totalTests": 1},
		{"type": "test_begin", "testId": testKey, "retry": 0, "expectedStatus": "passed"},
		{"type": "step_end", "testId": testKey, "retry": 0, "stepId": "step-1", "category": "assertion", "status": "passed"},
		{"type": "test_end", "testId": testKey, "retry": 0, "status": "passed", "expectedStatus": "passed", "artifacts": []any{}},
		{"type": "test_result", "testId": testKey, "outcome": "expected"},
		{"type": "end", "status": "passed"},
	}
}

func stream(frames []map[string]any) []byte {
	var buffer bytes.Buffer
	for i, frame := range frames {
		for key, value := range map[string]any{"version": Version, "runId": owner.RunID, "jobId": owner.JobID, "attemptId": owner.AttemptID, "seq": i + 1} {
			if _, exists := frame[key]; !exists {
				frame[key] = value
			}
		}
		if err := json.NewEncoder(&buffer).Encode(frame); err != nil {
			panic(err)
		}
	}
	return buffer.Bytes()
}

func TestAttemptBoundEvidence(t *testing.T) {
	validation, err := New().ValidateAttempt(stream(passingFrames()), owner)
	if err != nil || validation.ExecutedTests != 1 || validation.FailureCount != 0 || validation.AssertionCoverage != "unknown" || validation.VerifiedAssertions != 0 {
		t.Fatalf("expected complete evidence without inventing assertion coverage: %+v, %v", validation, err)
	}
	if _, err := New().Validate(stream(passingFrames())); err == nil {
		t.Fatal("unbound validation must fail")
	}
	if _, err := New().ValidateAttempt(stream(passingFrames()), runner.AttemptIdentity{}); err == nil {
		t.Fatal("missing owner must fail")
	}
}

func TestRejectUntrustedEvidence(t *testing.T) {
	cases := map[string]func([]map[string]any) []map[string]any{
		"foreign run":         func(f []map[string]any) []map[string]any { f[2]["runId"] = "run-other"; return f },
		"foreign job":         func(f []map[string]any) []map[string]any { f[2]["jobId"] = "job-other"; return f },
		"foreign attempt":     func(f []map[string]any) []map[string]any { f[2]["attemptId"] = "old-attempt"; return f },
		"unknown version":     func(f []map[string]any) []map[string]any { f[0]["version"] = "9l.engine/99"; return f },
		"unknown capability":  func(f []map[string]any) []map[string]any { f[0]["capabilities"] = []string{"guess"}; return f },
		"zero tests":          func(f []map[string]any) []map[string]any { f[0]["totalTests"] = 0; return f },
		"missing terminal":    func(f []map[string]any) []map[string]any { return f[:5] },
		"missing test result": func(f []map[string]any) []map[string]any { return append(f[:4], f[5]) },
		"duplicate sequence":  func(f []map[string]any) []map[string]any { f[2]["seq"] = 2; return f },
		"duplicate test begin": func(f []map[string]any) []map[string]any {
			return append(f[:2], append([]map[string]any{f[1]}, f[2:]...)...)
		},
		"duplicate step": func(f []map[string]any) []map[string]any {
			return append(f[:3], append([]map[string]any{f[2]}, f[3:]...)...)
		},
		"duplicate final":           func(f []map[string]any) []map[string]any { return append(f, f[5]) },
		"late step":                 func(f []map[string]any) []map[string]any { f[2], f[3] = f[3], f[2]; return f },
		"foreign test":              func(f []map[string]any) []map[string]any { f[2]["testId"] = strings.Repeat("b", 64); return f },
		"changed assertion outcome": func(f []map[string]any) []map[string]any { f[3]["status"] = "failed"; return f },
		"unfinished test":           func(f []map[string]any) []map[string]any { f[3]["status"] = "interrupted"; return f },
		"terminal contradicts failure": func(f []map[string]any) []map[string]any {
			f[3]["status"] = "failed"
			f[4]["outcome"] = "unexpected"
			return f
		},
		"worker error": func(f []map[string]any) []map[string]any {
			return append(f[:1], map[string]any{"type": "engine_error"})
		},
		"unsafe extra field":       func(f []map[string]any) []map[string]any { f[2]["pageContent"] = "omitted fixture data"; return f },
		"missing retry":            func(f []map[string]any) []map[string]any { delete(f[1], "retry"); return f },
		"missing declared outcome": func(f []map[string]any) []map[string]any { delete(f[1], "expectedStatus"); return f },
		"unknown declared outcome": func(f []map[string]any) []map[string]any { f[1]["expectedStatus"] = "interrupted"; return f },
		"old SDK without declared outcomes": func(f []map[string]any) []map[string]any {
			f[0]["capabilities"] = []string{"steps", "artifact-metadata", "terminal-outcomes"}
			delete(f[1], "expectedStatus")
			return f
		},
		"unsafe attachment": func(f []map[string]any) []map[string]any {
			f[3]["artifacts"] = []any{map[string]any{"id": "artifact-1", "kind": "json", "retained": false, "path": "outside"}}
			return f
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := New().ValidateAttempt(stream(mutate(passingFrames())), owner); err == nil {
				t.Fatal("untrusted evidence accepted")
			}
		})
	}
	for name, raw := range map[string][]byte{
		"empty": nil, "garbage": []byte("ordinary console log\n"),
		"truncated":            bytes.TrimSuffix(stream(passingFrames()), []byte("\n")),
		"oversized":            bytes.Repeat([]byte("a"), maxProtocolBytes+1),
		"duplicate object key": bytes.Replace(stream(passingFrames()), []byte(`"type":"hello"`), []byte(`"type":"hello","type":"hello"`), 1),
		// A valid frame followed by anything on its line is not that frame.
		"CRLF stream":         bytes.ReplaceAll(stream(passingFrames()), []byte("\n"), []byte("\r\n")),
		"trailing whitespace": bytes.Replace(stream(passingFrames()), []byte("}\n"), []byte("} \n"), 1),
		"leading whitespace":  append([]byte(" "), stream(passingFrames())...),
		"trailing value":      bytes.Replace(stream(passingFrames()), []byte("}\n"), []byte("}{}\n"), 1),
		"trailing scalar":     bytes.Replace(stream(passingFrames()), []byte("}\n"), []byte("} 1\n"), 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := New().ValidateAttempt(raw, owner); err == nil {
				t.Fatal("malformed stream accepted")
			}
		})
	}
}

func TestFailureExpectedFailureAndRetryOutcomes(t *testing.T) {
	for _, expectedFailure := range []bool{false, true} {
		frames := passingFrames()
		frames[3]["status"] = "failed"
		if expectedFailure {
			frames[3]["expectedStatus"] = "failed"
		} else {
			frames[4]["outcome"] = "unexpected"
			frames[5]["status"] = "failed"
		}
		validation, err := New().ValidateAttempt(stream(frames), owner)
		want := 1
		if expectedFailure {
			want = 0
		}
		if err != nil || validation.ExecutedTests != 1 || validation.FailureCount != want {
			t.Fatalf("unexpected outcome: %+v %v", validation, err)
		}
	}
	frames := passingFrames()
	frames[3]["status"] = "failed"
	frames[4]["outcome"] = "flaky"
	frames = append(frames[:4], append([]map[string]any{
		{"type": "test_begin", "testId": testKey, "retry": 1, "expectedStatus": "passed"},
		{"type": "test_end", "testId": testKey, "retry": 1, "status": "passed", "expectedStatus": "passed", "artifacts": []any{}},
	}, frames[4:]...)...)
	validation, err := New().ValidateAttempt(stream(frames), owner)
	if err != nil || validation.ExecutedTests != 1 || validation.FailureCount != 0 {
		t.Fatalf("retry must count one test: %+v %v", validation, err)
	}
}

func TestGoalFailuresDoNotHideOtherTests(t *testing.T) {
	for _, caught := range []bool{false, true} {
		frames := passingFrames()
		frames[0]["totalTests"] = 2
		frames[2]["category"], frames[2]["status"] = "goal", "failed"
		if !caught {
			frames[3]["status"], frames[4]["outcome"] = "failed", "unexpected"
		}
		other := strings.Repeat("b", 64)
		frames[5]["status"] = "failed"
		frames = append(frames[:4], append([]map[string]any{
			{"type": "test_begin", "testId": other, "retry": 0, "expectedStatus": "passed"},
			{"type": "step_end", "testId": other, "retry": 0, "stepId": "step-2", "category": "assertion", "status": "failed"},
			{"type": "test_end", "testId": other, "retry": 0, "status": "failed", "expectedStatus": "passed", "artifacts": []any{}},
		}, frames[4:]...)...)
		frames = append(frames[:8], append([]map[string]any{{"type": "test_result", "testId": other, "outcome": "unexpected"}}, frames[8:]...)...)
		v, err := New().ValidateAttempt(stream(frames), owner)
		want := 2
		if caught {
			want = 1
		}
		if err != nil || !v.GoalFailed || v.FailureCount != want || v.NonGoalFailureCount != 1 || v.ExecutedTests != 2 {
			t.Fatalf("caught=%v: wrong per-test attribution: %+v, %v", caught, v, err)
		}
	}
}

func TestSerialGroupCanRetryExpectedAndSkippedAttempts(t *testing.T) {
	for name, test := range map[string]struct {
		status         string
		outcome        string
		terminalStatus string
	}{
		"expected": {"passed", "expected", "passed"},
		"skipped":  {"skipped", "expected", "passed"},
	} {
		t.Run(name, func(t *testing.T) {
			frames := passingFrames()
			frames[3]["status"] = test.status
			frames[4]["outcome"] = test.outcome
			frames[5]["status"] = test.terminalStatus
			frames = append(frames[:4], append([]map[string]any{
				{"type": "test_begin", "testId": testKey, "retry": 1, "expectedStatus": "passed"},
				{"type": "test_end", "testId": testKey, "retry": 1, "status": "passed", "expectedStatus": "passed", "artifacts": []any{}},
			}, frames[4:]...)...)
			if validation, err := New().ValidateAttempt(stream(frames), owner); err != nil || validation.ExecutedTests != 1 || validation.FailureCount != 0 {
				t.Fatalf("serial retry must retain one successful test: %+v %v", validation, err)
			}
		})
	}
}

func TestMissingInstalledSDKFailsPlanning(t *testing.T) {
	path := filepath.Join(t.TempDir(), "checkout.spec.ts")
	if err := os.WriteFile(path, []byte("// spec"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := New().Plan(path, path, 1); err == nil {
		t.Fatal("missing SDK accepted")
	}
}

const skipPin = "tests/skipped.spec.ts › selected test has no execution evidence"

// One passed test plus one skipped test whose result carries the given key.
func mixedSkipFrames(skipKey string) []map[string]any {
	frames := passingFrames()
	frames[0]["totalTests"] = 2
	other := strings.Repeat("b", 64)
	frames = append(frames[:4], append([]map[string]any{
		{"type": "test_begin", "testId": other, "retry": 0, "expectedStatus": "passed"},
		{"type": "test_end", "testId": other, "retry": 0, "status": "skipped", "expectedStatus": "skipped", "artifacts": []any{}},
	}, frames[4:]...)...)
	return append(frames[:7], append([]map[string]any{{"type": "test_result", "testId": other, "outcome": "skipped", "skipKey": skipKey}}, frames[7:]...)...)
}

func TestMixedPassedAndSkippedIsIncomplete(t *testing.T) {
	if _, err := New().ValidateAttempt(stream(mixedSkipFrames(SkipPinKey(skipPin))), owner); err == nil || !strings.Contains(err.Error(), "skipped") {
		t.Fatalf("selected skipped test must prevent completeness: %v", err)
	}
	other, err := New().WithSkipPins([]string{"tests/skipped.spec.ts › another title"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.ValidateAttempt(stream(mixedSkipFrames(SkipPinKey(skipPin))), owner); err == nil || !strings.Contains(err.Error(), "without a pin") {
		t.Fatalf("a pin for another test must not accept this skip: %v", err)
	}
}

func TestPinnedSkipCompletesWithoutCountingAsExecuted(t *testing.T) {
	adapter, err := New().WithSkipPins([]string{skipPin})
	if err != nil {
		t.Fatal(err)
	}
	validation, err := adapter.ValidateAttempt(stream(mixedSkipFrames(SkipPinKey(skipPin))), owner)
	if err != nil || validation.ExecutedTests != 1 || validation.SkippedTests != 1 || validation.FailureCount != 0 || !strings.Contains(validation.Description, "1 pinned skip") {
		t.Fatalf("pinned skip must complete as skipped: %+v %v", validation, err)
	}
}

// A handshake that lists no test is an empty selection or a spec that did not
// load, not an old SDK. An incompatible SDK keeps the upgrade advice.
func TestZeroTestsIsNotReportedAsAnIncompatibleSDK(t *testing.T) {
	for _, target := range []string{"", "web:finance"} {
		frames, identity := passingFrames(), owner
		if target != "" {
			frames, identity.Target = targetFrames(), target
		}
		frames = append(frames[:1], map[string]any{"type": "engine_error"}, map[string]any{"type": "end", "status": "failed"})
		frames[0]["totalTests"] = 0
		validate := func() error {
			_, err := New().ValidateAttempt(stream(frames), identity)
			return err
		}
		if err := validate(); err == nil || !strings.Contains(err.Error(), "found no tests in this spec") || strings.Contains(err.Error(), "update the CLI") {
			t.Fatalf("target %q: zero tests: %v", target, err)
		}
		frames[0]["capabilities"] = []string{"steps"}
		if err := validate(); err == nil || strings.Contains(err.Error(), "found no tests") || !strings.Contains(err.Error(), "update the CLI and @9l/playwright together") {
			t.Fatalf("target %q: incompatible SDK without tests: %v", target, err)
		}
	}
}

func TestPinnedSkipsAloneAreNotExecution(t *testing.T) {
	adapter, err := New().WithSkipPins([]string{skipPin})
	if err != nil {
		t.Fatal(err)
	}
	frames := passingFrames()
	frames[3]["status"], frames[3]["expectedStatus"] = "skipped", "skipped"
	frames[4]["outcome"], frames[4]["skipKey"] = "skipped", SkipPinKey(skipPin)
	frames = append(frames[:2], frames[3:]...) // skipped tests report no steps
	if _, err := adapter.ValidateAttempt(stream(frames), owner); err == nil || !strings.Contains(err.Error(), "no completed tests") {
		t.Fatalf("only pinned skips must not establish execution: %v", err)
	}
}

func TestSkipKeyBelongsOnlyToSkippedResults(t *testing.T) {
	adapter, err := New().WithSkipPins([]string{skipPin})
	if err != nil {
		t.Fatal(err)
	}
	missing := mixedSkipFrames("")
	delete(missing[7], "skipKey")
	malformed := mixedSkipFrames("not-a-digest")
	extra := passingFrames()
	extra[4]["skipKey"] = SkipPinKey(skipPin)
	for name, frames := range map[string][]map[string]any{"missing": missing, "malformed": malformed, "on executed test": extra} {
		if _, err := adapter.ValidateAttempt(stream(frames), owner); err == nil {
			t.Fatalf("%s skip key accepted", name)
		}
	}
}

func TestSkipPinKeyMatchesSDK(t *testing.T) {
	// Same digest as skipPinKey in packages/playwright/test/protocol.test.cjs.
	if got := SkipPinKey(skipPin); got != "65ff0be8a3e9f3cb35403edfbc5b19fc47af011c6764abf4b42abead846caedc" {
		t.Fatalf("skip pin digest drifted from the SDK: %s", got)
	}
}

func TestInvalidSkipPinsAreRejected(t *testing.T) {
	tooMany := make([]string, maxSkipPins+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("tests/a.spec.ts › test %d", i)
	}
	for name, pins := range map[string][]string{
		"no separator": {"skipped title"},
		"newline":      {"tests/a.spec.ts › two\nlines"},
		"padded":       {"tests/a.spec.ts › title "},
		"invalid utf8": {"tests/a.spec.ts › \xff"},
		"oversized":    {"tests/a.spec.ts › " + strings.Repeat("x", maxSkipPinBytes)},
		"too many":     tooMany,
	} {
		if _, err := New().WithSkipPins(pins); err == nil {
			t.Fatalf("%s pin accepted", name)
		}
	}
}

func TestNestedArtifactJSONRejectsAmbiguity(t *testing.T) {
	frames := passingFrames()
	frames[3]["artifacts"] = []any{map[string]any{"id": "artifact-1", "kind": "json", "retained": false}}
	raw := stream(frames)
	for _, mutation := range []struct{ old, replacement string }{
		{`"retained":false`, `"retained":false,"retained":false`},
		{`"retained":false`, `"retained":null`},
	} {
		changed := bytes.Replace(raw, []byte(mutation.old), []byte(mutation.replacement), 1)
		if _, err := New().ValidateAttempt(changed, owner); err == nil {
			t.Fatal("ambiguous nested artifact accepted")
		}
	}
}

func TestNestedPackageKeepsOwningConfigWithHoistedRuntime(t *testing.T) {
	root := t.TempDir()
	write := func(relative, content string) string {
		t.Helper()
		path := filepath.Join(root, relative)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	config := write("playwright.config.ts", "export default {}")
	write("package.json", `{"devDependencies":{"@playwright/test":"1.61.1"}}`)
	write("packages/app/package.json", `{"name":"nested-app"}`)
	spec := write("packages/app/tests/checkout.spec.ts", "// spec")
	binaryName := "node_modules/.bin/playwright"
	if runtime.GOOS == "windows" {
		binaryName += ".cmd"
	}
	binary := write(binaryName, "placeholder")
	if runtime.GOOS == "windows" {
		binary = ""
		write("node_modules/@playwright/test/cli.js", "placeholder")
	}
	reporter := write("node_modules/@9l/playwright/dist/reporter.js", "placeholder")
	job, err := New().Plan(spec, spec, 1)
	expectedFilter := playwright.TestFileFilter(root, filepath.Join("packages", "app", "tests", "checkout.spec.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if job.WorkDir != root || (binary != "" && job.Command[0] != binary) || !slices.Contains(job.Command, expectedFilter) || !slices.Contains(job.Command, "--config="+config) || !slices.Contains(job.Command, "--reporter="+reporter) {
		t.Fatalf("owning config/runtime lost: %+v", job)
	}
	if New().DiagnosticsEnv() != "" {
		t.Fatal("failure details must be opt-in")
	}
	detailed := New().WithFailureDetails(true)
	job, err = detailed.Plan(spec, spec, 1)
	if err != nil || !slices.Contains(job.Command, "--reporter="+reporter+",json") || detailed.DiagnosticsEnv() != "PLAYWRIGHT_JSON_OUTPUT_FILE" {
		t.Fatalf("failure details not planned: %+v %v", job, err)
	}
}

func TestCaughtGoalFailurePreservesObservedTestCounts(t *testing.T) {
	frames := passingFrames()
	frames[2]["category"], frames[2]["status"] = "goal", "failed"
	validation, err := New().ValidateAttempt(stream(frames), owner)
	if err != nil || !validation.GoalFailed || validation.FailureCount != 0 || validation.ExecutedTests != 1 {
		t.Fatalf("caught goal evidence lost: %+v %v", validation, err)
	}
	frames = passingFrames()
	frames[2]["category"], frames[2]["status"] = "action", "failed"
	validation, err = New().ValidateAttempt(stream(frames), owner)
	if err != nil || validation.GoalFailed {
		t.Fatal("ordinary caught steps are not goal failures")
	}
}

func TestAssertionsCountsFailedTestsWithAFailedAssertion(t *testing.T) {
	other := strings.Repeat("b", 64)
	frames := []map[string]any{
		{"type": "hello", "capabilities": []string{"steps", "artifact-metadata", "terminal-outcomes", "declared-outcomes"}, "totalTests": 2},
		{"type": "test_begin", "testId": testKey, "retry": 0, "expectedStatus": "passed"},
		{"type": "step_end", "testId": testKey, "retry": 0, "stepId": "step-1", "category": "assertion", "status": "failed"},
		{"type": "test_end", "testId": testKey, "retry": 0, "status": "failed", "expectedStatus": "passed", "artifacts": []any{}},
		{"type": "test_begin", "testId": other, "retry": 0, "expectedStatus": "passed"},
		{"type": "step_end", "testId": other, "retry": 0, "stepId": "step-2", "category": "browser", "status": "failed"},
		{"type": "test_end", "testId": other, "retry": 0, "status": "failed", "expectedStatus": "passed", "artifacts": []any{}},
		{"type": "test_result", "testId": testKey, "outcome": "unexpected"},
		{"type": "test_result", "testId": other, "outcome": "unexpected"},
		{"type": "end", "status": "failed"},
	}
	raw := stream(frames)
	if _, err := New().ValidateAttempt(raw, owner); err != nil {
		t.Fatal(err)
	}
	facts, err := Assertions(raw)
	if err != nil || facts.Unexpected != 2 || facts.UnexpectedWithAssertion != 1 {
		t.Fatalf("facts %+v, %v", facts, err)
	}
	if facts.Tests[testKey] != (TestAssertionFacts{Outcome: "unexpected", Attempts: 1, AssertionFailed: true}) || facts.Tests[other] != (TestAssertionFacts{Outcome: "unexpected", Attempts: 1}) {
		t.Fatalf("per-test facts %+v", facts.Tests)
	}
	// A passing assertion step inside a passing test is not a detection.
	if facts, err := Assertions(stream(passingFrames())); err != nil || facts.Unexpected != 0 || facts.UnexpectedWithAssertion != 0 || facts.Tests[testKey].Outcome != "expected" || facts.Tests[testKey].Attempts != 1 {
		t.Fatalf("passing facts %+v, %v", facts, err)
	}
	// A retried test is visible as more than one attempt, whatever its outcome.
	retried := stream([]map[string]any{
		{"type": "hello", "capabilities": []string{"steps", "artifact-metadata", "terminal-outcomes", "declared-outcomes"}, "totalTests": 1},
		{"type": "test_begin", "testId": testKey, "retry": 0, "expectedStatus": "passed"},
		{"type": "step_end", "testId": testKey, "retry": 0, "stepId": "step-1", "category": "assertion", "status": "failed"},
		{"type": "test_end", "testId": testKey, "retry": 0, "status": "failed", "expectedStatus": "passed", "artifacts": []any{}},
		{"type": "test_begin", "testId": testKey, "retry": 1, "expectedStatus": "passed"},
		{"type": "step_end", "testId": testKey, "retry": 1, "stepId": "step-2", "category": "assertion", "status": "passed"},
		{"type": "test_end", "testId": testKey, "retry": 1, "status": "passed", "expectedStatus": "passed", "artifacts": []any{}},
		{"type": "test_result", "testId": testKey, "outcome": "flaky"},
		{"type": "end", "status": "passed"},
	})
	if _, err := New().ValidateAttempt(retried, owner); err != nil {
		t.Fatal(err)
	}
	if facts, err := Assertions(retried); err != nil || facts.Tests[testKey] != (TestAssertionFacts{Outcome: "flaky", Attempts: 2, AssertionFailed: true}) {
		t.Fatalf("retried facts %+v, %v", facts.Tests, err)
	}
	if _, err := Assertions([]byte("{\"type\":\"end\"}")); err == nil {
		t.Fatal("accepted unfinished evidence")
	}
}

// A flaky outcome counts as executed and passed, and is reported as flaky.
func TestFlakyOutcomeIsCountedAsSuch(t *testing.T) {
	frames := []map[string]any{
		{"type": "hello", "capabilities": []string{"steps", "artifact-metadata", "terminal-outcomes", "declared-outcomes"}, "totalTests": 1},
		{"type": "test_begin", "testId": testKey, "retry": 0, "expectedStatus": "passed"},
		{"type": "test_end", "testId": testKey, "retry": 0, "status": "failed", "expectedStatus": "passed", "artifacts": []any{}},
		{"type": "test_begin", "testId": testKey, "retry": 1, "expectedStatus": "passed"},
		{"type": "step_end", "testId": testKey, "retry": 1, "stepId": "step-1", "category": "assertion", "status": "passed"},
		{"type": "test_end", "testId": testKey, "retry": 1, "status": "passed", "expectedStatus": "passed", "artifacts": []any{}},
		{"type": "test_result", "testId": testKey, "outcome": "flaky"},
		{"type": "end", "status": "passed"},
	}
	validation, err := New().ValidateAttempt(stream(frames), owner)
	if err != nil || validation.ExecutedTests != 1 || validation.FailureCount != 0 || validation.FlakyTests != 1 || !strings.Contains(validation.Description, "1 flaky test(s) passed on retry") {
		t.Fatalf("validation=%+v err=%v", validation, err)
	}
}

// The worker's passed assertion steps are counted from each test's last
// completed attempt, as a report and never as verified coverage, so a green
// test that asserted nothing is visible.
func TestReportedAssertionStepsComeFromTheLastCompletedAttempt(t *testing.T) {
	validation, err := New().ValidateAttempt(stream(passingFrames()), owner)
	if err != nil || validation.ReportedAssertions != 1 || validation.PassedWithoutAssertions != 0 || validation.AssertionCoverage != "unknown" || !strings.Contains(validation.Description, "1 worker-reported assertion step(s)") {
		t.Fatalf("one asserted pass: %+v, %v", validation, err)
	}
	other := strings.Repeat("b", 64)
	frames := []map[string]any{
		{"type": "hello", "capabilities": []string{"steps", "artifact-metadata", "terminal-outcomes", "declared-outcomes"}, "totalTests": 2},
		// Two passed assertions in an attempt that failed, none in the retry that passed.
		{"type": "test_begin", "testId": testKey, "retry": 0, "expectedStatus": "passed"},
		{"type": "step_end", "testId": testKey, "retry": 0, "stepId": "step-1", "category": "assertion", "status": "passed"},
		{"type": "step_end", "testId": testKey, "retry": 0, "stepId": "step-2", "category": "assertion", "status": "passed"},
		{"type": "step_end", "testId": testKey, "retry": 0, "stepId": "step-3", "category": "assertion", "status": "failed"},
		{"type": "test_end", "testId": testKey, "retry": 0, "status": "failed", "expectedStatus": "passed", "artifacts": []any{}},
		{"type": "test_begin", "testId": testKey, "retry": 1, "expectedStatus": "passed"},
		{"type": "step_end", "testId": testKey, "retry": 1, "stepId": "step-4", "category": "browser", "status": "passed"},
		{"type": "test_end", "testId": testKey, "retry": 1, "status": "passed", "expectedStatus": "passed", "artifacts": []any{}},
		// A failed test's missing assertions are not a vacuous pass.
		{"type": "test_begin", "testId": other, "retry": 0, "expectedStatus": "passed"},
		{"type": "test_end", "testId": other, "retry": 0, "status": "failed", "expectedStatus": "passed", "artifacts": []any{}},
		{"type": "test_result", "testId": testKey, "outcome": "flaky"},
		{"type": "test_result", "testId": other, "outcome": "unexpected"},
		{"type": "end", "status": "failed"},
	}
	validation, err = New().ValidateAttempt(stream(frames), owner)
	if err != nil || validation.ReportedAssertions != 0 || validation.PassedWithoutAssertions != 1 || validation.ExecutedTests != 2 || !strings.Contains(validation.Description, "0 worker-reported assertion step(s); 1 passed test(s) reported none") {
		t.Fatalf("flaky pass without assertions: %+v, %v", validation, err)
	}
}

// The status a test declared before it ran is what Playwright knew from the
// declaration, so it cannot differ between attempts of the same test.
func TestDeclaredOutcomeCannotChangeBetweenAttempts(t *testing.T) {
	frames := passingFrames()
	frames[3]["status"], frames[4]["outcome"] = "failed", "flaky"
	frames = append(frames[:4], append([]map[string]any{
		{"type": "test_begin", "testId": testKey, "retry": 1, "expectedStatus": "failed"},
		{"type": "test_end", "testId": testKey, "retry": 1, "status": "passed", "expectedStatus": "passed", "artifacts": []any{}},
	}, frames[4:]...)...)
	if _, err := New().ValidateAttempt(stream(frames), owner); err == nil || !strings.Contains(err.Error(), "changed declared outcome") {
		t.Fatalf("a declaration that changed between attempts was accepted: %v", err)
	}
}

// A failed test counts as expected only because test.fail() ran during the
// attempt (microsoft/playwright#43738 for an after hook): Playwright reports
// it green, so the receipt must say the expectation was not declared. A
// declared expected failure (test.fail('title', ...)) is not reported.
func TestRuntimeExpectedFailureIsCountedButKeepsPlaywrightSemantics(t *testing.T) {
	for _, declared := range []string{"passed", "failed"} {
		frames := passingFrames()
		frames[1]["expectedStatus"] = declared
		frames[2]["status"] = "failed"
		frames[3]["status"], frames[3]["expectedStatus"] = "failed", "failed"
		validation, err := New().ValidateAttempt(stream(frames), owner)
		want := 0
		if declared == "passed" {
			want = 1
		}
		if err != nil || validation.ExecutedTests != 1 || validation.FailureCount != 0 || validation.RuntimeExpectedFailures != want {
			t.Fatalf("declared %s: %+v, %v", declared, validation, err)
		}
		if strings.Contains(validation.Description, "runtime test.fail()") != (want == 1) {
			t.Fatalf("declared %s: description %q", declared, validation.Description)
		}
	}
	// An expected failure that passed is a failure already; it is not relabeled.
	frames := passingFrames()
	frames[3]["expectedStatus"], frames[4]["outcome"], frames[5]["status"] = "failed", "unexpected", "failed"
	validation, err := New().ValidateAttempt(stream(frames), owner)
	if err != nil || validation.FailureCount != 1 || validation.RuntimeExpectedFailures != 0 {
		t.Fatalf("unexpected pass counted as relabeled: %+v, %v", validation, err)
	}
}

func TestOldSDKRejectionExplainsCoordinatedUpgrade(t *testing.T) {
	for _, targeted := range []bool{false, true} {
		frames, identity := passingFrames(), owner
		caps := []string{"steps", "artifact-metadata", "terminal-outcomes"}
		if targeted {
			frames = targetFrames()
			identity.Target = "web:finance"
			caps = append(caps, TargetVersion)
		}
		frames[0]["capabilities"] = caps
		_, err := New().ValidateAttempt(stream(frames), identity)
		if err == nil || !strings.Contains(err.Error(), "update the CLI and @9l/playwright together") {
			t.Fatalf("targeted %v: expected coordinated-upgrade diagnostic, got %v", targeted, err)
		}
	}
}

// A test reported skipped after the worker reported a passed assertion step in
// that attempt is counted (microsoft/playwright#43676 for test.skip() in an
// afterEach). It still needs a pin and still counts as skipped. The step may be
// a hook's, so the count does not say that the body ran. Other steps and failed
// assertions do not count.
func TestSkipAfterReportedAssertionIsCounted(t *testing.T) {
	skipped, other := strings.Repeat("b", 64), strings.Repeat("c", 64)
	pinTitle := "tests/hooks.spec.ts › relabeled › runs then skips"
	pin := SkipPinKey(pinTitle)
	pinned, err := New().WithSkipPins([]string{pinTitle})
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		category string
		status   string
	}{
		{"assertion", "passed"},
		{"assertion", "failed"},
		{"browser", "passed"},
		{"action", "passed"},
		{"fixture", "passed"},
		{"other", "passed"},
		{"goal", "passed"},
		{"", ""},
	} {
		asserted := step.category == "assertion" && step.status == "passed"
		frames := []map[string]any{
			{"type": "hello", "capabilities": Capabilities, "totalTests": 2},
			{"type": "test_begin", "testId": skipped, "retry": 0, "expectedStatus": "passed"},
		}
		if step.category != "" {
			frames = append(frames, map[string]any{"type": "step_end", "testId": skipped, "retry": 0, "stepId": "step-1", "category": step.category, "status": step.status})
		}
		frames = append(frames,
			map[string]any{"type": "test_end", "testId": skipped, "retry": 0, "status": "skipped", "expectedStatus": "skipped", "artifacts": []any{}},
			map[string]any{"type": "test_begin", "testId": other, "retry": 0, "expectedStatus": "passed"},
			map[string]any{"type": "step_end", "testId": other, "retry": 0, "stepId": "step-2", "category": "assertion", "status": "passed"},
			map[string]any{"type": "test_end", "testId": other, "retry": 0, "status": "passed", "expectedStatus": "passed", "artifacts": []any{}},
			map[string]any{"type": "test_result", "testId": skipped, "outcome": "skipped", "skipKey": pin},
			map[string]any{"type": "test_result", "testId": other, "outcome": "expected"},
			map[string]any{"type": "end", "status": "passed"},
		)
		if _, err := New().ValidateAttempt(stream(frames), owner); err == nil {
			t.Fatal("a relabeled skip without a pin was accepted")
		}
		validation, err := pinned.ValidateAttempt(stream(frames), owner)
		want := 0
		if asserted {
			want = 1
		}
		if err != nil || validation.ExecutedTests != 1 || validation.SkippedTests != 1 || validation.SkippedAfterAssertions != want || validation.ReportedAssertions != 1 {
			t.Fatalf("step %+v: %+v, %v", step, validation, err)
		}
		if strings.Contains(validation.Description, "had reported a passed assertion step") != asserted {
			t.Fatalf("asserted %v: description %q", asserted, validation.Description)
		}
	}
}

// The signal comes from the last attempt, like reportedFinal: an attempt that
// asserted and was relabeled skipped must not mark a later retry that is
// skipped before any assertion step, and the reverse order must count.
func TestSkipAfterAssertionsReflectsTheLastAttempt(t *testing.T) {
	skipped, other := strings.Repeat("b", 64), strings.Repeat("c", 64)
	pinTitle := "tests/hooks.spec.ts › relabeled › skips on retry"
	pin := SkipPinKey(pinTitle)
	pinned, err := New().WithSkipPins([]string{pinTitle})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name     string
		asserted []bool // per attempt: a passed assertion step before the skip
		want     int
	}{
		{"asserted then bare skip", []bool{true, false}, 0},
		{"bare skip then asserted", []bool{false, true}, 1},
		{"asserted on both attempts", []bool{true, true}, 1},
	} {
		frames := []map[string]any{{"type": "hello", "capabilities": Capabilities, "totalTests": 2}}
		for retry, asserted := range test.asserted {
			frames = append(frames, map[string]any{"type": "test_begin", "testId": skipped, "retry": retry, "expectedStatus": "passed"})
			if asserted {
				frames = append(frames, map[string]any{"type": "step_end", "testId": skipped, "retry": retry, "stepId": fmt.Sprintf("step-%d", retry+1), "category": "assertion", "status": "passed"})
			}
			frames = append(frames, map[string]any{"type": "test_end", "testId": skipped, "retry": retry, "status": "skipped", "expectedStatus": "skipped", "artifacts": []any{}})
		}
		frames = append(frames,
			map[string]any{"type": "test_begin", "testId": other, "retry": 0, "expectedStatus": "passed"},
			map[string]any{"type": "step_end", "testId": other, "retry": 0, "stepId": "step-3", "category": "assertion", "status": "passed"},
			map[string]any{"type": "test_end", "testId": other, "retry": 0, "status": "passed", "expectedStatus": "passed", "artifacts": []any{}},
			map[string]any{"type": "test_result", "testId": skipped, "outcome": "skipped", "skipKey": pin},
			map[string]any{"type": "test_result", "testId": other, "outcome": "expected"},
			map[string]any{"type": "end", "status": "passed"},
		)
		validation, err := pinned.ValidateAttempt(stream(frames), owner)
		if err != nil || validation.SkippedAfterAssertions != test.want {
			t.Fatalf("%s: %+v, %v", test.name, validation, err)
		}
		if strings.Contains(validation.Description, "had reported a passed assertion step") != (test.want == 1) {
			t.Fatalf("%s: description %q", test.name, validation.Description)
		}
	}
}

func TestBrowserOriginFrames(t *testing.T) {
	const allowed = "http://127.0.0.1:8000"
	const other = "http://127.0.0.1:8001"
	adapter := New().WithOrigins([]string{allowed})
	frames := func() []map[string]any {
		evidence := passingFrames()
		origin := map[string]any{"type": "test_origins", "testId": testKey, "retry": 0, "truncated": false,
			"blocked": true, "origins": []map[string]any{{"origin": allowed, "count": 2, "blocked": 0}, {"origin": other, "count": 1, "blocked": 1}}}
		return slices.Insert(evidence, 3, origin)
	}
	outcome, err := adapter.ValidateAttempt(stream(frames()), owner)
	if err != nil || outcome.FailureCount != 0 || outcome.ExecutedTests != 1 || len(outcome.BrowserOrigins) != 1 ||
		!outcome.BrowserOrigins[0].Blocked || outcome.BrowserOrigins[0].Origins[1].Blocked != 1 {
		t.Fatalf("expected a passing test with a blocked origin, got %+v, %v", outcome, err)
	}
	for name, replace := range map[string]any{
		"path":         other + "/private",
		"query":        other + "?private",
		"userinfo":     "http://private@127.0.0.1:8001",
		"noncanonical": "HTTP://127.0.0.1:8001",
		"duplicate":    allowed,
	} {
		t.Run(name, func(t *testing.T) {
			raw := frames()
			raw[3]["origins"].([]map[string]any)[1]["origin"] = replace
			if _, err := adapter.ValidateAttempt(stream(raw), owner); err == nil {
				t.Fatal("invalid origin accepted")
			}
		})
	}
	for name, mutate := range map[string]func([]map[string]any) []map[string]any{
		"missing":       func(f []map[string]any) []map[string]any { return slices.Delete(f, 3, 4) },
		"duplicates":    func(f []map[string]any) []map[string]any { return slices.Insert(f, 3, f[3]) },
		"late":          func(f []map[string]any) []map[string]any { f[3], f[4] = f[4], f[3]; return f },
		"stale run":     func(f []map[string]any) []map[string]any { f[3]["runId"] = "run-stale"; return f },
		"stale retry":   func(f []map[string]any) []map[string]any { f[3]["retry"] = 1; return f },
		"contradiction": func(f []map[string]any) []map[string]any { f[3]["blocked"] = false; return f },
		"invalid count": func(f []map[string]any) []map[string]any {
			f[3]["origins"].([]map[string]any)[0]["count"] = maxOriginCount + 1
			return f
		},
		"oversized origin list": func(f []map[string]any) []map[string]any {
			entries := make([]map[string]any, maxOrigins+1)
			for i := range entries {
				entries[i] = map[string]any{"origin": fmt.Sprintf("http://127.0.0.1:%d", 9000+i), "count": 1, "blocked": 1}
			}
			f[3]["origins"] = entries
			return f
		},
		"extra entry field": func(f []map[string]any) []map[string]any {
			f[3]["origins"].([]map[string]any)[0]["storageState"] = "synthetic canary"
			return f
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := adapter.ValidateAttempt(stream(mutate(frames())), owner); err == nil {
				t.Fatal("invalid origin stream accepted")
			}
		})
	}
	bounded := frames()
	bounded[3]["origins"] = []any{}
	bounded[3]["truncated"] = true
	if _, err := adapter.ValidateAttempt(stream(bounded), owner); err != nil {
		t.Fatalf("truncation may omit blocked entries, got %v", err)
	}
}

func TestCanonicalBrowserOrigin(t *testing.T) {
	for raw, expected := range map[string]string{
		"HTTPS://Example.TEST:0443/":     "https://example.test",
		"ws://127.0.0.1:8000":            "ws://127.0.0.1:8000",
		"http://[::ffff:127.0.0.1]:8080": "http://[::ffff:7f00:1]:8080",
		"http://127.1":                   "", "http://localhost:": "", "http://user@localhost": "", "file://localhost": "",
	} {
		result, err := CanonicalOrigin(raw)
		if result != expected || (err != nil) != (expected == "") {
			t.Errorf("canonical origin for %q = %q, %v", raw, result, err)
		}
	}
}
