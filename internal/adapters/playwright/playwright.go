// Package playwright implements the initial local Playwright runner adapter.
package playwright

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Quality-Max/9lives-runner/internal/healing"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// FailureContext extracts bounded failed-test diagnostic text from Playwright's
// structured reporter output. It deliberately excludes source-code frames: a
// locator timeout may be followed by an unrelated `expect(...)` line in the
// stack, which must not turn a locator failure into an assertion failure.
func FailureContext(raw []byte) string {
	var payload any
	if json.Unmarshal(raw, &payload) != nil {
		return ""
	}
	// Only unexpected tests explain the failure. A test.fail() pin that
	// failed as expected, a skipped test or a flaky one that passed on retry
	// is not the failure, whatever its siblings did; top-level errors, such
	// as a global teardown failure, are not tests and stay. Within a test,
	// only its final completed attempt counts: an earlier timeout that a
	// retry recovered from is not the failure either.
	var values []string
	seen := map[string]bool{}
	var visit func(any)
	visit = func(value any) {
		switch node := value.(type) {
		case map[string]any:
			if results, isTest := node["results"].([]any); isTest {
				if status, ok := node["status"].(string); ok && status != "unexpected" {
					return
				}
				if final, ok := finalCompletedResult(results); ok {
					node = withResults(node, final)
				}
			}
			if message, ok := node["message"].(string); ok && message != "" {
				// Playwright reports each error as result.error and in
				// result.errors; keep one copy, without terminal escapes.
				message = withoutSourceFrames(runner.StripTerminalEscapes(message))
				if reason := missingBrowserMessage(message); reason != "" {
					message = reason
				}
				if !seen[message] {
					seen[message] = true
					values = append(values, message)
				}
			}
			keys := make([]string, 0, len(node))
			for key := range node {
				keys = append(keys, key)
			}
			sort.Strings(keys) // a stable order keeps prompts and reasons reproducible
			for _, key := range keys {
				visit(node[key])
			}
		case []any:
			for _, child := range node {
				visit(child)
			}
		}
	}
	visit(payload)
	// Redact before clipping: a clip through a key/value pair would dodge the
	// redaction patterns.
	context := runner.RedactText(strings.TrimSpace(strings.Join(values, "\n")))
	if len(context) > 3000 {
		// Classify the complete diagnostics before clipping. Otherwise a long
		// locator call log can hide a later assertion or infrastructure failure.
		var summary string
		switch kind := healing.Classify(context, ""); kind {
		case "assertion_failed", "navigation_failed", "flow_changed", "syntax_error":
			summary = "Reported failure: " + strings.ReplaceAll(kind, "_", " ") + "\n"
		}
		// Native healing also rejects these even when a locator is mentioned.
		lower := strings.ToLower(context)
		for _, unsafe := range []string{"network", "syntax", "navigation", "flow changed"} {
			if strings.Contains(lower, unsafe) {
				summary += "Reported failure: " + unsafe + "\n"
			}
		}
		return summary + boundText(context, 3000-len(summary))
	}
	return context
}

// finalCompletedResult is the last attempt that ran to an end (passed,
// failed or timedOut) in a test node's results, when any attempt did.
func finalCompletedResult(results []any) (any, bool) {
	for index := len(results) - 1; index >= 0; index-- {
		result, ok := results[index].(map[string]any)
		if !ok {
			continue
		}
		switch result["status"] {
		case "passed", "failed", "timedOut":
			return result, true
		}
	}
	return nil, false
}

// withResults is a copy of a test node whose results hold only the given
// attempt, so a walk over the node sees one attempt's diagnostics.
func withResults(test map[string]any, result any) map[string]any {
	copied := make(map[string]any, len(test))
	for key, value := range test {
		copied[key] = value
	}
	copied["results"] = []any{result}
	return copied
}

// boundText cuts text at limit bytes on a rune boundary, so bounded evidence
// stays valid UTF-8.
func boundText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

var sourceFrame = regexp.MustCompile(`(?m)^\s*(?:>|\|)?\s*\d+\s*\|`)

func withoutSourceFrames(message string) string {
	if location := sourceFrame.FindStringIndex(message); location != nil {
		return strings.TrimSpace(message[:location[0]])
	}
	return strings.TrimSpace(message)
}

type Adapter struct{}

func New() Adapter           { return Adapter{} }
func (Adapter) Name() string { return "playwright" }

// EvidenceEnv points Playwright's JSON reporter at the runner's private
// per-attempt file. The report on stdout would share it with configuration,
// globalSetup and dependencies, and one stray line invalidates the run.
func (Adapter) EvidenceEnv() string { return "PLAYWRIGHT_JSON_OUTPUT_FILE" }

func (Adapter) Supports(path string) bool {
	lower := strings.ToLower(filepath.Base(path))
	for _, suffix := range []string{".spec.js", ".spec.jsx", ".spec.mjs", ".spec.cjs", ".spec.ts", ".spec.tsx", ".test.js", ".test.jsx", ".test.mjs", ".test.cjs", ".test.ts", ".test.tsx"} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

func (adapter Adapter) Plan(path, input string, index int) (runner.Job, error) {
	project, binary, err := findProject(filepath.Dir(path))
	if err != nil {
		return runner.Job{}, err
	}
	relative, err := filepath.Rel(project, path)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return runner.Job{}, fmt.Errorf("spec is outside its Playwright project")
	}
	command, err := InstalledCommand(binary, "test", TestFileFilter(project, relative), "--reporter=json")
	if err != nil {
		return runner.Job{}, err
	}
	return runner.Job{
		ID: fmt.Sprintf("job-%03d", index), Input: input, Spec: path,
		WorkDir: project, Adapter: adapter.Name(), Command: command, DependsOn: []string{},
	}, nil
}

