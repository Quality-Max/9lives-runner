package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const scanPageHead = `<!doctype html><html lang="en"><head><title>Order overview page</title>` +
	`<meta name="description" content="A fixture page with a title and a description long enough for the scan."></head><body><h1>Orders</h1><p>Two open orders.</p>`

// scanPolicyServer serves one page per outcome. /clean has only medium and
// lower findings (response headers); /broken adds a console error, which is high.
func scanPolicyServer(t *testing.T) string {
	pages := map[string]string{
		"/clean":  scanPageHead + `</body></html>`,
		"/broken": scanPageHead + `<script>console.error('checkout calculation failed')</script></body></html>`,
		// The page breaks the accessibility check; every other check still runs.
		"/partial":        scanPageHead + `<input id="email"><script>CSS.escape = () => { throw new Error('token=canary') }</script></body></html>`,
		"/partial-broken": scanPageHead + `<input id="email"><script>console.error('boom'); CSS.escape = () => { throw new Error('x') }</script></body></html>`,
		"/blank":          `<!doctype html><html lang="en"><head><title>Nothing painted</title></head><body></body></html>`,
		"/links":          scanPageHead + `<a href="/clean">One</a><a href="/gone">Two</a></body></html>`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/favicon.ico" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path == "/unavailable" {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(pages["/clean"]))
			return
		}
		page, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(page))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

type scanDocument struct {
	Verdict        string
	VerdictReasons []string
	Policy         struct {
		FailOn             string
		FailOnNew          bool
		AtOrAboveThreshold *int
		NewFindings        *int
	}
	Coverage *struct {
		Complete bool
		Checks   []struct {
			Check, Status, Reason string
			Limits                []string
		}
	}
	Findings []scanFinding
	Score    *int
}

