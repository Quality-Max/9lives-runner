package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

const nodeInstallStep = "Install Node 24 LTS, then restart your terminal and MCP host."

// cleanProfile is a project with installed packages under an empty home
// directory. Installed browsers stay where they are and are named by
// PLAYWRIGHT_BROWSERS_PATH, since their default location follows the home.
func cleanProfile(t *testing.T) (root, home string) {
	t.Helper()
	root = browserProject(t)
	writeTestFile(t, filepath.Join(root, "package.json"), `{"private":true,"devDependencies":{"@playwright/test":"1.66.0"}}`)
	locate := exec.Command("node", "-p", "require('playwright').chromium.executablePath()")
	locate.Dir = root
	raw, err := locate.Output()
	if err != nil {
		t.Fatal("cannot locate the installed Chromium")
	}
	browsers := strings.TrimSpace(string(raw))
	for !strings.HasPrefix(filepath.Base(browsers), "chromium-") {
		if filepath.Dir(browsers) == browsers {
			t.Fatal("cannot locate the browser directory")
		}
		browsers = filepath.Dir(browsers)
	}
	home = t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "XDG_CACHE_HOME"} {
		t.Setenv(name, home)
	}
	t.Setenv("PLAYWRIGHT_BROWSERS_PATH", filepath.Dir(browsers))
	t.Chdir(root)
	return root, home
}

// fileNames lists the files below dir, without following the node_modules link.
func fileNames(t *testing.T, dir string) []string {
	t.Helper()
	names := []string{}
	if err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			names = append(names, entry.Name())
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return names
}

