package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/hostedmcp"
	"github.com/Quality-Max/9lives-runner/internal/meter"
)

const (
	// hostedCanary is an invented value; it must not be seen outside a request.
	hostedCanary    = "canary-9876543210-not-a-real-key"
	hostedHelperEnv = "NINELIVES_HOSTED_TEST_HELPER"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// fakeHosted is a hosted service in memory. It fails the test's expectations,
// not the network: nothing it receives leaves the process.
func fakeHosted(calls *[]string, status int) http.RoundTripper {
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		recorder := httptest.NewRecorder()
		if r.URL.String() != hostedmcp.Endpoint || r.Header.Get("Authorization") != "Bearer "+hostedCanary {
			return nil, errors.New("wrong destination or credential")
		}
		if status != http.StatusOK {
			recorder.WriteHeader(status)
			_, _ = recorder.WriteString("body with " + hostedCanary)
			return recorder.Result(), nil
		}
		var message struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&message)
		recorder.Header().Set("Content-Type", "application/json")
		answer := func(result string) {
			fmt.Fprintf(recorder, `{"jsonrpc":"2.0","id":%s,"result":%s}`, message.ID, result)
		}
		switch message.Method {
		case "initialize":
			answer(`{"protocolVersion":"2025-06-18"}`)
		case "tools/list":
			answer(`{"tools":[{"name":"get_execution","description":"` + strings.Repeat("d", 300) + `","inputSchema":{"type":"object","required":["id"]},"annotations":{"readOnlyHint":true}},{"name":"run_tests"},{"name":"twice"},{"name":"twice"}]}`)
		case "tools/call":
			if calls != nil {
				*calls = append(*calls, string(message.Params))
			}
			if strings.Contains(string(message.Params), "run_tests") {
				answer(`{"content":[{"type":"text","text":"plan limit"}],"isError":true}`)
			} else {
				answer(`{"content":[{"type":"text","text":"echo ` + hostedCanary + `"},{"type":"image","data":"AA=="}],"structuredContent":{"a":1}}`)
			}
		}
		return recorder.Result(), nil
	})
}

func withHosted(key string, transport http.RoundTripper) func(*mcpServer) {
	return func(s *mcpServer) { s.hosted = hostedmcp.New(key, "test", transport) }
}

func toolNames(t *testing.T, h *mcpHarness) []string {
	t.Helper()
	h.send(t, `{"jsonrpc":"2.0","id":90,"method":"tools/list"}`)
	var names []string
	for _, tool := range h.next(t)["result"].(map[string]any)["tools"].([]any) {
		names = append(names, tool.(map[string]any)["name"].(string))
	}
	return names
}

// TestHostedHelperProcess is the `9l mcp` process other tests start. It does
// nothing when the suite runs it directly.
func TestHostedHelperProcess(t *testing.T) {
	mode := os.Getenv(hostedHelperEnv)
	switch mode {
	case "":
		return
	case "fake":
		hostedTransport = fakeHosted(nil, http.StatusOK)
	case "crash":
		hostedTransport = roundTripFunc(func(*http.Request) (*http.Response, error) { panic("injected crash") })
	}
	os.Exit(mcpCommand(strings.Fields(os.Getenv(hostedHelperEnv+"_ARGS")), os.Stdin, os.Stdout, os.Stderr))
}

