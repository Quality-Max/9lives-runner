package main

import (
	"bytes"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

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

func checkReportDestinations(junit *junitReport, page *viewReport) error {
	if junit == nil || page == nil {
		return nil
	}
	xmlPath, htmlPath := reportDestination(junit.path), reportDestination(page.path)
	xmlInfo, xmlErr := os.Stat(xmlPath)
	htmlInfo, htmlErr := os.Stat(htmlPath)
	if xmlPath == htmlPath || ((runtime.GOOS == "windows" || runtime.GOOS == "darwin") && strings.EqualFold(xmlPath, htmlPath)) ||
		(xmlErr == nil && htmlErr == nil && os.SameFile(xmlInfo, htmlInfo)) {
		return errors.New("--junit and --view need different report paths")
	}
	return nil
}

// Resolve directory aliases even when the report and some parent folders
// have yet to be created. The final file is replaced, not opened for writing.
func reportDestination(path string) string {
	for directory := filepath.Dir(path); ; directory = filepath.Dir(directory) {
		if resolved, err := filepath.EvalSymlinks(directory); err == nil {
			relative, err := filepath.Rel(directory, path)
			if err == nil {
				return filepath.Join(resolved, relative)
			}
		}
		if filepath.Dir(directory) == directory {
			return path
		}
	}
}

// write replaces the page. The plan and the progress events come from the
// run's directory; a page is still written when either cannot be read, and
// says so. Paths below the working directory are shown relative to it.
func (report *viewReport) write(summary runner.RunSummary, receiptDir string) error {
	events, _ := runner.LoadEvents(receiptDir, summary.RunID)
	var plan *runner.Plan
	if saved, err := runner.LoadPlan(receiptDir, summary.RunID); err == nil {
		plan = &saved
	}
	input, err := runViewInput(summary, receiptDir, plan, events, true, staticAttachmentLink(report.path, receiptDir))
	if err != nil {
		return err
	}
	content, err := view.Render(input)
	if err != nil {
		return err
	}
	return report.file().replace(content)
}

// attachmentLink returns the relative link a run page gives a kept
// attachment of a failed test, or "" for none.
type attachmentLink func(receipt runner.Receipt, index int, keptCopy string) string

// staticAttachmentLink links a kept attachment from a page file only when the
// page is written inside the receipt directory or in a directory that
// contains the kept copy, so the link is relative and stays below or beside
// the page. A page written anywhere else names the file as text.
func staticAttachmentLink(pagePath, receiptDir string) attachmentLink {
	page, err := filepath.Abs(pagePath)
	if err != nil {
		return nil
	}
	pageDir := filepath.Dir(reportDestination(page))
	named, err := filepath.Abs(receiptDir)
	if err != nil {
		return nil
	}
	receipts := named
	if resolved, err := filepath.EvalSymlinks(named); err == nil {
		receipts = resolved
	}
	inside := func(parent, child string) bool {
		relative, err := filepath.Rel(parent, child)
		return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
	}
	return func(receipt runner.Receipt, _ int, keptCopy string) string {
		// The copy is named below the receipt directory as given; compare it
		// with the page by the directory's resolved path.
		target, err := filepath.Abs(keptCopy)
		if err != nil || !inside(named, target) {
			return ""
		}
		below, err := filepath.Rel(named, target)
		if err != nil {
			return ""
		}
		target = filepath.Join(receipts, below)
		if !inside(pageDir, target) && !inside(receipts, pageDir) {
			return ""
		}
		relative, err := filepath.Rel(pageDir, target)
		// An escaped URL would still disclose any text hidden in the label.
		if err != nil || runner.RedactText(runner.StripTerminalEscapes(relative)) != relative {
			return ""
		}
		parts := strings.Split(filepath.ToSlash(relative), "/")
		for index, part := range parts {
			if part != ".." {
				parts[index] = url.PathEscape(part)
			}
		}
		return strings.Join(parts, "/")
	}
}

// dashboardAttachmentLink links a kept attachment to the dashboard route that
// serves it, relative to the run's page at <token>/run/<run-id>.
func dashboardAttachmentLink(runID string) attachmentLink {
	return func(receipt runner.Receipt, index int, _ string) string {
		return url.PathEscape(runID) + "/attachment/" + url.PathEscape(receipt.AttemptID) + "/" + strconv.Itoa(index)
	}
}

// attachmentStates records, for each failed test's attachment, a link to its
// kept copy when the copy exists, or that the file the receipt names is gone.
// The framework's own files are absolute paths the project's next run
// deletes or rewrites at the same path. One that is missing, or was last
// written after the attempt finished, is no longer this attempt's file.
func attachmentStates(receipt runner.Receipt, receiptDir string, link attachmentLink, states map[string]view.Attachment) {
	for index, attachment := range runner.KeptAttachments(receipt) {
		key := view.AttachmentKey(receipt.AttemptID, index)
		if attachment.Retained {
			keptCopy, ok := runner.KeptAttachmentPath(receiptDir, receipt, attachment)
			if !ok {
				continue
			}
			info, err := os.Lstat(keptCopy)
			switch {
			case err != nil && os.IsNotExist(err):
				states[key] = view.Attachment{Gone: true}
			case err == nil && info.Mode().IsRegular() && link != nil:
				if href := link(receipt, index, keptCopy); href != "" {
					states[key] = view.Attachment{Href: href}
				}
			}
			continue
		}
		if filepath.IsAbs(attachment.Path) {
			info, err := os.Stat(attachment.Path)
			replaced := err == nil && !receipt.FinishedAt.IsZero() && info.ModTime().After(receipt.FinishedAt.Add(time.Second))
			if (err != nil && os.IsNotExist(err)) || replaced {
				states[key] = view.Attachment{Gone: true}
			}
		}
	}
}

func shownPath(path string) string {
	if path == "" {
		return ""
	}
	return filepath.ToSlash(displayPath(path))
}

// runViewInput prepares readable, bounded data for the export and dashboard.
// Live views use progress events until the run can show its saved history.
func runViewInput(summary runner.RunSummary, receiptDir string, plan *runner.Plan, events []runner.ProgressEvent, includeHistory bool, link attachmentLink) (view.Input, error) {
	input := view.Input{
		Summary: summary, Plan: plan, Events: events, EventsMissing: events == nil,
		ReceiptDir: shownPath(receiptDir), CLIVersion: version, Notes: map[string][]string{},
		Attachments: map[string]view.Attachment{},
	}
	if err := view.CheckBudget(input); err != nil {
		return view.Input{}, err
	}
	attempts := summary.Receipts
	if includeHistory && plan != nil {
		history, missing, err := runner.LoadViewAttempts(receiptDir, summary, *plan, events)
		if err != nil {
			return view.Input{}, err
		}
		attempts, input.HistoryMissing = history, missing
		input.Attempts = attempts
		if err := view.CheckBudget(input); err != nil {
			return view.Input{}, err
		}
	}
	if plan != nil {
		copyPlan := *plan
		copyPlan.Jobs = append([]runner.Job(nil), plan.Jobs...)
		for index := range copyPlan.Jobs {
			copyPlan.Jobs[index].Spec = shownPath(copyPlan.Jobs[index].Spec)
		}
		input.Plan = &copyPlan
	}
	input.Sentence = outcomeSentence(summary)
	input.Summary.Skipped = append([]runner.Skipped(nil), summary.Skipped...)
	for index := range input.Summary.Skipped {
		input.Summary.Skipped[index].Input = shownPath(input.Summary.Skipped[index].Input)
	}

	receipts := make([]runner.Receipt, len(attempts))
	for index, receipt := range attempts {
		var notes bytes.Buffer
		printReceiptNotes(&notes, receipt)
		for _, line := range strings.Split(notes.String(), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				input.Notes[receipt.AttemptID] = append(input.Notes[receipt.AttemptID], line)
			}
		}
		attachmentStates(receipt, receiptDir, link, input.Attachments)
		receipt = receipt.WithSpecNames(shownPath)
		receipt.ReceiptPath = shownPath(receipt.ReceiptPath)
		receipt.Evidence.StdoutPath, receipt.Evidence.StderrPath = shownPath(receipt.Evidence.StdoutPath), shownPath(receipt.Evidence.StderrPath)
		failures := make([]runner.TestFailure, len(receipt.Failures))
		for at, failure := range receipt.Failures {
			failure.Location = shownPath(failure.Location)
			attachments := make([]runner.TestAttachment, len(failure.Attachments))
			for item, attachment := range failure.Attachments {
				attachment.Path = shownPath(attachment.Path)
				attachments[item] = attachment
			}
			failure.Attachments = attachments
			failures[at] = failure
		}
		receipt.Failures = failures
		receipts[index] = receipt
	}
	input.Attempts = receipts
	return input, nil
}

// finish writes the page after a run or a loaded result and returns the
// exit code; see reportFile.finished.
func (report *viewReport) finish(summary runner.RunSummary, receiptDir string, code int, errOut io.Writer) int {
	if report == nil {
		return code
	}
	return report.file().finished(report.write(summary, receiptDir), code, errOut)
}
