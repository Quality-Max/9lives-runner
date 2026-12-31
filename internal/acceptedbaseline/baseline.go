// Package acceptedbaseline keeps the scan findings a project has accepted, in
// one small file per page and way of looking at it below .9lives/memory. A
// file is written only by an explicit command. It holds what a later
// comparison needs and no page text, address, credential or time.
package acceptedbaseline

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/report/plain"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
	"github.com/Quality-Max/9lives-runner/internal/runner"
	"github.com/Quality-Max/9lives-runner/internal/strictjson"
)

// Version is the version of the file.
const Version = 1

const (
	maxFileBytes   = 2 << 20
	maxFindings    = 5000
	maxDebt        = 500
	maxReasonBytes = 200
	// MaxDebtDays is how far ahead a debt entry may expire.
	MaxDebtDays = 365
	dateLayout  = "2006-01-02"
)

// Baseline is what a project has accepted for one page.
type Baseline struct {
	Version int `json:"version"`
	// Context is what the accepted scan looked at. It always names a declared
	// application and route.
	Context scanresult.ComparisonContext `json:"context"`
	Page    Page                         `json:"page"`
	// Checks are the ones the accepted scan completed.
	Checks   []Check   `json:"checks"`
	Findings []Finding `json:"findings"`
	// Debt is never also in Findings, so an expired entry is a new finding.
	Debt []Debt `json:"debt"`
	// Measurements are kept only from a scan that says what measured it.
	Measurements map[string]float64 `json:"measurements,omitempty"`
}

type Page struct {
	NetworkIdle bool                         `json:"networkIdle"`
	Document    *scanresult.MeasuredDocument `json:"document,omitempty"`
}

type Check struct {
	Check    string `json:"check"`
	Total    *int   `json:"total,omitempty"`
	Examined *int   `json:"examined,omitempty"`
}

// Finding identifies an accepted finding without its wording.
type Finding struct {
	Instance string              `json:"instance"`
	ID       string              `json:"id"`
	Rule     string              `json:"rule"`
	Severity scanresult.Severity `json:"severity"`
}

// Debt is a finding accepted for a reason and until a date.
type Debt struct {
	Finding
	Reason string `json:"reason"`
	// Expires is the last day, in UTC, on which the entry applies.
	Expires string `json:"expires"`
}

// Expired reports whether the entry no longer applies.
func (d Debt) Expired(now time.Time) bool { return now.UTC().Format(dateLayout) > d.Expires }

// Errors for a file that is not used. None repeats what the file holds.
var (
	ErrMissing     = errors.New("there is no such accepted baseline")
	ErrInvalid     = errors.New("the accepted baseline is malformed or was changed by hand in a way 9l does not accept")
	ErrUnsupported = errors.New("the accepted baseline has a file version this 9l does not support")
)

// secretShape matches tokens that need no name or scheme beside them.
var secretShape = regexp.MustCompile(`-----BEGIN |\b(?:gh[pousr]_|github_pat_|sk-|sk_live_|xox[abprs]-|glpat-|npm_)[A-Za-z0-9_-]{8,}|\bAKIA[A-Z0-9]{12,}|\beyJ[A-Za-z0-9_-]{8,}`)

// LooksSecret reports whether text has the form of a known credential. It is
// a second line of defence: another secret is not recognized.
func LooksSecret(text string) bool {
	return secretShape.MatchString(text) || runner.RedactText(text) != text
}

// CheckReason refuses a reason that cannot be shown on one line of a report,
// or that holds what looks like a credential.
func CheckReason(reason string) error {
	if strings.TrimSpace(reason) == "" || len(reason) > maxReasonBytes || plain.OneLine(reason, maxReasonBytes) != reason || LooksSecret(reason) {
		return errors.New("a reason must be one line of 1 to 200 bytes without credentials or repeated spaces")
	}
	return nil
}

// CheckExpiry refuses a date that is not one, or is too far ahead. An entry
// that has expired is still a valid entry.
func CheckExpiry(expires string, now time.Time) error {
	date, err := time.Parse(dateLayout, expires)
	if err != nil || date.Format(dateLayout) != expires {
		return errors.New("an expiry must be a date such as 2030-01-31")
	}
	if expires > now.UTC().AddDate(0, 0, MaxDebtDays).Format(dateLayout) {
		return errors.New("an expiry must be at most 365 days ahead")
	}
	return nil
}

// Key names the baseline for a context: the application, and a digest of the
// route, session and viewport. Everything else that must agree is compared
// after the file was selected, so that a difference is reported.
func Key(c scanresult.ComparisonContext) string {
	encoded, _ := json.Marshal([]any{c.Project, c.Route, c.Auth.State, c.Auth.Label, c.Viewport.Width, c.Viewport.Height})
	digest := sha256.Sum256(encoded)
	return c.Project + "-" + hex.EncodeToString(digest[:8])
}