// IsolateOutput gives a job its own Playwright output directory.
func (Adapter) IsolateOutput(job runner.Job) runner.Job { return IsolateOutput(job) }

// IsolateOutput points the job at test-results/9l-<job id> in its project.
// Playwright clears outputDir when a run starts and keeps unfinished traces
// there, so jobs sharing the project's directory delete each other's files:
// a passing test then fails in teardown and passes on its retry. The
// directory is per job, not per run, so the next run clears it as Playwright
// clears its own. Android and iOS jobs are left alone; the engine gives each
// of their attempts a private directory when it starts.
func IsolateOutput(job runner.Job) runner.Job {
	if strings.HasPrefix(job.Target, "android:") || strings.HasPrefix(job.Target, "ios:") {
		return job
	}
	job.Command = append(append([]string{}, job.Command...), "--output="+filepath.Join(job.WorkDir, "test-results", "9l-"+job.ID))
	return job
}

// SelectLine narrows a job to the test at line with Playwright's own
// `file:line` filter.
func (Adapter) SelectLine(job runner.Job, line int) (runner.Job, error) {
	return SelectLine(job, line)
}

// SelectLine appends :line to the job's file filter argument.
func SelectLine(job runner.Job, line int) (runner.Job, error) {
	relative, err := filepath.Rel(job.WorkDir, job.Spec)
	if err != nil {
		return job, fmt.Errorf("cannot resolve the spec for line selection")
	}
	filter := TestFileFilter(job.WorkDir, relative)
	command := append([]string{}, job.Command...)
	for i, argument := range command {
		if argument == filter {
			command[i] = fmt.Sprintf("%s:%d", filter, line)
			job.Command = command
			return job, nil
		}
	}
	return job, fmt.Errorf("cannot select a line: the planned command has no file filter")
}

func findProject(start string) (string, string, error) {
	for directory := start; ; directory = filepath.Dir(directory) {
		packagePath := filepath.Join(directory, "package.json")
		if data, err := os.ReadFile(packagePath); err == nil {
			var manifest struct {
				Dependencies    map[string]string `json:"dependencies"`
				DevDependencies map[string]string `json:"devDependencies"`
			}
			if json.Unmarshal(data, &manifest) == nil && (manifest.Dependencies["@playwright/test"] != "" || manifest.DevDependencies["@playwright/test"] != "") {
				binary := installedBinary(directory)
				if binary == "" {
					return "", "", fmt.Errorf("Playwright is declared in %s but its local binary is missing; install project dependencies first, then run 9l doctor in that directory", packagePath)
				}
				return directory, binary, nil
			}
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			break
		}
	}
	return "", "", fmt.Errorf("no package.json with @playwright/test found; run 9l doctor in the project directory for the install command")
}

// installedBinary finds node_modules/.bin/playwright in the project or, for
// a workspace package whose dependencies are hoisted, in an ancestor
// directory. It never downloads anything.
func installedBinary(project string) string {
	name := "playwright"
	if runtime.GOOS == "windows" {
		name += ".cmd"
	}
	for directory := project; ; directory = filepath.Dir(directory) {
		binary := filepath.Join(directory, "node_modules", ".bin", name)
		if info, err := os.Stat(binary); err == nil && !info.IsDir() {
			return binary
		}
		if filepath.Dir(directory) == directory {
			return ""
		}
	}
}

type report struct {
	Stats *struct {
		Duration   float64 `json:"duration"`
		Expected   *int    `json:"expected"`
		Unexpected *int    `json:"unexpected"`
		Skipped    *int    `json:"skipped"`
		Flaky      *int    `json:"flaky"`
	} `json:"stats"`
	Suites []suite `json:"suites"`
	// Errors are reported outside any test, such as a spec that fails to load.
	// Missing-browser errors produce sanitized guidance. A load error is named
	// by its first line only, redacted and bounded.
	Errors []struct {
		Message  string `json:"message"`
		Location *struct {
			File string `json:"file"`
		} `json:"location"`
	} `json:"errors"`
	// Config names the configuration Playwright used, so a spec it found no
	// tests in can be explained.
	Config *struct {
		ConfigFile string `json:"configFile"`
		RootDir    string `json:"rootDir"`
		Projects   []struct {
			ID         string `json:"id"`
			Name       string `json:"name"`
			TestDir    string `json:"testDir"`
			RepeatEach int    `json:"repeatEach"`
		} `json:"projects"`
	} `json:"config"`
}
type suite struct {
	Title  string  `json:"title"`
	File   string  `json:"file"`
	Line   int     `json:"line"`
	Suites []suite `json:"suites"`
	Specs  []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		File  string `json:"file"`
		Line  int    `json:"line"`
		Tests []struct {
			// Status is Playwright's per-test outcome after retries and
			// test.fail() expectations: expected, unexpected, flaky, skipped.
			Status string `json:"status"`
			// ExpectedStatus is "failed" for a test.fail() test.
			ExpectedStatus string          `json:"expectedStatus"`
			ProjectID      string          `json:"projectId"`
			ProjectName    string          `json:"projectName"`
			Annotations    json.RawMessage `json:"annotations"`
			Results        []testResult    `json:"results"`
		} `json:"tests"`
	} `json:"specs"`
}

