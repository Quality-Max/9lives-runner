package hostedmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// call returns what CallTool makes of one HTTP body; ID stands for the
// request's ID.
func call(t *testing.T, contentType, body string) (Result, error) {
	t.Helper()
	client, _ := service(t, func(w http.ResponseWriter, _ *http.Request, m message) {
		w.Header().Set("Content-Type", contentType)
		fmt.Fprint(w, strings.ReplaceAll(body, "ID", string(m.ID)))
	})
	return client.CallTool(context.Background(), "x", nil)
}

func inEnvelope(result string) string { return `{"jsonrpc":"2.0","id":ID,"result":` + result + `}` }

// refused fails unless err says the result is unknown without quoting it.
func refused(t *testing.T, result Result, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("accepted as %+v", result)
	}
	if text := err.Error(); !strings.Contains(text, "not valid MCP") || !strings.Contains(text, "may have run") || strings.Contains(text, "fragment") {
		t.Fatalf("error %q", text)
	}
}

func TestInvalidToolResultIsNeverSuccess(t *testing.T) {
	const text = `"content":[{"type":"text","text":"fragment"}]`
	for name, result := range map[string]string{
		"repeated isError":          `{"isError":true,"isError":false,"content":[]}`,
		"repeated isError, escaped": `{"isError":true,"is\u0045rror":false,"content":[]}`,
		"isError alias":             `{"iserror":true,` + text + `}`,
		"isError and alias":         `{"isError":false,"ISERROR":true,` + text + `}`,
		"isError folded alias":      `{"iſError":true,` + text + `}`,
		"isError null":              `{"isError":null,"content":[]}`,
		"isError string":            `{"isError":"true","content":[]}`,
		"no fields":                 `{}`,
		"content null":              `{"content":null,"structuredContent":{}}`,
		"content object":            `{"content":{"type":"text","text":"fragment"}}`,
		"content alias":             `{"Content":[],"structuredContent":{}}`,
		"repeated content":          `{` + text + `,"content":[]}`,
		"structured null":           `{"structuredContent":null}`,
		"structured null and text":  `{` + text + `,"structuredContent":null}`,
		"structured boolean":        `{"structuredContent":true}`,
		"structured array":          `{"structuredContent":[]}`,
		"structured alias":          `{` + text + `,"structuredcontent":{"failed":true}}`,
		"repeated structured":       `{"structuredContent":{"failed":true},"structuredContent":{}}`,
		"repeat inside structured":  `{"structuredContent":{"a":[{"failed":true,"failed":false}]}}`,
		"block null":                `{"content":[null]}`,
		"block string":              `{"content":["fragment"]}`,
		"block empty":               `{"content":[{}]}`,
		"block without type":        `{"content":[{"text":"fragment"}]}`,
		"block type null":           `{"content":[{"type":null}]}`,
		"block type empty":          `{"content":[{"type":""}]}`,
		"block type alias":          `{"content":[{"type":"image","Type":"text","text":"fragment"}]}`,
		"repeated block type":       `{"content":[{"type":"text","type":"image","text":"fragment"}]}`,
		"text missing":              `{"content":[{"type":"text"}]}`,
		"text null":                 `{"content":[{"type":"text","text":null}]}`,
		"text number":               `{"content":[{"type":"text","text":1}]}`,
		"text alias":                `{"content":[{"type":"text","text":"","TEXT":"fragment"}]}`,
		"second block":              `{"content":[{"type":"text","text":"fragment"},{"type":"text"}]}`,
		"too deep":                  `{"structuredContent":{"a":` + strings.Repeat("[", maxDepth) + strings.Repeat("]", maxDepth) + `}}`,
		"invalid UTF-8":             "{\"content\":[{\"type\":\"text\",\"text\":\"\xff\"}]}",
	} {
		t.Run(name, func(t *testing.T) {
			got, err := call(t, "application/json", inEnvelope(result))
			refused(t, got, err)
		})
	}
}

