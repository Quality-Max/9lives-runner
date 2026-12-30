// Package assessment provides advisory source assessment, separate from execution.
package assessment

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Quality-Max/9lives-runner/internal/reclaim"
	"github.com/Quality-Max/9lives-runner/internal/runner"
	"github.com/Quality-Max/9lives-runner/internal/strictjson"
)

//go:embed analyzer.cjs
var analyzer string

const Policy = "assessment-source-v24"

// helperVersion is the version of the analyzer's facts.
const helperVersion = 21

// unmapped-outcome codes: a test that maps none of its requirement's
// outcomes is its own defect; an outcome mapped nowhere in the scope is one
// gap however many tests reference the requirement.
const (
	CodeMapsNoOutcome   = "maps-no-outcome"
	CodeUnmappedInFile  = "unmapped-in-file"
	CodeUnmappedInSuite = "unmapped-in-suite"
)

// NoTestsLimit is the report limit of a file in which no test declaration was
// recognized, such as a helper or fixture module.
const NoTestsLimit = "no-tests: no test declaration was recognized in this file, so it holds nothing to assess."

// ReportVersion is the version of a single-file assess report.
const ReportVersion = 3
const MaxSource = 1 << 20

// maxHazards bounds hazards per file separately from assertion and wait facts.
const maxHazards = 512

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,79}$`)

var sourceLineEndings = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u2028", "\n", "\u2029", "\n")

type Outcome struct {
	ID          string `json:"id"`
	Description string `json:"description"`
}
type Requirement struct {
	ID               string    `json:"id"`
	Reference        string    `json:"reference"`
	Revision         string    `json:"revision"`
	ExpectedOutcomes []Outcome `json:"expectedOutcomes"`
}
type Contract struct {
	Version      int           `json:"version"`
	Requirements []Requirement `json:"requirements"`
}
type Location struct {
	Line       int    `json:"line"`
	Column     int    `json:"column"`
	EndLine    int    `json:"endLine,omitempty"`
	SpanSHA256 string `json:"spanSHA256,omitempty"`
	Source     string `json:"source,omitempty"` // Relative to the spec directory, for imported helpers.
}
type Assertion struct {
	Location
	// Site is the test's call site when the assertion is inside an inlined
	// helper; nil for one in the test body.
	Site      *Location `json:"site,omitempty"`
	Outcomes  []string  `json:"outcomes"`
	Unawaited bool      `json:"unawaited"`
	// Absence marks an assertion that something is absent or did not happen.
	Absence bool `json:"absence"`
	// AfterWait marks the first recognized assertion after a fixed wait, in
	// execution order through resolved helpers. A polling loop counts as a wait
	// when its deadline alone can end it without a throw.
	AfterWait bool `json:"afterWait"`
	// Caught marks a matcher whose rejection is handled, by .catch, a .then
	// rejection handler, Promise.allSettled or a try/catch that does not
	// rethrow, so it cannot fail the test: a conditional probe, not an
	// assertion.
	Caught bool `json:"caught"`
	// Matcher is a matcher name from the pinned Playwright API, "custom" for
	// any other matcher, "assertion-helper" for a marked helper call, or
	// "target:" and a @9l/playwright target assertion (9l.target/7).
	Matcher string `json:"matcher"`
}

// AnalysisLimit is the first place a reason prevents complete analysis of a
// test; Site is the test's call site when that place is inside an inlined
// helper.
type AnalysisLimit struct {
	Location
	Site *Location `json:"site,omitempty"`
	Code string    `json:"code"`
}

// CodePollStep marks a fixed wait that only advances a bounded polling loop.
const CodePollStep = "poll-step"

// Sleep is a fixed wait; Site is the test's call site when it is inside an
// inlined helper. Poll marks the step of a loop that provably ends at a
// deadline and can end earlier for another reason.
type Sleep struct {
	Location
	Site *Location `json:"site,omitempty"`
	Poll bool      `json:"poll"`
}

// Hazard is a debugging leftover or a locator tied to document structure or
// element order. Kind selects its rule and code; Site is the test's call site
// when it is inside an inlined helper.
type Hazard struct {
	Location
	Site *Location `json:"site,omitempty"`
	Kind string    `json:"kind"`
}

type hazardRule struct{ rule, classification, message, suggestion string }

const nativeSuggestion = "Give the control a resource ID or accessibility identifier and use it with app.getByTestId; 9l inspect --android lists the controls on a screen that have none."

const selectorSuggestion = "Prefer getByRole with a name, getByLabel or a test ID observed on the page, narrowed until it matches one element."

var hazardRules = map[string]hazardRule{
	"page-pause":          {"debugging-leftover", "demonstrated", "A page.pause() call is present; it stops a headed or debug run until someone resumes it.", "Remove the debugging pause before committing."},
	"debugger-statement":  {"debugging-leftover", "demonstrated", "A debugger statement is present; it stops the run whenever a debugger is attached.", "Remove the debugger statement before committing."},
	"xpath":               {"fragile-selector", "suspected", "An XPath selector depends on document structure; markup changes can break it or make it match a different element.", selectorSuggestion},
	"positional-css":      {"fragile-selector", "suspected", "A positional CSS selector, such as :nth-child, depends on element order; inserting or reordering elements can make it match a different element.", selectorSuggestion},
	"position":            {"fragile-selector", "suspected", "A positional locator (first, last, nth or nth=) picks an element by order; it hides ambiguity and can act on a different element when the page changes.", selectorSuggestion},
	"copy-alias":          {"fragile-selector", "suspected", "This control is an Android controls alias matched by its exact text, description or hint; a copy edit or another device language makes it miss.", nativeSuggestion},
	"partial-copy-alias":  {"fragile-selector", "suspected", "This control is an Android controls alias matched by part of a description; a merged label can change around the part, or the part can appear in another control.", nativeSuggestion},
	"data-alias":          {"fragile-selector", "suspected", "This control is an Android controls alias whose copy contains a number, such as a count, date or position; it changes with the data on screen.", nativeSuggestion},
	"literal-coordinates": {"fragile-selector", "suspected", "A tap at literal screen coordinates depends on layout, font size, screen size and fold posture; it can hit another control on another device.", "Tap the control through app.getByTestId, or compute the point from that control's bounds()."},
}

// ConditionalSkip is a suite modifier that may skip a test. Environment marks a
// condition that reads process.env. AfterExecution marks modifiers in after hooks.
type ConditionalSkip struct {
	Location
	Environment    bool `json:"environment"`
	AfterExecution bool `json:"afterExecution"`
}

// AfterHookFail is a test.fail() modifier in an afterEach/afterAll hook of a
// suite the test belongs to. Conditional marks a condition argument or an
// enclosing branch, so whether it applies to this test is not evaluated.
type AfterHookFail struct {
	Location
	Conditional bool `json:"conditional"`
}

// EarlyExit is a conditional return from the test callback or a break from an
// enclosing loop that bypasses recognized assertions in its continuation.
type EarlyExit struct {
	Location
	Origin     Location `json:"origin"`
	Kind       string   `json:"kind"`
	Condition  string   `json:"condition"`
	Assertions int      `json:"assertions"`
}

// TestID is a literal test ID a target test passes to app.getByTestId(...)
// that is not a controls alias, at its first use in the test.
type TestID struct {
	Location
	Site *Location `json:"site,omitempty"`
	ID   string    `json:"id"`
}
type Fact struct {
	Location
	Title            string            `json:"title,omitempty"`
	Requirements     []string          `json:"requirements"`
	Assertions       []Assertion       `json:"assertions"`
	Sleeps           []Sleep           `json:"sleeps"`
	Hazards          []Hazard          `json:"hazards"`
	TestIDs          []TestID          `json:"testIds"`
	ConditionalSkips []ConditionalSkip `json:"conditionalSkips"`
	AfterHookFails   []AfterHookFail   `json:"afterHookFails"`
	EarlyExits       []EarlyExit       `json:"earlyExits"`
	DisabledAt       *Location         `json:"disabledAt,omitempty"`
	Disabled         *bool             `json:"disabled"`
	Exclusive        bool              `json:"exclusive"`
	Unsupported      bool              `json:"unsupported"`
	Limits           []AnalysisLimit   `json:"limits"`
}
type Facts struct {
	Version  int    `json:"version"`
	Compiler string `json:"compiler"`
	Tests    []Fact `json:"tests"`
	// UnrecognizedTestImports names modules a `test` binding was imported
	// from when none came from @playwright/test or @9l/playwright.
	UnrecognizedTestImports []string `json:"unrecognizedTestImports,omitempty"`
	// HazardsTruncated marks a file whose hazards exceeded their own budget;
	// the remaining ones were dropped.
	HazardsTruncated bool              `json:"hazardsTruncated,omitempty"`
	HelperSources    map[string]string `json:"helperSources,omitempty"`
}
type Finding struct {
	Fingerprint    string        `json:"fingerprint"`
	Origin         FindingOrigin `json:"origin"`
	Status         string        `json:"status,omitempty"`
	Rule           string        `json:"rule"`
	Classification string        `json:"classification"`
	Dimension      string        `json:"dimension"`
	Location
	// Site is the test's call site when the finding is inside a helper the
	// test calls; the location is then the helper's own line.
	Site        *Location `json:"site,omitempty"`
	Requirement string    `json:"requirement,omitempty"`
	Outcome     string    `json:"outcome,omitempty"`
	Message     string    `json:"message"`
	Suggestion  string    `json:"suggestion"`
	// Code is the specific reason for analysis limits and unmapped outcomes,
	// and the rule itself for most other findings.
	Code string `json:"code"`
	// An early exit is diagnosed at the exit but scoped to its controlling path.
	originLocation *Location
}

// AssertionSummary counts the recognized assertions credited to a test:
// matchers in its body and in the helpers resolved from it, and
// marked assertion helper calls. Caught probes are not counted. It shows what
// was recognized beside any analysis limit, such as an unresolved helper whose
// own assertions stay unknown; it is not a measure of adequacy.
type AssertionSummary struct {
	Count int `json:"count"`
	// Matchers are the distinct matcher names, sorted: names from the pinned
	// Playwright API, "custom" for any other matcher, "assertion-helper"
	// for a marked helper call and "target:" names for target assertions.
	Matchers []string          `json:"matchers"`
	Helpers  []HelperAssertion `json:"helpers,omitempty"`
}

type HelperAssertion struct {
	Location
	Site    *Location `json:"site"`
	Matcher string    `json:"matcher"`
}
type Test struct {
	Location
	Title        string            `json:"title,omitempty"`
	Requirements []string          `json:"requirements"`
	Dimensions   map[string]string `json:"dimensions"`
	Assertions   AssertionSummary  `json:"assertions"`
	Findings     []Finding         `json:"findings"`
}
type Report struct {
	AgentProvenance    runner.ProvenanceAssessment `json:"agentProvenance"`
	Version            int                         `json:"version"`
	Policy             string                      `json:"policy"`
	HelperSources      map[string]string           `json:"helperSources,omitempty"`
	SourceSHA256       string                      `json:"sourceSHA256"`
	RequirementsSHA256 string                      `json:"requirementsSHA256,omitempty"`
	Compiler           string                      `json:"compiler"`
	Execution          string                      `json:"execution"`
	Completeness       string                      `json:"completeness"`
	Limits             []string                    `json:"limits"`
	// UnrecognizedTestImports names the modules this file imports `test`
	// from that assess does not recognise; its tests were not assessed.
	UnrecognizedTestImports []string `json:"unrecognizedTestImports,omitempty"`
	// Screens are the saved inspections the test IDs were checked against.
	Screens   []ScreenEvidence  `json:"screens,omitempty"`
	Tests     []Test            `json:"tests"`
	Resolved  []BaselineFinding `json:"resolved,omitempty"`
	truncated bool
}

func Decode(data []byte, target any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	if err := strictjson.Value(d); err != nil {
		return errors.New("invalid assessment JSON")
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("trailing assessment JSON")
	}
	d = json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		return errors.New("invalid assessment fields")
	}
	return nil
}

func ParseContract(data []byte) (Contract, error) {
	var c Contract
	if len(data) > 256<<10 || Decode(data, &c) != nil || c.Version != 1 || len(c.Requirements) == 0 || len(c.Requirements) > 128 {
		return c, errors.New("invalid requirement contract")
	}
	seen := map[string]bool{}
	outcomes := map[string]bool{}
	for _, r := range c.Requirements {
		if !identifier.MatchString(r.ID) || seen[r.ID] || len(r.Reference) == 0 || len(r.Reference) > 512 || len(r.Revision) == 0 || len(r.Revision) > 128 || len(r.ExpectedOutcomes) == 0 || len(r.ExpectedOutcomes) > 32 {
			return c, errors.New("invalid requirement definition")
		}
		seen[r.ID] = true
		for _, o := range r.ExpectedOutcomes {
			if !identifier.MatchString(o.ID) || outcomes[o.ID] || len(o.Description) == 0 || len(o.Description) > 1024 {
				return c, errors.New("invalid expected outcome")
			}
			outcomes[o.ID] = true
		}
	}
	return c, nil
}

func digest(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }

// Options adjust what a report contains and which syntax the source is read as.
type Options struct {
	// Titles includes literal test titles, which are source text, for local use.
	Titles bool
	// Path is the spec's file name. Its extension decides the parse; its
	// directory locates relative helpers and fixture modules. A JavaScript
	// extension (.js, .mjs, .cjs, .jsx) parses the source as Playwright loads
	// it, where TypeScript-only syntax is a typescript-in-javascript failure.
	// Any other extension, or no path, parses as TSX. Suites use each file's
	// own path.
	Path string
	// SourceRoot, when supplied, is the absolute, canonical directory within
	// which relative helper and fixture imports may resolve.
	SourceRoot string
	// Screens are saved `9l inspect --format json` results; with them, the
	// test IDs target tests use are checked against what the screens show.
	Screens *Screens
}

// JavaScript reports whether Playwright loads a file at path as JavaScript,
// without the TypeScript transform.
func JavaScript(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".js", ".mjs", ".cjs", ".jsx":
		return true
	}
	return false
}

// Assess uses a bounded owned helper, forwarding only PATH. Source and contract
// prose remain in memory; output contains hashes, identifiers and locations,
// plus literal test titles only when requested. A nil contract skips the
// requirement and outcome mapping checks.
func Assess(ctx context.Context, source, contract []byte, opts Options) (Report, error) {
	var empty Report
	var c Contract
	if contract != nil {
		var err error
		if c, err = ParseContract(contract); err != nil {
			return empty, err
		}
	}
	if len(source) == 0 || len(source) > MaxSource || !utf8.Valid(source) {
		return empty, errors.New("source exceeds assessment limit or is empty")
	}
	parser, cleanup, err := materializeParser(ctx)
	if err != nil {
		return empty, diagnostic("parser-unavailable")
	}
	defer cleanup()
	report, _, err := assessWithHelper(ctx, source, contract, c, opts, parser, fileTimeout)
	if err == nil {
		err = fingerprintFindings(&report, opts.Path)
	}
	return report, err
}

func assessWithHelper(parent context.Context, source, contract []byte, c Contract, opts Options, parser string, timeout time.Duration) (Report, outcomeMappings, error) {
	var empty Report
	// One budget for the file, however many analyzer runs it takes: the
	// spec, its fixture modules and the spec again.
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	request := helperRequest{Source: string(source), Titles: opts.Titles, JavaScript: JavaScript(opts.Path), SourceRoot: opts.SourceRoot}
	if opts.Path != "" {
		request.Path, _ = filepath.Abs(opts.Path)
	}
	raw, err := analyze(ctx, request, parser, timeout)
	if err != nil {
		return empty, nil, err
	}
	var facts Facts
	if Decode(raw, &facts) != nil || !validFacts(facts, source, opts.Titles) {
		return empty, nil, diagnostic("invalid-evidence")
	}
	// A spec whose only `test` comes from a local module may import a
	// createTargetTest fixture declared there. Read each such module beside
	// the spec and, when it is one, assess the spec again knowing that.
	var read []readFixture
	if len(facts.UnrecognizedTestImports) > 0 && opts.Path != "" {
		modules, fixtures, err := targetModules(ctx, opts.Path, opts.SourceRoot, facts.UnrecognizedTestImports, parser, timeout)
		if err != nil {
			return empty, nil, err
		}
		if len(modules) > 0 {
			read = fixtures
			request.TargetModules = modules
			if raw, err = analyze(ctx, request, parser, timeout); err != nil {
				return empty, nil, err
			}
			facts = Facts{}
			if Decode(raw, &facts) != nil || !validFacts(facts, source, opts.Titles) {
				return empty, nil, diagnostic("invalid-evidence")
			}
		}
	}
	report, mapped := build(source, contract, c, facts)
	if opts.Screens != nil {
		applyScreens(&report, facts, opts.Screens)
	}
	// The credit then depends on files beside the spec: name each and its
	// digest, so the report says what it was computed from.
	for _, fixture := range read {
		report.Limits = append(report.Limits, fmt.Sprintf("target-fixture-module %s: read %s (sha256 %s); its tests are assessed as target tests only while this module and the spec load only recognized passive local code or fixtures.", fixture.specifier, fixture.path, fixture.sha256))
	}
	return report, mapped, nil
}

// readFixture records a fixture module whose contents decided the credit.
type readFixture struct {
	specifier, path, sha256 string
}

type helperRequest struct {
	Path          string                  `json:"path,omitempty"`
	SourceRoot    string                  `json:"sourceRoot,omitempty"`
	Source        string                  `json:"source"`
	Titles        bool                    `json:"titles"`
	JavaScript    bool                    `json:"javascript"`
	Exports       bool                    `json:"exports,omitempty"`
	TargetModules map[string]targetModule `json:"targetModules,omitempty"`
}

// targetModule is what a fixture module's exported `test` is: a
// createTargetTest fixture, and whether its `app` is still the target app.
type targetModule struct {
	App bool `json:"app"`
	// Aliases are the module's Android controls aliases tied to on-screen
	// copy, by name, with the hazard code they carry.
	Aliases map[string]string `json:"aliases,omitempty"`
}

// validTargetModule bounds what a fixture module may report back.
func validTargetModule(m targetModule) bool {
	if len(m.Aliases) > 256 {
		return false
	}
	for name, code := range m.Aliases {
		if !aliasName.MatchString(name) || (code != "copy-alias" && code != "partial-copy-alias" && code != "data-alias") {
			return false
		}
	}
	return true
}

var aliasName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)

// moduleExtensions are the source files a relative import may name.
var moduleExtensions = []string{".ts", ".tsx", ".mts", ".cts", ".js", ".mjs", ".cjs", ".jsx"}

// targetModules reads the relative modules a spec imports `test` from and
// returns those whose exported `test` is a createTargetTest fixture, with the
// file each was read from. Only a regular file within the source limit is
// read, and only its exports are analysed; a module that cannot be read or
// analysed is left out, so its tests stay unrecognized as before. A
// cancellation or timeout is returned, never mistaken for an unknown module.
func targetModules(ctx context.Context, specPath, sourceRoot string, specifiers []string, parser string, timeout time.Duration) (map[string]targetModule, []readFixture, error) {
	modules := map[string]targetModule{}
	var read []readFixture
	for _, specifier := range specifiers {
		if !strings.HasPrefix(specifier, "./") && !strings.HasPrefix(specifier, "../") {
			continue
		}
		if len(specifier) > 512 || strings.ContainsAny(specifier, `\?#:`) || strings.ContainsFunc(specifier, func(r rune) bool { return r < ' ' || r == 0x7f }) {
			continue
		}
		base := filepath.Join(filepath.Dir(specPath), filepath.FromSlash(specifier))
		if !sourceWithinRoot(sourceRoot, base) {
			continue
		}
		path, source := readModule(base, sourceRoot)
		if source == nil {
			continue
		}
		raw, err := analyze(ctx, helperRequest{Source: string(source), JavaScript: JavaScript(path), Exports: true}, parser, timeout)
		var failure *Error
		if errors.As(err, &failure) && (failure.Code == "cancelled" || failure.Code == "timeout") {
			return nil, nil, err
		}
		if err != nil {
			continue
		}
		var exported struct {
			Version    int           `json:"version"`
			Compiler   string        `json:"compiler"`
			TargetTest *targetModule `json:"targetTest"`
		}
		if Decode(raw, &exported) != nil || exported.Version != helperVersion || exported.Compiler != parserVersion || exported.TargetTest == nil || !validTargetModule(*exported.TargetTest) {
			continue
		}
		modules[specifier] = *exported.TargetTest
		read = append(read, readFixture{specifier: specifier, path: filepath.ToSlash(path), sha256: digest(source)})
	}
	return modules, read, nil
}

