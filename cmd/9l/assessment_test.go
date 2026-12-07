package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/assessment"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

func TestAssessWarnsWhenRequestedProvenanceCannotBeCaptured(t *testing.T) {
	// Exercise the bundled source analyzer without consumer npm dependencies.
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	check := exec.Command("node", "--version")
	check.Env = []string{"PATH=" + os.Getenv("PATH")}
	if check.Run() != nil {
		if os.Getenv("NINELIVES_REQUIRE_ASSESSMENT") == "1" {
			t.Fatal("CI requires Node for assessment qualification")
		}
		t.Skip("requires Node")
	}
	dir := t.TempDir()
	spec := filepath.Join(dir, "fixture.spec.ts")
	contract := filepath.Join(dir, "requirements.json")
	snapshot := filepath.Join(dir, "creation.json")
	write := func(path string, raw []byte) {
		t.Helper()
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(spec, []byte("import {test,expect} from '@playwright/test'; test('fixture', () => { expect(1).toBe(1); });"))
	write(contract, []byte(`{"version":1,"requirements":[{"id":"fixture","reference":"fixture","revision":"1","expectedOutcomes":[{"id":"fixture","description":"Fixture"}]}]}`))
	creation := runner.AgentProvenance{Version: 1, Agent: "codex", Branch: "fixture", Commit: strings.Repeat("b", 40), Repository: strings.Repeat("a", 64), Source: strings.Repeat("c", 64), SourcePath: strings.Repeat("d", 64)}
	raw, err := json.Marshal(creation)
	if err != nil {
		t.Fatal(err)
	}
	write(snapshot, raw)
	// Force Git capture to fail independently of the temporary directory's
	// ancestors. The analyzer never imports or executes this fixture.
	write(filepath.Join(dir, ".git"), []byte("invalid git file\n"))
	for _, attached := range []bool{false, true} {
		var stdout, stderr bytes.Buffer
		args := []string{spec, "--requirements", contract, "--format", "json"}
		if attached {
			args = append(args, "--agent-provenance", snapshot)
		}
		if code := assessCommand(args, &stdout, &stderr); code != 0 {
			t.Fatalf("advisory assessment failed: code=%d", code)
		}
		var report assessment.Report
		if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
			t.Fatal("warning corrupted JSON output")
		}
		if report.AgentProvenance.Status != "unknown" || report.Execution != "not_run" || report.Completeness != "partial" {
			t.Fatal("unavailable provenance promoted to success")
		}
		want := ""
		if attached {
			want = "9l: warning: requested agent provenance could not be captured; provenance remains unknown\n"
		}
		if stderr.String() != want {
			t.Fatalf("unexpected diagnostic: %q", stderr.String())
		}
	}
}

func TestAssessTextWithoutRequirements(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		if os.Getenv("NINELIVES_REQUIRE_ASSESSMENT") == "1" {
			t.Fatal("CI requires Node for assessment qualification")
		}
		t.Skip("requires Node")
	}
	spec := filepath.Join(t.TempDir(), "fixture.spec.ts")
	source := "import {test,expect} from '@playwright/test';\n" +
		"test.skip(isWeekend(), 'business days only');\n" +
		"test('waits \\x1b[31m', async ({page}) => {\n" +
		"  await page.waitForTimeout(500);\n" +
		"  await page.waitForTimeout(500);\n" +
		"});\n" +
		"test('checks', () => { expect(1).toBe(1); });\n" +
		"async function settle(page) { await page.waitForTimeout(50); }\n" +
		"test('polls once', async ({page}) => { await settle(page); });\n" +
		"test('polls twice', async ({page}) => { await settle(page); await settle(page); });\n"
	if err := os.WriteFile(spec, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	for _, titles := range []bool{false, true} {
		args := []string{spec}
		if titles {
			args = append(args, "--titles")
		}
		var stdout, stderr bytes.Buffer
		if code := assessCommand(args, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
			t.Fatalf("assessment without requirements failed: code=%d stderr=%q", code, stderr.String())
		}
		text := stdout.String()
		for _, want := range []string{
			"  fixed-wait [demonstrated] at 4:9: ",
			"  conditional-skip [informational] at 2:1: ",
			// A wait inside a helper keeps the helper's line and names the test's call.
			"  fixed-wait [demonstrated] at 8:37 via 9:46: ",
			"  fixed-wait [demonstrated] at 8:37 via 10:47: ",
			"  fixed-wait [demonstrated] at 8:37 via 10:67: ",
			"Limit: No requirement contract was supplied",
			// The file-level guard applies to every test and counts once; so does
			// the helper's wait, however many tests call it.
			"Summary: 4 tests, 7 findings\n  fixed-wait: 3\n  no-direct-assertion: 3\n  conditional-skip: 1\n",
		} {
			if !strings.Contains(text, want) {
				t.Fatalf("text report lacks %q:\n%s", want, text)
			}
		}
		if strings.Contains(text, "requirement=") || strings.Contains(text, "outcome=") || strings.Contains(text, "\x1b") {
			t.Fatalf("empty fields or raw control characters printed:\n%s", text)
		}
		if titled := strings.Contains(text, `test at 3:1 "waits \x1b[31m": `); titled != titles {
			t.Fatalf("title shown=%v with --titles=%v:\n%s", titled, titles, text)
		}
	}
}

