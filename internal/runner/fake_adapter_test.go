package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/contracttest"
)

type fakeAdapter struct{}

func (fakeAdapter) Name() string              { return "fake" }
func (fakeAdapter) Supports(path string) bool { return filepath.Ext(path) == ".fake" }
func (fakeAdapter) Plan(path, input string, index int) (Job, error) {
	return fakeJob(fmt.Sprintf("job-%03d", index), "success", 0), nil
}
func (fakeAdapter) Validate(stdout []byte) (Validation, error) {
	var result struct {
		Outcome    string `json:"outcome"`
		Assertions int    `json:"assertions"`
		Artifact   bool   `json:"artifact"`
	}
	if err := json.Unmarshal(stdout, &result); err != nil {
		return Validation{}, fmt.Errorf("malformed fake output: %w", err)
	}
	if !result.Artifact {
		return Validation{}, errors.New("required fake artifact is missing")
	}
	if result.Outcome == "none" {
		return Validation{}, NoTestsInSpecError{Reason: "fake report found no tests in this spec"}
	}
	if result.Outcome == "failed" {
		return Validation{FailureCount: 1, ExecutedTests: 1, VerifiedAssertions: result.Assertions, AssertionCoverage: "known", Description: "fake report"}, nil
	}
	if result.Outcome != "passed" {
		return Validation{}, errors.New("unknown fake outcome")
	}
	return Validation{ExecutedTests: 1, VerifiedAssertions: result.Assertions, AssertionCoverage: "known", Description: "fake report"}, nil
}

func TestFakeAdapterContractOutcomes(t *testing.T) {
	cases := []struct {
		name, mode string
		want       ReceiptStatus
		validated  bool
		// stop and failed are the persisted failure summary's stop token
		// and failed-test count; a passed receipt has no summary.
		stop   string
		failed int
	}{
		{name: "success", mode: "success", want: StatusPassed, validated: true},
		{name: "test failure", mode: "test-failure", want: StatusFailed, validated: true, stop: StopTestFailed, failed: 1},
		{name: "infrastructure failure", mode: "infrastructure", want: StatusError, stop: StopInvalidEvidence},
		{name: "nonzero without finding", mode: "infra-json", want: StatusError, validated: true, stop: StopExitWithoutFailure},
		{name: "malformed output", mode: "malformed", want: StatusError, stop: StopInvalidEvidence},
		{name: "missing artifact", mode: "missing-artifact", want: StatusError, stop: StopInvalidEvidence},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			job := fakeJob("job-001", test.mode, 0)
			plan := Plan{Version: 1, RunID: "run-" + test.mode, Jobs: []Job{job}}
			summary, _ := Execute(context.Background(), plan, ExecuteOptions{Workers: 1, Timeout: fakeWorkerLimit, MaxAttempts: 1, ReceiptDir: t.TempDir(), Adapters: []Adapter{fakeAdapter{}}})
			if len(summary.Receipts) != 1 || summary.Receipts[0].Status != test.want || summary.Receipts[0].Validated != test.validated {
				t.Fatalf("unexpected result: %#v", summary)
			}
			// The summary is in the receipt on disk, not only in the result.
			var persisted Receipt
			if raw, err := os.ReadFile(summary.Receipts[0].ReceiptPath); err != nil || json.Unmarshal(raw, &persisted) != nil {
				t.Fatalf("receipt unreadable: %v", err)
			}
			if got := persisted.FailureSummary; (got == nil) != (test.stop == "") || (got != nil && (got.Stop != test.stop || got.FailedTests != test.failed || got.Validate() != nil)) {
				t.Fatalf("failure summary %+v, want stop %q with %d failed", got, test.stop, test.failed)
			}
			if test.mode == "success" {
				canonical := filepath.Join(filepath.Dir(summary.Receipts[0].ReceiptPath), "execution-receipt-1.0.json")
				if _, err := os.Stat(canonical); err != nil {
					t.Fatalf("canonical receipt missing: %v", err)
				}
			}
		})
	}
}