type reportError struct {
	Message string `json:"message"`
}

type testResult struct {
	Status      string          `json:"status"`
	Annotations json.RawMessage `json:"annotations"`
	// Duration is the attempt's time in milliseconds.
	Duration float64       `json:"duration"`
	Error    reportError   `json:"error"`
	Errors   []reportError `json:"errors"`
}

// testDurationMS sums the reported retry attempts within the receipt bound.
func testDurationMS(results []testResult) int64 {
	var total int64
	for _, result := range results {
		if result.Duration > 0 && result.Duration <= runner.MaxTestDurationMS {
			total = min(total+int64(result.Duration), runner.MaxTestDurationMS)
		}
	}
	return total
}

var browserBuild = regexp.MustCompile(`[/\\]((chromium(?:_headless_shell)?|firefox|webkit)-[0-9]{1,10})[/\\]`)

// Only Playwright's launch-error prefix at a structured error location counts.
// An assertion quoting that text must remain a test failure. A known managed
// browser build also distinguishes this from a user's custom executablePath,
// which installing Playwright browsers would not repair.
func missingBrowserMessage(message string) string {
	line := strings.SplitN(runner.StripTerminalEscapes(message), "\n", 2)[0]
	line = strings.TrimPrefix(line, "Error: ")
	path, ok := strings.CutPrefix(line, "browserType.launch: Executable doesn't exist at ")
	if !ok {
		path, ok = strings.CutPrefix(line, "browserType.launchPersistentContext: Executable doesn't exist at ")
	}
	if !ok {
		return ""
	}
	match := browserBuild.FindStringSubmatch(path)
	if match == nil {
		return ""
	}
	browser := match[2]
	if browser == "chromium_headless_shell" {
		browser = "chromium"
	}
	return fmt.Sprintf("Playwright browser %s is not installed; from the Playwright project directory run `npx playwright install %s` (Linux: `npx playwright install --with-deps %s`)", match[1], browser, browser)
}

func (Adapter) Validate(raw []byte) (runner.Validation, error) {
	var parsed report
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return runner.Validation{}, fmt.Errorf("invalid Playwright JSON report: %w", err)
	}
	validation, err := validateReport(parsed)
	if err != nil {
		return runner.Validation{}, err
	}
	for index := range validation.Tests {
		validation.Tests[index].NotRun = false // told apart in a grouped job only
	}
	return validation, nil
}

