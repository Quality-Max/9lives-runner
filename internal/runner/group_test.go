package runner

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// groupFixtureAdapter plans each directory as a project with its own config.
type groupFixtureAdapter struct{ isolationFixtureAdapter }

func (groupFixtureAdapter) Supports(path string) bool { return filepath.Ext(path) == ".fake" }
func (groupFixtureAdapter) Plan(path, input string, index int) (Job, error) {
	return Job{ID: "job-" + string(rune('0'+index)), Input: input, Spec: path, WorkDir: filepath.Dir(path), Adapter: "playwright",
		Command: []string{"playwright", "test", "/^" + path + "$/", "--reporter=json"}, DependsOn: []string{}}, nil
}
func (groupFixtureAdapter) SelectLine(job Job, line int) (Job, error) {
	job.Command = slices.Clone(job.Command)
	job.Command[2] += ":7"
	return job, nil
}
func (groupFixtureAdapter) GroupLocation(job Job) string { return job.WorkDir }
func (groupFixtureAdapter) ValidateGroup([]byte, Job) (Validation, error) {
	return Validation{}, nil
}

func TestGroupPlanKeepsRequestsAndCountsConfigsAsJobs(t *testing.T) {
	root := t.TempDir()
	path := func(name string) string { return filepath.Join(root, name) }
	for _, name := range []string{"one/a.fake", "one/b.fake", "two/c.fake"} {
		if err := os.MkdirAll(filepath.Dir(path(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path(name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	opts := PlanOptions{Adapters: []Adapter{groupFixtureAdapter{}}, Group: GroupConfig, Projects: []string{"desktop"}, Timeout: 20 * time.Minute, MaxJobs: 1}
	plan, err := BuildPlan([]string{path("one/a.fake") + ":7", path("one/b.fake") + ":7", path("one/b.fake"), path("two/c.fake")}, opts)
	if err != nil || len(plan.Jobs) != 1 || len(plan.Skipped) != 1 || plan.Skipped[0].Input != path("two/c.fake") {
		t.Fatalf("err=%v jobs=%d skipped=%+v", err, len(plan.Jobs), plan.Skipped)
	}
	job := plan.Jobs[0]
	want := []string{"playwright", "test", "/^" + path("one/a.fake") + "$/:7", "/^" + path("one/b.fake") + "$/", "--reporter=json", "--project=desktop"}
	if !slices.Equal(job.Command, want) {
		t.Fatalf("command=%q", job.Command)
	}
	if len(job.Specs) != 2 || !slices.Equal(job.Specs[0].Lines, []int{7}) || job.Specs[1].Lines != nil || !job.TestFiltered || job.GroupTimeout() != 20*time.Minute || job.Spec != path("one") {
		t.Fatalf("job=%+v", job)
	}
	opts.Adapters = []Adapter{fakeAdapter{}}
	if _, err := BuildPlan([]string{path("one/a.fake")}, opts); err == nil {
		t.Fatal("an adapter that cannot attribute grouped evidence was grouped")
	}
}

func TestGroupedReceiptIsHeldToEverySpec(t *testing.T) {
	job := Job{Specs: []PlannedSpec{{Spec: "a"}, {Spec: "b"}}}
	passed, failed, missing := SpecOutcome{Spec: "a", Status: StatusPassed, ExecutedTests: 1}, SpecOutcome{Spec: "b", Status: StatusFailed, ExecutedTests: 1, FailureCount: 1}, SpecOutcome{Spec: "b", Status: StatusError}

	for name, specs := range map[string][]SpecOutcome{
		"absent":    {passed},
		"twice":     {passed, passed, failed},
		"foreign":   {passed, failed, {Spec: "c", Status: StatusPassed}},
		"no status": {passed, {Spec: "b", ExecutedTests: 1, FailureCount: 1}},
		"counts":    {passed, {Spec: "b", Status: StatusPassed, ExecutedTests: 1}},
	} {
		if validateSpecOutcomes(job, Validation{ExecutedTests: 2, FailureCount: 1, Specs: specs}) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := validateSpecOutcomes(job, Validation{ExecutedTests: 2, FailureCount: 1, Specs: []SpecOutcome{passed, failed}}); err != nil {
		t.Fatal(err)
	}

	receipt := Receipt{Status: StatusPassed, Executed: true, Validated: true, ExecutedTests: 1, Specs: []SpecOutcome{passed, missing}}
	settleSpecs(&receipt)
	if receipt.Status != StatusError || failureStop(receipt) != StopInvalidEvidence {
		t.Fatalf("status=%s", receipt.Status)
	}
	// A failure in one spec does not make the run's evidence complete.
	receipt = Receipt{Status: StatusFailed, Validated: true, ExecutedTests: 1, FailureCount: 1, Specs: []SpecOutcome{{Spec: "a", Status: StatusFailed}, missing}}
	summary := RunSummary{PlannedJobs: 1, Receipts: []Receipt{receipt}}
	if outcome := classifyRun(summary, false); outcome != OutcomeIncomplete {
		t.Fatalf("outcome=%s", outcome)
	}
	summary.Receipts[0].Specs = []SpecOutcome{passed, failed}
	if outcome := classifyRun(summary, false); outcome != OutcomeFailed {
		t.Fatalf("outcome=%s", outcome)
	}
	// Nor does it stand for tests of its own spec that never ran.
	for _, partly := range []SpecOutcome{{Spec: "b", Status: StatusFailed, Incomplete: true}, {Spec: "b", Status: StatusFailed, SkippedTests: 1, NotRunTests: 1}} {
		summary.Receipts[0].Specs = []SpecOutcome{passed, partly}
		if outcome := classifyRun(summary, false); outcome != OutcomeIncomplete {
			t.Fatalf("%+v: outcome=%s", partly, outcome)
		}
	}
	// An error no spec explains takes back the passes.
	receipt = Receipt{Status: StatusError, Error: "exited 1", Validated: true, Specs: []SpecOutcome{passed}}
	settleSpecs(&receipt)
	if receipt.Specs[0].Status != StatusError || passed.Status != StatusPassed {
		t.Fatalf("specs=%+v", receipt.Specs)
	}
}