func TestFakeAdapterTimeoutAndCancellation(t *testing.T) {
	for _, test := range []struct {
		name    string
		timeout time.Duration
		cancel  bool
		kind    string
	}{
		{name: "timeout", timeout: 50 * time.Millisecond, kind: "timeout"},
		{name: "cancellation", timeout: time.Second, cancel: true, kind: "canceled"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			if test.cancel {
				go func() { time.Sleep(40 * time.Millisecond); cancel() }()
			} else {
				defer cancel()
			}
			// The child would sleep a minute: ending well inside that proves
			// it was terminated, without tying the test to how fast a loaded
			// host starts a process and writes receipts (#232).
			started := time.Now()
			plan := Plan{Version: 1, RunID: "run-" + test.name, Jobs: []Job{fakeJob("job-001", "sleep", 60000)}}
			summary, _ := Execute(ctx, plan, ExecuteOptions{Workers: 1, Timeout: test.timeout, ReceiptDir: t.TempDir(), Adapters: []Adapter{fakeAdapter{}}})
			if elapsed := time.Since(started); elapsed > 15*time.Second {
				t.Fatalf("cancellation did not terminate the child: the run took %s", elapsed)
			}
			want := StatusCanceled
			if test.kind == "timeout" {
				want = StatusTimedOut
			}
			if len(summary.Receipts) != 1 || summary.Receipts[0].Status != want || summary.Receipts[0].Termination == nil || summary.Receipts[0].Termination.Kind != test.kind {
				t.Fatalf("unexpected termination: %#v", summary)
			}
			stop := map[string]string{"timeout": StopDeadline, "canceled": StopCanceled}[test.kind]
			if got := summary.Receipts[0].FailureSummary; got == nil || got.Stop != stop || got.FailedTests != 0 || got.Tests != nil {
				t.Fatalf("failure summary %+v, want stop %q", got, stop)
			}
		})
	}
}

func TestRunDeadlineIsNotReportedAsUserCancellation(t *testing.T) {
	plan := Plan{Version: 1, RunID: "run-deadline-not-cancel", Jobs: []Job{fakeJob("job-001", "sleep", 5000)}}
	summary, _ := Execute(context.Background(), plan, ExecuteOptions{
		Workers: 1, Timeout: 10 * time.Second, RunDeadline: 50 * time.Millisecond,
		ReceiptDir: t.TempDir(), Adapters: []Adapter{fakeAdapter{}},
	})
	if len(summary.Receipts) != 1 || summary.Receipts[0].Status == StatusCanceled {
		t.Fatalf("run deadline must not be reported as user cancellation: %#v", summary)
	}
}

func TestCanonicalReceiptMatchesPlatformModelOffline(t *testing.T) {
	cases := []struct {
		name, mode string
		timeout    time.Duration
		cancel     bool
	}{
		{name: "success", mode: "success", timeout: time.Second},
		{name: "test-failure", mode: "test-failure", timeout: time.Second},
		{name: "infrastructure", mode: "infrastructure", timeout: time.Second},
		{name: "malformed", mode: "malformed", timeout: time.Second},
		{name: "missing-artifact", mode: "missing-artifact", timeout: time.Second},
		{name: "timeout", mode: "sleep", timeout: 25 * time.Millisecond},
		{name: "cancelled", mode: "sleep", timeout: time.Second, cancel: true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if test.cancel {
				go func() { time.Sleep(20 * time.Millisecond); cancel() }()
			}
			root := t.TempDir()
			plan := Plan{Version: 1, RunID: "run-canonical-" + test.name, Jobs: []Job{fakeJob("job-001", test.mode, 5000)}}
			summary, _ := Execute(ctx, plan, ExecuteOptions{Workers: 1, Timeout: test.timeout, ReceiptDir: root, Adapters: []Adapter{fakeAdapter{}}})
			if len(summary.Receipts) != 1 {
				t.Fatalf("expected one terminal receipt: %#v", summary)
			}
			validateCanonicalReceiptSnapshot(t, filepath.Join(filepath.Dir(summary.Receipts[0].ReceiptPath), "execution-receipt-1.0.json"))
		})
	}
}

func validateCanonicalReceiptSnapshot(t *testing.T, receipt string) {
	t.Helper()
	contract := filepath.Join(contracttest.RunnerRoot(), "testdata", "contracts", "execution-receipt")
	if _, err := os.Stat(filepath.Join(contract, "execution_receipt.py")); err != nil {
		t.Fatalf("contract snapshot is required: %v", err)
	}
	python := contracttest.Python(t, "pydantic", "jsonschema")
	program := `import importlib.util,json,sys,jsonschema
p=sys.argv[1]
s=importlib.util.spec_from_file_location("execution_receipt",p+"/execution_receipt.py")
m=importlib.util.module_from_spec(s)
sys.modules[s.name]=m
s.loader.exec_module(m)
payload=json.load(open(sys.argv[2]))
schema=json.load(open(p+"/1.0.schema.json"))
m.ExecutionReceipt.model_validate(payload)
jsonschema.validate(payload,schema)
bad=dict(payload)
bad["schema_version"]="9.9"
try:
    jsonschema.validate(bad,schema)
except jsonschema.ValidationError:
    pass
else:
    raise AssertionError("schema accepted invalid version")
bad=dict(payload)
bad["terminal"]=dict(payload["terminal"])
bad["terminal"]["duration_seconds"]=-1
try:
    m.ExecutionReceipt.model_validate(bad)
except Exception:
    pass
else:
    raise AssertionError("model accepted negative duration")`

	command := exec.Command(python, "-c", program, contract, receipt)
	command.Dir = contracttest.RunnerRoot()
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("canonical receipt rejected by pinned platform model/schema: %v: %s", err, output)
	}
}

