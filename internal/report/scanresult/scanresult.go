// Package scanresult is the contract of a page scan: the JSON document
// `9l scan --format json` writes and every other report of the same scan is
// rendered from. The engine decides the verdict and the coverage; this package
// only states their shape and refuses a document that does not have it.
package scanresult

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
)

// Version is the version of the scan result document.
const Version = 1

// Verdict is what a scan establishes for the caller's policy.
type Verdict string

const (
	Pass       Verdict = "PASS"
	Fail       Verdict = "FAIL"
	Incomplete Verdict = "INCOMPLETE"
)

// CheckStatus is how one requested check ended.
type CheckStatus string

const (
	Completed CheckStatus = "completed"
	// Unfinished is a check that did not finish: a gap in the evidence.
	Unfinished CheckStatus = "incomplete"
	// NotRun is a check the caller's own options excluded.
	NotRun CheckStatus = "not_run"
)

// Severity orders findings; see Severities.
type Severity string

// Severities lists every severity, the most severe first.
var Severities = []Severity{"critical", "high", "medium", "low", "info"}

// Document is one scan result.
type Document struct {
	Version int  `json:"version"`
	Tool    Tool `json:"tool"`
	Decision
	// Summary counts what the lists below hold.
	Summary Summary `json:"summary"`
	// Limitations say what this result does not establish.
	Limitations []string `json:"limitations"`
	Scope       Scope    `json:"scope"`

	// URL is the scanned page without credentials, query or fragment.
	URL      string   `json:"url"`
	Checks   []string `json:"checks"`
	Coverage Coverage `json:"coverage"`
	// The fields below are absent when the scan gave no usable result.
	Score        *int       `json:"score,omitempty"`
	Scoring      any        `json:"scoring,omitempty"`
	FindingCount *int       `json:"findingCount,omitempty"`
	Findings     *[]Finding `json:"findings,omitempty"`
	// Comparison says what was looked at and how it compares with a baseline.
	Comparison *Comparison `json:"comparison,omitempty"`
	// Delta compares the findings with a baseline. It is absent without one, and
	// when Comparison says that the baseline is about something else.
	Delta *Delta `json:"delta,omitempty"`
	// Metrics are measurements, not findings. Their members are not part of the contract.
	Metrics        any    `json:"metrics,omitempty"`
	ScreenshotPath string `json:"screenshotPath,omitempty"`
}

// Decision is the verdict and what it follows from.
type Decision struct {
	Verdict Verdict `json:"verdict"`
	Policy  Policy  `json:"policy"`
	// Reasons explain a verdict other than PASS.
	Reasons []string `json:"verdictReasons,omitempty"`
}

// Policy is what the caller asked the scan to fail on. The two rules are
// independent: violating either one fails the scan.
type Policy struct {
	FailOn    Severity `json:"failOn,omitempty"`
	FailOnNew bool     `json:"failOnNew"`
	// Counts of violating findings, present only for a rule that was judged.
	AtOrAbove   *int `json:"atOrAboveThreshold,omitempty"`
	NewFindings *int `json:"newFindings,omitempty"`
	// Violations are the instances of the findings that violate a rule.
	Violations []string `json:"violations,omitempty"`
	// Exempted are the instances a rule did not judge because they are accepted
	// debt. The counts above leave them out; the score does not.
	Exempted []string `json:"exempted,omitempty"`
}

// Tool identifies what produced the document.
type Tool struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	// BrowserCheckProtocol is the version of the embedded browser helper's protocol.
	BrowserCheckProtocol int `json:"browserCheckProtocol"`
}

// Scope is what the caller asked for, with the defaults filled in.
type Scope struct {
	Viewport Viewport `json:"viewport"`
	MaxLinks int      `json:"maxLinks"`
	// WeightBudget holds only the limits the caller set.
	WeightBudget map[string]int `json:"weightBudget,omitempty"`
	// StorageStateProvided says a storage state was given, not that it was
	// loaded or that the page accepted it.
	StorageStateProvided bool `json:"storageStateProvided"`
	// BaselineProvided says a baseline was given; Delta holds a comparison.
	BaselineProvided bool `json:"baselineProvided"`
}

