package view

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

var start = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

func receipt(job string, status runner.ReceiptStatus, from, to time.Duration) runner.Receipt {
	return runner.Receipt{Version: runner.ReceiptVersion, RunID: "run-a", JobID: job, AttemptID: job + "-attempt-001", Attempt: 1,
		Spec: "tests/" + job + ".spec.ts", Adapter: "playwright", Status: status, StartedAt: start.Add(from), FinishedAt: start.Add(to),
		DurationMS: (to - from).Milliseconds(), Executed: true, Validated: status == runner.StatusPassed || status == runner.StatusFailed}
}

// mixed is a run with a pass, a failure, a timeout, a planned job that never
// ran and a skipped input.
func mixed() Input {
	passed := receipt("job-001", runner.StatusPassed, 0, 2*time.Second)
	passed.ExecutedTests = 2
	passed.Tests = []runner.TestOutcome{{Title: "adds an item", Status: runner.TestPassed, DurationMS: 12}, {Title: "applies a code", Status: runner.TestFlaky}}
	failed := receipt("job-002", runner.StatusFailed, 0, 3*time.Second)
	failed.ExecutedTests, failed.FailureCount, failed.ExitCode = 1, 1, 1
	failed.Tests = []runner.TestOutcome{{Title: "keeps the quantity", Status: runner.TestFailed, Class: runner.FailureAssertion}}
	failed.Failures = []runner.TestFailure{{Title: "keeps the quantity", Location: "tests/cart.spec.ts:3", Class: runner.FailureAssertion,
		Message: "Error: quantity\n\nExpected: 3\nReceived: 2", Attachments: []runner.TestAttachment{{Name: "trace", Path: "test-results/trace.zip"}}}}
	failed.FailureSummary = &runner.FailureSummary{Stop: runner.StopTestFailed, FailedTests: 1, Tests: []runner.FailedTestSummary{{Class: runner.FailureAssertion}}}
	timedOut := receipt("job-003", runner.StatusTimedOut, time.Second, 9*time.Second)
	timedOut.Error, timedOut.ExitCode = "context deadline exceeded", -1
	plan := runner.Plan{Version: runner.PlanVersion, RunID: "run-a", Limits: runner.Limits{MaxParallel: 2, MaxAttempts: 1}}
	for _, id := range []string{"job-001", "job-002", "job-003", "job-004"} {
		plan.Jobs = append(plan.Jobs, runner.Job{ID: id, Spec: "tests/" + id + ".spec.ts", Adapter: "playwright"})
	}
	return Input{
		Summary: runner.RunSummary{Version: runner.RunSummaryVersion, Outcome: runner.OutcomeIncomplete, RunID: "run-a", StartedAt: start,
			FinishedAt: start.Add(9 * time.Second), DurationMS: 9000, PlannedJobs: 4, SkippedInputs: 1, Passed: 1, Failed: 1, TimedOut: 1,
			Skipped: []runner.Skipped{{Input: "tests/missing.spec.ts", Reason: "no matching files"}}, Receipts: []runner.Receipt{passed, failed, timedOut}},
		Plan: &plan,
		Events: []runner.ProgressEvent{{Version: 1, Sequence: 1, RunID: "run-a", Type: "run_started", Timestamp: start},
			{Version: 1, Sequence: 2, RunID: "run-a", JobID: "job-001", AttemptID: "job-001-attempt-001", Type: "attempt_started", Timestamp: start.Add(time.Second)}},
		Notes:      map[string][]string{"job-001-attempt-001": {"note  shows the total — coverage: tax lines are not checked"}},
		Sentence:   "INCOMPLETE: one or more planned jobs did not finish successfully",
		ReceiptDir: ".9lives/receipts", CLIVersion: "0.0.0-test",
	}
}

