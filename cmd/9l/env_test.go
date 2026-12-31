package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/appenv"
)

func TestEnvInspectCommand(t *testing.T) {
	dir := t.TempDir()
	put := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := func() string {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		return strings.Join(names, " ")
	}
	call := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := run(append([]string{"env", "inspect", dir}, args...), &out, &errOut)
		return code, out.String(), errOut.String()
	}
	if code, out, _ := call("--write", "recipe.json"); code != exitIncomplete || !strings.Contains(out, "Blocked") || snapshot() != "" {
		t.Fatalf("blocked: code=%d out=%s files=%q", code, out, snapshot())
	}
	put("compose.yaml", "services:\n  app:\n    build: .\n    environment: {MODE: test, API_TOKEN: canary}\n")
	put("Dockerfile", "FROM node:24\nEXPOSE 3000\n")
	before := snapshot()
	code, out, errOut := call()
	if code != 0 || errOut != "" || snapshot() != before {
		t.Fatalf("code=%d err=%s files=%q", code, errOut, snapshot())
	}
	for _, want := range []string{"Draft for review", "not a valid recipe", "compose.yaml:4", "Dockerfile:1 node:24", "image-not-pinned", "Nothing was executed"} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
	code, out, _ = call("--format", "json", "--write", "recipe.json")
	var report appenv.Inspection
	if err := json.Unmarshal([]byte(out), &report); err != nil || code != 0 || report.Version != appenv.InspectionVersion || strings.Contains(out, "canary") {
		t.Fatalf("code=%d err=%v out=%s", code, err, out)
	}
	saved, err := os.ReadFile(filepath.Join(dir, "recipe.json"))
	if err != nil || bytes.Contains(saved, []byte("canary")) {
		t.Fatalf("saved draft: %v", err)
	}
	put("recipe.json", "mine")
	if code, _, errOut := call("--write", "recipe.json"); code != exitUsage || !strings.Contains(errOut, "output-exists") {
		t.Fatalf("overwrite: code=%d err=%s", code, errOut)
	}
	if kept, _ := os.ReadFile(filepath.Join(dir, "recipe.json")); string(kept) != "mine" {
		t.Fatal("an existing file was replaced")
	}
	if code, out, _ := call("--recipe", "recipe.json"); code != exitFailed || !strings.Contains(out, "invalid-json") {
		t.Fatalf("recipe: code=%d out=%s", code, out)
	}
	for _, args := range [][]string{{"--recipe", "recipe.json", "--write", "recipe-b.json"}, {"--format", "yaml"}, {"--source="}, {"other"}, {"--write", "../recipe-b.json"}, {"--unknown"}} {
		if code, _, _ := call(args...); code != exitUsage {
			t.Errorf("%q: code=%d", args, code)
		}
	}
	var sink bytes.Buffer
	if code := run([]string{"env", "start"}, &sink, &sink); code != exitUsage {
		t.Errorf("unknown subcommand: code=%d", code)
	}
}
