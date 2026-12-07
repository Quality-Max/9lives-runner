package main

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/report/view"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// viewReport is the --view option of `9l run` and `9l result`: one
// self-contained HTML page of the run, drawn from its saved files. Only the
// user who ran the command can read it.
type viewReport struct {
	path string
}

func (report *viewReport) file() reportFile {
	return reportFile{option: "--view", noun: "HTML page", probe: ".view-*", mode: 0o600, path: report.path}
}

func newViewReport(raw string) (*viewReport, error) {
	file, err := newReportFile("--view", "HTML page", ".view-*", 0o600, raw)
	if err != nil {
		return nil, err
	}
	return &viewReport{path: file.path}, nil
}

func (report *viewReport) prepare() error { return report.file().prepare() }

// write replaces the page.
func (report *viewReport) write(summary runner.RunSummary, receiptDir string) error {
	plan, planErr := runner.LoadPlan(receiptDir, summary.RunID)
	events, err := runner.LoadEvents(receiptDir, summary.RunID)
	var savedPlan *runner.Plan
	if planErr == nil {
		savedPlan = &plan
	}
	input := runViewInput(summary, receiptDir, savedPlan, events, err != nil)
	content, err := view.Render(input)
	if err != nil {
		return err
	}
	return report.file().replace(content)
}

// shownPath is a path as a page shows it: relative to the working directory
// when it lies below it, with forward slashes.
func shownPath(path string) string {
	if path == "" {
		return ""
	}
	return filepath.ToSlash(displayPath(path))
}

// runViewInput collects what a page of one run is drawn from. The plan and
// the progress events come from the run's directory; a page is still drawn
// when either cannot be read, and says so. Paths below the working directory
// are shown relative to it.
func runViewInput(summary runner.RunSummary, receiptDir string, plan *runner.Plan, events []runner.ProgressEvent, eventsMissing bool) view.Input {
	shown := shownPath
	input := view.Input{Sentence: outcomeSentence(summary), ReceiptDir: shown(receiptDir), CLIVersion: version, Notes: map[string][]string{}}
	if plan != nil {
		copyPlan := *plan
		jobs := make([]runner.Job, len(plan.Jobs))
		for index, job := range plan.Jobs {
			job.Spec = shown(job.Spec)
			jobs[index] = job
		}
		copyPlan.Jobs = jobs
		input.Plan = &copyPlan
	}
	input.Events, input.EventsMissing = events, eventsMissing

	receipts := make([]runner.Receipt, len(summary.Receipts))
	for index, receipt := range summary.Receipts {
		var notes bytes.Buffer
		printReceiptNotes(&notes, receipt)
		for _, line := range strings.Split(notes.String(), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				input.Notes[receipt.AttemptID] = append(input.Notes[receipt.AttemptID], line)
			}
		}
		receipt.Spec, receipt.ReceiptPath = shown(receipt.Spec), shown(receipt.ReceiptPath)
		receipt.Evidence.StdoutPath, receipt.Evidence.StderrPath = shown(receipt.Evidence.StdoutPath), shown(receipt.Evidence.StderrPath)
		failures := make([]runner.TestFailure, len(receipt.Failures))
		for at, failure := range receipt.Failures {
			attachments := make([]runner.TestAttachment, len(failure.Attachments))
			for item, attachment := range failure.Attachments {
				attachment.Path = shown(attachment.Path)
				attachments[item] = attachment
			}
			failure.Attachments = attachments
			failures[at] = failure
		}
		receipt.Failures = failures
		receipts[index] = receipt
	}
	summary.Receipts = receipts
	input.Summary = summary
	return input
}

// finish writes the page after a run or a loaded result and returns the
// exit code; see reportFile.finished.
func (report *viewReport) finish(summary runner.RunSummary, receiptDir string, code int, errOut io.Writer) int {
	if report == nil {
		return code
	}
	return report.file().finished(report.write(summary, receiptDir), code, errOut)
}