// validateReport validates a parsed report or one file's part of it. The
// validation that accompanies an error counts only when no test ran.
func validateReport(parsed report) (runner.Validation, error) {
	if parsed.Stats == nil || parsed.Suites == nil {
		return runner.Validation{}, fmt.Errorf("invalid Playwright JSON report: required stats or suites field is missing")
	}
	for _, reported := range parsed.Errors {
		if reason := missingBrowserMessage(reported.Message); reason != "" {
			return runner.Validation{}, fmt.Errorf("%s", reason)
		}
	}
	validation := runner.Validation{AssertionCoverage: "unknown", Description: "Playwright JSON report; assertion count unavailable"}
	unsupported, incomplete, flaky, found, unexpectedPasses := "", "", 0, 0, 0
	// Kept apart from incomplete so a later test's generic reason cannot
	// replace the build name and install command.
	missingBrowser := ""
	var walk func(suite, []string)
	walk = func(current suite, titles []string) {
		for _, spec := range current.Specs {
			for _, test := range spec.Tests {
				found++
				// A completed failed Playwright attempt can still be a browser
				// fixture that never started. Ignore recovered retries, but do
				// not let test.fail() turn missing infrastructure into a pass.
				for index := len(test.Results) - 1; index >= 0; index-- {
					result := test.Results[index]
					if result.Status == "passed" {
						break
					}
					if result.Status != "failed" && result.Status != "timedOut" {
						continue
					}
					for _, reported := range append([]reportError{result.Error}, result.Errors...) {
						if reason := missingBrowserMessage(reported.Message); reason != "" {
							missingBrowser = reason
						}
					}
					break
				}
				// Counts are per test, not per retry attempt. A test that failed
				// and then passed on retry is flaky, not failed.
				outcome := test.Status
				if outcome == "" && len(test.Results) > 0 {
					outcome = legacyOutcome(test.Results)
				}
				// The same title Failures reports, so a report can match the
				// two; the time is the test's own, over all its attempts.
				title := strings.Join(append(append([]string{}, titles...), spec.Title), " › ")
				if test.ProjectName != "" {
					title = "[" + test.ProjectName + "] " + title
				}
				listed := runner.TestOutcome{Title: runner.TestTitle(title), DurationMS: testDurationMS(test.Results)}
				switch outcome {
				case "expected":
					if !hasCompletedAttempt(test.Results) {
						incomplete = "Playwright report contains an executed test without a completed attempt"
						continue
					}
					validation.ExecutedTests++
					listed.Status = runner.TestPassed
				case "flaky":
					if !hasCompletedAttempt(test.Results) {
						incomplete = "Playwright report contains an executed test without a completed attempt"
						continue
					}
					validation.ExecutedTests++
					flaky++
					listed.Status = runner.TestFlaky
				case "unexpected":
					if !hasCompletedAttempt(test.Results) {
						incomplete = "Playwright report contains an executed test without a completed attempt"
						continue
					}
					validation.ExecutedTests++
					validation.FailureCount++
					listed.Status, listed.Class = runner.TestFailed, failureClass(test.Results, test.ExpectedStatus)
					if listed.Class == runner.FailureUnexpectedPass {
						unexpectedPasses++
					}
				case "skipped":
					validation.SkippedTests++
					listed.Status = runner.TestSkipped
					// Playwright expects a test to be skipped when its author
					// skipped it, also while it ran. Any other skipped test was
					// left out or interrupted, as when it stops at maxFailures
					// or an earlier test of a serial block failed.
					listed.NotRun = test.ExpectedStatus != "" && test.ExpectedStatus != "skipped"
				default:
					unsupported = "unsupported Playwright test outcome: " + outcome
					continue
				}
				if listed.Status == runner.TestPassed || listed.Status == runner.TestFlaky {
					last := test.Results[len(test.Results)-1]
					if last.Status == "passed" && (test.ExpectedStatus == "" || test.ExpectedStatus == "passed") {
						annotations := last.Annotations
						if len(annotations) == 0 || string(annotations) == "null" {
							annotations = test.Annotations
						}
						if hasPartialAnnotation(annotations) {
							validation.PartialTests++
						}
					}
				}
				validation.Tests = append(validation.Tests, listed)
			}
		}
		for _, child := range current.Suites {
			walk(child, append(append([]string{}, titles...), child.Title))
		}
	}
	// The top-level suite is the file; its title repeats the location.
	for _, current := range parsed.Suites {
		walk(current, nil)
	}
	if missingBrowser != "" {
		return runner.Validation{}, fmt.Errorf("%s", missingBrowser)
	}
	if incomplete != "" {
		return runner.Validation{}, fmt.Errorf("%s", incomplete)
	}
	// Playwright selects files through the project's own configuration, so a
	// spec outside its testDir, or excluded by testMatch or testIgnore, runs
	// nothing rather than failing to plan. A spec that fails to load reports
	// its own error as well as finding no tests.
	if found == 0 {
		for _, reported := range parsed.Errors {
			if !strings.HasPrefix(reported.Message, "Error: No tests found") {
				reason := "Playwright report contains no completed tests: Playwright reported an error before finding any test, such as a spec or import that fails to load"
				if line := loadErrorLine(reported.Message); line != "" {
					reason += ": " + line
				}
				return runner.Validation{}, fmt.Errorf("%s; see the attempt's structured report", reason)
			}
		}
		// An empty suite cannot excuse missing test results. Require the
		// reporter to account explicitly for every outcome, including skips.
		stats := parsed.Stats
		if parsed.Errors == nil || stats.Expected == nil || *stats.Expected != 0 ||
			stats.Unexpected == nil || *stats.Unexpected != 0 || stats.Skipped == nil || *stats.Skipped != 0 ||
			stats.Flaky == nil || *stats.Flaky != 0 {
			return runner.Validation{}, fmt.Errorf("Playwright report contains no completed tests: missing or inconsistent report evidence")
		}
		return runner.Validation{}, runner.NoTestsInSpecError{Reason: fmt.Sprintf("Playwright report contains no completed tests: Playwright found no tests in this spec%s; check that the config includes it (testDir, testMatch, testIgnore), or choose another config or project with --config or --project", configSummary(parsed))}
	}
	if unsupported != "" && validation.ExecutedTests > 0 {
		return runner.Validation{}, fmt.Errorf("%s", unsupported)
	}
	if validation.ExecutedTests == 0 {
		return validation, fmt.Errorf("Playwright report contains no completed tests")
	}
	if flaky > 0 {
		validation.FlakyTests = flaky
		validation.Description += fmt.Sprintf("; %d flaky test(s) passed on retry", flaky)
	}
	if unexpectedPasses > 0 {
		validation.Description += fmt.Sprintf("; %d test(s) expected to fail passed", unexpectedPasses)
	}
	return validation, nil
}

// Read the reserved type before the display cap, leaving optional metadata
// such as a description out of outcome validation.
func hasPartialAnnotation(raw json.RawMessage) bool {
	var annotations []json.RawMessage
	if json.Unmarshal(raw, &annotations) != nil {
		return false
	}
	for _, entry := range annotations {
		var annotation struct{ Type string }
		if json.Unmarshal(entry, &annotation) == nil && annotation.Type == "9l-partial" {
			return true
		}
	}
	return false
}

// maxLoadErrorBytes bounds the load error named in a validation error, as the
// runner bounds the first error line of a test runner that printed no report.
const maxLoadErrorBytes = 300

// loadErrorLine is the first line of an error Playwright reported outside any
// test, such as `Error: Cannot find module 'x'`, without terminal escapes,
// redacted and bounded. The lines after it are a require stack or source
// frames and are not kept.
func loadErrorLine(message string) string {
	for _, line := range strings.Split(runner.StripTerminalEscapes(message), "\n") {
		if line = boundedText(line, maxLoadErrorBytes); line != "" {
			return line
		}
	}
	return ""
}

