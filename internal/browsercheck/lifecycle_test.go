//go:build darwin || linux || windows

package browsercheck

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// chromiumProject returns the repository, whose Playwright the helper loads,
// or skips when it or Chromium is missing. With NINELIVES_REQUIRE_BROWSER=1,
// as in the CI jobs that qualify a platform, a missing one fails instead.
func chromiumProject(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	probe := exec.Command("node", "-e", "require('playwright').chromium.launch().then(b => b.close(), () => process.exit(1))")
	probe.Dir = root
	if probe.Run() != nil {
		const missing = "Chromium cannot launch; run npm ci and npm exec playwright install chromium"
		if os.Getenv("NINELIVES_REQUIRE_BROWSER") == "1" {
			t.Fatal("NINELIVES_REQUIRE_BROWSER=1 but " + missing)
		}
		t.Skip(missing)
	}
	return root
}

// A check stopped while its page is still loading, and one that finished,
// leaves no helper process, no browser process and no temporary file.
func TestBrowserCheckLeavesNoProcessOrTemporaryFile(t *testing.T) {
	root := chromiumProject(t)
	for _, tc := range []struct {
		name, tool string
		args       map[string]any
		timeout    time.Duration
		want       error
	}{
		{"canceled", "scan_url", map[string]any{"checks": []string{"console"}}, 2 * time.Minute, context.Canceled},
		// Long enough for a cold browser to request the page, and shorter than
		// the helper's own 30 s navigation limit after that request.
		{"timeout", "inspect_page", map[string]any{}, 25 * time.Second, ErrTimeout},
		{"canceled fault scenario", "fault_scenario", map[string]any{
			"fault": map[string]any{"kind": "abort", "method": "GET", "path": "/api"}, "steps": []any{},
			"expect": []any{map[string]any{"target": map[string]any{"role": "heading"}, "state": "visible"}}, "timeoutMs": 1000,
		}, 2 * time.Minute, context.Canceled},
		{"completed", "scan_url", map[string]any{"checks": []string{"console"}}, 2 * time.Minute, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			temp := t.TempDir()
			for _, name := range []string{"TMPDIR", "TEMP", "TMP"} {
				t.Setenv(name, temp)
			}
			loading, release := make(chan struct{}), make(chan struct{})
			var once, releaseOnce sync.Once
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/" {
					http.NotFound(w, r)
					return
				}
				once.Do(func() { close(loading) })
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = w.Write([]byte(`<!doctype html><html lang="en"><head><title>Loaded</title></head><body><h1>Loaded</h1></body></html>`))
			}))
			defer server.Close()
			finish := func() { releaseOnce.Do(func() { close(release) }) }
			defer finish()
			tc.args["url"], tc.args["allowPrivateNetwork"] = server.URL+"/", true

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := Run(ctx, Request{Tool: tc.tool, Args: tc.args}, Options{Root: root, Timeout: tc.timeout})
				done <- err
			}()
			select {
			case <-loading:
			case err := <-done:
				t.Fatalf("the check ended before Chromium requested the page: %v", err)
			}
			owned := ownedProcesses(t, temp)
			// The same observation must see the running check, or finding nothing
			// after it would prove nothing.
			var helper, browser, marked bool
			for _, process := range owned {
				helper = helper || (process.direct && !process.chromium() && process.alive(t))
				browser = browser || (!process.direct && process.chromium() && process.alive(t))
				marked = marked || (process.marked && process.chromium())
			}
			if !helper || !browser || marked != marksProcesses {
				t.Fatalf("mid-load snapshot: helper %v, browser %v, browser found by marker %v, among %v", helper, browser, marked, owned)
			}
			switch tc.want {
			case context.Canceled:
				cancel()
			case nil:
				finish()
			}
			select {
			case err := <-done:
				if !errors.Is(err, tc.want) {
					t.Fatalf("err = %v, want %v", err, tc.want)
				}
			case <-time.After(time.Minute):
				t.Fatal("the check did not stop")
			}
			// Both lists share one interval for exits that are not signaled yet.
			deadline := time.Now().Add(exitSignalBound)
			left, err := survivors(owned, deadline, time.Now)
			if err != nil {
				t.Error(err)
			}
			for _, process := range left {
				t.Errorf("%v outlived the check", process)
			}
			listed := ownedProcesses(t, temp)
			if exitSignalBound > 0 {
				if listed, err = survivors(listed, deadline, time.Now); err != nil {
					t.Error(err)
				}
			}
			for _, process := range listed {
				t.Errorf("%v still runs after the check", process)
			}
			for _, name := range remaining(t, temp) {
				t.Errorf("temporary %s outlived the check", name)
			}
		})
	}
}

// remaining lists what a check left in temp, apart from the empty directory
// that holds leased scratch on macOS and Linux.
func remaining(t *testing.T, temp string) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(temp, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(temp, path)
		if err != nil || relative == "." || (entry.IsDir() && strings.HasPrefix(relative, "9l-gc-") && filepath.Dir(relative) == ".") {
			return err
		}
		names = append(names, relative)
		if entry.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return names
}
