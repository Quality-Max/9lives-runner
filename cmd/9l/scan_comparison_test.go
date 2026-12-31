package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

// contextOf returns what a scan with these arguments records.
func contextOf(t *testing.T, a scanArguments) *scanComparison {
	t.Helper()
	root, err := workingRoot()
	if err != nil {
		t.Fatal(err)
	}
	_, comparison, err := a.request(root)
	if err != nil {
		t.Fatalf("%+v: %v", a, err)
	}
	return comparison
}

func previewScan(target string, declared map[string]string) scanArguments {
	return scanArguments{pageArguments: pageArguments{URL: target}, Environment: declared}
}

func compareScans(t *testing.T, before, after scanArguments) *baselineComparison {
	t.Helper()
	checks := func(a scanArguments) []string {
		if len(a.Checks) > 0 {
			return a.Checks
		}
		return []string{"seo", "links", "weight", "security_headers"}
	}
	before.Checks, after.Checks = checks(before), checks(after)
	coverage := &scanCoverage{}
	for _, check := range before.Checks {
		coverage.Checks = append(coverage.Checks, checkCoverage{Check: check, Status: "completed"})
	}
	// Through JSON, as a saved baseline is.
	encoded, err := json.Marshal(baselineScan{Coverage: coverage, Comparison: contextOf(t, before), Findings: json.RawMessage(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	var baseline baselineScan
	if err := json.Unmarshal(encoded, &baseline); err != nil {
		t.Fatal(err)
	}
	if !validContext(baseline.Comparison.Context) {
		t.Fatalf("recorded context is refused: %s", encoded)
	}
	current := contextOf(t, after)
	current.against(baseline, after.Checks)
	return current.Baseline
}

func TestScansCompareOnlyInTheSameContext(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("state.json", []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	shop := func(base string) map[string]string { return map[string]string{"shop": base} }
	base := previewScan("https://pr-1.example.test/orders", shop("https://pr-1.example.test"))
	with := func(edit func(*scanArguments)) scanArguments {
		changed := base
		edit(&changed)
		return changed
	}
	session := func(label string) scanArguments {
		yes := true
		return with(func(a *scanArguments) {
			a.StorageStatePath, a.AcknowledgePrivateContent, a.AuthContext = "state.json", &yes, label
		})
	}
	budget := 900
	for _, tc := range []struct {
		name          string
		before, after scanArguments
		reason        string // empty when the scans can be compared
	}{
		{"same scan", base, base, ""},
		{"same application on another preview", base, previewScan("https://PR-2.example.test:443/orders", shop("https://pr-2.example.test/")), ""},
		{"application below a path", base, previewScan("https://previews.example.test/pr-2/orders", shop("https://previews.example.test/pr-2")), ""},
		{"declared route", base, with(func(a *scanArguments) { a.URL, a.Route = "https://pr-1.example.test/?view=orders", "/orders" }), ""},
		{"undeclared page", previewScan("https://example.test/orders", nil), previewScan("https://example.test/orders", nil), ""},
		{"two hosts, nothing declared", previewScan("https://pr-1.example.test/orders", nil), previewScan("https://pr-2.example.test/orders", nil), "another page"},
		{"path in another case", previewScan("https://example.test/Orders", nil), previewScan("https://example.test/orders", nil), "another page"},
		{"route in another case", base, with(func(a *scanArguments) { a.URL = "https://pr-1.example.test/Orders" }), "another route"},
		{"another route", base, with(func(a *scanArguments) { a.URL = "https://pr-1.example.test/cart" }), "another route"},
		{"another application at the same address", base, previewScan(base.URL, map[string]string{"admin": "https://pr-1.example.test"}), "another application"},
		{"only one declared", base, previewScan(base.URL, nil), "only one of the two scans maps"},
		{"another service declared", base, previewScan(base.URL, map[string]string{"shop": "https://pr-1.example.test", "api": "https://api.example.test"}), "different names"},
		{"query", with(func(a *scanArguments) { a.URL += "?order=1" }), with(func(a *scanArguments) { a.URL += "?order=2" }), "has a query"},
		{"hash route", with(func(a *scanArguments) { a.URL += "#/a" }), base, "has a fragment"},
		{"viewport", base, with(func(a *scanArguments) { a.Viewport = &browserViewport{390, 844} }), "the viewport was 1366x900 and is 390x844"},
		{"weight budget", base, with(func(a *scanArguments) { a.WeightBudget = &weightBudget{RequestCount: &budget} }), "weight budgets differ"},
		{"weight budget of a check nobody ran", with(func(a *scanArguments) { a.Checks = []string{"seo"} }), with(func(a *scanArguments) {
			a.Checks, a.WeightBudget = []string{"seo"}, &weightBudget{RequestCount: &budget}
		}), ""},
		{"http and https", previewScan("http://localhost:3000/orders", shop("http://localhost:3000")), base, "one scan used http and the other https"},
		{"http and https without transport checks", with(func(a *scanArguments) { a.Checks = []string{"seo"} }), scanArguments{pageArguments: pageArguments{URL: "http://localhost:3000/orders"}, Environment: shop("http://localhost:3000"), Checks: []string{"seo"}}, ""},
		{"same session label", session("member"), session("member"), ""},
		{"another session label", session("member"), session("admin"), "different authentication contexts"},
		{"unlabelled session", session(""), session(""), "no authentication context label"},
		{"session and anonymous", session("member"), base, "only one of the two scans used a session"},
		{"check only in the baseline", base, with(func(a *scanArguments) { a.Checks = []string{"seo"} }), "links: in the baseline, not run now"},
		{"check only now", with(func(a *scanArguments) { a.Checks = []string{"seo"} }), with(func(a *scanArguments) { a.Checks = []string{"seo", "console"} }), "console: not run in the baseline"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := compareScans(t, tc.before, tc.after)
			reasons := strings.Join(got.Reasons, "; ")
			if (got.Status == scanresult.Compared) != (tc.reason == "") || (len(got.Reasons) == 0) != (tc.reason == "") || !strings.Contains(reasons, tc.reason) {
				t.Fatalf("%+v", got)
			}
			// Only a difference in the checks leaves something to compare.
			if want := tc.reason == "" || strings.Contains(tc.name, "check only"); (got.MatchedBy == scanresult.ByInstance) != want {
				t.Fatalf("matched by %s", got.MatchedBy)
			}
		})
	}
}

func TestBaselinesOfAnotherComparisonVersionAreIncomplete(t *testing.T) {
	page := previewScan("https://example.test/", nil)
	page.Checks = []string{"seo"}
	recorded, _ := json.Marshal(contextOf(t, page))
	for name, edit := range map[string][2]string{
		"newer context":                {`"version":1`, `"version":2`},
		"newer context, other shape":   {`"version":1,`, `"version":2,"viewport":"wide",`},
		"another version of the rules": {`"rules":2`, `"rules":1`},
	} {
		context := strings.Replace(string(recorded), edit[0], edit[1], 1)
		if name == "newer context, other shape" {
			context = strings.Replace(context, `,"viewport":{"width":1366,"height":900}`, ``, 1)
		}
		raw := scanResult(t, `{"url"`, `{"comparison":`+context+`,"url"`, `"message":"m","id":"a1"}],"delta"`, `"message":"m","id":"a1","rule":"seo/title","instance":"00000000000000a1"}],"delta"`,
			`"message":"m","id":"a1"}],"unchanged"`, `"message":"m","id":"a1","rule":"seo/title","instance":"00000000000000a1"}],"unchanged"`)
		if err := checkBaseline([]byte(raw)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		scan := page
		scan.Baseline = json.RawMessage(raw)
		request, comparison, err := scan.request(t.TempDir())
		if err != nil || comparison.Baseline.Status != "incomplete" || comparison.Baseline.MatchedBy != scanresult.NotMatched || !strings.Contains(comparison.Baseline.Reasons[0], "comparison version") {
			t.Fatalf("%s: %v %+v", name, err, comparison)
		}
		if _, passed := request.Args.(map[string]any)["baseline"]; passed {
			t.Fatalf("%s: the helper was given the baseline", name)
		}
	}
}

func TestComparisonDoesNotPersistPrivatePathValues(t *testing.T) {
	const origin = "https://preview.example.test"
	for _, path := range []string{"/cart;token=canary", "/cart%3Btoken=canary", "/array/canary/config.js", "/prefix/array/canary/config"} {
		for _, declared := range []map[string]string{nil, {"shop": origin}} {
			scan := previewScan(origin+path, declared)
			ctx := contextOf(t, scan).Context
			record, err := json.Marshal(ctx)
			if err != nil || strings.Contains(string(record)+displayURL(scan.URL), "canary") || !slices.Contains(ctx.Unnamed, "path parameter") {
				t.Fatal("a private path was recorded or treated as a named page")
			}
			if result := compareScans(t, scan, scan); result.MatchedBy != scanresult.NotMatched {
				t.Fatal("a removed path value identified a page")
			}
			if declared != nil {
				scan.Route = "/cart"
				if result := compareScans(t, scan, scan); result.Status != scanresult.Compared {
					t.Fatal("a safe declared route could not identify the page")
				}
				scan.Route = path
				if _, _, err := scan.request(t.TempDir()); err == nil {
					t.Fatal("private path accepted as a route label")
				}
			}
		}
	}
}

// A context that no scan writes makes the baseline unusable.
func TestImpossibleComparisonContextsAreRefused(t *testing.T) {
	declared, _ := json.Marshal(contextOf(t, previewScan("https://pr-1.example.test/orders", map[string]string{"shop": "https://pr-1.example.test"})))
	instance := `"message":"m","id":"a1","rule":"seo/title","instance":"00000000000000a1"}],`
	result := func(context string) string {
		return scanResult(t, `{"url"`, `{"comparison":`+context+`,"url"`, `"message":"m","id":"a1"}],"delta"`, instance+`"delta"`, `"message":"m","id":"a1"}],"unchanged"`, instance+`"unchanged"`)
	}
	valid := result(string(declared))
	if err := checkBaseline([]byte(valid)); err != nil {
		t.Fatal(err)
	}
	for _, parts := range []string{`["unknown"]`, `["query","query"]`, `["fragment","-->"]`} {
		altered := strings.Replace(string(declared), `"project":"shop"`, `"unnamed":`+parts+`,"project":"shop"`, 1)
		for _, data := range []string{result(altered), `{"findings":[],"comparison":` + altered + `}`} {
			if checkBaseline([]byte(data)) == nil {
				t.Error("untrusted context tags reached a baseline comparison")
			}
		}
	}
	for name, edit := range map[string][2]string{
		"no version":                  {`"version":1,`, ``},
		"no rules":                    {`"rules":2,`, ``},
		"version 0":                   {`"version":1`, `"version":0`},
		"no page":                     {`"project":"shop","route":"/orders",`, ``},
		"project without route":       {`"route":"/orders",`, ``},
		"unmapped project":            {`"mapped":["shop"]`, `"mapped":["api"]`},
		"page and project":            {`"route":"/orders",`, `"route":"/orders","page":"https://example.test/",`},
		"route with a query":          {`"route":"/orders"`, `"route":"/orders?a=b"`},
		"unknown scheme":              {`"scheme":"https"`, `"scheme":"ftp"`},
		"unknown session state":       {`"state":"anonymous"`, `"state":"maybe"`},
		"anonymous with label":        {`"state":"anonymous"`, `"state":"anonymous","label":"x"`},
		"no viewport":                 {`"viewport":{"width":1366,"height":900}`, `"viewport":{}`},
		"repeated route":              {`"route":"/orders"`, `"route":"/cart","route":"/orders"`},
		"route in another case":       {`"route":"/orders"`, `"route":"/orders","Route":"/cart"`},
		"finding without rule":        {`"rule":"seo/title",`, ``},
		"finding without an instance": {`,"instance":"00000000000000a1"`, ``},
	} {
		if !strings.Contains(valid, edit[0]) {
			t.Fatalf("%s: %q is not in %s", name, edit[0], valid)
		}
		if checkBaseline([]byte(strings.Replace(valid, edit[0], edit[1], 1))) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestComparisonArgumentsAreRefusedBeforeABrowserStarts(t *testing.T) {
	t.Chdir(t.TempDir())
	page := "https://pr-1.example.test/orders"
	for _, tc := range []struct{ args, want string }{
		{"--map shop", "takes NAME=URL"},
		{"--map shop=https://a.test --map shop=https://b.test", "takes NAME=URL, each name once"},
		{"--map Shop=https://pr-1.example.test", "lowercase"},
		{"--map shop=/orders", "absolute http or https"},
		{"--map shop=https://user:canary@pr-1.example.test/", "without credentials"},
		{"--map shop=https://pr-1.example.test/?token=canary", "without credentials, query"},
		{"--map shop=https://pr-1.example.test/#canary", "fragment"},
		{"--map shop=https://pr-1.example.test/a/../", "dot segments"},
		{"--map shop=https://pr-1.example.test/%2E%2e/", "dot segments"},
		{"--map shop=https://pr-1.example.test --map web=https://PR-1.example.test:443/", "same address"},
		{"--map shop=https://pr-2.example.test", "not inside any mapped address"},
		{"--map shop=http://pr-1.example.test", "not inside any mapped address"},
		{"--map shop=https://pr-1.example.test/ord", "not inside any mapped address"},
		{"--route /orders", "map the address too"},
		{"--map shop=https://pr-1.example.test --route orders", "route must start with /"},
		{"--map shop=https://pr-1.example.test --route /orders?token=canary", "route must start with /"},
		{"--auth-context admin", "omit it for an anonymous scan"},
	} {
		code, stdout, stderr := runScan(t, append([]string{page}, strings.Fields(tc.args)...)...)
		if code != exitUsage || stdout != "" || !strings.Contains(stderr, tc.want) {
			t.Errorf("%s: exit %d, %q %q", tc.args, code, stdout, stderr)
		}
	}
	if err := os.WriteFile("state.json", []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runScan(t, page, "--storage-state", "state.json", "--acknowledge-private-content", "--auth-context", "Bearer canary"); code != exitUsage || !strings.Contains(stderr, "never a credential") || strings.Contains(stderr, "canary") {
		t.Errorf("exit %d: %s", code, stderr)
	}
	// A browser resolves the dots, so the page would be another preview's.
	if code, _, stderr := runScan(t, "https://previews.example.test/pr-1/../pr-2/orders", "--map", "shop=https://previews.example.test/pr-1"); code != exitUsage {
		t.Errorf("exit %d: %s", code, stderr)
	}
}

// previewServer serves one build of an application, whose pages name their own
// address in links, requests and messages.
func previewServer(t *testing.T, pages map[string]string) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, ok := pages[r.URL.Path]
		if r.URL.Path == "/favicon.ico" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(strings.ReplaceAll(page, "{origin}", "http://"+r.Host)))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

type previewDelta struct {
	New, Fixed, Unchanged []scanFinding
	Changed               []scanFindingChange
}

// scanPreviews accepts a scan of before and compares a scan of after with it.
// The working directory is a browserProject.
func scanPreviews(t *testing.T, before, after []string, checks string) (int, *previewDelta, string) {
	t.Helper()
	common := []string{"--allow-private-network", "--checks", checks, "--format", "json"}
	if code, _, stderr := runScan(t, append(append(common, "--out", "accepted.json"), before...)...); code != exitPassed {
		t.Fatalf("baseline: exit %d: %s", code, stderr)
	}
	code, stdout, stderr := runScan(t, append(append(common, "--baseline", "accepted.json", "--fail-on-new"), after...)...)
	var result struct{ Delta *previewDelta }
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("exit %d, %v: %s", code, err, stderr)
	}
	accepted, err := os.ReadFile("accepted.json")
	if err != nil || strings.Contains(string(accepted)+stdout+stderr, "canary") {
		t.Fatalf("%v: a query value was reported", err)
	}
	return code, result.Delta, stderr
}

const previewPage = scanPageHead + `<a href="/Docs?token=canary-{origin}">Docs</a><a href="/docs">docs</a><a href="{origin}/gone">Gone</a>` +
	`<script>console.error('Failed to load {origin}/api/Cart?session=canary-{origin} for the cart'); fetch('{origin}/api/Cart?key=canary-{origin}')</script></body></html>`

func TestPreviewsOfOneApplicationCompareWithoutChurn(t *testing.T) {
	const checks = "seo,links,console,security_headers,accessibility"
	t.Chdir(browserProject(t))
	pages := map[string]string{"/orders": previewPage, "/cart": previewPage}
	first, second := previewServer(t, pages), previewServer(t, pages)
	declared := func(server, name, page string) []string { return []string{server + page, "--map", name + "=" + server} }

	code, delta, stderr := scanPreviews(t, declared(first, "shop", "/orders"), declared(second, "shop", "/orders"), checks)
	if code != exitPassed || delta == nil || len(delta.New)+len(delta.Fixed)+len(delta.Changed) != 0 {
		t.Fatalf("exit %d, %+v: %s", code, delta, stderr)
	}
	rules := map[string]int{}
	for _, finding := range delta.Unchanged {
		rules[finding.Rule]++
	}
	// /Docs and /docs are two broken links, and so is /gone.
	if rules["links/http-error"] != 3 || rules["console/error"] != 1 || rules["console/http-error"] != 1 || rules["security_headers/content-security-policy"] == 0 {
		t.Fatalf("rules %v", rules)
	}

	regressed := previewServer(t, map[string]string{"/orders": strings.Replace(previewPage, "<p>", `<a href="/GONE">x</a><input id="code"><p>`, 1)})
	code, delta, stderr = scanPreviews(t, declared(first, "shop", "/orders"), declared(regressed, "shop", "/orders"), checks)
	if code != exitFailed || delta == nil || len(delta.New) != 2 || len(delta.Fixed) != 0 {
		t.Fatalf("exit %d, %+v: %s", code, delta, stderr)
	}

	for name, after := range map[string][]string{
		"nothing declared":    {second + "/orders"},
		"another application": declared(second, "admin", "/orders"),
		"another route":       declared(second, "shop", "/cart"),
	} {
		code, delta, stderr := scanPreviews(t, declared(first, "shop", "/orders"), after, checks)
		if code != exitIncomplete || delta != nil || !strings.Contains(stderr, "INCOMPLETE: comparison: ") {
			t.Errorf("%s: exit %d, %+v: %s", name, code, delta, stderr)
		}
	}
	t.Run("a change of role cannot fix a finding", func(t *testing.T) {
		write(t, "state.json", emptyState)
		clean := previewServer(t, map[string]string{"/orders": scanPageHead + `</body></html>`})
		session := func(server, label string) []string {
			return append(declared(server, "shop", "/orders"), "--storage-state", "state.json", "--acknowledge-private-content", "--auth-context", label)
		}
		admin := session(first, "admin")
		code, delta, stderr := scanPreviews(t, admin, session(clean, "member"), "console")
		if code != exitIncomplete || delta != nil || !strings.Contains(stderr, "different authentication contexts") {
			t.Fatalf("different labels: exit %d, delta present %t", code, delta != nil)
		}
		code, delta, _ = scanPreviews(t, admin, session(clean, "admin"), "console")
		if code != exitPassed || delta == nil || !slices.ContainsFunc(delta.Fixed, func(f scanFinding) bool { return f.Rule == "console/error" }) {
			t.Fatal("the matching role did not see the repaired console error")
		}
		code, _, stderr = runScan(t, clean+"/orders", "--allow-private-network", "--checks", "seo", "--storage-state", "state.json", "--acknowledge-private-content", "--json", "unlabelled.json")
		doc, _ := readScan(t, "unlabelled.json")
		if code != exitPassed || !strings.Contains(stderr, unlabelledSession) || !slices.Contains(doc.Limitations, unlabelledSession) {
			t.Fatal("a standalone scan must disclose that its session cannot be compared")
		}
	})
	t.Run("private paths are omitted from every report", func(t *testing.T) {
		pages := map[string]string{"/cart;token=canary": scanPageHead, "/array/canary/config.js": scanPageHead}
		base := previewServer(t, pages)
		for path := range pages {
			args := []string{base + path, "--checks", "seo", "--allow-private-network", "--json", "result.json", "--junit", "result.xml", "--sarif", "result.sarif"}
			if strings.Contains(path, "array") {
				args = append(args, "--map", "shop="+base)
			}
			code, stdout, stderr := runScan(t, args...)
			if code != exitPassed || strings.Contains(stdout+stderr, "canary") {
				t.Fatal("private address was repeated or scan failed")
			}
			for _, name := range []string{"result.json", "result.xml", "result.sarif"} {
				data, err := os.ReadFile(name)
				if err != nil || len(data) == 0 || strings.Contains(string(data), "canary") {
					t.Errorf("%s was absent or repeated a private path value", name)
				}
			}
		}
	})
}

func TestCountTextAndSeverityDriftIsReportedAsChanged(t *testing.T) {
	t.Chdir(browserProject(t))
	head := func(scripts int) string {
		return strings.Replace(scanPageHead, "</head>", strings.Repeat(`<script src="data:text/javascript,1"></script>`, scripts)+"</head>", 1) + `</body></html>`
	}
	// More than five blocking scripts exceed the budget; the count is in the text.
	before, after := previewServer(t, map[string]string{"/": head(6)}), previewServer(t, map[string]string{"/": head(9)})
	code, delta, stderr := scanPreviews(t, []string{before + "/", "--map", "shop=" + before}, []string{after + "/", "--map", "shop=" + after}, "weight")
	if code != exitPassed || delta == nil || len(delta.New)+len(delta.Fixed) != 0 {
		t.Fatalf("exit %d, %+v: %s", code, delta, stderr)
	}
	if !slices.ContainsFunc(delta.Changed, func(change scanFindingChange) bool {
		return strings.HasPrefix(change.Message, "9 render-blocking") && strings.HasPrefix(change.PreviousMessage, "6 render-blocking")
	}) {
		t.Fatalf("changed %+v", delta.Changed)
	}

	// A finding that became more severe is not new, and the verdict says so.
	id, severe := `"message":"m","id":"a1"`, scanResult(t,
		`"new":[{"severity":"low","category":"seo","message":"m","id":"a1"}],"unchanged":[]`,
		`"new":[],"unchanged":[{"severity":"low","category":"seo","message":"m","id":"a1"}],"changed":[{"id":"a1","severity":"low","message":"m","previousSeverity":"info","previousMessage":"m"}]`)
	d := decideScan(scanPolicy{FailOnNew: true}, []string{"seo", "links"}, false, json.RawMessage(severe))
	if d.Verdict != scanPass || !strings.Contains(d.summary(), "1 unchanged finding(s) more severe than in the baseline") {
		t.Fatalf("%+v: %s", d, d.summary())
	}
	for name, edit := range map[string][2]string{
		"change of nothing":         {`"previousSeverity":"info"`, `"previousSeverity":"low"`},
		"change of another finding": {`"changed":[{"id":"a1"`, `"changed":[{"id":"b2"`},
		"change to another state":   {`"changed":[{"id":"a1","severity":"low"`, `"changed":[{"id":"a1","severity":"high"`},
	} {
		if d := decideScan(scanPolicy{}, []string{"seo", "links"}, false, json.RawMessage(strings.Replace(severe, edit[0], edit[1], 1))); d.usable {
			t.Errorf("%s: %+v (%s)", name, d, id)
		}
	}
}

// Each documented way to compare previews is in the document and works.
func TestScanPreviewDiscoveryCases(t *testing.T) {
	repository, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(repository, "testdata", "discovery", "scan-previews.json"))
	if err != nil {
		t.Fatal(err)
	}
	var suite struct {
		Cases []struct {
			Intent, Document, Baseline, Command, Verdict string
			Exit                                         int
		}
	}
	if err := json.Unmarshal(data, &suite); err != nil || len(suite.Cases) == 0 {
		t.Fatalf("cases: %v", err)
	}
	pages := map[string]string{"/orders": scanPageHead + `</body></html>`, "/": scanPageHead + `</body></html>`}
	hosts := strings.NewReplacer("https://pr-1.example.test", previewServer(t, pages), "https://pr-2.example.test", previewServer(t, pages))
	t.Chdir(browserProject(t))
	for _, tc := range suite.Cases {
		document, err := os.ReadFile(filepath.Join(repository, filepath.FromSlash(tc.Document)))
		if err != nil {
			t.Fatal(err)
		}
		run := func(command string) (int, string, string) {
			if !strings.Contains(string(document), command+"\n") {
				t.Errorf("%s: %s does not show %q", tc.Intent, tc.Document, command)
			}
			return runScan(t, append(strings.Fields(strings.ReplaceAll(hosts.Replace(command), "'", ""))[2:], "--allow-private-network")...)
		}
		if code, _, stderr := run(tc.Baseline); code != exitPassed {
			t.Fatalf("%s: baseline exit %d: %s", tc.Intent, code, stderr)
		}
		if code, stdout, stderr := run(tc.Command); code != tc.Exit || !strings.Contains(stdout, "**Result: "+tc.Verdict+"**") {
			t.Errorf("%s: exit %d: %s", tc.Intent, code, stderr)
		}
	}
}

func TestScanURLToolComparesPreviews(t *testing.T) {
	pages := map[string]string{"/orders": scanPageHead + `</body></html>`}
	first, second := previewServer(t, pages), previewServer(t, pages)
	root := browserProject(t)
	t.Chdir(root)
	h := startMCP(t, root)
	arguments := func(server string, baseline any) map[string]any {
		args := map[string]any{"url": server + "/orders", "allow_private_network": true, "checks": []string{"seo", "security_headers"}, "environment": map[string]string{"shop": server}}
		if baseline != nil {
			args["baseline"] = baseline
		}
		return args
	}
	accepted, isError := h.toolCall(t, 1, "scan_url", arguments(first, nil))
	if isError {
		t.Fatalf("%v", accepted)
	}
	compared, isError := h.toolCall(t, 2, "scan_url", arguments(second, accepted))
	if delta, _ := compared["delta"].(map[string]any); isError || delta == nil || len(delta["new"].([]any)) != 0 || len(delta["unchanged"].([]any)) == 0 {
		t.Fatalf("%v", compared)
	}
	other := arguments(second, accepted)
	other["environment"] = map[string]string{"admin": second}
	refused, isError := h.toolCall(t, 3, "scan_url", other)
	encoded, _ := json.Marshal(refused["comparison"])
	if isError || refused["delta"] != nil || !strings.Contains(string(encoded), "another application") {
		t.Fatalf("%v", refused)
	}
	t.Run("a change of role cannot fix a finding", func(t *testing.T) {
		write(t, "state.json", emptyState)
		session := func(host, label string, baseline any) map[string]any {
			args := arguments(host, baseline)
			args["checks"] = []string{"console"}
			args["storage_state_path"], args["acknowledge_private_content"], args["auth_context"] = "state.json", true, label
			return args
		}
		broken := previewServer(t, map[string]string{"/orders": scanPageHead + `<script>console.error("cart")</script></body></html>`})
		admin, failed := h.toolCall(t, 4, "scan_url", session(broken, "admin", nil))
		if findings, _ := admin["findings"].([]any); failed || len(findings) != 1 {
			t.Fatal("expected a single console finding in the admin baseline")
		}
		member, failed := h.toolCall(t, 5, "scan_url", session(second, "member", admin))
		encoded, _ := json.Marshal(member["comparison"])
		if failed || member["delta"] != nil || !strings.Contains(string(encoded), "different authentication contexts") {
			t.Fatal("a different role must leave the baseline uncompared")
		}
		repaired, failed := h.toolCall(t, 6, "scan_url", session(second, "admin", admin))
		delta, _ := repaired["delta"].(map[string]any)
		if fixed, _ := delta["fixed"].([]any); failed || len(fixed) != 1 {
			t.Fatal("the matching role did not see the repair")
		}
	})
}
