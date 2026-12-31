package assessment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const contractJSON = `{"version":1,"requirements":[{"id":"checkout-order","reference":"requirements/checkout","revision":"1","expectedOutcomes":[{"id":"order-count","description":"Exactly one order"},{"id":"order-items","description":"Selected items"}]},{"id":"confirmation","reference":"requirements/confirmation","revision":"1","expectedOutcomes":[{"id":"confirmation","description":"Confirmation is displayed"}]}]}`

func TestRequirementChangesBannerAssessment(t *testing.T) {
	c, err := ParseContract([]byte(contractJSON))
	if err != nil {
		t.Fatal(err)
	}
	fact := Fact{Location: Location{Line: 1, Column: 1}, Requirements: []string{"checkout-order"}, Assertions: []Assertion{{Location: Location{Line: 2, Column: 1}, Outcomes: []string{"confirmation"}}}}
	report := Build([]byte("source"), []byte(contractJSON), c, Facts{Compiler: "5.9.3", Tests: []Fact{fact}})
	if report.Tests[0].Dimensions["intentAlignment"] != "concern" || len(report.Tests[0].Findings) != 2 {
		t.Fatalf("missing requirement gaps: %+v", report.Tests[0])
	}
	for _, f := range report.Tests[0].Findings {
		if f.Classification != "suspected" {
			t.Fatal("static gap claimed as proof")
		}
	}
	fact.Requirements = []string{"confirmation"}
	report = Build([]byte("source"), []byte(contractJSON), c, Facts{Compiler: "5.9.3", Tests: []Fact{fact}})
	if len(report.Tests[0].Findings) != 0 || report.Tests[0].Dimensions["purpose"] != "supported" || report.Tests[0].Dimensions["assertionAdequacy"] != "unknown" || report.Tests[0].Dimensions["intentAlignment"] != "unknown" {
		t.Fatal("declared mapping promoted to proof")
	}
	if report.Execution != "not_run" || report.Tests[0].Dimensions["runtimeEvidence"] != "unknown" {
		t.Fatal("invented execution")
	}
}

func TestOutcomesMappedBySiblingTestsCoverTheRequirement(t *testing.T) {
	c, err := ParseContract([]byte(contractJSON))
	if err != nil {
		t.Fatal(err)
	}
	// Two tests share the requirement; each maps one of its outcomes.
	count := Fact{Location: Location{Line: 1, Column: 1}, Requirements: []string{"checkout-order"}, Assertions: []Assertion{{Location: Location{Line: 2, Column: 1}, Outcomes: []string{"order-count"}}}}
	items := Fact{Location: Location{Line: 4, Column: 1}, Requirements: []string{"checkout-order"}, Assertions: []Assertion{{Location: Location{Line: 5, Column: 1}, Outcomes: []string{"order-items"}}}}
	report := Build([]byte("source"), []byte(contractJSON), c, Facts{Compiler: "5.9.3", Tests: []Fact{count, items}})
	for _, test := range report.Tests {
		if len(test.Findings) != 0 || test.Dimensions["intentAlignment"] != "unknown" {
			t.Fatalf("sibling mapping not credited: %+v", test)
		}
	}
	// The second test now maps none of the requirement's outcomes, so it is
	// reported for every outcome; the first is reported only for the outcome
	// mapped nowhere in the file. Each requirement/outcome pair counts once.
	items.Assertions[0].Outcomes = []string{"confirmation"}
	report = Build([]byte("source"), []byte(contractJSON), c, Facts{Compiler: "5.9.3", Tests: []Fact{count, items}})
	var got []string
	for _, test := range report.Tests {
		if test.Dimensions["intentAlignment"] != "concern" {
			t.Fatalf("unmapped outcome not reported: %+v", test)
		}
		for _, f := range test.Findings {
			got = append(got, f.Rule+":"+f.Outcome)
		}
	}
	if strings.Join(got, " ") != "unmapped-outcome:order-items unmapped-outcome:order-count unmapped-outcome:order-items" {
		t.Fatalf("unexpected mapping findings %v", got)
	}
	// The second test's own defect counts per outcome; the outcome mapped
	// nowhere counts once.
	if counts, total := CountFindings(report); total != 3 || counts["unmapped-outcome/"+CodeMapsNoOutcome] != 2 || counts["unmapped-outcome/"+CodeUnmappedInFile] != 1 {
		t.Fatalf("unmapped outcomes counted %v (%d)", counts, total)
	}
}

func TestDisabledOrUnrelatedTestsLendNoOutcomeCoverage(t *testing.T) {
	c, err := ParseContract([]byte(contractJSON))
	if err != nil {
		t.Fatal(err)
	}
	disabled, enabled := true, false
	runs := Fact{Location: Location{Line: 1, Column: 1}, Requirements: []string{"checkout-order"}, Disabled: &enabled, Assertions: []Assertion{{Location: Location{Line: 2, Column: 1}, Outcomes: []string{"order-count"}}}}
	skipped := Fact{Location: Location{Line: 4, Column: 1}, Requirements: []string{"checkout-order"}, Disabled: &disabled, Assertions: []Assertion{{Location: Location{Line: 5, Column: 1}, Outcomes: []string{"order-items"}}}}
	unrelated := Fact{Location: Location{Line: 7, Column: 1}, Requirements: []string{}, Disabled: &enabled, Assertions: []Assertion{{Location: Location{Line: 8, Column: 1}, Outcomes: []string{"order-items"}}}}
	report := Build([]byte("source"), []byte(contractJSON), c, Facts{Compiler: "5.9.3", Tests: []Fact{runs, skipped, unrelated}})
	var got []string
	for _, f := range report.Tests[0].Findings {
		got = append(got, f.Code+":"+f.Outcome)
	}
	if strings.Join(got, " ") != CodeUnmappedInFile+":order-items" {
		t.Fatalf("a skipped or unrelated mapping covered the running test: %v", got)
	}
}

func TestConditionalSkipsOnlyExcludePreExecutionCoverageLenders(t *testing.T) {
	c, err := ParseContract([]byte(contractJSON))
	if err != nil {
		t.Fatal(err)
	}
	enabled := false
	runs := Fact{Location: Location{Line: 1, Column: 1}, Requirements: []string{"checkout-order"}, Disabled: &enabled, Assertions: []Assertion{{Location: Location{Line: 2, Column: 1}, Outcomes: []string{"order-count"}}}}
	lender := Fact{Location: Location{Line: 4, Column: 1}, Requirements: []string{"checkout-order"}, Disabled: &enabled, Assertions: []Assertion{{Location: Location{Line: 5, Column: 1}, Outcomes: []string{"order-items"}}}, ConditionalSkips: []ConditionalSkip{{Location: Location{Line: 6, Column: 1}}}}

	report := Build([]byte("source"), []byte(contractJSON), c, Facts{Compiler: "5.9.3", Tests: []Fact{runs, lender}})
	if !hasFinding(report.Tests[0], CodeUnmappedInFile, "order-items") {
		t.Fatal("pre-execution conditional skip lent outcome coverage")
	}

	lender.ConditionalSkips[0].AfterExecution = true
	report = Build([]byte("source"), []byte(contractJSON), c, Facts{Compiler: "5.9.3", Tests: []Fact{runs, lender}})
	if hasFinding(report.Tests[0], CodeUnmappedInFile, "order-items") {
		t.Fatal("after-hook modifier prevented a test body from lending coverage")
	}
}

func hasFinding(test Test, code, outcome string) bool {
	for _, finding := range test.Findings {
		if finding.Code == code && finding.Outcome == outcome {
			return true
		}
	}
	return false
}

func TestEachTestThatMapsNoOutcomeCountsSeparately(t *testing.T) {
	c, err := ParseContract([]byte(contractJSON))
	if err != nil {
		t.Fatal(err)
	}
	first := Fact{Location: Location{Line: 1, Column: 1}, Requirements: []string{"checkout-order"}, Assertions: []Assertion{{Location: Location{Line: 2, Column: 1}}}}
	second := Fact{Location: Location{Line: 4, Column: 1}, Requirements: []string{"checkout-order"}, Assertions: []Assertion{{Location: Location{Line: 5, Column: 1}}}}
	report := Build([]byte("source"), []byte(contractJSON), c, Facts{Compiler: "5.9.3", Tests: []Fact{first, second}})
	outcomes := 0
	for _, r := range c.Requirements {
		if r.ID == "checkout-order" {
			outcomes = len(r.ExpectedOutcomes)
		}
	}
	if counts, total := CountFindings(report); counts["unmapped-outcome/"+CodeMapsNoOutcome] != 2*outcomes || total != 2*outcomes {
		t.Fatalf("two tests that map nothing counted as %v (%d), want %d", counts, total, 2*outcomes)
	}
}

func requireNode(t *testing.T) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("NINELIVES_REQUIRE_ASSESSMENT") == "1" {
			t.Fatal("CI requires Node for assessment qualification")
		}
		t.Skip("requires Node")
	}
	return node
}

