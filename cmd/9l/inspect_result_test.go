package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/browsercheck"
	"github.com/Quality-Max/9lives-runner/internal/report/inspectresult"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

const (
	inspectedPage = `{"title":"Orders","url":"https://example.com/","headings":[{"level":1,"text":"Orders"}],` +
		`"interactive":[{"tag":"button","role":"button","name":"Pay","nameSource":"text","accessibleName":"Pay","stability":"acceptable","selector":"html > body > button","recommendedLocator":"l","testId":null,"text":"Pay"}],` +
		`"forms":[],"diagnostics":{"domNodeCount":9,"readyState":"complete"},` +
		`"coverage":{"complete":true,"domSettled":true,"parts":[{"part":"headings","status":"completed"},{"part":"controls","status":"completed","total":3,"examined":1},` +
		`{"part":"forms","status":"completed"},{"part":"accessibility_tree","status":"completed","total":1,"examined":1}]},` +
		`"accessibilityTree":[{"role":"button","name":"Pay","depth":0}],` +
		`"testability":{"controls":1,"stable":0,"acceptable":1,"fragile":0,"none":0,"score":0},"selectorGuidance":["g"]}`
	inspectedScreen = `{"platform":"android","apps":["com.example.app"],"nodeCount":4,` +
		`"controls":[{"className":"android.view.View","package":"com.example.app","label":"","bounds":"[1,2][3,4]","stability":"none","note":"n"}],"truncated":2,` +
		`"testability":{"controls":3,"stable":2,"repeated":0,"copy":0,"none":1,"score":67},"testIds":{"save":1,"Status":1},"warnings":[]}`
)

func edited(t *testing.T, text string, edit []string) string {
	t.Helper()
	for i := 0; i < len(edit); i += 2 {
		if !strings.Contains(text, edit[i]) {
			t.Fatalf("%q is not in the result", edit[i])
		}
		text = strings.Replace(text, edit[i], edit[i+1], 1)
	}
	return text
}