func TestAssessRejectsAnEmptyRequirementsPath(t *testing.T) {
	spec := filepath.Join(t.TempDir(), "fixture.spec.ts")
	if err := os.WriteFile(spec, []byte("import {test} from '@playwright/test';\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{spec, "--requirements", ""}, {spec, "--requirements="}} {
		var stdout, stderr bytes.Buffer
		if code := assessCommand(args, &stdout, &stderr); code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "--requirements needs a contract path") {
			t.Fatalf("empty requirements path accepted for %q: code=%d stdout=%q stderr=%q", args, code, stdout.String(), stderr.String())
		}
	}
}

func TestAssessSuiteReportsEveryFileAndExitsTwoForFailures(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		if os.Getenv("NINELIVES_REQUIRE_ASSESSMENT") == "1" {
			t.Fatal("CI requires Node for assessment qualification")
		}
		t.Skip("requires Node")
	}
	root := t.TempDir()
	write := func(name, source string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte("import {test,expect} from '@playwright/test';\n"+source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("tests/a.spec.ts", "test('a', async ({page}) => { await page.waitForTimeout(1); await expect(page.getByRole('alert', {name: 'Error'})).toBeHidden(); });\n")
	write("tests/nested/b.test.ts", "test('b', () => { expect(1).toBe(1); });\n")
	t.Chdir(root)

	var stdout, stderr bytes.Buffer
	if code := assessCommand([]string{"tests"}, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("suite failed: code=%d stderr=%q report=%s", code, stderr.String(), stdout.String())
	}
	for _, want := range []string{"file \"tests/a.spec.ts\":\n", "file \"tests/nested/b.test.ts\":\n", "Summary: 2 files (2 assessed, 0 not assessed), 2 tests, 2 findings\n  absence-after-wait: 1\n  fixed-wait: 1\n"} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("suite text lacks %q:\n%s", want, stdout.String())
		}
	}

	write("tests/broken.spec.ts", "test('x', () => {\n")
	stdout.Reset()
	stderr.Reset()
	if code := assessCommand([]string{"tests/**/*.ts", "--format", "json"}, &stdout, &stderr); code != 2 || stderr.String() != "9l: 1 of 3 files could not be assessed\n" {
		t.Fatalf("partial suite: code=%d stderr=%q report=%s", code, stderr.String(), stdout.String())
	}
	var suite struct {
		Files []struct {
			Path   string          `json:"path"`
			Report json.RawMessage `json:"report"`
			Error  string          `json:"error"`
		} `json:"files"`
		Summary struct{ Assessed, Failed int } `json:"summary"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &suite); err != nil || len(suite.Files) != 3 || suite.Files[1].Path != "tests/broken.spec.ts" || suite.Files[1].Error != "syntax" || suite.Files[1].Report != nil || suite.Summary.Assessed != 2 || suite.Summary.Failed != 1 {
		t.Fatalf("partial suite report %s (%v)", stdout.String(), err)
	}

	// A JavaScript spec is read as Playwright loads it, so TypeScript-only
	// syntax fails it instead of passing as a clean file.
	write("tests/typed.spec.js", "const n: string = 'x';\ntest('t', () => { expect(n).toBe('x'); });\n")
	stdout.Reset()
	stderr.Reset()
	if code := assessCommand([]string{"tests/typed.spec.js"}, &stdout, &stderr); code != 2 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "9l: assessment [typescript-in-javascript]: ") {
		t.Fatalf("typed javascript accepted: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := assessCommand([]string{"tests", "--format", "json"}, &stdout, &stderr); code != 2 || stderr.String() != "9l: 2 of 4 files could not be assessed\n" {
		t.Fatalf("suite with typed javascript: code=%d stderr=%q report=%s", code, stderr.String(), stdout.String())
	}
	suite.Files = nil
	if err := json.Unmarshal(stdout.Bytes(), &suite); err != nil || len(suite.Files) != 4 || suite.Files[3].Path != "tests/typed.spec.js" || suite.Files[3].Error != "typescript-in-javascript" || suite.Files[3].Report != nil || suite.Summary.Assessed != 2 || suite.Summary.Failed != 2 {
		t.Fatalf("suite with typed javascript report %s (%v)", stdout.String(), err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := assessCommand([]string{"tests", "--agent-provenance", "snapshot.json"}, &stdout, &stderr); code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "applies to a single spec") {
		t.Fatalf("suite provenance accepted: code=%d stderr=%q", code, stderr.String())
	}
}

func TestAssessTextNamesFilesWithNoTestsAndCreditedAssertions(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		if os.Getenv("NINELIVES_REQUIRE_ASSESSMENT") == "1" {
			t.Fatal("CI requires Node for assessment qualification")
		}
		t.Skip("requires Node")
	}
	root := t.TempDir()
	write := func(name, source string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A helper module passed as a path holds no tests; the spec's direct
	// assertions are listed beside its unresolved helper call.
	write("api.spec.ts", "import {test,expect} from '@playwright/test';\nimport {seed} from './helpers';\n"+
		"test('a', async ({request}) => {\n  const rows = await seed(request);\n  for (const row of rows) {\n    expect(row.id).toBeDefined();\n    expect(row.total).toEqual(2);\n  }\n});\n")
	write("helpers.ts", "export async function seed(request) { return (await request.post('/seed')).json(); }\n")
	t.Chdir(root)
	var stdout, stderr bytes.Buffer
	if code := assessCommand([]string{"api.spec.ts", "helpers.ts", "--limits"}, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("suite failed: code=%d stderr=%q", code, stderr.String())
	}
	for _, want := range []string{
		"test at 3:1\n  recognized assertions: 2 (toBeDefined, toEqual)\n  analysis-limit/unresolved-helper [unsupported] at 4:22: ",
		"file \"helpers.ts\": no tests\n",
		"Limit: " + assessment.NoTestsLimit + "\n",
		"Summary: 2 files (1 assessed, 1 with no tests, 0 not assessed), 1 tests, 1 findings\n",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("suite text lacks %q:\n%s", want, stdout.String())
		}
	}
	if strings.Contains(stdout.String(), "conditional-flow") {
		t.Fatalf("a plain loop is reported as conditional flow:\n%s", stdout.String())
	}
	stdout.Reset()
	if code := assessCommand([]string{"api.spec.ts", "helpers.ts", "--format", "json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("json suite failed: code=%d stderr=%q", code, stderr.String())
	}
	var suite struct {
		Files []struct {
			Report struct {
				Tests []struct {
					Assertions struct {
						Count    int      `json:"count"`
						Matchers []string `json:"matchers"`
					} `json:"assertions"`
				} `json:"tests"`
			} `json:"report"`
		} `json:"files"`
		Summary struct {
			Assessed int `json:"assessed"`
			NoTests  int `json:"noTests"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &suite); err != nil || suite.Summary.Assessed != 1 || suite.Summary.NoTests != 1 ||
		len(suite.Files) != 2 || suite.Files[0].Report.Tests[0].Assertions.Count != 2 || len(suite.Files[1].Report.Tests) != 0 {
		t.Fatalf("json suite %s (%v)", stdout.String(), err)
	}
}

