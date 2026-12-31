package playwrightsdk

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Quality-Max/9lives-runner/internal/runner"
	"github.com/Quality-Max/9lives-runner/internal/strictjson"
)

const Version = "9l.engine/1"
const TargetVersion = "9l.target/7"
const maxFrameBytes = 16 * 1024
const maxEvents = 10000
const maxProtocolBytes = 4 << 20

var testID = regexp.MustCompile(`^[a-f0-9]{64}$`)
var stepID = regexp.MustCompile(`^step-[1-9][0-9]{0,8}$`)

type event struct {
	Version        string   `json:"version"`
	RunID          string   `json:"runId"`
	JobID          string   `json:"jobId"`
	AttemptID      string   `json:"attemptId"`
	Seq            int      `json:"seq"`
	Type           string   `json:"type"`
	Capabilities   []string `json:"capabilities"`
	TotalTests     int      `json:"totalTests"`
	TestID         string   `json:"testId"`
	Retry          int      `json:"retry"`
	StepID         string   `json:"stepId"`
	Category       string   `json:"category"`
	Status         string   `json:"status"`
	ExpectedStatus string   `json:"expectedStatus"`
	Outcome        string   `json:"outcome"`
	SkipKey        string   `json:"skipKey"`
	Artifacts      []struct {
		ID       string `json:"id"`
		Kind     string `json:"kind"`
		Retained bool   `json:"retained"`
	} `json:"artifacts"`
	TargetID      string                   `json:"targetId"`
	TargetVersion string                   `json:"targetVersion"`
	DeviceReuse   string                   `json:"deviceReuse"`
	Operation     string                   `json:"operation"`
	Control       string                   `json:"control"`
	Reason        string                   `json:"reason"`
	IOSRuntime    *runner.IOSRuntime       `json:"iosRuntime"`
	Runtime       *runner.AndroidRuntime   `json:"runtime"`
	Setup         *runner.TargetSetup      `json:"setup"`
	Origins       []runner.BrowserOrigin   `json:"origins"`
	Blocked       bool                     `json:"blocked"`
	Truncated     bool                     `json:"truncated"`
	Diagnostic    *runner.TargetDiagnostic `json:"diagnostic"`
	Layer         *runner.TargetLayer      `json:"layer"`
}

type testState struct {
	deviceReuse   string
	worker        string
	nativeRuntime any // comparable native runtime without its test ID
	began         int
	retry         int
	active        bool
	origins       bool
	statuses      []string
	// declared is the expected status the worker reported before the first
	// attempt ran; expected is the one it reported when the last attempt
	// ended. They differ when a modifier ran during an attempt.
	declared     string
	expected     string
	final        bool
	goalFailed   bool
	targetFailed bool
	assertions   int
	runtime      bool
	// setupOpen and setupRecheck record a driver classification made before
	// the test ran and one made after a failed assertion; setupUnrecovered
	// that a record exists whose recovery did not restore the baseline (a
	// recheck record never does), so the test cannot pass.
	setupOpen        bool
	setupRecheck     bool
	setupUnrecovered bool
	diagnostic       bool
	// layer is the layer a driver's probes named for the test's failed
	// operation; at most one record per test. layerOperation and
	// layerReason are the operation and stop reason it was probed for;
	// agentCode is its code for a refused Android fill.
	layer, layerOperation, layerReason, agentCode string
	// reportedAttempt counts the assertion steps the worker reported as passed
	// in the attempt in progress; reportedFinal and finalStatus keep the last
	// completed attempt's count and status.
	reportedAttempt int
	reportedFinal   int
	finalStatus     string
	// skippedAfterAssertions marks a test whose last attempt ended skipped
	// after the worker had reported a passed assertion step in it: the body
	// ran before a modifier relabeled the result.
	skippedAfterAssertions bool
	// failedAttempt is the failed step the attempt in progress attributes
	// its failure to, and failedFinal that of the last completed attempt;
	// see attribute. setupClass is a setup classification that was not
	// recovered.
	failedAttempt failedStep
	failedFinal   failedStep
	setupClass    string
	setupPhase    string
}

// failedStep is the step a test's failure is attributed to, with the number
// of failed steps in the same attempt.
type failedStep struct {
	category, operation, control, reason string
	count                                int
}

// attribute keeps the first failed target operation, else the first failed
// assertion, else the first failed step. A typed target step ends after the
// browser calls inside it, and a test.step after the expect inside it, so
// the first failure alone would name the wrapper's child or the wrapper.
func (step *failedStep) attribute(category, operation, control, reason string) {
	rank := func(category, operation string) int {
		switch {
		case operation != "":
			return 2
		case category == "assertion":
			return 1
		}
		return 0
	}
	step.count++
	if step.count == 1 || rank(category, operation) > rank(step.category, step.operation) {
		step.category, step.operation, step.control, step.reason = category, operation, control, reason
	}
}

func TargetID(target string) string {
	sum := sha256.Sum256([]byte(target))
	return hex.EncodeToString(sum[:])
}

func invalid(reason string) (runner.Validation, error) {
	return runner.Validation{}, fmt.Errorf("invalid SDK engine evidence: %s", reason)
}

