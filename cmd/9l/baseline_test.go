package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/acceptedbaseline"
	"github.com/Quality-Max/9lives-runner/internal/report/sarif"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

func TestBaselineReadStaysInsideRootAtOpen(t *testing.T) {
	t.Chdir(t.TempDir())
	root, err := workingRoot()
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	dir := filepath.Join(root, "reports")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "scan.json"), "inside")
	write(t, filepath.Join(outside, "scan.json"), "outside")
	relative, err := workspaceFile(root, "reports/scan.json", "baseline")
	if err != nil {
		t.Fatal(err)
	}
	if data, err := readBaselineFile(root, relative); err != nil || string(data) != "inside" {
		t.Fatal("could not read the selected project file")
	}
	// The directory can be replaced after workspaceFile resolves it.
	if err := os.Rename(dir, dir+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, dir); err != nil {
		t.Skip("cannot create a directory link on this host")
	}
	if data, err := readBaselineFile(root, relative); err == nil || len(data) != 0 {
		t.Fatal("baseline read followed a replaced directory out of the project")
	}
}

func runBaseline(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(append([]string{"baseline"}, args...), &out, &errOut)
	return code, out.String(), errOut.String()
}

func mustBaseline(t *testing.T, args ...string) string {
	t.Helper()
	code, stdout, stderr := runBaseline(t, args...)
	if code != exitPassed || stderr != "" {
		t.Fatalf("baseline %v: exit %d: %s", args, code, stderr)
	}
	return stdout
}

// refuseBaseline checks that a command is refused and changes nothing.
func refuseBaseline(t *testing.T, want string, args ...string) {
	t.Helper()
	before := memory(t)
	code, _, stderr := runBaseline(t, args...)
	if code != exitUsage || !strings.Contains(stderr, want) {
		t.Errorf("baseline %v: exit %d, %q does not say %q", args, code, stderr, want)
	}
	if after := memory(t); after != before {
		t.Errorf("baseline %v changed the memory from %q to %q", args, before, after)
	}
}

// memory is every path and byte below .9lives/memory of the working directory.
func memory(t *testing.T) string {
	t.Helper()
	var all strings.Builder
	_ = filepath.WalkDir(filepath.Join(".9lives", "memory"), func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		all.WriteString(path + "\n")
		if entry.Type().IsRegular() {
			data, _ := os.ReadFile(path)
			all.Write(data)
		}
		return nil
	})
	return all.String()
}

func onDay(t *testing.T, day string) {
	t.Helper()
	at, err := time.Parse("2006-01-02", day)
	if err != nil {
		t.Fatal(err)
	}
	baselineClock = func() time.Time { return at }
	t.Cleanup(func() { baselineClock = time.Now })
}

func onlyKey(t *testing.T) string {
	t.Helper()
	root, err := workingRoot()
	if err != nil {
		t.Fatal(err)
	}
	keys, err := acceptedbaseline.NewStore(root).Keys()
	if err != nil || len(keys) != 1 {
		t.Fatalf("%v %v", keys, err)
	}
	return keys[0]
}

const ordersURL = "https://example.com/orders"

// fakeScan writes name with the scan of a page that has one low SEO finding.
// edit replaces text in the helper's result.
func fakeScan(t *testing.T, name string, edit []string, args ...string) {
	t.Helper()
	result := unbased(t, scanResult(t))
	for i := 0; i < len(edit); i += 2 {
		if !strings.Contains(result, edit[i]) {
			t.Fatalf("%q is not in %s", edit[i], result)
		}
		result = strings.ReplaceAll(result, edit[i], edit[i+1])
	}
	fakeHelper(t, `{"version":1,"text":"","result":`+result+`}`, "")
	if len(args) == 0 {
		args = []string{ordersURL, "--map", "shop=https://example.com"}
	}
	if !slices.Contains(args, "--checks") {
		args = append(args, "--checks", "seo,links")
	}
	if code, _, stderr := runScan(t, append(args, "--json", name)...); code == exitUsage {
		t.Fatalf("%s: %s", name, stderr)
	}
}

