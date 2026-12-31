// Package runner implements the framework-neutral execution core for 9lives.
package runner

import (
	"time"

	"github.com/Quality-Max/9lives-runner/internal/jevcost"
)

type Plan struct {
	Version   int       `json:"version"`
	RunID     string    `json:"runId"`
	CreatedAt time.Time `json:"createdAt"`
	Jobs      []Job     `json:"jobs"`
	Skipped   []Skipped `json:"skipped"`
	// NotSelected lists what --changed-since considered and left out for a
	// reason that is not a failure to run, such as a deleted spec. Unlike
	// Skipped, it does not make the run incomplete.
	NotSelected []Skipped `json:"notSelected,omitempty"`
	// AllowEmpty makes a --changed-since run that selected nothing end with
	// the empty outcome instead of incomplete.
	AllowEmpty bool   `json:"allowEmpty,omitempty"`
	Limits     Limits `json:"limits"`
}

type Limits struct {
	MaxJobs        int   `json:"maxJobs"`
	MaxParallel    int   `json:"maxParallel"`
	MaxAttempts    int   `json:"maxAttempts"`
	MaxOutputBytes int   `json:"maxOutputBytes"`
	DeadlineMS     int64 `json:"deadlineMs"`
}

type Job struct {
	// Target is an explicitly selected SDK target (kind:app alias).
	Target    string            `json:"target,omitempty"`
	ID        string            `json:"id"`
	Input     string            `json:"input"`
	Spec      string            `json:"spec"`
	WorkDir   string            `json:"workDir"`
	Adapter   string            `json:"adapter"`
	Command   []string          `json:"command"`
	Env       map[string]string `json:"-"`
	DependsOn []string          `json:"dependsOn"`
	// Selection describes config, project, line and title choices for display.
	Selection string `json:"selection,omitempty"`
	// TestFiltered distinguishes a line or title filter from config/project
	// choices. A filter that matches no tests is always an error.
	TestFiltered bool `json:"testFiltered,omitempty"`
	// Changed marks a job selected by --changed-since.
	Changed bool `json:"changed,omitempty"`
	// Group is "config" for a job that runs all of Specs in one Playwright
	// invocation (`--group config`). Spec then names the configuration file,
	// or the project directory without one. TimeoutMS is the bound of the
	// whole invocation: the job timeout, or the run deadline when shorter.
	Group     string        `json:"group,omitempty"`
	Specs     []PlannedSpec `json:"specs,omitempty"`
	TimeoutMS int64         `json:"timeoutMs,omitempty"`
}

type Skipped struct {
	Input  string `json:"input"`
	Reason string `json:"reason"`
}

type ReceiptStatus string

const (
	StatusPassed   ReceiptStatus = "passed"
	StatusPartial  ReceiptStatus = "partial"
	StatusFailed   ReceiptStatus = "failed"
	StatusCanceled ReceiptStatus = "canceled"
	StatusTimedOut ReceiptStatus = "timed_out"
	StatusError    ReceiptStatus = "error"
	// StatusNotSelected: a job chosen by --changed-since, without a title or
	// line filter, whose own run showed that the Playwright config and its
	// projects select no test in the spec. It proves nothing and does not
	// count against the run (#385).
	StatusNotSelected ReceiptStatus = "not_selected"
)

// ExecutionApproval records the mechanism used to authorize local execution.
type ExecutionApproval struct {
	Mechanism string `json:"mechanism"`
	Digest    string `json:"digest,omitempty"`
	Client    string `json:"client,omitempty"`
	// ApprovedAt is when the client accepted the form for Digest. It is set
	// only by a server started with approval reuse.
	ApprovedAt *time.Time `json:"approvedAt,omitempty"`
	// Reused means this launch ran on the consent given at ApprovedAt for the
	// same digest; nobody was asked again.
	Reused bool `json:"reused,omitempty"`
}

