package runner

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed isolation-reporter.cjs
var isolationReporter []byte

// IsolationReport pairs observations from the grouped run with each solo run.
// The grouped run retains its own result, exit status, and receipts.
type IsolationReport struct {
	Version     int             `json:"version"`
	GroupedRun  string          `json:"groupedRunId"`
	Comparisons []IsolationSpec `json:"comparisons"`
	Skipped     []Skipped       `json:"skippedInputs,omitempty"`
}

type IsolationSpec struct {
	Spec    string            `json:"spec"`
	Target  string            `json:"target,omitempty"`
	Grouped *IsolationAttempt `json:"grouped,omitempty"`
	Solo    *IsolationAttempt `json:"solo,omitempty"`
	Status  string            `json:"status"`
	Reason  string            `json:"reason,omitempty"`
	Tests   []IsolationTest   `json:"tests,omitempty"`
}

type IsolationAttempt struct {
	RunID       string        `json:"runId"`
	JobID       string        `json:"jobId"`
	AttemptID   string        `json:"attemptId"`
	Status      ReceiptStatus `json:"status"`
	ReceiptPath string        `json:"receiptPath"`
}

type IsolationTest struct {
	TestID         string `json:"testId"`
	Line           int    `json:"line"`
	ProjectID      string `json:"projectId,omitempty"`
	Grouped        string `json:"grouped"`
	Solo           string `json:"solo"`
	GroupedOrder   int    `json:"groupedOrder,omitempty"`
	SoloOrder      int    `json:"soloOrder,omitempty"`
	GroupedRetried bool   `json:"groupedRetried,omitempty"`
	Status         string `json:"status"`
	Reason         string `json:"reason,omitempty"`
}

type isolationRow struct {
	TestID          string
	FileID          string
	ProjectID       string
	Line            int
	Order           int
	Status          string
	Unfinished      bool
	Retried         bool
	HasProjectSetup bool
}

type isolationRun struct {
	mu   sync.Mutex
	rows map[string][]isolationRow
}

func prepareIsolationEvidence(directory string, job *Job, nativeScratch string) (string, string, error) {
	reporter := filepath.Join(directory, "isolation.cjs")
	if err := os.WriteFile(reporter, isolationReporter, 0o600); err != nil {
		return "", "", err
	}
	job.Command = slices.Clone(job.Command)
	for i, arg := range job.Command {
		if strings.HasPrefix(arg, "--reporter=") {
			job.Command[i] += "," + reporter
			break
		}
	}
	path := filepath.Join(directory, "isolation.json")
	job.Env["NINELIVES_ISOLATION_EVIDENCE"] = path
	job.Env["NINELIVES_ISOLATION_MAX_TESTS"] = strconv.Itoa(MaxReportedTests)
	output := ""
	if nativeScratch == "" {
		output = filepath.Join(directory, "playwright-output")
		job.Command = append(job.Command, "--output="+output)
	}
	job.Env["PLAYWRIGHT_NO_COPY_PROMPT"] = "1"
	return path, output, nil
}

func (run *isolationRun) record(path string, limit int, receipt Receipt) {
	if !receipt.Validated || !receipt.Executed || receipt.ReceiptPath == "" ||
		(receipt.Status != StatusPassed && receipt.Status != StatusFailed && receipt.Status != StatusPartial) {
		return
	}
	raw, truncated := readEvidence(path, limit)
	var rows []isolationRow
	if truncated || json.Unmarshal(raw, &rows) != nil || len(rows) == 0 || len(rows) > MaxReportedTests {
		return
	}
	counts, ids, orders := map[string]int{}, map[string]string{}, map[int]bool{}
	for _, row := range rows {
		switch row.Status {
		case "expected", "unexpected", "skipped", "flaky":
		default:
			return
		}
		if !failureTestID.MatchString(row.TestID) || !failureTestID.MatchString(row.FileID) ||
			(row.ProjectID != "" && !failureTestID.MatchString(row.ProjectID)) ||
			row.Line <= 0 || row.Order < 0 || row.Order > len(rows) || ids[row.TestID] != "" ||
			(row.Status != "skipped" && row.Order == 0) ||
			(row.Order > 0 && orders[row.Order]) {
			return
		}
		orders[row.Order] = true
		ids[row.TestID] = row.outcome()
		counts[row.Status]++
	}
	if counts["expected"]+counts["unexpected"]+counts["flaky"] != receipt.ExecutedTests ||
		counts["skipped"] != receipt.SkippedTests || counts["unexpected"] != receipt.FailureCount ||
		counts["flaky"] != receipt.FlakyTests || receipt.TestsTruncated {
		return
	}
	if receipt.Adapter == "playwright-sdk" {
		if len(receipt.Tests) != len(rows) {
			return
		}
		for _, test := range receipt.Tests {
			got := ids[test.TestID]
			if got != test.Status && !(got == "unfinished" && test.Status == TestSkipped) {
				return
			}
		}
	}
	run.mu.Lock()
	defer run.mu.Unlock()
	run.rows[receipt.JobID] = rows
}

