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
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required")
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(root, "no-hooks")}, args...)...)
		if err := cmd.Run(); err != nil {
			t.Fatalf("fixture git %s: %v", args[0], err)
		}
	}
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
	if !reflect.DeepEqual(specs, want) || len(plan.Skipped) != 1 || filepath.Base(plan.Skipped[0].Input) != "gone.spec.ts" || !strings.Contains(plan.Skipped[0].Reason, "absent") {
		t.Fatalf("jobs=%v skips=%+v", specs, plan.Skipped)
	}
	receipts := t.TempDir()
	if code := invoke("run", "fixture-base", "--receipt-dir", receipts, "--max-jobs", "1"); code != exitIncomplete {
		t.Fatalf("run exit %d: %s", code, errOut.String())
	}
	var result runner.RunSummary
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Outcome != runner.OutcomeIncomplete || result.Passed != 1 || len(result.Receipts) != 1 || len(result.Skipped) != 4 {
		t.Fatalf("wrong changed-run accounting: outcome=%s passed=%d receipts=%d skips=%v", result.Outcome, result.Passed, len(result.Receipts), result.Skipped)
	}
	for i, test := range []struct {
		ref  string
		opts []string
	}{{"missing-ref", nil}, {"", nil}, {"fixture-base", []string{"a.spec.ts"}}} {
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
}
