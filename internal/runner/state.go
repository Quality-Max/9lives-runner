package runner

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/reclaim"
)

var ErrRunNotFound = errors.New("run not found")

// execution-receipt/1.0 identifiers are capped at 160 characters. Rejecting
// rather than truncating preserves identity binding across local and portable receipts.
const canonicalIdentifierLimit = 160

// A live runner rewrites its heartbeat every heartbeatInterval, including
// while it terminates process groups after a deadline or cancellation. The
// stale threshold leaves room for a loaded host (many browsers) to delay a
// beat without reporting a live run as interrupted.
const (
	heartbeatInterval   = time.Second
	heartbeatStaleAfter = reclaim.StaleAfter
)

// heartbeatStore is optional: a Store that cannot prove liveness is simply
// judged by its last progress event.
type heartbeatStore interface {
	Heartbeat() error
}

var validRunID = regexp.MustCompile(`^run-[A-Za-z0-9][A-Za-z0-9._-]*$`)
var validComponent = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func validateRunID(runID string) error {
	if len(runID) > canonicalIdentifierLimit {
		return fmt.Errorf("run ID exceeds canonical identifier limit (%d): %q", canonicalIdentifierLimit, runID)
	}
	if !validRunID.MatchString(runID) {
		return fmt.Errorf("invalid run ID %q", runID)
	}
	return nil
}

type runStore struct {
	root     string
	runID    string
	mu       sync.Mutex
	seq      int64
	progress io.Writer
	lease    *os.File
	recover  bool
}

func newRunStore(root, runID string) *runStore { return &runStore{root: root, runID: runID} }

func (store *runStore) directory() string { return filepath.Join(store.root, store.runID) }

func (store *runStore) Initialize(plan Plan) error {
	if err := os.MkdirAll(store.root, 0o700); err != nil {
		return err
	}
	if err := os.Mkdir(store.directory(), 0o700); err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("run %s already exists", store.runID)
		}
		return err
	}
	if store.recover {
		store.registerRecovery()
	}
	return writeJSONAtomic(store.directory(), "plan.json", plan)
}

func (store *runStore) AppendEvent(event ProgressEvent) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.seq++
	event.Version, event.Sequence, event.RunID, event.Timestamp = ProgressEventVersion, store.seq, store.runID, time.Now().UTC()
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	path := filepath.Join(store.directory(), "events.jsonl")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	line := append(raw, '\n')
	if _, err = file.Write(line); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	// The disk stream is authoritative. A closed consumer must not change
	// the result or stop persistence of later events.
	if store.progress != nil {
		if _, err := store.progress.Write(line); err != nil {
			store.progress = nil
		}
	}
	return nil
}

// Heartbeat overwrites a single liveness file instead of appending events, so
// a long run does not grow events.jsonl by one line per second.
func (store *runStore) Heartbeat() error {
	_, _, err := writeAtomic(store.directory(), "heartbeat", []byte(time.Now().UTC().Format(time.RFC3339Nano)+"\n"))
	return err
}

// PersistAttempt writes the canonical export before the legacy receipt.
// receipt.json is the commit point for an attempt: if it cannot be written the
// canonical export is removed, so the two files never disagree on disk.
func (store *runStore) PersistAttempt(receipt Receipt, stdout, stderr []byte) (Receipt, error) {
	evidence, err := writeEvidence(store.root, receipt, stdout, stderr)
	if err != nil {
		return receipt, err
	}
	receipt.Evidence = evidence
	canonical, err := writeCanonicalReceipt(store.root, receipt)
	if err != nil {
		return receipt, err
	}
	path, err := writeReceipt(store.root, receipt)
	if err != nil {
		_ = os.Remove(canonical)
		return receipt, err
	}
	receipt.ReceiptPath = path
	return receipt, nil
}

func (store *runStore) Finalize(summary RunSummary) error {
	return writeJSONAtomic(store.directory(), "result.json", summary)
}

func (store *runStore) CancellationRequested() bool {
	_, err := os.Stat(filepath.Join(store.directory(), "cancel"))
	return err == nil
}

func RequestCancel(root, runID string) error {
	if err := validateRunID(runID); err != nil {
		return err
	}
	directory := filepath.Join(root, runID)
	if _, err := os.Stat(filepath.Join(directory, "plan.json")); err != nil {
		if os.IsNotExist(err) {
			return ErrRunNotFound
		}
		return err
	}
	_, _, err := writeAtomic(directory, "cancel", []byte(time.Now().UTC().Format(time.RFC3339Nano)+"\n"))
	return err
}

