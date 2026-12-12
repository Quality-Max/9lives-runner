package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/report/view"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

func readView(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no run page: %v", err)
	}
	return string(raw)
}

func TestRunWritesAPageForEachOutcome(t *testing.T) {
	for _, test := range []struct {
		name, report string
		exit, code   int
		want         []string
	}{
		{"passed", junitPassingReport, 0, exitPassed, []string{`<span class="pill s-passed">PASSED</span>`, "adds an item", `<span class="pill s-skipped">skipped</span>`}},
		{"failed", junitFailingReport, 1, exitFailed, []string{`<span class="pill s-failed">FAILED</span>`, "every planned job ran and at least one test failed", "sums the cart", "Expected: 3"}},
		// The worker exited cleanly and left no report: nothing is proven,
		// and nothing may be shown as passed.
		{"incomplete", "", 0, exitIncomplete, []string{`<span class="pill s-incomplete">INCOMPLETE</span>`, "one or more planned jobs did not finish successfully", "<dt>evidence validated</dt><dd>no</dd>"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			spec := stubProject(t, test.report, test.exit, "")
			receipts := t.TempDir()
			// A directory that does not exist yet, and the flag after the spec.
			page := filepath.Join(t.TempDir(), "pages", "run.html")
			var stdout, stderr bytes.Buffer
			code := run([]string{"run", spec, "--view", page, "--receipt-dir", receipts, "--format", "json", "--timeout", "30s"}, &stdout, &stderr)
			if code != test.code {
				t.Fatalf("exit %d, want %d: %s", code, test.code, stderr.String())
			}
			html := readView(t, page)
			for _, want := range append(test.want, "a.spec.ts", "run_started", "attempt_finished", "job-001") {
				if !strings.Contains(html, want) {
					t.Errorf("the page lacks %q", want)
				}
			}
			if test.name != "passed" && strings.Contains(html, ">PASSED<") {
				t.Error("a run that did not pass is drawn as passed")
			}
			if strings.Contains(strings.ToLower(html), "<script") {
				t.Error("the page has a script")
			}
			if info, err := os.Stat(page); err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("the page is for the user who ran the command: %v %v", info, err)
			}
			if leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(page), ".view-*")); len(leftovers) != 0 {
				t.Fatalf("temporary files left behind: %v", leftovers)
			}
			// `9l result --view` draws the same page from the stored run.
			var result runner.RunSummary
			if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			again := filepath.Join(t.TempDir(), "again.html")
			stdout.Reset()
			if code := run([]string{"result", result.RunID, "--receipt-dir", receipts, "--view", again}, &stdout, &stderr); code != 0 {
				t.Fatalf("result exit %d: %s", code, stderr.String())
			}
			if rebuilt := readView(t, again); rebuilt != html {
				t.Fatalf("result --view differs from run --view")
			}
		})
	}
}

// --junit and --view are independent: one run writes both.
func TestRunWritesAPageAndAJUnitReport(t *testing.T) {
	spec := stubProject(t, junitFailingReport, 1, "")
	directory := t.TempDir()
	page, report := filepath.Join(directory, "run.html"), filepath.Join(directory, "junit.xml")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"run", spec, "--view", page, "--junit", report, "--receipt-dir", t.TempDir(), "--timeout", "30s"}, &stdout, &stderr); code != exitFailed {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if totals, _ := readJUnit(t, report); totals.Failures != 1 || !strings.Contains(readView(t, page), "sums the cart") {
		t.Fatal("both reports must describe the failed run")
	}
}

func TestViewAndJUnitRejectTheSameDestinationBeforeWriting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report.xml")
	writeTestFile(t, path, "original")
	for _, args := range [][]string{{"run", "missing.spec.ts"}, {"plan", "missing.spec.ts"}, {"result", "run-missing"}} {
		t.Run(args[0], func(t *testing.T) {
			alias := dir + string(os.PathSeparator) + "." + string(os.PathSeparator) + "report.xml"
			var stdout, stderr bytes.Buffer
			code := run(append(args, "--junit", path, "--view", alias), &stdout, &stderr)
			if code != exitUsage || !strings.Contains(stderr.String(), "--junit and --view need different report paths") {
				t.Fatalf("exit %d: %s", code, stderr.String())
			}
			if got := readView(t, path); got != "original" {
				t.Fatal("the existing report was modified")
			}
		})
	}
	t.Run("aliased parent before either report exists", func(t *testing.T) {
		link := filepath.Join(t.TempDir(), "alias")
		if err := os.Symlink(dir, link); err != nil {
			t.Skip("creating symlinks is unavailable")
		}
		var stdout, stderr bytes.Buffer
		code := run([]string{"result", "run-missing", "--junit", filepath.Join(dir, "new", "report"),
			"--view", filepath.Join(link, "new", "report")}, &stdout, &stderr)
		if code != exitUsage || !strings.Contains(stderr.String(), "--junit and --view need different report paths") {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
		if _, err := os.Stat(filepath.Join(dir, "new")); !os.IsNotExist(err) {
			t.Fatal("report preparation ran before the overlap check")
		}
	})
}