// Receipt is one job's immutable execution record. Executed and Validated are
// separate so a launched process with missing evidence cannot be called green.
type Receipt struct {
	Approval        *ExecutionApproval `json:"approval,omitempty"`
	ApprovalRefused bool               `json:"approvalRefused,omitempty"`
	AndroidRuntimes []AndroidRuntime   `json:"androidRuntimes,omitempty"`
	IOSRuntimes     []IOSRuntime       `json:"iosRuntimes,omitempty"`
	BrowserOrigins  []BrowserOrigins   `json:"browserOrigins,omitempty"`
	// TargetSetup lists the native target tests whose driver classified the
	// device or app state before, or after a failed, application assertion:
	// blocked (locked device), dirty (state left by a previous test),
	// mismatch (declared build or posture), observer (the accessibility
	// snapshot disagreed with the window manager) or unknown. A test with a record
	// whose recovery did not restore the baseline cannot pass; its failure is
	// inconclusive setup evidence, not an application defect.
	TargetSetup []TargetSetup `json:"targetSetup,omitempty"`
	// TargetCleanup lists native resources the worker registered and had not
	// released when its process tree stopped, with the engine's own account
	// of removing each: removed, absent (already gone) or unconfirmed. It is
	// engine-observed, never worker-reported. An unconfirmed entry means the
	// resource may still exist, and such an attempt cannot pass.
	TargetCleanup []TargetCleanup `json:"targetCleanup,omitempty"`
	// TargetDiagnostics lists bounded, metadata-only records a native driver
	// captured when a target operation failed and the test opted in: timing,
	// requested coordinates, viewport and app window counts before and after.
	// They describe the failure without claiming its cause.
	TargetDiagnostics []TargetDiagnostic `json:"targetDiagnostics,omitempty"`
	// TargetLayers lists, for failed native target tests, which layer
	// between the test and its control the failed operation stopped at
	// (automation, app-accessibility, test, app or unknown), with what the
	// driver's read-only probes observed right after the failure. Closed
	// tokens only. It explains a failure and never changes its status.
	TargetLayers        []TargetLayer         `json:"targetLayers,omitempty"`
	Target              string                `json:"target,omitempty"`
	AgentProvenance     *ProvenanceAssessment `json:"agentProvenance,omitempty"`
	Goals               []GoalReceipt         `json:"goals,omitempty"`
	Version             int                   `json:"version"`
	RunID               string                `json:"runId"`
	JobID               string                `json:"jobId"`
	AttemptID           string                `json:"attemptId"`
	Attempt             int                   `json:"attempt"`
	Spec                string                `json:"spec"`
	Adapter             string                `json:"adapter"`
	Status              ReceiptStatus         `json:"status"`
	StartedAt           time.Time             `json:"startedAt"`
	FinishedAt          time.Time             `json:"finishedAt"`
	DurationMS          int64                 `json:"durationMs"`
	ExitCode            int                   `json:"exitCode"`
	Executed            bool                  `json:"executed"`
	Validated           bool                  `json:"validated"`
	Validation          string                `json:"validation,omitempty"`
	GoalFailed          bool                  `json:"goalFailed,omitempty"`
	NonGoalFailureCount int                   `json:"nonGoalFailureCount,omitempty"`
	FailureCount        int                   `json:"failureCount"`
	ExecutedTests       int                   `json:"executedTests"`
	SkippedTests        int                   `json:"skippedTests"`
	// PartialTests counts passes whose author declared that the test only
	// ran some of its checks. The count is independent of the annotation cap.
	PartialTests int `json:"partialTests,omitempty"`
	// FlakyTests counts executed tests that failed and then passed on a
	// Playwright retry inside this attempt. They count as passed, so this is
	// what tells a clean pass from one that needed a second try.
	FlakyTests int `json:"flakyTests,omitempty"`
	// VerifiedAssertions counts the independent checks the engine verified
	// (see Verifications), added to any count the adapter's evidence carries;
	// the adapters in this repository report none. It is zero without
	// `--verify` and says nothing about what the tests themselves assert.
	VerifiedAssertions int `json:"verifiedAssertions"`
	// TargetAssertions counts successful SDK-instrumented target checks the
	// worker reported. It is not independent verification or coverage.
	TargetAssertions  int    `json:"targetAssertions,omitempty"`
	AssertionCoverage string `json:"assertionCoverage"`
	// ReportedAssertions counts the assertion steps the test worker reported
	// as passed in each executed test's last completed attempt, and
	// PassedWithoutAssertions the tests that passed while reporting none.
	// They say whether a green test asserted anything; they are the worker's
	// report, not verified coverage, so assertionCoverage stays unknown.
	ReportedAssertions      int `json:"reportedAssertions,omitempty"`
	PassedWithoutAssertions int `json:"passedWithoutAssertions,omitempty"`
	// RuntimeExpectedFailures counts failed tests that count as expected only
	// because test.fail() ran during the attempt, and SkippedAfterAssertions
	// skipped tests that had reported a passed assertion step first, in the
	// body, a hook or a fixture; the stream does not say which. Both
	// come from the SDK evidence stream and mark results the framework
	// relabeled while the test ran; they do not change the status.
	RuntimeExpectedFailures int    `json:"runtimeExpectedFailures,omitempty"`
	SkippedAfterAssertions  int    `json:"skippedAfterAssertions,omitempty"`
	Error                   string `json:"error,omitempty"`
	// Failures describes each failed test, from the validated structured
	// report, when the adapter can attribute them. Messages are bounded and
	// redacted; attachments are referenced and copied only on request.
	Failures []TestFailure `json:"failures,omitempty"`
	// KeepAttachments records that retention was requested. FailureAttachments
	// counts the attachment files the listed failures reference (inline
	// bodies and files outside the project are never referenced) and
	// RetainedAttachments those copied into the receipt directory, so a
	// request that found nothing to copy is distinguishable from one that
	// was never made.
	KeepAttachments     bool `json:"keepAttachments,omitempty"`
	FailureAttachments  int  `json:"failureAttachments,omitempty"`
	RetainedAttachments int  `json:"retainedAttachments,omitempty"`
	// Annotations are the tests' own annotations from the validated report,
	// such as a test recording why it returned early. A passed receipt with
	// annotations may not have exercised everything its tests can check.
	// At most MaxReportedAnnotations are listed, the tests' own before
	// built-in ones; AnnotationsTruncated says that the report had more.
	Annotations          []TestAnnotation `json:"annotations,omitempty"`
	AnnotationsTruncated bool             `json:"annotationsTruncated,omitempty"`
	// FailureSummary says why an attempt that did not pass ended, on every
	// such receipt, with or without --failure-details. It holds closed
	// tokens, counts and test digests only; see FailureSummary.
	FailureSummary *FailureSummary `json:"failureSummary,omitempty"`
	// Tests lists the terminal outcome of each test of a validated attempt,
	// at most MaxReportedTests of them; TestsTruncated says that fewer are
	// listed than the executed and skipped counts add up to. Reports such as
	// `--junit` are built from it. An attempt that did not validate lists
	// none: its tests have no outcome to report.
	Tests []TestOutcome `json:"tests,omitempty"`
	// Specs lists what each spec file of a grouped job (`--group config`)
	// established, every requested spec included. Spec then names the
	// configuration, and the counts above cover the whole group.
	Specs          []SpecOutcome `json:"specs,omitempty"`
	TestsTruncated bool          `json:"testsTruncated,omitempty"`
	// IncompleteFlows names required tests only. No validated outcome survived.
	IncompleteFlows []string `json:"incompleteFlows,omitempty"`
	// Verifications lists the independent postcondition checks of an attempt
	// run with `--verify`, one closed record per check in checks-file order.
	// Each is engine-observed, never worker-reported: the engine probes the
	// application itself after the attempt's process tree stopped. A passed
	// receipt lists only verified checks; a contradicted check fails the
	// attempt and a check the engine could not complete leaves it an error.
	// VerificationSHA256 is the digest of the checks file read before the
	// worker started.
	Verifications      []Verification `json:"verifications,omitempty"`
	VerificationSHA256 string         `json:"verificationSha256,omitempty"`
	Termination        *Termination   `json:"termination,omitempty"`
	Evidence           Evidence       `json:"evidence"`
	ReceiptPath        string         `json:"receiptPath,omitempty"`
}

