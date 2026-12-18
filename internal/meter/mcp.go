package meter

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"
)

const (
	maxPendingCalls = 4096
	maxDefinitions  = 4096
)

// MCP meters one stdio MCP session from its two message streams. It counts
// what a host hands to the model: the server instructions, the tool
// definitions, each call's arguments and each result's text. The JSON-RPC
// envelope, notifications, pings and approval prompts reach no model and are
// not counted. A nil *MCP does nothing.
type MCP struct {
	label, command, session string
	sink                    func(Record)
	now                     func() time.Time

	mu          sync.Mutex
	pending     map[string]pendingCall
	order       []string
	definitions map[string]Count
}

type pendingCall struct {
	operation, tool string
	written         Count
	started         time.Time
}

// NewMCP returns a meter for one session. sink receives each record once and
// must accept concurrent calls.
func NewMCP(label, command string, sink func(Record)) *MCP {
	var id [8]byte
	_, _ = rand.Read(id[:])
	return &MCP{label: label, command: Name(command), session: hex.EncodeToString(id[:]), sink: sink, now: time.Now,
		pending: map[string]pendingCall{}, definitions: map[string]Count{}}
}

type mcpLine struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func parseLine(line []byte) (mcpLine, bool) {
	var message mcpLine
	line = bytes.TrimSpace(line)
	if len(line) == 0 || line[0] != '{' || json.Unmarshal(line, &message) != nil {
		return message, false
	}
	return message, true
}

// Client observes one line the host sent to the server.
func (m *MCP) Client(line []byte) {
	if m == nil {
		return
	}
	message, ok := parseLine(line)
	if !ok || len(message.ID) == 0 || string(message.ID) == "null" {
		return
	}
	call := pendingCall{operation: message.Method, started: m.now()}
	switch message.Method {
	case OperationInitialize, OperationToolsList:
	case OperationToolsCall:
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(message.Params, &params) != nil {
			return
		}
		var written Estimator
		written.WriteString(params.Name)
		written.WriteString(" ")
		_, _ = written.Write(params.Arguments)
		call.tool, call.written = Name(params.Name), written.Count()
	default:
		return
	}
	key := string(message.ID)
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, known := m.pending[key]; !known {
		// A call that is canceled never gets a response. Forget the oldest
		// such call rather than stop metering a long session.
		if len(m.order) >= maxPendingCalls {
			delete(m.pending, m.order[0])
			m.order = m.order[1:]
		}
		m.order = append(m.order, key)
	}
	m.pending[key] = call
}

// Server observes one line the server sent to the host.
func (m *MCP) Server(line []byte) {
	if m == nil {
		return
	}
	message, ok := parseLine(line)
	if !ok || message.Method != "" || len(message.ID) == 0 {
		return
	}
	key := string(message.ID)
	m.mu.Lock()
	call, known := m.pending[key]
	if known {
		delete(m.pending, key)
		for i, id := range m.order {
			if id == key {
				m.order = append(m.order[:i], m.order[i+1:]...)
				break
			}
		}
	}
	m.mu.Unlock()
	if !known {
		return
	}
	record := Record{Label: m.label, Surface: SurfaceMCP, Session: m.session, Command: m.command,
		Operation: call.operation, Tool: call.tool, Written: call.written}
	finished := m.now()
	if elapsed := finished.Sub(call.started).Milliseconds(); elapsed > 0 {
		record.DurationMs = elapsed
	}
	switch {
	case message.Error != nil:
		record.IsError, record.Read = true, EstimateString(message.Error.Message)
	case call.operation == OperationInitialize:
		var result struct {
			Instructions string `json:"instructions"`
		}
		_ = json.Unmarshal(message.Result, &result)
		record.Read = EstimateString(result.Instructions)
	case call.operation == OperationToolsList:
		record.Read, record.Tools = m.define(message.Result)
	default:
		readResult(message.Result, &record)
	}
	record.Stamp(finished)
	m.sink(record)
}

// Unparsed records a line that was too long to parse. The count covers the
// line as sent.
func (m *MCP) Unparsed(fromServer bool, count Count) {
	if m == nil {
		return
	}
	record := Record{Label: m.label, Surface: SurfaceMCP, Session: m.session, Command: m.command, Operation: OperationUnparsed}
	if fromServer {
		record.Read = count
	} else {
		record.Written = count
	}
	record.Stamp(m.now())
	m.sink(record)
}

// define merges one tools/list page into the session's definitions and
// returns their total, so a paged or repeated listing counts each tool once.
func (m *MCP) define(raw json.RawMessage) (Count, int) {
	var result struct {
		Tools []json.RawMessage `json:"tools"`
	}
	_ = json.Unmarshal(raw, &result)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, tool := range result.Tools {
		var named struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(tool, &named)
		if _, known := m.definitions[named.Name]; known || len(m.definitions) < maxDefinitions {
			m.definitions[named.Name] = Estimate(tool)
		}
	}
	var total Count
	for _, count := range m.definitions {
		total.add(count)
	}
	return total, len(m.definitions)
}

// readResult counts a tool result's text parts as decoded text. Without any
// text part it counts structuredContent as sent. Other parts are tallied as
// non-text.
func readResult(raw json.RawMessage, record *Record) {
	var result struct {
		Content []json.RawMessage `json:"content"`
		// Structured is what a host shows when a result has no text part.
		Structured json.RawMessage `json:"structuredContent"`
		IsError    bool            `json:"isError"`
	}
	_ = json.Unmarshal(raw, &result)
	record.IsError = result.IsError
	texts := 0
	for _, part := range result.Content {
		var item struct {
			Type string  `json:"type"`
			Text *string `json:"text"`
		}
		if json.Unmarshal(part, &item) == nil && item.Type == "text" && item.Text != nil {
			record.Read.add(EstimateString(*item.Text))
			texts++
			continue
		}
		if record.NonText == nil {
			record.NonText = &NonText{}
		}
		record.NonText.Items++
		record.NonText.Bytes += int64(len(part))
	}
	if texts == 0 && len(result.Structured) != 0 && string(result.Structured) != "null" {
		record.Read.add(Estimate(result.Structured))
	}
}
