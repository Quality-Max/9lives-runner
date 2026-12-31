package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/browsercheck"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

// Reading a scan result, whether the helper just returned it or a baseline
// file claims to be one. A document that contradicts itself is an error: no
// part of it can support a verdict or a comparison.

var errScanEvidence = errors.New("the scan result is malformed or contradicts itself")

type checkCoverage struct {
	Check    string   `json:"check"`
	Status   string   `json:"status"`
	Reason   string   `json:"reason,omitempty"`
	Limits   []string `json:"limits,omitempty"`
	Total    *int     `json:"total,omitempty"`
	Examined *int     `json:"examined,omitempty"`
}

type pageCoverage struct {
	Served      *bool `json:"served"`
	HTTPStatus  *int  `json:"httpStatus,omitempty"`
	Loaded      *bool `json:"loaded"`
	NetworkIdle *bool `json:"networkIdle"`

	Document *scanresult.MeasuredDocument `json:"document,omitempty"`
}

type scanCoverage struct {
	Complete *bool           `json:"complete"`
	Page     pageCoverage    `json:"page"`
	Checks   []checkCoverage `json:"checks"`
}

type scanFinding struct {
	ID       *string `json:"id"`
	Severity string  `json:"severity"`
	Category string  `json:"category"`
	Message  string  `json:"message"`
	Rule     string  `json:"rule"`
	Instance string  `json:"instance"`
}

// key identifies a finding within one result and its delta. Two findings can
// share an id, which ignores the case of a path, but never an instance.
func (f *scanFinding) key() string {
	if f.Instance != "" {
		return "instance " + f.Instance
	}
	return "id " + *f.ID
}

type scanFindingChange = scanresult.Change

type scanEvidence struct {
	Checks       []string        `json:"checks"`
	FindingCount *int            `json:"findingCount"`
	Findings     *[]*scanFinding `json:"findings"`
	Coverage     *scanCoverage   `json:"coverage"`
	Comparison   *scanComparison `json:"comparison"`
	Delta        *struct {
		New         *[]*scanFinding     `json:"new"`
		Unchanged   *[]*scanFinding     `json:"unchanged"`
		Fixed       *[]*scanFinding     `json:"fixed"`
		NotCompared []*scanFinding      `json:"notCompared"`
		Changed     []scanFindingChange `json:"changed"`
	} `json:"delta"`
}

// scanFieldNames are the fields read from a result. encoding/json matches
// names without regard to case and keeps the last of several, so another
// spelling of one could replace it.
var scanFieldNames = []string{
	"version", "tool", "verdict", "verdictReasons", "policy", "violations", "summary", "limitations", "scope", "url", "score", "checks", "coverage", "complete", "page", "served", "httpStatus", "loaded", "networkIdle",
	"check", "status", "reason", "limits", "total", "examined", "findingCount", "findings", "id", "severity", "category", "message", "delta", "new", "unchanged", "fixed", "notCompared",
	"rule", "instance", "changed", "previousSeverity", "previousMessage", "comparison", "context", "rules", "project", "route", "mapped", "unnamed", "scheme", "auth", "state", "label", "viewport", "width", "height", "settings", "maxLinks", "weightBudget", "baseline", "matchedBy", "document", "moved",
	"accepted", "debt", "expires", "observed", "metrics", "measuredOn", "compared", "values", "note", "name", "current", "exempted",
}

// unambiguousJSON returns the top-level fields of the one object in data. It
// refuses a repeated name at any depth and a case variant of a field above.
func unambiguousJSON(data []byte) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || fields == nil {
		return nil, errScanEvidence
	}
	type level struct {
		names map[string]bool // nil for an array
		value bool            // the next token is the value of a name
	}
	var stack []level
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return fields, nil
		}
		if err != nil {
			return nil, errScanEvidence
		}
		if delimiter, ok := token.(json.Delim); ok && (delimiter == '}' || delimiter == ']') {
			stack = stack[:len(stack)-1]
			continue
		}
		if len(stack) > 0 && stack[len(stack)-1].names != nil {
			top := &stack[len(stack)-1]
			if !top.value {
				name := token.(string)
				if top.names[name] || slices.ContainsFunc(scanFieldNames, func(field string) bool { return name != field && strings.EqualFold(name, field) }) {
					return nil, errScanEvidence
				}
				top.names[name], top.value = true, true
				continue
			}
			top.value = false
		}
		switch token {
		case json.Delim('{'):
			stack = append(stack, level{names: map[string]bool{}})
		case json.Delim('['):
			stack = append(stack, level{})
		}
	}
}