// startHostedProcess starts a real `9l mcp` process. Its HTTP proxy is a local
// listener that counts connections and refuses them, so any request the
// process makes with Go's default transport is seen and goes nowhere.
func startHostedProcess(t *testing.T, root, mode, args, key string) (h *mcpHarness, proxied func() []string, stderr func() string, stdout *bytes.Buffer) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	seen := make(chan string, 64)
	proxy := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Method + " " + r.Host
		w.WriteHeader(http.StatusBadGateway)
	})}
	go func() { _ = proxy.Serve(listener) }()
	t.Cleanup(func() { proxy.Close() })

	command := exec.Command(os.Args[0], "-test.run=^TestHostedHelperProcess$")
	command.Dir = root
	address := "http://" + listener.Addr().String()
	command.Env = append(withoutEnv(os.Environ(), hostedmcp.CredentialName), hostedHelperEnv+"="+mode, hostedHelperEnv+"_ARGS=--provider none "+args,
		"HTTPS_PROXY="+address, "HTTP_PROXY="+address, "https_proxy="+address, "http_proxy="+address, "NO_PROXY=", "no_proxy=", "GOTRACEBACK=all")
	if key != "" {
		command.Env = append(command.Env, hostedmcp.CredentialName+"="+key)
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var errBuffer bytes.Buffer
	stdout = &bytes.Buffer{}
	command.Stdout, command.Stderr = outW, &errBuffer
	// Copied here, because Wait would wait for a copy of its own even after
	// the process has died.
	stdin, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	h = &mcpHarness{in: inW, lines: make(chan map[string]any, 16), done: make(chan struct{})}
	go func() {
		_, _ = io.Copy(stdin, inR)
		stdin.Close()
	}()
	go func() {
		_ = command.Wait()
		outW.Close()
		inR.Close()
	}()
	go func() {
		defer close(h.done)
		defer close(h.lines)
		scanner := bufio.NewScanner(outR)
		scanner.Buffer(make([]byte, 1<<20), 1<<20)
		for scanner.Scan() {
			stdout.Write(append(scanner.Bytes(), '\n'))
			var message map[string]any
			if json.Unmarshal(scanner.Bytes(), &message) != nil {
				message = map[string]any{"invalid": scanner.Text()}
			}
			h.lines <- message
		}
	}()
	stop := func() { inW.Close(); <-h.done }
	t.Cleanup(stop)
	proxied = func() []string {
		var requests []string
		for {
			select {
			case request := <-seen:
				requests = append(requests, request)
			default:
				return requests
			}
		}
	}
	return h, proxied, func() string { stop(); return errBuffer.String() }, stdout
}

const weakSpec = "import { test } from '@playwright/test';\ntest('opens', async ({ page }) => { await page.goto('/'); });\n"