func (row isolationRow) outcome() string {
	if row.Unfinished {
		return "unfinished"
	}
	switch row.Status {
	case "expected":
		return TestPassed
	case "unexpected":
		return TestFailed
	default:
		return row.Status
	}
}

type isolationGroup struct {
	grouped    Job
	base       []string
	filters    []string
	specs      []*isolationSpecJob
	specByPath map[string]*isolationSpecJob
}

type isolationSpecJob struct {
	job     Job
	fileID  string
	filters []string
}

func isolationGroups(plan Plan) ([]*isolationGroup, error) {
	var groups []*isolationGroup
	for _, job := range plan.Jobs {
		if (job.Adapter != "playwright" && job.Adapter != "playwright-sdk") || len(job.DependsOn) != 0 {
			return nil, errors.New("isolation check requires independent Playwright jobs")
		}
		var base []string
		filter := ""
		for i, arg := range job.Command {
			switch {
			case i > 0 && job.Command[i-1] == "test" && strings.HasPrefix(arg, "/^") && filter == "":
				filter = arg
			case strings.HasPrefix(arg, "--output="):
				// Every attempt uses private output.
			default:
				base = append(base, arg)
			}
		}
		if filter == "" {
			return nil, errors.New("isolation check could not resolve a planned file filter")
		}
		index := slices.IndexFunc(groups, func(group *isolationGroup) bool {
			first := group.grouped
			return first.Adapter == job.Adapter && first.Target == job.Target && first.WorkDir == job.WorkDir &&
				maps.Equal(first.Env, job.Env) && slices.Equal(group.base, base)
		})
		var group *isolationGroup
		if index < 0 {
			group = &isolationGroup{grouped: job, base: base, specByPath: make(map[string]*isolationSpecJob)}
			groups = append(groups, group)
		} else {
			group = groups[index]
		}
		spec := group.specByPath[job.Spec]
		if spec == nil {
			spec = &isolationSpecJob{job: job}
			if path, err := filepath.EvalSymlinks(job.Spec); err == nil {
				if runtime.GOOS == "windows" {
					path = strings.ToLower(path)
				}
				spec.fileID = fmt.Sprintf("%x", sha256.Sum256([]byte(path)))
			}
			group.specByPath[job.Spec] = spec
			group.specs = append(group.specs, spec)
		}
		if !slices.Contains(spec.filters, filter) {
			spec.filters = append(spec.filters, filter)
			group.filters = append(group.filters, filter)
		}
	}
	return groups, nil
}

func isolationCommand(base, filters []string, serial bool) []string {
	// Directly after "test": a variadic option such as --project could take a
	// trailing file filter as its own value.
	at := slices.Index(base, "test") + 1
	cmd := slices.Concat(base[:at], filters, base[at:])
	if serial {
		// Headed mode can already have supplied --workers=1.
		cmd = slices.DeleteFunc(cmd, func(arg string) bool { return strings.HasPrefix(arg, "--workers=") })
		cmd = append(cmd, "--workers=1")
	}
	return cmd
}

func receiptForIsolation(run RunSummary, jobID string) (Receipt, *IsolationAttempt) {
	for _, receipt := range run.Receipts {
		if receipt.JobID == jobID && receipt.ReceiptPath != "" {
			return receipt, &IsolationAttempt{
				RunID: receipt.RunID, JobID: jobID, AttemptID: receipt.AttemptID,
				Status: receipt.Status, ReceiptPath: receipt.ReceiptPath,
			}
		}
	}
	return Receipt{}, nil
}

