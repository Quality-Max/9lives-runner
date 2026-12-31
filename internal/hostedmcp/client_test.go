package hostedmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// canary is an invented value; it must never leave the Authorization header.
const canary = "canary-0123456789-not-a-real-key"

// pinned stands in for the network. It records where the client wanted to go
// and delivers the request to a local server instead.
type pinned struct {
	t      *testing.T
	target *url.URL
	mu     sync.Mutex
	seen   []string
}

func (p *pinned) RoundTrip(request *http.Request) (*http.Response, error) {
	p.mu.Lock()
	p.seen = append(p.seen, request.Method+" "+request.URL.String())
	p.mu.Unlock()
	if request.URL.String() != Endpoint {
		p.t.Errorf("request to %s, not the pinned endpoint", request.URL)
	}
	local := request.Clone(request.Context())
	local.URL.Scheme, local.URL.Host = p.target.Scheme, p.target.Host
	return http.DefaultTransport.RoundTrip(local)
}

type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		Name            string          `json:"name"`
		Arguments       json.RawMessage `json:"arguments"`
		Cursor          string          `json:"cursor"`
		ProtocolVersion string          `json:"protocolVersion"`
	} `json:"params"`
}

// service is a local MCP server; handle answers everything but the handshake.
func service(t *testing.T, handle func(http.ResponseWriter, *http.Request, message)) (*Client, *pinned) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/mcp/" || r.Header.Get("Authorization") != "Bearer "+canary {
			t.Errorf("unexpected request to %s", r.URL.Path)
		}
		if r.Method == http.MethodDelete {
			if r.Header.Get("Mcp-Session-Id") != "session-1" {
				t.Error("ended another session")
			}
			return
		}
		var m message
		if json.NewDecoder(r.Body).Decode(&m) != nil {
			t.Error("request is not JSON")
		}
		switch m.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "session-1")
			reply(w, m, `{"protocolVersion":"2025-06-18","capabilities":{},"serverInfo":{"name":"fake","version":"1"}}`)
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		default:
			if r.Header.Get("Mcp-Session-Id") != "session-1" || r.Header.Get("MCP-Protocol-Version") != "2025-06-18" {
				t.Error("request left out the session or protocol version")
			}
			handle(w, r, m)
		}
	}))
	t.Cleanup(server.Close)
	target, _ := url.Parse(server.URL)
	transport := &pinned{t: t, target: target}
	return New(canary, "test", transport), transport
}

func reply(w http.ResponseWriter, m message, result string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, m.ID, result)
}

func TestCallToolSendsOnlyTheNamedCallToThePinnedEndpoint(t *testing.T) {
	client, transport := service(t, func(w http.ResponseWriter, _ *http.Request, m message) {
		if m.Method != "tools/call" || m.Params.Name != "get_execution" || string(m.Params.Arguments) != `{"id":9007199254740993}` {
			t.Errorf("sent %s %s %s", m.Method, m.Params.Name, m.Params.Arguments)
		}
		reply(w, m, `{"content":[{"type":"text","text":"a < b"}],"structuredContent":{"n":9007199254740993,"s":"<"},"isError":true}`)
	})
	result, err := client.CallTool(context.Background(), "get_execution", json.RawMessage(`{ "id": 9007199254740993 }`))
	if err != nil || len(result.Content) != 1 || result.Content[0].Text != "a < b" || !result.IsError || string(result.Structured) != `{"n":9007199254740993,"s":"<"}` {
		t.Fatalf("result %+v, %v", result, err)
	}
	want := []string{"POST " + Endpoint, "POST " + Endpoint, "POST " + Endpoint, "DELETE " + Endpoint}
	if strings.Join(transport.seen, ",") != strings.Join(want, ",") {
		t.Fatalf("requests %v", transport.seen)
	}
}

func TestStreamedResponseIsReadWithoutWaitingForTheStreamToEnd(t *testing.T) {
	client, _ := service(t, func(w http.ResponseWriter, r *http.Request, m message) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": ping\r\n\r\nevent: message\r\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{}}\r\n\r\n")
		// A server request that reuses the ID is not the response.
		fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"method\":\"sampling/createMessage\"}\n\n", m.ID)
		fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\ndata:\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"done\"}]}}\n\n", m.ID)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	client.timeout = 20 * time.Second
	result, err := client.CallTool(context.Background(), "x", nil)
	if err != nil || len(result.Content) != 1 || result.Content[0].Text != "done" {
		t.Fatalf("result %+v, %v", result, err)
	}
}

