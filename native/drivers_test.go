package native

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func androidFixture(t *testing.T) (string, manifest) {
	t.Helper()
	t.Setenv("NINELIVES_DRIVER_DIR", t.TempDir())
	dir, err := cacheDir("android", "1.2.3-beta.1", true)
	if err != nil {
		t.Fatal(err)
	}
	source, err := materialize("android", "")
	if err != nil {
		t.Fatal(err)
	}
	m := manifest{Version: 1, Platform: "android", CLI: "1.2.3-beta.1", Protocol: Protocol, Source: source, Build: "build-123", Digest: fmt.Sprintf("%x", sha256.Sum256([]byte("sample")))}
	put(t, m.artifact(dir), "sample")
	if err := publish(dir, m); err != nil {
		t.Fatal(err)
	}
	return dir, m
}

func TestDriverReadRepairAndVersionSelection(t *testing.T) {
	dir, m := androidFixture(t)
	t.Setenv("JAVA_HOME", filepath.Join(dir, "missing"))
	t.Setenv("ANDROID_HOME", filepath.Join(dir, "missing"))
	run := func(command string, paths bool) Result { return Manage(t.Context(), command, "android", m.CLI, paths) }
	if r := run("list", false); r.Status != "installed" || r.Path != "" || r.SHA256 != m.Digest {
		t.Fatal(r)
	}
	if r := run("install", true); !r.OK() || r.Path != m.artifact(dir) {
		t.Fatalf("expected no rebuild: %+v", r)
	}
	if r := Manage(t.Context(), "list", "android", "1.2.3", false); r.Status != "missing" {
		t.Fatal(r)
	}
	// Interrupted build is invisible until the new manifest is committed.
	next := m
	next.Build = "build-456"
	put(t, next.artifact(dir), "sample")
	if r := run("list", true); r.Path != m.artifact(dir) {
		t.Fatal(r)
	}
	put(t, m.artifact(dir), "modified")
	if r := run("list", true); r.Status != "corrupt" || r.Path != "" || r.SHA256 != "" {
		t.Fatal(r)
	}
	if r := run("install", true); r.OK() || r.Status != "corrupt" {
		t.Fatal(r)
	}
	if err := publish(dir, next); err != nil {
		t.Fatal(err)
	}
	if r := run("list", true); r.Path != next.artifact(dir) {
		t.Fatal(r)
	}
	if _, err := os.Stat(m.artifact(dir)); err != nil {
		t.Fatal("removed old reader's generation")
	}
}

func TestDriverManifestValidation(t *testing.T) {
	dir, m := androidFixture(t)
	for _, change := range []func(*manifest){
		func(m *manifest) { m.Protocol = "foreign" }, func(m *manifest) { m.CLI = "1.0.0" }, func(m *manifest) { m.Platform = "ios" }, func(m *manifest) { m.Source = "stale" },
	} {
		mismatch := m
		change(&mismatch)
		if err := publish(dir, mismatch); err != nil {
			t.Fatal(err)
		}
		if _, state := inspect(dir, m); state != "incompatible" {
			t.Fatalf("accepted stale manifest: %s", state)
		}
	}
	encoded, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{
		"{", `{"build":"../build-123"}`, string(make([]byte, 4097)),
		strings.Replace(string(encoded), "cliVersion", "CLIVersion", 1),
		strings.Replace(string(encoded), "{", `{"xcodeBuild":"",`, 1),
	} {
		put(t, filepath.Join(dir, "manifest.json"), data)
		if _, state := inspect(dir, m); state != "corrupt" {
			t.Fatal(state)
		}
	}
	if err := publish(dir, m); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(m.artifact(dir), 8<<20+1); err != nil {
		t.Fatal(err)
	}
	if _, state := inspect(dir, m); state != "corrupt" {
		t.Fatal("accepted oversized APK")
	}
}

func TestDriverRejectsLinks(t *testing.T) {
	dir, m := androidFixture(t)
	target := filepath.Join(dir, "other")
	if err := os.Rename(m.artifact(dir), target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, m.artifact(dir)); err != nil {
		t.Skip("symlinks unavailable")
	}
	if _, state := inspect(dir, m); state != "corrupt" {
		t.Fatal("accepted symlinked APK")
	}
	t.Setenv("NINELIVES_DRIVER_DIR", "relative")
	if r := Manage(t.Context(), "install", "android", m.CLI, false); r.OK() {
		t.Fatal("accepted relative directory")
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NINELIVES_DRIVER_DIR", link)
	if r := Manage(t.Context(), "install", "android", m.CLI, false); r.OK() {
		t.Fatal("accepted linked root")
	}
}

func TestDriverXcodeAndWholeProductIntegrity(t *testing.T) {
	dir := t.TempDir()
	m := manifest{Version: 1, Platform: "ios", Protocol: Protocol, Build: "build-9", Xcode: "27A"}
	products := m.artifact(dir)
	plan := filepath.Join(products, "NineLives_Test.xctestrun")
	put(t, plan, "plan")
	put(t, filepath.Join(products, "Debug-iphonesimulator/NineLives-Runner.app/PlugIns/NineLives.xctest/NineLives"), "agent")
	var err error
	if m.Digest, err = digestArtifact(products, "ios"); err != nil {
		t.Fatal(err)
	}
	if err := publish(dir, m); err != nil {
		t.Fatal(err)
	}
	if _, state := inspect(dir, m); state != "installed" {
		t.Fatal(state)
	}
	next := m
	next.Xcode = "27B"
	if _, state := inspect(dir, next); state != "incompatible" {
		t.Fatal("ignored Xcode change")
	}
	put(t, plan, "edit")
	if _, state := inspect(dir, m); state != "corrupt" {
		t.Fatal("ignored changed launch plan")
	}
}

func TestCancelledInstallPreservesPreviousBuild(t *testing.T) {
	dir, m := androidFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, failed := install(ctx, dir, m); failed == "" {
		t.Fatal("published canceled build")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatal("left build scratch")
	}
	if _, state := inspect(dir, m); state != "installed" {
		t.Fatal("lost previous installation")
	}
}
