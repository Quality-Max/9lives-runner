package runner

import "context"

// AttemptService is an optional, owned in-memory engine service. Environment
// contains only its local transport address; provider credentials stay here.
// CredentialNames lists the environment variables the service itself uses;
// the runner withholds them from the worker even when passed explicitly.
type AttemptServiceFactory interface {
	Start(context.Context, AttemptIdentity) (AttemptService, error)
	CredentialNames() []string
}
type AttemptService interface {
	Environment() map[string]string
	Close() []GoalReceipt
}

type GoalDecisionReceipt struct {
	ID             string `json:"id"`
	Action         string `json:"action"`
	TargetID       string `json:"targetId,omitempty"`
	Outcome        string `json:"outcome"`
	InputTokens    int    `json:"inputTokens"`
	OutputTokens   int    `json:"outputTokens"`
	UsageAvailable bool   `json:"usageAvailable"`
	// Requests is how many provider requests the decision made, absent when
	// the provider cannot say; 0 means it decided without asking. Model is
	// the model the provider reported, absent when it named none.
	Requests *int   `json:"requests,omitempty"`
	Model    string `json:"model,omitempty"`
}
type GoalReceipt struct {
	ID                  string                `json:"id"`
	Status              string                `json:"status"`
	Provider            string                `json:"provider"`
	DurationMS          int64                 `json:"durationMs"`
	ReservedTokens      int                   `json:"reservedTokens"`
	EstimatedCostMicros int64                 `json:"estimatedCostMicros"`
	CostAvailable       bool                  `json:"costAvailable"`
	Decisions           []GoalDecisionReceipt `json:"decisions"`
}

type Adapter interface {
	Name() string
	Supports(path string) bool
	Plan(path, input string, index int) (Job, error)
	Validate(stdout []byte) (Validation, error)
}

// LineSelector adapters can narrow a planned job to the test at a line of
// its spec, as `9l run tests/login.spec.ts:12` asks.
type LineSelector interface {
	SelectLine(job Job, line int) (Job, error)
}

// OutputIsolator adapters can give a job an artifact directory of its own.
// BuildPlan asks for one whenever a plan holds more than one job: a framework
// that clears its output directory when a run starts would otherwise delete
// the files another job of the same run is still writing. The directory stays
// inside the job's working directory so attachments remain reportable.
type OutputIsolator interface {
	IsolateOutput(job Job) Job
}

// TargetPlanner schedules a distinct owned job for each explicit SDK target.
type TargetPlanner interface {
	PlanTarget(path, input string, index int, target string) (Job, error)
}

// FailureReporter adapters describe each failed test in a report that
// already validated. workDir is the job's working directory; attachment
// paths outside it are not reported.
type FailureReporter interface {
	Failures(report []byte, workDir string) []TestFailure
}

// AttachmentRootReporter adapters can also report attachment files under
// other directories. A native target's Playwright output is private scratch
// outside the working directory, removed with the attempt: the runner asks
// for its files only when they are to be retained, keeps only a failure
// capture's two files from it, and never references a file already gone.
type AttachmentRootReporter interface {
	FailuresWithin(report []byte, workDir string, roots []string) []TestFailure
}

// AnnotationReporter adapters list each test's annotations from a report
// that already validated, at most MaxReportedAnnotations of them; truncated
// says that the report had more.
type AnnotationReporter interface {
	Annotations(report []byte) (annotations []TestAnnotation, truncated bool)
}

type TestDetails struct {
	Title      string
	DurationMS int64
}

// TestDetailsReporter supplements validated engine outcomes by digest from
// the framework's opt-in diagnostics report.
type TestDetailsReporter interface {
	TestDetails(report []byte) map[string]TestDetails
}

// DiagnosticsChannel adapters write a separate per-attempt report for
// FailureReporter beside the evidence stream, named by the returned
// environment variable; an empty name disables it. The file never validates
// or replaces evidence, is read only after the attempt validated, and is not
// persisted.
type DiagnosticsChannel interface {
	DiagnosticsEnv() string
}

// PartialTestsReporter supplements validated engine evidence with a count of
// author-marked passes from a complete diagnostics report for the attempt.
type PartialTestsReporter interface {
	PartialTests(report []byte, receipt Receipt) int
}

