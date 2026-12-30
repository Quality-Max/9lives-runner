// Package view renders one run as a self-contained HTML page for a person to
// read: the outcome, a timeline of the attempts, every planned job with its
// tests, failures and notes, the inputs that were skipped and the run's
// progress events.
//
// The page is a pure function of its input. It holds only what the run's
// saved files hold, redacted again and bounded on the way out, and it is a
// view, not evidence: the receipts stay the record. The exported file is
// self-contained. The dashboard adds links within its loopback server. A run
// that is not complete is never drawn as passed, and a planned job without a
// receipt is shown as not run.
package view

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
	"html/template"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// Bounds of what one page shows. Whatever is left out is counted on the page.
const (
	maxTextRunes    = 300
	maxNoteRunes    = 400
	maxBodyRunes    = 1200
	maxJobs         = 2000
	maxTestsShown   = 500
	maxEvents       = 500
	maxNotes        = 200
	maxFailureLinks = 200
)

// Input is everything a page is drawn from.
type Input struct {
	Summary runner.RunSummary
	// Attempts augments the final receipts with saved history for display.
	// A nil slice uses Summary.Receipts. Summary remains the run's verdict.
	Attempts       []runner.Receipt
	HistoryMissing bool
	// Plan is the saved plan, or nil when it could not be read. Without it
	// the page lists the attempts only and says the plan is missing.
	Plan *runner.Plan
	// Events are the saved progress events. EventsMissing says they could
	// not be read, which is different from a run that recorded none.
	Events        []runner.ProgressEvent
	EventsMissing bool
	// Notes holds, per attempt ID, the lines the text result prints below
	// that attempt, so the page and the terminal say the same things.
	Notes map[string][]string
	// Attachments says, per AttachmentKey, what the caller found for one
	// failed test's attachment: a link to it, or that its file is gone. The
	// page itself reads no file and checks no link.
	Attachments map[string]Attachment
	// Sentence is the text result's closing line about an outcome that is
	// not a pass, and empty for a pass.
	Sentence string
	// ReceiptDir and CLIVersion are shown in the footer; either may be empty.
	ReceiptDir string
	CLIVersion string
	// The remaining fields are for a page served by the dashboard and stay
	// empty for a file. For a live run the page shows its state, and a
	// planned job without a receipt takes its state from the events. Index
	// is the relative link back to the list of runs, and Refresh the
	// seconds after which the browser reloads the page.
	State   string
	Index   string
	Refresh int
}

// States of a run that has no result yet.
const (
	StateRunning   = "running"
	StateCanceling = "canceling"
)

//go:embed page.html
var pageSource string

//go:embed index.html
var indexSource string

//go:embed style.html
var styleSource string

var (
	page  = template.Must(template.Must(template.New("page").Parse(pageSource)).Parse(styleSource))
	index = template.Must(template.Must(template.New("index").Parse(indexSource)).Parse(styleSource))
)

type pageData struct {
	RunID, Outcome, OutcomeClass, Sentence string
	Started, Finished, Duration            string
	Counts                                 []count
	PlanMissing                            bool
	HistoryMissing                         bool
	Limits                                 []fact
	Lanes                                  []lane
	TimelineStart, TimelineEnd             string
	Jobs                                   []job
	JobsOmitted                            int
	Skipped                                []skipped
	NotSelected                            []skipped
	PassEnv                                []fact
	Events                                 []event
	EventsMissing                          bool
	EventsOmitted                          int
	ReceiptDir, CLIVersion                 string
	ResultCommand                          string
	Index                                  string
	Refresh                                int
	Live                                   bool
	FailureLinks                           []failureLink
	FailureLinksOmitted                    int
}

type count struct {
	Label string
	Value int
}

type fact struct{ Name, Value string }

// Attachment is what the caller found for one attachment of a failed test.
// Href is a relative link to the file, empty for none. Gone says the file
// the receipt names no longer exists.
type Attachment struct {
	Href string
	Gone bool
}

// AttachmentKey names the attachment at index in runner.KeptAttachments of
// the attempt.
func AttachmentKey(attemptID string, index int) string {
	return attemptID + "/" + strconv.Itoa(index)
}

