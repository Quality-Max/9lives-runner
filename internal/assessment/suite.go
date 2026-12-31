package assessment

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Suite budgets. Each file keeps the single-file source, test and helper
// budgets; these bound the suite as a whole.
const (
	MaxSuiteFiles  = 2048
	MaxSuiteSource = 64 << 20
	SuiteTimeout   = 10 * time.Minute
)

const SuiteVersion = 1
const suitePolicy = "assessment-source-v24"

// suiteFileTimeout is each file's analyzer budget, as for a single spec.
// fileTimeout bounds one spec's analysis: the spec, its fixture modules and
// the spec again. The analyzer only parses source, so a generous bound costs
// nothing on a healthy host; 10 s expired on a loaded CI runner where the
// package's tests took 163 s (#232). Suite files get less, since a suite
// retries a timed-out file once, alone.
var fileTimeout = 30 * time.Second

var suiteFileTimeout = 20 * time.Second

// suiteWorkers analyzes at most four files at once, and at most half the
// CPUs, so parallel analyzers do not starve each other of their budgets.
func suiteWorkers() int { return max(1, min(4, runtime.NumCPU()/2)) }

// Playwright's default testMatch: **/*.@(spec|test).?(c|m)[jt]s?(x).
var specName = regexp.MustCompile(`\.(spec|test)\.[cm]?[jt]sx?$`)

// IsSpecName reports whether a file is named like a Playwright spec.
func IsSpecName(name string) bool { return specName.MatchString(name) }

// SkipDirectory reports whether discovery stays out of a directory below its
// root: installed packages and hidden directories.
func SkipDirectory(name string) bool {
	return name == "node_modules" || strings.HasPrefix(name, ".")
}

// IsPattern reports whether an assess input is a glob rather than a path.
func IsPattern(input string) bool { return strings.ContainsAny(input, "*?[") }

