package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type isolationFixtureAdapter struct{ fakeAdapter }

func (isolationFixtureAdapter) Name() string        { return "playwright" }
func (isolationFixtureAdapter) EvidenceEnv() string { return "ISOLATION_FIXTURE_EVIDENCE" }

type isolationFixtureExecutor struct{ rows []isolationRow }

func (fixture isolationFixtureExecutor) Run(ctx context.Context, job Job, _ int) ProcessOutput {
	if job.Env["NINELIVES_RUN_ID"] != "run-isolation-budget" {
		<-ctx.Done()
		return ProcessOutput{Executed: true, ExitCode: -1, Err: ctx.Err()}
	}
	evidence, err := json.Marshal(fixture.rows)
	if err == nil {
		err = os.WriteFile(job.Env["NINELIVES_ISOLATION_EVIDENCE"], evidence, 0o600)
	}
	if err == nil {
		err = os.WriteFile(job.Env["ISOLATION_FIXTURE_EVIDENCE"], []byte(`{"outcome":"passed","assertions":2,"artifact":true}`), 0o600)
	}
	return ProcessOutput{Executed: true, Err: err}
}

func (isolationFixtureAdapter) Validate(raw []byte) (Validation, error) {
	validation, err := (fakeAdapter{}).Validate(raw)
	validation.ExecutedTests = 2
	return validation, err
}

func TestIsolationDeadlineKeepsGroupedVerdictAndReportsRemainingSpecs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := t.TempDir()
		plan := Plan{RunID: "run-isolation-budget", Version: PlanVersion}
		var rows []isolationRow
		for i, name := range []string{"a.spec.ts", "b.spec.ts"} {
			path := filepath.Join(root, name)
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			plan.Jobs = append(plan.Jobs, Job{ID: fmt.Sprintf("job-%03d", i+1), Spec: path, WorkDir: root,
				Adapter: "playwright", Command: []string{"playwright", "test", "/^" + path + "$/", "--reporter=json", "--retries=0"}})
		}
		groups, err := isolationGroups(plan)
		if err != nil || len(groups) != 1 || len(groups[0].specs) != 2 {
			t.Fatalf("grouping failed: %v", err)
		}
		for i, spec := range groups[0].specs {
			rows = append(rows, isolationRow{TestID: fmt.Sprintf("%x", sha256.Sum256([]byte(spec.job.Spec))),
				FileID: spec.fileID, Line: 1, Order: i + 1, Status: "expected"})
		}
		result, report, err := ExecuteIsolation(t.Context(), plan, 2*time.Second, func(Plan) ExecuteOptions {
			return ExecuteOptions{ReceiptDir: root, Executor: isolationFixtureExecutor{rows}, Adapters: []Adapter{isolationFixtureAdapter{}},
				Timeout: time.Minute}
		})
		if err != nil || result.Outcome != OutcomePassed || len(report.Comparisons) != 2 {
			t.Fatalf("grouped verdict changed: outcome=%s comparisons=%d err=%v", result.Outcome, len(report.Comparisons), err)
		}
		first, second := report.Comparisons[0], report.Comparisons[1]
		if first.Status != "incomplete" || first.Solo == nil || first.Solo.Status != StatusTimedOut ||
			len(first.Tests) != 1 || first.Tests[0].Status != "incomplete" {
			t.Fatalf("interrupted solo was not recorded: %+v", first)
		}
		if second.Status != "skipped" || second.Reason != "shared deadline exhausted" || second.Solo != nil ||
			len(second.Tests) != 1 || second.Tests[0].Solo != "not_run" {
			t.Fatalf("unstarted solo was not recorded: %+v", second)
		}
	})
}

func TestIsolationSkipsIncompatibleProjectSetupAndDeviceState(t *testing.T) {
	if reason := isolationSpecBlocker("file", []isolationRow{{FileID: "file", HasProjectSetup: true}}); !strings.Contains(reason, "project dependencies") {
		t.Fatalf("declared project setup was eligible for a solo run: %q", reason)
	}
	android := Receipt{Target: "android:example", AndroidRuntimes: []AndroidRuntime{{Device: "phone"}}}
	if reason := nativeSoloBlocker(android); !strings.Contains(reason, "physical Android") {
		t.Fatalf("physical Android was eligible for a solo run: %q", reason)
	}
	android.AndroidRuntimes[0].Emulator = "example"
	if reason := nativeSoloBlocker(android); !strings.Contains(reason, "cannot guarantee an owned emulator") {
		t.Fatalf("unbound emulator was eligible for a solo run: %q", reason)
	}
	simulated := Receipt{Target: "android:example", AndroidRuntimes: []AndroidRuntime{{Device: "apksim", Simulator: "1.1.17205650"}}}
	if reason := nativeSoloBlocker(simulated); !strings.Contains(reason, "apksim") || strings.Contains(reason, "physical") {
		t.Fatalf("apksim was described as another device: %q", reason)
	}
	group := Receipt{Target: "ios:example", IOSRuntimes: []IOSRuntime{{TestID: "test", Build: "1", Worker: "worker-1"}}}
	solo := Receipt{Target: group.Target, IOSRuntimes: []IOSRuntime{{TestID: "test", Build: "1", Worker: "worker-0"}}}
	if !compatibleIsolationState(group, solo, "test") {
		t.Fatal("fresh simulators with the same recorded runtime should compare across worker IDs")
	}
	solo.IOSRuntimes[0].Build = "2"
	if compatibleIsolationState(group, solo, "test") {
		t.Fatal("different device builds were compared")
	}
}

func TestIsolationGroupsKeepConfigurationsAndLineSelectors(t *testing.T) {
	first := Job{ID: "job-001", Adapter: "playwright", Spec: "example.spec.ts",
		Command: []string{"playwright", "test", "/^example.spec.ts$/:1", "--reporter=json", "--config=one.cjs"}}
	second := first
	second.ID = "job-002"
	second.Command = slices.Clone(first.Command)
	second.Command[2] = "/^example.spec.ts$/:2"
	third := second
	third.ID = "job-003"
	third.Command = slices.Clone(second.Command)
	third.Command[4] = "--config=two.cjs"

	groups, err := isolationGroups(Plan{Jobs: []Job{first, second, third}})
	if err != nil || len(groups) != 2 || len(groups[0].specs) != 1 || len(groups[1].specs) != 1 {
		t.Fatalf("jobs with different configurations were combined or one spec was split: %v", err)
	}
	if !slices.Equal(groups[0].specs[0].filters, []string{first.Command[2], second.Command[2]}) ||
		!slices.Equal(groups[1].specs[0].filters, []string{third.Command[2]}) {
		t.Fatal("one-spec invocation lost or added a line selector")
	}
}