var (
	keyForm = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}-[0-9a-f]{16}$`)
	idForm  = regexp.MustCompile(`^[0-9a-f]{1,64}$`)
)

// ValidKey reports whether key has the form of Key. It cannot name a path.
func ValidKey(key string) bool { return keyForm.MatchString(key) }

// Encode returns the file: the same accepted state always gives the same bytes.
func (b Baseline) Encode() ([]byte, error) {
	b.Version = Version
	b.Checks, b.Findings, b.Debt = append([]Check{}, b.Checks...), append([]Finding{}, b.Findings...), append([]Debt{}, b.Debt...)
	slices.SortFunc(b.Checks, func(x, y Check) int { return strings.Compare(x.Check, y.Check) })
	slices.SortFunc(b.Findings, func(x, y Finding) int { return strings.Compare(x.Instance, y.Instance) })
	slices.SortFunc(b.Debt, func(x, y Debt) int { return strings.Compare(x.Instance, y.Instance) })
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(b); err != nil {
		return nil, err
	}
	if out.Len() > maxFileBytes {
		return nil, errors.New("the accepted baseline would exceed its size limit")
	}
	return out.Bytes(), nil
}

// Decode reads the file of key. comparison is the version of the comparison
// context this 9l writes. A file with another one is returned with only its
// versions, because its other members can mean something else; the comparison
// then says so.
func Decode(key string, data []byte, comparison int, now time.Time) (Baseline, error) {
	reader := json.NewDecoder(bytes.NewReader(data))
	if len(data) > maxFileBytes || strictjson.Value(reader) != nil {
		return Baseline{}, ErrInvalid
	}
	if _, err := reader.Token(); err != io.EOF {
		return Baseline{}, ErrInvalid
	}
	var versions struct {
		Version *int
		Context *struct{ Version, Rules *int }
	}
	if json.Unmarshal(data, &versions) != nil || versions.Version == nil {
		return Baseline{}, ErrInvalid
	}
	if *versions.Version != Version {
		return Baseline{}, ErrUnsupported
	}
	if versions.Context == nil || versions.Context.Version == nil || versions.Context.Rules == nil {
		return Baseline{}, ErrInvalid
	}
	if *versions.Context.Version != comparison {
		return Baseline{Version: Version, Context: scanresult.ComparisonContext{Version: *versions.Context.Version, Rules: *versions.Context.Rules}}, nil
	}
	var b Baseline
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&b) != nil || !b.valid(now) || Key(b.Context) != key {
		return Baseline{}, ErrInvalid
	}
	// encoding/json matches names without regard to case. What was read must be
	// everything that was written, whatever the order and spacing.
	again, err := json.Marshal(b)
	if err != nil || !sameJSON(again, data) {
		return Baseline{}, ErrInvalid
	}
	return b, nil
}

func sameJSON(a, b []byte) bool {
	canonical := func(data []byte) []byte {
		var value any
		if json.Unmarshal(data, &value) != nil {
			return nil
		}
		encoded, _ := json.Marshal(value)
		return encoded
	}
	first := canonical(a)
	return first != nil && bytes.Equal(first, canonical(b))
}

func (b Baseline) valid(now time.Time) bool {
	if b.Context.Project == "" || len(b.Checks) == 0 || len(b.Findings) > maxFindings || len(b.Debt) > maxDebt {
		return false
	}
	checks := map[string]bool{}
	for _, check := range b.Checks {
		if check.Check == "" || checks[check.Check] || (check.Total == nil) != (check.Examined == nil) ||
			(check.Total != nil && (*check.Examined < 0 || *check.Examined > *check.Total)) {
			return false
		}
		checks[check.Check] = true
	}
	// Rules of another version are left to the comparison to refuse.
	seen := map[string]bool{}
	identified := func(f Finding) bool {
		category, _, found := strings.Cut(f.Rule, "/")
		ok := found && !seen[f.Instance] && scanresult.ValidInstance(f.Instance) && idForm.MatchString(f.ID) && len(f.Rule) <= 128 &&
			slices.Contains(scanresult.Severities, f.Severity) && checks[scanresult.CheckOf(category)]
		seen[f.Instance] = true
		return ok
	}
	for _, finding := range b.Findings {
		if !identified(finding) {
			return false
		}
	}
	for _, debt := range b.Debt {
		if !identified(debt.Finding) || CheckReason(debt.Reason) != nil || CheckExpiry(debt.Expires, now) != nil {
			return false
		}
	}
	for name := range b.Measurements {
		if !slices.Contains(MetricNames, name) {
			return false
		}
	}
	return len(b.Measurements) == 0 || b.Context.Settings.MeasuredOn != ""
}

// MetricNames are the measurements that can be compared, in report order.
var MetricNames = []string{"lcpMs", "fcpMs", "ttfbMs", "clsScore", "totalBytes", "requestCount"}
