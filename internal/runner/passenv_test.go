package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// passEnvSentinel stands in for a secret value. It must never appear in a
// result, a receipt or any other file the run writes.
const passEnvSentinel = "sentinel-value-9f3c1e7a-must-not-leak"

// A listed name that is unset is reported as unset, a set one as forwarded,
// and only names reach the result: a spec meant for a side stack must not
// fall back to its defaults without the result saying why.
func TestExecuteReportsForwardedAndUnsetPassEnvNames(t *testing.T) {
	t.Setenv("QUA135_SIDE_BASE_URL", passEnvSentinel)
	t.Setenv("QUA135_SIDE_API_PORT", "")
	t.Setenv("QUA135_SIDE_TOKEN", passEnvSentinel)
	os.Unsetenv("QUA135_SIDE_TOKEN")
	root := t.TempDir()
	plan := Plan{Version: PlanVersion, RunID: "run-pass-env-report", Jobs: []Job{fakeJob("job-pass-env", "success", 0)}, Skipped: []Skipped{}}
	summary, err := Execute(context.Background(), plan, ExecuteOptions{
		Timeout: 5 * time.Second, MaxAttempts: 1, ReceiptDir: root, Adapters: []Adapter{fakeAdapter{}},
		PassEnv: []string{"QUA135_SIDE_TOKEN", "QUA135_SIDE_BASE_URL", "QUA135_SIDE_API_PORT", "QUA135_SIDE_BASE_URL"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := &PassedEnvironment{Forwarded: []string{"QUA135_SIDE_API_PORT", "QUA135_SIDE_BASE_URL"}, Unset: []string{"QUA135_SIDE_TOKEN"}}
	if !reflect.DeepEqual(summary.PassEnv, want) {
		t.Fatalf("passEnv %+v, want %+v", summary.PassEnv, want)
	}
	// Reporting an unset name changes nothing about the verdict.
	if summary.Outcome != OutcomePassed || !summary.Complete {
		t.Fatalf("outcome %q complete=%v", summary.Outcome, summary.Complete)
	}
	persisted, err := LoadResult(root, plan.RunID)
	if err != nil || !reflect.DeepEqual(persisted.PassEnv, want) {
		t.Fatalf("persisted passEnv %+v: %v", persisted.PassEnv, err)
	}
	status, err := LoadStatus(root, plan.RunID)
	if err != nil || status.Result == nil || !reflect.DeepEqual(status.Result.PassEnv, want) {
		t.Fatalf("status %+v: %v", status.Result, err)
	}
	encoded, _ := json.Marshal(summary)
	if !strings.Contains(string(encoded), `"passEnv":{"forwarded":["QUA135_SIDE_API_PORT","QUA135_SIDE_BASE_URL"],"unset":["QUA135_SIDE_TOKEN"]}`) {
		t.Fatalf("result JSON %s", encoded)
	}
	assertNoSentinel(t, root, encoded)
}

func TestExecuteReportsEffectivePassEnvAcrossWorkers(t *testing.T) {
	for _, name := range []string{"QUA135_JOB", "QUA135_SERVICE", "CI", "FAKE_PROVIDER_KEY", "fake_provider_key", "NINELIVES_DEVICE_REUSE"} {
		t.Setenv(name, passEnvSentinel)
	}
	names := []string{"QUA135_JOB", "QUA135_SERVICE", "CI", "fake_provider_key", "NINELIVES_RUN_ID", "NINELIVES_DEVICE_REUSE"}
	executor := recordingExecutor{env: make(chan map[string]string, 2)}
	overridden := fakeJob("job-overridden", "success", 0)
	overridden.Env["QUA135_JOB"] = "job"
	plain := fakeJob("job-plain", "success", 0)
	plan := Plan{RunID: "run-pass-env-overrides", Jobs: []Job{plain, overridden}}
	root := t.TempDir()
	summary, err := Execute(context.Background(), plan, ExecuteOptions{
		Workers: 2, ReceiptDir: root, Executor: executor, Adapters: []Adapter{fakeAdapter{}},
		PassEnv: names, Services: fakeServices{environment: map[string]string{"QUA135_SERVICE": "service"}},
	})
	if err != nil || summary.Outcome != OutcomePassed {
		t.Fatalf("run outcome=%q err=%v", summary.Outcome, err)
	}
	want := &PassedEnvironment{
		Forwarded: []string{}, Unset: []string{}, Withheld: []string{"NINELIVES_DEVICE_REUSE", "fake_provider_key"},
		Overridden: []string{"CI", "NINELIVES_RUN_ID", "QUA135_JOB", "QUA135_SERVICE"},
	}
	if !reflect.DeepEqual(summary.PassEnv, want) {
		t.Fatalf("passEnv %+v, want %+v", summary.PassEnv, want)
	}
	if len(executor.env) != len(plan.Jobs) {
		t.Fatalf("got %d worker environments, want %d", len(executor.env), len(plan.Jobs))
	}
	for range plan.Jobs {
		env := <-executor.env
		_, hasCredential := env["fake_provider_key"]
		if hasCredential || env["NINELIVES_DEVICE_REUSE"] != "" || env["CI"] != "1" || env["NINELIVES_RUN_ID"] != plan.RunID || env["QUA135_SERVICE"] != "service" {
			t.Fatal("worker environment does not match the reported policy")
		}
		wantJob := passEnvSentinel
		if env["NINELIVES_JOB_ID"] == overridden.ID {
			wantJob = "job"
		}
		if env["QUA135_JOB"] != wantJob {
			t.Fatal("worker did not get the expected job or caller setting")
		}
	}
	encoded, err := json.Marshal(summary)
	if err != nil {
		t.Fatal(err)
	}
	assertNoSentinel(t, root, encoded)
}

func assertNoSentinel(t *testing.T, root string, outputs ...[]byte) {
	t.Helper()
	for _, output := range outputs {
		if strings.Contains(string(output), passEnvSentinel) {
			t.Fatal("a forwarded value reached the output")
		}
	}
	files := 0
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		files++
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), passEnvSentinel) {
			return fmt.Errorf("a forwarded value was written to %s", path)
		}
		return err
	})
	if err != nil || files == 0 {
		t.Fatalf("scanned %d files: %v", files, err)
	}
}

