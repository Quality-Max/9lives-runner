package assessment

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"unicode/utf8"
)

const MaxBaselineBytes = 16 << 20

// BaselineFinding is the source-free record kept for each distinct origin.
type BaselineFinding struct {
	Fingerprint    string        `json:"fingerprint"`
	Rule           string        `json:"rule"`
	Code           string        `json:"code"`
	Classification string        `json:"classification"`
	Origin         FindingOrigin `json:"origin"`
	Status         string        `json:"status,omitempty"`
}

type BaselineScope struct {
	Mode         string   `json:"mode"`
	Policy       string   `json:"policy"`
	Inputs       []string `json:"inputs"`
	Requirements string   `json:"requirementsSHA256"`
	Screens      []string `json:"screenSHA256s"`
}

type Baseline struct {
	Version  int               `json:"version"`
	Scope    BaselineScope     `json:"scope"`
	Findings []BaselineFinding `json:"findings"`
	SHA256   string            `json:"sha256"`
}

func (b Baseline) checksum() string {
	b.SHA256 = ""
	raw, _ := json.Marshal(b)
	return digest(raw)
}

func LoadBaseline(data []byte) (Baseline, error) {
	var b Baseline
	if len(data) > MaxBaselineBytes || !utf8.Valid(data) || Decode(data, &b) != nil ||
		b.Version != 1 || b.Findings == nil || b.Scope.Inputs == nil || len(b.Scope.Inputs) == 0 || b.Scope.Screens == nil ||
		!sourceDigest.MatchString(b.SHA256) || b.checksum() != b.SHA256 {
		return Baseline{}, errors.New("invalid or incompatible assessment baseline; save a complete baseline with --write-baseline")
	}
	seen := map[originKey]bool{}
	for _, f := range b.Findings {
		k := originKey{f.Fingerprint, f.Origin}
		if !sourceDigest.MatchString(f.Fingerprint) || !identifier.MatchString(f.Rule) || !identifier.MatchString(f.Code) ||
			f.Origin.Path == "" || f.Origin.Line < 1 || f.Origin.Column < 1 || f.Origin.EndLine < f.Origin.Line ||
			f.Status != "" || seen[k] {
			return Baseline{}, errors.New("invalid finding inventory in assessment baseline")
		}
		switch f.Classification {
		case "informational", "unsupported", "suspected", "demonstrated":
		default:
			return Baseline{}, errors.New("invalid finding classification in assessment baseline")
		}
		seen[k] = true
	}
	return b, nil
}

type originKey struct {
	fingerprint string
	origin      FindingOrigin
}

// FindingSet groups findings by physical origin so the same helper reached by
// several tests uses one baseline entry. Identical spans at distinct locations
// retain their multiplicity, so adding a second copy can still gate.
type FindingSet struct {
	Scope    BaselineScope
	Complete bool
	reports  []*Report
	suite    *SuiteReport
}

func NewFindingSet(report *Report, suite *SuiteReport, inputs []string) (FindingSet, error) {
	set := FindingSet{Complete: true, suite: suite}
	scope := BaselineScope{Inputs: []string{}, Screens: []string{}}
	for _, input := range inputs {
		path, err := WorkspacePath(input)
		if err != nil {
			return set, errors.New("cannot resolve assessment baseline input")
		}
		scope.Inputs = append(scope.Inputs, path)
	}
	slices.Sort(scope.Inputs)
	scope.Inputs = slices.Compact(scope.Inputs)
	var screens []ScreenEvidence
	if suite == nil {
		scope.Mode, scope.Policy, scope.Requirements = "spec", report.Policy, report.RequirementsSHA256
		set.reports = []*Report{report}
		screens = report.Screens
	} else {
		scope.Mode, scope.Policy, scope.Requirements = "suite", suite.Policy, suite.RequirementsSHA256
		screens = suite.Screens
		for _, file := range suite.Files {
			if file.Report != nil {
				set.reports = append(set.reports, file.Report)
			} else {
				set.Complete = false
			}
		}
	}
	for _, r := range set.reports {
		set.Complete = set.Complete && !r.truncated && len(r.UnrecognizedTestImports) == 0
	}
	for _, screen := range screens {
		scope.Screens = append(scope.Screens, screen.SHA256)
		set.Complete = set.Complete && !screen.TestIDsTruncated
	}
	slices.Sort(scope.Screens)
	scope.Screens = slices.Compact(scope.Screens)
	set.Scope = scope
	return set, nil
}

func (s FindingSet) visit(visit func(*Finding)) {
	for _, report := range s.reports {
		for _, test := range report.Tests {
			for i := range test.Findings {
				visit(&test.Findings[i])
			}
		}
	}
}

