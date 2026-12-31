package repro

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckSpecRefusesWhatWriteSpecRefuses(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "taken.spec.ts"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]bool{
		"new.spec.ts": true, "tests/new/recovery.spec.ts": true, "tests/../new.test.ts": true,
		"": false, "/new.spec.ts": false, "../new.spec.ts": false, "tests/../../new.spec.ts": false,
		"notes.txt": false, "taken.spec.ts": false, "file/new.spec.ts": false,
		filepath.Join(outside, "new.spec.ts"): false,
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err == nil {
		cases["link/new.spec.ts"] = false
	} else {
		t.Logf("no symbolic link case: %v", err)
	}
	for output, allowed := range cases {
		if err := CheckSpec(root, output); (err == nil) != allowed {
			t.Errorf("CheckSpec(%q) = %v, allowed %v", output, err, allowed)
		}
		if !allowed {
			if _, err := WriteSpec(root, output, "x"); err == nil {
				t.Errorf("WriteSpec(%q) wrote a path CheckSpec refuses", output)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "new.spec.ts")); err == nil {
		t.Error("a spec was written outside the root")
	}
}
