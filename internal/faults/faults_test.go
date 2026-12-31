package faults

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

const valid = `{"version":1,"scenarios":[{"name":"Order","page":"/checkout?step=1",
"fault":{"kind":"status","method":"POST","path":"/api/orders","status":503,"times":2},
"steps":[{"action":"click","target":{"role":"button","name":"Place order"}}],
"expect":[{"target":{"role":"alert"},"state":"visible"},{"target":{"label":"Email"},"state":"value","value":"secret-value"}],
"recovery":{"steps":[{"action":"click","target":{"role":"button","name":"Retry"}}],"expect":[{"target":{"role":"status"},"state":"text","value":"Done"}]}}]}`

func parsed(t *testing.T) Scenario {
	t.Helper()
	file, err := Parse([]byte(valid))
	if err != nil {
		t.Fatal(err)
	}
	return file.Scenarios[0]
}

func TestParseRefusesWhatCannotBeChecked(t *testing.T) {
	parsed(t)
	if _, err := os.Stat(filepath.Join("..", "..", "demo", "recovery", "recovery.json")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, old, new, want string }{
		{"other version", `"version":1`, `"version":2`, "version"},
		{"unknown member", `"times":2`, `"tiems":2`, "unknown member"},
		{"repeated member", `"times":2`, `"times":2,"times":3`, "repeated"},
		{"null", `"times":2`, `"times":null`, "null"},
		{"success status", `503`, `200`, "fault.status"},
		{"status without a value", `"status":503,`, ``, "fault.status"},
		{"member of another kind", `"times":2`, `"delayMs":5`, "fault.delayMs applies only"},
		{"no injection", `"times":2`, `"times":0`, "fault.times"},
		{"no method", `"method":"POST",`, ``, "fault.method"},
		{"path with a query", `/api/orders`, `/api/orders?x=1`, "fault.path"},
		{"inner wildcard", `/api/orders`, `/api/*/orders`, "fault.path"},
		{"credentials in the origin", `"kind":"status",`, `"kind":"status","origin":"http://user:pass@localhost",`, "fault.origin"},
		{"page on another host", `/checkout?step=1`, `//example.com/`, "page must be"},
		{"page as a URL", `/checkout?step=1`, `http://example.com/`, "page must be"},
		{"no target", `{"role":"alert"}`, `{}`, "exactly one"},
		{"two targets", `{"role":"alert"}`, `{"role":"alert","text":"x"}`, "exactly one"},
		{"only hidden", `{"target":{"role":"status"},"state":"text","value":"Done"}`, `{"target":{"role":"status"},"state":"hidden"}`, "other than hidden"},
		{"no expectation", `[{"target":{"role":"status"},"state":"text","value":"Done"}]`, `[]`, "recovery.expect needs"},
		{"empty text", `"Done"`, `" "`, "must not be empty"},
		{"value on visible", `"state":"visible"`, `"state":"visible","value":"x"`, "value is required"},
		{"second document", `]}}]}`, `]}}]}{}`, "more than one"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(valid, tc.old) {
				t.Fatalf("%q is not in the valid file", tc.old)
			}
			_, err := Parse([]byte(strings.Replace(valid, tc.old, tc.new, 1)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "secret-value") || strings.Contains(err.Error(), "user:pass") {
				t.Fatalf("the error repeats a value: %v", err)
			}
		})
	}
	if _, err := Parse([]byte(strings.Repeat(" ", MaxFileBytes) + valid)); err == nil {
		t.Fatal("accepted an oversized file")
	}
}

const (
	sampleInjected = `{"method":"POST","url":"http://localhost/api/orders","resourceType":"fetch","outcome":"injected"}`
	sampleLifted   = `{"method":"POST","url":"http://localhost/api/orders","resourceType":"fetch","outcome":"after_lift"}`
	recovered      = `{"page":{"httpStatus":200},"stepsCompleted":1,"requests":{"matched":2,"injected":1,"passedThrough":0,"afterLift":1,"samples":[` + sampleInjected + `,` + sampleLifted + `]},"observed":["visible","matches"],"recovery":{"stepsCompleted":1,"observed":["matches"]},"notes":{"pageErrors":0,"noText":false}}`
)