// The same helper answer gives the same document from the command and the
// tool, and one that is not the published shape gives none, in any format.
func TestInspectionsAreThePublishedDocumentOrNothing(t *testing.T) {
	treeFailed := []string{`"complete":true`, `"complete":false`, `"part":"accessibility_tree","status":"completed","total":1,"examined":1`,
		`"part":"accessibility_tree","status":"incomplete","reason":"r"`, `"accessibilityTree":[{"role":"button","name":"Pay","depth":0}],`, ``}
	ios := []string{`"platform":"android"`, `"platform":"ios"`, `"nodeCount"`, `"elementCount"`, `"package":"com.example.app",`, ``}
	for _, tc := range []struct {
		name, result string
		edit         []string
		valid        bool
	}{
		{"page", inspectedPage, nil, true},
		{"page without a readable tree", inspectedPage, treeFailed, true},
		{"page of another title type", inspectedPage, []string{`"title":"Orders"`, `"title":7`}, false},
		{"page without a title", inspectedPage, []string{`"title":"Orders",`, ``}, false},
		{"page with an unknown member", inspectedPage, []string{`{"title"`, `{"canary":1,"title"`}, false},
		{"page with its own version", inspectedPage, []string{`{"title"`, `{"version":1,"title"`}, false},
		{"page with its own scope", inspectedPage, []string{`{"title"`, `{"scope":{},"title"`}, false},
		{"page without coverage", inspectedPage, []string{`"coverage"`, `"covered"`}, false},
		{"page with a failed part called complete", inspectedPage, treeFailed[2:], false},
		{"page with a failed part without a reason", inspectedPage, append(slices.Clone(treeFailed), `,"reason":"r"`, ``), false},
		{"page with a part missing", inspectedPage, []string{`{"part":"forms","status":"completed"},`, ``}, false},
		{"page with a requested part not run", inspectedPage, []string{`"part":"forms","status":"completed"`, `"part":"forms","status":"not_run"`}, false},
		{"page that lists more than it examined", inspectedPage, []string{`"total":3,"examined":1`, `"total":3,"examined":0`}, false},
		{"page with an unknown stability", inspectedPage, []string{`"stability":"acceptable"`, `"stability":"canary"`}, false},
		{"page whose testability disagrees", inspectedPage, []string{`"stable":0,"acceptable":1`, `"stable":1,"acceptable":0`}, false},
		{"page without a tag", inspectedPage, []string{`"tag":"button",`, ``}, false},
		{"page with null headings", inspectedPage, []string{`"headings":[{"level":1,"text":"Orders"}]`, `"headings":null`}, false},
		{"no object", `[]`, nil, false},
		{"screen", inspectedScreen, nil, true},
		{"iOS screen", inspectedScreen, ios, true},
		{"screen of another platform", inspectedScreen, []string{`"platform":"android"`, `"platform":"canary"`}, false},
		{"screen without test IDs", inspectedScreen, []string{`"testIds":{"save":1,"Status":1},`, ``}, false},
		{"screen that hides controls", inspectedScreen, []string{`"truncated":2,`, ``}, false},
		{"screen with an iOS size", inspectedScreen, []string{`"nodeCount"`, `"elementCount"`}, false},
		{"iOS screen with an Android control", inspectedScreen, ios[:4], false},
		{"screen with an iOS control", inspectedScreen, []string{`"label":""`, `"label":"","identifier":"save"`}, false},
		{"screen with an unknown member", inspectedScreen, []string{`{"platform"`, `{"canary":1,"platform"`}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := edited(t, tc.result, tc.edit)
			fakeHelper(t, `{"version":1,"text":"# Report canary\n","result":`+result+`}`, "")
			t.Chdir(t.TempDir())
			args, tool, arguments := []string{"https://example.com/"}, "inspect_page", map[string]any{"url": "https://example.com/"}
			if tc.result == inspectedScreen {
				platform := "android"
				if strings.Contains(result, `"ios"`) {
					platform = "ios"
				}
				args, tool, arguments = []string{"--" + platform}, "inspect_screen", map[string]any{"platform": platform}
			}
			var out, errOut strings.Builder
			code := inspectCommand(append(args, "--format", "json"), &out, &errOut)
			var markdown strings.Builder
			if again := inspectCommand(args, &markdown, &errOut); again != code {
				t.Fatalf("exit %d for JSON and %d for Markdown", code, again)
			}
			payload, isError := startMCP(t, ".").toolCall(t, 1, tool, arguments)
			if !tc.valid {
				if code != exitIncomplete || !isError || out.Len()+markdown.Len() > 0 || strings.Contains(errOut.String()+fmt.Sprint(payload), "canary") {
					t.Fatalf("exit %d, %q, %q, %v", code, out.String(), errOut.String(), payload)
				}
				return
			}
			var printed map[string]any
			if err := json.Unmarshal([]byte(out.String()), &printed); err != nil || code != exitPassed || isError {
				t.Fatalf("exit %d, %v: %s, %v", code, err, errOut.String(), payload)
			}
			if !reflect.DeepEqual(printed, payload) {
				t.Fatalf("the command and the tool differ:\n%v\n%v", printed, payload)
			}
			producer := map[string]any{"name": "9l", "version": version, "browserCheckProtocol": float64(browsercheck.ProtocolVersion)}
			if printed["version"] != float64(1) || !reflect.DeepEqual(printed["tool"], producer) {
				t.Fatalf("version %v, tool %v", printed["version"], printed["tool"])
			}
		})
	}
}

