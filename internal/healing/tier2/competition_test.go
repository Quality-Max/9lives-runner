package tier2

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/healing"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

type checkProvider func(context.Context, string) (string, error)

func (checkProvider) Name() string { return "fixture" }
func (p checkProvider) Complete(ctx context.Context, prompt, _ string) (string, error) {
	return p(ctx, prompt)
}

func TestCompetitionReportsBoundedInterruptionAndUnavailableProposals(t *testing.T) {
	const original = "test('save', async ({page}) => {\n  await page.locator('#missing').click();\n  await expect(page.locator('#status')).toHaveText('saved');\n});\n"
	const failure = "TimeoutError: locator.click: Timeout 30000ms exceeded.\nCall log:\n  - waiting for locator('#missing')"
	first := strings.Replace(original, "#missing", "#save-a", 1)
	second := strings.Replace(original, "#missing", "#save-b", 1)
	for _, tc := range []struct {
		name, outcome, disposition string
		calls, runs                int
	}{
		{"unavailable", "provider_unavailable", "", 0, 0},
		{"unknown_first", "first_identity_unavailable", "", 0, 0},
		{"same_literal", "proposal_ineligible", "rejected", 1, 0},
		{"changed_assertion", "proposal_ineligible", "rejected", 1, 0},
		{"no_fallback", "provider_error", "provider_error", 1, 0},
		{"provider_timeout", "timed_out", "timed_out", 1, 0},
		{"provider_cancel", "canceled", "canceled", 1, 0},
		{"run_cancel", "canceled", "canceled", 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			spec := filepath.Join(t.TempDir(), "save.spec.ts")
			if err := os.WriteFile(spec, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}
			calls, runs := 0, 0
			var provider Provider
			if tc.name != "unavailable" {
				provider = checkProvider(func(ctx context.Context, prompt string) (string, error) {
					calls++
					if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > competitionTimeout ||
						!strings.Contains(prompt, original) || !strings.Contains(prompt, "#save-a") {
						t.Fatal("competition provider lacks its smaller budget or original input")
					}
					candidate := second
					switch tc.name {
					case "same_literal":
						candidate = first
					case "changed_assertion":
						candidate = strings.Replace(second, "toHaveText('saved')", "toBeVisible()", 1)
					case "no_fallback":
						return "", errors.New("primary failed")
					case "provider_timeout":
						return "", context.DeadlineExceeded
					case "provider_cancel":
						cancel()
						return "", ctx.Err()
					}
					return "```typescript\n" + candidate + "```", nil
				})
			}
			if tc.name == "no_fallback" {
				provider = fallbackProvider{primary: provider, fallback: checkProvider(func(context.Context, string) (string, error) {
					t.Fatal("competition exceeded its one provider call budget")
					return "", nil
				})}
			}
			result, err := Heal(ctx, SessionOptions{
				Spec: spec, Framework: "playwright", Provider: provider, CheckCompetition: true, Apply: true,
				Run: func(context.Context, string, string) RunResult {
					return RunResult{Failure: failure, ExecutedTests: 1}
				},
				RunCandidate: func(_ context.Context, path, label string, action healing.ActionLocation) RunResult {
					data, err := os.ReadFile(path)
					if err != nil || action.Method != "click" {
						t.Fatalf("invalid candidate action: %v, %v", err, action)
					}
					if label == "competition" {
						runs++
						if string(data) != second {
							t.Fatal("competition did not preserve the source and assertion")
						}
						cancel()
						return RunResult{Attempt: &runner.Receipt{Executed: true, Status: runner.StatusCanceled, ReceiptPath: "other"}}
					}
					if string(data) != first {
						t.Fatal("first candidate did not preserve the assertion")
					}
					receipt := &runner.Receipt{RunID: "first", JobID: "job", AttemptID: "first/1", ReceiptPath: "first", Executed: true, Validated: true, Status: runner.StatusPassed}
					review := &healing.TargetReview{Version: 1, RunID: receipt.RunID, JobID: receipt.JobID, AttemptID: receipt.AttemptID, Receipt: receipt.ReceiptPath, Action: action, Status: "observed",
						Target: &healing.ObservedTarget{Role: "button", Key: &healing.TargetKey{Attribute: "id", Value: "save-a", Scope: "main_document"}}}
					if tc.name == "unknown_first" {
						review.Target.Key.Scope = "local_root"
					}
					return RunResult{Passed: true, ExecutedTests: 1, Receipt: receipt.ReceiptPath, Attempt: receipt, Review: review}
				},
			}, func(_, _, _ string) (string, bool) { return first, true })
			state := "inconclusive"
			if tc.outcome == "canceled" {
				state = "canceled"
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("missing cancellation error: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			check := result.Competition
			if result.State != state || result.Applied || check == nil || check.Outcome != tc.outcome || !result.Verified.Passed ||
				calls != tc.calls || runs != tc.runs || check.ProviderCalls != calls || check.CandidateRuns != runs || result.ProviderCalls != calls {
				t.Fatalf("unexpected result %+v, competition %+v", result, check)
			}
			if tc.disposition != "" && (check.Alternative == nil || check.Alternative.Disposition != tc.disposition) {
				t.Fatalf("unexpected alternative: %+v", check.Alternative)
			}
			current, err := os.ReadFile(spec)
			if err != nil || string(current) != original || result.SavedPath != "" {
				t.Fatal("competition changed the original or saved a candidate")
			}
		})
	}
}