type attachmentRow struct{ Name, Value, Href string }

type lane struct {
	Label, Status, Class string
	Anchor               string
	Bar                  template.CSS
	HasBar               bool
	Duration             string
}

type job struct {
	ID, Spec, Adapter, Selection, Target string
	Anchor                               string
	Status, Class                        string
	Open, NotRun                         bool
	Pending                              string
	Attempts                             []attempt
}

type attempt struct {
	ID, Status, Class, Anchor string
	Number                    int
	Facts                     []fact
	Error                     string
	Specs                     []test
	Tests                     []test
	TestsOmitted              int
	TestsTotal                int
	TestsTruncated            bool
	Failures                  []failure
	Goals                     []goal
	Notes                     []string
	NotesOmitted              int
	Evidence                  []fact
	Open                      bool
}

type test struct{ Name, Status, Class, Kind, Duration, Count, Anchor string }

type failure struct {
	Title, Location, Kind, Message, Anchor string
	Attachments                            []attachmentRow
}

type failureLink struct {
	Anchor, Label, Context, Status, Class string
}

// Keep readable prefixes, while avoiding raw IDs or test titles in URLs.
// Occurrences disambiguate duplicate identities in saved reports.
type pageAnchors map[string]int

func (anchors pageAnchors) add(kind string, identity ...string) string {
	hash := sha256.New()
	for _, part := range identity {
		fmt.Fprintf(hash, "%d:%s", len(part), part)
	}
	base := fmt.Sprintf("%s-%x", kind, hash.Sum(nil)[:12])
	anchors[base]++
	if anchors[base] > 1 {
		return base + "-" + strconv.Itoa(anchors[base])
	}
	return base
}

type goal struct {
	ID, Status, Class, Provider, Duration string
	Decisions                             int
}

type skipped struct{ Input, Reason string }

type event struct {
	Sequence                           int64
	Offset, Type, Job, Attempt, Detail string
}