func TestConflictingEnvelopeIsNeverSuccess(t *testing.T) {
	const result = `"result":{"content":[]}`
	const failure = `"error":{"code":-32603,"message":"fragment"}`
	for name, body := range map[string]string{
		"result and error":      `{"jsonrpc":"2.0","id":ID,` + result + `,` + failure + `}`,
		"result and null error": `{"jsonrpc":"2.0","id":ID,` + result + `,"error":null}`,
		"error alias":           `{"jsonrpc":"2.0","id":ID,` + result + `,"Error":{"code":1,"message":"fragment"}}`,
		"null error":            `{"jsonrpc":"2.0","id":ID,"error":null}`,
		"error string":          `{"jsonrpc":"2.0","id":ID,"error":"fragment"}`,
		"error without code":    `{"jsonrpc":"2.0","id":ID,"error":{"message":"fragment"}}`,
		"error code string":     `{"jsonrpc":"2.0","id":ID,"error":{"code":"1","message":"fragment"}}`,
		"error code fraction":   `{"jsonrpc":"2.0","id":ID,"error":{"code":1.5,"message":"fragment"}}`,
		"error without message": `{"jsonrpc":"2.0","id":ID,"error":{"code":1}}`,
		"error code alias":      `{"jsonrpc":"2.0","id":ID,"error":{"code":-32602,"CODE":-32603,"message":"fragment"}}`,
		"repeated error code":   `{"jsonrpc":"2.0","id":ID,"error":{"code":-32602,"code":-32603,"message":"fragment"}}`,
		"repeated result":       `{"jsonrpc":"2.0","id":ID,"result":{"content":[],"isError":true},` + result + `}`,
		"result alias":          `{"jsonrpc":"2.0","id":ID,` + result + `,"RESULT":{"isError":true}}`,
		"result null":           `{"jsonrpc":"2.0","id":ID,"result":null}`,
		"result array":          `{"jsonrpc":"2.0","id":ID,"result":[]}`,
		"repeated ID":           `{"jsonrpc":"2.0","id":99,"id":ID,` + result + `}`,
		"ID alias":              `{"jsonrpc":"2.0","id":ID,"Id":99,` + result + `}`,
		"no ID":                 `{"jsonrpc":"2.0",` + result + `}`,
		"ID null":               `{"jsonrpc":"2.0","id":null,` + result + `}`,
		"ID string":             `{"jsonrpc":"2.0","id":"ID",` + result + `}`,
		"ID boolean":            `{"jsonrpc":"2.0","id":true,` + result + `}`,
		"version":               `{"jsonrpc":"1.0","id":ID,` + result + `}`,
		"repeated version":      `{"jsonrpc":"1.0","jsonrpc":"2.0","id":ID,` + result + `}`,
		"version alias":         `{"JSONRPC":"2.0","id":ID,` + result + `}`,
		"method and result":     `{"jsonrpc":"2.0","id":ID,"method":"x",` + result + `}`,
		"empty method":          `{"jsonrpc":"2.0","id":ID,"method":"",` + result + `}`,
		"method null":           `{"jsonrpc":"2.0","id":ID,"method":null,` + result + `}`,
		"batch":                 `[{"jsonrpc":"2.0","id":ID,` + result + `}]`,
	} {
		t.Run(name, func(t *testing.T) {
			got, err := call(t, "application/json", body)
			refused(t, got, err)
		})
	}
	// In a stream a malformed message must not be skipped for a later success.
	got, err := call(t, "text/event-stream", "data: {\"jsonrpc\":\"2.0\",\"id\":ID,\"error\":null}\n\ndata: "+inEnvelope(`{"content":[]}`)+"\n\n")
	refused(t, got, err)
}

