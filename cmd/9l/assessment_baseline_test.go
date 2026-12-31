package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/assessment"
)

// An assessment that did not finish neither writes nor replaces nor passes a
// baseline, and says which failure stopped it: no report is written then, and
// a timed-out analyzer and a failed one need different answers (#232).
func TestAssessBaselineNamesWhyAFileFailed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "node"), []byte("#!/bin/sh\nexit 2\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Chdir(t.TempDir())
	inputs := []string{"a.spec.ts", "b.spec.ts"}
	for _, path := range inputs {
		if err := os.WriteFile(path, []byte("import {test} from '@playwright/test';\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	empty, err := assessment.NewFindingSet(nil, &assessment.SuiteReport{Policy: assessment.Policy}, inputs)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeAssessmentBaseline("kept.json", empty.Snapshot()); err != nil {
		t.Fatal(err)
	}
	kept, err := os.ReadFile("kept.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--write-baseline", "new.json"}, {"--write-baseline", "kept.json"}, {"--baseline", "kept.json"}, {"--baseline", "kept.json", "--fail-on-new"}} {
		var stdout, stderr bytes.Buffer
		code := run(append(append([]string{"assess", "--format", "json"}, inputs...), args...), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "inventory is incomplete") ||
			!strings.HasSuffix(stderr.String(), "9l: 2 of 2 files could not be assessed (helper-failed: 2)\n") {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, stdout.String(), stderr.String())
		}
	}
	if _, err := os.Stat("new.json"); !os.IsNotExist(err) {
		t.Errorf("a failed assessment wrote a baseline: %v", err)
	}
	if after, err := os.ReadFile("kept.json"); err != nil || !bytes.Equal(after, kept) {
		t.Errorf("a failed assessment changed the baseline: %q, %v", after, err)
	}
	mixed := failureCodes([]assessment.SuiteFile{{Error: "timeout"}, {}, {Error: "helper-failed"}, {Error: "timeout"}})
	if mixed != "helper-failed: 1, timeout: 2" {
		t.Errorf("codes %q", mixed)
	}
}