type Viewport struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type Summary struct {
	Checks CheckCounts `json:"checks"`
	// Findings is absent when the scan gave no usable result.
	Findings *FindingCounts `json:"findings,omitempty"`
}

// CheckCounts account for every requested check: Requested is the sum of the
// others, and all but NotRun were attempted.
type CheckCounts struct {
	Requested  int `json:"requested"`
	Completed  int `json:"completed"`
	Incomplete int `json:"incomplete"`
	NotRun     int `json:"notRun"`
}

// FindingCounts account for every current finding, and with a baseline for
// every baseline finding.
type FindingCounts struct {
	Total int `json:"total"`
	// The rest are present only with a baseline. Accepted findings are in the
	// baseline and still on the page; Total is New plus Accepted.
	New      *int `json:"new,omitempty"`
	Accepted *int `json:"accepted,omitempty"`
	Fixed    *int `json:"fixed,omitempty"`
	// Changed counts the accepted findings that read differently now.
	Changed *int `json:"changed,omitempty"`
	// NotCompared baseline findings are not on the page, but this scan cannot
	// show that they are fixed, for example because their check did not fully run.
	NotCompared *int `json:"notCompared,omitempty"`
}

type Coverage struct {
	Complete bool    `json:"complete"`
	Page     Page    `json:"page"`
	Checks   []Check `json:"checks"`
}

type Page struct {
	Served      bool `json:"served"`
	HTTPStatus  *int `json:"httpStatus,omitempty"`
	Loaded      bool `json:"loaded"`
	NetworkIdle bool `json:"networkIdle"`
	// Document is present when the measured page is not the requested address.
	Document *MeasuredDocument `json:"document,omitempty"`
}

type Check struct {
	Check  string      `json:"check"`
	Status CheckStatus `json:"status"`
	// Reason says why the check is not completed.
	Reason string `json:"reason,omitempty"`
	// Limits are declared bounds the check stayed within.
	Limits   []string `json:"limits,omitempty"`
	Total    *int     `json:"total,omitempty"`
	Examined *int     `json:"examined,omitempty"`
}

type Finding struct {
	// Instance identifies this finding across scans of the same page, also at
	// another preview's address. Rule is the kind of problem. ID follows the
	// wording and ignores case, so two findings of one scan can share it.
	Instance string   `json:"instance"`
	ID       string   `json:"id"`
	Rule     string   `json:"rule"`
	Severity Severity `json:"severity"`
	Category string   `json:"category"`
	Message  string   `json:"message"`
	// Evidence depends on the rule and is not part of the contract.
	Evidence    any      `json:"evidence,omitempty"`
	URL         string   `json:"url,omitempty"`
	URLs        []string `json:"urls,omitempty"`
	OmittedURLs int      `json:"omittedUrls,omitempty"`
	Selector    string   `json:"selector,omitempty"`
	Suggestion  string   `json:"suggestion,omitempty"`
	Repro       string   `json:"repro,omitempty"`
	Occurrences int      `json:"occurrences,omitempty"`
}

// Delta compares two scans. New and Unchanged are findings of this scan; Fixed
// and NotCompared are findings of the baseline.
type Delta struct {
	New         []Finding         `json:"new"`
	Unchanged   []Finding         `json:"unchanged"`
	Fixed       []BaselineFinding `json:"fixed"`
	NotCompared []BaselineFinding `json:"notCompared,omitempty"`
	// Changed describes the findings of Unchanged that read differently now.
	Changed []Change `json:"changed,omitempty"`
	Verdict string   `json:"verdict"`
}

// BaselineFinding is a finding read from the baseline file. It has no rule or
// instance when an earlier release wrote that file, and any member that release wrote.
type BaselineFinding struct {
	ID       string   `json:"id"`
	Instance string   `json:"instance,omitempty"`
	Rule     string   `json:"rule,omitempty"`
	Severity Severity `json:"severity"`
	Category string   `json:"category"`
	Message  string   `json:"message"`
	URL      string   `json:"url,omitempty"`
	Selector string   `json:"selector,omitempty"`
}

