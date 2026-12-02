package assessment

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspacePathOnAnotherVolume(t *testing.T) {
	cwd, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	volume := "C:"
	if strings.EqualFold(filepath.VolumeName(cwd), volume) {
		volume = "D:"
	}
	spec := volume + `\fixtures\checkout.spec.ts`
	got, err := WorkspacePath(spec)
	if want := volume + "/fixtures/checkout.spec.ts"; err != nil || got != want {
		t.Fatalf("WorkspacePath(%q) = %q, %v; want %q", spec, got, err, want)
	}
}