func TestOnlyACompleteIdentifiedPassIsAccepted(t *testing.T) {
	t.Chdir(t.TempDir())
	write(t, "state.json", "{}")
	mapped := []string{ordersURL, "--map", "shop=https://example.com"}
	with := func(args ...string) []string { return append(slices.Clone(mapped), args...) }
	for name, tc := range map[string]struct {
		edit, args []string
		want       string
	}{
		"failed": {nil, with("--fail-on", "low"), "is a FAIL"},
		"incomplete": {[]string{`"complete":true`, `"complete":false`, seoDone, `{"check":"seo","status":"incomplete","reason":"the check timed out"}`}, nil,
			"INCOMPLETE"},
		"failed and incomplete": {[]string{`"complete":true`, `"complete":false`, linksDone, `{"check":"links","status":"incomplete","reason":"the check timed out"}`}, with("--fail-on", "low"),
			"did not complete every requested check"},
		"no application":     {nil, []string{ordersURL}, "--map NAME=URL"},
		"unnamed query":      {nil, []string{ordersURL + "?view=canary", "--map", "shop=https://example.com"}, "--route"},
		"unlabelled session": {nil, with("--storage-state", "state.json", "--acknowledge-private-content"), "--auth-context"},
		"credential in the route": {nil, []string{"https://example.com/reset/eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dBjftJeZ4CVPmB92K27uhbUJU1p1r", "--map", "shop=https://example.com"},
			"credential"},
	} {
		t.Run(name, func(t *testing.T) {
			fakeScan(t, "scan.json", tc.edit, tc.args...)
			refuseBaseline(t, tc.want, "create", "scan.json")
			refuseBaseline(t, tc.want, "promote", "scan.json", "--accept-new")
		})
	}

	fakeScan(t, "scan.json", nil)
	valid, err := os.ReadFile("scan.json")
	if err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string][2]string{
		"no verdict, as from MCP":  {`"verdict": "PASS",`, ``},
		"another comparison":       {fmt.Sprintf(`"rules": %d`, scanRules), `"rules": 99`},
		"another document version": {"{\n  \"version\": 1", "{\n  \"version\": 2"},
		"policy that failed":       {`"failOnNew": false`, `"failOn": "low", "failOnNew": false`},
		"repeated verdict":         {`"verdict": "PASS",`, `"verdict": "PASS", "verdict": "PASS",`},
		"page text as an id":       {`"id": "a1"`, `"id": "Order of canary"`},
	} {
		changed := strings.Replace(string(valid), edit[0], edit[1], 1)
		if changed == string(valid) {
			t.Fatalf("%s: %q is not in the result", name, edit[0])
		}
		write(t, "changed.json", changed)
		refuseBaseline(t, "", "create", "changed.json")
	}
	outside := filepath.Join(t.TempDir(), "scan.json")
	write(t, outside, string(valid))
	refuseBaseline(t, "outside the working directory", "create", outside)
	refuseBaseline(t, "existing file", "create", "missing.json")
	if memory(t) != "" {
		t.Fatalf("a refused result was stored: %s", memory(t))
	}
	mustBaseline(t, "create", "scan.json")
	refuseBaseline(t, "already accepted", "create", "scan.json")
}

