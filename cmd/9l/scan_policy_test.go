package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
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

// asOrders declares that whichever page is scanned is the application's
// /orders, so the server's pages stand for successive builds of one page.
func asOrders(server string) []string {
	return []string{"--map", "app=" + server, "--route", "/orders"}
}

func TestScanVerdictsAndExitCodes(t *testing.T) {
	root := browserProject(t)
	server := scanPolicyServer(t)
	t.Chdir(root)
	accept := func(name, page, checks string) {
		if code, _, stderr := runScan(t, append(asOrders(server), server+page, "--allow-private-network", "--checks", checks, "--format", "json", "--out", name)...); code != exitPassed {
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
			args := append(asOrders(server), server+tc.page, "--allow-private-network", "--format", "json")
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

func TestScanIssueVerdictStaysInsideOneComment(t *testing.T) {
	for _, decision := range []scanDecision{
		{Decision: scanresult.Decision{Verdict: scanPass}},
		{Decision: scanresult.Decision{Verdict: scanIncomplete, Reasons: []string{"example > limit\r\n---> <next> & text"}}},
	} {
		line := decision.commentLine()
		body, ok := strings.CutPrefix(line, "<!-- 9lives: result "+string(decision.Verdict)+": ")
		body, closed := strings.CutSuffix(body, " -->\n")
		if !ok || !closed || body == "" || strings.ContainsAny(body, "<>\r\n") || strings.Contains(body, "--") {
			t.Errorf("expected a single verdict comment, got %q", line)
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
	if err := json.Unmarshal(written, &result); err != nil || code != exitIncomplete || result.Verdict != scanIncomplete || result.Score != nil || result.Findings != nil || result.Coverage.Complete || result.VerdictReasons[0] != "the target could not be reached" || result.Coverage.Checks[0].Status != "incomplete" {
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

// scanResult is a consistent result of the seo and links checks with one new
// low finding. edit replaces text in it.
func scanResult(t *testing.T, edit ...string) string {
	t.Helper()
	result := `{"url":"https://example.com/","score":96,"checks":["seo","links"],` +
		`"coverage":{"complete":true,"page":{"served":true,"httpStatus":200,"loaded":true,"networkIdle":true},` +
		`"checks":[{"check":"seo","status":"completed"},{"check":"links","status":"completed","total":2,"examined":2}]},` +
		`"findingCount":1,"findings":[{"severity":"low","category":"seo","message":"m","id":"a1"}],` +
		`"delta":{"fixed":[],"new":[{"severity":"low","category":"seo","message":"m","id":"a1"}],"unchanged":[],"verdict":"v"}}`
	for i := 0; i < len(edit); i += 2 {
		if strings.Count(result, edit[i]) == 0 {
			t.Fatalf("%q is not in the result", edit[i])
		}
		result = strings.Replace(result, edit[i], edit[i+1], 1)
	}
	return result
}

// identified gives the findings of a scanResult the rule and instance that
// every current result has.
func identified(result string) string {
	return strings.ReplaceAll(strings.ReplaceAll(result, `"category":"seo",`, `"category":"seo","rule":"seo/title",`), `"id":"a1"`, `"id":"a1","instance":"`+seoInstance+`"`)
}

// unbased is an identified result as the helper gives it without a baseline.
func unbased(t *testing.T, result string) string {
	t.Helper()
	before, after, found := strings.Cut(identified(result), `,"delta":{`)
	_, rest, ended := strings.Cut(after, `"verdict":"v"}`)
	if !found || !ended {
		t.Fatalf("no delta in %s", result)
	}
	return before + rest
}

// acceptScan writes baseline.json with a complete scan made with these arguments.
func acceptScan(t *testing.T, args ...string) {
	t.Helper()
	fakeHelper(t, `{"version":1,"text":"","result":`+unbased(t, scanResult(t))+`}`, "")
	if code, _, stderr := runScan(t, append(args, "--json", "baseline.json")...); code != exitPassed {
		t.Fatalf("baseline: exit %d: %s", code, stderr)
	}
}

const (
	seoInstance = "00000000000000a1"
	seoDone     = `{"check":"seo","status":"completed"}`
	linksDone   = `{"check":"links","status":"completed","total":2,"examined":2}`
	pageDone    = `"served":true,"httpStatus":200,"loaded":true,"networkIdle":true`
)

// contradictions are results no scan can produce. None may give a verdict or
// serve as a baseline.
var contradictions = map[string][]string{
	"incomplete check in complete coverage":  {seoDone, `{"check":"seo","status":"incomplete","reason":"the check timed out"}`},
	"complete checks in incomplete coverage": {`"complete":true`, `"complete":false`},
	"no completeness":                        {`"complete":true,`, ``},
	"duplicate check":                        {linksDone, linksDone + `,` + linksDone},
	"duplicate check with another state":     {linksDone, linksDone + `,{"check":"links","status":"incomplete"}`},
	"check missing from coverage":            {`,` + linksDone, ``},
	"no covered checks":                      {seoDone + `,` + linksDone, ``},
	"no checks at all":                       {seoDone + `,` + linksDone, ``, `"checks":["seo","links"]`, `"checks":[]`},
	"unrequested check":                      {linksDone, linksDone + `,{"check":"cookies","status":"completed"}`},
	"requested check twice":                  {`["seo","links"]`, `["seo","links","seo"]`},
	"unknown status":                         {`"seo","status":"completed"`, `"seo","status":"ok"`},
	"no status":                              {`"seo","status":"completed"`, `"seo"`},
	"seo excluded":                           {`"seo","status":"completed"`, `"seo","status":"not_run"`},
	"completed with a failure reason":        {`"seo","status":"completed"`, `"seo","status":"completed","reason":"the check timed out"`},
	"served with HTTP 503":                   {`"httpStatus":200`, `"httpStatus":503`},
	"served without a status":                {`"httpStatus":200,`, ``},
	"impossible status":                      {`"httpStatus":200`, `"httpStatus":0`},
	"completed checks of an unserved page":   {pageDone, `"served":false,"httpStatus":503,"loaded":true,"networkIdle":true`},
	"unserved with HTTP 200":                 {`"served":true`, `"served":false`},
	"seo of a page that never loaded":        {`"loaded":true,"networkIdle":true`, `"loaded":false,"networkIdle":false`},
	"idle but not loaded":                    {`"loaded":true`, `"loaded":false`},
	"no load state":                          {`"loaded":true,`, ``},
	"empty page":                             {pageDone, ``},
	"links without counts":                   {`,"total":2,"examined":2`, ``},
	"more links than exist":                  {`"examined":2`, `"examined":3`},
	"counts on another check":                {seoDone, `{"check":"seo","status":"completed","total":1,"examined":1}`},
	"finding count":                          {`"findingCount":1`, `"findingCount":0`},
	"no finding count":                       {`"findingCount":1,`, ``},
	"null finding count":                     {`"findingCount":1`, `"findingCount":null`},
	"finding of a check that did not run":    {`"message":"m","id":"a1"}],"delta"`, `"message":"m","id":"a1"}],"delta"`, `"category":"seo"`, `"category":"cookies"`},
	"unknown severity":                       {`"severity":"low"`, `"severity":"blocker"`},
	"finding without an id":                  {`,"id":"a1"`, ``},
	"finding without a message":              {`"message":"m",`, ``},
	"repeated field":                         {`"findingCount":1`, `"findingCount":1,"findingCount":1`},
	"repeated findings":                      {`"delta"`, `"findings":[],"delta"`},
	"repeated nested field":                  {`"loaded":true`, `"loaded":false,"loaded":true`},
	"field in another case":                  {`"complete":true`, `"complete":false,"Complete":true`},
	"delta hides the new finding":            {`"new":[{"severity":"low","category":"seo","message":"m","id":"a1"}]`, `"new":[]`},
	"delta about another finding":            {`"message":"m","id":"a1"}],"unchanged"`, `"message":"m","id":"b2"}],"unchanged"`},
	"delta without new":                      {`"new":[{"severity":"low","category":"seo","message":"m","id":"a1"}],`, ``},
	"delta changes severity":                 {`"new":[{"severity":"low"`, `"new":[{"severity":"high"`},
	"fixed and still present":                {`"fixed":[]`, `"fixed":[{"severity":"low","category":"seo","message":"m","id":"a1"}]`},
	"fixed unexamined link":                  {`"examined":2`, `"examined":1`, `"fixed":[]`, `"fixed":[{"severity":"low","category":"links","message":"m","id":"link"}]`},
	"duplicate finding id":                   {`"findingCount":1`, `"findingCount":2`, `"findings":[`, `"findings":[{"severity":"high","category":"seo","message":"extra","id":"a1"},`},
	"finding both new and unchanged":         {`"unchanged":[]`, `"unchanged":[{"severity":"low","category":"seo","message":"m","id":"a1"}]`},
}

func TestDecideScanRefusesContradictoryEvidence(t *testing.T) {
	decide := func(policy scanPolicy, linksExcluded bool, raw string) scanDecision {
		return decideScan(policy, []string{"seo", "links"}, linksExcluded, json.RawMessage(raw))
	}
	if d := decide(scanPolicy{FailOn: "high"}, false, scanResult(t)); d.Verdict != scanPass || !d.complete {
		t.Fatalf("consistent result: %+v", d)
	}
	// Neither a satisfied nor a violated policy can be judged on such a result.
	for name, edit := range contradictions {
		for _, policy := range []scanPolicy{{}, {FailOn: "high"}, {FailOn: "info", FailOnNew: true}} {
			if d := decide(policy, false, scanResult(t, edit...)); d.Verdict != scanIncomplete || d.exitCode() != exitIncomplete || d.usable || d.complete {
				t.Errorf("%s, %+v: %+v", name, policy, d)
			}
		}
	}
	for name, raw := range map[string]string{
		"empty": ``, "null": `null`, "array": `[]`, "two documents": scanResult(t) + scanResult(t),
		"own verdict":                      scanResult(t, `{"url"`, `{"verdict":"PASS","url"`),
		"own policy":                       scanResult(t, `{"url"`, `{"policy":{},"url"`),
		"own reasons":                      scanResult(t, `{"url"`, `{"verdictReasons":[],"url"`),
		"verdict in a case":                scanResult(t, `{"url"`, `{"Verdict":"PASS","url"`),
		"links not excluded by the caller": scanResult(t, linksDone, `{"check":"links","status":"not_run","reason":"max_links is 0"}`),
		"no comparison":                    scanResult(t, `"delta":`, `"other":`),
		"other checks than requested":      scanResult(t, `["seo","links"]`, `["seo"]`, `,`+linksDone, ``),
	} {
		if d := decide(scanPolicy{FailOnNew: true}, false, raw); d.Verdict != scanIncomplete || d.usable {
			t.Errorf("%s: %+v", name, d)
		}
	}
	excluded := scanResult(t, linksDone, `{"check":"links","status":"not_run","reason":"max_links is 0"}`)
	if d := decide(scanPolicy{FailOn: "high"}, true, excluded); d.Verdict != scanPass {
		t.Errorf("excluded links: %+v", d)
	}
}

// The response headers are final before the page loads, so that check alone
// can complete on a page that never does.
func TestHeadersCanCompleteOnAPageThatNeverLoads(t *testing.T) {
	result := scanResult(t, `["seo","links"]`, `["security_headers"]`, seoDone+`,`+linksDone, `{"check":"security_headers","status":"completed"}`,
		`"loaded":true,"networkIdle":true`, `"loaded":false,"networkIdle":false`,
		`"category":"seo"`, `"category":"security_headers"`, `"category":"seo"`, `"category":"security_headers"`)
	if d := decideScan(scanPolicy{FailOn: "high"}, []string{"security_headers"}, false, json.RawMessage(result)); d.Verdict != scanPass {
		t.Fatalf("%+v", d)
	}
	if err := checkBaseline([]byte(result)); err != nil {
		t.Fatal(err)
	}
}

func TestContradictoryBaselinesAreRefused(t *testing.T) {
	if err := checkBaseline([]byte(scanResult(t))); err != nil {
		t.Fatal(err)
	}
	for name, edit := range contradictions {
		if checkBaseline([]byte(scanResult(t, edit...))) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for name, raw := range map[string]string{
		"honestly incomplete":   scanResult(t, `"complete":true`, `"complete":false`, seoDone, `{"check":"seo","status":"incomplete","reason":"the check timed out"}`),
		"null coverage":         `{"findings":[],"coverage":null}`,
		"verdict, no coverage":  `{"verdict":"PASS","findings":[]}`,
		"unknown verdict":       scanResult(t, `{"url"`, `{"verdict":"OK","url"`),
		"null verdict":          scanResult(t, `{"url"`, `{"verdict":null,"url"`),
		"null version":          `{"version":null,"findings":[]}`,
		"null count":            `{"findingCount":null,"findings":[]}`,
		"repeated findings":     `{"findings":[{"severity":"low","category":"seo","message":"m"}],"findings":[]}`,
		"findings in two cases": `{"findings":[{"severity":"low","category":"seo","message":"m"}],"Findings":[]}`,
		"empty id":              `{"findings":[{"severity":"low","category":"seo","message":"m","id":""}]}`,
		"numeric id":            `{"findings":[{"severity":"low","category":"seo","message":"m","id":1}]}`,
	} {
		if checkBaseline([]byte(raw)) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for name, raw := range map[string]string{
		"findings only":      `{"findings":[{"severity":"low","category":"seo","message":"m"}]}`,
		"qmax-mcp scan":      `{"url":"https://example.com/","score":96,"checks":["seo"],"findingCount":1,"findings":[{"severity":"low","category":"seo","message":"m","id":"0123456789ab"}]}`,
		"MCP scan_url":       `{"version":1,"url":"https://example.com/","score":100,"checks":["seo"],"findingCount":0,"findings":[]}`,
		"FAIL, but complete": scanResult(t, `{"url"`, `{"verdict":"FAIL","verdictReasons":["x"],"policy":{"failOnNew":false},"url"`),
	} {
		if err := checkBaseline([]byte(raw)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A result saved by 9l 0.12.1 or qmax-mcp has the fields of today's result
// except coverage, the verdict, the comparison context and rule identities. Its
// findings are still compared by id for the same URL, but nothing says how the
// page was looked at, so no comparison with it passes.
func TestScanComparesWithAResultFromBeforeCoverage(t *testing.T) {
	root := browserProject(t)
	server := scanPolicyServer(t)
	t.Chdir(root)
	args := []string{server + "/broken", "--allow-private-network", "--checks", "console,seo,security_headers", "--format", "json"}
	code, stdout, stderr := runScan(t, args...)
	var result map[string]any
	if err := json.Unmarshal([]byte(stdout), &result); err != nil || code != exitPassed {
		t.Fatalf("exit %d, %v: %s", code, err, stderr)
	}
	for _, field := range []string{"coverage", "verdict", "policy", "scoring", "comparison"} {
		if result[field] == nil {
			t.Fatalf("no %s", field)
		}
		delete(result, field)
	}
	findings := result["findings"].([]any)
	for _, finding := range findings {
		delete(finding.(map[string]any), "rule")
		delete(finding.(map[string]any), "instance")
	}
	// The console error is the first finding; without it, it is a regression.
	for name, tc := range map[string]struct {
		findings []any
		url      any
		code     int
		reason   string
		compared bool
	}{
		"same findings": {findings, result["url"], exitIncomplete, "an earlier version saved it", true},
		"regression":    {findings[1:], result["url"], exitFailed, "1 new finding(s) since baseline", true},
		"another page":  {findings, server + "/clean", exitIncomplete, "an earlier version saved it", false},
		"no page":       {findings, nil, exitIncomplete, "an earlier version saved it", false},
	} {
		result["url"], result["findings"], result["findingCount"] = tc.url, tc.findings, len(tc.findings)
		legacy, _ := json.Marshal(result)
		if err := os.WriteFile("legacy.json", legacy, 0o600); err != nil {
			t.Fatal(err)
		}
		code, stdout, stderr := runScan(t, append(args, "--baseline", "legacy.json", "--fail-on-new")...)
		if code != tc.code || !strings.Contains(stderr, tc.reason) || strings.Contains(stdout, `"delta"`) != tc.compared {
			t.Errorf("%s: exit %d: %s", name, code, stderr)
		}
	}
}

func TestAnIncompleteScanNeverReplacesItsBaseline(t *testing.T) {
	root := browserProject(t)
	server := scanPolicyServer(t)
	t.Chdir(root)
	accept := func() []byte {
		if code, _, stderr := runScan(t, append(asOrders(server), server+"/clean", "--allow-private-network", "--checks", "accessibility,console", "--format", "json", "--out", "accepted.json")...); code != exitPassed {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		data, err := os.ReadFile("accepted.json")
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	accepted := accept()
	if err := os.Symlink("accepted.json", "alias.json"); err != nil {
		t.Skip("symlinks unavailable")
	}
	for _, out := range []string{"accepted.json", "./accepted.json", "alias.json"} {
		code, _, stderr := runScan(t, append(asOrders(server), server+"/partial-broken", "--allow-private-network", "--checks", "accessibility,console", "--fail-on", "high", "--baseline", "accepted.json", "--format", "json", "--out", out)...)
		if after, _ := os.ReadFile("accepted.json"); code != exitFailed || !bytes.Equal(after, accepted) || !strings.Contains(stderr, "does not replace") || !strings.Contains(stderr, "FAIL") {
			t.Fatalf("%s: exit %d, changed %v: %s", out, code, !bytes.Equal(after, accepted), stderr)
		}
	}
	// A complete scan still updates it, whatever its verdict, and another
	// file still receives the incomplete report.
	if code, _, _ := runScan(t, append(asOrders(server), server+"/broken", "--allow-private-network", "--checks", "accessibility,console", "--fail-on", "high", "--baseline", "accepted.json", "--format", "json", "--out", "accepted.json")...); code != exitFailed {
		t.Fatalf("exit %d", code)
	}
	if after, _ := os.ReadFile("accepted.json"); bytes.Equal(after, accepted) {
		t.Fatal("a complete scan did not replace its output")
	}
	accept()
	if code, _, _ := runScan(t, append(asOrders(server), server+"/partial-broken", "--allow-private-network", "--checks", "accessibility,console", "--fail-on", "high", "--baseline", "accepted.json", "--format", "json", "--out", "report.json")...); code != exitFailed {
		t.Fatalf("exit %d", code)
	}
	if report, _ := os.ReadFile("report.json"); !strings.Contains(string(report), `"verdict": "FAIL"`) || !strings.Contains(string(report), `"complete": false`) {
		t.Fatalf("report %s", report)
	}
}

// fakeHelper answers every browser check with response instead of running node.
func fakeHelper(t *testing.T, response, stderr string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake node is a shell script")
	}
	dir := t.TempDir()
	for name, body := range map[string]string{"response": response, "stderr": stderr} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	script := "#!/bin/sh\n/bin/cat >/dev/null\n/bin/cat '" + dir + "/stderr' >&2\n/bin/cat '" + dir + "/response'\n"
	if err := os.WriteFile(filepath.Join(dir, "node"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// Whatever the helper returns, the report and the process agree on the
// verdict, repeat none of the payload and leave the baseline alone.
func TestScanReportsDoNotRepeatHelperPayloads(t *testing.T) {
	const canary = "canary--><script>"
	quoted, _ := json.Marshal(canary)
	answer := func(result string) string {
		return `{"version":1,"text":"# QA Scan\n\nreport\n","result":` + identified(result) + `}`
	}
	unfinished := scanResult(t, `"complete":true`, `"complete":false`, seoDone, `{"check":"seo","status":"incomplete","reason":`+string(quoted)+`}`)
	for name, tc := range map[string]struct {
		response, stderr, reason string
		code                     int
	}{
		"own verdict":         {answer(scanResult(t, `"verdict":"v"}}`, `"verdict":"v"},"verdict":"PASS","verdictReasons":[`+string(quoted)+`]}`)), "", errScanEvidence.Error(), exitIncomplete},
		"contradiction":       {answer(scanResult(t, `"message":"m"`, `"message":`+string(quoted), `"complete":true`, `"complete":false`)), "", errScanEvidence.Error(), exitIncomplete},
		"unknown reason":      {answer(unfinished), "", "seo: did not complete", exitIncomplete},
		"helper error":        {`{"version":1,"error":` + string(quoted) + `}`, "", "the browser check failed", exitIncomplete},
		"error after a match": {`{"version":1,"error":"Target could not be reached. ` + strings.ReplaceAll(canary, `"`, ``) + `"}`, "", "the target could not be reached", exitIncomplete},
		"helper crash":        {``, canary, "the browser check failed", exitIncomplete},
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			fakeHelper(t, tc.response, tc.stderr)
			accepted := []byte(scanResult(t))
			if err := os.WriteFile("accepted.json", accepted, 0o600); err != nil {
				t.Fatal(err)
			}
			args := []string{"https://example.com/", "--checks", "seo,links", "--fail-on", "high", "--baseline", "accepted.json"}
			for _, format := range []string{"markdown", "issue"} {
				code, stdout, _ := runScan(t, append(args, "--format", format)...)
				if code != tc.code || strings.Contains(stdout, "canary") || !strings.Contains(stdout, "INCOMPLETE") || !strings.Contains(stdout, tc.reason) {
					t.Fatalf("%s: exit %d: %s", format, code, stdout)
				}
			}
			code, stdout, stderr := runScan(t, append(args, "--format", "json")...)
			fields, err := unambiguousJSON([]byte(stdout))
			if err != nil || code != tc.code || string(fields["verdict"]) != `"INCOMPLETE"` || strings.Contains(string(fields["verdictReasons"]), "canary") || !strings.Contains(string(fields["verdictReasons"]), tc.reason) {
				t.Fatalf("exit %d, %v: %s %s", code, err, stdout, stderr)
			}
			code, _, stderr = runScan(t, append(args, "--format", "json", "--out", "accepted.json")...)
			if after, _ := os.ReadFile("accepted.json"); code != tc.code || !bytes.Equal(after, accepted) || !strings.Contains(stderr, "does not replace") {
				t.Fatalf("exit %d, baseline %s: %s", code, after, stderr)
			}
		})
	}
}

// The reasons the helper can give are the ones the report repeats.
func TestCoverageReasonsMatchTheHelper(t *testing.T) {
	for _, reason := range []string{
		"the check timed out", "the page closed or crashed during the check", "the page navigated away during the check", "the check stopped with an error",
		"the check never started", "the page load returned no response", "the page load returned no response headers", "the target answered HTTP 503",
		"the page did not finish loading in 30 seconds", "additional failed requests were summarized",
		"the browser reported no value for Largest Contentful Paint, First Contentful Paint",
	} {
		if safeCoverageReason(reason) != reason {
			t.Errorf("%q is not repeated", reason)
		}
		if got := safeCoverageReason(reason + " token"); got != "did not complete" {
			t.Errorf("%q", got)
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
