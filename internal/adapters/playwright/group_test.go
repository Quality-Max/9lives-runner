package playwright

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

const passedTest = `{"title":"works","file":"FILE","line":3,"tests":[{"status":"expected","expectedStatus":"passed","results":[{"status":"passed"}]}]}`

func groupReport(root, stats, errors string, files ...string) []byte {
	suites := []string{}
	for _, file := range files {
		suites = append(suites, `{"title":"`+file+`","file":"`+file+`","line":0,"specs":[`+strings.ReplaceAll(passedTest, "FILE", file)+`]}`)
	}
	return []byte(`{"config":{"rootDir":"` + filepath.ToSlash(root) + `"},"stats":{` + stats + `},"errors":[` + errors + `],"suites":[` + strings.Join(suites, ",") + `]}`)
}

func TestValidateGroupNeedsEvidenceForEverySpec(t *testing.T) {
	root := t.TempDir()
	job := runner.Job{Specs: []runner.PlannedSpec{{Spec: filepath.Join(root, "a.spec.ts")}, {Spec: filepath.Join(root, "b.spec.ts")}}}
	stats := func(expected string) string {
		return `"expected":` + expected + `,"unexpected":0,"skipped":0,"flaky":0`
	}

	validation, err := New().ValidateGroup(groupReport(root, stats("2"), "", "a.spec.ts", "b.spec.ts"), job)
	if err != nil || len(validation.Specs) != 2 || validation.Specs[0].Status != runner.StatusPassed || validation.Specs[1].Status != runner.StatusPassed ||
		validation.Tests[1].Spec != job.Specs[1].Spec {
		t.Fatalf("control: err=%v specs=%+v", err, validation.Specs)
	}

	// An absent spec is an error, and not selected only for a changed spec.
	validation, err = New().ValidateGroup(groupReport(root, stats("1"), "", "a.spec.ts"), job)
	if err != nil || validation.Specs[0].Status != runner.StatusPassed || validation.Specs[1].Status != runner.StatusError || !strings.Contains(validation.Specs[1].Reason, "found no tests") {
		t.Fatalf("absent: err=%v specs=%+v", err, validation.Specs)
	}
	changed := job
	changed.Changed = true
	validation, _ = New().ValidateGroup(groupReport(root, stats("1"), "", "a.spec.ts"), changed)
	if validation.Specs[1].Status != runner.StatusNotSelected {
		t.Fatalf("changed: %+v", validation.Specs)
	}
	changed.TestFiltered = true
	validation, _ = New().ValidateGroup(groupReport(root, stats("1"), "", "a.spec.ts"), changed)
	if validation.Specs[1].Status != runner.StatusError {
		t.Fatalf("filtered: %+v", validation.Specs)
	}
	changed.TestFiltered = false
	validation, _ = New().ValidateGroup(groupReport(root, stats("1"), `{"message":"Error: sweep failed"}`, "a.spec.ts"), changed)
	if validation.Specs[0].Status != runner.StatusError || validation.Specs[1].Status != runner.StatusError {
		t.Fatalf("outside error: %+v", validation.Specs)
	}

	// A report that lost a spec's suite still counts its tests.
	for name, raw := range map[string][]byte{
		"lost suite": groupReport(root, stats("2"), "", "a.spec.ts"),
		"duplicate":  groupReport(root, stats("2"), "", "a.spec.ts", "a.spec.ts", "b.spec.ts"),
		"no totals":  groupReport(root, `"duration":1`, "", "a.spec.ts", "b.spec.ts"),
		"truncated":  groupReport(root, stats("2"), "", "a.spec.ts", "b.spec.ts")[:200],
	} {
		validation, err = New().ValidateGroup(raw, changed)
		if err == nil || len(validation.Specs) != 2 || validation.Specs[0].Status != "" || len(validation.Tests) != 0 {
			t.Fatalf("%s: err=%v validation=%+v", name, err, validation)
		}
	}

	// A foreign file never stands in for a requested one.
	validation, err = New().ValidateGroup(groupReport(root, stats("2"), "", "a.spec.ts", "other/b.spec.ts"), job)
	if err != nil || len(validation.Specs) != 3 || validation.Specs[1].Status != runner.StatusError || !validation.Specs[2].Unrequested {
		t.Fatalf("foreign: err=%v specs=%+v", err, validation.Specs)
	}
}
