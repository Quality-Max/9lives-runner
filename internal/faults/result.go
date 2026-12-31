package faults

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Quality-Max/9lives-runner/internal/report/plain"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
	"github.com/Quality-Max/9lives-runner/internal/strictjson"
)

// ResultVersion is the version of the result document.
const ResultVersion = 1

// Observed is what the page showed for one expectation.
type Observed string

const (
	SeenVisible  Observed = "visible"
	SeenHidden   Observed = "hidden"
	SeenAbsent   Observed = "absent"
	SeenEnabled  Observed = "enabled"
	SeenDisabled Observed = "disabled"
	SeenMatches  Observed = "matches"
	SeenDiffers  Observed = "differs"
	// Ambiguous means several elements fit the target, Unreadable that it
	// could not be read. Neither says anything about the expectation.
	Ambiguous  Observed = "ambiguous"
	Unreadable Observed = "unreadable"
	// NotChecked is an expectation the scenario did not get to.
	NotChecked Observed = "not_checked"
)

// AllObserved is the closed value set, for the schema.
var AllObserved = []Observed{SeenVisible, SeenHidden, SeenAbsent, SeenEnabled, SeenDisabled, SeenMatches, SeenDiffers, Ambiguous, Unreadable, NotChecked}

// possible lists what the helper can observe for a state, the ones that meet
// it first.
func (s State) possible() (met, unmet []Observed) {
	switch s {
	case Visible:
		return []Observed{SeenVisible}, []Observed{SeenHidden, SeenAbsent}
	case Hidden:
		return []Observed{SeenHidden, SeenAbsent}, []Observed{SeenVisible}
	case Enabled:
		return []Observed{SeenEnabled}, []Observed{SeenDisabled, SeenHidden, SeenAbsent}
	case Disabled:
		return []Observed{SeenDisabled}, []Observed{SeenEnabled, SeenHidden, SeenAbsent}
	}
	return []Observed{SeenMatches}, []Observed{SeenDiffers, SeenHidden, SeenAbsent}
}

// ExpectationStatus is what an observation says about an expectation.
type ExpectationStatus string

const (
	Met   ExpectationStatus = "met"
	Unmet ExpectationStatus = "unmet"
	// Unknown is an expectation that was not read, or not read reliably.
	Unknown ExpectationStatus = "unknown"
)

// ExpectationStatuses is the closed value set, for the schema.
var ExpectationStatuses = []ExpectationStatus{Met, Unmet, Unknown}

// RequestOutcome is what happened to one matching request.
type RequestOutcome string

// RequestOutcomes is the closed value set: the fault was applied, "times" was
// used up, the fault was lifted for the recovery, or the scenario ended first.
var RequestOutcomes = []RequestOutcome{injected, passedThrough, afterLift, unfinished}

const (
	injected      RequestOutcome = "injected"
	passedThrough RequestOutcome = "passed_through"
	afterLift     RequestOutcome = "after_lift"
	unfinished    RequestOutcome = "unfinished"
)

// ResourceType is what the browser requested the URL for.
type ResourceType string

// ResourceTypes is the closed value set. Documents never match a fault, and
// the helper reports a type that is not listed as "other".
var ResourceTypes = []ResourceType{"stylesheet", "image", "media", "font", "script", "texttrack", "xhr", "fetch", "eventsource", "manifest", "beacon", "ping", "cspreport", "other"}

// Document is the result of one `9l faults` command.
type Document struct {
	Version int                `json:"version"`
	Tool    scanresult.Tool    `json:"tool"`
	Verdict scanresult.Verdict `json:"verdict"`
	Summary Summary            `json:"summary"`
	// Limitations say what this result does not establish.
	Limitations []string            `json:"limitations"`
	Origin      string              `json:"origin"`
	Viewport    scanresult.Viewport `json:"viewport"`
	Scenarios   []Result            `json:"scenarios"`
	// Repro is the Playwright spec written for the failed scenarios.
	Repro string `json:"repro,omitempty"`
}

// Summary accounts for every declared scenario: Declared is the sum of the others.
type Summary struct {
	Declared   int `json:"declared"`
	Passed     int `json:"passed"`
	Failed     int `json:"failed"`
	Incomplete int `json:"incomplete"`
}