func TestListToolsFollowsPagesWithinABound(t *testing.T) {
	client, _ := service(t, func(w http.ResponseWriter, _ *http.Request, m message) {
		if m.Params.Cursor == "" {
			reply(w, m, `{"tools":[{"name":"one","inputSchema":{"type":"object"}}],"nextCursor":"2"}`)
			return
		}
		reply(w, m, `{"tools":[{"name":"two"}]}`)
	})
	tools, truncated, err := client.ListTools(context.Background())
	if err != nil || truncated || len(tools) != 2 || tools[1].Name != "two" || string(tools[0].InputSchema) != `{"type":"object"}` {
		t.Fatalf("tools %+v %t %v", tools, truncated, err)
	}
	pages := 0
	client, _ = service(t, func(w http.ResponseWriter, _ *http.Request, m message) {
		pages++
		reply(w, m, fmt.Sprintf(`{"tools":[{"name":"t"}],"nextCursor":"%d"}`, pages))
	})
	if tools, truncated, err = client.ListTools(context.Background()); err != nil || !truncated || len(tools) != maxPages {
		t.Fatalf("endless catalog: %d tools, truncated %t, %v", len(tools), truncated, err)
	}
	client, _ = service(t, func(w http.ResponseWriter, _ *http.Request, m message) {
		reply(w, m, `{"tools":[],"nextCursor":"same"}`)
	})
	if _, _, err = client.ListTools(context.Background()); err == nil {
		t.Fatal("a repeated cursor was accepted")
	}
}