func TestValidToolResultsAreKept(t *testing.T) {
	deep := `{"a":` + strings.Repeat("[", maxDepth-3) + strings.Repeat("]", maxDepth-3) + `}`
	for name, tc := range map[string]struct {
		result, structured string
		content            []Content
		isError            bool
	}{
		"nullable members":   {`{"structuredContent":{"a":null,"b":[null,{"c":null}],"n":1.50}}`, `{"a":null,"b":[null,{"c":null}],"n":1.50}`, nil, false},
		"names by case only": {`{"structuredContent":{"id":1,"Id":2,"isError":true,"iserror":null}}`, `{"Id":2,"id":1,"isError":true,"iserror":null}`, nil, false},
		"empty object":       {`{"structuredContent":{}}`, `{}`, nil, false},
		"deep":               {`{"structuredContent":` + deep + `}`, deep, nil, false},
		"no content":         {`{"content":[]}`, ``, nil, false},
		"empty text":         {`{"content":[{"type":"text","text":""}],"isError":false}`, ``, []Content{{"text", ""}}, false},
		"other blocks":       {`{"content":[{"type":"image","data":"AA==","mimeType":"image/png"},{"type":"resource","resource":{"uri":"u","text":"t"}},{"type":"later"}]}`, ``, []Content{{"image", ""}, {"resource", ""}, {"later", ""}}, false},
		"failure":            {`{"content":[{"type":"text","text":"no"}],"structuredContent":{"a":1},"isError":true}`, `{"a":1}`, []Content{{"text", "no"}}, true},
		"unknown members":    {`{"_meta":{"x":null},"later":1,"content":[{"type":"text","text":"a","annotations":{"priority":1},"_meta":null}]}`, ``, []Content{{"text", "a"}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := call(t, "application/json", inEnvelope(tc.result))
			if err != nil || string(got.Structured) != tc.structured || fmt.Sprint(got.Content) != fmt.Sprint(tc.content) || got.IsError != tc.isError {
				t.Fatalf("result %+v structured %s: %v", got, got.Structured, err)
			}
		})
	}
	stream := "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\",\"params\":{\"data\":null}}\n\n" +
		"data: {\"jsonrpc\":\"2.0\",\"id\":\"other\",\"result\":{}}\n\ndata: " + inEnvelope(`{"content":[]}`) + "\n\n"
	if _, err := call(t, "text/event-stream", stream); err != nil {
		t.Fatalf("messages before the response: %v", err)
	}
}

func TestInvalidCatalogIsRefused(t *testing.T) {
	list := func(result string) ([]Tool, error) {
		client, _ := service(t, func(w http.ResponseWriter, _ *http.Request, m message) { reply(w, m, result) })
		tools, _, err := client.ListTools(context.Background())
		return tools, err
	}
	for name, result := range map[string]string{
		"no tools":          `{}`,
		"tools null":        `{"tools":null}`,
		"tools alias":       `{"tools":[],"Tools":[{"name":"x"}]}`,
		"cursor null":       `{"tools":[],"nextCursor":null}`,
		"cursor alias":      `{"tools":[],"nextcursor":"2"}`,
		"tool null":         `{"tools":[null]}`,
		"no name":           `{"tools":[{}]}`,
		"name alias":        `{"tools":[{"name":"x","Name":"y"}]}`,
		"schema null":       `{"tools":[{"name":"x","inputSchema":null}]}`,
		"annotations array": `{"tools":[{"name":"x","annotations":[]}]}`,
		"hint repeated":     `{"tools":[{"name":"x","annotations":{"readOnlyHint":false,"readOnlyHint":true}}]}`,
		"hint alias":        `{"tools":[{"name":"x","annotations":{"readOnlyHint":false,"readonlyhint":true}}]}`,
		"hint null":         `{"tools":[{"name":"x","annotations":{"readOnlyHint":null}}]}`,
	} {
		if tools, err := list(result); err == nil || !strings.Contains(err.Error(), "not valid MCP") {
			t.Errorf("%s: %+v, %v", name, tools, err)
		}
	}
	tools, err := list(`{"tools":[{"name":"x","outputSchema":null,"inputSchema":{"properties":{"Name":{"default":null},"name":{}}},"annotations":{"readOnlyHint":true,"title":"X"}},{"name":"y"}]}`)
	if err != nil || len(tools) != 2 || tools[0].ReadOnly == nil || !*tools[0].ReadOnly || tools[1].ReadOnly != nil || string(tools[0].InputSchema) != `{"properties":{"Name":{"default":null},"name":{}}}` {
		t.Fatalf("valid catalog %+v, %v", tools, err)
	}
}

