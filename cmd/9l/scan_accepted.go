package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/acceptedbaseline"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

// A scan reads what the project accepted and never writes it: `9l baseline`
// does, from a result the caller names. See baseline.go.

// baselineClock decides whether accepted debt has expired.
var baselineClock = time.Now

// loadAccepted reads one accepted baseline.
func loadAccepted(store acceptedbaseline.Store, key string) (acceptedbaseline.Baseline, error) {
	data, err := store.Read(key)
	if err != nil {
		return acceptedbaseline.Baseline{}, err
	}
	return decodeAccepted(key, data)
}

func decodeAccepted(key string, data []byte) (acceptedbaseline.Baseline, error) {
	accepted, err := acceptedbaseline.Decode(key, data, comparisonVersion, baselineClock())
	if err == nil && (!validContext(accepted.Context) || !validDocument(accepted.Page.Document)) {
		err = acceptedbaseline.ErrInvalid
	}
	return accepted, err
}

// ruleTitle stands in for the wording of a finding, which is not kept.
func ruleTitle(id string) string {
	if index := scanresult.RuleIndex(id); index >= 0 {
		return scanresult.Rules[index].Title
	}
	return id
}

// acceptedScan is an accepted baseline as the scan it was made from. Debt that
// still applies is part of it. Expired debt is not, so that its finding is new.
func acceptedScan(accepted acceptedbaseline.Baseline, now time.Time) baselineScan {
	scan := baselineScan{Comparison: &scanComparison{Comparison: scanresult.Comparison{Context: accepted.Context}}, Coverage: &scanCoverage{}}
	scan.Coverage.Page.Document = accepted.Page.Document
	scan.Coverage.Page.NetworkIdle = &accepted.Page.NetworkIdle
	for _, check := range accepted.Checks {
		scan.Checks = append(scan.Checks, check.Check)
		scan.Coverage.Checks = append(scan.Coverage.Checks, checkCoverage{Check: check.Check, Status: "completed", Total: check.Total, Examined: check.Examined})
	}
	findings := slices.Clone(accepted.Findings)
	for _, debt := range accepted.Debt {
		if !debt.Expired(now) {
			findings = append(findings, debt.Finding)
		}
	}
	items := []scanresult.BaselineFinding{}
	for _, finding := range findings {
		category, _, _ := strings.Cut(finding.Rule, "/")
		items = append(items, scanresult.BaselineFinding{ID: finding.ID, Instance: finding.Instance, Rule: finding.Rule, Severity: finding.Severity, Category: category, Message: ruleTitle(finding.Rule)})
	}
	scan.Findings, _ = json.Marshal(items)
	return scan
}

// againstAccepted compares with the baseline accepted for this page and
// returns what the helper needs of it, or nil when nothing can be matched.
func (c *scanComparison) againstAccepted(root string, checks []string) (any, error) {
	switch {
	case c.Context.Project == "":
		return nil, toolError{"an accepted baseline belongs to a declared application; map its address to a name"}
	case c.Context.Auth.State == "session" && c.Context.Auth.Label == "":
		return nil, toolError{"an accepted baseline of a page behind a login needs an authentication context label"}
	}
	accepted, err := loadAccepted(acceptedbaseline.NewStore(root), acceptedbaseline.Key(c.Context))
	if errors.Is(err, acceptedbaseline.ErrMissing) {
		return nil, toolError{"no baseline is accepted for this application, route, session and viewport; review a complete scan and run `9l baseline create`"}
	}
	if err != nil {
		return nil, toolError{err.Error()}
	}
	scan := acceptedScan(accepted, baselineClock())
	c.against(scan, checks)
	c.accepted, c.Baseline.Accepted = &accepted, true
	c.was.values = accepted.Measurements
	if c.Baseline.MatchedBy == scanresult.NotMatched {
		return nil, nil
	}
	return map[string]any{"findings": scan.Findings, "wordless": true, "coverage": map[string]any{"page": map[string]any{"document": c.measured}}}, nil
}

// addDebt states what this scan says about each accepted-debt entry.
func (c *scanComparison) addDebt(result json.RawMessage) {
	if c.accepted == nil {
		return
	}
	now := baselineClock()
	// A result that contradicts itself is refused later, whatever is said here.
	evidence, err := readScanEvidence(result)
	matched := err == nil && c.Baseline.MatchedBy == scanresult.ByInstance
	current, covered := map[string]scanresult.Severity{}, map[string]bool{}
	if matched {
		covered = evidence.covered()
		for _, finding := range *evidence.Findings {
			current[finding.Instance] = scanresult.Severity(finding.Severity)
		}
	}
	c.Baseline.Debt = nil
	for _, debt := range c.accepted.Debt {
		entry := scanresult.Debt{Instance: debt.Instance, Rule: debt.Rule, Severity: debt.Severity, Reason: debt.Reason, Expires: debt.Expires, State: scanresult.DebtActive, Observed: scanresult.Unknown}
		category, _, _ := strings.Cut(debt.Rule, "/")
		severity, present := current[debt.Instance]
		switch {
		case present:
			entry.Observed = scanresult.Present
		case covered[scanresult.CheckOf(category)]:
			entry.Observed = scanresult.Absent
		}
		if debt.Expired(now) {
			entry.State = scanresult.DebtExpired
		} else if present && moreSevere(severity, debt.Severity) {
			entry.State = scanresult.DebtExceeded
		}
		c.Baseline.Debt = append(c.Baseline.Debt, entry)
	}
}