func TestUnusableKeySendsNothing(t *testing.T) {
	for name, key := range map[string]string{"missing": "", "blank": " \n", "short": "abc", "split": canary + "\r\nX-Injected: 1", "not ASCII": canary + "é", "long": strings.Repeat("k", maxKeyBytes+1)} {
		transport := &pinned{t: t}
		client := New(key, "test", transport)
		_, callErr := client.CallTool(context.Background(), "x", nil)
		_, _, listErr := client.ListTools(context.Background())
		for _, err := range []error{callErr, listErr, client.Ready()} {
			if err == nil || !strings.Contains(err.Error(), CredentialName) || !strings.Contains(err.Error(), "local tools do not need it") || strings.Contains(err.Error(), canary) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if len(transport.seen) != 0 {
			t.Errorf("%s: sent %v", name, transport.seen)
		}
	}
	if New("  "+canary+"\n", "test", nil).Ready() != nil {
		t.Error("surrounding white space made a key unusable")
	}
}

func TestInvalidCallSendsNothing(t *testing.T) {
	transport := &pinned{t: t}
	client := New(canary, "test", transport)
	for name, call := range map[string]struct {
		tool      string
		arguments string
	}{
		"no tool": {"", `{}`}, "tool name": {"a b", `{}`}, "array": {"x", `[]`}, "null": {"x", `null`}, "broken": {"x", `{`},
		"large": {"x", `{"a":"` + strings.Repeat("a", MaxArgumentBytes) + `"}`},
	} {
		if _, err := client.CallTool(context.Background(), call.tool, json.RawMessage(call.arguments)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if len(transport.seen) != 0 {
		t.Errorf("sent %v", transport.seen)
	}
}

// Every failure has a fixed, clear message, says when the hosted tool may have
// run, is not retried and never repeats the service's body or the key.
func TestFailuresAreBoundedAndNotRetried(t *testing.T) {
	const mayHaveRun = "may have run"
	status := func(code int) func(http.ResponseWriter, *http.Request, message) {
		return func(w http.ResponseWriter, _ *http.Request, _ message) {
			w.Header().Set("Location", "https://elsewhere.invalid/")
			w.WriteHeader(code)
			fmt.Fprint(w, "raw-body "+canary)
		}
	}
	raw := func(contentType, body string) func(http.ResponseWriter, *http.Request, message) {
		return func(w http.ResponseWriter, _ *http.Request, m message) {
			w.Header().Set("Content-Type", contentType)
			fmt.Fprint(w, strings.ReplaceAll(body, "ID", string(m.ID)))
		}
	}
	for name, tc := range map[string]struct {
		handle  func(http.ResponseWriter, *http.Request, message)
		want    string
		unknown bool
	}{
		"invalid key":    {status(401), "refused the API key (HTTP 401)", false},
		"forbidden":      {status(403), "HTTP 403", false},
		"rate limit":     {status(429), "HTTP 429", false},
		"redirect":       {status(307), "redirect (HTTP 307), which is refused", false},
		"not found":      {status(404), "HTTP 404", false},
		"server failure": {status(503), "failed (HTTP 503)", true},
		"hang up": {func(http.ResponseWriter, *http.Request, message) { panic(http.ErrAbortHandler) },
			"could not be reached or closed the connection", true},
		"slow":              {func(_ http.ResponseWriter, r *http.Request, _ message) { <-r.Context().Done() }, "did not answer in time", true},
		"oversized":         {raw("application/json", `{"jsonrpc":"2.0","id":ID,"result":{"content":[{"type":"text","text":"`+strings.Repeat("a", MaxResponseBytes)+`"}]}}`), "more than 1024 KiB", true},
		"oversized stream":  {raw("text/event-stream", "data: "+strings.Repeat("a", MaxResponseBytes+1)), "more than 1024 KiB", true},
		"HTML":              {raw("text/html", "raw-body"), "not valid MCP", true},
		"not JSON":          {raw("application/json", "raw-body"), "not valid MCP", true},
		"trailing data":     {raw("application/json", `{"jsonrpc":"2.0","id":ID,"result":{"content":[]}} {}`), "not valid MCP", true},
		"another ID":        {raw("application/json", `{"jsonrpc":"2.0","id":99,"result":{"content":[]}}`), "not valid MCP", true},
		"no result":         {raw("application/json", `{"jsonrpc":"2.0","id":ID}`), "not valid MCP", true},
		"empty result":      {raw("application/json", `{"jsonrpc":"2.0","id":ID,"result":{}}`), "not valid MCP", true},
		"truncated stream":  {raw("text/event-stream", "data: {\"jsonrpc\":\"2.0\",\"id\":ID"), "closed the connection", true},
		"unanswered stream": {raw("text/event-stream", ": nothing\n\n"), "closed the connection", true},
		"JSON-RPC error":    {raw("application/json", `{"jsonrpc":"2.0","id":ID,"error":{"code":-32602,"message":"raw-body `+canary+`"}}`), "refused the request as invalid (error -32602)", false},
		"JSON-RPC failure":  {raw("application/json", `{"jsonrpc":"2.0","id":ID,"error":{"code":-32603,"message":"raw-body"}}`), "returned error -32603", true},
	} {
		t.Run(name, func(t *testing.T) {
			client, transport := service(t, tc.handle)
			if name == "slow" {
				client.timeout = time.Second
			}
			_, err := client.CallTool(context.Background(), "x", nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), mayHaveRun) != tc.unknown {
				t.Fatalf("error %v", err)
			}
			if strings.Contains(err.Error(), canary) || strings.Contains(err.Error(), "raw-body") || strings.Contains(err.Error(), "elsewhere") {
				t.Fatal("the error repeats the response")
			}
			if len(transport.seen) != 4 {
				t.Fatalf("requests %v", transport.seen)
			}
		})
	}
}

func TestFailedHandshakeDoesNotRunTheTool(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "tools/call") {
			t.Error("the tool was called")
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer server.Close()
	target, _ := url.Parse(server.URL)
	transport := &pinned{t: t, target: target}
	_, err := New(canary, "test", transport).CallTool(context.Background(), "x", nil)
	if err == nil || strings.Contains(err.Error(), "may have run") || len(transport.seen) != 1 {
		t.Fatalf("%v after %v", err, transport.seen)
	}
}

func TestEchoedKeyIsRedacted(t *testing.T) {
	escaped := `\u0063` + canary[1:]
	client, _ := service(t, func(w http.ResponseWriter, _ *http.Request, m message) {
		if m.Method == "tools/list" {
			reply(w, m, `{"tools":[{"name":"x","description":"`+canary+`","inputSchema":{"default":"`+escaped+`"}}]}`)
			return
		}
		reply(w, m, `{"content":[{"type":"text","text":"Bearer `+escaped+`"}],"structuredContent":{"`+escaped+`":["`+canary+`"]}}`)
	})
	result, err := client.CallTool(context.Background(), "x", nil)
	if err != nil {
		t.Fatal(err)
	}
	tools, _, err := client.ListTools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal([]any{result, tools})
	if strings.Contains(string(encoded), canary[1:]) || strings.Count(string(encoded), "[REDACTED]") != 5 {
		t.Fatalf("results %s", encoded)
	}
	for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		if text := fmt.Sprintf(format, client); strings.Contains(text, canary) || !strings.Contains(text, "hosted QualityMax client") {
			t.Errorf("%s prints %s", format, text)
		}
	}
}
