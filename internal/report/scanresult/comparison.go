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
		return d.Delta == nil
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
