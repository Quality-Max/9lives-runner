package tier2

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/healing"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

const competitionTimeout = 30 * time.Second

type Competition struct {
	FirstAttempt  string          `json:"firstAttempt"`
	FirstLocator  string          `json:"firstLocator,omitempty"`
	OtherLocator  string          `json:"otherLocator,omitempty"`
	Alternative   *HealingAttempt `json:"alternative,omitempty"`
	ProviderCalls int             `json:"providerCalls"`
	CandidateRuns int             `json:"candidateRuns"`
	Outcome       string          `json:"outcome"`
}

func checkCompetition(ctx context.Context, opts SessionOptions, original, originalSelector, first string, verified RunResult, result Session) (Session, error) {
	report := &Competition{FirstAttempt: result.AcceptedAttempt, Outcome: "not_attempted"}
	result.Competition = report
	result.AcceptedAttempt = ""
	result.Verified = &verified
	result.CandidateHash = hash([]byte(first))
	result.State = "inconclusive"
	result.Reason = "competition requires human review"
	if err := ctx.Err(); err != nil {
		return competitionInterrupted(ctx, err, result)
	}
	firstLiteral := healing.ReplacementLiteral(original, first, originalSelector, opts.Framework)
	report.FirstLocator = reviewLiteral(firstLiteral)
	firstKey := competitionKey(verified)
	if firstLiteral == "" || firstKey == nil {
		report.Outcome = "first_identity_unavailable"
		return result, nil
	}
	if opts.Provider == nil {
		report.Outcome = "provider_unavailable"
		return result, nil
	}
	if len(original) > maxTier2SourceBytes {
		report.Outcome = "source_limit"
		return result, nil
	}
	prompt := PromptWithContext(opts.Framework, original, result.Original.Failure, result.Original.Snapshot, nil)
	prompt += fmt.Sprintf("\n\nCompetition check: a repair already passed with locator argument %q. Propose at most one alternative for a different control, by replacing only the same locator argument in the original file. If no such proposal is supported, abstain.", firstLiteral)
	if len(prompt) > maxTier2PromptBytes {
		report.Outcome = "prompt_limit"
		return result, nil
	}
	checkCtx, cancel := context.WithTimeout(ctx, competitionTimeout)
	defer cancel()
	if err := checkCtx.Err(); err != nil {
		return competitionInterrupted(ctx, err, result)
	}
	entry := HealingAttempt{ID: "competition", Origin: "provider"}
	report.Alternative = &entry
	report.ProviderCalls++
	result.ProviderCalls++
	provider := opts.Provider
	// Normal healing can fall back from a CLI to an API. This check budgets
	// one provider invocation, including when the primary fails.
	if fallback, ok := provider.(fallbackProvider); ok {
		provider = fallback.primary
	}
	response, err := provider.Complete(checkCtx, prompt, opts.Model)
	if checkCtx.Err() != nil {
		err = checkCtx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		entry.interrupted(err, "provider")
		return competitionInterrupted(ctx, err, result)
	}
	if err != nil {
		entry.Disposition, entry.Reason = "provider_error", "provider_call_failed"
		report.Outcome = "provider_error"
		return result, nil
	}
	candidate, err := ParseCandidate(response, original)
	if err != nil {
		entry.Disposition, entry.Reason = "rejected", "malformed_or_missing_proposal"
		report.Outcome = "proposal_unavailable"
		return result, nil
	}
	candidate = preserveNewlines(original, candidate)
	literal := healing.ReplacementLiteral(original, candidate, originalSelector, opts.Framework)
	if literal == "" || literal == firstLiteral {
		entry.Disposition, entry.Reason = "rejected", "unchanged_or_outside_locator_literal"
		report.Outcome = "proposal_ineligible"
		return result, nil
	}
	report.OtherLocator = reviewLiteral(literal)
	action := healing.PlaywrightRepairAction(original, candidate, originalSelector)
	if err := checkCtx.Err(); err != nil {
		entry.interrupted(err, "before_verification")
		return competitionInterrupted(ctx, err, result)
	}
	run := verify(checkCtx, opts, candidate, entry.ID, action)
	if run.Attempt != nil && run.Attempt.Executed {
		report.CandidateRuns++
	}
	entry.Target = run.Review
	entry.recordRun(run, result.Original.ExecutedTests, checkCtx.Err())
	if err := checkCtx.Err(); err != nil {
		entry.interrupted(err, "verification")
		return competitionInterrupted(ctx, err, result)
	}
	if entry.Disposition != "passed" {
		report.Outcome = entry.Disposition
		return result, nil
	}
	otherKey := competitionKey(run)
	switch {
	case otherKey == nil || firstKey.Attribute != otherKey.Attribute || verified.Review.RunID == run.Review.RunID:
		report.Outcome = "alternative_identity_unavailable"
	case firstKey.Value == otherKey.Value:
		report.Outcome = "equivalent_target"
	default:
		report.Outcome = "distinct_passing_targets"
		result.State = "ambiguous"
		result.Reason = "two distinct targets passed the same spec and assertions"
	}
	return result, nil
}

func competitionInterrupted(ctx context.Context, err error, result Session) (Session, error) {
	result.Competition.Outcome = "canceled"
	if errors.Is(err, context.DeadlineExceeded) {
		result.Competition.Outcome = "timed_out"
	}
	if ctx.Err() != nil {
		result.State = "canceled"
		return result, ctx.Err()
	}
	return result, nil
}

func reviewLiteral(literal string) string {
	return truncate(runner.RedactText(runner.StripTerminalEscapes(literal)), 240)
}

// The opt-in fixture contract supplies cross-run page and key stability.
// Reject frame-local keys, ancestor-only semantics, and unbound evidence.
func competitionKey(run RunResult) *healing.TargetKey {
	review, attempt := run.Review, run.Attempt
	if review == nil || attempt == nil || !attempt.Executed || !attempt.Validated || attempt.Status != runner.StatusPassed ||
		review.Version != 1 || review.Status != "observed" || review.Target == nil || review.Target.SemanticAncestor || review.Target.Role == "" ||
		review.Action.Method != "click" || review.Receipt == "" || review.Receipt != run.Receipt || review.Receipt != attempt.ReceiptPath ||
		review.RunID == "" || review.RunID != attempt.RunID || review.JobID == "" || review.JobID != attempt.JobID ||
		review.AttemptID == "" || review.AttemptID != attempt.AttemptID {
		return nil
	}
	key := review.Target.Key
	if key == nil || key.Scope != "main_document" || key.Value == "" || (key.Attribute != "id" && key.Attribute != "data-testid") {
		return nil
	}
	return key
}