// readScanEvidence reads a result that carries coverage and checks that it
// agrees with itself: every requested check once, each state possible for the
// page that was loaded, and findings only from checks that ran.
func readScanEvidence(data []byte) (scanEvidence, error) {
	var evidence scanEvidence
	if json.Unmarshal(data, &evidence) != nil || evidence.Coverage == nil || len(evidence.Checks) == 0 ||
		evidence.Findings == nil || evidence.FindingCount == nil || *evidence.FindingCount != len(*evidence.Findings) {
		return evidence, errScanEvidence
	}
	statuses, ok := evidence.Coverage.statuses()
	if !ok || len(statuses) != len(evidence.Checks) {
		return evidence, errScanEvidence
	}
	for index, check := range evidence.Checks {
		if !slices.Contains(browsercheck.Checks, check) || statuses[check] == "" || slices.Contains(evidence.Checks[:index], check) {
			return evidence, errScanEvidence
		}
	}
	if evidence.Comparison != nil && !validContext(evidence.Comparison.Context) {
		return evidence, errScanEvidence
	}
	identified := evidence.Comparison != nil && evidence.Comparison.Context.Version == comparisonVersion
	current := map[string]*scanFinding{}
	for _, finding := range *evidence.Findings {
		if !finding.valid() || finding.ID == nil || current[finding.key()] != nil {
			return evidence, errScanEvidence
		}
		if identified && (!scanresult.KnownRule(finding.Rule) || !scanresult.ValidInstance(finding.Instance)) {
			return evidence, errScanEvidence
		}
		if status := statuses[scanresult.CheckOf(finding.Category)]; status == "" || status == "not_run" {
			return evidence, errScanEvidence
		}
		current[finding.key()] = finding
	}
	if evidence.Delta != nil && !evidence.deltaAgrees(current) {
		return evidence, errScanEvidence
	}
	return evidence, nil
}

// statuses returns the state of each check, and false when the coverage is
// impossible.
func (c scanCoverage) statuses() (map[string]string, bool) {
	page := c.Page
	if !validDocument(page.Document) || c.Complete == nil || page.Served == nil || page.Loaded == nil || page.NetworkIdle == nil {
		return nil, false
	}
	if page.HTTPStatus != nil && (*page.HTTPStatus < 100 || *page.HTTPStatus > 599) {
		return nil, false
	}
	if *page.Served != (page.HTTPStatus != nil && *page.HTTPStatus < 400) || (*page.NetworkIdle && !*page.Loaded) {
		return nil, false
	}
	statuses := map[string]string{}
	complete := true
	for _, entry := range c.Checks {
		if entry.Check == "" || statuses[entry.Check] != "" {
			return nil, false
		}
		statuses[entry.Check] = entry.Status
		switch entry.Status {
		case "completed":
			// Only the response headers are final before the page has loaded.
			if entry.Reason != "" || !*page.Served || (!*page.Loaded && entry.Check != "security_headers") {
				return nil, false
			}
		case "incomplete":
			complete = false
		case "not_run":
			if entry.Check != "links" {
				return nil, false
			}
		default:
			return nil, false
		}
		if (entry.Total == nil) != (entry.Examined == nil) || (entry.Total == nil && entry.Check == "links" && entry.Status == "completed") {
			return nil, false
		}
		if entry.Total != nil && (entry.Check != "links" || *entry.Examined < 0 || *entry.Examined > *entry.Total) {
			return nil, false
		}
	}
	return statuses, complete == *c.Complete
}

// ran reports whether at least one check completed.
func (c scanCoverage) ran() bool {
	return slices.ContainsFunc(c.Checks, func(entry checkCoverage) bool { return entry.Status == "completed" })
}

func (f *scanFinding) valid() bool {
	return f != nil && f.Category != "" && f.Message != "" && slices.Contains(severities, f.Severity) && (f.ID == nil || *f.ID != "")
}

