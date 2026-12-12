package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunOutcomeSeparatesProvenFailureFromIncompleteRun(t *testing.T) {
	for _, test := range []struct {
		name    string
		modes   []string
		skipped bool
		cancel  bool
		want    RunOutcome
	}{
		{name: "all passed", modes: []string{"success", "success"}, want: OutcomePassed},
		{name: "test failure", modes: []string{"success", "test-failure"}, want: OutcomeFailed},
		{name: "failure and infrastructure error", modes: []string{"test-failure", "infrastructure"}, want: OutcomeIncomplete},
		{name: "nonzero exit without a reported failure", modes: []string{"infra-json"}, want: OutcomeIncomplete},
		{name: "missing evidence", modes: []string{"missing-artifact"}, want: OutcomeIncomplete},
		{name: "skipped input", modes: []string{"success"}, skipped: true, want: OutcomeIncomplete},
		{name: "canceled", modes: []string{"sleep"}, cancel: true, want: OutcomeIncomplete},
	} {
		t.Run(test.name, func(t *testing.T) {
			plan := Plan{Version: PlanVersion, RunID: "run-outcome", Skipped: []Skipped{}}
			for index, mode := range test.modes {
				plan.Jobs = append(plan.Jobs, fakeJob(filepath.Base(t.Name())+"-"+string(rune('a'+index)), mode, 5000))
			}
			if test.skipped {
				plan.Skipped = append(plan.Skipped, Skipped{Input: "missing.spec.ts", Reason: "no adapter"})
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if test.cancel {
				go func() { time.Sleep(40 * time.Millisecond); cancel() }()
			}
			root := t.TempDir()
			summary, _ := Execute(ctx, plan, ExecuteOptions{Workers: 2, Timeout: 5 * time.Second, MaxAttempts: 1, ReceiptDir: root, Adapters: []Adapter{fakeAdapter{}}})
			if summary.Version != RunSummaryVersion || summary.Outcome != test.want || summary.PlannedJobs != len(test.modes) || (summary.SkippedInputs == 1) != test.skipped {
				t.Fatalf("outcome %q version %d planned %d skipped %d, want %q", summary.Outcome, summary.Version, summary.PlannedJobs, summary.SkippedInputs, test.want)
			}
			if summary.Complete != (test.want == OutcomePassed) {
				t.Fatalf("complete=%v disagrees with outcome %q", summary.Complete, summary.Outcome)
			}
			persisted, err := LoadResult(root, plan.RunID)
			if err != nil || persisted.Outcome != summary.Outcome || persisted.Version != RunSummaryVersion {
				t.Fatalf("persisted result %q/%d: %v", persisted.Outcome, persisted.Version, err)
			}
			status, err := LoadStatus(root, plan.RunID)
			if err != nil || status.Version != RunStatusVersion || status.Result == nil || status.Result.Outcome != summary.Outcome {
				t.Fatalf("status %+v: %v", status, err)
			}
		})
	}
}

func TestRunOutcomeRequiresValidatedReceiptForEveryPlannedJob(t *testing.T) {
	failed := Receipt{Status: StatusFailed, Validated: true, FailureCount: 1}
	for _, test := range []struct {
		name    string
		summary RunSummary
	}{
		{"no planned jobs", RunSummary{}},
		{"missing receipt", RunSummary{PlannedJobs: 2, Receipts: []Receipt{failed}}},
		{"unvalidated failure", RunSummary{PlannedJobs: 1, Receipts: []Receipt{{Status: StatusFailed}}}},
		{"unvalidated pass", RunSummary{PlannedJobs: 1, Receipts: []Receipt{{Status: StatusPassed}}}},
		{"timed out", RunSummary{PlannedJobs: 2, Receipts: []Receipt{failed, {Status: StatusTimedOut}}}},
		{"goal did not complete", RunSummary{PlannedJobs: 1, Receipts: []Receipt{{Status: StatusFailed, Validated: true, GoalFailed: true}}}},
		{"assertion failed after an incomplete goal", RunSummary{PlannedJobs: 1, Receipts: []Receipt{{Status: StatusFailed, Validated: true, FailureCount: 1, GoalFailed: true}}}},
	} {
		if got := classifyRun(test.summary, false); got != OutcomeIncomplete {
			t.Errorf("%s: %q, want incomplete", test.name, got)
		}
	}
	if got := classifyRun(RunSummary{PlannedJobs: 1, Receipts: []Receipt{failed}}, true); got != OutcomeIncomplete {
		t.Errorf("interrupted run classified %q", got)
	}
	// One failed goal in a file does not hide an assertion failure in another
	// test of that file: the second failure was proved without the goal.
	beside := Receipt{Status: StatusFailed, Validated: true, FailureCount: 2, GoalFailed: true, NonGoalFailureCount: 1}
	if got := classifyRun(RunSummary{PlannedJobs: 1, Receipts: []Receipt{beside}}, false); got != OutcomeFailed {
		t.Errorf("assertion failure beside a failed goal classified %q, want failed", got)
	}
	beside.FailureCount = 1 // The test that caught the goal error passed.
	if got := classifyRun(RunSummary{PlannedJobs: 1, Receipts: []Receipt{beside}}, false); got != OutcomeFailed {
		t.Errorf("assertion failure beside a caught goal error classified %q, want failed", got)
	}
}

func TestInvalidGoalAttributionCountsCannotValidate(t *testing.T) {
	for _, count := range []int{-1, 2} {
		if err := validateValidation(Validation{ExecutedTests: 2, FailureCount: 1, NonGoalFailureCount: count}); err == nil {
			t.Fatalf("accepted non-goal failure count %d outside failure count", count)
		}
	}
}

func TestRunOutcomeWithAuthoredPartialPass(t *testing.T) {
	partial := Receipt{Status: StatusPartial, Validated: true, ExecutedTests: 1, PartialTests: 1}
	failed := Receipt{Status: StatusFailed, Validated: true, ExecutedTests: 1, FailureCount: 1}
	for _, test := range []struct {
		name     string
		receipts []Receipt
		want     RunOutcome
	}{
		{"partial", []Receipt{partial}, OutcomeIncomplete},
		{"partial then failure", []Receipt{partial, failed}, OutcomeFailed},
		{"failure then partial", []Receipt{failed, partial}, OutcomeFailed},
		{"partial and timed out", []Receipt{partial, {Status: StatusTimedOut}}, OutcomeIncomplete},
	} {
		t.Run(test.name, func(t *testing.T) {
			summary := RunSummary{PlannedJobs: len(test.receipts), Receipts: test.receipts}
			if got := classifyRun(summary, false); got != test.want {
				t.Fatalf("outcome = %q, want %q", got, test.want)
			}
		})
	}
}

func TestExecuteReportsSetupProblemsAsSetupErrors(t *testing.T) {
	plan := Plan{Version: PlanVersion, RunID: "run-setup", Jobs: []Job{fakeJob("a", "success", 100), fakeJob("b", "success", 100)}, Skipped: []Skipped{}, Limits: Limits{MaxJobs: 1}}
	_, err := Execute(context.Background(), plan, ExecuteOptions{Workers: 1, Timeout: time.Second, MaxAttempts: 1, ReceiptDir: t.TempDir(), Adapters: []Adapter{fakeAdapter{}}})
	var setup SetupError
	if !errors.As(err, &setup) {
		t.Fatalf("job budget overflow is not a setup error: %v", err)
	}
	record := AgentProvenance{}
	_, err = Execute(context.Background(), plan, ExecuteOptions{AgentProvenance: &record, Workers: 1, Timeout: time.Second, MaxAttempts: 1, ReceiptDir: t.TempDir(), Adapters: []Adapter{fakeAdapter{}}})
	if !errors.As(err, &setup) {
		t.Fatalf("invalid provenance is not a setup error: %v", err)
	}
	// An unwritable receipt directory is operational, not a usage error.
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = Execute(context.Background(), Plan{Version: PlanVersion, RunID: "run-blocked", Jobs: []Job{fakeJob("a", "success", 100)}, Skipped: []Skipped{}}, ExecuteOptions{Workers: 1, Timeout: time.Second, MaxAttempts: 1, ReceiptDir: blocked, Adapters: []Adapter{fakeAdapter{}}})
	if err == nil || errors.As(err, &setup) {
		t.Fatalf("unwritable receipt directory reported as %v", err)
	}
}

// A result.json written by CLI 0.1.1 has no version, outcome or counts.
func TestLoadResultUpgradesUnversionedResult(t *testing.T) {
	root := t.TempDir()
	runID := "run-legacy"
	directory := filepath.Join(root, runID)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	plan := Plan{Version: 1, RunID: runID, Jobs: []Job{{ID: "job-001"}, {ID: "job-002"}}, Skipped: []Skipped{}}
	legacy := map[string]any{"runId": runID, "complete": false, "passed": 1, "failed": 1, "receipts": []Receipt{
		{JobID: "job-001", Status: StatusPassed, Validated: true}, {JobID: "job-002", Status: StatusFailed, Validated: true, FailureCount: 1},
	}}
	for name, value := range map[string]any{"plan.json": plan, "result.json": legacy} {
		raw, _ := json.Marshal(value)
		if err := os.WriteFile(filepath.Join(directory, name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := LoadResult(root, runID)
	if err != nil || result.Version != RunSummaryVersion || result.Outcome != OutcomeFailed || result.PlannedJobs != 2 {
		t.Fatalf("upgraded result %+v: %v", result, err)
	}
	status, err := LoadStatus(root, runID)
	if err != nil || status.Result == nil || status.Result.Outcome != OutcomeFailed {
		t.Fatalf("upgraded status %+v: %v", status, err)
	}
}

// LoadPlan and LoadEvents read what a run saved. A run that does not exist
// has no plan; one without an events file has no events; a line that is not
// an event is an error and never a shorter list.
func TestLoadPlanAndEvents(t *testing.T) {
	root := t.TempDir()
	runID := "run-saved"
	directory := filepath.Join(root, runID)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"../run-saved", "saved", ""} {
		if _, err := LoadPlan(root, id); err == nil {
			t.Errorf("LoadPlan accepted the run ID %q", id)
		}
		if _, err := LoadEvents(root, id); err == nil {
			t.Errorf("LoadEvents accepted the run ID %q", id)
		}
	}
	if _, err := LoadPlan(root, runID); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("a run without a plan: %v", err)
	}
	if events, err := LoadEvents(root, runID); err != nil || events == nil || len(events) != 0 {
		t.Fatalf("a run without an events file has no events: %v %v", events, err)
	}
	raw, _ := json.Marshal(Plan{Version: PlanVersion, RunID: runID, Jobs: []Job{{ID: "job-001", Spec: "a.spec.ts"}}})
	if err := os.WriteFile(filepath.Join(directory, "plan.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	lines := `{"version":1,"sequence":1,"runId":"run-saved","type":"run_started","timestamp":"2026-12-07T10:00:00Z"}` + "\n" +
		`{"version":1,"sequence":2,"runId":"run-saved","jobId":"job-001","attemptId":"job-001-attempt-001","type":"attempt_started","timestamp":"2026-12-07T10:00:01Z"}` + "\n"
	if err := os.WriteFile(filepath.Join(directory, "events.jsonl"), []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := LoadPlan(root, runID)
	if err != nil || len(plan.Jobs) != 1 || plan.Jobs[0].Spec != "a.spec.ts" {
		t.Fatalf("plan %+v: %v", plan, err)
	}
	events, err := LoadEvents(root, runID)
	if err != nil || len(events) != 2 || events[1].Type != "attempt_started" || events[1].JobID != "job-001" {
		t.Fatalf("events %+v: %v", events, err)
	}
	if err := os.WriteFile(filepath.Join(directory, "events.jsonl"), []byte(lines+"{not an event\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if events, err := LoadEvents(root, runID); err == nil {
		t.Fatalf("a malformed line must be an error, got %d events", len(events))
	}
	for _, bad := range []string{
		"null", "{}",
		strings.Replace(strings.TrimSpace(lines), "run-saved", "run-foreign", 1),
		strings.Replace(strings.TrimSpace(lines), `"sequence":2`, `"sequence":1`, 1),
		strings.Replace(strings.TrimSpace(lines), "job-001-attempt-001", "job-002-attempt-001", 1),
	} {
		if err := os.WriteFile(filepath.Join(directory, "events.jsonl"), []byte(bad+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if events, err := LoadEvents(root, runID); err == nil || len(events) != 0 {
			t.Fatal("invalid progress was treated as a saved event")
		}
	}
}

// A job --changed-since chose whose own run found no test selected in the
// spec is not selected: it neither fails nor blocks the run, is never
// retried, and leaves no failure summary. Without --changed-since the same
// evidence stays an error (#385).
func TestChangedJobWithoutSelectedTestsIsNotSelected(t *testing.T) {
	for _, test := range []struct {
		name       string
		modes      []string
		changed    bool
		allowEmpty bool
		selection  string
		want       RunOutcome
		exitWant   ReceiptStatus
	}{
		{name: "beside a pass", modes: []string{"success", "no-tests"}, changed: true, want: OutcomePassed, exitWant: StatusNotSelected},
		{name: "beside a failure", modes: []string{"test-failure", "no-tests"}, changed: true, want: OutcomeFailed, exitWant: StatusNotSelected},
		{name: "alone", modes: []string{"no-tests"}, changed: true, want: OutcomeIncomplete, exitWant: StatusNotSelected},
		{name: "alone, allow empty", modes: []string{"no-tests"}, changed: true, allowEmpty: true, want: OutcomeEmpty, exitWant: StatusNotSelected},
		{name: "explicit spec", modes: []string{"success", "no-tests"}, want: OutcomeIncomplete, exitWant: StatusError},
		{name: "title filter", modes: []string{"success", "no-tests"}, changed: true, selection: "--grep nothing", want: OutcomeIncomplete, exitWant: StatusError},
	} {
		t.Run(test.name, func(t *testing.T) {
			plan := Plan{Version: PlanVersion, RunID: "run-not-selected", Skipped: []Skipped{}, AllowEmpty: test.allowEmpty}
			for index, mode := range test.modes {
				job := fakeJob(string(rune('a'+index))+"-"+mode, mode, 0)
				job.Changed, job.Selection = test.changed, test.selection
				job.TestFiltered = test.selection != ""
				plan.Jobs = append(plan.Jobs, job)
			}
			root := t.TempDir()
			summary, _ := Execute(context.Background(), plan, ExecuteOptions{Workers: 2, Timeout: 5 * time.Second, MaxAttempts: 3, ReceiptDir: root, Adapters: []Adapter{fakeAdapter{}}})
			if summary.Outcome != test.want || summary.Complete != (test.want == OutcomePassed) {
				t.Fatalf("outcome %q complete %v, want %q", summary.Outcome, summary.Complete, test.want)
			}
			last := summary.Receipts[len(summary.Receipts)-1]
			if last.Status != test.exitWant || (test.exitWant == StatusNotSelected && last.Attempt != 1) {
				t.Fatalf("no-tests receipt %+v", last)
			}
			if test.exitWant == StatusNotSelected && (last.FailureSummary != nil || len(summary.NotSelected) != 1 || summary.NotSelected[0].Input != last.Spec ||
				!strings.Contains(summary.NotSelected[0].Reason, "found no tests") || summary.Errors != 0) {
				t.Fatalf("not-selected accounting: summary %+v receipt %+v", summary.NotSelected, last)
			}
			persisted, err := LoadResult(root, plan.RunID)
			if err != nil || persisted.Outcome != summary.Outcome || classifyRun(persisted, false) != summary.Outcome {
				t.Fatalf("persisted result %q: %v", persisted.Outcome, err)
			}
		})
	}
}

func TestEmptyOutcomeNeedsAllowEmptyAndNothingSkipped(t *testing.T) {
	deleted := []Skipped{{Input: "gone.spec.ts", Reason: "deleted"}}
	for _, test := range []struct {
		name    string
		summary RunSummary
		want    RunOutcome
	}{
		{"nothing planned", RunSummary{}, OutcomeIncomplete},
		{"nothing planned, allow empty", RunSummary{AllowEmpty: true}, OutcomeEmpty},
		{"only deletions, allow empty", RunSummary{AllowEmpty: true, NotSelected: deleted}, OutcomeEmpty},
		{"skipped input, allow empty", RunSummary{AllowEmpty: true, SkippedInputs: 1}, OutcomeIncomplete},
		{"missing receipt, allow empty", RunSummary{AllowEmpty: true, PlannedJobs: 1}, OutcomeIncomplete},
		{"not-selected receipt, allow empty", RunSummary{AllowEmpty: true, PlannedJobs: 1, Receipts: []Receipt{{Status: StatusNotSelected}}}, OutcomeEmpty},
	} {
		if got := classifyRun(test.summary, false); got != test.want {
			t.Errorf("%s: %q, want %q", test.name, got, test.want)
		}
		if got := classifyRun(test.summary, true); got != OutcomeIncomplete {
			t.Errorf("%s interrupted: %q, want incomplete", test.name, got)
		}
	}
}

func TestEmptySelectionCannotHideReadinessFailure(t *testing.T) {
	plan := Plan{RunID: "run-not-ready", Version: PlanVersion, AllowEmpty: true}
	called := false
	result, _ := Execute(context.Background(), plan, ExecuteOptions{ReceiptDir: t.TempDir(), BeforeJobs: func(context.Context) error {
		called = true
		return errors.New("unavailable")
	}})
	if !called || result.Outcome != OutcomeIncomplete || result.Complete {
		t.Fatalf("readiness called %v, outcome %q", called, result.Outcome)
	}
}

func TestDashboardAcceptsMixedSelection(t *testing.T) {
	root := t.TempDir()
	jobs := []Job{fakeJob("a", "success", 0), fakeJob("b", "no-tests", 0)}
	for i := range jobs {
		jobs[i].Changed = true
	}
	plan := Plan{RunID: "run-mixed", Version: PlanVersion, CreatedAt: time.Now().UTC(), Jobs: jobs}
	summary, err := Execute(context.Background(), plan, ExecuteOptions{ReceiptDir: root, Adapters: []Adapter{fakeAdapter{}}, Timeout: 5 * time.Second})
	if err != nil || summary.Outcome != OutcomePassed || summary.Passed != 1 || len(summary.NotSelected) != 1 {
		t.Fatalf("mixed run: %s %v", summary.Outcome, err)
	}
	status, _, err := LoadDashboardRun(root, plan.RunID)
	if err != nil {
		t.Fatalf("mixed result unavailable: %v", err)
	}
	if _, err := LoadDashboardIndexRun(root, plan.RunID, DashboardIndexRun{}); err != nil {
		t.Fatal(err)
	}
	status.Result.Receipts[1].Spec = "foreign.fake"
	if dashboardIdentityMatches(status) {
		t.Error("accepted a foreign not-selected spec")
	}
}