func TestCleanProfileReachesAFirstScan(t *testing.T) {
	root, home := cleanProfile(t)
	before := strings.Join(fileNames(t, root), ",")
	var out, errOut bytes.Buffer
	if code := run([]string{"doctor"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "9l scan http://localhost:<port> --allow-private-network") {
		t.Fatalf("doctor exit %d: %s %s", code, out.String(), errOut.String())
	}
	out.Reset()
	if code := run([]string{"scan", browserServer(t), "--allow-private-network", "--checks", "console", "--format", "json"}, &out, &errOut); code != exitPassed || !strings.Contains(out.String(), "checkout calculation failed") {
		t.Fatalf("first scan exit %d: %s", code, errOut.String())
	}
	if after := strings.Join(fileNames(t, root), ","); after != before {
		t.Fatalf("the project changed from %s to %s", before, after)
	}
	// Chromium may keep its own state in the profile; 9l settings, npm
	// caches and browser downloads must not appear anywhere in it.
	if err := filepath.WalkDir(home, func(path string, entry fs.DirEntry, err error) error {
		switch entry.Name() {
		case ".9l", ".9lives", ".npm", "npm-cache", "ms-playwright":
			t.Errorf("the first scan created %s in the home directory", entry.Name())
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestMissingBrowserIsNeverDownloaded(t *testing.T) {
	root, _ := cleanProfile(t)
	empty := t.TempDir()
	t.Setenv("PLAYWRIGHT_BROWSERS_PATH", empty)
	writeTestFile(t, filepath.Join(root, "browser.spec.ts"), missingBrowserSpec)
	page := browserServer(t)
	for _, args := range [][]string{{"doctor"}, {"scan", page, "--allow-private-network"}, {"inspect", page, "--allow-private-network"}, {"run", "browser.spec.ts"}} {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code == 0 || !strings.Contains(out.String()+errOut.String(), "install chromium") {
			t.Fatalf("%s exit %d: %s %s", args[0], code, out.String(), errOut.String())
		}
		if args[0] == "doctor" && !strings.Contains(out.String(), "then run 9l doctor again") {
			t.Fatalf("an unready doctor report does not end with its next step: %s", out.String())
		}
	}
	if left := fileNames(t, empty); len(left) != 0 {
		t.Fatalf("a check downloaded %v", left)
	}
}

// One table for the CLI and MCP: both must fail with the same next step, and
// neither may echo the query of the URL it was given.
func TestFirstRunFailuresShareTheirNextStep(t *testing.T) {
	root, _ := cleanProfile(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/unauthorized":
			w.Header().Set("WWW-Authenticate", `Basic realm="fixture"`)
			w.WriteHeader(http.StatusUnauthorized)
		case "/forbidden":
			w.WriteHeader(http.StatusForbidden)
		case "/elsewhere":
			http.Redirect(w, r, "http://127.0.0.1:9/", http.StatusFound)
		case "/member":
			if cookie, err := r.Cookie("session"); err != nil || cookie.Value != "granted" {
				w.WriteHeader(http.StatusForbidden)
			}
		}
		_, _ = w.Write([]byte("<!doctype html><title>Fixture</title><h1>Fixture</h1>"))
	}))
	t.Cleanup(server.Close)
	untrusted := httptest.NewUnstartedServer(http.NotFoundHandler())
	untrusted.Config.ErrorLog = log.New(io.Discard, "", 0) // the refused handshake is expected
	untrusted.StartTLS()
	t.Cleanup(untrusted.Close)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	state := func(value string) string {
		return `{"cookies":[{"name":"session","value":"` + value + `","domain":"127.0.0.1","path":"/","expires":-1,"httpOnly":true,"secure":false,"sameSite":"Lax"}],"origins":[]}`
	}
	writeTestFile(t, filepath.Join(root, "expired.json"), state("fixture-state-canary"))
	writeTestFile(t, filepath.Join(root, "valid.json"), state("granted"))
	writeTestFile(t, filepath.Join(root, "malformed.json"), "{fixture-state-canary")
	const query = "?token=fixture-query-canary"
	h := startMCP(t, root)
	for i, tc := range []struct {
		name, url, state string
		consent          bool
		want             []string
	}{
		{"no loopback consent", server.URL + "/", "", false, []string{"not permitted by the local safety policy", "allow_private_network: true (CLI: --allow-private-network)"}},
		{"private address", "http://10.0.0.1/", "", false, []string{"not permitted by the local safety policy", "use http://localhost:<port> with --allow-private-network (MCP: allow_private_network:true)"}},
		{"unresolved name", "http://fixture.invalid/", "", false, []string{"The host did not resolve, or it is a private or reserved address", "http://localhost:<port>"}},
		{"nothing listening", closed.URL + "/", "", true, []string{"Target could not be reached", "Start the application"}},
		{"redirect to another origin", server.URL + "/elsewhere", "", true, []string{"Target could not be reached", "another local origin or port, is also refused"}},
		{"untrusted certificate", untrusted.URL + "/", "", true, []string{"Target could not be reached", "TLS certificate is not trusted"}},
		{"https to an http port", strings.Replace(server.URL, "http:", "https:", 1) + "/", "", true, []string{"Target could not be reached", "serves http:// rather than https://"}},
		{"401", server.URL + "/unauthorized", "", true, []string{"denied access (HTTP 401)", "open --save-storage=", "--storage-state <file> --acknowledge-private-content (MCP: storage_state_path and acknowledge_private_content:true)"}},
		{"403", server.URL + "/forbidden", "", true, []string{"denied access (HTTP 403)", "--storage-state <file>"}},
		{"expired state", server.URL + "/member", "expired.json", true, []string{"denied access (HTTP 403)", "may have expired", "open --save-storage="}},
		{"malformed state", server.URL + "/member", "malformed.json", true, []string{"valid Playwright storage-state JSON", "open --save-storage="}},
	} {
		args := []string{"inspect", tc.url + query}
		arguments := map[string]any{"url": tc.url + query}
		if tc.consent {
			args = append(args, "--allow-private-network")
			arguments["allow_private_network"] = true
		}
		if tc.state != "" {
			args = append(args, "--storage-state", tc.state, "--acknowledge-private-content")
			arguments["storage_state_path"], arguments["acknowledge_private_content"] = tc.state, true
		}
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != exitIncomplete || out.Len() != 0 {
			t.Fatalf("%s: exit %d, stdout %q, stderr %q", tc.name, code, out.String(), errOut.String())
		}
		payload, isError := h.toolCall(t, i+1, "inspect_page", arguments)
		message, _ := payload["error"].(string)
		if !isError || strings.TrimSpace(errOut.String()) != "9l: "+message {
			t.Fatalf("%s: MCP said %q, the CLI %q", tc.name, message, errOut.String())
		}
		for _, want := range tc.want {
			if !strings.Contains(message, want) {
				t.Fatalf("%s: %q lacks %q", tc.name, message, want)
			}
		}
		if strings.Contains(message, "canary") {
			t.Fatalf("%s: the error disclosed its input: %q", tc.name, message)
		}
	}
	// A denied page is not a clean page: no grade, and no pass for a gate.
	var out, errOut bytes.Buffer
	deniedReport := func(status int) bool {
		var report scanDocument
		return json.Unmarshal(out.Bytes(), &report) == nil && report.Verdict == scanIncomplete &&
			report.Score == nil && report.Findings == nil && !report.Coverage.Complete &&
			len(report.VerdictReasons) == 1 && report.VerdictReasons[0] == fmt.Sprintf("the target denied access (HTTP %d)", status)
	}
	if code := run([]string{"scan", server.URL + "/forbidden", "--allow-private-network", "--checks", "seo", "--format", "json"}, &out, &errOut); code != exitIncomplete || !deniedReport(http.StatusForbidden) {
		t.Fatalf("scan of a denied page: exit %d %s", code, out.String())
	}
	// Nor is a page that was permitted once and denied on the load the scan
	// reports on.
	for i, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		var visits atomic.Int32
		later := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			if r.URL.Path == "/" && visits.Add(1)%2 == 0 {
				w.WriteHeader(status)
			}
			_, _ = w.Write([]byte("<!doctype html><title>Fixture</title><h1>Fixture</h1>"))
		}))
		t.Cleanup(later.Close)
		out.Reset()
		errOut.Reset()
		want := fmt.Sprintf("denied access (HTTP %d)", status)
		if code := run([]string{"scan", later.URL + "/", "--allow-private-network", "--checks", "console", "--format", "json"}, &out, &errOut); code != exitIncomplete || !deniedReport(status) || !strings.Contains(errOut.String(), want) {
			t.Fatalf("scan denied on reload: exit %d %s %s", code, out.String(), errOut.String())
		}
		payload, isError := h.toolCall(t, 100+i, "scan_url", map[string]any{"url": later.URL + "/", "allow_private_network": true, "checks": []string{"console"}})
		// The CLI adds its own verdict after the shared diagnostic.
		diagnostic, verdict, _ := strings.Cut(errOut.String(), "\n9l: scan ")
		if message, _ := payload["error"].(string); !isError || "9l: "+message != diagnostic || !strings.HasPrefix(verdict, scanIncomplete) || visits.Load() != 4 {
			t.Fatalf("scan_url denied on reload after %d loads: want the same access advice and an incomplete CLI verdict", visits.Load())
		}
	}
	out.Reset()
	if code := run([]string{"inspect", server.URL + "/member", "--allow-private-network", "--storage-state", "valid.json", "--acknowledge-private-content"}, &out, &errOut); code != exitPassed {
		t.Fatalf("inspect with a valid state: exit %d %s", code, errOut.String())
	}
}

