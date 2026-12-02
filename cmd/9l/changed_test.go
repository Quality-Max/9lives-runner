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
