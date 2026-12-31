// Package faults checks how an application behaves when one of its requests
// fails. A person declares the fault, the steps that cause the request and what
// the page must show; the browser helper injects and observes, and this package
// decides what the observation establishes. A fault that reached no request, or
// an expectation nobody read, is INCOMPLETE and never a pass.
package faults

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Quality-Max/9lives-runner/internal/adapters/playwrightsdk"
	"github.com/Quality-Max/9lives-runner/internal/strictjson"
)

// ScenariosVersion is the version of the scenario file.
const ScenariosVersion = 1

// Bounds of a scenario file.
const (
	MaxFileBytes     = 256 << 10
	maxScenarios     = 20
	maxSteps         = 20
	maxExpectations  = 10
	maxTextBytes     = 1000
	maxNameBytes     = 120
	maxDelayMS       = 30_000
	maxTimes         = 100
	minTimeoutMS     = 100
	maxTimeoutMS     = 30_000
	defaultTimeoutMS = 5_000
)

// Kind is what happens to a matching request.
type Kind string

const (
	Status Kind = "status"
	Empty  Kind = "empty"
	Abort  Kind = "abort"
	Delay  Kind = "delay"
)

// Action is one user step.
type Action string

const (
	Fill  Action = "fill"
	Click Action = "click"
)

// State is what an expectation says about its target.
type State string

const (
	Visible  State = "visible"
	Hidden   State = "hidden"
	Enabled  State = "enabled"
	Disabled State = "disabled"
	// Value compares a field's exact value, Text looks for contained text.
	Value State = "value"
	Text  State = "text"
)

// Kinds, Actions and States list the closed value sets, for the schema.
var (
	Kinds   = []Kind{Status, Empty, Abort, Delay}
	Actions = []Action{Fill, Click}
	States  = []State{Visible, Hidden, Enabled, Disabled, Value, Text}
	// emptyBodies are what an empty response can hold.
	emptyBodies = []string{"", "[]", "{}"}
)

// File is a scenario file.
type File struct {
	Version   int        `json:"version"`
	Scenarios []Scenario `json:"scenarios"`
}

// Scenario pairs one fault with the behavior the page must show.
type Scenario struct {
	Name string `json:"name"`
	// Page is the path to open, on the origin given on the command line.
	Page  string `json:"page"`
	Fault Fault  `json:"fault"`
	// Steps are performed after the page loaded. Without steps the page load
	// itself has to send the matching request.
	Steps    []Step        `json:"steps,omitempty"`
	Expect   []Expectation `json:"expect"`
	Recovery *Recovery     `json:"recovery,omitempty"`
	// TimeoutMS bounds each step, the wait for a matching request and each
	// group of expectations. Default 5000.
	TimeoutMS *int `json:"timeoutMs,omitempty"`
}

// Fault names a request and what to do to it.
type Fault struct {
	Kind   Kind   `json:"kind"`
	Method string `json:"method"`
	// Origin is the page's origin unless given.
	Origin string `json:"origin,omitempty"`
	// Path is matched exactly, or as a prefix when it ends with "*".
	Path string `json:"path"`
	// Status is the HTTP status of a "status" fault.
	Status *int `json:"status,omitempty"`
	// Body is the body of an "empty" fault: nothing, [] or {}.
	Body *string `json:"body,omitempty"`
	// DelayMS is how long a "delay" fault holds the request.
	DelayMS *int `json:"delayMs,omitempty"`
	// Times is the most requests to inject; later matches reach the server.
	Times *int `json:"times,omitempty"`
}

// Recovery is what a person does next, once the fault is lifted.
type Recovery struct {
	Steps  []Step        `json:"steps"`
	Expect []Expectation `json:"expect"`
}

type Step struct {
	Action Action  `json:"action"`
	Target Target  `json:"target"`
	Value  *string `json:"value,omitempty"`
}

type Expectation struct {
	Target Target  `json:"target"`
	State  State   `json:"state"`
	Value  *string `json:"value,omitempty"`
}

// Target finds one element by exactly one of role, label, test ID or text.
// Name narrows a role. All of them match exactly.
type Target struct {
	Role   string `json:"role,omitempty"`
	Name   string `json:"name,omitempty"`
	Label  string `json:"label,omitempty"`
	TestID string `json:"testId,omitempty"`
	Text   string `json:"text,omitempty"`
}