// UnmarshalJSON keeps the members above and drops the others: a baseline is a
// file from outside, so what else it holds is not this scan's to vouch for.
func (f *BaselineFinding) UnmarshalJSON(data []byte) error {
	type plain BaselineFinding
	return json.Unmarshal(data, (*plain)(f))
}

var errDocument = errors.New("the scan result does not have the documented shape")

// Decode reads a document and refuses one that does not have the documented
// shape: another version, an unknown member, or a member that is missing or
// disagrees with the verdict. The caller has already checked that the evidence
// in it does not contradict itself.
func Decode(data []byte) (Document, error) {
	var document Document
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&document) != nil {
		return Document{}, errDocument
	}
	if _, err := decoder.Token(); err != io.EOF || !document.valid() {
		return Document{}, errDocument
	}
	return document, nil
}

func (d Document) valid() bool {
	if d.Version != Version || d.Tool.Name == "" || d.Tool.Version == "" || d.URL == "" ||
		len(d.Checks) == 0 || len(d.Checks) != len(d.Coverage.Checks) || len(d.Limitations) == 0 {
		return false
	}
	usable := d.Findings != nil
	if usable != (d.FindingCount != nil) || usable != (d.Score != nil) || usable != (d.Summary.Findings != nil) {
		return false
	}
	switch d.Verdict {
	case Pass:
		if !usable || !d.Coverage.Complete || len(d.Policy.Violations) > 0 || len(d.Reasons) > 0 {
			return false
		}
	case Fail:
		if !usable || len(d.Policy.Violations) == 0 || len(d.Reasons) == 0 {
			return false
		}
	case Incomplete:
		if len(d.Reasons) == 0 {
			return false
		}
	default:
		return false
	}
	if d.Summary.Checks != CountChecks(d.Coverage.Checks) {
		return false
	}
	if !usable {
		return d.Comparison == nil && d.Delta == nil && len(d.Policy.Violations) == 0
	}
	if !d.comparisonAgrees() {
		return false
	}
	instances := map[string]bool{}
	for _, finding := range *d.Findings {
		if finding.ID == "" || !ValidInstance(finding.Instance) || instances[finding.Instance] || !KnownRule(finding.Rule) || !strings.HasPrefix(finding.Rule, finding.Category+"/") ||
			!slices.Contains(Severities, finding.Severity) {
			return false
		}
		instances[finding.Instance] = true
	}
	for _, violation := range d.Policy.Violations {
		if !instances[violation] {
			return false
		}
	}
	for _, exempted := range d.Policy.Exempted {
		if debt := d.Debt(exempted); debt == nil || !debt.Exempts() || slices.Contains(d.Policy.Violations, exempted) {
			return false
		}
	}
	return *d.FindingCount == len(*d.Findings) && d.Summary.Findings.Total == len(*d.Findings)
}

// CountChecks accounts for the coverage of every requested check.
func CountChecks(checks []Check) CheckCounts {
	counts := CheckCounts{Requested: len(checks)}
	for _, check := range checks {
		switch check.Status {
		case Completed:
			counts.Completed++
		case NotRun:
			counts.NotRun++
		default:
			counts.Incomplete++
		}
	}
	return counts
}

// Movement says how a current finding relates to the baseline.
type Movement string

const (
	// NoBaseline means nothing was compared.
	NoBaseline Movement = ""
	New        Movement = "new"
	Accepted   Movement = "accepted"
)

// Movement returns how the finding of this instance relates to the baseline.
func (d Document) Movement(instance string) Movement {
	if d.Delta == nil {
		return NoBaseline
	}
	if slices.ContainsFunc(d.Delta.New, func(finding Finding) bool { return finding.Instance == instance }) {
		return New
	}
	return Accepted
}

// Violates reports whether the finding of this instance is a reason for FAIL. It
// is false for every finding of an INCOMPLETE scan, whose findings are not judged.
func (d Document) Violates(instance string) bool {
	return d.Verdict == Fail && slices.Contains(d.Policy.Violations, instance)
}

// CheckOf names the check that produces findings of a category.
func CheckOf(category string) string {
	if category == "network" || category == "telemetry" {
		return "console"
	}
	return category
}