func TestAssessTextGroupsAnalysisLimitsPerFile(t *testing.T) {
	limit := func(code string, line, column int) assessment.Finding {
		return assessment.Finding{Rule: "analysis-limit", Classification: "unsupported", Dimension: "assertionAdequacy", Location: assessment.Location{Line: line, Column: column}, Message: "limit", Suggestion: "review", Code: code}
	}
	dimensions := map[string]string{"purpose": "unknown", "intentAlignment": "unknown", "assertionAdequacy": "unknown", "runtimeEvidence": "unknown", "engineeringQuality": "concern"}
	// Two tests of a.spec.ts hit the same unresolved helper at its own line; it
	// counts once, as in the summary. b.spec.ts has one limit code only.
	suite := assessment.SuiteReport{Version: 1, Files: []assessment.SuiteFile{
		{Path: "tests/a.spec.ts", Report: &assessment.Report{Tests: []assessment.Test{
			{Location: assessment.Location{Line: 3, Column: 1}, Dimensions: dimensions, Findings: []assessment.Finding{limit("unresolved-helper", 9, 3), limit("nested-function", 4, 20)}},
			{Location: assessment.Location{Line: 6, Column: 1}, Dimensions: dimensions, Findings: []assessment.Finding{
				limit("unresolved-helper", 9, 3),
				limit("unresolved-helper", 7, 5),
				{Rule: "fixed-wait", Classification: "demonstrated", Dimension: "runtimeEvidence", Location: assessment.Location{Line: 7, Column: 9}, Message: "A waitForTimeout call is present.", Suggestion: "wait for state", Code: "fixed-wait"},
			}},
		}}},
		{Path: "tests/b.spec.ts", Report: &assessment.Report{Tests: []assessment.Test{
			{Location: assessment.Location{Line: 2, Column: 1}, Dimensions: dimensions, Findings: []assessment.Finding{limit("nested-function", 2, 30), limit("nested-function", 3, 12)}},
		}}},
		{Path: "tests/c.spec.ts", Error: "syntax"},
	}, Summary: assessment.SuiteSummary{Files: 3, Assessed: 2, Failed: 1, Tests: 3, Findings: 6, Rules: map[string]int{"analysis-limit/unresolved-helper": 2, "analysis-limit/nested-function": 3, "fixed-wait": 1}}}

	var grouped bytes.Buffer
	writeSuiteText(&grouped, suite, false)
	for _, want := range []string{
		"file \"tests/a.spec.ts\":\ntest at 3:1: ",
		"  fixed-wait [demonstrated] at 7:9: A waitForTimeout call is present.\nanalysis limits in this file: unresolved-helper ×2, nested-function ×1 (--limits lists them)\nfile \"tests/b.spec.ts\":\n",
		"test at 2:1: quality=concern\nanalysis limits in this file: nested-function ×2 (--limits lists them)\nfile \"tests/c.spec.ts\": not assessed: syntax\n",
		"Summary: 3 files (2 assessed, 1 not assessed), 3 tests, 6 findings\n  analysis-limit/nested-function: 3\n  analysis-limit/unresolved-helper: 2\n  fixed-wait: 1\n",
	} {
		if !strings.Contains(grouped.String(), want) {
			t.Fatalf("grouped text lacks %q:\n%s", want, grouped.String())
		}
	}
	if strings.Contains(grouped.String(), "[unsupported]") {
		t.Fatalf("grouped text still lists limit locations:\n%s", grouped.String())
	}

	var listed bytes.Buffer
	writeSuiteText(&listed, suite, true)
	for _, want := range []string{
		"test at 3:1: ",
		"  analysis-limit/unresolved-helper [unsupported] at 9:3: limit\n  analysis-limit/nested-function [unsupported] at 4:20: limit\ntest at 6:1: ",
		"  analysis-limit/unresolved-helper [unsupported] at 9:3: limit\n  analysis-limit/unresolved-helper [unsupported] at 7:5: limit\n  fixed-wait [demonstrated] at 7:9: ",
		"  analysis-limit/nested-function [unsupported] at 2:30: limit\n  analysis-limit/nested-function [unsupported] at 3:12: limit\n",
	} {
		if !strings.Contains(listed.String(), want) {
			t.Fatalf("--limits text lacks %q:\n%s", want, listed.String())
		}
	}
	if strings.Contains(listed.String(), "analysis limits in this file") {
		t.Fatalf("--limits text still groups limits:\n%s", listed.String())
	}

	// The single-file report groups the same way, and its grouped counts agree
	// with its per-rule summary.
	var single bytes.Buffer
	writeAssessmentText(&single, *suite.Files[0].Report, false)
	if want := "test at 6:1: quality=concern\n  fixed-wait [demonstrated] at 7:9: A waitForTimeout call is present.\nanalysis limits in this file: unresolved-helper ×2, nested-function ×1 (--limits lists them)\nSummary: 2 tests, 4 findings\n  analysis-limit/unresolved-helper: 2\n  analysis-limit/nested-function: 1\n  fixed-wait: 1\n"; !strings.Contains(single.String(), want) {
		t.Fatalf("single-file text lacks %q:\n%s", want, single.String())
	}
}