func TestMCPWithoutHostedModeSendsNothing(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.spec.ts"), []byte(weakSpec), 0o600); err != nil {
		t.Fatal(err)
	}
	// The key is present on purpose: having one must not turn hosted mode on.
	h, proxied, stderr, _ := startHostedProcess(t, root, "serve", "", hostedCanary)
	h.send(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	if instructions := h.next(t)["result"].(map[string]any)["instructions"].(string); strings.Contains(instructions, "osted") {
		t.Errorf("instructions mention hosted mode: %s", instructions)
	}
	if names := toolNames(t, h); len(names) != len(mcpTools) || strings.Contains(strings.Join(names, ","), "hosted") {
		t.Errorf("tools %v", names)
	}
	if report, failed := h.toolCall(t, 2, "assess_test", map[string]any{"path": "a.spec.ts"}); failed || report["report"] == nil {
		t.Errorf("assess_test %v", report)
	}
	for _, name := range []string{hostedListTool, hostedCallTool} {
		h.send(t, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"`+name+`","arguments":{"tool":"x"}}}`)
		if code := errorCode(h.next(t)); code != -32602 {
			t.Errorf("%s: code %v", name, code)
		}
	}
	if text := stderr(); strings.Contains(text, "osted") || strings.Contains(text, hostedCanary) {
		t.Errorf("stderr %q", text)
	}
	if requests := proxied(); len(requests) != 0 {
		t.Fatalf("the process made requests: %v", requests)
	}
}

// The same process with the flag shows that the listener above would have seen
// a request, that only a hosted call makes one, and where it goes.
func TestMCPHostedModeContactsOnlyThePinnedHostAndOnlyWhenCalled(t *testing.T) {
	h, proxied, stderr, _ := startHostedProcess(t, t.TempDir(), "serve", "--"+hostedFlag, hostedCanary)
	h.send(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	h.next(t)
	names := toolNames(t, h)
	if requests := proxied(); len(requests) != 0 {
		t.Fatalf("startup and discovery made requests: %v", requests)
	}
	if !slices.Equal(names[len(mcpTools):], []string{hostedListTool, hostedCallTool}) {
		t.Fatalf("tools %v", names)
	}
	payload, failed := h.toolCall(t, 2, hostedListTool, map[string]any{})
	if text, _ := payload["error"].(string); !failed || !strings.Contains(text, "could not be reached") {
		t.Fatalf("result %v", payload)
	}
	if requests := proxied(); !slices.Equal(requests, []string{"CONNECT app.qualitymax.io:443"}) {
		t.Fatalf("requests %v", requests)
	}
	if text := stderr(); !strings.Contains(text, "sends data to app.qualitymax.io") || strings.Contains(text, hostedCanary) {
		t.Errorf("stderr %q", text)
	}
}

func TestMCPHostedModeWithoutAKeyKeepsLocalToolsWorking(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.spec.ts"), []byte(weakSpec), 0o600); err != nil {
		t.Fatal(err)
	}
	h, proxied, stderr, _ := startHostedProcess(t, root, "serve", "--"+hostedFlag, "")
	if names := toolNames(t, h); len(names) != len(mcpTools)+len(hostedTools) {
		t.Fatalf("tools %v", names)
	}
	for i, name := range []string{hostedListTool, hostedCallTool} {
		arguments := map[string]any{"tool": "x"}
		payload, failed := h.toolCall(t, 10+i, name, arguments)
		if text, _ := payload["error"].(string); !failed || !strings.Contains(text, "set QUALITYMAX_API_KEY") {
			t.Errorf("%s: %v", name, payload)
		}
	}
	if report, failed := h.toolCall(t, 2, "assess_test", map[string]any{"path": "a.spec.ts"}); failed || report["report"] == nil {
		t.Errorf("assess_test %v", report)
	}
	if text := stderr(); !strings.Contains(text, "set QUALITYMAX_API_KEY") {
		t.Errorf("stderr %q", text)
	}
	if requests := proxied(); len(requests) != 0 {
		t.Fatalf("requests without a key: %v", requests)
	}
}

func TestMCPHostedModeWithARefusedKeyKeepsLocalToolsWorking(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.spec.ts"), []byte(weakSpec), 0o600); err != nil {
		t.Fatal(err)
	}
	h := startMCP(t, root, withHosted(hostedCanary, fakeHosted(nil, http.StatusUnauthorized)))
	for i, name := range []string{hostedListTool, hostedCallTool} {
		payload, failed := h.toolCall(t, 1+i, name, map[string]any{"tool": "x"})
		text, _ := payload["error"].(string)
		if !failed || !strings.Contains(text, "refused the API key (HTTP 401)") || strings.Contains(text, hostedCanary) {
			t.Errorf("%s: %v", name, payload)
		}
	}
	if report, failed := h.toolCall(t, 5, "assess_test", map[string]any{"path": "a.spec.ts"}); failed || report["report"] == nil {
		t.Errorf("assess_test %v", report)
	}
}

func TestMCPHostedToolsReturnBoundedResults(t *testing.T) {
	var calls []string
	h := startMCP(t, t.TempDir(), withHosted(hostedCanary, fakeHosted(&calls, http.StatusOK)))
	list, failed := h.toolCall(t, 1, hostedListTool, map[string]any{})
	tools, _ := list["tools"].([]any)
	if failed || list["service"] != hostedmcp.Service || len(tools) != 4 {
		t.Fatalf("list %v", list)
	}
	first := tools[0].(map[string]any)
	if first["readOnlyHint"] != true || len(first["description"].(string)) > hostedMaxSummary+len("…") || first["inputSchema"] != nil {
		t.Errorf("summary %v", first)
	}
	if _, claimed := tools[1].(map[string]any)["readOnlyHint"]; claimed {
		t.Error("a tool without annotations is listed with a claim")
	}
	definition, failed := h.toolCall(t, 2, hostedListTool, map[string]any{"tool": "get_execution"})
	tool, _ := definition["tool"].(map[string]any)
	if failed || len(tool["description"].(string)) != 300 || tool["inputSchema"] == nil {
		t.Fatalf("definition %v", definition)
	}
	if missing, failed := h.toolCall(t, 3, hostedListTool, map[string]any{"tool": "absent"}); !failed || !strings.Contains(missing["error"].(string), "no tool with that name") {
		t.Errorf("missing tool %v", missing)
	}
	if twice, failed := h.toolCall(t, 6, hostedListTool, map[string]any{"tool": "twice"}); !failed || !strings.Contains(twice["error"].(string), "more than once") {
		t.Errorf("ambiguous tool %v", twice)
	}
	result, failed := h.toolCall(t, 4, hostedCallTool, map[string]any{"tool": "get_execution", "arguments": map[string]any{"id": 7}})
	want := map[string]any{"version": 1.0, "service": hostedmcp.Service, "tool": "get_execution", "text": []any{"echo [REDACTED]"}, "omittedContent": 1.0}
	if failed || !reflect.DeepEqual(result, want) {
		t.Errorf("result %v", result)
	}
	if refused, failed := h.toolCall(t, 5, hostedCallTool, map[string]any{"tool": "run_tests"}); !failed || !reflect.DeepEqual(refused["text"], []any{"plan limit"}) {
		t.Errorf("a hosted failure became %v (isError %v)", refused, failed)
	}
	if !slices.Equal(calls, []string{`{"arguments":{"id":7},"name":"get_execution"}`, `{"arguments":{},"name":"run_tests"}`}) {
		t.Errorf("sent %v", calls)
	}
	// Neither the destination nor the credential can come from an agent.
	for i, arguments := range []map[string]any{{"tool": "x", "endpoint": "https://elsewhere.invalid"}, {"tool": "x", "api_key": "k"}, {"tool": "x", "arguments": []int{1}}, {}} {
		if payload, failed := h.toolCall(t, 10+i, hostedCallTool, arguments); !failed {
			t.Errorf("%v accepted: %v", arguments, payload)
		}
	}
	if len(calls) != 2 {
		t.Errorf("invalid calls were sent: %v", calls[2:])
	}
}

func TestMCPHostedCallNeedsConsentInElicitMode(t *testing.T) {
	arguments := map[string]any{"tool": "get_execution", "arguments": map[string]any{"id": 7}}
	// The server frees a request ID just after it answers, so each call has its own.
	id := 1
	begin := func(h *mcpHarness, arguments any) map[string]any {
		t.Helper()
		id++
		h.send(t, `{"jsonrpc":"2.0","id":`+jsonInt(id)+`,"method":"tools/call","params":`+mustJSON(t, map[string]any{"name": hostedCallTool, "arguments": arguments})+"}")
		return h.next(t)
	}
	start := func(t *testing.T, capability string, calls *[]string) *mcpHarness {
		h := startMCP(t, t.TempDir(), withHosted(hostedCanary, fakeHosted(calls, http.StatusOK)), func(s *mcpServer) {
			s.approval.mode = approvalElicit
			s.approval.reuse = true
		})
		initializeApprovalTest(t, h, capability)
		return h
	}
	var calls []string
	h := start(t, `{}`, &calls)
	if text := approvalToolText(t, begin(h, arguments)); !strings.Contains(text, "form elicitation") || len(calls) != 0 {
		t.Fatalf("without the capability: %s, sent %v", text, calls)
	}
	h = start(t, `{"elicitation":{}}`, &calls)
	prompt := begin(h, arguments)
	text := mustJSON(t, prompt["params"])
	for _, want := range []string{"app.qualitymax.io", "get_execution", `{\"id\":7}`, "SHA-256"} {
		if !strings.Contains(strings.ReplaceAll(text, `\\`, `\`), want) {
			t.Errorf("the form does not show %s: %s", want, text)
		}
	}
	if len(calls) != 0 || strings.Contains(text, hostedCanary) {
		t.Fatal("sent before consent, or the form shows the key")
	}
	answerApprovalTest(t, h, prompt, "decline", false)
	if text := approvalToolText(t, h.next(t)); !strings.Contains(text, "declined") || len(calls) != 0 {
		t.Fatalf("after a decline: %s, sent %v", text, calls)
	}
	// Approval reuse never covers a hosted call.
	for sent := 1; sent <= 2; sent++ {
		prompt = begin(h, arguments)
		answerApprovalTest(t, h, prompt, "accept", true)
		if text := approvalToolText(t, h.next(t)); !strings.Contains(text, "echo") || len(calls) != sent {
			t.Fatalf("after consent: %s, sent %v", text, calls)
		}
	}
	// A form that cannot show every argument says so.
	prompt = begin(h, map[string]any{"tool": "x", "arguments": map[string]any{"code": strings.Repeat("c", mcpMaxText)}})
	if text := mustJSON(t, prompt["params"]); !strings.Contains(text, "only the first 4096 shown") {
		t.Errorf("cut arguments are not announced: %.300s", text)
	}
	answerApprovalTest(t, h, prompt, "decline", false)
	h.next(t)
}

// A hosted call that two readers could understand differently is refused
// before the form opens. Local tools keep reading such messages as before.
func TestMCPHostedAmbiguousCallIsRefusedBeforeConsent(t *testing.T) {
	var calls []string
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.spec.ts"), []byte(weakSpec), 0o600); err != nil {
		t.Fatal(err)
	}
	h := startMCP(t, root, withHosted(hostedCanary, fakeHosted(&calls, http.StatusOK)), func(s *mcpServer) { s.approval.mode = approvalElicit })
	initializeApprovalTest(t, h, `{"elicitation":{}}`)
	call := func(id int, params string) map[string]any {
		t.Helper()
		h.send(t, `{"jsonrpc":"2.0","id":`+jsonInt(id)+`,"method":"tools/call","params":`+params+`}`)
		return h.next(t)
	}
	hosted := func(arguments string) string {
		return `{"name":"` + hostedCallTool + `","arguments":` + arguments + `}`
	}
	id := 10
	for name, params := range map[string]string{
		"argument":        hosted(`{"tool":"x","arguments":{"private-word":false,"private-word":true}}`),
		"nested argument": hosted(`{"tool":"x","arguments":{"a":[{"private-word":1,"private-\u0077ord":2}]}}`),
		"tool":            hosted(`{"tool":"x","tool":"private-word"}`),
		"tool alias":      hosted(`{"tool":"x","Tool":"private-word"}`),
		"arguments":       hosted(`{"tool":"x","arguments":{},"arguments":{"a":"private-word"}}`),
		"arguments alias": hosted(`{"tool":"x","ARGUMENTS":{"a":"private-word"}}`),
		"outer arguments": `{"name":"` + hostedCallTool + `","arguments":{"tool":"x"},"arguments":{"tool":"private-word"}}`,
		"name":            `{"name":"run_test","name":"` + hostedCallTool + `","arguments":{"tool":"x"}}`,
		"list":            `{"name":"` + hostedListTool + `","arguments":{"tool":"x","TOOL":"private-word"}}`,
	} {
		id++
		message := call(id, params)
		if message["method"] != nil {
			t.Fatalf("%s: consent was asked for", name)
		}
		if text := approvalToolText(t, message); !strings.Contains(text, "nothing was sent") || strings.Contains(text, "private-word") {
			t.Errorf("%s: %s", name, text)
		}
	}
	if len(calls) != 0 {
		t.Fatalf("sent %v", calls)
	}
	if text := approvalToolText(t, call(50, `{"name":"assess_test","arguments":{"path":"absent.spec.ts","path":"a.spec.ts"}}`)); !strings.Contains(text, `"report"`) {
		t.Errorf("a local tool changed: %.200s", text)
	}
	// Null, nesting and names that differ only by case are ordinary arguments.
	valid := `{"id":1,"ID":null,"a":{"b":[{"c":null}]}}`
	prompt := call(51, hosted(`{"tool":"get_execution","arguments":`+valid+`}`))
	answerApprovalTest(t, h, prompt, "accept", true)
	if text := approvalToolText(t, h.next(t)); !strings.Contains(text, "echo") || !slices.Equal(calls, []string{`{"arguments":` + valid + `,"name":"get_execution"}`}) {
		t.Fatalf("%s, sent %v", text, calls)
	}
}

// The worker writes its environment to standard output, which the runner keeps
// as evidence, and the hosted service echoes the key. Neither may surface it.
func TestMCPHostedKeyStaysInTheServerProcess(t *testing.T) {
	script := "env > worker-environment\nenv\necho '{\"stats\":{},\"suites\":[]}' > \"$PLAYWRIGHT_JSON_OUTPUT_FILE\"\nexit 1\n"
	root := writeProject(t, script, map[string]string{"a.spec.ts": weakSpec})
	h, _, stderr, stdout := startHostedProcess(t, root, "fake", "--"+hostedFlag+" --pass-env HOSTED_CONTROL", hostedCanary)
	if payload, failed := h.toolCall(t, 1, hostedCallTool, map[string]any{"tool": "get_execution"}); failed || !strings.Contains(mustJSON(t, payload), "[REDACTED]") {
		t.Fatalf("hosted call %v", payload)
	}
	if payload, _ := h.toolCall(t, 2, "run_test", map[string]any{"spec": "a.spec.ts"}); payload["runId"] == "" || payload["runId"] == nil {
		t.Fatalf("run_test %v", payload)
	}
	if text := stderr(); strings.Contains(text, hostedCanary) {
		t.Error("the key is in stderr")
	}
	if strings.Contains(stdout.String(), hostedCanary) {
		t.Error("the key is in stdout")
	}
	files := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(path)
		files++
		if bytes.Contains(raw, []byte(hostedCanary)) {
			t.Errorf("the key is in %s", path)
		}
		return err
	})
	environment := string(mustRead(t, filepath.Join(root, "worker-environment")))
	receipts, _ := filepath.Glob(filepath.Join(root, ".9lives/receipts/*/*/*/receipt.json"))
	if err != nil || !strings.Contains(environment, "PATH=") || strings.Contains(environment, hostedmcp.CredentialName) || len(receipts) != 1 {
		t.Fatalf("scanned %d files and %d receipts: %v", files, len(receipts), err)
	}
}

func TestMCPHostedCrashOutputOmitsTheKey(t *testing.T) {
	h, _, stderr, stdout := startHostedProcess(t, t.TempDir(), "crash", "--"+hostedFlag, hostedCanary)
	h.send(t, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+hostedCallTool+`","arguments":{"tool":"x"}}}`)
	select {
	case <-h.done:
	case <-time.After(30 * time.Second):
		t.Fatal("the process did not crash")
	}
	text := stderr()
	if !strings.Contains(text, "panic: injected crash") || !strings.Contains(text, "goroutine ") {
		t.Fatalf("no crash output: %.300q", text)
	}
	if strings.Contains(text+stdout.String(), hostedCanary) {
		t.Fatal("the crash output holds the key")
	}
}

func TestMCPHostedModeRefusesToForwardItsKey(t *testing.T) {
	var sent atomic.Int32
	previous := hostedTransport
	hostedTransport = roundTripFunc(func(*http.Request) (*http.Response, error) { sent.Add(1); return nil, errors.New("unused") })
	t.Cleanup(func() { hostedTransport = previous })
	t.Setenv(hostedmcp.CredentialName, hostedCanary)
	for name, tc := range map[string]struct {
		args     []string
		settings string
	}{
		"pass-env":         {args: []string{"--pass-env", hostedmcp.CredentialName}},
		"another case":     {args: []string{"--pass-env", "qualitymax_api_key"}},
		"allow-env":        {args: []string{"--allow-env", hostedmcp.CredentialName}},
		"project settings": {settings: `{"version":1,"passEnv":["` + hostedmcp.CredentialName + `"]}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if tc.settings != "" {
				if err := os.Mkdir(".9lives", 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(projectSettingsPath, []byte(tc.settings), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var out, errOut bytes.Buffer
			code := mcpCommand(append([]string{"--provider", "none", "--" + hostedFlag}, tc.args...), strings.NewReader(""), &out, &errOut)
			if code != exitUsage || !strings.Contains(errOut.String(), "out of test processes") || strings.Contains(errOut.String(), hostedCanary) || out.Len() != 0 {
				t.Fatalf("code %d, stderr %q", code, errOut.String())
			}
			// Without hosted mode the same settings keep working.
			errOut.Reset()
			if code := mcpCommand(append([]string{"--provider", "none"}, tc.args...), strings.NewReader(""), &out, &errOut); code != 0 {
				t.Fatalf("hosted mode off: code %d, stderr %q", code, errOut.String())
			}
		})
	}
	if sent.Load() != 0 {
		t.Error("startup made a request")
	}
}

// Provider CLIs, Git and helpers are started with their own environment
// lists; removing the variable covers all of them.
func TestMCPHostedModeRemovesItsKeyFromTheEnvironment(t *testing.T) {
	t.Setenv(hostedmcp.CredentialName, hostedCanary)
	var errOut bytes.Buffer
	client, ok := takeHostedClient(nil, nil, &errOut)
	if !ok || client.Ready() != nil {
		t.Fatalf("no usable client: %q", errOut.String())
	}
	if _, set := os.LookupEnv(hostedmcp.CredentialName); set {
		t.Fatal("child processes would inherit the key")
	}
}

func TestMCPHostedDefinitionsSayWhatLeavesTheMachine(t *testing.T) {
	if off := (&mcpServer{}).tools(); !reflect.DeepEqual(off, mcpTools) {
		t.Error("hosted mode off changes the tools")
	}
	on := (&mcpServer{hosted: hostedmcp.New("", "test", nil)}).tools()
	if !reflect.DeepEqual(on[:len(mcpTools)], mcpTools) || len(on) != len(mcpTools)+len(hostedTools) {
		t.Error("hosted mode changes a local tool")
	}
	total := int64(0)
	for _, tool := range hostedTools {
		raw, err := compactJSON(tool)
		if err != nil {
			t.Fatal(err)
		}
		total += meter.Estimate(raw).Tokens
		description := tool["description"].(string)
		if !strings.HasPrefix(tool["name"].(string), "qualitymax_hosted_") || !strings.HasPrefix(description, "HOSTED: ") || !strings.Contains(description, hostedmcp.Service) {
			t.Errorf("%s does not say it is hosted", tool["name"])
		}
	}
	if call := hostedTools[1]["description"].(string); !strings.Contains(call, "sends the tool name and everything in arguments") {
		t.Error("the call tool does not say what it sends")
	}
	if total > 500 {
		t.Errorf("hosted definitions cost %d estimated tokens", total)
	}
}
