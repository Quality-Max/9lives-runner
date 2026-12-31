package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/assessment"
	"github.com/Quality-Max/9lives-runner/internal/healing/tier2"
	"github.com/Quality-Max/9lives-runner/internal/meter"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

type mcpHarness struct {
	in    *io.PipeWriter
	lines chan map[string]any
	done  chan struct{}
}

// startMCP serves from root, which is also the working directory.
func startMCP(t *testing.T, root string, configure ...func(*mcpServer)) *mcpHarness {
	t.Helper()
	t.Chdir(root)
	root, err := workingRoot()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	h := &mcpHarness{in: inW, lines: make(chan map[string]any, 16), done: make(chan struct{})}
	server := &mcpServer{root: root, runTimeout: time.Minute, receiptDir: ".9lives/receipts", healReceipt: ".9lives/healing-receipts",
		out: outW, log: io.Discard, calls: map[string]context.CancelFunc{}, healSlot: make(chan struct{}, 1)}
	for _, apply := range configure {
		apply(server)
	}
	go func() {
		server.serve(context.Background(), inR)
		outW.Close()
		close(h.done)
	}()
	go func() {
		scanner := bufio.NewScanner(outR)
		scanner.Buffer(make([]byte, 1<<20), 1<<20)
		for scanner.Scan() {
			var message map[string]any
			if err := json.Unmarshal(scanner.Bytes(), &message); err != nil {
				message = map[string]any{"invalid": scanner.Text()}
			}
			h.lines <- message
		}
		close(h.lines)
	}()
	t.Cleanup(func() { inW.Close(); <-h.done })
	return h
}

func (h *mcpHarness) send(t *testing.T, line string) {
	t.Helper()
	if _, err := io.WriteString(h.in, line+"\n"); err != nil {
		t.Fatal(err)
	}
}

func (h *mcpHarness) next(t *testing.T) map[string]any {
	t.Helper()
	select {
	case message, ok := <-h.lines:
		if !ok {
			t.Fatal("server closed stdout")
		}
		return message
	case <-time.After(60 * time.Second):
		t.Fatal("no response")
	}
	return nil
}

// toolCall returns a tool result's decoded payload and isError.
func (h *mcpHarness) toolCall(t *testing.T, id int, name string, arguments any) (map[string]any, bool) {
	t.Helper()
	params, _ := json.Marshal(map[string]any{"name": name, "arguments": arguments})
	h.send(t, `{"jsonrpc":"2.0","id":`+jsonInt(id)+`,"method":"tools/call","params":`+string(params)+`}`)
	response := h.next(t)
	result, _ := response["result"].(map[string]any)
	if result == nil || response["id"] != float64(id) {
		t.Fatalf("tool response %v", response)
	}
	content := result["content"].([]any)[0].(map[string]any)
	var payload map[string]any
	if err := json.Unmarshal([]byte(content["text"].(string)), &payload); err != nil {
		t.Fatalf("tool text is not JSON: %v", content)
	}
	return payload, result["isError"].(bool)
}

func jsonInt(n int) string { data, _ := json.Marshal(n); return string(data) }

func errorCode(message map[string]any) float64 {
	if failure, ok := message["error"].(map[string]any); ok {
		return failure["code"].(float64)
	}
	return 0
}

