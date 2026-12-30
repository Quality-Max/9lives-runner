package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/strictjson"
)

// AgentProvenance records a local snapshot, not authenticated agent authorship.
// Repository is a hash of the repository root, never a remote URL or config.
// Version 2 adds Dependencies: the spec's transitive local imports and the
// nearest lockfiles. Version 3 also records explicitly selected files.
// Dependencies records repo-relative paths and content digests.
// DependenciesSHA256 binds the sorted entries in versions 2 and 3.
type AgentProvenance struct {
	Version            int                    `json:"version"`
	Agent              string                 `json:"agent"`
	Repository         string                 `json:"repositorySHA256"`
	Branch             string                 `json:"branch"`
	Commit             string                 `json:"commit"`
	Source             string                 `json:"sourceSHA256"`
	SourcePath         string                 `json:"sourcePathSHA256"`
	Dependencies       []ProvenanceDependency `json:"dependencies,omitempty"`
	DependenciesSHA256 string                 `json:"dependenciesSHA256,omitempty"`
}

// ProvenanceDependency records a local import, lockfile, or explicit input.
type ProvenanceDependency struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	SHA256 string `json:"sha256"`
}

// ProvenanceChange names one dependency that differs from the creation
// snapshot: "modified", "added" or "removed".
type ProvenanceChange struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Change string `json:"change"`
}

// Provenance scopes: what a compared assessment covered.
const (
	ProvenanceScopeSpec    = "spec"
	ProvenanceScopeImports = "spec-and-local-imports"
	ProvenanceScopeInputs  = "spec-local-imports-and-explicit-inputs"
)

const (
	AgentProvenanceVersion      = 2 // default snapshot version
	agentProvenanceInputVersion = 3 // opt-in explicit inputs
)

// AgentProvenanceLimit bounds a serialized snapshot.
const AgentProvenanceLimit = 256 << 10

type ProvenanceAssessment struct {
	Status string `json:"status"`
	// Scope names what a matched status covers. "spec" (a version 1
	// snapshot) means the selected spec's bytes, its relative path, the
	// branch, commit and workspace root; imported modules are not compared.
	// "spec-and-local-imports" (version 2) adds the spec's transitive
	// relative imports and the nearest lockfiles.
	// "spec-local-imports-and-explicit-inputs" (version 3) adds selected files.
	Scope      string `json:"scope,omitempty"`
	Branch     string `json:"branch"`
	Commit     string `json:"commit"`
	Source     string `json:"source"`
	Repository string `json:"repository"`
	// Dependencies is "matched", "mismatch" or "unknown" when dependencies
	// were requested. It is absent for a spec-only comparison.
	Dependencies      string             `json:"dependencies,omitempty"`
	DependencyChanges []ProvenanceChange `json:"dependencyChanges,omitempty"`
	Expected          *AgentProvenance   `json:"expected,omitempty"`
	Before            *AgentProvenance   `json:"before,omitempty"`
	After             *AgentProvenance   `json:"after,omitempty"`
}

func provenanceHash(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }

var provenanceID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,79}$`)
var provenanceSHA = regexp.MustCompile(`^[a-f0-9]{64}$`)
var provenanceCommit = regexp.MustCompile(`^(?:[a-f0-9]{40}|[a-f0-9]{64})$`)
var provenanceBranch = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_./-]{0,254}$`)