// ExecuteIsolation runs compatible groups first and then one fresh run per
// spec under the same deadline. The caller supplies the same lifecycle
// options used by a regular run.
func ExecuteIsolation(ctx context.Context, plan Plan, deadline time.Duration, options func(Plan) ExecuteOptions) (RunSummary, IsolationReport, error) {
	groups, err := isolationGroups(plan)
	report := IsolationReport{Version: 1, GroupedRun: plan.RunID, Comparisons: []IsolationSpec{}, Skipped: plan.Skipped}
	if err != nil {
		return RunSummary{}, report, SetupError{err}
	}
	if deadline > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, deadline)
		defer cancel()
	}
	execute := func(member Plan, evidence *isolationRun) (RunSummary, error) {
		opts := options(member)
		opts.isolation = evidence
		return Execute(ctx, member, opts)
	}
	grouped := plan
	grouped.Jobs = make([]Job, 0, len(groups))
	for _, group := range groups {
		job := group.grouped
		job.Command = isolationCommand(group.base, group.filters, nativeIsolationTarget(job.Target))
		grouped.Jobs = append(grouped.Jobs, job)
	}
	groupEvidence := &isolationRun{rows: make(map[string][]isolationRow)}
	baseline, groupedErr := execute(grouped, groupEvidence)
	var setup SetupError
	if errors.As(groupedErr, &setup) {
		return baseline, report, groupedErr
	}
	interrupted := groupedErr
	for _, group := range groups {
		groupReceipt, groupedAttempt := receiptForIsolation(baseline, group.grouped.ID)
		groupedRows := groupEvidence.rows[group.grouped.ID]
		for _, spec := range group.specs {
			comparison := IsolationSpec{Spec: spec.job.Spec, Target: spec.job.Target, Grouped: groupedAttempt, Status: "skipped"}
			switch {
			case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(interrupted, context.DeadlineExceeded):
				comparison.Reason = "shared deadline exhausted"
			case ctx.Err() != nil, errors.Is(interrupted, context.Canceled):
				comparison.Reason = "isolation check canceled"
			case groupedErr != nil:
				comparison.Reason = "grouped run could not finish"
			default:
				comparison.Reason = nativeSoloBlocker(groupReceipt)
				// Without a receipt the requested target still matters.
				if comparison.Reason == "" && nativeIsolationTarget(spec.job.Target) && groupedAttempt == nil {
					comparison.Reason = "native grouped receipt unavailable"
				}
				if comparison.Reason == "" {
					comparison.Reason = isolationSpecBlocker(spec.fileID, groupedRows)
				}
			}
			if comparison.Reason == "" {
				job := spec.job
				job.Command = slices.DeleteFunc(isolationCommand(group.base, spec.filters, true), func(arg string) bool {
					return strings.HasPrefix(arg, "--retries=")
				})
				job.Command = append(job.Command, "--retries=0")
				solo := Plan{RunID: newRunID(), Version: plan.Version, CreatedAt: time.Now().UTC(),
					Jobs: []Job{job}, Limits: plan.Limits}
				solo.Limits.MaxParallel = 1
				solo.Limits.MaxAttempts = 1
				soloEvidence := &isolationRun{rows: make(map[string][]isolationRow)}
				result, err := execute(solo, soloEvidence)
				soloReceipt, attempt := receiptForIsolation(result, job.ID)
				comparison.Solo = attempt
				comparison.Status = "incomplete"
				switch {
				case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
					interrupted = err
					comparison.Status, comparison.Reason = "incomplete", "solo run interrupted"
				case err != nil:
					comparison.Status, comparison.Reason = "incomplete", "solo run could not finish"
				}
				comparison.compare(spec.fileID, groupReceipt, soloReceipt, groupedRows, soloEvidence.rows[job.ID])
			} else {
				comparison.compare(spec.fileID, groupReceipt, Receipt{}, groupedRows, nil)
			}
			report.Comparisons = append(report.Comparisons, comparison)
		}
	}
	return baseline, report, groupedErr
}

func SaveIsolationReport(directory string, report IsolationReport) error {
	if err := validateRunID(report.GroupedRun); err != nil {
		return err
	}
	if directory == "" {
		directory = defaultReceiptDir
	}
	return writeJSONAtomic(filepath.Join(directory, report.GroupedRun), "isolation.json", report)
}

func isolationSpecBlocker(fileID string, groupedRows []isolationRow) string {
	switch {
	case fileID == "":
		return "spec identity unavailable"
	case len(groupedRows) == 0:
		return "validated grouped test observations unavailable"
	}
	found := false
	for _, row := range groupedRows {
		if row.FileID == fileID {
			if row.HasProjectSetup {
				return "Playwright project dependencies or teardown prevent a one-spec run"
			}
			found = true
		}
	}
	if !found {
		return "no selected tests observed in the grouped run for this spec"
	}
	return ""
}