func TestMCPProtocolFraming(t *testing.T) {
	h := startMCP(t, t.TempDir())
	h.send(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	init := h.next(t)["result"].(map[string]any)
	if init["protocolVersion"] != "2025-03-26" || init["serverInfo"].(map[string]any)["name"] != "9lives" {
		t.Fatalf("initialize %v", init)
	}
	h.send(t, `{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`)
	if got := h.next(t)["result"].(map[string]any)["protocolVersion"]; got != mcpLatestProtocol {
		t.Fatalf("unsupported version answered with %v", got)
	}
	// Notifications and blank lines get no response; the next response is ping's.
	h.send(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	h.send(t, ``)
	h.send(t, `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"run_test","arguments":{"spec":"x"}}}`)
	h.send(t, `{"jsonrpc":"2.0","id":"p","method":"ping"}`)
	if ping := h.next(t); ping["id"] != "p" || ping["result"] == nil {
		t.Fatalf("ping %v", ping)
	}
	h.send(t, `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`)
	var names []string
	for _, tool := range h.next(t)["result"].(map[string]any)["tools"].([]any) {
		entry := tool.(map[string]any)
		names = append(names, entry["name"].(string))
		if entry["name"] == "run_test" {
			properties := entry["inputSchema"].(map[string]any)["properties"].(map[string]any)
			if properties["target"] == nil || properties["config"] == nil {
				t.Fatal("missing target/config in run_test schema")
			}
		}
	}
	if strings.Join(names, ",") != "prove_wrong_target,run_test,heal_test,assess_test,confirm_finding,scan_url,inspect_page,inspect_screen,generate_playwright_repro,list_failures,get_failure" {
		t.Fatalf("tools %v", names)
	}
	for line, code := range map[string]float64{
		`{"jsonrpc":"2.0","id":4,"method":"prompts/list"}`:                      -32601,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"rm"}}`: -32602,
		`not json`: -32700,
		`[{"jsonrpc":"2.0","id":6,"method":"ping"}]`:                                          -32600,
		`{"jsonrpc":"2.0","id":7,"method":` + `"` + strings.Repeat("x", mcpMaxMessage) + `"}`: -32700,
	} {
		h.send(t, line)
		if got := errorCode(h.next(t)); got != code {
			t.Fatalf("%.40s: code %v, want %v", line, got, code)
		}
	}
	// Each tool takes only its own arguments, including ones another tool takes.
	for i, call := range []struct {
		name      string
		arguments map[string]any
	}{
		{"run_test", map[string]any{"spec": "a.spec.ts", "unknown": true}},
		{"run_test", map[string]any{"spec": "a.spec.ts", "apply": true}},
		{"assess_test", map[string]any{"spec": "a.spec.ts"}},
		{"heal_test", map[string]any{"spec": "a.spec.ts", "path": "a.spec.ts"}},
		{"confirm_finding", map[string]any{"spec": "a.spec.ts", "unfixed": "HEAD", "apply": true}},
		{"prove_wrong_target", map[string]any{"profile": "weak", "action": "open-editor", "alternative": "record-b", "spec": "a.spec.ts"}},
	} {
		if payload, isError := h.toolCall(t, 8+i, call.name, call.arguments); !isError || !strings.Contains(payload["error"].(string), "invalid arguments") {
			t.Fatalf("%s accepted %v: %v", call.name, call.arguments, payload)
		}
	}
}

func TestMCPToolPathsStayInsideTheWorkingDirectory(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside.spec.ts")
	if err := os.WriteFile(outside, []byte("test('x', () => {});\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "tests", "link.spec.ts")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	if err := os.WriteFile(filepath.Join(root, "large.spec.ts"), make([]byte, tier2.MaxSourceBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	h := startMCP(t, root)
	for i, call := range []struct {
		name, key, path, want string
	}{
		{"run_test", "spec", outside, "outside the server's working directory"},
		{"heal_test", "spec", "tests/link.spec.ts", "outside the server's working directory"},
		{"assess_test", "path", "../", "outside the server's working directory"},
		{"run_test", "spec", "tests", "not a regular file"},
		{"run_test", "spec", "missing.spec.ts", "path not found"},
		{"heal_test", "spec", "", "a path is required"},
		{"heal_test", "spec", "large.spec.ts", "exceeds the 1 MiB healing input limit"},
	} {
		payload, isError := h.toolCall(t, i+1, call.name, map[string]any{call.key: call.path})
		if !isError || !strings.Contains(payload["error"].(string), call.want) {
			t.Fatalf("%s %q: %v", call.name, call.path, payload)
		}
	}
}

func TestMCPContainedFollowsDirectoryLinks(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(root, "real", "a.spec.ts"), filepath.Join(outside, "a.spec.ts")} {
		writeTestFile(t, path, "test('x', () => {});\n")
	}
	linkDirectory(t, outside, filepath.Join(root, "out"))
	linkDirectory(t, filepath.Join(root, "real"), filepath.Join(root, "in"))
	alias := filepath.Join(t.TempDir(), "alias")
	linkDirectory(t, root, alias)
	t.Chdir(alias)
	resolved, err := workingRoot()
	if err != nil {
		t.Fatal(err)
	}
	restricted, unrestricted := &mcpServer{root: resolved, workspace: resolved}, &mcpServer{workspace: resolved}
	inside := filepath.Join(resolved, "real", "a.spec.ts")
	for _, raw := range []string{"real/a.spec.ts", "in/a.spec.ts", filepath.Join(root, "in", "a.spec.ts"), filepath.Join(alias, "real", "a.spec.ts")} {
		for _, server := range []*mcpServer{restricted, unrestricted} {
			if path, err := server.contained(raw, false); err != nil || path != inside {
				t.Errorf("%q (root %q): %q, %v", raw, server.root, path, err)
			}
		}
	}
	refused := []string{"out/a.spec.ts", filepath.Join(outside, "a.spec.ts")}
	for _, raw := range refused {
		if path, err := unrestricted.contained(raw, false); err != nil || filepath.Base(path) != "a.spec.ts" || path == inside {
			t.Errorf("unrestricted %q: %q, %v", raw, path, err)
		}
	}
	if runtime.GOOS == "windows" {
		refused = append(refused, `\\server.invalid\share\a.spec.ts`, `//server.invalid/share/a.spec.ts`)
	}
	for _, raw := range refused {
		if path, err := restricted.contained(raw, false); err == nil || !strings.Contains(err.Error(), "outside the server's working directory") {
			t.Errorf("restricted %q: %q, %v", raw, path, err)
		}
	}
	// A relative path is taken from the current directory, not the root.
	t.Chdir(filepath.Join(resolved, "real"))
	if path, err := restricted.contained("a.spec.ts", false); err != nil || path != inside {
		t.Errorf("relative to the current directory: %q, %v", path, err)
	}
}