// Result is what one scenario established.
type Result struct {
	Name    string             `json:"name"`
	Verdict scanresult.Verdict `json:"verdict"`
	// Reasons explain a verdict other than PASS.
	Reasons []string `json:"reasons,omitempty"`
	// Page is the path without its query.
	Page     string   `json:"page"`
	Fault    Fault    `json:"fault"`
	Coverage Coverage `json:"coverage"`
	Requests Requests `json:"requests"`
	// Expectations are the declared ones in order, those of the recovery last.
	Expectations []Judged `json:"expectations"`
	// Observations were seen but not declared, so they are never a reason.
	Observations []string `json:"observations,omitempty"`
}

// Coverage says how far a scenario got.
type Coverage struct {
	HTTPStatus             *int `json:"httpStatus,omitempty"`
	StepsDeclared          int  `json:"stepsDeclared"`
	StepsCompleted         int  `json:"stepsCompleted"`
	ExpectationsDeclared   int  `json:"expectationsDeclared"`
	ExpectationsDetermined int  `json:"expectationsDetermined"`
}

// Requests counts the requests that matched the fault.
type Requests struct {
	Matched  int `json:"matched"`
	Injected int `json:"injected"`
	// PassedThrough matched after "times" injections.
	PassedThrough int `json:"passedThrough"`
	// AfterLift matched once the fault was lifted for the recovery.
	AfterLift int `json:"afterLift"`
	// Samples are the first matching requests, without their query.
	Samples []Request `json:"samples"`
}

type Request struct {
	Method       string         `json:"method"`
	URL          string         `json:"url"`
	ResourceType ResourceType   `json:"resourceType"`
	Outcome      RequestOutcome `json:"outcome"`
}

// Judged is one expectation and what became of it. A declared value is not
// repeated: it can be what a person typed.
type Judged struct {
	Recovery bool              `json:"recovery"`
	Target   Target            `json:"target"`
	State    State             `json:"state"`
	Status   ExpectationStatus `json:"status"`
	Observed Observed          `json:"observed"`
}

func (j Judged) describe() string {
	what := map[State]string{Visible: "be visible", Hidden: "be hidden", Enabled: "be enabled", Disabled: "be disabled", Value: "have the declared value", Text: "contain the declared text"}
	return plain.OneLine(j.Target.String(), 200) + " should " + what[j.State]
}

// evidence is what the browser helper reports for one scenario.
type evidence struct {
	Page struct {
		HTTPStatus *int `json:"httpStatus,omitempty"`
	} `json:"page"`
	Stopped        string     `json:"stopped,omitempty"`
	StepsCompleted int        `json:"stepsCompleted"`
	Requests       Requests   `json:"requests"`
	Observed       []Observed `json:"observed"`
	Stability      stability  `json:"stability,omitempty"`
	Recovery       *struct {
		StepsCompleted int        `json:"stepsCompleted"`
		Observed       []Observed `json:"observed"`
		Stability      stability  `json:"stability,omitempty"`
	} `json:"recovery,omitempty"`
	Notes struct {
		PageErrors int  `json:"pageErrors"`
		NoText     bool `json:"noText"`
	} `json:"notes"`
}

// stability says how reading a group of expectations ended; see settle.ts.
type stability string

const (
	held         stability = "held"
	notMet       stability = "unmet"
	undetermined stability = "undetermined"
)

// readEvidence decodes one helper result. It has to be exactly what the type
// above encodes to: a member that is missing, unknown, repeated, null or
// spelled in another case is refused, as is anything after the value.
func readEvidence(raw json.RawMessage) (evidence, error) {
	var seen evidence
	strict := json.NewDecoder(bytes.NewReader(raw))
	if !utf8.Valid(raw) || strictjson.Value(strict) != nil {
		return evidence{}, errEvidence
	}
	if _, err := strict.Token(); err != io.EOF || json.Unmarshal(raw, &seen) != nil {
		return evidence{}, errEvidence
	}
	encoded, err := json.Marshal(seen)
	if err != nil {
		return evidence{}, errEvidence
	}
	var got, want any
	if json.Unmarshal(raw, &got) != nil || json.Unmarshal(encoded, &want) != nil || !reflect.DeepEqual(got, want) {
		return evidence{}, errEvidence
	}
	return seen, nil
}

// Check is a scenario on the application's origin.
type Check struct {
	Scenario
	Origin string
}

// On ties a scenario to the canonical origin it runs against.
func (s Scenario) On(origin string) Check { return Check{s, origin} }