// Render draws the page.
func Render(in Input) ([]byte, error) {
	if err := CheckBudget(in); err != nil {
		return nil, err
	}
	summary := in.Summary
	attempts := in.Attempts
	if attempts == nil {
		attempts = summary.Receipts
	}
	data := pageData{
		RunID:          clean(summary.RunID, maxTextRunes),
		Sentence:       sentence(in.Sentence),
		Duration:       duration(summary.DurationMS),
		Started:        stamp(summary.StartedAt),
		Finished:       stamp(summary.FinishedAt),
		PlanMissing:    in.Plan == nil,
		HistoryMissing: in.HistoryMissing,
		EventsMissing:  in.EventsMissing,
		ReceiptDir:     clean(in.ReceiptDir, maxTextRunes),
		CLIVersion:     clean(in.CLIVersion, 64),
	}
	data.Outcome, data.OutcomeClass = outcome(summary)
	live := in.State == StateRunning || in.State == StateCanceling
	data.Live = live
	if live {
		// A run without a result has no outcome to show.
		data.Outcome, data.OutcomeClass = strings.ToUpper(in.State), "s-running"
		data.Sentence = "Live progress from the runner. Results appear after the run finishes."
		data.Duration = ""
	} else if in.State == "interrupted" {
		data.Outcome, data.OutcomeClass = "INTERRUPTED", "s-incomplete"
	}
	data.Index, data.Refresh = in.Index, min(max(in.Refresh, 0), 3600)
	seenJobs := jobProgress(in.Events)
	data.ResultCommand = "9l result " + data.RunID + " --format json"
	if data.ReceiptDir != "" {
		data.ResultCommand += " --receipt-dir " + data.ReceiptDir
	}
	data.Counts = []count{{"planned jobs", summary.PlannedJobs}}
	if live {
		if !in.EventsMissing {
			running, ended := 0, 0
			if in.Plan != nil {
				for _, planned := range in.Plan.Jobs {
					switch progress := seenJobs[planned.ID]; {
					case progress.finished:
						ended++
					case progress.started:
						running++
					}
				}
			}
			data.Counts = append(data.Counts, count{"running", running}, count{"attempt ended", ended})
		}
	} else {
		data.Counts = append(data.Counts, count{"passed", summary.Passed}, count{"failed", summary.Failed})
		for _, extra := range []count{{"partial", summary.Partial}, {"timed out", summary.TimedOut}, {"canceled", summary.Canceled},
			{"errors", summary.Errors}} {
			if extra.Value > 0 {
				data.Counts = append(data.Counts, extra)
			}
		}
	}
	if summary.SkippedInputs > 0 {
		data.Counts = append(data.Counts, count{"inputs skipped", summary.SkippedInputs})
	}
	if len(summary.NotSelected) > 0 {
		data.Counts = append(data.Counts, count{"not selected", len(summary.NotSelected)})
	}
	if in.Plan != nil {
		limits := in.Plan.Limits
		data.Limits = []fact{
			{"parallel jobs", strconv.Itoa(limits.MaxParallel)},
			{"attempts per job", strconv.Itoa(limits.MaxAttempts)},
		}
		if limits.DeadlineMS > 0 {
			data.Limits = append(data.Limits, fact{"run deadline", duration(limits.DeadlineMS)})
		}
	}

	begin, end := span(summary, attempts)
	if !begin.IsZero() {
		data.TimelineStart, data.TimelineEnd = "0s", duration(end.Sub(begin).Milliseconds())
	}
	byJob := map[string][]runner.Receipt{}
	var order []string
	for _, receipt := range attempts {
		if _, seen := byJob[receipt.JobID]; !seen {
			order = append(order, receipt.JobID)
		}
		byJob[receipt.JobID] = append(byJob[receipt.JobID], receipt)
	}
	var planned []runner.Job
	if in.Plan != nil {
		planned = in.Plan.Jobs
	}
	listed := map[string]bool{}
	anchors := pageAnchors{}
	addFailureLink := func(link failureLink) {
		if len(data.FailureLinks) == maxFailureLinks {
			data.FailureLinksOmitted++
			return
		}
		data.FailureLinks = append(data.FailureLinks, link)
	}
	finalJobs := map[string]bool{}
	for _, receipt := range summary.Receipts {
		finalJobs[receipt.JobID] = true
	}
	add := func(planned *runner.Job, id string) {
		if len(data.Jobs) == maxJobs {
			data.JobsOmitted++
			return
		}
		receipts := byJob[id]
		sort.SliceStable(receipts, func(a, b int) bool { return receipts[a].Attempt < receipts[b].Attempt })
		entry := job{ID: clean(id, maxTextRunes)}
		entry.Anchor = anchors.add("job", entry.ID)
		if planned != nil {
			entry.Spec, entry.Adapter = clean(planned.Spec, maxTextRunes), clean(planned.Adapter, 64)
			entry.Selection, entry.Target = clean(planned.Selection, maxTextRunes), clean(planned.Target, maxTextRunes)
		} else if len(receipts) > 0 {
			entry.Spec, entry.Adapter = clean(receipts[0].Spec, maxTextRunes), clean(receipts[0].Adapter, 64)
			entry.Target = clean(receipts[0].Target, maxTextRunes)
		}
		if len(receipts) == 0 && live {
			// The run is still going: the events say how far this job is.
			entry.Status, entry.Class, entry.Pending = "waiting", "s-waiting", "This job has not started."
			switch seen := seenJobs[id]; {
			case in.EventsMissing:
				entry.Status, entry.Class, entry.Pending = "unknown", "s-unknown", "The progress events are unavailable."
			case seen.finished:
				entry.Status, entry.Class = "attempt ended", "s-waiting"
				entry.Pending = "The result appears when the run finishes."
			case seen.started:
				entry.Status, entry.Class, entry.Pending = "running", "s-running", "This job is running."
			}
			data.Lanes = append(data.Lanes, lane{Label: label(entry), Status: entry.Status, Class: entry.Class, Anchor: entry.Anchor})
		} else if len(receipts) == 0 {
			entry.NotRun, entry.Status, entry.Class, entry.Open = true, "not run", "s-notrun", true
			if seen := seenJobs[id]; seen.started || seen.finished || (!summary.Complete && (in.EventsMissing || len(in.Events) == 0)) {
				entry.NotRun, entry.Status, entry.Pending = false, "unconfirmed", "The final run result does not confirm this job's outcome."
			}
			data.Lanes = append(data.Lanes, lane{Label: label(entry), Status: entry.Status, Class: entry.Class, Anchor: entry.Anchor})
			addFailureLink(failureLink{Anchor: entry.Anchor, Label: label(entry), Status: entry.Status, Class: entry.Class})
		}
		for index, receipt := range receipts {
			drawn := drawAttempt(receipt, in.Notes[receipt.AttemptID], in.Attachments, anchors, entry.Anchor)
			drawn.Open = receipt.Status != runner.StatusPassed
			entry.Attempts = append(entry.Attempts, drawn)
			if index == len(receipts)-1 {
				entry.Status, entry.Class, entry.Open = drawn.Status, drawn.Class, drawn.Open
			}
			row := lane{Label: label(entry), Status: drawn.Status, Class: drawn.Class, Anchor: drawn.Anchor, Duration: duration(receipt.DurationMS)}
			if len(receipts) > 1 {
				row.Label += " · attempt " + strconv.Itoa(receipt.Attempt)
			}
			row.Bar, row.HasBar = bar(begin, end, receipt.StartedAt, receipt.FinishedAt)
			data.Lanes = append(data.Lanes, row)
			for _, link := range attemptFailureLinks(drawn, row.Label) {
				addFailureLink(link)
			}
		}
		if len(receipts) > 0 && !finalJobs[id] {
			entry.Status, entry.Class, entry.Pending, entry.Open = "unconfirmed", "s-notrun", "The final run result does not confirm this job's outcome.", true
			addFailureLink(failureLink{Anchor: entry.Anchor, Label: label(entry), Status: entry.Status, Class: entry.Class})
		}
		data.Jobs = append(data.Jobs, entry)
	}
	for index := range planned {
		listed[planned[index].ID] = true
		add(&planned[index], planned[index].ID)
	}
	// A receipt whose job the plan does not name is still part of the result.
	for _, id := range order {
		if !listed[id] {
			add(nil, id)
		}
	}

	for _, skip := range summary.Skipped {
		data.Skipped = append(data.Skipped, skipped{clean(skip.Input, maxTextRunes), clean(skip.Reason, maxTextRunes)})
	}
	for _, input := range summary.NotSelected {
		data.NotSelected = append(data.NotSelected, skipped{clean(input.Input, maxTextRunes), clean(input.Reason, maxTextRunes)})
	}
	if env := summary.PassEnv; env != nil {
		for _, group := range []struct {
			name  string
			names []string
		}{{"forwarded", env.Forwarded}, {"not set, not forwarded", env.Unset}, {"withheld service credentials", env.Withheld}, {"overridden by worker configuration", env.Overridden}} {
			if len(group.names) > 0 {
				data.PassEnv = append(data.PassEnv, fact{group.name, clean(strings.Join(group.names, ", "), maxBodyRunes)})
			}
		}
		if env.Omitted > 0 {
			data.PassEnv = append(data.PassEnv, fact{"not shown", strconv.Itoa(env.Omitted) + " more listed name(s)"})
		}
	}
	for index, item := range in.Events {
		if index == maxEvents {
			data.EventsOmitted = len(in.Events) - maxEvents
			break
		}
		drawn := event{Sequence: item.Sequence, Type: clean(item.Type, 64), Job: clean(item.JobID, maxTextRunes),
			Attempt: clean(item.AttemptID, maxTextRunes), Detail: clean(item.Detail, maxTextRunes)}
		if !summary.StartedAt.IsZero() && !item.Timestamp.IsZero() {
			drawn.Offset = "+" + duration(max(0, item.Timestamp.Sub(summary.StartedAt).Milliseconds()))
		}
		data.Events = append(data.Events, drawn)
	}

	var out pageBuffer
	if err := page.Execute(&out, data); err != nil {
		return nil, fmt.Errorf("render the run page: %w", err)
	}
	return out.Bytes(), nil
}