// A page can hold anything. Whatever Chromium returns for it must still be a
// document, and a bounded list says how much it leaves out.
func TestInspectDocumentsOfUnusualPages(t *testing.T) {
	t.Chdir(browserProject(t))
	many := strings.Repeat(`<button>More</button>`, 320)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		body := map[string]string{
			"/empty": ``,
			"/odd": `<h2></h2><svg><a href="/x"><text>x</text></a></svg><form><input name="action"><input name="method"><select></select></form>` +
				`<form name="readyState"></form><div role="checkbox" aria-checked="mixed" aria-expanded="false"></div><input type="hidden" value="v"><div role="heading" aria-level="0">h</div>`,
			"/many":   many,
			"/moving": `<script>setInterval(() => document.body.append(document.createElement('i')), 20)</script>`,
		}[r.URL.Path]
		_, _ = w.Write([]byte(`<!doctype html><html lang="en"><head><title></title></head><body>` + body + `</body></html>`))
	}))
	t.Cleanup(server.Close)
	h := startMCP(t, ".")
	inspect := func(id int, path string, extra map[string]any) inspectresult.Page {
		t.Helper()
		arguments := map[string]any{"url": server.URL + path, "allow_private_network": true}
		for name, value := range extra {
			arguments[name] = value
		}
		payload, isError := h.toolCall(t, id, "inspect_page", arguments)
		if isError {
			t.Fatalf("%s: %v", path, payload)
		}
		raw, _ := json.Marshal(payload)
		page, err := inspectresult.DecodePage(raw)
		if err != nil {
			t.Fatalf("%s: %v: %s", path, err, raw)
		}
		return page
	}
	if page := inspect(1, "/empty", nil); !page.Coverage.Complete || !page.Coverage.DOMSettled || len(page.Warnings) != 1 {
		t.Errorf("empty: %+v", page)
	}
	if page := inspect(2, "/odd", nil); len(page.Interactive) < 5 || len(page.Forms) != 2 {
		t.Errorf("odd: %+v", page)
	}
	page := inspect(3, "/many", nil)
	controls, tree := page.Coverage.Parts[1], page.Coverage.Parts[3]
	if *controls.Total != 320 || *controls.Examined != 250 || *tree.Total <= 300 || *tree.Examined != 300 || !page.Coverage.Complete {
		t.Errorf("many: %+v %+v", controls, tree)
	}
	page = inspect(4, "/many", map[string]any{"include_forms": false, "include_accessibility_tree": false, "viewport": map[string]any{"width": 390, "height": 844}})
	if page.Scope.Forms || page.Scope.AccessibilityTree || page.Scope.Viewport.Width != 390 || page.AccessibilityTree != nil ||
		page.Coverage.Parts[2].Status != scanresult.NotRun || page.Coverage.Parts[3].Status != scanresult.NotRun {
		t.Errorf("reduced: %+v", page.Coverage)
	}
	if page := inspect(5, "/moving", nil); page.Coverage.DOMSettled {
		t.Error("a page that keeps changing is called settled")
	}
}

// scan_url returns the evidence without a verdict, or an error.
func TestScanObservationIsThePublishedDocumentOrNothing(t *testing.T) {
	t.Chdir(t.TempDir())
	arguments := map[string]any{"url": "https://example.com/", "checks": []string{"seo", "links"}}
	valid := unbased(t, scanResult(t))
	for name, tc := range map[string]struct {
		edit  []string
		valid bool
	}{
		"complete":            {nil, true},
		"unknown member":      {[]string{`{"url"`, `{"canary":1,"url"`}, false},
		"own verdict":         {[]string{`{"url"`, `{"verdict":"PASS","url"`}, false},
		"own version":         {[]string{`{"url"`, `{"version":1,"url"`}, false},
		"no score":            {[]string{`"score":96,`, ``}, false},
		"no coverage":         {[]string{`"coverage"`, `"covered"`}, false},
		"unknown severity":    {[]string{`"severity":"low"`, `"severity":"canary"`}, false},
		"no rule":             {[]string{`"rule":"seo/title",`, ``}, false},
		"count disagrees":     {[]string{`"findingCount":1`, `"findingCount":0`}, false},
		"called complete":     {[]string{seoDone, `{"check":"seo","status":"incomplete","reason":"the check timed out"}`}, false},
		"delta without cause": {[]string{`{"url"`, `{"delta":{"new":[],"unchanged":[],"fixed":[],"verdict":"v"},"url"`}, false},
	} {
		t.Run(name, func(t *testing.T) {
			fakeHelper(t, `{"version":1,"text":"# QA Scan\n\nr\n","result":`+edited(t, valid, tc.edit)+`}`, "")
			payload, isError := startMCP(t, ".").toolCall(t, 1, "scan_url", arguments)
			if isError == tc.valid || strings.Contains(fmt.Sprint(payload), "canary") {
				t.Fatalf("%v", payload)
			}
			if !tc.valid {
				return
			}
			raw, _ := json.Marshal(payload)
			observation, err := scanresult.DecodeObservation(raw)
			if err != nil || observation.Tool != producedBy() || payload["verdict"] != nil {
				t.Fatalf("%v: %s", err, raw)
			}
			if err := checkBaseline(raw); err != nil {
				t.Fatalf("not accepted as a baseline: %v", err)
			}
		})
	}
}