// String describes a target without markup.
func (t Target) String() string {
	switch {
	case t.Role != "" && t.Name != "":
		return fmt.Sprintf("%s %q", t.Role, t.Name)
	case t.Role != "":
		return t.Role
	case t.Label != "":
		return fmt.Sprintf("label %q", t.Label)
	case t.TestID != "":
		return fmt.Sprintf("test ID %q", t.TestID)
	}
	return fmt.Sprintf("text %q", t.Text)
}

var (
	methods     = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"}
	rolePattern = regexp.MustCompile(`^[a-z]{1,40}$`)
)

// Parse reads a scenario file. Its errors name the scenario and member, and
// never repeat a value from the file.
func Parse(data []byte) (File, error) {
	if len(data) > MaxFileBytes {
		return File{}, errors.New("the scenario file exceeds 256 KiB")
	}
	if !utf8.Valid(data) || strictjson.Value(json.NewDecoder(bytes.NewReader(data))) != nil {
		return File{}, errors.New("the scenario file is not valid JSON, or has a null or repeated member")
	}
	var file File
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return File{}, errors.New("the scenario file has an unknown member or a member of the wrong type; see docs/faults.md")
	}
	if _, err := decoder.Token(); err != io.EOF {
		return File{}, errors.New("the scenario file holds more than one JSON value")
	}
	if file.Version != ScenariosVersion {
		return File{}, fmt.Errorf("the scenario file needs \"version\": %d", ScenariosVersion)
	}
	if len(file.Scenarios) == 0 || len(file.Scenarios) > maxScenarios {
		return File{}, fmt.Errorf("the scenario file needs 1 to %d scenarios", maxScenarios)
	}
	names := map[string]bool{}
	for index := range file.Scenarios {
		scenario := &file.Scenarios[index]
		if err := scenario.validate(); err != nil {
			return File{}, fmt.Errorf("scenario %d: %w", index+1, err)
		}
		if names[scenario.Name] {
			return File{}, fmt.Errorf("scenario %d: the name is already used", index+1)
		}
		names[scenario.Name] = true
	}
	return file, nil
}

func (s *Scenario) validate() error {
	if s.Name != strings.TrimSpace(s.Name) || !printable(s.Name, maxNameBytes) {
		return fmt.Errorf("name must be 1 to %d printable bytes", maxNameBytes)
	}
	if parsed, err := url.Parse(s.Page); err != nil || !localPath(s.Page) || strings.Contains(s.Page, "#") || parsed.Host != "" {
		return errors.New("page must be a path on the application, such as /checkout")
	}
	if err := s.Fault.validate(); err != nil {
		return err
	}
	if s.TimeoutMS != nil && (*s.TimeoutMS < minTimeoutMS || *s.TimeoutMS > maxTimeoutMS) {
		return fmt.Errorf("timeoutMs must be %d to %d", minTimeoutMS, maxTimeoutMS)
	}
	if err := validateSteps("steps", s.Steps); err != nil {
		return err
	}
	if err := validateExpectations("expect", s.Expect); err != nil {
		return err
	}
	if s.Recovery != nil {
		// An empty list says the page recovers by itself; a missing one says nothing.
		if s.Recovery.Steps == nil {
			return errors.New("recovery.steps is required; use [] when the page recovers without a step")
		}
		if err := validateSteps("recovery.steps", s.Recovery.Steps); err != nil {
			return err
		}
		return validateExpectations("recovery.expect", s.Recovery.Expect)
	}
	return nil
}

func (f *Fault) validate() error {
	if !slices.Contains(Kinds, f.Kind) {
		return errors.New("fault.kind must be status, empty, abort or delay")
	}
	if !slices.Contains(methods, f.Method) {
		return errors.New("fault.method must be one of " + strings.Join(methods, ", "))
	}
	if !localPath(f.Path) || strings.ContainsAny(f.Path, "?#") || strings.Contains(strings.TrimSuffix(f.Path, "*"), "*") {
		return errors.New("fault.path must be a path without a query, such as /api/orders, with at most one * at its end")
	}
	if f.Origin != "" {
		origin, err := HTTPOrigin(f.Origin)
		if err != nil {
			return errors.New("fault.origin must be an http or https origin")
		}
		f.Origin = origin
	}
	for _, only := range []struct {
		member string
		set    bool
		kind   Kind
	}{{"status", f.Status != nil, Status}, {"body", f.Body != nil, Empty}, {"delayMs", f.DelayMS != nil, Delay}} {
		if only.set && f.Kind != only.kind {
			return fmt.Errorf("fault.%s applies only to kind %s", only.member, only.kind)
		}
	}
	switch {
	case f.Kind == Status && (f.Status == nil || *f.Status < 400 || *f.Status > 599):
		return errors.New("fault.status must be 400 to 599")
	case f.Kind == Delay && (f.DelayMS == nil || *f.DelayMS < 1 || *f.DelayMS > maxDelayMS):
		return fmt.Errorf("fault.delayMs must be 1 to %d", maxDelayMS)
	case f.Body != nil && !slices.Contains(emptyBodies, *f.Body):
		return errors.New(`fault.body must be "", "[]" or "{}"`)
	case f.Times != nil && (*f.Times < 1 || *f.Times > maxTimes):
		return fmt.Errorf("fault.times must be 1 to %d", maxTimes)
	}
	return nil
}