// readModule accepts only an unambiguous ordinary relative fixture import.
// Keep its candidate rules aligned with the helper's sourceLoader.
func readModule(base, sourceRoot string) (string, []byte) {
	candidates := []string{}
	extension := filepath.Ext(base)
	if slices.Contains(moduleExtensions, extension) {
		candidates = append(candidates, base)
		for _, replacement := range map[string][]string{".js": {".ts", ".tsx"}, ".jsx": {".tsx"}, ".mjs": {".mts"}, ".cjs": {".cts"}}[extension] {
			candidates = append(candidates, strings.TrimSuffix(base, extension)+replacement)
		}
	} else {
		if _, err := os.Lstat(filepath.Join(base, "package.json")); extension != "" || !errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		for _, suffix := range moduleExtensions {
			candidates = append(candidates, base+suffix, filepath.Join(base, "index"+suffix))
		}
	}
	var selected string
	var selectedInfo os.FileInfo
	for _, candidate := range candidates {
		info, err := os.Lstat(candidate)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || selected != "" || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > MaxSource {
			return "", nil
		}
		selected, selectedInfo = candidate, info
	}
	if selected == "" {
		return "", nil
	}
	resolved, err := filepath.EvalSymlinks(selected)
	if err != nil || !sourceWithinRoot(sourceRoot, resolved) {
		return "", nil
	}
	file, err := os.Open(resolved)
	if err != nil {
		return "", nil
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(opened, selectedInfo) || !opened.Mode().IsRegular() {
		return "", nil
	}
	source, err := io.ReadAll(io.LimitReader(file, MaxSource+1))
	if err != nil || len(source) == 0 || len(source) > MaxSource || !utf8.Valid(source) {
		return "", nil
	}
	return selected, source
}

func sourceWithinRoot(root, file string) bool {
	if root == "" {
		return true
	}
	relative, err := filepath.Rel(root, file)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// analyze is runHelper, a variable so a test can decide what each run meets.
var analyze = runHelper

// runHelper runs the analyzer once on a request and returns its output, or
// the diagnostic for why it produced none.
func runHelper(parent context.Context, request helperRequest, parser string, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	input, _ := json.Marshal(request)
	// Windows command lines are limited to 32,767 UTF-16 code units. Keep
	// the embedded analyzer in an owned file instead of passing its source as
	// a large -e argument; only trusted code is materialized or executed.
	scratch, err := reclaim.New(ctx, reclaim.Analyzer)
	if err != nil {
		return nil, diagnostic("parser-unavailable")
	}
	defer scratch.Close()
	helperDir := scratch.Path
	helper := filepath.Join(helperDir, "analyzer.cjs")
	if err := os.WriteFile(helper, []byte(analyzer+"\nmain(process.argv[2]);"), 0600); err != nil {
		return nil, diagnostic("parser-unavailable")
	}
	command := exec.Command("node", helper, parser)
	command.Env = []string{}
	if path, ok := os.LookupEnv("PATH"); ok {
		command.Env = append(command.Env, "PATH="+path)
	}
	command.Stdin = bytes.NewReader(input)
	output := &boundedOutput{cancel: cancel}
	command.Stdout = output
	command.Stderr = io.Discard
	err = runner.RunOwnedCommand(ctx, command)
	if output.overflow {
		return nil, diagnostic("output-limit")
	}
	if parent.Err() != nil {
		if errors.Is(parent.Err(), context.DeadlineExceeded) {
			return nil, diagnostic("timeout")
		}
		return nil, diagnostic("cancelled")
	}
	if ctx.Err() != nil {
		return nil, diagnostic("timeout")
	}
	if errors.Is(err, exec.ErrNotFound) {
		return nil, diagnostic("node-unavailable")
	}
	if err != nil {
		var failure struct {
			Version int    `json:"version"`
			Error   string `json:"error"`
		}
		if Decode(output.Bytes(), &failure) == nil && failure.Version == helperVersion {
			switch failure.Error {
			case "parser-unavailable", "syntax", "typescript-in-javascript", "annotation", "limit", "helper-failed":
				return nil, diagnostic(failure.Error)
			}
		}
		return nil, diagnostic("helper-failed")
	}
	return output.Bytes(), nil
}

type boundedOutput struct {
	buffer   bytes.Buffer
	cancel   context.CancelFunc
	limit    int
	overflow bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	limit := b.limit
	if limit == 0 {
		limit = 1 << 20
	}
	if b.buffer.Len()+len(p) > limit {
		b.overflow = true
		b.cancel()
		return 0, errors.New("assessment output limit")
	}
	return b.buffer.Write(p)
}

func (b *boundedOutput) Bytes() []byte { return b.buffer.Bytes() }

var moduleName = regexp.MustCompile(`^(?:[@A-Za-z0-9._/-]{1,214}|\(unnamed module\))$`)

var sourceDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

var matcherName = regexp.MustCompile(`^(?:to[A-Z][A-Za-z]{0,62}|target:to(?:BeVisible|BeHidden|HaveText|HaveState|HaveError|HaveKeyboard)|custom|assertion-helper)$`)
var guardContext = regexp.MustCompile(`^[ -~]{1,120}$`)

func validFacts(f Facts, source []byte, titles bool) bool {
	if f.Version != helperVersion || f.Compiler != parserVersion || f.Tests == nil || len(f.Tests) > 256 || len(f.UnrecognizedTestImports) > 8 || len(f.UnrecognizedTestImports) > 0 && len(f.Tests) > 0 {
		return false
	}
	for _, module := range f.UnrecognizedTestImports {
		if !moduleName.MatchString(module) {
			return false
		}
	}
	if len(f.HelperSources) > 16 {
		return false
	}
	for name, hash := range f.HelperSources {
		if len(name) == 0 || len(name) > 2048 || strings.ContainsAny(name, `\:`) || strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || r == 0x7f }) ||
			filepath.IsAbs(name) || filepath.ToSlash(filepath.Clean(name)) != name ||
			!slices.Contains(moduleExtensions, filepath.Ext(name)) || !sourceDigest.MatchString(hash) {
			return false
		}
	}
	lines := strings.Split(sourceLineEndings.Replace(string(source)), "\n")
	valid := func(p Location) bool {
		return p.Source == "" && validSpan(p, len(lines)) && p.Line > 0 && p.Line <= len(lines) && p.Column > 0 && p.Column <= len(lines[p.Line-1])+1
	}
	validSite := func(p Location, site *Location) bool {
		if site != nil && !valid(*site) {
			return false
		}
		if p.Source == "" {
			return valid(p)
		}
		_, known := f.HelperSources[p.Source]
		return site != nil && known && validSpan(p, MaxSource) && p.Line > 0 && p.Line <= MaxSource && p.Column > 0 && p.Column <= MaxSource+1
	}
	ids := func(values []string) bool {
		seen := map[string]bool{}
		for _, id := range values {
			if !identifier.MatchString(id) || seen[id] {
				return false
			}
			seen[id] = true
		}
		return len(values) <= 128
	}
	seen, modifiers := map[Location]bool{}, map[Location]bool{}
	total, hazards := 0, 0
	for _, t := range f.Tests {
		if !valid(t.Location) || seen[coordinates(t.Location)] || t.Requirements == nil || t.Assertions == nil || t.Sleeps == nil || t.Hazards == nil || t.ConditionalSkips == nil || len(t.ConditionalSkips) > 16 || t.AfterHookFails == nil || len(t.AfterHookFails) > 16 || t.EarlyExits == nil || t.Disabled == nil ||
			(!titles && t.Title != "") || len(t.Title) > 1024 || !utf8.ValidString(t.Title) || !ids(t.Requirements) || t.Limits == nil || len(t.Limits) > len(analysisLimits) || t.Unsupported != (len(t.Limits) > 0) {
			return false
		}
		seen[coordinates(t.Location)] = true
		if (*t.Disabled != (t.DisabledAt != nil)) || (t.DisabledAt != nil && !valid(*t.DisabledAt)) {
			return false
		}
		codes := map[string]bool{}
		for _, limit := range t.Limits {
			if !validSite(limit.Location, limit.Site) || analysisLimits[limit.Code] == "" || codes[limit.Code] {
				return false
			}
			codes[limit.Code] = true
		}
		credited := 0
		for _, a := range t.Assertions {
			if !validSite(a.Location, a.Site) || !ids(a.Outcomes) || !matcherName.MatchString(a.Matcher) {
				return false
			}
			if !a.Caught {
				credited++
			}
		}
		exits := map[Location]bool{}
		for _, e := range t.EarlyExits {
			if !valid(e.Location) || !valid(e.Origin) || e.Origin.SpanSHA256 == "" || e.Origin.EndLine != e.EndLine ||
				e.Origin.Line > e.Line || (e.Origin.Line == e.Line && e.Origin.Column > e.Column) ||
				exits[coordinates(e.Location)] || (e.Kind != "return" && e.Kind != "break") ||
				!guardContext.MatchString(e.Condition) || e.Assertions < 1 || e.Assertions > credited {
				return false
			}
			exits[coordinates(e.Location)] = true
		}
		for _, p := range t.Sleeps {
			if !validSite(p.Location, p.Site) {
				return false
			}
		}
		if t.TestIDs == nil || len(t.TestIDs) > 128 {
			return false
		}
		usedIDs := map[string]bool{}
		for _, id := range t.TestIDs {
			if !validSite(id.Location, id.Site) || !screenTestID.MatchString(id.ID) || usedIDs[id.ID] {
				return false
			}
			usedIDs[id.ID] = true
		}
		hazards += len(t.Hazards)
		for _, h := range t.Hazards {
			if !validSite(h.Location, h.Site) || hazardRules[h.Kind].rule == "" {
				return false
			}
		}
		applied := map[Location]bool{}
		for _, p := range t.ConditionalSkips {
			if !valid(p.Location) || applied[coordinates(p.Location)] {
				return false
			}
			applied[coordinates(p.Location)] = true
			modifiers[coordinates(p.Location)] = true
		}
		for _, p := range t.AfterHookFails {
			if !valid(p.Location) || applied[coordinates(p.Location)] {
				return false
			}
			applied[coordinates(p.Location)] = true
			modifiers[coordinates(p.Location)] = true
		}
		total += len(t.Assertions) + len(t.Sleeps) + len(t.Limits) + len(t.EarlyExits)
	}
	// A shared suite modifier counts once, however many tests it applies to.
	// A truncated file spent the whole hazard budget.
	return total+len(modifiers) <= 2048 && hazards <= maxHazards && (!f.HazardsTruncated || hazards == maxHazards)
}

