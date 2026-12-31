package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/appenv"
	"github.com/Quality-Max/9lives-runner/internal/contracttest"
	"github.com/Quality-Max/9lives-runner/internal/reclaim"
)

// envShop commits the synthetic application in a new checkout and selects a
// private state directory.
func envShop(t *testing.T) string {
	t.Helper()
	if !reclaim.Supported {
		t.Skip("local environments run on macOS and Linux only")
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(contracttest.RunnerRoot(), "internal", "localenv", "testdata", "shop"))); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "gitignore"), filepath.Join(dir, ".gitignore")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"commit", "-q", "-m", "fixture"}} {
		command := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + os.DevNull}, args...)...)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, output)
		}
	}
	t.Setenv(envStateVariable, filepath.Join(t.TempDir(), "state"))
	return dir
}

func env(args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := run(append([]string{"env"}, args...), &out, &errOut)
	return code, out.String(), errOut.String()
}

func approveShop(t *testing.T, dir string) {
	t.Helper()
	code, out, errOut := env("approve", "--recipe", "app-environment.json", "--directory", dir)
	digest := regexp.MustCompile(`--inputs ([a-f0-9]{64})\n$`).FindStringSubmatch(out)
	if code != exitIncomplete || digest == nil {
		t.Fatalf("review: code=%d out=%s err=%s", code, out, errOut)
	}
	for _, want := range []string{"Nothing is approved yet", `"python" "migrate.py"`, "postgres:17.6-alpine@sha256:", "PGPASSWORD from secret db-password", "Runs as you, outside Docker", "env:SHOP_DB_PASSWORD"} {
		if !strings.Contains(out, want) {
			t.Errorf("the review lacks %q", want)
		}
	}
	code, out, errOut = env("approve", "--recipe", "app-environment.json", "--directory", dir, "--inputs", digest[1], "--format", "json")
	if _, err := appenv.ParseApproval([]byte(out)); code != 0 || err != nil {
		t.Fatalf("approve: code=%d err=%v %s", code, err, errOut)
	}
}

func TestEnvLocalCommandsNeedAnApproval(t *testing.T) {
	dir := envShop(t)
	recipe := []string{"--recipe", "app-environment.json", "--directory", dir}
	for _, name := range []string{"prepare", "start"} {
		if code, out, errOut := env(append([]string{name}, recipe...)...); code != exitUsage || out != "" || !strings.Contains(errOut, "not-approved") {
			t.Fatalf("%s: code=%d out=%s err=%s", name, code, out, errOut)
		}
	}
	if code, _, errOut := env(append([]string{"approve", "--inputs", strings.Repeat("0", 64)}, recipe...)...); code != exitUsage || !strings.Contains(errOut, "inputs-differ") {
		t.Fatalf("code=%d err=%s", code, errOut)
	}
	approveShop(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "app", "server.py"), []byte("pass\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := env(append([]string{"start"}, recipe...)...); code != exitUsage || !strings.Contains(errOut, "approval-stale at context:app") {
		t.Fatalf("code=%d err=%s", code, errOut)
	}
	if code, out, _ := env("status"); code != 0 || !strings.Contains(out, "No local environments") {
		t.Fatalf("code=%d out=%s", code, out)
	}
	unknown := strings.Repeat("a", 32)
	for _, args := range [][]string{
		{"start"}, {"stop"}, {"stop", unknown}, {"status", unknown}, {"status", "../x"}, {"discard", unknown}, {"stop", unknown, unknown},
		append([]string{"approve", "--format", "json"}, recipe...), append([]string{"prepare", "--format", "yaml"}, recipe...), append([]string{"prepare", "extra"}, recipe...),
	} {
		if code, _, errOut := env(args...); code != exitUsage || errOut == "" {
			t.Errorf("%q: code=%d err=%s", args, code, errOut)
		}
	}
}