func TestMCPAssessTestReturnsTheReport(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("requires Node")
	}
	root := t.TempDir()
	spec := "import {test, expect} from '@playwright/test';\ntest('t', async ({page}) => { await page.waitForTimeout(100); expect(1).toBe(1); });\n"
	if err := os.WriteFile(filepath.Join(root, "a.spec.ts"), []byte(spec), 0o600); err != nil {
		t.Fatal(err)
	}
	h := startMCP(t, root)
	payload, isError := h.toolCall(t, 1, "assess_test", map[string]any{"path": "a.spec.ts"})
	report, _ := payload["report"].(map[string]any)
	if isError || report == nil || report["policy"] != assessment.Policy || !strings.Contains(mustJSON(t, report), `"fixed-wait"`) {
		t.Fatalf("assess_test %v", payload)
	}
	// Screens are read inside the root only, and checked like the CLI's.
	target := "import {createTargetTest} from '@9l/playwright';\nconst test = createTargetTest({});\ntest('t', async ({app}) => { await app.getByTestId('booking_join').tap(); });\n"
	if os.WriteFile(filepath.Join(root, "b.spec.ts"), []byte(target), 0o600) != nil ||
		os.WriteFile(filepath.Join(root, "home.json"), []byte(`{"platform":"ios","apps":[],"controls":[],"testIds":{"booking_join":2}}`), 0o600) != nil {
		t.Fatal("fixture")
	}
	payload, isError = h.toolCall(t, 2, "assess_test", map[string]any{"path": "b.spec.ts", "screens": []string{"home.json"}})
	report, _ = payload["report"].(map[string]any)
	if isError || report == nil || !strings.Contains(mustJSON(t, report), `"repeated-test-id"`) || !strings.Contains(mustJSON(t, report["screens"]), `"platform":"ios"`) {
		t.Fatalf("assess_test with screens %v", payload)
	}
	outside := filepath.Join(t.TempDir(), "x.json")
	if os.WriteFile(outside, []byte(`{}`), 0o600) != nil {
		t.Fatal("fixture")
	}
	payload, isError = h.toolCall(t, 3, "assess_test", map[string]any{"path": "b.spec.ts", "screens": []string{outside}})
	if !isError || !strings.Contains(payload["error"].(string), "outside") {
		t.Fatalf("outside screen accepted %v", payload)
	}
}

