package appenv

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const recipePath = "app-environment.json"

// checkout is a committed synthetic shop repository around the kit recipe.
func checkout(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	pinned := "FROM node:24@sha256:" + strings.Repeat("b", 64) + " AS runtime\nCOPY . /srv/app\n"
	for name, content := range map[string]string{
		recipePath:               string(readKit(t, "recipe.json", nil)),
		"app/Dockerfile":         pinned,
		"app/package-lock.json":  "{}\n",
		"app/server.js":          "// server\n",
		"app/fixtures/seed.json": "[]\n",
		"app/.gitignore":         ".env\nnode_modules/\n",
		"tests/signed-in.spec.ts": "import { signIn } from './sign-in';\n" +
			"signIn();\n",
		"tests/sign-in.ts":     "export function signIn() {}\n",
		"playwright.config.ts": "export default {};\n",
		"README.md":            "shop\n",
	} {
		write(t, dir, name, content)
	}
	git(t, dir, "init", "-q")
	git(t, dir, "config", "core.autocrlf", "false")
	commitAll(t, dir)
	return dir
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + os.DevNull}, args...)...)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v: %s", args[0], err, output)
	}
}

func commitAll(t *testing.T, dir string) {
	t.Helper()
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "fixture")
}

func options(dir string) CaptureOptions {
	return CaptureOptions{Workspace: dir, Recipe: recipePath, Engine: "0.12.1", Platform: "linux/arm64"}
}

