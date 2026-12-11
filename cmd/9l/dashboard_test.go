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

// A failed test's kept attachment is linked from its run page and served as a
// download below the run's address, only while it is the file the receipt
// recorded; an attachment that was not kept and is gone says so (#387).
func TestRunPagesLinkKeptAttachments(t *testing.T) {
	report := `{"stats":{"duration":5},"suites":[{"title":"a.spec.ts","specs":[
	{"title":"sums the cart","tests":[{"status":"unexpected","expectedStatus":"passed","results":[{"status":"failed","duration":90,
	"errors":[{"message":"Error: expected 3"}],"attachments":[{"name":"error-context","contentType":"text/markdown","path":"test-results/error-context.md"}]}]}]}]}]}`
	spec := stubProject(t, report, 1, `mkdir -p test-results && printf 'page snapshot\n' > test-results/error-context.md`)
	project := filepath.Dir(spec)
	receipts := filepath.Join(t.TempDir(), "receipts")
	runOnce := func(args ...string) runner.RunSummary {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := run(append([]string{"run", spec, "--receipt-dir", receipts, "--format", "json"}, args...), &out, &errOut); code != exitFailed {
			t.Fatalf("run exit %d: %s", code, errOut.String())
		}
		var result runner.RunSummary
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	kept := runOnce("--keep-attachments")
	attempt := kept.Receipts[0].AttemptID
	copyPath := filepath.Join(receipts, kept.RunID, kept.Receipts[0].JobID, attempt, "attachments", "01-error-context.md")
	if _, err := os.Stat(copyPath); err != nil {
		t.Fatalf("no kept copy: %v", err)
	}

	handler := newDashboardHandler(receipts, "test-session", 9876)
	link := kept.RunID + "/attachment/" + attempt + "/0"
	dashboardContains(t, dashboardPage(t, handler, "run/"+kept.RunID, http.StatusOK), `href="`+link+`"`, "(kept in the receipt directory)")
	download := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9876"+dashboardTestPath+path, nil))
		return response
	}
	response := download("run/" + link)
	headers := response.Header()
	if response.Code != http.StatusOK || response.Body.String() != "page snapshot\n" || headers.Get("Content-Type") != "application/octet-stream" ||
		headers.Get("Content-Disposition") != `attachment; filename=01-error-context.md` || headers.Get("X-Content-Type-Options") != "nosniff" ||
		headers.Get("Cache-Control") != "no-store" || !strings.Contains(headers.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("download %d %v %q", response.Code, headers, response.Body.String())
	}
	for _, path := range []string{
		"run/" + kept.RunID + "/attachment/" + attempt + "/1",
		"run/" + kept.RunID + "/attachment/" + attempt + "/00",
		"run/" + kept.RunID + "/attachment/" + attempt + "/-1",
		"run/" + kept.RunID + "/attachment/job-001-attempt-002/0",
		"run/" + kept.RunID + "/attachment/../0",
		"run/" + kept.RunID + "/receipt/" + attempt + "/0",
		"run/run-missing/attachment/" + attempt + "/0",
	} {
		if code := download(path).Code; code != http.StatusNotFound {
			t.Errorf("%s answered %d", path, code)
		}
	}
	// A copy that is no longer the recorded file is not served.
	if err := os.WriteFile(copyPath, []byte("page snapshoT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := download("run/" + link).Code; code != http.StatusNotFound {
		t.Fatalf("a changed copy answered %d", code)
	}
	if err := os.Remove(copyPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(project, "test-results", "error-context.md"), copyPath); err != nil {
		t.Fatal(err)
	}
	if code := download("run/" + link).Code; code != http.StatusNotFound {
		t.Fatalf("a symlinked copy answered %d", code)
	}
	if err := os.Remove(copyPath); err != nil {
		t.Fatal(err)
	}
	page := dashboardPage(t, handler, "run/"+kept.RunID, http.StatusOK)
	if strings.Contains(page, `href="`+link+`"`) || !strings.Contains(page, "the copy no longer exists") {
		t.Fatal("a removed kept copy is still linked")
	}

	// The static page links the copy when written in the receipt directory
	// or above it, and names it as text anywhere else.
	unkept := runOnce()
	keptAgain := runOnce("--keep-attachments")
	viewOf := func(result runner.RunSummary, page string) string {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := run([]string{"result", result.RunID, "--receipt-dir", receipts, "--format", "text", "--view", page}, &out, &errOut); code != 0 {
			t.Fatalf("result exit %d: %s", code, errOut.String())
		}
		raw, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	relative := keptAgain.RunID + "/" + keptAgain.Receipts[0].JobID + "/" + keptAgain.Receipts[0].AttemptID + "/attachments/01-error-context.md"
	dashboardContains(t, viewOf(keptAgain, filepath.Join(receipts, "page.html")), `href="`+relative+`" download`)
	dashboardContains(t, viewOf(keptAgain, filepath.Join(filepath.Dir(receipts), "page.html")), `href="receipts/`+relative+`" download`)
	elsewhere := viewOf(keptAgain, filepath.Join(t.TempDir(), "page.html"))
	if strings.Contains(elsewhere, "download") || !strings.Contains(elsewhere, "(kept in the receipt directory)") {
		t.Fatal("a page written away from the receipts links the copy")
	}
	// The framework's own file of the unkept run stops being that run's file
	// when the project's next run rewrites it at the same path or deletes
	// it: the page then says it was not kept.
	framework := filepath.Join(project, "test-results", "error-context.md")
	notKept := func(when string) {
		t.Helper()
		page := viewOf(unkept, filepath.Join(receipts, "unkept.html"))
		if !strings.Contains(page, "attachment error-context: not kept; rerun with --keep-attachments") || strings.Contains(page, "test-results/error-context.md") {
			t.Fatalf("%s: the framework file is still named as this run's", when)
		}
	}
	if err := os.Chtimes(framework, unkept.Receipts[0].FinishedAt.Add(-time.Minute), unkept.Receipts[0].FinishedAt.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	dashboardContains(t, viewOf(unkept, filepath.Join(receipts, "unkept.html")), "(the test framework&#39;s own file; the project&#39;s next run may delete it)")
	if err := os.Chtimes(framework, unkept.FinishedAt.Add(time.Hour), unkept.FinishedAt.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	notKept("rewritten by a later run")
	if err := os.RemoveAll(filepath.Join(project, "test-results")); err != nil {
		t.Fatal(err)
	}
	notKept("deleted")
}