func LoadStatus(root, runID string) (RunStatus, error) {
	if err := validateRunID(runID); err != nil {
		return RunStatus{}, err
	}
	directory := filepath.Join(root, runID)
	status, _, err := loadStatus(directory, runID, readJSON, readEvents, statusCLI)
	return status, err
}

type statusLoadMode int

const (
	statusCLI statusLoadMode = iota
	statusDashboardDetail
	statusDashboardIndex
)

func loadStatus(directory, runID string, readJSONFile func(string, any) error, readEventFile func(string) ([]ProgressEvent, error), mode statusLoadMode) (RunStatus, []ProgressEvent, error) {
	dashboard := mode != statusCLI
	var plan Plan
	if err := readJSONFile(filepath.Join(directory, "plan.json"), &plan); err != nil {
		if os.IsNotExist(err) {
			return RunStatus{}, nil, ErrRunNotFound
		}
		return RunStatus{}, nil, err
	}
	status := RunStatus{Version: RunStatusVersion, RunID: runID, State: "running", Plan: &plan}
	var result RunSummary
	if err := readSavedResultWith(readJSONFile, filepath.Join(directory, "result.json"), &result); err == nil {
		upgradeResult(&result, plan)
		dropMalformedFailureSummaries(&result)
		status.Result = &result
		if result.Complete {
			status.State = "completed"
		} else {
			status.State = "finished"
		}
	} else if !os.IsNotExist(err) {
		return RunStatus{}, nil, err
	} else if err := loadInterrupted(directory, runID, &result); err == nil {
		status.State, status.Result = "interrupted", &result
	} else if !errors.Is(err, os.ErrNotExist) {
		return RunStatus{}, nil, err
	}
	if dashboard && !dashboardIdentityMatches(status) {
		return RunStatus{}, nil, errDashboardState
	}
	if mode == statusDashboardIndex && status.Result != nil {
		return status, nil, nil
	}
	if status.Result != nil && status.State != "interrupted" {
		dropMalformedTestLists(status.Result)
	}
	events, err := readEventFile(filepath.Join(directory, "events.jsonl"))
	if err != nil && !os.IsNotExist(err) && status.State != "interrupted" && !dashboard {
		return RunStatus{}, nil, err
	}
	if dashboard && os.IsNotExist(err) {
		events = []ProgressEvent{}
	}
	if len(events) > 0 {
		status.LastEvent = &events[len(events)-1]
	}
	if status.Result == nil {
		_, cancelErr := os.Stat(filepath.Join(directory, "cancel"))
		if !dashboard && cancelErr == nil {
			status.State = "canceling"
		} else if time.Since(lastSignOfLife(directory, status.LastEvent)) > heartbeatStaleAfter && !runLeaseBusy(directory) {
			// A stale heartbeat is visible even before the next cleanup sweep.
			status.State = "interrupted"
		} else if cancelErr == nil {
			status.State = "canceling"
		}
	}
	return status, events, nil
}