// skipPins holds SkipPinKey digests the caller declared before the run. A
// skipped test is complete evidence only when its key is pinned.
func validate(raw []byte, identity runner.AttemptIdentity, skipPins map[string]bool, allowOrigins []string) (runner.Validation, error) {
	if identity.RunID == "" || identity.JobID == "" || identity.AttemptID == "" {
		return invalid("missing owning attempt identity")
	}
	if len(raw) == 0 || len(raw) > maxProtocolBytes || !bytes.HasSuffix(raw, []byte("\n")) || !utf8.Valid(raw) {
		return invalid("missing, oversized or unfinished stream")
	}
	if bytes.Count(raw, []byte("\n")) > maxEvents {
		return invalid("event limit exceeded")
	}
	lines := bytes.Split(raw[:len(raw)-1], []byte("\n"))
	tests := make(map[string]*testState)
	// A claimed reuse must follow a completed passing lease of this exact
	// worker, build, agent and runtime. A failure retires that identity.
	type lease struct {
		runtime any
		end     int
	}
	workers := map[string]lease{}
	steps := make(map[string]bool)
	allowed := make(map[string]bool, len(allowOrigins))
	for _, origin := range allowOrigins {
		allowed[origin] = true
	}
	total, unpinned := 0, 0
	targeted := identity.Target != ""
	if targeted && !ValidTarget(identity.Target) {
		return invalid("unsupported owning target")
	}
	manifestClosed := false
	ended, summarizing := false, false
	validation := runner.Validation{AssertionCoverage: "unknown", Description: "9l.engine/1; attempt-bound step evidence; verified assertion count unavailable; artifact metadata only"}
	for index, line := range lines {
		frame, err := decodeEvent(line)
		if err != nil {
			return invalid("malformed frame")
		}
		if ended {
			return invalid("event after terminal outcome")
		}
		if frame.Version != Version {
			return invalid("unsupported protocol version")
		}
		if frame.RunID != identity.RunID || frame.JobID != identity.JobID || frame.AttemptID != identity.AttemptID {
			return invalid("foreign attempt identity")
		}
		if frame.Seq != index+1 {
			return invalid("duplicate or out-of-order sequence")
		}
		if (targeted && frame.TargetID != TargetID(identity.Target)) || (!targeted && frame.TargetID != "") {
			return invalid("missing or foreign target identity")
		}
		if index == 0 {
			caps := frame.Capabilities
			if targeted {
				if frame.TargetVersion != TargetVersion || len(caps) != 5 || caps[4] != TargetVersion {
					return invalid("unsupported target contract; update the CLI and @9l/playwright together")
				}
				caps = caps[:4]
			} else if frame.TargetVersion != "" {
				return invalid("unexpected target contract")
			}
			if frame.Type != "hello" || frame.TotalTests < 0 || frame.TotalTests > maxEvents || !equalCapabilities(caps) {
				return invalid("missing handshake or unsupported capabilities; update the CLI and @9l/playwright together")
			}
			if frame.TotalTests == 0 {
				// Playwright reports an unmatched filter, a config that excludes
				// the spec and a file that fails to load alike, and the stream
				// carries no error text, so this names all of them. It is not a
				// NoTestsInSpecError, which would claim nothing failed to load.
				return invalid("Playwright found no tests in this spec: the spec or an import may have failed to load, or the config may not include it (testDir, testMatch, testIgnore)")
			}
			total = frame.TotalTests
			continue
		}
		state := tests[frame.TestID]
		switch frame.Type {
		case "required_test":
			if !targeted || manifestClosed || !testID.MatchString(frame.TestID) || state != nil || len(tests) >= total {
				return invalid("invalid required target test")
			}
			tests[frame.TestID] = &testState{retry: -1}
		case "test_begin":
			if targeted {
				manifestClosed = true
				if len(tests) != total || state == nil || frame.Retry != 0 {
					return invalid("incomplete target manifest or repeated target test")
				}
			}
			if summarizing || !testID.MatchString(frame.TestID) || frame.Retry < 0 || frame.Retry > maxEvents {
				return invalid("invalid test attempt")
			}
			if state == nil {
				if frame.Retry != 0 || len(tests) >= total {
					return invalid("unexpected test attempt")
				}
				state = &testState{retry: -1}
				tests[frame.TestID] = state
			}
			// Playwright retries every test in a serial group, including prior
			// expected and skipped attempts. Validate ordering, not retry policy.
			if state.active || state.final || frame.Retry != state.retry+1 {
				return invalid("duplicate or late test attempt")
			}
			// The declaration is what Playwright knew before the test ran; it
			// cannot change between attempts.
			if !oneOf(frame.ExpectedStatus, "passed", "failed", "skipped") || (state.declared != "" && state.declared != frame.ExpectedStatus) {
				return invalid("missing or changed declared outcome")
			}
			state.retry, state.active, state.reportedAttempt, state.declared = frame.Retry, true, 0, frame.ExpectedStatus
			state.began = frame.Seq
			state.failedAttempt = failedStep{}
			state.origins = false
		case "ios_runtime":
			if !strings.HasPrefix(identity.Target, "ios:") || summarizing || state == nil || !state.active || frame.Retry != state.retry || state.runtime || frame.IOSRuntime == nil || !validIOSRuntime(*frame.IOSRuntime) {
				return invalid("missing, foreign or malformed iOS runtime")
			}
			state.runtime = true
			if frame.IOSRuntime.DeviceProtocol != "" {
				state.nativeRuntime = *frame.IOSRuntime
				state.worker = frame.IOSRuntime.Worker
			}
			frame.IOSRuntime.TestID = frame.TestID
			validation.IOSRuntimes = append(validation.IOSRuntimes, *frame.IOSRuntime)
		case "target_runtime":
			if !strings.HasPrefix(identity.Target, "android:") || summarizing || state == nil || !state.active || frame.Retry != state.retry || state.runtime || frame.Runtime == nil || !validAndroidRuntime(*frame.Runtime) {
				return invalid("missing, foreign or malformed Android runtime")
			}
			state.runtime = true
			if frame.Runtime.DeviceProtocol != "" {
				state.nativeRuntime = *frame.Runtime
				state.worker = frame.Runtime.Worker
			}
			frame.Runtime.TestID = frame.TestID
			validation.AndroidRuntimes = append(validation.AndroidRuntimes, *frame.Runtime)
		case "target_setup":
			if !nativeTarget(identity.Target) || summarizing || state == nil || !state.active || frame.Retry != state.retry || frame.Setup == nil || !validTargetSetup(*frame.Setup) ||
				(strings.HasPrefix(frame.Setup.Reason, "launch-") && !strings.HasPrefix(identity.Target, "android:")) ||
				(frame.Setup.Stage == runner.SetupStageOpen && (state.setupOpen || state.setupRecheck)) || (frame.Setup.Stage == runner.SetupStageRecheck && state.setupRecheck) {
				return invalid("missing, foreign, repeated or malformed target setup classification")
			}
			if frame.Setup.Stage == runner.SetupStageOpen {
				state.setupOpen = true
			} else {
				state.setupRecheck = true
			}
			if frame.Setup.Recovery == nil || !frame.Setup.Recovery.Restored {
				state.setupUnrecovered = true
				state.setupClass = frame.Setup.Classification
				state.setupPhase = frame.Setup.Phase
			}
			frame.Setup.TestID = frame.TestID
			validation.TargetSetup = append(validation.TargetSetup, *frame.Setup)
		case "target_diagnostic":
			if !nativeTarget(identity.Target) || summarizing || state == nil || !state.active || frame.Retry != state.retry || state.diagnostic || frame.Diagnostic == nil || !validTargetDiagnostic(*frame.Diagnostic) {
				return invalid("missing, foreign, repeated or malformed target diagnostic")
			}
			state.diagnostic = true
			frame.Diagnostic.TestID = frame.TestID
			validation.TargetDiagnostics = append(validation.TargetDiagnostics, *frame.Diagnostic)
		case "target_layer":
			if !nativeTarget(identity.Target) || summarizing || state == nil || !state.active || frame.Retry != state.retry || state.layer != "" || frame.Layer == nil || !validTargetLayer(*frame.Layer) ||
				(frame.Layer.AgentCode != "" && !strings.HasPrefix(identity.Target, "android:")) {
				return invalid("missing, foreign, repeated or malformed target layer record")
			}
			state.layer, state.layerOperation, state.layerReason, state.agentCode = frame.Layer.Layer, frame.Layer.Operation, frame.Layer.Reason, frame.Layer.AgentCode
			frame.Layer.TestID = frame.TestID
			validation.TargetLayers = append(validation.TargetLayers, *frame.Layer)
		case "step_end":
			if summarizing || state == nil || !state.active || frame.Retry != state.retry || !stepID.MatchString(frame.StepID) || steps[frame.StepID] {
				return invalid("foreign, duplicate or late step")
			}
			if !oneOf(frame.Category, "action", "assertion", "browser", "fixture", "other", "goal") || !oneOf(frame.Status, "passed", "failed") {
				return invalid("unsupported step outcome")
			}
			// A stop reason is the target fixture's closed token for a failed
			// typed operation; nothing else of an error crosses the bridge.
			if frame.Reason != "" && (frame.Operation == "" || frame.Status != "failed" || !stopReason.MatchString(frame.Reason)) {
				return invalid("unsupported target stop reason")
			}
			// A control is the identifier-shaped test ID a failed control
			// operation addressed; app-level operations and passed steps name none.
			if frame.Control != "" && (frame.Status != "failed" || !oneOf(frame.Operation, targetControlOperations...) || !targetControl.MatchString(frame.Control)) {
				return invalid("unsupported target control")
			}
			steps[frame.StepID] = true
			if frame.Category == "assertion" && frame.Status == "passed" {
				state.reportedAttempt++
			}
			if frame.Status == "failed" {
				state.failedAttempt.attribute(frame.Category, frame.Operation, frame.Control, frame.Reason)
			}
			if frame.Operation != "" {
				assertion := oneOf(frame.Operation, targetAssertions...)
				if !targeted || !(assertion || oneOf(frame.Operation, targetActions...)) || (assertion && frame.Category != "assertion") || (!assertion && frame.Category != "action") {
					return invalid("unsupported target operation")
				}
				if frame.Status == "failed" {
					state.targetFailed = true
				} else if assertion {
					state.assertions++
				}
			}
			if frame.Category == "goal" && frame.Status == "failed" {
				validation.GoalFailed, state.goalFailed = true, true
			}
		case "test_origins":
			if summarizing || state == nil || !state.active || state.origins || state.retry != frame.Retry {
				return invalid("missing, foreign or duplicate browser origin summary")
			}
			summary := runner.BrowserOrigins{TestID: frame.TestID, Retry: frame.Retry, Origins: frame.Origins, Blocked: frame.Blocked, Truncated: frame.Truncated}
			if !validOriginSummary(summary, allowed) {
				return invalid("malformed browser origin summary")
			}
			state.origins = true
			validation.BrowserOrigins = append(validation.BrowserOrigins, summary)
		case "test_end":
			if summarizing || state == nil || !state.active || frame.Retry != state.retry {
				return invalid("missing or duplicate test end")
			}
			if !oneOf(frame.Status, "passed", "failed", "timedOut", "skipped") || !oneOf(frame.ExpectedStatus, "passed", "failed", "skipped") {
				return invalid("unfinished or unsupported test status")
			}
			if len(allowed) > 0 && frame.Status != "skipped" && !state.origins {
				return invalid("browser origin policy needs an instrumented @9l/playwright test")
			}
			if targeted {
				// Skips stay subject to --pin-skip. An expected failure would
				// let a failed target operation report success.
				switch {
				case frame.ExpectedStatus == "failed":
					return invalid("target tests cannot expect failure")
				case frame.Status != "failed" && frame.Status != "timedOut" && state.targetFailed:
					return invalid("target test hid a failed target operation")
				case frame.Status == "passed" && state.assertions == 0:
					return invalid("target test passed without a successful target assertion")
				case frame.Status == "passed" && strings.HasPrefix(identity.Target, "android:") && !state.runtime:
					return invalid("Android test passed without runtime identity")
				case frame.Status == "passed" && strings.HasPrefix(identity.Target, "ios:") && !state.runtime:
					return invalid("iOS test passed without runtime identity")
				case frame.Status == "passed" && state.setupUnrecovered:
					return invalid("target test passed after an unrecovered setup classification")
				case frame.Status != "failed" && frame.Status != "timedOut" && state.diagnostic:
					return invalid("only a failed target test can carry a failure diagnostic")
				case frame.Status != "failed" && frame.Status != "timedOut" && state.layer != "":
					return invalid("only a failed target test can carry a failure layer")
				}
			}
			if state.expected != "" && state.expected != frame.ExpectedStatus {
				return invalid("changed expected outcome")
			}
			if len(frame.Artifacts) > 32 {
				return invalid("artifact limit exceeded")
			}
			for i, artifact := range frame.Artifacts {
				if artifact.ID != fmt.Sprintf("artifact-%d", i+1) || artifact.Retained || !oneOf(artifact.Kind, "image", "json", "other") {
					return invalid("unsupported artifact metadata")
				}
			}
			if frame.DeviceReuse != "" {
				if !(strings.HasPrefix(identity.Target, "android:") || strings.HasPrefix(identity.Target, "ios:")) || !runner.ValidDeviceReuse(frame.DeviceReuse) {
					return invalid("invalid device reuse decision")
				}
				if state.runtime && state.nativeRuntime == nil {
					return invalid("device reuse requires an owned native runtime")
				}
				previous, exists := workers[state.worker]
				if frame.DeviceReuse == "reused" {
					if !exists || previous.end >= state.began || previous.runtime != state.nativeRuntime {
						return invalid("no compatible previous native flow")
					}
				} else if exists {
					return invalid("unexpected repeat of a device owner")
				}
				if state.nativeRuntime != nil {
					next := lease{end: frame.Seq}
					if frame.Status == "passed" && frame.DeviceReuse != "fresh" && frame.DeviceReuse != "unverified" {
						next.runtime = state.nativeRuntime
					}
					workers[state.worker] = next
				}
				state.deviceReuse = frame.DeviceReuse
			}
			state.active, state.expected = false, frame.ExpectedStatus
			state.statuses = append(state.statuses, frame.Status)
			if frame.Status != "skipped" {
				state.reportedFinal, state.finalStatus = state.reportedAttempt, frame.Status
				state.failedFinal = state.failedAttempt
			} else {
				// From the last attempt only: a skip before any reported
				// assertion step did not run the body, whatever an earlier
				// attempt of this test did.
				state.skippedAfterAssertions = state.reportedAttempt > 0
			}
		case "test_result":
			summarizing = true
			if state == nil || state.active || state.final || len(state.statuses) == 0 {
				return invalid("missing, duplicate or unfinished test result")
			}
			if frame.Outcome != outcome(state) {
				return invalid("inconsistent test outcome")
			}
			state.final = true
			// One entry per test, in result order. Only the opt-in
			// diagnostics report can add titles and durations.
			listed := runner.TestOutcome{TestID: frame.TestID, Status: runner.TestPassed}
			if state.deviceReuse != "" {
				if total > runner.MaxReportedTests {
					return invalid("too many native flows")
				}
				listed.AttemptID = identity.FlowAttempt(frame.TestID)
				listed.DeviceReuse = state.deviceReuse
				listed.TargetAssertions = state.assertions
			}
			switch frame.Outcome {
			case "skipped":
				listed.Status = runner.TestSkipped
			case "flaky":
				listed.Status = runner.TestFlaky
			case "unexpected":
				listed.Status, listed.Class = runner.TestFailed, failedTest(frame.TestID, state).Class
			}
			validation.Tests = append(validation.Tests, listed)
			if frame.Outcome == "skipped" {
				if !testID.MatchString(frame.SkipKey) {
					return invalid("invalid skip key")
				}
				validation.SkippedTests++
				if !skipPins[frame.SkipKey] {
					unpinned++
				}
				if state.skippedAfterAssertions {
					validation.SkippedAfterAssertions++
				}
			} else {
				validation.ExecutedTests++
				validation.TargetAssertions += state.assertions
				if frame.Outcome == "flaky" {
					validation.FlakyTests++
				}
				// A failure that counts as expected only because test.fail()
				// ran during the attempt. Playwright reports it green either
				// way; the receipt says the expectation was not declared.
				if frame.Outcome == "expected" && state.finalStatus == "failed" && state.declared == "passed" {
					validation.RuntimeExpectedFailures++
				}
				// Worker-reported, from the last completed attempt: a signal
				// that a passed test asserted nothing, never verified coverage.
				validation.ReportedAssertions += state.reportedFinal
				if state.finalStatus == "passed" && state.reportedFinal == 0 {
					validation.PassedWithoutAssertions++
				}
				if frame.Outcome == "unexpected" {
					if len(validation.FailedTests) < runner.MaxFailureSummaryTests {
						validation.FailedTests = append(validation.FailedTests, failedTest(frame.TestID, state))
					}
					validation.FailureCount++
					// Preserve failures in other tests even if a goal failed
					// (including a caught goal error) elsewhere in this file.
					if !state.goalFailed {
						validation.NonGoalFailureCount++
					}
				}
			}
		case "end":
			if !oneOf(frame.Status, "passed", "failed") || len(tests) != total {
				return invalid("incomplete terminal outcome")
			}
			for _, test := range tests {
				if !test.final || test.active {
					return invalid("missing final test evidence")
				}
			}
			if validation.ExecutedTests == 0 {
				return invalid("no completed tests")
			}
			if unpinned != 0 {
				return invalid("selected tests were skipped without a pin")
			}
			if validation.SkippedTests != 0 {
				validation.Description += fmt.Sprintf("; %d pinned skip(s)", validation.SkippedTests)
			}
			if validation.FlakyTests != 0 {
				validation.Description += fmt.Sprintf("; %d flaky test(s) passed on retry", validation.FlakyTests)
			}
			validation.Description += fmt.Sprintf("; %d worker-reported assertion step(s)", validation.ReportedAssertions)
			if validation.PassedWithoutAssertions != 0 {
				validation.Description += fmt.Sprintf("; %d passed test(s) reported none", validation.PassedWithoutAssertions)
			}
			if validation.RuntimeExpectedFailures != 0 {
				validation.Description += fmt.Sprintf("; %d failed test(s) expected to fail only by a runtime test.fail()", validation.RuntimeExpectedFailures)
			}
			if validation.SkippedAfterAssertions != 0 {
				validation.Description += fmt.Sprintf("; %d skipped test(s) had reported a passed assertion step", validation.SkippedAfterAssertions)
			}
			if len(validation.TargetSetup) != 0 {
				// A test may carry an open and a recheck record; count tests, not records.
				classified := map[string]bool{}
				for _, setup := range validation.TargetSetup {
					classified[setup.TestID] = true
				}
				validation.Description += fmt.Sprintf("; %d test(s) carry a driver setup classification", len(classified))
			}
			if len(validation.TargetDiagnostics) != 0 {
				validation.Description += fmt.Sprintf("; %d opt-in failure diagnostic(s)", len(validation.TargetDiagnostics))
			}
			if len(validation.TargetLayers) != 0 {
				validation.Description += fmt.Sprintf("; %d failed test(s) carry a driver-probed failure layer", len(validation.TargetLayers))
			}
			if (frame.Status == "passed") != (validation.FailureCount == 0) {
				return invalid("inconsistent terminal outcome")
			}
			ended = true
		default:
			return invalid("unexpected event or worker error")
		}
	}
	if !ended {
		return invalid("missing terminal outcome")
	}
	if targeted {
		validation.Description += "; 9l.target/7; required target tests; worker-reported target assertion count only"
	}
	return validation, nil
}