func TestAssessGroupedLimitsCountLikeTheSummaryWhateverTheirSites(t *testing.T) {
	dimensions := map[string]string{"purpose": "unknown", "intentAlignment": "unknown", "assertionAdequacy": "unknown", "runtimeEvidence": "unknown", "engineeringQuality": "unknown"}
	limit := func(code string, line int, site *assessment.Location) assessment.Finding {
		return assessment.Finding{Rule: "analysis-limit", Classification: "unsupported", Dimension: "assertionAdequacy", Location: assessment.Location{Line: line, Column: 3}, Site: site, Message: "limit", Suggestion: "review", Code: code}
	}
	// One helper limit at 20:3 reached from three tests through different call
	// sites, one without a site, and a second location of the same code: the
	// summary counts two unresolved-helper locations, and so must the file line.
	report := assessment.Report{Tests: []assessment.Test{
		{Location: assessment.Location{Line: 1, Column: 1}, Dimensions: dimensions, Findings: []assessment.Finding{limit("unresolved-helper", 20, &assessment.Location{Line: 2, Column: 5}), limit("nested-function", 3, nil)}},
		{Location: assessment.Location{Line: 5, Column: 1}, Dimensions: dimensions, Findings: []assessment.Finding{limit("unresolved-helper", 20, &assessment.Location{Line: 6, Column: 5}), limit("unresolved-helper", 22, nil)}},
		{Location: assessment.Location{Line: 9, Column: 1}, Dimensions: dimensions, Findings: []assessment.Finding{limit("unresolved-helper", 20, &assessment.Location{Line: 10, Column: 5}), limit("unresolved-helper", 20, nil)}},
	}}
	counts, total := assessment.CountFindings(report)
	if counts["analysis-limit/unresolved-helper"] != 2 || counts["analysis-limit/nested-function"] != 1 || total != 3 {
		t.Fatalf("summary counts = %v, %d", counts, total)
	}
	var single bytes.Buffer
	writeAssessmentText(&single, report, false)
	if want := "test at 9:1\nanalysis limits in this file: unresolved-helper ×2, nested-function ×1 (--limits lists them)\nSummary: 3 tests, 3 findings\n  analysis-limit/unresolved-helper: 2\n  analysis-limit/nested-function: 1\n"; !strings.Contains(single.String(), want) {
		t.Fatalf("single-file text lacks %q:\n%s", want, single.String())
	}
	suite := assessment.SuiteReport{Version: 1, Files: []assessment.SuiteFile{{Path: "tests/a.spec.ts", Report: &report}}, Summary: assessment.SuiteSummary{Files: 1, Assessed: 1, Tests: 3, Findings: total, Rules: counts}}
	var combined bytes.Buffer
	writeSuiteText(&combined, suite, false)
	if want := "analysis limits in this file: unresolved-helper ×2, nested-function ×1 (--limits lists them)\nSummary: 1 files (1 assessed, 0 not assessed), 3 tests, 3 findings\n  analysis-limit/unresolved-helper: 2\n  analysis-limit/nested-function: 1\n"; !strings.Contains(combined.String(), want) {
		t.Fatalf("suite text lacks %q:\n%s", want, combined.String())
	}
}

