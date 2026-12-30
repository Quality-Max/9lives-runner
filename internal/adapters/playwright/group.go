package playwright

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// GroupLocation names the config file a job runs with: the one on its command
// line, or the one Playwright finds in the directory it starts in. Without
// either it is that directory.
func (Adapter) GroupLocation(job runner.Job) string {
	for _, argument := range job.Command {
		if path, ok := strings.CutPrefix(argument, "--config="); ok {
			return path
		}
	}
	for _, extension := range []string{"ts", "js", "mts", "mjs", "cts", "cjs"} {
		path := filepath.Join(job.WorkDir, "playwright.config."+extension)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path
		}
	}
	return job.WorkDir
}

// ValidateGroup validates the report of one invocation that ran several
// specs. The whole report is held to the same rules as a single spec's, and
// so is each requested spec's part of it: a spec whose own job would not have
// passed does not pass here.
func (Adapter) ValidateGroup(raw []byte, job runner.Job) (runner.Validation, error) {
	outcomes := make([]runner.SpecOutcome, len(job.Specs))
	position := map[string]int{}
	for index, spec := range job.Specs {
		outcomes[index].Spec = spec.Spec
		position[spec.Spec] = index
	}
	var parsed report
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return runner.Validation{Specs: outcomes}, fmt.Errorf("invalid Playwright JSON report: %w", err)
	}
	index := runner.NewSpecIndex(job.Specs)
	parts := make([][]suite, len(outcomes))
	for _, file := range parsed.Suites {
		path := parsed.sourceFile(file.File)
		spec, requested := index.Lookup(path)
		if !requested {
			spec = path
		}
		at, seen := position[spec]
		if !seen {
			at = len(outcomes)
			position[spec] = at
			outcomes = append(outcomes, runner.SpecOutcome{Spec: spec, Unrequested: true})
			parts = append(parts, nil)
		}
		parts[at] = append(parts[at], file)
	}
	whole, err := validateReport(parsed)
	if err == nil {
		err = matchesStats(parsed, whole)
	}
	if err != nil {
		for at := range outcomes[:len(job.Specs)] {
			outcomes[at].Reason = parsed.loadError(outcomes[at].Spec)
			if outcomes[at].Reason == "" && len(parts[at]) > 0 {
				if _, own := validateReport(report{Stats: parsed.Stats, Suites: parts[at]}); own != nil {
					outcomes[at].Reason = own.Error()
				}
			}
		}
		return runner.Validation{Specs: outcomes[:len(job.Specs)]}, err
	}
	outside := parsed.outsideError()
	tests := make([]runner.TestOutcome, 0, len(whole.Tests))
	for at := range outcomes {
		outcome := &outcomes[at]
		if len(parts[at]) == 0 {
			switch {
			case outside != "":
				outcome.Status, outcome.Reason = runner.StatusError, "no test is reported for this spec; "+outside
			default:
				outcome.Status, outcome.Reason = runner.StatusError, fmt.Sprintf("Playwright found no tests in this spec%s", configSummary(parsed))
				if job.Changed && !job.TestFiltered {
					outcome.Status = runner.StatusNotSelected
				}
			}
			continue
		}
		// The whole report validated, so the only error left for a part is
		// that none of its tests ran; its counts are still complete.
		own, _ := validateReport(report{Stats: parsed.Stats, Suites: parts[at]})
		outcome.ExecutedTests, outcome.SkippedTests, outcome.FailureCount = own.ExecutedTests, own.SkippedTests, own.FailureCount
		outcome.PartialTests, outcome.FlakyTests = own.PartialTests, own.FlakyTests
		for _, test := range own.Tests {
			test.Spec = outcome.Spec
			tests = append(tests, test)
		}
		var lines []int
		if !outcome.Unrequested {
			lines = job.Specs[at].Lines
		}
		outcome.Status, outcome.Reason = groupedStatus(*outcome, parts[at], lines, outside)
	}
	whole.Tests, whole.Specs = tests, outcomes
	return whole, nil
}