func TestBundledParserIgnoresConsumerDependenciesAndHooks(t *testing.T) {
	requireNode(t)
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("TMPDIR", dir)
	// These are controlled fixtures, not real credentials or user configuration.
	poison := `require('node:fs').writeFileSync('executed', 'unexpected'); throw Error('must not load consumer code');`
	module := filepath.Join(dir, "node_modules", "typescript")
	if err := os.MkdirAll(module, 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		filepath.Join(module, "package.json"): `{"version":"7.0.2","main":"index.js"}`,
		filepath.Join(module, "index.js"):     poison,
		filepath.Join(dir, "hook.cjs"):        poison,
	} {
		if err := os.WriteFile(name, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("NODE_OPTIONS", "--require="+filepath.Join(dir, "hook.cjs"))
	t.Setenv("NODE_PATH", filepath.Join(dir, "node_modules"))
	source := []byte("import {test,expect} from '@playwright/test'; import './missing'; throw Error('do not execute');\n" +
		"for (const name of ['one','two']) { test(`case ${name}`, () => { expect(1).toBe(1); }); }")
	report, err := Assess(context.Background(), source, []byte(contractJSON), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if report.Version != 3 || report.Policy != Policy || report.Compiler != parserVersion || len(report.Tests) != 1 || report.Execution != "not_run" || report.Completeness != "partial" {
		t.Fatal("bundled parser qualification failed")
	}
	if len(report.Tests[0].Findings) != 1 || report.Tests[0].Findings[0].Code != "declaration-generation" || report.Tests[0].Dimensions["assertionAdequacy"] != "unknown" {
		t.Fatal("parameterized callback lost its assertion or invented coverage")
	}
	if _, err := os.Stat(filepath.Join(dir, "executed")); !os.IsNotExist(err) {
		t.Fatal("consumer code executed")
	}
	leftovers, err := filepath.Glob(filepath.Join(dir, "9lives-assessment-parser-*"))
	if err != nil || len(leftovers) != 0 {
		t.Fatal("private parser directory leaked")
	}
}

func TestUnsupportedAnalysisDoesNotInventMissingAssertions(t *testing.T) {
	c, _ := ParseContract([]byte(contractJSON))
	for code := range analysisLimits {
		fact := Fact{Location: Location{Line: 1, Column: 1}, Unsupported: true, Limits: []AnalysisLimit{{Location: Location{Line: 1, Column: 1}, Code: code}}}
		report := Build([]byte("source"), []byte(contractJSON), c, Facts{Tests: []Fact{fact}})
		if len(report.Tests[0].Findings) != 1 || report.Tests[0].Findings[0].Code != code || report.Tests[0].Dimensions["assertionAdequacy"] != "unknown" {
			t.Fatal("unsupported syntax was labeled assertion-free")
		}
	}
}

func TestAssessmentAcceptsJavaScriptLineSeparators(t *testing.T) {
	requireNode(t)
	for _, separator := range []string{"\u2028", "\u2029"} {
		source := []byte("import {test, expect} from '@playwright/test'; " +
			"test('separator', () => { expect(1).toBe(1);" + separator + "});")
		report, err := Assess(context.Background(), source, nil, Options{Path: "separator.spec.ts"})
		if err != nil || len(report.Tests) != 1 || report.Tests[0].Assertions.Count != 1 {
			t.Fatalf("separator %U: %+v, %v", []rune(separator), report, err)
		}
	}
}

func TestAssessmentSafeDiagnostics(t *testing.T) {
	requireNode(t)
	for _, test := range []struct{ name, source, path, code string }{
		{"syntax", "import {test} from '@playwright/test'; test(", "", "syntax"},
		{"javascript syntax", "import {test} from '@playwright/test'; test(", "x.spec.js", "syntax"},
		{"typescript in javascript", "import {test} from '@playwright/test';\nconst n: string = 'x';\ntest('x', () => {});", "tests/typed.spec.js", "typescript-in-javascript"},
		{"typescript in module javascript", "import {test} from '@playwright/test';\nconst n: string = 'x';\ntest('x', () => {});", "typed.spec.MJS", "typescript-in-javascript"},
		{"annotation", "import {test} from '@playwright/test';\n// @9l-requirement invalid/identifier\ntest('x', () => {});", "", "annotation"},
		{"limit", "import {test} from '@playwright/test';" + strings.Repeat("test('x', () => {});", 257), "", "limit"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := Assess(context.Background(), []byte(test.source), []byte(contractJSON), Options{Path: test.path})
			assertDiagnostic(t, err, test.code)
		})
	}
	t.Run("javascript and typescript specs are assessed", func(t *testing.T) {
		spec := "import {test, expect} from '@playwright/test';\nconst El = () => <div/>;\ntest('x', async ({page}) => { await expect(page.getByRole('status')).toBeVisible(); });"
		typed := "import {test, expect} from '@playwright/test';\nconst n: string = 'x';\ntest('x', async ({page}) => { await expect(page.getByRole('status')).toBeVisible(); });"
		for _, c := range []struct{ source, path string }{{spec, "a.spec.js"}, {spec, "a.spec.jsx"}, {spec, "a.spec.cjs"}, {typed, "a.spec.ts"}, {typed, "a.spec.tsx"}, {typed, "a.spec.mts"}, {typed, ""}} {
			report, err := Assess(context.Background(), []byte(c.source), nil, Options{Path: c.path})
			if err != nil || len(report.Tests) != 1 || len(report.Tests[0].Findings) != 0 {
				t.Fatalf("%s: %v %+v", c.path, err, report.Tests)
			}
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := Assess(ctx, []byte("const a = 1;"), []byte(contractJSON), Options{})
		assertDiagnostic(t, err, "cancelled")
	})
	t.Run("missing node", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		_, err := Assess(context.Background(), []byte("const a = 1;"), []byte(contractJSON), Options{})
		assertDiagnostic(t, err, "node-unavailable")
	})
}

func assertDiagnostic(t *testing.T, err error, code string) {
	t.Helper()
	var diagnostic *Error
	if !errors.As(err, &diagnostic) || diagnostic.Code != code || err.Error() != "assessment ["+code+"]: "+diagnostics[code] {
		t.Fatalf("unexpected sanitized diagnostic; wanted %s", code)
	}
}

// generous is the budget for helper runs whose outcome does not depend on
// time: Node startup under the race detector on a loaded runner has exceeded
// one second, which turned an expected diagnostic into a timeout.
const generous = 10 * time.Second

func TestHelperFailureModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture; Windows process ownership is tested separately")
	}
	node := requireNode(t)
	parser, cleanup, err := materializeParser(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	c, _ := ParseContract([]byte(contractJSON))
	t.Run("missing parser", func(t *testing.T) {
		_, _, err := assessWithHelper(context.Background(), []byte("const a=1;"), []byte(contractJSON), c, Options{}, filepath.Join(t.TempDir(), "missing.cjs"), generous)
		assertDiagnostic(t, err, "parser-unavailable")
	})
	for _, test := range []struct {
		name, program, code string
		timeout             time.Duration
	}{
		{"timeout", "setInterval(() => {}, 1000)", "timeout", 200 * time.Millisecond},
		{"overflow", "process.stdout.write('x'.repeat(2*1024*1024))", "output-limit", generous},
		{"malformed", "process.stdout.write('{}')", "invalid-evidence", generous},
		{"failed", "process.stderr.write('private fixture diagnostic'); process.exit(2)", "helper-failed", generous},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			program := filepath.Join(dir, "fake.cjs")
			if err := os.WriteFile(program, []byte(test.program), 0600); err != nil {
				t.Fatal(err)
			}
			// Trusted test paths, quoted for /bin/sh; no environment values or
			// user-provided text enter this wrapper.
			quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
			wrapper := "#!/bin/sh\nexec " + quote(node) + " " + quote(program) + "\n"
			if err := os.WriteFile(filepath.Join(dir, "node"), []byte(wrapper), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			_, _, err := assessWithHelper(context.Background(), []byte("const a=1;"), []byte(contractJSON), c, Options{}, parser, test.timeout)
			assertDiagnostic(t, err, test.code)
		})
	}
}

func TestAnalyzerOutputLimitCannotBeBypassedByCopy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	output := &boundedOutput{cancel: cancel}
	if _, err := io.Copy(output, strings.NewReader(strings.Repeat("x", MaxSource+1))); err == nil || !output.overflow || ctx.Err() == nil || len(output.Bytes()) > MaxSource {
		t.Fatal("helper output escaped its bound or cancellation")
	}
}

func TestMissingIntentAndSourceProvenance(t *testing.T) {
	c, _ := ParseContract([]byte(contractJSON))
	a := Build([]byte("a"), []byte(contractJSON), c, Facts{Tests: []Fact{{Location: Location{Line: 1, Column: 1}}}})
	b := Build([]byte("b"), []byte(contractJSON), c, Facts{})
	if a.SourceSHA256 == b.SourceSHA256 || a.Tests[0].Dimensions["purpose"] != "unknown" || a.Tests[0].Findings[0].Classification != "suspected" {
		t.Fatal("missing intent or provenance lost")
	}
}

func TestInvalidContracts(t *testing.T) {
	for _, raw := range []string{
		strings.Replace(contractJSON, `"version":1`, `"version":1,"version":1`, 1),
		contractJSON + ` {}`, strings.Replace(contractJSON, `"version":1`, `"version":2`, 1),
		strings.Replace(contractJSON, `"revision":"1"`, `"revision":null`, 1),
		strings.Replace(contractJSON, `"order-items"`, `"order-count"`, 1),
		strings.Replace(contractJSON, `"id":"confirmation","description"`, `"id":"order-count","description"`, 1),
		strings.Replace(contractJSON, `"reference":`, `"extra":`, 1),
		`{"version":1,"requirements":[]}`,
	} {
		if _, err := ParseContract([]byte(raw)); err == nil {
			t.Fatal("accepted malformed contract")
		}
	}
}

func TestDisabledTestIsAnEngineeringConcernWithoutRuntimeProof(t *testing.T) {
	c, _ := ParseContract([]byte(contractJSON))
	disabled := true
	fact := Fact{Location: Location{Line: 1, Column: 1}, Requirements: []string{"confirmation"}, Disabled: &disabled, Assertions: []Assertion{{Location: Location{Line: 2, Column: 1}, Outcomes: []string{"confirmation"}}}}
	report := Build([]byte("source"), []byte(contractJSON), c, Facts{Tests: []Fact{fact}})
	test := report.Tests[0]
	if len(test.Findings) != 1 || test.Findings[0].Rule != "disabled-test" || test.Findings[0].Classification != "demonstrated" || test.Dimensions["engineeringQuality"] != "concern" {
		t.Fatalf("disabled test lost: %+v", test)
	}
	if report.Execution != "not_run" || test.Dimensions["runtimeEvidence"] != "unknown" || test.Dimensions["intentAlignment"] != "unknown" {
		t.Fatal("disabled syntax invented behavioral proof")
	}
}

func TestRejectForeignAndIncompleteFacts(t *testing.T) {
	f := Facts{Version: helperVersion, Compiler: "5.9.3", Tests: []Fact{{Location: Location{Line: 9, Column: 1}, Requirements: []string{}, Assertions: []Assertion{}, Sleeps: []Sleep{}, Hazards: []Hazard{}, TestIDs: []TestID{}, ConditionalSkips: []ConditionalSkip{}, Disabled: new(bool), Limits: []AnalysisLimit{}, AfterHookFails: []AfterHookFail{}, EarlyExits: []EarlyExit{}}}}
	if validFacts(f, []byte("x"), false) {
		t.Fatal("foreign location accepted")
	}
	f.Tests[0].Location = Location{Line: 1, Column: 1}
	if !validFacts(f, []byte("x"), false) {
		t.Fatal("valid facts rejected")
	}
	for _, limits := range [][]AnalysisLimit{
		nil,
		{{Location: Location{Line: 1, Column: 1}, Code: "unknown"}},
		{{Location: Location{Line: 9, Column: 1}, Code: "dynamic-callback"}},
		{{Location: Location{Line: 1, Column: 1}, Code: "dynamic-callback"}, {Location: Location{Line: 1, Column: 1}, Code: "dynamic-callback"}},
		{{Location: Location{Line: 1, Column: 1}, Site: &Location{Line: 9, Column: 1}, Code: "unresolved-helper"}},
	} {
		f.Tests[0].Limits = limits
		f.Tests[0].Unsupported = len(limits) > 0
		if validFacts(f, []byte("x"), false) {
			t.Fatal("invalid limit evidence accepted")
		}
	}
	f.Tests[0].Limits = []AnalysisLimit{}
	f.Tests[0].Unsupported = true
	if validFacts(f, []byte("x"), false) {
		t.Fatal("unsupported flag without reason accepted")
	}
	f.Tests[0].Unsupported = false
	f.Tests[0].Disabled = nil
	if validFacts(f, []byte("x"), false) {
		t.Fatal("missing disabled state accepted")
	}
	f.Tests[0].Disabled = new(bool)
	f.Tests[0].Assertions = []Assertion{{Location: Location{Line: 1, Column: 1}, Matcher: "toBe"}}
	origin := Location{Line: 1, Column: 1, EndLine: 1, SpanSHA256: digest([]byte("x"))}
	exit := EarlyExit{Location: origin, Origin: origin, Kind: "return", Condition: "count === 0", Assertions: 1}
	for _, exits := range [][]EarlyExit{
		nil,
		{exit, exit},
		{{Location: exit.Location, Kind: "return", Condition: "flag", Assertions: 1}},
		{{Location: exit.Location, Origin: Location{Line: 1, Column: 2, EndLine: 1, SpanSHA256: origin.SpanSHA256}, Kind: "return", Condition: "flag", Assertions: 1}},
		{{Location: Location{Source: "helper.ts", Line: 1, Column: 1}, Origin: origin, Kind: "return", Condition: "flag", Assertions: 1}},
		{{Location: exit.Location, Origin: origin, Kind: "continue", Condition: "flag", Assertions: 1}},
		{{Location: exit.Location, Origin: origin, Kind: "return", Condition: "flag\n", Assertions: 1}},
		{{Location: exit.Location, Origin: origin, Kind: "break", Condition: "flag", Assertions: 2}},
	} {
		f.Tests[0].EarlyExits = exits
		if validFacts(f, []byte("x"), false) {
			t.Fatal("invalid early exit evidence accepted")
		}
	}
	f.Tests[0].EarlyExits = []EarlyExit{exit}
	if !validFacts(f, []byte("x"), false) {
		t.Fatal("valid early exit evidence rejected")
	}
	f.Tests = append(f.Tests, f.Tests[0])
	if validFacts(f, []byte("x"), false) {
		t.Fatal("duplicate test accepted")
	}
	if validFacts(Facts{Version: helperVersion, Compiler: "5.9.3"}, []byte("x"), false) {
		t.Fatal("missing inventory accepted")
	}
}

