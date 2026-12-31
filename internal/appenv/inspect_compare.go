package appenv

import (
	"bytes"
	"encoding/json"
	"errors"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// withheldText replaces the earlier value of a change that is not repeated.
const withheldText = `"(withheld)"`

type recipeField struct{ name, value string }

func compact(value any) string {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(value) != nil {
		return ""
	}
	return strings.TrimSuffix(out.String(), "\n")
}

// recipeFields lists the fields a recipe sets, in document order, under the
// names signals and requirements use.
func recipeFields(r Recipe) []recipeField {
	var fields []recipeField
	add := func(name string, set bool, value any) {
		if set {
			fields = append(fields, recipeField{name, compact(value)})
		}
	}
	add("name", r.Name != "", r.Name)
	add("platforms", len(r.Platforms) > 0, r.Platforms)
	for _, s := range r.Services {
		at := "services." + s.Name
		add(at+".image", s.Image != "", s.Image)
		if b := s.Build; b != nil {
			add(at+".build.context", true, b.Context)
			add(at+".build.dockerfile", true, b.Dockerfile)
			add(at+".build.target", b.Target != "", b.Target)
			add(at+".build.args", len(b.Args) > 0, b.Args)
			add(at+".build.lockfiles", len(b.Lockfiles) > 0, b.Lockfiles)
		}
		add(at+".start", s.Start != nil, s.Start)
		for _, v := range s.Environment {
			add(at+".environment."+v.Name, true, v)
		}
		add(at+".ports", len(s.Ports) > 0, s.Ports)
		add(at+".dependsOn", len(s.DependsOn) > 0, s.DependsOn)
		add(at+".health.command", s.Health.Command != nil, s.Health.Command)
		add(at+".health.http", s.Health.HTTP != nil, s.Health.HTTP)
		add(at+".volumes", len(s.Volumes) > 0, s.Volumes)
		add(at+".resources", true, s.Resources)
	}
	for _, s := range r.Steps {
		add("steps."+s.Name, true, s)
	}
	for _, f := range r.Fixtures {
		add("fixtures."+f.Name, true, f)
	}
	for _, s := range r.Secrets {
		add("secrets."+s.Name, true, s)
	}
	for _, e := range r.Endpoints {
		add("endpoints."+e.Name, true, e)
	}
	add("smoke.endpoint", r.Smoke.Endpoint != "", r.Smoke.Endpoint)
	add("smoke.spec", r.Smoke.Spec != "", r.Smoke.Spec)
	add("smoke.config", r.Smoke.Config != "", r.Smoke.Config)
	add("smoke.environment", len(r.Smoke.Environment) > 0, r.Smoke.Environment)
	add("smoke.timeoutSeconds", true, r.Smoke.TimeoutSeconds)
	add("egress.build", len(r.Egress.Build) > 0, r.Egress.Build)
	add("egress.runtime", len(r.Egress.Runtime) > 0, r.Egress.Runtime)
	add("limits", true, r.Limits)
	return fields
}

// compare checks a recipe against the checkout and against what its source
// states. Only facts from a manifest or a firm convention can contradict the
// recipe. An open point of the inspection stays open unless the recipe itself
// supplies the missing fact: what the tool refused or could not read was not
// compared, however complete the recipe is.
func (i *inspection) compare(name string) {
	found, signals := i.draft, i.report.Signals
	requirements, ambiguities := i.report.Requirements, i.report.Ambiguities
	i.report.Signals = []Signal{}
	i.report.Status = InspectionNeedsReview
	raw, ok := i.content(name, MaxRecipeBytes)
	if !ok {
		return
	}
	recipe, err := ParseRecipe(raw)
	if err != nil {
		field := "recipe"
		var rejection *Error
		if errors.As(err, &rejection) && rejection.At != "" {
			field = rejection.At
		}
		i.rejected(field, err, Evidence{Path: name})
		return
	}
	i.report.Requirements = slices.DeleteFunc(requirements, func(r Requirement) bool { return i.settled(r, recipe) })
	i.report.Ambiguities = slices.DeleteFunc(ambiguities, func(a Ambiguity) bool { return settledChoice(a, recipe) })
	i.references(name, recipe)
	i.compareObserved(recipe)
	for _, s := range found.Services {
		i.compareService(recipe, s, signals)
	}
	if len(found.Services) > 0 {
		for _, s := range recipe.Services {
			if !slices.ContainsFunc(found.Services, func(o Service) bool { return o.Name == s.Name }) {
				i.require("services."+s.Name, "not-observed", Evidence{Path: name})
			}
		}
	}
	for _, step := range found.Steps {
		if !slices.ContainsFunc(recipe.Steps, func(s Step) bool { return s.Kind == step.Kind }) {
			i.change(ChangeAdd, "steps."+step.Name, "", compact(step), signals)
		}
	}
	if len(i.report.Changes)+len(i.report.Requirements)+len(i.report.Ambiguities) == 0 {
		i.report.Status = InspectionConsistent
	}
}

// settledCodes are questions every valid recipe answers, because it cannot be
// valid without the fact, or answers through a check made below. A code that
// is not listed, such as one for a refused Compose member, is never settled.
var settledCodes = []string{
	"name-missing", "egress-review", "external-service", "image-not-pinned", "unverified-service", "service-renamed", "lockfile-missing",
	"health-missing", "health-timing", "endpoint-missing", "playwright-missing", "smoke-environment", "smoke-missing", "smoke-review",
	"fixture-missing", "fixture-review", "secret-reference", "reserved-environment", "seed-missing", "step-review", "migration-files", "migration-missing",
}

func (i *inspection) settled(requirement Requirement, recipe Recipe) bool {
	switch requirement.Code {
	case "database-missing":
		return slices.ContainsFunc(recipe.Services, func(s Service) bool { return isPostgres(s.Image) })
	case "migration-command":
		return hasStep(recipe, StepMigrate)
	case "value-required", "secret-literal", "host-environment", "interpolation":
		return slices.ContainsFunc(i.observed, func(o observation) bool { return o.field == requirement.Field && o.verdict(recipe) != "" })
	}
	return slices.Contains(settledCodes, requirement.Code)
}

func settledChoice(ambiguity Ambiguity, recipe Recipe) bool {
	service := func(suffix string, match func(Service) bool) bool {
		return slices.ContainsFunc(recipe.Services, func(s Service) bool { return ambiguity.Field == "services."+s.Name+suffix && match(s) })
	}
	switch ambiguity.Code {
	case "multiple-endpoints", "multiple-configs", "multiple-specs":
		return true
	case "multiple-commands":
		return hasStep(recipe, StepKind(strings.TrimPrefix(ambiguity.Field, "steps.")))
	case "conflicting-lockfiles":
		return service(".build.lockfiles", func(s Service) bool { return s.Build != nil && len(s.Build.Lockfiles) > 0 })
	case "conflicting-ports":
		return service(".ports", func(s Service) bool {
			return slices.ContainsFunc(s.Ports, func(p Port) bool {
				return slices.ContainsFunc(ambiguity.Candidates, func(c Candidate) bool { return c.Value == strconv.Itoa(p.Port) })
			})
		})
	}
	return false
}

func hasStep(recipe Recipe, kind StepKind) bool {
	return slices.ContainsFunc(recipe.Steps, func(s Step) bool { return s.Kind == kind })
}

// verdict compares an observation with a recipe: "same", "decided" when the
// recipe gives the value another source, "differs", "missing", or "" when the
// recipe has nothing to compare it with.
func (o observation) verdict(recipe Recipe) string {
	index := slices.IndexFunc(recipe.Services, func(s Service) bool { return s.Name == o.service })
	if index < 0 {
		return ""
	}
	service := recipe.Services[index]
	literal := func(value string) string {
		if o.unset {
			return "decided"
		}
		if value == o.value {
			return "same"
		}
		return "differs"
	}
	switch {
	case o.command != nil:
		for _, command := range []*Command{service.Start, service.Health.Command} {
			if (command == service.Start) == strings.HasSuffix(o.field, ".start") && command != nil && compact(command) == compact(o.command) {
				return "same"
			}
		}
		return "" // a difference is a change, or stays open
	case o.variable != "":
		for _, v := range service.Environment {
			if v.Name == o.variable && v.Value != nil {
				return literal(*v.Value)
			} else if v.Name == o.variable {
				return "decided"
			}
		}
	case service.Build != nil:
		for _, arg := range service.Build.Args {
			if arg.Name == o.argument {
				return literal(arg.Value)
			}
		}
	}
	return "missing"
}

// compareObserved reports values that disagree without showing either side.
func (i *inspection) compareObserved(recipe Recipe) {
	for _, o := range i.observed {
		evidence := Evidence{Path: i.report.Source, Line: o.line}
		switch o.verdict(recipe) {
		case "differs":
			i.require(o.field, "value-differs", evidence)
		case "missing":
			i.require(o.field, "not-in-recipe", evidence)
		}
	}
}

func (i *inspection) change(op ChangeOp, field, from, to string, signals []Signal) {
	i.report.Changes = append(i.report.Changes, Change{op, field, from, to})
	for _, signal := range signals {
		if signal.Field == field || op == ChangeAdd && strings.HasPrefix(signal.Field, field+".") {
			i.report.Signals = append(i.report.Signals, signal)
		}
	}
}

func (i *inspection) compareService(recipe Recipe, observed Service, signals []Signal) {
	at := "services." + observed.Name
	index := slices.IndexFunc(recipe.Services, func(s Service) bool { return s.Name == observed.Name })
	if index < 0 {
		i.change(ChangeAdd, at, "", compact(observed), signals)
		return
	}
	existing, hidden := map[string]string{}, map[string]bool{}
	for _, field := range recipeFields(Recipe{Services: recipe.Services[index : index+1]}) {
		existing[field.name] = field.value
	}
	// A recipe's own command can hold a value, like the source's.
	for member, command := range map[string]*Command{".start": recipe.Services[index].Start, ".health.command": recipe.Services[index].Health.Command} {
		if command != nil && !conventionalCommand(command) {
			hidden[at+member] = true
		}
	}
	for _, field := range recipeFields(Recipe{Services: []Service{observed}}) {
		member := strings.TrimPrefix(field.name, at+".")
		if strings.HasPrefix(member, "environment.") || member == "build.args" {
			continue // compareObserved
		}
		firm := slices.ContainsFunc(signals, func(s Signal) bool {
			// Another health check than the conventional one is the author's choice.
			return s.Field == field.name && (s.Confidence == ConfidenceHigh || s.Confidence == ConfidenceMedium && member != "health.command")
		})
		if !firm || agrees(member, recipe.Services[index], observed, existing[field.name] == field.value) {
			continue
		}
		op := ChangeAdd
		if existing[field.name] != "" {
			op = ChangeReplace
		}
		from := existing[field.name]
		if hidden[field.name] {
			from = withheldText
		}
		i.change(op, field.name, from, field.value, signals)
	}
}

// agrees allows what a recipe adds on purpose: a digest, its own names for
// ports and volumes, and further dependencies.
func agrees(member string, recipe, observed Service, equal bool) bool {
	if equal {
		return true
	}
	switch {
	case member == "image":
		return !strings.Contains(observed.Image, "@") && normalizedImage(recipe.Image) == normalizedImage(observed.Image)
	case member == "ports":
		return covers(recipe.Ports, observed.Ports, func(a, b Port) bool { return a.Port == b.Port })
	case member == "volumes":
		return covers(recipe.Volumes, observed.Volumes, func(a, b Volume) bool { return a.Path == b.Path })
	case member == "dependsOn":
		return covers(recipe.DependsOn, observed.DependsOn, func(a, b string) bool { return a == b })
	}
	return false
}

// covers reports whether every observed item has a counterpart.
func covers[T any](recipe, observed []T, same func(a, b T) bool) bool {
	return !slices.ContainsFunc(observed, func(b T) bool {
		return !slices.ContainsFunc(recipe, func(a T) bool { return same(a, b) })
	})
}

// normalizedImage keeps the tag: another tag is another version.
func normalizedImage(image string) string {
	image, _, _ = strings.Cut(image, "@")
	return strings.TrimPrefix(strings.TrimPrefix(image, "docker.io/"), "library/")
}

// references checks that a recipe's files exist as plain files and that its
// Dockerfiles are inside the subset.
func (i *inspection) references(source string, recipe Recipe) {
	from := Evidence{Path: source}
	check := func(field, name string) bool {
		if i.regular(name) {
			return true
		}
		i.require(field, "input-unavailable", from)
		return false
	}
	for _, s := range recipe.Services {
		if s.Build == nil {
			continue
		}
		at := "services." + s.Name + ".build"
		for _, lockfile := range s.Build.Lockfiles {
			check(at+".lockfiles", lockfile)
		}
		if !i.supportedInput(s.Build.Dockerfile) || !dockerfileAny.MatchString(path.Base(s.Build.Dockerfile)) {
			i.require(at+".dockerfile", "unsupported-input", from)
			continue
		}
		if !check(at+".dockerfile", s.Build.Dockerfile) {
			continue
		}
		if raw, ok := i.content(s.Build.Dockerfile, maxDockerfile, from); ok {
			if _, err := dockerImages(raw, s.Build.Target, s.Build.Dockerfile); err != nil {
				i.rejected(at+".dockerfile", err, Evidence{Path: s.Build.Dockerfile})
			}
		}
	}
	for _, fixture := range recipe.Fixtures {
		for _, name := range fixture.Files {
			check("fixtures."+fixture.Name, name)
		}
	}
	check("smoke.spec", recipe.Smoke.Spec)
	check("smoke.config", recipe.Smoke.Config)
}

// regular reports a plain file with no link or nested repository in its path.
func (i *inspection) regular(name string) bool {
	parts := strings.Split(name, "/")
	for n := 1; n <= len(parts); n++ {
		info, err := i.root.Lstat(filepath.FromSlash(strings.Join(parts[:n], "/")))
		if err != nil || (n < len(parts) && !info.IsDir()) || (n == len(parts) && !info.Mode().IsRegular()) {
			return false
		}
		if n < len(parts) {
			if _, err := i.root.Lstat(filepath.FromSlash(strings.Join(parts[:n], "/") + "/.git")); err == nil {
				return false
			}
		}
	}
	return true
}