func TestPromotionNeedsAComparableScanAndConsent(t *testing.T) {
	t.Chdir(t.TempDir())
	onDay(t, "2030-01-15")
	fakeScan(t, "first.json", nil)
	refuseBaseline(t, "nothing is accepted", "promote", "first.json")
	mustBaseline(t, "create", "first.json")
	stored := memory(t)

	second := `{"severity":"low","category":"seo","rule":"seo/meta-description","message":"canary","id":"b2","instance":"00000000000000b2"}`
	extra := []string{`"findingCount":1`, `"findingCount":2`, `"findings":[`, `"findings":[` + second + `,`}
	fakeScan(t, "new.json", extra)
	refuseBaseline(t, "1 finding(s) are new", "promote", "new.json")
	fakeScan(t, "worse.json", []string{`"severity":"low"`, `"severity":"high"`})
	refuseBaseline(t, "more severe", "promote", "worse.json")
	fakeScan(t, "narrow.json", []string{`"checks":["seo","links"]`, `"checks":["seo"]`, `,` + linksDone, ``}, ordersURL, "--map", "shop=https://example.com", "--checks", "seo")
	refuseBaseline(t, "did not run the links check", "promote", "narrow.json", "--accept-new")
	fakeScan(t, "partial.json", []string{`"examined":2`, `"examined":1`})
	refuseBaseline(t, "only part of links", "promote", "partial.json", "--accept-new")
	fakeScan(t, "names.json", nil, ordersURL, "--map", "shop=https://example.com", "--map", "api=https://api.example.com")
	refuseBaseline(t, "map different names", "promote", "names.json", "--accept-new")
	fakeScan(t, "moved.json", []string{`"networkIdle":true}`, `"networkIdle":true,"document":{"project":"shop","route":"/login","scheme":"https"}}`})
	refuseBaseline(t, "led to another page", "promote", "moved.json", "--accept-new")
	// Another route, session or viewport is another baseline.
	fakeScan(t, "phone.json", nil, ordersURL, "--map", "shop=https://example.com", "--viewport", "390x844")
	refuseBaseline(t, "nothing is accepted", "promote", "phone.json", "--accept-new")

	if stdout := mustBaseline(t, "promote", "new.json", "--accept-new"); !strings.Contains(stdout, "newly accepted: 00000000000000b2 low seo/meta-description") || strings.Contains(stdout, "canary") {
		t.Fatal(stdout)
	}
	if stdout := mustBaseline(t, "promote", "first.json"); !strings.Contains(stdout, "gone: 00000000000000b2") || memory(t) != stored {
		t.Fatalf("%s%s", stdout, memory(t))
	}

	// Debt survives a promotion, and an expired entry is not accepted silently.
	mustBaseline(t, "suppress", "first.json", "--finding", seoInstance, "--reason", "Copy is under review", "--until", "2030-02-01")
	if stdout := mustBaseline(t, "promote", "first.json"); !strings.Contains(stdout, "0 accepted, 0 newly accepted, 0 no longer on the page, 1 debt kept") {
		t.Fatal(stdout)
	}
	refuseBaseline(t, "more severe", "promote", "worse.json")
	onDay(t, "2030-02-02")
	refuseBaseline(t, "expired debt", "promote", "first.json")
	if stdout := mustBaseline(t, "promote", "first.json", "--accept-new"); !strings.Contains(stdout, "1 accepted, 1 newly accepted") || !strings.Contains(stdout, "1 debt entries ended") || memory(t) != stored {
		t.Fatal(stdout)
	}
}

func TestSuppressionsNeedAnIdentityAReasonAndADate(t *testing.T) {
	t.Chdir(t.TempDir())
	onDay(t, "2030-01-15")
	fakeScan(t, "scan.json", nil)
	entry := func(finding, reason, until string) []string {
		return []string{"suppress", "scan.json", "--finding", finding, "--reason", reason, "--until", until}
	}
	refuseBaseline(t, "nothing is accepted", entry(seoInstance, "Known", "2030-02-01")...)
	mustBaseline(t, "create", "scan.json")
	refuseBaseline(t, "needs --finding", "suppress", "scan.json", "--reason", "Known", "--until", "2030-02-01")
	refuseBaseline(t, "--finding takes", entry("", "Known", "2030-02-01")...)
	refuseBaseline(t, "no finding with this instance", entry("00000000000000ff", "Known", "2030-02-01")...)
	refuseBaseline(t, "reason must be", entry(seoInstance, " ", "2030-02-01")...)
	refuseBaseline(t, "reason must be", entry(seoInstance, "token Bearer abcdefghijklmnopqrstuvwxyz0123456789", "2030-02-01")...)
	refuseBaseline(t, "reason must be", entry(seoInstance, "see ghp_"+strings.Repeat("a", 36), "2030-02-01")...)
	refuseBaseline(t, "expiry must be a date", entry(seoInstance, "Known", "")...)
	refuseBaseline(t, "in the past", entry(seoInstance, "Known", "2030-01-14")...)
	refuseBaseline(t, "365 days", entry(seoInstance, "Known", "2031-01-16")...)
	mustBaseline(t, entry(seoInstance, "Known", "2030-01-15")...)
	key := onlyKey(t)
	if stdout := mustBaseline(t, "list"); !strings.Contains(stdout, key+"  shop /orders, anonymous, 1366x900: 0 accepted, 1 debt, 0 of it expired") {
		t.Fatal(stdout)
	}
	var shown acceptedbaseline.Baseline
	if err := json.Unmarshal([]byte(mustBaseline(t, "show", key)), &shown); err != nil || len(shown.Debt) != 1 || shown.Debt[0].Reason != "Known" {
		t.Fatalf("%v %+v", err, shown)
	}
	// An empty value must not remove the whole baseline.
	refuseBaseline(t, "--finding takes", "remove", key, "--finding", "")
	refuseBaseline(t, "not accepted", "remove", key, "--finding", "00000000000000ff")
	refuseBaseline(t, "no such", "remove", "../../"+key)
	mustBaseline(t, "remove", key, "--finding", seoInstance)
	// A file this 9l cannot read can be removed and not used or replaced.
	path := filepath.Join(filepath.FromSlash(acceptedbaseline.Directory), key+".json")
	write(t, path, `{"version":2}`)
	refuseBaseline(t, "does not support", "show", key)
	refuseBaseline(t, "does not support", "promote", "scan.json", "--accept-new")
	refuseBaseline(t, "already accepted", "create", "scan.json")
	refuseScan(t, "does not support", "--map", "shop=https://example.com", "--route", "/orders", "--accepted-baseline")
	mustBaseline(t, "remove", key)
	// The directories stay: an earlier command made them, not this one.
	entries, err := os.ReadDir(filepath.FromSlash(acceptedbaseline.Directory))
	if err != nil || len(entries) != 0 {
		t.Fatalf("%v %v", err, entries)
	}
}