// AndroidRuntime is sanitized, worker-reported app/build/runtime attribution.
// It does not establish independent behavioral verification.
type AndroidRuntime struct {
	TestID     string `json:"testId"`
	AppPackage string `json:"appPackage"`
	APKSHA256  string `json:"apkSHA256"`
	API        string `json:"api"`
	Release    string `json:"release"`
	ABI        string `json:"abi"`
	Emulator   string `json:"emulator,omitempty"`
	// Device is empty for an emulator, "physical" for an attached phone or
	// "apksim" for Google's host-process simulator, whose Android CLI
	// version is Simulator. The three are never interchangeable evidence.
	Device         string `json:"device,omitempty"`
	Simulator      string `json:"simulator,omitempty"`
	DeviceHash     string `json:"deviceHash,omitempty"`
	Appium         string `json:"appium"`
	UIAutomator2   string `json:"uiautomator2"`
	DeviceProtocol string `json:"deviceProtocol,omitempty"`
	AgentSHA256    string `json:"agentSHA256,omitempty"`
	Worker         string `json:"worker"`
	// Display is the physical display the session targeted (its id or
	// "unknown"), with its pixel size and density, and Posture the fold
	// posture the device reported: opened, half-opened, closed, flat (no
	// fold) or unknown.
	Display       string `json:"display"`
	DisplayWidth  string `json:"displayWidth"`
	DisplayHeight string `json:"displayHeight"`
	Density       string `json:"density"`
	Posture       string `json:"posture"`
	// VersionCode, VersionName and Signer identify the installed build as
	// the device reported it: the package manager's versions and the
	// SHA-256 of the first signing certificate, or "unknown" when not read.
	VersionCode string `json:"versionCode"`
	VersionName string `json:"versionName"`
	Signer      string `json:"signer"`
}

// TargetCleanup is one engine-observed removal of a native resource that
// outlived its worker. Kind names the resource (ios-simulator). No device
// identifier, name or path is recorded.
type TargetCleanup struct {
	Kind    string `json:"kind"`
	Outcome string `json:"outcome"`
}

// TargetSetup is one worker-reported setup classification of a native target
// test. Classification and reason are closed enums; stage says whether the
// driver found the state before any application operation ("open") or when
// it rechecked after a failed assertion ("recheck"). Recovery, when present,
// records a user-declared non-destructive step the driver took and whether
// it restored the declared baseline.
type TargetSetup struct {
	TestID         string `json:"testId"`
	Classification string `json:"classification"`
	Reason         string `json:"reason"`
	Stage          string `json:"stage"`
	// Phase names the fixed part of a driver's open that failed, such as
	// install or session; see SetupPhases. Absent for a recheck and for
	// drivers that do not report one.
	Phase    string         `json:"phase,omitempty"`
	Recovery *SetupRecovery `json:"recovery,omitempty"`
}

// SetupPhases is the closed set of open phases a driver may report.
var SetupPhases = []string{
	"tools", "artifact", "wda", "runtime", "create", "boot", "bootstatus", "architecture", "install", "server", "session", "metadata",
	"agent-artifact", "snapshot-boot", "snapshot-packages", "emulator-root", "displays", "build-identity", "agent-install",
	"gateway", "instrumentation", "clear-data", "broadcast-barrier", "launch", "focus",
}

