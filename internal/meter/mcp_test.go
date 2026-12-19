package meter

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

type session struct {
	meter   *MCP
	records []Record
}

func newSession() *session {
	s := &session{}
	s.meter = NewMCP("9lives", "9l", func(record Record) { s.records = append(s.records, record) })
	clock := time.Unix(100, 0)
	s.meter.now = func() time.Time { clock = clock.Add(250 * time.Millisecond); return clock }
	return s
}

func (s *session) last(t *testing.T) Record {
	t.Helper()
	if len(s.records) == 0 {
		t.Fatal("no record")
	}
	record := s.records[len(s.records)-1]
	if !record.valid() {
		t.Fatalf("the meter produced a record its own ledger rejects: %+v", record)
	}
	return record
}

func response(id int, result any) []byte {
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	return raw
}

func TestMCPCountsInstructionsOnce(t *testing.T) {
	s := newSession()
	s.meter.Client([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientInfo":{"name":"host"}}}`))
	s.meter.Server(response(1, map[string]any{"instructions": "Run one spec.", "serverInfo": map[string]any{"name": "a long name that no model reads"}}))
	record := s.last(t)
	if record.Operation != OperationInitialize || record.Read != EstimateString("Run one spec.") || record.Written != (Count{}) {
		t.Fatalf("record = %+v", record)
	}
	if record.Surface != SurfaceMCP || record.Label != "9lives" || record.Command != "9l" || len(record.Session) != 16 || record.DurationMs != 250 {
		t.Fatalf("record identity = %+v", record)
	}
}

func TestMCPCountsEachToolDefinitionOnceAcrossPagesAndRelisting(t *testing.T) {
	s := newSession()
	tap := json.RawMessage(`{"name":"tap","description":"Tap a control.","inputSchema":{"type":"object"}}`)
	read := json.RawMessage(`{"name":"read","description":"Read the screen.","inputSchema":{"type":"object"}}`)
	s.meter.Client([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	s.meter.Server(response(1, map[string]any{"tools": []json.RawMessage{tap}, "nextCursor": "page-2"}))
	if first := s.last(t); first.Tools != 1 || first.Read != Estimate(tap) {
		t.Fatalf("first page = %+v", first)
	}
	s.meter.Client([]byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{"cursor":"page-2"}}`))
	s.meter.Server(response(2, map[string]any{"tools": []json.RawMessage{read}}))
	both := Estimate(tap)
	both.add(Estimate(read))
	if second := s.last(t); second.Tools != 2 || second.Read != both {
		t.Fatalf("second page = %+v, want %+v", second, both)
	}
	s.meter.Client([]byte(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`))
	s.meter.Server(response(3, map[string]any{"tools": []json.RawMessage{tap, read}}))
	if again := s.last(t); again.Tools != 2 || again.Read != both {
		t.Fatalf("a repeated listing counted definitions twice: %+v", again)
	}
}

func TestMCPCountsArgumentsAndDecodedResultText(t *testing.T) {
	s := newSession()
	arguments := `{"spec":"tests/login.spec.ts","run_timeout":120}`
	s.meter.Client([]byte(`{"jsonrpc":"2.0","id":"call-7","method":"tools/call","params":{"name":"run_test","arguments":` + arguments + `}}`))
	text := "{\n  \"status\": \"passed\",\n  \"tests\": 1\n}"
	s.meter.Server([]byte(`{"jsonrpc":"2.0","id":"call-7","result":` + mustJSON(map[string]any{
		"content": []any{map[string]any{"type": "text", "text": text}}, "isError": false,
	}) + `}`))
	record := s.last(t)
	if record.Operation != OperationToolsCall || record.Tool != "run_test" || record.IsError {
		t.Fatalf("record = %+v", record)
	}
	if want := EstimateString("run_test " + arguments); record.Written != want {
		t.Fatalf("written = %+v, want %+v", record.Written, want)
	}
	// The model reads the text, not its JSON-escaped form on the wire.
	if want := EstimateString(text); record.Read != want || record.Read.Bytes != int64(len(text)) {
		t.Fatalf("read = %+v, want %+v", record.Read, want)
	}
}

func TestMCPCountsErrorsImagesAndStructuredResults(t *testing.T) {
	s := newSession()
	call := func(id int, name string) {
		s.meter.Client([]byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":{}}}`, id, name)))
	}
	call(1, "screenshot")
	image := map[string]any{"type": "image", "data": strings.Repeat("QUJD", 400), "mimeType": "image/png"}
	s.meter.Server(response(1, map[string]any{"content": []any{image, map[string]any{"type": "text", "text": "saved"}}}))
	record := s.last(t)
	if record.NonText == nil || record.NonText.Items != 1 || record.NonText.Bytes < 1600 || record.Read != EstimateString("saved") {
		t.Fatalf("an image was counted as text: %+v nonText=%+v", record, record.NonText)
	}

	call(2, "hierarchy")
	structured := json.RawMessage(`{"nodes":[{"id":"amount"}]}`)
	s.meter.Server(response(2, map[string]any{"content": []any{}, "structuredContent": structured}))
	if record := s.last(t); record.Read != Estimate(structured) {
		t.Fatalf("structured content read = %+v", record.Read)
	}

	call(3, "tap")
	s.meter.Server(response(3, map[string]any{"content": []any{map[string]any{"type": "text", "text": "no such control"}}, "isError": true}))
	if record := s.last(t); !record.IsError || record.Read != EstimateString("no such control") {
		t.Fatalf("tool error = %+v", record)
	}

	call(4, "tap")
	s.meter.Server([]byte(`{"jsonrpc":"2.0","id":4,"error":{"code":-32602,"message":"Unknown tool"}}`))
	if record := s.last(t); !record.IsError || record.Read != EstimateString("Unknown tool") {
		t.Fatalf("protocol error = %+v", record)
	}

	call(5, "a tool name with spaces and a secret=hunter2")
	s.meter.Server(response(5, map[string]any{"content": []any{}}))
	if record := s.last(t); record.Tool != Other {
		t.Fatalf("an unsafe tool name was stored: %q", record.Tool)
	}
}

func TestMCPIgnoresWhatNoModelReads(t *testing.T) {
	s := newSession()
	var none *MCP
	none.Client([]byte(`{"id":1,"method":"tools/list"}`))
	none.Server([]byte(`{"id":1,"result":{}}`))
	none.Unparsed(true, Count{Bytes: 1, Tokens: 1})

	for _, line := range []string{
		``, `not json`, `[1,2]`, `{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":1,"method":"ping"}`, `{"jsonrpc":"2.0","id":null,"method":"tools/list"}`,
		// The host answering the server's own request, such as an approval prompt.
		`{"jsonrpc":"2.0","id":9,"result":{"action":"accept"}}`,
	} {
		s.meter.Client([]byte(line))
	}
	for _, line := range []string{
		`{"jsonrpc":"2.0","id":1,"result":{}}`, `{"jsonrpc":"2.0","id":77,"result":{"tools":[]}}`,
		`{"jsonrpc":"2.0","id":9,"method":"elicitation/create","params":{"message":"Run it?"}}`,
		`{"jsonrpc":"2.0","method":"notifications/progress","params":{}}`,
	} {
		s.meter.Server([]byte(line))
	}
	if len(s.records) != 0 {
		t.Fatalf("recorded %+v", s.records)
	}
	// A response is matched to its request once.
	s.meter.Client([]byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	s.meter.Server(response(2, map[string]any{"tools": []any{}}))
	s.meter.Server(response(2, map[string]any{"tools": []any{}}))
	if len(s.records) != 1 {
		t.Fatalf("a repeated response was recorded twice: %d records", len(s.records))
	}
}

func TestMCPForgetsTheOldestUnansweredCall(t *testing.T) {
	s := newSession()
	for id := 0; id <= maxPendingCalls; id++ {
		s.meter.Client([]byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/list"}`, id)))
	}
	if len(s.meter.pending) != maxPendingCalls || len(s.meter.order) != maxPendingCalls {
		t.Fatalf("pending=%d order=%d", len(s.meter.pending), len(s.meter.order))
	}
	// The forgotten call is recorded as it stood, once.
	if forgotten := s.last(t); len(s.records) != 1 || !forgotten.Unanswered || forgotten.Operation != OperationToolsList {
		t.Fatalf("records=%d forgotten=%+v", len(s.records), forgotten)
	}
	s.meter.Server(response(0, map[string]any{"tools": []any{}}))
	if len(s.records) != 1 {
		t.Fatal("a late response recorded the forgotten call twice")
	}
	s.meter.Server(response(maxPendingCalls, map[string]any{"tools": []any{}}))
	if len(s.records) != 2 || s.last(t).Unanswered || len(s.meter.pending) != maxPendingCalls-1 || len(s.meter.order) != maxPendingCalls-1 {
		t.Fatalf("records=%d pending=%d", len(s.records), len(s.meter.pending))
	}
}

// What an agent wrote for a call counts whether or not a response came: a
// canceled call, an ID used again and a call still waiting when the session
// ends are each recorded once, without a result.
func TestMCPRecordsCanceledAndUnansweredCallsOnce(t *testing.T) {
	s := newSession()
	arguments := `{"spec":"tests/login.spec.ts"}`
	call := func(id string) {
		s.meter.Client([]byte(`{"jsonrpc":"2.0","id":` + id + `,"method":"tools/call","params":{"name":"run_test","arguments":` + arguments + `}}`))
	}
	unanswered := func(what string, records int) {
		t.Helper()
		record := s.last(t)
		if len(s.records) != records || !record.Unanswered || record.IsError || record.Tool != "run_test" ||
			record.Written != EstimateString("run_test "+arguments) || record.Read != (Count{}) || record.DurationMs <= 0 {
			t.Fatalf("%s: %d records, last %+v", what, len(s.records), record)
		}
	}

	call("1")
	s.meter.Client([]byte(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1,"reason":"user"}}`))
	unanswered("a canceled call", 1)
	s.meter.Server(response(1, map[string]any{"content": []any{map[string]any{"type": "text", "text": "late"}}}))
	s.meter.Client([]byte(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1}}`))
	s.meter.Client([]byte(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":99}}`))
	if len(s.records) != 1 {
		t.Fatalf("a late response or a repeated cancellation was recorded: %+v", s.records)
	}

	call(`"a"`)
	call(`"a"`)
	unanswered("an ID used again", 2)
	s.meter.Server([]byte(`{"jsonrpc":"2.0","id":"a","result":{"content":[{"type":"text","text":"done"}]}}`))
	if answered := s.last(t); len(s.records) != 3 || answered.Unanswered || answered.Read != EstimateString("done") {
		t.Fatalf("the second use of the ID: %+v", answered)
	}

	call("3")
	s.meter.Client([]byte(`{"jsonrpc":"2.0","id":4,"method":"tools/list"}`))
	s.meter.Close()
	if len(s.records) != 5 || s.records[3].Tool != "run_test" || !s.records[3].Unanswered || s.records[4].Operation != OperationToolsList || !s.records[4].Unanswered {
		t.Fatalf("calls waiting at the end of the session: %+v", s.records[3:])
	}
	s.meter.Close()
	s.meter.Server(response(3, map[string]any{}))
	if len(s.records) != 5 || len(s.meter.pending) != 0 {
		t.Fatalf("a closed session recorded a call twice: %d records", len(s.records))
	}
	var none *MCP
	none.Close()
}

func TestMCPRecordsAnUnparsedLineAsSent(t *testing.T) {
	s := newSession()
	s.meter.Unparsed(true, Count{Bytes: 4000, Tokens: 900})
	s.meter.Unparsed(false, Count{Bytes: 40, Tokens: 9})
	if got := s.records[0]; got.Operation != OperationUnparsed || got.Read.Tokens != 900 || got.Written.Tokens != 0 || !got.valid() {
		t.Fatalf("server line = %+v", got)
	}
	if got := s.records[1]; got.Written.Tokens != 9 || got.Read.Tokens != 0 {
		t.Fatalf("client line = %+v", got)
	}
}

func mustJSON(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

func TestMCPRefreshRemovesDefinitions(t *testing.T) {
	s := newSession()
	for i, tools := range []string{`[{"name":"old"},{"name":"keep"}]`, `[{"name":"keep"}]`, `[]`} {
		id := i + 1
		s.meter.Client([]byte(fmt.Sprintf(`{"id":%d,"method":"tools/list"}`, id)))
		s.meter.Server([]byte(fmt.Sprintf(`{"id":%d,"result":{"tools":%s}}`, id, tools)))
		got := s.last(t)
		if got.Tools != 2-i {
			t.Fatalf("refresh %d: %+v", i, got)
		}
		report := Summarize(s.records, 0, "", nil)
		if report.Labels[0].Context != got.Read {
			t.Fatal("report retained stale definitions")
		}
	}
}