func moreSevere(a, b scanresult.Severity) bool {
	return slices.Index(scanresult.Severities, a) < slices.Index(scanresult.Severities, b)
}

// measuredScan is what decides whether the metrics of two scans are comparable.
type measuredScan struct {
	on, scanner string
	idle        bool
	ran         map[string]bool
	values      map[string]float64
}

func measuredBy(scan baselineScan) measuredScan {
	measured := measuredScan{ran: map[string]bool{}, values: measurements(scan.Metrics)}
	if scan.Comparison != nil {
		measured.on, measured.scanner = scan.Comparison.Context.Settings.MeasuredOn, scan.Comparison.Context.Scanner
	}
	if scan.Coverage != nil {
		measured.idle = scan.Coverage.Page.NetworkIdle != nil && *scan.Coverage.Page.NetworkIdle
		for _, check := range scan.Coverage.Checks {
			measured.ran[check.Check] = check.Status == "completed"
		}
	}
	return measured
}

// measurements reads the comparable values of a result's metrics. A value the
// browser did not give, or gave only as a lower bound, is left out.
func measurements(raw json.RawMessage) map[string]float64 {
	var metrics struct {
		Vitals struct{ LcpMs, FcpMs, TtfbMs, ClsScore *float64 }
		Weight struct {
			TotalBytes, RequestCount *float64
			TotalBytesComplete       bool
		}
	}
	values := map[string]float64{}
	if len(raw) == 0 || json.Unmarshal(raw, &metrics) != nil {
		return values
	}
	if !metrics.Weight.TotalBytesComplete {
		metrics.Weight.TotalBytes = nil
	}
	for name, value := range map[string]*float64{"lcpMs": metrics.Vitals.LcpMs, "fcpMs": metrics.Vitals.FcpMs, "ttfbMs": metrics.Vitals.TtfbMs, "clsScore": metrics.Vitals.ClsScore,
		"totalBytes": metrics.Weight.TotalBytes, "requestCount": metrics.Weight.RequestCount} {
		if value != nil && *value >= 0 {
			values[name] = *value
		}
	}
	return values
}

// metricCheck names the check that measures a metric.
func metricCheck(name string) string {
	if name == "totalBytes" || name == "requestCount" {
		return "weight"
	}
	return "performance"
}

const metricNote = "each value is from one cold page load on one machine; how much it varies was not measured, so a difference can be noise and no policy judges it"

// addMetrics puts the measurements of both scans side by side when both say
// what measured them, and otherwise says why not. Without any such label
// nothing is said, because nothing was asked for.
func (c *scanComparison) addMetrics(result json.RawMessage) {
	if c.Baseline == nil {
		return
	}
	c.Baseline.Metrics = nil
	var scan baselineScan
	label := c.Context.Settings.MeasuredOn
	if (label == "" && c.was.on == "") || json.Unmarshal(result, &scan) != nil {
		return
	}
	is := measuredBy(scan)
	movement := &scanresult.MetricMovement{Note: metricNote}
	c.Baseline.Metrics = movement
	switch {
	case label != c.was.on:
		movement.Reason = "the two scans do not have the same measurement label"
	case c.Baseline.MatchedBy != scanresult.ByInstance:
		movement.Reason = "the two scans are not about the same page"
	case c.was.scanner != c.Context.Scanner:
		movement.Reason = "different versions of 9l measured the two scans"
	case is.idle != c.was.idle:
		movement.Reason = "the network became idle in only one of the two scans"
	default:
		for _, name := range acceptedbaseline.MetricNames {
			before, had := c.was.values[name]
			now, has := is.values[name]
			if check := metricCheck(name); had && has && is.ran[check] && c.was.ran[check] {
				movement.Values = append(movement.Values, scanresult.Metric{Name: name, Baseline: before, Current: now})
			}
		}
		if len(movement.Values) == 0 {
			movement.Reason = "no metric was measured completely in both scans"
			break
		}
		movement.Compared, movement.MeasuredOn = true, label
	}
}

// debtCounts counts the entries on the page by state.
func debtCounts(baseline *scanresult.BaselineComparison) map[scanresult.DebtState]int {
	counts := map[scanresult.DebtState]int{}
	if baseline != nil {
		for _, debt := range baseline.Debt {
			if debt.Observed == scanresult.Present {
				counts[debt.State]++
			}
		}
	}
	return counts
}