// failureClass classifies an unexpected test as Failures does, from the
// status and the first error of its last completed attempt.
func failureClass(results []testResult, expected string) string {
	for index := len(results) - 1; index >= 0; index-- {
		result := results[index]
		switch result.Status {
		case "passed":
			if expected != "" && expected != "passed" {
				return runner.FailureUnexpectedPass
			}
			return runner.FailureOther
		case "timedOut":
			return runner.FailureTimeout
		case "failed":
			if len(result.Errors) > 0 {
				return classifyError(result.Errors[0].Message)
			}
			return runner.FailureOther
		}
	}
	return runner.FailureOther
}

// configSummary names the config file and its projects' test directories,
// relative to the config, as " under playwright.config.ts (testDir tests)".
func configSummary(parsed report) string {
	if parsed.Config == nil || parsed.Config.ConfigFile == "" {
		return ""
	}
	base := filepath.Dir(parsed.Config.ConfigFile)
	var dirs []string
	seen := map[string]bool{}
	for _, project := range parsed.Config.Projects {
		dir := project.TestDir
		if relative, err := filepath.Rel(base, dir); err == nil && !strings.HasPrefix(relative, "..") {
			dir = relative
		}
		dir = filepath.ToSlash(dir)
		if dir != "" && !seen[dir] && len(dirs) < 4 {
			seen[dir] = true
			dirs = append(dirs, dir)
		}
	}
	summary := " under " + filepath.Base(parsed.Config.ConfigFile)
	if len(dirs) > 0 {
		summary += " (testDir " + strings.Join(dirs, ", ") + ")"
	}
	return summary
}

func hasCompletedAttempt(results []testResult) bool {
	for _, result := range results {
		switch result.Status {
		case "passed", "failed", "timedOut":
			return true
		}
	}
	return false
}

// legacyOutcome derives a per-test outcome from every attempt for reports
// without a per-test status field, with Playwright's own precedence
// (computeTestCaseOutcome): interrupted and skipped attempts do not count,
// any failure without a pass is unexpected and a failure with a pass is
// flaky. The final attempt alone would let a skipped or interrupted retry
// hide an earlier failure. It cannot see test.fail() expectations, so passed
// is taken as the expected status.
func legacyOutcome(results []testResult) string {
	passed, failed := 0, 0
	for _, result := range results {
		switch result.Status {
		case "passed":
			passed++
		case "failed", "timedOut":
			failed++
		case "skipped", "interrupted":
		default:
			return result.Status
		}
	}
	switch {
	case passed == 0 && failed == 0:
		return "skipped"
	case failed == 0:
		return "expected"
	case passed == 0:
		return "unexpected"
	}
	return "flaky"
}

// InstalledCommand executes the installed JavaScript CLI directly on Windows.
// exec.Cmd cannot execute npm's .cmd shim; a shell would reinterpret spec paths.
func InstalledCommand(binary string, args ...string) ([]string, error) {
	if runtime.GOOS != "windows" {
		return append([]string{binary}, args...), nil
	}
	cli := filepath.Join(filepath.Dir(filepath.Dir(binary)), "@playwright", "test", "cli.js")
	info, err := os.Stat(cli)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("installed Playwright JavaScript CLI is missing; install project dependencies first")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		return nil, fmt.Errorf("Node is missing from PATH; install Node 24 LTS, then restart your terminal and MCP host")
	}
	return append([]string{node, cli}, args...), nil
}

var fileFilterLineTerminators = strings.NewReplacer("\n", `\n`, "\r", `\r`, "\u2028", `\u2028`, "\u2029", `\u2029`)

// TestFileFilter selects one literal absolute path. Playwright matches file
// arguments as case-insensitive regular expressions unless flags are explicit.
func TestFileFilter(project, relative string) string {
	path := filepath.Join(project, relative)
	quote := func(path string) string {
		return fileFilterLineTerminators.Replace(regexp.QuoteMeta(filepath.ToSlash(path)))
	}
	pattern := quote(path)
	// Discovery can use the process's physical working directory or the
	// spelling of an explicitly configured test directory.
	if resolved, err := filepath.EvalSymlinks(project); err == nil && resolved != project {
		pattern = "(?:" + pattern + "|" + quote(filepath.Join(resolved, relative)) + ")"
	}
	return "/^" + pattern + "$/"
}

type failureReport struct {
	Config *struct {
		RootDir string `json:"rootDir"`
	} `json:"config"`
	Suites []failureSuite `json:"suites"`
}

type failureSuite struct {
	Title  string         `json:"title"`
	File   string         `json:"file"`
	Suites []failureSuite `json:"suites"`
	Specs  []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		File  string `json:"file"`
		Line  int    `json:"line"`
		Tests []struct {
			Status         string             `json:"status"`
			ExpectedStatus string             `json:"expectedStatus"`
			ProjectName    string             `json:"projectName"`
			Annotations    []reportAnnotation `json:"annotations"`
			Results        []struct {
				Status      string             `json:"status"`
				Annotations []reportAnnotation `json:"annotations"`
				Errors      []struct {
					Message  string `json:"message"`
					Location *struct {
						File string `json:"file"`
						Line int    `json:"line"`
					} `json:"location"`
				} `json:"errors"`
				Attachments []struct {
					Name        string `json:"name"`
					ContentType string `json:"contentType"`
					Path        string `json:"path"`
				} `json:"attachments"`
			} `json:"results"`
		} `json:"tests"`
	} `json:"specs"`
}