// Args are the helper's arguments for one scenario.
func (s Check) Args(viewport scanresult.Viewport, allowPrivateNetwork bool) map[string]any {
	steps := s.Steps
	if steps == nil {
		steps = []Step{}
	}
	args := map[string]any{
		"url": s.Origin + s.Page, "viewport": viewport, "allowPrivateNetwork": allowPrivateNetwork,
		"fault": s.Fault, "steps": steps, "expect": s.Expect, "timeoutMs": s.timeoutMS(),
	}
	if s.Recovery != nil {
		args["recovery"] = s.Recovery
	}
	return args
}

// blank is the result of a scenario before anything is known about it.
func (s Scenario) blank() Result {
	page, _, _ := strings.Cut(s.Page, "?")
	result := Result{Name: s.Name, Verdict: scanresult.Incomplete, Page: page, Fault: s.Fault, Requests: Requests{Samples: []Request{}}}
	add := func(expectations []Expectation, recovery bool) {
		for _, each := range expectations {
			result.Expectations = append(result.Expectations, Judged{Recovery: recovery, Target: each.Target, State: each.State, Status: Unknown, Observed: NotChecked})
		}
	}
	add(s.Expect, false)
	result.Coverage.StepsDeclared = len(s.Steps)
	if s.Recovery != nil {
		add(s.Recovery.Expect, true)
		result.Coverage.StepsDeclared += len(s.Recovery.Steps)
	}
	result.Coverage.ExpectationsDeclared = len(result.Expectations)
	return result
}

// Incomplete is the result of a scenario without evidence to judge.
func (s Scenario) Incomplete(reason string) Result {
	result := s.blank()
	result.Reasons = []string{reason}
	return result
}

var errEvidence = errors.New("the browser check returned evidence that does not fit the scenario")

// Judge decides what the helper's evidence establishes. PASS needs a request
// the fault was applied to and every declared expectation met. FAIL needs the
// same request and an expectation that was read and not met. Everything else,
// also evidence that contradicts itself, is INCOMPLETE.
func (s Check) Judge(raw json.RawMessage) Result {
	seen, err := readEvidence(raw)
	if err != nil || !s.consistent(seen) {
		return s.Incomplete(errEvidence.Error())
	}

	result := s.blank()
	result.Coverage.HTTPStatus = seen.Page.HTTPStatus
	result.Coverage.StepsCompleted = seen.StepsCompleted
	result.Requests = seen.Requests
	for index, sample := range result.Requests.Samples {
		result.Requests.Samples[index].URL = plain.OneLine(sample.URL, maxURLBytes)
	}
	observed := seen.Observed
	if seen.Recovery != nil {
		result.Coverage.StepsCompleted += seen.Recovery.StepsCompleted
		observed = slices.Concat(observed, seen.Recovery.Observed)
	}
	var unmet, unknown []string
	for index := range observed {
		judged := &result.Expectations[index]
		judged.Observed = observed[index]
		met, notMet := judged.State.possible()
		if judged.Recovery && seen.Recovery.Stability == undetermined || !judged.Recovery && seen.Stability == undetermined {
			continue // Read, but not long enough to say more.
		}
		switch {
		case slices.Contains(met, judged.Observed):
			judged.Status = Met
		case slices.Contains(notMet, judged.Observed):
			judged.Status = Unmet
			unmet = append(unmet, fmt.Sprintf("%s%s; observed: %s", during(judged.Recovery), judged.describe(), judged.Observed))
		default:
			unknown = append(unknown, fmt.Sprintf("%s%s; the target is %s", during(judged.Recovery), judged.describe(), judged.Observed))
		}
		if judged.Status != Unknown {
			result.Coverage.ExpectationsDetermined++
		}
	}
	if seen.Stability == undetermined {
		unknown = append(unknown, s.unsettled(false))
	}
	if seen.Recovery != nil && seen.Recovery.Stability == undetermined {
		unknown = append(unknown, s.unsettled(true))
	}
	if seen.Notes.PageErrors > 0 {
		result.Observations = append(result.Observations, fmt.Sprintf("the page threw %d uncaught error(s) after it loaded", seen.Notes.PageErrors))
	}
	if seen.Notes.NoText {
		result.Observations = append(result.Observations, "the page showed no text after the fault")
	}

	switch {
	case seen.Requests.Injected == 0 && seen.Stopped != "page_not_served" && seen.Stopped != "step_failed":
		result.Reasons = []string{fmt.Sprintf("no request received the fault: %d matched %s %s", seen.Requests.Matched, s.Fault.Method, s.Fault.Path)}
	case len(unmet) > 0:
		result.Verdict, result.Reasons = scanresult.Fail, append(unmet, unknown...)
	case len(unknown) > 0:
		result.Reasons = unknown
	case seen.Stopped == "page_not_served":
		reason := "the page load returned no response"
		if seen.Page.HTTPStatus != nil {
			reason = fmt.Sprintf("the page answered HTTP %d", *seen.Page.HTTPStatus)
		}
		result.Reasons = []string{reason}
	case seen.Stopped == "step_failed":
		result.Reasons = []string{stepReason("step", s.Steps, seen.StepsCompleted)}
	case seen.Stopped == "recovery_step_failed":
		result.Reasons = []string{stepReason("recovery step", s.Recovery.Steps, seen.Recovery.StepsCompleted)}
	case s.Recovery != nil && seen.Requests.AfterLift == 0:
		result.Reasons = []string{fmt.Sprintf("no request matched %s %s after the fault was lifted, so the recovery was not observed", s.Fault.Method, s.Fault.Path)}
	default:
		result.Verdict = scanresult.Pass
	}
	return result
}