// failedTest summarizes a failed test from its validated frames only: its
// digest, final status, attributed step and setup classification.
func failedTest(id string, state *testState) runner.FailedTestSummary {
	step := state.failedFinal
	var phase string
	if step.operation == "open" {
		phase = state.setupPhase
	}
	layer, agentCode := failedLayer(step, state)
	return runner.FailedTestSummary{
		TestID: id, Status: state.finalStatus,
		Class: runner.EngineFailureClass(state.finalStatus, step.category, step.reason, state.setupClass),
		Step:  step.category, Operation: step.operation, Control: step.control, Reason: step.reason,
		Setup: state.setupClass, SetupPhase: phase,
		Layer: layer, AgentCode: agentCode,
		FailedSteps: min(step.count, runner.MaxFailureSummaryCount), Attempts: len(state.statuses),
	}
}

// failedLayer names the probed layer and agent code beside the step it was probed for: the
// probe follows one failed target operation, so a failure attributed to
// another step, or to that operation for another reason, carries none. The
// record itself stays in the receipt either way.
func failedLayer(step failedStep, state *testState) (layer, agentCode string) {
	if step.operation == "" || step.operation != state.layerOperation || step.reason != state.layerReason {
		return "", ""
	}
	return state.layer, state.agentCode
}

// Match Playwright test.outcome(): an expected attempt after an unexpected
// attempt is flaky; skipped attempts do not prove execution.
func outcome(state *testState) string {
	expected, unexpected := false, false
	for _, status := range state.statuses {
		if status == "skipped" {
			continue
		}
		if status == state.expected {
			expected = true
		} else {
			unexpected = true
		}
	}
	if !expected && !unexpected {
		return "skipped"
	}
	if expected && unexpected {
		return "flaky"
	}
	if unexpected {
		return "unexpected"
	}
	return "expected"
}

