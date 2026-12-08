// Package view renders one run as a self-contained HTML page for a person to
// read: the outcome, a timeline of the attempts, every planned job with its
// tests, failures and notes, the inputs that were skipped and the run's
// progress events.
//
// The page is a pure function of its input. It holds only what the run's
// saved files hold, redacted again and bounded on the way out, and it is a
// view, not evidence: the receipts stay the record. It carries no script, no
// link and no reference to another resource, and its content security policy
// forbids all three, so opening it reads nothing but the file itself. A run
// that is not complete is never drawn as passed, and a planned job without a
// receipt is shown as not run.
package view

import (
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
	maxTextRunes  = 300
	maxNoteRunes  = 400
	maxBodyRunes  = 1200
	maxJobs       = 2000
	maxTestsShown = 500
	maxEvents     = 500
	maxNotes      = 200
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
	// Sentence is the text result's closing line about an outcome that is
	// not a pass, and empty for a pass.
	Sentence string
	// ReceiptDir and CLIVersion are shown in the footer; either may be empty.
	ReceiptDir string
	CLIVersion string
}

//go:embed page.html
var pageSource string

var page = template.Must(template.New("page").Parse(pageSource))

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
	PassEnv                                []fact
	Events                                 []event
	EventsMissing                          bool
	EventsOmitted                          int
	ReceiptDir, CLIVersion                 string
	ResultCommand                          string
}

type count struct {
	Label string
	Value int
}

type fact struct{ Name, Value string }

type lane struct {
	Label, Status, Class string
	Bar                  template.CSS
	HasBar               bool
	Duration             string
}

type job struct {
	ID, Spec, Adapter, Selection, Target string
	Status, Class                        string
	Open, NotRun                         bool
	Unconfirmed                          bool
	Attempts                             []attempt
}

type attempt struct {
	ID, Status, Class string
	Number            int
	Facts             []fact
	Error             string
	Tests             []test
	TestsOmitted      int
	TestsTotal        int
	TestsTruncated    bool
	Failures          []failure
	Goals             []goal
	Notes             []string
	NotesOmitted      int
	Evidence          []fact
	Open              bool
}

type test struct{ Name, Status, Class, Kind, Duration string }