type Validation struct {
	BrowserOrigins    []BrowserOrigins
	AndroidRuntimes   []AndroidRuntime
	IOSRuntimes       []IOSRuntime
	TargetSetup       []TargetSetup
	TargetDiagnostics []TargetDiagnostic
	TargetLayers      []TargetLayer
	GoalFailed        bool
	// NonGoalFailureCount counts unexpected test failures in tests with no
	// failed goal steps. Legacy adapters may leave this zero; it is consulted
	// only when GoalFailed is true.
	NonGoalFailureCount int
	FailureCount        int
	ExecutedTests       int
	SkippedTests        int
	PartialTests        int
	VerifiedAssertions  int
	TargetAssertions    int
	AssertionCoverage   string
	// FlakyTests counts executed tests that failed and then passed on a
	// Playwright retry inside this attempt; they count as passed.
	FlakyTests int
	// ReportedAssertions counts assertion steps the test worker reported as
	// passed in each executed test's last completed attempt, and
	// PassedWithoutAssertions the tests that passed while reporting none.
	// Both are worker-reported signals, not verified coverage.
	ReportedAssertions      int
	PassedWithoutAssertions int
	// RuntimeExpectedFailures counts executed tests that failed and count as
	// expected only because test.fail() ran during the attempt, in the body
	// or in an after hook, rather than by a declaration the framework knew
	// before the test ran. SkippedAfterAssertions counts skipped tests whose
	// attempt had already reported a passed assertion step. The step can come
	// from a hook or fixture, so the count does not say that the body ran.
	// Both are worker-reported signals that Playwright's own verdict hides;
	// neither changes it.
	RuntimeExpectedFailures int
	SkippedAfterAssertions  int
	// FailedTests describes, from the structured evidence alone, up to
	// MaxFailureSummaryTests of the FailureCount failed tests for the
	// receipt's failure summary. Adapters without such evidence leave it
	// nil and the summary uses the report's failures instead.
	FailedTests []FailedTestSummary
	// Tests is the terminal outcome of every test the evidence reported, in
	// evidence order: ExecutedTests+SkippedTests entries, or none from an
	// adapter that does not list them. The runner bounds the list before it
	// reaches a receipt.
	Tests []TestOutcome
	// Specs is a grouped job's outcome per spec file; see GroupAdapter.
	Specs       []SpecOutcome
	Description string
}

// NoTestsInSpecError reports a structured report in which the test runner
// found no test in the spec and reported no error loading it: the config,
// its projects or the test filters select nothing there. The runner treats
// it as an error, except for a job --changed-since selected without a title
// or line filter, which becomes not_selected instead.
type NoTestsInSpecError struct{ Reason string }

func (err NoTestsInSpecError) Error() string { return err.Reason }

// AttemptValidator binds structured worker evidence to the attempt that owns it.
// Legacy report adapters remain source-compatible with Adapter.
type AttemptIdentity struct {
	RunID, JobID, AttemptID string
	Target                  string
}

type AttemptValidator interface {
	ValidateAttempt(stdout []byte, identity AttemptIdentity) (Validation, error)
}

// EvidenceChannel adapters receive structured evidence through a private
// per-attempt file named by the returned environment variable, instead of the
// worker's stdout, which configuration, hooks and dependencies also write to.
// The file replaces stdout for validation and persistence.
type EvidenceChannel interface {
	EvidenceEnv() string
}

// TargetReclaimer adapters release native resources that live outside the
// worker's process tree, such as a registered Simulator. ReclaimTarget runs
// once the tree has stopped, with the attempt's private native scratch
// directory and the environment the engine gave the worker. It returns one
// record per resource the worker registered there and did not release.
type TargetReclaimer interface {
	ReclaimTarget(scratch string, env map[string]string) []TargetCleanup
}

// EvidenceSanitizer can omit unsafe worker payloads before the store receives
// them. Validation is already complete; filtering cannot change the verdict.
type EvidenceSanitizer interface {
	SanitizeEvidence(stdout, stderr []byte, validated bool) ([]byte, []byte)
}

func adapterFor(adapters []Adapter, path string) Adapter {
	for _, candidate := range adapters {
		if candidate.Supports(path) {
			return candidate
		}
	}
	return nil
}

func adapterNamed(adapters []Adapter, name string) Adapter {
	for _, candidate := range adapters {
		if candidate.Name() == name {
			return candidate
		}
	}
	return nil
}
