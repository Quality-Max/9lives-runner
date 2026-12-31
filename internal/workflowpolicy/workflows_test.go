// Package workflowpolicy checks the repository's GitHub Actions workflows. It
// runs with the ordinary Go tests, so the required test jobs enforce it.
package workflowpolicy

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

type workflow struct {
	On          yaml.Node      `yaml:"on"`
	Permissions any            `yaml:"permissions"`
	Env         map[string]any `yaml:"env"`
	Jobs        map[string]job `yaml:"jobs"`
}

type job struct {
	Name            string    `yaml:"name"`
	Uses            string    `yaml:"uses"`
	Timeout         any       `yaml:"timeout-minutes"`
	ContinueOnError any       `yaml:"continue-on-error"`
	Permissions     any       `yaml:"permissions"`
	Strategy        yaml.Node `yaml:"strategy"`
	Steps           []step    `yaml:"steps"`
}

type step struct {
	Uses            string         `yaml:"uses"`
	Run             string         `yaml:"run"`
	Timeout         any            `yaml:"timeout-minutes"`
	ContinueOnError any            `yaml:"continue-on-error"`
	With            map[string]any `yaml:"with"`
	Env             map[string]any `yaml:"env"`
}

// Every permission beyond reading the contents. A new entry widens what a
// workflow can change and needs review.
var allowedPermissions = map[string][]string{
	"blocked-terms-recheck.yml/recheck": {"pull-requests: read"},
	"pages.yml":                         {"id-token: write", "pages: write"},
	"release.yml/github-release":        {"attestations: write", "contents: write", "id-token: write"},
	"release.yml/latest":                {"contents: write"},
	"release.yml/npm":                   {"id-token: write"},
	"security.yml/codeql":               {"security-events: write"},
}

// Publication and deployment jobs keep GitHub's limit: an early stop could
// leave a release half published.
var withoutJobTimeout = []string{"pages.yml", "release.yml"}

// The canaries fetch versions or advisories nobody has reviewed.
var canaries = []string{"dependency-sweep.yml", "security.yml", "upstream-canary.yml"}

