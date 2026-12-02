package runner

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/reclaim"
)

const (
	recoveryMarker    = "recovery"
	interruptedResult = "interrupted.json"
	recoveryPlanLimit = 8 << 20
)

func recoveryRecord(runID string) string { return "9l-run-recovery-v1 " + runID + "\n" }

// Existing receipt locations may be shared or symlinked. Keep execution
// compatible there, and leave those locations ineligible for automatic writes.
func (store *runStore) registerRecovery() {
	root, err := reclaim.OpenDirectory(store.root)
	if err != nil {
		return
	}
	defer root.Close()
	dir, err := reclaim.OpenChild(root, store.runID, true)
	if err != nil {
		return
	}
	defer dir.Close()
	lease, err := reclaim.Lock(dir)
	if err != nil {
		return
	}
	if err := reclaim.CreateFile(dir, recoveryMarker, []byte(recoveryRecord(store.runID))); err != nil {
		lease.Close()
		return
	}
	store.lease = lease
}

func SweepInterrupted(path string, now time.Time, dryRun bool) (reclaim.Report, error) {
	var report reclaim.Report
	root, err := reclaim.OpenDirectory(path)
	if errors.Is(err, os.ErrNotExist) {
		return report, nil
	}
	if err != nil {
		return report, err
	}
	defer root.Close()
	file, err := root.Open(".")
	if err != nil {
		return report, err
	}
	defer file.Close()
	names, err := file.Readdirnames(reclaim.MaxEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return report, err
	}
	report.Limited = len(names) > reclaim.MaxEntries
	// Bound both directory entries and the bytes parsed for stale plans.
	budget := int64(32 << 20)
	for _, name := range names[:min(len(names), reclaim.MaxEntries)] {
		if validateRunID(name) != nil {
			continue
		}
		if budget <= 0 {
			report.Limited = true
			break
		}
		action, err := recoverRun(root, name, now, dryRun, &budget)
		if err != nil {
			report.Skipped++
		} else if action {
			report.Actions = append(report.Actions, reclaim.Action{Path: filepath.Join(path, name, interruptedResult), Operation: "record interruption"})
		}
	}
	return report, nil
}

func recoverRun(root *os.Root, name string, now time.Time, dryRun bool, budget *int64) (bool, error) {
	dir, err := reclaim.OpenChild(root, name, true)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer dir.Close()
	marker, _, err := reclaim.ReadFile(dir, recoveryMarker, 256)
	if errors.Is(err, os.ErrNotExist) {
		// Pre-lease runs could be live even with a stale heartbeat.
		return false, nil
	}
	if err != nil || string(marker) != recoveryRecord(name) {
		return false, errors.New("invalid recovery marker")
	}
	lease, err := reclaim.Lock(dir)
	if reclaim.LeaseBusy(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer lease.Close()
	for _, terminal := range []string{"result.json", interruptedResult} {
		if _, err := dir.Lstat(terminal); !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	var last time.Time
	for _, name := range []string{recoveryMarker, "plan.json", "heartbeat", "events.jsonl", "cancel"} {
		info, err := reclaim.FileInfo(dir, name)
		if errors.Is(err, os.ErrNotExist) && name != recoveryMarker {
			continue
		}
		if err != nil {
			return false, err
		}
		if info.ModTime().After(last) {
			last = info.ModTime()
		}
	}
	if now.Sub(last) < reclaim.StaleAfter {
		return false, nil
	}
	info, err := reclaim.FileInfo(dir, "plan.json")
	if err != nil {
		return false, err
	}
	if info.Size() > recoveryPlanLimit {
		return false, errors.New("recovery plan too large")
	}
	if info.Size() > *budget {
		*budget = 0
		return false, errors.New("recovery plan exceeds sweep budget")
	}
	*budget -= info.Size()
	raw, _, err := reclaim.ReadFile(dir, "plan.json", info.Size())
	if err != nil {
		return false, err
	}
	var plan Plan
	if json.Unmarshal(raw, &plan) != nil || plan.Version != PlanVersion || plan.RunID != name ||
		plan.CreatedAt.IsZero() || plan.CreatedAt.After(last) {
		return false, errors.New("invalid recovery plan")
	}
	if dryRun {
		return true, nil
	}
	// The last on-disk activity bounds when an interruption was observed.
	// Existing per-attempt receipts remain on disk. A partial set cannot
	// reconstruct the final run result or prove that a later job ran.
	summary := RunSummary{
		Version: RunSummaryVersion, Outcome: OutcomeIncomplete, RunID: name,
		StartedAt: plan.CreatedAt, FinishedAt: last.UTC(), DurationMS: last.Sub(plan.CreatedAt).Milliseconds(),
		PlannedJobs: len(plan.Jobs), SkippedInputs: len(plan.Skipped), Skipped: plan.Skipped, Receipts: []Receipt{},
	}
	raw, err = json.Marshal(summary)
	if err != nil {
		return false, err
	}
	temp := ".interrupted-" + rand.Text()
	if err := reclaim.CreateFile(dir, temp, append(raw, '\n')); err != nil {
		return false, err
	}
	defer dir.Remove(temp)
	return true, dir.Rename(temp, interruptedResult)
}

func openRecoveryDir(directory string) (*os.Root, error) {
	if !reclaim.Supported {
		return nil, os.ErrNotExist
	}
	root, err := reclaim.OpenDirectory(filepath.Dir(directory))
	if err != nil {
		return nil, os.ErrNotExist
	}
	defer root.Close()
	return reclaim.OpenChild(root, filepath.Base(directory), true)
}

func runLeaseBusy(directory string) bool {
	dir, err := openRecoveryDir(directory)
	if err != nil {
		return false
	}
	defer dir.Close()
	lease, err := reclaim.Lock(dir)
	if err == nil {
		lease.Close()
	}
	return reclaim.LeaseBusy(err)
}

func loadInterrupted(directory, runID string, result *RunSummary) error {
	dir, err := openRecoveryDir(directory)
	if err != nil {
		return os.ErrNotExist
	}
	defer dir.Close()
	raw, _, err := reclaim.ReadFile(dir, interruptedResult, recoveryPlanLimit)
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, result) != nil || result.Version != RunSummaryVersion ||
		result.RunID != runID || result.Complete || result.Outcome != OutcomeIncomplete {
		return errors.New("invalid interrupted result")
	}
	return nil
}
