package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/assessment"
)

func TestAssessEarlyExitFindings(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		if os.Getenv("NINELIVES_REQUIRE_ASSESSMENT") == "1" {
			t.Fatal("CI requires Node for assessment qualification")
		}
		t.Skip("requires Node")
	}
	spec := filepath.Join(t.TempDir(), "exit.spec.ts")
	source := `import {test, expect} from '@playwright/test';
test('row count', () => {
  if (count === 0) return;
  expect(count).toBe(1);
});
test('rows in main loop', () => {
  for (const row of rows) {
    if (bad) break;
    expect(row.visible).toBe(true);
    expect(row.enabled).toBe(true);
  }
  expect(rows).toHaveLength(2);
});
test('callback returns', () => {
  rows.forEach(() => { if (bad) return; });
  expect(rows).toBeDefined();
});
`
	if err := os.WriteFile(spec, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	run := func(format string) {
		t.Helper()
		stdout.Reset()
		stderr.Reset()
		if code := assessCommand([]string{spec, "--format", format}, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
			t.Fatalf("advisory assessment exited %d: %s", code, &stderr)
		}
	}
	run("json")
	var report assessment.Report
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Tests) != 3 || report.Execution != "not_run" {
		t.Fatalf("unexpected assessment inventory or execution: %d tests, %s", len(report.Tests), report.Execution)
	}
	for i, want := range []struct {
		code, message string
		line, column  int
	}{
		{"early-return-skips-assertions", `"count === 0" path can bypass 1 later recognized assertion.`, 3, 20},
		{"early-break-skips-assertions", `"bad" path can bypass 2 later recognized assertions.`, 8, 14},
		{},
	} {
		result := report.Tests[i]
		var exits []assessment.Finding
		var flowLimit bool
		for _, finding := range result.Findings {
			if finding.Rule == "vacuous-path" {
				exits = append(exits, finding)
			}
			flowLimit = flowLimit || finding.Rule == "analysis-limit" && finding.Code == "conditional-flow"
		}
		if want.code == "" {
			if len(exits) != 0 {
				t.Fatalf("nested callback return reported as a test exit: %+v", exits)
			}
			continue
		}
		if len(exits) != 1 || !flowLimit || result.Dimensions["assertionAdequacy"] != "concern" {
			t.Fatalf("expected one finding, an independent flow limit and an assertion concern: %+v", result)
		}
		e := exits[0]
		if e.Code != want.code || e.Classification != "suspected" || e.Site != nil || e.Source != "" ||
			e.Line != want.line || e.Column != want.column || !strings.Contains(e.Message, want.message) ||
			!strings.Contains(e.Suggestion, "test.skip(condition, reason)") || !strings.Contains(e.Suggestion, "9l-partial") {
			t.Fatalf("unexpected early exit finding: %+v", e)
		}
	}

	run("text")
	for _, want := range []string{
		"vacuous-path/early-return-skips-assertions [suspected] at 3:20:",
		"vacuous-path/early-break-skips-assertions [suspected] at 8:14:",
		"Use test.skip(condition, reason) or a 9l-partial annotation.",
		"analysis limits in this file: conditional-flow ×3",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("text report lacks %q:\n%s", want, &stdout)
		}
	}
}
