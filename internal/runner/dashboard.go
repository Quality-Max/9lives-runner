package runner

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

const (
	dashboardStateLimit  = 8 << 20
	dashboardResultLimit = 32 << 20
)

var errDashboardState = errors.New("invalid or oversized dashboard state")

// LoadDashboardRun reads one snapshot without opening logs, attachments or
// any path recorded in the run. Events are nil if the stream is unreadable.
func LoadDashboardRun(receiptDir, runID string) (RunStatus, []ProgressEvent, error) {
	if err := validateRunID(runID); err != nil {
		return RunStatus{}, nil, err
	}
	root, err := os.OpenRoot(receiptDir)
	if err != nil {
		return RunStatus{}, nil, err
	}
	defer root.Close()
	info, err := root.Lstat(runID)
	if err != nil {
		return RunStatus{}, nil, err
	}
	if !info.IsDir() {
		return RunStatus{}, nil, ErrRunNotFound
	}
	dir, err := root.OpenRoot(runID)
	if err != nil {
		return RunStatus{}, nil, err
	}
	defer dir.Close()
	opened, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		return RunStatus{}, nil, ErrRunNotFound
	}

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
		raw, err := readDashboardFile(dir, filepath.Base(path), dashboardStateLimit)
		if err != nil {
			return nil, err
		}
		events, err := decodeEvents(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		for i, event := range events {
			if event.RunID != runID || event.Version != ProgressEventVersion || event.Sequence != int64(i+1) || event.Timestamp.IsZero() {
				return nil, errDashboardState
			}
		}
		return events, nil
	}
	return loadStatus(filepath.Join(receiptDir, runID), runID, readJSON, readEvents, true)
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
	jobs := make(map[string]string, len(plan.Jobs))
	for _, job := range plan.Jobs {
		if _, exists := jobs[job.ID]; job.ID == "" || exists {
			return false
		}
		jobs[job.ID] = job.Spec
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
	for _, receipt := range result.Receipts {
		spec, planned := jobs[receipt.JobID]
		if !planned || receipt.RunID != status.RunID || receipt.AttemptID == "" || attempts[receipt.AttemptID] {
			return false
		}
		delete(jobs, receipt.JobID)
		attempts[receipt.AttemptID] = true
		if receipt.Status == StatusPassed && (!receipt.Executed || !receipt.Validated || receipt.ExecutedTests <= 0 ||
			receipt.FailureCount != 0 || !receipt.ValidTests() || !verificationsHold(receipt) ||
			receipt.Spec != spec || receipt.StartedAt.Before(result.StartedAt) || receipt.FinishedAt.Before(receipt.StartedAt) ||
			receipt.FinishedAt.After(result.FinishedAt)) {
			return false
		}
	}
	return result.Outcome != OutcomePassed || (result.Complete && len(jobs) == 0 &&
		result.Passed == len(plan.Jobs) && classifyRun(*result, false) == OutcomePassed)
}