// progress is how far one job of an unfinished run is.
type progress struct {
	started, finished bool
}

// jobProgress reads from the events whether each job's attempt started and
// whether its latest attempt ended.
func jobProgress(events []runner.ProgressEvent) map[string]progress {
	seen := map[string]progress{}
	for _, item := range events {
		job := seen[item.JobID]
		switch item.Type {
		case "attempt_started":
			job.started, job.finished = true, false
		case "attempt_finished":
			job.finished = true
		default:
			continue
		}
		seen[item.JobID] = job
	}
	return seen
}

// Index is the dashboard's list of runs, newest first.
type Index struct {
	Runs []IndexRun
	// Omitted counts older runs left out, and Unreadable the entries of the
	// receipt directory that are not readable runs.
	Omitted, Unreadable    int
	ReceiptDir, CLIVersion string
	Refresh                int
}

// IndexRun is one run of the list. Result is nil for a run without one;
// State then says why: running, canceling or interrupted.
type IndexRun struct {
	RunID, State string
	PlannedJobs  int
	CreatedAt    time.Time
	Result       *runner.RunSummary
}

type indexData struct {
	Runs                   []indexRow
	Omitted, Unreadable    int
	ReceiptDir, CLIVersion string
	Refresh                int
}

type indexRow struct {
	RunID, Href, State, Class, Jobs, Started, Duration string
	FailureHref                                        string
}