func runScan(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(append([]string{"scan"}, args...), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestScanVerdictsAndExitCodes(t *testing.T) {
	root := browserProject(t)
	server := scanPolicyServer(t)
	t.Chdir(root)
	accept := func(name, page, checks string) {
		if code, _, stderr := runScan(t, server+page, "--allow-private-network", "--checks", checks, "--format", "json", "--out", name); code != exitPassed {
			t.Fatalf("baseline %s: exit %d: %s", name, code, stderr)
		}
	}
	accept("clean.json", "/clean", "seo,console,security_headers")
	accept("broken.json", "/broken", "seo,console,security_headers")

	for _, tc := range []struct {
		name, page, args string
		code             int
		verdict, reason  string
	}{
		{"no policy reports findings without judging", "/broken", "", exitPassed, scanPass, ""},
		{"below threshold", "/clean", "--fail-on high", exitPassed, scanPass, ""},
		{"at threshold", "/clean", "--fail-on medium", exitFailed, scanFail, "at or above medium"},
		{"above threshold", "/broken", "--fail-on=low", exitFailed, scanFail, "at or above low"},
		{"critical only", "/broken", "--fail-on critical", exitPassed, scanPass, ""},
		{"seeded regression", "/broken", "--baseline clean.json --fail-on-new", exitFailed, scanFail, "1 new finding(s) since baseline"},
		{"unchanged accepted run", "/broken", "--baseline broken.json --fail-on-new", exitPassed, scanPass, ""},
		{"baseline does not exempt from the threshold", "/broken", "--baseline broken.json --fail-on high", exitFailed, scanFail, "1 finding(s) at or above high"},
		{"accepted by one policy, refused by the other", "/broken", "--baseline broken.json --fail-on-new --fail-on high", exitFailed, scanFail, "1 finding(s) at or above high"},
		{"new finding below the threshold still fails", "/broken", "--baseline clean.json --fail-on-new --fail-on critical", exitFailed, scanFail, "1 new finding(s)"},
		{"both policies pass", "/clean", "--baseline clean.json --fail-on-new --fail-on high", exitPassed, scanPass, ""},
		{"stopped check without a policy", "/partial", "--checks accessibility,seo", exitIncomplete, scanIncomplete, "accessibility: the check stopped with an error"},
		{"stopped check under a satisfied policy", "/partial", "--checks accessibility,seo --fail-on critical", exitIncomplete, scanIncomplete, "accessibility"},
		{"stopped check under the regression policy", "/partial", "--checks accessibility,seo --baseline clean.json --fail-on-new", exitIncomplete, scanIncomplete, "accessibility"},
		{"a violation outranks a stopped check", "/partial-broken", "--checks accessibility,console --fail-on high", exitFailed, scanFail, "accessibility: the check stopped"},
		{"vitals nothing painted", "/blank", "--checks performance --fail-on high", exitIncomplete, scanIncomplete, "First Contentful Paint"},
		{"error page", "/unavailable", "--fail-on low", exitIncomplete, scanIncomplete, "the target answered HTTP 503"},
		{"error page is not a regression", "/unavailable", "--baseline clean.json --fail-on-new", exitIncomplete, scanIncomplete, "HTTP 503"},
		{"links excluded, the rest judged", "/links", "--checks links,seo --max-links 0 --fail-on medium", exitPassed, scanPass, ""},
		{"nothing left to judge", "/links", "--checks links --max-links 0 --fail-on low", exitIncomplete, scanIncomplete, "no check ran"},
		{"broken link", "/links", "--checks links --fail-on medium", exitFailed, scanFail, "at or above medium"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{server + tc.page, "--allow-private-network", "--format", "json"}
			if !strings.Contains(tc.args, "--checks") {
				args = append(args, "--checks", "seo,console,security_headers")
			}
			code, stdout, stderr := runScan(t, append(args, strings.Fields(tc.args)...)...)
			var result scanDocument
			if err := json.Unmarshal([]byte(stdout), &result); err != nil {
				t.Fatalf("exit %d, %v: %s", code, err, stderr)
			}
			if code != tc.code || result.Verdict != tc.verdict || !strings.Contains(strings.Join(result.VerdictReasons, "; "), tc.reason) || !strings.Contains(stderr, tc.reason) {
				t.Fatalf("exit %d, verdict %s %v, stderr %q", code, result.Verdict, result.VerdictReasons, stderr)
			}
			if (len(result.VerdictReasons) == 0) != (tc.verdict == scanPass) || result.Coverage == nil {
				t.Fatalf("reasons %v, coverage %+v", result.VerdictReasons, result.Coverage)
			}
			if strings.Contains(stdout+stderr, "canary") {
				t.Fatal("the page's error text reached the report")
			}
		})
	}
}

func TestScanDisclosesLinksBeyondTheLimit(t *testing.T) {
	root := browserProject(t)
	server := scanPolicyServer(t)
	t.Chdir(root)
	code, stdout, stderr := runScan(t, server+"/links", "--allow-private-network", "--checks", "links", "--max-links", "1", "--fail-on", "medium")
	if code != exitPassed || !strings.Contains(stdout, "- links: 1 of 2 links checked (max_links 1)") {
		t.Fatalf("exit %d: %s %s", code, stdout, stderr)
	}
	// The unexamined link's accepted finding is not reported as fixed.
	if code, _, stderr = runScan(t, server+"/links", "--allow-private-network", "--checks", "links", "--format", "json", "--out", "links.json"); code != exitPassed {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	code, stdout, stderr = runScan(t, server+"/links", "--allow-private-network", "--checks", "links", "--max-links", "1", "--baseline", "links.json", "--fail-on-new")
	if code != exitPassed || !strings.Contains(stdout, "1 baseline finding not compared") || strings.Contains(stdout, "fixed") {
		t.Fatalf("exit %d: %s %s", code, stdout, stderr)
	}
}

func TestScanStatesTheVerdictInEveryFormat(t *testing.T) {
	root := browserProject(t)
	server := scanPolicyServer(t)
	t.Chdir(root)
	for _, tc := range []struct{ page, args, want string }{
		{"/broken", "--checks console --fail-on high", "**Result: FAIL** · 1 finding(s) at or above high"},
		{"/broken", "--checks console --fail-on critical", "**Result: PASS** · the requested checks completed; no finding at or above critical"},
		{"/broken", "--checks console", "**Result: PASS** · the requested checks completed; without --fail-on or --fail-on-new, findings are not judged"},
		{"/partial", "--checks accessibility,seo", "**Result: INCOMPLETE** · accessibility: the check stopped with an error"},
		{"/partial", "--checks accessibility,seo", "⚠️ incomplete, 1 of 2 checks completed"},
		{"/broken", "--checks console --fail-on high --format issue", "<!-- 9lives: result FAIL: 1 finding(s) at or above high -->"},
		{"/partial", "--checks accessibility,seo --format issue", "<!-- 9lives: result INCOMPLETE: accessibility"},
	} {
		_, stdout, stderr := runScan(t, append([]string{server + tc.page, "--allow-private-network"}, strings.Fields(tc.args)...)...)
		if !strings.Contains(stdout, tc.want) {
			t.Fatalf("%s %s: %s\n%s", tc.page, tc.args, stdout, stderr)
		}
	}
}

func TestScanWithoutAResultReportsIncomplete(t *testing.T) {
	root := browserProject(t)
	closed := httptest.NewServer(http.NotFoundHandler())
	target := closed.URL + "/orders?token=canary"
	closed.Close()
	t.Chdir(root)
	if err := os.WriteFile("report.json", []byte(`{"verdict":"PASS"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runScan(t, target, "--allow-private-network", "--checks", "seo", "--fail-on", "high", "--format", "json", "--out", "report.json")
	written, err := os.ReadFile("report.json")
	if err != nil {
		t.Fatal(err)
	}
	var result scanDocument
	if err := json.Unmarshal(written, &result); err != nil || code != exitIncomplete || result.Verdict != scanIncomplete || result.Score != nil || result.Findings != nil || result.Coverage.Complete || result.Coverage.Checks[0].Status != "incomplete" {
		t.Fatalf("exit %d, %v: %s", code, err, written)
	}
	if strings.Contains(string(written)+stdout+stderr, "canary") || !strings.Contains(stderr, "could not be reached") {
		t.Fatalf("report %s, stderr %q", written, stderr)
	}
	// Such a report is no baseline, and an outage does not replace one.
	if code, _, stderr = runScan(t, target, "--allow-private-network", "--baseline", "report.json", "--fail-on-new"); code != exitUsage || !strings.Contains(stderr, "incomplete scan") {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	accepted := []byte(`{"findings":[]}`)
	if err := os.WriteFile("accepted.json", accepted, 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = runScan(t, target, "--allow-private-network", "--baseline", "accepted.json", "--fail-on-new", "--format", "json", "--out", "accepted.json")
	if after, _ := os.ReadFile("accepted.json"); code != exitIncomplete || !bytes.Equal(after, accepted) || !strings.Contains(stderr, "does not replace") {
		t.Fatalf("exit %d, baseline %s: %s", code, after, stderr)
	}
	// A refused destination and a timeout read the same way.
	for _, args := range [][]string{{target}, {target, "--allow-private-network", "--timeout", "1ms"}} {
		if code, stdout, _ = runScan(t, args...); code != exitIncomplete || !strings.Contains(stdout, "**Result: INCOMPLETE**") {
			t.Fatalf("%v: exit %d: %s", args, code, stdout)
		}
	}
}

func TestScanPolicyArgumentsAreRefusedBeforeABrowserStarts(t *testing.T) {
	t.Chdir(t.TempDir())
	files := map[string]string{
		"text.json":      `not json`,
		"array.json":     `[]`,
		"other.json":     `{"tests":[]}`,
		"null.json":      `{"findings":null}`,
		"foreign.json":   `{"findings":[{"rule":"x","message":"y"}]}`,
		"nullentry.json": `{"findings":[null]}`,
		"truncated.json": `{"findingCount":2,"findings":[]}`,
		"newer.json":     `{"version":99,"findings":[]}`,
		"partial.json":   `{"findings":[],"coverage":{"complete":false,"page":{"served":true},"checks":[]}}`,
		"error.json":     `{"findings":[],"coverage":{"complete":true,"page":{"served":false},"checks":[]}}`,
	}
	for name, body := range files {
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	page := "https://example.com/"
	cases := [][]string{
		{"--fail-on", "urgent", "--fail-on must be one of"},
		{"--fail-on", "HIGH", "--fail-on must be one of"},
		{"--fail-on=", "--fail-on must be one of"},
		{"--fail-on", "--fail-on-new", "--fail-on must be one of"},
		{"--fail-on", "scan takes one URL"},
		{"--fail-on-new", "needs --baseline"},
		{"--baseline", "missing.json", "existing file"},
	}
	for name := range files {
		cases = append(cases, []string{"--baseline", name, "--fail-on-new", "baseline"})
	}
	for _, tc := range cases {
		args, want := tc[:len(tc)-1], tc[len(tc)-1]
		if code, stdout, stderr := runScan(t, append([]string{page}, args...)...); code != exitUsage || stdout != "" || !strings.Contains(stderr, want) {
			t.Fatalf("%v: exit %d, %q %q", args, code, stdout, stderr)
		}
	}
}

// Helper evidence that contradicts the request can only lower the verdict.
func TestDecideScanNeverPassesOnBadEvidence(t *testing.T) {
	served := `"page":{"served":true}`
	seo := `{"check":"seo","status":"completed"}`
	low := `{"severity":"low","category":"seo","message":"m"}`
	for name, tc := range map[string]struct {
		policy scanPolicy
		raw    string
		want   string
	}{
		"complete":            {scanPolicy{FailOn: "high"}, `{"findingCount":1,"findings":[` + low + `],"coverage":{"complete":true,` + served + `,"checks":[` + seo + `]}}`, scanPass},
		"not an object":       {scanPolicy{}, `[]`, scanIncomplete},
		"no coverage":         {scanPolicy{}, `{"findingCount":0,"findings":[]}`, scanIncomplete},
		"no findings":         {scanPolicy{}, `{"findingCount":0,"coverage":{"complete":true,` + served + `,"checks":[` + seo + `]}}`, scanIncomplete},
		"count mismatch":      {scanPolicy{}, `{"findingCount":3,"findings":[],"coverage":{"complete":true,` + served + `,"checks":[` + seo + `]}}`, scanIncomplete},
		"missing check":       {scanPolicy{}, `{"findingCount":0,"findings":[],"coverage":{"complete":true,` + served + `,"checks":[]}}`, scanIncomplete},
		"duplicate check":     {scanPolicy{}, `{"findingCount":0,"findings":[],"coverage":{"complete":true,` + served + `,"checks":[` + seo + `,` + seo + `]}}`, scanIncomplete},
		"foreign check":       {scanPolicy{}, `{"findingCount":0,"findings":[],"coverage":{"complete":true,` + served + `,"checks":[` + seo + `,{"check":"links","status":"completed"}]}}`, scanIncomplete},
		"unasked exclusion":   {scanPolicy{}, `{"findingCount":0,"findings":[],"coverage":{"complete":true,` + served + `,"checks":[{"check":"seo","status":"not_run"}]}}`, scanIncomplete},
		"unknown status":      {scanPolicy{}, `{"findingCount":0,"findings":[],"coverage":{"complete":true,` + served + `,"checks":[{"check":"seo","status":"ok"}]}}`, scanIncomplete},
		"contradictory":       {scanPolicy{}, `{"findingCount":0,"findings":[],"coverage":{"complete":false,` + served + `,"checks":[` + seo + `]}}`, scanIncomplete},
		"page not served":     {scanPolicy{FailOn: "low"}, `{"findingCount":1,"findings":[` + low + `],"coverage":{"complete":true,"page":{},"checks":[` + seo + `]}}`, scanIncomplete},
		"unknown severity":    {scanPolicy{FailOn: "high"}, `{"findingCount":1,"findings":[{"severity":"blocker"}],"coverage":{"complete":true,` + served + `,"checks":[` + seo + `]}}`, scanIncomplete},
		"no comparison":       {scanPolicy{FailOnNew: true}, `{"findingCount":0,"findings":[],"coverage":{"complete":true,` + served + `,"checks":[` + seo + `]}}`, scanIncomplete},
		"comparison no array": {scanPolicy{FailOnNew: true}, `{"findingCount":0,"findings":[],"delta":{},"coverage":{"complete":true,` + served + `,"checks":[` + seo + `]}}`, scanIncomplete},
	} {
		if got := decideScan(tc.policy, []string{"seo"}, false, json.RawMessage(tc.raw)); got.Verdict != tc.want || (got.exitCode() == exitPassed) != (tc.want == scanPass) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// Each documented intent must lead to a command that is really in the
// document and gives the outcome the reader expects.
func TestScanPolicyDiscoveryCases(t *testing.T) {
	repository, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(repository, "testdata", "discovery", "scan-policy.json"))
	if err != nil {
		t.Fatal(err)
	}
	var suite struct {
		Cases []struct {
			Intent, Document, Command, Page, Baseline, Verdict string
			Exit                                               int
		}
	}
	if err := json.Unmarshal(data, &suite); err != nil || len(suite.Cases) == 0 {
		t.Fatalf("cases: %v", err)
	}
	for _, tc := range suite.Cases {
		document, err := os.ReadFile(filepath.Join(repository, filepath.FromSlash(tc.Document)))
		if err != nil || !strings.Contains(string(document), strings.Replace(tc.Command, "<url>", "http://localhost:3000/", 1)+"\n") {
			t.Errorf("%s: %s does not show %q", tc.Intent, tc.Document, tc.Command)
		}
	}
	root := browserProject(t)
	server := scanPolicyServer(t)
	t.Chdir(root)
	for _, tc := range suite.Cases {
		if tc.Baseline != "" {
			if code, _, stderr := runScan(t, server+tc.Baseline, "--allow-private-network", "--format", "json", "--out", "baseline.json"); code != exitPassed {
				t.Fatalf("%s: baseline exit %d: %s", tc.Intent, code, stderr)
			}
		}
		args := strings.Fields(strings.Replace(tc.Command, "<url>", server+tc.Page, 1))[2:]
		if code, stdout, stderr := runScan(t, args...); code != tc.Exit || !strings.Contains(stdout, "**Result: "+tc.Verdict+"**") {
			t.Errorf("%s: exit %d: %s", tc.Intent, code, stderr)
		}
	}
}