func mustCapture(t *testing.T, opts CaptureOptions) (Recipe, Inputs) {
	t.Helper()
	recipe, inputs, err := Capture(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return recipe, inputs
}

func TestCaptureIsReproducibleAndComplete(t *testing.T) {
	dir := checkout(t)
	_, first := mustCapture(t, options(dir))
	_, second := mustCapture(t, options(filepath.Join(dir, "app")))
	if first.Digest() != second.Digest() || !reflect.DeepEqual(first, second) {
		t.Fatal("two captures of one checkout differ")
	}
	var files []string
	for _, file := range first.Files {
		files = append(files, string(file.Kind)+" "+file.Path)
	}
	want := []string{"dockerfile app/Dockerfile", "fixture app/fixtures/seed.json", "lockfile app/package-lock.json", "smoke playwright.config.ts", "smoke-input tests/sign-in.ts", "smoke tests/signed-in.spec.ts"}
	if !slices.Equal(files, want) {
		t.Fatalf("files=%v", files)
	}
	if len(first.Contexts) != 1 || first.Contexts[0].Files != 5 || len(first.Images) != 2 || len(first.Uncommitted) != 0 {
		t.Fatalf("contexts=%+v images=%d uncommitted=%v", first.Contexts, len(first.Images), first.Uncommitted)
	}
}

// Every change to an input either refuses the capture or appears in its
// identity, and in both cases ends an earlier approval.
func TestCaptureDetectsEveryInputChange(t *testing.T) {
	tests := []struct {
		name    string
		change  func(t *testing.T, dir string)
		code    string // without AllowUncommitted; empty when it is irrelevant
		changed string // named by the approval check with AllowUncommitted
	}{
		{"unrelated file", func(t *testing.T, dir string) { write(t, dir, "README.md", "other\n") }, "", ""},
		{"ignored file", func(t *testing.T, dir string) { write(t, dir, "app/.env", "A=1\n") }, "", ""},
		{"modified source", func(t *testing.T, dir string) { write(t, dir, "app/server.js", "// changed\n") }, "uncommitted-input", "context:app"},
		{"untracked source", func(t *testing.T, dir string) { write(t, dir, "app/extra.js", "\n") }, "uncommitted-input", "uncommitted:app/extra.js"},
		{"staged source", func(t *testing.T, dir string) {
			write(t, dir, "app/extra.js", "\n")
			git(t, dir, "add", "-A")
		}, "uncommitted-input", "context:app"},
		{"deleted source", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "app", "server.js")); err != nil {
				t.Fatal(err)
			}
		}, "uncommitted-input", "uncommitted:app/server.js"},
		{"change hidden from Git status", func(t *testing.T, dir string) {
			git(t, dir, "update-index", "--assume-unchanged", "app/server.js")
			write(t, dir, "app/server.js", "// hidden\n")
		}, "uncommitted-input", "context:app"},
		{"file hidden by a local exclude", func(t *testing.T, dir string) {
			write(t, dir, ".git/info/exclude", "extra.js\n")
			write(t, dir, "app/extra.js", "\n")
		}, "uncommitted-input", "uncommitted:app/extra.js"},
		{"lockfile", func(t *testing.T, dir string) { write(t, dir, "app/package-lock.json", "{ }\n") }, "uncommitted-input", "file:app/package-lock.json"},
		{"smoke import", func(t *testing.T, dir string) { write(t, dir, "tests/sign-in.ts", "export const signIn = () => {};\n") }, "uncommitted-input", "file:tests/sign-in.ts"},
		{"smoke configuration", func(t *testing.T, dir string) {
			write(t, dir, "playwright.config.ts", "export default { retries: 1 };\n")
		}, "uncommitted-input", "file:playwright.config.ts"},
		{"recipe formatting", func(t *testing.T, dir string) {
			write(t, dir, recipePath, string(readKit(t, "recipe.json", nil))+"\n")
		}, "uncommitted-input", "recipe"},
		{"new commit", func(t *testing.T, dir string) {
			write(t, dir, "README.md", "other\n")
			commitAll(t, dir)
		}, "", "commit"},
	}
	if runtime.GOOS != "windows" {
		tests = append(tests, struct {
			name    string
			change  func(t *testing.T, dir string)
			code    string
			changed string
		}{"executable bit", func(t *testing.T, dir string) {
			if err := os.Chmod(filepath.Join(dir, "app", "server.js"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, "uncommitted-input", "context:app"})
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := checkout(t)
			_, inputs := mustCapture(t, options(dir))
			approval, err := Approve(inputs, local, kitTime, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			test.change(t, dir)
			if _, _, err := Capture(context.Background(), options(dir)); code(err) != test.code {
				t.Fatalf("got %v, want %q", err, test.code)
			}
			opts := options(dir)
			opts.AllowUncommitted = true
			_, current := mustCapture(t, opts)
			if (len(current.Uncommitted) > 0) != (test.code != "") {
				t.Fatalf("uncommitted=%v", current.Uncommitted)
			}
			err = approval.Authorize(current, local, kitTime)
			if test.changed == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if code(err) != "approval-stale" || !strings.Contains(err.Error(), test.changed) {
				t.Fatalf("got %v, want a stale approval naming %s", err, test.changed)
			}
		})
	}
}

func TestCaptureRefusesUnsafeContexts(t *testing.T) {
	symlink := func(target, name string) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			if err := os.Symlink(target, filepath.Join(dir, filepath.FromSlash(name))); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
		}
	}
	for _, test := range []struct {
		name   string
		change func(t *testing.T, dir string)
		commit bool
		code   string
	}{
		{"committed environment file", func(t *testing.T, dir string) { write(t, dir, "app/config/.env.production", "A=1\n") }, true, "sensitive-path"},
		{"untracked private key", func(t *testing.T, dir string) { write(t, dir, "app/tls.key", "\n") }, false, "sensitive-path"},
		{"saved session", func(t *testing.T, dir string) { write(t, dir, "app/.auth/user.json", "{}\n") }, true, "sensitive-path"},
		{"committed symlink out of the repository", symlink("/etc/hosts", "app/hosts"), true, "link-or-submodule"},
		{"untracked symlink inside the context", symlink("server.js", "app/alias.js"), false, "link-or-submodule"},
		{"file replaced by a symlink", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "app", "server.js")); err != nil {
				t.Fatal(err)
			}
			symlink("../README.md", "app/server.js")(t, dir)
		}, false, "link-or-submodule"},
		{"directory replaced by a symlink", func(t *testing.T, dir string) {
			if err := os.Rename(filepath.Join(dir, "app", "fixtures"), filepath.Join(dir, "moved")); err != nil {
				t.Fatal(err)
			}
			symlink("../moved", "app/fixtures")(t, dir)
		}, false, "link-or-submodule"},
		{"embedded repository", func(t *testing.T, dir string) {
			write(t, dir, "app/vendor/lib/a.js", "\n")
			git(t, filepath.Join(dir, "app", "vendor", "lib"), "init", "-q")
			git(t, filepath.Join(dir, "app", "vendor", "lib"), "add", "-A")
			git(t, filepath.Join(dir, "app", "vendor", "lib"), "commit", "-q", "-m", "nested")
		}, false, "invalid-path"},
		{"unpinned base image", func(t *testing.T, dir string) { write(t, dir, "app/Dockerfile", "FROM node:24 AS runtime\n") }, true, "image-not-pinned"},
		{"missing fixture", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "app", "fixtures", "seed.json")); err != nil {
				t.Fatal(err)
			}
		}, true, "input-unavailable"},
		{"invalid recipe", func(t *testing.T, dir string) { write(t, dir, recipePath, `{"version":2}`) }, true, "unsupported-version"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := checkout(t)
			test.change(t, dir)
			if test.commit {
				commitAll(t, dir)
			}
			opts := options(dir)
			opts.AllowUncommitted = true // never excuses these
			if _, _, err := Capture(context.Background(), opts); code(err) != test.code {
				t.Fatalf("got %v, want %q", err, test.code)
			}
		})
	}
}

