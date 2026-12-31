package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

// legacyBaseline rewrites a result as a release before the comparison context
// wrote it: with ids and coverage, without rules, instances or a context.
func legacyBaseline(t *testing.T, from, to string, edit func([]any) []any) {
	t.Helper()
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"comparison", "tool", "summary", "limitations", "scope", "policy"} {
		delete(result, name)
	}
	findings := result["findings"].([]any)
	for _, finding := range findings {
		delete(finding.(map[string]any), "rule")
		delete(finding.(map[string]any), "instance")
	}
	if edit != nil {
		findings = edit(findings)
	}
	result["findings"], result["findingCount"] = findings, len(findings)
	data, _ = json.Marshal(result)
	write(t, to, string(data))
}

// redirectServer answers 200 for every page. Some addresses lead to another
// one, as an application does that asks for a sign-in.
func redirectServer(t *testing.T) string {
	const broken = `<script>console.error('checkout calculation failed')</script>`
	to := map[string]string{"/account": "/login?next=canary", "/home": "/clean", "/slash": "/slash/", "/start": "/broken", "/plain-login": "/login", "/session": "/login;jsessionid=canary"}
	pages := map[string]string{
		"/clean": "", "/broken": broken, "/slash/": "", "/login": "",
		"/script": `<script>if (location.pathname === '/script') location.replace('/login#canary')</script>`,
		"/router": `<script>history.replaceState({}, '', '/login')</script>`,
		"/hash":   `<script>location.hash = '/canary'</script>`,
		"/query":  `<script>history.replaceState({}, '', '?step=canary')</script>`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if target := to[r.URL.Path]; target != "" {
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
		page, _, _ := strings.Cut(r.URL.Path, ";")
		body, ok := pages[page]
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(scanPageHead + body + `</body></html>`))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func readScan(t *testing.T, path string) (scanresult.Document, []byte) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	document, err := scanresult.Decode(data)
	if err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	return document, data
}

// A finding of the accepted page is absent from a sign-in page, which is not a
// fix. The same address leading to the same page is still compared.
func TestScanComparesTheMeasuredPage(t *testing.T) {
	t.Chdir(browserProject(t))
	server, other := redirectServer(t), redirectServer(t)
	for _, tc := range []struct {
		name, before, after string
		code                int
		reason              string // empty when the comparison is complete
	}{
		{"no redirect", "/broken", "/broken", exitPassed, ""},
		{"both lead to one page", "/start", "/start", exitPassed, ""},
		{"trailing slash in both", "/slash", "/slash", exitPassed, ""},
		{"sign-in in both", "/plain-login", "/plain-login", exitPassed, ""},
		{"sign-in now", "/broken", "/plain-login", exitIncomplete, "another page than in the baseline"},
		{"sign-in in the baseline only", "/plain-login", "/broken", exitIncomplete, "another page than in the baseline"},
		{"another page than before", "/start", "/home", exitIncomplete, "another page than in the baseline"},
		{"sign-in by script", "/broken", "/script", exitIncomplete, "not recorded"},
		{"sign-in by the page's router", "/broken", "/router", exitIncomplete, "another page than in the baseline"},
		{"sign-in with a return address", "/broken", "/account", exitIncomplete, "not recorded"},
		{"the same return address is not known", "/account", "/account", exitIncomplete, "not recorded"},
		{"session in the path", "/broken", "/session", exitIncomplete, "not recorded"},
		{"hash route", "/broken", "/hash", exitIncomplete, "not recorded"},
		{"query set by the page", "/broken", "/query", exitIncomplete, "not recorded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The two servers are previews, and the route names one page of both.
			scan := func(host, page string, args ...string) (int, string, string) {
				return runScan(t, append(append(asOrders(host), host+page, "--allow-private-network", "--checks", "seo,console", "--json", "scan.json"), args...)...)
			}
			if code, _, stderr := scan(server, tc.before); code != exitPassed {
				t.Fatalf("baseline: exit %d: %s", code, stderr)
			}
			if err := os.Rename("scan.json", "accepted.json"); err != nil {
				t.Fatal(err)
			}
			code, stdout, stderr := scan(other, tc.after, "--baseline", "accepted.json", "--fail-on-new", "--junit", "scan.xml", "--sarif", "scan.sarif")
			document, data := readScan(t, "scan.json")
			gap := document.ComparisonGap()
			if code != tc.code || gap != (tc.reason != "") || (document.Delta == nil) != gap || !strings.Contains(stderr, tc.reason) {
				t.Fatalf("exit %d, %+v: %s", code, document.BaselineComparison(), stderr)
			}
			xmlText, _ := os.ReadFile("scan.xml")
			log, _ := os.ReadFile("scan.sarif")
			accepted, _ := os.ReadFile("accepted.json")
			all := stdout + stderr + string(slices.Concat(data, xmlText, log, accepted))
			if gap && strings.Contains(strings.ToLower(stdout), "fixed") {
				t.Errorf("a finding of another page is called fixed: %s", stdout)
			}
			if strings.Contains(all, "canary") {
				t.Error("a query, fragment or session value was repeated")
			}
		})
	}

	// Without a baseline the result says which page the findings describe.
	code, _, stderr := runScan(t, server+"/plain-login", "--allow-private-network", "--checks", "seo", "--json", "scan.json")
	document, _ := readScan(t, "scan.json")
	if measured := document.Coverage.Page.Document; code != exitPassed || measured == nil || measured.Page != server+"/login" || !strings.Contains(strings.Join(document.Limitations, "; "), "led to another page") {
		t.Fatalf("exit %d, %+v: %s", code, document, stderr)
	}
}

