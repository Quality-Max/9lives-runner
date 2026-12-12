package runner

import (
	"context"
	"testing"
	"time"
)

func failureReceipt(failures ...TestFailure) Receipt {
	receipt := Receipt{Validated: true, Status: StatusPassed, Failures: failures, FailureCount: len(failures)}
	if len(failures) > 0 {
		receipt.Status = StatusFailed
	}
	return receipt
}

// Messages as Playwright 1.65 writes them, after the receipt's cleaning.
var (
	retryingTimeout = TestFailure{Class: FailureAssertion, Message: "Error: expect(locator).toBeVisible() failed\n\nLocator: getByText('b')\nExpected: visible\nTimeout: 15000ms\nError: element(s) not found"}
	pollTimeout     = TestFailure{Class: FailureAssertion, Message: "Error: expect(received).toBe(expected) // Object.is equality\n\nExpected: 2\nReceived: 1\n\nCall Log:\n- Timeout 300ms exceeded while waiting on the predicate"}
	actionTimeout   = TestFailure{Class: FailureActionTimeout, Message: "TimeoutError: page.waitForURL: Timeout 15000ms exceeded."}
	testTimeout     = TestFailure{Class: FailureTimeout, Message: "Test timeout of 30000ms exceeded."}
	plainAssertion  = TestFailure{Class: FailureAssertion, Message: "Error: expect(received).toBe(expected) // Object.is equality\n\nExpected: 2\nReceived: 1"}
	otherFailure    = TestFailure{Class: FailureOther, Message: "Error: boom"}
)

func TestParallelTimeoutsNamesARunWhoseFailuresMostlyRanOutOfTime(t *testing.T) {
	for name, test := range map[string]struct {
		peak     int
		receipts []Receipt
		want     *ParallelTimeouts
	}{
		"waits ran out while jobs overlapped": {
			3, []Receipt{failureReceipt(retryingTimeout, actionTimeout), failureReceipt(pollTimeout, plainAssertion), failureReceipt(testTimeout), failureReceipt()},
			&ParallelTimeouts{FailedTests: 5, TimedOut: 4, ParallelJobs: 3},
		},
		"one job at a time": {
			1, []Receipt{failureReceipt(actionTimeout), failureReceipt(testTimeout)}, nil,
		},
		"half is not most": {
			2, []Receipt{failureReceipt(actionTimeout), failureReceipt(plainAssertion)}, nil,
		},
		"assertions that compared values": {
			2, []Receipt{failureReceipt(plainAssertion, otherFailure), failureReceipt(actionTimeout)}, nil,
		},
		"nothing failed": {
			2, []Receipt{failureReceipt(), failureReceipt()}, nil,
		},
	} {
		got := parallelTimeouts(test.receipts, test.peak)
		if (got == nil) != (test.want == nil) || got != nil && *got != *test.want {
			t.Errorf("%s: %+v, want %+v", name, got, test.want)
		}
	}
}

// A failure list cut at its bound counts only the listed tests, and an
// engine receipt without one counts the failure summary's classes.
func TestParallelTimeoutsCountsOnlyWhatTheEvidenceShows(t *testing.T) {
	listed := failureReceipt(actionTimeout, actionTimeout)
	listed.FailureCount = 6
	engine := failureReceipt()
	engine.Status, engine.FailureCount = StatusFailed, 3
	engine.FailureSummary = &FailureSummary{Stop: StopTestFailed, FailedTests: 3, Tests: []FailedTestSummary{{Class: FailureTimeout}, {Class: FailureActionTimeout}, {Class: FailureAssertion}}}
	if got := parallelTimeouts([]Receipt{listed, engine}, 2); got != nil {
		t.Fatalf("4 of 9 failed tests are known to have run out of time: %+v", got)
	}
	engine.FailureSummary.Tests[2].Class = FailureTimeout
	if got := parallelTimeouts([]Receipt{listed, engine}, 2); got == nil || *got != (ParallelTimeouts{FailedTests: 9, TimedOut: 5, ParallelJobs: 2}) {
		t.Fatalf("5 of 9: %+v", got)
	}
	unvalidated := failureReceipt(actionTimeout, actionTimeout)
	unvalidated.Validated = false
	if got := parallelTimeouts([]Receipt{unvalidated, failureReceipt(plainAssertion)}, 2); got != nil {
		t.Fatalf("an unvalidated receipt's failures counted: %+v", got)
	}
}

