package runner

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

const (
	dashboardStateLimit  = 8 << 20
	dashboardResultLimit = 32 << 20
)

var errDashboardState = errors.New("invalid or oversized dashboard state")

// LoadDashboardRun reads one snapshot without opening logs, attachments or
// any path recorded in the run. Events are nil if the stream is unreadable.
func LoadDashboardRun(receiptDir, runID string) (RunStatus, []ProgressEvent, error) {
	dir, err := openDashboardRun(receiptDir, runID)
	if err != nil {
		return RunStatus{}, nil, err
	}
	defer dir.Close()
	return readDashboardRun(dir, filepath.Join(receiptDir, runID), runID, statusDashboardDetail)
}

// DashboardIndexRun holds a compact row and the file identity of its verified
// terminal snapshot. Live rows are always loaded again to check liveness.
type DashboardIndexRun struct {
	RunID, State string
	PlannedJobs  int
	CreatedAt    time.Time
	Result       *RunSummary
	planFile     os.FileInfo
	resultFile   os.FileInfo
}

// LoadDashboardIndexRun reuses a finalized row only while its plan and result
// are the same regular files. The runner replaces these files atomically.
func LoadDashboardIndexRun(receiptDir, runID string, previous DashboardIndexRun) (DashboardIndexRun, error) {
	dir, err := openDashboardRun(receiptDir, runID)
	if err != nil {
		return DashboardIndexRun{}, err
	}
	defer dir.Close()
	plan, _ := dir.Lstat("plan.json")
	result, _ := dir.Lstat("result.json")
	if previous.RunID == runID && sameDashboardFile(previous.planFile, plan) && sameDashboardFile(previous.resultFile, result) {
		return previous, nil
	}

	status, _, err := readDashboardRun(dir, filepath.Join(receiptDir, runID), runID, statusDashboardIndex)
	if err != nil {
		return DashboardIndexRun{}, err
	}
	row := DashboardIndexRun{RunID: status.RunID, State: status.State, PlannedJobs: len(status.Plan.Jobs), CreatedAt: status.Plan.CreatedAt}
	if saved := status.Result; saved != nil {
		row.Result = &RunSummary{
			Outcome: saved.Outcome, Complete: saved.Complete, AllowEmpty: saved.AllowEmpty, StartedAt: saved.StartedAt, DurationMS: saved.DurationMS,
			Passed: saved.Passed, Failed: saved.Failed, Partial: saved.Partial, Canceled: saved.Canceled,
			TimedOut: saved.TimedOut, Errors: saved.Errors, SkippedInputs: saved.SkippedInputs,
		}
		// If either file changed during the read, resolve it again on the
		// next request instead of caching the snapshot under a new identity.
		currentPlan, _ := dir.Lstat("plan.json")
		currentResult, _ := dir.Lstat("result.json")
		if status.State != "interrupted" && sameDashboardFile(plan, currentPlan) && sameDashboardFile(result, currentResult) {
			row.planFile, row.resultFile = currentPlan, currentResult
		}
	}
	return row, nil
}

func sameDashboardFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.Mode().IsRegular() && a.Mode() == b.Mode() &&
		a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

func openDashboardRun(receiptDir, runID string) (*os.Root, error) {
	if err := validateRunID(runID); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(receiptDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(runID)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, ErrRunNotFound
	}
	dir, err := root.OpenRoot(runID)
	if err != nil {
		return nil, err
	}
	opened, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		dir.Close()
		return nil, ErrRunNotFound
	}
	return dir, nil
}

func readDashboardRun(dir *os.Root, directory, runID string, mode statusLoadMode) (RunStatus, []ProgressEvent, error) {
	readJSON := func(path string, target any) error {
		name := filepath.Base(path)
		limit := int64(dashboardStateLimit)
		if name == "result.json" {
			limit = dashboardResultLimit
		}
		raw, err := readDashboardFile(dir, name, limit)
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, target)
	}
	readEvents := func(path string) ([]ProgressEvent, error) {
		raw, err := readDashboardFile(dir, filepath.Base(path), maxSavedProgressBytes)
		if err != nil {
			return nil, err
		}
		return decodeProgressEvents(bytes.NewReader(raw), runID)
	}
	return loadStatus(directory, runID, readJSON, readEvents, mode)
}

func readDashboardFile(dir *os.Root, name string, limit int64) ([]byte, error) {
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errDashboardState
	}
	file, err := dir.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) || opened.Size() > limit {
		return nil, errDashboardState
	}
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if int64(len(raw)) > limit {
		return nil, errDashboardState
	}
	return raw, err
}