// acceptedLimitations disclose how accepted debt and metrics were treated.
func acceptedLimitations(baseline *scanresult.BaselineComparison) []string {
	if baseline == nil {
		return nil
	}
	var lines []string
	counts := debtCounts(baseline)
	if count := counts[scanresult.DebtActive]; count > 0 {
		lines = append(lines, fmt.Sprintf("accepted debt: %d finding(s) on the page are exempt from the policies until they expire; the score still counts them", count))
	}
	if count := counts[scanresult.DebtExceeded]; count > 0 {
		lines = append(lines, fmt.Sprintf("accepted debt: %d finding(s) are more severe than what was accepted and are not exempt from --fail-on", count))
	}
	if count := counts[scanresult.DebtExpired]; count > 0 {
		lines = append(lines, fmt.Sprintf("accepted debt: %d finding(s) have an expired entry and count as new", count))
	}
	if len(baseline.Debt) > 0 && baseline.MatchedBy != scanresult.ByInstance {
		lines = append(lines, fmt.Sprintf("accepted debt: %d entries were not applied, because nothing was compared", len(baseline.Debt)))
	}
	if metrics := baseline.Metrics; metrics != nil {
		if metrics.Compared {
			lines = append(lines, "metrics: "+metrics.Note)
		} else {
			lines = append(lines, "metrics: not compared, "+metrics.Reason)
		}
	}
	return lines
}

var markdownText = strings.NewReplacer(`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`, "<", "&lt;", ">", "&gt;", "&", "&amp;", "|", `\|`, "@", "&#64;", "#", "&#35;", "://", ":&#47;&#47;")

const maxDebtLines = 20

// acceptedText is the part of the Markdown report about accepted debt and
// metric movement, or empty.
func acceptedText(baseline *scanresult.BaselineComparison) string {
	if baseline == nil {
		return ""
	}
	var out strings.Builder
	if len(baseline.Debt) > 0 {
		counts := debtCounts(baseline)
		fmt.Fprintf(&out, "\n\n**Accepted debt:** %d on the page, %d of them exempt from the policies; the score counts all of them\n", counts[scanresult.DebtActive]+counts[scanresult.DebtExceeded]+counts[scanresult.DebtExpired], counts[scanresult.DebtActive])
		// What no longer applies comes first.
		order := []scanresult.DebtState{scanresult.DebtExpired, scanresult.DebtExceeded, scanresult.DebtActive}
		entries := slices.Clone(baseline.Debt)
		slices.SortStableFunc(entries, func(a, b scanresult.Debt) int {
			return slices.Index(order, a.State) - slices.Index(order, b.State)
		})
		for index, debt := range entries {
			if index == maxDebtLines {
				fmt.Fprintf(&out, "\n- …and %d more", len(entries)-index)
				break
			}
			state := map[scanresult.DebtState]string{scanresult.DebtActive: "until " + debt.Expires, scanresult.DebtExceeded: "⚠️ now more severe, until " + debt.Expires, scanresult.DebtExpired: "⚠️ expired after " + debt.Expires}[debt.State]
			observed := map[scanresult.DebtObservation]string{scanresult.Present: "on the page", scanresult.Absent: "no longer on the page", scanresult.Unknown: "not checked"}[debt.Observed]
			fmt.Fprintf(&out, "\n- %s, %s: %s `%s` (%s): %s", state, observed, debt.Severity, debt.Rule, debt.Instance, markdownText.Replace(debt.Reason))
		}
	}
	if metrics := baseline.Metrics; metrics != nil {
		if !metrics.Compared {
			out.WriteString("\n\n**Metrics since baseline:** not compared, " + metrics.Reason)
			return out.String()
		}
		out.WriteString("\n\n**Metrics since baseline**, both measured on " + metrics.MeasuredOn + " (" + metrics.Note + "):\n")
		for _, metric := range metrics.Values {
			fmt.Fprintf(&out, "\n- %s: %v → %v", metric.Name, metric.Baseline, metric.Current)
		}
	}
	return out.String()
}

// acceptedFrom is the baseline that accepts every finding of a scan.
func acceptedFrom(document scanresult.Document, metrics json.RawMessage) acceptedbaseline.Baseline {
	accepted := acceptedbaseline.Baseline{
		Context:  document.Comparison.Context,
		Page:     acceptedbaseline.Page{NetworkIdle: document.Coverage.Page.NetworkIdle, Document: document.Coverage.Page.Document},
		Findings: []acceptedbaseline.Finding{}, Debt: []acceptedbaseline.Debt{},
	}
	ran := map[string]bool{}
	for _, check := range document.Coverage.Checks {
		if check.Status == scanresult.Completed {
			ran[check.Check] = true
			accepted.Checks = append(accepted.Checks, acceptedbaseline.Check{Check: check.Check, Total: check.Total, Examined: check.Examined})
		}
	}
	for _, finding := range *document.Findings {
		accepted.Findings = append(accepted.Findings, identityOf(finding))
	}
	if accepted.Context.Settings.MeasuredOn != "" {
		values := measurements(metrics)
		maps.DeleteFunc(values, func(name string, _ float64) bool { return !ran[metricCheck(name)] })
		if len(values) > 0 {
			accepted.Measurements = values
		}
	}
	return accepted
}

func identityOf(finding scanresult.Finding) acceptedbaseline.Finding {
	return acceptedbaseline.Finding{Instance: finding.Instance, ID: finding.ID, Rule: finding.Rule, Severity: finding.Severity}
}