// TargetDiagnostic is one opt-in failure diagnostic of a native target
// operation; see Receipt.TargetDiagnostics. Windows and focus are the app's
// window count and focus class at the last mutation and after the failure;
// -1 and "" mean not observed.
type TargetDiagnostic struct {
	TestID    string `json:"testId"`
	Operation string `json:"operation"`
	// Reason is the stop reason the operation failed with.
	Reason    string `json:"reason"`
	ElapsedMS int    `json:"elapsedMs"`
	X         int    `json:"x,omitempty"`
	Y         int    `json:"y,omitempty"`
	// Point says X and Y are the requested coordinates (0,0 is a valid point).
	Point          bool   `json:"point,omitempty"`
	ViewportWidth  int    `json:"viewportWidth,omitempty"`
	ViewportHeight int    `json:"viewportHeight,omitempty"`
	WindowsBefore  int    `json:"windowsBefore"`
	WindowsAfter   int    `json:"windowsAfter"`
	FocusBefore    string `json:"focusBefore,omitempty"`
	FocusAfter     string `json:"focusAfter,omitempty"`
}

// TargetLayer is one driver's account of where a failed native target
// operation stopped; see Receipt.TargetLayers. Layer follows from the
// evidence by ClassifyLayer, and every evidence field is one of its closed
// tokens (LayerEvidence); "unread" means the probe was not made.
type TargetLayer struct {
	TestID    string `json:"testId"`
	Operation string `json:"operation"`
	// Reason is the stop reason the operation failed with.
	Reason string `json:"reason"`
	Layer  string `json:"layer"`
	// ProbeMS is how long the probes took.
	ProbeMS int `json:"probeMs"`
	// Server and Agent say whether the tool's own server (Appium) and the
	// device agent (WebDriverAgent, the UiAutomator2 server) answered their
	// status calls; the agent is asked directly, not through the server.
	Server string `json:"server"`
	Agent  string `json:"agent"`
	// Command says whether the failed operation ended on a command the
	// agent answered with an error or did not answer.
	Command string `json:"command"`
	// LookupBefore is how the last element lookup before the failure ended.
	LookupBefore string `json:"lookupBefore"`
	// Control is the addressed control looked up again by its identifier
	// after the failure; "none" when the operation addressed no control.
	Control string `json:"control"`
	// Twin, for an absent control: an element where it was last seen, of
	// the same or another type, or one carrying the identifier as its label.
	Twin string `json:"twin"`
	// Snapshot is a snapshot of the whole tree taken after the failure.
	Snapshot string `json:"snapshot"`
	// AppTree, for an absent control of an app that declares its own tree
	// (Flutter semantics): whether that tree holds the identifier.
	AppTree string `json:"appTree"`
	// AppProcess is the app's own process, read from outside the app:
	// whether its main thread reached its event loop's wait while it was
	// watched ("running"), stayed in one call ("blocked") or ran the whole
	// time ("busy"), or the process is suspended ("stopped") or gone.
	AppProcess string `json:"appProcess"`
	// AgentCode is the code the native Android agent refused a failed fill
	// with, one of AgentFailureCodes. Absent when the agent sent no such
	// reply and for every other operation. It never decides the layer.
	AgentCode string `json:"agentCode,omitempty"`
}

// AgentFailureCodes lists the closed codes a 9lives device agent answers a
// refused request with.
var AgentFailureCodes = []string{"invalid", "expired", "missing", "ambiguous", "unsupported", "notHittable", "changed", "clickRefused",
	"focusRefused", "focusLost", "focusDetached", "fieldChanged", "windowChanged", "fieldReplaced", "writeRefused", "readChanged", "notPersisted"}

// Failure layers; see TargetLayer.
const (
	LayerAutomation       = "automation"
	LayerAppAccessibility = "app-accessibility"
	LayerTest             = "test"
	LayerApp              = "app"
	LayerUnknown          = "unknown"
)

// FailureLayers is the closed set of layers a TargetLayer may name.
var FailureLayers = []string{LayerAutomation, LayerAppAccessibility, LayerTest, LayerApp, LayerUnknown}

// LayerEvidence lists the closed tokens of each evidence field of a
// TargetLayer, keyed by its JSON name.
var LayerEvidence = map[string][]string{
	"server":       {"alive", "unreachable", "unread"},
	"agent":        {"alive", "unreachable", "unread"},
	"command":      {"failed", "none"},
	"lookupBefore": {"ok", "failed", "none"},
	"control":      {"present", "absent", "ambiguous", "failed", "unread", "none"},
	"twin":         {"same-type", "other-type", "label", "none", "unread"},
	"snapshot":     {"ok", "failed", "unread"},
	"appTree":      {"present", "absent", "unavailable", "unread"},
	"appProcess":   {"running", "blocked", "busy", "stopped", "gone", "unread"},
}