// Build derives findings from parsed facts. A nil contract means none was
// supplied: requirement references stay unchecked and purpose stays unknown.
func Build(source, contract []byte, c Contract, facts Facts) Report {
	report, _ := build(source, contract, c, facts)
	return report
}

type outcomeMapping struct {
	requirement, outcome string
}

type outcomeMappings map[outcomeMapping]bool

func assertionOutcomes(assertions []Assertion) map[string]bool {
	outcomes := map[string]bool{}
	for _, assertion := range assertions {
		if !assertion.Caught {
			for _, outcome := range assertion.Outcomes {
				outcomes[outcome] = true
			}
		}
	}
	return outcomes
}

// enabledOutcomeMappings returns only contract pairs mapped by tests that
// can lend coverage. After-hook modifiers follow the test body, so only
// pre-execution conditional skips exclude coverage.
func enabledOutcomeMappings(tests []Fact, requirements map[string]Requirement) outcomeMappings {
	mapped := outcomeMappings{}
	for _, fact := range tests {
		if len(fact.Requirements) == 0 || (fact.Disabled != nil && *fact.Disabled) ||
			slices.ContainsFunc(fact.ConditionalSkips, func(skip ConditionalSkip) bool { return !skip.AfterExecution }) {
			continue
		}
		own := assertionOutcomes(fact.Assertions)
		for _, id := range fact.Requirements {
			for _, outcome := range requirements[id].ExpectedOutcomes {
				if own[outcome.ID] {
					mapped[outcomeMapping{id, outcome.ID}] = true
				}
			}
		}
	}
	return mapped
}

