package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAgentProvenanceExplicitInputDrift(t *testing.T) {
	const path = "build/manifest.json"
	const original = "fixture-input-original"
	const changed = "fixture-input-changed"
	for _, drift := range []string{"unchanged", "modified before", "missing before", "modified during", "missing during"} {
		t.Run(drift, func(t *testing.T) {
			repo := importRepo(t, map[string]string{"tests/test.spec.ts": "export {};\n", path: original})
			spec := filepath.Join(repo, "tests", "test.spec.ts")
			creation, err := CaptureAgentProvenance(t.Context(), spec, "fixture-agent", path)
			if err != nil {
				t.Fatal(err)
			}
			executor := &provenanceExecutor{}
			edit := func() {
				input := filepath.Join(repo, filepath.FromSlash(path))
				if strings.HasPrefix(drift, "missing") {
					if err := os.Remove(input); err != nil {
						t.Fatal(err)
					}
				} else {
					mustWrite(t, input, changed, 0o600)
				}
			}
			calls := 1
			switch {
			case strings.HasSuffix(drift, "before"):
				edit()
				calls = 0
			case strings.HasSuffix(drift, "during"):
				executor.mutate = edit
			}
			job := fakeJob("job-001", "success", 0)
			job.Spec = spec
			summary, err := Execute(t.Context(), Plan{Version: 1, RunID: "run-input-provenance", Jobs: []Job{job}},
				ExecuteOptions{AgentProvenance: &creation, Executor: executor, Adapters: []Adapter{fakeAdapter{}}, MaxAttempts: 3, ReceiptDir: t.TempDir()})
			if err != nil || len(summary.Receipts) != 1 || executor.calls != calls {
				t.Fatalf("unexpected execution or retry: calls=%d, receipts=%d, err=%v", executor.calls, len(summary.Receipts), err)
			}
			r := summary.Receipts[0]
			p := r.AgentProvenance
			switch {
			case drift == "unchanged":
				if !summary.Complete || r.Status != StatusPassed || !r.Validated || p.Status != "matched" || p.Scope != ProvenanceScopeInputs || p.After == nil {
					t.Fatalf("matched explicit input refused: %+v", p)
				}
			case summary.Complete || r.Status != StatusError || r.Validated:
				t.Fatalf("passing worker evidence survived explicit input drift: %+v", p)
			case strings.HasPrefix(drift, "modified"):
				want := []ProvenanceChange{{path, DependencyInput, "modified"}}
				if p.Status != "mismatch" || p.Source != "matched" || p.Scope != ProvenanceScopeInputs || !slices.Equal(p.DependencyChanges, want) ||
					(calls == 1 && (p.After == nil || p.After.Dependencies[0].SHA256 != provenanceHash([]byte(changed)))) {
					t.Fatalf("explicit drift was not attributed: %+v", p)
				}
			default:
				if p.Status != "unknown" || p.Scope != "" {
					t.Fatalf("missing explicit input claimed comparison: %+v", p)
				}
			}
			raw, err := os.ReadFile(r.ReceiptPath)
			if err != nil || strings.Contains(string(raw), original) || strings.Contains(string(raw), changed) {
				t.Fatal("receipt missing or contains raw input bytes")
			}
		})
	}
}

func TestProvenanceInputPathValidation(t *testing.T) {
	repo := t.TempDir()
	mustWrite(t, filepath.Join(repo, "dir", "manifest.json"), "fixture data", 0o600)
	for _, path := range []string{
		"", ".", "..", "../manifest.json", "./dir/manifest.json", "dir/../dir/manifest.json", "dir//manifest.json",
		"dir/", "dir", "missing.json", "/manifest.json", "C:/manifest.json", "C:manifest.json", "//host/manifest.json",
		`dir\manifest.json`, "dir/manifest.json:stream", ".GiT/config", "dir /manifest.json", "bad\npath",
		strings.Repeat("x", provenancePathLimit+1),
	} {
		if _, err := captureProvenanceInputs(t.Context(), repo, []string{path}); err == nil {
			t.Errorf("accepted input path %q", path)
		}
	}
	if _, err := captureProvenanceInputs(t.Context(), repo, []string{"dir/manifest.json", "dir/manifest.json"}); err == nil {
		t.Fatal("accepted duplicate input")
	}
	outside := t.TempDir()
	mustWrite(t, filepath.Join(outside, "manifest.json"), "outside fixture", 0o600)
	for _, link := range []struct{ name, target, input string }{
		{"link.json", "dir/manifest.json", "link.json"},
		{"dir-link", "dir", "dir-link/manifest.json"},
		{"outside-link", outside, "outside-link/manifest.json"},
	} {
		t.Run(link.name, func(t *testing.T) {
			if err := os.Symlink(link.target, filepath.Join(repo, link.name)); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			if _, err := captureProvenanceInputs(t.Context(), repo, []string{link.input}); err == nil {
				t.Fatal("accepted input through a symlink")
			}
		})
	}
}