// ClassifyLayer derives the layer from a record's evidence: the same rule
// the SDK applies, so a record whose layer disagrees with its evidence is
// invalid. The app's process is read first: one that is suspended, or
// whose main thread stayed in one call, is the app's, because an agent that
// waits for such an app stops answering too; so is one that is gone while
// the agent answers. Automation: the server or the agent did not answer, or
// the tree could not be read, unless the app's main thread ran the whole
// time, which decides nothing. A present control points to the app only
// after a successful snapshot and without a failed command.
// An absent control is the test's when
// its identifier is on screen as a label; the app's accessibility when the
// app's own tree has it; the app's when neither tree has it; and otherwise
// undecided. An element where the control last was is recorded and decides
// nothing: the identifier matched there earlier in the same test, and an
// unrelated element can have the same place.
func ClassifyLayer(l TargetLayer) string {
	switch {
	case l.Server == "unreachable":
		return LayerAutomation
	case l.AppProcess == "blocked" || l.AppProcess == "stopped":
		return LayerApp
	case l.AppProcess == "gone" && l.Agent == "alive":
		return LayerApp
	case l.Agent == "unreachable" || l.Snapshot == "failed" || l.Control == "failed":
		if l.AppProcess == "busy" {
			return LayerUnknown
		}
		return LayerAutomation
	case l.Control == "present" && (l.Command == "failed" || l.Snapshot != "ok"):
		return LayerUnknown
	case l.Control == "present":
		return LayerApp
	case l.Control == "ambiguous":
		return LayerTest
	case l.Control != "absent":
		return LayerUnknown
	case l.Twin == "label":
		return LayerTest
	case l.AppTree == "present":
		return LayerAppAccessibility
	case l.AppTree == "absent":
		return LayerApp
	}
	return LayerUnknown
}

// SetupRecovery is a recorded, user-declared recovery step; see TargetSetup.
type SetupRecovery struct {
	Method   string `json:"method"`
	Presses  int    `json:"presses"`
	Restored bool   `json:"restored"`
}

// Setup classifications and the stages at which they are recorded.
const (
	SetupBlocked  = "blocked"
	SetupDirty    = "dirty"
	SetupMismatch = "mismatch"
	SetupUnknown  = "unknown"
	// SetupObserver: the accessibility snapshot disagreed with the window
	// manager after a failed assertion (an element reported displayed in a
	// window that no longer exists), so the failure is an observer
	// staleness, not an application or gesture failure.
	SetupObserver     = "observer"
	SetupStageOpen    = "open"
	SetupStageRecheck = "recheck"
)

// TestFailure is one failed test in a validated report. At most
// MaxReportedFailures are kept per attempt.
type TestFailure struct {
	// TestID joins an unambiguous diagnostic to engine evidence in memory.
	TestID string `json:"-"`
	// SourceFile is the reported spec file, before a grouped attempt names it
	// in Spec, the spec the test belongs to.
	SourceFile string `json:"-"`
	Spec       string `json:"spec,omitempty"`
	// Title is the test's describe path and name, prefixed by its project in
	// brackets when the report names one.
	Title string `json:"title"`
	// Location is the failing line, or the test's declaration, relative to the
	// project directory, as file:line.
	Location string `json:"location,omitempty"`
	// Message is the start of the first error, without terminal escapes, at
	// most MaxFailureMessageBytes and redacted. A test that was expected to
	// fail and passed has no error; its message says so.
	Message string `json:"message,omitempty"`
	// AssertionTimedOut preserves a wait marker beyond the message limit.
	AssertionTimedOut bool `json:"assertionTimedOut,omitempty"`
	// ExpectedStatus and Status are the framework's expected status for the
	// test and the status of its last completed attempt. A failure with
	// expectedStatus "failed" and status "passed" is a test.fail() pin whose
	// expectation no longer holds, not a broken test.
	ExpectedStatus string `json:"expectedStatus,omitempty"`
	Status         string `json:"status,omitempty"`
	// Class says what kind of failure the framework reported, from its
	// structured status and its own error prefixes, never from message
	// prose: "assertion" (an expect failed), "timeout" (the test's time
	// budget ran out), "action-timeout" (one action or navigation timed
	// out), "environment" (the browser could not reach the target: a
	// connection, name-resolution or certificate error on navigation),
	// "unexpected-pass", "setup" (a native target driver classified the
	// device or app state as blocked, dirty, mismatched or unknown before or
	// after the assertion, so the result is inconclusive), or "other" when
	// the error carries no such mark.
	Class       string           `json:"class,omitempty"`
	Attachments []TestAttachment `json:"attachments,omitempty"`
}

// Failure classes; see TestFailure.Class.
const (
	FailureAssertion      = "assertion"
	FailureTimeout        = "timeout"
	FailureActionTimeout  = "action-timeout"
	FailureEnvironment    = "environment"
	FailureUnexpectedPass = "unexpected-pass"
	FailureSetup          = "setup"
	FailureOther          = "other"
)

// UnexpectedPass reports a test listed as failed because it passed while
// the framework expected it to fail.
func (failure TestFailure) UnexpectedPass() bool {
	return failure.Status == "passed" && failure.ExpectedStatus != "" && failure.ExpectedStatus != "passed"
}

// TestAnnotation is one annotation of one test, as the test framework
// reported it for the test's last attempt. Type and description are bounded,
// redacted and free of terminal escapes.
type TestAnnotation struct {
	Test        string `json:"test"`
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
}

