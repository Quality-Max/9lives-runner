package appenv

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
)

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
// states. The author has already decided the open questions of a draft, so
// only facts from a manifest or a firm convention can contradict the recipe.
func (i *inspection) compare(name string) {
	found, blocked := i.draft, []Requirement{}
	for _, requirement := range i.report.Requirements {
		// What could not be read still limits the comparison.
		if requirement.Field == "repository" || requirement.Field == "source" && len(found.Services) == 0 {
			blocked = append(blocked, requirement)
		}
	}
	sourceUndecided := slices.DeleteFunc(slices.Clone(i.report.Ambiguities), func(a Ambiguity) bool { return a.Field != "source" })
	signals := i.report.Signals
	i.report.Requirements, i.report.Ambiguities, i.report.Signals = blocked, sourceUndecided, []Signal{}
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
	i.references(recipe)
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
	existing := map[string]string{}
	for _, field := range recipeFields(Recipe{Services: recipe.Services[index : index+1]}) {
		existing[field.name] = field.value
	}
	for _, v := range recipe.Services[index].Environment {
		if v.Value != nil && withheld(v.Name, *v.Value) {
			existing[at+".environment."+v.Name] = compact(EnvVar{Name: v.Name}) // the value may be a credential
		}
	}
	for _, field := range recipeFields(Recipe{Services: []Service{observed}}) {
		firm := slices.ContainsFunc(signals, func(s Signal) bool {
			return s.Field == field.name && (s.Confidence == ConfidenceHigh || s.Confidence == ConfidenceMedium)
		})
		if !firm || agrees(strings.TrimPrefix(field.name, at+"."), recipe.Services[index], observed, existing[field.name] == field.value) {
			continue
		}
		op := ChangeAdd
		if existing[field.name] != "" {
			op = ChangeReplace
		}
		i.change(op, field.name, existing[field.name], field.value, signals)
	}
}

// agrees allows what a recipe adds on purpose: a digest, its own names for
// ports and volumes, further dependencies, another health check and a
// variable bound to a secret or endpoint.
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
	case member == "build.args":
		return recipe.Build != nil && covers(recipe.Build.Args, observed.Build.Args, func(a, b BuildArg) bool { return a == b })
	case member == "health.command":
		return true
	case strings.HasPrefix(member, "environment."):
		return slices.ContainsFunc(recipe.Environment, func(v EnvVar) bool {
			return "environment."+v.Name == member && v.Value == nil
		})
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
func (i *inspection) references(recipe Recipe) {
	check := func(field, name string) bool {
		if i.regular(name) {
			return true
		}
		i.require(field, "input-unavailable", Evidence{Path: name})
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
		if !check(at+".dockerfile", s.Build.Dockerfile) {
			continue
		}
		if raw, ok := i.content(s.Build.Dockerfile, maxDockerfile); ok {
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

// regular also finds files below directories the listing leaves out, and
// refuses links anywhere in the path.
func (i *inspection) regular(name string) bool {
	parts := strings.Split(name, "/")
	for n := 1; n <= len(parts); n++ {
		info, err := i.root.Lstat(filepath.FromSlash(strings.Join(parts[:n], "/")))
		if err != nil || (n < len(parts) && !info.IsDir()) || (n == len(parts) && !info.Mode().IsRegular()) {
			return false
		}
	}
	return true
}