func TestExecuteWithoutPassEnvOmitsTheRecord(t *testing.T) {
	plan := Plan{Version: PlanVersion, RunID: "run-no-pass-env", Jobs: []Job{fakeJob("job-no-pass-env", "success", 0)}, Skipped: []Skipped{}}
	summary, _ := Execute(context.Background(), plan, ExecuteOptions{Timeout: 5 * time.Second, MaxAttempts: 1, ReceiptDir: t.TempDir(), Adapters: []Adapter{fakeAdapter{}}})
	encoded, _ := json.Marshal(summary)
	if summary.PassEnv != nil || strings.Contains(string(encoded), "passEnv") {
		t.Fatalf("passEnv reported without --pass-env: %s", encoded)
	}
}

func TestPassEnvReportIsBoundedAndShowsOnlySafeNames(t *testing.T) {
	names := []string{"QUA135_BAD\nNAME", strings.Repeat("N", maxPassEnvNameBytes+1)}
	for index := range MaxPassEnvNames + 5 {
		name := fmt.Sprintf("QUA135_SET_%03d", index)
		t.Setenv(name, passEnvSentinel)
		names = append(names, name)
	}
	for index := range 3 {
		names = append(names, fmt.Sprintf("QUA135_UNSET_%03d", index))
	}
	tracker := newPassEnvReport(names)
	tracker.observe(passedEnvironment(names), nil, nil)
	report := tracker.summary()
	if len(report.Unset) != 3 || len(report.Forwarded) != MaxPassEnvNames-3 || report.Omitted != 2+8 {
		t.Fatalf("forwarded %d unset %d omitted %d", len(report.Forwarded), len(report.Unset), report.Omitted)
	}
	if report.Forwarded[0] != "QUA135_SET_000" || report.Unset[2] != "QUA135_UNSET_002" {
		t.Fatalf("unsorted or wrong names: %v %v", report.Forwarded[:1], report.Unset)
	}
	if err := report.Validate(); err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(report)
	if strings.Contains(string(encoded), passEnvSentinel) || strings.Contains(string(encoded), "BAD") {
		t.Fatalf("unsafe record %s", encoded)
	}
	if newPassEnvReport(names).summary() != nil {
		t.Fatal("no prepared environment must give no record")
	}
}

// A saved result is untrusted: a record that is not the runner's own bounded,
// sorted name list is withheld, not shown.
func TestLoadResultWithholdsATamperedPassEnvRecord(t *testing.T) {
	for name, record := range map[string]string{
		"unsorted":                 `{"forwarded":["B","A"],"unset":[]}`,
		"duplicate":                `{"forwarded":["A"],"unset":["A"]}`,
		"control":                  `{"forwarded":["A\u001b[31m"],"unset":[]}`,
		"value-shaped":             `{"forwarded":["A=secret"],"unset":[]}`,
		"missing list":             `{"forwarded":["A"]}`,
		"negative more":            `{"forwarded":[],"unset":[],"omitted":-1}`,
		"wrong list type":          `{"forwarded":"PATH","unset":[]}`,
		"wrong record type":        `"PATH"`,
		"wrong optional list type": `{"forwarded":[],"unset":[],"withheld":true}`,
		"overlapping lists":        `{"forwarded":["PATH"],"unset":[],"overridden":["PATH"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			directory := filepath.Join(root, "run-tampered")
			if err := newRunStore(root, "run-tampered").Initialize(Plan{Version: PlanVersion, RunID: "run-tampered"}); err != nil {
				t.Fatal(err)
			}
			result := `{"version":2,"outcome":"passed","runId":"run-tampered","complete":true,"receipts":[],"passEnv":` + record + `}`
			if err := os.WriteFile(filepath.Join(directory, "result.json"), []byte(result), 0o644); err != nil {
				t.Fatal(err)
			}
			loaded, err := LoadResult(root, "run-tampered")
			if err != nil || loaded.Outcome != OutcomePassed || loaded.PassEnv != nil {
				t.Fatalf("result outcome=%q passEnv=%+v err=%v", loaded.Outcome, loaded.PassEnv, err)
			}
			status, err := LoadStatus(root, "run-tampered")
			if err != nil || status.State != "completed" || status.Result == nil || status.Result.PassEnv != nil {
				t.Fatalf("status state=%q result=%+v err=%v", status.State, status.Result, err)
			}
		})
	}
}

func TestPassEnvDoesNotHideMalformedResultFields(t *testing.T) {
	root := t.TempDir()
	runID := "run-tampered"
	store := newRunStore(root, runID)
	if err := store.Initialize(Plan{Version: PlanVersion, RunID: runID}); err != nil {
		t.Fatal(err)
	}
	result := `{"version":2,"runId":"run-tampered","complete":"yes","passEnv":{"forwarded":"PATH","unset":[]}}`
	if err := os.WriteFile(filepath.Join(root, runID, "result.json"), []byte(result), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadResult(root, runID); err == nil || !strings.Contains(err.Error(), "complete") {
		t.Fatalf("result should reject invalid complete field, got %v", err)
	}
	if _, err := LoadStatus(root, runID); err == nil || !strings.Contains(err.Error(), "complete") {
		t.Fatalf("status should reject invalid complete field, got %v", err)
	}
}