// The typed operations of the shared target fixture (9l.target/7). Queries
// such as bounds, viewport, query-visible, query-text and foreground are actions:
// executed, never assertions.
var targetActions = []string{"open", "reset", "tap", "fill", "back", "hide-keyboard", "scroll", "tap-at", "bounds", "viewport", "terminate", "activate", "screen-digest", "query-visible", "query-text", "foreground", "fingerprint", "biometric", "answer-alert"}
var targetAssertions = []string{"assert-visible", "assert-hidden", "assert-text", "assert-state", "assert-keyboard", "assert-error"}

// targetControlOperations address one control by test ID and may name it;
// targetControl is the identifier shape a named control has.
var targetControlOperations = []string{"tap", "fill", "scroll", "bounds", "query-visible", "query-text", "assert-visible", "assert-hidden", "assert-text", "assert-state", "assert-error"}
var targetControl = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)

// Capabilities is the exact capability list a hello frame must carry. The
// SDK declares the same list in its package metadata so doctor can compare
// an installed SDK with this engine without running it.
var Capabilities = []string{"steps", "artifact-metadata", "terminal-outcomes", "declared-outcomes"}

func equalCapabilities(values []string) bool     { return slices.Equal(values, Capabilities) }
func oneOf(value string, allowed ...string) bool { return slices.Contains(allowed, value) }