// groupedStatus is the status of a spec with reported tests, and why.
func groupedStatus(outcome runner.SpecOutcome, files []suite, lines []int, outside string) (runner.ReceiptStatus, string) {
	for _, line := range lines {
		if !declaredAt(files, line) {
			return runner.StatusError, fmt.Sprintf("no test was found at the requested line %d", line)
		}
	}
	notRun := ""
	if count := notStarted(files); count > 0 {
		notRun = fmt.Sprintf("%d selected test(s) did not run", count)
	}
	switch {
	case outcome.FailureCount > 0:
		return runner.StatusFailed, notRun
	case outcome.Unrequested && outcome.ExecutedTests == 0:
		return runner.StatusNotSelected, "no test ran in this file, which was not requested"
	case notRun != "":
		return runner.StatusError, notRun
	case outcome.ExecutedTests == 0:
		return runner.StatusError, "no test ran: every selected test was skipped"
	case outside != "":
		return runner.StatusError, outside
	case outcome.PartialTests > 0:
		return runner.StatusPartial, ""
	}
	return runner.StatusPassed, ""
}

// notStarted counts tests reported as skipped that no skip explains, such as
// those left when Playwright stopped at maxFailures. Playwright expects a
// test to be skipped when its author skipped it, also while it ran.
func notStarted(suites []suite) int {
	count := 0
	for _, current := range suites {
		for _, spec := range current.Specs {
			for _, test := range spec.Tests {
				if test.Status == "skipped" && test.ExpectedStatus != "" && test.ExpectedStatus != "skipped" {
					count++
				}
			}
		}
		count += notStarted(current.Suites)
	}
	return count
}

// declaredAt reports whether a file holds a reported test or describe block
// at the line, which is what Playwright's file:line filter selects.
func declaredAt(files []suite, line int) bool {
	var within func(suite, string) bool
	within = func(current suite, file string) bool {
		if current.Line == line && current.File == file {
			return true
		}
		for _, spec := range current.Specs {
			if spec.Line == line && spec.File == file {
				return true
			}
		}
		for _, child := range current.Suites {
			if within(child, file) {
				return true
			}
		}
		return false
	}
	for _, file := range files {
		if within(file, file.File) {
			return true
		}
	}
	return false
}

// matchesStats checks Playwright's own totals against the reported tests. A
// spec that is absent from a report is only believable when nothing is lost.
func matchesStats(parsed report, validation runner.Validation) error {
	stats := parsed.Stats
	if stats.Expected == nil || stats.Unexpected == nil || stats.Skipped == nil || stats.Flaky == nil ||
		*stats.Unexpected != validation.FailureCount || *stats.Flaky != validation.FlakyTests || *stats.Skipped != validation.SkippedTests ||
		*stats.Expected != validation.ExecutedTests-validation.FailureCount-validation.FlakyTests {
		return fmt.Errorf("Playwright report totals are missing or disagree with its tests")
	}
	return nil
}

// sourceFile resolves a reported file, which is relative to the root
// directory of the report's configuration.
func (parsed report) sourceFile(file string) string {
	path := filepath.FromSlash(file)
	if parsed.Config == nil || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(parsed.Config.RootDir, path)
}

// outsideError describes the first error reported outside any test, such as a
// failed globalTeardown. That Playwright stopped at maxFailures is not one:
// the tests it did not start say so themselves.
func (parsed report) outsideError() string {
	for _, reported := range parsed.Errors {
		line := loadErrorLine(reported.Message)
		if line == "" || strings.HasPrefix(line, "Testing stopped early after ") {
			continue
		}
		return "Playwright reported an error outside any test: " + line
	}
	return ""
}

// loadError is the reported error that names the spec, as its location or in
// its message, when the spec failed to load.
func (parsed report) loadError(spec string) string {
	resolved, err := filepath.EvalSymlinks(spec)
	if err != nil {
		resolved = spec
	}
	for _, reported := range parsed.Errors {
		location := ""
		if reported.Location != nil {
			location = reported.Location.File
		}
		for _, path := range []string{spec, resolved} {
			if location == path || strings.Contains(reported.Message, path) {
				return "the spec failed to load: " + loadErrorLine(reported.Message)
			}
		}
	}
	return ""
}