func render(t *testing.T, in Input) string {
	t.Helper()
	out, err := Render(in)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestPageRejectsNestedCollectionsOverBudget(t *testing.T) {
	in := mixed()
	attachments := make([]runner.TestAttachment, 1000)
	failures := make([]runner.TestFailure, 2000)
	for index := range failures {
		failures[index].Attachments = attachments
	}
	in.Summary.Receipts[0].Failures = failures
	if out, err := Render(in); err == nil || len(out) != 0 {
		t.Fatal("oversized report input must fail before rendering HTML")
	}
}

func TestPageShowsTheRun(t *testing.T) {
	html := render(t, mixed())
	for _, want := range []string{
		"<title>9lives run run-a</title>", `<span class="pill s-incomplete">INCOMPLETE</span>`,
		"<span>one or more planned jobs did not finish successfully</span>",
		"tests/job-001.spec.ts", `<span class="pill s-failed">failed</span>`, `<span class="pill s-timed_out">timed out</span>`,
		"keeps the quantity", "tests/cart.spec.ts:3 · assertion", "Expected: 3\nReceived: 2", "context deadline exceeded",
		"attachment trace: test-results/trace.zip (the test framework&#39;s own file; the project&#39;s next run may delete it)",
		`<span class="pill s-flaky">flaky</span>`, "note shows the total — coverage: tax lines are not checked",
		"<dt>stopped because</dt><dd>test_failed</dd>", "tests/missing.spec.ts", "no matching files", "A skipped input was not run. It is never a pass.",
		"2 event(s), in the order the runner wrote them", "attempt_started", "&#43;1.0s",
		"9l result run-a --format json --receipt-dir .9lives/receipts", "<code>9l 0.0.0-test</code>",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	// Zero counts other than planned, passed and failed are left out.
	if strings.Contains(html, "<span>canceled</span>") || !strings.Contains(html, "<b>1</b><span>timed out</span>") {
		t.Error("count tiles: a zero count is shown or a non-zero one is missing")
	}
}

// A planned job without a receipt did not run. The page says so and never
// gives it a result.
func TestAPlannedJobWithoutAReceiptIsShownAsNotRun(t *testing.T) {
	html := render(t, mixed())
	at := strings.Index(html, "tests/job-004.spec.ts</span>")
	if at < 0 {
		t.Fatal("the job that never ran is not listed")
	}
	block := html[strings.LastIndex(html[:at], "<details"):]
	block = block[:strings.Index(block, "</details>")]
	if !strings.Contains(block, `<span class="pill s-notrun">not run</span>`) || !strings.Contains(block, "it did not run, so it has no result") || strings.Contains(block, "s-passed") {
		t.Fatalf("a job without a receipt must be shown as not run:\n%s", block)
	}
}

// Whatever the saved file claims, a result that is not complete is never
// drawn as passed.
func TestARunThatIsNotCompleteIsNeverDrawnAsPassed(t *testing.T) {
	in := mixed()
	in.Summary.Outcome, in.Summary.Complete, in.Sentence = runner.OutcomePassed, false, ""
	html := render(t, in)
	if !strings.Contains(html, `<span class="pill s-incomplete">INCOMPLETE</span>`) || strings.Contains(html, ">PASSED<") {
		t.Fatal("an incomplete result was drawn as passed")
	}
	in.Summary.Outcome = "anything"
	if html = render(t, in); !strings.Contains(html, ">INCOMPLETE<") {
		t.Fatal("an unknown outcome must be drawn as incomplete")
	}
	in.Summary.Outcome, in.Summary.Complete = runner.OutcomePassed, true
	if html = render(t, in); !strings.Contains(html, `<span class="pill s-passed">PASSED</span>`) {
		t.Fatal("a complete pass is drawn as passed")
	}
}

// The static page uses fragment-only links and has no external resources.
func TestPageLoadsAndRunsNothing(t *testing.T) {
	html := strings.ToLower(render(t, mixed()))
	if !strings.Contains(html, `<meta http-equiv="content-security-policy" content="default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">`) {
		t.Fatal("the page has no content security policy")
	}
	for _, attribute := range strings.Split(html, " href=")[1:] {
		if !strings.HasPrefix(attribute, `"#`) {
			t.Error("the page has a link outside the document")
		}
	}
	for _, banned := range []string{"<script", "javascript:", " src=", "<link", "<img", "<iframe", "<object", "<embed", "<form", "<base", "url(", "@import", " onclick", " onerror", " onload", "http://", "https://"} {
		if strings.Contains(html, banned) {
			t.Errorf("the page contains %q", banned)
		}
	}
}

func TestFailureNavigationAndFragments(t *testing.T) {
	in := mixed()
	in.Summary.Receipts[1].Tests = append(in.Summary.Receipts[1].Tests,
		runner.TestOutcome{Title: "also failed", Status: runner.TestFailed},
		runner.TestOutcome{Title: "also failed", Status: runner.TestFailed})
	html := render(t, in)
	ids := map[string]bool{}
	for _, match := range regexp.MustCompile(` id="([^"]+)"`).FindAllStringSubmatch(html, -1) {
		if ids[match[1]] {
			t.Errorf("duplicate fragment target %q", match[1])
		}
		ids[match[1]] = true
	}
	for _, match := range regexp.MustCompile(` href="#([^"]+)"`).FindAllStringSubmatch(html, -1) {
		if !ids[match[1]] {
			t.Errorf("fragment points to missing target %q", match[1])
		}
	}
	nav := strings.SplitN(strings.SplitN(html, `id="failures"`, 2)[1], "</nav>", 2)[0]
	if strings.Count(nav, ">keeps the quantity</a>") != 1 || strings.Count(nav, ">also failed</a>") != 2 {
		t.Fatal("failure navigation must link to the diagnostic once and include each other failed test")
	}
	deepLink := regexp.MustCompile(`href="(#failure-[^"]+)">keeps the quantity</a>`).FindStringSubmatch(nav)
	if len(deepLink) != 2 || !strings.Contains(nav, ">timed out</span>") ||
		!strings.Contains(nav, ">not run</span>") || !strings.Contains(nav, `href="#skipped-inputs"`) {
		t.Fatal("failure navigation must reach diagnostics, timed-out attempts, missing jobs and skipped inputs")
	}

	in.Index = "../"
	in.Summary.Receipts[1].Failures[0].Message = "additional diagnostic text"
	if !strings.Contains(render(t, in), `href="`+deepLink[1]+`">keeps the quantity</a>`) {
		t.Fatal("dashboard mode and changing diagnostic text must preserve the exported fragment")
	}
}

// A saved result is untrusted input. Markup in any of its text is shown as
// text, and a status the stylesheet does not know gets the neutral class.
func TestHostileTextStaysText(t *testing.T) {
	const attack = `"><script>alert(1)</script><img src=x onerror=alert(2)></style>`
	in := mixed()
	in.Summary.RunID = "run-" + attack
	in.Summary.Skipped = []runner.Skipped{{Input: attack, Reason: attack}}
	hostile := receipt("job-001", runner.ReceiptStatus(`passed" onclick="x`), 0, time.Second)
	hostile.Spec, hostile.Error, hostile.Validation, hostile.AttemptID = attack, attack, attack, "a-"+attack
	hostile.Tests = []runner.TestOutcome{{Title: attack, Status: attack, Class: attack}}
	hostile.Failures = []runner.TestFailure{{Title: attack, Location: attack, Class: attack, Message: attack, Attachments: []runner.TestAttachment{{Name: attack, Path: attack}}}}
	hostile.Goals = []runner.GoalReceipt{{ID: attack, Status: attack, Provider: attack}}
	hostile.ReceiptPath = attack
	in.Summary.Receipts = []runner.Receipt{hostile}
	in.Plan.Jobs = []runner.Job{{ID: "job-001", Spec: attack, Adapter: attack, Selection: attack, Target: attack}}
	in.Events = []runner.ProgressEvent{{Sequence: 1, Type: attack, JobID: attack, AttemptID: attack, Detail: attack, Timestamp: start}}
	in.Notes = map[string][]string{hostile.AttemptID: {attack}}
	in.Sentence, in.ReceiptDir, in.CLIVersion = attack, attack, attack
	html := render(t, in)
	for _, banned := range []string{"<script", "<img", "</style><", `onclick="x"`, "onerror=alert(2)>"} {
		if strings.Contains(strings.ToLower(html), banned) && banned != "</style><" {
			t.Errorf("markup from the result reached the page: %q", banned)
		}
	}
	if strings.Count(html, "</style>") != 1 || strings.Count(html, "<script") != 0 {
		t.Error("the result's text closed the stylesheet or opened a script")
	}
	if !strings.Contains(html, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Error("the text is not shown escaped")
	}
	// The unknown status keeps its words as text and takes the neutral class.
	if !strings.Contains(html, `class="pill s-unknown"`) || regexp.MustCompile(`class="[^"]*onclick`).MatchString(html) {
		t.Error("an unknown status must take the neutral class")
	}
}

// Text is redacted again on the way out, terminal escapes and control
// characters are dropped, and characters that reorder the line are replaced.
func TestTextIsRedactedAndCleaned(t *testing.T) {
	in := mixed()
	in.Summary.Receipts[1].Failures[0].Message = "request failed\nAuthorization: Bearer abcdefgh12345678\n\x1b[31mred\x1b[0m\x07 done"
	in.Summary.Receipts[1].Failures[0].Title = "pay‮evil⁦ title\x00\ttab"
	in.Summary.Receipts[2].Error = "GET https://user:hunter2secret@example.test/pay failed"
	html := render(t, in)
	for _, leaked := range []string{"abcdefgh12345678", "hunter2secret", "\x1b", "\x07", "\x00", "‮", "⁦"} {
		if strings.Contains(html, leaked) {
			t.Errorf("the page contains %q", leaked)
		}
	}
	if !strings.Contains(html, "Authorization: Bearer [REDACTED]\nred  done") || !strings.Contains(html, "pay evil title tab") {
		t.Errorf("cleaned text is missing")
	}
}

// A test keeps the name Playwright reports on the page, in the test list and
// among the failures (#391); only a URL's password in a title is hidden.
func TestTitlesKeepTheAuthorsWords(t *testing.T) {
	in := mixed()
	title := "auth › no token: fails on purpose via https://u:hunter2secret@example.test"
	in.Summary.Receipts[1].Tests[0].Title = title
	in.Summary.Receipts[1].Failures[0].Title = title
	html := render(t, in)
	want := "auth › no token: fails on purpose via https://u:[REDACTED]@example.test"
	if strings.Count(html, want) < 2 || strings.Contains(html, "no token: [REDACTED]") || strings.Contains(html, "hunter2secret") {
		t.Errorf("the page does not name the test %q in its list and failures", want)
	}
}

var barStyle = regexp.MustCompile(`style="margin-left:([0-9.]+)%;width:([0-9.]+)%"`)

// Every bar lies inside the timeline, also when an attempt's times fall
// outside the run's own or are reversed.
func TestBarsStayInsideTheTimeline(t *testing.T) {
	in := mixed()
	in.Summary.Receipts[0].StartedAt = start.Add(-5 * time.Second)  // before the run's start
	in.Summary.Receipts[1].FinishedAt = start.Add(30 * time.Second) // after its finish
	in.Summary.Receipts[2].FinishedAt = in.Summary.Receipts[2].StartedAt.Add(-time.Second)
	html := render(t, in)
	bars := barStyle.FindAllStringSubmatch(html, -1)
	if len(bars) != 2 {
		t.Fatalf("want a bar for each attempt with usable times and none for reversed times, got %d", len(bars))
	}
	for _, match := range bars {
		left, _ := strconv.ParseFloat(match[1], 64)
		width, _ := strconv.ParseFloat(match[2], 64)
		if left < 0 || width < 0.5 || left+width > 100.001 {
			t.Errorf("bar outside the timeline: left %v width %v", left, width)
		}
	}
	// A result without times has no timeline axis and still lists its jobs.
	in = mixed()
	in.Summary.StartedAt, in.Summary.FinishedAt = time.Time{}, time.Time{}
	for index := range in.Summary.Receipts {
		in.Summary.Receipts[index].StartedAt, in.Summary.Receipts[index].FinishedAt = time.Time{}, time.Time{}
	}
	if html = render(t, in); barStyle.MatchString(html) || !strings.Contains(html, "tests/job-002.spec.ts") {
		t.Fatal("a result without times must have no bar and keep its jobs")
	}
}

// The page links an attachment only through a relative link the caller
// found for a kept copy, and says when the file the receipt names is gone.
// It never links to a scheme, host, absolute path or query (#387).
func TestAttachmentLinksStayRelative(t *testing.T) {
	in := mixed()
	failed := &in.Summary.Receipts[1]
	failed.Failures[0].Attachments = []runner.TestAttachment{
		{Name: "trace", Path: ".9lives/receipts/run-a/job-002/job-002-attempt-001/attachments/01-trace.zip", Retained: true},
		{Name: "screenshot", Path: "test-results/shot.png"},
		{Name: "video", Path: ".9lives/receipts/run-a/job-002/job-002-attempt-001/attachments/02-video.webm", Retained: true},
	}
	for _, hostile := range []string{"https://example.test/x", "//example.test/x", "/etc/passwd", "javascript:alert(1)", "a b", "x?y", "x#y", `..\x`} {
		in.Attachments = map[string]Attachment{AttachmentKey(failed.AttemptID, 0): {Href: hostile}}
		html := render(t, in)
		if strings.Contains(html, "download") {
			t.Errorf("hostile link %q was kept", hostile)
		}
	}
	in.Attachments = map[string]Attachment{
		AttachmentKey(failed.AttemptID, 0): {Href: "run-a/job-002/job-002-attempt-001/attachments/01-trace.zip"},
		AttachmentKey(failed.AttemptID, 1): {Gone: true},
		AttachmentKey(failed.AttemptID, 2): {Gone: true},
	}
	html := render(t, in)
	for _, want := range []string{
		`<a href="run-a/job-002/job-002-attempt-001/attachments/01-trace.zip" download>`,
		"attachment screenshot: not kept; rerun with --keep-attachments",
		"02-video.webm (kept in the receipt directory; the copy no longer exists)",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(html, "test-results/shot.png") {
		t.Error("a gone framework file is still named")
	}
	for _, attribute := range strings.Split(html, " href=")[1:] {
		if !strings.HasPrefix(attribute, `"#`) && !strings.HasPrefix(attribute, `"run-a/job-002/`) {
			t.Errorf("unexpected link %.40s", attribute)
		}
	}
}

// What a page leaves out is counted on it.
func TestWhatIsLeftOutIsCounted(t *testing.T) {
	in := mixed()
	for index := 0; index < maxTestsShown+40; index++ {
		in.Summary.Receipts[0].Tests = append(in.Summary.Receipts[0].Tests, runner.TestOutcome{Title: fmt.Sprintf("generated %d", index), Status: runner.TestPassed})
	}
	in.Summary.Receipts[0].TestsTruncated = true
	for index := 0; index < maxEvents+7; index++ {
		in.Events = append(in.Events, runner.ProgressEvent{Sequence: int64(index + 3), Type: "attempt_finished", Timestamp: start})
	}
	long := strings.Repeat("x", 5000)
	in.Summary.Receipts[2].Error = long
	html := render(t, in)
	for _, want := range []string{"42 more test(s) are in the receipt and not shown here.", "The receipt itself lists fewer tests than ran.",
		fmt.Sprintf("Tests (%d of %d)", maxTestsShown, maxTestsShown+42), "9 more event(s) are in events.jsonl and not shown here."} {
		if !strings.Contains(html, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(html, long) || !strings.Contains(html, strings.Repeat("x", maxNoteRunes-1)+"…") {
		t.Error("a long error must be shortened with a mark")
	}
}

// A page is still drawn when the plan or the events cannot be read, and it
// says which is missing.
func TestPageWithoutPlanOrEvents(t *testing.T) {
	in := mixed()
	in.Plan, in.Events, in.EventsMissing = nil, nil, true
	html := render(t, in)
	for _, want := range []string{"The saved plan could not be read.", "The run's saved events could not be read.", "tests/job-003.spec.ts"} {
		if !strings.Contains(html, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(html, "job-004") {
		t.Error("without a plan, a job that left no receipt cannot be listed")
	}
	in.EventsMissing = false
	if html = render(t, in); !strings.Contains(html, "The run recorded no progress event.") {
		t.Error("a run without events must say so")
	}
	if html = render(t, Input{}); !strings.Contains(html, "INCOMPLETE") || !strings.Contains(html, "No attempt was recorded for this run.") {
		t.Error("an empty result is an incomplete run with nothing to show")
	}
}

// Several attempts of one job are listed in order, each with its own bar,
// and the job takes the last one's status.
func TestAttemptsOfOneJob(t *testing.T) {
	in := mixed()
	second := receipt("job-002", runner.StatusPassed, 4*time.Second, 5*time.Second)
	second.Attempt, second.AttemptID = 2, "job-002-attempt-002"
	in.Summary.Receipts = append([]runner.Receipt{second}, in.Summary.Receipts...)
	html := render(t, in)
	if !regexp.MustCompile(`(?s)<span class="spec">tests/job-002\.spec\.ts</span>.*?<a href="#attempt-[^"]+">Attempt 1</a>.*?<a href="#attempt-[^"]+">Attempt 2</a>`).MatchString(html) {
		t.Fatal("attempts must be listed in order")
	}
	if !strings.Contains(html, "tests/job-002.spec.ts · attempt 2") || len(barStyle.FindAllString(html, -1)) != 4 {
		t.Error("each attempt has its own timeline row")
	}
	if !regexp.MustCompile(`<span class="pill s-passed">passed</span>\s*<span class="spec">tests/job-002\.spec\.ts`).MatchString(html) {
		t.Error("the job takes its last attempt's status")
	}
}

func TestRenderIsAFunctionOfItsInput(t *testing.T) {
	first, err := Render(mixed())
	if err != nil {
		t.Fatal(err)
	}
	second, _ := Render(mixed())
	if !bytes.Equal(first, second) {
		t.Fatal("two renders of one input differ")
	}
}

// A --changed-since run that selected nothing is drawn empty and neutral,
// never passed, and lists what was not selected without a failure link (#385).
func TestAnEmptySelectionIsNeverDrawnAsPassed(t *testing.T) {
	start := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	excluded := runner.Receipt{RunID: "run-empty", JobID: "job-001", AttemptID: "job-001-attempt-001", Attempt: 1, Spec: "other/b.spec.ts",
		Status: runner.StatusNotSelected, Executed: true, Error: "Playwright found no tests in this spec", StartedAt: start, FinishedAt: start.Add(time.Second)}
	in := Input{
		Summary: runner.RunSummary{Version: runner.RunSummaryVersion, Outcome: runner.OutcomeEmpty, AllowEmpty: true, RunID: "run-empty",
			StartedAt: start, FinishedAt: start.Add(2 * time.Second), PlannedJobs: 1, Receipts: []runner.Receipt{excluded},
			NotSelected: []runner.Skipped{{Input: "tests/gone.spec.ts", Reason: "deleted: the changed spec is absent from the working tree"},
				{Input: "other/b.spec.ts", Reason: "Playwright found no tests in this spec"}}},
		Sentence: "EMPTY: --changed-since selected no spec to run, so no test ran; --allow-empty makes this exit 0, and it is not a pass",
	}
	html := render(t, in)
	for _, want := range []string{`<span class="pill s-skipped">EMPTY</span>`, `id="not-selected"`, "tests/gone.spec.ts", "deleted: the changed spec",
		"not selected", "--changed-since selected no spec to run"} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(html, ">PASSED<") || strings.Contains(html, "EMPTY: --changed") || strings.Contains(html, `id="failures"`) {
		t.Error("an empty selection was drawn as a pass or a failure")
	}
	// Without --allow-empty the same outcome word is not trusted.
	in.Summary.AllowEmpty = false
	if html = render(t, in); !strings.Contains(html, ">INCOMPLETE<") {
		t.Error("an empty outcome without allowEmpty must be drawn as incomplete")
	}
}

// A title longer than the page's generic text bound keeps the name the
// receipt gives it, so tests that differ only near the end stay apart.
func TestLongTitlesKeepTheReceiptName(t *testing.T) {
	in := mixed()
	stem := strings.Repeat("checks the long checkout path ", 13)
	first, second := stem+"with a coupon", stem+"without a coupon"
	in.Summary.Receipts[0].Tests = []runner.TestOutcome{{Title: first, Status: runner.TestPassed}, {Title: second, Status: runner.TestFlaky}}
	html := render(t, in)
	for _, title := range []string{first, second} {
		if len(title) <= 300 || !strings.Contains(html, title) {
			t.Errorf("the page shortened a %d-byte title", len(title))
		}
	}
}
