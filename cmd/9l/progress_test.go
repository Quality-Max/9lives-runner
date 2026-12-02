package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

type eventWriter func([]byte) (int, error)

func (w eventWriter) Write(line []byte) (int, error) { return w(line) }

func TestNDJSONProgressUsesSameEventsAsRunStore(t *testing.T) {
	const canary = "private-fixture-worker-output"
	marker := filepath.Join(t.TempDir(), "worker-started")
	spec := stubProject(t, junitPassingReport, 0, "touch '"+marker+"'\nprintf '"+canary+"\\n'")
	receipts := t.TempDir()
	var stdout, stderr bytes.Buffer
	var events []runner.ProgressEvent
	out := eventWriter(func(line []byte) (int, error) {
		var event runner.ProgressEvent
		if err := json.Unmarshal(line, &event); err != nil {
			t.Errorf("stdout is not an event: %v", err)
		}
		switch event.Type {
		case "run_started":
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Errorf("run_started arrived after the worker started: %v", err)
			}
		case "run_finished":
			if _, err := os.Stat(filepath.Join(receipts, event.RunID, "result.json")); err != nil {
				t.Errorf("run_finished arrived before the result: %v", err)
			}
		}
		events = append(events, event)
		return stdout.Write(line)
	})
	if code := run([]string{"run", spec, "--format", "json", "--events", "ndjson", "--show-output", "--receipt-dir", receipts}, out, &stderr); code != exitPassed {
		t.Fatalf("run exit %d: %s", code, stderr.String())
	}
	if strings.Contains(stdout.String(), canary) || strings.Contains(stdout.String(), spec) || !strings.Contains(stderr.String(), canary) {
		t.Fatalf("worker output or spec path reached progress stdout, or worker output was missing from stderr")
	}
	want := []string{"run_started", "attempt_started", "attempt_finished", "run_finished"}
	if len(events) != len(want) {
		t.Fatalf("received %d progress events, want %d", len(events), len(want))
	}
	id := events[0].RunID
	for i, event := range events {
		if event.Type != want[i] || event.Version != runner.ProgressEventVersion || event.RunID != id || event.Sequence != int64(i+1) || event.Timestamp.IsZero() {
			t.Errorf("event %d: %+v", i, event)
		}
		if (i == 1 || i == 2) && (event.JobID != "job-001" || event.AttemptID != "job-001-attempt-001") {
			t.Errorf("event not attributable to the attempt: %+v", event)
		}
	}
	stored, err := os.ReadFile(filepath.Join(receipts, id, "events.jsonl"))
	if err != nil || !bytes.Equal(stored, stdout.Bytes()) {
		t.Fatalf("live and stored events differ: %v", err)
	}
	stdout.Reset()
	if code := run([]string{"result", id, "--format", "json", "--receipt-dir", receipts}, &stdout, &stderr); code != 0 {
		t.Fatalf("result exit %d: %s", code, stderr.String())
	}
	var result runner.RunSummary
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil || result.RunID != id || result.Outcome != runner.OutcomePassed {
		t.Fatalf("invalid result for progress run: %s %s %v", result.RunID, result.Outcome, err)
	}
}

func TestNDJSONProgressClosedOutputPreservesFailedResult(t *testing.T) {
	spec := stubProject(t, junitFailingReport, 1, "")
	receipts := t.TempDir()
	var stderr bytes.Buffer
	var started runner.ProgressEvent
	calls := 0
	out := eventWriter(func(line []byte) (int, error) {
		calls++
		if calls == 1 {
			if err := json.Unmarshal(line, &started); err != nil {
				t.Fatal(err)
			}
			return len(line), nil
		}
		return 0, io.ErrClosedPipe
	})
	if code := run([]string{"run", spec, "--events", "ndjson", "--receipt-dir", receipts}, out, &stderr); code != exitFailed || calls != 2 || !strings.Contains(stderr.String(), "progress stream closed") {
		t.Fatalf("run exit %d, %d writes: %s", code, calls, stderr.String())
	}
	dir := filepath.Join(receipts, started.RunID)
	data, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil || !bytes.Contains(data, []byte(`"type":"run_finished"`)) {
		t.Fatalf("terminal event not persisted: %v", err)
	}
	data, err = os.ReadFile(filepath.Join(dir, "result.json"))
	var result runner.RunSummary
	if err != nil || json.Unmarshal(data, &result) != nil || result.Outcome != runner.OutcomeFailed {
		t.Fatalf("test failure not persisted: %v, outcome=%s", err, result.Outcome)
	}
}

func TestNDJSONProgressRejectsNonExecutingModes(t *testing.T) {
	for _, args := range [][]string{
		{"plan", "a.spec.ts", "--events", "ndjson"},
		{"run", "a.spec.ts", "--events", "ndjson", "--dry-run"},
		{"run", "a.spec.ts", "--events", "ndjson", "--repeat", "2"},
		{"run", "a.spec.ts", "--events", "json"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != exitUsage || stdout.Len() != 0 ||
			!(strings.Contains(stderr.String(), "--events") || strings.Contains(stderr.String(), "-events")) {
			t.Errorf("%v: exit %d, %d stdout bytes, stderr %q", args, code, stdout.Len(), stderr.String())
		}
	}
}