func TestWithoutContractRunsCodeChecksOnly(t *testing.T) {
	fact := Fact{Location: Location{Line: 1, Column: 1}, Requirements: []string{"checkout-order"}, Sleeps: []Sleep{{Location: Location{Line: 2, Column: 1}}}}
	report := Build([]byte("source"), nil, Contract{}, Facts{Tests: []Fact{fact}})
	test := report.Tests[0]
	var rules []string
	for _, f := range test.Findings {
		rules = append(rules, f.Rule)
	}
	if strings.Join(rules, ",") != "no-direct-assertion,fixed-wait" {
		t.Fatalf("unexpected findings without a contract: %v", rules)
	}
	if test.Dimensions["purpose"] != "unknown" || report.RequirementsSHA256 != "" || !strings.Contains(strings.Join(report.Limits, "\n"), "No requirement contract was supplied") {
		t.Fatalf("unchecked requirements reported as checked: %+v", report)
	}
}

func TestEveryFindingCarriesACode(t *testing.T) {
	c, _ := ParseContract([]byte(contractJSON))
	disabled := true
	fact := Fact{Location: Location{Line: 1, Column: 1}, Requirements: []string{"checkout-order", "missing"}, Sleeps: []Sleep{{Location: Location{Line: 2, Column: 1}}}, ConditionalSkips: []ConditionalSkip{{Location: Location{Line: 3, Column: 1}}, {Location: Location{Line: 3, Column: 5}, Environment: true}}, AfterHookFails: []AfterHookFail{{Location: Location{Line: 3, Column: 9}}}, Disabled: &disabled, Exclusive: true,
		Assertions: []Assertion{{Location: Location{Line: 4, Column: 1}, Unawaited: true, Absence: true, AfterWait: true}}, Unsupported: true, Limits: []AnalysisLimit{{Location: Location{Line: 5, Column: 1}, Code: "unresolved-helper"}}}
	report := Build([]byte("source"), []byte(contractJSON), c, Facts{Tests: []Fact{fact}})
	seen := map[string]bool{}
	for _, f := range report.Tests[0].Findings {
		want := f.Rule
		switch f.Rule {
		case "analysis-limit":
			want = "unresolved-helper"
		case "unmapped-outcome":
			want = CodeMapsNoOutcome
		}
		if f.Code != want {
			t.Fatalf("finding %s has code %q", f.Rule, f.Code)
		}
		seen[f.Rule] = true
	}
	for _, rule := range []string{"analysis-limit", "unknown-requirement", "unmapped-outcome", "unawaited-assertion", "fixed-wait", "exclusive-test", "disabled-test", "conditional-skip", "environment-skip", "after-hook-fail", "absence-after-wait"} {
		if !seen[rule] {
			t.Fatalf("fixture did not exercise %s", rule)
		}
	}
}

func TestConditionalSkipIsInformationalAndNotDisabled(t *testing.T) {
	fact := Fact{Location: Location{Line: 1, Column: 1}, Disabled: new(bool), Assertions: []Assertion{{Location: Location{Line: 2, Column: 1}}}, ConditionalSkips: []ConditionalSkip{{Location: Location{Line: 3, Column: 1}}}}
	test := Build([]byte("source"), nil, Contract{}, Facts{Tests: []Fact{fact}}).Tests[0]
	if len(test.Findings) != 1 || test.Findings[0].Rule != "conditional-skip" || test.Findings[0].Classification != "informational" || test.Findings[0].Location != (Location{Line: 3, Column: 1}) {
		t.Fatalf("conditional skip misreported: %+v", test.Findings)
	}
	if test.Dimensions["engineeringQuality"] != "unknown" {
		t.Fatal("informational finding raised a concern")
	}
	fact.ConditionalSkips[0].AfterExecution = true
	test = Build([]byte("source"), nil, Contract{}, Facts{Tests: []Fact{fact}}).Tests[0]
	if len(test.Findings) != 1 || !strings.Contains(test.Findings[0].Message, "after the test body") || strings.Contains(test.Findings[0].Suggestion, "does not protect") {
		t.Fatalf("after-hook skip misrepresented body execution: %+v", test.Findings)
	}
	fact.ConditionalSkips[0].Environment = true
	test = Build([]byte("source"), nil, Contract{}, Facts{Tests: []Fact{fact}}).Tests[0]
	if len(test.Findings) != 1 || test.Findings[0].Rule != "environment-skip" || !strings.Contains(test.Findings[0].Message, "after the test body") {
		t.Fatalf("environment-dependent after-hook skip misrepresented body execution: %+v", test.Findings)
	}
}

// An after-hook test.fail() is a concern: unconditional, it is demonstrated;
// with a condition or under a branch, suspected. It does not disable the test
// or stop its body from lending coverage, since the body runs first.
func TestAfterHookFailIsAConcern(t *testing.T) {
	fact := Fact{Location: Location{Line: 1, Column: 1}, Disabled: new(bool), Assertions: []Assertion{{Location: Location{Line: 2, Column: 1}}}, AfterHookFails: []AfterHookFail{{Location: Location{Line: 3, Column: 1}}}}
	test := Build([]byte("source"), nil, Contract{}, Facts{Tests: []Fact{fact}}).Tests[0]
	if len(test.Findings) != 1 || test.Findings[0].Rule != "after-hook-fail" || test.Findings[0].Code != "after-hook-fail" || test.Findings[0].Classification != "demonstrated" || test.Findings[0].Location != (Location{Line: 3, Column: 1}) {
		t.Fatalf("after-hook test.fail() misreported: %+v", test.Findings)
	}
	if test.Dimensions["engineeringQuality"] != "concern" || !strings.Contains(test.Findings[0].Message, "exits 0") {
		t.Fatalf("after-hook test.fail() did not raise a concern: %+v", test)
	}
	fact.AfterHookFails[0].Conditional = true
	test = Build([]byte("source"), nil, Contract{}, Facts{Tests: []Fact{fact}}).Tests[0]
	if len(test.Findings) != 1 || test.Findings[0].Rule != "after-hook-fail" || test.Findings[0].Classification != "suspected" || !strings.Contains(test.Findings[0].Message, "when it applies") {
		t.Fatalf("conditional after-hook test.fail() misreported: %+v", test.Findings)
	}
}

func TestTitlesAndConditionalSkipEvidenceAreValidated(t *testing.T) {
	f := Facts{Version: helperVersion, Compiler: "5.9.3", Tests: []Fact{{Location: Location{Line: 1, Column: 1}, Title: "checkout", Requirements: []string{}, Assertions: []Assertion{}, Sleeps: []Sleep{}, Hazards: []Hazard{}, TestIDs: []TestID{}, ConditionalSkips: []ConditionalSkip{}, Disabled: new(bool), Limits: []AnalysisLimit{}, AfterHookFails: []AfterHookFail{}, EarlyExits: []EarlyExit{}}}}
	if validFacts(f, []byte("x"), false) || !validFacts(f, []byte("x"), true) {
		t.Fatal("title accepted without a request or rejected with one")
	}
	f.Tests[0].Title = strings.Repeat("x", 1025)
	if validFacts(f, []byte("x"), true) {
		t.Fatal("oversized title accepted")
	}
	f.Tests[0].Title = ""
	f.Tests[0].ConditionalSkips = []ConditionalSkip{{Location: Location{Line: 9, Column: 1}}}
	if validFacts(f, []byte("x"), false) {
		t.Fatal("foreign conditional skip accepted")
	}
	f.Tests[0].ConditionalSkips = []ConditionalSkip{{Location: Location{Line: 1, Column: 1}}, {Location: Location{Line: 1, Column: 1}, Environment: true}}
	if validFacts(f, []byte("x"), false) {
		t.Fatal("duplicate conditional skip accepted")
	}
	f.Tests[0].ConditionalSkips = nil
	if validFacts(f, []byte("x"), false) {
		t.Fatal("missing conditional skips accepted")
	}
}

func TestSharedConditionalSkipsCountOnceTowardTheLimit(t *testing.T) {
	source := []byte(strings.Repeat("xxxxxxxx\n", 256))
	guards := []ConditionalSkip{{Location: Location{Line: 1, Column: 1}}, {Location: Location{Line: 2, Column: 1}}, {Location: Location{Line: 3, Column: 1}}, {Location: Location{Line: 4, Column: 1}}, {Location: Location{Line: 5, Column: 1}}}
	f := Facts{Version: helperVersion, Compiler: "5.9.3", Tests: []Fact{}}
	for line := 10; line < 210; line++ {
		assertions := make([]Assertion, 6)
		for i := range assertions {
			assertions[i] = Assertion{Location: Location{Line: line, Column: i + 2}, Outcomes: []string{}, Matcher: "toBe"}
		}
		f.Tests = append(f.Tests, Fact{Location: Location{Line: line, Column: 1}, Requirements: []string{}, Assertions: assertions, Sleeps: []Sleep{}, Hazards: []Hazard{}, TestIDs: []TestID{}, ConditionalSkips: guards, Disabled: new(bool), Limits: []AnalysisLimit{}, AfterHookFails: []AfterHookFail{}, EarlyExits: []EarlyExit{}})
	}
	if !validFacts(f, source, false) {
		t.Fatal("shared modifiers counted once per test")
	}
	many := make([]ConditionalSkip, 17)
	for i := range many {
		many[i] = ConditionalSkip{Location: Location{Line: i + 1, Column: 1}}
	}
	f.Tests = f.Tests[:1]
	f.Tests[0].ConditionalSkips = many
	if validFacts(f, source, false) {
		t.Fatal("more than 16 modifiers on one test accepted")
	}
}