// DiscoverSpecs expands assess inputs into a sorted, de-duplicated list of
// files. A file is taken as given. A directory contributes files named like
// Playwright specs. A pattern matches path segments with path.Match, where a
// "**" segment matches any number of directories. Walks skip node_modules,
// hidden directories and symbolic links, so discovery stays inside the tree.
func DiscoverSpecs(inputs []string) ([]string, error) {
	seen := map[string]bool{}
	var files []string
	add := func(file string) error {
		clean := filepath.Clean(file)
		if seen[clean] {
			return nil
		}
		if len(files) == MaxSuiteFiles {
			return errors.New("assessment input matches more than 2048 files; narrow the directory or pattern")
		}
		seen[clean] = true
		files = append(files, clean)
		return nil
	}
	for _, input := range inputs {
		if IsPattern(input) {
			if err := discoverPattern(input, add); err != nil {
				return nil, err
			}
			continue
		}
		info, err := os.Stat(input)
		if err != nil {
			return nil, errors.New("assessment input unavailable")
		}
		if !info.IsDir() {
			if err := add(input); err != nil {
				return nil, err
			}
			continue
		}
		if err := walk(input, func(file string) error {
			if IsSpecName(file) {
				return add(file)
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	if len(files) == 0 {
		return nil, errors.New("assessment input matched no spec files")
	}
	sort.Strings(files)
	return files, nil
}

func discoverPattern(pattern string, add func(string) error) error {
	segments := strings.Split(filepath.ToSlash(filepath.Clean(pattern)), "/")
	fixed := 0
	for fixed < len(segments) && !IsPattern(segments[fixed]) {
		fixed++
	}
	for _, segment := range segments[fixed:] {
		if _, err := path.Match(segment, ""); err != nil {
			return errors.New("assessment input pattern is malformed")
		}
	}
	root := strings.Join(segments[:fixed], "/")
	if root == "" {
		root = "."
		if strings.HasPrefix(pattern, "/") {
			root = "/"
		}
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil // A pattern under a missing directory matches nothing.
	}
	return walk(root, func(file string) error {
		relative, err := filepath.Rel(root, file)
		if err != nil {
			return nil
		}
		if matchSegments(segments[fixed:], strings.Split(filepath.ToSlash(relative), "/")) {
			return add(file)
		}
		return nil
	})
}

func walk(root string, visit func(string) error) error {
	return filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return errors.New("assessment input directory cannot be read")
		}
		if entry.IsDir() {
			if file != root && SkipDirectory(entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		return visit(file)
	})
}

func matchSegments(pattern, name []string) bool {
	if len(pattern) == 0 {
		return len(name) == 0
	}
	if pattern[0] == "**" {
		for skip := 0; skip <= len(name); skip++ {
			if matchSegments(pattern[1:], name[skip:]) {
				return true
			}
		}
		return false
	}
	if len(name) == 0 {
		return false
	}
	if ok, err := path.Match(pattern[0], name[0]); err != nil || !ok {
		return false
	}
	return matchSegments(pattern[1:], name[1:])
}

// SuiteInput is one discovered file. Error carries a stable code when the
// file could not be read, and the file is then not analyzed.
type SuiteInput struct {
	Path   string
	Source []byte
	Error  string
}

// SuiteFile is one file's report, or the stable code of the reason it has none.
type SuiteFile struct {
	Path   string  `json:"path"`
	Report *Report `json:"report,omitempty"`
	Error  string  `json:"error,omitempty"`
}

type SuiteSummary struct {
	Files    int `json:"files"`
	Assessed int `json:"assessed"`
	Failed   int `json:"failed"`
	// Unrecognized counts files whose `test` import assess does not
	// recognise; they have a report but none of their tests were assessed.
	// Older version 1 reports predate this count. Keep emitting zero today.
	Unrecognized int `json:"unrecognized" jsonschema:"optional"`
	// NoTests counts files with a report in which no test declaration was
	// recognized, such as a helper module given as a path. They are neither
	// assessed nor failed.
	NoTests  int            `json:"noTests"`
	Tests    int            `json:"tests"`
	Findings int            `json:"findings"`
	Rules    map[string]int `json:"rules"`
}

// SuiteReport combines per-file reports. Completeness is partial whenever any
// file has no report, in addition to the per-file source-only limits.
type SuiteReport struct {
	Version            int          `json:"version"`
	Policy             string       `json:"policy"`
	RequirementsSHA256 string       `json:"requirementsSHA256,omitempty"`
	Execution          string       `json:"execution"`
	Completeness       string       `json:"completeness"`
	Files              []SuiteFile  `json:"files"`
	Summary            SuiteSummary `json:"summary"`
	Limits             []string     `json:"limits"`
	// Screens are the saved inspections the test IDs were checked against.
	Screens  []ScreenEvidence  `json:"screens,omitempty"`
	Resolved []BaselineFinding `json:"resolved,omitempty"`
}

// AssessSuite assesses files with a bounded worker pool under one suite
// deadline. A failure in one file is recorded for that file; it does not stop
// the others. Files left when the deadline passes are recorded as timed out.
func AssessSuite(parent context.Context, inputs []SuiteInput, contract []byte, opts Options) (SuiteReport, error) {
	var c Contract
	if contract != nil {
		var err error
		if c, err = ParseContract(contract); err != nil {
			return SuiteReport{}, err
		}
	}
	parser, cleanup, err := materializeParser(parent)
	if err != nil {
		return SuiteReport{}, diagnostic("parser-unavailable")
	}
	defer cleanup()
	ctx, cancel := context.WithTimeout(parent, SuiteTimeout)
	defer cancel()
	files := make([]SuiteFile, len(inputs))
	mapped := outcomeMappings{}
	var mappingsMu sync.Mutex
	assessFile := func(index int) {
		file, fileMappings := assessSuiteFile(ctx, inputs[index], contract, c, opts, parser)
		files[index] = file
		if len(fileMappings) > 0 {
			mappingsMu.Lock()
			for mapping := range fileMappings {
				mapped[mapping] = true
			}
			mappingsMu.Unlock()
		}
	}
	jobs := make(chan int)
	var wg sync.WaitGroup
	for worker := 0; worker < suiteWorkers(); worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range jobs {
				assessFile(index)
			}
		}()
	}
	for index := range inputs {
		select {
		case jobs <- index:
		case <-ctx.Done():
			files[index] = SuiteFile{Path: inputs[index].Path, Error: stopped(ctx)}
		}
	}
	close(jobs)
	wg.Wait()
	// A file whose own analyzer timed out may have been slowed by the others
	// running beside it. Retry it once, alone, within the suite deadline.
	for index := range files {
		if files[index].Error == "timeout" && ctx.Err() == nil {
			assessFile(index)
		}
	}
	if contract != nil {
		applySuiteOutcomeMappings(files, mapped)
	}
	for _, file := range files {
		if file.Report != nil {
			if err := fingerprintFindings(file.Report, file.Path); err != nil {
				return SuiteReport{}, err
			}
		}
	}
	suite := buildSuite(files, contract)
	if opts.Screens != nil {
		suite.Screens = opts.Screens.Evidence()
	}
	return suite, nil
}

func assessSuiteFile(ctx context.Context, input SuiteInput, contract []byte, c Contract, opts Options, parser string) (SuiteFile, outcomeMappings) {
	file := SuiteFile{Path: input.Path, Error: input.Error}
	if file.Error != "" {
		return file, nil
	}
	if len(input.Source) == 0 || len(input.Source) > MaxSource || !utf8.Valid(input.Source) {
		file.Error = "source-limit"
		return file, nil
	}
	if ctx.Err() != nil {
		file.Error = stopped(ctx)
		return file, nil
	}
	opts.Path = input.Path
	report, mapped, err := assessWithHelper(ctx, input.Source, contract, c, opts, parser, suiteFileTimeout)
	var failure *Error
	switch {
	case err == nil:
		report.Policy = suitePolicy
		file.Report = &report
		return file, mapped
	case ctx.Err() != nil:
		file.Error = stopped(ctx)
	case errors.As(err, &failure):
		file.Error = failure.Code
	default:
		file.Error = "helper-failed"
	}
	return file, nil
}

// stopped is the code for a file the suite deadline or a cancellation stopped.
func stopped(ctx context.Context) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "suite-timeout"
	}
	return "cancelled"
}

