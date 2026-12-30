package runner

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// GroupConfig plans one job per Playwright configuration in place of one job
// per spec file (`9l run --group config`).
const GroupConfig = "config"

// PlannedSpec is one spec file a grouped job was asked to run. Lines lists
// the requested test lines, none for the whole file.
type PlannedSpec struct {
	Spec  string `json:"spec"`
	Input string `json:"input"`
	Lines []int  `json:"lines,omitempty"`
}

// SpecOutcome is what one spec file of a grouped attempt established. Every
// requested spec has exactly one, whatever happened to the attempt.
type SpecOutcome struct {
	Spec string `json:"spec"`
	// Status is what a job of its own would have reported for the spec:
	// passed, failed, partial, not_selected, or error when the evidence does
	// not account for it. An attempt without validated evidence gives each
	// spec its own status: error, timed_out, canceled or not_selected.
	Status ReceiptStatus `json:"status"`
	// Unrequested marks a file Playwright ran beside the requested specs,
	// such as the setup file of a project dependency.
	Unrequested   bool `json:"unrequested,omitempty"`
	ExecutedTests int  `json:"executedTests"`
	SkippedTests  int  `json:"skippedTests"`
	FailureCount  int  `json:"failureCount"`
	PartialTests  int  `json:"partialTests,omitempty"`
	FlakyTests    int  `json:"flakyTests,omitempty"`
	// NotRunTests counts the skipped tests that no skip explains; see
	// TestOutcome.NotRun.
	NotRunTests int `json:"notRunTests,omitempty"`
	// Incomplete says that a requested test has no outcome. A failed spec can
	// be incomplete too: its failures are proven and the rest is not.
	Incomplete bool   `json:"incomplete,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// GroupAdapter adapters can run several specs of one configuration in one
// invocation and attribute the evidence to each of them.
type GroupAdapter interface {
	// GroupLocation names the configuration a planned job runs with: its
	// file, or the project directory when it has none.
	GroupLocation(job Job) string
	// ValidateGroup validates the report as a whole and lists an outcome for
	// every planned spec. With an error, the outcomes carry at most a reason
	// each and no status.
	ValidateGroup(report []byte, job Job) (Validation, error)
}

// groupByConfig replaces the plan's per-spec jobs with one job per
// configuration. lines holds the requested line of each job, 0 for none.
func groupByConfig(plan *Plan, lines []int, opts PlanOptions) error {
	requested, whole := map[string]*PlannedSpec{}, map[string]bool{}
	for index, job := range plan.Jobs {
		if _, ok := adapterNamed(opts.Adapters, job.Adapter).(GroupAdapter); !ok {
			return errors.New("this adapter cannot group specs by config")
		}
		spec := requested[job.Spec]
		if spec == nil {
			spec = &PlannedSpec{Spec: job.Spec, Input: job.Input}
			requested[job.Spec] = spec
		}
		if lines[index] == 0 {
			whole[job.Spec] = true
		} else {
			spec.Lines = append(spec.Lines, lines[index])
		}
	}
	groups, err := isolationGroups(*plan)
	if err != nil {
		return fmt.Errorf("specs could not be grouped by config: %w", err)
	}
	bound := opts.Timeout
	if opts.Deadline > 0 && (bound <= 0 || opts.Deadline < bound) {
		bound = opts.Deadline
	}
	jobs := []Job{}
	for _, group := range groups {
		if opts.MaxJobs > 0 && len(jobs) >= opts.MaxJobs {
			for _, spec := range group.specs {
				plan.Skipped = append(plan.Skipped, Skipped{Input: spec.job.Spec, Reason: "run-wide job budget exhausted; with --group config each config is one job"})
			}
			continue
		}
		job := group.grouped
		job.ID = fmt.Sprintf("job-%03d", len(jobs)+1)
		job.Spec = adapterNamed(opts.Adapters, job.Adapter).(GroupAdapter).GroupLocation(job)
		job.Group, job.TimeoutMS = GroupConfig, bound.Milliseconds()
		var filters []string
		for _, spec := range group.specs {
			planned := *requested[spec.job.Spec]
			for _, filter := range spec.filters {
				// A request for the whole file covers its line requests.
				if !whole[planned.Spec] || strings.HasSuffix(filter, "/") {
					filters = append(filters, filter)
				}
			}
			if whole[planned.Spec] {
				planned.Lines = nil
			}
			if planned.Input != job.Input {
				job.Input = job.Spec
			}
			job.TestFiltered = job.TestFiltered || len(planned.Lines) > 0
			job.Specs = append(job.Specs, planned)
		}
		job.Command = isolationCommand(group.base, filters, false)
		jobs = append(jobs, job)
	}
	plan.Jobs = jobs
	return nil
}

// SpecIndex finds the planned spec a reported file is. Playwright may report
// a file through the resolved spelling of its directory.
type SpecIndex map[string]string

func NewSpecIndex(specs []PlannedSpec) SpecIndex {
	index := SpecIndex{}
	for _, key := range []func(string) string{directoryKey, fileKey} {
		for _, spec := range specs {
			if at := key(spec.Spec); index[at] == "" {
				index[at] = spec.Spec
			}
		}
	}
	return index
}

func (index SpecIndex) Lookup(file string) (string, bool) {
	for _, key := range []func(string) string{directoryKey, fileKey} {
		if spec := index[key(file)]; spec != "" {
			return spec, true
		}
	}
	return "", false
}

func directoryKey(path string) string {
	if directory, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		path = filepath.Join(directory, filepath.Base(path))
	}
	return pathKey(path)
}

func fileKey(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	return pathKey(path)
}

func pathKey(path string) string {
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return path
}

// plannedOutcomes lists every spec of a grouped job without a status, and
// nothing for any other job. closeSpecs gives the open ones a status.
func plannedOutcomes(job Job) []SpecOutcome {
	var specs []SpecOutcome
	for _, spec := range job.Specs {
		specs = append(specs, SpecOutcome{Spec: spec.Spec})
	}
	return specs
}

// closeSpecs gives a spec the attempt established nothing about the
// attempt's own terminal status, never a passing or failing one.
func closeSpecs(receipt Receipt) []SpecOutcome {
	specs := slices.Clone(receipt.Specs)
	for index := range specs {
		if specs[index].Status != "" {
			continue
		}
		switch receipt.Status {
		case StatusTimedOut, StatusCanceled, StatusNotSelected:
			specs[index].Status = receipt.Status
		default:
			specs[index].Status = StatusError
		}
	}
	return specs
}

// withoutOutcomes keeps the reasons and drops what a report that did not
// validate said about each spec, which closeSpecs then closes.
func withoutOutcomes(specs []SpecOutcome) []SpecOutcome {
	var open []SpecOutcome
	for _, spec := range specs {
		if !spec.Unrequested {
			open = append(open, SpecOutcome{Spec: spec.Spec, Reason: spec.Reason})
		}
	}
	return open
}

// withdrawPasses takes back the passes of an attempt that ended in an error
// no spec accounts for, as each spec's own job would have ended in it.
func withdrawPasses(specs []SpecOutcome, reason string) []SpecOutcome {
	specs = slices.Clone(specs)
	for index := range specs {
		if specs[index].Status == StatusPassed || specs[index].Status == StatusPartial {
			specs[index].Status, specs[index].Reason = StatusError, reason
		}
	}
	return specs
}

// UnaccountedSpecs counts the requested specs of a grouped receipt without a
// complete outcome. Such a receipt cannot pass or establish a failed run.
func (receipt Receipt) UnaccountedSpecs() int {
	count := 0
	for _, spec := range receipt.Specs {
		if spec.Unrequested {
			continue
		}
		complete := !spec.Incomplete && spec.NotRunTests == 0
		switch spec.Status {
		case StatusPassed, StatusFailed, StatusPartial, StatusNotSelected:
		default:
			complete = false
		}
		if !complete {
			count++
		}
	}
	return count
}

// settleSpecs holds a grouped attempt with validated evidence to its specs:
// one the evidence does not account for keeps the attempt from passing.
func settleSpecs(receipt *Receipt) {
	if len(receipt.Specs) == 0 {
		return
	}
	if receipt.Status == StatusError {
		receipt.Specs = withdrawPasses(receipt.Specs, receipt.Error)
		return
	}
	if missing := receipt.UnaccountedSpecs(); missing > 0 {
		requested := 0
		for _, spec := range receipt.Specs {
			if !spec.Unrequested {
				requested++
			}
		}
		if receipt.Status == StatusPassed {
			receipt.Status = StatusError
		}
		receipt.Error = joinError(receipt.Error, fmt.Sprintf("%d of %d requested specs have no complete outcome", missing, requested))
	}
}

// consistent reports whether a spec's status is one its own counts allow.
func (spec SpecOutcome) consistent() bool {
	if spec.Spec == "" || spec.ExecutedTests < 0 || spec.FailureCount < 0 || spec.PartialTests < 0 || spec.FlakyTests < 0 || spec.NotRunTests < 0 ||
		spec.NotRunTests > spec.SkippedTests || spec.FailureCount > spec.ExecutedTests ||
		spec.PartialTests > spec.ExecutedTests-spec.FailureCount || spec.FlakyTests > spec.ExecutedTests-spec.FailureCount {
		return false
	}
	complete := !spec.Incomplete && spec.NotRunTests == 0
	switch spec.Status {
	case StatusPassed:
		return complete && spec.ExecutedTests > 0 && spec.FailureCount == 0 && spec.PartialTests == 0
	case StatusPartial:
		return complete && spec.PartialTests > 0 && spec.FailureCount == 0
	case StatusFailed:
		return spec.FailureCount > 0
	case StatusNotSelected:
		return spec.ExecutedTests == 0 && (spec.Unrequested || (complete && spec.SkippedTests == 0))
	case StatusError:
		return spec.FailureCount == 0
	}
	return false
}

// specsAllowPass reports whether the specs of a saved receipt support its
// passing or not_selected status: exactly the planned ones, each with a
// status its counts and tests allow, adding up to the attempt. A receipt of
// any other job has none.
func (receipt Receipt) specsAllowPass(job Job) bool {
	if len(job.Specs) == 0 {
		return len(receipt.Specs) == 0
	}
	if validateSpecOutcomes(job, Validation{ExecutedTests: receipt.ExecutedTests, SkippedTests: receipt.SkippedTests, FailureCount: receipt.FailureCount,
		PartialTests: receipt.PartialTests, FlakyTests: receipt.FlakyTests, Specs: receipt.Specs}) != nil {
		return false
	}
	requestedPass := false
	for _, spec := range receipt.Specs {
		switch spec.Status {
		case StatusPassed:
			requestedPass = requestedPass || !spec.Unrequested
		case StatusNotSelected:
			// Only --changed-since leaves a requested spec out.
			if !spec.Unrequested && (!job.Changed || job.TestFiltered) {
				return false
			}
		case StatusError:
			// Tests that did not run in a file nobody requested do not
			// withhold the pass; see UnaccountedSpecs.
			if !spec.Unrequested || spec.NotRunTests == 0 {
				return false
			}
		default:
			return false
		}
	}
	if requestedPass != (receipt.Status == StatusPassed) {
		return false
	}
	if len(receipt.Tests) == 0 {
		return true
	}
	listed := 0
	for _, part := range receipt.PerSpec() {
		spec, notRun := part.Specs[0], 0
		for _, test := range part.Tests {
			if test.NotRun {
				notRun++
			}
		}
		listed += len(part.Tests)
		complete := len(part.Tests) == spec.ExecutedTests+spec.SkippedTests
		if validateTestList(part.Tests, !complete, spec.ExecutedTests, spec.SkippedTests, spec.FailureCount, spec.FlakyTests) != nil ||
			notRun > spec.NotRunTests || (complete && notRun != spec.NotRunTests) || (!complete && !receipt.TestsTruncated) {
			return false
		}
	}
	return listed == len(receipt.Tests) // no test of a file the specs leave out
}

// validateSpecOutcomes checks that the adapter accounted for every planned
// spec exactly once, with a status its counts allow, and that the specs add
// up to the whole report.
func validateSpecOutcomes(job Job, validation Validation) error {
	malformed := errors.New("structured report could not be attributed to the requested specs")
	planned := map[string]bool{}
	for _, spec := range job.Specs {
		planned[spec.Spec] = true
	}
	seen := map[string]bool{}
	var total SpecOutcome
	for _, spec := range validation.Specs {
		if !spec.consistent() || seen[spec.Spec] || spec.Unrequested == planned[spec.Spec] {
			return malformed
		}
		seen[spec.Spec] = true
		delete(planned, spec.Spec)
		total.ExecutedTests += spec.ExecutedTests
		total.SkippedTests += spec.SkippedTests
		total.FailureCount += spec.FailureCount
		total.PartialTests += spec.PartialTests
		total.FlakyTests += spec.FlakyTests
	}
	if len(planned) != 0 || total.ExecutedTests != validation.ExecutedTests || total.SkippedTests != validation.SkippedTests ||
		total.FailureCount != validation.FailureCount || total.PartialTests != validation.PartialTests || total.FlakyTests != validation.FlakyTests {
		return malformed
	}
	return nil
}

// notSelectedSpecs lists the requested specs of a receipt that its run showed
// to be not selected: the job's spec, or each such spec of a grouped job.
func notSelectedSpecs(receipt Receipt) []Skipped {
	if len(receipt.Specs) == 0 {
		if receipt.Status != StatusNotSelected {
			return nil
		}
		return []Skipped{{Input: receipt.Spec, Reason: receipt.Error}}
	}
	var specs []Skipped
	for _, spec := range receipt.Specs {
		if spec.Status == StatusNotSelected && !spec.Unrequested {
			reason := spec.Reason
			if reason == "" {
				reason = receipt.Error
			}
			specs = append(specs, Skipped{Input: spec.Spec, Reason: reason})
		}
	}
	return specs
}

// PerSpec is a grouped receipt as one receipt per spec file, for reports
// that are organized by spec, and any other receipt as it is. The parts are
// views of one attempt, not attempts of their own.
func (receipt Receipt) PerSpec() []Receipt {
	if len(receipt.Specs) == 0 {
		return []Receipt{receipt}
	}
	var parts []Receipt
	for _, spec := range receipt.Specs {
		part := receipt
		part.Spec, part.Status, part.Error, part.Specs = spec.Spec, spec.Status, spec.Reason, []SpecOutcome{spec}
		if part.Error == "" && spec.Status != StatusPassed && spec.Status != StatusFailed {
			part.Error = receipt.Error
		}
		part.ExecutedTests, part.SkippedTests, part.FailureCount = spec.ExecutedTests, spec.SkippedTests, spec.FailureCount
		part.PartialTests, part.FlakyTests = spec.PartialTests, spec.FlakyTests
		// The summary, notes and duration describe the whole attempt. Only why
		// it ended applies to a spec left without an outcome by it.
		part.FailureSummary, part.Annotations, part.AnnotationsTruncated = nil, nil, false
		if spec.Status != StatusPassed && spec.Status != StatusFailed && spec.Status != StatusPartial {
			part.Validated = false
			if receipt.FailureSummary != nil && receipt.Status == spec.Status {
				part.FailureSummary = &FailureSummary{Stop: receipt.FailureSummary.Stop}
			}
		}
		part.Tests, part.Failures, part.DurationMS = nil, nil, 0
		for _, test := range receipt.Tests {
			if test.Spec == spec.Spec {
				part.Tests = append(part.Tests, test)
				part.DurationMS += test.DurationMS
			}
		}
		part.TestsTruncated = len(part.Tests) > 0 && len(part.Tests) < spec.ExecutedTests+spec.SkippedTests
		for _, failure := range receipt.Failures {
			if failure.Spec == spec.Spec {
				part.Failures = append(part.Failures, failure)
			}
		}
		parts = append(parts, part)
	}
	return parts
}

// WithSpecNames is the receipt with every spec path passed through name, so a
// report can show paths without the caller's directories.
func (receipt Receipt) WithSpecNames(name func(string) string) Receipt {
	receipt.Spec = name(receipt.Spec)
	if len(receipt.Specs) == 0 {
		return receipt
	}
	receipt.Specs, receipt.Tests, receipt.Failures = slices.Clone(receipt.Specs), slices.Clone(receipt.Tests), slices.Clone(receipt.Failures)
	for index := range receipt.Specs {
		receipt.Specs[index].Spec = name(receipt.Specs[index].Spec)
	}
	for index := range receipt.Tests {
		receipt.Tests[index].Spec = name(receipt.Tests[index].Spec)
	}
	for index := range receipt.Failures {
		receipt.Failures[index].Spec = name(receipt.Failures[index].Spec)
	}
	return receipt
}

// GroupTimeout is the bound of a grouped job's whole attempt.
func (job Job) GroupTimeout() time.Duration { return time.Duration(job.TimeoutMS) * time.Millisecond }
