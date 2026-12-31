package scanresult

import (
	"regexp"
	"slices"
)

// Comparison says what a scan looked at and, with a baseline, whether the two
// scans could be compared.
type Comparison struct {
	Context  ComparisonContext   `json:"context"`
	Baseline *BaselineComparison `json:"baseline,omitempty"`
}

// ComparisonContext is what a scan was asked to look at. It names no
// credential: a query or fragment is only noted, and a session has the label
// its caller gave it. Page.Document says when another page was measured.
type ComparisonContext struct {
	// Version is the shape and meaning of this object, Rules that of the
	// rule names, the instances and the default weight budget.
	Version int    `json:"version"`
	Rules   int    `json:"rules"`
	Scanner string `json:"scanner"`
	// Project and Route identify a page at a declared address, Page any other.
	Project string   `json:"project,omitempty"`
	Route   string   `json:"route,omitempty"`
	Page    string   `json:"page,omitempty"`
	Mapped  []string `json:"mapped,omitempty"`
	// Unnamed lists URL parts that may choose the page and are not recorded.
	Unnamed  []string            `json:"unnamed,omitempty"`
	Scheme   string              `json:"scheme"`
	Auth     AuthContext         `json:"auth"`
	Viewport Viewport            `json:"viewport"`
	Settings MeasurementSettings `json:"settings"`
}

type AuthContext struct {
	State string `json:"state"`
	Label string `json:"label,omitempty"`
}

type MeasurementSettings struct {
	// MaxLinks is recorded only: coverage says which links were examined.
	MaxLinks *int `json:"maxLinks,omitempty"`
	// WeightBudget holds the values that replace the defaults.
	WeightBudget map[string]int `json:"weightBudget,omitempty"`
	// MeasuredOn is the caller's label for the machine and browser that
	// measured. Only metrics with the same label are compared.
	MeasuredOn string `json:"measuredOn,omitempty"`
}

// ComparisonStatus is whether the comparison with a baseline is complete.
type ComparisonStatus string

const (
	Compared             ComparisonStatus = "compared"
	ComparisonIncomplete ComparisonStatus = "incomplete"
)

// Matching is how findings were matched with those of the baseline.
type Matching string

const (
	ByInstance Matching = "instance"
	// ByWording matches a baseline from before instances existed. It can
	// establish a new finding, never a fixed one.
	ByWording Matching = "wording"
	// NotMatched means the baseline is about something else: there is no delta.
	NotMatched Matching = "none"
)

type BaselineComparison struct {
	Status    ComparisonStatus `json:"status"`
	MatchedBy Matching         `json:"matchedBy"`
	// Reasons say why the comparison is incomplete.
	Reasons []string `json:"reasons,omitempty"`
	Limits  []string `json:"limits,omitempty"`
	// Accepted says the baseline is one that was accepted in this project's
	// memory, and not a result file. Only that one has accepted debt.
	Accepted bool   `json:"accepted,omitempty"`
	Debt     []Debt `json:"debt,omitempty"`
	// Metrics is present when a scan says what measured it.
	Metrics *MetricMovement `json:"metrics,omitempty"`
}

// DebtState is whether an accepted-debt entry still applies.
type DebtState string

const (
	DebtActive DebtState = "active"
	// DebtExceeded means the finding is more severe than what was accepted.
	DebtExceeded DebtState = "exceeded"
	DebtExpired  DebtState = "expired"
)

// DebtObservation is whether this scan found the problem of a debt entry.
type DebtObservation string

const (
	Present DebtObservation = "present"
	Absent  DebtObservation = "absent"
	// Unknown means the scan cannot say, for example because the check did not fully run.
	Unknown DebtObservation = "unknown"
)

// Debt is a finding accepted for a reason and until a date. It is reported
// apart from the findings of the baseline, and the score always counts it.
type Debt struct {
	Instance string `json:"instance"`
	Rule     string `json:"rule"`
	// Severity is the one that was accepted.
	Severity Severity `json:"severity"`
	Reason   string   `json:"reason"`
	// Expires is the last day, in UTC, on which the entry applies.
	Expires  string          `json:"expires"`
	State    DebtState       `json:"state"`
	Observed DebtObservation `json:"observed"`
}

// Exempts reports whether the policies do not judge the entry's finding.
func (d Debt) Exempts() bool { return d.State == DebtActive && d.Observed == Present }

// MetricMovement puts measurements of two scans side by side. It never judges
// them: each side is one cold load, and nothing says how much they vary.
type MetricMovement struct {
	Compared bool `json:"compared"`
	// Reason says why nothing was compared.
	Reason     string   `json:"reason,omitempty"`
	MeasuredOn string   `json:"measuredOn,omitempty"`
	Values     []Metric `json:"values,omitempty"`
	Note       string   `json:"note"`
}

type Metric struct {
	Name     string  `json:"name"`
	Baseline float64 `json:"baseline"`
	Current  float64 `json:"current"`
}

// MeasuredDocument is the page the findings describe when it is not the
// requested address, for example after a redirect to a sign-in page.
type MeasuredDocument struct {
	// Project and Route identify a page at a declared address, Page any other.
	Project string `json:"project,omitempty"`
	Route   string `json:"route,omitempty"`
	Page    string `json:"page,omitempty"`
	Scheme  string `json:"scheme,omitempty"`
	// Unnamed lists URL parts that may choose the page and are not recorded.
	Unnamed []string `json:"unnamed,omitempty"`
	// Moved says the address changed during the checks, or was no web page.
	Moved bool `json:"moved,omitempty"`
}

