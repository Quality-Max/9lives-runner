// Package sarif renders a page scan as SARIF 2.1.0.
//
// A scan observes a running page, so its results have logical locations only:
// the URL and the element. No result names a source file or a line, because
// the scan does not know them.
package sarif

import (
	"encoding/json"

	"github.com/Quality-Max/9lives-runner/internal/report/plain"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

// FingerprintName is the partialFingerprints member that holds a finding's ID.
const FingerprintName = "9livesFinding/v1"

// InstanceName is the member that holds its instance, which is the same at
// another preview's address and when the wording changes.
const InstanceName = "9livesInstance/v1"

const maxTextBytes = 2 << 10

type log struct {
	Schema  string `json:"$schema"`
	Version string `json:"version"`
	Runs    []run  `json:"runs"`
}

type run struct {
	Tool        tool         `json:"tool"`
	Invocations []invocation `json:"invocations"`
	Results     []result     `json:"results"`
	Properties  runFacts     `json:"properties"`
}

type tool struct {
	Driver driver `json:"driver"`
}

type driver struct {
	Name           string `json:"name"`
	Version        string `json:"version"`
	InformationURI string `json:"informationUri"`
	Rules          []rule `json:"rules"`
}

type rule struct {
	ID               string  `json:"id"`
	ShortDescription message `json:"shortDescription"`
}

type message struct {
	Text string `json:"text"`
}

type invocation struct {
	// ExecutionSuccessful is false when a requested check or comparison did
	// not finish.
	ExecutionSuccessful bool           `json:"executionSuccessful"`
	Notifications       []notification `json:"toolExecutionNotifications,omitempty"`
}

type notification struct {
	Level      string     `json:"level"`
	Message    message    `json:"message"`
	Properties checkFacts `json:"properties"`
}

// checkFacts name the check, or "baseline" for the comparison with one.
type checkFacts struct {
	Check  string `json:"check"`
	Status string `json:"status"`
}

type result struct {
	RuleID              string            `json:"ruleId"`
	RuleIndex           int               `json:"ruleIndex"`
	Level               string            `json:"level"`
	Message             message           `json:"message"`
	Locations           []location        `json:"locations"`
	PartialFingerprints map[string]string `json:"partialFingerprints"`
	BaselineState       string            `json:"baselineState,omitempty"`
	OccurrenceCount     int               `json:"occurrenceCount,omitempty"`
	// Suppressions is present on every result or on none, as SARIF asks.
	Suppressions *[]suppression `json:"suppressions,omitempty"`
	Properties   resultFacts    `json:"properties"`
}

// suppression is accepted debt that still applies.
type suppression struct {
	Kind          string `json:"kind"`
	Status        string `json:"status"`
	Justification string `json:"justification"`
}

type resultFacts struct {
	Severity scanresult.Severity `json:"severity"`
	Category string              `json:"category"`
	// ViolatesPolicy is true for a finding that is a reason for FAIL.
	ViolatesPolicy bool `json:"violatesPolicy"`
	// What the baseline said about a finding that reads differently now.
	PreviousSeverity scanresult.Severity `json:"previousSeverity,omitempty"`
	PreviousMessage  string              `json:"previousMessage,omitempty"`
	// AcceptedDebt is the state of the finding's accepted-debt entry.
	AcceptedDebt scanresult.DebtState `json:"acceptedDebt,omitempty"`
}

type location struct {
	LogicalLocations []logicalLocation `json:"logicalLocations"`
}

type logicalLocation struct {
	Name               string `json:"name,omitempty"`
	FullyQualifiedName string `json:"fullyQualifiedName"`
	Kind               string `json:"kind"`
}

// runFacts carry the scan's own verdict and accounting, which SARIF has no
// member for. Fixed findings appear only as a count: a consumer that ignores
// baselineState would show an "absent" result as an open problem.
type runFacts struct {
	Verdict     scanresult.Verdict `json:"verdict"`
	Reasons     []string           `json:"verdictReasons,omitempty"`
	Policy      scanresult.Policy  `json:"policy"`
	Summary     scanresult.Summary `json:"summary"`
	Limitations []string           `json:"limitations"`
	// Comparison is the scan's own record, absent when the scan gave no result.
	Comparison *scanresult.Comparison `json:"comparison,omitempty"`
}

// Render builds the SARIF log of a scan. It is a pure function of the document.
func Render(scan scanresult.Document) ([]byte, error) {
	output := run{
		Tool:        tool{driver{Name: scan.Tool.Name, Version: scan.Tool.Version, InformationURI: "https://github.com/Quality-Max/9lives-runner"}},
		Invocations: []invocation{{ExecutionSuccessful: scan.Coverage.Complete && !scan.ComparisonGap() && scan.Verdict != scanresult.Incomplete, Notifications: notifications(scan)}},
		Results:     []result{},
		Properties: runFacts{Verdict: scan.Verdict, Policy: scan.Policy, Summary: scan.Summary,
			Reasons: lines(scan.Reasons), Limitations: lines(scan.Limitations), Comparison: scan.Comparison},
	}
	for _, each := range scanresult.Rules {
		output.Tool.Driver.Rules = append(output.Tool.Driver.Rules, rule{ID: each.ID, ShortDescription: message{each.Title}})
	}
	if scan.Findings != nil {
		for _, finding := range *scan.Findings {
			output.Results = append(output.Results, render(scan, finding))
		}
	}
	raw, err := json.MarshalIndent(log{Schema: "https://json.schemastore.org/sarif-2.1.0.json", Version: "2.1.0", Runs: []run{output}}, "", "  ")
	return append(raw, '\n'), err
}

func render(scan scanresult.Document, finding scanresult.Finding) result {
	where := finding.URL
	if where == "" {
		where = scan.URL
	}
	output := result{
		RuleID: finding.Rule, RuleIndex: scanresult.RuleIndex(finding.Rule), Level: level(finding.Severity),
		Message:             message{plain.OneLine(finding.Message, maxTextBytes)},
		PartialFingerprints: map[string]string{FingerprintName: finding.ID, InstanceName: finding.Instance},
		OccurrenceCount:     finding.Occurrences,
		Properties:          resultFacts{Severity: finding.Severity, Category: finding.Category, ViolatesPolicy: scan.Violates(finding.Instance)},
	}
	for _, url := range append([]string{where}, finding.URLs...) {
		if finding.URL == "" && len(finding.URLs) > 0 && url == where {
			continue // The finding lists its own URLs instead of one.
		}
		output.Locations = append(output.Locations, location{[]logicalLocation{{FullyQualifiedName: plain.OneLine(url, maxTextBytes), Kind: "resource"}}})
	}
	if finding.Selector != "" {
		selector := plain.OneLine(finding.Selector, maxTextBytes)
		output.Locations = []location{{[]logicalLocation{{Name: selector, FullyQualifiedName: plain.OneLine(where, maxTextBytes) + " " + selector, Kind: "element"}}}}
	}
	if baseline := scan.BaselineComparison(); baseline != nil && len(baseline.Debt) > 0 {
		output.Suppressions = &[]suppression{}
		if debt := scan.Debt(finding.Instance); debt != nil {
			output.Properties.AcceptedDebt = debt.State
			if debt.Exempts() {
				*output.Suppressions = append(*output.Suppressions, suppression{"external", "accepted", plain.OneLine(debt.Reason, maxTextBytes) + " (until " + debt.Expires + ")"})
			}
		}
	}
	switch scan.Movement(finding.Instance) {
	case scanresult.New:
		output.BaselineState = "new"
	case scanresult.Accepted:
		output.BaselineState = "unchanged"
		if change := scan.Changed(finding.Instance); change != nil {
			output.BaselineState = "updated"
			output.Properties.PreviousSeverity = change.PreviousSeverity
			output.Properties.PreviousMessage = plain.OneLine(change.PreviousMessage, maxTextBytes)
		}
	}
	return output
}

// level maps the five severities onto SARIF's three; properties.severity keeps the original.
func level(severity scanresult.Severity) string {
	switch severity {
	case "critical", "high":
		return "error"
	case "medium":
		return "warning"
	}
	return "note"
}

// notifications report every check, and the comparison, that is not fully covered.
func notifications(scan scanresult.Document) []notification {
	var output []notification
	for _, check := range scan.Coverage.Checks {
		add := func(level, text string) {
			output = append(output, notification{Level: level, Message: message{check.Check + ": " + plain.OneLine(text, maxTextBytes)}, Properties: checkFacts{check.Check, string(check.Status)}})
		}
		switch check.Status {
		case scanresult.Unfinished:
			add("error", "the check did not finish: "+check.Reason)
		case scanresult.NotRun:
			add("note", "not run: "+check.Reason)
		}
		for _, limit := range check.Limits {
			add("note", limit)
		}
	}
	if baseline := scan.BaselineComparison(); baseline != nil {
		add := func(level, text string) {
			output = append(output, notification{Level: level, Message: message{"baseline: " + plain.OneLine(text, maxTextBytes)}, Properties: checkFacts{"baseline", string(baseline.Status)}})
		}
		for _, reason := range baseline.Reasons {
			add("error", "the comparison is incomplete: "+reason)
		}
		for _, limit := range baseline.Limits {
			add("note", limit)
		}
	}
	return output
}

func lines(values []string) []string {
	var output []string
	for _, value := range values {
		output = append(output, plain.OneLine(value, maxTextBytes))
	}
	return output
}
