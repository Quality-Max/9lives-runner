package tier2

import (
	"context"
	"errors"

	"github.com/Quality-Max/9lives-runner/internal/healing"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

const maxAttemptHistory = 32

// HealingAttempt records terminal proposal metadata without provider or page text.
type HealingAttempt struct {
	ID          string                   `json:"id"`
	Origin      string                   `json:"origin"`
	Locator     *ProposedLocatorMetadata `json:"locator,omitempty"`
	Disposition string                   `json:"disposition"`
	Reason      string                   `json:"reason"`
	Target      *healing.TargetReview    `json:"targetReview,omitempty"`
	Receipt     string                   `json:"receipt,omitempty"`
}

type ProposedLocatorMetadata struct {
	Method   string `json:"method"`
	Redacted bool   `json:"redacted"`
}

func (s *Session) recordAttempt(attempt HealingAttempt) {
	if len(s.AttemptHistory) == maxAttemptHistory {
		// Keep the first attempts and reserve the last slot for the latest,
		// so an eventual accepted attempt is retained even after truncation.
		s.AttemptHistory[maxAttemptHistory-1] = attempt
		s.AttemptHistoryTruncated++
		return
	}
	s.AttemptHistory = append(s.AttemptHistory, attempt)
}

func (a *HealingAttempt) recordRun(verified RunResult, expectedTests int, contextErr error) {
	var status runner.ReceiptStatus
	if verified.Attempt != nil {
		status = verified.Attempt.Status
		if verified.Attempt.Executed {
			a.Receipt = verified.Attempt.ReceiptPath
		}
	}
	switch {
	case status == runner.StatusTimedOut:
		a.Disposition, a.Reason = "timed_out", "verification_timed_out"
	case status == runner.StatusCanceled:
		a.Disposition, a.Reason = "canceled", "verification_canceled"
	case verified.Passed && verified.ExecutedTests == expectedTests:
		a.Disposition, a.Reason = "passed", "verification_passed"
	case status == "" && contextErr != nil:
		a.interrupted(contextErr, "verification")
	case status == runner.StatusError || (status == "" && verified.ExecutedTests == 0):
		a.Disposition, a.Reason = "verification_error", "verification_incomplete"
	case healing.Classify(verified.Failure, "") == "assertion_failed":
		a.Disposition, a.Reason = "failed", "assertion_failed"
	case verified.ExecutedTests != expectedTests:
		a.Disposition, a.Reason = "failed", "test_count_mismatch"
	default:
		a.Disposition, a.Reason = "failed", "verification_failed"
	}
}

func (a *HealingAttempt) interrupted(err error, stage string) {
	if errors.Is(err, context.DeadlineExceeded) {
		a.Disposition, a.Reason = "timed_out", stage+"_timed_out"
	} else {
		a.Disposition, a.Reason = "canceled", stage+"_canceled"
	}
}
