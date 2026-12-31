package scanresult

import (
	"slices"

	"github.com/Quality-Max/9lives-runner/internal/strictjson"
)

// ObservationVersion is the version of the scan_url result.
const ObservationVersion = 1

// Observation is what the scan_url MCP tool returns: the evidence of a scan
// without a policy, and so without a verdict. Its members are those of
// Document with the same name. `9l scan --baseline` accepts it.
type Observation struct {
	Version  int      `json:"version"`
	Tool     Tool     `json:"tool"`
	URL      string   `json:"url"`
	Checks   []string `json:"checks"`
	Coverage Coverage `json:"coverage"`

	Score        int       `json:"score"`
	Scoring      any       `json:"scoring,omitempty"`
	FindingCount int       `json:"findingCount"`
	Findings     []Finding `json:"findings"`

	Comparison Comparison `json:"comparison"`
	Delta      *Delta     `json:"delta,omitempty"`

	Metrics        any    `json:"metrics,omitempty"`
	ScreenshotPath string `json:"screenshotPath,omitempty"`
}

// DecodeObservation reads an observation and refuses one that does not have
// the documented shape. Like Decode it leaves to the caller whether the
// evidence contradicts itself.
func DecodeObservation(data []byte) (Observation, error) {
	var o Observation
	if strictjson.Exact(data, &o) != nil || o.Version != ObservationVersion || o.Tool.Name == "" || o.Tool.Version == "" || o.URL == "" ||
		len(o.Checks) == 0 || len(o.Checks) != len(o.Coverage.Checks) || o.Findings == nil || o.FindingCount != len(o.Findings) {
		return Observation{}, errDocument
	}
	for _, check := range o.Coverage.Checks {
		if !slices.Contains([]CheckStatus{Completed, Unfinished, NotRun}, check.Status) {
			return Observation{}, errDocument
		}
	}
	for _, finding := range o.Findings {
		if finding.ID == "" || !ValidInstance(finding.Instance) || !KnownRule(finding.Rule) || !slices.Contains(Severities, finding.Severity) {
			return Observation{}, errDocument
		}
	}
	// The comparison follows the same rules as in a document without a verdict.
	judged := Document{Decision: Decision{Verdict: Incomplete}, Comparison: &o.Comparison, Delta: o.Delta, Findings: &o.Findings,
		Scope: Scope{BaselineProvided: o.Comparison.Baseline != nil}}
	if !judged.comparisonAgrees() {
		return Observation{}, errDocument
	}
	return o, nil
}
