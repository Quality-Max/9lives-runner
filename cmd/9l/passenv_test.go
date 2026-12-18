package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

func TestPassEnvAcceptsNamesOnly(t *testing.T) {
	var names envNames
	if err := names.Set("BASE_URL, TEST_USER"); err != nil || len(names) != 2 || names[1] != "TEST_USER" {
		t.Fatalf("names=%v err=%v", names, err)
	}
	for _, invalid := range []string{"TOKEN=secret", "", "A B"} {
		if err := (&envNames{}).Set(invalid); err == nil {
			t.Fatalf("%q must be rejected so values never reach argv", invalid)
		}
	}
}

// passEnvSecret stands in for a secret value forwarded with --pass-env. It
// must never appear in output, results or receipts.
const passEnvSecret = "sentinel-value-4b81d2c0-must-not-leak"

// passEnvProject is a project whose Playwright stand-in passes only when the
// set variable arrived and the unset one did not, so a passing run proves
// what was forwarded. It never prints the value.
func passEnvProject(t *testing.T) string {
	t.Helper()
	passed := `{"stats":{"duration":1},"suites":[{"specs":[{"tests":[{"status":"expected","results":[{"status":"passed"}]}]}]}]}`
	script := "[ \"$QUA135_SIDE_BASE_URL\" = '" + passEnvSecret + "' ] || exit 7\n[ -z \"${QUA135_SIDE_PORT+x}\" ] || exit 8\n" +
		"printf '%s' '" + passed + "' > \"$PLAYWRIGHT_JSON_OUTPUT_FILE\"\nexit 0\n"
	return writeProject(t, script, map[string]string{"side.spec.ts": "import { test } from '@playwright/test';\ntest('side stack', async () => {});\n"})
}

func setPassEnvVariables(t *testing.T) {
	t.Helper()
	t.Setenv("QUA135_SIDE_BASE_URL", passEnvSecret)
	t.Setenv("QUA135_SIDE_PORT", passEnvSecret)
	os.Unsetenv("QUA135_SIDE_PORT")
}

var wantPassEnv = map[string]any{"forwarded": []any{"QUA135_SIDE_BASE_URL"}, "unset": []any{"QUA135_SIDE_PORT"}}