func TestJudgeNeedsAnInjectedFaultAndEveryExpectation(t *testing.T) {
	const recovery = `"recovery":{"stepsCompleted":1,"observed":["matches"]},`
	const requests = `{"matched":2,"injected":1,"passedThrough":0,"afterLift":1,"samples":[` + sampleInjected + `,` + sampleLifted + `]}`
	const oneRequest = `{"matched":1,"injected":1,"passedThrough":0,"afterLift":0,"samples":[` + sampleInjected + `]}`
	const noRequest = `{"matched":0,"injected":0,"passedThrough":0,"afterLift":0,"samples":[]}`
	scenario := parsed(t)
	for _, tc := range []struct {
		name    string
		edits   []string
		verdict scanresult.Verdict
		reason  string
	}{
		{"recovered", nil, scanresult.Pass, ""},
		{"notes are not judged", []string{`"pageErrors":0,"noText":false`, `"pageErrors":2,"noText":true`}, scanresult.Pass, ""},
		{"no error shown", []string{recovery, ``, requests, oneRequest, `["visible",`, `["absent",`}, scanresult.Fail, "alert should be visible; observed: absent"},
		{"input lost", []string{recovery, ``, requests, oneRequest, `"visible","matches"`, `"visible","differs"`}, scanresult.Fail, "declared value; observed: differs"},
		{"retry does not work", []string{`"observed":["matches"]}`, `"observed":["absent"]}`}, scanresult.Fail, "after the fault was lifted"},
		{"retry sent no request", []string{requests, oneRequest}, scanresult.Incomplete, "no request matched POST /api/orders after"},
		{"ambiguous target", []string{recovery, ``, requests, oneRequest, `["visible",`, `["ambiguous",`}, scanresult.Incomplete, "ambiguous"},
		{"unreadable target", []string{`"observed":["matches"]}`, `"observed":["unreadable"]}`}, scanresult.Incomplete, "unreadable"},
		{"no match", []string{recovery, ``, requests, noRequest, `["visible","matches"]`, `[]`, `"stepsCompleted":1,"req`, `"stopped":"no_match","stepsCompleted":1,"req`}, scanresult.Incomplete, "no request received the fault"},
		{"step failed", []string{recovery, ``, requests, noRequest, `["visible","matches"]`, `[]`, `"stepsCompleted":1,"req`, `"stopped":"step_failed","stepsCompleted":0,"req`}, scanresult.Incomplete, `step 1 of 1 (click button "Place order")`},
		{"recovery step failed", []string{`{"stepsCompleted":1,"observed":["matches"]}`, `{"stepsCompleted":0,"observed":[]}`, `"stepsCompleted":1,"req`, `"stopped":"recovery_step_failed","stepsCompleted":1,"req`}, scanresult.Incomplete, "recovery step 1 of 1"},
		{"page error", []string{recovery, ``, requests, noRequest, `["visible","matches"]`, `[]`, `200`, `500`, `"stepsCompleted":1,"req`, `"stopped":"page_not_served","stepsCompleted":0,"req`}, scanresult.Incomplete, "HTTP 500"},

		// Evidence that contradicts itself or the scenario.
		{"met without an injection", []string{requests, noRequest}, scanresult.Incomplete, "does not fit"},
		{"stopped but read", []string{`"stepsCompleted":1,"req`, `"stopped":"no_match","stepsCompleted":1,"req`}, scanresult.Incomplete, "does not fit"},
		{"unknown stop", []string{`"stepsCompleted":1,"req`, `"stopped":"fine","stepsCompleted":1,"req`}, scanresult.Incomplete, "does not fit"},
		{"expectation missing", []string{`["visible","matches"]`, `["visible"]`}, scanresult.Incomplete, "does not fit"},
		{"expectations unread", []string{`["visible","matches"]`, `[]`}, scanresult.Incomplete, "does not fit"},
		{"foreign observation", []string{`["visible","matches"]`, `["matches","matches"]`}, scanresult.Incomplete, "does not fit"},
		{"claims not checked", []string{`["visible","matches"]`, `["not_checked","matches"]`}, scanresult.Incomplete, "does not fit"},
		{"recovery left out", []string{recovery, ``, requests, oneRequest}, scanresult.Incomplete, "does not fit"},
		{"steps left out", []string{`"stepsCompleted":1,"req`, `"stepsCompleted":0,"req`}, scanresult.Incomplete, "does not fit"},
		{"more injected than allowed", []string{`"matched":2,"injected":1`, `"matched":4,"injected":3`}, scanresult.Incomplete, "does not fit"},
		{"sample of another method", []string{`{"method":"POST"`, `{"method":"GET"`}, scanresult.Incomplete, "does not fit"},
		{"unknown member", []string{`"notes"`, `"verdict":"PASS","notes"`}, scanresult.Incomplete, "does not fit"},
		{"not an object", []string{recovered, `[]`}, scanresult.Incomplete, "does not fit"},
		{"truncated", []string{`}}`, `}`, recovered[len(recovered)-20:], ``}, scanresult.Incomplete, "does not fit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := recovered
			for index := 0; index < len(tc.edits); index += 2 {
				raw = strings.Replace(raw, tc.edits[index], tc.edits[index+1], 1)
			}
			if tc.edits != nil && raw == recovered {
				t.Fatal("no edit applied")
			}
			result := scenario.Judge(json.RawMessage(raw))
			if result.Verdict != tc.verdict || !strings.Contains(strings.Join(result.Reasons, "\n"), tc.reason) {
				t.Fatalf("%s %q, want %s %q", result.Verdict, result.Reasons, tc.verdict, tc.reason)
			}
			if (result.Verdict == scanresult.Pass) != (len(result.Reasons) == 0) {
				t.Fatalf("%s with reasons %q", result.Verdict, result.Reasons)
			}
		})
	}
}

func TestDocumentVerdictAndPrivacy(t *testing.T) {
	scenario := parsed(t)
	pass, incomplete := scenario.Judge(json.RawMessage(recovered)), scenario.Incomplete("stopped")
	fail := scenario.Judge(json.RawMessage(strings.Replace(recovered, `"observed":["matches"]}`, `"observed":["differs"]}`, 1)))
	for _, tc := range []struct {
		results []Result
		want    scanresult.Verdict
	}{
		{nil, scanresult.Incomplete},
		{[]Result{pass}, scanresult.Pass},
		{[]Result{pass, incomplete}, scanresult.Incomplete},
		{[]Result{incomplete, fail, pass}, scanresult.Fail},
	} {
		document := NewDocument(scanresult.Tool{}, "http://localhost", scanresult.Viewport{}, tc.results)
		if document.Verdict != tc.want || !strings.Contains(document.Markdown(), "**Result: "+string(tc.want)+"**") {
			t.Errorf("%s, want %s", document.Verdict, tc.want)
		}
		raw, err := json.Marshal(document)
		if err != nil || strings.Contains(string(raw)+document.Markdown(), "secret-value") || strings.Contains(string(raw), "step=1") {
			t.Errorf("the report repeats a declared value or query: %v", err)
		}
	}
}
