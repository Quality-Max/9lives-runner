package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/confirm"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

const confirmVariantKey = "NINE136_VARIANT"
const confirmVariantMarker = "synthetic-136-marker"

func TestConfirmEnvironmentVariantsRunOneWorkingTreeSpec(t *testing.T) {
	root, spec, _ := confirmRepository(t)
	dir := t.TempDir()
	broken, fixed := filepath.Join(dir, "unfixed.json"), filepath.Join(dir, "fixed.json")
	writeTestFile(t, broken, `{"NINE136_VARIANT":"`+confirmVariantMarker+`","NINE136_ONLY_UNFIXED":""}`)
	writeTestFile(t, fixed, `{"NINE136_VARIANT":""}`)
	t.Setenv(confirmVariantKey, "parent")
	t.Setenv("NINE136_ONLY_UNFIXED", "unforwarded")
	var values []string
	var presence []bool
	worker := &fakeConfirmWorker{runEnv: func(job runner.Job) runner.ProcessOutput {
		value := job.Env[confirmVariantKey]
		_, hasSideOnly := job.Env["NINE136_ONLY_UNFIXED"]
		values = append(values, value)
		presence = append(presence, hasSideOnly)
		// Changing the file after the first launch must not affect the fixed worker.
		_ = os.WriteFile(fixed, []byte(`{"NINE136_VARIANT":"unexpected drift"}`), 0o600)
		if value == "" {
			return runner.ProcessOutput{Executed: true}
		}
		return runner.ProcessOutput{Executed: true, ExitCode: 1, Stderr: []byte("Error: " + value)}
	}}
	code, stdout, stderr := runConfirm(t, worker, spec, "--format", "json", "--receipt-dir", filepath.Join(dir, "receipts"), "--unfixed-env", broken, "--fixed-env", fixed)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	report := confirmReport(t, stdout, stderr)
	if report.Verdict != confirm.Confirmed || report.Unfixed.ExecutedTests != 1 || report.Fixed.ExecutedTests != 1 ||
		!reflect.DeepEqual(worker.workDirs, []string{root, root}) || !reflect.DeepEqual(values, []string{confirmVariantMarker, ""}) ||
		!reflect.DeepEqual(presence, []bool{true, false}) || os.Getenv(confirmVariantKey) != "parent" {
		t.Fatal("variants did not run as isolated snapshots of the same spec")
	}
	if report.Unfixed.Environment.Digest == report.Fixed.Environment.Digest ||
		!reflect.DeepEqual(report.Fixed.Environment.Names, []string{confirmVariantKey}) {
		t.Fatal("missing or incorrect environment evidence")
	}
	assertNoConfirmMarker(t, filepath.Join(dir, "receipts"), stdout+stderr)
}

