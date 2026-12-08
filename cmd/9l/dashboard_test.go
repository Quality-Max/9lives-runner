package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

const dashboardTestPath = "/test-session/"

func TestDashboardShowsLiveProgressAndSavedOutcomes(t *testing.T) {
	dir := t.TempDir()
	handler := newDashboardHandler(dir, "test-session", 9876)
	request := func(path string) string {
		t.Helper()
		return dashboardPage(t, handler, path, http.StatusOK)
	}
	dashboardContains(t, request(""), "No readable runs", `http-equiv="refresh" content="5"`)

	spec := stubProject(t, junitPassingReport, 0,
		`if [ ! -f .dashboard-attempt-started ]; then touch .dashboard-attempt-started; rm "$PLAYWRIGHT_JSON_OUTPUT_FILE"; exit 1; fi`)
	var out, errOut bytes.Buffer
	if code := run([]string{"run", spec, "--attempts", "2", "--receipt-dir", dir, "--format", "json"}, &out, &errOut); code != exitPassed {
		t.Fatalf("run exit %d: %s", code, errOut.String())
	}
	var result runner.RunSummary
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	index := request("")
	dashboardContains(t, index, `href="run/`+result.RunID+`"`, ">PASSED<")
	detail := "run/" + result.RunID
	dashboardContains(t, request(detail), ">PASSED<", "adds an item", `href="../"`, "attempt_finished", "evidence validated")

	// With the result still pending, even a completed attempt event can
	// only describe progress. The browser has no receipt to display yet.
	resultPath := filepath.Join(dir, result.RunID, "result.json")
	saved := resultPath + ".saved"
	if err := os.Rename(resultPath, saved); err != nil {
		t.Fatal(err)
	}
	live := request(detail)
	dashboardContains(t, live, ">RUNNING<", ">attempt ended<", `http-equiv="refresh" content="2"`)
	if strings.Contains(live, ">PASSED<") || strings.Contains(live, ">adds an item<") || strings.Contains(live, ">Attempt 1</a>") {
		t.Fatal("live progress was rendered as a result")
	}
	paused := request(detail + "?refresh=off")
	dashboardContains(t, paused, "Resume auto-refresh", `href="../?refresh=off"`)
	if strings.Contains(paused, `http-equiv="refresh"`) {
		t.Fatal("the paused page reloads")
	}
	if err := os.Rename(saved, resultPath); err != nil {
		t.Fatal(err)
	}
	finished := request(detail)
	dashboardContains(t, finished, ">PASSED<", "adds an item", ">Attempt 1</a>", ">Attempt 2</a>", "structured report")
	if strings.Contains(finished, `http-equiv="refresh"`) {
		t.Fatal("the finished page reloads")
	}
}

func TestDashboardRoutesArePrivateAndReadOnly(t *testing.T) {
	handler := newDashboardHandler(t.TempDir(), "test-session", 9876)
	for _, test := range []struct {
		name, method, host, path string
		want                     int
	}{
		{"missing token", http.MethodGet, "127.0.0.1:9876", "/", http.StatusNotFound},
		{"wrong token", http.MethodGet, "127.0.0.1:9876", "/other/", http.StatusNotFound},
		{"wrong host", http.MethodGet, "example.test:9876", dashboardTestPath, http.StatusForbidden},
		{"write method", http.MethodPost, "127.0.0.1:9876", dashboardTestPath, http.StatusMethodNotAllowed},
		{"nested path", http.MethodGet, "127.0.0.1:9876", dashboardTestPath + "run/run-a/nested", http.StatusNotFound},
		{"unknown run", http.MethodGet, "127.0.0.1:9876", dashboardTestPath + "run/run-a", http.StatusNotFound},
		{"head", http.MethodHead, "127.0.0.1:9876", dashboardTestPath, http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := httptest.NewRequest(test.method, test.path, nil)
			r.Host = test.host
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, r)
			if response.Code != test.want {
				t.Fatalf("status %d, want %d", response.Code, test.want)
			}
			headers := response.Header()
			if headers.Get("Cache-Control") != "no-store" || headers.Get("Referrer-Policy") != "no-referrer" ||
				!strings.Contains(headers.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
				t.Fatal("missing response privacy headers")
			}
			if test.method == http.MethodHead && (response.Body.Len() != 0 || headers.Get("Content-Length") == "") {
				t.Fatal("HEAD must describe the page without sending it")
			}
		})
	}
}

