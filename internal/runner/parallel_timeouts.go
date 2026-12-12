package runner

import (
	"regexp"
	"sync"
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
	// ParallelJobs is the peak number of concurrent attempts, including retries.
	ParallelJobs int `json:"parallelJobs"`
}

// Playwright's own lines for a retrying assertion that ran out of time:
// `expect(locator)` matchers print "Timeout: <n>ms", and expect.poll prints
// "- Timeout <n>ms exceeded while waiting on the predicate" in its call log.
// An assertion without one of them compared a value and is not counted.
var waitedAssertion = regexp.MustCompile(`(?m)^(?:Timeout: [0-9]+ms|- Timeout [0-9]+ms exceeded while waiting on the predicate)$`)

// AssertionTimedOut checks a cleaned assertion message before it is clipped.
func AssertionTimedOut(message string) bool { return waitedAssertion.MatchString(message) }

// Join by digest, never by order. A spec merged across projects has no
// unambiguous ID. For unmatched evidence use the larger count and only
// add assertion waits to engine timeouts when backed by separate assertions.
func timedOutTests(receipt Receipt) int {
	byID := make(map[string]string)
	var engine, assertions, diagnostic, waits, matched int
	if receipt.FailureSummary != nil {
		for _, test := range receipt.FailureSummary.Tests {
			if test.TestID != "" {
				byID[test.TestID] = test.Class
			}
			switch test.Class {
			case FailureTimeout, FailureActionTimeout:
				engine++
			case FailureAssertion:
				assertions++
			}
		}
	}
	for _, failure := range receipt.Failures {
		if failure.UnexpectedPass() {
			continue
		}
		waited := failure.Class == FailureAssertion && (failure.AssertionTimedOut || AssertionTimedOut(failure.Message))
		timeout := failure.Class == FailureTimeout || failure.Class == FailureActionTimeout
		if class, ok := byID[failure.TestID]; ok {
			delete(byID, failure.TestID)
			switch class {
			case FailureTimeout, FailureActionTimeout:
				engine--
				timeout = true
			case FailureAssertion:
				assertions--
			}
			if timeout || waited {
				matched++
			}
		} else if waited {
			waits++
		} else if timeout {
			diagnostic++
		}
	}
	unmatched := max(diagnostic+waits, engine+min(assertions, waits))
	return min(receipt.FailureCount, matched+unmatched)
}

// Measure attempts as they run. Only the final receipt of each job survives
// a retry, and only that receipt contributes failures to the hint.
type attemptConcurrency struct {
	mu           sync.Mutex
	active, peak int
}

func (c *attemptConcurrency) start() {
	c.mu.Lock()
	c.active++
	c.peak = max(c.peak, c.active)
	c.mu.Unlock()
}

func (c *attemptConcurrency) finish() {
	c.mu.Lock()
	c.active--
	c.mu.Unlock()
}

// parallelTimeouts returns the hint for a run whose failed tests mostly ran
// out of time while at least two attempts overlapped, and nil otherwise.
func parallelTimeouts(receipts []Receipt, peak int) *ParallelTimeouts {
	hint := ParallelTimeouts{ParallelJobs: peak}
	if hint.ParallelJobs < 2 {
		return nil
	}
	for _, receipt := range receipts {
		if !receipt.Validated || receipt.FailureCount <= 0 {
			continue
		}
		hint.FailedTests += receipt.FailureCount
		hint.TimedOut += timedOutTests(receipt)
	}
	if hint.FailedTests == 0 || hint.TimedOut*2 <= hint.FailedTests {
		return nil
	}
	return &hint
}