type failure struct {
	Title, Location, Kind, Message string
	Attachments                    []fact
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
	data.ResultCommand = "9l result " + data.RunID + " --format json"
	if data.ReceiptDir != "" {
		data.ResultCommand += " --receipt-dir " + data.ReceiptDir
	}
	// Planned, passed and failed are always shown; the others only when
	// they happened.
	data.Counts = []count{{"planned jobs", summary.PlannedJobs}, {"passed", summary.Passed}, {"failed", summary.Failed}}
	for _, extra := range []count{{"partial", summary.Partial}, {"timed out", summary.TimedOut}, {"canceled", summary.Canceled},
		{"errors", summary.Errors}, {"inputs skipped", summary.SkippedInputs}} {
		if extra.Value > 0 {
			data.Counts = append(data.Counts, extra)
		}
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
	finalJobs := map[string]bool{}
	for _, receipt := range summary.Receipts {
		finalJobs[receipt.JobID] = true
	}
	started := map[string]bool{}
	for _, event := range in.Events {
		if event.Type == "attempt_started" || event.Type == "attempt_finished" {
			started[event.JobID] = true
		}
	}
	add := func(planned *runner.Job, id string) {
		if len(data.Jobs) == maxJobs {
			data.JobsOmitted++
			return
		}
		receipts := byJob[id]
		sort.SliceStable(receipts, func(a, b int) bool { return receipts[a].Attempt < receipts[b].Attempt })
		entry := job{ID: clean(id, maxTextRunes)}
		if planned != nil {
			entry.Spec, entry.Adapter = clean(planned.Spec, maxTextRunes), clean(planned.Adapter, 64)
			entry.Selection, entry.Target = clean(planned.Selection, maxTextRunes), clean(planned.Target, maxTextRunes)
		} else if len(receipts) > 0 {
			entry.Spec, entry.Adapter = clean(receipts[0].Spec, maxTextRunes), clean(receipts[0].Adapter, 64)
			entry.Target = clean(receipts[0].Target, maxTextRunes)
		}
		if len(receipts) == 0 {
			entry.NotRun, entry.Status, entry.Class, entry.Open = true, "not run", "s-notrun", true
			if started[id] || (!summary.Complete && (in.EventsMissing || len(in.Events) == 0)) {
				entry.NotRun, entry.Status, entry.Unconfirmed = false, "unconfirmed", true
			}
			data.Lanes = append(data.Lanes, lane{Label: label(entry), Status: entry.Status, Class: entry.Class})
		}
		for index, receipt := range receipts {
			drawn := drawAttempt(receipt, in.Notes[receipt.AttemptID])
			drawn.Open = receipt.Status != runner.StatusPassed
			entry.Attempts = append(entry.Attempts, drawn)
			if index == len(receipts)-1 {
				entry.Status, entry.Class, entry.Open = drawn.Status, drawn.Class, drawn.Open
			}
			row := lane{Label: label(entry), Status: drawn.Status, Class: drawn.Class, Duration: duration(receipt.DurationMS)}
			if len(receipts) > 1 {
				row.Label += " · attempt " + strconv.Itoa(receipt.Attempt)
			}
			row.Bar, row.HasBar = bar(begin, end, receipt.StartedAt, receipt.FinishedAt)
			data.Lanes = append(data.Lanes, row)
		}
		if len(receipts) > 0 && !finalJobs[id] {
			entry.Status, entry.Class, entry.Unconfirmed, entry.Open = "unconfirmed", "s-notrun", true, true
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
		if !begin.IsZero() && !item.Timestamp.IsZero() {
			drawn.Offset = "+" + duration(max(0, item.Timestamp.Sub(begin).Milliseconds()))
		}
		data.Events = append(data.Events, drawn)
	}

	var out pageBuffer
	if err := page.Execute(&out, data); err != nil {
		return nil, fmt.Errorf("render the run page: %w", err)
	}
	return out.Bytes(), nil
}

func drawAttempt(receipt runner.Receipt, notes []string) attempt {
	drawn := attempt{ID: clean(receipt.AttemptID, maxTextRunes), Number: receipt.Attempt, Error: clean(receipt.Error, maxNoteRunes)}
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

	for index, outcome := range receipt.Tests {
		if index == maxTestsShown {
			drawn.TestsOmitted = len(receipt.Tests) - maxTestsShown
			break
		}
		name := clean(outcome.Title, maxTextRunes)
		if name == "" && outcome.TestID != "" {
			name = "test " + clean(outcome.TestID[:min(12, len(outcome.TestID))], 12)
		}
		row := test{Name: name, Kind: kind(outcome.Class)}
		row.Status, row.Class = status(outcome.Status)
		if outcome.DurationMS > 0 {
			row.Duration = duration(outcome.DurationMS)
		}
		drawn.Tests = append(drawn.Tests, row)
	}
	drawn.TestsTruncated, drawn.TestsTotal = receipt.TestsTruncated, len(receipt.Tests)

	for _, item := range receipt.Failures {
		shown := failure{Title: clean(item.Title, maxTextRunes), Location: clean(item.Location, maxTextRunes),
			Kind: kind(item.Class), Message: cleanBlock(item.Message, maxBodyRunes)}
		for _, attachment := range item.Attachments {
			where := "the test framework's own file"
			if attachment.Retained {
				where = "kept in the receipt directory"
			}
			shown.Attachments = append(shown.Attachments, fact{clean(attachment.Name, maxTextRunes), clean(attachment.Path, maxTextRunes) + " (" + where + ")"})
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

// sentence is the text result's closing line without its leading outcome
// word, which the page already shows beside it.
func sentence(line string) string {
	line = clean(line, maxNoteRunes)
	for _, word := range []string{"FAILED: ", "INCOMPLETE: "} {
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
	}
	return "INCOMPLETE", "s-incomplete"
}

// status maps a status onto the closed set of classes the stylesheet knows.
// The label is the saved word; an unknown one gets the neutral class.
func status(value string) (string, string) {
	known := map[string]string{
		"passed": "s-passed", "partial": "s-partial", "failed": "s-failed", "canceled": "s-canceled",
		"timed_out": "s-timed_out", "error": "s-error", "skipped": "s-skipped", "flaky": "s-flaky",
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