func TestViewShowsRetryHistoryWithoutChangingTheFinalResult(t *testing.T) {
	spec := stubProject(t, junitPassingReport, 0,
		`if [ ! -f .view-attempt-started ]; then touch .view-attempt-started; rm "$PLAYWRIGHT_JSON_OUTPUT_FILE"; exit 1; fi`)
	receipts := t.TempDir()
	page := filepath.Join(t.TempDir(), "run.html")
	var stdout, stderr bytes.Buffer
	code := run([]string{"run", spec, "--attempts", "2", "--format", "json", "--receipt-dir", receipts,
		"--view", page, "--timeout", "30s"}, &stdout, &stderr)
	if code != exitPassed {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	var result runner.RunSummary
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	html := readView(t, page)
	if len(result.Receipts) != 1 || result.Receipts[0].Attempt != 2 || result.Passed != 1 {
		t.Fatalf("the run summary must keep only the final attempt: %+v", result.Receipts)
	}
	for _, want := range []string{">PASSED<", "Attempt 1", "Attempt 2", "structured report"} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %q", want)
		}
	}

	// With the summary interrupted, show the persisted attempts and the
	// active job whose attempt never persisted. Keep the verdict incomplete.
	const secondJob = "job-002"
	runDir := filepath.Join(receipts, result.RunID)
	plan, err := runner.LoadPlan(receipts, result.RunID)
	if err != nil {
		t.Fatal(err)
	}
	plan.Jobs = append(plan.Jobs, runner.Job{ID: secondJob, Spec: "other.spec.ts"})
	writeJSON := func(path string, value any) {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, path, string(raw))
	}
	writeJSON(filepath.Join(runDir, "plan.json"), plan)
	event := runner.ProgressEvent{Version: runner.ProgressEventVersion, Sequence: 1, RunID: result.RunID,
		JobID: secondJob, AttemptID: "job-002-attempt-001", Type: "attempt_started", Timestamp: time.Now().UTC()}
	raw, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(runDir, "events.jsonl"), string(raw)+"\n")
	result.Receipts, result.Passed, result.Complete, result.Outcome, result.PlannedJobs = nil, 0, false, runner.OutcomeIncomplete, 2
	report := viewReport{path: page}
	if err := report.write(result, receipts); err != nil {
		t.Fatal(err)
	}
	html = readView(t, page)
	if !strings.Contains(html, ">INCOMPLETE<") || strings.Contains(html, ">not run<") ||
		!strings.Contains(html, ">unconfirmed<") || !strings.Contains(html, "Attempt 2") {
		t.Fatal("the interrupted page must show saved attempts and unconfirmed jobs")
	}

	foreign := result
	foreign.RunID = "run-foreign"
	bad := filepath.Join(runDir, "job-001", "job-001-attempt-001", "receipt.json")
	writeJSON(bad, runner.Receipt{RunID: foreign.RunID, Error: "FOREIGN RECEIPT MARKER"})
	if err := report.write(result, receipts); err != nil {
		t.Fatal(err)
	}
	if html = readView(t, page); strings.Contains(html, "FOREIGN RECEIPT MARKER") ||
		!strings.Contains(html, "Part of the saved attempt history was missing or invalid.") {
		t.Fatal("the page did not withhold the foreign receipt")
	}
}

func TestViewShortensSkippedInputsAndFailureLocations(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	page := filepath.Join(dir, "run.html")
	report := viewReport{path: page}
	summary := runner.RunSummary{RunID: "run-paths",
		Skipped: []runner.Skipped{{Input: filepath.Join(cwd, "missing.spec.ts"), Reason: "missing"}},
		Receipts: []runner.Receipt{{JobID: "job-001", Failures: []runner.TestFailure{{
			Title: "checks the total", Location: filepath.Join(cwd, "tests", "a.spec.ts") + ":12:3",
		}}}}}
	if err := report.write(summary, "receipts"); err != nil {
		t.Fatal(err)
	}
	html := readView(t, page)
	if strings.Contains(html, filepath.ToSlash(cwd)) || !strings.Contains(html, "tests/a.spec.ts:12:3") ||
		!strings.Contains(html, ">missing.spec.ts<") {
		t.Fatal("the report did not display relative paths with the original location suffix")
	}
}