func TestAssessBaselineAndChangedOrigins(t *testing.T) {
	if exec.Command("node", "--version").Run() != nil {
		if os.Getenv("NINELIVES_REQUIRE_ASSESSMENT") == "1" {
			t.Fatal("CI requires Node for assessment qualification")
		}
		t.Skip("requires Node")
	}
	if exec.Command("git", "--version").Run() != nil {
		t.Skip("requires Git")
	}
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	git := func(args ...string) {
		t.Helper()
		if err := exec.Command("git", args...).Run(); err != nil {
			t.Fatalf("git %s: %v", args[0], err)
		}
	}
	write := func(path, contents string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	invoke := func(want int, args ...string) (string, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := run(append([]string{"assess"}, args...), &stdout, &stderr); code != want {
			t.Fatalf("assess %v: exit %d, want %d, stderr %s", args, code, want, stderr.String())
		}
		return stdout.String(), stderr.String()
	}
	const (
		helper = "helpers/é receipt.ts"
		wait   = "  await page.waitForTimeout(\n    50\n  );\n"
		prefix = "import {expect} from '@playwright/test';\nexport async function receipt(page) {\n"
		suffix = "  await expect(page.getByTestId('receipt')).toBeVisible();\n}\n"
		spec   = "import {test} from '@playwright/test';\nimport {receipt} from '../helpers/é receipt';\ntest('receipt', async ({page}) => { await receipt(page); });\n"
	)
	write(helper, prefix+wait+suffix)
	write("tests/a.spec.ts", spec)
	write("tests/b.spec.ts", "\n"+spec)
	git("init", "-q")
	git("add", "helpers", "tests")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "base")

	parseSuite := func(want int, args ...string) assessment.SuiteReport {
		t.Helper()
		raw, _ := invoke(want, append([]string{"tests", "--format", "json"}, args...)...)
		var report assessment.SuiteReport
		if err := json.Unmarshal([]byte(raw), &report); err != nil {
			t.Fatal(err)
		}
		return report
	}
	initial := parseSuite(0, "--write-baseline", "baseline.json")
	if len(initial.Files) != 2 || initial.Summary.Rules["fixed-wait"] != 2 {
		t.Fatalf("fixture did not produce both helper reports: %+v", initial.Summary)
	}
	first := initial.Files[0].Report.Tests[0].Findings[0]
	second := initial.Files[1].Report.Tests[0].Findings[0]
	if first.Code != "fixed-wait" || first.Fingerprint == "" || first.Fingerprint != second.Fingerprint ||
		first.Origin != (assessment.FindingOrigin{Path: helper, Line: 3, Column: 9, EndLine: 5}) ||
		first.Site == nil || second.Site == nil || first.Site.Line == second.Site.Line {
		t.Fatalf("shared helper has incorrect attribution: %+v / %+v", first, second)
	}
	data, err := os.ReadFile("baseline.json")
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := assessment.LoadBaseline(data)
	if err != nil || len(baseline.Findings) != 1 || baseline.Findings[0].Fingerprint != first.Fingerprint {
		t.Fatalf("snapshot did not deduplicate helper origins: %+v, %v", baseline, err)
	}
	gated := []string{"--baseline", "baseline.json", "--fail-on-new"}
	write(helper, "\n// move the helper down\n"+prefix+wait+suffix)
	moved := parseSuite(0, gated...).Files[0].Report.Tests[0].Findings[0]
	if moved.Fingerprint != first.Fingerprint || moved.Origin.Line != first.Origin.Line+2 || moved.Status != "persisting" {
		t.Fatalf("shifted finding: %+v", moved)
	}
	if got := parseSuite(0, append(gated, "--since", "HEAD")...); got.Summary.Findings != 0 {
		t.Fatalf("unrelated line insertion included an unchanged finding: %+v", got.Summary)
	}

	// A continuation line inside the call is the only changed line. No
	// change in a calling spec is needed to surface the helper finding.
	write(helper, prefix+strings.Replace(wait, "50", "75", 1)+suffix)
	advisory := parseSuite(0, "--baseline", "baseline.json", "--since", "HEAD")
	changed := parseSuite(1, append(gated, "--since", "HEAD")...)
	fresh := changed.Files[0].Report.Tests[0].Findings[0]
	if fresh.Status != "new" || fresh.Fingerprint == first.Fingerprint || changed.Summary.Findings != 2 || advisory.Summary.Findings != 2 || len(changed.Resolved) != 0 {
		t.Fatalf("changed helper not scoped: %+v, %+v", fresh, changed.Summary)
	}
	git("update-index", "--assume-unchanged", helper)
	_, note := invoke(2, "tests", "--since", "HEAD")
	if !strings.Contains(note, "Git index exclusions") {
		t.Fatalf("missing diagnostic for hidden Git changes: %q", note)
	}
	git("update-index", "--no-assume-unchanged", helper)

	// A second identical call is a new occurrence. A comment below the
	// added occurrence makes the two identical spans distinguishable in Git.
	write(helper, prefix+wait+"  // extra call above\n"+wait+suffix)
	duplicate := parseSuite(1, append(gated, "--since", "HEAD")...)
	if len(duplicate.Files[0].Report.Tests[0].Findings) != 1 ||
		duplicate.Files[0].Report.Tests[0].Findings[0].Status != "new" ||
		duplicate.Files[0].Report.Tests[0].Findings[0].Fingerprint != first.Fingerprint {
		t.Fatalf("additional occurrence was silently accepted: %+v", duplicate.Files[0].Report.Tests[0].Findings)
	}

	write(helper, prefix+suffix)
	resolved := parseSuite(0, gated...)
	if resolved.Summary.Findings != 0 || len(resolved.Resolved) != 1 || resolved.Resolved[0].Status != "resolved" ||
		resolved.Resolved[0].Fingerprint != first.Fingerprint {
		t.Fatalf("old helper warning was not resolved: %+v", resolved.Resolved)
	}
	out, _ := invoke(0, "tests", "--baseline", "baseline.json")
	if !strings.Contains(out, "resolved fixed-wait at ") {
		t.Fatalf("text report lacks the resolved finding: %q", out)
	}

	// A new informational finding is still reported and never gates.
	write("tests/new.spec.ts", "import {test, expect} from '@playwright/test';\ntest.skip(isWeekend(), 'weekend');\ntest('example', () => { expect(2).toBe(2); });\n")
	info := parseSuite(0, append(gated, "--since", "HEAD")...)
	if info.Summary.Findings != 1 || info.Summary.Rules["conditional-skip"] != 1 || info.Files[2].Report.Tests[0].Findings[0].Status != "new" {
		t.Fatalf("new untracked informational finding missing: %+v", info.Summary)
	}

	invoke(2, "tests", "--since", "unknown-ref")
	invoke(2, "tests", "--fail-on-new")
	invoke(2, "tests", "--write-baseline", "filtered.json", "--since", "HEAD")
	invoke(2, "tests/a.spec.ts", "--baseline", "baseline.json", "--fail-on-new")
	cut := bytes.Replace(data, []byte(`"findings":[`+mustAssessmentFindingJSON(t, baseline.Findings[0])+`]`), []byte(`"findings":[]`), 1)
	if bytes.Equal(data, cut) {
		t.Fatal("fixture did not remove the persisted finding")
	}
	write("partial.json", string(cut))
	invoke(2, "tests", "--baseline", "partial.json", "--fail-on-new")
	write("malformed.json", "{")
	invoke(2, "tests", "--baseline", "malformed.json", "--fail-on-new")
	write("tests/broken.spec.ts", "test('unfinished', () => {\n")
	if _, note := invoke(2, "tests", "--write-baseline", "incomplete.json"); !strings.HasSuffix(note, "9l: 1 of 4 files could not be assessed (syntax: 1)\n") {
		t.Fatalf("incomplete suite does not say why: %q", note)
	}
	invoke(2, "tests", "--baseline", "baseline.json", "--fail-on-new")
	if _, err := os.Stat("incomplete.json"); !os.IsNotExist(err) {
		t.Fatalf("incomplete suite left a baseline: %v", err)
	}

	const guardedPath = "guarded/[guards].spec.ts"
	const guards = `import {test, expect} from '@playwright/test';
test('direct guard', () => {
  if (check) { noop(); }
  if (false) {
    return;
  }
  expect(check).toBe(true);
});
test('nested guard', () => {
  if (check) { noop(); }
  if (false) {
    if (check) {
      return;
    }
  }
  expect(check).toBe(true);
});
`
	write(guardedPath, guards)
	write("unrelated.bin", "small\n")
	git("--literal-pathspecs", "add", "--", guardedPath, "unrelated.bin")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "guards")
	invoke(0, "guarded", "--write-baseline", "guard-baseline.json")
	write(guardedPath, strings.ReplaceAll(guards, "if (false)", "if (check)"))
	if err := os.Truncate("unrelated.bin", 33<<20); err != nil {
		t.Fatal(err)
	}
	guardReport := func(baseline string) []assessment.Test {
		t.Helper()
		raw, _ := invoke(1, "guarded", "--format", "json", "--baseline", baseline, "--since", "HEAD", "--fail-on-new")
		var report assessment.SuiteReport
		if err := json.Unmarshal([]byte(raw), &report); err != nil {
			t.Fatal(err)
		}
		if report.Summary.Findings != 2 || len(report.Files) != 1 || len(report.Files[0].Report.Tests) != 2 {
			t.Fatalf("changed guards missing: %+v", report.Summary)
		}
		return report.Files[0].Report.Tests
	}
	firstGuards := guardReport("guard-baseline.json")
	invoke(0, "guarded", "--write-baseline", "dynamic-baseline.json")
	write(guardedPath, strings.ReplaceAll(guards, "if (false)", "if (different)"))
	for i, test := range guardReport("dynamic-baseline.json") {
		if len(test.Findings) != 1 || len(firstGuards[i].Findings) != 1 {
			t.Fatalf("unexpected findings for guard %d: %+v", i, test.Findings)
		}
		finding := test.Findings[0]
		if finding.Code != "early-return-skips-assertions" || finding.Status != "new" ||
			finding.Fingerprint == firstGuards[i].Findings[0].Fingerprint || finding.Origin.Path != guardedPath ||
			finding.Origin.Line >= finding.Line || finding.Origin.EndLine != finding.Line {
			t.Fatalf("changed guard %d: %+v", i, finding)
		}
	}
}

func mustAssessmentFindingJSON(t *testing.T, finding assessment.BaselineFinding) string {
	t.Helper()
	data, err := json.Marshal(finding)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