type retryOverlap struct {
	Store
	started, finished chan struct{}
	retried           bool
}

func (r *retryOverlap) AppendEvent(event ProgressEvent) error {
	err := r.Store.AppendEvent(event)
	if event.JobID == "b" && event.Type == "attempt_finished" {
		close(r.finished)
	}
	return err
}

func (r *retryOverlap) Run(ctx context.Context, job Job, limit int) ProcessOutput {
	if job.ID == "a" && !r.retried {
		r.retried = true
		close(r.started)
		// Only the first, invalid attempt overlaps b.
		select {
		case <-r.finished:
		case <-ctx.Done():
		}
		return ProcessOutput{Executed: true, ExitCode: 1}
	}
	select {
	case <-r.started:
	case <-ctx.Done():
	}
	return ProcessOutput{Executed: true, ExitCode: 1, Stdout: []byte(`{"outcome":"failed","artifact":true}`)}
}

type timeoutAdapter struct{ fakeAdapter }

func (a timeoutAdapter) Validate(raw []byte) (Validation, error) {
	v, err := a.fakeAdapter.Validate(raw)
	if v.FailureCount > 0 {
		v.FailedTests = []FailedTestSummary{{Class: FailureActionTimeout}}
	}
	return v, err
}

func TestParallelTimeoutsIncludeEarlierAttempts(t *testing.T) {
	plan := Plan{RunID: "run-overlap", Version: PlanVersion, Jobs: []Job{fakeJob("a", "", 0), fakeJob("b", "", 0)}}
	r := &retryOverlap{Store: newRunStore(t.TempDir(), plan.RunID), started: make(chan struct{}), finished: make(chan struct{})}
	result, err := Execute(context.Background(), plan, ExecuteOptions{Workers: 2, MaxAttempts: 2, Timeout: 5 * time.Second, Store: r, Executor: r, Adapters: []Adapter{timeoutAdapter{}}})
	if err != nil || len(result.Receipts) != 2 || result.Failed != 2 || !r.retried {
		t.Fatalf("expected two final failures after retry, got %d: %v", result.Failed, err)
	}
	if got := result.ParallelTimeouts; got == nil || *got != (ParallelTimeouts{FailedTests: 2, TimedOut: 2, ParallelJobs: 2}) {
		t.Fatalf("lost first-attempt overlap: %+v", got)
	}
}

func TestParallelTimeoutsPreserveEngineEvidence(t *testing.T) {
	engine := failureReceipt(otherFailure, actionTimeout, retryingTimeout)
	engine.FailureSummary = &FailureSummary{Stop: StopTestFailed, FailedTests: 3, Tests: []FailedTestSummary{
		{Class: FailureActionTimeout, Reason: "operation_timeout"}, {Class: FailureActionTimeout}, {Class: FailureAssertion},
	}}
	if got := timedOutTests(engine); got != 3 {
		t.Errorf("want two engine timeouts and one assertion wait, got %d", got)
	}
	engine.Failures = nil
	if got := timedOutTests(engine); got != 2 {
		t.Errorf("without details: %d", got)
	}
	engine.Failures = []TestFailure{otherFailure, otherFailure, plainAssertion}
	if got := timedOutTests(engine); got != 2 {
		t.Errorf("details masked target timeouts: %d", got)
	}
	engine.Failures = []TestFailure{actionTimeout, actionTimeout, plainAssertion}
	if got := timedOutTests(engine); got != 2 {
		t.Errorf("double-counted action timeouts: %d", got)
	}
	engine.FailureSummary.Tests[0].TestID = "a"
	engine.FailureSummary.Tests[1].TestID = "b"
	engine.FailureSummary.Tests[2].TestID = "c"
	engine.Failures = []TestFailure{
		{TestID: "b", Class: FailureAssertion, AssertionTimedOut: true},
		{TestID: "a", Class: FailureOther},
		{TestID: "c", Class: FailureOther},
	}
	if got := timedOutTests(engine); got != 2 {
		t.Errorf("a different classification of the same test counted twice: %d", got)
	}
	engine.Failures[2].Class = FailureActionTimeout
	if got := timedOutTests(engine); got != 3 {
		t.Errorf("lost a distinct timeout: %d", got)
	}
}