// The observation has no member of its own beside the document's.
func TestScanObservationSharesTheScanDocument(t *testing.T) {
	members := func(root reflect.Type) map[string]reflect.Type {
		out := map[string]reflect.Type{}
		for i := range root.NumField() {
			field := root.Field(i)
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if field.Type.Kind() == reflect.Pointer {
				field.Type = field.Type.Elem()
			}
			out[name] = field.Type
		}
		return out
	}
	document := members(reflect.TypeFor[scanresult.Document]())
	for name, kind := range members(reflect.TypeFor[scanresult.Observation]()) {
		if document[name] != kind {
			t.Errorf("%s is %v here and %v in the scan result", name, kind, document[name])
		}
		delete(document, name)
	}
	delete(document, "") // the embedded verdict and policy
	for _, name := range []string{"summary", "limitations", "scope"} {
		delete(document, name)
	}
	if len(document) != 0 {
		t.Errorf("not in the observation: %v", document)
	}
}

// Another version is refused by name before a browser starts, from the
// command and the tool. It is never an empty baseline.
func TestBaselinesOfAnotherResultVersionAreRefused(t *testing.T) {
	t.Chdir(t.TempDir())
	acceptScan(t, "https://example.com/", "--checks", "seo,links")
	accepted, err := os.ReadFile("baseline.json")
	if err != nil {
		t.Fatal(err)
	}
	fakeHelper(t, `{"version":1,"error":"the browser must not start"}`, "")
	h := startMCP(t, ".")
	id := 0
	refused := func(name, data, reason string) {
		t.Helper()
		write(t, "other.json", data)
		code, stdout, stderr := runScan(t, "https://example.com/", "--checks", "seo,links", "--baseline", "other.json", "--fail-on-new", "--json", "other.json")
		if after, _ := os.ReadFile("other.json"); code != exitUsage || stdout != "" || !strings.Contains(stderr, reason) || string(after) != data {
			t.Errorf("%s: exit %d: %s", name, code, stderr)
		}
		for _, baseline := range []any{"other.json", json.RawMessage(data)} {
			id++
			payload, isError := h.toolCall(t, id, "scan_url", map[string]any{"url": "https://example.com/", "checks": []string{"seo", "links"}, "baseline": baseline})
			if message, _ := payload["error"].(string); !isError || !strings.Contains(message, reason) {
				t.Errorf("%s over MCP: %v", name, payload)
			}
		}
	}
	const current = `"version": 1,`
	for _, version := range []string{`2`, `0`, `-1`, `1.5`, `"1"`, `null`, `[1]`, `99`} {
		refused("version "+version, edited(t, string(accepted), []string{current, `"version": ` + version + `,`}), "unsupported result version")
	}
	// A newer version may have another shape; the version is still what is named.
	refused("newer shape", `{"version":2,"results":[]}`, "unsupported result version")

	fakeHelper(t, `{"version":1,"text":"r","result":`+inspectedPage+`}`, "")
	var inspection, errOut strings.Builder
	if code := inspectCommand([]string{"https://example.com/", "--format", "json"}, &inspection, &errOut); code != exitPassed {
		t.Fatal(errOut.String())
	}
	refused("an inspection", inspection.String(), "including its findings array")
}

func TestVersionListsTheScanAndInspectContracts(t *testing.T) {
	info := versionInfo()
	c := info.Contracts
	if c.ScanResult != scanresult.Version || c.ScanObservation != scanresult.ObservationVersion || c.InspectResult != inspectresult.PageVersion ||
		c.InspectScreenResult != inspectresult.ScreenVersion || c.MCPResult != MCPToolResultVersion || c.MCPRunResult != MCPRunResultVersion ||
		c.BrowserCheckProtocol != browsercheck.ProtocolVersion {
		t.Fatalf("%+v", c)
	}
	h := startMCP(t, t.TempDir())
	h.send(t, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	var listed []string
	for _, tool := range h.next(t)["result"].(map[string]any)["tools"].([]any) {
		listed = append(listed, tool.(map[string]any)["name"].(string))
	}
	if len(listed) == 0 || !slices.Equal(info.MCPTools, listed) {
		t.Fatalf("version lists %v, tools/list %v", info.MCPTools, listed)
	}
}