func TestAcceptedBaselineArgumentsAreRefusedBeforeABrowserStarts(t *testing.T) {
	t.Chdir(t.TempDir())
	write(t, "state.json", "{}")
	fakeScan(t, "scan.json", nil)
	mapped := []string{"--map", "shop=https://example.com"}
	for want, args := range map[string][]string{
		"no baseline is accepted":                mapped,
		"declared application":                   {},
		"not both":                               append(slices.Clone(mapped), "--baseline", "scan.json"),
		"authentication context label":           append(slices.Clone(mapped), "--storage-state", "state.json", "--acknowledge-private-content"),
		"measurement label must be":              append(slices.Clone(mapped), "--measured-on", "My Laptop"),
		"needs the performance or weight check":  append(slices.Clone(mapped), "--measured-on", "ci", "--checks", "seo"),
		"--baseline or --accepted-baseline to c": nil,
	} {
		if args == nil {
			refuseScan(t, want, "--fail-on-new")
			continue
		}
		refuseScan(t, want, append(args, "--accepted-baseline")...)
	}
}

// A baseline whose comparison version or rules differ gives an explicit
// incomplete comparison: no delta, no exemption and no pass.
func TestAnIncompatibleAcceptedBaselineIsIncomplete(t *testing.T) {
	t.Chdir(t.TempDir())
	onDay(t, "2030-01-15")
	fakeScan(t, "scan.json", nil)
	mustBaseline(t, "create", "scan.json")
	mustBaseline(t, "suppress", "scan.json", "--finding", seoInstance, "--reason", "Known", "--until", "2030-02-01")
	path := filepath.Join(filepath.FromSlash(acceptedbaseline.Directory), onlyKey(t)+".json")
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string][2]string{
		"rules":   {fmt.Sprintf(`"rules": %d`, scanRules), `"rules": 99`},
		"context": {"\"context\": {\n    \"version\": 1", "\"context\": {\n    \"version\": 2"},
		"names":   {`"settings": {`, `"mapped": ["api", "shop"], "settings": {`},
	} {
		changed := strings.Replace(string(stored), edit[0], edit[1], 1)
		if name == "names" {
			changed = strings.Replace(changed, "\"mapped\": [\n      \"shop\"\n    ],", "", 1)
		}
		if changed == string(stored) {
			t.Fatalf("%s: %q is not in %s", name, edit[0], stored)
		}
		write(t, path, changed)
		for _, policy := range []struct {
			args []string
			code int
		}{{[]string{"--fail-on-new"}, exitIncomplete}, {[]string{"--fail-on", "low"}, exitFailed}} {
			fakeHelper(t, `{"version":1,"text":"# QA Scan\n\nbody","result":`+unbased(t, scanResult(t))+`}`, "")
			code, stdout, stderr := runScan(t, append([]string{ordersURL, "--map", "shop=https://example.com", "--checks", "seo,links", "--accepted-baseline", "--json", "scan.json", "--junit", "scan.xml", "--sarif", "scan.sarif"}, policy.args...)...)
			document, cases, log, _ := readReports(t)
			if code != policy.code || document.Delta != nil || len(document.Policy.Exempted) != 0 || document.BaselineComparison().Status != scanresult.ComparisonIncomplete || !strings.Contains(stdout, "incomplete") {
				t.Errorf("%s %v: exit %d, %+v: %s", name, policy.args, code, document.Comparison, stderr)
			}
			agree(t, document, cases, log)
			refuseBaseline(t, "", "promote", "scan.json", "--accept-new")
		}
		if after, _ := os.ReadFile(path); string(after) != changed {
			t.Errorf("%s: a scan changed the accepted baseline", name)
		}
	}
}