func TestBoundedConcurrencyAndRunIdentity(t *testing.T) {
	jobs := make([]Job, 4)
	for index := range jobs {
		jobs[index] = fakeJob(fmt.Sprintf("job-%03d", index+1), "sleep", 120)
	}
	root := t.TempDir()
	plan := Plan{Version: 1, RunID: "run-concurrency", Jobs: jobs}
	summary, err := Execute(context.Background(), plan, ExecuteOptions{Workers: 2, Timeout: fakeWorkerLimit, ReceiptDir: root, Adapters: []Adapter{fakeAdapter{}}})
	if err != nil {
		t.Fatal(err)
	}
	events, err := readEvents(filepath.Join(root, plan.RunID, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	active, maximum := 0, 0
	for _, event := range events {
		if event.Type == "attempt_started" {
			active++
			if active > maximum {
				maximum = active
			}
		}
		if event.Type == "attempt_finished" {
			active--
		}
	}
	if maximum != 2 {
		t.Fatalf("configured concurrency was not observed: max=%d events=%#v", maximum, events)
	}
	for _, receipt := range summary.Receipts {
		if receipt.RunID != plan.RunID || filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(receipt.ReceiptPath)))) != plan.RunID {
			t.Fatalf("receipt escaped originating run: %#v", receipt)
		}
	}
}

func TestDependencyOrderingAndCycleRejection(t *testing.T) {
	jobs := []Job{{ID: "second", DependsOn: []string{"first"}}, {ID: "first", DependsOn: []string{}}}
	ordered, dependent, err := orderJobs(jobs)
	if err != nil || !dependent || ordered[0].ID != "first" {
		t.Fatalf("bad dependency order: %#v %v", ordered, err)
	}
	_, _, err = orderJobs([]Job{{ID: "a", DependsOn: []string{"b"}}, {ID: "b", DependsOn: []string{"a"}}})
	if err == nil {
		t.Fatal("dependency cycle should be rejected")
	}
}

func TestAttemptAndOutputBudgetsAreEnforced(t *testing.T) {
	root := t.TempDir()
	plan := Plan{Version: 1, RunID: "run-attempt-budget", Jobs: []Job{fakeJob("job-001", "infrastructure", 0)}}
	summary, _ := Execute(context.Background(), plan, ExecuteOptions{Workers: 1, Timeout: 10 * time.Second, MaxAttempts: 2, MaxOutputBytes: 1024, ReceiptDir: root, Adapters: []Adapter{fakeAdapter{}}})
	if len(summary.Receipts) != 1 || summary.Receipts[0].Attempt != 2 {
		t.Fatalf("attempt limit was not enforced: %#v", summary)
	}
	for attempt := 1; attempt <= 2; attempt++ {
		path := filepath.Join(root, plan.RunID, "job-001", fmt.Sprintf("job-001-attempt-%03d", attempt), "receipt.json")
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("attempt %d receipt missing: %v", attempt, err)
		}
	}

	largePlan := Plan{Version: 1, RunID: "run-output-budget", Jobs: []Job{fakeJob("job-001", "large", 0)}}
	large, _ := Execute(context.Background(), largePlan, ExecuteOptions{Workers: 1, Timeout: fakeWorkerLimit, MaxAttempts: 1, MaxOutputBytes: 1024, ReceiptDir: t.TempDir(), Adapters: []Adapter{fakeAdapter{}}})
	if len(large.Receipts) != 1 || !large.Receipts[0].Evidence.StdoutTruncated || large.Receipts[0].Status != StatusError {
		t.Fatalf("output budget was not enforced: %#v", large)
	}
}

