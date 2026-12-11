package runner

import (
	"testing"
	"time"
)

func timedReceipt(start, end int, failures ...TestFailure) Receipt {
	base := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	receipt := Receipt{Validated: true, StartedAt: base.Add(time.Duration(start) * time.Second), FinishedAt: base.Add(time.Duration(end) * time.Second),
		Status: StatusPassed, Failures: failures, FailureCount: len(failures)}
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
		receipts []Receipt
		want     *ParallelTimeouts
	}{
		"waits ran out while jobs overlapped": {
			[]Receipt{timedReceipt(0, 10, retryingTimeout, actionTimeout), timedReceipt(2, 12, pollTimeout, plainAssertion), timedReceipt(5, 8, testTimeout), timedReceipt(20, 30)},
			&ParallelTimeouts{FailedTests: 5, TimedOut: 4, ParallelJobs: 3},
		},
		"one job at a time": {
			[]Receipt{timedReceipt(0, 10, actionTimeout), timedReceipt(10, 20, testTimeout)}, nil,
		},
		"half is not most": {
			[]Receipt{timedReceipt(0, 10, actionTimeout), timedReceipt(1, 9, plainAssertion)}, nil,
		},
		"assertions that compared values": {
			[]Receipt{timedReceipt(0, 10, plainAssertion, otherFailure), timedReceipt(1, 9, actionTimeout)}, nil,
		},
		"nothing failed": {
			[]Receipt{timedReceipt(0, 10), timedReceipt(1, 9)}, nil,
		},
	} {
		got := parallelTimeouts(test.receipts)
		if (got == nil) != (test.want == nil) || got != nil && *got != *test.want {
			t.Errorf("%s: %+v, want %+v", name, got, test.want)
		}
	}
}

// A failure list cut at its bound counts only the listed tests, and an
// engine receipt without one counts the failure summary's classes.
func TestParallelTimeoutsCountsOnlyWhatTheEvidenceShows(t *testing.T) {
	listed := timedReceipt(0, 10, actionTimeout, actionTimeout)
	listed.FailureCount = 6
	engine := timedReceipt(1, 9)
	engine.Status, engine.FailureCount = StatusFailed, 3
	engine.FailureSummary = &FailureSummary{Stop: StopTestFailed, FailedTests: 3, Tests: []FailedTestSummary{{Class: FailureTimeout}, {Class: FailureActionTimeout}, {Class: FailureAssertion}}}
	if got := parallelTimeouts([]Receipt{listed, engine}); got != nil {
		t.Fatalf("4 of 9 failed tests are known to have run out of time: %+v", got)
	}
	engine.FailureSummary.Tests[2].Class = FailureTimeout
	if got := parallelTimeouts([]Receipt{listed, engine}); got == nil || *got != (ParallelTimeouts{FailedTests: 9, TimedOut: 5, ParallelJobs: 2}) {
		t.Fatalf("5 of 9: %+v", got)
	}
	unvalidated := timedReceipt(0, 10, actionTimeout, actionTimeout)
	unvalidated.Validated = false
	if got := parallelTimeouts([]Receipt{unvalidated, timedReceipt(1, 9, plainAssertion)}); got != nil {
		t.Fatalf("an unvalidated receipt's failures counted: %+v", got)
	}
}