func TestMetricsAreComparedOnlyInOneMeasurementContext(t *testing.T) {
	t.Chdir(t.TempDir())
	const result = `{"coverage":{"page":{"networkIdle":true},"checks":[{"check":"performance","status":"completed"},{"check":"weight","status":"completed"}]},` +
		`"metrics":{"vitals":{"lcpMs":1200,"clsScore":0.02,"fcpMs":null,"ttfbMs":40},"weight":{"totalBytes":5000,"requestCount":7,"totalBytesComplete":true}}}`
	compare := func(label string, edit func(*baselineScan), current string) *scanresult.MetricMovement {
		arguments := previewScan("https://example.com/", nil)
		arguments.Checks, arguments.MeasuredOn = []string{"performance", "weight"}, "ci-large"
		before := contextOf(t, arguments)
		arguments.MeasuredOn = label
		after := contextOf(t, arguments)
		var baseline baselineScan
		if err := json.Unmarshal([]byte(strings.Replace(result, "1200", "1000", 1)), &baseline); err != nil {
			t.Fatal(err)
		}
		baseline.Comparison = before
		if edit != nil {
			edit(&baseline)
		}
		after.against(baseline, arguments.Checks)
		after.addMetrics(json.RawMessage(current))
		return after.Baseline.Metrics
	}
	moved := compare("ci-large", nil, result)
	if moved == nil || !moved.Compared || len(moved.Values) != 5 || moved.Values[0] != (scanresult.Metric{Name: "lcpMs", Baseline: 1000, Current: 1200}) || !strings.Contains(moved.Note, "one cold page load") {
		t.Fatalf("%+v", moved)
	}
	lower := compare("ci-large", nil, strings.Replace(result, `"totalBytesComplete":true`, `"totalBytesComplete":false`, 1))
	if slices.ContainsFunc(lower.Values, func(metric scanresult.Metric) bool { return metric.Name == "totalBytes" }) {
		t.Errorf("a lower bound was compared: %+v", lower)
	}
	for want, got := range map[string]*scanresult.MetricMovement{
		"measurement label":    compare("laptop", nil, result),
		"same measurement":     compare("", nil, result),
		"network became idle":  compare("ci-large", nil, strings.Replace(result, `"networkIdle":true`, `"networkIdle":false`, 1)),
		"different versions":   compare("ci-large", func(b *baselineScan) { b.Comparison.Context.Scanner = "0.0.1" }, result),
		"not about the same":   compare("ci-large", func(b *baselineScan) { b.Comparison.Context.Viewport.Width = 390 }, result),
		"no metric was":        compare("ci-large", nil, strings.ReplaceAll(result, `"completed"`, `"incomplete"`)),
		"no metric was measur": compare("ci-large", func(b *baselineScan) { b.Metrics = nil }, result),
	} {
		if got == nil || got.Compared || len(got.Values) != 0 || !strings.Contains(got.Reason, want) {
			t.Errorf("%s: %+v", want, got)
		}
	}
	if got := compare("", func(b *baselineScan) { b.Comparison.Context.Settings.MeasuredOn = "" }, result); got != nil {
		t.Errorf("metrics were compared although nobody asked: %+v", got)
	}
}

const (
	secretToken = "canary-token-7f3a"
	brokenOrder = `<script>console.error('Order of canary.person@example.test failed at {origin}/api?token=` + secretToken + `')</script>`
)