// RenderIndex draws the list of runs. It follows the run page's rules: text
// is cleaned and bounded, and a run is shown as passed only when its result
// is a complete pass.
func RenderIndex(in Index) ([]byte, error) {
	data := indexData{Omitted: in.Omitted, Unreadable: in.Unreadable, ReceiptDir: clean(in.ReceiptDir, maxTextRunes),
		CLIVersion: clean(in.CLIVersion, 64), Refresh: min(max(in.Refresh, 0), 3600)}
	for _, item := range in.Runs {
		row := indexRow{RunID: clean(item.RunID, maxTextRunes), Href: "run/" + item.RunID, Started: stamp(item.CreatedAt),
			Jobs: strconv.Itoa(item.PlannedJobs) + " planned"}
		if data.Refresh == 0 {
			row.Href += "?refresh=off"
		}
		switch result := item.Result; {
		case result != nil:
			row.State, row.Class = outcome(*result)
			if item.State == "interrupted" {
				row.State = "INTERRUPTED"
			}
			row.Duration = duration(result.DurationMS)
			if !result.StartedAt.IsZero() {
				row.Started = stamp(result.StartedAt)
			}
			for _, part := range []count{{"passed", result.Passed}, {"partial", result.Partial}, {"failed", result.Failed}, {"timed out", result.TimedOut},
				{"canceled", result.Canceled}, {"errors", result.Errors}, {"inputs skipped", result.SkippedInputs}} {
				if part.Value > 0 {
					row.Jobs += " · " + strconv.Itoa(part.Value) + " " + part.Label
				}
			}
		case item.State == StateRunning || item.State == StateCanceling:
			row.State, row.Class = strings.ToUpper(item.State), "s-running"
		default:
			row.State, row.Class = "INTERRUPTED", "s-incomplete"
		}
		if row.Class != "s-passed" && row.Class != "s-running" && row.Class != "s-skipped" {
			row.FailureHref = row.Href + "#failures"
		}
		data.Runs = append(data.Runs, row)
	}
	var out pageBuffer
	if err := index.Execute(&out, data); err != nil {
		return nil, fmt.Errorf("render the list of runs: %w", err)
	}
	return out.Bytes(), nil
}

