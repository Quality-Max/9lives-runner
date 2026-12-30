//go:build unix

package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitWrapper puts a git on PATH that records each start in the returned file
// and then runs body, in which GIT names the real executable. Only PATH
// reaches the command, so the test's own paths are written into the script.
func gitWrapper(t *testing.T, body string) string {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	starts := filepath.Join(dir, "starts")
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	script := "#!/bin/sh\nGIT=" + quote(git) + "\necho start >> " + quote(starts) + "\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return starts
}

// One capture has a fixed time budget. Three Git processes, each with its own
// ownership snapshots, used it up on a loaded hosted runner and left a valid
// checkout "unavailable" (#232), so a capture starts Git once.
func TestProvenanceCaptureStartsGitOnce(t *testing.T) {
	spec, want := provenanceFixture(t)
	starts := gitWrapper(t, `exec "$GIT" "$@"`)
	got, err := CaptureAgentProvenance(context.Background(), spec, "fixture-agent")
	if err != nil || CompareAgentProvenance(want, got).Status != "matched" || got.Branch != "fixture-branch" {
		t.Fatalf("capture %+v, want %+v: %v", got, want, err)
	}
	raw, err := os.ReadFile(starts)
	if n := strings.Count(string(raw), "start\n"); err != nil || n != 1 {
		t.Fatalf("capture started git %d times, want once: %v", n, err)
	}
}

// A repository path may contain a newline; it must not shift the commit or
// the branch into another field.
func TestProvenanceCheckoutKeepsANewlineInTheRoot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "line one\nline two")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	provenanceGit(t, dir, "init", "-b", "fixture-branch")
	provenanceGit(t, dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "Fixture")
	root, commit, branch, err := provenanceCheckout(context.Background(), dir)
	want, _ := filepath.EvalSymlinks(dir)
	if err != nil || root != want || branch != "fixture-branch" || !provenanceCommit.MatchString(commit) {
		t.Fatalf("root %q commit %q branch %q: %v", root, commit, branch, err)
	}
}

// Git that fails or answers only in part leaves provenance unavailable, even
// when what it did print looks valid.
func TestProvenanceCheckoutFailsClosed(t *testing.T) {
	for name, body := range map[string]string{
		"failure after full output": `"$GIT" "$@"; exit 1`,
		"missing branch":            `"$GIT" "$@" | /usr/bin/sed '$d'`,
		"no output":                 `exit 0`,
		"endless output":            `exec /usr/bin/yes`,
	} {
		t.Run(name, func(t *testing.T) {
			spec, _ := provenanceFixture(t)
			gitWrapper(t, body)
			if p, err := CaptureAgentProvenance(context.Background(), spec, "fixture-agent"); err == nil || err.Error() != "Git provenance unavailable" {
				t.Fatalf("partial Git answer accepted: %+v %v", p, err)
			}
		})
	}
	t.Run("no commit", func(t *testing.T) {
		dir := t.TempDir()
		provenanceGit(t, dir, "init", "-b", "fixture-branch")
		mustWrite(t, filepath.Join(dir, "test.fake"), "source", 0o600)
		if _, err := CaptureAgentProvenance(context.Background(), filepath.Join(dir, "test.fake"), "fixture-agent"); err == nil {
			t.Fatal("accepted a checkout without a commit")
		}
	})
}