type reportAnnotation struct {
	Type        string `json:"type"`
	Description string `json:"description"`
}

func testDigest(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

// TestDetails maps the engine's digest of each test to its title and duration
// in Playwright's JSON report. A spec that merged several projects' tests
// carries one ID for all of them, so it supplies details for none.
func TestDetails(raw []byte) map[string]runner.TestDetails {
	var parsed report
	if json.Unmarshal(raw, &parsed) != nil {
		return nil
	}
	details := map[string]runner.TestDetails{}
	seen := map[string]bool{}
	var walk func(suite, []string)
	walk = func(current suite, path []string) {
		for _, spec := range current.Specs {
			if spec.ID == "" {
				continue
			}
			digest := testDigest(spec.ID)
			if seen[digest] {
				delete(details, digest)
				continue
			}
			seen[digest] = true
			if len(spec.Tests) != 1 {
				continue
			}
			test := spec.Tests[0]
			title := strings.Join(append(append([]string{}, path...), spec.Title), " › ")
			if name := test.ProjectName; name != "" {
				title = "[" + name + "] " + title
			}
			details[digest] = runner.TestDetails{Title: runner.TestTitle(title), DurationMS: testDurationMS(test.Results)}
		}
		for _, child := range current.Suites {
			walk(child, append(append([]string{}, path...), child.Title))
		}
	}
	for _, file := range parsed.Suites {
		walk(file, nil)
	}
	return details
}

// Annotations lists every test's annotations from its last attempt, which
// includes ones the test pushed at run time, such as a note that it returned
// early. Static annotations stand in for a test without attempts. Of at most
// runner.MaxReportedAnnotations, the tests' own annotations are kept first,
// so built-in ones such as a serial block's cannot crowd them out; the kept
// ones stay in report order. truncated says that the cap left some out.
func (Adapter) Annotations(raw []byte) (annotations []runner.TestAnnotation, truncated bool) {
	var parsed failureReport
	if json.Unmarshal(raw, &parsed) != nil {
		return nil, false
	}
	type candidate struct {
		annotation runner.TestAnnotation
		builtin    bool
	}
	// At most the cap of each kind is collected; which built-ins are kept
	// depends on how many authored ones the whole report has.
	candidates := []candidate{}
	authored, builtins := 0, 0
	var walk func(failureSuite, []string)
	walk = func(current failureSuite, titles []string) {
		for _, spec := range current.Specs {
			for _, test := range spec.Tests {
				reported := test.Annotations
				if n := len(test.Results); n > 0 && test.Results[n-1].Annotations != nil {
					reported = test.Results[n-1].Annotations
				}
				title := strings.Join(append(append([]string{}, titles...), spec.Title), " › ")
				if test.ProjectName != "" {
					title = "[" + test.ProjectName + "] " + title
				}
				for _, annotation := range reported {
					if annotation.Type == "" {
						continue
					}
					builtin := runner.BuiltinAnnotation(annotation.Type)
					if builtin {
						if builtins == runner.MaxReportedAnnotations {
							truncated = true
							continue
						}
						builtins++
					} else {
						if authored == runner.MaxReportedAnnotations {
							truncated = true
							continue
						}
						authored++
					}
					candidates = append(candidates, candidate{builtin: builtin, annotation: runner.TestAnnotation{
						Test:        runner.TestTitle(title),
						Type:        boundedText(annotation.Type, runner.MaxAnnotationTypeBytes),
						Description: boundedText(annotation.Description, runner.MaxAnnotationDescriptionBytes),
					}})
				}
			}
		}
		for _, child := range current.Suites {
			walk(child, append(append([]string{}, titles...), child.Title))
		}
	}
	for _, file := range parsed.Suites {
		walk(file, nil)
	}
	room := runner.MaxReportedAnnotations - authored
	annotations = []runner.TestAnnotation{}
	for _, kept := range candidates {
		if kept.builtin {
			if room == 0 {
				truncated = true
				continue
			}
			room--
		}
		annotations = append(annotations, kept.annotation)
	}
	return annotations, truncated
}

// boundedText is text without terminal escapes or line breaks, redacted
// and cut on a rune boundary.
func boundedText(text string, limit int) string {
	text = runner.RedactText(strings.Join(strings.Fields(runner.StripTerminalEscapes(text)), " "))
	if len(text) <= limit {
		return text
	}
	const ellipsis = "…"
	if limit < len(ellipsis) {
		return ""
	}
	cut := limit - len(ellipsis)
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + ellipsis
}

// Failures lists each unexpected test of a validated report with its failing
// line, the start of its error and the files Playwright attached, such as
// error-context.md with the page's ARIA snapshot. It reads the last failed
// attempt, so retries report the final failure. A test.fail() test that
// passed is unexpected too; it has no error, so its message says that the
// expected failure did not happen.
func (adapter Adapter) Failures(raw []byte, workDir string) []runner.TestFailure {
	return adapter.FailuresWithin(raw, workDir, nil)
}

// FailuresWithin is Failures that also reports attachment files under the
// given directories, such as a native target's private Playwright output,
// which lies outside the job's working directory.
func (Adapter) FailuresWithin(raw []byte, workDir string, roots []string) []runner.TestFailure {
	var parsed failureReport
	if json.Unmarshal(raw, &parsed) != nil {
		return nil
	}
	failures := []runner.TestFailure{}
	source := ""
	var walk func(failureSuite, []string)
	walk = func(current failureSuite, titles []string) {
		for _, spec := range current.Specs {
			for _, test := range spec.Tests {
				if test.Status != "unexpected" || len(failures) == runner.MaxReportedFailures {
					continue
				}
				failure := runner.TestFailure{SourceFile: source, Title: strings.Join(append(append([]string{}, titles...), spec.Title), " › ")}
				if spec.ID != "" && len(spec.Tests) == 1 {
					failure.TestID = testDigest(spec.ID)
				}
				if test.ProjectName != "" {
					failure.Title = "[" + test.ProjectName + "] " + failure.Title
				}
				// The same title the test list carries, so the two can be joined.
				failure.Title = runner.TestTitle(failure.Title)
				if spec.File != "" && spec.Line > 0 {
					failure.Location = fmt.Sprintf("%s:%d", filepath.ToSlash(spec.File), spec.Line)
				}
				failure.ExpectedStatus = boundedText(test.ExpectedStatus, 16)
				// Diagnostics come from the final completed attempt only. An
				// earlier attempt's timeout and attachments do not describe a
				// test that then passed, or a later attempt's own failure.
				final := -1
				for index := len(test.Results) - 1; index >= 0 && final < 0; index-- {
					switch test.Results[index].Status {
					case "passed", "failed", "timedOut":
						final = index
						failure.Status = test.Results[index].Status
					}
				}
				if failure.UnexpectedPass() {
					failure.Message = unexpectedPassMessage(failure.ExpectedStatus)
					failure.Class = runner.FailureUnexpectedPass
				}
				if final >= 0 && failure.Status != "passed" {
					result := test.Results[final]
					failure.Class = runner.FailureOther
					if failure.Status == "timedOut" {
						failure.Class = runner.FailureTimeout
					}
					if len(result.Errors) > 0 {
						first := result.Errors[0]
						if failure.Class == runner.FailureOther {
							failure.Class = classifyError(first.Message)
						}
						cleaned := cleanFailureMessage(first.Message)
						failure.AssertionTimedOut = failure.Class == runner.FailureAssertion && runner.AssertionTimedOut(cleaned)
						failure.Message = clipFailureMessage(cleaned)
						if first.Location != nil && first.Location.Line > 0 {
							if relative, ok := withinDirectory(workDir, first.Location.File); ok {
								failure.Location = fmt.Sprintf("%s:%d", filepath.ToSlash(relative), first.Location.Line)
							}
						}
					}
					for _, attachment := range result.Attachments {
						if attachment.Path == "" {
							continue // inline bodies are not files
						}
						path := attachment.Path
						if !filepath.IsAbs(path) {
							path = filepath.Join(workDir, path)
						}
						if !attachmentInProject(workDir, path) && !attachmentInRoots(roots, path) {
							continue
						}
						reference := runner.TestAttachment{Name: attachment.Name, ContentType: attachment.ContentType, Path: path}
						if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
							reference.Bytes = info.Size()
						}
						failure.Attachments = append(failure.Attachments, reference)
					}
				}
				failures = append(failures, failure)
			}
		}
		for _, child := range current.Suites {
			walk(child, append(append([]string{}, titles...), child.Title))
		}
	}
	// The top-level suite is the file; its title repeats the location.
	for _, file := range parsed.Suites {
		source = filepath.FromSlash(file.File)
		if parsed.Config != nil && !filepath.IsAbs(source) {
			source = filepath.Join(parsed.Config.RootDir, source)
		}
		walk(file, nil)
	}
	return failures
}

