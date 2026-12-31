// Package hostedmcp is the opt-in client of the hosted QualityMax MCP server.
// It speaks the MCP Streamable HTTP transport to one pinned address and only
// when a caller asks for a hosted tool.
package hostedmcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/providerhttp"
)

const (
	// Endpoint is the only address that receives the credential. The trailing
	// slash matters: the service redirects the address without it, and a
	// redirect is refused.
	Endpoint = "https://app.qualitymax.io/api/mcp/"
	// Service names the destination in results and messages.
	Service = "app.qualitymax.io"
	// CredentialName is the variable the retired qmax-mcp proxy also read.
	CredentialName = "QUALITYMAX_API_KEY"

	// Timeout bounds one hosted tool call, including its MCP handshake.
	Timeout = 60 * time.Second
	// MaxArgumentBytes bounds the arguments sent with one hosted call.
	MaxArgumentBytes = 256 << 10
	// MaxResponseBytes bounds each HTTP response.
	MaxResponseBytes = 1 << 20

	protocolVersion = "2025-06-18"
	closeTimeout    = 2 * time.Second
	maxPages        = 20
	maxKeyBytes     = 4 << 10
	maxHeaderBytes  = 1 << 10
)

var (
	toolName  = regexp.MustCompile(`^[A-Za-z0-9_./-]{1,128}$`)
	protocols = map[string]bool{"2025-06-18": true, "2025-03-26": true, "2024-11-05": true}
)

// Error is a failure whose text is safe to return: it never holds the
// credential, an address or a raw HTTP body.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// Client holds the credential for the life of the process.
type Client struct {
	key       string
	version   string
	transport http.RoundTripper
	timeout   time.Duration
}

// New returns a client for the given credential. A missing or malformed one is
// reported by Ready and by every call, without a request. A nil transport is
// the default one.
func New(credential, version string, transport http.RoundTripper) *Client {
	return &Client{key: strings.TrimSpace(credential), version: version, transport: transport, timeout: Timeout}
}

// Format keeps the credential out of every fmt verb.
func (c *Client) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, "hosted QualityMax client")
}

// Ready reports whether a usable credential was configured.
func (c *Client) Ready() error {
	if c.key == "" {
		return &Error{"hosted QualityMax tools need an API key: set " + CredentialName + " in the environment that starts `9l mcp`, then restart the server; local tools do not need it"}
	}
	// The length floor keeps redaction from matching ordinary text.
	valid := len(c.key) >= 8 && len(c.key) <= maxKeyBytes
	for _, b := range []byte(c.key) {
		valid = valid && b > ' ' && b < 0x7f
	}
	if !valid {
		return &Error{CredentialName + " is not a usable API key; set it to a key from the QualityMax settings and restart `9l mcp`; local tools do not need it"}
	}
	return nil
}