func TestNonRepeatableWorkerNeverRetriesIncompleteEvidence(t *testing.T) {
	job := fakeJob("job-001", "infrastructure", 0)
	job.Target = "android-fake:finance"
	summary, _ := Execute(context.Background(), Plan{Version: 1, RunID: "run-no-retry", Jobs: []Job{job}}, ExecuteOptions{MaxAttempts: 3, Timeout: 10 * time.Second, ReceiptDir: t.TempDir(), Adapters: []Adapter{fakeAdapter{}}})
	if len(summary.Receipts) != 1 || summary.Receipts[0].Attempt != 1 || summary.Receipts[0].Status != StatusError {
		t.Fatalf("unsafe retry: %+v", summary)
	}
}

// prefixAdapter accepts any output that starts like a passing fake report, so
// a truncated report would validate if the runner relied on parsing alone.
type prefixAdapter struct{ fakeAdapter }

func (prefixAdapter) Validate(stdout []byte) (Validation, error) {
	if !strings.HasPrefix(string(stdout), `{"outcome":"passed"`) {
		return Validation{}, errors.New("not a passing report")
	}
	return Validation{ExecutedTests: 1, AssertionCoverage: "unknown", Description: "prefix"}, nil
}

func TestTruncatedReportIsInvalidEvenWhenItsPrefixValidates(t *testing.T) {
	plan := Plan{Version: 1, RunID: "run-truncated-prefix", Jobs: []Job{fakeJob("job-001", "large", 0)}}
	summary, _ := Execute(context.Background(), plan, ExecuteOptions{Workers: 1, Timeout: fakeWorkerLimit, MaxAttempts: 1, MaxOutputBytes: 1024, ReceiptDir: t.TempDir(), Adapters: []Adapter{prefixAdapter{}}})
	receipt := summary.Receipts[0]
	if receipt.Validated || receipt.Status != StatusError || !receipt.Evidence.StdoutTruncated || receipt.Error != "structured report exceeded capture limit" {
		t.Fatalf("a truncated report validated: %#v", receipt)
	}
	// The same report under the limit validates, so the limit alone refused it.
	summary, _ = Execute(context.Background(), Plan{Version: 1, RunID: "run-untruncated-prefix", Jobs: []Job{fakeJob("job-001", "large", 0)}}, ExecuteOptions{Workers: 1, Timeout: fakeWorkerLimit, MaxAttempts: 1, MaxOutputBytes: 8192, ReceiptDir: t.TempDir(), Adapters: []Adapter{prefixAdapter{}}})
	if receipt := summary.Receipts[0]; !receipt.Validated || receipt.Status != StatusPassed {
		t.Fatalf("an untruncated report was refused: %#v", receipt)
	}
}

func TestPersistedOutputSizeDescribesTheRedactedFile(t *testing.T) {
	plan := Plan{Version: 1, RunID: "run-redacted-size", Jobs: []Job{fakeJob("job-001", "redactable", 0)}}
	summary, _ := Execute(context.Background(), plan, ExecuteOptions{Workers: 1, Timeout: fakeWorkerLimit, MaxAttempts: 1, ReceiptDir: t.TempDir(), Adapters: []Adapter{fakeAdapter{}}})
	receipt := summary.Receipts[0]
	persisted, err := os.ReadFile(receipt.Evidence.StdoutPath)
	if err != nil {
		t.Fatal(err)
	}
	// Redaction grows this output; the recorded size must match the bytes
	// whose SHA-256 the receipt records, not the output before redaction.
	if !strings.Contains(string(persisted), "[REDACTED]") || receipt.Evidence.Artifacts[0].Bytes != int64(len(persisted)) {
		t.Fatalf("recorded %d bytes for a %d-byte file: %s", receipt.Evidence.Artifacts[0].Bytes, len(persisted), persisted)
	}
}

func TestSharedRunDeadlineIsClassified(t *testing.T) {
	plan := Plan{Version: 1, RunID: "run-deadline", Jobs: []Job{fakeJob("job-001", "sleep", 5000)}}
	summary, _ := Execute(context.Background(), plan, ExecuteOptions{Workers: 1, Timeout: 10 * time.Second, RunDeadline: 50 * time.Millisecond, ReceiptDir: t.TempDir(), Adapters: []Adapter{fakeAdapter{}}})
	if len(summary.Receipts) != 1 || summary.Receipts[0].Termination == nil || summary.Receipts[0].Termination.Kind != "timeout" {
		t.Fatalf("run deadline was not classified: %#v", summary)
	}
}

