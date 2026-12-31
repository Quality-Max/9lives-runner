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

func parsed(t *testing.T) Check {
	t.Helper()
	file, err := Parse([]byte(valid))
	if err != nil {
		t.Fatal(err)
	}
	return file.Scenarios[0].On("http://localhost")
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
		{"no recovery steps", `"recovery":{"steps":[{"action":"click","target":{"role":"button","name":"Retry"}}],`, `"recovery":{`, "recovery.steps is required"},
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
	recovered      = `{"page":{"httpStatus":200},"stepsCompleted":1,"requests":{"matched":2,"injected":1,"passedThrough":0,"afterLift":1,"samples":[` + sampleInjected + `,` + sampleLifted + `]},"observed":["visible","matches"],"stability":"held","recovery":{"stepsCompleted":1,"observed":["matches"],"stability":"held"},"notes":{"pageErrors":0,"noText":false}}`
)

func TestJudgeNeedsAnInjectedFaultAndEveryExpectation(t *testing.T) {
	const recovery = `"recovery":{"stepsCompleted":1,"observed":["matches"],"stability":"held"},`
	const read = `"observed":["visible","matches"],"stability":"held"`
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
		{"no error shown", []string{recovery, ``, requests, oneRequest, read, `"observed":["absent","matches"],"stability":"unmet"`}, scanresult.Fail, "alert should be visible; observed: absent"},
		{"input lost", []string{recovery, ``, requests, oneRequest, read, `"observed":["visible","differs"],"stability":"unmet"`}, scanresult.Fail, "declared value; observed: differs"},
		{"retry does not work", []string{`"observed":["matches"],"stability":"held"}`, `"observed":["absent"],"stability":"unmet"}`}, scanresult.Fail, "after the fault was lifted"},
		{"retry sent no request", []string{requests, oneRequest}, scanresult.Incomplete, "no request matched POST /api/orders after"},
		{"ambiguous target", []string{recovery, ``, requests, oneRequest, read, `"observed":["ambiguous","matches"],"stability":"unmet"`}, scanresult.Incomplete, "ambiguous"},
		{"unreadable target", []string{`"observed":["matches"],"stability":"held"}`, `"observed":["unreadable"],"stability":"unmet"}`}, scanresult.Incomplete, "unreadable"},
		{"met too late to hold", []string{recovery, ``, requests, oneRequest, `"stability":"held"`, `"stability":"undetermined"`}, scanresult.Incomplete, "could not be determined within 5000 ms"},
		{"unmet too early to count", []string{recovery, ``, requests, oneRequest, read, `"observed":["absent","matches"],"stability":"undetermined"`}, scanresult.Incomplete, "could not be determined"},
		{"recovery met too late", []string{`["matches"],"stability":"held"`, `["matches"],"stability":"undetermined"`}, scanresult.Incomplete, "after the fault was lifted, the expectations could not"},
		{"no match", []string{recovery, ``, requests, noRequest, read, `"observed":[]`, `"stepsCompleted":1,"req`, `"stopped":"no_match","stepsCompleted":1,"req`}, scanresult.Incomplete, "no request received the fault"},
		{"step failed", []string{recovery, ``, requests, noRequest, read, `"observed":[]`, `"stepsCompleted":1,"req`, `"stopped":"step_failed","stepsCompleted":0,"req`}, scanresult.Incomplete, `step 1 of 1 (click button "Place order")`},
		{"recovery step failed", []string{`{"stepsCompleted":1,"observed":["matches"],"stability":"held"}`, `{"stepsCompleted":0,"observed":[]}`, `"stepsCompleted":1,"req`, `"stopped":"recovery_step_failed","stepsCompleted":1,"req`}, scanresult.Incomplete, "recovery step 1 of 1"},
		{"page error", []string{recovery, ``, requests, noRequest, read, `"observed":[]`, `200`, `500`, `"stepsCompleted":1,"req`, `"stopped":"page_not_served","stepsCompleted":0,"req`}, scanresult.Incomplete, "HTTP 500"},

		// Evidence that contradicts itself or the scenario.
		{"met without an injection", []string{requests, noRequest}, scanresult.Incomplete, "does not fit"},
		{"stopped but read", []string{`"stepsCompleted":1,"req`, `"stopped":"no_match","stepsCompleted":1,"req`}, scanresult.Incomplete, "does not fit"},
		{"held but not met", []string{`["visible","matches"]`, `["absent","matches"]`}, scanresult.Incomplete, "does not fit"},
		{"unmet but met", []string{recovery, ``, requests, oneRequest, `"stability":"held"`, `"stability":"unmet"`}, scanresult.Incomplete, "does not fit"},
		{"no stability", []string{`"stability":"held",`, ``}, scanresult.Incomplete, "does not fit"},
		{"unknown stability", []string{`"stability":"held"`, `"stability":"stable"`}, scanresult.Incomplete, "does not fit"},
		{"impossible status", []string{`200`, `2000`}, scanresult.Incomplete, "does not fit"},
		{"different path", []string{`/api/orders`, `/unrelated`}, scanresult.Incomplete, "does not fit"},
		{"longer path", []string{`/api/orders`, `/api/orders/1`}, scanresult.Incomplete, "does not fit"},
		{"other origin", []string{`http://localhost/`, `http://localhost:81/`}, scanresult.Incomplete, "does not fit"},
		{"origin as a prefix", []string{`http://localhost/`, `http://localhost.example/`}, scanresult.Incomplete, "does not fit"},
		{"empty URL", []string{`http://localhost/api/orders`, ``}, scanresult.Incomplete, "does not fit"},
		{"URL with a query", []string{`/api/orders`, `/api/orders?demo=canary`}, scanresult.Incomplete, "does not fit"},
		{"URL with a fragment", []string{`/api/orders`, `/api/orders#canary`}, scanresult.Incomplete, "does not fit"},
		{"URL with userinfo", []string{`http://localhost`, `http://canary@localhost`}, scanresult.Incomplete, "does not fit"},
		{"URL with a control character", []string{`/api/orders`, `/api/orders\u001b[2J`}, scanresult.Incomplete, "does not fit"},
		{"hidden path", []string{`/api/orders`, `/api/[REDACTED]`}, scanresult.Incomplete, "does not fit"},
		{"after-lift sample first", []string{sampleInjected, sampleLifted}, scanresult.Incomplete, "does not fit"},
		{"unfinished instead of injected", []string{`"outcome":"injected"`, `"outcome":"unfinished"`}, scanresult.Incomplete, "does not fit"},
		{"unknown outcome", []string{`"outcome":"injected"`, `"outcome":"canary"`}, scanresult.Incomplete, "does not fit"},
		{"missing outcome", []string{`,"outcome":"injected"`, ``}, scanresult.Incomplete, "does not fit"},
		{"unknown resource type", []string{`"resourceType":"fetch"`, `"resourceType":"canary"`}, scanresult.Incomplete, "does not fit"},
		{"missing resource type", []string{`,"resourceType":"fetch"`, ``}, scanresult.Incomplete, "does not fit"},
		{"sample left out", []string{`,` + sampleLifted, ``}, scanresult.Incomplete, "does not fit"},
		{"repeated count", []string{`"injected":1`, `"injected":0,"injected":1`}, scanresult.Incomplete, "does not fit"},
		{"case variant", []string{`"injected":1`, `"Injected":1`}, scanresult.Incomplete, "does not fit"},
		{"added case variant", []string{`"injected":1`, `"injected":1,"Injected":1`}, scanresult.Incomplete, "does not fit"},
		{"missing count", []string{`"passedThrough":0,`, ``}, scanresult.Incomplete, "does not fit"},
		{"missing samples", []string{`"afterLift":1,"samples":[` + sampleInjected + `,` + sampleLifted + `]`, `"afterLift":1`}, scanresult.Incomplete, "does not fit"},
		{"missing notes", []string{`,"notes":{"pageErrors":0,"noText":false}`, ``}, scanresult.Incomplete, "does not fit"},
		{"missing note", []string{`,"noText":false`, ``}, scanresult.Incomplete, "does not fit"},
		{"null", []string{`"pageErrors":0`, `"pageErrors":null`}, scanresult.Incomplete, "does not fit"},
		{"second value", []string{`"noText":false}}`, `"noText":false}}{}`}, scanresult.Incomplete, "does not fit"},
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
			if encoded, err := json.Marshal(result); err != nil || strings.Contains(string(encoded), "canary") {
				t.Fatalf("the result repeats a raw value: %v", err)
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
	fail := scenario.Judge(json.RawMessage(strings.Replace(recovered, `"observed":["matches"],"stability":"held"}`, `"observed":["differs"],"stability":"unmet"}`, 1)))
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

func TestSamplesAccountForEveryCount(t *testing.T) {
	const i, p, a, u = injected, passedThrough, afterLift, unfinished
	many := func(outcome RequestOutcome, count int) []RequestOutcome {
		outcomes := make([]RequestOutcome, count)
		for index := range outcomes {
			outcomes[index] = outcome
		}
		return outcomes
	}
	two := 2
	for _, tc := range []struct {
		name                          string
		times                         *int
		matched, injected, pass, lift int
		samples                       []RequestOutcome
		want                          bool
	}{
		{"none", nil, 0, 0, 0, 0, nil, true},
		{"an unfinished one", nil, 2, 1, 0, 0, []RequestOutcome{u, i}, true},
		{"times used up", &two, 5, 2, 2, 1, []RequestOutcome{i, i, p, p, a}, true},
		{"times used up by an unfinished one", &two, 3, 1, 1, 0, []RequestOutcome{i, u, p}, true},
		{"overflow", nil, 30, 28, 0, 0, append(many(i, 19), u), true},
		{"overflow of lifted requests", nil, 30, 1, 0, 29, append(many(i, 1), many(a, 19)...), true},

		{"unfinished not counted", nil, 1, 1, 0, 0, []RequestOutcome{u}, false},
		{"count without its sample", nil, 2, 1, 0, 0, []RequestOutcome{i, i}, false},
		{"passed through without times", nil, 2, 1, 1, 0, []RequestOutcome{i, p}, false},
		{"passed through too early", &two, 2, 1, 1, 0, []RequestOutcome{i, p}, false},
		{"injected beyond times", &two, 3, 3, 0, 0, []RequestOutcome{i, i, i}, false},
		{"injected after the lift", nil, 2, 1, 0, 1, []RequestOutcome{a, i}, false},
		{"more than matched", nil, 1, 1, 0, 1, []RequestOutcome{i}, false},
		{"samples cut short", nil, 30, 30, 0, 0, many(i, 19), false},
		{"too many samples", nil, 30, 30, 0, 0, many(i, 21), false},
		{"overflow beyond a count", nil, 30, 5, 0, 0, many(i, 20), false},
		{"lifted sample hides injected ones", nil, 30, 11, 0, 19, append(many(i, 1), many(a, 19)...), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := parsed(t)
			check.Fault.Times = tc.times
			counts := Requests{Matched: tc.matched, Injected: tc.injected, PassedThrough: tc.pass, AfterLift: tc.lift}
			for _, outcome := range tc.samples {
				counts.Samples = append(counts.Samples, Request{Method: "POST", URL: "http://localhost/api/orders", ResourceType: "xhr", Outcome: outcome})
			}
			if got := check.accounted(counts); got != tc.want {
				t.Fatalf("got %v", got)
			}
		})
	}
}

// The helper's test reads the same file: what it writes, this side accepts.
func TestSampleURLsStayRedactedAndMatchTheirFault(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "faults", "sample-urls.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct {
		URL, Sample      string
		Accepts, Refuses []string
	}
	if err := json.Unmarshal(data, &vectors); err != nil || len(vectors) == 0 {
		t.Fatalf("vectors: %v", err)
	}
	check := parsed(t)
	for _, vector := range vectors {
		sample := strings.ReplaceAll(vector.Sample, "LONG", strings.Repeat("a", 600))
		sample = sample[:min(len(sample), maxURLBytes)]
		full := strings.ReplaceAll(vector.URL, "LONG", strings.Repeat("a", 600))
		full, _, _ = strings.Cut(full, "?")
		if got := sampleURL(full); got != sample {
			t.Errorf("%s: sample %s", vector.URL, got)
		}
		check.Fault.Path = strings.TrimPrefix(full, "http://localhost")
		if !check.permits(sample) {
			t.Errorf("%s: refused for its exact path", vector.URL)
		}
		for want, paths := range map[bool][]string{true: vector.Accepts, false: vector.Refuses} {
			for _, path := range paths {
				check.Fault.Path = strings.ReplaceAll(path, "LONG", strings.Repeat("a", 600))
				if check.permits(sample) != want {
					t.Errorf("%s: fault %s, want %v", vector.URL, path, want)
				}
			}
		}
	}
	check.Origin = ""
	if check.permits("/api/orders") {
		t.Error("accepted a sample without an origin")
	}
}

func TestReproductionSettlesAsTheHelperDoes(t *testing.T) {
	helper, err := os.ReadFile(filepath.Join("..", "..", "packages", "browser-checks", "src", "settle.ts"))
	if err != nil || string(helper) != settleSource {
		t.Fatalf("settle.ts differs, run node scripts/bundle-browser-checks.cjs: %v", err)
	}
	if !strings.Contains(settleSource, "HOLD_MS = 500;") {
		t.Fatal("holdMS differs from HOLD_MS")
	}
	code := Repro("http://localhost", scanresult.Viewport{Width: 800, Height: 600}, []Scenario{parsed(t).Scenario})
	// 60 s to load, then 5 s for the match, 2 for each phase's step and group.
	if strings.Contains(code, "export ") || strings.Contains(code, "waitForTimeout") || !strings.Contains(code, "test.setTimeout(85000);") {
		t.Fatalf("reproduction:\n%s", code)
	}
}
