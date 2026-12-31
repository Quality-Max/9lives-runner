package appenv

import (
	"crypto/rand"
	"encoding/hex"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/adapters/playwrightsdk"
)

// EnvironmentVersion is the version of the lifecycle record.
const EnvironmentVersion = 1

const (
	maxResources = 256
	// Generations and counts stay exact in every JSON implementation.
	maxGeneration    = 1<<31 - 1
	maxExecutedTests = 1_000_000
)

// State is what the engine has established about an environment.
type State string

const (
	// StateRequested: authorized; the provider has not been asked for anything.
	StateRequested State = "requested"
	// StateProvisioning: provider resources may exist.
	StateProvisioning State = "provisioning"
	// StateReady: every declared readiness condition was observed.
	StateReady State = "ready"
	// StateFailed: it will never become ready. Resources may still exist.
	StateFailed State = "failed"
	// StateStopped: the provider answered a complete listing for this exact
	// owner after stop was requested, and the listing was empty.
	StateStopped State = "stopped"
	// StateCleanupUnknown: stop was requested and deletion is not confirmed.
	StateCleanupUnknown State = "cleanup_unknown"
)

// Reason is why an environment failed. Free text never enters the record.
type Reason string

const (
	ReasonProvider         Reason = "provider_failed"
	ReasonResourceLimit    Reason = "resource_limit"
	ReasonServiceUnhealthy Reason = "service_unhealthy"
	ReasonStepFailed       Reason = "step_failed"
	ReasonSmokeFailed      Reason = "smoke_failed"
	ReasonDeadline         Reason = "deadline_exceeded"
	ReasonCanceled         Reason = "canceled"
	ReasonInterrupted      Reason = "interrupted"
)

// ResourceKind is a provider object an environment owns.
type ResourceKind string

const (
	ResourceContainer ResourceKind = "container"
	ResourceNetwork   ResourceKind = "network"
	ResourceVolume    ResourceKind = "volume"
	ResourceImage     ResourceKind = "image"
	ResourceSandbox   ResourceKind = "sandbox"
)

// Resource is an exact provider reference. It is recorded before anything
// depends on it, so a restarted engine can delete it and nothing else.
type Resource struct {
	Kind ResourceKind `json:"kind"`
	ID   string       `json:"id"`
}

// EndpointOrigin maps a declared endpoint to the origin a browser uses.
type EndpointOrigin struct {
	Name   string `json:"name"`
	Origin string `json:"origin"`
}

// Readiness is the evidence for StateReady: the services observed healthy,
// the steps that exited 0, and the smoke's run in the runner's own receipts.
type Readiness struct {
	Services []string      `json:"services"`
	Steps    []string      `json:"steps"`
	Smoke    SmokeEvidence `json:"smoke"`
}

// SmokeEvidence points at a run result (docs/contracts/run-result). Outcome
// repeats the runner's value; the receipts stay the evidence.
type SmokeEvidence struct {
	RunID         string `json:"runId"`
	ReceiptSHA256 string `json:"receiptSHA256"`
	Outcome       string `json:"outcome"`
	ExecutedTests int    `json:"executedTests"`
}

// Environment is the lifecycle record of one generation. ID and Generation
// together own its resources; no other generation shares one.
type Environment struct {
	Version           int              `json:"version"`
	ID                string           `json:"id"`
	Generation        int              `json:"generation"`
	Target            Target           `json:"target"`
	RecipeSHA256      string           `json:"recipeSHA256"`
	PreparationSHA256 string           `json:"preparationSHA256"`
	State             State            `json:"state"`
	StopRequested     bool             `json:"stopRequested"`
	Reason            Reason           `json:"reason,omitempty"`
	Endpoints         []EndpointOrigin `json:"endpoints"`
	Readiness         *Readiness       `json:"readiness,omitempty"`
	Resources         []Resource       `json:"resources"`
	RequestedAt       time.Time        `json:"requestedAt"`
	UpdatedAt         time.Time        `json:"updatedAt"`
	StartDeadline     time.Time        `json:"startDeadline"`
	ExpiresAt         time.Time        `json:"expiresAt"`
}

// EventType is one observation or request that can move an environment.
type EventType string

