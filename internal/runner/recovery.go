package runner

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/reclaim"
)

const (
	recoveryMarker    = "recovery"
	interruptedResult = "interrupted.json"
	recoveryPlanLimit = 8 << 20
	recoveryCursor    = ".9l-recovery-cursor"
	cursorPrefix      = "9l-recovery-cursor-v1 "
)

var (
	healingStage  = regexp.MustCompile(`^[0-9]{2,19}-(original|tier1|tier2-[0-9]{1,19}|run)$`)
	errPlanBudget = errors.New("recovery plan exceeds sweep budget")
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
	root, err := reclaim.OpenDirectory(path)
	if errors.Is(err, os.ErrNotExist) {
		return reclaim.Report{}, nil
	}
	if err != nil {
		return reclaim.Report{}, err
	}
	defer root.Close()
	sweep := recoverySweep{now: now, dryRun: dryRun, entries: reclaim.MaxEntries, planBytes: 32 << 20}
	sweep.report.Limited, err = sweep.directory(root, path, true)
	return sweep.report, err
}

type recoverySweep struct {
	now       time.Time
	dryRun    bool
	entries   int
	planBytes int64
	report    reclaim.Report
}

func (s *recoverySweep) directory(root *os.Root, path string, stages bool) (bool, error) {
	lease, err := reclaim.Lock(root)
	if reclaim.LeaseBusy(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer lease.Close()
	file, err := root.Open(".")
	if err != nil {
		return false, err
	}
	defer file.Close()

	cursor, cursorErr := readRecoveryCursor(root)
	if cursorErr != nil {
		// Sweep safely even when the reserved cursor is unreadable, and leave
		// the unrecognized file alone.
		s.report.Skipped++
	}
	resume, last := cursor, cursor
	checkpoint := func(next string) error {
		if s.dryRun || cursorErr != nil || next == cursor {
			return nil
		}
		return writeRecoveryCursor(root, next)
	}
	for {
		// Names before the checkpoint are only enumerated. The budgets apply
		// to filesystem checks and plan reads, shared with any healing stages.
		names, readErr := file.Readdirnames(256)
		for _, name := range names {
			if resume != "" {
				if name == resume {
					resume = ""
				}
				continue
			}
			if name == recoveryCursor || strings.HasPrefix(name, recoveryCursor+"-") {
				continue
			}
			if s.entries == 0 || s.planBytes == 0 {
				return true, checkpoint(last)
			}
			s.entries--
			if stages && healingStage.MatchString(name) {
				limited, err := s.stage(root, path, name)
				if err != nil {
					s.report.Skipped++
				}
				if limited {
					// Resume at this stage, which has its own checkpoint.
					return true, checkpoint(last)
				}
			} else if validateRunID(name) == nil {
				action, err := recoverRun(root, name, s.now, s.dryRun, &s.planBytes)
				if errors.Is(err, errPlanBudget) {
					return true, checkpoint(last)
				}
				if err != nil {
					s.report.Skipped++
				} else if action {
					s.report.Actions = append(s.report.Actions, reclaim.Action{Path: filepath.Join(path, name, interruptedResult), Operation: "record interruption"})
				}
			}
			last = name
		}
		if errors.Is(readErr, io.EOF) {
			// Wrap on the next sweep, including when a saved entry was removed.
			return false, checkpoint("")
		}
		if readErr != nil {
			return false, readErr
		}
	}
}

func (s *recoverySweep) stage(root *os.Root, path, name string) (bool, error) {
	stage, err := reclaim.OpenChild(root, name, true)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer stage.Close()
	return s.directory(stage, filepath.Join(path, name), false)
}

func readRecoveryCursor(root *os.Root) (string, error) {
	raw, _, err := reclaim.ReadFile(root, recoveryCursor, 512)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	name, versionOK := strings.CutPrefix(string(raw), cursorPrefix)
	name, newlineOK := strings.CutSuffix(name, "\n")
	if !versionOK || !newlineOK || name == "" || name == "." || name == ".." || filepath.Base(name) != name || strings.ContainsRune(name, 0) {
		return "", errors.New("invalid recovery cursor")
	}
	return name, nil
}

func writeRecoveryCursor(root *os.Root, name string) error {
	if name == "" {
		return root.Remove(recoveryCursor)
	}
	temp := recoveryCursor + "-" + rand.Text()
	if err := reclaim.CreateFile(root, temp, []byte(cursorPrefix+name+"\n")); err != nil {
		return err
	}
	defer root.Remove(temp)
	return root.Rename(temp, recoveryCursor)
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
		return false, errPlanBudget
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