func TestCaptureRunsNoRepositoryCode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts")
	}
	dir := checkout(t)
	marker := filepath.Join(t.TempDir(), "ran")
	script := filepath.Join(t.TempDir(), "hook.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch '"+marker+"'\ncat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "config", "core.fsmonitor", script)
	git(t, dir, "config", "filter.run.clean", script)
	git(t, dir, "config", "filter.run.smudge", script)
	write(t, dir, ".git/info/attributes", "* filter=run\n")
	// The fixture's own Git calls may have run the hook.
	_ = os.Remove(marker)
	write(t, dir, "app/server.js", "// changed\n")
	opts := options(dir)
	opts.AllowUncommitted = true
	mustCapture(t, opts)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("capture ran a repository-configured command: %v", err)
	}
}

func TestCaptureRefusesInvalidRequests(t *testing.T) {
	dir := checkout(t)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, test := range []struct {
		name string
		ctx  context.Context
		edit func(*CaptureOptions)
		code string
	}{
		{"canceled", canceled, func(*CaptureOptions) {}, "source-unavailable"},
		{"not a checkout", context.Background(), func(o *CaptureOptions) { o.Workspace = t.TempDir() }, "source-unavailable"},
		{"recipe outside", context.Background(), func(o *CaptureOptions) { o.Recipe = "../recipe.json" }, "invalid-path"},
		{"missing recipe", context.Background(), func(o *CaptureOptions) { o.Recipe = "none.json" }, "input-unavailable"},
		{"no engine version", context.Background(), func(o *CaptureOptions) { o.Engine = "" }, "invalid-engine"},
		{"platform the recipe does not list", context.Background(), func(o *CaptureOptions) { o.Platform = "linux/s390x" }, "invalid-platform"},
	} {
		t.Run(test.name, func(t *testing.T) {
			opts := options(dir)
			test.edit(&opts)
			if _, _, err := Capture(test.ctx, opts); code(err) != test.code {
				t.Fatalf("got %v, want %q", err, test.code)
			}
		})
	}
}

// The published line format is enough to reproduce a context digest.
func TestContextDigestFormat(t *testing.T) {
	dir := checkout(t)
	_, inputs := mustCapture(t, options(dir))
	lines := "9l.app-environment-context/1\n"
	for _, name := range []string{".gitignore", "Dockerfile", "fixtures/seed.json", "package-lock.json", "server.js"} {
		raw, err := os.ReadFile(filepath.Join(dir, "app", filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		lines += "100644 " + strconv.Itoa(len(raw)) + " " + sha256Of(raw) + " app/" + name + "\n"
	}
	if got := sha256Of([]byte(lines)); got != inputs.Contexts[0].SHA256 {
		t.Fatalf("context digest %s, want %s", inputs.Contexts[0].SHA256, got)
	}
}

func TestWriteContextSendsExactlyTheApprovedFiles(t *testing.T) {
	dir := checkout(t)
	write(t, dir, "app/.env", "SECRET=canary\n") // ignored by a committed rule
	write(t, dir, "app/node_modules/x.js", "canary\n")
	_, inputs := mustCapture(t, options(dir))
	var archive bytes.Buffer
	if err := WriteContext(context.Background(), dir, inputs, "app", &archive); err != nil {
		t.Fatal(err)
	}
	var names []string
	reader := tar.NewReader(bytes.NewReader(archive.Bytes()))
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil || header.Typeflag != tar.TypeReg {
			t.Fatal(header, err)
		}
		raw, err := io.ReadAll(reader)
		want, wantErr := os.ReadFile(filepath.Join(dir, "app", filepath.FromSlash(header.Name)))
		if err != nil || wantErr != nil || !bytes.Equal(raw, want) {
			t.Fatalf("%s differs", header.Name)
		}
		names = append(names, header.Name)
	}
	if want := []string{".gitignore", "Dockerfile", "fixtures/seed.json", "package-lock.json", "server.js"}; !slices.Equal(names, want) {
		t.Fatalf("archive holds %v", names)
	}
	refused := func(service, want string) {
		t.Helper()
		if err := WriteContext(context.Background(), dir, inputs, service, io.Discard); err == nil || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	refused("db", "unknown-reference at service")
	write(t, dir, "app/server.js", "// changed\n")
	refused("app", "approval-stale at context:app")
	commitAll(t, dir)
	refused("app", "approval-stale at commit")
}