// One page through its life: accepted, regressed, suppressed, expired and
// accepted for good. Every report of every scan must agree.
func TestAcceptedDebtThroughItsLife(t *testing.T) {
	root := browserProject(t)
	t.Chdir(root)
	onDay(t, "2030-01-15")
	clean := previewServer(t, map[string]string{"/orders": scanPageHead + `</body></html>`})
	broken := previewServer(t, map[string]string{"/orders": scanPageHead + brokenOrder + `</body></html>`})
	scan := func(server string, want int, args ...string) (scanresult.Document, sarifFile, string) {
		t.Helper()
		code, stdout, stderr := runScan(t, append([]string{server + "/orders", "--map", "shop=" + server, "--allow-private-network", "--checks", "console,seo,security_headers",
			"--json", "scan.json", "--junit", "scan.xml", "--sarif", "scan.sarif"}, args...)...)
		document, cases, log, _ := readReports(t)
		if code != want {
			t.Fatalf("exit %d, want %d: %s", code, want, stderr)
		}
		agree(t, document, cases, log)
		if python := os.Getenv("NINELIVES_CONTRACT_PYTHON"); python != "" {
			raw, _ := os.ReadFile("scan.json")
			log, _ := os.ReadFile("scan.sarif")
			validateSamples(t, []contractSample{{"scan-result", raw, true}, {"sarif", log, true}})
		}
		return document, log, stdout
	}
	gate := []string{"--accepted-baseline", "--fail-on-new", "--fail-on", "high"}

	scan(clean, exitPassed)
	mustBaseline(t, "create", "scan.json")
	created := memory(t)
	for _, private := range []string{"127.0.0.1", "http://", "canary", "Content-Security-Policy", root} {
		if strings.Contains(created, private) {
			t.Errorf("the accepted baseline holds %q: %s", private, created)
		}
	}
	if document, _, _ := scan(clean, exitPassed, gate...); len(document.Delta.New)+len(document.Delta.Changed)+len(document.Delta.Fixed) != 0 || len(document.Delta.Unchanged) == 0 {
		t.Fatalf("%+v", document.Delta)
	}

	// A regression fails, and neither the scan nor naming its result accepts it.
	regressed, _, _ := scan(broken, exitFailed, gate...)
	if len(regressed.Delta.New) != 1 || memory(t) != created {
		t.Fatalf("%+v", regressed.Delta)
	}
	instance := regressed.Delta.New[0].Instance
	refuseBaseline(t, "is a FAIL", "promote", "scan.json", "--accept-new")

	mustBaseline(t, "suppress", "scan.json", "--finding", instance, "--reason", "Vendor fix <b>pending</b>", "--until", "2030-02-01")
	// A checkout can supply its own policy files. A severity-only gate must
	// ignore them even when the project and route match.
	without, _, _ := scan(broken, exitFailed, "--fail-on", "high")
	if len(without.Policy.Exempted) != 0 || !slices.Contains(without.Policy.Violations, instance) {
		t.Fatal("a stored exemption changed a scan without --accepted-baseline")
	}
	document, log, text := scan(broken, exitPassed, gate...)
	debt := document.Debt(instance)
	if debt == nil || !debt.Exempts() || !slices.Equal(document.Policy.Exempted, []string{instance}) || *document.Policy.AtOrAbove != 0 || document.Movement(instance) != scanresult.Accepted {
		t.Fatalf("%+v %+v", document.Policy, debt)
	}
	if *document.Score != *regressed.Score || !strings.Contains(strings.Join(document.Limitations, "\n"), "the score still counts them") {
		t.Errorf("score %d, before %d: %v", *document.Score, *regressed.Score, document.Limitations)
	}
	if !strings.Contains(text, "1 finding(s) exempt as accepted debt; no other finding at or above high") || !strings.Contains(text, "**Accepted debt:** 1 on the page, 1 of them exempt") || !strings.Contains(text, "until 2030-02-01, on the page: high `console/error`") || strings.Contains(text, "<b>") {
		t.Errorf("%s", text)
	}
	for _, result := range log.Runs[0].Results {
		suppressed := result.PartialFingerprints[sarif.InstanceName] == instance
		if result.Suppressions == nil || (len(*result.Suppressions) == 1) != suppressed {
			t.Errorf("%s: suppressions %v", result.RuleID, result.Suppressions)
		}
	}
	if junit, _ := os.ReadFile("scan.xml"); !strings.Contains(string(junit), "accepted debt active, until 2030-02-01") {
		t.Errorf("%s", junit)
	}
	if strings.Contains(memory(t), "canary") || strings.Contains(memory(t), "failed at") {
		t.Errorf("page text was stored: %s", memory(t))
	}
	if document, _, _ := scan(clean, exitPassed, gate...); document.Debt(instance).Observed != scanresult.Absent {
		t.Errorf("%+v", document.Debt(instance))
	}
	if document, _, _ := scan(broken, exitIncomplete, "--accepted-baseline", "--checks", "seo"); document.Debt(instance).Observed != scanresult.Unknown {
		t.Errorf("%+v", document.Debt(instance))
	}

	// The day after, the same page fails again and says why.
	onDay(t, "2030-02-02")
	document, _, text = scan(broken, exitFailed, gate...)
	if debt := document.Debt(instance); debt.State != scanresult.DebtExpired || document.Movement(instance) != scanresult.New || !slices.Contains(document.Policy.Violations, instance) || len(document.Policy.Exempted) != 0 ||
		!strings.Contains(strings.Join(document.Reasons, "; "), "1 of them accepted debt that has expired") || !strings.Contains(text, "⚠️ expired after 2030-02-01") {
		t.Fatalf("%+v %v: %s", debt, document.Reasons, text)
	}

	// Without a policy the scan passes; accepting its finding is still a decision.
	scan(broken, exitPassed, "--accepted-baseline")
	refuseBaseline(t, "expired debt", "promote", "scan.json")
	mustBaseline(t, "promote", "scan.json", "--accept-new")
	if document, _, _ := scan(broken, exitPassed, "--accepted-baseline", "--fail-on-new"); len(document.BaselineComparison().Debt) != 0 {
		t.Fatalf("%+v", document.BaselineComparison())
	}
}