func build(source, contract []byte, c Contract, facts Facts) (Report, outcomeMappings) {
	report := Report{AgentProvenance: runner.UnknownAgentProvenance(), Version: ReportVersion, Policy: Policy, SourceSHA256: digest(source), HelperSources: facts.HelperSources, Compiler: facts.Compiler, Execution: "not_run", Completeness: "partial", Tests: []Test{}, Limits: []string{
		"Named test/expect imports, createTargetTest declarations and inline tests only; dynamic generation, custom fixtures and helper assertions may be omitted.",
		"Outcome annotations are reviewed coverage claims, not semantic or behavioral proof. Source-only assessment cannot establish correctness.",
		"No test, configuration or application module is executed. Runtime evidence requires a separate attributed control experiment.",
	}}
	if len(facts.UnrecognizedTestImports) > 0 {
		report.UnrecognizedTestImports = facts.UnrecognizedTestImports
		report.Limits = append(report.Limits, "unrecognized-test-import "+strings.Join(facts.UnrecognizedTestImports, ", ")+": this file imports `test` from a module assess does not recognise, so its tests were not assessed. assess recognises @playwright/test, @9l/playwright, and a uniquely resolved relative module that declares and exports `test` with createTargetTest.")
	}
	if len(facts.Tests) == 0 && len(facts.UnrecognizedTestImports) == 0 {
		report.Limits = append(report.Limits, NoTestsLimit)
	}
	if facts.HazardsTruncated {
		report.truncated = true
		report.Limits = append(report.Limits, "More than 512 debugging-leftover and fragile-selector findings: the rest were not reported.")
	}
	checked := contract != nil
	if checked {
		report.RequirementsSHA256 = digest(contract)
	} else {
		report.Limits = append(report.Limits, "No requirement contract was supplied; requirement and outcome mapping checks were not run.")
	}
	requirements := map[string]Requirement{}
	for _, r := range c.Requirements {
		requirements[r.ID] = r
	}
	var mapped outcomeMappings
	if checked {
		mapped = enabledOutcomeMappings(facts.Tests, requirements)
	}
	for _, fact := range facts.Tests {
		t := Test{Location: fact.Location, Title: fact.Title, Requirements: fact.Requirements, Dimensions: map[string]string{"purpose": "unknown", "intentAlignment": "unknown", "assertionAdequacy": "unknown", "runtimeEvidence": "unknown", "engineeringQuality": "unknown"}, Findings: []Finding{}}
		add := func(rule, classification, dimension, requirement, outcome, message, suggestion string, loc Location) {
			t.Findings = append(t.Findings, Finding{Rule: rule, Classification: classification, Dimension: dimension, Location: loc, Requirement: requirement, Outcome: outcome, Message: message, Suggestion: suggestion, Code: rule})
			if classification == "demonstrated" || classification == "suspected" {
				t.Dimensions[dimension] = "concern"
			}
		}
		for _, limit := range fact.Limits {
			add("analysis-limit", "unsupported", "assertionAdequacy", "", "", analysisLimits[limit.Code], "Review the unsupported syntax and related helpers manually.", limit.Location)
			t.Findings[len(t.Findings)-1].Code = limit.Code
			t.Findings[len(t.Findings)-1].Site = limit.Site
		}
		for _, exit := range fact.EarlyExits {
			noun := "assertions"
			if exit.Assertions == 1 {
				noun = "assertion"
			}
			message := fmt.Sprintf("This %s on the %q path can bypass %d later recognized %s. Use test.skip(condition, reason) or a 9l-partial annotation.",
				exit.Kind, exit.Condition, exit.Assertions, noun)
			add("vacuous-path", "suspected", "assertionAdequacy", "", "", message,
				"Use test.skip(condition, reason) when the test cannot run, or add a 9l-partial annotation on this path when it checks only part of the intended behavior.", exit.Location)
			finding := &t.Findings[len(t.Findings)-1]
			finding.Code = "early-" + exit.Kind + "-skips-assertions"
			finding.originLocation = &exit.Origin
		}
		// Without a contract, references are reported but cannot be checked.
		references := fact.Requirements
		if !checked {
			references = nil
		}
		known := len(references) > 0
		var own map[string]bool
		if known {
			own = assertionOutcomes(fact.Assertions)
		}
		for _, id := range references {
			r, ok := requirements[id]
			if !ok {
				known = false
				add("unknown-requirement", "unsupported", "purpose", id, "", "The requirement reference is absent from the supplied contract.", "Supply the independently reviewed requirement.", fact.Location)
				continue
			}
			checks := false
			for _, o := range r.ExpectedOutcomes {
				checks = checks || own[o.ID]
			}
			for _, o := range r.ExpectedOutcomes {
				if !checks {
					add("unmapped-outcome", "suspected", "intentAlignment", id, o.ID, "The test references the requirement but maps none of its outcomes; helpers may protect it.", "Map an assertion in this test to an outcome of the requirement, or reference the requirement it checks.", fact.Location)
					t.Findings[len(t.Findings)-1].Code = CodeMapsNoOutcome
				} else if !mapped[outcomeMapping{id, o.ID}] && !own[o.ID] {
					add("unmapped-outcome", "suspected", "intentAlignment", id, o.ID, "A required outcome has no declared direct assertion mapping in an enabled test of this file that references the requirement; helpers or other files may protect it.", "Review the gap and map an assertion in this file that checks this outcome.", fact.Location)
					t.Findings[len(t.Findings)-1].Code = CodeUnmappedInFile
				}
			}
		}
		if known {
			t.Dimensions["purpose"] = "supported"
		}
		// Even complete declared mappings leave semantic alignment unknown. A
		// caught matcher cannot fail the test, so it is not an assertion here.
		credited, probes := 0, 0
		matchers := map[string]bool{}
		for _, a := range fact.Assertions {
			if a.Caught {
				probes++
			} else {
				credited++
				matchers[a.Matcher] = true
			}
		}
		t.Assertions = AssertionSummary{Count: credited, Matchers: make([]string, 0, len(matchers))}
		for matcher := range matchers {
			t.Assertions.Matchers = append(t.Assertions.Matchers, matcher)
		}
		sort.Strings(t.Assertions.Matchers)
		for _, a := range fact.Assertions {
			if a.Source != "" && !a.Caught {
				t.Assertions.Helpers = append(t.Assertions.Helpers, HelperAssertion{Location: a.Location, Site: a.Site, Matcher: a.Matcher})
			}
		}
		if credited == 0 && !fact.Unsupported {
			message := "No direct expect matcher or target assertion was recognized; helper assertions remain unknown."
			if probes > 0 {
				message = "Every recognized matcher has its failure caught, so none can fail the test; helper assertions remain unknown."
			}
			add("no-direct-assertion", "suspected", "assertionAdequacy", "", "", message, "Inspect helpers and add an attributable assertion for the requirement.", fact.Location)
		}
		for _, a := range fact.Assertions {
			if a.Caught {
				add("caught-assertion", "informational", "assertionAdequacy", "", "", "This matcher's failure is caught (by .catch, a .then rejection handler, Promise.allSettled or a try/catch that does not rethrow), so it cannot fail the test; it is read as a conditional probe, not an assertion.", "If the test relies on this check, let its failure propagate; otherwise assert the expected state after the probe.", a.Location)
				t.Findings[len(t.Findings)-1].Site = a.Site
			}
			if a.Unawaited {
				add("unawaited-assertion", "suspected", "engineeringQuality", "", "", "A recognized asynchronous assertion is neither directly awaited nor returned.", "Await or return the assertion, or verify how its promise is consumed.", a.Location)
				t.Findings[len(t.Findings)-1].Site = a.Site
			}
		}
		for _, p := range fact.Sleeps {
			if p.Poll {
				add("fixed-wait", "informational", "engineeringQuality", "", "", "This waitForTimeout is the step of a polling loop bounded by a deadline, not a sleep before a check.", "Prefer expect.poll or expect(...).toPass where the loop only reads the page.", p.Location)
				t.Findings[len(t.Findings)-1].Code = CodePollStep
				t.Findings[len(t.Findings)-1].Site = p.Site
				continue
			}
			add("fixed-wait", "demonstrated", "engineeringQuality", "", "", "A waitForTimeout call is present; timing alone does not prove readiness.", "Prefer an observable readiness condition where applicable.", p.Location)
			t.Findings[len(t.Findings)-1].Site = p.Site
		}
		// A fixed wait directly followed by an absence assertion passes when the
		// application is merely slow, so it can hide the defect it should catch.
		for _, next := range fact.Assertions {
			if next.Absence && next.AfterWait && !next.Caught {
				add("absence-after-wait", "suspected", "assertionAdequacy", "", "", "The first recognized assertion after a fixed wait checks that something is absent or did not happen; if the application is merely slow, it passes without the outcome having occurred.", "Assert a positive completion signal first, such as the response, a confirmation or the final URL, then check the absence.", next.Location)
				t.Findings[len(t.Findings)-1].Site = next.Site
			}
		}
		for _, h := range fact.Hazards {
			r := hazardRules[h.Kind]
			add(r.rule, r.classification, "engineeringQuality", "", "", r.message, r.suggestion, h.Location)
			t.Findings[len(t.Findings)-1].Site = h.Site
			t.Findings[len(t.Findings)-1].Code = h.Kind
		}
		if fact.Exclusive {
			add("exclusive-test", "demonstrated", "engineeringQuality", "", "", "A syntactic test.only call is present; check whether it limits suite execution.", "Remove an active only before running the complete suite.", fact.Location)
		}
		if fact.Disabled != nil && *fact.Disabled {
			origin := fact.Location
			if fact.DisabledAt != nil {
				origin = *fact.DisabledAt
			}
			add("disabled-test", "demonstrated", "engineeringQuality", "", "", "A syntactic test.skip/test.fixme declaration, unconditional suite modifier or enclosing skipped/fixme suite is present.", "Review why the test is disabled before relying on it to protect the requirement.", origin)
		}
		for _, p := range fact.ConditionalSkips {
			if p.AfterExecution {
				if p.Environment {
					add("environment-skip", "suspected", "engineeringQuality", "", "", "An after-hook test.skip/test.fixme modifier depends on an environment variable; it runs after the test body, so a skipped status does not mean the body did not run.", "Confirm the hook's effect and assess coverage from the test body assertions.", p.Location)
				} else {
					add("conditional-skip", "informational", "engineeringQuality", "", "", "An after-hook test.skip/test.fixme modifier may conditionally mark the test skipped, but it runs after the test body.", "Confirm the hook's effect and assess coverage from the test body assertions.", p.Location)
				}
				continue
			}
			if p.Environment {
				add("environment-skip", "suspected", "engineeringQuality", "", "", "A test.skip/test.fixme modifier applying to this test's suite depends on an environment variable; the test may not run in some environments, such as CI.", "Confirm which environments skip it and that at least one required run still executes this test.", p.Location)
				continue
			}
			add("conditional-skip", "informational", "engineeringQuality", "", "", "A conditional or after-hook test.skip/test.fixme modifier applies to this test's suite; whether it skips this test is not evaluated.", "Confirm the condition and reason; while it holds, this test does not protect the requirement.", p.Location)
		}
		// Unlike an after-hook skip, an after-hook test.fail() changes the
		// verdict of a failed test: Playwright 1.61.1 through 1.66.0 count it
		// as expected and the run exits 0, so a real failure reports green.
		// Only an unconditional afterEach call is demonstrated; a condition, a
		// branch or an afterAll hook leaves whether it applies unevaluated.
		for _, p := range fact.AfterHookFails {
			if p.Conditional {
				add("after-hook-fail", "suspected", "engineeringQuality", "", "", "A test.fail() modifier in an afterEach/afterAll hook whose application to this test is not evaluated — a condition, an enclosing branch, or an afterAll hook that follows only the group's last test; when it applies, Playwright 1.61.1 through 1.66.0 count a failed test as an expected failure and the run exits 0, so a real failure is reported green.", "Declare the expected failure on the test (test.fail('title', ...)) or at the start of its body, or remove it; read 9l's receipt, which marks runtime expected failures, rather than Playwright's exit code.", p.Location)
				continue
			}
			add("after-hook-fail", "demonstrated", "engineeringQuality", "", "", "An unconditional test.fail() modifier in an afterEach hook applies to this test after its body has run; Playwright 1.61.1 through 1.66.0 then count a failed test as an expected failure and the run exits 0, so a real failure is reported green.", "Declare the expected failure on the test (test.fail('title', ...)) or at the start of its body, or remove it; read 9l's receipt, which marks runtime expected failures, rather than Playwright's exit code.", p.Location)
		}
		report.Tests = append(report.Tests, t)
	}
	return report, mapped
}