func TestAssessSuiteGuardWithoutContract(t *testing.T) {
	requireNode(t)
	source := []byte("import {test,expect} from '@playwright/test';\n" +
		"test.describe('weekday flows', () => {\n" +
		"  test.skip(isWeekend(), 'Only meaningful on business days');\n" +
		"  test('shows today', async ({page}) => { await expect(page.getByRole('heading', {name: 'Today'})).toBeVisible(); });\n" +
		"});\n")
	for _, titles := range []bool{false, true} {
		report, err := Assess(context.Background(), source, nil, Options{Titles: titles})
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Tests) != 1 || report.RequirementsSHA256 != "" {
			t.Fatalf("guard became a test or a contract was invented: %+v", report)
		}
		test := report.Tests[0]
		if len(test.Findings) != 1 || test.Findings[0].Rule != "conditional-skip" || test.Findings[0].Line != 3 {
			t.Fatalf("suite guard misreported: %+v", test.Findings)
		}
		if want := map[bool]string{false: "", true: "shows today"}[titles]; test.Title != want {
			t.Fatalf("title %q with titles=%v", test.Title, titles)
		}
	}
}

func TestEnvironmentSkipIsASuspectedConcern(t *testing.T) {
	fact := Fact{Location: Location{Line: 1, Column: 1}, Disabled: new(bool), Assertions: []Assertion{{Location: Location{Line: 2, Column: 1}}}, ConditionalSkips: []ConditionalSkip{{Location: Location{Line: 3, Column: 1}, Environment: true}}}
	test := Build([]byte("source"), nil, Contract{}, Facts{Tests: []Fact{fact}}).Tests[0]
	if len(test.Findings) != 1 || test.Findings[0].Rule != "environment-skip" || test.Findings[0].Code != "environment-skip" || test.Findings[0].Classification != "suspected" || test.Findings[0].Location != (Location{Line: 3, Column: 1}) {
		t.Fatalf("environment skip misreported: %+v", test.Findings)
	}
	if test.Dimensions["engineeringQuality"] != "concern" {
		t.Fatal("environment-dependent skip raised no concern")
	}
}

func TestAbsenceAfterWaitIsASuspectedAdequacyConcern(t *testing.T) {
	fact := Fact{Location: Location{Line: 1, Column: 1}, Disabled: new(bool),
		Sleeps: []Sleep{{Location: Location{Line: 2, Column: 3}}, {Location: Location{Line: 5, Column: 3}}, {Location: Location{Line: 8, Column: 3}}, {Location: Location{Line: 9, Column: 3}}},
		// The analyzer marks the first assertion after a wait in execution order.
		Assertions: []Assertion{
			{Location: Location{Line: 3, Column: 3}, Absence: true, AfterWait: true},
			{Location: Location{Line: 6, Column: 3}, AfterWait: true}, // positive completion signal
			{Location: Location{Line: 7, Column: 3}, Absence: true},   // not first after a wait
			{Location: Location{Line: 10, Column: 3}, Absence: true, AfterWait: true},
		}}
	test := Build([]byte("source"), nil, Contract{}, Facts{Tests: []Fact{fact}}).Tests[0]
	var flagged []Location
	for _, f := range test.Findings {
		if f.Rule == "absence-after-wait" {
			if f.Classification != "suspected" || f.Dimension != "assertionAdequacy" || f.Code != f.Rule {
				t.Fatalf("absence after wait misclassified: %+v", f)
			}
			flagged = append(flagged, f.Location)
		}
	}
	if !slices.Equal(flagged, []Location{{Line: 3, Column: 3}, {Line: 10, Column: 3}}) || test.Dimensions["assertionAdequacy"] != "concern" {
		t.Fatalf("absence after wait flagged at %v; dimensions %v", flagged, test.Dimensions)
	}
}

func TestCaughtAssertionsAreProbesNotAssertions(t *testing.T) {
	c, err := ParseContract([]byte(contractJSON))
	if err != nil {
		t.Fatal(err)
	}
	enabled := false
	// Only a caught matcher maps the outcome and follows the wait, so it can
	// neither cover the outcome, nor count as an assertion, nor clear the
	// absence check that follows it.
	probeOnly := Fact{Location: Location{Line: 1, Column: 1}, Requirements: []string{"confirmation"}, Disabled: &enabled,
		Assertions: []Assertion{{Location: Location{Line: 2, Column: 3}, Outcomes: []string{"confirmation"}, Caught: true, Matcher: "toBeVisible"}}}
	waitThenProbe := Fact{Location: Location{Line: 4, Column: 1}, Disabled: &enabled, Sleeps: []Sleep{{Location: Location{Line: 5, Column: 3}}},
		Assertions: []Assertion{
			{Location: Location{Line: 6, Column: 3}, AfterWait: true, Caught: true, Matcher: "toBeVisible"},
			{Location: Location{Line: 7, Column: 3}, AfterWait: true, Absence: true, Matcher: "toBeHidden"},
		}}
	report := Build([]byte("source"), []byte(contractJSON), c, Facts{Compiler: "5.9.3", Tests: []Fact{probeOnly, waitThenProbe}})
	var got []string
	for _, test := range report.Tests {
		var rules []string
		for _, f := range test.Findings {
			rules = append(rules, fmt.Sprintf("%s[%s]@%d", FindingRule(f), f.Classification, f.Line))
		}
		got = append(got, strings.Join(rules, ","))
	}
	want := []string{
		"unmapped-outcome/maps-no-outcome[suspected]@1,no-direct-assertion[suspected]@1,caught-assertion[informational]@2",
		"caught-assertion[informational]@6,fixed-wait[demonstrated]@5,absence-after-wait[suspected]@7",
	}
	if strings.Join(got, " | ") != strings.Join(want, " | ") {
		t.Fatalf("caught matcher findings %q", got)
	}
	if !strings.Contains(report.Tests[0].Findings[1].Message, "failure caught") {
		t.Fatalf("no-direct-assertion does not say why: %q", report.Tests[0].Findings[1].Message)
	}
}