func assertNoConfirmMarker(t *testing.T, dir, output string) {
	t.Helper()
	if strings.Contains(output, confirmVariantMarker) {
		t.Fatal("synthetic environment value leaked into tool output")
	}
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		body, err := os.ReadFile(path)
		if strings.Contains(string(body), confirmVariantMarker) {
			return fmt.Errorf("synthetic environment value leaked into saved evidence")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestConfirmEnvironmentOmitsWorkerStartupDiagnostics(t *testing.T) {
	_, spec, _ := confirmRepository(t)
	dir := t.TempDir()
	input := filepath.Join(dir, "input.json")
	writeTestFile(t, input, `{"NINE136_VARIANT":"`+confirmVariantMarker+`"}`)
	worker := &fakeConfirmWorker{runEnv: func(job runner.Job) runner.ProcessOutput {
		return runner.ProcessOutput{ExitCode: 1, Stderr: []byte("Error: " + job.Env[confirmVariantKey])}
	}}
	receipts := filepath.Join(dir, "receipts")
	code, stdout, stderr := runConfirm(t, worker, spec, "--format", "json", "--receipt-dir", receipts,
		"--unfixed-env", input, "--fixed-env", input)
	if code != exitIncomplete || confirmReport(t, stdout, stderr).InconclusiveReason != "run-incomplete" {
		t.Fatal("broken worker startup must remain inconclusive")
	}
	assertNoConfirmMarker(t, receipts, stdout+stderr)
}

func TestConfirmEnvironmentFileAndModeValidation(t *testing.T) {
	dir := t.TempDir()
	valid := filepath.Join(dir, "empty.json")
	writeTestFile(t, valid, "{}")
	for name, content := range map[string]string{
		"duplicate": `{"VALID":"a","VALID":"b"}`, "reserved": `{"NODE_OPTIONS":"x"}`,
		"trailing": "{}{}", "null-value": `{"VALID":null}`, "invalid": `{"VALID":` + confirmVariantMarker,
		"nul": `{"VALID":"\u0000"}`, "file-too-large": strings.Repeat(" ", maxConfirmEnvFileBytes) + "{}",
	} {
		file := filepath.Join(dir, name)
		writeTestFile(t, file, content)
		worker := &fakeConfirmWorker{}
		code, _, stderr := runConfirm(t, worker, "test.spec.ts", "--unfixed-env", valid, "--fixed-env", file)
		if code != exitUsage || !strings.Contains(stderr, "fixed environment:") || strings.Contains(stderr, confirmVariantMarker) {
			t.Errorf("%s input did not fail safely", name)
		}
	}
	for _, args := range [][]string{
		{"--unfixed-env", valid}, {"--fixed-env", valid}, {"--fixed", "HEAD"},
		{"--unfixed-env", valid, "--fixed-env", valid, "--fixed="},
		{"--unfixed-env", valid, "--fixed-env", valid, "--unfixed="},
	} {
		code, _, stderr := runConfirm(t, &fakeConfirmWorker{}, append([]string{"test.spec.ts"}, args...)...)
		if code != exitUsage || !strings.Contains(stderr, "revision") {
			t.Fatal("partial or mixed mode did not fail before repository lookup")
		}
	}
}

func TestConfirmEnvironmentDigestIsPrivateToOneComparison(t *testing.T) {
	empty := mcpCallEnv{Names: []string{confirmVariantKey}, Values: map[string]string{confirmVariantKey: ""}}
	unset := mcpCallEnv{Names: []string{confirmVariantKey}, Values: map[string]string{}}
	left, right, err := environmentEvidence(confirmEnvironments{empty, empty})
	other, missing, err2 := environmentEvidence(confirmEnvironments{empty, unset})
	if err != nil || err2 != nil || left.Digest != right.Digest || left.Digest == other.Digest || other.Digest == missing.Digest {
		t.Fatal("digest must distinguish absent and empty and permit equality only within a comparison")
	}
}

func TestMCPConfirmEnvironmentVariantsUseAllowlist(t *testing.T) {
	root, _, _ := confirmRepository(t)
	t.Setenv(confirmVariantKey, "parent")
	worker := &fakeConfirmWorker{runEnv: func(job runner.Job) runner.ProcessOutput {
		value, ok := job.Env[confirmVariantKey]
		if !ok {
			return runner.ProcessOutput{}
		}
		if value == "" {
			return runner.ProcessOutput{Executed: true}
		}
		return runner.ProcessOutput{Executed: true, ExitCode: 1, Stderr: []byte("Error: " + value)}
	}}
	confirmExecutor = worker
	t.Cleanup(func() { confirmExecutor = nil })
	h := startMCP(t, root, func(s *mcpServer) {
		s.allowEnv = []string{confirmVariantKey}
		s.passEnv = []string{"NINE136_UNSET"}
	})
	for id, input := range []map[string]any{
		{"unfixed_env": map[string]string{}},
		{"unfixed_env": map[string]string{}, "fixed_env": nil},
		{"unfixed_env": map[string]string{}, "fixed_env": map[string]string{}, "unfixed": ""},
		{"unfixed_env": map[string]string{"NINE136_FORBIDDEN": confirmVariantMarker}, "fixed_env": map[string]string{}},
		{"unfixed_env": map[string]string{}, "fixed_env": map[string]string{}, "fixed_env_file": "file"},
	} {
		input["spec"] = "tests/repro.spec.ts"
		payload, failed := h.toolCall(t, id+1, "confirm_finding", input)
		if !failed || len(worker.workDirs) != 0 || strings.Contains(string(mustJSON(t, payload)), confirmVariantMarker) {
			t.Fatal("MCP accepted invalid variant arguments or returned their value")
		}
	}
	payload, failed := h.toolCall(t, 6, "confirm_finding", map[string]any{
		"spec":        "tests/repro.spec.ts",
		"unfixed_env": map[string]string{confirmVariantKey: confirmVariantMarker},
		"fixed_env":   map[string]string{confirmVariantKey: ""},
	})
	var result struct{ Report confirm.Report }
	if failed || json.Unmarshal([]byte(mustJSON(t, payload)), &result) != nil || result.Report.Verdict != confirm.Confirmed {
		t.Fatal("MCP variant comparison did not confirm")
	}
	for _, side := range []confirm.Revision{result.Report.Unfixed, result.Report.Fixed} {
		env := side.Environment.PassEnv
		if env == nil || !reflect.DeepEqual(env.Forwarded, []string{confirmVariantKey}) || !reflect.DeepEqual(env.Unset, []string{"NINE136_UNSET"}) {
			t.Fatal("MCP variant did not report effective environment names")
		}
	}
	assertNoConfirmMarker(t, filepath.Join(root, ".9lives"), string(mustJSON(t, payload)))
}