func dashboardIdentityMatches(status RunStatus) bool {
	plan := status.Plan
	if plan.Version != PlanVersion || plan.RunID != status.RunID || plan.CreatedAt.IsZero() {
		return false
	}
	jobs := make(map[string]*Job, len(plan.Jobs))
	for i := range plan.Jobs {
		job := &plan.Jobs[i]
		if _, exists := jobs[job.ID]; job.ID == "" || exists {
			return false
		}
		jobs[job.ID] = job
	}
	result := status.Result
	if result == nil {
		return true
	}
	if result.Version != RunSummaryVersion || result.RunID != status.RunID ||
		result.PlannedJobs != len(plan.Jobs) || result.SkippedInputs != len(plan.Skipped) ||
		result.StartedAt.Before(plan.CreatedAt) || result.FinishedAt.Before(result.StartedAt) {
		return false
	}
	attempts := make(map[string]bool, len(result.Receipts))
	notSelected := 0
	for _, receipt := range result.Receipts {
		job, planned := jobs[receipt.JobID]
		if !planned || receipt.RunID != status.RunID || receipt.AttemptID == "" || attempts[receipt.AttemptID] {
			return false
		}
		delete(jobs, receipt.JobID)
		attempts[receipt.AttemptID] = true
		switch receipt.Status {
		case StatusPassed:
			if !dashboardPassingReceipt(receipt) {
				return false
			}
		case StatusNotSelected:
			if !job.Changed || job.TestFiltered || !receipt.Executed || receipt.Validated ||
				receipt.ExecutedTests != 0 || receipt.FailureCount != 0 || receipt.PartialTests != 0 ||
				len(receipt.Tests) != 0 || receipt.TestsTruncated || receipt.Evidence.StdoutTruncated {
				return false
			}
			notSelected++
		default:
			continue
		}
		if receipt.Spec != job.Spec || !receipt.specsAllowPass(*job) || receipt.StartedAt.Before(result.StartedAt) ||
			receipt.FinishedAt.Before(receipt.StartedAt) || receipt.FinishedAt.After(result.FinishedAt) {
			return false
		}
	}
	return result.Outcome != OutcomePassed || (result.Complete && len(jobs) == 0 &&
		result.Passed+notSelected == len(plan.Jobs) && result.Partial == 0 && result.Failed == 0 && result.Canceled == 0 &&
		result.TimedOut == 0 && result.Errors == 0 && classifyRun(*result, false) == OutcomePassed)
}

// ProvesPass reports whether the summary is complete evidence that every job
// of plan ran and passed: its identities, times, counts and receipts must
// agree with the plan and with each other. The plan must be the caller's own,
// not one that came with the summary.
func (summary RunSummary) ProvesPass(plan Plan) bool {
	// dashboardIdentityMatches consumes each planned job exactly once for
	// a passing run. The checks below additionally require a pass for each.
	if summary.Outcome != OutcomePassed || len(plan.Jobs) == 0 ||
		!dashboardIdentityMatches(RunStatus{RunID: plan.RunID, Plan: &plan, Result: &summary}) {
		return false
	}
	jobs := map[string]Job{}
	for _, job := range plan.Jobs {
		jobs[job.ID] = job
	}
	for _, receipt := range summary.Receipts {
		job := jobs[receipt.JobID]
		if receipt.Version != ReceiptVersion || receipt.Status != StatusPassed || receipt.Adapter != job.Adapter || receipt.Target != job.Target ||
			receipt.Attempt < 1 || (plan.Limits.MaxAttempts > 0 && receipt.Attempt > plan.Limits.MaxAttempts) || receipt.AttemptID != fmt.Sprintf("%s-attempt-%03d", job.ID, receipt.Attempt) ||
			receipt.Error != "" || receipt.ApprovalRefused {
			return false
		}
		// ValidTests already compared the test list with these counts.
		if validateValidation(Validation{
			ExecutedTests: receipt.ExecutedTests, SkippedTests: receipt.SkippedTests, FailureCount: receipt.FailureCount,
			NonGoalFailureCount: receipt.NonGoalFailureCount, PartialTests: receipt.PartialTests, FlakyTests: receipt.FlakyTests,
			VerifiedAssertions: receipt.VerifiedAssertions, TargetAssertions: receipt.TargetAssertions,
			ReportedAssertions: receipt.ReportedAssertions, PassedWithoutAssertions: receipt.PassedWithoutAssertions,
			RuntimeExpectedFailures: receipt.RuntimeExpectedFailures, SkippedAfterAssertions: receipt.SkippedAfterAssertions,
		}) != nil {
			return false
		}
	}
	return true
}

func dashboardPassingReceipt(receipt Receipt) bool {
	if !receipt.Executed || !receipt.Validated || receipt.ExitCode != 0 || receipt.ExecutedTests <= 0 ||
		receipt.FailureCount != 0 || receipt.PartialTests != 0 || receipt.GoalFailed || receipt.Evidence.StdoutTruncated ||
		receipt.UnaccountedSpecs() > 0 ||
		!receipt.ValidTests() || !verificationsHold(receipt) {
		return false
	}
	for _, goal := range receipt.Goals {
		if goal.Status != "completed" {
			return false
		}
	}
	return true
}