// BuiltinAnnotation reports whether an annotation type is one the test
// framework adds itself: Playwright's skip, fixme, fail and slow modifiers,
// and the serial annotation it puts on every test of a serial block. A
// suite can carry hundreds of them, so they never take a receipt's place
// from the tests' own annotations and the text summary leaves them out.
// abort is not one: its description is the author's message.
func BuiltinAnnotation(kind string) bool {
	switch kind {
	case "skip", "fixme", "fail", "slow", "serial":
		return true
	}
	return false
}

// MaxReportedAnnotations bounds a job's annotations. The tests' own
// annotations are kept first; built-in ones fill only the room left.
const (
	MaxReportedAnnotations        = 100
	MaxAnnotationTypeBytes        = 64
	MaxAnnotationDescriptionBytes = 256
)

// TestAttachment is a file the test framework attached to a failed test,
// such as Playwright's error-context.md, a screenshot or a trace.
type TestAttachment struct {
	Name        string `json:"name"`
	ContentType string `json:"contentType,omitempty"`
	// Path is the retained copy when Retained, otherwise the framework's own
	// file, which the project's next run may delete.
	Path   string `json:"path,omitempty"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256,omitempty"`
	// Retained means 9l copied the file into the attempt's receipt directory.
	Retained bool `json:"retained"`
}

const (
	MaxReportedFailures    = 20
	MaxFailureMessageBytes = 1 << 10
)

// TestOutcome is the terminal outcome of one test in validated evidence.
type TestOutcome struct {
	// Native flow receipt fields, scoped to the owning job attempt.
	AttemptID        string `json:"attemptId,omitempty"`
	DeviceReuse      string `json:"deviceReuse,omitempty"`
	TargetAssertions int    `json:"targetAssertions,omitempty"`
	// TestID is the engine's SHA-256 test digest, as in FailedTestSummary. A
	// plain Playwright report has none.
	TestID string `json:"testId,omitempty"`
	// Title is the test's describe path and name, prefixed by its project in
	// brackets, as in TestFailure. It is kept wherever the receipt may
	// already hold titles: for a plain run, and for an engine run only with
	// --failure-details and only when Playwright's report identifies the
	// test by the same digest. It is bounded, redacted and on one line.
	Title string `json:"title,omitempty"`
	// Spec is the spec file the test belongs to, in a grouped job only.
	Spec string `json:"spec,omitempty"`
	// Status is passed, failed, skipped or flaky. A flaky test failed and
	// then passed on a Playwright retry inside the attempt; it counts as
	// passed. A test that failed as test.fail() expects is passed.
	Status string `json:"status"`
	// NotRun marks a skipped test of a grouped job that no skip explains: it
	// never started, or was interrupted. It has no outcome.
	NotRun bool `json:"notRun,omitempty"`
	// Class is the failure class of a failed test, one of the TestFailure
	// classes, and empty otherwise.
	Class string `json:"class,omitempty"`
	// DurationMS is the time the framework reported for the test over all
	// its Playwright attempts. The engine stream carries no timing, so an
	// engine run leaves it out rather than estimating one.
	DurationMS int64 `json:"durationMs,omitempty"`
}

// Test outcome statuses; see TestOutcome.Status.
const (
	TestPassed  = "passed"
	TestFailed  = "failed"
	TestSkipped = "skipped"
	TestFlaky   = "flaky"
)

// Bounds of a receipt's test list.
const (
	MaxReportedTests  = 2000
	MaxTestTitleBytes = 512
	MaxTestDurationMS = 7 * 24 * 60 * 60 * 1000
)

// FailureSummary is the bounded, metadata-only account of an attempt that did
// not pass. It is built from the receipt's own status and from validated
// structured evidence, never from message prose, so it carries no error
// messages, stack frames, test titles, page or app text, URLs, selector
// values, environment values or credentials, and it is kept without
// --failure-details. It explains a failure; it does not change the status.
type FailureSummary struct {
	// Stop is why the attempt ended without a pass, one of the Stop*
	// tokens: test_failed, goal_failed, deadline, canceled,
	// invalid_evidence, evidence_truncated, exit_without_failure,
	// provenance_changed, verification_contradicted,
	// verification_incomplete, verification_changed, not_started or
	// infrastructure.
	Stop string `json:"stop"`
	// FailedTests counts the failed tests in validated evidence (zero when
	// the evidence did not validate). Tests describes at most
	// MaxFailureSummaryTests of them, and TestsTruncated says that fewer
	// are described than failed.
	FailedTests    int                 `json:"failedTests"`
	Tests          []FailedTestSummary `json:"tests,omitempty"`
	TestsTruncated bool                `json:"testsTruncated,omitempty"`
}