// Playwright ends the process on a Node it does not support, which used to
// leave doctor without any report and run with a JSON parse error.
func TestAbsentOrOldNodeNamesTheInstallStep(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the old Node is a shell script")
	}
	root, _ := cleanProfile(t)
	writeTestFile(t, filepath.Join(root, "browser.spec.ts"), missingBrowserSpec)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	old := t.TempDir()
	writeTestFile(t, filepath.Join(old, "old.cjs"), `Object.defineProperty(process.versions, 'node', {value: '18.20.4'}); Object.defineProperty(process, 'version', {value: 'v18.20.4'});`)
	if err := os.WriteFile(filepath.Join(old, "node"), []byte("#!/bin/sh\nexec '"+node+"' --require '"+filepath.Join(old, "old.cjs")+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Enough for the launcher, the shim's shell and the runner's process
	// tracking, without any real node.
	bare := t.TempDir()
	for _, tool := range []string{"sh", "env", "ps"} {
		found, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(found, filepath.Join(bare, tool)); err != nil {
			t.Fatal(err)
		}
	}
	page := browserServer(t)
	h := startMCP(t, root)
	for i, tc := range []struct{ name, path, want string }{
		{"absent", bare, "Node is missing from PATH"},
		{"old", old + string(os.PathListSeparator) + bare, "Node 18.20.4"},
	} {
		t.Setenv("PATH", tc.path)
		for _, args := range [][]string{{"doctor"}, {"inspect", page, "--allow-private-network"}, {"run", "browser.spec.ts"}, {"run", "browser.spec.ts", "--sdk"}} {
			if len(args) == 3 && args[2] == "--sdk" {
				if _, err := os.Stat(filepath.Join(root, "node_modules", "@9l", "playwright", "dist", "reporter.js")); err != nil {
					continue
				}
			}
			var out, errOut bytes.Buffer
			code := run(args, &out, &errOut)
			text := out.String() + errOut.String()
			if code == 0 || !strings.Contains(text, tc.want) || !strings.Contains(text, nodeInstallStep) {
				t.Fatalf("%s Node, %v: exit %d %s", tc.name, args, code, text)
			}
			if args[0] == "doctor" && tc.name == "old" && !strings.Contains(text, "Browser files were not checked") {
				t.Fatalf("doctor gave no full report on an old Node: %s", text)
			}
		}
		for j, call := range []struct {
			tool, field string
			args        map[string]any
		}{
			{"scan_url", "error", map[string]any{"url": page, "allow_private_network": true}},
			{"run_test", "reason", map[string]any{"spec": "browser.spec.ts"}},
		} {
			payload, _ := h.toolCall(t, 10*i+j+1, call.tool, call.args)
			message, _ := payload[call.field].(string)
			if !strings.Contains(message, tc.want) || !strings.Contains(message, nodeInstallStep) || payload["status"] == "passed" {
				raw, _ := json.Marshal(payload)
				t.Fatalf("%s Node, %s: %s", tc.name, call.tool, raw)
			}
		}
	}
}