// TestEnvLocalPlaywrightLifecycle runs the documented commands with real
// containers and the recipe's own Playwright smoke in Chromium.
func TestEnvLocalPlaywrightLifecycle(t *testing.T) {
	if os.Getenv("NINELIVES_DOCKER_TESTS") != "1" {
		t.Skip("set NINELIVES_DOCKER_TESTS=1, after npm ci and playwright install chromium, to use the local Docker daemon")
	}
	dir := envShop(t)
	if err := os.Symlink(filepath.Join(contracttest.RunnerRoot(), "node_modules"), filepath.Join(dir, "node_modules")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHOP_DB_PASSWORD", "synthetic-db-canary-1")
	t.Setenv("SHOP_SHOPPER_PASSWORD", "synthetic-shopper-canary-2")
	recipe := []string{"--recipe", "app-environment.json", "--directory", dir}
	approveShop(t, dir)
	code, out, errOut := env(append([]string{"prepare"}, recipe...)...)
	preparation := regexp.MustCompile(`discard ([a-f0-9]{32})`).FindStringSubmatch(out)
	if code != 0 || preparation == nil {
		t.Fatalf("prepare: code=%d out=%s err=%s", code, out, errOut)
	}
	t.Cleanup(func() {
		if code, _, errOut := env("discard", preparation[1]); code != 0 {
			t.Errorf("discard: code=%d err=%s", code, errOut)
		}
	})
	code, out, errOut = env(append([]string{"start", "--format", "json", "--show-output"}, recipe...)...)
	environment, err := appenv.ParseEnvironment([]byte(out))
	if code != 0 || err != nil || environment.State != appenv.StateReady || environment.Readiness.Smoke.ExecutedTests != 1 {
		t.Fatalf("start: code=%d err=%v %s", code, err, errOut)
	}
	if strings.Contains(out+errOut, "canary") {
		t.Error("a secret value was printed")
	}
	if code, out, errOut := env("status", environment.ID); code != 0 || !strings.Contains(out, environment.Endpoints[0].Origin) {
		t.Errorf("status: code=%d out=%s err=%s", code, out, errOut)
	}
	// An ordinary run borrows the environment and leaves it running.
	t.Setenv("BASE_URL", environment.Endpoints[0].Origin)
	t.Setenv("SHOPPER_PASSWORD", os.Getenv("SHOP_SHOPPER_PASSWORD"))
	var result, diagnostics bytes.Buffer
	if code := run([]string{"run", filepath.Join(dir, "tests", "signed-in.spec.ts"), "--pass-env", "BASE_URL,SHOPPER_PASSWORD", "--receipt-dir", t.TempDir(), "--format", "json"}, &result, &diagnostics); code != 0 {
		t.Errorf("run: code=%d %s", code, diagnostics.String())
	}
	if code, _, errOut := env("status", environment.ID); code != 0 {
		t.Errorf("status after a run: code=%d err=%s", code, errOut)
	}
	code, out, errOut = env("stop", environment.ID, "--format", "json")
	var stopped appenv.Environment
	if err := json.Unmarshal([]byte(out), &stopped); code != 0 || err != nil || stopped.State != appenv.StateStopped || len(stopped.Resources) != 0 {
		t.Fatalf("stop: code=%d err=%v %s", code, err, errOut)
	}
	if code, _, _ := env("status", environment.ID); code != exitIncomplete {
		t.Errorf("a stopped environment is usable: code=%d", code)
	}
	if code, _, errOut := env("reconcile"); code != 0 {
		t.Errorf("reconcile: code=%d err=%s", code, errOut)
	}
}

// fakeDocker answers what prepare and discard ask, from a script.
func fakeDocker(t *testing.T) (image string) {
	t.Helper()
	bin := t.TempDir()
	image = filepath.Join(bin, "image")
	script := strings.NewReplacer("IMAGE", image, "ARCH", runtime.GOARCH, "DIGEST", "sha256:"+strings.Repeat("a", 64)).Replace(`#!/bin/sh
for last; do :; done
case "$1 $2" in
"info --format") echo "linux ARCH 8 17179869184 29.0.0 true true true true" ;;
"buildx build")
	cat > /dev/null
	while [ $# -gt 1 ]; do
		if [ "$1" = --iidfile ]; then printf %s DIGEST > "$2"; fi
		shift
	done
	: > 'IMAGE' ;;
"image inspect")
	case "$last" in
	*@*) echo "${last#*@} linux/ARCH {\"/var/lib/postgresql/data\":{}}" ;;
	*) echo "DIGEST linux/ARCH {\"/data\":{}}" ;;
	esac ;;
"image ls") if [ -f 'IMAGE' ]; then echo "9l-env:app DIGEST"; fi ;;
"image rm") rm 'IMAGE' ;;
*) exit 1 ;;
esac
`)
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DOCKER_HOST", "unix:///nonexistent/9l-test.sock")
	return image
}

// A JSON client gets the handle that discard needs beside the contract.
func TestEnvPrepareJSONCanBeDiscarded(t *testing.T) {
	dir := envShop(t)
	image := fakeDocker(t)
	approveShop(t, dir)
	code, out, errOut := env("prepare", "--recipe", "app-environment.json", "--directory", dir, "--format", "json")
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &envelope); code != 0 || err != nil || len(envelope) != 2 {
		t.Fatalf("code=%d err=%v out=%s %s", code, err, out, errOut)
	}
	var id string
	if err := json.Unmarshal(envelope["id"], &id); err != nil {
		t.Fatal(err)
	}
	preparation, err := appenv.ParsePreparation(envelope["preparation"])
	if err != nil || len(preparation.Artifacts) != 2 {
		t.Fatalf("%+v %v", preparation, err)
	}
	if again, err := json.Marshal(preparation); err != nil || string(again) != string(envelope["preparation"]) {
		t.Fatalf("the contract does not round trip: %s %v", again, err)
	}
	if _, err := os.Stat(image); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := env("discard", id); code != 0 {
		t.Fatalf("discard: code=%d %s", code, errOut)
	}
	if _, err := os.Stat(image); !os.IsNotExist(err) {
		t.Fatalf("the image is left: %v", err)
	}
	if code, out, _ := env("status"); code != 0 || !strings.Contains(out, "No local environments or preparations") {
		t.Fatalf("code=%d %s", code, out)
	}
}