// deltaAgrees reports whether every current finding is either new or
// unchanged, and nothing else is.
func (e scanEvidence) deltaAgrees(current map[string]*scanFinding) bool {
	if e.Delta.New == nil || e.Delta.Unchanged == nil || e.Delta.Fixed == nil {
		return false
	}
	compared := map[string]bool{}
	for _, finding := range slices.Concat(*e.Delta.New, *e.Delta.Unchanged) {
		if !finding.valid() || finding.ID == nil || compared[finding.key()] {
			return false
		}
		actual := current[finding.key()]
		if actual == nil || actual.Category != finding.Category || actual.Message != finding.Message || actual.Severity != finding.Severity {
			return false
		}
		compared[finding.key()] = true
	}
	if len(compared) != len(current) {
		return false
	}
	unchanged := map[string]*scanFinding{}
	for _, finding := range *e.Delta.Unchanged {
		unchanged[finding.key()] = finding
	}
	for _, change := range e.Delta.Changed {
		key := (&scanFinding{ID: &change.ID, Instance: change.Instance}).key()
		finding := unchanged[key]
		if finding == nil || finding.Severity != string(change.Severity) || finding.Message != change.Message || !slices.Contains(scanresult.Severities, change.PreviousSeverity) ||
			(change.Severity == change.PreviousSeverity && change.Message == change.PreviousMessage) {
			return false
		}
		delete(unchanged, key)
	}
	// Findings of a baseline without instances are matched by id.
	for _, finding := range current {
		compared["id "+*finding.ID] = true
	}
	covered := e.covered()
	// A baseline from before the comparison context cannot show a fix.
	if comparison := e.comparison(); comparison != nil && comparison.MatchedBy == scanresult.ByWording {
		clear(covered)
	}
	for _, group := range []struct {
		items []*scanFinding
		fixed bool
	}{{*e.Delta.Fixed, true}, {e.Delta.NotCompared, false}} {
		for _, finding := range group.items {
			if !finding.valid() || finding.ID == nil || compared[finding.key()] || covered[scanresult.CheckOf(finding.Category)] != group.fixed {
				return false
			}
			compared[finding.key()] = true
		}
	}
	return true
}

// covered names the checks of which an absent finding is really gone: they ran
// to completion and examined the entire set.
func (e scanEvidence) covered() map[string]bool {
	covered := map[string]bool{}
	for _, entry := range e.Coverage.Checks {
		covered[entry.Check] = entry.Status == "completed" && (entry.Total == nil || *entry.Total == *entry.Examined)
	}
	// A link that gave no answer may still be broken.
	for _, finding := range *e.Findings {
		if finding.Rule == "links/no-answer" {
			covered["links"] = false
		}
	}
	return covered
}

// comparison is how the result was compared with a baseline, or nil.
func (e scanEvidence) comparison() *baselineComparison {
	if e.Comparison == nil {
		return nil
	}
	return e.Comparison.Baseline
}

// coverageReason matches the reasons the helper gives for an unfinished check.
// They hold no page content; anything else is not repeated.
var coverageReason = regexp.MustCompile(`^(?:` + strings.Join([]string{
	`the check timed out`,
	`the page closed or crashed during the check`,
	`the page navigated away during the check`,
	`the check stopped with an error`,
	`the check never started`,
	`the page load returned no response(?: headers)?`,
	`the target answered HTTP [1-5][0-9]{2}`,
	`the page did not finish loading in 30 seconds`,
	`additional failed requests were summarized`,
	`the browser reported no value for (?:(?:, )?(?:Largest Contentful Paint|Cumulative Layout Shift|Time to First Byte|First Contentful Paint)){1,4}`,
}, "|") + `)$`)

func safeCoverageReason(reason string) string {
	if coverageReason.MatchString(reason) {
		return reason
	}
	return "did not complete"
}

// coverageLimit matches the limits the helper declares. Like the reasons they
// hold no page content, and anything else is not repeated.
var coverageLimit = regexp.MustCompile(`^(?:` + strings.Join([]string{
	`the browser named no Largest Contentful Paint candidate, so LCP was not graded`,
	`some responses did not disclose their size, so byte totals are a lower bound`,
	`[0-9]{1,9} of [0-9]{1,9} links checked \(max_links [0-9]{1,3}\)`,
	`[0-9]{1,9} not requested because they look like they sign out or change data`,
	`[0-9]{1,9} gave no HTTP answer and are reported as findings`,
}, "|") + `)$`)

const (
	excludedReason     = "max_links is 0"
	sessionLinksReason = "links with a storage state run only when named in checks"
	unknownLimit       = "a limit applied that this 9l does not recognize"
)

// safeCoverage returns a result whose reasons and limits are only those the
// helper is known to write, with its coverage, and whether any other text was
// withheld. A result without such text keeps its bytes.
func safeCoverage(result json.RawMessage) (json.RawMessage, scanresult.Coverage, bool, error) {
	var coverage scanresult.Coverage
	start, end, err := memberSpan(result, "coverage")
	if err != nil {
		return nil, coverage, false, err
	}
	decoder := json.NewDecoder(bytes.NewReader(result[start:end]))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&coverage) != nil {
		return nil, coverage, false, errScanEvidence
	}
	withheld := false
	for index := range coverage.Checks {
		check := &coverage.Checks[index]
		reason := check.Reason
		switch check.Status {
		case scanresult.Unfinished:
			reason = safeCoverageReason(reason)
		case scanresult.NotRun:
			if reason != sessionLinksReason {
				reason = excludedReason
			}
		}
		withheld = withheld || reason != check.Reason
		check.Reason = reason
		var limits []string
		for _, limit := range check.Limits {
			if !coverageLimit.MatchString(limit) {
				limit, withheld = unknownLimit, true
			}
			limits = append(limits, limit)
		}
		check.Limits = uniqueStrings(limits)
	}
	if !withheld {
		return result, coverage, false, nil
	}
	clean, err := json.Marshal(coverage)
	if err != nil {
		return nil, coverage, false, err
	}
	return slices.Concat(result[:start], clean, result[end:]), coverage, true, nil
}