// Named reports whether the record says which page was measured.
func (m *MeasuredDocument) Named() bool { return m == nil || (!m.Moved && len(m.Unnamed) == 0) }

// Same compares only the measured addresses. Before the browser receives
// a baseline, the caller checks the requested context, including Auth.
// nil means the requested address. An unnamed part prevents a match.
func (m *MeasuredDocument) Same(other *MeasuredDocument) bool {
	if m == nil || other == nil {
		return m == other
	}
	return m.Named() && other.Named() &&
		m.Project == other.Project && m.Route == other.Route && m.Page == other.Page && m.Scheme == other.Scheme
}

// Change is an accepted finding that reads differently than in the baseline.
type Change struct {
	ID               string   `json:"id"`
	Instance         string   `json:"instance"`
	Severity         Severity `json:"severity"`
	Message          string   `json:"message"`
	PreviousSeverity Severity `json:"previousSeverity"`
	PreviousMessage  string   `json:"previousMessage"`
}

// Escalated reports whether the finding became more severe.
func (c Change) Escalated() bool {
	return slices.Index(Severities, c.Severity) < slices.Index(Severities, c.PreviousSeverity)
}

var instance = regexp.MustCompile(`^[0-9a-f]{16}$`)

// ValidInstance reports whether value has the form of Finding.Instance.
func ValidInstance(value string) bool { return instance.MatchString(value) }

// BaselineComparison returns how the scan was compared, or nil without a baseline.
func (d Document) BaselineComparison() *BaselineComparison {
	if d.Comparison == nil {
		return nil
	}
	return d.Comparison.Baseline
}

// Debt returns the accepted-debt entry of a finding, or nil.
func (d Document) Debt(instance string) *Debt {
	return d.BaselineComparison().DebtOf(instance)
}

// DebtOf returns the entry of a finding, or nil. b may be nil.
func (b *BaselineComparison) DebtOf(instance string) *Debt {
	if b != nil {
		for index := range b.Debt {
			if b.Debt[index].Instance == instance {
				return &b.Debt[index]
			}
		}
	}
	return nil
}

// debtAgrees reports whether the debt entries fit the comparison and findings.
func (d Document) debtAgrees(baseline *BaselineComparison) bool {
	if len(baseline.Debt) > 0 && !baseline.Accepted {
		return false
	}
	severity := map[string]Severity{}
	for _, finding := range *d.Findings {
		severity[finding.Instance] = finding.Severity
	}
	seen := map[string]bool{}
	for _, entry := range baseline.Debt {
		found, present := severity[entry.Instance]
		worse := present && slices.Index(Severities, found) < slices.Index(Severities, entry.Severity)
		if seen[entry.Instance] || !ValidInstance(entry.Instance) || entry.Rule == "" || !slices.Contains(Severities, entry.Severity) || entry.Reason == "" || entry.Expires == "" {
			return false
		}
		seen[entry.Instance] = true
		if baseline.MatchedBy != ByInstance {
			// Nothing was matched, so no entry can be about a finding.
			if entry.Observed != Unknown {
				return false
			}
		} else if present != (entry.Observed == Present) {
			return false
		}
		if entry.State != DebtExpired && (entry.State == DebtExceeded) != (worse && entry.Observed == Present) {
			return false
		}
		if entry.Observed == Present && (d.Movement(entry.Instance) == New) != (entry.State == DebtExpired) {
			return false
		}
	}
	return true
}

// ComparisonGap reports whether a comparison was asked for and is incomplete.
func (d Document) ComparisonGap() bool {
	baseline := d.BaselineComparison()
	return baseline != nil && baseline.Status == ComparisonIncomplete
}

// Changed returns what the baseline said about an accepted finding that now
// reads differently, or nil.
func (d Document) Changed(instance string) *Change {
	if d.Delta != nil {
		for index := range d.Delta.Changed {
			if d.Delta.Changed[index].Instance == instance {
				return &d.Delta.Changed[index]
			}
		}
	}
	return nil
}

// comparisonAgrees reports whether the comparison, the delta and the verdict
// state the same.
func (d Document) comparisonAgrees() bool {
	baseline := d.BaselineComparison()
	if d.Comparison == nil || (baseline != nil) != d.Scope.BaselineProvided {
		return false
	}
	if baseline == nil {
		return d.Delta == nil && len(d.Policy.Exempted) == 0
	}
	if !d.debtAgrees(baseline) {
		return false
	}
	complete := baseline.Status == Compared
	if (!complete && baseline.Status != ComparisonIncomplete) || complete != (len(baseline.Reasons) == 0) ||
		(d.Verdict == Pass && !complete) || (d.Delta != nil) != (baseline.MatchedBy != NotMatched) {
		return false
	}
	switch baseline.MatchedBy {
	case ByInstance:
	case ByWording:
		// Such a baseline cannot show that anything was fixed.
		if complete || len(d.Delta.Fixed) > 0 {
			return false
		}
	case NotMatched:
		if complete {
			return false
		}
	default:
		return false
	}
	if d.Delta == nil {
		return true
	}
	for _, change := range d.Delta.Changed {
		if !slices.ContainsFunc(d.Delta.Unchanged, func(finding Finding) bool { return finding.Instance == change.Instance }) ||
			!slices.Contains(Severities, change.PreviousSeverity) {
			return false
		}
	}
	return true
}