func drawAttempt(receipt runner.Receipt, notes []string, files map[string]Attachment, anchors pageAnchors, jobAnchor string) attempt {
	drawn := attempt{ID: clean(receipt.AttemptID, maxTextRunes), Number: receipt.Attempt, Error: clean(receipt.Error, maxNoteRunes)}
	drawn.Anchor = anchors.add("attempt", jobAnchor, drawn.ID, strconv.Itoa(drawn.Number))
	drawn.Status, drawn.Class = status(string(receipt.Status))
	yes := map[bool]string{true: "yes", false: "no"}
	drawn.Facts = []fact{
		{"duration", duration(receipt.DurationMS)},
		{"started", stamp(receipt.StartedAt)},
		{"exit code", strconv.Itoa(receipt.ExitCode)},
		{"process started", yes[receipt.Executed]},
		{"evidence validated", yes[receipt.Validated]},
		{"tests executed", strconv.Itoa(receipt.ExecutedTests)},
		{"tests skipped", strconv.Itoa(receipt.SkippedTests)},
		{"failed tests", strconv.Itoa(receipt.FailureCount)},
	}
	optional := func(name string, value int) {
		if value > 0 {
			drawn.Facts = append(drawn.Facts, fact{name, strconv.Itoa(value)})
		}
	}
	optional("passed only on a retry", receipt.FlakyTests)
	optional("passed with an authored partial note", receipt.PartialTests)
	optional("assertion steps reported by the worker", receipt.ReportedAssertions)
	optional("passed without an assertion step", receipt.PassedWithoutAssertions)
	optional("target checks reported by the worker", receipt.TargetAssertions)
	optional("checks verified by the engine", receipt.VerifiedAssertions)
	if receipt.Validation != "" {
		drawn.Facts = append(drawn.Facts, fact{"validation", clean(receipt.Validation, maxTextRunes)})
	}
	if summary := receipt.FailureSummary; summary != nil && summary.Validate() == nil {
		drawn.Facts = append(drawn.Facts, fact{"stopped because", clean(summary.Stop, 64)})
	}
	if end := receipt.Termination; end != nil {
		drawn.Facts = append(drawn.Facts, fact{"process ended by", clean(end.Kind, 64)})
	}

	for _, spec := range receipt.Specs {
		// Reported like tests: a name, an outcome and why.
		row := test{Name: clean(spec.Spec, maxTextRunes), Kind: clean(spec.Reason, maxNoteRunes),
			Count: strconv.Itoa(spec.ExecutedTests-spec.FailureCount) + " passed, " + strconv.Itoa(spec.FailureCount) + " failed, " + strconv.Itoa(spec.SkippedTests-spec.NotRunTests) + " skipped, " + strconv.Itoa(spec.NotRunTests) + " did not run"}
		row.Anchor = anchors.add("spec", drawn.Anchor, row.Name)
		row.Status, row.Class = status(string(spec.Status))
		drawn.Specs = append(drawn.Specs, row)
	}
	for index, outcome := range receipt.Tests {
		if index == maxTestsShown {
			drawn.TestsOmitted = len(receipt.Tests) - maxTestsShown
			break
		}
		name := specTitle(outcome.Spec, cleanTitle(outcome.Title))
		if name == "" && outcome.TestID != "" {
			name = "test " + clean(outcome.TestID[:min(12, len(outcome.TestID))], 12)
		}
		row := test{Name: name, Kind: kind(outcome.Class)}
		identity := name
		if outcome.TestID != "" {
			identity = clean(outcome.TestID, maxTextRunes)
		}
		row.Anchor = anchors.add("test", drawn.Anchor, identity)
		row.Status, row.Class = status(outcome.Status)
		if outcome.NotRun {
			row.Status, row.Class = "did not run", "s-notrun"
		}
		if outcome.DurationMS > 0 {
			row.Duration = duration(outcome.DurationMS)
		}
		drawn.Tests = append(drawn.Tests, row)
	}
	drawn.TestsTruncated, drawn.TestsTotal = receipt.TestsTruncated, len(receipt.Tests)

	position := 0
	for _, item := range receipt.Failures {
		shown := failure{Title: specTitle(item.Spec, cleanTitle(item.Title)), Location: clean(item.Location, maxTextRunes),
			Kind: kind(item.Class), Message: cleanBlock(item.Message, maxBodyRunes)}
		shown.Anchor = anchors.add("failure", drawn.Anchor, shown.Title)
		for _, attachment := range item.Attachments {
			found := files[AttachmentKey(receipt.AttemptID, position)]
			position++
			row := attachmentRow{Name: clean(attachment.Name, maxTextRunes)}
			path := clean(attachment.Path, maxTextRunes)
			switch {
			case attachment.Retained && found.Gone:
				row.Value = path + " (kept in the receipt directory; the copy no longer exists)"
			case attachment.Retained:
				row.Value, row.Href = path+" (kept in the receipt directory)", linkHref(found.Href)
			case found.Gone:
				// The project's next run deleted the framework's file; a dead
				// path would only mislead.
				row.Value = "not kept; rerun with --keep-attachments"
			default:
				row.Value = path + " (the test framework's own file; the project's next run may delete it)"
			}
			shown.Attachments = append(shown.Attachments, row)
		}
		drawn.Failures = append(drawn.Failures, shown)
	}
	for _, item := range receipt.Goals {
		shown := goal{ID: clean(item.ID, maxTextRunes), Provider: clean(item.Provider, 64), Duration: duration(item.DurationMS), Decisions: len(item.Decisions)}
		shown.Status, shown.Class = status(item.Status)
		drawn.Goals = append(drawn.Goals, shown)
	}
	for index, note := range notes {
		if index == maxNotes {
			drawn.NotesOmitted = len(notes) - maxNotes
			break
		}
		if note = clean(note, maxNoteRunes); note != "" {
			drawn.Notes = append(drawn.Notes, note)
		}
	}
	for _, item := range []fact{{"receipt", receipt.ReceiptPath}, {"stdout", receipt.Evidence.StdoutPath}, {"stderr", receipt.Evidence.StderrPath}} {
		if item.Value != "" {
			drawn.Evidence = append(drawn.Evidence, fact{item.Name, clean(item.Value, maxTextRunes)})
		}
	}
	return drawn
}