func TestPersistedStatusResultAndExternalCancellation(t *testing.T) {
	root := t.TempDir()
	// A minute-long child and generous bounds: only a cancellation that
	// reaches the child can end the run in time, however slow the host (#232).
	plan := Plan{Version: 1, RunID: "run-external-cancel", Jobs: []Job{fakeJob("job-001", "sleep", 60000)}}
	done := make(chan RunSummary, 1)
	go func() {
		summary, _ := Execute(context.Background(), plan, ExecuteOptions{Workers: 1, Timeout: 2 * time.Minute, ReceiptDir: root, Adapters: []Adapter{fakeAdapter{}}})
		done <- summary
	}()
	deadline := time.Now().Add(15 * time.Second)
	for {
		status, err := LoadStatus(root, plan.RunID)
		if err == nil && status.State == "running" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("run never became visible: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := RequestCancel(root, plan.RunID); err != nil {
		t.Fatal(err)
	}
	select {
	case summary := <-done:
		if summary.Canceled != 1 || summary.Complete {
			t.Fatalf("unexpected canceled result: %#v", summary)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("external cancellation was not observed promptly")
	}
	status, err := LoadStatus(root, plan.RunID)
	if err != nil || status.Result == nil || status.State != "finished" {
		t.Fatalf("bad final status: %#v %v", status, err)
	}
	result, err := LoadResult(root, plan.RunID)
	if err != nil || result.RunID != plan.RunID {
		t.Fatalf("bad persisted result: %#v %v", result, err)
	}
}

// fakeWorkerLimit is the attempt timeout for tests that check something other
// than the timeout. A loaded hosted runner once needed more than five seconds
// to start a race-built worker and inspect its processes, which turned proven
// failures into incomplete runs (#232). A worker that hangs still fails.
const fakeWorkerLimit = time.Minute

func fakeJob(id, mode string, milliseconds int) Job {
	return Job{
		ID: id, Spec: id + ".fake", WorkDir: os.TempDir(), Adapter: "fake", DependsOn: []string{},
		Command: []string{os.Args[0], "-test.run=TestRunnerHelperProcess", "--", mode, fmt.Sprint(milliseconds)},
		// A race-built process sleeps one second at exit by default. The
		// helper leaves no work running, so that only idles the suite and
		// uses up the attempt's timeout. Reported races still fail it.
		Env: map[string]string{"NINELIVES_FAKE_HELPER": "1", "GORACE": "atexit_sleep_ms=0"},
	}
}

func TestRunnerHelperProcess(t *testing.T) {
	if os.Getenv("NINELIVES_FAKE_HELPER") != "1" {
		return
	}
	separator := 0
	for index, argument := range os.Args {
		if argument == "--" {
			separator = index
			break
		}
	}
	mode := os.Args[separator+1]
	switch mode {
	case "success":
		fmt.Print(`{"outcome":"passed","assertions":3,"artifact":true}`)
		os.Exit(0)
	case "test-failure":
		fmt.Print(`{"outcome":"failed","assertions":2,"artifact":true}`)
		os.Exit(1)
	case "infrastructure":
		fmt.Fprint(os.Stderr, "executor unavailable")
		os.Exit(2)
	case "no-tests":
		fmt.Print(`{"outcome":"none","artifact":true}`)
		os.Exit(1)
	case "infra-json":
		fmt.Print(`{"outcome":"passed","assertions":0,"artifact":true}`)
		os.Exit(2)
	case "malformed":
		fmt.Print("not json")
		os.Exit(0)
	case "missing-artifact":
		fmt.Print(`{"outcome":"passed","assertions":3,"artifact":false}`)
		os.Exit(0)
	case "sleep":
		var milliseconds int
		_, _ = fmt.Sscan(os.Args[separator+2], &milliseconds)
		time.Sleep(time.Duration(milliseconds) * time.Millisecond)
		fmt.Print(`{"outcome":"passed","assertions":1,"artifact":true}`)
		os.Exit(0)
	case "channel":
		fmt.Print("[dotenv@17] injecting env (0) from .env\n") // ordinary stdout
		if os.WriteFile(os.Getenv("NINELIVES_FAKE_EVENTS"), []byte(`{"outcome":"passed","assertions":1,"artifact":true}`), 0600) != nil {
			os.Exit(4)
		}
		os.Exit(0)
	case "credentials":
		for _, item := range os.Environ() {
			if key, _, _ := strings.Cut(item, "="); strings.EqualFold(key, "FAKE_PROVIDER_KEY") {
				os.Exit(5)
			}
		}
		fmt.Print(`{"outcome":"passed","assertions":1,"artifact":true}`)
		os.Exit(0)
	case "large":
		fmt.Print(`{"outcome":"passed","assertions":1,"artifact":true,"padding":"` + strings.Repeat("x", 4096) + `"}`)
		os.Exit(0)
	case "redactable":
		fmt.Print(`{"outcome":"passed","assertions":1,"artifact":true,"note":"token=x"}`)
		os.Exit(0)
	}
	os.Exit(3)
}

// channelAdapter receives evidence through a private file, like the SDK bridge.
type channelAdapter struct{ fakeAdapter }

func (channelAdapter) EvidenceEnv() string { return "NINELIVES_FAKE_EVENTS" }

func TestEvidenceChannelReplacesWorkerStdout(t *testing.T) {
	for _, test := range []struct {
		mode string
		want ReceiptStatus
	}{{"channel", StatusPassed}, {"success", StatusError}} {
		t.Run(test.mode, func(t *testing.T) {
			plan := Plan{Version: 1, RunID: "run-channel", Jobs: []Job{fakeJob("job-001", test.mode, 0)}}
			summary, _ := Execute(context.Background(), plan, ExecuteOptions{Workers: 1, Timeout: fakeWorkerLimit, ReceiptDir: t.TempDir(), Adapters: []Adapter{channelAdapter{}}})
			receipt := summary.Receipts[0]
			if receipt.Status != test.want {
				t.Fatalf("status %s, want %s: %s", receipt.Status, test.want, receipt.Error)
			}
			if test.want != StatusPassed {
				return // stdout alone is not evidence for a channel adapter
			}
			persisted, err := os.ReadFile(receipt.Evidence.StdoutPath)
			if err != nil || strings.Contains(string(persisted), "dotenv") || !strings.Contains(string(persisted), `"outcome":"passed"`) {
				t.Fatalf("persisted evidence must be the channel, not worker stdout: %q %v", persisted, err)
			}
		})
	}
}

type fakeServices struct {
	err         error
	environment map[string]string
}
type fakeService struct{ environment map[string]string }

func (f fakeServices) Start(context.Context, AttemptIdentity) (AttemptService, error) {
	return fakeService{environment: f.environment}, f.err
}
func (fakeServices) CredentialNames() []string       { return []string{"FAKE_PROVIDER_KEY"} }
func (s fakeService) Environment() map[string]string { return s.environment }
func (fakeService) Close() []GoalReceipt             { return nil }

func TestServiceCredentialsAreWithheldCaseInsensitively(t *testing.T) {
	t.Setenv("FAKE_PROVIDER_KEY", "fixture")
	t.Setenv("fake_provider_key", "fixture")
	plan := Plan{Version: 1, RunID: "run-credentials", Jobs: []Job{fakeJob("job-001", "credentials", 0)}}
	summary, _ := Execute(context.Background(), plan, ExecuteOptions{Workers: 1, Timeout: fakeWorkerLimit, ReceiptDir: t.TempDir(), Adapters: []Adapter{fakeAdapter{}},
		PassEnv: []string{"FAKE_PROVIDER_KEY", "fake_provider_key"}, Services: fakeServices{}})
	if summary.Receipts[0].Status != StatusPassed {
		t.Fatalf("service credential reached the worker: %+v", summary.Receipts[0])
	}
}

func TestServiceStartFailureIsInfrastructureError(t *testing.T) {
	root := t.TempDir()
	plan := Plan{Version: 1, RunID: "run-service", Jobs: []Job{fakeJob("job-001", "success", 0)}}
	summary, _ := Execute(context.Background(), plan, ExecuteOptions{Workers: 1, Timeout: fakeWorkerLimit, MaxAttempts: 1, ReceiptDir: root, Adapters: []Adapter{fakeAdapter{}}, Services: fakeServices{err: errors.New("listen failed")}})
	if receipt := summary.Receipts[0]; receipt.Status != StatusError || receipt.Executed {
		t.Fatalf("service start failure must be an infrastructure error: %+v", receipt)
	}
	events, err := readEvents(filepath.Join(root, plan.RunID, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	finished := false
	for _, event := range events {
		finished = finished || event.Type == "attempt_finished"
	}
	if !finished {
		t.Fatalf("attempt was never finished in the event log: %#v", events)
	}
}

// Native artifacts must disappear even when the worker exits before SDK teardown.
type nativeScratchExecutor struct {
	scratch, sockets string
	t                *testing.T
}

func (e *nativeScratchExecutor) Run(_ context.Context, job Job, _ int) ProcessOutput {
	e.scratch = job.Env["NINELIVES_TARGET_SCRATCH_DIR"]
	e.sockets = job.Env[TargetSocketDirEnv]
	if info, err := os.Stat(e.sockets); err != nil || !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		e.t.Fatalf("%s: socket directory %q: %v", job.Target, e.sockets, err)
	}
	if e.scratch == "" || job.Env["PLAYWRIGHT_NO_COPY_PROMPT"] != "1" {
		e.t.Fatal("native attempt did not receive private artifact output")
	}
	output := "--output=" + filepath.Join(e.scratch, "playwright-output")
	found := false
	for _, arg := range job.Command {
		if arg == output {
			found = true
		}
	}
	if !found {
		e.t.Fatal("Playwright output was not redirected into owned scratch")
	}
	if err := os.WriteFile(filepath.Join(e.scratch, "worker-artifact"), []byte("synthetic transient output"), 0600); err != nil {
		e.t.Fatal(err)
	}
	return ProcessOutput{Executed: true, ExitCode: 1, Err: errors.New("worker exited")}
}
func TestNativeScratchRemovedAfterWorkerFailure(t *testing.T) {
	for _, target := range []string{"android:finance", "ios:finance"} {
		t.Run(target, func(t *testing.T) {
			executor := &nativeScratchExecutor{t: t}
			job := fakeJob("job-001", "success", 0)
			job.Target = target
			plan := Plan{Version: 1, RunID: "run-native-scratch", Jobs: []Job{job}}
			summary, _ := Execute(context.Background(), plan, ExecuteOptions{Timeout: time.Second, ReceiptDir: t.TempDir(), Executor: executor, Adapters: []Adapter{channelAdapter{}}})
			if len(summary.Receipts) != 1 || summary.Receipts[0].Status == StatusPassed {
				t.Fatal("failed worker became passing")
			}
			if _, err := os.Stat(executor.scratch); !os.IsNotExist(err) {
				t.Fatal("worker artifacts survived attempt cleanup")
			}
			if _, err := os.Stat(executor.sockets); !os.IsNotExist(err) {
				t.Fatal("the socket directory survived attempt cleanup")
			}
		})
	}
}

// An adapter's own account of what a stopped worker left registered decides
// whether the attempt may pass; a cancellation or proven failure keeps its status.
type reclaimingAdapter struct {
	channelAdapter
	outcome string
	seen    *string
	wait    func() // holds removal, when set
}

func (adapter reclaimingAdapter) ReclaimTarget(scratch string, env map[string]string) []TargetCleanup {
	*adapter.seen = scratch
	if adapter.wait != nil {
		adapter.wait()
	}
	if _, err := os.Stat(scratch); err != nil || env["NINELIVES_TARGET_SCRATCH_DIR"] != scratch {
		return []TargetCleanup{{Kind: "fake-device", Outcome: "scratch was gone before reclaim"}}
	}
	if adapter.outcome == "" {
		return nil
	}
	return []TargetCleanup{{Kind: "fake-device", Outcome: adapter.outcome}}
}

func TestUnreleasedNativeTargetCannotPass(t *testing.T) {
	for _, test := range []struct {
		mode, outcome string
		want          ReceiptStatus
		wantError     bool
	}{
		{"channel", "", StatusPassed, false},
		{"channel", "removed", StatusPassed, false},
		{"channel", "absent", StatusPassed, false},
		{"channel", "unconfirmed", StatusError, true},
		{"channel", "anything else", StatusError, true},
		{"success", "removed", StatusError, false},
		{"sleep", "removed", StatusTimedOut, false},
		{"sleep", "unconfirmed", StatusTimedOut, true},
	} {
		t.Run(test.mode+"/"+test.outcome, func(t *testing.T) {
			job, timeout := fakeJob("job-001", test.mode, 5000), 5*time.Second
			if test.mode == "sleep" {
				timeout = 200 * time.Millisecond
			}
			job.Target = "ios:finance"
			seen := ""
			plan := Plan{Version: 1, RunID: "run-reclaim", Jobs: []Job{job}}
			summary, _ := Execute(context.Background(), plan, ExecuteOptions{Workers: 1, Timeout: timeout, ReceiptDir: t.TempDir(),
				Adapters: []Adapter{reclaimingAdapter{outcome: test.outcome, seen: &seen}}})
			receipt := summary.Receipts[0]
			unconfirmed := strings.Contains(receipt.Error, "could not be confirmed removed")
			if receipt.Status != test.want || unconfirmed != test.wantError {
				t.Fatalf("status %s error %q, want %s (unconfirmed=%v)", receipt.Status, receipt.Error, test.want, test.wantError)
			}
			if seen == "" {
				t.Fatal("the adapter was never asked to reclaim")
			}
			if _, err := os.Stat(seen); !os.IsNotExist(err) {
				t.Fatal("scratch survived the attempt")
			}
			want := []TargetCleanup(nil)
			if test.outcome != "" {
				want = []TargetCleanup{{Kind: "fake-device", Outcome: test.outcome}}
			}
			if !reflect.DeepEqual(receipt.TargetCleanup, want) {
				t.Fatalf("receipt cleanup %+v, want %+v", receipt.TargetCleanup, want)
			}
			if test.wantError && summary.Outcome == OutcomePassed {
				t.Fatal("a run with an unreleased target was classified passed")
			}
		})
	}
}

// finishedExecutor stands in for a worker that reported a pass through the
// private channel and stopped before its attempt's deadline.
type finishedExecutor struct {
	t   *testing.T
	ctx context.Context
}

func (e *finishedExecutor) Run(ctx context.Context, job Job, _ int) ProcessOutput {
	e.ctx = ctx
	deadline, ok := ctx.Deadline()
	if !ok || job.Env["NINELIVES_TARGET_DEADLINE_MS"] != fmt.Sprint(deadline.UnixMilli()) {
		e.t.Errorf("worker was told deadline %q, attempt has %v", job.Env["NINELIVES_TARGET_DEADLINE_MS"], deadline)
	}
	if err := os.WriteFile(job.Env[channelAdapter{}.EvidenceEnv()], []byte(`{"outcome":"passed","assertions":1,"artifact":true}`), 0o600); err != nil {
		e.t.Error(err)
	}
	if err := ctx.Err(); err != nil {
		e.t.Errorf("the worker did not finish before the deadline: %v", err)
	}
	return ProcessOutput{Executed: true}
}

// Removal can take long enough to cross the attempt deadline. An attempt whose
// worker finished in time keeps its validated result instead of becoming a
// timeout, and the time spent removing is still recorded.
//
// The bubble's clock stands still while anything in it runs, so a slow host
// cannot move the deadline before the worker's end (#232). No process starts
// here; the executor's own handling of real workers is tested elsewhere.
func TestSlowReclaimDoesNotTimeOutAFinishedAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const timeout, overrun = 3 * time.Second, 500 * time.Millisecond
		job, seen := fakeJob("job-001", "channel", 0), ""
		job.Target = "ios:finance"
		executor := &finishedExecutor{t: t}
		pastDeadline := func() {
			<-executor.ctx.Done()
			if err := executor.ctx.Err(); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("attempt ended by %v, not its deadline", err)
			}
			time.Sleep(overrun)
		}
		plan := Plan{Version: 1, RunID: "run-slow-reclaim", Jobs: []Job{job}}
		summary, err := Execute(context.Background(), plan, ExecuteOptions{Workers: 1, Timeout: timeout, ReceiptDir: t.TempDir(), Executor: executor,
			Adapters: []Adapter{reclaimingAdapter{outcome: "removed", seen: &seen, wait: pastDeadline}}})
		if err != nil || len(summary.Receipts) != 1 || seen == "" {
			t.Fatalf("run: %v, %d receipts, reclaimed %q", err, len(summary.Receipts), seen)
		}
		receipt := summary.Receipts[0]
		if receipt.Status != StatusPassed || !receipt.Validated || receipt.VerifiedAssertions != 1 || receipt.Termination != nil || receipt.Error != "" || summary.Outcome != OutcomePassed {
			t.Fatalf("finished attempt reclassified: status %s validated %v termination %+v error %q", receipt.Status, receipt.Validated, receipt.Termination, receipt.Error)
		}
		if !reflect.DeepEqual(receipt.TargetCleanup, []TargetCleanup{{Kind: "fake-device", Outcome: "removed"}}) {
			t.Fatalf("receipt cleanup %+v", receipt.TargetCleanup)
		}
		deadline, _ := executor.ctx.Deadline()
		if receipt.FinishedAt.Before(deadline.Add(overrun)) || receipt.DurationMS < (timeout+overrun).Milliseconds() {
			t.Fatalf("receipt leaves out the removal: finished %s, %d ms, deadline %s", receipt.FinishedAt, receipt.DurationMS, deadline)
		}
	})
}
