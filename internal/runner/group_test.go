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

// savedGroup is a saved passing run of one grouped job: two requested specs,
// the setup file of a project dependency, and a spec that --changed-since
// chose and the config does not select.
func savedGroup() RunStatus {
	created := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	job := Job{ID: "job-001", Spec: "playwright.config.ts", Changed: true, Specs: []PlannedSpec{{Spec: "a"}, {Spec: "b"}, {Spec: "extra"}}}
	receipt := Receipt{RunID: "run-1", JobID: job.ID, AttemptID: "job-001-attempt-001", Spec: job.Spec, Status: StatusPassed, Executed: true, Validated: true,
		StartedAt: created, FinishedAt: created.Add(time.Second), ExecutedTests: 4, SkippedTests: 1, FlakyTests: 1,
		Specs: []SpecOutcome{
			{Spec: "a", Status: StatusPassed, ExecutedTests: 2, FlakyTests: 1},
			{Spec: "b", Status: StatusPassed, ExecutedTests: 1, SkippedTests: 1},
			{Spec: "extra", Status: StatusNotSelected},
			{Spec: "setup", Status: StatusPassed, ExecutedTests: 1, Unrequested: true},
		},
		Tests: []TestOutcome{
			{Spec: "a", Title: "one", Status: TestPassed}, {Spec: "a", Title: "two", Status: TestFlaky},
			{Spec: "b", Title: "one", Status: TestPassed}, {Spec: "b", Title: "later", Status: TestSkipped},
			{Spec: "setup", Title: "sign in", Status: TestPassed},
		}}
	return RunStatus{RunID: "run-1", Plan: &Plan{Version: PlanVersion, RunID: "run-1", CreatedAt: created, Jobs: []Job{job}},
		Result: &RunSummary{Version: RunSummaryVersion, RunID: "run-1", Outcome: OutcomePassed, Complete: true, PlannedJobs: 1, Passed: 1,
			StartedAt: created, FinishedAt: created.Add(2 * time.Second), Receipts: []Receipt{receipt}}}
}

func TestDashboardAcceptsGenuineGroupedPasses(t *testing.T) {
	for name, change := range map[string]func(*Job, *Receipt){
		"as saved":       func(*Job, *Receipt) {},
		"without a list": func(_ *Job, r *Receipt) { r.Tests = nil },
		"truncated list": func(_ *Job, r *Receipt) { r.Tests, r.TestsTruncated = r.Tests[:2], true },
		"no changed spec": func(j *Job, r *Receipt) {
			j.Changed, j.Specs, r.Specs = false, j.Specs[:2], slices.Delete(r.Specs, 2, 3)
		},
		// Not selected describes a setup file whose tests all skipped.
		"skipped setup": func(_ *Job, r *Receipt) {
			r.ExecutedTests, r.SkippedTests, r.Tests[4].Status = 3, 2, TestSkipped
			r.Specs[3] = SpecOutcome{Spec: "setup", Status: StatusNotSelected, SkippedTests: 1, Unrequested: true}
		},
		// Only requested specs must be complete; see UnaccountedSpecs.
		"unfinished setup": func(_ *Job, r *Receipt) {
			r.SkippedTests, r.Tests = 2, append(r.Tests, TestOutcome{Spec: "setup", Title: "pending", Status: TestSkipped, NotRun: true})
			r.Specs[3].Status, r.Specs[3].SkippedTests, r.Specs[3].NotRunTests, r.Specs[3].Incomplete = StatusError, 1, 1, true
		},
	} {
		status := savedGroup()
		change(&status.Plan.Jobs[0], &status.Result.Receipts[0])
		if !dashboardIdentityMatches(status) {
			t.Errorf("%s: rejected", name)
		}
	}
}