func lastSignOfLife(directory string, lastEvent *ProgressEvent) time.Time {
	var latest time.Time
	if lastEvent != nil {
		latest = lastEvent.Timestamp
	}
	// plan.json covers the instant between Initialize and the first beat.
	for _, name := range []string{"heartbeat", "plan.json"} {
		if info, err := os.Stat(filepath.Join(directory, name)); err == nil && info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	return latest
}

// LoadPlan reads a run's saved plan.
func LoadPlan(root, runID string) (Plan, error) {
	if err := validateRunID(runID); err != nil {
		return Plan{}, err
	}
	var plan Plan
	if err := readViewJSON(filepath.Join(root, runID, "plan.json"), &plan); err != nil {
		if os.IsNotExist(err) {
			return Plan{}, ErrRunNotFound
		}
		return Plan{}, err
	}
	if plan.Version != PlanVersion || plan.RunID != runID {
		return Plan{}, errors.New("invalid saved plan identity")
	}
	return plan, nil
}

// LoadEvents reads a run's saved progress events in the order they were
// written. A run without the file has none; a line that is not an event is
// an error, never a shorter list.
func LoadEvents(root, runID string) ([]ProgressEvent, error) {
	if err := validateRunID(runID); err != nil {
		return nil, err
	}
	events, err := readViewEvents(filepath.Join(root, runID, "events.jsonl"), runID)
	if os.IsNotExist(err) {
		return []ProgressEvent{}, nil
	}
	return events, err
}

func LoadResult(root, runID string) (RunSummary, error) {
	return loadResult(root, runID, readJSON)
}

// LoadViewResult bounds saved JSON before reading or expanding it for HTML.
func LoadViewResult(root, runID string) (RunSummary, error) {
	result, err := loadResult(root, runID, readViewJSON)
	if err == nil && result.RunID != runID {
		return RunSummary{}, errors.New("invalid saved result identity")
	}
	return result, err
}

func loadResult(root, runID string, read func(string, any) error) (RunSummary, error) {
	if err := validateRunID(runID); err != nil {
		return RunSummary{}, err
	}
	var result RunSummary
	err := readSavedResultWith(read, filepath.Join(root, runID, "result.json"), &result)
	if os.IsNotExist(err) {
		err = loadInterrupted(filepath.Join(root, runID), runID, &result)
		if errors.Is(err, os.ErrNotExist) {
			return RunSummary{}, ErrRunNotFound
		}
	}
	if err == nil && result.Version == 0 {
		var plan Plan
		if err := read(filepath.Join(root, runID, "plan.json"), &plan); err != nil {
			return RunSummary{}, err
		}
		upgradeResult(&result, plan)
	}
	if err == nil {
		dropMalformedFailureSummaries(&result)
		dropMalformedTestLists(&result)
	}
	return result, err
}

// dropMalformedFailureSummaries removes a persisted failure summary that is
// not the closed record the runner writes. A saved result is untrusted input:
// a hand-edited or corrupted summary is withheld rather than shown or
// repaired, as for a receipt written before summaries existed.
func dropMalformedFailureSummaries(result *RunSummary) {
	for index := range result.Receipts {
		if summary := result.Receipts[index].FailureSummary; summary != nil && summary.Validate() != nil {
			result.Receipts[index].FailureSummary = nil
		}
	}
}

// readSavedResult isolates the optional diagnostic so even a wrong JSON
// type in passEnv cannot make an otherwise readable result unavailable.
func readSavedResult(path string, result *RunSummary) error {
	return readSavedResultWith(readJSON, path, result)
}

func readSavedResultWith(read func(string, any) error, path string, result *RunSummary) error {
	record := struct {
		*RunSummary
		PassEnv json.RawMessage `json:"passEnv"`
	}{RunSummary: result}
	if err := read(path, &record); err != nil {
		return err
	}
	var diagnostic PassedEnvironment
	if len(record.PassEnv) > 0 && json.Unmarshal(record.PassEnv, &diagnostic) == nil && diagnostic.Validate() == nil {
		result.PassEnv = &diagnostic
	}
	return nil
}

// upgradeResult fills the version 1 fields of a result written by CLI 0.1.1
// or earlier. Those runs did not record interruption, so a run is classified
// from its plan and receipts alone; interrupted jobs still have canceled or
// timed-out receipts.
func upgradeResult(result *RunSummary, plan Plan) {
	if result.Version != 0 {
		return
	}
	result.Version, result.PlannedJobs, result.SkippedInputs = RunSummaryVersion, len(plan.Jobs), len(plan.Skipped)
	result.Outcome = classifyRun(*result, false)
}

const maxSavedProgressBytes = 8 << 20
const maxSavedProgressEvents = 16000

func readEvents(path string) ([]ProgressEvent, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return decodeProgressEvents(file, "")
}

func readViewEvents(path, runID string) ([]ProgressEvent, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxSavedProgressBytes {
		return nil, errors.New("invalid or oversized progress stream")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if opened, err := file.Stat(); err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, errors.New("invalid progress stream file")
	}
	limited := &io.LimitedReader{R: file, N: maxSavedProgressBytes + 1}
	events, err := decodeProgressEvents(limited, runID)
	if err != nil {
		return nil, err
	}
	if limited.N == 0 {
		return nil, errors.New("oversized progress stream")
	}
	return events, nil
}

// A run ID opts into validation for the report. Status retains its existing
// behavior for logs written by earlier CLI versions.
func decodeProgressEvents(input io.Reader, runID string) ([]ProgressEvent, error) {
	events := []ProgressEvent{}
	scanner := bufio.NewScanner(input)
	for scanner.Scan() {
		var event ProgressEvent
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			return nil, fmt.Errorf("decode event: %w", err)
		}
		if runID != "" && (len(events) == maxSavedProgressEvents || event.Version != ProgressEventVersion || event.RunID != runID ||
			event.Sequence != int64(len(events)+1) || event.Timestamp.IsZero() || !validComponent.MatchString(event.Type)) {
			return nil, errors.New("invalid or oversized progress stream")
		}
		if runID != "" && (event.Type == "attempt_started" || event.Type == "attempt_finished") {
			if _, valid := savedAttemptNumber(event.JobID, event.AttemptID); !valid {
				return nil, errors.New("invalid progress attempt identity")
			}
		}
		events = append(events, event)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return events, nil
}

func readJSON(path string, target any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, target)
}

func writeJSONAtomic(directory, name string, value any) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, _, err = writeAtomic(directory, name, append(raw, '\n'))
	return err
}
