package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

func TestChangedSincePlansAndRunsFromMergeBase(t *testing.T) {
	root := filepath.Dir(stubProject(t, junitPassingReport, 0, ""))
	git := changedFixtureGit(t, root)
	write := func(name string) { writeTestFile(t, filepath.Join(root, name), "// "+name+"\n") }
	writeTestFile(t, filepath.Join(root, ".gitignore"), "node_modules/\nreport.json\nignored.spec.ts\n")
	for _, name := range []string{"gone.spec.ts", "rename-old.spec.ts", "nested/tracked.spec.ts"} {
		write(name)
	}
	git("init", "-b", "fixture-branch")
	git("add", ".")
	git("commit", "-m", "common")
	git("branch", "fixture-base")
	git("switch", "fixture-base")
	write("base-only.spec.ts")
	git("add", "base-only.spec.ts")
	git("commit", "-m", "base-only change")
	git("switch", "fixture-branch")
	write("committed.spec.ts")
	git("add", "committed.spec.ts")
	git("commit", "-m", "branch-only change")
	git("mv", "rename-old.spec.ts", "renamed.spec.ts")
	git("rm", "gone.spec.ts")
	writeTestFile(t, filepath.Join(root, "nested", "tracked.spec.ts"), "// modified\n")
	for _, name := range []string{"literal[1].spec.ts", "ignored.spec.ts", "notes.md"} {
		write(name)
	}
	t.Chdir(filepath.Join(root, "nested"))

	var out, errOut bytes.Buffer
	invoke := func(command, ref string, opts ...string) int {
		out.Reset()
		errOut.Reset()
		return run(append([]string{command, "--changed-since", ref, "--format", "json"}, opts...), &out, &errOut)
	}
	if code := invoke("plan", "fixture-base"); code != 0 {
		t.Fatalf("plan exit %d: %s", code, errOut.String())
	}
	var plan runner.Plan
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	specs := []string{}
	for _, job := range plan.Jobs {
		specs = append(specs, filepath.Base(job.Spec))
	}
	want := []string{"committed.spec.ts", "literal[1].spec.ts", "tracked.spec.ts", "renamed.spec.ts"}
	// A deleted spec is not selected: listed, but not a skipped input (#385).
	if !reflect.DeepEqual(specs, want) || len(plan.Skipped) != 0 || len(plan.NotSelected) != 1 || filepath.Base(plan.NotSelected[0].Input) != "gone.spec.ts" || !strings.Contains(plan.NotSelected[0].Reason, "deleted") {
		t.Fatalf("jobs=%v skips=%+v not selected=%+v", specs, plan.Skipped, plan.NotSelected)
	}
	for _, job := range plan.Jobs {
		if !job.Changed {
			t.Fatalf("job %s is not marked as chosen by --changed-since", job.Spec)
		}
	}
	receipts := t.TempDir()
	if code := invoke("run", "fixture-base", "--receipt-dir", receipts, "--max-jobs", "1"); code != exitIncomplete {
		t.Fatalf("run exit %d: %s", code, errOut.String())
	}
	var result runner.RunSummary
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Outcome != runner.OutcomeIncomplete || result.Passed != 1 || len(result.Receipts) != 1 || len(result.Skipped) != 3 || len(result.NotSelected) != 1 {
		t.Fatalf("wrong changed-run accounting: outcome=%s passed=%d receipts=%d skips=%v", result.Outcome, result.Passed, len(result.Receipts), result.Skipped)
	}
	for i, test := range []struct {
		ref  string
		opts []string
	}{{"missing-ref", nil}, {"", nil}, {"fixture-base", []string{"a.spec.ts"}}, {"fixture-base", []string{"--allow-empty", "--repeat", "2", "--deadline", "1m"}}} {
		if code := invoke("plan", test.ref, test.opts...); code != exitUsage || out.Len() != 0 || !strings.Contains(errOut.String(), "--changed-since") {
			t.Errorf("case %d: exit %d, stdout length %d, stderr %q", i, code, out.Len(), errOut.String())
		}
	}
	git("add", ".")
	git("commit", "-m", "clean working tree")
	if code := invoke("run", "HEAD", "--receipt-dir", receipts); code != exitIncomplete {
		t.Fatalf("empty run exit %d: %s", code, errOut.String())
	}
	result = runner.RunSummary{}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || len(result.Receipts) != 0 || result.Outcome != runner.OutcomeIncomplete {
		t.Fatalf("empty run outcome=%s, receipts=%d, error=%v", result.Outcome, len(result.Receipts), err)
	}
	if _, err := os.Stat(filepath.Join(receipts, result.RunID, "result.json")); err != nil {
		t.Fatal(fmt.Errorf("empty run result: %w", err))
	}
	// --allow-empty only under --changed-since.
	out.Reset()
	errOut.Reset()
	if code := run([]string{"plan", "--allow-empty", "a.spec.ts"}, &out, &errOut); code != exitUsage || !strings.Contains(errOut.String(), "--allow-empty") {
		t.Fatalf("--allow-empty without --changed-since: exit %d, %q", code, errOut.String())
	}
	// Nothing changed, and then only a deletion: with --allow-empty the run
	// ends empty with exit 0, never passed, in JSON and in text.
	emptyRun := func(name string, notSelected int) {
		t.Helper()
		if code := invoke("run", "HEAD", "--receipt-dir", receipts, "--allow-empty"); code != exitPassed {
			t.Fatalf("%s: allow-empty run exit %d: %s", name, code, errOut.String())
		}
		result = runner.RunSummary{}
		if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.Outcome != runner.OutcomeEmpty || result.Complete || !result.AllowEmpty || len(result.NotSelected) != notSelected {
			t.Fatalf("%s: outcome=%s complete=%v not selected=%v error=%v", name, result.Outcome, result.Complete, result.NotSelected, err)
		}
		out.Reset()
		errOut.Reset()
		if code := run([]string{"result", result.RunID, "--receipt-dir", receipts, "--format", "text"}, &out, &errOut); code != exitPassed ||
			!strings.Contains(out.String(), "EMPTY: --changed-since selected no spec to run") || strings.Contains(out.String(), "PASSED") {
			t.Fatalf("%s: result text exit %d: %s%s", name, code, out.String(), errOut.String())
		}
	}
	emptyRun("nothing changed", 0)
	git("rm", "-q", "renamed.spec.ts")
	emptyRun("only a deletion", 1)
	if code := invoke("run", "HEAD", "--receipt-dir", receipts); code != exitIncomplete {
		t.Fatalf("deletion without --allow-empty: exit %d: %s", code, errOut.String())
	}
}