func TestAssessLimitsFlagChangesTextOnly(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		if os.Getenv("NINELIVES_REQUIRE_ASSESSMENT") == "1" {
			t.Fatal("CI requires Node for assessment qualification")
		}
		t.Skip("requires Node")
	}
	root := t.TempDir()
	write := func(name, source string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte("import {test,expect} from '@playwright/test';\nimport {login} from './helpers';\n"+source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// An imported helper stays unresolved; a callback holding an assertion is
	// a nested function. A test calling the helper twice reports it once.
	write("tests/a.spec.ts", "test('one', async ({page}) => { await login(page); await login(page); });\n"+
		"test('two', async ({page}) => { await login(page); [1].forEach(x => expect(x).toBe(1)); await page.waitForTimeout(5); });\n")
	write("tests/b.spec.ts", "test('three', async ({page}) => { await login(page); expect(1).toBe(1); });\n")
	t.Chdir(root)

	run := func(args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := assessCommand(args, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
			t.Fatalf("assess %v: code=%d stderr=%q", args, code, stderr.String())
		}
		return stdout.String()
	}
	grouped := run("tests")
	for _, want := range []string{
		"file \"tests/a.spec.ts\":\n",
		"  fixed-wait [demonstrated] at 4:95: ",
		"analysis limits in this file: unresolved-helper ×2, nested-function ×1 (--limits lists them)\nfile \"tests/b.spec.ts\":\n",
		"analysis limits in this file: unresolved-helper ×1 (--limits lists them)\nLimit: ",
		"Summary: 2 files (2 assessed, 0 not assessed), 3 tests, 5 findings\n  analysis-limit/unresolved-helper: 3\n  analysis-limit/nested-function: 1\n  fixed-wait: 1\n",
	} {
		if !strings.Contains(grouped, want) {
			t.Fatalf("grouped suite text lacks %q:\n%s", want, grouped)
		}
	}
	if strings.Contains(grouped, "[unsupported]") {
		t.Fatalf("grouped suite text lists limit locations:\n%s", grouped)
	}
	listed := run("tests", "--limits")
	for _, want := range []string{
		"  analysis-limit/unresolved-helper [unsupported] at 3:39: ",
		"  analysis-limit/unresolved-helper [unsupported] at 4:39: ",
		"  analysis-limit/nested-function [unsupported] at 4:64: ",
		"file \"tests/b.spec.ts\":\ntest at 3:1\n  recognized assertions: 1 (toBe)\n  analysis-limit/unresolved-helper [unsupported] at 3:41: ",
	} {
		if !strings.Contains(listed, want) {
			t.Fatalf("--limits suite text lacks %q:\n%s", want, listed)
		}
	}
	if strings.Contains(listed, "analysis limits in this file") {
		t.Fatalf("--limits suite text still groups limits:\n%s", listed)
	}
	// --limits is a text option only; the JSON report is unchanged.
	if suite, withLimits := run("tests", "--format", "json"), run("tests", "--format", "json", "--limits"); suite != withLimits {
		t.Fatalf("suite JSON differs with --limits:\n%s\n%s", suite, withLimits)
	}
	if single, withLimits := run("tests/a.spec.ts", "--format", "json"), run("tests/a.spec.ts", "--format", "json", "--limits"); single != withLimits {
		t.Fatalf("single-file JSON differs with --limits:\n%s\n%s", single, withLimits)
	}
}

// A test's dimensions are printed only when known: five unknowns per test
// hid the findings. JSON output still carries every dimension.
func TestAssessmentTextShowsOnlyKnownDimensions(t *testing.T) {
	for dimensions, want := range map[[5]string]string{
		{"unknown", "unknown", "unknown", "unknown", "unknown"}: "",
		{"unknown", "unknown", "unknown", "unknown", "concern"}: ": quality=concern",
		{"supported", "aligned", "adequate", "passed", "ok"}:    ": purpose=supported alignment=aligned assertions=adequate runtime=passed quality=ok",
		{"", "unknown", "weak", "", ""}:                         ": assertions=weak",
	} {
		got := knownDimensions(map[string]string{"purpose": dimensions[0], "intentAlignment": dimensions[1], "assertionAdequacy": dimensions[2], "runtimeEvidence": dimensions[3], "engineeringQuality": dimensions[4]})
		if got != want {
			t.Fatalf("dimensions %v: got %q, want %q", dimensions, got, want)
		}
	}
}

const screenSpec = "import {createTargetTest} from '@9l/playwright';\n" +
	"const test = createTargetTest({});\n" +
	"test('books', async ({app}) => {\n" +
	"  await app.getByTestId('booking_join').tap();\n" +
	"  await app.getByTestId('booking_cancel').tap();\n" +
	"});\n"

func TestAssessScreensChecksTestIDsAndNamesTheScreens(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("requires Node")
	}
	dir := t.TempDir()
	spec := filepath.Join(dir, "book.spec.ts")
	screens := filepath.Join(dir, "screens")
	if os.WriteFile(spec, []byte(screenSpec), 0o600) != nil || os.Mkdir(screens, 0o700) != nil ||
		os.WriteFile(filepath.Join(screens, "home.json"), []byte(`{"platform":"android","apps":["com.example.app"],"controls":[],"testIds":{"booking_join":2}}`), 0o600) != nil {
		t.Fatal("fixture")
	}
	var stdout, stderr bytes.Buffer
	if code := assessCommand([]string{spec, "--screens", filepath.Join(screens, "*.json"), "--format", "json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	var report assessment.Report
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil || len(report.Screens) != 1 || report.Screens[0].TestIDs != 1 {
		t.Fatalf("report %v %+v", err, report.Screens)
	}
	var codes []string
	for _, f := range report.Tests[0].Findings {
		if f.Rule == "screen-test-id" {
			codes = append(codes, f.Code)
		}
	}
	if strings.Join(codes, ",") != "repeated-test-id,unobserved-test-id" {
		t.Fatalf("codes %v", codes)
	}
	stdout.Reset()
	if code := assessCommand([]string{dir, "--screens", filepath.Join(screens, "home.json")}, &stdout, &stderr); code != 0 ||
		!strings.Contains(stdout.String(), "Screen "+strconv.Quote(filepath.ToSlash(filepath.Join(screens, "home.json")))+": android, 1 test IDs, sha256 ") || !strings.Contains(stdout.String(), "screen-test-id") {
		t.Fatalf("suite text: %s", stdout.String())
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{spec, "--screens", ""}, "--screens needs a path"},
		{[]string{spec, "--screens", filepath.Join(dir, "none-*.json")}, "--screens matched no file"},
		{[]string{spec, "--screens", spec}, "not a `9l inspect"},
	} {
		stdout.Reset()
		stderr.Reset()
		if code := assessCommand(c.args, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), c.want) {
			t.Fatalf("%v: code %d %q", c.args, code, stderr.String())
		}
	}
}