// Debt covers the severity that was accepted and nothing worse.
func TestDebtDoesNotCoverAWorseFinding(t *testing.T) {
	t.Chdir(browserProject(t))
	onDay(t, "2030-01-15")
	page := func(images int) string {
		scripts := strings.Repeat(`<script src="data:text/javascript,1"></script>`, images)
		return previewServer(t, map[string]string{"/": strings.Replace(scanPageHead, "</head>", scripts+"</head>", 1) + `</body></html>`})
	}
	scan := func(server string, args ...string) (int, scanresult.Document, string) {
		code, _, stderr := runScan(t, append([]string{server + "/", "--map", "shop=" + server, "--allow-private-network", "--checks", "weight", "--json", "scan.json"}, args...)...)
		document, _ := readScan(t, "scan.json")
		return code, document, stderr
	}
	_, document, _ := scan(page(6))
	index := slices.IndexFunc(*document.Findings, func(finding scanresult.Finding) bool { return finding.Rule == "weight/render-blocking" })
	if index < 0 {
		t.Fatalf("%+v", *document.Findings)
	}
	finding := (*document.Findings)[index]
	mustBaseline(t, "create", "scan.json")
	mustBaseline(t, "suppress", "scan.json", "--finding", finding.Instance, "--reason", "Known", "--until", "2030-02-01")
	if code, document, stderr := scan(page(6), "--accepted-baseline", "--fail-on", string(finding.Severity)); code != exitPassed || len(document.Policy.Exempted) != 1 || len(document.Delta.Changed) != 0 {
		t.Fatalf("exit %d, %+v: %s", code, document.Policy, stderr)
	}
	// Only the count differs: the baseline keeps no wording to compare it with.
	if _, document, _ := scan(page(7), "--accepted-baseline"); len(document.Delta.Changed) != 0 || document.Debt(finding.Instance).State != scanresult.DebtActive {
		t.Fatalf("%+v", document.Delta.Changed)
	}

	// Lower the accepted severity, as if the finding had become worse since.
	path := filepath.Join(filepath.FromSlash(acceptedbaseline.Directory), onlyKey(t)+".json")
	stored, _ := os.ReadFile(path)
	before, after, _ := strings.Cut(string(stored), `"debt": [`)
	write(t, path, before+`"debt": [`+strings.Replace(after, `"severity": "`+string(finding.Severity)+`"`, `"severity": "info"`, 1))
	code, document, stderr := scan(page(6), "--accepted-baseline", "--fail-on", string(finding.Severity))
	if code != exitFailed || document.Debt(finding.Instance).State != scanresult.DebtExceeded || len(document.Policy.Exempted) != 0 || len(document.Delta.Changed) != 1 {
		t.Fatalf("exit %d, %+v: %s", code, document.Policy, stderr)
	}
}

