package assessment

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestDiscoverSpecsFromDirectoriesFilesAndPatterns(t *testing.T) {
	root := writeTree(t, map[string]string{
		"tests/auth/login.spec.ts":      "x",
		"tests/cart.test.mjs":           "x",
		"tests/checkout.spec.tsx":       "x",
		"tests/helpers.ts":              "x",
		"tests/node_modules/a.spec.ts":  "x",
		"tests/.cache/b.spec.ts":        "x",
		"tests/fixtures/data.json":      "x",
		"other/explicit-helper.ts":      "x",
		"other/deep/nested/c.spec.js":   "x",
		"other/deep/nested/c.helper.js": "x",
	})
	if err := os.Symlink(filepath.Join(root, "tests/cart.test.mjs"), filepath.Join(root, "tests/link.spec.ts")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	for _, test := range []struct {
		inputs []string
		want   string
	}{
		// Directories take Playwright-named specs only, skipping dependencies,
		// hidden directories and symbolic links.
		{[]string{"tests"}, "tests/auth/login.spec.ts tests/cart.test.mjs tests/checkout.spec.tsx"},
		// An explicit file is taken as given; repeated inputs are de-duplicated.
		{[]string{"other/explicit-helper.ts", "tests/auth", "tests/auth/login.spec.ts"}, "other/explicit-helper.ts tests/auth/login.spec.ts"},
		// ** matches zero or more directories; a pattern takes any matching file.
		{[]string{"**/*.spec.ts"}, "tests/auth/login.spec.ts"},
		{[]string{"other/**/c.*.js"}, "other/deep/nested/c.helper.js other/deep/nested/c.spec.js"},
		{[]string{"tests/*.spec.tsx"}, "tests/checkout.spec.tsx"},
	} {
		files, err := DiscoverSpecs(test.inputs)
		if err != nil {
			t.Fatalf("%v: %v", test.inputs, err)
		}
		if got := filepath.ToSlash(strings.Join(files, " ")); got != test.want {
			t.Fatalf("%v discovered %q, want %q", test.inputs, got, test.want)
		}
	}
	for _, inputs := range [][]string{{"missing"}, {"other/fixtures"}, {"tests/*.cy.ts"}, {"tests/[.ts"}} {
		if _, err := DiscoverSpecs(inputs); err == nil {
			t.Fatalf("%v accepted", inputs)
		}
	}
}

func TestDiscoverSpecsBoundsTheFileCount(t *testing.T) {
	files := map[string]string{}
	for i := 0; i <= MaxSuiteFiles; i++ {
		files[fmt.Sprintf("tests/d%d/t%d.spec.ts", i%16, i)] = ""
	}
	root := writeTree(t, files)
	if _, err := DiscoverSpecs([]string{filepath.Join(root, "tests")}); err == nil || !strings.Contains(err.Error(), "more than 2048") {
		t.Fatalf("unbounded discovery: %v", err)
	}
}

func TestAssessSuiteRecordsFileFailuresAndSummarizes(t *testing.T) {
	requireNode(t)
	spec := func(body string) []byte {
		return []byte("import {test,expect} from '@playwright/test';\n" + body)
	}
	inputs := []SuiteInput{
		{Path: "a.spec.ts", Source: spec("test.skip(isWeekend(), 'r');\ntest('a', async ({page}) => { await page.waitForTimeout(1); });\ntest('b', () => { expect(1).toBe(1); });\n")},
		{Path: "broken.spec.ts", Source: spec("test('x', () => {\n")},
		{Path: "empty.spec.ts", Source: []byte{}},
		{Path: "unreadable.spec.ts", Error: "source-limit"},
		{Path: "c.spec.ts", Source: spec("test('c', async ({page}) => { await page.waitForTimeout(1); });\n")},
		{Path: "tests/typed.spec.js", Source: spec("const n: string = 'x';\ntest('t', () => { expect(n).toBe('x'); });\n")},
	}
	suite, err := AssessSuite(context.Background(), inputs, []byte(contractJSON), Options{})
	if err != nil {
		t.Fatal(err)
	}
	var outcomes []string
	for _, file := range suite.Files {
		if file.Report != nil {
			outcomes = append(outcomes, file.Path+"=ok")
		} else {
			outcomes = append(outcomes, file.Path+"="+file.Error)
		}
	}
	if strings.Join(outcomes, " ") != "a.spec.ts=ok broken.spec.ts=syntax empty.spec.ts=source-limit unreadable.spec.ts=source-limit c.spec.ts=ok tests/typed.spec.js=typescript-in-javascript" {
		t.Fatalf("per-file outcomes %v", outcomes)
	}
	s := suite.Summary
	// The shared conditional skip counts once; each wait has no assertion after it.
	if s.Files != 6 || s.Assessed != 2 || s.Failed != 4 || s.Tests != 3 || s.Findings != 5 ||
		s.Rules["fixed-wait"] != 2 || s.Rules["conditional-skip"] != 1 || s.Rules["no-direct-assertion"] != 2 || s.Rules["analysis-limit/unresolved-helper"] != 0 {
		t.Fatalf("summary %+v", s)
	}
	if suite.Version != SuiteVersion || suite.Policy != suitePolicy || suite.Completeness != "partial" || suite.Execution != "not_run" || suite.RequirementsSHA256 != digest([]byte(contractJSON)) {
		t.Fatalf("suite identity %+v", suite)
	}
	if !strings.Contains(strings.Join(suite.Limits, "\n"), "Some files could not be assessed") {
		t.Fatal("failed files not listed as a limit")
	}
}

func TestAssessSuiteCreditsCrossFileMappings(t *testing.T) {
	requireNode(t)
	const count = `
// @9l-requirement checkout-order
test('count', () => {
  // @9l-outcome order-count
  expect(1).toBe(1);
});`
	const items = `
// @9l-requirement checkout-order
test('items', () => {
  // @9l-outcome order-items
  expect(['tea']).toEqual(['tea']);
});`
	const unmapped = `
// @9l-requirement checkout-order
test('unmapped', () => {
  expect(1).toBe(1);
});`
	spec := func(path, body string) SuiteInput {
		return SuiteInput{Path: path, Source: []byte("import {test, expect} from '@playwright/test';\n" + body)}
	}
	contract := []byte(contractJSON)
	t.Run("complementary files cover each other", func(t *testing.T) {
		a, b := spec("a.spec.ts", count+unmapped), spec("b.spec.ts", items)
		suite, err := AssessSuite(context.Background(), []SuiteInput{a, b}, contract, Options{})
		if err != nil {
			t.Fatal(err)
		}
		for _, test := range []Test{suite.Files[0].Report.Tests[0], suite.Files[1].Report.Tests[0]} {
			if len(test.Findings) != 0 || test.Dimensions["intentAlignment"] != "unknown" {
				t.Fatalf("cross-file mapping was not credited: %+v", test)
			}
		}
		test := suite.Files[0].Report.Tests[1]
		if len(test.Findings) != 2 || !hasFinding(test, CodeMapsNoOutcome, "order-count") ||
			!hasFinding(test, CodeMapsNoOutcome, "order-items") || test.Dimensions["intentAlignment"] != "concern" {
			t.Fatalf("test with no mapping lost its own findings: %+v", test)
		}
		summary := suite.Summary
		if summary.Findings != 2 || len(summary.Rules) != 1 || summary.Rules["unmapped-outcome/maps-no-outcome"] != 2 {
			t.Fatalf("suite summary counts resolved gaps: %+v", summary)
		}
		single, err := Assess(context.Background(), a.Source, contract, Options{Path: a.Path})
		if err != nil {
			t.Fatal(err)
		}
		if test := single.Tests[0]; !hasFinding(test, CodeUnmappedInFile, "order-items") || test.Dimensions["intentAlignment"] != "concern" {
			t.Fatalf("single-file mapping lost its file-scoped gap: %+v", test)
		}
	})
	t.Run("partial suite credits only enabled tests of the same requirement", func(t *testing.T) {
		contract := []byte(strings.Replace(contractJSON, `{"id":"order-items"`, `{"id":"order-total","description":"Order total"},{"id":"order-items"`, 1))
		inputs := []SuiteInput{
			spec("count.spec.ts", count),
			spec("total.spec.ts", strings.Replace(items, "order-items", "order-total", 1)),
			spec("disabled.spec.ts", strings.Replace(items, "test('items'", "test.skip('items'", 1)),
			spec("conditional.spec.ts", "test.skip(isWeekend(), 'conditional');\n"+items),
			spec("unrelated.spec.ts", strings.Replace(items, "checkout-order", "confirmation", 1)),
			spec("broken.spec.ts", items+"\ntest('broken', () => {"),
		}
		suite, err := AssessSuite(context.Background(), inputs, contract, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if file := suite.Files[5]; file.Error != "syntax" || file.Report != nil {
			t.Fatalf("broken file was assessed: %+v", file)
		}
		for _, file := range suite.Files[:2] {
			test := file.Report.Tests[0]
			if len(test.Findings) != 1 || !hasFinding(test, CodeUnmappedInSuite, "order-items") ||
				test.Dimensions["intentAlignment"] != "concern" || !strings.Contains(test.Findings[0].Message, "assessed files of this suite") {
				t.Fatalf("%s: wrong gaps for the assessed scope: %+v", file.Path, test)
			}
		}
		if test := suite.Files[2].Report.Tests[0]; test.Dimensions["intentAlignment"] != "unknown" || !hasFinding(test, "disabled-test", "") {
			t.Fatalf("disabled test lost its own mapping or disabled finding: %+v", test)
		}
		summary := suite.Summary
		if summary.Failed != 1 || summary.Assessed != 5 || summary.Findings != 4 ||
			summary.Rules["unmapped-outcome/unmapped-in-suite"] != 1 ||
			summary.Rules["unmapped-outcome/maps-no-outcome"] != 1 ||
			summary.Rules["disabled-test"] != 1 || summary.Rules["conditional-skip"] != 1 {
			t.Fatalf("partial suite summary: %+v", summary)
		}
	})
}

func TestAssessSuiteStopsAtCancellation(t *testing.T) {
	requireNode(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	suite, err := AssessSuite(ctx, []SuiteInput{{Path: "a.spec.ts", Source: []byte("const a = 1;")}, {Path: "b.spec.ts", Source: []byte("const b = 1;")}}, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range suite.Files {
		if file.Report != nil || file.Error != "cancelled" {
			t.Fatalf("cancelled suite produced %+v", file)
		}
	}
	if suite.Summary.Failed != 2 || suite.RequirementsSHA256 != "" {
		t.Fatalf("summary %+v", suite.Summary)
	}
}

func TestAssessSuiteRetriesAFileWhoseAnalyzerTimedOutOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture; Windows process ownership is tested separately")
	}
	node := requireNode(t)
	previous := suiteFileTimeout
	t.Cleanup(func() { suiteFileTimeout = previous })
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	source := []byte("import {test,expect} from '@playwright/test';\ntest('a', () => { expect(1).toBe(1); });\n")
	for _, test := range []struct {
		name, slow string
		budget     time.Duration
		want       string
	}{
		// Slow only on the first run: the retry, alone, succeeds. It needs
		// real headroom: on the slowest CI runners under -race, Node startup
		// alone can exceed a 2s budget and turn a transient timeout into a
		// persistent one.
		{"transient", "if /bin/mkdir %s 2>/dev/null; then /bin/sleep 8; fi\n", 5 * time.Second, ""},
		// Always slow: the file stays a timeout; nothing is invented. No run
		// is meant to finish, so the budget needs no headroom.
		{"persistent", "/bin/sleep 8\n", time.Second, "timeout"},
	} {
		t.Run(test.name, func(t *testing.T) {
			suiteFileTimeout = test.budget
			dir := t.TempDir()
			// Trusted test paths, quoted for /bin/sh; no user-provided text.
			wrapper := "#!/bin/sh\n" + strings.Replace(test.slow, "%s", quote(filepath.Join(dir, "first")), 1) + "exec " + quote(node) + " \"$@\"\n"
			if err := os.WriteFile(filepath.Join(dir, "node"), []byte(wrapper), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			suite, err := AssessSuite(context.Background(), []SuiteInput{{Path: "a.spec.ts", Source: source}}, nil, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if file := suite.Files[0]; file.Error != test.want || (test.want == "") != (file.Report != nil) {
				t.Fatalf("file %+v, want error %q", file, test.want)
			}
		})
	}
}

func TestAssessSuiteCountsAFileWithNoTestsSeparately(t *testing.T) {
	requireNode(t)
	inputs := []SuiteInput{
		{Path: "api.spec.ts", Source: []byte("import {test,expect} from '@playwright/test';\nimport {seed} from './helpers';\ntest('a', async ({request}) => { await seed(request); expect(1).toBe(1); });\n")},
		{Path: "helpers.ts", Source: []byte("export async function seed(request) { return (await request.post('/seed')).json(); }\n")},
	}
	suite, err := AssessSuite(context.Background(), inputs, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	s := suite.Summary
	if s.Files != 2 || s.Assessed != 1 || s.NoTests != 1 || s.Unrecognized != 0 || s.Failed != 0 || s.Tests != 1 {
		t.Fatalf("summary %+v", s)
	}
	if !strings.Contains(strings.Join(suite.Limits, "\n"), NoTestsLimit) {
		t.Fatalf("suite limits %q", suite.Limits)
	}
}

func TestAssessSuiteCountsUnrecognizedTestImportsAsNotAssessed(t *testing.T) {
	requireNode(t)
	inputs := []SuiteInput{
		{Path: "ok.spec.ts", Source: []byte("import {test,expect} from '@playwright/test';\ntest('a', () => { expect(1).toBe(1); });\n")},
		{Path: "e2e.spec.ts", Source: []byte("import {test,expect} from 'e2e';\ntest('b', () => { expect(1).toBe(1); });\n")},
	}
	suite, err := AssessSuite(context.Background(), inputs, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	s := suite.Summary
	if s.Files != 2 || s.Assessed != 1 || s.Unrecognized != 1 || s.Failed != 0 || s.Tests != 1 {
		t.Fatalf("summary %+v", s)
	}
	report := suite.Files[1].Report
	if report == nil || strings.Join(report.UnrecognizedTestImports, ",") != "e2e" || !strings.Contains(strings.Join(report.Limits, "\n"), "unrecognized-test-import e2e") {
		t.Fatalf("e2e file report %+v", report)
	}
}
