package runner

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDashboardIndexReusesValidatedFinalizedRows(t *testing.T) {
	root := t.TempDir()
	const runID = "run-cached"
	dir := filepath.Join(root, runID)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC()
	plan := Plan{RunID: runID, Version: PlanVersion, CreatedAt: start, Jobs: []Job{{ID: "job-a"}}}
	result := RunSummary{RunID: runID, Version: RunSummaryVersion, StartedAt: start, FinishedAt: start,
		Complete: true, Outcome: OutcomePassed, Passed: 1, PlannedJobs: 1, Receipts: []Receipt{{
			RunID: runID, JobID: "job-a", AttemptID: "job-a-attempt-001", Status: StatusPassed,
			Executed: true, Validated: true, ExecutedTests: 1, StartedAt: start, FinishedAt: start,
		}}}
	write := func(name string, value any) {
		t.Helper()
		if err := writeJSONAtomic(dir, name, value); err != nil {
			t.Fatal(err)
		}
	}
	write("plan.json", plan)
	write("result.json", result)

	// A terminal index read must never invoke the event reader.
	_, _, err := loadStatus(dir, runID, readJSON, func(string) ([]ProgressEvent, error) {
		t.Fatal("terminal index read attempted to read progress events")
		return nil, nil
	}, statusDashboardIndex)
	if err != nil {
		t.Fatal(err)
	}

	row, err := LoadDashboardIndexRun(root, runID, DashboardIndexRun{})
	if err != nil || row.Result == nil || row.Result.Outcome != OutcomePassed || len(row.Result.Receipts) != 0 {
		t.Fatalf("want compact passing row, got %+v (%v)", row, err)
	}
	cached, err := LoadDashboardIndexRun(root, runID, row)
	if err != nil || cached.Result != row.Result {
		t.Fatalf("unchanged finalized row was not reused: %v", err)
	}

	// Replace the result with identical-size bytes and restore the old mtime.
	// An atomic replacement has a new file identity even with matching metadata.
	resultPath := filepath.Join(dir, "result.json")
	info, err := os.Stat(resultPath)
	if err != nil {
		t.Fatal(err)
	}
	result.Receipts[0].ExitCode = 1
	write("result.json", result)
	if err := os.Chtimes(resultPath, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	replacement, err := os.Stat(resultPath)
	if err != nil || replacement.Size() != info.Size() {
		t.Fatalf("replacement must preserve file length: %v", err)
	}
	if _, err := LoadDashboardIndexRun(root, runID, row); err == nil {
		t.Fatal("replacement result reused the cached pass")
	}

	result.Receipts[0].ExitCode = 0
	write("result.json", result)
	row, err = LoadDashboardIndexRun(root, runID, DashboardIndexRun{})
	if err != nil {
		t.Fatal(err)
	}
	plan.Jobs[0].ID = "job-b"
	write("plan.json", plan)
	if _, err := LoadDashboardIndexRun(root, runID, row); err == nil {
		t.Fatal("replacement plan reused the cached pass")
	}
}