// Each path of a preview is a page of its own unless a route names it.
func TestScanDoesNotCompareDistinctPreviewPaths(t *testing.T) {
	t.Chdir(browserProject(t))
	server := redirectServer(t)
	for name, tc := range map[string]struct{ before, after []string }{
		"pages of one application": {[]string{server + "/broken", "--map", "app=" + server}, []string{server + "/clean", "--map", "app=" + server}},
		"undeclared pages":         {[]string{server + "/broken"}, []string{server + "/clean"}},
	} {
		code, delta, stderr := scanPreviews(t, tc.before, tc.after, "console")
		if code != exitIncomplete || delta != nil || !strings.Contains(stderr, "another ") {
			t.Errorf("%s: exit %d, %+v: %s", name, code, delta, stderr)
		}
	}
}

// A result from before the comparison context establishes a new failure, and
// nothing else. The only baseline is kept, also when the scan fails.
func TestScanAgainstALegacyBaseline(t *testing.T) {
	t.Chdir(browserProject(t))
	server := redirectServer(t)
	write(t, "state.json", emptyState)
	for _, page := range []string{"/broken", "/clean", "/plain-login"} {
		if code, _, stderr := runScan(t, server+page, "--allow-private-network", "--checks", "console,seo", "--json", "now.json"); code != exitPassed {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		legacyBaseline(t, "now.json", "legacy"+strings.ReplaceAll(page, "/", "-")+".json", nil)
	}
	legacyBaseline(t, "now.json", "legacy-none.json", func([]any) []any { return []any{} })
	// These describe /broken, whichever page was scanned to make them.
	for _, name := range []string{"legacy-none.json", "legacy-more.json"} {
		legacyBaseline(t, "legacy-broken.json", name, func(findings []any) []any {
			if name == "legacy-none.json" {
				return []any{}
			}
			return append(findings, map[string]any{"id": "0123456789ab", "severity": "low", "category": "seo", "message": "gone"})
		})
	}
	session := "--storage-state state.json --acknowledge-private-content --auth-context member"
	for _, tc := range []struct {
		name, page, baseline, args string
		code                       int
		movement                   []int // new, accepted, fixed, not compared; nil without a delta
		reason                     string
	}{
		{"new failure", "/broken", "legacy-none.json", "", exitFailed, []int{1, 0, 0, 0}, "1 new finding(s) since baseline"},
		{"nothing new", "/broken", "legacy-broken.json", "", exitIncomplete, []int{0, 1, 0, 0}, "save a new one"},
		{"gone is not fixed", "/broken", "legacy-more.json", "", exitIncomplete, []int{0, 1, 0, 1}, "save a new one"},
		{"another page", "/clean", "legacy-broken.json", "", exitIncomplete, nil, "save a new one"},
		{"query", "/broken?view=canary", "legacy-none.json", "", exitIncomplete, nil, "has a query"},
		{"fragment", "/broken#canary", "legacy-none.json", "", exitIncomplete, nil, "has a fragment"},
		{"session", "/broken", "legacy-none.json", session, exitIncomplete, nil, "uses a session"},
		{"redirect", "/plain-login", "legacy-plain-login.json", "", exitIncomplete, nil, "led to another page"},
	} {
		for _, output := range []string{"--json", "--format json --out"} {
			t.Run(tc.name+" "+output, func(t *testing.T) {
				before, err := os.ReadFile(tc.baseline)
				if err != nil {
					t.Fatal(err)
				}
				args := []string{server + tc.page, "--allow-private-network", "--checks", "console,seo", "--baseline", tc.baseline, "--fail-on-new", "--sarif", "scan.sarif"}
				args = append(args, strings.Fields(tc.args+" "+output+" "+tc.baseline)...)
				code, stdout, stderr := runScan(t, args...)
				if code != tc.code || !strings.Contains(stderr, tc.reason) || !strings.Contains(stderr, "which an incomplete scan does not replace") {
					t.Fatalf("exit %d: %s", code, stderr)
				}
				if after, _ := os.ReadFile(tc.baseline); !bytes.Equal(before, after) {
					t.Fatal("the only baseline was replaced")
				}
				if strings.Contains(stdout+stderr, "canary") {
					t.Error("a query or fragment was repeated")
				}
				var log sarifFile
				raw, _ := os.ReadFile("scan.sarif")
				if err := json.Unmarshal(raw, &log); err != nil {
					t.Fatal(err)
				}
				var got []int
				if counts := log.Runs[0].Properties.Summary.Findings; counts != nil && counts.New != nil {
					got = []int{*counts.New, *counts.Accepted, *counts.Fixed, *counts.NotCompared}
				}
				if !slices.Equal(got, tc.movement) || log.Runs[0].Invocations[0].ExecutionSuccessful {
					t.Fatalf("movement %v, want %v", got, tc.movement)
				}
			})
		}
	}
}

// Only a link that was requested and answered can be called fixed.
func TestScanCallsOnlyAnExaminedLinkFixed(t *testing.T) {
	t.Chdir(browserProject(t))
	const links = `<a href="/one">One</a><a href="/two">Two</a>`
	answer := func(two func(http.ResponseWriter)) string {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/two" {
				two(w)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(scanPageHead + links + `</body></html>`))
		}))
		t.Cleanup(server.Close)
		return server.URL
	}
	broken := answer(func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) })
	repaired := answer(func(w http.ResponseWriter) { w.WriteHeader(http.StatusOK) })
	silent := answer(func(w http.ResponseWriter) {
		if connection, _, err := w.(http.Hijacker).Hijack(); err == nil {
			connection.Close()
		}
	})
	for _, tc := range []struct {
		name, server, args string
		code               int
		movement           [4]int // new, accepted, fixed, not compared
	}{
		{"repaired", repaired, "", exitPassed, [4]int{0, 0, 1, 0}},
		{"still broken", broken, "", exitPassed, [4]int{0, 1, 0, 0}},
		{"beyond the limit", repaired, "--max-links 1", exitPassed, [4]int{0, 0, 0, 1}},
		{"links excluded", repaired, "--checks links,seo --max-links 0", exitIncomplete, [4]int{0, 0, 0, 1}},
		{"no answer", silent, "", exitFailed, [4]int{1, 0, 0, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checks := "links"
			if strings.Contains(tc.args, "--checks") {
				checks = "links,seo"
			}
			if code, _, stderr := runScan(t, broken+"/", "--map", "app="+broken, "--allow-private-network", "--checks", checks, "--json", "accepted.json"); code != exitPassed {
				t.Fatalf("baseline: exit %d: %s", code, stderr)
			}
			args := append([]string{tc.server + "/", "--map", "app=" + tc.server, "--allow-private-network", "--checks", "links", "--baseline", "accepted.json", "--fail-on-new", "--json", "scan.json"}, strings.Fields(tc.args)...)
			code, _, stderr := runScan(t, args...)
			document, _ := readScan(t, "scan.json")
			counts := document.Summary.Findings
			if code != tc.code || counts.New == nil || [4]int{*counts.New, *counts.Accepted, *counts.Fixed, *counts.NotCompared} != tc.movement {
				t.Fatalf("exit %d, %+v: %s", code, counts, stderr)
			}
		})
	}
}