func TestChangedSinceRunsOnlyTheLiteralPlaywrightSpec(t *testing.T) {
	root := browserProject(t)
	git := changedFixtureGit(t, root)
	t.Chdir(root)
	writeTestFile(t, ".gitignore", "node_modules/\ntest-results/\n")
	writeTestFile(t, "package.json", `{"devDependencies":{"@playwright/test":"*"}}`)
	for _, spec := range []string{"tests/literal1.spec.ts", "nested/tests/literal[1].spec.ts"} {
		writeTestFile(t, spec, `import { test, expect } from '@playwright/test';
test('unchanged spec passes', () => { expect(1).toBe(1); });
`)
	}
	git("init", "-b", "fixture")
	git("add", ".")
	git("commit", "-m", "unchanged specs")

	for _, adapter := range []string{"playwright", "playwright-sdk"} {
		t.Run(adapter, func(t *testing.T) {
			importFrom := "@playwright/test"
			args := []string{"run", "--changed-since", "HEAD", "--format", "json", "--receipt-dir", t.TempDir(), "--timeout", "30s"}
			if adapter == "playwright-sdk" {
				importFrom = "@9l/playwright"
				if _, err := os.Stat(filepath.Join("node_modules", "@9l", "playwright", "dist", "reporter.js")); err != nil {
					if os.Getenv("NINELIVES_REQUIRE_BROWSER") == "1" {
						t.Fatal("NINELIVES_REQUIRE_BROWSER=1 but @9l/playwright is not built")
					}
					t.Skip("npm run build to run the SDK regression")
				}
				args = append(args, "--sdk", "--failure-details")
			}
			writeTestFile(t, "tests/literal[1].spec.ts", fmt.Sprintf(`import { test, expect } from '%s';
test('changed literal spec fails', () => { expect(1).toBe(2); });
`, importFrom))
			var out, errOut bytes.Buffer
			code := run(args, &out, &errOut)
			var result runner.RunSummary
			if err := json.Unmarshal(out.Bytes(), &result); err != nil {
				t.Fatalf("run exit %d: decode result: %v (%s)", code, err, errOut.String())
			}
			if code != exitFailed || result.Outcome != runner.OutcomeFailed || len(result.Receipts) != 1 {
				t.Fatalf("run exit %d, outcome %s, receipts %d: %s", code, result.Outcome, len(result.Receipts), errOut.String())
			}
			receipt := result.Receipts[0]
			if !receipt.Validated || receipt.ExecutedTests != 1 || receipt.FailureCount != 1 ||
				len(receipt.Tests) != 1 || !strings.Contains(receipt.Tests[0].Title, "changed literal spec fails") {
				t.Fatalf("expected only the changed spec's failing assertion, got %d executed, %d failed, tests %+v", receipt.ExecutedTests, receipt.FailureCount, receipt.Tests)
			}
		})
	}
}