func TestMCPReadsAcceptedBaselinesAndWritesNone(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	fakeScan(t, "scan.json", nil)
	mustBaseline(t, "create", "scan.json")
	key, stored := onlyKey(t), memory(t)
	write(t, filepath.Join(filepath.FromSlash(acceptedbaseline.Directory), "other-0123456789abcdef.json"), `{"canary":1}`)
	fakeHelper(t, `{"version":1,"text":"","result":`+identified(scanResult(t,
		`"new":[{"severity":"low","category":"seo","message":"m","id":"a1"}],"unchanged":[]`, `"new":[],"unchanged":[{"severity":"low","category":"seo","message":"m","id":"a1"}]`))+`}`, "")
	h := startMCP(t, root)
	request := func(id int, method, params string) map[string]any {
		h.send(t, `{"jsonrpc":"2.0","id":`+jsonInt(id)+`,"method":"`+method+`","params":`+params+`}`)
		return h.next(t)
	}
	listed, _ := json.Marshal(request(1, "resources/list", `{}`)["result"])
	if !strings.Contains(string(listed), baselineURI+key) || !strings.Contains(string(listed), "1 accepted, 0 debt") || strings.Contains(string(listed), "canary") {
		t.Fatalf("%s", listed)
	}
	read, _ := request(2, "resources/read", `{"uri":"`+baselineURI+key+`"}`)["result"].(map[string]any)
	if read == nil || !strings.Contains(stored, read["contents"].([]any)[0].(map[string]any)["text"].(string)) {
		t.Fatalf("%v", read)
	}
	for index, uri := range []string{baselineURI + "../../../scan", baselineURI + "shop-0000000000000000", "file:///etc/passwd", baselineURI, baselineURI + "other-0123456789abcdef"} {
		response := request(3+index, "resources/read", `{"uri":"`+uri+`"}`)
		if encoded, _ := json.Marshal(response); response["error"] == nil || strings.Contains(string(encoded), "canary") {
			t.Errorf("%s: %s", uri, encoded)
		}
	}
	if response := request(20, "resources/write", `{"uri":"`+baselineURI+key+`"}`); response["error"] == nil {
		t.Errorf("%v", response)
	}
	arguments := map[string]any{"url": ordersURL, "environment": map[string]string{"shop": "https://example.com"}, "checks": []string{"seo", "links"}, "accepted_baseline": true}
	before := memory(t)
	result, isError := h.toolCall(t, 21, "scan_url", arguments)
	encoded, _ := json.Marshal(result["comparison"])
	if isError || result["delta"] == nil || !strings.Contains(string(encoded), `"accepted":true`) {
		t.Fatalf("%v", result)
	}
	delete(arguments, "environment")
	if result, isError := h.toolCall(t, 22, "scan_url", arguments); !isError {
		t.Fatalf("%v", result)
	}
	if memory(t) != before {
		t.Error("an MCP call changed the memory")
	}
}

// Each documented step is in the document and works, in the documented order.
func TestAcceptedBaselineDiscoveryCases(t *testing.T) {
	repository, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(repository, "testdata", "discovery", "scan-baselines.json"))
	if err != nil {
		t.Fatal(err)
	}
	var suite struct {
		Steps []struct {
			Intent, Document, Command, Page, Verdict string
			Exit                                     int
		}
	}
	if err := json.Unmarshal(data, &suite); err != nil || len(suite.Steps) == 0 {
		t.Fatalf("steps: %v", err)
	}
	servers := map[string]string{
		"clean":  previewServer(t, map[string]string{"/orders": scanPageHead + `</body></html>`}),
		"broken": previewServer(t, map[string]string{"/orders": scanPageHead + brokenOrder + `</body></html>`}),
	}
	t.Chdir(browserProject(t))
	onDay(t, "2030-01-15")
	for _, step := range suite.Steps {
		document, err := os.ReadFile(filepath.Join(repository, filepath.FromSlash(step.Document)))
		if err != nil || !strings.Contains(string(document), step.Command+"\n") {
			t.Errorf("%s: %s does not show %q", step.Intent, step.Document, step.Command)
		}
		command := strings.ReplaceAll(step.Command, "https://pr-2.example.test", servers[step.Page])
		if strings.Contains(command, "0123456789abcdef") {
			scan, _ := readScan(t, "scan.json")
			command = strings.ReplaceAll(command, "0123456789abcdef", scan.Delta.New[0].Instance)
		}
		var args []string
		for index, part := range strings.Split(command, "'") {
			if index%2 == 1 {
				args = append(args, part)
			} else {
				args = append(args, strings.Fields(part)...)
			}
		}
		if args[1] == "scan" {
			args = append(args, "--allow-private-network")
		}
		var out, errOut bytes.Buffer
		if code := run(args[1:], &out, &errOut); code != step.Exit || !strings.Contains(out.String(), step.Verdict) {
			t.Fatalf("%s: exit %d: %s%s", step.Intent, code, out.String(), errOut.String())
		}
	}
}