const (
	EventProvisioning  EventType = "provisioning_started"
	EventResource      EventType = "resource_created"
	EventReady         EventType = "ready"
	EventFailed        EventType = "failed"
	EventStopRequested EventType = "stop_requested"
	EventCleanup       EventType = "cleanup_observed"
)

// Event names the environment and generation it was observed for, so a late
// answer for another one is refused.
type Event struct {
	Type        EventType        `json:"type"`
	Environment string           `json:"environment"`
	Generation  int              `json:"generation"`
	At          time.Time        `json:"at"`
	Resource    *Resource        `json:"resource,omitempty"`
	Endpoints   []EndpointOrigin `json:"endpoints,omitempty"`
	Readiness   *Readiness       `json:"readiness,omitempty"`
	Reason      Reason           `json:"reason,omitempty"`
	// Listed is true only when the provider answered a complete listing of
	// what this owner still has; Remaining is that listing. A timeout, a
	// refused call or an accepted delete request is Listed false.
	Listed    bool       `json:"listed,omitempty"`
	Remaining []Resource `json:"remaining,omitempty"`
}

var (
	environmentID = regexp.MustCompile(`^[a-f0-9]{32}$`)
	resourceID    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,199}$`)
	reasons       = []Reason{ReasonProvider, ReasonResourceLimit, ReasonServiceUnhealthy, ReasonStepFailed, ReasonSmokeFailed, ReasonDeadline, ReasonCanceled, ReasonInterrupted}
	resourceKinds = []ResourceKind{ResourceContainer, ResourceNetwork, ResourceVolume, ResourceImage, ResourceSandbox}
)

// Start authorizes one new environment. Every input is checked again here:
// the capture must be fresh, the approval current and for this target, and
// the artifacts those the approval led to.
func Start(recipe Recipe, current Inputs, a Approval, p Preparation, target Target, now time.Time) (Environment, error) {
	if err := a.Authorize(current, target, now); err != nil {
		return Environment{}, err
	}
	if err := recipe.intact(); err != nil {
		return Environment{}, err
	}
	if recipe.digest != a.Inputs.Recipe.SHA256 {
		return Environment{}, reject("approval-stale", "recipe")
	}
	if err := p.validate(); err != nil {
		return Environment{}, err
	}
	if err := p.matches(a); err != nil {
		return Environment{}, err
	}
	if p.PreparedAt.After(now) {
		return Environment{}, reject("invalid-time", "preparedAt")
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return Environment{}, reject("identity-unavailable", "id")
	}
	now = now.UTC().Truncate(time.Second)
	return Environment{
		Version: EnvironmentVersion, ID: hex.EncodeToString(id), Generation: 1, Target: target,
		RecipeSHA256: recipe.digest, PreparationSHA256: p.Digest(), State: StateRequested,
		Endpoints: []EndpointOrigin{}, Resources: []Resource{}, RequestedAt: now, UpdatedAt: now,
		StartDeadline: now.Add(time.Duration(recipe.Limits.StartSeconds) * time.Second),
		ExpiresAt:     now.Add(time.Duration(recipe.Limits.LifetimeSeconds) * time.Second),
	}, nil
}

// Restart authorizes the next generation of a stopped environment with fresh
// state. Anything not confirmed gone blocks it.
func (e Environment) Restart(recipe Recipe, current Inputs, a Approval, p Preparation, now time.Time) (Environment, error) {
	if err := e.validate(); err != nil {
		return Environment{}, err
	}
	if e.State != StateStopped {
		return Environment{}, reject("invalid-transition", string(e.State))
	}
	if e.Generation >= maxGeneration {
		return Environment{}, reject("generation-limit", "generation")
	}
	if now.Before(e.UpdatedAt) {
		return Environment{}, reject("invalid-time", "requestedAt")
	}
	next, err := Start(recipe, current, a, p, e.Target, now)
	if err != nil {
		return Environment{}, err
	}
	next.ID, next.Generation = e.ID, e.Generation+1
	return next, nil
}

// Owner is the label a provider puts on everything it creates for this
// generation and filters by when it lists or deletes.
func (e Environment) Owner() string { return "9l-env-" + e.ID + "-" + strconv.Itoa(e.Generation) }

// Usable returns nil when a test run may borrow the environment. It checks
// the evidence against the recipe again, because a stored record can be well
// formed and still name fewer services, steps or endpoints than the recipe
// requires. Borrowing never extends the lifetime or takes over the stop.
func (e Environment) Usable(recipe Recipe, now time.Time) error {
	if err := e.validate(); err != nil {
		return err
	}
	if err := e.follows(recipe); err != nil {
		return err
	}
	if e.State != StateReady {
		return reject("not-ready", "state")
	}
	if e.StopRequested {
		return reject("stop-requested", "stopRequested")
	}
	if now.Before(e.UpdatedAt) || !now.Before(e.ExpiresAt) {
		return reject("expired", "expiresAt")
	}
	if err := e.schedule(recipe); err != nil {
		return err
	}
	return recipe.ready(e.Endpoints, e.Readiness, e.Target)
}

// follows requires the unedited recipe this environment was started from.
func (e Environment) follows(recipe Recipe) error {
	if err := recipe.intact(); err != nil {
		return err
	}
	if recipe.digest != e.RecipeSHA256 {
		return reject("foreign-event", "recipe")
	}
	return nil
}

// schedule requires the deadlines the recipe's limits give. Stopping does
// not depend on it, so a damaged record can still be cleaned up.
func (e Environment) schedule(recipe Recipe) error {
	if !e.StartDeadline.Equal(e.RequestedAt.Add(time.Duration(recipe.Limits.StartSeconds) * time.Second)) {
		return reject("invalid-time", "startDeadline")
	}
	if !e.ExpiresAt.Equal(e.RequestedAt.Add(time.Duration(recipe.Limits.LifetimeSeconds) * time.Second)) {
		return reject("invalid-time", "expiresAt")
	}
	return nil
}

// Apply returns the record after one event, or the unchanged record and why
// the event was refused. It performs no provider call.
func (e Environment) Apply(recipe Recipe, event Event) (Environment, error) {
	if err := e.validate(); err != nil {
		return e, err
	}
	if err := e.follows(recipe); err != nil {
		return e, err
	}
	if event.Environment != e.ID || event.Generation != e.Generation {
		return e, reject("foreign-event", "environment")
	}
	if !wholeUTC(event.At) || event.At.Before(e.UpdatedAt) {
		return e, reject("invalid-time", "at")
	}
	next := e
	next.Endpoints, next.Resources = slices.Clone(e.Endpoints), slices.Clone(e.Resources)
	next.UpdatedAt = event.At
	// The state is one of the constants once the record is valid. The event
	// type is not checked yet, so it stays out of the error.
	invalid := reject("invalid-transition", string(e.State))
	switch event.Type {
	case EventProvisioning:
		if e.State != StateRequested {
			return e, invalid
		}
		if e.StopRequested {
			return e, reject("stop-requested", "stopRequested")
		}
		if err := e.schedule(recipe); err != nil {
			return e, err
		}
		if !event.At.Before(e.StartDeadline) {
			return e, reject("deadline", "startDeadline")
		}
		next.State = StateProvisioning
	case EventResource:
		if e.State == StateRequested {
			return e, invalid
		}
		if event.Resource == nil || !event.Resource.valid() {
			return e, reject("invalid-resource", "resource")
		}
		if !slices.Contains(next.Resources, *event.Resource) {
			next.Resources = append(next.Resources, *event.Resource)
		}
		// A create that completes after the stop was confirmed withdraws
		// the confirmation.
		if e.State == StateStopped {
			next.State = StateCleanupUnknown
		}
	case EventReady:
		if e.State != StateProvisioning {
			return e, invalid
		}
		if e.StopRequested {
			return e, reject("stop-requested", "stopRequested")
		}
		if err := e.schedule(recipe); err != nil {
			return e, err
		}
		if !event.At.Before(e.StartDeadline) || !event.At.Before(e.ExpiresAt) {
			return e, reject("deadline", "startDeadline")
		}
		if len(e.Resources) == 0 {
			return e, reject("invalid-resource", "resources")
		}
		if err := recipe.ready(event.Endpoints, event.Readiness, e.Target); err != nil {
			return e, err
		}
		readiness := *event.Readiness
		readiness.Services, readiness.Steps = slices.Clone(readiness.Services), slices.Clone(readiness.Steps)
		if readiness.Steps == nil {
			readiness.Steps = []string{}
		}
		next.State, next.Endpoints, next.Readiness = StateReady, slices.Clone(event.Endpoints), &readiness
	case EventFailed:
		if e.State != StateRequested && e.State != StateProvisioning && e.State != StateReady {
			return e, invalid
		}
		if !slices.Contains(reasons, event.Reason) {
			return e, reject("invalid-reason", "reason")
		}
		next.State, next.Reason = StateFailed, event.Reason
	case EventStopRequested:
		next.StopRequested = true // repeating it changes nothing
	case EventCleanup:
		if !e.StopRequested {
			return e, invalid
		}
		if !event.Listed && len(event.Remaining) > 0 {
			return e, reject("invalid-resource", "remaining")
		}
		if e.State == StateStopped {
			if event.Listed && len(event.Remaining) == 0 {
				break
			}
			if !event.Listed {
				return e, invalid // an unanswered query withdraws nothing
			}
		}
		for _, resource := range event.Remaining {
			if !resource.valid() {
				return e, reject("invalid-resource", "remaining")
			}
		}
		next.State = StateCleanupUnknown
		if event.Listed {
			next.Resources = append([]Resource{}, event.Remaining...)
			if len(event.Remaining) == 0 {
				next.State = StateStopped
			}
		}
	default:
		return e, reject("invalid-event", "type")
	}
	if err := next.validate(); err != nil {
		return e, err
	}
	return next, nil
}

// ready requires every declared condition, by name. A provider that skipped
// a step or saw only an open port cannot report ready.
func (r Recipe) ready(origins []EndpointOrigin, readiness *Readiness, target Target) error {
	if readiness == nil {
		return reject("not-ready", "readiness")
	}
	services, steps, endpoints := []string{}, []string{}, []string{}
	for _, service := range r.Services {
		services = append(services, service.Name)
	}
	for _, step := range r.Steps {
		steps = append(steps, step.Name)
	}
	for _, endpoint := range r.Endpoints {
		endpoints = append(endpoints, endpoint.Name)
	}
	if len(origins) != len(endpoints) {
		return reject("not-ready", "endpoints")
	}
	mapped := []string{}
	for i, endpoint := range origins {
		mapped = append(mapped, endpoint.Name)
		if !endpoint.valid(target) {
			return reject("invalid-origin", indexed("endpoints", i))
		}
	}
	for _, set := range []struct {
		at         string
		want, have []string
	}{{"readiness.services", services, readiness.Services}, {"readiness.steps", steps, readiness.Steps}, {"endpoints", endpoints, mapped}} {
		if !sameNames(set.want, set.have) {
			return reject("not-ready", set.at)
		}
	}
	if !readiness.Smoke.passed() {
		return reject("not-ready", "readiness.smoke")
	}
	return nil
}

// validate requires a passing smoke and distinct names. Services and steps
// share one name space in a recipe, so no name may appear in both lists.
func (r Readiness) validate() error {
	if !r.Smoke.passed() {
		return reject("invalid-state", "readiness.smoke")
	}
	if len(r.Services) == 0 || len(r.Services) > maxServices {
		return reject("invalid-count", "readiness.services")
	}
	if len(r.Steps) > maxSteps {
		return reject("invalid-count", "readiness.steps")
	}
	seen := map[string]bool{}
	for _, list := range []struct {
		at    string
		names []string
	}{{"readiness.services", r.Services}, {"readiness.steps", r.Steps}} {
		for i, name := range list.names {
			if !namePattern.MatchString(name) || name == smokeConsumer {
				return reject("invalid-name", indexed(list.at, i))
			}
			if seen[name] {
				return reject("duplicate-name", indexed(list.at, i))
			}
			seen[name] = true
		}
	}
	return nil
}

func (s SmokeEvidence) passed() bool {
	return s.Outcome == "passed" && s.ExecutedTests > 0 && s.ExecutedTests <= maxExecutedTests && resourceID.MatchString(s.RunID) && sha256Hex.MatchString(s.ReceiptSHA256)
}

func (r Resource) valid() bool {
	return slices.Contains(resourceKinds, r.Kind) && resourceID.MatchString(r.ID)
}

// valid keeps a local environment on loopback and requires TLS elsewhere.
func (o EndpointOrigin) valid(target Target) bool {
	canonical, err := playwrightsdk.CanonicalOrigin(o.Origin)
	if err != nil || canonical != o.Origin || !namePattern.MatchString(o.Name) {
		return false
	}
	u, err := url.Parse(o.Origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	address, err := netip.ParseAddr(u.Hostname())
	loopback := u.Hostname() == "localhost" || (err == nil && address.IsLoopback())
	if target.Provider == ProviderLocal {
		return loopback
	}
	return !loopback && u.Scheme == "https"
}

// sameNames compares two sets. want holds no duplicates, so have cannot
// either.
func sameNames(want, have []string) bool {
	if len(want) != len(have) {
		return false
	}
	want, have = slices.Sorted(slices.Values(want)), slices.Sorted(slices.Values(have))
	return slices.Equal(want, have)
}

// ParseEnvironment reads a stored record, for example after an engine
// restart. The record must be one Apply could have produced.
func ParseEnvironment(raw []byte) (Environment, error) {
	var e Environment
	if err := decodeClosed(raw, maxRecordBytes, EnvironmentVersion, &e); err != nil {
		return Environment{}, err
	}
	if err := e.validate(); err != nil {
		return Environment{}, err
	}
	return e, nil
}

// validate checks what a record can show by itself. Whether its readiness is
// complete depends on the recipe, which Usable checks.
func (e Environment) validate() error {
	if e.Version != EnvironmentVersion {
		return reject("unsupported-version", "version")
	}
	if !environmentID.MatchString(e.ID) || e.Generation < 1 || e.Generation > maxGeneration || !sha256Hex.MatchString(e.RecipeSHA256) || !sha256Hex.MatchString(e.PreparationSHA256) {
		return reject("invalid-identity", "environment")
	}
	if err := e.Target.validate(); err != nil {
		return err
	}
	if !wholeUTC(e.RequestedAt) || !wholeUTC(e.UpdatedAt) || !wholeUTC(e.StartDeadline) || !wholeUTC(e.ExpiresAt) ||
		e.UpdatedAt.Before(e.RequestedAt) || !e.StartDeadline.After(e.RequestedAt) || e.ExpiresAt.Before(e.StartDeadline) ||
		e.StartDeadline.Sub(e.RequestedAt) > maxPhaseSeconds*time.Second || e.ExpiresAt.Sub(e.RequestedAt) > maxLifetime*time.Second {
		return reject("invalid-time", "environment")
	}
	if len(e.Resources) > maxResources || len(e.Endpoints) > maxList {
		return reject("invalid-count", "environment")
	}
	for i, resource := range e.Resources {
		if !resource.valid() || slices.Contains(e.Resources[:i], resource) {
			return reject("invalid-resource", indexed("resources", i))
		}
	}
	origins, names := map[string]bool{}, map[string]bool{}
	for i, endpoint := range e.Endpoints {
		if !endpoint.valid(e.Target) || origins[endpoint.Origin] {
			return reject("invalid-origin", indexed("endpoints", i))
		}
		if names[endpoint.Name] {
			return reject("duplicate-name", indexed("endpoints", i))
		}
		origins[endpoint.Origin], names[endpoint.Name] = true, true
	}
	// Readiness and its endpoints appear together and stay as history.
	reached := e.Readiness != nil
	if reached != (len(e.Endpoints) > 0) {
		return reject("invalid-state", "readiness")
	}
	if reached {
		if err := e.Readiness.validate(); err != nil {
			return err
		}
	}
	if e.Reason != "" && !slices.Contains(reasons, e.Reason) {
		return reject("invalid-reason", "reason")
	}
	ok := false
	switch e.State {
	case StateRequested:
		ok = !reached && e.Reason == "" && len(e.Resources) == 0
	case StateProvisioning:
		ok = !reached && e.Reason == ""
	case StateReady:
		ok = reached && e.Reason == "" && len(e.Resources) > 0
	case StateFailed:
		ok = e.Reason != ""
	case StateStopped:
		ok = e.StopRequested && len(e.Resources) == 0
	case StateCleanupUnknown:
		ok = e.StopRequested
	}
	if !ok {
		return reject("invalid-state", "state")
	}
	return nil
}