func assertNoPassEnvSecret(t *testing.T, root string, outputs ...string) {
	t.Helper()
	for _, output := range outputs {
		if strings.Contains(output, passEnvSecret) {
			t.Fatal("a forwarded value reached the output")
		}
	}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filepath.Base(path) == "playwright" {
			return err // the stand-in script itself holds the expected value
		}
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), passEnvSecret) {
			return fmt.Errorf("a forwarded value was written to %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// `9l run --pass-env` and `9l result` name a listed variable that was not set
// instead of letting the spec fall back to its defaults unnoticed.
func TestRunAndResultReportPassEnvNames(t *testing.T) {
	root := passEnvProject(t)
	setPassEnvVariables(t)
	t.Chdir(root)
	var jsonOut, jsonErr bytes.Buffer
	code := run([]string{"run", "side.spec.ts", "--pass-env", "QUA135_SIDE_PORT,QUA135_SIDE_BASE_URL", "--receipt-dir", "receipts", "--format", "json", "--timeout", "30s"}, &jsonOut, &jsonErr)
	var result map[string]any
	if err := json.Unmarshal(jsonOut.Bytes(), &result); err != nil || code != exitPassed || result["outcome"] != "passed" {
		t.Fatalf("code=%d stdout=%s stderr=%s", code, jsonOut.String(), jsonErr.String())
	}
	if !reflect.DeepEqual(result["passEnv"], wantPassEnv) {
		t.Fatalf("passEnv %v", result["passEnv"])
	}
	runID := result["runId"].(string)
	var textOut, textErr bytes.Buffer
	if code := run([]string{"result", runID, "--receipt-dir", "receipts", "--format", "text"}, &textOut, &textErr); code != 0 {
		t.Fatalf("result code=%d stderr=%s", code, textErr.String())
	}
	text := textOut.String()
	// The caller typed both names: the one that was not set is reported and
	// the one that was forwarded as asked is not echoed.
	if strings.Contains(text, "--pass-env forwarded") || !strings.Contains(text, "--pass-env NOT SET, not forwarded: QUA135_SIDE_PORT\n") {
		t.Fatalf("text result %q", text)
	}
	var savedOut bytes.Buffer
	if code := run([]string{"result", runID, "--receipt-dir", "receipts", "--format", "json"}, &savedOut, &textErr); code != 0 || !strings.Contains(savedOut.String(), `"passEnv":{"forwarded":["QUA135_SIDE_BASE_URL"],"unset":["QUA135_SIDE_PORT"]}`) {
		t.Fatalf("saved result %s", savedOut.String())
	}
	assertNoPassEnvSecret(t, root, jsonOut.String(), jsonErr.String(), text, textErr.String(), savedOut.String())
}

func TestPrintResultAndRepeatShowPassEnvNames(t *testing.T) {
	passEnv := &runner.PassedEnvironment{Forwarded: []string{"BASE_URL"}, Unset: []string{"SIDE_PORT"}, Withheld: []string{"PROVIDER_KEY"}, Overridden: []string{"CI"}, Omitted: 2}
	var out bytes.Buffer
	// Names a project file added were not typed by the caller, so the run
	// that used one lists what it forwarded.
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomePassed, Complete: true, PassEnv: passEnv, ProjectSettings: &runner.ProjectSettings{Path: projectSettingsPath}})
	printRepeatSummary(&out, RepeatSummary{Outcome: "passed", PassEnv: passEnv}, "")
	for _, want := range []string{"--pass-env forwarded: BASE_URL\n", "--pass-env NOT SET, not forwarded: SIDE_PORT\n", "--pass-env withheld service credentials: PROVIDER_KEY\n", "--pass-env overridden by worker configuration: CI\n", "--pass-env: 2 more listed name(s) not shown\n"} {
		if strings.Count(out.String(), want) != 2 {
			t.Fatalf("missing %q in %q", want, out.String())
		}
	}
	// Without a project file every name came from the command line: only
	// the names that did not arrive as given are reported.
	out.Reset()
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomePassed, Complete: true, PassEnv: passEnv})
	if strings.Contains(out.String(), "forwarded: BASE_URL") || strings.Count(out.String(), "--pass-env") != 4 {
		t.Fatalf("typed names were echoed, or a problem was dropped: %q", out.String())
	}
	out.Reset()
	printResult(&out, runner.RunSummary{Outcome: runner.OutcomePassed, Complete: true})
	if strings.Contains(out.String(), "pass-env") {
		t.Fatalf("no --pass-env but %q", out.String())
	}
	summary := RepeatSummary{}
	summary.add(runner.RunSummary{Outcome: runner.OutcomePassed, Complete: true, PassEnv: passEnv}, false)
	summary.add(runner.RunSummary{Outcome: runner.OutcomePassed, Complete: true}, false)
	if summary.PassEnv != passEnv {
		t.Fatalf("repeat passEnv %+v", summary.PassEnv)
	}
}