// Evidence that calls a finding fixed without having shown it is refused.
func TestScanRefusesAnUnsupportedFix(t *testing.T) {
	const gone = `{"severity":"low","category":"links","message":"old","id":"b2","instance":"00000000000000b2"}`
	silent := `{"severity":"medium","category":"links","rule":"links/no-answer","message":"n","id":"c3","instance":"00000000000000c3"}`
	comparison := func(status, matched, reasons string) string {
		encoded, _ := json.Marshal(comparedScan(t, "https://example.com/").Comparison)
		return strings.Replace(string(encoded), `"status":"compared","matchedBy":"instance"`, `"status":"`+status+`","matchedBy":"`+matched+`"`+reasons, 1)
	}
	result := func(comparison string, edit ...string) json.RawMessage {
		text := identified(scanResult(t, append([]string{`{"url"`, `{"comparison":` + comparison + `,"url"`}, edit...)...))
		return json.RawMessage(text)
	}
	fixed, open := []string{`"fixed":[]`, `"fixed":[` + gone + `]`}, []string{`"fixed":[]`, `"fixed":[],"notCompared":[` + gone + `]`}
	unanswered := []string{`"findingCount":1,"findings":[`, `"findingCount":2,"findings":[` + silent + `,`, `"new":[`, `"new":[` + silent + `,`}
	legacy := comparison("incomplete", "wording", `,"reasons":["r"]`)
	for _, tc := range []struct {
		name   string
		raw    json.RawMessage
		usable bool
	}{
		{"fixed after every link answered", result(comparison("compared", "instance", ""), fixed...), true},
		{"fixed although a link gave no answer", result(comparison("compared", "instance", ""), append(fixed, unanswered...)...), false},
		{"open because a link gave no answer", result(comparison("compared", "instance", ""), append(open, unanswered...)...), true},
		{"fixed since a legacy baseline", result(legacy, fixed...), false},
		{"open since a legacy baseline", result(legacy, open...), true},
		{"delta of another page", result(comparison("incomplete", "none", `,"reasons":["r"]`)), false},
	} {
		if d := decideScan(scanPolicy{FailOnNew: true}, []string{"seo", "links"}, false, tc.raw); d.usable != tc.usable {
			t.Errorf("%s: %+v", tc.name, d)
		}
	}
	// The helper returned a delta although it measured another page.
	elsewhere := scanResult(t, `"networkIdle":true}`, `"networkIdle":true,"document":{"page":"https://example.com/login","scheme":"https"}}`)
	raw := comparedScan(t, "https://example.com/").withComparison(json.RawMessage(identified(elsewhere)))
	if d := decideScan(scanPolicy{}, []string{"seo", "links"}, false, raw); d.usable {
		t.Errorf("%+v", d)
	}
}

