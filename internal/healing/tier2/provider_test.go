package tier2

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// CLI success tests verify transport behavior, not startup latency. Allow
// subprocess scheduling headroom under concurrent race-enabled package tests.
const cliTestTimeout = 10 * time.Second

func TestHTTPProviderUsesBoundedLocalTransport(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Error("method")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"choices\":[{\"message\":{\"content\":\"```typescript\\nx\\n```\"}}]}"))
	}))
	defer server.Close()
	p := HTTPProvider{name: "openai", baseURL: server.URL, timeout: time.Second}
	got, err := p.Complete(context.Background(), "secret prompt", "model")
	if err != nil || !strings.Contains(got, "typescript") {
		t.Fatalf("got=%q err=%v", got, err)
	}
}

func TestHTTPProviderParsesAnthropicTextBlocks(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "test-key")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("anthropic-version"); got != "2023-06-01" {
			t.Errorf("anthropic-version=%q", got)
		}
		_, _ = w.Write([]byte("{\"content\":[{\"type\":\"text\",\"text\":\"```typescript\\nx\\n```\"}]}"))
	}))
	defer server.Close()
	got, err := HTTPProvider{name: "anthropic", baseURL: server.URL, timeout: time.Second}.Complete(context.Background(), "prompt", "model")
	if err != nil || !strings.Contains(got, "typescript") {
		t.Fatalf("got=%q err=%v", got, err)
	}
}

func TestCLIProviderPromptIsStdinAndErrorsAreSanitized(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture; Windows process ownership is tested separately")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "codex")
	script := "#!/bin/sh\ncat\necho ignored >&2\n"
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	old := os.Getenv("PATH")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+old)
	got, err := (CLIProvider{name: "codex", timeout: cliTestTimeout}).Complete(context.Background(), "prompt-in-stdin", "m")
	if err != nil || got != "prompt-in-stdin" {
		t.Fatalf("got=%q err=%v", got, err)
	}
}

func TestResolvePreservesClaudeCodeAliasAndHTTPFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture; Windows process ownership is tested separately")
	}
	// Isolate provider choice from any developer credentials inherited by go test.
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("NINELIVES_PROVIDER", "")
	t.Setenv("NINELIVES_MODEL", "")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("OPENAI_API_KEY", "test-key")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer server.Close()
	provider, err := Resolve(Options{Name: "claude-code", BaseURL: server.URL, Timeout: cliTestTimeout})
	if err != nil || provider.Name() != "claude" {
		t.Fatalf("provider=%v err=%v", provider, err)
	}
	if got, err := provider.Complete(context.Background(), "p", ""); err != nil || got != "ok" {
		t.Fatalf("fallback got=%q err=%v", got, err)
	}
}