// Playwright formats its own errors as "<Class>: <api.call>: <detail>".
// These match that structure, so a test's own thrown message, which has no
// such prefix, stays "other". Chromium and Firefox name a failed connection
// by code (net::ERR_*, NS_ERROR_*); WebKit does not, so its navigation
// failures also stay "other".
var (
	assertionError  = regexp.MustCompile(`^Error: expect(\.soft|\.poll)?\(`)
	actionTimeout   = regexp.MustCompile(`^TimeoutError: [a-zA-Z]+\.[a-zA-Z]+: Timeout [0-9]+ms exceeded`)
	navigationError = regexp.MustCompile(`^Error: (page|frame)\.(goto|reload|goBack|goForward): (net::ERR_[A-Z_0-9]+|NS_ERROR_[A-Z_0-9]+)`)
	// The shared target fixture stops a session with "9lives target stopped:
	// <reason>"; a setup_* reason is a driver's classification of the device
	// or app state, recorded in the receipt's targetSetup.
	setupError = regexp.MustCompile(`^Error: 9lives target stopped: setup_(blocked|dirty|mismatch|observer|unknown)$`)
)

// classifyError reads the framework's structured prefix of an error.
func classifyError(message string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(runner.StripTerminalEscapes(message)), "\n")
	switch {
	case assertionError.MatchString(line):
		return runner.FailureAssertion
	case actionTimeout.MatchString(line):
		return runner.FailureActionTimeout
	case navigationError.MatchString(line):
		return runner.FailureEnvironment
	case setupError.MatchString(line):
		return runner.FailureSetup
	}
	return runner.FailureOther
}