func TestProvenanceInputBounds(t *testing.T) {
	repo := t.TempDir()
	var paths []string
	for i := range provenanceMaxInputs {
		path := fmt.Sprintf("input-%02d", i)
		mustWrite(t, filepath.Join(repo, path), "", 0o600)
		paths = append(paths, path)
	}
	if _, err := captureProvenanceInputs(t.Context(), repo, paths); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(repo, "extra"), "", 0o600)
	if _, err := captureProvenanceInputs(t.Context(), repo, append(paths, "extra")); err == nil {
		t.Fatal("accepted too many input files")
	}
	resize := func(path string, size int64) {
		t.Helper()
		if err := os.Truncate(filepath.Join(repo, path), size); err != nil {
			t.Fatal(err)
		}
	}
	resize(paths[0], provenanceInputLimit+1)
	if _, err := captureProvenanceInputs(t.Context(), repo, paths[:1]); err == nil {
		t.Fatal("accepted oversized input")
	}
	for _, path := range paths[:4] {
		resize(path, provenanceInputLimit)
	}
	if _, err := captureProvenanceInputs(t.Context(), repo, paths[:4]); err != nil {
		t.Fatalf("rejected inputs at byte limit: %v", err)
	}
	resize(paths[4], 1)
	if _, err := captureProvenanceInputs(t.Context(), repo, paths[:5]); err == nil {
		t.Fatal("accepted inputs exceeding total byte limit")
	}
}

func TestProvenanceInputOverlapAndSnapshotValidation(t *testing.T) {
	repo := importRepo(t, map[string]string{
		"test.spec.ts":      "import './helper';\n",
		"helper.ts":         "export {};\n",
		"package-lock.json": "{}",
	})
	spec := filepath.Join(repo, "test.spec.ts")
	p, err := CaptureAgentProvenance(t.Context(), spec, "fixture-agent", "package-lock.json", "helper.ts")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"import:helper.ts", "input:helper.ts", "lockfile:package-lock.json", "input:package-lock.json"}
	if got := dependencyPaths(p); p.Version != agentProvenanceInputVersion || !slices.Equal(got, want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
	mustWrite(t, spec, "export {};\n", 0o600)
	current, err := CaptureAgentProvenanceFor(context.Background(), spec, p)
	if err != nil {
		t.Fatal(err)
	}
	if got := dependencyPaths(current); !slices.Equal(got, want[1:]) {
		t.Fatalf("explicit selection disappeared with the import: %v", got)
	}
	for name, modify := range map[string]func(*AgentProvenance){
		"v2 with inputs": func(p *AgentProvenance) { p.Version = AgentProvenanceVersion },
		"duplicate": func(p *AgentProvenance) {
			p.Dependencies = append(p.Dependencies, p.Dependencies[3])
		},
		"traversal": func(p *AgentProvenance) { p.Dependencies[1].Path = "helper.ts/../other" },
		"conflicting overlap": func(p *AgentProvenance) {
			p.Dependencies[1].SHA256 = provenanceHash([]byte("different bytes"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			record := p
			record.Dependencies = slices.Clone(p.Dependencies)
			modify(&record)
			record.DependenciesSHA256 = dependenciesDigest(record.Dependencies)
			raw, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ParseAgentProvenance(raw); err == nil {
				t.Fatal("accepted invalid explicit input snapshot")
			}
		})
	}
}
