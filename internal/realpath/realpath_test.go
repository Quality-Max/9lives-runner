package realpath

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestJoinAndResolveConfineToTheRoot(t *testing.T) {
	root, err := Resolve(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(root, "state.json")
	if err := os.WriteFile(inside, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"state.json", inside, filepath.Join("missing", "..", "state.json")} {
		joined, err := Join(root, raw)
		if err != nil || joined != inside {
			t.Fatalf("Join(%q) = %q, %v", raw, joined, err)
		}
		if resolved, err := Resolve(joined); err != nil || resolved != inside || !Within(root, resolved) {
			t.Fatalf("Resolve(%q) = %q, %v", joined, resolved, err)
		}
	}
	if joined, err := Join(root, filepath.Join("..", "x")); err != nil || Within(root, joined) {
		t.Fatalf("parent traversal is within the root: %q, %v", joined, err)
	}
	if !Within(root, root) || !Within(root, filepath.Join(root, "..x")) || Within(root, root+"-sibling") {
		t.Fatal("Within confuses a name with its prefix")
	}
	if _, err := Resolve(filepath.Join(root, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
}