// Issue #357: an assertion on the right of a logical assignment may be
// skipped, so the test is limited instead of credited as fully analyzed.
func TestAssessLimitsAnAssertionBehindALogicalAssignment(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		if os.Getenv("NINELIVES_REQUIRE_ASSESSMENT") == "1" {
			t.Fatal("CI requires Node for assessment qualification")
		}
		t.Skip("requires Node")
	}
	assess := func(body string) string {
		t.Helper()
		spec := filepath.Join(t.TempDir(), "assign.spec.ts")
		source := "import {test,expect} from '@playwright/test';\n" +
			"test('a', async ({page}) => {\n" + body + "});\n"
		if err := os.WriteFile(spec, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		if code := assessCommand([]string{spec, "--limits"}, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
			t.Fatalf("assessment failed: code=%d stderr=%q", code, stderr.String())
		}
		return stdout.String()
	}
	limited := assess("  let ok = await page.isVisible('#saved');\n" +
		"  ok ||= await expect(page.getByRole('status')).toHaveText('Saved');\n")
	if !strings.Contains(limited, "  analysis-limit/conditional-flow [unsupported] at 4:3: ") {
		t.Fatalf("a skippable assertion was credited without a limit:\n%s", limited)
	}
	credited := assess("  let n = await page.locator('li').count();\n" +
		"  n ||= 1;\n" +
		"  await expect(page.getByRole('status')).toHaveText(String(n));\n")
	if strings.Contains(credited, "conditional-flow") {
		t.Fatalf("an assignment between reads was reported as a limit:\n%s", credited)
	}
}

