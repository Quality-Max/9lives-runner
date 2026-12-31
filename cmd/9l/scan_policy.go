package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/browsercheck"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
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

// scanPolicy is what the caller asked the scan to fail on.
type scanPolicy = scanresult.Policy

type scanDecision struct {
	scanresult.Decision
	required []string
	// usable is false when there is no result, or one that cannot be trusted.
	usable bool
	// complete is true when every requested check finished, whatever the verdict.
	complete bool
}

// incompleteScan is the decision for a scan without evidence to judge.
func incompleteScan(policy scanPolicy, required []string, reason string) scanDecision {
	return scanDecision{Decision: scanresult.Decision{Verdict: scanIncomplete, Policy: policy, Reasons: []string{reason}}, required: uniqueStrings(required)}
}

// decideScan judges one helper result. required are the requested checks;
// linksExcluded says the caller set --max-links 0.
//
// Evidence that contradicts itself or the request is INCOMPLETE and not usable
// at all. A page that was not served is INCOMPLETE whatever was found, because
// the findings describe an error page. Otherwise a violated policy is FAIL
// even when another check did not finish: more evidence could not undo it.
func decideScan(policy scanPolicy, required []string, linksExcluded bool, raw json.RawMessage) scanDecision {
	refused := incompleteScan(policy, required, errScanEvidence.Error())
	d := refused
	d.Reasons = nil
	fields, err := unambiguousJSON(raw)
	for _, name := range scanHeaderFields {
		if _, ok := fields[name]; ok {
			err = errScanEvidence
		}
	}
	var evidence scanEvidence
	if err == nil {
		evidence, err = readScanEvidence(raw)
	}
	if err == nil && (len(evidence.Checks) != len(d.required) || (policy.FailOnNew && evidence.Delta == nil)) {
		err = errScanEvidence
	}
	if err != nil {
		return refused
	}

	var gaps []string
	for _, entry := range evidence.Coverage.Checks {
		switch {
		case !slices.Contains(d.required, entry.Check), entry.Status == "not_run" && !linksExcluded:
			return refused
		case entry.Status == "incomplete":
			gaps = append(gaps, entry.Check+": "+safeCoverageReason(entry.Reason))
		}
	}
	if len(gaps) == 0 && !evidence.Coverage.ran() {
		gaps = append(gaps, "no check ran")
	}
	d.usable, d.complete = true, len(gaps) == 0

	var violations []string
	violating := map[string]bool{}
	if policy.FailOn != "" {
		above, threshold := 0, slices.Index(severities, string(policy.FailOn))
		for _, finding := range *evidence.Findings {
			if slices.Index(severities, finding.Severity) <= threshold {
				above++
				violating[*finding.ID] = true
			}
		}
		d.Policy.AtOrAbove = &above
		if above > 0 {
			violations = append(violations, fmt.Sprintf("%d finding(s) at or above %s", above, policy.FailOn))
		}
	}
	if policy.FailOnNew {
		fresh := len(*evidence.Delta.New)
		for _, finding := range *evidence.Delta.New {
			violating[*finding.ID] = true
		}
		d.Policy.NewFindings = &fresh
		if fresh > 0 {
			violations = append(violations, fmt.Sprintf("%d new finding(s) since baseline", fresh))
		}
	}

	for _, finding := range *evidence.Findings {
		if violating[*finding.ID] {
			d.Policy.Violations = append(d.Policy.Violations, *finding.ID)
		}
	}

	switch {
	case len(violations) > 0 && *evidence.Coverage.Page.Served:
		d.Verdict, d.Reasons = scanFail, append(violations, gaps...)
	case len(gaps) > 0:
		d.Reasons = gaps
	default:
		d.Verdict = scanPass
	}
	return d
}

// scanWithoutResult is the decision for a scan that returned nothing to judge.
func scanWithoutResult(policy scanPolicy, required []string, err error) scanDecision {
	return incompleteScan(policy, required, scanFailureReason(err))
}

// scanFailureReason names why there is no result without quoting the error,
// which can hold the helper's stderr or a browser message with page content.
// The command prints the error itself to stderr only.
func scanFailureReason(err error) string {
	var check browsercheck.CheckError
	switch {
	case errors.Is(err, browsercheck.ErrNodeUnavailable), errors.Is(err, browsercheck.ErrTimeout), errors.Is(err, browsercheck.ErrOutputLimit):
		return err.Error()
	case errors.Is(err, context.Canceled):
		return "the scan was cancelled"
	case errors.As(err, &check):
		for _, known := range []struct{ start, reason string }{
			{"Target could not be reached.", "the target could not be reached"},
			{"The target denied access (HTTP 401)", "the target denied access (HTTP 401)"},
			{"The target denied access (HTTP 403)", "the target denied access (HTTP 403)"},
			{"Playwright is not installed in this project", "Playwright is not installed in this project"},
			{"The chromium build for this project's Playwright is not installed.", "the Chromium build for this project's Playwright is not installed"},
			{"storageStatePath ", "the storage state could not be used"},
		} {
			if strings.HasPrefix(check.Message, known.start) {
				return known.reason
			}
		}
		if strings.Contains(check.Message, "not permitted by the local safety policy") {
			return "the target is not permitted by the local safety policy"
		}
	}
	return "the browser check failed"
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
		return string(d.Verdict) + ": " + strings.Join(d.Reasons, "; ")
	}
	var rules []string
	if d.Policy.FailOn != "" {
		rules = append(rules, "no finding at or above "+string(d.Policy.FailOn))
	}
	if d.Policy.FailOnNew {
		rules = append(rules, "no new finding since baseline")
	}
	if len(rules) == 0 {
		return scanPass + ": the requested checks completed; without --fail-on or --fail-on-new, findings are not judged"
	}
	return scanPass + ": the requested checks completed; " + strings.Join(rules, "; ")
}

// annotate adds the verdict to the rendered report.
func (d scanDecision) annotate(text, format string) string {
	line := d.markdownLine()
	if format == "issue" {
		return d.commentLine() + text
	}
	if title, rest, found := strings.Cut(text, "\n\n"); found {
		return title + "\n\n" + line + "\n\n" + rest
	}
	return line + "\n\n" + text
}

// emptyReport is the rendered form of emptyDocument.
func (d scanDecision) emptyReport(target, format string) string {
	if format == "issue" {
		return d.commentLine()
	}
	return "# QA Scan\n\n" + d.markdownLine() + "\n\n`" + displayURL(target) + "`\n\n" +
		fmt.Sprintf("**Coverage:** ⚠️ incomplete, 0 of %d checks completed\n", len(d.required))
}

func (d scanDecision) markdownLine() string {
	verdict, detail, _ := strings.Cut(d.summary(), ": ")
	return "**Result: " + verdict + "** · " + detail
}

func (d scanDecision) commentLine() string {
	// Keep the marker on one line. End each matched pair with a non-hyphen
	// so a third hyphen cannot form another pair at the replacement boundary.
	summary := html.EscapeString(strings.Join(strings.Fields(d.summary()), " "))
	return "<!-- 9lives: result " + strings.ReplaceAll(summary, "--", "-&#45;") + " -->\n"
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
