//go:build darwin || linux

package runner

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSweepInterrupted(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	old := now.Add(-time.Hour)
	create := func(id string, leased bool) *runStore {
		t.Helper()
		store := newRunStore(root, id)
		store.recover = leased
		if err := store.Initialize(Plan{Version: PlanVersion, RunID: id, CreatedAt: old.Add(-time.Second), Jobs: []Job{{}}}); err != nil {
			t.Fatal(err)
		}
		if leased && store.lease == nil {
			t.Fatal("failed to register run lease")
		}
		if err := store.Heartbeat(); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{recoveryMarker, "plan.json", "heartbeat"} {
			if err := os.Chtimes(filepath.Join(store.directory(), name), old, old); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
		return store
	}
	abandon := func(id string) *runStore {
		t.Helper()
		store := create(id, true)
		store.lease.Close()
		return store
	}
	stale := abandon("run-stale")
	active := create("run-active", true)
	defer active.lease.Close()
	status, err := LoadStatus(root, active.runID)
	if err != nil || status.State != "running" {
		t.Fatalf("live run with a stale heartbeat: %+v, %v", status, err)
	}
	recent := abandon("run-recent")
	if err := recent.Heartbeat(); err != nil {
		t.Fatal(err)
	}
	legacy := create("run-legacy", false)
	finalized := abandon("run-final")
	if err := finalized.Finalize(RunSummary{Version: RunSummaryVersion, RunID: finalized.runID, Complete: true, Outcome: OutcomePassed}); err != nil {
		t.Fatal(err)
	}
	malformed := abandon("run-malformed")
	if err := os.WriteFile(filepath.Join(malformed.directory(), "plan.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(malformed.directory(), "plan.json"), old, old); err != nil {
		t.Fatal(err)
	}
	linked := abandon("run-linked")
	heartbeat := filepath.Join(linked.directory(), "heartbeat")
	if err := os.Remove(heartbeat); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(stale.directory(), "heartbeat"), heartbeat); err != nil {
		t.Fatal(err)
	}
	evidence := filepath.Join(stale.directory(), "existing-receipt.json")
	if err := os.WriteFile(evidence, []byte("existing evidence"), 0o600); err != nil {
		t.Fatal(err)
	}
	events := filepath.Join(stale.directory(), "events.jsonl")
	if err := os.WriteFile(events, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(events, old, old); err != nil {
		t.Fatal(err)
	}
	for _, dry := range []bool{true, false} {
		report, err := SweepInterrupted(root, now, dry)
		if err != nil || len(report.Actions) != 1 || report.Actions[0].Path != filepath.Join(stale.directory(), interruptedResult) || report.Skipped != 2 {
			t.Fatalf("dry=%v: %+v, %v", dry, report, err)
		}
		if dry {
			if _, err := os.Stat(report.Actions[0].Path); !os.IsNotExist(err) {
				t.Fatalf("dry run created terminal record: %v", err)
			}
		}
	}
	status, err = LoadStatus(root, stale.runID)
	if err != nil || status.State != "interrupted" || status.Result == nil {
		t.Fatalf("status: %+v, %v", status, err)
	}
	result, err := LoadResult(root, stale.runID)
	if err != nil || result.Complete || result.Outcome != OutcomeIncomplete || result.PlannedJobs != 1 || len(result.Receipts) != 0 {
		t.Fatalf("result: %+v, %v", result, err)
	}
	if data, err := os.ReadFile(evidence); err != nil || string(data) != "existing evidence" {
		t.Fatalf("evidence: %q, %v", data, err)
	}
	if data, err := os.ReadFile(events); err != nil || string(data) != "{" {
		t.Fatalf("partial event log: %q, %v", data, err)
	}
	for _, store := range []*runStore{active, recent, legacy, finalized, malformed, linked} {
		if _, err := os.Stat(filepath.Join(store.directory(), interruptedResult)); !os.IsNotExist(err) {
			t.Fatalf("%s changed by cleanup: %v", store.runID, err)
		}
	}
	report, err := SweepInterrupted(root, now, false)
	if err != nil || len(report.Actions) != 0 {
		t.Fatalf("repeated sweep: %+v, %v", report, err)
	}
}