// FailedTestSummary is one failed test of a FailureSummary.
type FailedTestSummary struct {
	// TestID is the engine's SHA-256 test digest, the one targetSetup,
	// targetDiagnostics, targetLayers and androidRuntimes carry for the same test. A
	// plain Playwright report has no such digest; see the receipt's
	// failures for its titles.
	TestID string `json:"testId,omitempty"`
	// Class is one of the TestFailure classes. With the engine it is derived
	// from the test's final status, setup records and failed step; with a
	// plain report it is the report failure's class.
	Class string `json:"class"`
	// Status is the status of the test's last completed Playwright attempt:
	// failed, timedOut, or passed for a test that was expected to fail.
	Status string `json:"status,omitempty"`
	// Step is the category of the failed step the failure is attributed to
	// (assertion, action, browser, fixture, goal or other): the first failed
	// target operation, else the first failed assertion, else the first
	// failed step of the last completed attempt. Operation is the target
	// operation of that step, and Reason the stop reason token the target
	// fixture failed it with, such as assertion_failed, deadline,
	// operation_failed or setup_blocked.
	Step      string `json:"step,omitempty"`
	Operation string `json:"operation,omitempty"`
	// Control is the test ID the operation addressed, when it was an
	// identifier (letters, digits, `_`, `.`, `-`; at most 64): the control
	// that was missing, ambiguous or failed its check. App-level operations
	// and other test IDs name none.
	Control string `json:"control,omitempty"`
	Reason  string `json:"reason,omitempty"`
	// Setup is the driver's setup classification of the test (blocked,
	// dirty, mismatch, observer or unknown) when one was not recovered.
	Setup string `json:"setup,omitempty"`
	// SetupPhase is the last observed phase of a failed open, not its cause.
	SetupPhase string `json:"setupPhase,omitempty"`
	// Layer is the layer the failed native operation stopped at, from the
	// driver's probes (automation, app-accessibility, test, app or
	// unknown); the receipt's targetLayers entry for the test has the
	// evidence. Absent when no probe ran.
	Layer string `json:"layer,omitempty"`
	// AgentCode is that entry's code from the native Android agent for a
	// refused fill.
	AgentCode string `json:"agentCode,omitempty"`
	// FailedSteps counts the failed steps of the last completed attempt and
	// Attempts the test's Playwright attempts in this receipt's attempt.
	FailedSteps int `json:"failedSteps,omitempty"`
	Attempts    int `json:"attempts,omitempty"`
}

// Bounds of a FailureSummary.
const (
	MaxFailureSummaryTests = 20
	MaxFailureSummaryCount = 10000
	MaxFailureTokenBytes   = 64
)

// FailureSummary stop tokens; see FailureSummary.Stop.
const (
	StopTestFailed         = "test_failed"
	StopPartial            = "authored_partial"
	StopGoalFailed         = "goal_failed"
	StopDeadline           = "deadline"
	StopCanceled           = "canceled"
	StopInvalidEvidence    = "invalid_evidence"
	StopEvidenceTruncated  = "evidence_truncated"
	StopExitWithoutFailure = "exit_without_failure"
	StopProvenanceChanged  = "provenance_changed"
	StopNotStarted         = "not_started"
	StopInfrastructure     = "infrastructure"
	// An attempt whose own evidence passed and that the engine's independent
	// checks contradicted, could not complete, or refused to run because the
	// checks file changed during the attempt.
	StopVerificationContradicted = "verification_contradicted"
	StopVerificationIncomplete   = "verification_incomplete"
	StopVerificationChanged      = "verification_changed"
)

type Termination struct {
	Kind              string `json:"kind"`
	Detail            string `json:"detail,omitempty"`
	ObservedSignal    int    `json:"observedSignal,omitempty"`
	Signal            string `json:"signal,omitempty"`
	EscalationSignal  string `json:"escalationSignal,omitempty"`
	EscalationAfterMS int64  `json:"escalationAfterMs,omitempty"`
}

type Evidence struct {
	Command         []string            `json:"command"`
	StdoutPath      string              `json:"stdoutPath,omitempty"`
	StderrPath      string              `json:"stderrPath,omitempty"`
	StdoutSHA256    string              `json:"stdoutSha256,omitempty"`
	StderrSHA256    string              `json:"stderrSha256,omitempty"`
	StdoutTruncated bool                `json:"stdoutTruncated,omitempty"`
	StderrTruncated bool                `json:"stderrTruncated,omitempty"`
	Artifacts       []ArtifactReference `json:"artifacts"`
}

type ArtifactReference struct {
	Kind     string `json:"kind"`
	Path     string `json:"path,omitempty"`
	SHA256   string `json:"sha256,omitempty"`
	Bytes    int64  `json:"bytes"`
	Required bool   `json:"required"`
	Present  bool   `json:"present"`
}

type ProgressEvent struct {
	Version   int       `json:"version"`
	Sequence  int64     `json:"sequence"`
	RunID     string    `json:"runId"`
	JobID     string    `json:"jobId,omitempty"`
	AttemptID string    `json:"attemptId,omitempty"`
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Detail    string    `json:"detail,omitempty"`
}

// Output contract versions. Additive fields keep a version; removing,
// renaming or changing the meaning of a field increments it. See
// docs/contracts.md.
const (
	PlanVersion          = 1
	ReceiptVersion       = 2
	ProgressEventVersion = 1
	RunSummaryVersion    = 2
	RunStatusVersion     = 2
)

// RunOutcome is the normative classification of a run for hosts. Complete is
// kept for compatibility: it is true only when the outcome is passed.
type RunOutcome string

