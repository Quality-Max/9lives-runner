package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/acceptedbaseline"
	"github.com/Quality-Max/9lives-runner/internal/browsercheck"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

// Two scans can be compared only when they looked at the same page of the same
// application in the same way. Every result therefore records what it looked
// at, and a baseline is matched against that record before its findings are.
// Whatever differs, or was never recorded, makes the comparison incomplete.

// comparisonVersion is the shape and meaning of comparisonContext.
const comparisonVersion = 1

// scanRules is the version of the rule names and instance keys in
// packages/browser-checks/src, and of the default weight budget. Raise it when
// one of them changes, so that older baselines are refused and not misread.
const scanRules = 2

// The recorded shape is part of the scan result contract.
type (
	comparisonContext   = scanresult.ComparisonContext
	authContext         = scanresult.AuthContext
	measurementSettings = scanresult.MeasurementSettings
	baselineComparison  = scanresult.BaselineComparison
)

// scanComparison is the comparison of one scan while it is being made.
type scanComparison struct {
	scanresult.Comparison
	// measured is the page the baseline's findings describe.
	measured *scanresult.MeasuredDocument
	// accepted is the baseline when it comes from the project's memory.
	accepted *acceptedbaseline.Baseline
	// was holds what the metrics of the baseline can be compared by.
	was measuredScan
}

var (
	contextLabel  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	dotSegment    = regexp.MustCompile(`(?i)(?:^|/)(?:\.|%2e){1,2}(?:/|$)`)
	telemetryPath = regexp.MustCompile(`(?i)/array/[^/]+/config\b`)
)

// privatePath covers path parameters and the project identifier embedded
// in telemetry configuration URLs. Discard the path as a whole if a value
// would otherwise be copied into a report or used to identify a page.
func privatePath(path string) bool {
	decoded, err := url.PathUnescape(path)
	return err != nil || strings.Contains(decoded, ";") || telemetryPath.MatchString(decoded)
}

const labelRule = "1 to 32 lowercase letters, digits and hyphens"

// address is a URL reduced to what a browser would treat as its origin and path.
type address struct{ scheme, host, path string }

func parseAddress(raw string) (address, *url.URL, bool) {
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || parsed.User != nil {
		return address{}, nil, false
	}
	host := strings.ToLower(parsed.Host)
	if port := parsed.Port(); port == "" || (parsed.Scheme == "http" && port == "80") || (parsed.Scheme == "https" && port == "443") {
		host = strings.TrimSuffix(strings.TrimSuffix(host, port), ":")
	}
	path := parsed.EscapedPath()
	if path == "" {
		path = "/"
	}
	return address{parsed.Scheme, host, path}, parsed, true
}

func (a address) String() string { return a.scheme + "://" + a.host + a.path }

// environmentMappings validates declared addresses. Names are sorted and each
// base ends with a slash, so /pr-1 cannot also claim /pr-10.
func environmentMappings(declared map[string]string) ([]map[string]string, error) {
	var mappings []map[string]string
	bases := map[address]bool{}
	for _, name := range slices.Sorted(maps.Keys(declared)) {
		if !contextLabel.MatchString(name) {
			return nil, toolError{"a mapped name must be " + labelRule}
		}
		base, parsed, ok := parseAddress(declared[name])
		if !ok || parsed.RawQuery != "" || parsed.ForceQuery || strings.Contains(declared[name], "#") || ambiguousPath(declared[name], base.path) || privatePath(base.path) {
			return nil, toolError{"the address mapped to " + name + " must be an absolute http or https URL without credentials, query, fragment or dot segments"}
		}
		base.path = strings.TrimSuffix(base.path, "/") + "/"
		if bases[base] {
			return nil, toolError{"two names are mapped to the same address"}
		}
		bases[base] = true
		mappings = append(mappings, map[string]string{"name": name, "base": base.String()})
	}
	return mappings, nil
}