// Paths below the working directory are shown relative to it, so the page
// does not carry the machine's directory layout.
func TestPageShowsPathsRelativeToTheWorkingDirectory(t *testing.T) {
	spec := stubProject(t, junitPassingReport, 0, "")
	project := filepath.Dir(spec)
	if resolved, err := filepath.EvalSymlinks(project); err == nil {
		project = resolved
	}
	t.Chdir(project)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"run", "a.spec.ts", "--view", "run.html", "--receipt-dir", "receipts", "--timeout", "30s"}, &stdout, &stderr); code != exitPassed {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	html := readView(t, filepath.Join(project, "run.html"))
	if strings.Contains(html, project) || !strings.Contains(html, `<span class="spec">a.spec.ts</span>`) || !strings.Contains(html, "--receipt-dir receipts</code>") {
		t.Fatalf("paths must be relative to the working directory:\n%s", html)
	}
}

func TestBadViewPathIsAUsageErrorBeforeAnythingRuns(t *testing.T) {
	spec := stubProject(t, junitPassingReport, 0, "touch '"+filepath.Join(t.TempDir(), "never")+"'")
	directory := t.TempDir()
	file := filepath.Join(directory, "file")
	writeTestFile(t, file, "x")
	for name, path := range map[string]string{
		"a directory":      directory,
		"a trailing slash": filepath.Join(directory, "new") + "/",
		"below a file":     filepath.Join(file, "run.html"),
		"empty":            "",
		"multiple lines":   "a\nb.html",
	} {
		for _, command := range []string{"run", "plan"} {
			receipts := filepath.Join(t.TempDir(), "receipts")
			var stdout, stderr bytes.Buffer
			code := run([]string{command, spec, "--receipt-dir", receipts, "--view", path}, &stdout, &stderr)
			if code != exitUsage || stdout.Len() != 0 || !strings.Contains(stderr.String(), "--view") {
				t.Errorf("%s %s: exit %d, stdout %q, stderr %q", command, name, code, stdout.String(), stderr.String())
			}
			if _, err := os.Stat(receipts); !os.IsNotExist(err) {
				t.Errorf("%s %s: a run was started", command, name)
			}
		}
	}
	// One page draws one run.
	var stdout, stderr bytes.Buffer
	page := filepath.Join(directory, "run.html")
	if code := run([]string{"run", spec, "--repeat", "2", "--deadline", "1m", "--view", page, "--receipt-dir", filepath.Join(directory, "receipts")}, &stdout, &stderr); code != exitUsage || !strings.Contains(stderr.String(), "--view draws one run") {
		t.Fatalf("--repeat with --view: exit %d: %s", code, stderr.String())
	}
	// A dry run has no run to draw.
	for _, args := range [][]string{{"run", spec, "--dry-run", "--view", page}, {"plan", spec, "--view", page}} {
		stdout.Reset()
		if code := run(args, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "RUN") {
			t.Fatalf("%v: exit %d: %s", args, code, stderr.String())
		}
		if _, err := os.Stat(page); !os.IsNotExist(err) {
			t.Fatalf("%v wrote a page without a run", args)
		}
	}
}

// The page is extra output: failing to write it must be visible, and must
// never make a failed or incomplete run look better than it was.
func TestViewWriteFailureNeverLowersTheExitCode(t *testing.T) {
	unwritable := &viewReport{path: filepath.Join(t.TempDir(), "missing", "run.html")}
	for code, want := range map[int]int{exitPassed: exitIncomplete, exitFailed: exitFailed, exitUsage: exitUsage, exitIncomplete: exitIncomplete} {
		var stderr bytes.Buffer
		if got := unwritable.finish(runner.RunSummary{RunID: "run-a"}, t.TempDir(), code, &stderr); got != want || !strings.Contains(stderr.String(), "--view: the report was not written") {
			t.Errorf("exit %d became %d, want %d: %s", code, got, want, stderr.String())
		}
	}
	var none *viewReport
	if none.finish(runner.RunSummary{}, "", exitPassed, &bytes.Buffer{}) != exitPassed {
		t.Fatal("a run without --view changed its exit code")
	}
}