// The MCP server reads --pass-env once at startup; run_test and heal_test
// say which of those names reached the test process.
func TestMCPRunAndHealReportPassEnvNames(t *testing.T) {
	root := passEnvProject(t)
	setPassEnvVariables(t)
	h := startMCP(t, root, func(s *mcpServer) {
		s.passEnv = []string{"QUA135_SIDE_BASE_URL", "QUA135_SIDE_PORT"}
		s.provider = scriptedProvider{"no candidate"}
	})
	// run_test names only what did not arrive; the saved result lists every name.
	payload, isError := h.toolCall(t, 1, "run_test", map[string]any{"spec": "side.spec.ts"})
	if isError || payload["status"] != "passed" || !reflect.DeepEqual(payload["passEnv"], map[string]any{"unset": []any{"QUA135_SIDE_PORT"}}) {
		t.Fatalf("run_test %v (isError=%v)", payload, isError)
	}
	var saved runner.RunSummary
	if raw, err := os.ReadFile(filepath.Join(".9lives/receipts", payload["runId"].(string), "result.json")); err != nil || json.Unmarshal(raw, &saved) != nil ||
		saved.PassEnv == nil || !reflect.DeepEqual(saved.PassEnv.Forwarded, []string{"QUA135_SIDE_BASE_URL"}) {
		t.Fatalf("saved result passEnv %+v (%v)", saved.PassEnv, err)
	}
	healed, isError := h.toolCall(t, 2, "heal_test", map[string]any{"spec": "side.spec.ts"})
	if isError || healed["state"] != "passed" || !reflect.DeepEqual(healed["passEnv"], wantPassEnv) {
		t.Fatalf("heal_test %v (isError=%v)", healed, isError)
	}
	assertNoPassEnvSecret(t, root, mustJSON(t, payload), mustJSON(t, healed))
}

func TestMCPPerCallEnvironmentReachesRunAndHeal(t *testing.T) {
	root := passEnvProject(t)
	setPassEnvVariables(t)
	t.Setenv("QUA135_ALLOW_ONLY", passEnvSecret)
	h := startMCP(t, root, func(s *mcpServer) {
		s.passEnv = []string{"QUA135_SIDE_PORT"}
		s.allowEnv = []string{"QUA135_SIDE_BASE_URL", "QUA135_ALLOW_ONLY"}
	})
	for i, tool := range []string{"run_test", "heal_test"} {
		args := map[string]any{"spec": "side.spec.ts", "env": map[string]string{
			"QUA135_SIDE_BASE_URL": passEnvSecret, "QUA135_ALLOW_ONLY": "",
		}}
		payload, isError := h.toolCall(t, i+1, tool, args)
		want := map[string]any{
			"forwarded": []any{"QUA135_ALLOW_ONLY", "QUA135_SIDE_BASE_URL"},
			"unset":     []any{"QUA135_SIDE_PORT"},
		}
		if tool == "run_test" {
			delete(want, "forwarded")
		}
		if isError || (payload["status"] != "passed" && payload["state"] != "passed") ||
			!reflect.DeepEqual(payload["passEnv"], want) {
			t.Fatalf("%s did not pass with its resolved environment", tool)
		}
		assertNoPassEnvSecret(t, root, mustJSON(t, payload))
	}
}

func TestMCPConfirmFindingReportsPassEnvNames(t *testing.T) {
	root, _, _ := confirmRepository(t)
	setPassEnvVariables(t)
	worker := &fakeConfirmWorker{outcome: shopOutcome}
	confirmExecutor = worker
	t.Cleanup(func() { confirmExecutor = nil })
	h := startMCP(t, root, func(s *mcpServer) { s.passEnv = []string{"QUA135_SIDE_PORT", "QUA135_SIDE_BASE_URL"} })
	payload, isError := h.toolCall(t, 1, "confirm_finding", map[string]any{"spec": "tests/repro.spec.ts", "unfixed": "HEAD~1"})
	if isError && strings.Contains(fmt.Sprint(payload["error"]), "could not be linked") && runtime.GOOS == "windows" {
		t.Skip("this Windows account cannot create symbolic links")
	}
	report, _ := payload["report"].(map[string]any)
	if isError || report == nil || report["verdict"] != "confirmed" || !reflect.DeepEqual(payload["passEnv"], wantPassEnv) {
		t.Fatalf("confirm_finding %v", payload)
	}
	if _, ok := report["passEnv"]; ok {
		t.Fatal("the saved confirmation report must keep its own contract")
	}
	assertNoPassEnvSecret(t, root, mustJSON(t, payload))
}