// ambiguousPath reports a path that a browser resolves to another one.
func ambiguousPath(raw, path string) bool {
	return dotSegment.MatchString(path) || strings.Contains(raw, `\`)
}

// comparison describes what this scan looks at. viewport and budget are the
// values the helper is given.
func (a scanArguments) comparison(mappings []map[string]string, checks []string, viewport browserViewport, budget map[string]int) (*scanComparison, error) {
	target, parsed, ok := parseAddress(a.URL)
	if !ok {
		return nil, toolError{"url must be an absolute http or https URL"}
	}
	context := comparisonContext{Version: comparisonVersion, Rules: scanRules, Scanner: version, Scheme: target.scheme, Viewport: scanresult.Viewport(viewport), Auth: authContext{State: "anonymous"}}
	if a.StorageStatePath != "" {
		context.Auth = authContext{State: "session", Label: a.AuthContext}
	} else if a.AuthContext != "" {
		return nil, toolError{"an authentication context labels a storage state; omit it for an anonymous scan"}
	}
	if a.AuthContext != "" && !contextLabel.MatchString(a.AuthContext) {
		return nil, toolError{"the authentication context must be a label of " + labelRule + ", never a credential"}
	}
	longest := 0
	for _, mapping := range mappings {
		context.Mapped = append(context.Mapped, mapping["name"])
		base, _, _ := parseAddress(mapping["base"])
		path := target.path
		if path+"/" == base.path {
			path = base.path
		}
		if base.scheme == target.scheme && base.host == target.host && strings.HasPrefix(path, base.path) && len(base.path) > longest {
			longest = len(base.path)
			context.Project, context.Route = mapping["name"], "/"+strings.TrimPrefix(path, base.path)
		}
	}
	switch {
	case len(mappings) > 0 && (context.Project == "" || ambiguousPath(a.URL, target.path)):
		return nil, toolError{"the scanned URL is not inside any mapped address"}
	case len(mappings) == 0:
		context.Page = target.String()
	}
	if a.MeasuredOn != "" {
		if !contextLabel.MatchString(a.MeasuredOn) {
			return nil, toolError{"the measurement label must be " + labelRule}
		}
		if !slices.Contains(checks, "performance") && !slices.Contains(checks, "weight") {
			return nil, toolError{"a measurement label needs the performance or weight check"}
		}
		context.Settings.MeasuredOn = a.MeasuredOn
	}
	if a.Route != "" {
		if len(mappings) == 0 {
			return nil, toolError{"a route names a page of a mapped address; map the address too"}
		}
		if !validRoute(a.Route) {
			return nil, toolError{"route must start with / and have no query, fragment, spaces or dot segments, credentials or path parameters"}
		}
		context.Route = a.Route
	} else {
		if parsed.RawQuery != "" {
			context.Unnamed = append(context.Unnamed, "query")
		}
		if parsed.Fragment != "" {
			context.Unnamed = append(context.Unnamed, "fragment")
		}
		if privatePath(target.path) {
			context.Unnamed = append(context.Unnamed, "path parameter")
			if context.Project == "" {
				target.path = "/"
				context.Page = target.String()
			} else {
				context.Route = "/"
			}
		}
	}
	if slices.Contains(checks, "links") {
		links := 50
		if a.MaxLinks != nil {
			links = *a.MaxLinks
		}
		context.Settings.MaxLinks = &links
	}
	if slices.Contains(checks, "weight") {
		context.Settings.WeightBudget = budget
	}
	return &scanComparison{Comparison: scanresult.Comparison{Context: context}}, nil
}

// UnmarshalJSON reads only the versions of a context another version of 9l
// wrote: its other fields can mean something else.
func (c *scanComparison) UnmarshalJSON(data []byte) error {
	var recorded struct {
		Context  json.RawMessage     `json:"context"`
		Baseline *baselineComparison `json:"baseline"`
	}
	var versions struct{ Version, Rules *int }
	if json.Unmarshal(data, &recorded) != nil || json.Unmarshal(recorded.Context, &versions) != nil || versions.Version == nil || versions.Rules == nil {
		return errScanEvidence
	}
	c.Baseline = recorded.Baseline
	if *versions.Version != comparisonVersion {
		c.Context = comparisonContext{Version: *versions.Version, Rules: *versions.Rules}
		return nil
	}
	return json.Unmarshal(recorded.Context, &c.Context)
}

func validRoute(route string) bool {
	return strings.HasPrefix(route, "/") && len(route) <= 512 && !privatePath(route) && !strings.ContainsAny(route, "?#\\") && !dotSegment.MatchString(route) &&
		!strings.ContainsFunc(route, func(r rune) bool { return r <= ' ' || r == 0x7f })
}

// validContext reports whether a recorded context can have been written by 9l.
func validContext(c comparisonContext) bool {
	if c.Version != comparisonVersion {
		return c.Version > 0
	}
	declared := c.Project != ""
	if declared != (c.Page == "") || declared != (c.Route != "") || declared != slices.Contains(c.Mapped, c.Project) || (declared && !validRoute(c.Route)) {
		return false
	}
	if !declared {
		page, parsed, ok := parseAddress(c.Page)
		if len(c.Mapped) > 0 || !ok || privatePath(page.path) || page.String() != c.Page || page.scheme != c.Scheme || parsed.RawQuery != "" || parsed.Fragment != "" {
			return false
		}
	}
	for index, name := range c.Mapped {
		if !contextLabel.MatchString(name) || (index > 0 && c.Mapped[index-1] >= name) {
			return false
		}
	}
	if c.Scheme != "http" && c.Scheme != "https" {
		return false
	}
	if (c.Auth.State != "anonymous" && c.Auth.State != "session") || (c.Auth.Label != "" && (c.Auth.State != "session" || !contextLabel.MatchString(c.Auth.Label))) {
		return false
	}
	if c.Settings.MeasuredOn != "" && !contextLabel.MatchString(c.Settings.MeasuredOn) {
		return false
	}
	return validUnnamed(c.Unnamed) && c.Viewport.Width > 0 && c.Viewport.Height > 0
}

// These tags can appear in reasons in Markdown and MCP output.
func validUnnamed(parts []string) bool {
	for index, part := range parts {
		if !slices.Contains([]string{"query", "fragment", "path parameter"}, part) || slices.Contains(parts[:index], part) {
			return false
		}
	}
	return true
}

// validDocument reports whether 9l can have recorded this measured page.
func validDocument(m *scanresult.MeasuredDocument) bool {
	if m == nil {
		return true
	}
	if !validUnnamed(m.Unnamed) {
		return false
	}
	if m.Project == "" && m.Page == "" {
		return m.Moved && m.Route == "" && m.Scheme == ""
	}
	if m.Scheme != "http" && m.Scheme != "https" {
		return false
	}
	if m.Project != "" {
		return m.Page == "" && contextLabel.MatchString(m.Project) && strings.HasPrefix(m.Route, "/") && !privatePath(m.Route) && !strings.ContainsAny(m.Route, "?#")
	}
	page, parsed, ok := parseAddress(m.Page)
	return ok && m.Route == "" && !privatePath(page.path) && page.scheme == m.Scheme && parsed.RawQuery == "" && parsed.Fragment == ""
}

// baselineScan is the part of an accepted baseline that a comparison needs.
type baselineScan struct {
	URL        string          `json:"url"`
	Checks     []string        `json:"checks"`
	Coverage   *scanCoverage   `json:"coverage"`
	Comparison *scanComparison `json:"comparison"`
	Findings   json.RawMessage `json:"findings"`
	Metrics    json.RawMessage `json:"metrics,omitempty"`
}

// against records whether baseline can be compared with this scan. checks are
// the ones this scan runs.
func (c *scanComparison) against(baseline baselineScan, checks []string) {
	result := &baselineComparison{MatchedBy: scanresult.NotMatched}
	c.Baseline = result
	defer c.settle()
	if baseline.Coverage != nil {
		c.measured = baseline.Coverage.Page.Document
	}
	c.was = measuredBy(baseline)
	refuse := func(format string, args ...any) {
		result.Reasons = append(result.Reasons, fmt.Sprintf(format, args...))
	}

	if baseline.Comparison == nil {
		refuse("the baseline does not record what it looked at, because an earlier version saved it; save a new one with a scan without a baseline")
		// The URL such a result shows has no query or fragment, and it says
		// nothing about a session. With one of them here, a finding that looks
		// new can come from another page or another user.
		page, _, ok := parseAddress(baseline.URL)
		switch {
		case len(c.Context.Unnamed) > 0:
			refuse("the URL has a %s, and the baseline does not say whether it had the same", strings.Join(c.Context.Unnamed, " and a "))
		case c.Context.Auth.State != "anonymous":
			refuse("this scan uses a session, and the baseline does not say whether it did")
		case ok && page.String() == c.Context.Page:
			result.MatchedBy = scanresult.ByWording
		}
		return
	}
	was, is := baseline.Comparison.Context, c.Context
	if was.Version != is.Version || was.Rules != is.Rules {
		refuse("the baseline uses comparison version %d with rules %d and this 9l uses %d with rules %d; save a new one with a scan without a baseline", was.Version, was.Rules, is.Version, is.Rules)
		return
	}
	switch {
	case (was.Project == "") != (is.Project == ""):
		refuse("only one of the two scans maps its address to an application")
	case was.Project != is.Project:
		refuse("the baseline is about another application")
	case was.Page != is.Page:
		refuse("the baseline is about another page; map both addresses to one name if they serve the same application")
	case was.Route != is.Route:
		refuse("the baseline is about another route")
	case !slices.Equal(was.Mapped, is.Mapped):
		refuse("the two scans map different names")
	}
	if unnamed := slices.Concat(was.Unnamed, is.Unnamed); len(unnamed) > 0 {
		refuse("the URL has a %s, which is not recorded; name the page with a mapped address and a route", strings.Join(uniqueStrings(unnamed), " and a "))
	}
	switch {
	case was.Auth.State != is.Auth.State:
		refuse("only one of the two scans used a session")
	case was.Auth.State == "session" && (was.Auth.Label == "" || is.Auth.Label == ""):
		refuse("a scan with a session has no authentication context label")
	case was.Auth.Label != is.Auth.Label:
		refuse("the scans have different authentication contexts")
	}
	if !c.measured.Named() {
		refuse("%s", unnamedDocument)
	}
	if was.Viewport != is.Viewport {
		refuse("the viewport was %dx%d and is %dx%d", was.Viewport.Width, was.Viewport.Height, is.Viewport.Width, is.Viewport.Height)
	}

	ran := map[string]bool{}
	if baseline.Coverage != nil {
		for _, entry := range baseline.Coverage.Checks {
			ran[entry.Check] = entry.Status == "completed"
			if entry.Total != nil && *entry.Examined < *entry.Total {
				result.Limits = append(result.Limits, fmt.Sprintf("%s: the baseline examined %d of %d", entry.Check, *entry.Examined, *entry.Total))
			}
		}
	}
	both := func(check string) bool { return ran[check] && slices.Contains(checks, check) }
	if both("weight") && !maps.Equal(was.Settings.WeightBudget, is.Settings.WeightBudget) {
		refuse("the weight budgets differ")
	}
	if was.Scheme != is.Scheme {
		if affected := slices.DeleteFunc([]string{"security_headers", "cookies", "mixed_content"}, func(check string) bool { return !both(check) }); len(affected) > 0 {
			refuse("one scan used http and the other https, which changes what %s report", strings.Join(affected, ", "))
		}
	}
	if len(result.Reasons) > 0 {
		return
	}
	// The scans are about the same page. A check only one of them ran leaves
	// that part open, and the rest is still worth reporting.
	result.MatchedBy = scanresult.ByInstance
	for _, check := range browsercheck.Checks {
		switch {
		case ran[check] && !slices.Contains(checks, check):
			refuse("%s: in the baseline, not run now", check)
		case !ran[check] && slices.Contains(checks, check):
			refuse("%s: not run in the baseline", check)
		}
	}
}

const (
	otherDocument   = "the requested address led to another page than in the baseline, such as a sign-in page"
	unnamedDocument = "the page changed its address in a way that is not recorded; scan the address it leads to, with a mapped address and a route if a query or fragment chooses the page"
)

// settle derives the status from the reasons.
func (c *scanComparison) settle() {
	c.Baseline.Status = scanresult.Compared
	if len(c.Baseline.Reasons) > 0 {
		c.Baseline.Status = scanresult.ComparisonIncomplete
	}
}

// observe takes the measured page into account, which is known only after the
// scan. The helper applies the same rule and then returns no delta; a result
// in which the two disagree is refused as evidence.
func (c *scanComparison) observe(result json.RawMessage) {
	if c.Baseline == nil {
		return
	}
	var seen struct {
		Coverage *scanCoverage `json:"coverage"`
	}
	if json.Unmarshal(result, &seen) != nil || seen.Coverage == nil {
		return
	}
	is := seen.Coverage.Page.Document
	reason := ""
	switch {
	case !is.Named():
		reason = unnamedDocument
	case c.Baseline.MatchedBy == scanresult.ByWording && is != nil:
		reason = "the requested address led to another page, and the baseline does not say whether it did then"
	case c.Baseline.MatchedBy == scanresult.ByInstance && !is.Same(c.measured):
		reason = otherDocument
	}
	if reason != "" {
		c.Baseline.MatchedBy = scanresult.NotMatched
		c.Baseline.Reasons = append(c.Baseline.Reasons, reason)
		c.settle()
	}
}

// withComparison adds what the scan looked at to the helper's result.
func (c *scanComparison) withComparison(result json.RawMessage) json.RawMessage {
	c.observe(result)
	c.addDebt(result)
	c.addMetrics(result)
	encoded, err := json.Marshal(c.Comparison)
	trimmed := strings.TrimSpace(string(result))
	if err != nil || len(trimmed) <= 2 || trimmed[0] != '{' {
		return result
	}
	return json.RawMessage(`{"comparison":` + string(encoded) + "," + trimmed[1:])
}

const unlabelledSession = "this session has no authentication context label and cannot be compared"

func (c *scanComparison) unlabelled() bool {
	return c.Context.Auth.State == "session" && c.Context.Auth.Label == ""
}

// withLine puts an incomplete comparison under the title of a rendered
// report. The scan command states it in its verdict instead.
func (c *scanComparison) withLine(text, format string) string {
	if more := acceptedText(c.Baseline); more != "" && format != "issue" {
		title, rest, _ := strings.Cut(text, "\n\n")
		text = title + more + "\n\n" + rest
	}
	var line string
	switch {
	case c.Baseline != nil && c.Baseline.Status == scanresult.ComparisonIncomplete:
		line = "baseline comparison incomplete: " + strings.Join(c.Baseline.Reasons, "; ")
	case c.unlabelled():
		line = unlabelledSession
	default:
		return text
	}
	if format == "issue" {
		return "<!-- 9lives: " + line + " -->\n" + text
	}
	title, rest, _ := strings.Cut(text, "\n\n")
	return title + "\n\n**⚠️ " + line + "**\n\n" + rest
}
