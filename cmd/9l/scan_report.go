package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"

	"github.com/Quality-Max/9lives-runner/internal/browsercheck"
	"github.com/Quality-Max/9lives-runner/internal/report/junit"
	"github.com/Quality-Max/9lives-runner/internal/report/sarif"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

// One scan gives one scanresult.Document. The JSON result is that document and
// the JUnit and SARIF files are rendered from it, so they cannot disagree.

// scanHeader is what the engine adds to the helper's result.
type scanHeader struct {
	Version int             `json:"version"`
	Tool    scanresult.Tool `json:"tool"`
	scanresult.Decision
	Summary     scanresult.Summary `json:"summary"`
	Limitations []string           `json:"limitations"`
	Scope       scanresult.Scope   `json:"scope"`
}

// scanHeaderFields are the members only the engine writes. A helper result
// that brings its own could override the verdict or the accounting.
var scanHeaderFields = []string{"version", "tool", "verdict", "verdictReasons", "policy", "summary", "limitations", "scope"}

// Defaults of the browser helper, stated in the scope of a result.
const (
	defaultViewportWidth  = 1366
	defaultViewportHeight = 900
)

// scope states what was asked for, with the defaults filled in.
func (a scanArguments) scope() scanresult.Scope {
	scope := scanresult.Scope{
		Viewport:      scanresult.Viewport{Width: defaultViewportWidth, Height: defaultViewportHeight},
		MaxLinks:      50,
		Authenticated: a.StorageStatePath != "",
		Compared:      len(a.Baseline) > 0,
	}
	if a.Viewport != nil {
		scope.Viewport = scanresult.Viewport{Width: a.Viewport.Width, Height: a.Viewport.Height}
	}
	if a.MaxLinks != nil {
		scope.MaxLinks = *a.MaxLinks
	}
	if a.WeightBudget != nil {
		raw, _ := json.Marshal(a.WeightBudget)
		_ = json.Unmarshal(raw, &scope.WeightBudget)
	}
	return scope
}

func (d scanDecision) header(scope scanresult.Scope, checks []scanresult.Check, findings *scanresult.FindingCounts) scanHeader {
	return scanHeader{
		Version:     scanresult.Version,
		Tool:        scanresult.Tool{Name: "9l", Version: version, BrowserCheckProtocol: browsercheck.ProtocolVersion},
		Decision:    d.Decision,
		Summary:     scanresult.Summary{Checks: scanresult.CountChecks(checks), Findings: findings},
		Limitations: d.limitations(checks, findings),
		Scope:       scope,
	}
}

// limitations say what the result does not establish, whatever its verdict.
func (d scanDecision) limitations(checks []scanresult.Check, findings *scanresult.FindingCounts) []string {
	lines := []string{"one cold page load in Chromium was observed; other pages, states and interactions were not"}
	if findings == nil {
		return append(lines, "the scan gave no usable result, so nothing is known about the page")
	}
	if d.Policy.FailOn == "" && !d.Policy.FailOnNew {
		lines = append(lines, "no policy was set, so findings were not judged")
	}
	for _, check := range checks {
		switch check.Status {
		case scanresult.Unfinished:
			lines = append(lines, check.Check+": incomplete, "+safeCoverageReason(check.Reason))
		case scanresult.NotRun:
			lines = append(lines, check.Check+": not run")
		}
		for _, limit := range check.Limits {
			lines = append(lines, check.Check+": "+limit)
		}
	}
	if findings.NotCompared != nil && *findings.NotCompared > 0 {
		lines = append(lines, fmt.Sprintf("%d baseline finding(s) were not compared, because their check did not fully run", *findings.NotCompared))
	}
	return lines
}

// document joins the decision and the helper's result, and reads the outcome
// back as the published contract. It fails when the result does not have that
// shape; nothing in it is then reported.
func (d scanDecision) document(scope scanresult.Scope, result json.RawMessage) (scanresult.Document, json.RawMessage, error) {
	var seen struct {
		Coverage scanresult.Coverage `json:"coverage"`
		Findings []json.RawMessage   `json:"findings"`
		Delta    *struct {
			New, Unchanged, Fixed, NotCompared []json.RawMessage
		} `json:"delta"`
	}
	if err := json.Unmarshal(result, &seen); err != nil {
		return scanresult.Document{}, nil, err
	}
	counts := &scanresult.FindingCounts{Total: len(seen.Findings)}
	if seen.Delta != nil {
		number := func(items []json.RawMessage) *int { count := len(items); return &count }
		counts.New, counts.Accepted = number(seen.Delta.New), number(seen.Delta.Unchanged)
		counts.Fixed, counts.NotCompared = number(seen.Delta.Fixed), number(seen.Delta.NotCompared)
	}
	joined, err := joinObjects(d.header(scope, seen.Coverage.Checks, counts), result)
	if err != nil {
		return scanresult.Document{}, nil, err
	}
	document, err := scanresult.Decode(joined)
	for index := range document.Coverage.Checks {
		if check := &document.Coverage.Checks[index]; check.Status == scanresult.Unfinished {
			check.Reason = safeCoverageReason(check.Reason)
		}
	}
	return document, joined, err
}