// Issue #141: a limit reached inside a same-file helper names the test's call
// in the text report, and flow that cannot skip an assertion is no limit.
func TestAssessTextNamesTheCallThatReachedAHelperLimit(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		if os.Getenv("NINELIVES_REQUIRE_ASSESSMENT") == "1" {
			t.Fatal("CI requires Node for assessment qualification")
		}
		t.Skip("requires Node")
	}
	spec := filepath.Join(t.TempDir(), "helper.spec.ts")
	source := "import {test,expect} from '@playwright/test';\n" +
		"function wrapper(page) { return seed(page); }\n" +
		"test('a', async ({page}) => {\n" +
		"  try { await wrapper(page); } finally { await page.close(); }\n" +
		"  const n = a !== b && b > 0 ? a ?? 1 : 2;\n" +
		"  await expect(page).toHaveURL(`/${n}`);\n" +
		"});\n"
	if err := os.WriteFile(spec, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := assessCommand([]string{spec, "--limits"}, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("assessment failed: code=%d stderr=%q", code, stderr.String())
	}
	text := stdout.String()
	if !strings.Contains(text, "  analysis-limit/unresolved-helper [unsupported] at 2:33 via 4:15: ") || strings.Contains(text, "conditional-flow") {
		t.Fatalf("helper limit without its call site, or a false branch limit:\n%s", text)
	}
}
