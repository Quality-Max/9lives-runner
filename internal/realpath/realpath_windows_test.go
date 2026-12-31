package realpath

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestJoinRefusesWindowsPathsOutsideTheRootWithoutALookup(t *testing.T) {
	for _, raw := range []string{
		`C:state.json`, `D:state.json`, `C:`, `\state.json`, `/state.json`,
		`\\server.invalid\share\state.json`, `//server.invalid/share/state.json`,
		`\\?\C:\work\state.json`, `\\.\C:\work\state.json`, `\\?\UNC\server.invalid\share\state.json`, `\??\C:\work\state.json`,
	} {
		if joined, err := Join(`C:\work`, raw); !errors.Is(err, ErrOutside) {
			t.Errorf("Join(%q) = %q, %v", raw, joined, err)
		}
	}
	if joined, err := Join(`\\server\share\work`, `\\SERVER\share\work\state.json`); err != nil {
		t.Errorf("a path on the root's own share: %q, %v", joined, err)
	}
}

func TestResolveFollowsJunctions(t *testing.T) {
	target, err := Resolve(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "state.json"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "junction")
	if err := exec.Command("cmd", "/c", "mklink", "/J", link, target).Run(); err != nil {
		t.Fatalf("create junction: %v", err)
	}
	for name, want := range map[string]string{"": target, "state.json": filepath.Join(target, "state.json")} {
		if resolved, err := Resolve(filepath.Join(link, name)); err != nil || resolved != want {
			t.Errorf("Resolve(junction/%s) = %q, %v; want %q", name, resolved, err, want)
		}
	}
}