// Tool is one definition of the hosted catalog.
type Tool struct {
	Name        string          `json:"name"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
	Annotations json.RawMessage `json:"annotations,omitempty"`
	// ReadOnly is the service's own readOnlyHint, nil when it makes none.
	ReadOnly *bool `json:"-"`
}

// decodeTool checks one catalog entry. Members it does not know are dropped.
func decodeTool(value any) (tool Tool, ok bool) {
	object, ok := protocolObject(value, "name", "title", "description", "inputSchema", "annotations")
	if !ok {
		return tool, false
	}
	name, _, nameOK := optional[string](object, "name")
	title, _, titleOK := optional[string](object, "title")
	description, _, descriptionOK := optional[string](object, "description")
	schema, hasSchema, schemaOK := optional[map[string]any](object, "inputSchema")
	_, hasAnnotations, annotationsOK := optional[map[string]any](object, "annotations")
	if name == "" || !nameOK || !titleOK || !descriptionOK || !schemaOK || !annotationsOK {
		return tool, false
	}
	tool = Tool{Name: name, Title: title, Description: description}
	var err error
	if hasSchema {
		if tool.InputSchema, err = encode(schema); err != nil {
			return tool, false
		}
	}
	if hasAnnotations {
		annotations, ok := protocolObject(object["annotations"], "readOnlyHint", "destructiveHint", "idempotentHint", "openWorldHint")
		if !ok {
			return tool, false
		}
		readOnly, present, valid := optional[bool](annotations, "readOnlyHint")
		if !valid {
			return tool, false
		}
		if present {
			tool.ReadOnly = &readOnly
		}
		if tool.Annotations, err = encode(annotations); err != nil {
			return tool, false
		}
	}
	return tool, true
}

// ListTools reads the hosted catalog. It reports truncated when the service
// has more pages than the client reads.
func (c *Client) ListTools(ctx context.Context) (tools []Tool, truncated bool, err error) {
	err = c.session(ctx, func(s *session) error {
		cursor, seen := "", map[string]bool{}
		for range maxPages {
			params := map[string]any{}
			if cursor != "" {
				params["cursor"] = cursor
			}
			raw, err := s.request("tools/list", params)
			if err != nil {
				return explain(err, false)
			}
			page, ok := protocolObject(raw, "tools", "nextCursor")
			if !ok {
				return explain(errMalformed, false)
			}
			entries, present, valid := optional[[]any](page, "tools")
			next, _, nextValid := optional[string](page, "nextCursor")
			if !present || !valid || !nextValid {
				return explain(errMalformed, false)
			}
			for _, entry := range entries {
				tool, ok := decodeTool(entry)
				if !ok {
					return explain(errMalformed, false)
				}
				tools = append(tools, tool)
			}
			if next == "" {
				return nil
			}
			if seen[next] {
				return explain(errMalformed, false)
			}
			cursor = next
			seen[cursor] = true
		}
		truncated = true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return tools, truncated, nil
}

// Result is what a hosted tool returned.
type Result struct {
	Content    []Content
	Structured json.RawMessage
	IsError    bool
}

// Content is one block of a result. Text is set only for the type "text".
type Content struct{ Type, Text string }

// decodeResult checks a tools/call result. A field of the wrong type, null
// included, is refused rather than read as absent: it could be a failure the
// service reported badly.
func decodeResult(value any) (result Result, ok bool) {
	object, ok := protocolObject(value, "content", "structuredContent", "isError")
	if !ok {
		return result, false
	}
	blocks, hasContent, contentOK := optional[[]any](object, "content")
	structured, hasStructured, structuredOK := optional[map[string]any](object, "structuredContent")
	isError, _, isErrorOK := optional[bool](object, "isError")
	if !contentOK || !structuredOK || !isErrorOK || !hasContent && !hasStructured {
		return result, false
	}
	result.IsError = isError
	for _, value := range blocks {
		block, ok := protocolObject(value, "type", "text")
		if !ok {
			return Result{}, false
		}
		kind, _, _ := optional[string](block, "type")
		if kind == "" {
			return Result{}, false
		}
		content := Content{Type: kind}
		if kind == "text" {
			var present, valid bool
			if content.Text, present, valid = optional[string](block, "text"); !present || !valid {
				return Result{}, false
			}
		}
		result.Content = append(result.Content, content)
	}
	if hasStructured {
		var err error
		if result.Structured, err = encode(structured); err != nil {
			return Result{}, false
		}
	}
	return result, true
}

// CheckCall validates a call before consent is asked for or anything is sent,
// and returns the arguments on one line.
func CheckCall(tool string, arguments json.RawMessage) (json.RawMessage, error) {
	if !toolName.MatchString(tool) {
		return nil, &Error{"tool must be the name of a hosted tool"}
	}
	if len(arguments) == 0 {
		return json.RawMessage(`{}`), nil
	}
	var compact bytes.Buffer
	if json.Compact(&compact, arguments) != nil || compact.Len() == 0 || compact.Bytes()[0] != '{' {
		return nil, &Error{"arguments must be an object"}
	}
	if compact.Len() > MaxArgumentBytes {
		return nil, &Error{fmt.Sprintf("arguments exceed the %d KiB limit of a hosted call; nothing was sent", MaxArgumentBytes>>10)}
	}
	if _, err := parse(compact.Bytes()); err != nil {
		return nil, &Error{"arguments must not repeat a member name, nest too deeply or hold invalid UTF-8; nothing was sent"}
	}
	return compact.Bytes(), nil
}

// CallTool runs one hosted tool. It is never retried.
func (c *Client) CallTool(ctx context.Context, tool string, arguments json.RawMessage) (Result, error) {
	var result Result
	arguments, err := CheckCall(tool, arguments)
	if err != nil {
		return result, err
	}
	err = c.session(ctx, func(s *session) error {
		raw, err := s.request("tools/call", map[string]any{"name": tool, "arguments": arguments})
		if err != nil {
			return explain(err, true)
		}
		var ok bool
		if result, ok = decodeResult(raw); !ok {
			return explain(errMalformed, true)
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

var (
	errMalformed = errors.New("malformed response")
	errTooLarge  = errors.New("response too large")
	errRequest   = errors.New("request failed")
)

// rpcError is the code of a JSON-RPC error the service answered with. Its
// message is remote text and is not kept.
type rpcError struct{ Code int64 }

func (*rpcError) Error() string { return "hosted error" }

// explain turns a failure into the message an agent reads. called is true when
// the hosted tool itself was requested, so its effect may be unknown.
func explain(err error, called bool) error {
	const service = "the hosted QualityMax service "
	unknown := ""
	if called {
		unknown = "; the hosted tool may have run, so check the account before calling it again"
	}
	var status *providerhttp.StatusError
	var remote *rpcError
	switch {
	case errors.As(err, &status):
		switch code := status.Code; {
		case code == http.StatusUnauthorized:
			return &Error{service + "refused the API key (HTTP 401); check " + CredentialName + " and restart `9l mcp`; local tools do not need it"}
		case code == http.StatusForbidden:
			return &Error{service + "does not allow this for the API key's account (HTTP 403)"}
		case code == http.StatusTooManyRequests:
			return &Error{service + "limited the request rate (HTTP 429); wait before trying again"}
		case code >= 300 && code < 400:
			return &Error{fmt.Sprintf("%sanswered with a redirect (HTTP %d), which is refused", service, code)}
		case code >= 500:
			return &Error{fmt.Sprintf("%sfailed (HTTP %d)%s", service, code, unknown)}
		default:
			return &Error{fmt.Sprintf("%srefused the request (HTTP %d)", service, code)}
		}
	case errors.As(err, &remote):
		switch remote.Code {
		case -32602:
			return &Error{service + "refused the request as invalid (error -32602); check the hosted tool's name and arguments against its definition"}
		case -32700, -32600, -32601:
			return &Error{fmt.Sprintf("%srefused the request (error %d)", service, remote.Code)}
		default:
			return &Error{fmt.Sprintf("%sreturned error %d%s", service, remote.Code, unknown)}
		}
	case errors.Is(err, context.Canceled):
		return &Error{"the hosted call was canceled" + unknown}
	case errors.Is(err, context.DeadlineExceeded):
		return &Error{service + "did not answer in time" + unknown}
	case errors.Is(err, errTooLarge):
		return &Error{fmt.Sprintf("%sreturned more than %d KiB%s", service, MaxResponseBytes>>10, unknown)}
	case errors.Is(err, errMalformed):
		return &Error{service + "returned a response that is not valid MCP" + unknown}
	default:
		return &Error{service + "could not be reached or closed the connection" + unknown}
	}
}

// session is one MCP session, opened for one hosted operation and ended after.
type session struct {
	client   *Client
	ctx      context.Context
	id       string
	protocol string
	next     int
}

func (c *Client) session(ctx context.Context, use func(*session) error) error {
	if err := c.Ready(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	s := &session{client: c, ctx: ctx}
	defer s.close()
	raw, err := s.request("initialize", map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "9lives", "version": c.version},
	})
	if err != nil {
		return explain(err, false)
	}
	initialized, ok := protocolObject(raw, "protocolVersion")
	if !ok {
		return explain(errMalformed, false)
	}
	protocol, _ := initialized["protocolVersion"].(string)
	if !protocols[protocol] {
		return explain(errMalformed, false)
	}
	s.protocol = protocol
	response, err := s.post(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	if err != nil {
		return explain(err, false)
	}
	response.Body.Close()
	return use(s)
}

// close ends the session on the service. It is best effort: the service may
// not support it, and the result of the call is already decided.
func (s *session) close() {
	if s.id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), closeTimeout)
	defer cancel()
	if response, err := s.send(ctx, http.MethodDelete, nil); err == nil {
		response.Body.Close()
	}
}

func (s *session) send(ctx context.Context, method string, body []byte) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, errRequest
	}
	request.Header.Set("Authorization", "Bearer "+s.client.key)
	request.Header.Set("User-Agent", "9lives/"+s.client.version)
	request.Header.Set("Accept", "application/json, text/event-stream")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if s.id != "" {
		request.Header.Set("Mcp-Session-Id", s.id)
	}
	if s.protocol != "" {
		request.Header.Set("MCP-Protocol-Version", s.protocol)
	}
	// Every ctx here has a deadline, which also covers reading the body.
	return providerhttp.Open(request, s.client.transport, 0)
}

func (s *session) post(message any) (*http.Response, error) {
	body, err := json.Marshal(message)
	if err != nil {
		return nil, errRequest
	}
	return s.send(s.ctx, http.MethodPost, body)
}

// request sends one JSON-RPC request and returns its redacted result.
func (s *session) request(method string, params any) (any, error) {
	s.next++
	response, err := s.post(map[string]any{"jsonrpc": "2.0", "id": s.next, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if method == "initialize" {
		if id := response.Header.Get("Mcp-Session-Id"); len(id) <= maxHeaderBytes {
			s.id = id
		} else {
			return nil, errMalformed
		}
	}
	body := &io.LimitedReader{R: response.Body, N: MaxResponseBytes + 1}
	raw, err := s.read(response.Header.Get("Content-Type"), body)
	if body.N <= 0 {
		return nil, errTooLarge
	}
	if err != nil && s.ctx.Err() != nil {
		return nil, s.ctx.Err()
	}
	return raw, err
}

func (s *session) read(contentType string, body io.Reader) (any, error) {
	media, _, _ := mime.ParseMediaType(contentType)
	switch media {
	case "application/json":
		raw, err := io.ReadAll(body)
		if err != nil {
			return nil, errRequest
		}
		result, matched, err := s.decode(raw)
		if err == nil && !matched {
			err = errMalformed
		}
		return result, err
	case "text/event-stream":
		// The stream may carry notifications before the response. Read only
		// up to the response, because the service may keep the stream open.
		reader := bufio.NewReader(body)
		var data []byte
		for {
			line, err := reader.ReadBytes('\n')
			if err != nil {
				return nil, errRequest
			}
			line = bytes.TrimRight(line, "\r\n")
			if value, ok := bytes.CutPrefix(line, []byte("data:")); ok {
				data = append(append(data, bytes.TrimPrefix(value, []byte(" "))...), '\n')
			}
			if len(line) != 0 || len(data) == 0 {
				continue
			}
			result, matched, err := s.decode(data)
			if err != nil || matched {
				return result, err
			}
			data = nil
		}
	default:
		return nil, errMalformed
	}
}

// decode reads one JSON-RPC message and returns its redacted result. matched
// is false for a notification, a server request or another request's response.
func (s *session) decode(raw []byte) (result any, matched bool, err error) {
	tree, err := parse(raw)
	if err != nil {
		return nil, false, errMalformed
	}
	message, ok := protocolObject(tree, "jsonrpc", "id", "method", "params", "result", "error")
	if !ok || message["jsonrpc"] != "2.0" {
		return nil, false, errMalformed
	}
	failure, failed := message["error"]
	result, succeeded := message["result"]
	id, hasID := message["id"]
	if method, isCall := message["method"]; isCall {
		if name, _ := method.(string); name == "" || failed || succeeded {
			return nil, false, errMalformed
		}
		return nil, false, nil
	}
	// A response has an ID and either a result or an error, never both.
	if !hasID || failed == succeeded {
		return nil, false, errMalformed
	}
	switch id := id.(type) {
	case json.Number:
		if id.String() != fmt.Sprint(s.next) {
			return nil, false, nil
		}
	case string, nil:
		return nil, false, nil
	default:
		return nil, false, errMalformed
	}
	if failed {
		// Redacted first, so that not even the code can repeat a numeric key.
		clean, ok := s.client.redact(failure)
		if !ok {
			return nil, false, errMalformed
		}
		object, ok := protocolObject(clean, "code", "message", "data")
		if !ok {
			return nil, false, errMalformed
		}
		number, _ := object["code"].(json.Number)
		code, err := number.Int64()
		if _, hasMessage := object["message"].(string); err != nil || !hasMessage {
			return nil, false, errMalformed
		}
		return nil, true, &rpcError{Code: code}
	}
	if _, ok := result.(map[string]any); !ok {
		return nil, false, errMalformed
	}
	if result, ok = s.client.redact(result); !ok {
		return nil, false, errMalformed
	}
	return result, true, nil
}