func TestMCPAssessRelativeImportsStayWithinRoot(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("requires Node")
	}
	parent := t.TempDir()
	root := filepath.Join(parent, "project")
	write := func(name, source string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	helper := "import {expect} from '@playwright/test';\nexport async function check(page) { await expect(page.getByTestId('receipt')).toBeVisible(); }"
	write(filepath.Join(root, "helper.ts"), helper)
	write(filepath.Join(parent, "outside", "helper.ts"), helper)
	write(filepath.Join(parent, "outside", "native.ts"), "import {createTargetTest} from '@9l/playwright'; export const test = createTargetTest({});")
	write(filepath.Join(root, "tests", "native.spec.ts"), "import {test} from '../../outside/native'; test('native', async ({app}) => { await app.getByTestId('receipt').tap(); });")
	type importCase struct {
		name, specifier string
		count           int
	}
	cases := []importCase{
		{"inside", "../helper", 1},
		{"outside", "../../outside/helper", 0},
	}
	if err := os.Symlink(filepath.Join(parent, "outside"), filepath.Join(root, "linked")); err == nil {
		cases = append(cases, importCase{"symlink", "../linked/helper", 0})
	}
	for _, tc := range cases {
		spec := fmt.Sprintf("import {test} from '@playwright/test'; import {check} from %q; test('browser', async ({page}) => { await check(page); });", tc.specifier)
		write(filepath.Join(root, "tests", tc.name+".spec.ts"), spec)
	}
	h := startMCP(t, root)
	for i, tc := range cases {
		payload, isError := h.toolCall(t, i+1, "assess_test", map[string]any{"path": "tests/" + tc.name + ".spec.ts"})
		var report assessment.Report
		if isError || json.Unmarshal([]byte(mustJSON(t, payload["report"])), &report) != nil || len(report.Tests) != 1 {
			t.Fatalf("%s assessment failed: %v", tc.name, payload)
		}
		if report.Tests[0].Assertions.Count != tc.count || len(report.HelperSources) != tc.count ||
			tc.count == 0 && report.Tests[0].Dimensions["assertionAdequacy"] != "unknown" {
			t.Fatalf("%s import misattributed: %+v", tc.name, report)
		}
	}
	payload, isError := h.toolCall(t, len(cases)+1, "assess_test", map[string]any{"path": "tests/native.spec.ts"})
	var report assessment.Report
	if isError || json.Unmarshal([]byte(mustJSON(t, payload["report"])), &report) != nil || len(report.Tests) != 0 ||
		strings.Contains(strings.Join(report.Limits, "\n"), "target-fixture-module") {
		t.Fatalf("outside fixture resolved: %v", payload)
	}
}