func (s Scenario) unsettled(recovery bool) string {
	return fmt.Sprintf("%sthe expectations could not be determined within %d ms: they were not seen to hold together for %d ms, nor to be unmet at the end", during(recovery), s.timeoutMS(), holdMS)
}

func during(recovery bool) string {
	if recovery {
		return "after the fault was lifted, "
	}
	return ""
}

func stepReason(noun string, steps []Step, completed int) string {
	step := steps[completed]
	return fmt.Sprintf("%s %d of %d (%s %s) could not be performed", noun, completed+1, len(steps), step.Action, plain.OneLine(step.Target.String(), 200))
}

// consistent reports whether the evidence describes this scenario and does not
// contradict itself. A list that is short, long or absent is not evidence.
func (s Check) consistent(seen evidence) bool {
	counts := seen.Requests
	for _, count := range []int{counts.Matched, counts.Injected, counts.PassedThrough, counts.AfterLift, seen.StepsCompleted, seen.Notes.PageErrors} {
		if count < 0 {
			return false
		}
	}
	if !s.accounted(counts) || !fits(seen.Observed, seen.Stability, s.Expect) {
		return false
	}
	if status := seen.Page.HTTPStatus; status != nil && (*status < 100 || *status > 599) {
		return false
	}
	served := seen.Page.HTTPStatus != nil && *seen.Page.HTTPStatus >= 200 && *seen.Page.HTTPStatus < 300
	read := len(seen.Observed) > 0
	switch seen.Stopped {
	case "page_not_served":
		return !served && !read && seen.StepsCompleted == 0 && seen.Recovery == nil
	case "step_failed":
		return served && !read && seen.StepsCompleted < len(s.Steps) && seen.Recovery == nil
	case "no_match":
		return served && !read && seen.StepsCompleted == len(s.Steps) && counts.Injected == 0 && seen.Recovery == nil
	case "", "recovery_step_failed":
	default:
		return false
	}
	if !served || !read || seen.StepsCompleted != len(s.Steps) || counts.Injected == 0 {
		return false
	}
	// The recovery is tried exactly when it was declared and the page first
	// showed everything it had to.
	if (seen.Recovery != nil) != (s.Recovery != nil && seen.Stability == held) || (seen.Recovery == nil && counts.AfterLift > 0) {
		return false
	}
	if seen.Recovery == nil {
		return seen.Stopped == ""
	}
	if !fits(seen.Recovery.Observed, seen.Recovery.Stability, s.Recovery.Expect) || seen.Recovery.StepsCompleted < 0 {
		return false
	}
	if seen.Stopped == "" {
		return len(seen.Recovery.Observed) > 0 && seen.Recovery.StepsCompleted == len(s.Recovery.Steps)
	}
	return len(seen.Recovery.Observed) == 0 && seen.Recovery.StepsCompleted < len(s.Recovery.Steps)
}

// fits reports whether every expectation was read, or none was, and the reads
// agree with how the group ended.
func fits(observed []Observed, ended stability, expectations []Expectation) bool {
	if len(observed) == 0 {
		return ended == ""
	}
	if len(observed) != len(expectations) {
		return false
	}
	all := true
	for index, each := range expectations {
		met, unmet := each.State.possible()
		all = all && slices.Contains(met, observed[index])
		if !slices.Contains(slices.Concat(met, unmet, []Observed{Ambiguous, Unreadable}), observed[index]) {
			return false
		}
	}
	return ended == undetermined || ended == held && all || ended == notMet && !all
}