func ParseAgentProvenance(raw []byte) (AgentProvenance, error) {
	var p AgentProvenance
	d := json.NewDecoder(bytes.NewReader(raw))
	if len(raw) > AgentProvenanceLimit || strictjson.Value(d) != nil {
		return p, errors.New("invalid agent provenance")
	}
	if _, err := d.Token(); err != io.EOF {
		return p, errors.New("invalid agent provenance")
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || (p.Version != 1 && p.Version != AgentProvenanceVersion && p.Version != agentProvenanceInputVersion) || !provenanceID.MatchString(p.Agent) || !provenanceSHA.MatchString(p.Repository) || !provenanceSHA.MatchString(p.Source) || !provenanceSHA.MatchString(p.SourcePath) || !provenanceCommit.MatchString(p.Commit) || !provenanceBranch.MatchString(p.Branch) || p.Branch == "HEAD" {
		return p, errors.New("invalid agent provenance or detached branch")
	}
	if !validDependencies(p) {
		return p, errors.New("invalid agent provenance dependencies")
	}
	return p, nil
}

// A path may be discovered in the graph and explicitly selected. Its input
// entry follows its graph entry so both selection methods survive recapture.
func validDependencies(p AgentProvenance) bool {
	if p.Version == 1 {
		return p.Dependencies == nil && p.DependenciesSHA256 == ""
	}
	graphLimit := provenanceMaxModules + len(provenanceLockfiles)
	if len(p.Dependencies) > graphLimit+provenanceMaxInputs || p.DependenciesSHA256 != dependenciesDigest(p.Dependencies) {
		return false
	}
	inputs := 0
	for index, dep := range p.Dependencies {
		if !validDependencyPath(dep.Path) || !provenanceSHA.MatchString(dep.SHA256) {
			return false
		}
		switch dep.Kind {
		case DependencyInput:
			if !validProvenanceInputPath(dep.Path) {
				return false
			}
			inputs++
		case DependencyImport, DependencyLockfile:
		default:
			return false
		}
		if index > 0 {
			prev := p.Dependencies[index-1]
			if prev.Path > dep.Path || (prev.Path == dep.Path && (prev.Kind == DependencyInput || dep.Kind != DependencyInput || prev.SHA256 != dep.SHA256)) {
				return false
			}
		}
	}
	return (inputs > 0) == (p.Version == agentProvenanceInputVersion) &&
		inputs <= provenanceMaxInputs && len(p.Dependencies)-inputs <= graphLimit
}

// CaptureAgentProvenance captures the spec, local import graph, nearest
// lockfiles and any explicitly selected workspace-relative input files.
// Source is scanned and hashed without executing it.
func CaptureAgentProvenance(ctx context.Context, spec, agent string, inputs ...string) (AgentProvenance, error) {
	version := AgentProvenanceVersion
	if len(inputs) > 0 {
		version = agentProvenanceInputVersion
	}
	return captureAgentProvenance(ctx, spec, agent, version, inputs)
}

func captureAgentProvenance(ctx context.Context, spec, agent string, version int, inputs []string) (AgentProvenance, error) {
	var empty AgentProvenance
	if !provenanceID.MatchString(agent) {
		return empty, errors.New("invalid agent identifier")
	}
	abs, err := filepath.Abs(spec)
	if err != nil {
		return empty, errors.New("source unavailable for provenance")
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return empty, errors.New("source unavailable for provenance")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	root, commit, branch, err := provenanceCheckout(ctx, filepath.Dir(abs))
	if err != nil {
		return empty, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return empty, errors.New("repository unavailable")
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return empty, errors.New("source outside repository")
	}
	data, err := readProvenanceSource(abs)
	if err != nil {
		return empty, err
	}
	p := AgentProvenance{Version: version, Agent: agent, Repository: provenanceHash([]byte(root)), Branch: branch, Commit: commit, Source: provenanceHash(data), SourcePath: provenanceHash([]byte(filepath.ToSlash(rel)))}
	if version >= 2 {
		deps, err := captureDependencies(ctx, root, abs, filepath.ToSlash(rel), data)
		if err != nil {
			return empty, err
		}
		if version == agentProvenanceInputVersion {
			explicit, err := captureProvenanceInputs(ctx, root, inputs)
			if err != nil {
				return empty, err
			}
			for _, input := range explicit {
				if input.Path == filepath.ToSlash(rel) && input.SHA256 != p.Source {
					return empty, errors.New("agent provenance input changed during capture")
				}
			}
			deps = append(deps, explicit...)
			slices.SortStableFunc(deps, func(a, b ProvenanceDependency) int { return strings.Compare(a.Path, b.Path) })
		}
		p.Dependencies, p.DependenciesSHA256 = deps, dependenciesDigest(deps)
	}
	raw, _ := json.Marshal(p)
	return ParseAgentProvenance(raw)
}

// provenanceCheckout reads the repository root, commit and branch of dir with
// one Git process, so the three share one start-up inside the capture budget.
func provenanceCheckout(ctx context.Context, dir string) (root, commit, branch string, err error) {
	unavailable := errors.New("Git provenance unavailable")
	command := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel", "HEAD", "--abbrev-ref", "HEAD")
	command.Env = []string{}
	if path, ok := os.LookupEnv("PATH"); ok {
		command.Env = append(command.Env, "PATH="+path)
	}
	out := &limitedProvenanceOutput{}
	command.Stdout = out
	command.Stderr = io.Discard
	if RunOwnedCommand(ctx, command) != nil || ctx.Err() != nil {
		return "", "", "", unavailable
	}
	// Commits and branch names cannot contain a newline, but a path can, so the
	// last two lines are fixed and everything before them is the root.
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) < 3 {
		return "", "", "", unavailable
	}
	last := len(lines) - 1
	return strings.TrimSpace(strings.Join(lines[:last-1], "\n")), strings.TrimSpace(lines[last-1]), strings.TrimSpace(lines[last]), nil
}

// CaptureAgentProvenanceFor captures the checkout in the form of expected, so
// the two can be compared: a version 1 creation snapshot is checked against a
// spec-only capture, as before version 2, and an import that a version 2
// capture could not follow does not turn an otherwise valid version 1
// comparison unknown. Version 3 also recaptures each explicitly selected path
// from the expected snapshot.
func CaptureAgentProvenanceFor(ctx context.Context, spec string, expected AgentProvenance) (AgentProvenance, error) {
	var inputs []string
	if expected.Version == agentProvenanceInputVersion {
		for _, dep := range expected.Dependencies {
			if dep.Kind == DependencyInput {
				inputs = append(inputs, dep.Path)
			}
		}
	}
	return captureAgentProvenance(ctx, spec, expected.Agent, expected.Version, inputs)
}

type limitedProvenanceOutput struct{ buffer bytes.Buffer }

func (b *limitedProvenanceOutput) Write(p []byte) (int, error) {
	if b.buffer.Len()+len(p) > 8<<10 {
		return 0, errors.New("Git provenance output limit")
	}
	return b.buffer.Write(p)
}

func (b *limitedProvenanceOutput) String() string { return b.buffer.String() }

// CompareAgentProvenance compares a creation snapshot with a fresh capture.
// A version 1 snapshot has no dependency list, so only the spec is compared.
func CompareAgentProvenance(expected, actual AgentProvenance) ProvenanceAssessment {
	compare := func(a, b string) string {
		if a == b {
			return "matched"
		}
		return "mismatch"
	}
	r := ProvenanceAssessment{Status: "matched", Scope: ProvenanceScopeSpec, Branch: compare(expected.Branch, actual.Branch), Commit: compare(expected.Commit, actual.Commit), Source: compare(expected.Source, actual.Source), Repository: compare(expected.Repository, actual.Repository), Expected: &expected, Before: &actual}
	if expected.SourcePath != actual.SourcePath {
		r.Source = "mismatch"
	}
	if expected.Version >= 2 {
		r.Scope = ProvenanceScopeImports
		if expected.Version == agentProvenanceInputVersion {
			r.Scope = ProvenanceScopeInputs
		}
		r.Dependencies, r.DependencyChanges = compareDependencies(expected, actual)
	}
	if r.Branch != "matched" || r.Commit != "matched" || r.Source != "matched" || r.Repository != "matched" || (r.Dependencies != "" && r.Dependencies != "matched") {
		r.Status = "mismatch"
	}
	return r
}

// compareDependencies names every dependency that was modified, added or
// removed since the snapshot, sorted by path.
func compareDependencies(expected, actual AgentProvenance) (string, []ProvenanceChange) {
	if actual.Version != expected.Version {
		return "unknown", nil
	}
	type key struct {
		path  string
		input bool
	}
	before := make(map[key]ProvenanceDependency, len(expected.Dependencies))
	for _, dep := range expected.Dependencies {
		before[key{dep.Path, dep.Kind == DependencyInput}] = dep
	}
	var changes []ProvenanceChange
	for _, dep := range actual.Dependencies {
		k := key{dep.Path, dep.Kind == DependencyInput}
		old, ok := before[k]
		delete(before, k)
		if !ok {
			changes = append(changes, ProvenanceChange{dep.Path, dep.Kind, "added"})
		} else if old != dep {
			changes = append(changes, ProvenanceChange{dep.Path, dep.Kind, "modified"})
		}
	}
	for _, dep := range before {
		changes = append(changes, ProvenanceChange{dep.Path, dep.Kind, "removed"})
	}
	if len(changes) == 0 {
		return "matched", nil
	}
	slices.SortFunc(changes, func(a, b ProvenanceChange) int {
		if order := strings.Compare(a.Path, b.Path); order != 0 {
			return order
		}
		return strings.Compare(a.Kind, b.Kind)
	})
	return "mismatch", changes
}

func UnknownAgentProvenance() ProvenanceAssessment {
	return ProvenanceAssessment{Status: "unknown", Branch: "unknown", Commit: "unknown", Source: "unknown", Repository: "unknown", Dependencies: "unknown"}
}

// CaptureExecutionSource hashes the source and the same bounded static import
// and lockfile scope used for agent provenance, including in detached and
// non-Git workspaces.
func CaptureExecutionSource(ctx context.Context, root, source string) (string, string, error) {
	rel, err := filepath.Rel(root, source)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", errors.New("source outside execution workspace")
	}
	data, err := readProvenanceSource(source)
	if err != nil {
		return "", "", err
	}
	deps, err := captureDependencies(ctx, root, source, filepath.ToSlash(rel), data)
	if err != nil {
		return "", "", err
	}
	return provenanceHash(data), dependenciesDigest(deps), nil
}

func readProvenanceSource(abs string) ([]byte, error) {
	info, err := os.Stat(abs)
	if err != nil || !info.Mode().IsRegular() || info.Size() > provenanceSourceLimit {
		return nil, errors.New("source unavailable or too large")
	}
	file, err := os.Open(abs)
	if err != nil {
		return nil, errors.New("source unavailable")
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > provenanceSourceLimit {
		return nil, errors.New("source unavailable or too large")
	}
	data, err := io.ReadAll(io.LimitReader(file, provenanceSourceLimit+1))
	if err != nil || len(data) > provenanceSourceLimit {
		return nil, errors.New("source unavailable or too large")
	}
	return data, nil
}