// A suite can only resolve a file-level gap. A test mapping none of its
// requirement's outcomes still has its own findings.
func applySuiteOutcomeMappings(files []SuiteFile, mapped outcomeMappings) {
	for _, file := range files {
		if file.Report == nil {
			continue
		}
		for i := range file.Report.Tests {
			test := &file.Report.Tests[i]
			if test.Dimensions["intentAlignment"] != "concern" {
				continue
			}
			alignment := "unknown"
			findings := test.Findings[:0]
			for _, finding := range test.Findings {
				if finding.Code == CodeUnmappedInFile {
					if mapped[outcomeMapping{finding.Requirement, finding.Outcome}] {
						continue
					}
					finding.Code = CodeUnmappedInSuite
					finding.Message = "Among the assessed files of this suite, no enabled test referencing this requirement declares a direct assertion mapping for the outcome. Helpers or other files may protect it."
					finding.Suggestion = "Review the gap and map an assertion in the suite that checks this outcome."
				}
				if finding.Dimension == "intentAlignment" && (finding.Classification == "demonstrated" || finding.Classification == "suspected") {
					alignment = "concern"
				}
				findings = append(findings, finding)
			}
			clear(test.Findings[len(findings):])
			test.Findings = findings
			test.Dimensions["intentAlignment"] = alignment
		}
	}
}

func buildSuite(files []SuiteFile, contract []byte) SuiteReport {
	suite := SuiteReport{Version: SuiteVersion, Policy: suitePolicy, Execution: "not_run", Completeness: "partial", Files: files,
		Summary: SuiteSummary{Files: len(files), Rules: map[string]int{}}, Limits: []string{}}
	if contract != nil {
		suite.RequirementsSHA256 = digest(contract)
	}
	limits := map[string]bool{}
	countedSuiteGaps := map[CountKey]bool{}
	for _, file := range files {
		if file.Report == nil {
			suite.Summary.Failed++
			continue
		}
		switch {
		case len(file.Report.UnrecognizedTestImports) > 0:
			suite.Summary.Unrecognized++
		case len(file.Report.Tests) == 0:
			suite.Summary.NoTests++
		default:
			suite.Summary.Assessed++
		}
		suite.Summary.Tests += len(file.Report.Tests)
		suite.Summary.Findings += countFindings(*file.Report, suite.Summary.Rules, countedSuiteGaps)
		for _, limit := range file.Report.Limits {
			if !limits[limit] {
				limits[limit] = true
				suite.Limits = append(suite.Limits, limit)
			}
		}
	}
	if suite.Summary.Failed > 0 {
		suite.Limits = append(suite.Limits, "Some files could not be assessed; their tests and findings are absent from this report and summary.")
	}
	return suite
}

// CountFindings counts a report's findings per rule, or per rule/code for
// analysis limits. Findings at the same location, such as one suite modifier
// applying to several tests or one wait inside a shared helper, count once; an
// unmapped outcome counts once per requirement and outcome.
func CountFindings(report Report) (map[string]int, int) {
	counts := map[string]int{}
	return counts, countFindings(report, counts, nil)
}

func countFindings(report Report, counts map[string]int, countedSuiteGaps map[CountKey]bool) int {
	counted := map[CountKey]bool{}
	total := 0
	for _, test := range report.Tests {
		for _, finding := range test.Findings {
			k := FindingCountKey(finding)
			seen := counted
			if finding.Code == CodeUnmappedInSuite && countedSuiteGaps != nil {
				seen = countedSuiteGaps
			}
			if !seen[k] {
				seen[k] = true
				counts[k.rule]++
				total++
			}
		}
	}
	return total
}

// CountKey identifies a finding for counting: findings with equal keys count
// once in a report.
type CountKey struct {
	rule, requirement, outcome string
	at                         Location
}

// FindingCountKey is the key under which CountFindings counts a finding. The
// call site is not part of it, so a finding inside a helper counts once for
// the helper's line however many tests call it. Text output that counts
// findings uses the same key so its counts agree with the summary.
func FindingCountKey(finding Finding) CountKey {
	k := CountKey{FindingRule(finding), finding.Requirement, finding.Outcome, coordinates(finding.Location)}
	// An outcome mapped nowhere in scope is one gap; a test that maps none
	// of its requirement's outcomes is a defect per test.
	if finding.Rule == "unmapped-outcome" && (finding.Code == CodeUnmappedInFile || finding.Code == CodeUnmappedInSuite) {
		k.at = Location{}
	}
	return k
}

// FindingRule is the rule, qualified by its code when they differ.
func FindingRule(finding Finding) string {
	if finding.Code != finding.Rule {
		return finding.Rule + "/" + finding.Code
	}
	return finding.Rule
}
