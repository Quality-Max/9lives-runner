package tier2

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

func TestHealingHistoryKeepsAcceptedAttemptWhenTruncated(t *testing.T) {
	const privateResponse = "synthetic-private-provider-response"
	const privateLocator = "#synthetic-private-locator"
	const originalFailure = "waiting for locator('#old')"
	source := "test('x', async ({ page }) => {\n  await page.locator('#old').click();\n});\n"
	spec := filepath.Join(t.TempDir(), "repair.spec.ts")
	if err := os.WriteFile(spec, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	provider := &fakeProvider{responses: make([]string, 0, 35)}
	for range 34 {
		provider.responses = append(provider.responses, privateResponse)
	}
	provider.responses = append(provider.responses, "```ts\n"+strings.Replace(source, "#old", privateLocator, 1)+"```")
	runs := 0
	result, err := Heal(context.Background(), SessionOptions{Spec: spec, Framework: "playwright", Provider: provider, MaxProposals: 36, Run: func(_ context.Context, _, label string) RunResult {
		runs++
		if label == "original" {
			return RunResult{ExecutedTests: 1, Failure: originalFailure, Snapshot: "synthetic-private-snapshot"}
		}
		return RunResult{Passed: true, ExecutedTests: 1}
	}}, func(string, string, string) (string, bool) { return "", false })
	if err != nil || result.State != "verified" || result.Reason != "" || runs != 2 || provider.calls != 35 {
		t.Fatalf("state=%s reason=%s runs=%d provider calls=%d err=%v", result.State, result.Reason, runs, provider.calls, err)
	}
	history := result.AttemptHistory
	if len(history) != 32 || result.AttemptHistoryTruncated != 3 || result.AcceptedAttempt != "tier2-35" {
		t.Fatalf("length=%d omitted=%d accepted=%q", len(history), result.AttemptHistoryTruncated, result.AcceptedAttempt)
	}
	if history[0].ID != "tier2-1" || history[30].ID != "tier2-31" || history[31].ID != result.AcceptedAttempt || history[31].Disposition != "passed" || history[31].Locator == nil || !history[31].Locator.Redacted {
		t.Fatalf("unexpected retention or locator metadata: %+v", history)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{privateResponse, privateLocator, "synthetic-private-snapshot"} {
		if strings.Contains(string(encoded), private) {
			t.Fatal("session exposed private proposal or page content")
		}
	}
}

func TestHealingHistoryRecordsAnAttemptedUnsupportedAction(t *testing.T) {
	const source = "test('x', async ({ page }) => {\n  await page.locator('#old').scrollIntoViewIfNeeded();\n});\n"
	spec := filepath.Join(t.TempDir(), "repair.spec.ts")
	if err := os.WriteFile(spec, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	provider := &fakeProvider{}
	result, err := Heal(context.Background(), SessionOptions{Spec: spec, Framework: "playwright", Provider: provider, Run: func(_ context.Context, _, label string) RunResult {
		if label != "original" {
			t.Fatalf("unexpected verification %q", label)
		}
		return RunResult{ExecutedTests: 1, Failure: "waiting for locator('#old')"}
	}}, func(string, string, string) (string, bool) { return strings.Replace(source, "#old", "#new", 1), true })
	if err != nil || provider.calls != 0 || result.Tier1 != nil || len(result.AttemptHistory) != 1 {
		t.Fatalf("result=%+v calls=%d err=%v", result, provider.calls, err)
	}
	want := HealingAttempt{ID: "tier1", Origin: "offline", Disposition: "rejected", Reason: "unsupported_locator_action"}
	if result.AttemptHistory[0] != want {
		t.Fatalf("attempt=%+v want=%+v", result.AttemptHistory[0], want)
	}
}

func TestHealingHistoryDistinguishesVerificationInterruptions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  runner.ReceiptStatus
		started bool
		cancel  bool
		reason  string
	}{
		{"deadline", runner.StatusTimedOut, true, false, "verification_timed_out"},
		{"cancellation in flight", runner.StatusCanceled, true, true, "verification_canceled"},
		{"cancellation before worker start", runner.StatusCanceled, false, true, "verification_canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const source = "test('x', async ({ page }) => {\n  await page.locator('#old').click();\n});\n"
			spec := filepath.Join(t.TempDir(), "repair.spec.ts")
			if err := os.WriteFile(spec, []byte(source), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			provider := &fakeProvider{responses: []string{"```ts\n" + strings.Replace(source, "#old", "#new", 1) + "```"}}
			result, err := Heal(ctx, SessionOptions{Spec: spec, Framework: "playwright", Provider: provider, MaxProposals: 2, Run: func(_ context.Context, _, label string) RunResult {
				if label == "original" {
					return RunResult{ExecutedTests: 1, Failure: "waiting for locator('#old')"}
				}
				if tc.cancel {
					cancel()
				}
				return RunResult{Attempt: &runner.Receipt{Status: tc.status, Executed: tc.started, ReceiptPath: "terminal.json"}}
			}}, func(string, string, string) (string, bool) { return "", false })
			if (tc.cancel && !errors.Is(err, context.Canceled)) || (!tc.cancel && err != nil) || provider.calls != 1 || result.AcceptedAttempt != "" || result.SavedPath != "" || len(result.AttemptHistory) != 1 {
				t.Fatalf("result=%+v calls=%d err=%v", result, provider.calls, err)
			}
			attempt := result.AttemptHistory[0]
			if attempt.Disposition != string(tc.status) || attempt.Reason != tc.reason || (tc.started && attempt.Receipt != "terminal.json") || (!tc.started && attempt.Receipt != "") {
				t.Fatalf("attempt=%+v", attempt)
			}
		})
	}
}