func TestHTTPProviderUsesPinnedDefaultModel(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["model"] != defaultOpenAIModel {
			t.Errorf("model=%v", body["model"])
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer server.Close()
	if got, err := httpProvider("openai", server.URL, time.Second).Complete(context.Background(), "p", ""); err != nil || got != "ok" {
		t.Fatalf("got=%q err=%v", got, err)
	}
}

func TestCLIProviderForwardsExplicitModel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture; Windows process ownership is tested separately")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "codex")
	script := `#!/bin/sh
case "$*" in "exec "*"--ignore-user-config "*"--disable shell_tool "*"--model chosen -") cat ;; *) exit 7 ;; esac
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if got, err := (CLIProvider{name: "codex", timeout: cliTestTimeout}).Complete(context.Background(), "prompt", "chosen"); err != nil || got != "prompt" {
		t.Fatalf("got=%q err=%v", got, err)
	}
}

type errorProvider struct {
	err   error
	calls int
}

func (p *errorProvider) Name() string { return "error" }
func (p *errorProvider) Complete(context.Context, string, string) (string, error) {
	p.calls++
	return "", p.err
}

func TestFallbackDoesNotCrossCancellationOrDeadline(t *testing.T) {
	for _, err := range []error{context.Canceled, context.DeadlineExceeded} {
		primary, fallback := &errorProvider{err: err}, &errorProvider{}
		_, got := (fallbackProvider{primary: primary, fallback: fallback}).Complete(context.Background(), "p", "m")
		if !errors.Is(got, err) || fallback.calls != 0 {
			t.Fatalf("err=%v fallback=%d", got, fallback.calls)
		}
	}
}

func TestHTTPProviderRejectsRedirectStatusMalformedAndOversizedResponses(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	for name, handler := range map[string]http.HandlerFunc{
		"redirect":  func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/next", http.StatusFound) },
		"status":    func(w http.ResponseWriter, r *http.Request) { http.Error(w, "untrusted body", http.StatusBadGateway) },
		"malformed": func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("{")) },
		"oversized": func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(strings.Repeat("x", maxResponseBytes+1)))
		},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(handler)
			defer server.Close()
			_, err := httpProvider("openai", server.URL, time.Second).Complete(context.Background(), "p", "")
			if err == nil {
				t.Fatal("accepted unsafe provider response")
			}
			if strings.Contains(err.Error(), "untrusted body") {
				t.Fatalf("leaked provider response: %v", err)
			}
		})
	}
}

func TestResolveHonorsExplicitProviderOverEnvironmentAndKeys(t *testing.T) {
	t.Setenv("NINELIVES_PROVIDER", "openai")
	t.Setenv("ANTHROPIC_API_KEY", "test-key")
	t.Setenv("OPENAI_API_KEY", "test-key")
	p, err := Resolve(Options{Name: "anthropic", Timeout: time.Second})
	if err != nil || p.Name() != "anthropic" {
		t.Fatalf("provider=%v err=%v", p, err)
	}
}

func TestProviderPromptBudgetUsesLocalHTTPAndCLI(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	prompt := strings.Repeat("p", maxProviderPromptBytes)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			MaxTokens int `json:"max_tokens"`
			Messages  []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.Messages) != 2 || len(payload.Messages[1].Content) != maxProviderPromptBytes || payload.MaxTokens != maxProviderTokens {
			t.Errorf("payload err=%v size=%d tokens=%d", err, len(payload.Messages[0].Content), payload.MaxTokens)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer server.Close()
	if _, err := httpProvider("openai", server.URL, time.Second).Complete(context.Background(), prompt, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := httpProvider("openai", server.URL, time.Second).Complete(context.Background(), prompt+"x", ""); err == nil {
		t.Fatal("accepted oversized HTTP prompt")
	}
	if runtime.GOOS == "windows" {
		t.Skip("HTTP prompt budget verified; remaining CLI fixture requires POSIX shell")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "opencode")
	record := filepath.Join(dir, "bytes")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n[ \"$1 $2 $3\" = \"run --agent plan\" ] || exit 7\nprintf '%s' \"$4\" | wc -c > '"+record+"'\nprintf ok\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if got, err := (CLIProvider{name: "opencode", timeout: cliTestTimeout}).Complete(context.Background(), prompt, ""); err != nil || got != "ok" {
		t.Fatalf("got=%q err=%v", got, err)
	}
	bytes, _ := os.ReadFile(record)
	if strings.TrimSpace(string(bytes)) != "32768" {
		t.Fatalf("argv bytes=%q", bytes)
	}
}

func TestDecisionTransportBoundsAndUsage(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "fixture-key")
	for _, usage := range []bool{false, true} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["max_tokens"] != float64(512) {
				t.Error("decision output cap missing")
			}
			messages, ok := body["messages"].([]any)
			if !ok || len(messages) != 2 || messages[0].(map[string]any)["role"] != "system" {
				t.Error("decision system contract missing")
			}
			response := map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": `{"action":"complete"}`}}}}
			if usage {
				response["usage"] = map[string]int{"prompt_tokens": 31, "completion_tokens": 7}
				response["model"] = "fixture-model-2026"
			}
			_ = json.NewEncoder(w).Encode(response)
		}))
		p := HTTPProvider{name: "openai", baseURL: server.URL, timeout: time.Second}
		got, err := p.CompleteDecision(context.Background(), "finite controls", "fixture-model", 512)
		server.Close()
		if err != nil || got.UsageAvailable != usage || usage && (got.InputTokens != 31 || got.OutputTokens != 7) {
			t.Fatal("decision transport usage mismatch")
		}
		// One request, no retries; the model only when the response names it.
		if !got.RequestsAvailable || got.Requests != 1 || usage && got.Model != "fixture-model-2026" || !usage && got.Model != "" {
			t.Fatalf("decision transport reported %d requests (known %v), model %q", got.Requests, got.RequestsAvailable, got.Model)
		}
	}
}

func TestDecisionTransportCancellation(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "fixture-key")
	entered, stopped := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Consume the body so the server can observe client disconnect reliably.
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		close(entered)
		<-r.Context().Done()
		close(stopped)
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan error, 1)
	go func() {
		_, err := (HTTPProvider{name: "openai", baseURL: server.URL, timeout: time.Second}).CompleteDecision(ctx, "controls", "fixture-model", 512)
		finished <- err
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("request not started")
	}
	cancel()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("cancellation not propagated")
		}
	case <-time.After(time.Second):
		t.Fatal("provider remained blocked")
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("HTTP request not canceled")
	}
}

// fakeLoginCLI behaves like `claude -p` resolving a subscription login: it
// answers only when USER is present and otherwise reports the logged-out state
// on stdout with exit 1, as Claude Code does.
func fakeLoginCLI(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture; Windows process ownership is tested separately")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\n[ -n \"$USER\" ] || { echo 'Not logged in · Please run /login'; exit 1; }\necho \"key=${ANTHROPIC_API_KEY:-absent} user=$USER\"\ncat\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestCLIProviderFindsSubscriptionLoginWithoutCredentials(t *testing.T) {
	fakeLoginCLI(t)
	t.Setenv("USER", "tester")
	t.Setenv("ANTHROPIC_API_KEY", "must-not-reach-the-cli")
	got, err := (CLIProvider{name: "claude", timeout: cliTestTimeout}).Complete(context.Background(), "prompt", "")
	if err != nil || got != "key=absent user=tester\nprompt" {
		t.Fatalf("got=%q err=%v", got, err)
	}
}

func TestCLIProviderReportsWhyTheCallFailed(t *testing.T) {
	fakeLoginCLI(t)
	t.Setenv("USER", "")
	_, err := (CLIProvider{name: "claude", timeout: cliTestTimeout}).Complete(context.Background(), "secret prompt", "")
	var callErr *CallError
	if !errors.As(err, &callErr) || callErr.ExitCode != 1 || callErr.Diagnostic != "Not logged in · Please run /login" {
		t.Fatalf("err=%#v", err)
	}
	if want := "claude provider failed (exit 1): Not logged in · Please run /login"; err.Error() != want || strings.Contains(err.Error(), "secret") {
		t.Fatalf("message=%q", err.Error())
	}
}

func TestCLIProviderNamesAMissingBinary(t *testing.T) {
	// A named provider whose CLI is not installed prints nothing at all; the
	// failure must still say why instead of an empty diagnostic.
	t.Setenv("PATH", t.TempDir())
	_, err := (CLIProvider{name: "claude", timeout: cliTestTimeout}).Complete(context.Background(), "prompt", "")
	var callErr *CallError
	if !errors.As(err, &callErr) || callErr.Diagnostic != "claude CLI was not found on PATH" {
		t.Fatalf("err=%#v", err)
	}
	if want := "claude provider failed: claude CLI was not found on PATH"; err.Error() != want {
		t.Fatalf("message=%q", err.Error())
	}
}

func TestTruncateCutsOnRuneBoundaries(t *testing.T) {
	// 3-byte runes: a byte cut at the limit would split one; the cut must
	// back up so prompts and reasons stay valid UTF-8.
	text := strings.Repeat("€", 100)
	got := truncate(text, 130)
	if len(got) != 129 || !utf8.ValidString(got) {
		t.Fatalf("truncate produced %d bytes, valid=%v", len(got), utf8.ValidString(got))
	}
	if got := truncate("short", 130); got != "short" {
		t.Fatalf("short text changed: %q", got)
	}
}

func TestCLIDiagnosticIsBoundedRedactedAndPlain(t *testing.T) {
	if got := cliDiagnostic("one\x1b]8;;https://example.invalid\x07two\x1b]8;;\x1b\\\nthree\r\x07\t\x7f\u009cfour"); got != "onetwo | threefour" {
		t.Error("the provider diagnostic retained a terminal sequence or control character")
	}
	raw := "\x1b[31mstarting\x1b[0m\n\nfailed: token=abc123 at https://u:pw@proxy.example\n" + strings.Repeat("é", 400)
	got := cliDiagnostic(raw)
	if strings.Contains(got, "abc123") || strings.Contains(got, "pw@") || strings.Contains(got, "\x1b") || strings.Contains(got, "\n") {
		t.Fatalf("diagnostic leaked or kept formatting: %q", got)
	}
	if len(got) > maxDiagnosticText+len("…") || !strings.HasPrefix(got, "…") || !utf8.ValidString(got) {
		t.Fatalf("diagnostic not bounded on a rune boundary: %d bytes", len(got))
	}
	if short := cliDiagnostic("line one\n  line two  \n"); short != "line one | line two" {
		t.Fatalf("short=%q", short)
	}
}

func TestCodexAndOpenCodeFindFileLoginsWithoutCredentials(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture; Windows process ownership is tested separately")
	}
	dir := t.TempDir()
	// Each fake answers only when its login location reached it and no API key
	// did, as a subscription login requires.
	for name, location := range map[string]string{"codex": "CODEX_HOME", "opencode": "XDG_DATA_HOME"} {
		script := "#!/bin/sh\n[ -n \"$" + location + "\" ] && [ -z \"$OPENAI_API_KEY\" ] || { echo 'ERROR: unexpected status 401 Unauthorized' >&2; exit 1; }\necho answered\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("OPENAI_API_KEY", "must-not-reach-the-cli")
	t.Setenv("CODEX_HOME", filepath.Join(dir, "codex-home"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	for _, name := range []string{"codex", "opencode"} {
		if got, err := (CLIProvider{name: name, timeout: cliTestTimeout}).Complete(context.Background(), "prompt", ""); err != nil || got != "answered\n" {
			t.Fatalf("%s got=%q err=%v", name, got, err)
		}
	}
	t.Setenv("CODEX_HOME", "")
	_, err := (CLIProvider{name: "codex", timeout: cliTestTimeout}).Complete(context.Background(), "prompt", "")
	if err == nil || err.Error() != "codex provider failed (exit 1): ERROR: unexpected status 401 Unauthorized" {
		t.Fatalf("logged-out codex err=%v", err)
	}
}

func TestDescribeNamesHowEachProviderIsReached(t *testing.T) {
	cli := CLIProvider{name: "claude"}
	api := httpProvider("anthropic", "", time.Second)
	for provider, want := range map[Provider]string{
		cli: "claude (CLI, its own login)",
		api: "anthropic (API key ANTHROPIC_API_KEY)",
		fallbackProvider{primary: cli, fallback: api}: "claude (CLI, its own login), then anthropic (API key ANTHROPIC_API_KEY) if the CLI fails",
	} {
		if got := Describe(provider); got != want {
			t.Errorf("Describe = %q, want %q", got, want)
		}
	}
	if got := Describe(nil); got != "none (offline Tier 1 only)" {
		t.Errorf("Describe(nil) = %q", got)
	}
}

func TestAutoDetectOffUsesOnlyANamedProvider(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("NINELIVES_PROVIDER", "")
	t.Setenv("OPENAI_API_KEY", "test-key")
	t.Setenv("NINELIVES_AUTODETECT_PROVIDER", "off")
	if provider, err := Resolve(Options{}); !errors.Is(err, ErrAutoDetectOff) || provider != nil {
		t.Fatalf("auto-detected with the setting off: %v %v", provider, err)
	}
	// A named CLI still works, without the unnamed API-key fallback.
	provider, err := Resolve(Options{Name: "claude"})
	if _, cli := provider.(CLIProvider); err != nil || !cli {
		t.Fatalf("named provider: %#v %v", provider, err)
	}
	t.Setenv("NINELIVES_AUTODETECT_PROVIDER", "")
	if provider, err := Resolve(Options{Name: "claude"}); err != nil || Describe(provider) != "claude (CLI, its own login), then openai (API key OPENAI_API_KEY) if the CLI fails" {
		t.Fatalf("default keeps the fallback: %v %v", Describe(provider), err)
	}
	t.Setenv("NINELIVES_AUTODETECT_PROVIDER", "maybe")
	if _, err := Resolve(Options{Name: "claude"}); err == nil {
		t.Fatal("invalid setting accepted")
	}
}

func TestDecisionTransportPreservesUsageWithoutAnAnswer(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "fixture-key")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"usage":{"prompt_tokens":42,"completion_tokens":6},"model":"fixture-version","content":{"private":"fixture-response"}}`))
	}))
	defer server.Close()
	p := HTTPProvider{name: "openai", baseURL: server.URL + "/fixture-path?fixture=value", model: "fixture-default", timeout: time.Second}
	host, model := p.DecisionDestination("")
	if host != "127.0.0.1" || model != "fixture-default" {
		t.Fatal("routing metadata must contain only the host and model")
	}
	completion, err := p.CompleteDecision(context.Background(), "private-fixture-prompt", "", 512)
	if err == nil || completion.Text != "" || !completion.UsageAvailable || completion.InputTokens != 42 ||
		completion.OutputTokens != 6 || !completion.RequestsAvailable || completion.Requests != 1 || completion.Model != "fixture-version" {
		t.Fatal("known usage from an unusable answer was discarded")
	}
}