// A run in progress keeps the server responsive, a cancelled call gets no
// response and closing stdin stops the run.
func TestMCPRunTestIsCancellable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script Playwright stand-in")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "node_modules", ".bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"package.json":                 `{"devDependencies":{"@playwright/test":"1.61.1"}}`,
		"slow.spec.ts":                 "test('slow', async () => {});\n",
		"node_modules/.bin/playwright": "#!/bin/sh\necho $$ > \"$0.pid\"\nexec sleep 30\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	metered := make(chan meter.Record, 4)
	h := startMCP(t, root, func(server *mcpServer) {
		server.meter = meter.NewMCP(defaultLabel, "9l", func(record meter.Record) { metered <- record })
	})
	h.send(t, `{"jsonrpc":"2.0","id":"slow","method":"tools/call","params":{"name":"run_test","arguments":{"spec":"slow.spec.ts"}}}`)
	h.send(t, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	if ping := h.next(t); ping["id"] != float64(1) {
		t.Fatalf("server blocked by a running tool: %v", ping)
	}
	pid := waitForPID(t, filepath.Join(bin, "playwright.pid"))
	h.send(t, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"slow"}}`)
	// The cancellation alone, before stdin closes, stops the test process.
	deadline := time.Now().Add(15 * time.Second)
	for processAlive(pid) {
		if time.Now().After(deadline) {
			t.Fatal("cancelled run still executing")
		}
		time.Sleep(50 * time.Millisecond)
	}
	h.send(t, `{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	if ping := h.next(t); ping["id"] != float64(2) {
		t.Fatalf("cancelled call answered: %v", ping)
	}
	h.in.Close()
	select {
	case <-h.done:
	case <-time.After(20 * time.Second):
		t.Fatal("server did not stop after stdin closed")
	}
	// The call got no response, and what the agent wrote for it is counted
	// once.
	select {
	case record := <-metered:
		if !record.Unanswered || record.Tool != "run_test" || record.Written.Tokens == 0 || record.Read != (meter.Count{}) || len(metered) != 0 {
			t.Fatalf("the canceled call was metered as %+v with %d more records", record, len(metered))
		}
	default:
		t.Fatal("the canceled call was not metered")
	}
	if message, ok := <-h.lines; ok {
		t.Fatalf("unexpected response after cancellation: %v", message)
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func waitForPID(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
				return pid
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("test process did not start")
	return 0
}

func processAlive(pid int) bool {
	process, err := os.FindProcess(pid)
	return err == nil && process.Signal(syscall.Signal(0)) == nil
}

// writeProject writes a Playwright project whose installed CLI is a shell
// script standing in for Playwright.
func writeProject(t *testing.T, playwright string, files map[string]string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script Playwright stand-in")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "node_modules", ".bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	files["package.json"] = `{"devDependencies":{"@playwright/test":"1.61.1"}}`
	files["node_modules/.bin/playwright"] = "#!/bin/sh\n" + playwright
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

type scriptedProvider struct{ response string }

var _ tier2.Provider = scriptedProvider{}

func (scriptedProvider) Name() string { return "scripted" }
func (p scriptedProvider) Complete(context.Context, string, string) (string, error) {
	return p.response, nil
}

// A verified candidate that cannot be saved is an error result that keeps
// the verification evidence, not a successful one.
func TestMCPHealReportsAFailedSave(t *testing.T) {
	original := "import { test, expect } from '@playwright/test';\ntest('save', async ({ page }) => {\n  await page.locator('#old').click();\n  await expect(page.locator('#other')).toBeVisible();\n});\n"
	candidate := strings.Replace(original, "#old", "#new", 1)
	passed := `{"stats":{"duration":1},"suites":[{"specs":[{"tests":[{"status":"expected","results":[{"status":"passed"}]}]}]}]}`
	failed := `{"stats":{"duration":1},"suites":[{"specs":[{"tests":[{"status":"unexpected","results":[{"status":"failed","error":{"message":"TimeoutError: locator.click: Timeout 1000ms exceeded.\nCall log:\n  - waiting for locator(\u0027#old\u0027)"}}]}]}]}]}`
	root := writeProject(t, `case "$2" in
  *9lives-heal-*)
    if grep -q '#new' ./login.9lives-heal-*.spec.ts; then
      printf '%s' '`+passed+`' > "$PLAYWRIGHT_JSON_OUTPUT_FILE"
      exit 0
    fi ;;
esac
printf '%s' '`+failed+`' > "$PLAYWRIGHT_JSON_OUTPUT_FILE"
exit 1
`, map[string]string{"login.spec.ts": original})
	if err := os.Mkdir(filepath.Join(root, "login.spec.ts.healed"), 0o755); err != nil {
		t.Fatal(err)
	}
	h := startMCP(t, root, func(s *mcpServer) { s.provider = scriptedProvider{"```typescript\n" + candidate + "```"} })
	payload, isError := h.toolCall(t, 1, "heal_test", map[string]any{"spec": "login.spec.ts"})
	verified, _ := payload["verified"].(map[string]any)
	if !isError || payload["error"] != "the verified candidate could not be saved" || payload["state"] != "verified" ||
		verified["passed"] != true || payload["savedPath"] != nil || payload["applied"] != false {
		t.Fatalf("failed save reported as %v (isError=%v)", payload, isError)
	}
	history, _ := payload["attemptHistory"].([]any)
	if payload["acceptedAttempt"] != "tier2-1" || len(history) != 1 || payload["attemptHistoryTruncated"] != float64(0) {
		t.Fatalf("failed save lost history: %v", payload)
	}
	attempt, _ := history[0].(map[string]any)
	if attempt["id"] != payload["acceptedAttempt"] || attempt["disposition"] != "passed" || attempt["receipt"] == nil || attempt["receipt"] != verified["receipt"] {
		t.Fatalf("attempt=%v verification=%v", attempt, verified)
	}
	if source, _ := os.ReadFile(filepath.Join(root, "login.spec.ts")); string(source) != original {
		t.Fatal("source changed")
	}
	// The same session saves once the path is free.
	if err := os.Remove(filepath.Join(root, "login.spec.ts.healed")); err != nil {
		t.Fatal(err)
	}
	payload, isError = h.toolCall(t, 2, "heal_test", map[string]any{"spec": "login.spec.ts"})
	if isError || payload["error"] != nil || !strings.HasSuffix(payload["savedPath"].(string), "login.spec.ts.healed") || !strings.Contains(payload["diff"].(string), "+  await page.locator('#new')") {
		t.Fatalf("save after fix: %v (isError=%v)", payload, isError)
	}
}

// Cancelling an assessment stops its analysis helper; it does not run to the
// helper's own deadline.
func TestMCPAssessTestIsCancellable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script Node stand-in")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "node"), []byte("#!/bin/sh\necho $$ > \"$0.pid\"\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.spec.ts"), []byte("test('t', () => {});\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := startMCP(t, root)
	h.send(t, `{"jsonrpc":"2.0","id":"assess","method":"tools/call","params":{"name":"assess_test","arguments":{"path":"a.spec.ts"}}}`)
	pid := waitForPID(t, filepath.Join(bin, "node.pid"))
	h.send(t, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"assess"}}`)
	// The helper's own deadline is ten seconds.
	deadline := time.Now().Add(5 * time.Second)
	for processAlive(pid) {
		if time.Now().After(deadline) {
			t.Fatal("cancelled assessment helper still running")
		}
		time.Sleep(50 * time.Millisecond)
	}
	h.in.Close()
	select {
	case <-h.done:
	case <-time.After(5 * time.Second):
		t.Fatal("server did not stop promptly")
	}
	if message, ok := <-h.lines; ok {
		t.Fatalf("cancelled assessment answered: %v", message)
	}
}

// Queued heals that are cancelled free their request slots while another
// heal is still running.
func TestMCPCancelledQueuedHealsFreeTheirSlots(t *testing.T) {
	root := writeProject(t, "echo $$ > \"$0.pid\"\nexec sleep 30\n", map[string]string{"slow.spec.ts": "test('slow', async () => {});\n"})
	h := startMCP(t, root)
	call := func(id string) string {
		return `{"jsonrpc":"2.0","id":"` + id + `","method":"tools/call","params":{"name":"heal_test","arguments":{"spec":"slow.spec.ts"}}}`
	}
	h.send(t, call("active"))
	waitForPID(t, filepath.Join(root, "node_modules", ".bin", "playwright.pid"))
	for _, id := range []string{"q1", "q2", "q3"} {
		h.send(t, call(id))
	}
	// All four slots are taken.
	if payload, isError := h.toolCall(t, 1, "run_test", map[string]any{"spec": "missing.spec.ts"}); !isError || !strings.Contains(payload["error"].(string), "too many tool calls") {
		t.Fatalf("slots were not full: %v", payload)
	}
	for _, id := range []string{"q1", "q2", "q3"} {
		h.send(t, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"`+id+`"}}`)
	}
	deadline := time.Now().Add(5 * time.Second)
	for id := 2; ; id++ {
		payload, _ := h.toolCall(t, id, "run_test", map[string]any{"spec": "missing.spec.ts"})
		if strings.Contains(payload["error"].(string), "path not found") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("cancelled queued heals still hold their slots: %v", payload)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestReceiptLabelsCannotLeaveTheReceiptDirectory(t *testing.T) {
	for label, ok := range map[string]bool{"original": true, "tier1": true, "tier2-3": true, "../x": false, "a/b": false, "": false, "..": false} {
		if receiptLabel.MatchString(label) != ok {
			t.Errorf("%q accepted=%v", label, !ok)
		}
	}
}

func TestMCPConfirmFindingReturnsTheVerdict(t *testing.T) {
	root, _, _ := confirmRepository(t)
	worker := &fakeConfirmWorker{outcome: shopOutcome}
	confirmExecutor = worker
	t.Cleanup(func() { confirmExecutor = nil })
	h := startMCP(t, root)
	payload, isError := h.toolCall(t, 1, "confirm_finding", map[string]any{"spec": "tests/repro.spec.ts", "unfixed": "HEAD~1", "finding_id": "QUA-14", "finding": "count drops the last item"})
	if isError && strings.Contains(fmt.Sprint(payload["error"]), "could not be linked") && runtime.GOOS == "windows" {
		t.Skip("this Windows account cannot create symbolic links")
	}
	report, _ := payload["report"].(map[string]any)
	path, _ := payload["reportPath"].(string)
	if isError || report == nil || report["verdict"] != "confirmed" || report["findingId"] != "QUA-14" || len(worker.workDirs) != 2 {
		t.Fatalf("confirm_finding %v", payload)
	}
	if _, err := os.Stat(path); err != nil || strings.Contains(mustJSON(t, payload), "drops the last item") {
		t.Fatalf("report path %q: %v", path, err)
	}
	for i, call := range []struct {
		arguments map[string]any
		want      string
	}{
		{map[string]any{"spec": "tests/repro.spec.ts"}, "unfixed is required"},
		{map[string]any{"spec": "tests/repro.spec.ts", "unfixed": "no-such-branch"}, "does not name a commit"},
		{map[string]any{"spec": "tests/repro.spec.ts", "unfixed": "--output=x"}, "invalid revision"},
		{map[string]any{"spec": "../outside.spec.ts", "unfixed": "HEAD~1"}, "path not found"},
	} {
		payload, isError := h.toolCall(t, 2+i, "confirm_finding", call.arguments)
		if !isError || !strings.Contains(fmt.Sprint(payload["error"]), call.want) {
			t.Fatalf("%v: %v", call.arguments, payload)
		}
	}
	if len(worker.workDirs) != 2 {
		t.Fatalf("a refused call ran the spec: %d runs", len(worker.workDirs))
	}
}

func TestMCPRunTestReturnsEachFailureAndItsErrorContext(t *testing.T) {
	report := `{"stats":{"duration":1},"suites":[{"title":"login.spec.ts","specs":[{"title":"signs in","file":"login.spec.ts","line":2,"tests":[{"status":"unexpected","results":[{"status":"failed","errors":[{"message":"TimeoutError: locator.fill: Timeout\nCall log:\n  - waiting for locator('#emailAddress')"}],"attachments":[{"name":"error-context","contentType":"text/markdown","path":"PROJECT/test-results/login/error-context.md"}]}]}]}]}]}`
	script := "mkdir -p test-results/login\nprintf '%s\\n' '- textbox \"E-mail\" [ref=e2]: me@example.com' '- textbox \"API token\" [ref=e3]: sk-test' 'api_key=sk-test' > test-results/login/error-context.md\n" +
		"sed \"s#PROJECT#$PWD#\" report.json > \"$PLAYWRIGHT_JSON_OUTPUT_FILE\"\nexit 1\n"
	root := writeProject(t, script, map[string]string{"login.spec.ts": "test('signs in', async () => {});\n", "report.json": report})
	h := startMCP(t, root)
	payload, isError := h.toolCall(t, 1, "run_test", map[string]any{"spec": "login.spec.ts"})
	failures, _ := payload["failures"].([]any)
	if isError || payload["status"] != "failed" || len(failures) != 1 {
		t.Fatalf("run_test: %v (isError=%v)", payload, isError)
	}
	failure := failures[0].(map[string]any)
	context, _ := payload["failureContext"].(string)
	if failure["title"] != "signs in" || !strings.Contains(failure["message"].(string), "waiting for locator('#emailAddress')") ||
		!strings.Contains(context, `textbox "E-mail"`) || strings.Contains(context, "sk-test") {
		t.Fatalf("failure=%v context=%q", failure, context)
	}
	// Typed input values must not reach the MCP client even when the field
	// label does not look like a secret name.
	if strings.Contains(context, "me@example.com") || !strings.Contains(context, `- textbox "E-mail" [ref=e2]`) {
		t.Fatalf("typed value survived in failureContext: %q", context)
	}
	compact, failed := h.toolCall(t, 2, "run_test", map[string]any{"spec": "login.spec.ts", "summary_only": true})
	if failed || compact["status"] != "failed" || compact["failures"] != nil || compact["failureContext"] != nil {
		t.Fatal("unexpected compact result")
	}
	run := compact["runId"]
	index, failed := h.toolCall(t, 3, "list_failures", map[string]any{"runId": run})
	if failed || index["status"] != "failed" || index["truncated"] != false {
		t.Fatal("missing failure index")
	}
	entries := index["failures"].([]any)
	if len(entries) != 1 || entries[0].(map[string]any)["message"] != nil {
		t.Fatal("unexpected summary")
	}
	detail, failed := h.toolCall(t, 4, "get_failure", map[string]any{"runId": run, "id": entries[0].(map[string]any)["id"]})
	if failed || detail["failure"].(map[string]any)["message"] != failure["message"] || detail["failure"].(map[string]any)["attachments"] != nil {
		t.Fatal("incorrect diagnostic")
	}
	for i, bad := range []map[string]any{{"runId": run}, {"runId": run, "id": 0}, {"runId": run, "id": 2}, {"runId": "../x", "id": 1}, {"runId": run, "id": 1, "path": "x"}} {
		if _, failed := h.toolCall(t, 5+i, "get_failure", bad); !failed {
			t.Fatal("accepted invalid lookup")
		}
	}

}

// runReceipt reads the receipt of a run_test result from where the tool's
// description says it is: the result names the run, not the path.
func runReceipt(t *testing.T, payload map[string]any) runner.Receipt {
	t.Helper()
	raw, err := os.ReadFile(runReceiptPath(payload))
	if err != nil {
		t.Fatal(err)
	}
	var receipt runner.Receipt
	if err := json.Unmarshal(raw, &receipt); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(mcpTools[1]["description"].(string), "<runId>/job-001/job-001-attempt-001/receipt.json in the server's receipt directory (default "+defaultReceipts+")") {
		t.Fatal("run_test no longer says where its receipt is")
	}
	return receipt
}

func runReceiptPath(payload map[string]any) string {
	runID, _ := payload["runId"].(string)
	return filepath.Join(".9lives/receipts", runID, "job-001", "job-001-attempt-001", "receipt.json")
}

// A run_test result says what the caller does not already know. Everything
// version 1 also carried is in the receipt and saved result the run ID names.
func TestMCPRunResultSaysNothingTwice(t *testing.T) {
	raw, err := compactJSON(mcpRunResult{Version: MCPRunResultVersion, Status: "passed", RunID: "run-7", ExecutedTests: 1,
		PassEnv:         unexpectedPassEnv(&runner.PassedEnvironment{Forwarded: []string{"BASE_URL"}, Unset: []string{}}),
		mcpTargetResult: &mcpTargetResult{Validated: true, TargetAssertions: 4}})
	if err != nil || string(raw) != `{"version":2,"status":"passed","runId":"run-7","executedTests":1,"validated":true,"targetAssertions":4}` {
		t.Fatalf("passing target result = %s, %v", raw, err)
	}
	raw, err = compactJSON(mcpRunResult{Version: MCPRunResultVersion, Status: "failed", RunID: "run-8", ExecutedTests: 2, FailureCount: 1, SkippedTests: 1,
		PassEnv: unexpectedPassEnv(&runner.PassedEnvironment{Forwarded: []string{"BASE_URL"}, Unset: []string{"PORT"}, Withheld: []string{"KEY"}, Omitted: 2})})
	if err != nil || string(raw) != `{"version":2,"status":"failed","runId":"run-8","executedTests":2,"failureCount":1,"skippedTests":1,"passEnv":{"unset":["PORT"],"withheld":["KEY"],"omitted":2}}` {
		t.Fatalf("failed result = %s, %v", raw, err)
	}

	digest := strings.Repeat("3109589c2689612a", 4)
	one := runner.FailedTestSummary{TestID: digest, Class: runner.FailureAssertion, Status: "failed", Step: "assertion", Operation: "assert-text", Control: "receipt", Reason: "assertion_failed", Layer: "app", FailedSteps: 1, Attempts: 1}
	raw, err = compactJSON(mcpSummary(&runner.FailureSummary{Stop: runner.StopTestFailed, FailedTests: 1, Tests: []runner.FailedTestSummary{one}}))
	if err != nil || string(raw) != `{"stop":"test_failed","tests":[{"class":"assertion","operation":"assert-text","control":"receipt","reason":"assertion_failed","layer":"app"}]}` {
		t.Fatalf("one failed test = %s, %v", raw, err)
	}
	// Several tests are told apart by the start of their digest, and what
	// differs from the usual case is said: a timeout, a step without a
	// target operation, a retried test.
	late := runner.FailedTestSummary{TestID: strings.Repeat("ab", 32), Class: runner.FailureTimeout, Status: "timedOut", Step: "fixture", Attempts: 2}
	raw, err = compactJSON(mcpSummary(&runner.FailureSummary{Stop: runner.StopTestFailed, FailedTests: 30, TestsTruncated: true, Tests: []runner.FailedTestSummary{one, late}}))
	want := `{"stop":"test_failed","tests":[{"test":"3109589c2689","class":"assertion","operation":"assert-text","control":"receipt","reason":"assertion_failed","layer":"app"},` +
		`{"test":"abababababab","class":"timeout","status":"timedOut","step":"fixture","attempts":2}],"testsTruncated":true}`
	if err != nil || string(raw) != want {
		t.Fatalf("two failed tests = %s, %v\nwant %s", raw, err, want)
	}
	if mcpSummary(nil) != nil || mcpSummary(&runner.FailureSummary{Stop: "made up"}) != nil {
		t.Fatal("a missing or malformed summary was reported")
	}
}

func TestMCPFailureIndexIsolation(t *testing.T) {
	var s, other mcpServer
	for i := 0; i <= recentRuns; i++ {
		s.rememberFailures(mcpRunResult{RunID: strconv.Itoa(i), Status: "incomplete"})
	}
	for _, server := range []*mcpServer{&s, &other} {
		if _, err := server.lookupFailure("list_failures", json.RawMessage(`{"runId":"0"}`)); err == nil {
			t.Fatal("evicted entry")
		}
	}
	if _, err := other.lookupFailure("list_failures", json.RawMessage(`{"runId":"1"}`)); err == nil {
		t.Fatal("session crossed")
	}
	result, err := s.lookupFailure("list_failures", json.RawMessage(`{"runId":"1"}`))
	if err != nil || result.(failureIndex).Status != "incomplete" || len(result.(failureIndex).Failures) != 0 {
		t.Fatal("lost incomplete verdict")
	}
	s.rememberFailures(mcpRunResult{RunID: "target", Status: "failed", FailureCount: 2, mcpTargetResult: &mcpTargetResult{FailureSummary: &mcpFailureSummary{Tests: []mcpFailedTest{{Class: "assertion", Operation: "assert-text"}}}}})
	index, err := s.lookupFailure("list_failures", json.RawMessage(`{"runId":"target"}`))
	if err != nil || !index.(failureIndex).Truncated {
		t.Fatal("missing truncation")
	}
	detail, err := s.lookupFailure("get_failure", json.RawMessage(`{"runId":"target","id":1}`))
	if err != nil || detail.(map[string]any)["failure"].(mcpFailedTest).Operation != "assert-text" {
		t.Fatal("missing target operation")
	}
}