func (spec *IsolationSpec) compare(fileID string, grouped, solo Receipt, groupedRows, soloRows []isolationRow) {
	if spec.Reason == "" {
		switch {
		case len(soloRows) == 0:
			spec.Reason = "validated solo test observations unavailable"
		case slices.ContainsFunc(soloRows, func(row isolationRow) bool { return row.FileID != fileID || row.HasProjectSetup }):
			spec.Reason = "solo receipt includes tests or project setup outside the selected spec"
		}
	}
	groupedTests, soloTests := map[string]isolationRow{}, map[string]isolationRow{}
	var ids []string
	for _, row := range groupedRows {
		if row.FileID == fileID {
			groupedTests[row.TestID] = row
			ids = append(ids, row.TestID)
		}
	}
	for _, row := range soloRows {
		if row.FileID == fileID {
			soloTests[row.TestID] = row
			if _, found := groupedTests[row.TestID]; !found {
				ids = append(ids, row.TestID)
			}
		}
	}
	if len(ids) == 0 {
		if spec.Reason == "" {
			spec.Reason = "no selected tests observed in this spec"
		}
		return
	}
	if spec.Reason == "" {
		spec.Status = "compared"
	}
	for _, id := range ids {
		groupTest, foundGrouped := groupedTests[id]
		soloTest, foundSolo := soloTests[id]
		row := IsolationTest{TestID: id, Line: max(groupTest.Line, soloTest.Line), ProjectID: groupTest.ProjectID,
			Grouped: groupTest.outcome(), Solo: soloTest.outcome(), GroupedOrder: groupTest.Order, SoloOrder: soloTest.Order,
			GroupedRetried: groupTest.Retried}
		if !foundGrouped {
			row.Grouped, row.ProjectID = "unavailable", soloTest.ProjectID
		}
		if !foundSolo {
			row.Solo = "unavailable"
		}
		if spec.Status == "skipped" {
			row.Status, row.Reason, row.Solo = "skipped", spec.Reason, "not_run"
			spec.Tests = append(spec.Tests, row)
			continue
		}
		switch {
		case spec.Reason != "":
			row.Status, row.Reason = "incomplete", spec.Reason
		case !foundGrouped || !foundSolo:
			row.Status, row.Reason = "incomplete", "test identity missing from one run"
		case groupTest.Line != soloTest.Line || groupTest.ProjectID != soloTest.ProjectID:
			row.Status, row.Reason = "incomplete", "test source location or project changed between runs"
		case soloTest.Retried:
			row.Status, row.Reason = "incomplete", "Playwright retried the solo test despite the CLI retry override"
		case groupTest.Unfinished || soloTest.Unfinished:
			row.Status, row.Reason = "incomplete", "test did not reach a terminal outcome in both runs"
		case !compatibleIsolationState(grouped, solo, id):
			row.Status, row.Reason = "incomplete", "compatible native setup and runtime could not be established"
		case row.Grouped != row.Solo:
			row.Status = "co-location-dependent"
		default:
			row.Status = "same"
		}
		if row.Status == "incomplete" {
			spec.Status = "incomplete"
		}
		spec.Tests = append(spec.Tests, row)
	}
}

func nativeIsolationTarget(target string) bool {
	return strings.HasPrefix(target, "android:") || strings.HasPrefix(target, "ios:")
}

func nativeSoloBlocker(receipt Receipt) string {
	switch {
	case strings.HasPrefix(receipt.Target, "android:"):
		if slices.ContainsFunc(receipt.AndroidRuntimes, func(runtime AndroidRuntime) bool { return runtime.Device == "apksim" }) {
			return "Android comparison skipped: the apksim simulator is not qualified for solo runs"
		}
		if slices.ContainsFunc(receipt.AndroidRuntimes, func(runtime AndroidRuntime) bool { return runtime.Emulator == "" }) {
			return "physical Android comparison skipped: compatible initial app state cannot be established"
		}
		return "Android comparison skipped: this SDK invocation cannot guarantee an owned emulator for the solo run"
	case strings.HasPrefix(receipt.Target, "ios:"):
		if len(receipt.IOSRuntimes) == 0 || !cleanIsolationTarget(receipt) {
			return "owned iOS Simulator runtime or cleanup could not be confirmed"
		}
	}
	return ""
}

func cleanIsolationTarget(receipt Receipt) bool {
	return !slices.ContainsFunc(receipt.TargetCleanup, func(cleanup TargetCleanup) bool {
		return cleanup.Outcome != "removed" && cleanup.Outcome != "absent"
	})
}

func compatibleIsolationState(grouped, solo Receipt, testID string) bool {
	if !strings.HasPrefix(grouped.Target, "ios:") {
		return true
	}
	for _, receipt := range []Receipt{grouped, solo} {
		if !cleanIsolationTarget(receipt) || slices.ContainsFunc(receipt.TargetSetup, func(setup TargetSetup) bool {
			return setup.TestID == testID
		}) {
			return false
		}
	}
	i := slices.IndexFunc(grouped.IOSRuntimes, func(runtime IOSRuntime) bool { return runtime.TestID == testID })
	j := slices.IndexFunc(solo.IOSRuntimes, func(runtime IOSRuntime) bool { return runtime.TestID == testID })
	if i < 0 || j < 0 {
		return false
	}
	before, after := grouped.IOSRuntimes[i], solo.IOSRuntimes[j]
	before.Worker, after.Worker = "", ""
	return before == after
}