func TestAmbiguousArgumentsAreRefused(t *testing.T) {
	for name, arguments := range map[string]string{
		"repeated":         `{"private":false,"private":true}`,
		"escaped":          `{"private":false,"privat\u0065":true}`,
		"nested":           `{"a":{"b":[1,{"private":1,"private":1}]}}`,
		"invalid UTF-8":    "{\"private\":\"\xff\"}",
		"nested too deep":  `{"private":` + strings.Repeat("[", maxDepth) + strings.Repeat("]", maxDepth) + `}`,
		"nested very deep": `{"private":` + strings.Repeat("[", 100000) + strings.Repeat("]", 100000) + `}`,
	} {
		if _, err := CheckCall("x", json.RawMessage(arguments)); err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("%s: %v", name, err)
		}
	}
	valid := `{"id":1,"ID":null,"list":[{"id":1},{"id":1}],"n":9007199254740993,"e":1e3}`
	if got, err := CheckCall("x", json.RawMessage(valid)); err != nil || string(got) != valid {
		t.Errorf("valid arguments became %s, %v", got, err)
	}
}

// A key made only of digits can come back as a JSON number.
func TestNumericKeyIsRedacted(t *testing.T) {
	const key = "7319246805"
	answer := ``
	client, _ := service(t, func(w http.ResponseWriter, _ *http.Request, m message) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, strings.ReplaceAll(answer, "ID", string(m.ID)))
	})
	client.key = key
	client.transport = &bearer{next: client.transport, key: key}
	answer = inEnvelope(`{"content":[{"type":"text","text":"n ` + key + `"}],"structuredContent":{"` + key + `":0,"a":[` + key + `,-` + key + `,` + key + `.0,7.319246805E+9,73192468050e-1,1` + key + `1],"b":7319246,"c":1e999999999999999999999}}`)
	result, err := client.CallTool(context.Background(), "x", nil)
	want := `{"[REDACTED]":0,"a":["[REDACTED]","[REDACTED]","[REDACTED]","[REDACTED]","[REDACTED]","[REDACTED]"],"b":7319246,"c":1e999999999999999999999}`
	if err != nil || string(result.Structured) != want || result.Content[0].Text != "n [REDACTED]" {
		t.Fatalf("%s %+v: %v", result.Structured, result, err)
	}
	for name, body := range map[string]string{
		"error code":      `{"jsonrpc":"2.0","id":ID,"error":{"code":` + key + `,"message":"m"}}`,
		"status":          inEnvelope(`{"content":[],"isError":` + key + `}`),
		"names that meet": inEnvelope(`{"structuredContent":{"` + key + `":true,"[REDACTED]":false}}`),
	} {
		answer = body
		if _, err := client.CallTool(context.Background(), "x", nil); err == nil || strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), "not valid MCP") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// bearer checks a test's own key and presents the canary the fake expects.
type bearer struct {
	next http.RoundTripper
	key  string
}

func (b *bearer) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Header.Get("Authorization") != "Bearer "+b.key {
		return nil, &url.Error{Op: "POST", Err: http.ErrNoCookie}
	}
	request = request.Clone(request.Context())
	request.Header.Set("Authorization", "Bearer "+canary)
	return b.next.RoundTrip(request)
}