func TestDashboardWithholdsUnsafeRunState(t *testing.T) {
	dir := t.TempDir()
	runDir := filepath.Join(dir, "run-unsafe")
	if err := os.Mkdir(runDir, 0o700); err != nil {
		t.Fatal(err)
	}
	plan := runner.Plan{Version: runner.PlanVersion, RunID: "run-unsafe", CreatedAt: time.Now(), Jobs: []runner.Job{{ID: "job-1"}}}
	planPath := filepath.Join(runDir, "plan.json")
	writeDashboardJSON(t, planPath, plan)
	handler := newDashboardHandler(dir, "test-session", 9876)
	detail := "run/" + plan.RunID
	dashboardContains(t, dashboardPage(t, handler, detail, http.StatusOK), ">RUNNING<")

	t.Run("a complete flag with no receipts", func(t *testing.T) {
		path := filepath.Join(runDir, "result.json")
		writeDashboardJSON(t, path, runner.RunSummary{Version: runner.RunSummaryVersion, RunID: plan.RunID,
			PlannedJobs: 1, Complete: true, Outcome: runner.OutcomePassed, Passed: 1})
		t.Cleanup(func() { _ = os.Remove(path) })
		dashboardPage(t, handler, detail, http.StatusNotFound)
		dashboardContains(t, dashboardPage(t, handler, "", http.StatusOK), "1 entry")
	})
	t.Run("foreign, stale or malformed receipts", func(t *testing.T) {
		path := filepath.Join(runDir, "result.json")
		start := plan.CreatedAt
		finish := start.Add(time.Second)
		passed := runner.Receipt{RunID: plan.RunID, JobID: "job-1", AttemptID: "job-1-attempt-001",
			Status: runner.StatusPassed, StartedAt: start, FinishedAt: finish, Executed: true, Validated: true, ExecutedTests: 1}
		foreign := passed
		foreign.RunID = "run-foreign"
		stale := passed
		stale.StartedAt = start.Add(-time.Hour)
		truncated := passed
		truncated.TestsTruncated = true
		goalFailed := passed
		goalFailed.GoalFailed = true
		partial := passed
		partial.PartialTests = 1
		nonzeroExit := passed
		nonzeroExit.ExitCode = 1
		truncatedStdout := passed
		truncatedStdout.Evidence.StdoutTruncated = true
		t.Cleanup(func() { _ = os.Remove(path) })
		for _, test := range []struct {
			name    string
			receipt runner.Receipt
		}{
			{"foreign", foreign}, {"stale", stale}, {"truncated test list", truncated}, {"failed goal", goalFailed},
			{"partial tests", partial}, {"nonzero exit", nonzeroExit}, {"truncated stdout", truncatedStdout},
		} {
			t.Run(test.name, func(t *testing.T) {
				writeDashboardJSON(t, path, runner.RunSummary{Version: runner.RunSummaryVersion, RunID: plan.RunID,
					StartedAt: start, FinishedAt: finish, PlannedJobs: 1, Complete: true, Outcome: runner.OutcomePassed,
					Passed: 1, Receipts: []runner.Receipt{test.receipt}})
				dashboardPage(t, handler, detail, http.StatusNotFound)
				body := dashboardPage(t, handler, "", http.StatusOK)
				dashboardContains(t, body, "1 entry")
				if strings.Contains(body, ">PASSED<") {
					t.Fatal("index showed a contradictory receipt as passed")
				}
			})
		}
	})
	t.Run("a foreign progress event", func(t *testing.T) {
		path := filepath.Join(runDir, "events.jsonl")
		writeDashboardJSON(t, path, runner.ProgressEvent{Version: runner.ProgressEventVersion, Sequence: 1, RunID: "run-foreign",
			Timestamp: time.Now(), Type: "attempt_started", JobID: "job-1", Detail: "foreign event body"})
		t.Cleanup(func() { _ = os.Remove(path) })
		body := dashboardPage(t, handler, detail, http.StatusOK)
		dashboardContains(t, body, "The progress events are unavailable.")
		if strings.Contains(body, "foreign event body") {
			t.Fatal("foreign progress was rendered")
		}
	})
	t.Run("a stale run with a cancel marker", func(t *testing.T) {
		stale := time.Now().Add(-time.Hour)
		if err := os.Chtimes(planPath, stale, stale); err != nil {
			t.Fatal(err)
		}
		if err := runner.RequestCancel(dir, plan.RunID); err != nil {
			t.Fatal(err)
		}
		body := dashboardPage(t, handler, detail, http.StatusOK)
		dashboardContains(t, body, ">INTERRUPTED<")
		if strings.Contains(body, `http-equiv="refresh"`) {
			t.Fatal("an interrupted run reloads")
		}
	})
	t.Run("a symlinked run", func(t *testing.T) {
		if err := os.Symlink(runDir, filepath.Join(dir, "run-link")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		dashboardPage(t, handler, "run/run-link", http.StatusNotFound)
	})
	t.Run("a symlinked result", func(t *testing.T) {
		path := filepath.Join(runDir, "result.json")
		target := filepath.Join(t.TempDir(), "target.json")
		writeDashboardJSON(t, target, runner.RunSummary{Version: runner.RunSummaryVersion, RunID: plan.RunID,
			StartedAt: plan.CreatedAt, FinishedAt: plan.CreatedAt, PlannedJobs: 1, Outcome: runner.OutcomeIncomplete})
		if err := os.Symlink(target, path); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		t.Cleanup(func() { _ = os.Remove(path) })
		dashboardPage(t, handler, detail, http.StatusNotFound)
	})
	t.Run("oversized state", func(t *testing.T) {
		path := filepath.Join(runDir, "result.json")
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(file.Truncate(33<<20), file.Close()); err != nil {
			t.Fatal(err)
		}
		dashboardPage(t, handler, detail, http.StatusNotFound)
	})
}

func dashboardPage(t *testing.T, handler http.Handler, path string, want int) string {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9876"+dashboardTestPath+path, nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != want {
		t.Fatalf("dashboard path %q returned %d, want %d", path, response.Code, want)
	}
	return response.Body.String()
}

func dashboardContains(t *testing.T, body string, want ...string) {
	t.Helper()
	for _, fragment := range want {
		if !strings.Contains(body, fragment) {
			t.Errorf("dashboard page lacks %q", fragment)
		}
	}
}

func writeDashboardJSON(t *testing.T, path string, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}