func validateSteps(member string, steps []Step) error {
	if len(steps) > maxSteps {
		return fmt.Errorf("%s has more than %d steps", member, maxSteps)
	}
	for index, step := range steps {
		where := fmt.Sprintf("%s[%d]", member, index)
		if !slices.Contains(Actions, step.Action) {
			return errors.New(where + ".action must be fill or click")
		}
		if (step.Action == Fill) != (step.Value != nil) || (step.Value != nil && len(*step.Value) > maxTextBytes) {
			return fmt.Errorf("%s.value is required for fill, at most %d bytes, and not used by click", where, maxTextBytes)
		}
		if err := step.Target.validate(where); err != nil {
			return err
		}
	}
	return nil
}

// validateExpectations needs one expectation that requires an element to be
// there: "hidden" alone is also true of a blank page or a misspelled target.
func validateExpectations(member string, expectations []Expectation) error {
	if len(expectations) == 0 || len(expectations) > maxExpectations {
		return fmt.Errorf("%s needs 1 to %d expectations", member, maxExpectations)
	}
	present := false
	for index, expectation := range expectations {
		where := fmt.Sprintf("%s[%d]", member, index)
		if !slices.Contains(States, expectation.State) {
			return errors.New(where + ".state must be visible, hidden, enabled, disabled, value or text")
		}
		compares := expectation.State == Value || expectation.State == Text
		if compares != (expectation.Value != nil) || (compares && len(*expectation.Value) > maxTextBytes) {
			return fmt.Errorf("%s.value is required for the states value and text, at most %d bytes, and not used by others", where, maxTextBytes)
		}
		if expectation.State == Text && strings.TrimSpace(*expectation.Value) == "" {
			return errors.New(where + ".value must not be empty: every element contains it")
		}
		if err := expectation.Target.validate(where); err != nil {
			return err
		}
		present = present || expectation.State != Hidden
	}
	if !present {
		return errors.New(member + " needs an expectation other than hidden, which a blank page also satisfies")
	}
	return nil
}

func (t Target) validate(where string) error {
	given := 0
	for _, value := range []string{t.Role, t.Label, t.TestID, t.Text} {
		if value != "" {
			given++
		}
	}
	if given != 1 || (t.Name != "" && t.Role == "") {
		return errors.New(where + ".target needs exactly one of role, label, testId and text; name goes with role")
	}
	if t.Role != "" && !rolePattern.MatchString(t.Role) {
		return errors.New(where + ".target.role must be an ARIA role, such as button or alert")
	}
	for _, value := range []string{t.Name, t.Label, t.TestID, t.Text} {
		if value != "" && !printable(value, maxTextBytes) {
			return errors.New(where + ".target must be printable text")
		}
	}
	return nil
}

func (s Scenario) timeoutMS() int {
	if s.TimeoutMS == nil {
		return defaultTimeoutMS
	}
	return *s.TimeoutMS
}

// HTTPOrigin returns the canonical form of a bare http or https origin.
func HTTPOrigin(raw string) (string, error) {
	origin, err := playwrightsdk.CanonicalOrigin(raw)
	if err != nil || (!strings.HasPrefix(origin, "http://") && !strings.HasPrefix(origin, "https://")) {
		return "", errors.New("expected a bare http or https origin, such as http://localhost:3000")
	}
	return origin, nil
}

// localPath accepts a path that stays on its origin when joined to one.
func localPath(path string) bool {
	return printable(path, maxTextBytes) && strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//") && !strings.ContainsAny(path, `\ `)
}

func printable(value string, limit int) bool {
	return value != "" && len(value) <= limit && strings.IndexFunc(value, func(char rune) bool { return !unicode.IsPrint(char) }) < 0
}