// memberSpan finds the value of a top-level member of the object in data.
func memberSpan(data []byte, name string) (int, int, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return 0, 0, errScanEvidence
	}
	for decoder.More() {
		key, err := decoder.Token()
		var value json.RawMessage
		if err != nil || decoder.Decode(&value) != nil {
			return 0, 0, errScanEvidence
		}
		if key == name {
			end := int(decoder.InputOffset())
			return end - len(value), end, nil
		}
	}
	return 0, 0, errScanEvidence
}

// coverageText replaces the coverage section of a Markdown report with one
// written from coverage. The issue format has no such section and names only
// the unfinished checks. The helper escapes line breaks in page text, so the
// first line that starts like the section is the section.
func coverageText(text string, coverage scanresult.Coverage) string {
	const heading = "**Coverage:** "
	lines := strings.Split(text, "\n")
	start := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, heading) })
	if start < 0 {
		return text
	}
	end := start + 1
	for end < len(lines) && (lines[end] == "" || strings.HasPrefix(lines[end], "- ")) {
		end++
	}
	section := []string{lines[start], ""}
	for _, check := range coverage.Checks {
		switch check.Status {
		case scanresult.Unfinished:
			section = append(section, "- "+check.Check+": incomplete: "+check.Reason)
		case scanresult.NotRun:
			section = append(section, "- "+check.Check+": not run: "+check.Reason)
		}
		for _, limit := range check.Limits {
			section = append(section, "- "+check.Check+": "+limit)
		}
	}
	if len(section) > 2 {
		section = append(section, "")
	}
	return strings.Join(slices.Concat(lines[:start], section, lines[end:]), "\n")
}

// checkBaseline refuses a document that cannot be compared with a scan, before
// a browser starts. Treating one as an empty baseline would misreport every
// comparison. A result written before coverage existed, by 9l or by the
// former qmax-mcp, has neither coverage nor a verdict and is still accepted.
func checkBaseline(data []byte) error {
	const incomplete = "baseline is an incomplete scan and cannot be compared against"
	const contradictory = "baseline is malformed or contradicts itself; create it again with a complete scan"
	if !json.Valid(data) {
		return toolError{"baseline must contain the JSON result of a previous scan"}
	}
	fields, err := unambiguousJSON(data)
	if err != nil {
		return toolError{contradictory}
	}
	if raw, ok := fields["version"]; ok {
		var version *int
		if json.Unmarshal(raw, &version) != nil || version == nil || (*version != scanresult.ObservationVersion && *version != scanresult.Version) {
			return toolError{"baseline has an unsupported result version; create it again with this 9l"}
		}
	}
	_, covered := fields["coverage"]
	// Legacy results predate both coverage and comparison contexts. A
	// supplied context must go through the full evidence checks below.
	if _, hasContext := fields["comparison"]; hasContext && !covered {
		return toolError{contradictory}
	}
	if raw, ok := fields["verdict"]; ok {
		var verdict string
		_ = json.Unmarshal(raw, &verdict)
		if verdict == scanIncomplete {
			return toolError{incomplete}
		}
		if !covered || (verdict != scanPass && verdict != scanFail) {
			return toolError{contradictory}
		}
	}
	var baseline struct {
		Findings *[]*scanFinding `json:"findings"`
	}
	if json.Unmarshal(data, &baseline) != nil {
		return toolError{contradictory}
	}
	if baseline.Findings == nil {
		return toolError{"baseline must contain the JSON result of a previous scan, including its findings array"}
	}
	if raw, ok := fields["findingCount"]; ok {
		var count *int
		if json.Unmarshal(raw, &count) != nil || count == nil || *count != len(*baseline.Findings) {
			return toolError{"baseline is truncated: findingCount does not match its findings"}
		}
	}
	for _, finding := range *baseline.Findings {
		if !finding.valid() {
			return toolError{"baseline has a finding this 9l cannot compare; use the --format json result of a previous scan"}
		}
	}
	if covered {
		evidence, err := readScanEvidence(data)
		if err != nil {
			return toolError{contradictory}
		}
		if !*evidence.Coverage.Complete || !evidence.Coverage.ran() {
			return toolError{incomplete}
		}
	}
	return nil
}