// specTitle names the spec of a grouped job's test, whose title alone may
// repeat in another spec.
func specTitle(spec, title string) string {
	if spec == "" || title == "" {
		return title
	}
	return clean(spec, maxTextRunes) + " › " + title
}

func attemptFailureLinks(at attempt, context string) []failureLink {
	var links []failureLink
	described := map[string]int{}
	for _, detail := range at.Failures {
		title := detail.Title
		if title == "" {
			title = "Failed test"
		}
		links = append(links, failureLink{Anchor: detail.Anchor, Label: title, Context: context, Status: "failed test", Class: "s-failed"})
		described[detail.Title]++
	}
	for _, row := range at.Tests {
		if row.Class != "s-failed" {
			continue
		}
		if described[row.Name] > 0 {
			described[row.Name]--
			continue
		}
		title := row.Name
		if title == "" {
			title = "Failed test"
		}
		links = append(links, failureLink{Anchor: row.Anchor, Label: title, Context: context, Status: "failed test", Class: "s-failed"})
	}
	// A spec --changed-since chose and its run did not select did not fail.
	if len(links) == 0 && at.Class != "s-passed" && at.Status != "not selected" {
		links = append(links, failureLink{Anchor: at.Anchor, Label: context, Status: at.Status, Class: at.Class})
	}
	return links
}

// linkHref keeps a link only when it is relative, below or beside the page:
// no scheme, host, query, fragment or absolute path, and no control or
// space characters. The page links to nothing else.
func linkHref(href string) string {
	if href == "" || len(href) > 2048 || strings.HasPrefix(href, "/") || strings.ContainsAny(href, ":?#\\") {
		return ""
	}
	for _, char := range href {
		if char <= ' ' || char == 0x7f {
			return ""
		}
	}
	return href
}

// sentence is the text result's closing line without its leading outcome
// word, which the page already shows beside it.
func sentence(line string) string {
	line = clean(line, maxNoteRunes)
	for _, word := range []string{"FAILED: ", "INCOMPLETE: ", "EMPTY: "} {
		line = strings.TrimPrefix(line, word)
	}
	return line
}

// kind is a failure class as shown. "other" says nothing and is left out,
// as in the text result.
func kind(class string) string {
	if class == runner.FailureOther {
		return ""
	}
	return clean(class, 64)
}

func label(entry job) string {
	if entry.Spec == "" {
		return entry.ID
	}
	if entry.Target != "" {
		return entry.Spec + " [" + entry.Target + "]"
	}
	return entry.Spec
}

// outcome names the run's outcome. A result that says it passed while it is
// not complete is drawn as incomplete, whatever the saved file claims.
func outcome(summary runner.RunSummary) (string, string) {
	switch {
	case summary.Outcome == runner.OutcomePassed && summary.Complete:
		return "PASSED", "s-passed"
	case summary.Outcome == runner.OutcomeFailed:
		return "FAILED", "s-failed"
	case summary.Outcome == runner.OutcomeEmpty && summary.AllowEmpty:
		// --changed-since selected nothing and the run asked to exit 0:
		// drawn neutral, never as a pass.
		return "EMPTY", "s-skipped"
	}
	return "INCOMPLETE", "s-incomplete"
}