func TestResultViewRefusesOversizedSavedJSON(t *testing.T) {
	root, page := t.TempDir(), filepath.Join(t.TempDir(), "run.html")
	dir := filepath.Join(root, "run-oversized")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	resizeErr := file.Truncate(33 << 20)
	if closeErr := file.Close(); resizeErr != nil || closeErr != nil {
		t.Fatalf("make oversized fixture: %v %v", resizeErr, closeErr)
	}
	writeTestFile(t, page, "original")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"result", "run-oversized", "--receipt-dir", root, "--view", page}, &stdout, &stderr); code != exitUsage ||
		!strings.Contains(stderr.String(), "oversized report JSON") || readView(t, page) != "original" {
		t.Fatalf("oversized report must fail without replacing the existing page: exit %d: %s", code, stderr.String())
	}
}

func TestResultViewRefusesBadInputWithoutWriting(t *testing.T) {
	receipts := t.TempDir()
	page := filepath.Join(t.TempDir(), "run.html")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"result", "run-unknown", "--receipt-dir", receipts, "--view", page}, &stdout, &stderr); code != exitUsage {
		t.Fatalf("unknown run: exit %d", code)
	}
	if _, err := os.Stat(page); !os.IsNotExist(err) {
		t.Fatal("a page was written for a run that does not exist")
	}
	if code := run([]string{"result", "run-unknown", "--receipt-dir", receipts, "--view", t.TempDir()}, &stdout, &stderr); code != exitUsage || !strings.Contains(stderr.String(), "--view") {
		t.Fatalf("directory path: exit %d: %s", code, stderr.String())
	}
	// Only result has a run to draw.
	for _, command := range []string{"status", "cancel"} {
		if code := run([]string{command, "run-unknown", "--receipt-dir", receipts, "--view", page}, &stdout, &stderr); code != exitUsage {
			t.Fatalf("%s accepted --view: exit %d", command, code)
		}
	}
}

// The saved files are untrusted input. A page is still drawn when the events
// or the plan cannot be read, and it says which is missing; markup in a
// hand-edited result is shown as text.
func TestResultViewDrawsADamagedRunDirectory(t *testing.T) {
	spec := stubProject(t, junitFailingReport, 1, "")
	receipts := t.TempDir()
	var stdout, stderr bytes.Buffer
	if code := run([]string{"run", spec, "--receipt-dir", receipts, "--format", "json", "--timeout", "30s"}, &stdout, &stderr); code != exitFailed {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	var result runner.RunSummary
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(receipts, result.RunID)
	writeTestFile(t, filepath.Join(directory, "events.jsonl"), "{not an event\n")
	saved, err := os.ReadFile(filepath.Join(directory, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(saved), "sums the cart", `sums <script>alert(1)</script> the cart`, -1)
	if edited == string(saved) {
		t.Fatal("the fixture's test title is not in the saved result")
	}
	writeTestFile(t, filepath.Join(directory, "result.json"), edited)
	if err := os.Remove(filepath.Join(directory, "plan.json")); err != nil {
		t.Fatal(err)
	}
	page := filepath.Join(t.TempDir(), "run.html")
	stdout.Reset()
	if code := run([]string{"result", result.RunID, "--receipt-dir", receipts, "--view", page}, &stdout, &stderr); code != 0 {
		t.Fatalf("result exit %d: %s", code, stderr.String())
	}
	html := readView(t, page)
	for _, want := range []string{"The run's saved events could not be read.", "The saved plan could not be read.", "sums &lt;script&gt;alert(1)&lt;/script&gt; the cart"} {
		if !strings.Contains(html, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(html, "<script") {
		t.Fatal("markup from the saved result reached the page")
	}
}

func TestStaticAttachmentLinkWithholdsRedactedPath(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"receipts", "token=" + filepath.Base(root)} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		link := staticAttachmentLink(filepath.Join(root, "index.html"), dir)
		href := link(runner.Receipt{}, 0, filepath.Join(dir, "screenshot.png"))
		if (href != "") != (name == "receipts") {
			t.Error("only an unredacted path may become a link")
		}
	}
}

func TestAttachmentStatesFollowOriginalSymlink(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "original"), filepath.Join(dir, "link")
	if err := os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	r := runner.Receipt{AttemptID: "attempt", FinishedAt: time.Now(), Failures: []runner.TestFailure{{Attachments: []runner.TestAttachment{{Path: link}}}}}
	gone := func() bool {
		states := map[string]view.Attachment{}
		attachmentStates(r, dir, nil, states)
		return states[view.AttachmentKey(r.AttemptID, 0)].Gone
	}
	if gone() {
		t.Fatal("original missing before replacement")
	}
	later := r.FinishedAt.Add(time.Minute)
	if err := os.Chtimes(target, later, later); err != nil {
		t.Fatal(err)
	}
	if !gone() {
		t.Error("replaced target still listed")
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if !gone() {
		t.Error("deleted target still listed")
	}
}