// Reject unknown/missing/duplicate fields rather than accepting a best-effort
// JSON object. Errors never echo worker-controlled values into a receipt.
func decodeEvent(raw []byte) (event, error) {
	var frame event
	if len(raw) == 0 || len(raw)+1 > maxFrameBytes {
		return frame, fmt.Errorf("invalid frame size")
	}
	// A frame is exactly one object: no surrounding whitespace, so a CRLF
	// stream or padding after a valid value is rejected rather than trimmed.
	if raw[0] != '{' || raw[len(raw)-1] != '}' {
		return frame, fmt.Errorf("unframed object")
	}
	if err := strictjson.Value(json.NewDecoder(bytes.NewReader(raw))); err != nil {
		return frame, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return frame, fmt.Errorf("expected object")
	}
	values := make(map[string]json.RawMessage)
	for decoder.More() {
		key, err := decoder.Token()
		name, ok := key.(string)
		if err != nil || !ok || values[name] != nil {
			return frame, fmt.Errorf("invalid member")
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil || bytes.Equal(value, []byte("null")) {
			return frame, fmt.Errorf("invalid value")
		}
		values[name] = value
	}
	if end, err := decoder.Token(); err != nil || end != json.Delim('}') {
		return frame, fmt.Errorf("unterminated object")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return frame, fmt.Errorf("trailing data")
	}
	if json.Unmarshal(raw, &frame) != nil {
		return frame, fmt.Errorf("invalid fields")
	}
	fields := []string{"version", "runId", "jobId", "attemptId", "seq", "type"}
	if frame.TargetID != "" {
		fields = append(fields, "targetId")
	}
	switch frame.Type {
	case "hello":
		fields = append(fields, "capabilities", "totalTests")
		if frame.TargetID != "" {
			fields = append(fields, "targetVersion")
		}
	case "required_test":
		fields = append(fields, "testId")
	case "test_begin":
		fields = append(fields, "testId", "retry", "expectedStatus")
	case "ios_runtime":
		fields = append(fields, "testId", "retry", "iosRuntime")
	case "target_runtime":
		fields = append(fields, "testId", "retry", "runtime")
	case "target_setup":
		fields = append(fields, "testId", "retry", "setup")
	case "target_diagnostic":
		fields = append(fields, "testId", "retry", "diagnostic")
	case "target_layer":
		fields = append(fields, "testId", "retry", "layer")
	case "step_end":
		fields = append(fields, "testId", "retry", "stepId", "category", "status")
		if frame.Operation != "" {
			fields = append(fields, "operation")
		}
		if frame.Control != "" {
			fields = append(fields, "control")
		}
		if frame.Reason != "" {
			fields = append(fields, "reason")
		}
	case "test_origins":
		fields = append(fields, "testId", "retry", "origins", "truncated", "blocked")
	case "test_end":
		fields = append(fields, "testId", "retry", "status", "expectedStatus", "artifacts")
		if frame.DeviceReuse != "" {
			fields = append(fields, "deviceReuse")
		}
	case "test_result":
		fields = append(fields, "testId", "outcome")
		if frame.Outcome == "skipped" {
			fields = append(fields, "skipKey")
		}
	case "end":
		fields = append(fields, "status")
	case "engine_error":
	default:
		return frame, fmt.Errorf("unsupported event")
	}
	if len(values) != len(fields) {
		return frame, fmt.Errorf("unexpected fields")
	}
	for _, key := range fields {
		if values[key] == nil {
			return frame, fmt.Errorf("missing field")
		}
	}
	if frame.Type == "test_origins" {
		var entries []map[string]json.RawMessage
		if json.Unmarshal(values["origins"], &entries) != nil || entries == nil || len(entries) > maxOrigins {
			return frame, fmt.Errorf("invalid browser origin entries")
		}
		for _, entry := range entries {
			if len(entry) != 3 || entry["origin"] == nil || entry["count"] == nil || entry["blocked"] == nil ||
				string(entry["origin"]) == "null" || string(entry["count"]) == "null" || string(entry["blocked"]) == "null" {
				return frame, fmt.Errorf("invalid browser origin entry fields")
			}
		}
	}
	// Artifact objects are a closed metadata schema too.
	if value := values["iosRuntime"]; value != nil {
		var runtime map[string]json.RawMessage
		keys := []string{"bundleId", "appSHA256", "version", "build", "runtime", "deviceType", "os", "architecture", "xcode", "worker", "viewportWidth", "viewportHeight"}
		if json.Unmarshal(value, &runtime) != nil {
			return frame, fmt.Errorf("invalid iOS runtime")
		}
		if runtime["deviceProtocol"] != nil {
			keys = append(keys, "deviceProtocol", "agentSHA256")
		} else {
			keys = append(keys, "appium", "xcuitest")
		}
		if len(runtime) != len(keys) {
			return frame, fmt.Errorf("invalid iOS runtime")
		}
		for _, key := range keys {
			if runtime[key] == nil {
				return frame, fmt.Errorf("invalid iOS runtime")
			}
		}
	}
	if value := values["runtime"]; value != nil {
		var runtime map[string]json.RawMessage
		keys := []string{"appPackage", "apkSHA256", "api", "release", "abi", "worker", "display", "displayWidth", "displayHeight", "density", "posture", "versionCode", "versionName", "signer"}
		if json.Unmarshal(value, &runtime) != nil {
			return frame, fmt.Errorf("invalid runtime")
		}
		if string(runtime["device"]) == `"physical"` {
			keys = append(keys, "device", "deviceHash", "appium", "uiautomator2")
		} else if string(runtime["device"]) == `"apksim"` {
			keys = append(keys, "device", "simulator", "deviceProtocol", "agentSHA256")
		} else if runtime["deviceProtocol"] != nil {
			keys = append(keys, "emulator", "deviceProtocol", "agentSHA256")
		} else {
			keys = append(keys, "emulator", "appium", "uiautomator2")
		}
		if len(runtime) != len(keys) {
			return frame, fmt.Errorf("invalid runtime")
		}
		for _, key := range keys {
			if runtime[key] == nil {
				return frame, fmt.Errorf("invalid runtime")
			}
		}
	}
	if value := values["setup"]; value != nil {
		var setup map[string]json.RawMessage
		if json.Unmarshal(value, &setup) != nil || setup["classification"] == nil || setup["reason"] == nil || setup["stage"] == nil {
			return frame, fmt.Errorf("invalid setup")
		}
		keys := 3
		if raw := setup["phase"]; raw != nil {
			// Present means named: an empty phase is not the same as none.
			var phase string
			if json.Unmarshal(raw, &phase) != nil || phase == "" {
				return frame, fmt.Errorf("invalid setup phase")
			}
			keys++
		}
		if recovery := setup["recovery"]; recovery != nil {
			var fields map[string]json.RawMessage
			if json.Unmarshal(recovery, &fields) != nil || len(fields) != 3 || fields["method"] == nil || fields["presses"] == nil || fields["restored"] == nil {
				return frame, fmt.Errorf("invalid setup recovery")
			}
			keys++
		}
		if len(setup) != keys {
			return frame, fmt.Errorf("invalid setup")
		}
	}
	if value := values["diagnostic"]; value != nil {
		var diagnostic map[string]json.RawMessage
		if json.Unmarshal(value, &diagnostic) != nil {
			return frame, fmt.Errorf("invalid diagnostic")
		}
		for _, key := range []string{"operation", "reason", "elapsedMs", "windowsBefore", "windowsAfter"} {
			if diagnostic[key] == nil {
				return frame, fmt.Errorf("invalid diagnostic")
			}
		}
		for key := range diagnostic {
			if !oneOf(key, "operation", "reason", "elapsedMs", "x", "y", "point", "viewportWidth", "viewportHeight", "windowsBefore", "windowsAfter", "focusBefore", "focusAfter") {
				return frame, fmt.Errorf("invalid diagnostic")
			}
		}
		// A requested point is both coordinates and the flag, or none of them;
		// an omitted coordinate must not default to zero.
		if hasPoint := diagnostic["point"] != nil; hasPoint != (diagnostic["x"] != nil) || hasPoint != (diagnostic["y"] != nil) || (hasPoint && string(diagnostic["point"]) != "true") {
			return frame, fmt.Errorf("invalid diagnostic")
		}
	}
	if value := values["layer"]; value != nil {
		// Every field but agentCode is required and nothing else is allowed:
		// an omitted token must not read as an empty one.
		var layer map[string]json.RawMessage
		keys := []string{"operation", "reason", "layer", "probeMs", "server", "agent", "command", "lookupBefore", "control", "twin", "snapshot", "appTree", "appProcess"}
		if json.Unmarshal(value, &layer) != nil {
			return frame, fmt.Errorf("invalid layer")
		}
		if raw, ok := layer["agentCode"]; ok {
			// Present means named: an empty code is not the same as none.
			var code string
			if json.Unmarshal(raw, &code) != nil || code == "" {
				return frame, fmt.Errorf("invalid layer")
			}
			keys = append(keys, "agentCode")
		}
		if len(layer) != len(keys) {
			return frame, fmt.Errorf("invalid layer")
		}
		for _, key := range keys {
			if layer[key] == nil || string(layer[key]) == "null" {
				return frame, fmt.Errorf("invalid layer")
			}
		}
	}
	if value := values["artifacts"]; value != nil {
		var artifacts []map[string]json.RawMessage
		if json.Unmarshal(value, &artifacts) != nil {
			return frame, fmt.Errorf("invalid artifacts")
		}
		for _, artifact := range artifacts {
			if len(artifact) != 3 || artifact["id"] == nil || artifact["kind"] == nil || artifact["retained"] == nil {
				return frame, fmt.Errorf("invalid artifact")
			}
		}
	}
	return frame, nil
}

// setupReasons lists the closed reasons a driver may report per
// classification. A reason outside its classification is invalid evidence.
var setupReasons = map[string][]string{
	runner.SetupBlocked: {"device-locked", "screen-off", "host-gateway-unreachable"},
	runner.SetupDirty:   {"extra-window", "foreign-focus", "ime-showing"},
	runner.SetupMismatch: {"posture", "display-width", "build-digest", "build-version", "build-signer", "biometrics-unavailable", "build-sdk", "build-abi",
		"build-installed", "build-tree", "build-platform", "runtime-metadata", "driver-configuration"},
	runner.SetupObserver: {"window-gone-element-displayed"},
	runner.SetupUnknown: {"device-state-unknown", "launch-command-failed", "launch-rejected", "launch-invalid-report",
		"launch-activity-mismatch", "launch-am-timeout", "launch-activity-unverified", "launch-window-unverified", "launch-configuration-unsettled",
		"gateway-ping-error", "gateway-route-changed", "gateway-adb-failed", "gateway-reply-unrecognized"},
}

var stopReason = regexp.MustCompile(`^[a-z_]{1,64}$`)

func validTargetDiagnostic(d runner.TargetDiagnostic) bool {
	pixel := func(v int) bool { return v >= 0 && v <= 65535 }
	focus := func(v string) bool { return oneOf(v, "", "app", "foreign", "none", "unknown") }
	return d.TestID == "" && (oneOf(d.Operation, targetActions...) || oneOf(d.Operation, targetAssertions...)) && stopReason.MatchString(d.Reason) &&
		d.ElapsedMS >= 0 && d.ElapsedMS <= 3_600_000 && pixel(d.X) && pixel(d.Y) && (d.Point || (d.X == 0 && d.Y == 0)) &&
		pixel(d.ViewportWidth) && pixel(d.ViewportHeight) && (d.ViewportWidth == 0) == (d.ViewportHeight == 0) &&
		d.WindowsBefore >= -1 && d.WindowsBefore <= 1024 && d.WindowsAfter >= -1 && d.WindowsAfter <= 1024 && focus(d.FocusBefore) && focus(d.FocusAfter)
}

// validTargetLayer accepts only a closed record whose layer follows from its
// own evidence, for a failed operation of the shared fixture. A twin or the
// app's own tree is looked for only when the control is absent.
func validTargetLayer(l runner.TargetLayer) bool {
	evidence := map[string]string{"server": l.Server, "agent": l.Agent, "command": l.Command, "lookupBefore": l.LookupBefore,
		"control": l.Control, "twin": l.Twin, "snapshot": l.Snapshot, "appTree": l.AppTree, "appProcess": l.AppProcess}
	for field, value := range evidence {
		if !oneOf(value, runner.LayerEvidence[field]...) {
			return false
		}
	}
	if l.AgentCode != "" && (!oneOf(l.AgentCode, runner.AgentFailureCodes...) || l.Operation != "fill" || l.Reason != "operation_failed" || l.Command != "failed") {
		return false
	}
	return l.TestID == "" && (oneOf(l.Operation, targetActions...) || oneOf(l.Operation, targetAssertions...)) && stopReason.MatchString(l.Reason) &&
		l.ProbeMS >= 0 && l.ProbeMS <= 8_000 && l.Layer == runner.ClassifyLayer(l) &&
		(l.Control == "absent" || (l.Twin == "unread" && l.AppTree == "unread"))
}

func nativeTarget(target string) bool {
	return strings.HasPrefix(target, "android:") || strings.HasPrefix(target, "android-fake:") || strings.HasPrefix(target, "ios:")
}

func validTargetSetup(s runner.TargetSetup) bool {
	reasons, known := setupReasons[s.Classification]
	if !known || !oneOf(s.Reason, reasons...) || !oneOf(s.Stage, runner.SetupStageOpen, runner.SetupStageRecheck) || s.TestID != "" {
		return false
	}
	if s.Phase != "" && (s.Stage != runner.SetupStageOpen || s.Recovery != nil || !oneOf(s.Phase, runner.SetupPhases...)) {
		return false
	}
	if strings.HasPrefix(s.Reason, "launch-") && s.Phase != "launch" {
		return false
	}
	if strings.HasPrefix(s.Reason, "gateway-") && s.Phase != "gateway" {
		return false
	}
	if s.Reason == "host-gateway-unreachable" && (s.Stage != runner.SetupStageOpen || (s.Phase != "gateway" && s.Phase != "boot")) {
		return false
	}
	// Construction precedes open: there is no phase and nothing to recheck.
	if s.Reason == "driver-configuration" && (s.Stage != runner.SetupStageOpen || s.Phase != "") {
		return false
	}
	if s.Classification == runner.SetupObserver && s.Stage != runner.SetupStageRecheck {
		return false
	}
	if s.Recovery == nil {
		return true
	}
	// A recovery is a declared step taken before the test ran, only for state
	// a previous test left behind.
	return s.Classification == runner.SetupDirty && s.Stage == runner.SetupStageOpen && s.Recovery.Method == "back" && s.Recovery.Presses >= 0 && s.Recovery.Presses <= 16
}

var androidPackage = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z0-9_]+)+$`)
var androidVersion = regexp.MustCompile(`^[0-9]{1,3}(\.[0-9]{1,5}){0,3}$`)

// iosAppVersion bounds CFBundleVersion and CFBundleShortVersionString: period-
// separated integers of any practical length (CI build numbers, 20261121).
var iosAppVersion = regexp.MustCompile(`^[0-9]{1,10}(\.[0-9]{1,10}){0,3}$`)

func validAndroidRuntime(r runner.AndroidRuntime) bool {
	appium := r.Appium == "3.8.0" && r.UIAutomator2 == "8.7.0" && r.DeviceProtocol == "" && r.AgentSHA256 == ""
	native := (r.Device == "" || r.Device == "apksim") && r.Appium == "" && r.UIAutomator2 == "" && r.DeviceProtocol == "9l.device/1" && testID.MatchString(r.AgentSHA256)
	return len(r.AppPackage) <= 200 && androidPackage.MatchString(r.AppPackage) && testID.MatchString(r.APKSHA256) && testID.MatchString(r.Worker) && r.TestID == "" &&
		regexp.MustCompile(`^[0-9]{1,3}$`).MatchString(r.API) && androidVersion.MatchString(r.Release) &&
		((r.Device == "" && r.DeviceHash == "" && r.Simulator == "" && androidVersion.MatchString(r.Emulator)) ||
			(r.Device == "physical" && r.Emulator == "" && r.Simulator == "" && testID.MatchString(r.DeviceHash)) ||
			(native && r.Device == "apksim" && r.Emulator == "" && r.DeviceHash == "" && androidCLIVersion.MatchString(r.Simulator))) &&
		(appium || native) && oneOf(r.ABI, "arm64-v8a", "x86_64") &&
		(r.Display == "unknown" || displayID.MatchString(r.Display)) && pixels.MatchString(r.DisplayWidth) && pixels.MatchString(r.DisplayHeight) && regexp.MustCompile(`^[0-9]{1,4}$`).MatchString(r.Density) &&
		oneOf(r.Posture, "opened", "half-opened", "closed", "flat", "unknown") &&
		(r.VersionCode == "unknown" || regexp.MustCompile(`^[0-9]{1,10}$`).MatchString(r.VersionCode)) &&
		(r.VersionName == "unknown" || regexp.MustCompile(`^[A-Za-z0-9._+-]{1,64}$`).MatchString(r.VersionName)) &&
		(r.Signer == "unknown" || testID.MatchString(r.Signer))
}

// androidCLIVersion is a release such as 1.1.17205650.
var androidCLIVersion = regexp.MustCompile(`^[0-9]{1,5}(\.[0-9]{1,12}){1,3}$`)

var displayID = regexp.MustCompile(`^[0-9]{1,24}$`)
var pixels = regexp.MustCompile(`^[0-9]{1,5}$`)

// TestAssertionFacts is one test's outcome in an attempt's evidence.
type TestAssertionFacts struct {
	// Outcome is Playwright's final outcome: expected, unexpected, flaky or
	// skipped.
	Outcome string
	// Attempts counts Playwright attempts of the test, so 2 or more means it
	// was retried inside this run.
	Attempts int
	// AssertionFailed reports that an assertion step failed in any attempt.
	AssertionFailed bool
}

// AssertionFacts counts failed tests and, among them, those in which an
// assertion step failed, and keeps the same facts per test. Call it only on
// evidence ValidateAttempt accepted; it re-reads frames but does not re-check
// identity or ordering.
type AssertionFacts struct {
	Unexpected              int
	UnexpectedWithAssertion int
	Tests                   map[string]TestAssertionFacts
}

func Assertions(raw []byte) (AssertionFacts, error) {
	facts := AssertionFacts{Tests: map[string]TestAssertionFacts{}}
	if len(raw) == 0 || len(raw) > maxProtocolBytes || !bytes.HasSuffix(raw, []byte("\n")) {
		return facts, fmt.Errorf("invalid SDK engine evidence")
	}
	for _, line := range bytes.Split(raw[:len(raw)-1], []byte("\n")) {
		frame, err := decodeEvent(line)
		if err != nil {
			return facts, fmt.Errorf("invalid SDK engine evidence")
		}
		test := facts.Tests[frame.TestID]
		switch frame.Type {
		case "test_begin":
			test.Attempts++
		case "step_end":
			if frame.Category == "assertion" && frame.Status == "failed" {
				test.AssertionFailed = true
			}
		case "test_result":
			test.Outcome = frame.Outcome
			if frame.Outcome == "unexpected" {
				facts.Unexpected++
				if test.AssertionFailed {
					facts.UnexpectedWithAssertion++
				}
			}
		default:
			continue
		}
		facts.Tests[frame.TestID] = test
	}
	return facts, nil
}

func validIOSRuntime(r runner.IOSRuntime) bool {
	appium := r.Appium == "3.8.0" && r.XCUITest == "10.43.1" && r.DeviceProtocol == "" && r.AgentSHA256 == ""
	native := r.Appium == "" && r.XCUITest == "" && r.DeviceProtocol == "9l.device/1" && testID.MatchString(r.AgentSHA256)
	return r.TestID == "" && len(r.BundleID) <= 200 && regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*(\.[A-Za-z0-9-]+)+$`).MatchString(r.BundleID) &&
		testID.MatchString(r.AppSHA256) && testID.MatchString(r.Worker) && iosAppVersion.MatchString(r.Version) && iosAppVersion.MatchString(r.Build) && androidVersion.MatchString(r.OS) && androidVersion.MatchString(r.Xcode) &&
		regexp.MustCompile(`^com\.apple\.CoreSimulator\.SimRuntime\.iOS-[0-9]{1,3}(-[0-9]{1,5}){1,2}$`).MatchString(r.Runtime) && r.Runtime == "com.apple.CoreSimulator.SimRuntime.iOS-"+strings.ReplaceAll(r.OS, ".", "-") &&
		regexp.MustCompile(`^com\.apple\.CoreSimulator\.SimDeviceType\.[A-Za-z0-9-]{1,80}$`).MatchString(r.DeviceType) && oneOf(r.Architecture, "arm64", "x86_64") &&
		(appium || native) && regexp.MustCompile(`^[1-9][0-9]{0,4}$`).MatchString(r.ViewportWidth) && regexp.MustCompile(`^[1-9][0-9]{0,4}$`).MatchString(r.ViewportHeight)
}