// status maps a status onto the closed set of classes the stylesheet knows.
// The label is the saved word; an unknown one gets the neutral class.
func status(value string) (string, string) {
	known := map[string]string{
		"passed": "s-passed", "partial": "s-partial", "failed": "s-failed", "canceled": "s-canceled",
		"timed_out": "s-timed_out", "error": "s-error", "skipped": "s-skipped", "flaky": "s-flaky",
		"not_selected": "s-skipped",
	}
	if class, found := known[value]; found {
		return strings.ReplaceAll(value, "_", " "), class
	}
	if shown := clean(value, 32); shown != "" {
		return shown, "s-unknown"
	}
	return "unknown", "s-unknown"
}

// span is the time the timeline covers: the run's own start and finish,
// widened to every attempt, so a bar can never fall outside it.
func span(summary runner.RunSummary, attempts []runner.Receipt) (time.Time, time.Time) {
	begin, end := summary.StartedAt, summary.FinishedAt
	for _, receipt := range attempts {
		if !receipt.StartedAt.IsZero() && (begin.IsZero() || receipt.StartedAt.Before(begin)) {
			begin = receipt.StartedAt
		}
		if receipt.FinishedAt.After(end) {
			end = receipt.FinishedAt
		}
	}
	if begin.IsZero() || !end.After(begin) {
		return time.Time{}, time.Time{}
	}
	return begin, end
}

// bar places one attempt on the timeline as a left offset and a width in
// percent. The declaration is built from numbers only.
func bar(begin, end, started, finished time.Time) (template.CSS, bool) {
	if begin.IsZero() || started.IsZero() || finished.Before(started) {
		return "", false
	}
	total := float64(end.Sub(begin))
	left := 100 * float64(started.Sub(begin)) / total
	width := 100 * float64(finished.Sub(started)) / total
	left = min(max(left, 0), 99.5)
	width = min(max(width, 0.5), 100-left)
	return template.CSS("margin-left:" + strconv.FormatFloat(left, 'f', 2, 64) + "%;width:" + strconv.FormatFloat(width, 'f', 2, 64) + "%"), true
}

func stamp(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format("2006-01-02 15:04:05 UTC")
}

func duration(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	switch value := time.Duration(ms) * time.Millisecond; {
	case value < time.Second:
		return strconv.FormatInt(ms, 10) + "ms"
	case value < time.Minute:
		return strconv.FormatFloat(value.Seconds(), 'f', 1, 64) + "s"
	default:
		return value.Round(time.Second).String()
	}
}

// clean returns text redacted again, without terminal escapes, on one line
// and bounded.
func clean(text string, limit int) string {
	text = runner.RedactText(runner.StripTerminalEscapes(text))
	return bound(strings.Join(strings.Fields(strings.Map(printable, text)), " "), limit)
}

// cleanTitle is clean for a test's title: the receipt's title rules
// (runner.TestTitle) instead of the redaction for output, so a test has the
// name Playwright reports, as in the receipt and the JUnit report.
func cleanTitle(title string) string {
	// runner.TestTitle already bounds the title. Another bound here would
	// shorten it on the page only, and could give two tests one name.
	return strings.Join(strings.Fields(strings.Map(printable, runner.TestTitle(title))), " ")
}

// cleanBlock is clean for a message that keeps its line breaks.
func cleanBlock(text string, limit int) string {
	text = strings.ReplaceAll(runner.RedactText(runner.StripTerminalEscapes(text)), "\r\n", "\n")
	return bound(strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		return printable(r)
	}, text)), limit)
}

// printable replaces control characters, and the bidirectional controls
// that can reorder what a reader sees, with a space.
func printable(r rune) rune {
	if unicode.IsControl(r) || r == unicode.ReplacementChar || r == '\u061c' || r == '\u200e' || r == '\u200f' ||
		(r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069') {
		return ' '
	}
	return r
}

func bound(text string, limit int) string {
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return text
}
