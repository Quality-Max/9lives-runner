package runner

import (
	"regexp"
	"slices"
	"time"
)

// ParallelTimeouts reports a run in which most failed tests ran out of time
// while jobs ran at the same time. Load from parallel jobs, or from an
// application on the same machine, makes waits run out that pass on their
// own, so such failures need a rerun at lower parallelism before they are
// read as product failures (#381). It is a hint about the evidence and
// changes no outcome.
type ParallelTimeouts struct {
	// FailedTests counts the failed tests of the run's receipts.
	FailedTests int `json:"failedTests"`
	// TimedOut counts those that ran out of time: a test timeout, an action
	// or navigation timeout, or a retrying assertion that ran out.
	TimedOut int `json:"timedOut"`
	// ParallelJobs is the most attempts that ran at the same time, measured
	// from the receipts' start and finish times.
	ParallelJobs int `json:"parallelJobs"`
}

// Playwright's own lines for a retrying assertion that ran out of time:
// `expect(locator)` matchers print "Timeout: <n>ms", and expect.poll prints
// "- Timeout <n>ms exceeded while waiting on the predicate" in its call log.
// An assertion without one of them compared a value and is not counted.
var waitedAssertion = regexp.MustCompile(`(?m)^(?:Timeout: [0-9]+ms|- Timeout [0-9]+ms exceeded while waiting on the predicate)$`)

// ranOutOfTime reports whether a failed test's evidence says it waited until
// a timeout: its class, or an assertion's own timeout line.
func ranOutOfTime(class, message string) bool {
	switch class {
	case FailureTimeout, FailureActionTimeout:
		return true
	case FailureAssertion:
		return waitedAssertion.MatchString(message)
	}
	return false
}

// timedOutTests counts the failed tests of one receipt that ran out of time.
// It reads the report's failures when there are any, and otherwise the
// engine's failure summary. A failed test with no entry in either is not
// counted, so a truncated list can only make the count smaller.
func timedOutTests(receipt Receipt) int {
	count := 0
	if len(receipt.Failures) > 0 {
		for _, failure := range receipt.Failures {
			if !failure.UnexpectedPass() && ranOutOfTime(failure.Class, failure.Message) {
				count++
			}
		}
		return count
	}
	if receipt.FailureSummary != nil {
		for _, test := range receipt.FailureSummary.Tests {
			if ranOutOfTime(test.Class, "") {
				count++
			}
		}
	}
	return count
}

// mostParallel is the largest number of receipts whose attempts overlapped
// in time. A receipt without both times is left out.
func mostParallel(receipts []Receipt) int {
	type edge struct {
		at    time.Time
		delta int
	}
	var edges []edge
	for _, receipt := range receipts {
		if receipt.StartedAt.IsZero() || receipt.FinishedAt.IsZero() || !receipt.FinishedAt.After(receipt.StartedAt) {
			continue
		}
		edges = append(edges, edge{receipt.StartedAt, 1}, edge{receipt.FinishedAt, -1})
	}
	// An attempt that finished at the instant another started did not overlap
	// it: ends sort before starts at the same time.
	slices.SortFunc(edges, func(a, b edge) int {
		if c := a.at.Compare(b.at); c != 0 {
			return c
		}
		return a.delta - b.delta
	})
	running, most := 0, 0
	for _, e := range edges {
		running += e.delta
		most = max(most, running)
	}
	return most
}

// parallelTimeouts returns the hint for a run whose failed tests mostly ran
// out of time while at least two attempts overlapped, and nil otherwise.
func parallelTimeouts(receipts []Receipt) *ParallelTimeouts {
	hint := ParallelTimeouts{ParallelJobs: mostParallel(receipts)}
	if hint.ParallelJobs < 2 {
		return nil
	}
	for _, receipt := range receipts {
		if !receipt.Validated || receipt.FailureCount <= 0 {
			continue
		}
		hint.FailedTests += receipt.FailureCount
		hint.TimedOut += min(timedOutTests(receipt), receipt.FailureCount)
	}
	if hint.FailedTests == 0 || hint.TimedOut*2 <= hint.FailedTests {
		return nil
	}
	return &hint
}