var (
	pinnedAction = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+@[0-9a-f]{40}$`)
	secretUse    = regexp.MustCompile(`\bsecrets\s*[.\[]|secrets:\s*inherit|\btoJSON\(\s*(secrets|env)\b`)
)

// problems returns every rule the workflow text breaks.
func problems(name, text string) ([]string, error) {
	var parsed workflow
	if err := yaml.Unmarshal([]byte(text), &parsed); err != nil {
		return nil, err
	}
	var found []string
	report := func(format string, args ...any) { found = append(found, fmt.Sprintf(format, args...)) }
	if len(parsed.Jobs) == 0 {
		report("no jobs")
	}
	if parsed.Permissions == nil {
		report("no top-level permissions")
	}
	checkPermissions := func(key string, value any) {
		if value == nil {
			return
		}
		scopes, ok := value.(map[string]any)
		if !ok {
			report("%s: permissions must name each scope", key)
			return
		}
		for scope, access := range scopes {
			entry := fmt.Sprintf("%s: %v", scope, access)
			if entry != "contents: read" && !slices.Contains(allowedPermissions[key], entry) {
				report("%s: permission %s is not allowed", key, entry)
			}
		}
	}
	checkPermissions(name, parsed.Permissions)

	events := eventNames(&parsed.On)
	if slices.Contains(events, "pull_request_target") && name != "blocked-terms.yml" {
		report("pull_request_target is reserved for blocked-terms.yml")
	}
	canary := slices.Contains(canaries, name)
	if canary {
		for _, event := range []string{"schedule", "workflow_dispatch"} {
			if !slices.Contains(events, event) {
				report("a canary needs %s", event)
			}
		}
		if secretUse.MatchString(text) {
			report("a canary must not read a secret")
		}
	}

	for id, job := range parsed.Jobs {
		key := name + "/" + id
		checkPermissions(key, job.Permissions)
		if job.Uses != "" {
			if !strings.HasPrefix(job.Uses, "./") && !pinnedAction.MatchString(job.Uses) {
				report("%s: %s is not pinned to a commit", key, job.Uses)
			}
			continue // GitHub does not accept a timeout on a called workflow.
		}
		if job.Timeout == nil && !slices.Contains(withoutJobTimeout, name) {
			report("%s: no timeout-minutes", key)
		}
		if minutes, ok := job.Timeout.(int); ok && (minutes < 1 || minutes > 90) {
			report("%s: timeout-minutes %d is outside 1-90", key, minutes)
		}
		if job.ContinueOnError != nil {
			report("%s: continue-on-error hides a failure", key)
		}
		for _, step := range job.Steps {
			if step.ContinueOnError != nil {
				report("%s: continue-on-error hides a failure", key)
			}
			if strings.Contains(step.Run, "smoke:demo") && step.Timeout == nil {
				report("%s: the demo smoke needs its own timeout-minutes", key)
			}
			if step.Uses == "" {
				continue
			}
			if !strings.HasPrefix(step.Uses, "./") && !pinnedAction.MatchString(step.Uses) {
				report("%s: %s is not pinned to a commit", key, step.Uses)
			}
			if !canary {
				continue
			}
			action, _, _ := strings.Cut(step.Uses, "@")
			switch action {
			case "actions/checkout":
				if step.With["persist-credentials"] != false {
					report("%s: a canary checkout must not keep the token", key)
				}
			case "actions/setup-go":
				if step.With["cache"] != false {
					report("%s: a canary must not share the Go cache", key)
				}
			case "actions/setup-node":
				if step.With["package-manager-cache"] != false || step.With["cache"] != nil {
					report("%s: a canary must not share the npm cache", key)
				}
			case "actions/cache", "actions/cache/save", "actions/cache/restore":
				report("%s: a canary must not use a shared cache", key)
			}
		}
	}
	slices.Sort(found)
	return found, nil
}

func eventNames(node *yaml.Node) []string {
	switch node.Kind {
	case yaml.ScalarNode:
		return []string{node.Value}
	case yaml.SequenceNode, yaml.MappingNode:
		stride := 1
		if node.Kind == yaml.MappingNode {
			stride = 2
		}
		var names []string
		for i := 0; i < len(node.Content); i += stride {
			names = append(names, node.Content[i].Value)
		}
		return names
	}
	return nil
}

func workflows(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob("../../.github/workflows/*.y*ml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no workflows found: %v", err)
	}
	texts := map[string]string{}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		texts[filepath.Base(file)] = string(data)
	}
	return texts
}

func TestWorkflowsFollowThePolicy(t *testing.T) {
	texts := workflows(t)
	for name, text := range texts {
		found, err := problems(name, text)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		for _, problem := range found {
			t.Errorf("%s: %s", name, problem)
		}
	}
	for _, name := range canaries {
		if texts[name] == "" {
			t.Errorf("%s is missing", name)
		}
	}
}

func TestThePolicyRejectsAWeakenedCanary(t *testing.T) {
	texts := workflows(t)
	for _, test := range []struct{ file, old, new, want string }{
		{"upstream-canary.yml", "@3d3c42e5aac5ba805825da76410c181273ba90b1", "@v7", "is not pinned to a commit"},
		{"upstream-canary.yml", "    timeout-minutes: 30\n", "", "no timeout-minutes"},
		{"upstream-canary.yml", "    timeout-minutes: 30\n", "    timeout-minutes: 360\n", "outside 1-90"},
		{"upstream-canary.yml", "        timeout-minutes: 5\n", "", "demo smoke needs its own"},
		{"upstream-canary.yml", "      - run: npm test\n", "      - run: npm test\n        continue-on-error: true\n", "hides a failure"},
		{"upstream-canary.yml", "persist-credentials: false", "persist-credentials: true", "must not keep the token"},
		{"upstream-canary.yml", "          cache: false\n", "", "must not share the Go cache"},
		{"upstream-canary.yml", "package-manager-cache: false", "cache: npm", "must not share the npm cache"},
		{"upstream-canary.yml", "'2'\n", "${{ secrets.TOKEN }}\n", "must not read a secret"},
		{"upstream-canary.yml", "  pull_request:\n", "  pull_request_target:\n", "pull_request_target is reserved"},
		{"dependency-sweep.yml", "contents: read", "contents: write", "permission contents: write is not allowed"},
		{"dependency-sweep.yml", "permissions:\n  contents: read\n", "", "no top-level permissions"},
		{"dependency-sweep.yml", "permissions:\n  contents: read\n", "permissions: write-all\n", "must name each scope"},
		{"dependency-sweep.yml", "  schedule:\n    - cron: '37 5 * * *'\n", "", "needs schedule"},
		{"security.yml", "      security-events: write\n", "      security-events: write\n      id-token: write\n", "permission id-token: write is not allowed"},
	} {
		t.Run(test.want, func(t *testing.T) {
			changed := strings.Replace(texts[test.file], test.old, test.new, 1)
			if changed == texts[test.file] {
				t.Fatalf("%q is no longer in %s", test.old, test.file)
			}
			found, err := problems(test.file, changed)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(found, func(problem string) bool { return strings.Contains(problem, test.want) }) {
				t.Fatalf("got %q, want a problem containing %q", found, test.want)
			}
		})
	}
}

// The ruleset for main requires these check names. GitHub matches a check by
// name alone, so a renamed job blocks every merge and a second job with the
// same name could satisfy the requirement.
func TestRequiredCheckNamesHaveOneOwner(t *testing.T) {
	required := map[string]string{"sdk": "ci.yml", "Blocked terms": "blocked-terms.yml"}
	for _, system := range []string{"darwin", "linux"} {
		for _, arch := range []string{"amd64", "arm64"} {
			required[fmt.Sprintf("build (%s, %s)", system, arch)] = "ci.yml"
		}
	}
	for _, runner := range []string{"macos-15", "macos-15-intel", "ubuntu-24.04", "ubuntu-24.04-arm"} {
		required[fmt.Sprintf("test (%s)", runner)] = "ci.yml"
	}

	owners := map[string][]string{}
	for name, text := range workflows(t) {
		var parsed workflow
		if err := yaml.Unmarshal([]byte(text), &parsed); err != nil {
			t.Fatal(err)
		}
		for id, job := range parsed.Jobs {
			for _, check := range checkNames(t, id, job) {
				owners[check] = append(owners[check], name)
			}
		}
	}
	for check, owner := range required {
		if !slices.Equal(owners[check], []string{owner}) {
			t.Errorf("required check %q is reported by %q, want only %s", check, owners[check], owner)
		}
	}
}

// checkNames expands the plain matrices that the required jobs use.
func checkNames(t *testing.T, id string, job job) []string {
	t.Helper()
	if job.Name != "" {
		return []string{job.Name}
	}
	var strategy struct {
		Matrix yaml.Node `yaml:"matrix"`
	}
	if job.Strategy.Kind != 0 {
		if err := job.Strategy.Decode(&strategy); err != nil {
			t.Fatal(err)
		}
	}
	combinations := []string{""}
	for i := 0; i+1 < len(strategy.Matrix.Content); i += 2 {
		var values []string
		if strategy.Matrix.Content[i].Value == "include" || strategy.Matrix.Content[i+1].Decode(&values) != nil {
			return nil // No required job uses this form.
		}
		var next []string
		for _, prefix := range combinations {
			for _, value := range values {
				next = append(next, strings.TrimPrefix(prefix+", "+value, ", "))
			}
		}
		combinations = next
	}
	if len(combinations) == 1 && combinations[0] == "" {
		return []string{id}
	}
	for i, values := range combinations {
		combinations[i] = fmt.Sprintf("%s (%s)", id, values)
	}
	return combinations
}