// emptyDocument stands in for the result of a scan that produced none, or one
// that contradicts itself, so a reader of the report sees INCOMPLETE rather
// than nothing or an earlier report. It has no findings or score, and is
// refused as a baseline.
func (d scanDecision) emptyDocument(scope scanresult.Scope, target string) (scanresult.Document, json.RawMessage) {
	coverage := scanresult.Coverage{}
	for _, check := range d.required {
		coverage.Checks = append(coverage.Checks, scanresult.Check{Check: check, Status: scanresult.Unfinished, Reason: "the scan produced no usable result"})
	}
	header := d.header(scope, coverage.Checks, nil)
	document := scanresult.Document{Version: header.Version, Tool: header.Tool, Decision: header.Decision, Summary: header.Summary,
		Limitations: header.Limitations, Scope: header.Scope, URL: displayURL(target), Checks: d.required, Coverage: coverage}
	raw, _ := json.Marshal(document)
	return document, raw
}

// joinObjects puts the members of head before those of the object in body,
// which keep their order and bytes.
func joinObjects(head any, body json.RawMessage) (json.RawMessage, error) {
	first, err := json.Marshal(head)
	if err != nil {
		return nil, err
	}
	var second map[string]json.RawMessage
	if err := json.Unmarshal(body, &second); err != nil || len(second) == 0 {
		return nil, errScanEvidence
	}
	start := slices.Index(body, '{')
	return slices.Concat(first[:len(first)-1], []byte(","), body[start+1:]), nil
}

// scanFiles are the report files of one scan, next to its --format output.
type scanFiles struct {
	files []scanFile
}

type scanFile struct {
	reportFile
	render func(scanresult.Document, json.RawMessage) ([]byte, error)
}

// add checks the path of one report file; an empty one that was not asked for
// is no file.
func (s *scanFiles) add(option, noun, path string, asked bool, render func(scanresult.Document, json.RawMessage) ([]byte, error)) error {
	if !asked {
		return nil
	}
	file, err := newReportFile(option, noun, ".scan-*", 0o644, path)
	if err == nil {
		s.files = append(s.files, scanFile{file, render})
	}
	return err
}

// newScanFiles reads --json, --junit and --sarif. They must name different
// files, and only --json may name the baseline, which it can replace.
func newScanFiles(paths map[string]string, asked map[string]bool, out, baseline string) (scanFiles, error) {
	var files scanFiles
	for _, each := range []struct {
		name, noun string
		render     func(scanresult.Document, json.RawMessage) ([]byte, error)
	}{
		{"json", "JSON file", func(_ scanresult.Document, raw json.RawMessage) ([]byte, error) { return indentedJSON(raw) }},
		{"junit", "XML file", func(document scanresult.Document, _ json.RawMessage) ([]byte, error) {
			return junit.RenderScan(document)
		}},
		{"sarif", "SARIF file", func(document scanresult.Document, _ json.RawMessage) ([]byte, error) { return sarif.Render(document) }},
	} {
		if err := files.add("--"+each.name, each.noun, paths[each.name], asked[each.name], each.render); err != nil {
			return files, err
		}
	}
	for index, file := range files.files {
		for _, other := range files.files[:index] {
			if samePath(file.path, other.path) {
				return files, errors.New(other.option + " and " + file.option + " name the same file")
			}
		}
		if out != "" && samePath(file.path, out) {
			return files, errors.New("--out and " + file.option + " name the same file")
		}
		if file.option != "--json" && baseline != "" && samePath(file.path, baseline) {
			return files, errors.New(file.option + " names the baseline")
		}
	}
	return files, nil
}

func (s scanFiles) prepare() error {
	for _, file := range s.files {
		if err := file.prepare(); err != nil {
			return err
		}
	}
	return nil
}

// write writes every file and returns the command's exit code. An incomplete
// scan does not replace its baseline.
func (s scanFiles) write(decision scanDecision, document scanresult.Document, raw json.RawMessage, baseline string, errOut io.Writer) int {
	code := decision.exitCode()
	for _, file := range s.files {
		if !decision.complete && baseline != "" && samePath(file.path, baseline) {
			fmt.Fprintf(errOut, "9l: %s names the baseline, which an incomplete scan does not replace\n", file.option)
			continue
		}
		content, err := file.render(document, raw)
		if err == nil {
			err = file.replace(content)
		}
		code = file.finished(err, code, errOut)
	}
	return code
}

// samePath reports whether two paths name one file, which need not exist yet.
func samePath(a, b string) bool {
	if sameFile(a, b) {
		return true
	}
	resolve := func(path string) string {
		if absolute, err := filepath.Abs(path); err == nil {
			path = absolute
		}
		if directory, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
			path = filepath.Join(directory, filepath.Base(path))
		}
		return path
	}
	return resolve(a) == resolve(b)
}
