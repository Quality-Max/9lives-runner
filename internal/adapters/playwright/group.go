package playwright

import (
	"encoding/json"
	"errors"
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
	duplicate := uniqueTests(parsed)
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
		if len(parts[at]) > 0 {
			duplicate = errDuplicateEvidence // Playwright reports a file once
		}
		parts[at] = append(parts[at], file)
	}
	whole, err := validateReport(parsed)
	if err == nil {
		err = duplicate
	}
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
			if test.NotRun {
				outcome.NotRunTests++
			}
			tests = append(tests, test)
		}
		var lines []int
		if !outcome.Unrequested {
			lines = job.Specs[at].Lines
		}
		groupedStatus(outcome, parts[at], lines, outside)
	}
	whole.Tests, whole.Specs = tests, outcomes
	return whole, nil
}

// groupedStatus settles a spec with reported tests: its status, whether a
// requested test is left without an outcome, and why. A proven failure stays
// a failure, but does not stand for the tests that did not run beside it.
func groupedStatus(outcome *runner.SpecOutcome, files []suite, lines []int, outside string) {
	var missing []string
	for _, line := range lines {
		if !declaredAt(files, line) {
			missing = append(missing, fmt.Sprintf("no test was found at the requested line %d", line))
			break
		}
	}
	if outcome.NotRunTests > 0 {
		missing = append(missing, fmt.Sprintf("%d selected test(s) did not run or finish", outcome.NotRunTests))
	}
	outcome.Incomplete, outcome.Reason = len(missing) > 0, strings.Join(missing, "; ")
	switch {
	case outcome.FailureCount > 0:
		outcome.Status = runner.StatusFailed
	case outcome.Unrequested && outcome.ExecutedTests == 0:
		outcome.Status, outcome.Reason = runner.StatusNotSelected, "no test ran in this file, which was not requested"
	case outcome.Incomplete:
		outcome.Status = runner.StatusError
	case outcome.ExecutedTests == 0:
		outcome.Status, outcome.Reason = runner.StatusError, "no test ran: every selected test was skipped"
	case outside != "":
		outcome.Status, outcome.Reason = runner.StatusError, outside
	case outcome.PartialTests > 0:
		outcome.Status = runner.StatusPartial
	default:
		outcome.Status = runner.StatusPassed
	}
}

// uniqueTests refuses a report that lists one test twice, which its totals
// cannot show when they count the copy too. Playwright merges a file's suites
// over projects and repetitions, so within a report a test ID names one
// entry, and an entry holds at most repeatEach tests of each project. Title
// and location are no identity: tests generated in a loop, in describe blocks
// of one title, can share both between entries. The reporter gives every
// entry an ID, so one without it cannot be told from a copy and is refused.
func uniqueTests(parsed report) error {
	repeats := map[string]int{}
	if parsed.Config != nil {
		for _, project := range parsed.Config.Projects {
			repeats[project.ID+"\x00"+project.Name] = project.RepeatEach
		}
	}
	seen := map[string]bool{}
	var walk func([]suite) error
	walk = func(suites []suite) error {
		for _, current := range suites {
			for _, spec := range current.Specs {
				if strings.TrimSpace(spec.ID) == "" {
					return errors.New("Playwright report lists a test without an ID")
				}
				if seen[spec.ID] {
					return errDuplicateEvidence
				}
				seen[spec.ID] = true
				counts := map[string]int{}
				for _, test := range spec.Tests {
					project := test.ProjectID + "\x00" + test.ProjectName
					if counts[project]++; counts[project] > max(repeats[project], 1) {
						return errDuplicateEvidence
					}
				}
			}
			if err := walk(current.Suites); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(parsed.Suites)
}

var errDuplicateEvidence = errors.New("Playwright report lists the same test more than once")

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
