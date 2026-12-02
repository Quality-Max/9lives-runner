package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

func TestIsolationCheckPairsRealPlaywrightOutcomes(t *testing.T) {
	root := browserProject(t)
	t.Chdir(root)
	writeTestFile(t, "package.json", `{"devDependencies":{"@playwright/test":"*"}}`)
	writeTestFile(t, "playwright.config.cjs", `module.exports = {
  testDir: './tests', outputDir: './existing-output', workers: 1, retries: 2,
  projects: [{name: 'one'}, {name: 'two'}]
};`)
	writeTestFile(t, "existing-output/owned.txt", "keep me")
	writeTestFile(t, "tests/a.spec.cjs", `const {test, expect} = require('@playwright/test');
const {writeFileSync, readFileSync} = require('node:fs');
const {join} = require('node:path');
test('duplicate title', ({}, info) => {
  const marker = join(info.project.outputDir, info.project.name + '-marker');
  writeFileSync(info.outputPath('fixture'), 'owned');
  writeFileSync(marker, 'owned');
  expect(readFileSync(marker, 'utf8')).toBe('owned');
});`)
	writeTestFile(t, "tests/b.spec.cjs", `const {test, expect} = require('@playwright/test');
const {existsSync} = require('node:fs');
const {join} = require('node:path');
test('duplicate title', ({}, info) => {
  expect(existsSync(join(info.project.outputDir, info.project.name + '-marker'))).toBe(false);
});
test('stable control', () => expect([1, 2]).toContain(2));`)

	for _, sdk := range []bool{false, true} {
		name := "plain"
		if sdk {
			name = "sdk"
		}
		t.Run(name, func(t *testing.T) {
			receipts := t.TempDir()
			args := []string{"run", "tests", "--isolation-check", "--format", "json", "--deadline", "3m", "--receipt-dir", receipts}
			if sdk {
				if _, err := os.Stat(filepath.Join("node_modules", "@9l", "playwright", "dist", "reporter.js")); err != nil {
					t.Skip("npm run build to run the SDK regression")
				}
				args = append(args, "--sdk")
			}
			var stdout, stderr bytes.Buffer
			if code := run(args, &stdout, &stderr); code != exitFailed {
				t.Fatalf("grouped exit = %d, want %d: %s", code, exitFailed, stderr.String())
			}
			var result struct {
				runner.RunSummary
				Isolation runner.IsolationReport
			}
			if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result.Outcome != runner.OutcomeFailed || len(result.Receipts) != 1 ||
				result.Receipts[0].ExecutedTests != 6 || result.Receipts[0].FailureCount != 2 ||
				result.Receipts[0].FlakyTests != 0 || len(result.Isolation.Comparisons) != 2 {
				t.Fatalf("grouped outcome %s, %d receipts and %d comparisons", result.Outcome, len(result.Receipts), len(result.Isolation.Comparisons))
			}
			if slices.ContainsFunc(result.Receipts[0].Evidence.Command, func(arg string) bool { return strings.HasPrefix(arg, "--retries=") }) {
				t.Fatal("grouped run replaced the configured retry policy")
			}
			ids := map[string]bool{}
			for _, spec := range result.Isolation.Comparisons {
				if spec.Status != "compared" || spec.Grouped == nil || spec.Solo == nil ||
					spec.Grouped.RunID != result.RunID || spec.Grouped.Status != runner.StatusFailed ||
					spec.Solo.RunID == result.RunID || spec.Solo.Status != runner.StatusPassed {
					t.Fatalf("missing paired runs: %+v", spec)
				}
				for _, path := range []string{spec.Grouped.ReceiptPath, spec.Solo.ReceiptPath} {
					if _, err := os.Stat(path); err != nil {
						t.Fatal(err)
					}
				}
				solo, err := os.ReadFile(filepath.Join(receipts, spec.Solo.RunID, "plan.json"))
				if err != nil {
					t.Fatal(err)
				}
				var plan runner.Plan
				if err := json.Unmarshal(solo, &plan); err != nil {
					t.Fatal(err)
				}
				if len(plan.Jobs) != 1 || !slices.Contains(plan.Jobs[0].Command, "--workers=1") ||
					!slices.Contains(plan.Jobs[0].Command, "--retries=0") {
					t.Fatal("solo plan must run one spec and worker with no retries")
				}
				differences := 0
				for _, test := range spec.Tests {
					if ids[test.TestID] || test.TestID == "" || test.GroupedOrder == 0 || test.SoloOrder == 0 {
						t.Fatalf("ambiguous identity or missing observed order: %+v", test)
					}
					ids[test.TestID] = true
					if test.Status == "co-location-dependent" {
						if test.Grouped != runner.TestFailed || test.Solo != runner.TestPassed || !test.GroupedRetried {
							t.Fatalf("unexpected difference: %+v", test)
						}
						differences++
					} else if test.Status != "same" || test.Grouped != runner.TestPassed || test.Solo != runner.TestPassed {
						t.Fatalf("stable test was not compared: %+v", test)
					}
				}
				if strings.HasSuffix(spec.Spec, "b.spec.cjs") && differences != 2 ||
					strings.HasSuffix(spec.Spec, "a.spec.cjs") && differences != 0 {
					t.Fatalf("%s had %d differences", filepath.Base(spec.Spec), differences)
				}
			}
			if len(ids) != 6 {
				t.Fatalf("compared %d unique tests, want 6", len(ids))
			}
			if raw, err := os.ReadFile("existing-output/owned.txt"); err != nil || string(raw) != "keep me" {
				t.Fatal("the project's existing output was changed")
			}
			if _, err := os.Stat(filepath.Join(receipts, result.RunID, "isolation.json")); err != nil {
				t.Fatal(err)
			}
		})
	}
}