func changedFixtureGit(t *testing.T, root string) func(...string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required")
	}
	return func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(root, "no-hooks")}, args...)...)
		if err := cmd.Run(); err != nil {
			t.Fatalf("fixture git %s: %v", args[0], err)
		}
	}
}

// A changed spec the config selects no test in runs as a job, and its own
// report makes it not selected instead of an error; the same spec named
// explicitly keeps today's rule (#385).
func changedExcludedSpec(t *testing.T) {
	t.Helper()
	noTests := `{"config":{},"suites":[],"errors":[{"message":"Error: No tests found."}],"stats":{"duration":5.8,"expected":0,"skipped":0,"unexpected":0,"flaky":0}}`
	spec := stubProject(t, noTests, 1, "")
	root := filepath.Dir(spec)
	git := changedFixtureGit(t, root)
	writeTestFile(t, filepath.Join(root, ".gitignore"), "node_modules/\nreport.json\n")
	git("init", "-b", "fixture")
	git("add", ".")
	git("commit", "-m", "base")
	writeTestFile(t, spec, "// changed\n")
	t.Chdir(root)
}

func TestChangedSpecTheConfigDoesNotSelectIsNotSelected(t *testing.T) {
	changedExcludedSpec(t)
	receipts := t.TempDir()

	var out, errOut bytes.Buffer
	runText := func(args ...string) int {
		out.Reset()
		errOut.Reset()
		return run(append([]string{"run", "--receipt-dir", receipts, "--format", "text"}, args...), &out, &errOut)
	}
	if code := runText("--changed-since", "HEAD"); code != exitIncomplete || !strings.Contains(out.String(), "NOT_SELECTED") ||
		!strings.Contains(out.String(), "INCOMPLETE: no spec was selected to run") {
		t.Fatalf("without --allow-empty: exit %d\n%s%s", code, out.String(), errOut.String())
	}
	junitPath := filepath.Join(t.TempDir(), "junit.xml")
	if code := runText("--changed-since", "HEAD", "--allow-empty", "--junit", junitPath); code != exitPassed || !strings.Contains(out.String(), "EMPTY:") ||
		!strings.Contains(out.String(), "1 not selected") || strings.Contains(out.String(), "ERROR") {
		t.Fatalf("with --allow-empty: exit %d\n%s%s", code, out.String(), errOut.String())
	}
	raw, err := os.ReadFile(junitPath)
	if err != nil || !strings.Contains(string(raw), `skipped="1"`) || !strings.Contains(string(raw), `errors="0"`) || strings.Count(string(raw), "not selected: ") != 1 {
		t.Fatalf("JUnit of a not-selected spec: %v\n%s", err, raw)
	}
	if code := runText("a.spec.ts"); code != exitIncomplete || !strings.Contains(out.String(), "ERROR") || strings.Contains(out.String(), "NOT_SELECTED") {
		t.Fatalf("explicit spec: exit %d\n%s%s", code, out.String(), errOut.String())
	}
}

func TestEmptyDashboardIndexAgreesWithDetail(t *testing.T) {
	changedExcludedSpec(t)
	dir := t.TempDir()
	var out, errOut bytes.Buffer
	if code := run([]string{"run", "--changed-since", "HEAD", "--allow-empty", "--receipt-dir", dir, "--format", "json"}, &out, &errOut); code != exitPassed {
		t.Fatalf("exit %d", code)
	}
	var result runner.RunSummary
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	handler := newDashboardHandler(dir, "test-session", 9876)
	index := dashboardPage(t, handler, "", 200)
	dashboardContains(t, index, ">EMPTY<")
	if strings.Contains(index, "#failures") {
		t.Error("empty run linked to failures")
	}
	dashboardContains(t, dashboardPage(t, handler, "run/"+result.RunID, 200), ">EMPTY<")
}

func TestChangedSelectionWithConfigOrProject(t *testing.T) {
	changedExcludedSpec(t)
	writeTestFile(t, "alternate.config.ts", "export default {}")
	for _, flags := range [][]string{{"--config", "alternate.config.ts"}, {"--project", "chromium"}, {"--project", "chromium", "--grep", "missing"}} {
		var out, errOut bytes.Buffer
		args := []string{"run", "--changed-since", "HEAD", "--allow-empty", "--receipt-dir", t.TempDir(), "--format", "text"}
		want := exitPassed
		if len(flags) > 2 {
			want = exitIncomplete
		}
		if code := run(append(args, flags...), &out, &errOut); code != want || (want == exitPassed && !strings.Contains(out.String(), "EMPTY:")) {
			t.Errorf("flags %v: exit %d, want %d", flags, code, want)
		}
	}
}