func TestImpossibleMeasuredPagesAreRefused(t *testing.T) {
	for document, valid := range map[string]bool{
		`{"page":"https://example.com/login","scheme":"https"}`:                   true,
		`{"project":"shop","route":"/login","scheme":"http","unnamed":["query"]}`: true,
		`{"moved":true}`:                       true,
		`{}`:                                   false,
		`{"page":"https://example.com/login"}`: false,
		`{"page":"https://example.com/?token=canary","scheme":"https"}`:                   false,
		`{"page":"https://user:canary@example.com/","scheme":"https"}`:                    false,
		`{"page":"https://example.com/","scheme":"http"}`:                                 false,
		`{"project":"shop","scheme":"https"}`:                                             false,
		`{"project":"shop","route":"/a?canary","scheme":"https"}`:                         false,
		`{"project":"shop","route":"/a","page":"https://example.com/a","scheme":"https"}`: false,
		`{"page":"https://example.com/","scheme":"https","unnamed":["token=canary"]}`:     false,
		`{"page":"https://example.com/","scheme":"https","unnamed":["query","query"]}`:    false,
	} {
		raw := scanResult(t, `"networkIdle":true}`, `"networkIdle":true,"document":`+document+`}`)
		if err := checkBaseline([]byte(raw)); (err == nil) != valid {
			t.Errorf("%s: %v", document, err)
		}
	}
}
