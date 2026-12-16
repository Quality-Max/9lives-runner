package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeFlowReceipts(t *testing.T) {
	dir := t.TempDir()
	id := strings.Repeat("a", 64)
	r := Receipt{RunID: "run-flow", JobID: "job-001", AttemptID: "job-001-attempt-001", Target: "android:demo", Validated: true, ExecutedTests: 1}
	test := TestOutcome{TestID: id, AttemptID: r.FlowAttempt(id), Status: TestPassed, Title: "omit me", DeviceReuse: "first", TargetAssertions: 2}
	r.Tests = []TestOutcome{test}
	if !r.ValidTests() {
		t.Fatal("valid test refused")
	}
	if err := writeFlows(dir, r); err != nil {
		t.Fatal(err)
	}
	read := func(attempt string) map[string]any {
		raw, err := os.ReadFile(filepath.Join(dir, "flows", attempt+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var result map[string]any
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	row := read(test.AttemptID)
	if row["title"] != nil || row["status"] != "passed" || row["parentAttemptId"] != r.AttemptID || row["testId"] != id || row["targetAssertions"] != float64(2) {
		t.Fatal("incorrect flow receipt")
	}
	r.RunID = "other"
	if r.ValidTests() || writeFlows(dir, r) == nil {
		t.Fatal("accepted foreign flow")
	}
	r.Validated = false
	r.Tests = nil
	r.IncompleteFlows = []string{id}
	if err := writeFlows(dir, r); err != nil {
		t.Fatal(err)
	}
	row = read(r.FlowAttempt(id))
	if row["validated"] != false || row["status"] != "incomplete" || row["targetAssertions"] != nil {
		t.Fatal("partial evidence became a test result")
	}
}

func TestRejectMalformedNativeManifestOnRead(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, ids := range [][]string{{id, id}, {id, strings.Repeat("z", 64)}, {id, ""}} {
		r := Receipt{Target: "android:demo", IncompleteFlows: ids}
		summary := RunSummary{Receipts: []Receipt{r}}
		dropMalformedTestLists(&summary)
		if len(summary.Receipts[0].IncompleteFlows) != 0 {
			t.Fatal("malformed incomplete flows reached a report")
		}
	}
}