// NewDocument combines the scenario results. One failed scenario fails the
// command; otherwise one incomplete scenario leaves it incomplete.
func NewDocument(tool scanresult.Tool, origin string, viewport scanresult.Viewport, results []Result) Document {
	document := Document{Version: ResultVersion, Tool: tool, Verdict: scanresult.Pass, Origin: origin, Viewport: viewport, Scenarios: results,
		Summary: Summary{Declared: len(results)},
		Limitations: []string{
			"each scenario ran once in Chromium, with the declared fault only; other requests, faults and pages were not tried",
			"expectations had to hold together for 500 ms in reads at most 250 ms apart; shorter changes between reads and later ones were not observed",
			"document loads, and requests reached through a redirect, never receive a fault",
		}}
	for _, result := range results {
		switch result.Verdict {
		case scanresult.Pass:
			document.Summary.Passed++
		case scanresult.Fail:
			document.Summary.Failed++
		default:
			document.Summary.Incomplete++
		}
	}
	switch {
	case document.Summary.Failed > 0:
		document.Verdict = scanresult.Fail
	case document.Summary.Incomplete > 0 || len(results) == 0:
		document.Verdict = scanresult.Incomplete
	}
	return document
}

// Headline says what the verdict follows from.
func (d Document) Headline() string {
	return fmt.Sprintf("%d of %d scenario(s) passed, %d failed, %d incomplete", d.Summary.Passed, d.Summary.Declared, d.Summary.Failed, d.Summary.Incomplete)
}

// Describe names the fault in words.
func (f Fault) Describe() string {
	what := ""
	switch f.Kind {
	case Status:
		what = fmt.Sprintf("HTTP %d", *f.Status)
	case Empty:
		what = "an empty response"
		if f.Body != nil && *f.Body != "" {
			what = "an empty " + *f.Body + " response"
		}
	case Abort:
		what = "a failed connection"
	case Delay:
		what = fmt.Sprintf("a delay of %d ms", *f.DelayMS)
	}
	what += " for " + f.Method + " " + f.Origin + f.Path
	if f.Times != nil {
		what += fmt.Sprintf(", at most %d time(s)", *f.Times)
	}
	return what
}

// Markdown renders the document for a person or a CI summary.
func (d Document) Markdown() string {
	var out strings.Builder
	fmt.Fprintf(&out, "# Fault recovery\n\n**Result: %s** · %s\n\n%s\n", d.Verdict, d.Headline(), code(d.Origin))
	for _, result := range d.Scenarios {
		fmt.Fprintf(&out, "\n## %s: %s\n\n", result.Verdict, code(result.Name))
		for _, reason := range result.Reasons {
			fmt.Fprintf(&out, "- **%s:** %s\n", map[bool]string{true: "Failed", false: "Incomplete"}[result.Verdict == scanresult.Fail], code(reason))
		}
		status := "no response recorded"
		if result.Coverage.HTTPStatus != nil {
			status = fmt.Sprintf("HTTP %d", *result.Coverage.HTTPStatus)
		}
		fmt.Fprintf(&out, "- Page: %s, %s\n- Fault: %s\n", code(result.Page), status, code(result.Fault.Describe()))
		counts := result.Requests
		fmt.Fprintf(&out, "- Requests: %d matched, %d injected, %d passed through, %d after the fault was lifted\n", counts.Matched, counts.Injected, counts.PassedThrough, counts.AfterLift)
		fmt.Fprintf(&out, "- Coverage: %d of %d steps performed, %d of %d expectations determined\n", result.Coverage.StepsCompleted, result.Coverage.StepsDeclared, result.Coverage.ExpectationsDetermined, result.Coverage.ExpectationsDeclared)
		for _, judged := range result.Expectations {
			fmt.Fprintf(&out, "- %s %s; observed: %s\n", judged.Status, code(during(judged.Recovery)+judged.describe()), strings.ReplaceAll(string(judged.Observed), "_", " "))
		}
		for _, note := range result.Observations {
			fmt.Fprintf(&out, "- Observed, not judged: %s\n", note)
		}
	}
	if d.Repro != "" {
		fmt.Fprintf(&out, "\nReproduction of the failed scenario(s): %s\n", code(d.Repro))
	}
	out.WriteString("\n## Limits\n\n")
	for _, limit := range d.Limitations {
		out.WriteString("- " + limit + "\n")
	}
	return out.String()
}

// code puts text in a code span, where Markdown and HTML have no effect.
func code(value string) string {
	return "`" + strings.ReplaceAll(plain.OneLine(value, 1200), "`", "'") + "`"
}