// unexpectedPassMessage explains a failure that has no error: the test
// passed although Playwright expected the given status, as its own reporters
// put it.
func unexpectedPassMessage(expected string) string {
	switch expected {
	case "failed":
		return "Expected to fail, but passed."
	case "timedOut":
		return "Expected to time out, but passed."
	}
	return "Expected status " + expected + ", but passed."
}

func cleanFailureMessage(message string) string {
	return runner.RedactText(withoutSourceFrames(runner.StripTerminalEscapes(message)))
}

func clipFailureMessage(message string) string {
	if len(message) <= runner.MaxFailureMessageBytes {
		return message
	}
	return boundText(message, runner.MaxFailureMessageBytes) + "…"
}

// attachmentInProject keeps attachment references inside the project, also
// through symlinked directories, so a report cannot point 9l at other files.
// Playwright reports resolved paths, so a project reached through a symlink
// (such as macOS /tmp or /var/folders) is compared by its resolved directory.
func attachmentInProject(workDir, path string) bool {
	realDir, dirErr := filepath.EvalSymlinks(workDir)
	if dirErr != nil {
		return false
	}
	_, lexical := withinDirectory(workDir, path)
	_, resolvedLexical := withinDirectory(realDir, path)
	if !lexical && !resolvedLexical {
		return false
	}
	realPath, pathErr := filepath.EvalSymlinks(path)
	if pathErr != nil {
		return os.IsNotExist(pathErr) // a missing file is only a reference
	}
	_, ok := withinDirectory(realDir, realPath)
	return ok
}

func attachmentInRoots(roots []string, path string) bool {
	for _, root := range roots {
		if attachmentInProject(root, path) {
			return true
		}
	}
	return false
}

// withinDirectory returns path relative to directory when it is inside it.
func withinDirectory(directory, path string) (string, bool) {
	if directory == "" || path == "" {
		return "", false
	}
	relative, err := filepath.Rel(directory, path)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return "", false
	}
	return relative, true
}

// maxPageSnapshotBytes bounds the ARIA snapshot read for healing.
const maxPageSnapshotBytes = 64 << 10

// typedValue matches the value Playwright prints after an input's name, as
// in `- textbox "Token": s3cr3t`.
var typedValue = regexp.MustCompile(`(?m)^(\s*- (?:textbox|searchbox|combobox|spinbutton|slider)\b[^:"\n]*(?:"(?:\\.|[^"\\])*")?(?: \[[^\]\n]*\])*):[ \t].*$`)

// ReadAttachment reads at most limit bytes of a regular attachment file.
// FIFOs, devices and directories are refused, so a report cannot block or
// flood the reader.
func ReadAttachment(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("attachment is not a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(raw)) > limit {
		return nil, fmt.Errorf("attachment unreadable or too large")
	}
	return raw, nil
}

var pageSnapshotBlock = regexp.MustCompile("(?s)(?:^|\n)# Page snapshot\\s*\n```yaml\n(.*?)\n```")

// Playwright 1.65 puts locator assertion snapshots immediately after the
// corresponding error, rather than under the standalone Page snapshot heading.
func matcherSnapshot(raw, message string) string {
	if message == "" || len(message) > runner.MaxFailureMessageBytes {
		return ""
	}
	const errorBlock = "# Error details\n\n```\n"
	_, details, ok := strings.Cut("\n"+raw, "\n"+errorBlock)
	if !ok {
		return ""
	}
	firstError, afterError, ok := strings.Cut(details, "\n```\n")
	if !ok || clipFailureMessage(cleanFailureMessage(firstError)) != message {
		return ""
	}
	afterError, ok = strings.CutPrefix(afterError, "\n```yaml\n")
	if !ok {
		return ""
	}
	snapshot, rest, ok := strings.Cut(afterError, "\n```")
	if !ok || (rest != "" && !strings.HasPrefix(rest, "\n")) || len(snapshot) > maxPageSnapshotBytes {
		return ""
	}
	return snapshot
}

// SanitizeAttachmentText prepares page-snapshot text taken from an attachment
// to leave the machine: values typed into fields are dropped and the rest is
// redacted like evidence. Callers bound the result.
func SanitizeAttachmentText(text string) string {
	return runner.RedactText(typedValue.ReplaceAllString(text, "$1"))
}

// PageSnapshot returns the ARIA snapshot of the page from a failed test's
// error-context.md, at most 64 KiB, or "" when it has none.
func PageSnapshot(failures []runner.TestFailure) string {
	for _, failure := range failures {
		for _, attachment := range failure.Attachments {
			if attachment.Name != "error-context" || attachment.Bytes > 1<<20 {
				continue
			}
			raw, err := ReadAttachment(attachment.Path, 1<<20)
			if err != nil {
				return ""
			}
			if m := pageSnapshotBlock.FindSubmatch(raw); m != nil && len(m[1]) <= maxPageSnapshotBytes {
				return SanitizeAttachmentText(string(m[1]))
			}
			if failure.Class == runner.FailureAssertion {
				return SanitizeAttachmentText(matcherSnapshot(string(raw), failure.Message))
			}
			return ""
		}
	}
	return ""
}
