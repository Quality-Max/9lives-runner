package appenv

import (
	"fmt"
	"net/netip"
	"net/url"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Quality-Max/9lives-runner/internal/adapters/playwrightsdk"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// RecipeVersion is the only recipe version this engine reads.
const RecipeVersion = 1

// Recipe bounds. They are part of version 1: a provider may offer less and
// must then refuse the recipe, never lower a value silently.
const (
	MaxRecipeBytes  = 256 << 10
	maxServices     = 16
	maxSteps        = 32
	maxList         = 64
	maxText         = 4096
	maxPath         = 512
	maxCPUMillis    = 16000
	maxMemoryMiB    = 32 << 10
	maxDiskMiB      = 100 << 10
	maxPhaseSeconds = 3600
	maxLifetime     = 24 * 3600
	maxDiagnostics  = 1 << 20
)

// Platform is an operating system and architecture the recipe supports.
type Platform string

// StepKind separates schema migrations from synthetic data.
type StepKind string

const (
	StepMigrate StepKind = "migrate"
	StepSeed    StepKind = "seed"
)

// Recipe describes one application under test. It is data: paths relative to
// the repository root, literal argument lists, names of secrets and bounds.
type Recipe struct {
	Version   int        `json:"version"`
	Name      string     `json:"name"`
	Platforms []Platform `json:"platforms"`
	Services  []Service  `json:"services"`
	Steps     []Step     `json:"steps"`
	Fixtures  []Fixture  `json:"fixtures"`
	Secrets   []Secret   `json:"secrets"`
	Endpoints []Endpoint `json:"endpoints"`
	Smoke     Smoke      `json:"smoke"`
	Egress    Egress     `json:"egress"`
	Limits    Limits     `json:"limits"`

	// Set by ParseRecipe only. The exported fields and their lists can be
	// edited afterwards, so the digest alone does not vouch for them.
	digest string  // of the exact bytes
	parsed *Recipe // a separate decoding of the same bytes
}

// Service is one long-running workload from exactly one of Image and Build.
type Service struct {
	Name        string    `json:"name"`
	Image       string    `json:"image,omitempty"`
	Build       *Build    `json:"build,omitempty"`
	Start       *Command  `json:"start,omitempty"`
	Environment []EnvVar  `json:"environment"`
	Ports       []Port    `json:"ports"`
	DependsOn   []string  `json:"dependsOn"`
	Health      Health    `json:"health"`
	Volumes     []Volume  `json:"volumes"`
	Resources   Resources `json:"resources"`
}

// Build is a Dockerfile build. Lockfiles is required even when empty, so a
// build without pinned dependencies is visible in review.
type Build struct {
	Context    string     `json:"context"`
	Dockerfile string     `json:"dockerfile"`
	Target     string     `json:"target,omitempty"`
	Args       []BuildArg `json:"args"`
	Lockfiles  []string   `json:"lockfiles"`
}

type BuildArg struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Command is an argument list. Nothing expands or joins it.
type Command struct {
	Args    []string `json:"args"`
	Workdir string   `json:"workdir,omitempty"`
}

// EnvVar has exactly one source: a literal, a declared secret or the origin
// the provider assigned to a declared endpoint.
type EnvVar struct {
	Name     string  `json:"name"`
	Value    *string `json:"value,omitempty"`
	Secret   string  `json:"secret,omitempty"`
	Endpoint string  `json:"endpoint,omitempty"`
}

type Port struct {
	Name string `json:"name"`
	Port int    `json:"port"`
}

// Health is exactly one of a command in the service or an HTTP probe.
type Health struct {
	Command         *Command    `json:"command,omitempty"`
	HTTP            *HTTPHealth `json:"http,omitempty"`
	IntervalSeconds int         `json:"intervalSeconds"`
	TimeoutSeconds  int         `json:"timeoutSeconds"`
}

type HTTPHealth struct {
	Port   string `json:"port"`
	Path   string `json:"path"`
	Status int    `json:"status"`
}

// Volume is fresh storage owned by one environment generation.
type Volume struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type Resources struct {
	CPUMillis int `json:"cpuMillis"`
	MemoryMiB int `json:"memoryMiB"`
	DiskMiB   int `json:"diskMiB"`
}

// Step is a one-off command in a fresh container of a service's artifact.
type Step struct {
	Name           string   `json:"name"`
	Kind           StepKind `json:"kind"`
	Service        string   `json:"service"`
	Command        Command  `json:"command"`
	Environment    []EnvVar `json:"environment"`
	DependsOn      []string `json:"dependsOn"`
	Fixtures       []string `json:"fixtures"`
	TimeoutSeconds int      `json:"timeoutSeconds"`
}

// Fixture is versioned synthetic data committed to the repository.
type Fixture struct {
	Name      string   `json:"name"`
	Revision  string   `json:"revision"`
	Files     []string `json:"files"`
	Synthetic bool     `json:"synthetic"`
}

// Secret names a value the operator supplies when an environment starts.
// Consumers is the complete scope: the services and steps that receive it,
// and "smoke" for the smoke spec.
type Secret struct {
	Name      string   `json:"name"`
	Purpose   string   `json:"purpose"`
	Reference string   `json:"reference"`
	Consumers []string `json:"consumers"`
}

// Endpoint publishes one HTTP port. The provider assigns its origin.
type Endpoint struct {
	Name    string `json:"name"`
	Service string `json:"service"`
	Port    string `json:"port"`
}

// Smoke is an ordinary Playwright spec that signs in and asserts something
// only a signed-in user can see. Config is the Playwright configuration it
// runs with, an input like the spec. The runner's own receipt decides it.
type Smoke struct {
	Endpoint       string   `json:"endpoint"`
	Spec           string   `json:"spec"`
	Config         string   `json:"config"`
	Environment    []EnvVar `json:"environment"`
	TimeoutSeconds int      `json:"timeoutSeconds"`
}

// Egress lists the only external origins a build and a running environment
// may reach. An empty list denies all external traffic.
type Egress struct {
	Build   []string `json:"build"`
	Runtime []string `json:"runtime"`
}

type Limits struct {
	BuildSeconds    int `json:"buildSeconds"`
	StartSeconds    int `json:"startSeconds"`
	StopSeconds     int `json:"stopSeconds"`
	LifetimeSeconds int `json:"lifetimeSeconds"`
	DiagnosticBytes int `json:"diagnosticBytes"`
}

// smokeConsumer is the reserved consumer name of the smoke spec.
const smokeConsumer = "smoke"

var (
	platforms   = []Platform{"linux/amd64", "linux/arm64"}
	namePattern = regexp.MustCompile(`^[a-z](?:[a-z0-9-]{0,38}[a-z0-9])?$`)
	revision    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,79}$`)
	envName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	sha256Hex   = regexp.MustCompile(`^[a-f0-9]{64}$`)
	pinnedImage = regexp.MustCompile(`^(?:[a-z0-9][a-z0-9.-]*(?::[0-9]{1,5})?/)?[a-z0-9]+(?:(?:[._/]|__|-+)[a-z0-9]+)*(?::[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?@sha256:[a-f0-9]{64}$`)

	secretName = regexp.MustCompile(`(?i)passw(?:or)?d|passphrase|secret|token|credential|(?:api|private|access|signing|encryption)_?key`)
	// Well-known credential shapes, on top of the runner's evidence redaction.
	secretShape = regexp.MustCompile(`-----BEGIN |\b(?:gh[pousr]_|github_pat_|sk-|sk_live_|xox[abprs]-|glpat-|npm_)[A-Za-z0-9_-]{8,}|\bAKIA[A-Z0-9]{12,}|\beyJ[A-Za-z0-9_-]{8,}\.`)

	// Credentials of the engine, its providers and developer tools. A recipe
	// is repository content and must not route them into an application.
	controlPlaneEnv = regexp.MustCompile(`(?i)^(?:NINELIVES|QUALITYMAX|QMAX|E2B|ANTHROPIC|OPENAI|CLAUDE|CODEX|OPENROUTER|GEMINI|JEV|TYPESAFE|AWS|AZURE|GOOGLE|GCP|DOCKER|GITHUB|GH|GITLAB|CI|NPM|NODE_AUTH|SSH|RAILWAY|VERCEL|CLOUDFLARE)_`)
	// Names that change how the local test process itself runs.
	processEnv = regexp.MustCompile(`(?i)^(?:PATH|HOME|SHELL|ENV|BASH_ENV|TMPDIR|TEMP|TMP|USERPROFILE|SYSTEMROOT|COMSPEC|PATHEXT|[A-Z]+_PROXY|(?:NODE|LD|DYLD|GIT|NPM|PLAYWRIGHT|PW|PYTHON|NINELIVES)_?.*)$`)
)

// SHA256 is the digest of the exact bytes the recipe was parsed from, and
// empty for a Recipe that did not come from ParseRecipe. It is provenance: it
// does not change when a caller edits the fields.
func (r Recipe) SHA256() string { return r.digest }

// intact requires the fields to be the ones ParseRecipe validated. Every use
// of a recipe after parsing checks it, because equal source digests would
// otherwise let edited limits, commands or steps pass as approved.
func (r Recipe) intact() error {
	parsed := r.parsed
	if r.digest == "" || parsed == nil {
		return reject("recipe-changed", "recipe")
	}
	r.digest, r.parsed = "", nil
	if !reflect.DeepEqual(r, *parsed) {
		return reject("recipe-changed", "recipe")
	}
	return nil
}

// ParseRecipe decodes and validates one recipe document.
func ParseRecipe(raw []byte) (Recipe, error) {
	var r Recipe
	if err := decodeClosed(raw, MaxRecipeBytes, RecipeVersion, &r); err != nil {
		return Recipe{}, err
	}
	if err := r.validate(); err != nil {
		return Recipe{}, err
	}
	var parsed Recipe
	if err := decodeClosed(raw, MaxRecipeBytes, RecipeVersion, &parsed); err != nil {
		return Recipe{}, err
	}
	r.digest, r.parsed = sha256Of(raw), &parsed
	return r, nil
}

func indexed(at string, index int) string { return fmt.Sprintf("%s[%d]", at, index) }

type recipeCheck struct {
	recipe  Recipe
	names   map[string]bool            // services and steps
	ports   map[string]map[string]bool // service name to its port names
	secrets map[string]map[string]bool // secret name to its actual consumers
}

func (r Recipe) validate() error {
	c := recipeCheck{r, map[string]bool{}, map[string]map[string]bool{}, map[string]map[string]bool{}}
	if !namePattern.MatchString(r.Name) {
		return reject("invalid-name", "name")
	}
	if len(r.Platforms) == 0 || len(r.Platforms) > len(platforms) {
		return reject("invalid-platform", "platforms")
	}
	for i, platform := range r.Platforms {
		if !slices.Contains(platforms, platform) || slices.Contains(r.Platforms[:i], platform) {
			return reject("invalid-platform", indexed("platforms", i))
		}
	}
	for _, check := range []func() error{c.limits, c.declarations, c.services, c.steps, c.smoke, c.egress, c.scopes, c.fixtureUse} {
		if err := check(); err != nil {
			return err
		}
	}
	_, err := r.startOrder()
	return err
}

func (c *recipeCheck) limits() error {
	l := c.recipe.Limits
	for _, limit := range []struct {
		at         string
		value, max int
	}{
		{"buildSeconds", l.BuildSeconds, maxPhaseSeconds}, {"startSeconds", l.StartSeconds, maxPhaseSeconds},
		{"stopSeconds", l.StopSeconds, maxPhaseSeconds}, {"lifetimeSeconds", l.LifetimeSeconds, maxLifetime},
		{"diagnosticBytes", l.DiagnosticBytes, maxDiagnostics},
	} {
		if limit.value < 1 || limit.value > limit.max {
			return reject("limit-out-of-range", "limits."+limit.at)
		}
	}
	if l.LifetimeSeconds < l.StartSeconds {
		return reject("limit-out-of-range", "limits.lifetimeSeconds")
	}
	return nil
}

// declarations collects names first, so every later reference resolves
// against the complete document regardless of order.
func (c *recipeCheck) declarations() error {
	r := c.recipe
	if len(r.Services) == 0 || len(r.Services) > maxServices {
		return reject("invalid-count", "services")
	}
	if len(r.Steps) > maxSteps {
		return reject("invalid-count", "steps")
	}
	name := func(value, at string) error {
		if !namePattern.MatchString(value) || value == smokeConsumer {
			return reject("invalid-name", at)
		}
		if c.names[value] {
			return reject("duplicate-name", at)
		}
		c.names[value] = true
		return nil
	}
	for i, service := range r.Services {
		at := indexed("services", i)
		if err := name(service.Name, at+".name"); err != nil {
			return err
		}
		if len(service.Ports) > maxList {
			return reject("invalid-count", at+".ports")
		}
		c.ports[service.Name] = map[string]bool{}
		numbers := map[int]bool{}
		for j, port := range service.Ports {
			at := indexed(at+".ports", j)
			if !namePattern.MatchString(port.Name) {
				return reject("invalid-name", at+".name")
			}
			if port.Port < 1 || port.Port > 65535 {
				return reject("invalid-port", at+".port")
			}
			if c.ports[service.Name][port.Name] || numbers[port.Port] {
				return reject("duplicate-name", at)
			}
			c.ports[service.Name][port.Name], numbers[port.Port] = true, true
		}
	}
	for i, step := range r.Steps {
		if err := name(step.Name, indexed("steps", i)+".name"); err != nil {
			return err
		}
	}
	if len(r.Secrets) > maxList {
		return reject("invalid-count", "secrets")
	}
	references := map[string]bool{}
	for i, secret := range r.Secrets {
		at := indexed("secrets", i)
		if !namePattern.MatchString(secret.Name) {
			return reject("invalid-name", at+".name")
		}
		if c.secrets[secret.Name] != nil {
			return reject("duplicate-name", at+".name")
		}
		c.secrets[secret.Name] = map[string]bool{}
		if secret.Purpose == "" || len(secret.Purpose) > 200 {
			return reject("invalid-text", at+".purpose")
		}
		if err := literal(secret.Purpose, at+".purpose"); err != nil {
			return err
		}
		variable, ok := strings.CutPrefix(secret.Reference, "env:")
		if !ok || !envName.MatchString(variable) {
			return reject("invalid-secret-reference", at+".reference")
		}
		if controlPlaneEnv.MatchString(variable) || processEnv.MatchString(variable) {
			return reject("reserved-environment", at+".reference")
		}
		if references[variable] {
			return reject("duplicate-name", at+".reference")
		}
		references[variable] = true
	}
	if len(r.Endpoints) == 0 || len(r.Endpoints) > maxList {
		return reject("invalid-count", "endpoints")
	}
	for i, endpoint := range r.Endpoints {
		at := indexed("endpoints", i)
		if !namePattern.MatchString(endpoint.Name) {
			return reject("invalid-name", at+".name")
		}
		if slices.ContainsFunc(r.Endpoints[:i], func(e Endpoint) bool { return e.Name == endpoint.Name }) {
			return reject("duplicate-name", at+".name")
		}
		if !c.ports[endpoint.Service][endpoint.Port] {
			return reject("unknown-reference", at+".port")
		}
	}
	if len(r.Fixtures) > maxList {
		return reject("invalid-count", "fixtures")
	}
	for i, fixture := range r.Fixtures {
		at := indexed("fixtures", i)
		if !namePattern.MatchString(fixture.Name) || !revision.MatchString(fixture.Revision) {
			return reject("invalid-name", at)
		}
		if slices.ContainsFunc(r.Fixtures[:i], func(f Fixture) bool { return f.Name == fixture.Name }) {
			return reject("duplicate-name", at+".name")
		}
		// The author declares this; the engine cannot recognize copied
		// production records. Requiring the declaration puts it in review.
		if !fixture.Synthetic {
			return reject("fixture-not-synthetic", at+".synthetic")
		}
		if len(fixture.Files) == 0 {
			return reject("invalid-count", at+".files")
		}
		if err := repoFiles(fixture.Files, at+".files"); err != nil {
			return err
		}
	}
	return nil
}

func (c *recipeCheck) services() error {
	var total Resources
	volumes := map[string]bool{}
	for i, service := range c.recipe.Services {
		at := indexed("services", i)
		if (service.Image == "") == (service.Build == nil) {
			return reject("image-or-build", at)
		}
		if service.Build == nil {
			if len(service.Image) > maxPath || !pinnedImage.MatchString(service.Image) {
				return reject("image-not-pinned", at+".image")
			}
		} else if err := service.Build.validate(at + ".build"); err != nil {
			return err
		}
		if service.Start != nil {
			if err := service.Start.validate(at + ".start"); err != nil {
				return err
			}
		}
		if err := c.environment(service.Environment, service.Name, at+".environment"); err != nil {
			return err
		}
		if err := c.dependencies(service.DependsOn, service.Name, at+".dependsOn"); err != nil {
			return err
		}
		if err := c.health(service, at+".health"); err != nil {
			return err
		}
		if len(service.Volumes) > maxList {
			return reject("invalid-count", at+".volumes")
		}
		for j, volume := range service.Volumes {
			at := indexed(at+".volumes", j)
			if !namePattern.MatchString(volume.Name) {
				return reject("invalid-name", at+".name")
			}
			if volumes[volume.Name] {
				return reject("duplicate-name", at+".name")
			}
			volumes[volume.Name] = true
			if !safeMountTarget(volume.Path) {
				return reject("unsafe-mount", at+".path")
			}
		}
		res := service.Resources
		if res.CPUMillis < 1 || res.CPUMillis > maxCPUMillis || res.MemoryMiB < 1 || res.MemoryMiB > maxMemoryMiB || res.DiskMiB < 1 || res.DiskMiB > maxDiskMiB {
			return reject("limit-out-of-range", at+".resources")
		}
		total.CPUMillis += res.CPUMillis
		total.MemoryMiB += res.MemoryMiB
		total.DiskMiB += res.DiskMiB
	}
	if total.CPUMillis > maxCPUMillis || total.MemoryMiB > maxMemoryMiB || total.DiskMiB > maxDiskMiB {
		return reject("limit-out-of-range", "services")
	}
	return nil
}

func (b Build) validate(at string) error {
	if b.Context != "." {
		if err := repoPath(b.Context, at+".context"); err != nil {
			return err
		}
	}
	if err := repoPath(b.Dockerfile, at+".dockerfile"); err != nil {
		return err
	}
	if !within(b.Context, b.Dockerfile) {
		return reject("outside-context", at+".dockerfile")
	}
	if b.Target != "" && !revision.MatchString(b.Target) {
		return reject("invalid-name", at+".target")
	}
	if len(b.Args) > maxList {
		return reject("invalid-count", at+".args")
	}
	for i, arg := range b.Args {
		at := indexed(at+".args", i)
		if !envName.MatchString(arg.Name) {
			return reject("invalid-name", at+".name")
		}
		if slices.ContainsFunc(b.Args[:i], func(a BuildArg) bool { return a.Name == arg.Name }) {
			return reject("duplicate-name", at+".name")
		}
		// BuildKit reads these as its own settings, not the application's.
		if upper := strings.ToUpper(arg.Name); strings.HasPrefix(upper, "BUILDKIT_") || strings.HasSuffix(upper, "_PROXY") {
			return reject("reserved-environment", at+".name")
		}
		// Build arguments stay in image history, so none may be a secret.
		if err := assignment(arg.Name, arg.Value, at+".value"); err != nil {
			return err
		}
	}
	if err := repoFiles(b.Lockfiles, at+".lockfiles"); err != nil {
		return err
	}
	for i, lockfile := range b.Lockfiles {
		if !within(b.Context, lockfile) {
			return reject("outside-context", indexed(at+".lockfiles", i))
		}
	}
	return nil
}

func (c Command) validate(at string) error {
	if len(c.Args) == 0 || len(c.Args) > maxList || c.Args[0] == "" {
		return reject("invalid-command", at+".args")
	}
	for i, arg := range c.Args {
		if err := literal(arg, indexed(at+".args", i)); err != nil {
			return err
		}
	}
	if c.Workdir != "" && !containerPath(c.Workdir) {
		return reject("invalid-path", at+".workdir")
	}
	return nil
}

func (c *recipeCheck) environment(vars []EnvVar, consumer, at string) error {
	if len(vars) > maxList {
		return reject("invalid-count", at)
	}
	for i, v := range vars {
		at := indexed(at, i)
		if !envName.MatchString(v.Name) {
			return reject("invalid-name", at+".name")
		}
		if slices.ContainsFunc(vars[:i], func(other EnvVar) bool { return other.Name == v.Name }) {
			return reject("duplicate-name", at+".name")
		}
		// The smoke spec runs in a local process, not in a container.
		if consumer == smokeConsumer && processEnv.MatchString(v.Name) {
			return reject("reserved-environment", at+".name")
		}
		sources := 0
		if v.Value != nil {
			sources++
			if err := assignment(v.Name, *v.Value, at+".value"); err != nil {
				return err
			}
		}
		if v.Secret != "" {
			sources++
			if c.secrets[v.Secret] == nil {
				return reject("unknown-reference", at+".secret")
			}
			c.secrets[v.Secret][consumer] = true
		}
		if v.Endpoint != "" {
			sources++
			if !slices.ContainsFunc(c.recipe.Endpoints, func(e Endpoint) bool { return e.Name == v.Endpoint }) {
				return reject("unknown-reference", at+".endpoint")
			}
		}
		if sources != 1 {
			return reject("environment-source", at)
		}
	}
	return nil
}

func (c *recipeCheck) dependencies(names []string, self, at string) error {
	if len(names) > maxList {
		return reject("invalid-count", at)
	}
	for i, name := range names {
		if !c.names[name] {
			return reject("unknown-reference", indexed(at, i))
		}
		if name == self {
			return reject("dependency-cycle", indexed(at, i))
		}
		if slices.Contains(names[:i], name) {
			return reject("duplicate-name", indexed(at, i))
		}
	}
	return nil
}

func (c *recipeCheck) health(service Service, at string) error {
	h := service.Health
	if (h.Command == nil) == (h.HTTP == nil) {
		return reject("health-source", at)
	}
	if h.Command != nil {
		if err := h.Command.validate(at + ".command"); err != nil {
			return err
		}
	} else {
		if !c.ports[service.Name][h.HTTP.Port] {
			return reject("unknown-reference", at+".http.port")
		}
		if err := requestPath(h.HTTP.Path, at+".http.path"); err != nil {
			return err
		}
		if h.HTTP.Status < 200 || h.HTTP.Status > 299 {
			return reject("invalid-status", at+".http.status")
		}
	}
	if h.TimeoutSeconds < 1 || h.TimeoutSeconds > c.recipe.Limits.StartSeconds || h.IntervalSeconds < 1 || h.IntervalSeconds > h.TimeoutSeconds {
		return reject("limit-out-of-range", at)
	}
	return nil
}

func (c *recipeCheck) steps() error {
	for i, step := range c.recipe.Steps {
		at := indexed("steps", i)
		if step.Kind != StepMigrate && step.Kind != StepSeed {
			return reject("invalid-kind", at+".kind")
		}
		if c.ports[step.Service] == nil {
			return reject("unknown-reference", at+".service")
		}
		if err := step.Command.validate(at + ".command"); err != nil {
			return err
		}
		if err := c.environment(step.Environment, step.Name, at+".environment"); err != nil {
			return err
		}
		if err := c.dependencies(step.DependsOn, step.Name, at+".dependsOn"); err != nil {
			return err
		}
		if (step.Kind == StepSeed) != (len(step.Fixtures) > 0) {
			return reject("fixture-use", at+".fixtures")
		}
		for j, name := range step.Fixtures {
			if !slices.ContainsFunc(c.recipe.Fixtures, func(f Fixture) bool { return f.Name == name }) {
				return reject("unknown-reference", indexed(at+".fixtures", j))
			}
			if slices.Contains(step.Fixtures[:j], name) {
				return reject("duplicate-name", indexed(at+".fixtures", j))
			}
		}
		if step.TimeoutSeconds < 1 || step.TimeoutSeconds > c.recipe.Limits.StartSeconds {
			return reject("limit-out-of-range", at+".timeoutSeconds")
		}
	}
	return nil
}

func (c *recipeCheck) smoke() error {
	smoke := c.recipe.Smoke
	if !slices.ContainsFunc(c.recipe.Endpoints, func(e Endpoint) bool { return e.Name == smoke.Endpoint }) {
		return reject("unknown-reference", "smoke.endpoint")
	}
	if err := repoPath(smoke.Spec, "smoke.spec"); err != nil {
		return err
	}
	if err := repoPath(smoke.Config, "smoke.config"); err != nil {
		return err
	}
	if err := c.environment(smoke.Environment, smokeConsumer, "smoke.environment"); err != nil {
		return err
	}
	bound := func(match func(EnvVar) bool) bool { return slices.ContainsFunc(smoke.Environment, match) }
	if !bound(func(v EnvVar) bool { return v.Endpoint == smoke.Endpoint }) {
		return reject("smoke-without-origin", "smoke.environment")
	}
	if !bound(func(v EnvVar) bool { return v.Secret != "" }) {
		return reject("smoke-not-authenticated", "smoke.environment")
	}
	if smoke.TimeoutSeconds < 1 || smoke.TimeoutSeconds > c.recipe.Limits.StartSeconds {
		return reject("limit-out-of-range", "smoke.timeoutSeconds")
	}
	return nil
}

func (c *recipeCheck) egress() error {
	for _, list := range []struct {
		at      string
		origins []string
	}{{"egress.build", c.recipe.Egress.Build}, {"egress.runtime", c.recipe.Egress.Runtime}} {
		if len(list.origins) > maxList {
			return reject("invalid-count", list.at)
		}
		for i, origin := range list.origins {
			if !publicOrigin(origin) {
				return reject("invalid-origin", indexed(list.at, i))
			}
			if slices.Contains(list.origins[:i], origin) {
				return reject("duplicate-name", indexed(list.at, i))
			}
		}
	}
	return nil
}

// scopes requires the declared consumers to be exactly the actual ones: a
// use outside the scope and a stale, wider scope are both rejected.
func (c *recipeCheck) scopes() error {
	for i, secret := range c.recipe.Secrets {
		at := indexed("secrets", i) + ".consumers"
		used := c.secrets[secret.Name]
		if len(used) == 0 || len(secret.Consumers) != len(used) {
			return reject("secret-scope", at)
		}
		for j, consumer := range secret.Consumers {
			if !used[consumer] || slices.Contains(secret.Consumers[:j], consumer) {
				return reject("secret-scope", at)
			}
		}
	}
	return nil
}

func (c *recipeCheck) fixtureUse() error {
	for i, fixture := range c.recipe.Fixtures {
		if !slices.ContainsFunc(c.recipe.Steps, func(s Step) bool { return slices.Contains(s.Fixtures, fixture.Name) }) {
			return reject("fixture-use", indexed("fixtures", i))
		}
	}
	return nil
}

// StartOrder is the one order in which services become healthy and steps
// complete: dependencies first, then the order of the document. A seed must
// follow every migration through declared dependencies.
func (r Recipe) StartOrder() ([]string, error) {
	if err := r.intact(); err != nil {
		return nil, err
	}
	return r.startOrder()
}

func (r Recipe) startOrder() ([]string, error) {
	type node struct {
		name  string
		after []string
	}
	nodes := make([]node, 0, len(r.Services)+len(r.Steps))
	for _, service := range r.Services {
		nodes = append(nodes, node{service.Name, service.DependsOn})
	}
	for _, step := range r.Steps {
		nodes = append(nodes, node{step.Name, step.DependsOn})
	}
	done := map[string]map[string]bool{} // name to everything it follows
	order := make([]string, 0, len(nodes))
	for len(order) < len(nodes) {
		next := slices.IndexFunc(nodes, func(n node) bool {
			return done[n.name] == nil && !slices.ContainsFunc(n.after, func(name string) bool { return done[name] == nil })
		})
		if next < 0 {
			return nil, reject("dependency-cycle", "")
		}
		follows := map[string]bool{}
		for _, name := range nodes[next].after {
			follows[name] = true
			for earlier := range done[name] {
				follows[earlier] = true
			}
		}
		done[nodes[next].name] = follows
		order = append(order, nodes[next].name)
	}
	for i, seed := range r.Steps {
		for _, migrate := range r.Steps {
			if seed.Kind == StepSeed && migrate.Kind == StepMigrate && !done[seed.Name][migrate.Name] {
				return nil, reject("seed-before-migration", indexed("steps", i)+".dependsOn")
			}
		}
	}
	return order, nil
}

// literal rejects text that another layer could expand and text that looks
// like a credential. Compose, shells and templating engines all start their
// expansion with "$", so version 1 has no "$" at all.
func literal(value, at string) error {
	if len(value) > maxText || !utf8.ValidString(value) || strings.ContainsFunc(value, unprintable) {
		return reject("invalid-text", at)
	}
	if strings.Contains(value, "$") {
		return reject("interpolation", at)
	}
	if secretShape.MatchString(value) || runner.RedactText(value) != value {
		return reject("secret-literal", at)
	}
	return nil
}

func assignment(name, value, at string) error {
	if value != "" && secretName.MatchString(name) {
		return reject("secret-literal", at)
	}
	return literal(value, at)
}

// unprintable covers control, line-separator and invisible format characters.
func unprintable(r rune) bool { return !unicode.IsGraphic(r) }

// repoPath accepts one clean path below the repository root that names no
// credential file.
func repoPath(value, at string) error {
	if !cleanRepoPath(value) {
		return reject("invalid-path", at)
	}
	if sensitivePath(value) {
		return reject("sensitive-path", at)
	}
	return nil
}

func repoFiles(files []string, at string) error {
	if len(files) > maxList {
		return reject("invalid-count", at)
	}
	for i, file := range files {
		if err := repoPath(file, indexed(at, i)); err != nil {
			return err
		}
		if slices.Contains(files[:i], file) {
			return reject("duplicate-name", indexed(at, i))
		}
	}
	return nil
}

func cleanRepoPath(value string) bool {
	if value == "" || len(value) > maxPath || !utf8.ValidString(value) || strings.HasPrefix(value, "/") ||
		strings.ContainsAny(value, `\:$`) || strings.ContainsFunc(value, unprintable) {
		return false
	}
	for _, part := range strings.Split(value, "/") {
		if part == "" || part == "." || part == ".." || strings.EqualFold(part, ".git") || strings.TrimRight(part, ". ") != part {
			return false
		}
	}
	_, err := filepath.Localize(value)
	return err == nil
}

// sensitivePath recognizes conventional locations of credentials, exported
// browser sessions and local environment files. It is a name check: it
// cannot tell what an unconventional file contains.
func sensitivePath(value string) bool {
	parts := strings.Split(strings.ToLower(value), "/")
	base := parts[len(parts)-1]
	for _, part := range parts[:len(parts)-1] {
		if slices.Contains([]string{".auth", ".aws", ".ssh", ".docker", ".gnupg", ".kube"}, part) {
			return true
		}
	}
	if base == ".env" || base == ".envrc" || strings.HasPrefix(base, ".env.") {
		return !slices.Contains([]string{".example", ".sample", ".template", ".dist"}, path.Ext(base))
	}
	return slices.Contains([]string{".netrc", ".pgpass", ".git-credentials", "id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", "storagestate.json", "storage-state.json"}, base) ||
		slices.Contains([]string{".pem", ".key", ".p12", ".pfx", ".jks", ".keystore"}, path.Ext(base))
}

func within(context, file string) bool {
	return context == "." || strings.HasPrefix(file, context+"/")
}

func containerPath(value string) bool {
	return len(value) <= maxPath && strings.HasPrefix(value, "/") && path.Clean(value) == value &&
		!strings.ContainsAny(value, `\:,$`) && !strings.ContainsFunc(value, unprintable)
}

func safeMountTarget(value string) bool {
	if !containerPath(value) || value == "/" || strings.HasSuffix(value, ".sock") {
		return false
	}
	for _, root := range []string{"/proc", "/sys", "/dev", "/run", "/var/run", "/etc"} {
		if value == root || strings.HasPrefix(value, root+"/") {
			return false
		}
	}
	return true
}

func requestPath(value, at string) error {
	u, err := url.Parse(value)
	if err != nil || !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") || u.RawQuery != "" || strings.ContainsAny(value, `?#\`) {
		return reject("invalid-path", at)
	}
	return literal(value, at)
}

// publicOrigin accepts an exact, canonical https or wss origin with a public
// DNS name. Private networks, loopback and provider metadata addresses are
// not external services. A name can still resolve to such an address, so a
// provider must check the address it connects to.
func publicOrigin(value string) bool {
	canonical, err := playwrightsdk.CanonicalOrigin(value)
	if err != nil || canonical != value {
		return false
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "https" && u.Scheme != "wss") {
		return false
	}
	host := u.Hostname()
	if _, err := netip.ParseAddr(host); err == nil || !strings.Contains(host, ".") || strings.HasSuffix(host, ".") {
		return false
	}
	for _, suffix := range []string{".localhost", ".local", ".internal", ".lan", ".home.arpa"} {
		if strings.HasSuffix(host, suffix) {
			return false
		}
	}
	return true
}