// NativeTestIDs recovers only a complete, bounded manifest. A partial
// stream cannot establish any execution or passing outcome.
func (Adapter) NativeTestIDs(raw []byte, id runner.AttemptIdentity) []string {
	if len(raw) > maxProtocolBytes || id.RunID == "" || id.JobID == "" || id.AttemptID == "" || !ValidTarget(id.Target) {
		return nil
	}
	var ids []string
	seen := map[string]bool{}
	total := 0
	for index := 0; index <= total; index++ {
		line, rest, found := bytes.Cut(raw, []byte("\n"))
		if !found || len(line) > maxFrameBytes {
			return nil
		}
		raw = rest
		f, err := decodeEvent(line)
		if err != nil || f.Version != Version || f.RunID != id.RunID || f.JobID != id.JobID || f.AttemptID != id.AttemptID || f.TargetID != TargetID(id.Target) || f.Seq != index+1 {
			return nil
		}
		if index == 0 {
			if f.Type != "hello" || f.TargetVersion != TargetVersion || len(f.Capabilities) != 5 || f.Capabilities[4] != TargetVersion || !equalCapabilities(f.Capabilities[:4]) || f.TotalTests < 1 || f.TotalTests > runner.MaxReportedTests {
				return nil
			}
			total = f.TotalTests
			continue
		}
		if f.Type != "required_test" || !testID.MatchString(f.TestID) || seen[f.TestID] {
			return nil
		}
		seen[f.TestID] = true
		ids = append(ids, f.TestID)
	}
	return ids
}