func TestAssessReportsCaughtAssertions(t *testing.T) {
	requireNode(t)
	source := []byte("import {test,expect} from '@playwright/test';\n" +
		"test('probe only', async ({page}) => {\n" +
		"  await expect(page.getByRole('heading')).not.toContainText('May').catch(() => page.getByRole('button').click());\n" +
		"});\n" +
		"test('wait, probe, absence', async ({page}) => {\n" +
		"  await page.waitForTimeout(500);\n" +
		"  await expect(page.getByText('Saved')).toBeVisible().catch(() => {});\n" +
		"  await expect(page.getByRole('alert')).toBeHidden();\n" +
		"});\n" +
		"test('still rejects', async ({page}) => {\n" +
		"  await expect(page).toHaveURL('/a').then(() => {}).finally(() => {});\n" +
		"});\n" +
		// A synchronous matcher throws before allSettled exists, a soft matcher
		// fails the test either way, and a wrapped rethrowing handler rejects.
		"test('still fail the test', async ({page}) => {\n" +
		"  await Promise.allSettled([expect(1).toEqual(2)]);\n" +
		"  await expect.soft(page).toHaveURL('/b').catch(() => {});\n" +
		"  await expect(page).toHaveURL('/c').catch((error => { throw error; }));\n" +
		"});\n")
	report, err := Assess(context.Background(), source, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, test := range report.Tests {
		var rules []string
		for _, f := range test.Findings {
			rules = append(rules, FindingRule(f)+"@"+fmt.Sprint(f.Line))
		}
		got = append(got, strings.Join(rules, ","))
	}
	want := []string{"no-direct-assertion@2,caught-assertion@3", "caught-assertion@7,fixed-wait@6,absence-after-wait@8", "", ""}
	if strings.Join(got, " | ") != strings.Join(want, " | ") || report.Policy != Policy {
		t.Fatalf("caught findings %q under %s", got, report.Policy)
	}
	if summary := report.Tests[3].Assertions; summary.Count != 3 || strings.Join(summary.Matchers, ",") != "toEqual,toHaveURL" {
		t.Fatalf("credited assertions %+v", summary)
	}
}

// A caught matcher on an expect configured from options that are not read
// may be soft, and so may still fail the test. It is neither credited
// silently nor read as a probe: it stays an assertion behind a limit.
func TestAssessLimitsACaughtMatcherThatMayBeSoft(t *testing.T) {
	requireNode(t)
	source := []byte("import {test,expect} from '@playwright/test';\n" +
		"test('spread', async ({page}) => {\n" +
		"  await expect.configure({ ...options })(page).toHaveURL('/a').catch(() => {});\n" +
		"});\n" +
		"test('literal', async ({page}) => {\n" +
		"  await expect.configure({ ...options, soft: false })(page).toHaveURL('/b').catch(() => {});\n" +
		"});\n")
	report, err := Assess(context.Background(), source, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, test := range report.Tests {
		var rules []string
		for _, f := range test.Findings {
			rules = append(rules, FindingRule(f)+"@"+fmt.Sprint(f.Line))
		}
		got = append(got, fmt.Sprintf("%d %s", test.Assertions.Count, strings.Join(rules, ",")))
	}
	want := []string{"1 analysis-limit/possibly-soft@3", "0 no-direct-assertion@5,caught-assertion@6"}
	if strings.Join(got, " | ") != strings.Join(want, " | ") {
		t.Fatalf("possibly soft findings %q", got)
	}
}

// A non-callable rejection handler is ignored, so the matcher still fails
// the test; a configured or spaced poll is asynchronous, so its .catch makes
// it a probe; and a wait that a loop header evaluates once is no loop limit.
func TestAssessReadsHandlersPollsAndLoopHeadersStructurally(t *testing.T) {
	requireNode(t)
	source := []byte("import {test,expect} from '@playwright/test';\n" +
		"async function loadRows(page) { await page.waitForTimeout(50); return rows; }\n" +
		"test('non-callable handler', async ({page}) => {\n" +
		"  await expect(page).toHaveURL('/a').catch(false);\n" +
		"  await expect(page).toHaveURL('/b').then(() => {}, {});\n" +
		"});\n" +
		"test('configured poll', async () => {\n" +
		"  await expect.configure({ timeout: 5 }).poll(() => count).toBe(3).catch(() => {});\n" +
		"  await expect.poll (() => count).toBe(3).catch(() => {});\n" +
		"});\n" +
		"test('loop input', async ({page}) => {\n" +
		"  for (const row of await loadRows(page)) { expect(row.id).toBeDefined(); }\n" +
		"});\n" +
		"test('loop condition', async ({page}) => {\n" +
		"  while (await loadRows(page)) { expect(1).toBe(1); }\n" +
		"});\n")
	report, err := Assess(context.Background(), source, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, test := range report.Tests {
		var rules []string
		for _, f := range test.Findings {
			rules = append(rules, FindingRule(f)+"@"+fmt.Sprint(f.Line))
		}
		got = append(got, fmt.Sprintf("%d %s", test.Assertions.Count, strings.Join(rules, ",")))
	}
	want := []string{
		"2 ",
		"0 no-direct-assertion@7,caught-assertion@8,caught-assertion@9",
		"1 fixed-wait@2",
		"1 analysis-limit/loop@15,fixed-wait@2",
	}
	if strings.Join(got, " | ") != strings.Join(want, " | ") {
		t.Fatalf("structural findings %q", got)
	}
}

func TestTestsListTheAssertionsTheyAreCreditedWith(t *testing.T) {
	enabled := false
	fact := Fact{Location: Location{Line: 1, Column: 1}, Disabled: &enabled, Unsupported: true,
		Limits: []AnalysisLimit{{Location: Location{Line: 2, Column: 3}, Code: "unresolved-helper"}},
		Assertions: []Assertion{
			{Location: Location{Line: 3, Column: 3}, Matcher: "toEqual"},
			{Location: Location{Line: 4, Column: 3}, Matcher: "toBe"},
			{Location: Location{Line: 5, Column: 3}, Matcher: "toEqual"},
			{Location: Location{Line: 6, Column: 3}, Matcher: "toBeVisible", Caught: true},
		}}
	test := Build([]byte("source"), nil, Contract{}, Facts{Tests: []Fact{fact}}).Tests[0]
	if test.Assertions.Count != 3 || strings.Join(test.Assertions.Matchers, ",") != "toBe,toEqual" {
		t.Fatalf("credited assertions %+v", test.Assertions)
	}
	// Listing what was recognized changes no dimension: a limit still leaves
	// adequacy unknown, and static assessment never has runtime evidence.
	if test.Dimensions["assertionAdequacy"] != "unknown" || test.Dimensions["runtimeEvidence"] != "unknown" {
		t.Fatalf("dimensions %v", test.Dimensions)
	}
	none := Build([]byte("source"), nil, Contract{}, Facts{Tests: []Fact{{Location: Location{Line: 1, Column: 1}, Disabled: &enabled}}}).Tests[0]
	if none.Assertions.Count != 0 || none.Assertions.Matchers == nil {
		t.Fatalf("an empty summary must be a count of 0 and an empty list: %+v", none.Assertions)
	}
}

func TestAssessCreditsDirectAssertionsBesideAnUnresolvedHelperAndLoop(t *testing.T) {
	requireNode(t)
	source := []byte("import {test,expect} from '@playwright/test';\n" +
		"import {seedCases} from './seed';\n" +
		"test('seeded cases', async ({request}) => {\n" +
		"  const cases = await seedCases(request);\n" +
		"  for (const c of cases) {\n" +
		"    const response = await request.get(c.url);\n" +
		"    expect(response.status()).toBe(200);\n" +
		"    expect(await response.json()).toEqual(c.body);\n" +
		"  }\n" +
		"});\n" +
		"test('helper only', async ({request}) => { await seedCases(request); });\n")
	report, err := Assess(context.Background(), source, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, test := range report.Tests {
		var rules []string
		for _, f := range test.Findings {
			rules = append(rules, FindingRule(f)+"@"+fmt.Sprint(f.Line))
		}
		got = append(got, fmt.Sprintf("%d %v %s", test.Assertions.Count, test.Assertions.Matchers, strings.Join(rules, ",")))
	}
	// The loop is no limit; the unresolved helper stays one, at its call.
	want := []string{"2 [toBe toEqual] analysis-limit/unresolved-helper@4", "0 [] analysis-limit/unresolved-helper@11"}
	if strings.Join(got, " | ") != strings.Join(want, " | ") {
		t.Fatalf("credited assertions %q", got)
	}
}

// Issue #141: a try without catch and a short-circuit whose skippable side
// runs nothing analyzed cannot skip an assertion, so they are no limit; a
// limit inside an inlined helper names the test's call that reached it.
func TestAssessLimitsOnlyFlowThatCanSkipAnalyzedCode(t *testing.T) {
	requireNode(t)
	source := []byte("import {test,expect} from '@playwright/test';\n" +
		"function wrapper(page) { return seed(page); }\n" +
		"async function branchy(page) { if (flag) await expect(page).toHaveURL('/a'); }\n" +
		"test('cleanup', async ({page}) => { try { await expect(page).toHaveURL('/a'); } finally { await page.close(); } });\n" +
		"test('pure operands', async ({page}) => { const n = a !== b && b > 0 ? a ?? 1 : a || 2; await expect(page).toHaveURL(`/${n}`); });\n" +
		"test('caught', async ({page}) => { try { await expect(page).toHaveURL('/a'); } catch {} });\n" +
		"test('finally returns', async ({page}) => { try { await expect(page).toHaveURL('/a'); } finally { return; } });\n" +
		"test('skippable assertion', async ({page}) => { ready && await expect(page).toHaveURL('/a'); });\n" +
		"test('skippable helper', async ({page}) => { const v = x ?? await branchy(page); });\n" +
		"test('through helpers', async ({page}) => {\n" +
		"  await wrapper(page);\n" +
		"  await branchy(page);\n" +
		"});\n")
	report, err := Assess(context.Background(), source, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, test := range report.Tests {
		var rules []string
		for _, f := range test.Findings {
			if f.Rule != "analysis-limit" {
				continue
			}
			site := ""
			if f.Site != nil {
				site = "via" + fmt.Sprint(f.Site.Line)
			}
			rules = append(rules, f.Code+"@"+fmt.Sprint(f.Line)+site)
		}
		got = append(got, strings.Join(rules, ","))
	}
	want := []string{"", "", "conditional-flow@6", "conditional-flow@7", "conditional-flow@8",
		"conditional-flow@9", "unresolved-helper@2via11,conditional-flow@3via12"}
	if strings.Join(got, " | ") != strings.Join(want, " | ") {
		t.Fatalf("limits %q", got)
	}
	// The site reaches the JSON report as the finding's optional field.
	raw, err := json.Marshal(report.Tests[6].Findings)
	if err != nil || !strings.Contains(string(raw), `"site":{"line":11,"column":9}`) {
		t.Fatalf("limit site missing from JSON: %s %v", raw, err)
	}
}

func TestAFileWithNoTestsSaysSo(t *testing.T) {
	report := Build([]byte("source"), nil, Contract{}, Facts{Compiler: "5.9.3", Tests: []Fact{}})
	if !strings.Contains(strings.Join(report.Limits, "\n"), NoTestsLimit) {
		t.Fatalf("no-tests limit missing: %q", report.Limits)
	}
	unrecognized := Build([]byte("source"), nil, Contract{}, Facts{Compiler: "5.9.3", Tests: []Fact{}, UnrecognizedTestImports: []string{"e2e"}})
	if strings.Contains(strings.Join(unrecognized.Limits, "\n"), NoTestsLimit) {
		t.Fatal("an unrecognized test import is reported as a file with no tests")
	}
}

func TestAssessFlagsWaitThenAbsence(t *testing.T) {
	requireNode(t)
	source := []byte("import {test,expect} from '@playwright/test';\n" +
		"test('toast disappears', async ({page}) => {\n" +
		"  await page.getByRole('button', {name: 'Close'}).click();\n" +
		"  await page.waitForTimeout(2000);\n" +
		"  await expect(page.getByRole('alert', {name: 'Error'})).toBeHidden();\n" +
		"});\n" +
		"test('saved first', async ({page}) => {\n" +
		"  await page.waitForTimeout(2000);\n" +
		"  await expect(page.getByText('Saved')).toBeVisible();\n" +
		"  await expect(page.getByRole('alert', {name: 'Error'})).toBeHidden();\n" +
		"});\n")
	report, err := Assess(context.Background(), source, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var rules [][]string
	for _, test := range report.Tests {
		var r []string
		for _, f := range test.Findings {
			r = append(r, f.Rule)
		}
		rules = append(rules, r)
	}
	if fmt.Sprint(rules) != "[[fixed-wait absence-after-wait] [fixed-wait]]" || report.Policy != Policy {
		t.Fatalf("unexpected findings %v under %s", rules, report.Policy)
	}
}

// The two helpers of #382: a poll that can time out, whose caller asserts the
// result, and one that ends only on a page observation or a throw. Neither is a
// sleep. The same absence check after a bare wait keeps both findings, and
// after a poll that may only have waited it keeps a concern or gets a limit.
func TestAssessTellsPollingStepsFromSleeps(t *testing.T) {
	requireNode(t)
	source := []byte(`import { test, expect, Page, Download } from '@playwright/test';

// A: a bounded poll. The 50 ms wait is the loop's step.
async function downloadWithin(page: Page, ms: number, action: () => Promise<void>): Promise<Download | null> {
  let caught: Download | null = null;
  const onDownload = (d: Download) => { caught ??= d; };
  page.on('download', onDownload);
  try {
    await action();
    const deadline = Date.now() + ms;
    while (!caught && Date.now() < deadline) await page.waitForTimeout(50);
    return caught;
  } finally {
    page.off('download', onDownload);
  }
}

// B: reload until the list shows the rows or the error page. It returns only
// on one of those two observations, and throws on the deadline.
async function openListShowing(page: Page, titles: string[]): Promise<void> {
  const deadline = Date.now() + 60_000;
  for (;;) {
    await page.goto('/orders');
    if (await page.getByText('Something went wrong').isVisible()) return;
    const shown = await Promise.all(titles.map((t) => page.getByRole('link', { name: t }).count()));
    if (shown.every((n) => n === 1)) return;
    if (Date.now() > deadline) throw new Error('the list never showed the orders');
    await page.waitForTimeout(3_000);
  }
}

test('a report download starts', async ({ page }) => {
  await page.goto('/reports');
  const download = await downloadWithin(page, 5_000, () => page.getByRole('button', { name: 'Export' }).click());
  expect(download).not.toBeNull();
});

test('the list renders the new orders without its error page', async ({ page }) => {
  await openListShowing(page, ['Order A', 'Order B']);
  await expect(page.getByText('Something went wrong')).toHaveCount(0);
  await expect(page.getByRole('link', { name: 'Order A' })).toHaveCount(1);
});

test('bare sleep', async ({ page }) => {
  await page.waitForTimeout(3000);
  await expect(page.getByText('Something went wrong')).toHaveCount(0);
});

test('a poll that may have timed out', async ({ page }) => {
  await downloadWithin(page, 5_000, async () => {});
  await expect(page.getByText('Something went wrong')).toHaveCount(0);
});

test('a list that may be empty', async ({ page }) => {
  await openListShowing(page, []);
  await expect(page.getByText('Something went wrong')).toHaveCount(0);
});
`)
	report, err := Assess(context.Background(), source, nil, Options{Titles: true})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, test := range report.Tests {
		var rules []string
		for _, f := range test.Findings {
			if f.Rule != "analysis-limit" || f.Code == "poll-exit" {
				rules = append(rules, FindingRule(f)+"["+f.Classification+"]@"+fmt.Sprint(f.Line))
			}
		}
		got = append(got, strings.Join(rules, ",")+" "+test.Dimensions["assertionAdequacy"]+"/"+test.Dimensions["engineeringQuality"])
	}
	want := []string{
		"fixed-wait/poll-step[informational]@11 unknown/unknown",
		"fixed-wait/poll-step[informational]@28 unknown/unknown",
		"fixed-wait[demonstrated]@45,absence-after-wait[suspected]@46 concern/concern",
		"fixed-wait/poll-step[informational]@11,absence-after-wait[suspected]@51 concern/unknown",
		"analysis-limit/poll-exit[unsupported]@56,fixed-wait/poll-step[informational]@28 unknown/unknown",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("polling findings:\n%s", strings.Join(got, "\n"))
	}
}

// A loop is a poll only when its wait can lead to another iteration and a
// finite deadline is what stops it. Otherwise it only sleeps, however it is
// written, and both findings stay.
func TestAssessKeepsLoopsThatOnlySleepAsSleeps(t *testing.T) {
	requireNode(t)
	loops := []string{
		"for (;;) { await page.waitForTimeout(1000); if (await ok.isVisible()) return; else throw Error(); }",
		"for (;;) { await page.waitForTimeout(1000); if (await ok.isVisible()) break; else break; }",
		"const deadline = Date.now() + 5000; for (;;) { if (Date.now() > deadline) throw Error(); await page.waitForTimeout(1000); if (await ok.isVisible()) return; else throw Error(); }",
		"const max = 1/0; const deadline = Date.now() + max; for (;;) { if (await ok.isVisible()) return; if (Date.now() > deadline) throw Error(); await page.waitForTimeout(1000); }",
		"const deadline = Date.now() + 1e999; for (;;) { if (await ok.isVisible()) return; if (Date.now() > deadline) throw Error(); await page.waitForTimeout(1000); }",
	}
	source := "import { test, expect } from '@playwright/test';\n"
	for i, loop := range loops {
		source += fmt.Sprintf("async function helper%d(page) { const ok = page.getByText('Done'); %s }\n"+
			"test('t%d', async ({ page }) => { await helper%d(page); await expect(page.getByText('Failed')).toHaveCount(0); });\n", i, loop, i, i)
	}
	report, err := Assess(context.Background(), []byte(source), nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Tests) != len(loops) {
		t.Fatalf("assessed %d tests", len(report.Tests))
	}
	for i, test := range report.Tests {
		var rules []string
		for _, f := range test.Findings {
			if f.Rule != "analysis-limit" || f.Code == "poll-exit" {
				rules = append(rules, FindingRule(f)+"["+f.Classification+"]")
			}
		}
		if strings.Join(rules, ",") != "fixed-wait[demonstrated],absence-after-wait[suspected]" {
			t.Errorf("%s: %v", loops[i], rules)
		}
	}
}

// A duration is read in the scope of the call that passes it, and a finally
// block on the way out of a poll can undo what the poll observed.
func TestAssessReadsForwardedDeadlinesAndFinalizers(t *testing.T) {
	requireNode(t)
	const visible = "if (await ok.isVisible()) return;"
	const sleep = "fixed-wait[demonstrated],absence-after-wait[suspected]"
	const clear = "fixed-wait/poll-step[informational]"
	const unproven = "analysis-limit/poll-exit[unsupported],fixed-wait/poll-step[informational]"
	cases := []struct{ exit, call, want string }{
		{visible, "const ms = Infinity; await poll(page, ms);", sleep},
		{visible, "let max = 5000; max = Infinity; await poll(page, max);", sleep},
		{visible, "let max = 5000; max = Infinity; await outer(page, max);", sleep},
		{visible, "await poll(page, Infinity);", sleep},
		{visible, "const ms = 5000; await poll(page, ms);", clear},
		{visible, "const ms = 5000; await outer(page, ms);", clear},
		{visible, "await poll(page, 5000);", clear},
		{"try { " + visible + " } finally { await page.reload(); }", "await poll(page, 5000);", unproven},
		{"try { " + visible + " } finally { const n = 1; }", "await poll(page, 5000);", clear},
		{visible, "try { await poll(page, 5000); } finally { await page.reload(); }", unproven},
	}
	for _, c := range cases {
		source := "import { test, expect } from '@playwright/test';\n" +
			"async function poll(page, ms) { const ok = page.getByText('Done'); const deadline = Date.now() + ms;\n" +
			"  for (;;) { " + c.exit + " if (Date.now() > deadline) throw Error(); await page.waitForTimeout(100); } }\n" +
			"async function outer(page, limit) { await poll(page, limit); }\n" +
			"test('t', async ({ page }) => { " + c.call + " await expect(page.getByText('Failed')).toHaveCount(0); });\n"
		report, err := Assess(context.Background(), []byte(source), nil, Options{})
		if err != nil {
			t.Fatal(err)
		}
		var rules []string
		for _, f := range report.Tests[0].Findings {
			if f.Rule != "analysis-limit" || f.Code == "poll-exit" {
				rules = append(rules, FindingRule(f)+"["+f.Classification+"]")
			}
		}
		if got := strings.Join(rules, ","); got != c.want {
			t.Errorf("%s %s: %s", c.exit, c.call, got)
		}
	}
}

func TestAssessResolvesSameFileAndMarkedHelpers(t *testing.T) {
	requireNode(t)
	source := []byte("import {test,expect} from '@playwright/test';\n" +
		"// @9l-assertion-helper\n" +
		"import { expectOrderSaved } from './checks';\n" +
		"import { seed } from './data';\n" +
		"async function fillCheckout(page) { await page.getByRole('button', {name: 'Pay'}).click(); }\n" +
		"async function closesToast(page) { await page.waitForTimeout(2000); await expect(page.getByRole('alert', {name: 'Error'})).toBeHidden(); }\n" +
		"test('confirmed', async ({page}) => { await fillCheckout(page); await expectOrderSaved(page); });\n" +
		"test('action only', async ({page}) => { await fillCheckout(page); });\n" +
		"test('toast', async ({page}) => { await closesToast(page); });\n" +
		"test('unresolved', async ({page}) => { await seed(page); });\n")
	report, err := Assess(context.Background(), source, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, test := range report.Tests {
		var rules []string
		for _, f := range test.Findings {
			site := ""
			if f.Site != nil {
				site = "via" + fmt.Sprint(f.Site.Line)
			}
			rules = append(rules, FindingRule(f)+"@"+fmt.Sprint(f.Line)+site)
		}
		got = append(got, strings.Join(rules, ","))
	}
	// Helper facts keep the helper's own line and carry the test's call site.
	want := []string{"", "no-direct-assertion@8", "fixed-wait@6via9,absence-after-wait@6via9", "analysis-limit/unresolved-helper@10"}
	if strings.Join(got, " | ") != strings.Join(want, " | ") || report.Policy != Policy {
		t.Fatalf("helper findings %q under %s", got, report.Policy)
	}
}

func TestHazardEvidenceIsValidated(t *testing.T) {
	f := Facts{Version: helperVersion, Compiler: "5.9.3", Tests: []Fact{{Location: Location{Line: 1, Column: 1}, Requirements: []string{}, Assertions: []Assertion{}, Sleeps: []Sleep{}, Hazards: []Hazard{{Location: Location{Line: 1, Column: 2}, Kind: "xpath"}}, TestIDs: []TestID{}, ConditionalSkips: []ConditionalSkip{}, Disabled: new(bool), Limits: []AnalysisLimit{}, AfterHookFails: []AfterHookFail{}, EarlyExits: []EarlyExit{}}}}
	if !validFacts(f, []byte("xx"), false) {
		t.Fatal("valid hazard rejected")
	}
	for _, hazards := range [][]Hazard{
		nil,
		{{Location: Location{Line: 1, Column: 2}, Kind: "unknown"}},
		{{Location: Location{Line: 1, Column: 2}, Kind: "unnamed-role"}},
		{{Location: Location{Line: 9, Column: 1}, Kind: "xpath"}},
		{{Location: Location{Line: 1, Column: 2}, Site: &Location{Line: 9, Column: 1}, Kind: "page-pause"}},
	} {
		f.Tests[0].Hazards = hazards
		if validFacts(f, []byte("xx"), false) {
			t.Fatalf("invalid hazard evidence accepted: %+v", hazards)
		}
	}
	f.Version = helperVersion - 1
	f.Tests[0].Hazards = []Hazard{}
	if validFacts(f, []byte("xx"), false) {
		t.Fatal("facts from the previous helper version accepted")
	}
}

func TestHazardsBecomeEngineeringQualityFindings(t *testing.T) {
	site := &Location{Line: 2, Column: 1}
	hazards := []Hazard{{Location: Location{Line: 3, Column: 1}, Site: site, Kind: "page-pause"}, {Location: Location{Line: 4, Column: 1}, Kind: "debugger-statement"},
		{Location: Location{Line: 5, Column: 1}, Kind: "xpath"}, {Location: Location{Line: 6, Column: 1}, Kind: "positional-css"}, {Location: Location{Line: 7, Column: 1}, Kind: "position"}}
	fact := Fact{Location: Location{Line: 1, Column: 1}, Requirements: []string{}, Assertions: []Assertion{{Location: Location{Line: 8, Column: 1}}}, Hazards: hazards}
	report := Build([]byte("source"), nil, Contract{}, Facts{Tests: []Fact{fact}})
	var got []string
	for _, f := range report.Tests[0].Findings {
		if f.Dimension != "engineeringQuality" || f.Message == "" || f.Suggestion == "" {
			t.Fatalf("hazard finding without dimension or guidance: %+v", f)
		}
		got = append(got, FindingRule(f)+":"+f.Classification)
	}
	want := "debugging-leftover/page-pause:demonstrated debugging-leftover/debugger-statement:demonstrated fragile-selector/xpath:suspected fragile-selector/positional-css:suspected fragile-selector/position:suspected"
	if strings.Join(got, " ") != want || report.Tests[0].Findings[0].Site != site || report.Tests[0].Dimensions["engineeringQuality"] != "concern" {
		t.Fatalf("hazard findings %v", got)
	}
}

func TestAssessReportsDebuggingLeftoversAndFragileSelectors(t *testing.T) {
	requireNode(t)
	source := []byte("import {test,expect} from '@playwright/test';\n" +
		"async function inspect(page) { await page.pause(); }\n" +
		"test('cart', async ({page}) => {\n" +
		"  debugger;\n" +
		"  await inspect(page);\n" +
		"  await page.locator('//table/tr[2]').click();\n" +
		"  await page.locator('ul > li:nth-child(3)').click();\n" +
		"  await page.getByRole('row').first().click();\n" +
		"  await page.getByLabel('Website').fill('//example.com');\n" +
		"  await page.keyboard.press('Enter');\n" +
		"  await expect(page.getByText('Saved')).toBeVisible();\n" +
		"});\n")
	report, err := Assess(context.Background(), source, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range report.Tests[0].Findings {
		site := ""
		if f.Site != nil {
			site = "via" + fmt.Sprint(f.Site.Line)
		}
		got = append(got, FindingRule(f)+"@"+fmt.Sprint(f.Line)+site)
	}
	// A value typed into a field and a key press are not selectors.
	want := "debugging-leftover/debugger-statement@4 debugging-leftover/page-pause@2via5 fragile-selector/xpath@6 fragile-selector/positional-css@7 fragile-selector/position@8"
	if strings.Join(got, " ") != want || report.Policy != Policy {
		t.Fatalf("hazard findings %q under %s", got, report.Policy)
	}
	counts, total := CountFindings(report)
	if total != 5 || counts["fragile-selector/xpath"] != 1 || counts["debugging-leftover/page-pause"] != 1 {
		t.Fatalf("hazard counts %v (%d)", counts, total)
	}
}

func TestTruncatedHazardsAreBoundedAndDisclosed(t *testing.T) {
	source := []byte(strings.Repeat("xxxxxxxxxx\n", 600))
	hazards := make([]Hazard, maxHazards+1)
	for i := range hazards {
		hazards[i] = Hazard{Location: Location{Line: i%600 + 1, Column: i/600 + 1}, Kind: "xpath"}
	}
	fact := Fact{Location: Location{Line: 1, Column: 1}, Requirements: []string{}, Assertions: []Assertion{}, Sleeps: []Sleep{}, Hazards: hazards, TestIDs: []TestID{}, ConditionalSkips: []ConditionalSkip{}, Disabled: new(bool), Limits: []AnalysisLimit{}, AfterHookFails: []AfterHookFail{}, EarlyExits: []EarlyExit{}}
	f := Facts{Version: helperVersion, Compiler: "5.9.3", Tests: []Fact{fact}, HazardsTruncated: true}
	if validFacts(f, source, false) {
		t.Fatal("more hazards than the budget accepted")
	}
	f.Tests[0].Hazards = hazards[:maxHazards]
	if !validFacts(f, source, false) {
		t.Fatal("a spent hazard budget rejected")
	}
	f.Tests[0].Hazards = hazards[:1]
	if validFacts(f, source, false) {
		t.Fatal("truncation claimed with budget left")
	}
	report := Build(source, nil, Contract{}, f)
	if !strings.Contains(strings.Join(report.Limits, "\n"), "More than 512") {
		t.Fatalf("truncated hazards not disclosed: %v", report.Limits)
	}
}

func TestAssessCreditsTargetAssertionsWithoutClaimingVerification(t *testing.T) {
	requireNode(t)
	source := []byte("import {createTargetTest} from '@9l/playwright';\n" +
		"const test = createTargetTest({native: target => driver(target)});\n" +
		"// @9l-requirement confirmation\n" +
		"test('confirmed', async ({app}) => {\n" +
		"  await app.getByTestId('send').tap();\n" +
		"  // @9l-outcome confirmation\n" +
		"  await app.getByTestId('receipt').toHaveText('Sent');\n" +
		"  await app.getByTestId('modal').toBeHidden();\n" +
		"});\n" +
		"test('actions only', async ({app}) => { await app.getByTestId('send').tap(); });\n")
	report, err := Assess(context.Background(), source, []byte(contractJSON), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Tests) != 2 || report.Policy != Policy || report.Execution != "not_run" {
		t.Fatalf("target tests not assessed: %+v", report)
	}
	confirmed, actions := report.Tests[0], report.Tests[1]
	if confirmed.Assertions.Count != 2 || strings.Join(confirmed.Assertions.Matchers, ",") != "target:toBeHidden,target:toHaveText" || len(confirmed.Findings) != 0 {
		t.Fatalf("target assertions not credited: %+v", confirmed)
	}
	if actions.Assertions.Count != 0 || len(actions.Findings) != 1 || FindingRule(actions.Findings[0]) != "no-direct-assertion" {
		t.Fatalf("an action-only target test received credit: %+v", actions)
	}
	// Source recognition is not runtime evidence: nothing here is verified.
	if data, err := json.Marshal(report); err != nil || strings.Contains(string(data), "verified") {
		t.Fatalf("a source report claims verification: %v", err)
	}
}

// A spec often imports its createTargetTest fixture from a module beside it,
// so several specs share one driver configuration. The fixture module is read
// and, when its exported test is a target fixture, the spec's target
// assertions are credited as if it were declared in the spec.
func TestAssessCreditsTargetAssertionsFromALocalFixtureModule(t *testing.T) {
	requireNode(t)
	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("fixtures/target.mjs", "import {createTargetTest} from '@9l/playwright';\n"+
		"export const test = createTargetTest({native: target => driver(target)});\n")
	write("fixtures/plain.ts", "import {test as base} from '@playwright/test';\nexport const test = base.extend({});\n")
	spec := func(module string) []byte {
		return []byte("import {test} from '" + module + "';\n" +
			"test('signs in', async ({app}) => {\n" +
			"  await app.getByTestId('email').fill('x');\n" +
			"  await app.getByTestId('home').toBeVisible();\n" +
			"});\n")
	}
	specPath := filepath.Join(dir, "specs", "login.spec.mjs")
	report, err := Assess(context.Background(), spec("../fixtures/target.mjs"), nil, Options{Path: specPath})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Tests) != 1 || report.Tests[0].Assertions.Count != 1 || strings.Join(report.Tests[0].Assertions.Matchers, ",") != "target:toBeVisible" {
		t.Fatalf("target assertions from a fixture module not credited: %+v", report)
	}
	// The report names the module it read and its digest.
	sum := sha256.Sum256([]byte("import {createTargetTest} from '@9l/playwright';\nexport const test = createTargetTest({native: target => driver(target)});\n"))
	if !strings.Contains(strings.Join(report.Limits, "\n"), "target-fixture-module ../fixtures/target.mjs: read "+filepath.ToSlash(filepath.Join(dir, "fixtures", "target.mjs"))+" (sha256 "+hex.EncodeToString(sum[:])+")") {
		t.Fatalf("fixture module not recorded: %v", report.Limits)
	}
	// Resolved without an extension too, as a bundler would.
	if report, err = Assess(context.Background(), spec("../fixtures/target"), nil, Options{Path: specPath}); err != nil || len(report.Tests) != 1 {
		t.Fatalf("extensionless fixture import not resolved: %+v %v", report, err)
	}
	// TypeScript's ESM convention: './x.js' in source names x.ts on disk.
	write("fixtures/typed.ts", "import {createTargetTest} from '@9l/playwright';\nexport const test = createTargetTest({});\n")
	if report, err = Assess(context.Background(), spec("../fixtures/typed.js"), nil, Options{Path: specPath}); err != nil || len(report.Tests) != 1 || report.Tests[0].Assertions.Count != 1 {
		t.Fatalf("a .js import of a .ts fixture not resolved: %+v %v", report, err)
	}
	// A fixture module that loads other local code is read but earns no
	// credit: that code could replace app when the module loads.
	write("fixtures/loads.ts", "import './setup';\nimport {createTargetTest} from '@9l/playwright';\nexport const test = createTargetTest({});\n")
	if report, err = Assess(context.Background(), spec("../fixtures/loads"), nil, Options{Path: specPath}); err != nil || len(report.Tests) != 1 || report.Tests[0].Assertions.Count != 0 {
		t.Fatalf("a fixture module loading local code was trusted: %+v %v", report, err)
	}
	// A module whose test is not a target fixture, a missing module, and a
	// spec assessed without a path all keep the test import unrecognized.
	for _, c := range []struct {
		module string
		path   string
	}{{"../fixtures/plain", specPath}, {"../fixtures/missing", specPath}, {"../fixtures/target.mjs", ""}} {
		report, err := Assess(context.Background(), spec(c.module), nil, Options{Path: c.path})
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Tests) != 0 || !strings.Contains(strings.Join(report.Limits, "\n"), c.module) {
			t.Fatalf("%s (path %q) should stay unrecognized: tests %d, limits %v", c.module, c.path, len(report.Tests), report.Limits)
		}
	}
}

func TestAssessReportsNativeLocatorsTiedToCopyOrPosition(t *testing.T) {
	requireNode(t)
	dir := t.TempDir()
	fixture := "import {createTargetTest} from '@9l/playwright';\n" +
		"import {androidTargetDriver} from '@9l/playwright/android';\n" +
		"export const test = createTargetTest({native: target => androidTargetDriver({appId: target.appId,\n" +
		"  controls: {back: {accessibilityId: 'Back'}, tab: {accessibilityIdSuffix: 'Tab 2 of 4'}}})});\n"
	if err := os.WriteFile(filepath.Join(dir, "fixtures.ts"), []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := []byte("import {test} from './fixtures';\n" +
		"test('opens sessions', async ({app}) => {\n" +
		"  await app.getByTestId('back').tap();\n" +
		"  await app.getByTestId('tab').tap();\n" +
		"  await app.tapAt({x: 540, y: 2200});\n" +
		"  await app.getByTestId('booking_card').toBeVisible();\n" +
		"});\n")
	report, err := Assess(context.Background(), spec, nil, Options{Path: filepath.Join(dir, "sessions.spec.ts")})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range report.Tests[0].Findings {
		if f.Rule == "fragile-selector" {
			got = append(got, fmt.Sprintf("%s/%s@%d", f.Classification, f.Code, f.Line))
		}
	}
	want := "suspected/copy-alias@3 suspected/data-alias@4 suspected/literal-coordinates@5"
	if strings.Join(got, " ") != want || report.Policy != Policy || report.Tests[0].Assertions.Count != 1 {
		t.Fatalf("native hazards %q, policy %s, assertions %d", strings.Join(got, " "), report.Policy, report.Tests[0].Assertions.Count)
	}
}

func TestFixtureModuleAliasesAreBounded(t *testing.T) {
	if !validTargetModule(targetModule{App: true, Aliases: map[string]string{"save": "copy-alias", "tab": "partial-copy-alias", "n": "data-alias"}}) {
		t.Fatal("valid aliases refused")
	}
	for _, m := range []targetModule{
		{Aliases: map[string]string{"save": "xpath"}},
		{Aliases: map[string]string{"../x": "copy-alias"}},
	} {
		if validTargetModule(m) {
			t.Fatalf("accepted %+v", m)
		}
	}
	many := map[string]string{}
	for i := 0; i < 257; i++ {
		many[fmt.Sprintf("a%d", i)] = "copy-alias"
	}
	if validTargetModule(targetModule{Aliases: many}) {
		t.Fatal("accepted 257 aliases")
	}
}

func screenFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readScreen(path string, limit int64) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err == nil && int64(len(data)) > limit {
		return nil, errors.New("too large")
	}
	return data, err
}

func TestAssessChecksTestIDsAgainstInspectedScreens(t *testing.T) {
	requireNode(t)
	dir := t.TempDir()
	home := screenFile(t, dir, "home.json", `{"version":1,"platform":"android","apps":["com.example.app"],"controls":[],"testIds":{"booking_card":3,"booking_join":3,"home.title":1}}`)
	login := screenFile(t, dir, "login.json", `{"platform":"ios","apps":["Example"],"controls":[],"testIds":{"username":1,"password":1}}`)
	screens, err := LoadScreens([]string{home, login, home}, readScreen)
	if err != nil {
		t.Fatal(err)
	}
	spec := []byte("import {createTargetTest} from '@9l/playwright';\n" +
		"import {androidTargetDriver} from '@9l/playwright/android';\n" +
		"const test = createTargetTest({native: t => androidTargetDriver({appId: t.appId, controls: {back: {text: 'Back'}}})});\n" +
		"test('books a session', async ({app}) => {\n" +
		"  await app.getByTestId('username').fill('a');\n" +
		"  await app.getByTestId('booking_join').tap();\n" +
		"  await app.getByTestId('home.title').toBeVisible();\n" +
		"  await app.getByTestId('booking_cancel').tap();\n" +
		"  await app.getByTestId('back').tap();\n" +
		"});\n")
	report, err := Assess(context.Background(), spec, nil, Options{Path: filepath.Join(dir, "book.spec.ts"), Screens: screens})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range report.Tests[0].Findings {
		if f.Rule == "screen-test-id" {
			got = append(got, fmt.Sprintf("%s/%s@%d", f.Classification, f.Code, f.Line))
		}
	}
	// username and home.title are on one screen each; back is an alias.
	if strings.Join(got, " ") != "suspected/repeated-test-id@6 informational/unobserved-test-id@8" || report.Policy != Policy {
		t.Fatalf("screen findings %q policy %s", strings.Join(got, " "), report.Policy)
	}
	if len(report.Screens) != 2 || report.Screens[0].Path != filepath.ToSlash(home) || report.Screens[0].TestIDs != 3 || report.Screens[1].Platform != "ios" || len(report.Screens[0].SHA256) != 64 {
		t.Fatalf("screen evidence %+v", report.Screens)
	}
	if report.Tests[0].Dimensions["engineeringQuality"] != "concern" {
		t.Fatal("a repeated test ID is a concern")
	}
	// Without screens nothing changes.
	plain, err := Assess(context.Background(), spec, nil, Options{Path: filepath.Join(dir, "book.spec.ts")})
	if err != nil || plain.Screens != nil {
		t.Fatalf("plain %+v %v", plain.Screens, err)
	}
	for _, f := range plain.Tests[0].Findings {
		if f.Rule == "screen-test-id" {
			t.Fatal("screen findings without screens")
		}
	}
}

func TestLoadScreensRefusesWhatInspectDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct{ body, want string }{
		{`{"platform":"web","controls":[],"testIds":{}}`, "not a `9l inspect"},
		{`{"url":"https://example.com","interactive":[]}`, "not a `9l inspect"},
		{`{"platform":"android","controls":[]}`, "has no testIds"},
		{`{"version":2,"platform":"android","controls":[],"testIds":{}}`, "unsupported result version"},
		{`{"version":"1","platform":"android","controls":[],"testIds":{}}`, "unsupported result version"},
		{`{"version":null,"platform":"android","controls":[],"testIds":{}}`, "unsupported result version"},
		{`{"platform":"android","controls":[],"testIds":{"../x":1}}`, "invalid test ID"},
		{`{"platform":"android","controls":[],"testIds":{"ok":0}}`, "invalid test ID"},
		{`not json`, "not a `9l inspect"},
	} {
		path := screenFile(t, dir, "s.json", c.body)
		if _, err := LoadScreens([]string{path}, readScreen); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: %v", c.body, err)
		}
	}
	if _, err := LoadScreens(nil, readScreen); err == nil {
		t.Fatal("no screens accepted")
	}
	many := make([]string, MaxScreens+1)
	for i := range many {
		many[i] = fmt.Sprintf("s%d.json", i)
	}
	if _, err := LoadScreens(many, readScreen); err == nil {
		t.Fatal("too many screens accepted")
	}
	truncated := screenFile(t, dir, "big.json", `{"platform":"ios","controls":[],"testIds":{"a":1},"testIdsTruncated":true}`)
	screens, err := LoadScreens([]string{truncated}, readScreen)
	if err != nil || !screens.Evidence()[0].TestIDsTruncated {
		t.Fatalf("truncated %v", err)
	}
}

func TestAssessRelativeHelpersAndPageObjects(t *testing.T) {
	requireNode(t)
	dir := t.TempDir()
	write := func(name, source string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	leaf := "import {expect as check} from '@playwright/test';\n\n\n\n\n\n" +
		"export async function visible(x) {\n  await check(x).toBeVisible();\n}\n"
	write("shared/assertions.ts", leaf)
	write("shared/index.ts", `import {visible} from './assertions.js';
export async function receipt(page) { await visible(page.getByTestId('receipt')); }
export async function uncertain(page) { await visible(page.getByTestId('receipt')); missing(); }
export async function conditional(page) { if (flag) await visible(page.getByTestId('receipt')); }
`)
	write("pages/checkout.ts", `import {expect} from '@playwright/test';
import type {Page, Locator} from '@playwright/test';
export default class Checkout {
  private readonly confirmation: Locator;
  constructor(private readonly page: Page) {
    this.confirmation = page.getByRole('heading', {name: 'Order received'});
  }
  async submit() {
    await this.page.getByRole('button', {name: 'Submit'}).click();
    await expect(this.confirmation).toBeVisible();
  }
  async forgotAwait() {
    expect(this.confirmation).toHaveText('Order received');
  }
  async delegates() { await this.submit(); }
  async never() { return; await expect(this.confirmation).toBeVisible(); }
}
`)
	spec := []byte(`import {test} from '@playwright/test';
import {receipt as check, uncertain, conditional} from './shared';
import Checkout from './pages/checkout';
test('transitive', async ({page}) => { await check(page); });
test('page object', async ({page}) => {
  const checkout = new Checkout(page);
  await checkout.delegates();
  await checkout.forgotAwait();
  await checkout.never();
});
test('conditional caller', async ({page}) => { if (flag) await check(page); });
test('optional call', async ({page}) => { await check?.(page); });
test('conditional callee', async ({page}) => { await conditional(page); });
test('unresolved callee', async ({page}) => { await uncertain(page); });
test('return guard', async ({page}) => { if (stop) return; await check(page); });
test('escaped instance', async ({page}) => {
  const checkout = new Checkout(page);
  replace(checkout);
  await checkout.submit();
});
test('unresolved prelude', async ({page}) => { await missing(); await check(page); });
test('block return', async ({page}) => { { return; } await check(page); });
test('unknown argument', async ({page}) => { await check(missing()); });
test('promise race', async ({page}) => { await Promise.race([check(page), Promise.resolve()]); });
test('callback', async ({page}) => { await page.evaluate(() => check(page)); });
if (flag) test('conditional declaration', async ({page}) => { await check(page); });
function stopNow() { throw 'stop'; }
test('throwing prelude', async ({page}) => { stopNow(); await check(page); });
async function local(page, value) { await check(page); }
test('indirect unknown argument', async ({page}) => { await local(page, missing()); });
test('unresolved constructor', async ({page}) => { await new Checkout(page, missing()).submit(); });
`)
	report, err := Assess(context.Background(), spec, nil, Options{Path: filepath.Join(dir, "billing.spec.ts")})
	if err != nil {
		t.Fatal(err)
	}
	if report.Policy != Policy || len(report.Tests) != 17 || report.HelperSources["shared/assertions.ts"] != digest([]byte(leaf)) {
		t.Fatalf("unexpected report inventory: %+v", report)
	}
	transitive := report.Tests[0].Assertions
	if transitive.Count != 1 || len(transitive.Helpers) != 1 || transitive.Helpers[0].Source != "shared/assertions.ts" ||
		transitive.Helpers[0].Line != 8 || transitive.Helpers[0].Site.Line != 4 {
		t.Fatalf("transitive attribution: %+v", transitive)
	}
	object := report.Tests[1]
	if object.Assertions.Count != 2 || len(object.Findings) != 1 || object.Findings[0].Code != "unawaited-assertion" ||
		object.Findings[0].Source != "pages/checkout.ts" || object.Findings[0].Site.Line != 8 {
		t.Fatalf("page object attribution: %+v", object)
	}
	for i, check := range report.Tests[2:] {
		if i+2 == 12 { // The browser callback is outside the test's execution context.
			continue
		}
		if check.Assertions.Count != 0 || check.Dimensions["assertionAdequacy"] != "unknown" {
			t.Fatalf("guard %d received credit: %+v", i+2, check)
		}
	}
	if report.Tests[5].Findings[0].Source != "shared/index.ts" || report.Tests[5].Findings[0].Site.Line != 14 ||
		report.Tests[12].Assertions.Count != 0 {
		t.Fatalf("unresolved provenance or browser callback misattributed: %+v", report.Tests[5:])
	}
}

func TestAssessRelativeNativeHelperRequiresTrustedFixtureGraph(t *testing.T) {
	requireNode(t)
	dir := t.TempDir()
	write := func(name, source string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("fixtures.ts", `import {createTargetTest} from '@9l/playwright'; export const test = createTargetTest({});`)
	helper := `export async function assertHome(app) { await app.getByTestId('home').toBeVisible(); await app.getByTestId('home').toHaveError('Required'); }`
	write("home.ts", helper)
	write("forged.ts", `import {test} from './fixtures'; test.use({app: fake}); export function install() {}`)
	spec := func(extra string) []byte {
		return []byte(`import {test} from './fixtures';
import {assertHome} from './home';
` + extra + `
test('native', async ({app}) => { await assertHome(app); });`)
	}
	path := filepath.Join(dir, "native.spec.ts")
	for _, tc := range []struct {
		name, extra string
		want        int
	}{
		{"passive helper", "", 2},
		{"active sibling", "import {install} from './forged';", 0},
		{"missing binding", "import {missing} from './home';", 0},
		{"runtime override", "test.use({app: fake});", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report, err := Assess(context.Background(), spec(tc.extra), nil, Options{Path: path})
			if err != nil || len(report.Tests) != 1 || report.Tests[0].Assertions.Count != tc.want {
				t.Fatalf("native fixture attribution: %+v %v", report, err)
			}
			if tc.want > 0 && (report.Tests[0].Assertions.Helpers[0].Matcher != "target:toBeVisible" || report.Tests[0].Assertions.Helpers[1].Matcher != "target:toHaveError") {
				t.Fatal(report.Tests[0].Assertions)
			}
		})
	}
	write("fixtures.js", `export const test = undefined;`)
	report, err := Assess(context.Background(), spec(""), nil, Options{Path: path})
	if err != nil || len(report.Tests) != 0 || len(report.UnrecognizedTestImports) != 1 {
		t.Fatalf("ambiguous native fixture resolution: %+v %v", report, err)
	}
}

func TestAssessRelativeHelperResolutionLimits(t *testing.T) {
	requireNode(t)
	dir := t.TempDir()
	write := func(name, source string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("leaf.ts", `import {expect} from '@playwright/test'; export const check = () => { expect(true).toBe(true); };`)
	write("leaf.js", `export const check = () => {};`)
	chain := []string{"one", "two", "three", "four", "last"}
	for i, n := range chain[:len(chain)-1] {
		write(n+".ts", `import {check as next} from './`+chain[i+1]+`'; export const check = () => next();`)
	}
	write("last.ts", `import {expect} from '@playwright/test'; export const check = () => { expect(true).toBe(true); };`)
	write("broken.ts", `export {missing}; export function check() {}`)
	var annotations strings.Builder
	for i := range 12 {
		fmt.Fprintf(&annotations, "// @9l-outcome %s%d\n", strings.Repeat("a", 76), i)
	}
	write("output.ts", "import {expect} from '@playwright/test';\nexport function check() {\n"+
		strings.Repeat(annotations.String()+"expect(true).toBe(true);\n", 300)+"}\n")
	for _, name := range []string{"leaf", "one", "broken", "output"} {
		t.Run(name, func(t *testing.T) {
			source := []byte(`import {test} from '@playwright/test'; import {check} from './` + name + `'; test('unresolved', () => { check(); });`)
			report, err := Assess(context.Background(), source, nil, Options{Path: filepath.Join(dir, "resolution.spec.ts")})
			if err != nil || len(report.Tests) != 1 || report.Tests[0].Assertions.Count != 0 || report.Tests[0].Dimensions["assertionAdequacy"] != "unknown" {
				t.Fatalf("invalid graph must stay unresolved: %+v %v", report, err)
			}
		})
	}
}