func (s FindingSet) inventory() []BaselineFinding {
	byOrigin := map[originKey]BaselineFinding{}
	s.visit(func(f *Finding) {
		key := originKey{f.Fingerprint, f.Origin}
		old, found := byOrigin[key]
		if !found || (old.Classification == "informational" && f.Classification != "informational") {
			byOrigin[key] = BaselineFinding{Fingerprint: f.Fingerprint, Rule: f.Rule, Code: f.Code, Classification: f.Classification, Origin: f.Origin}
		}
	})
	current := make([]BaselineFinding, 0, len(byOrigin))
	for _, record := range byOrigin {
		current = append(current, record)
	}
	slices.SortFunc(current, func(a, b BaselineFinding) int {
		return cmp.Or(cmp.Compare(a.Origin.Path, b.Origin.Path), cmp.Compare(a.Origin.Line, b.Origin.Line),
			cmp.Compare(a.Origin.Column, b.Origin.Column), cmp.Compare(a.Fingerprint, b.Fingerprint))
	})
	return current
}

func (s FindingSet) Snapshot() Baseline {
	b := Baseline{Version: 1, Scope: s.Scope, Findings: s.inventory()}
	b.SHA256 = b.checksum()
	return b
}

func (s FindingSet) Origins() []string {
	paths := map[string]bool{}
	s.visit(func(f *Finding) { paths[f.Origin.Path] = true })
	out := make([]string, 0, len(paths))
	for path := range paths {
		out = append(out, path)
	}
	slices.Sort(out)
	return out
}

// Compare tags current origins and returns the number of visible new concerns.
// Consume matching unchanged origins first so an identical added occurrence is
// the one flagged by --since. An informational finding cannot accept a concern.
func (s FindingSet) Compare(b Baseline, changed func(FindingOrigin) bool) (int, error) {
	scope := s.Scope
	if b.Scope.Mode != scope.Mode || b.Scope.Policy != scope.Policy || b.Scope.Requirements != scope.Requirements ||
		!slices.Equal(b.Scope.Inputs, scope.Inputs) || !slices.Equal(b.Scope.Screens, scope.Screens) {
		return 0, errors.New("assessment baseline does not match the assessment policy, input selection, requirements or screens")
	}
	type matchKey struct {
		id   string
		info bool
	}
	key := func(f BaselineFinding) matchKey { return matchKey{f.Fingerprint, f.Classification == "informational"} }
	remaining := map[matchKey][]BaselineFinding{}
	for _, f := range b.Findings {
		k := key(f)
		remaining[k] = append(remaining[k], f)
	}
	current := s.inventory()
	if changed != nil {
		slices.SortStableFunc(current, func(a, b BaselineFinding) int {
			if changed(a.Origin) == changed(b.Origin) {
				return 0
			}
			if changed(a.Origin) {
				return 1
			}
			return -1
		})
	}
	status := map[originKey]string{}
	fresh := 0
	for _, f := range current {
		k := key(f)
		state := "new"
		if known := remaining[k]; len(known) > 0 {
			state = "persisting"
			remaining[k] = known[1:]
		} else if !k.info && (changed == nil || changed(f.Origin)) {
			fresh++
		}
		status[originKey{f.Fingerprint, f.Origin}] = state
	}
	s.visit(func(f *Finding) { f.Status = status[originKey{f.Fingerprint, f.Origin}] })
	if changed == nil {
		var resolved []BaselineFinding
		for _, f := range b.Findings {
			k := key(f)
			if left := remaining[k]; len(left) > 0 && left[0] == f {
				f.Status = "resolved"
				resolved = append(resolved, f)
				remaining[k] = left[1:]
			}
		}
		if s.suite != nil {
			s.suite.Resolved = resolved
		} else {
			s.reports[0].Resolved = resolved
		}
	}
	return fresh, nil
}

func (s FindingSet) Filter(changed func(FindingOrigin) bool) {
	for _, report := range s.reports {
		for i := range report.Tests {
			t := &report.Tests[i]
			t.Findings = slices.DeleteFunc(t.Findings, func(f Finding) bool { return !changed(f.Origin) })
		}
	}
	if s.suite != nil {
		s.suite.Summary.Rules = map[string]int{}
		s.suite.Summary.Findings = 0
		suiteGaps := map[CountKey]bool{}
		for _, report := range s.reports {
			s.suite.Summary.Findings += countFindings(*report, s.suite.Summary.Rules, suiteGaps)
		}
	}
}
