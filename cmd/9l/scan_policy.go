package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/browsercheck"
)

// The helper reports what it ran and found; this file decides what that means
// for the caller's policy. Evidence that is missing, foreign, duplicated or
// contradictory is incomplete, never a pass.
const (
	scanPass       = "PASS"
	scanFail       = "FAIL"
	scanIncomplete = "INCOMPLETE"
)

const maxBaselineBytes = 10 << 20

// scanPolicy is what the caller asked the scan to fail on. The two rules are
// independent: violating either one fails the scan.
type scanPolicy struct {
	FailOn    string `json:"failOn,omitempty"`
	FailOnNew bool   `json:"failOnNew"`
	// Counts of violating findings, present only for a rule that was judged.
	AtOrAbove   *int `json:"atOrAboveThreshold,omitempty"`
	NewFindings *int `json:"newFindings,omitempty"`
}

type scanDecision struct {
	Verdict string     `json:"verdict"`
	Policy  scanPolicy `json:"policy"`
	// Reasons explain a verdict other than PASS.
	Reasons  []string `json:"verdictReasons,omitempty"`
	required []string
}

type checkCoverage struct {
	Check  string `json:"check"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

type scanCoverage struct {
	Complete bool `json:"complete"`
	Page     struct {
		Served bool `json:"served"`
	} `json:"page"`
	Checks []checkCoverage `json:"checks"`
}

type scanFinding struct {
	Severity string `json:"severity"`
	Category string `json:"category"`
	Message  string `json:"message"`
}

type scanEvidence struct {
	FindingCount *int          `json:"findingCount"`
	Findings     []scanFinding `json:"findings"`
	Coverage     *scanCoverage `json:"coverage"`
	Delta        *struct {
		New *[]json.RawMessage `json:"new"`
	} `json:"delta"`
}

// decideScan judges one helper result. required are the requested checks;
// linksExcluded says the caller set --max-links 0.
//
// A page that was not served is INCOMPLETE whatever was found, because the
// findings describe an error page. Otherwise a violated policy is FAIL even
// when another check did not finish: more evidence could not undo it.
func decideScan(policy scanPolicy, required []string, linksExcluded bool, raw json.RawMessage) scanDecision {
	d := scanDecision{Verdict: scanIncomplete, Policy: policy, required: uniqueStrings(required)}
	var evidence scanEvidence
	if json.Unmarshal(raw, &evidence) != nil || evidence.Coverage == nil || evidence.Findings == nil ||
		evidence.FindingCount == nil || *evidence.FindingCount != len(evidence.Findings) {
		d.Reasons = []string{"the scan result is malformed"}
		return d
	}

	var gaps []string
	seen := map[string]bool{}
	completed := 0
	for _, entry := range evidence.Coverage.Checks {
		if seen[entry.Check] || !slices.Contains(d.required, entry.Check) {
			gaps = append(gaps, "the scan reported a duplicate or unrequested check")
			continue
		}
		seen[entry.Check] = true
		switch {
		case entry.Status == "completed":
			completed++
		case entry.Status == "not_run" && entry.Check == "links" && linksExcluded:
		default:
			reason := entry.Reason
			if reason == "" {
				reason = "did not complete"
			}
			gaps = append(gaps, entry.Check+": "+reason)
		}
	}
	for _, check := range d.required {
		if !seen[check] {
			gaps = append(gaps, check+": no execution was reported")
		}
	}
	if completed == 0 && len(gaps) == 0 {
		gaps = append(gaps, "no check ran")
	}
	if len(gaps) == 0 && !evidence.Coverage.Complete {
		gaps = append(gaps, "the scan reported incomplete coverage")
	}

	var violations []string
	threshold := slices.Index(severities, policy.FailOn)
	above := 0
	for _, finding := range evidence.Findings {
		rank := slices.Index(severities, finding.Severity)
		if rank < 0 {
			gaps = append(gaps, "a finding has an unknown severity")
			continue
		}
		if rank <= threshold {
			above++
		}
	}
	if policy.FailOn != "" {
		d.Policy.AtOrAbove = &above
		if above > 0 {
			violations = append(violations, fmt.Sprintf("%d finding(s) at or above %s", above, policy.FailOn))
		}
	}
	if policy.FailOnNew {
		if evidence.Delta == nil || evidence.Delta.New == nil {
			gaps = append(gaps, "the scan result has no baseline comparison")
		} else {
			fresh := len(*evidence.Delta.New)
			d.Policy.NewFindings = &fresh
			if fresh > 0 {
				violations = append(violations, fmt.Sprintf("%d new finding(s) since baseline", fresh))
			}
		}
	}

	switch {
	case !evidence.Coverage.Page.Served:
		if len(gaps) == 0 {
			gaps = []string{"the target page was not served"}
		}
		d.Reasons = gaps
	case len(violations) > 0:
		d.Verdict, d.Reasons = scanFail, append(violations, gaps...)
	case len(gaps) > 0:
		d.Reasons = gaps
	default:
		d.Verdict = scanPass
	}
	return d
}

// scanWithoutResult is the decision for a scan that returned nothing to judge.
func scanWithoutResult(policy scanPolicy, required []string, reason string) scanDecision {
	reason, _, _ = strings.Cut(strings.TrimSpace(reason), "\n")
	return scanDecision{Verdict: scanIncomplete, Policy: policy, Reasons: []string{boundedTo(reason, 300)}, required: uniqueStrings(required)}
}

func (d scanDecision) exitCode() int {
	switch d.Verdict {
	case scanPass:
		return exitPassed
	case scanFail:
		return exitFailed
	}
	return exitIncomplete
}

func (d scanDecision) summary() string {
	if d.Verdict != scanPass {
		return d.Verdict + ": " + strings.Join(d.Reasons, "; ")
	}
	var rules []string
	if d.Policy.FailOn != "" {
		rules = append(rules, "no finding at or above "+d.Policy.FailOn)
	}
	if d.Policy.FailOnNew {
		rules = append(rules, "no new finding since baseline")
	}
	if len(rules) == 0 {
		return scanPass + ": the requested checks completed; without --fail-on or --fail-on-new, findings are not judged"
	}
	return scanPass + ": the requested checks completed; " + strings.Join(rules, "; ")
}

// annotate adds the verdict to the JSON result and to the rendered report.
func (d scanDecision) annotate(response browsercheck.Response, format string) browsercheck.Response {
	head, err := json.Marshal(d)
	body := bytes.TrimSpace(response.Result)
	if err == nil && len(body) > 2 && body[0] == '{' {
		response.Result = slices.Concat(head[:len(head)-1], []byte(","), body[1:])
	}
	line := d.markdownLine()
	if format == "issue" {
		response.Text = d.commentLine() + response.Text
	} else if title, rest, found := strings.Cut(response.Text, "\n\n"); found {
		response.Text = title + "\n\n" + line + "\n\n" + rest
	} else {
		response.Text = line + "\n\n" + response.Text
	}
	return response
}

// emptyReport stands in for the result of a scan that produced none, so a
// reader of the report sees INCOMPLETE rather than nothing or an earlier
// report. It has no findings or score, and is refused as a baseline.
func (d scanDecision) emptyReport(target, format string) browsercheck.Response {
	display := displayURL(target)
	coverage := scanCoverage{}
	for _, check := range d.required {
		coverage.Checks = append(coverage.Checks, checkCoverage{Check: check, Status: "incomplete", Reason: "the scan produced no result"})
	}
	result, _ := json.Marshal(struct {
		scanDecision
		URL      string       `json:"url"`
		Checks   []string     `json:"checks"`
		Coverage scanCoverage `json:"coverage"`
	}{d, display, d.required, coverage})
	text := "# QA Scan\n\n" + d.markdownLine() + "\n\n`" + display + "`\n\n" +
		fmt.Sprintf("**Coverage:** ⚠️ incomplete, 0 of %d checks completed\n", len(d.required))
	if format == "issue" {
		text = d.commentLine()
	}
	return browsercheck.Response{Result: result, Text: text}
}

func (d scanDecision) markdownLine() string {
	verdict, detail, _ := strings.Cut(d.summary(), ": ")
	return "**Result: " + verdict + "** · " + detail
}

func (d scanDecision) commentLine() string {
	return "<!-- 9lives: result " + strings.ReplaceAll(d.summary(), "--", "- -") + " -->\n"
}

// displayURL drops the parts of a URL that can carry a credential.
func displayURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "unavailable URL"
	}
	parsed.User, parsed.RawQuery, parsed.ForceQuery, parsed.Fragment, parsed.RawFragment = nil, "", false, "", ""
	return parsed.String()
}

func uniqueStrings(values []string) []string {
	var unique []string
	for _, value := range values {
		if !slices.Contains(unique, value) {
			unique = append(unique, value)
		}
	}
	return unique
}

func checkBaselineFile(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return toolError{"baseline could not be read"}
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxBaselineBytes+1))
	if err != nil {
		return toolError{"baseline could not be read"}
	}
	if len(data) > maxBaselineBytes {
		return toolError{"baseline exceeds the 10 MB safety limit"}
	}
	return checkBaseline(data)
}

// checkBaseline refuses a document that cannot be compared with a scan, before
// a browser starts. Treating one as an empty baseline would misreport every
// comparison. A result written before coverage existed is still accepted.
func checkBaseline(data []byte) error {
	var baseline struct {
		Version      *int             `json:"version"`
		Verdict      string           `json:"verdict"`
		FindingCount *int             `json:"findingCount"`
		Findings     *[]*scanFinding  `json:"findings"`
		Coverage     *json.RawMessage `json:"coverage"`
	}
	if json.Unmarshal(data, &baseline) != nil {
		return toolError{"baseline must contain the JSON result of a previous scan"}
	}
	if baseline.Version != nil && *baseline.Version != MCPToolResultVersion {
		return toolError{"baseline has an unsupported result version; create it again with this 9l"}
	}
	if baseline.Verdict == scanIncomplete {
		return toolError{"baseline is an incomplete scan and cannot be compared against"}
	}
	if baseline.Coverage != nil {
		var coverage scanCoverage
		if json.Unmarshal(*baseline.Coverage, &coverage) != nil || !coverage.Complete || !coverage.Page.Served {
			return toolError{"baseline is an incomplete scan and cannot be compared against"}
		}
	}
	if baseline.Findings == nil {
		return toolError{"baseline must contain the JSON result of a previous scan, including its findings array"}
	}
	if baseline.FindingCount != nil && *baseline.FindingCount != len(*baseline.Findings) {
		return toolError{"baseline is truncated: findingCount does not match its findings"}
	}
	for _, finding := range *baseline.Findings {
		if finding == nil || finding.Category == "" || finding.Message == "" || !slices.Contains(severities, finding.Severity) {
			return toolError{"baseline has a finding this 9l cannot compare; use the --format json result of a previous scan"}
		}
	}
	return nil
}