const (
	// OutcomePassed: every planned job has a validated passing receipt.
	OutcomePassed RunOutcome = "passed"
	// OutcomeFailed: every planned job ran to a validated receipt and at
	// least one reported a test failure, or passed by its own evidence and
	// was contradicted by an independent check. The change broke something.
	OutcomeFailed RunOutcome = "failed"
	// OutcomeIncomplete: anything else (skipped inputs, cancellation,
	// timeouts, infrastructure errors, missing or invalid evidence). The run
	// proves neither a pass nor a failure.
	OutcomeIncomplete RunOutcome = "incomplete"
	// OutcomeEmpty: with --changed-since and --allow-empty, nothing was
	// selected to run and nothing failed to run. No test ran, so it is not
	// a pass; the exit code is 0 because the caller asked for that.
	OutcomeEmpty RunOutcome = "empty"
)

type RunSummary struct {
	Version    int        `json:"version"`
	Outcome    RunOutcome `json:"outcome"`
	RunID      string     `json:"runId"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt time.Time  `json:"finishedAt"`
	DurationMS int64      `json:"durationMs"`
	Complete   bool       `json:"complete"`
	// PlannedJobs and SkippedInputs come from the plan, so a host can see a
	// dropped spec without reading plan.json.
	PlannedJobs   int `json:"plannedJobs"`
	SkippedInputs int `json:"skippedInputs"`
	// Skipped explains each skipped input, as in the plan.
	Skipped []Skipped `json:"skipped,omitempty"`
	// NotSelected repeats the plan's not-selected inputs; a job that ran and
	// was not selected is a receipt with status not_selected.
	NotSelected []Skipped `json:"notSelected,omitempty"`
	// AllowEmpty repeats the plan's: a run that selected nothing ends with
	// the empty outcome instead of incomplete.
	AllowEmpty         bool                `json:"allowEmpty,omitempty"`
	Passed             int                 `json:"passed"`
	Partial            int                 `json:"partial,omitempty"`
	Failed             int                 `json:"failed"`
	Canceled           int                 `json:"canceled"`
	TimedOut           int                 `json:"timedOut"`
	Errors             int                 `json:"errors"`
	Receipts           []Receipt           `json:"receipts"`
	JevUsage           *jevcost.Summary    `json:"jevUsage,omitempty"`
	GoalProviderEgress *GoalProviderEgress `json:"goalProviderEgress,omitempty"`
	// ParallelTimeouts is present when most failed tests ran out of time
	// while attempts ran at the same time; it changes no outcome.
	ParallelTimeouts *ParallelTimeouts `json:"parallelTimeouts,omitempty"`
	// PassEnv describes how the runner prepared the listed --pass-env names.
	// Absent if no names were listed or no worker environment was prepared.
	PassEnv *PassedEnvironment `json:"passEnv,omitempty"`
	// ProjectSettings identifies the committed project file whose defaults
	// the run used; absent when the project has none.
	ProjectSettings *ProjectSettings `json:"projectSettings,omitempty"`
}

// ProjectSettings identifies a project settings file by its path relative to
// the working directory and the SHA-256 of its bytes.
type ProjectSettings struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// MaxPassEnvNames bounds the names a PassedEnvironment reports; the rest are
// counted in Omitted.
const MaxPassEnvNames = 64

// maxPassEnvNameBytes bounds one reported name. A longer name, or one with
// control characters or invalid UTF-8, is counted in Omitted, not reported.
const maxPassEnvNameBytes = 128

// PassedEnvironment reports names only, sorted and unique across lists.
type PassedEnvironment struct {
	Forwarded  []string `json:"forwarded"`
	Unset      []string `json:"unset"`
	Withheld   []string `json:"withheld,omitempty"`
	Overridden []string `json:"overridden,omitempty"`
	// Omitted counts distinct listed names left out of the lists because
	// they exceed MaxPassEnvNames or cannot be shown safely.
	Omitted int `json:"omitted,omitempty"`
}

type RunStatus struct {
	Version   int            `json:"version"`
	RunID     string         `json:"runId"`
	State     string         `json:"state"`
	Plan      *Plan          `json:"plan,omitempty"`
	Result    *RunSummary    `json:"result,omitempty"`
	LastEvent *ProgressEvent `json:"lastEvent,omitempty"`
}

// IOSRuntime is worker-reported attribution for an owned Simulator, not independent verification.
type IOSRuntime struct {
	TestID         string `json:"testId"`
	BundleID       string `json:"bundleId"`
	AppSHA256      string `json:"appSHA256"`
	Version        string `json:"version"`
	Build          string `json:"build"`
	Runtime        string `json:"runtime"`
	DeviceType     string `json:"deviceType"`
	OS             string `json:"os"`
	Architecture   string `json:"architecture"`
	Xcode          string `json:"xcode"`
	Appium         string `json:"appium"`
	XCUITest       string `json:"xcuitest"`
	DeviceProtocol string `json:"deviceProtocol,omitempty"`
	AgentSHA256    string `json:"agentSHA256,omitempty"`
	Worker         string `json:"worker"`
	ViewportWidth  string `json:"viewportWidth"`
	ViewportHeight string `json:"viewportHeight"`
}
