package playwright

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

const passedTest = `{"id":"ID","title":"works","file":"FILE","line":3,"tests":[{"status":"expected","expectedStatus":"passed","results":[{"status":"passed"}]}]}`

func groupReport(root, stats, errors string, files ...string) []byte {
	suites := []string{}
	for index, file := range files {
		// Every entry has an ID of its own, as in a real report, so that only
		// the file repeats where a test lists one twice.
		test := strings.NewReplacer("FILE", file, "ID", "test-"+strconv.Itoa(index+1)).Replace(passedTest)
		suites = append(suites, `{"title":"`+file+`","file":"`+file+`","line":0,"specs":[`+test+`]}`)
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
		"lost suite":        groupReport(root, stats("2"), "", "a.spec.ts"),
		"duplicate":         groupReport(root, stats("2"), "", "a.spec.ts", "a.spec.ts", "b.spec.ts"),
		"counted duplicate": groupReport(root, stats("3"), "", "a.spec.ts", "a.spec.ts", "b.spec.ts"),
		"same file twice":   groupReport(root, stats("3"), "", "a.spec.ts", "sub/../a.spec.ts", "b.spec.ts"),
		"no totals":         groupReport(root, `"duration":1`, "", "a.spec.ts", "b.spec.ts"),
		"truncated":         groupReport(root, stats("2"), "", "a.spec.ts", "b.spec.ts")[:200],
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

// Playwright's merged report repeats a title and location for legitimate
// reasons. Only a repeated test ID, or more tests of a project than it
// repeats, is a copy.
func TestValidateGroupTellsRepetitionsFromDuplicates(t *testing.T) {
	root := t.TempDir()
	job := runner.Job{Specs: []runner.PlannedSpec{{Spec: filepath.Join(root, "a.spec.ts")}}}
	test := func(project string) string {
		return `{"projectId":"` + project + `","projectName":"` + project + `","status":"expected","expectedStatus":"passed","results":[{"status":"passed"}]}`
	}
	spec := func(id string, tests ...string) string {
		return `{"id":"` + id + `","title":"row","file":"a.spec.ts","line":3,"tests":[` + strings.Join(tests, ",") + `]}`
	}
	unnamed := strings.Replace(spec("", test("one")), `"id":"",`, "", 1)
	group := func(specs ...string) string {
		return `{"title":"g","file":"a.spec.ts","line":2,"specs":[` + strings.Join(specs, ",") + `]}`
	}
	for _, check := range []struct {
		name     string
		suites   []string
		executed int
		valid    bool
	}{
		{"projects and repetitions", []string{group(spec("1", test("one"), test("one"), test("two")))}, 3, true},
		{"same title and line, own IDs", []string{group(spec("1", test("one")), spec("2", test("one")))}, 2, true},
		{"loop-generated describe blocks", []string{group(spec("1", test("one"), test("two"))), group(spec("2", test("one")))}, 3, true},
		{"more tests than repetitions", []string{group(spec("1", test("one"), test("two"), test("two")))}, 3, false},
		{"unknown project twice", []string{group(spec("1", test("three"), test("three")))}, 2, false},
		{"copied entry", []string{group(spec("1", test("one")), spec("1", test("one")))}, 2, false},
		{"copied nested suite", []string{group(spec("1", test("one"))), group(spec("1", test("one")))}, 2, false},
		// The totals agree in each of these; only the entry's ID is wrong.
		{"copy with an empty ID", []string{group(spec("1", test("one")), spec("", test("one")))}, 2, false},
		{"copy with a blank ID", []string{group(spec("1", test("one")), spec(" ", test("one")))}, 2, false},
		{"copy without an ID", []string{group(spec("1", test("one"))), group(unnamed)}, 2, false},
		{"only entry without an ID", []string{group(unnamed)}, 1, false},
	} {
		raw := `{"config":{"rootDir":"` + filepath.ToSlash(root) + `","projects":[{"id":"one","name":"one","repeatEach":2},{"id":"two","name":"two","repeatEach":1}]},` +
			`"stats":{"expected":` + strconv.Itoa(check.executed) + `,"unexpected":0,"skipped":0,"flaky":0},"errors":[],` +
			`"suites":[{"title":"a.spec.ts","file":"a.spec.ts","line":0,"specs":[],"suites":[` + strings.Join(check.suites, ",") + `]}]}`
		validation, err := New().ValidateGroup([]byte(raw), job)
		if (err == nil) != check.valid || (check.valid && (validation.ExecutedTests != check.executed || validation.Specs[0].Status != runner.StatusPassed)) {
			t.Errorf("%s: err=%v specs=%+v", check.name, err, validation.Specs)
		}
	}
}

// The setup file of a project dependency is evidence like any other: listed
// beside the requested spec, and refused when its entry cannot be told from a
// copy.
func TestValidateGroupHoldsADependencyToTheSameIdentity(t *testing.T) {
	root := t.TempDir()
	job := runner.Job{Specs: []runner.PlannedSpec{{Spec: filepath.Join(root, "a.spec.ts")}}}
	raw := string(groupReport(root, `"expected":2,"unexpected":0,"skipped":0,"flaky":0`, "", "a.spec.ts", "auth.setup.ts"))
	validation, err := New().ValidateGroup([]byte(raw), job)
	if err != nil || len(validation.Specs) != 2 || !validation.Specs[1].Unrequested || validation.Specs[1].Status != runner.StatusPassed || validation.Specs[0].ExecutedTests != 1 {
		t.Fatalf("err=%v specs=%+v", err, validation.Specs)
	}
	for _, id := range []string{"", "test-1"} {
		validation, err = New().ValidateGroup([]byte(strings.Replace(raw, `"id":"test-2"`, `"id":"`+id+`"`, 1)), job)
		if err == nil || validation.Specs[0].Status != "" || len(validation.Tests) != 0 {
			t.Fatalf("id %q: err=%v validation=%+v", id, err, validation)
		}
	}
}

func TestOnlyGroupedEvidenceMarksTestsThatDidNotRun(t *testing.T) {
	root := t.TempDir()
	raw := groupReport(root, `"expected":1,"unexpected":0,"skipped":1,"flaky":0`, "", "a.spec.ts")
	raw = []byte(strings.Replace(string(raw), `"suites":[{"title":"a.spec.ts","file":"a.spec.ts","line":0,"specs":[`,
		`"suites":[{"title":"a.spec.ts","file":"a.spec.ts","line":0,"specs":[{"id":"pending","title":"pending","file":"a.spec.ts","line":4,"tests":[{"status":"skipped","expectedStatus":"passed","results":[]}]},`, 1))
	single, err := New().Validate(raw)
	if err != nil || len(single.Tests) != 2 || single.Tests[0].Status != runner.TestSkipped || single.Tests[0].NotRun {
		t.Fatalf("single: err=%v tests=%+v", err, single.Tests)
	}
	grouped, err := New().ValidateGroup(raw, runner.Job{Specs: []runner.PlannedSpec{{Spec: filepath.Join(root, "a.spec.ts")}}})
	if err != nil || !grouped.Tests[0].NotRun || grouped.Specs[0].NotRunTests != 1 || grouped.Specs[0].Status != runner.StatusError {
		t.Fatalf("grouped: err=%v specs=%+v", err, grouped.Specs)
	}
}