func TestDashboardRejectsGroupedPassesTheirSpecsContradict(t *testing.T) {
	for name, change := range map[string]func(*Job, *Receipt){
		// The aggregate alone still reads as a pass in every case.
		"failed spec":                  func(_ *Job, r *Receipt) { r.Specs[1].Status, r.Specs[1].FailureCount = StatusFailed, 1 },
		"failed spec, no count":        func(_ *Job, r *Receipt) { r.Specs[1].Status = StatusFailed },
		"failure under a pass":         func(_ *Job, r *Receipt) { r.Specs[1].FailureCount = 1 },
		"partial spec":                 func(_ *Job, r *Receipt) { r.Specs[1].Status, r.Specs[1].PartialTests = StatusPartial, 1 },
		"partial spec, no count":       func(_ *Job, r *Receipt) { r.Specs[1].Status = StatusPartial },
		"partial tests under a pass":   func(_ *Job, r *Receipt) { r.Specs[1].PartialTests = 1 },
		"failed setup":                 func(_ *Job, r *Receipt) { r.Specs[3].Status, r.Specs[3].FailureCount = StatusFailed, 1 },
		"setup error":                  func(_ *Job, r *Receipt) { r.Specs[3].Status = StatusError },
		"spec error":                   func(_ *Job, r *Receipt) { r.Specs[1].Status = StatusError },
		"timed out spec":               func(_ *Job, r *Receipt) { r.Specs[1].Status = StatusTimedOut },
		"unknown status":               func(_ *Job, r *Receipt) { r.Specs[1].Status = "green" },
		"incomplete spec":              func(_ *Job, r *Receipt) { r.Specs[1].Incomplete = true },
		"tests that did not run":       func(_ *Job, r *Receipt) { r.Specs[1].NotRunTests = 1 },
		"listed test that did not run": func(_ *Job, r *Receipt) { r.Tests[3].NotRun = true },
		"more executed":                func(_ *Job, r *Receipt) { r.Specs[0].ExecutedTests++ },
		"fewer executed":               func(_ *Job, r *Receipt) { r.Specs[0].ExecutedTests-- },
		"more skipped":                 func(_ *Job, r *Receipt) { r.Specs[0].SkippedTests++ },
		"fewer flaky":                  func(_ *Job, r *Receipt) { r.Specs[0].FlakyTests = 0 },
		"counts moved between specs":   func(_ *Job, r *Receipt) { r.Specs[0].ExecutedTests, r.Specs[1].ExecutedTests = 1, 2 },
		"negative and positive count":  func(_ *Job, r *Receipt) { r.Specs[0].SkippedTests, r.Specs[1].SkippedTests = -1, 2 },
		"pass without a test": func(_ *Job, r *Receipt) {
			r.Tests, r.Specs[0].ExecutedTests, r.Specs[1].ExecutedTests = nil, 3, 0
		},
		"aggregate changed": func(_ *Job, r *Receipt) { r.ExecutedTests, r.Tests = 5, nil },
		"absent spec":       func(_ *Job, r *Receipt) { r.Specs = slices.Delete(r.Specs, 2, 3) },
		"no specs":          func(_ *Job, r *Receipt) { r.Specs = nil },
		"spec listed twice": func(_ *Job, r *Receipt) { r.Specs[2] = r.Specs[0] },
		"setup listed twice": func(_ *Job, r *Receipt) {
			r.Specs = append(r.Specs, SpecOutcome{Spec: "setup", Status: StatusNotSelected, Unrequested: true})
		},
		"foreign spec":                       func(_ *Job, r *Receipt) { r.Specs[1].Spec, r.Tests = "c", nil },
		"requested spec disowned":            func(_ *Job, r *Receipt) { r.Specs[1].Unrequested = true },
		"setup claimed as requested":         func(_ *Job, r *Receipt) { r.Specs[3].Unrequested = false },
		"test of a foreign spec":             func(_ *Job, r *Receipt) { r.Tests[2].Spec = "c" },
		"test of another spec":               func(_ *Job, r *Receipt) { r.Tests[2].Spec = "a" },
		"not selected without a changed job": func(j *Job, _ *Receipt) { j.Changed = false },
		"not selected under a title filter":  func(j *Job, _ *Receipt) { j.TestFiltered = true },
		"not selected with skipped tests": func(_ *Job, r *Receipt) {
			r.Tests, r.Specs[1].SkippedTests, r.Specs[2].SkippedTests = nil, 0, 1
		},
		"only the setup passed": func(j *Job, r *Receipt) {
			j.Specs, r.Specs = j.Specs[2:], r.Specs[2:]
			r.ExecutedTests, r.SkippedTests, r.FlakyTests, r.Tests = 1, 0, 0, r.Tests[4:]
		},
		"specs of an ordinary job": func(j *Job, _ *Receipt) { j.Specs = nil },
	} {
		status := savedGroup()
		change(&status.Plan.Jobs[0], &status.Result.Receipts[0])
		if dashboardIdentityMatches(status) {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestDashboardChecksGroupsThatSelectedNothing(t *testing.T) {
	// A second, passing job keeps the run passed.
	group := func(specs ...SpecOutcome) RunStatus {
		status := savedGroup()
		none := status.Result.Receipts[0]
		none.JobID, none.AttemptID, none.Spec, none.Status, none.Validated = "job-002", "job-002-attempt-001", "other.config.ts", StatusNotSelected, false
		none.ExecutedTests, none.SkippedTests, none.FlakyTests, none.Tests, none.Specs = 0, 0, 0, nil, specs
		status.Plan.Jobs = append(status.Plan.Jobs, Job{ID: "job-002", Spec: none.Spec, Changed: true, Specs: []PlannedSpec{{Spec: "c"}}})
		status.Result.Receipts, status.Result.PlannedJobs = append(status.Result.Receipts, none), 2
		return status
	}
	if !dashboardIdentityMatches(group(SpecOutcome{Spec: "c", Status: StatusNotSelected})) {
		t.Error("rejected a group that selected nothing")
	}
	for name, spec := range map[string]SpecOutcome{
		"failed":  {Spec: "c", Status: StatusFailed, ExecutedTests: 1, FailureCount: 1},
		"passed":  {Spec: "c", Status: StatusPassed, ExecutedTests: 1},
		"error":   {Spec: "c", Status: StatusError},
		"foreign": {Spec: "d", Status: StatusNotSelected},
	} {
		if dashboardIdentityMatches(group(spec)) {
			t.Errorf("%s: accepted", name)
		}
	}
}
