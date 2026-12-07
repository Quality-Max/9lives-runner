package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	maxViewAttemptFiles = 4096
	maxViewAttemptBytes = 16 << 20
	maxViewJSONBytes    = 32 << 20
)

var errViewAttemptBudget = errors.New("saved attempt history exceeds the report budget")
var errViewAttemptIdentity = errors.New("invalid saved attempt identity")

func readViewJSON(path string, target any) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxViewJSONBytes {
		return errors.New("invalid or oversized report JSON")
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	if opened, err := file.Stat(); err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return errors.New("invalid report JSON file")
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxViewJSONBytes+1))
	if err != nil {
		return err
	}
	if len(raw) > maxViewJSONBytes {
		return errors.New("oversized report JSON")
	}
	return json.Unmarshal(raw, target)
}

func savedAttemptNumber(jobID, attemptID string) (int, bool) {
	prefix := jobID + "-attempt-"
	if !validComponent.MatchString(jobID) || len(attemptID) > canonicalIdentifierLimit ||
		!strings.HasPrefix(attemptID, prefix) {
		return 0, false
	}
	number, err := strconv.Atoi(strings.TrimPrefix(attemptID, prefix))
	return number, err == nil && number > 0 && attemptID == fmt.Sprintf("%s%03d", prefix, number)
}

// LoadViewAttempts augments the summary's final attempts with the saved retry
// history. A recovered run can also have saved attempts without a summary
// result. These receipts are for display only.
func LoadViewAttempts(root string, summary RunSummary, plan Plan, events []ProgressEvent) ([]Receipt, bool, error) {
	if err := validateRunID(summary.RunID); err != nil {
		return summary.Receipts, true, nil
	}
	if plan.Version != PlanVersion || plan.RunID != summary.RunID {
		return summary.Receipts, true, nil
	}
	base, err := os.OpenRoot(root)
	if err != nil {
		return summary.Receipts, true, nil
	}
	defer base.Close()
	run, err := openViewReceiptDir(base, summary.RunID)
	if err != nil {
		return summary.Receipts, true, nil
	}
	defer run.Close()

	final := make(map[string]int, len(summary.Receipts))
	for _, entry := range summary.Receipts {
		final[entry.JobID] = entry.Attempt
	}
	observed := map[string]int{}
	for _, event := range events {
		if number, valid := savedAttemptNumber(event.JobID, event.AttemptID); valid && event.RunID == summary.RunID &&
			(event.Type == "attempt_started" || event.Type == "attempt_finished") {
			observed[event.JobID] = max(observed[event.JobID], number)
		}
	}
	receipts := append([]Receipt{}, summary.Receipts...)
	missing := false
	filesLeft, bytesLeft := maxViewAttemptFiles, int64(maxViewAttemptBytes)
	seenJobs := map[string]bool{}
	for _, job := range plan.Jobs {
		if !validComponent.MatchString(job.ID) || seenJobs[job.ID] {
			missing = true
			continue
		}
		seenJobs[job.ID] = true
		last := max(1, plan.Limits.MaxAttempts, observed[job.ID])
		if finalAttempt, exists := final[job.ID]; exists {
			last = max(0, finalAttempt-1)
		}
		if last == 0 {
			continue
		}
		dir, err := openViewReceiptDir(run, job.ID)
		if err != nil {
			missing = missing || !os.IsNotExist(err) || final[job.ID] > 1 || observed[job.ID] > 0
			continue
		}
	attempts:
		for number := 1; number <= last; number++ {
			if filesLeft == 0 {
				dir.Close()
				return nil, false, errViewAttemptBudget
			}
			filesLeft--
			attemptID := fmt.Sprintf("%s-attempt-%03d", job.ID, number)
			entry, err := readViewAttempt(dir, summary, job, attemptID, number, &bytesLeft)
			switch {
			case err == nil:
				entry.ReceiptPath = filepath.Join(root, summary.RunID, job.ID, attemptID, "receipt.json")
				receipts = append(receipts, entry)
			case errors.Is(err, errViewAttemptBudget):
				dir.Close()
				return nil, false, err
			case os.IsNotExist(err) && number > observed[job.ID] && final[job.ID] == 0:
				// Stop probing the unobserved suffix of the plan's retry budget.
				break attempts
			default:
				missing = true
			}
		}
		dir.Close()
	}
	return receipts, missing, nil
}

func openViewReceiptDir(root *os.Root, name string) (*os.Root, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errViewAttemptIdentity
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		dir.Close()
		return nil, errViewAttemptIdentity
	}
	return dir, nil
}

func readViewAttempt(jobDir *os.Root, summary RunSummary, job Job, id string, number int, budget *int64) (Receipt, error) {
	dir, err := openViewReceiptDir(jobDir, id)
	if err != nil {
		return Receipt{}, err
	}
	defer dir.Close()
	const name = "receipt.json"
	info, err := dir.Lstat(name)
	if err != nil {
		return Receipt{}, err
	}
	if !info.Mode().IsRegular() {
		return Receipt{}, errViewAttemptIdentity
	}
	if info.Size() > *budget {
		return Receipt{}, errViewAttemptBudget
	}
	file, err := dir.Open(name)
	if err != nil {
		return Receipt{}, err
	}
	defer file.Close()
	if opened, err := file.Stat(); err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return Receipt{}, errViewAttemptIdentity
	}
	raw, err := io.ReadAll(io.LimitReader(file, *budget+1))
	if err != nil {
		return Receipt{}, err
	}
	*budget -= int64(len(raw))
	if *budget < 0 {
		return Receipt{}, errViewAttemptBudget
	}
	var entry Receipt
	if json.Unmarshal(raw, &entry) != nil || entry.Version < 1 || entry.Version > ReceiptVersion ||
		entry.RunID != summary.RunID || entry.JobID != job.ID || entry.AttemptID != id || entry.Attempt != number ||
		entry.Spec != job.Spec || entry.Adapter != job.Adapter || entry.StartedAt.IsZero() || entry.FinishedAt.IsZero() ||
		entry.StartedAt.Before(summary.StartedAt) || entry.FinishedAt.Before(entry.StartedAt) ||
		(!summary.FinishedAt.IsZero() && entry.FinishedAt.After(summary.FinishedAt)) || !entry.ValidTests() {
		return Receipt{}, errViewAttemptIdentity
	}
	switch entry.Status {
	case StatusPassed:
		if !entry.Executed || !entry.Validated || entry.ExecutedTests <= 0 || entry.ExitCode != 0 ||
			entry.FailureCount != 0 || entry.PartialTests != 0 || entry.GoalFailed || entry.Evidence.StdoutTruncated || !verificationsHold(entry) {
			return Receipt{}, errViewAttemptIdentity
		}
	case StatusFailed, StatusPartial, StatusTimedOut, StatusCanceled, StatusError:
	default:
		return Receipt{}, errViewAttemptIdentity
	}
	if entry.FailureSummary != nil && entry.FailureSummary.Validate() != nil {
		entry.FailureSummary = nil
	}
	return entry, nil
}
