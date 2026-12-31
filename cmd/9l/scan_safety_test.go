package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/contracttest"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

const emptyState = `{"cookies":[],"origins":[]}`

// refuseScan expects a usage error with this text, and no file changed or
// created. The fake helper would leave reports behind if it were started.
func refuseScan(t *testing.T, want string, args ...string) {
	t.Helper()
	snapshot := func() map[string]string {
		files := map[string]string{}
		_ = filepath.WalkDir(".", func(path string, entry os.DirEntry, _ error) error {
			data, _ := os.ReadFile(path)
			files[path] = string(data)
			return nil
		})
		return files
	}
	before := snapshot()
	code, stdout, stderr := runScan(t, append([]string{"https://example.com/"}, args...)...)
	after := snapshot()
	if code != exitUsage || stdout != "" || !strings.Contains(stderr, want) {
		t.Errorf("%v: exit %d, %q %q, want %q", args, code, stdout, stderr, want)
	}
	if len(before) != len(after) {
		t.Errorf("%v: files before %d, after %d", args, len(before), len(after))
	}
	for path, content := range before {
		if after[path] != content {
			t.Errorf("%v changed %s", args, path)
		}
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("symbolic links need a privilege on Windows")
		}
		t.Fatal(err)
	}
}

func TestInspectNeverReplacesItsStorageState(t *testing.T) {
	t.Chdir(t.TempDir())
	write(t, "state.json", emptyState)
	if err := os.Link("state.json", "other.json"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"state.json", "other.json"} {
		for _, format := range []string{"json", "markdown"} {
			var out, errOut bytes.Buffer
			code := inspectCommand([]string{"http://127.0.0.1:1/", "--allow-private-network",
				"--storage-state", "state.json", "--acknowledge-private-content",
				"--format", format, "--out", path}, &out, &errOut)
			if code != exitUsage || out.Len() != 0 || !strings.Contains(errOut.String(), "--out names the storage state") {
				t.Errorf("%s to %s should be refused before loading the page, got exit %d", format, path, code)
			}
			if state, err := os.ReadFile("state.json"); err != nil || string(state) != emptyState {
				t.Fatal("the storage state changed")
			}
		}
	}
}

func TestScanNeverReplacesItsStorageState(t *testing.T) {
	t.Chdir(t.TempDir())
	fakeHelper(t, `{"version":1,"error":"Target could not be reached."}`, "")
	if err := os.MkdirAll("auth/inner", 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, "auth/state.json", emptyState)
	link(t, "auth", "linked")
	link(t, "auth/inner", "deep")
	link(t, "auth/state.json", "alias.json")
	if err := os.Link("auth/state.json", "hard.json"); err != nil {
		t.Fatal(err)
	}
	absolute, _ := filepath.Abs("auth/state.json")
	same := []string{"auth/state.json", "./auth/../auth/state.json", "linked/state.json", "hard.json", absolute}
	for _, option := range []string{"--json", "--junit", "--sarif", "--out"} {
		for _, path := range same {
			refuseScan(t, option+" names the storage state", "--storage-state", "auth/state.json", "--acknowledge-private-content", option, path)
		}
		refuseScan(t, option+" names the storage state", "--storage-state", "alias.json", "--acknowledge-private-content", option, "auth/state.json")
	}
	// Only --out follows a link, and ".." applies after it.
	for _, path := range []string{"alias.json", "deep/../state.json"} {
		for _, format := range []string{"json", "markdown", "issue"} {
			refuseScan(t, "--out names the storage state", "--storage-state", "auth/state.json", "--acknowledge-private-content", "--format", format, "--out", path)
		}
	}
	// Another file next to it is a valid report.
	if code, _, stderr := runScan(t, "https://example.com/", "--storage-state", "auth/state.json", "--acknowledge-private-content", "--json", "auth/scan.json"); code != exitIncomplete {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if state, _ := os.ReadFile("auth/state.json"); string(state) != emptyState {
		t.Error("the storage state changed")
	}
}

func TestScanOutputsNeverShareAFile(t *testing.T) {
	t.Chdir(t.TempDir())
	fakeHelper(t, `{"version":1,"error":"the browser must not start"}`, "")
	if err := os.Mkdir("real", 0o700); err != nil {
		t.Fatal(err)
	}
	link(t, "real", "linked")
	link(t, "real/later.json", "dangling.json")
	link(t, "dangling.json", "twice.json")
	write(t, "base.json", `{"findings":[]}`)
	link(t, "base.json", "base-link.json")
	for _, tc := range []struct{ want, args string }{
		{"--json and --junit name the same file", "--json real/new/scan --junit linked/new/scan"},
		{"--junit and --sarif name the same file", "--junit linked/a/../b/scan --sarif real/b/scan"},
		{"--out and --json name the same file", "--json real/later.json --out dangling.json"},
		{"--out and --sarif name the same file", "--sarif linked/later.json --out twice.json"},
		{"--out names the baseline", "--baseline base.json --out base.json"},
		{"--out names the baseline", "--baseline base.json --format issue --out base-link.json"},
		{"--out names the baseline", "--baseline base-link.json --format markdown --out ./base.json"},
		{"--sarif names the baseline", "--baseline base-link.json --sarif base.json"},
	} {
		refuseScan(t, tc.want, strings.Fields(tc.args)...)
	}
	if runtime.GOOS == "darwin" {
		refuseScan(t, "--json and --junit name the same file", "--json", "new/Scan", "--junit", "new/scan")
	}
	if samePath("real/a", "real/b") || samePath("real/x/scan", "scan") || samePath("real", "real/scan") {
		t.Error("different files are named the same")
	}
	link(t, "loop-b", "loop-a")
	link(t, "loop-a", "loop-b")
	if samePath("loop-a", "real/scan") {
		t.Error("a link loop is another file")
	}
}

func TestScanRefreshesItsBaselineAndKeepsReportsPrivate(t *testing.T) {
	result := strings.ReplaceAll(scanResult(t), `"category":"seo",`, `"category":"seo","rule":"seo/title",`)
	for _, option := range []string{"--out", "--json"} {
		t.Run(option, func(t *testing.T) {
			t.Chdir(t.TempDir())
			fakeHelper(t, `{"version":1,"text":"# QA Scan\n\nreport\n","result":`+result+`}`, "")
			write(t, "baseline.json", `{"findings":[]}`)
			args := []string{"https://example.com/", "--checks", "seo,links", "--baseline", "baseline.json", "--format", "json", option, "baseline.json", "--junit", "new/scan.xml", "--sarif", "scan.sarif"}
			if option == "--json" {
				args = append(args, "--out", "out.json")
			}
			if code, _, stderr := runScan(t, args...); code != exitPassed {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			data, _ := os.ReadFile("baseline.json")
			if document, err := scanresult.Decode(data); err != nil || document.Verdict != scanPass || checkBaseline(data) != nil {
				t.Fatalf("the refreshed baseline is not usable: %v", err)
			}
			for _, path := range []string{"baseline.json", "new/scan.xml", "scan.sarif", "out.json"} {
				info, err := os.Stat(path)
				if option == "--out" && path == "out.json" {
					continue
				}
				if err != nil || info.Mode().Perm() != 0o600 {
					t.Errorf("%s: %v, %v", path, info, err)
				}
			}
		})
	}
}

// What was asked for is never stated as something that happened.
func TestScanClaimsOnlyWhatItObserved(t *testing.T) {
	status := func(code string) []string {
		return []string{`"complete":true`, `"complete":false`, pageDone, `"served":false,` + code + `"loaded":true,"networkIdle":true`,
			seoDone, `{"check":"seo","status":"incomplete","reason":"the page load returned no response"}`,
			linksDone, `{"check":"links","status":"incomplete","reason":"the page load returned no response"}`}
	}
	const observed = "one cold page load in Chromium was observed"
	for name, tc := range map[string]struct {
		response, first string
		compared        bool
	}{
		"unreachable":   {`"error":"Target could not be reached."`, "the scan gave no usable result", false},
		"refused":       {`"error":"The target denied access (HTTP 403)"`, "the scan gave no usable result", false},
		"contradictory": {`"result":` + scanResult(t, `"complete":true`, `"complete":false`), "the scan gave no usable result", false},
		"error page":    {`"result":` + scanResult(t, status(`"httpStatus":503,`)...), "the target answered HTTP 503, so the requested page was not observed", true},
		"no response":   {`"result":` + scanResult(t, status(``)...), "the page load returned no response, so the requested page was not observed", true},
		"not loaded": {`"result":` + scanResult(t, `"complete":true`, `"complete":false`, pageDone, `"served":true,"httpStatus":200,"loaded":false,"networkIdle":false`,
			seoDone, `{"check":"seo","status":"incomplete","reason":"the check timed out"}`, linksDone, `{"check":"links","status":"incomplete","reason":"the check timed out"}`),
			"one cold page load in Chromium was started and did not finish", true},
		"loaded": {`"result":` + scanResult(t), observed, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			write(t, "state.json", emptyState)
			write(t, "baseline.json", `{"findings":[]}`)
			response := strings.ReplaceAll(tc.response, `"category":"seo",`, `"category":"seo","rule":"seo/title",`)
			fakeHelper(t, `{"version":1,"text":"# QA Scan\n\nreport\n",`+response+`}`, "")
			_, stdout, _ := runScan(t, "https://example.com/", "--checks", "seo,links", "--storage-state", "state.json", "--acknowledge-private-content",
				"--baseline", "baseline.json", "--json", "scan.json", "--junit", "scan.xml", "--sarif", "scan.sarif")
			scan, cases, log, raw := readReports(t)
			agree(t, scan, cases, log)
			document, _ := os.ReadFile("scan.json")
			junitText, _ := os.ReadFile("scan.xml")
			if !strings.HasPrefix(scan.Limitations[0], tc.first) {
				t.Errorf("limitations %q, want %q first", scan.Limitations, tc.first)
			}
			if !scan.Scope.StorageStateProvided || !scan.Scope.BaselineProvided || (scan.Delta != nil) != tc.compared ||
				slices.Contains(scan.Limitations, "a baseline was provided, but nothing was compared with it") == tc.compared {
				t.Errorf("scope %+v, limitations %q", scan.Scope, scan.Limitations)
			}
			for format, text := range map[string]string{"JSON": string(document), "JUnit": string(junitText), "SARIF": string(raw), "Markdown": stdout} {
				if (tc.first != observed && strings.Contains(text, "was observed")) || strings.Contains(text, "uthenticated") {
					t.Errorf("%s claims an observation or a login:\n%s", format, text)
				}
			}
		})
	}
}

// foreign holds text no helper writes: it must not reach any output.
const foreign = `at /home/canary/app.js <img src=x> canary`

func foreignCoverage(t *testing.T) string {
	quoted, _ := json.Marshal(foreign)
	return strings.ReplaceAll(scanResult(t, `"complete":true`, `"complete":false`,
		seoDone, `{"check":"seo","status":"incomplete","reason":`+string(quoted)+`,"limits":[`+string(quoted)+`]}`,
		linksDone, `{"check":"links","status":"completed","total":2,"examined":1,"limits":["1 of 2 links checked (max_links 1)",`+string(quoted)+`,"1 of 2 links checked (max_links 1) canary"]}`),
		`"category":"seo",`, `"category":"seo","rule":"seo/title",`)
}

func TestScanWithholdsUnknownReasonsAndLimits(t *testing.T) {
	text, _ := json.Marshal("# QA Scan\n\n`https://example.com/`\n\n**Coverage:** ⚠️ incomplete, 1 of 2 checks completed\n\n- seo: incomplete: " + foreign + "\n- seo: " + foreign + "\n- links: " + foreign + "\n\n## Findings\n\n- kept\n")
	excluded := strings.ReplaceAll(scanResult(t, linksDone, `{"check":"links","status":"not_run","reason":"canary"}`), `"category":"seo",`, `"category":"seo","rule":"seo/title",`)
	for name, tc := range map[string]struct {
		result string
		code   int
		args   []string
		want   []string
	}{
		"unfinished check": {foreignCoverage(t), exitIncomplete, nil, []string{"did not complete", unknownLimit, "1 of 2 links checked (max_links 1)"}},
		"violation":        {foreignCoverage(t), exitFailed, []string{"--fail-on", "low"}, []string{"did not complete", unknownLimit}},
		"excluded check":   {excluded, exitPassed, []string{"--max-links", "0"}, []string{"max_links is 0"}},
	} {
		for _, format := range []string{"markdown", "json", "issue"} {
			t.Run(name+" "+format, func(t *testing.T) {
				t.Chdir(t.TempDir())
				helperText := string(text)
				if format == "issue" {
					helperText = `"<!-- 9lives: scan incomplete; not fully checked: seo -->\n"`
				}
				fakeHelper(t, `{"version":1,"text":`+helperText+`,"result":`+tc.result+`}`, "")
				code, stdout, stderr := runScan(t, append([]string{"https://example.com/", "--checks", "seo,links", "--format", format, "--json", "scan.json", "--junit", "scan.xml", "--sarif", "scan.sarif"}, tc.args...)...)
				if code != tc.code {
					t.Fatalf("exit %d: %s", code, stderr)
				}
				scan, cases, log, raw := readReports(t)
				agree(t, scan, cases, log)
				document, _ := os.ReadFile("scan.json")
				junitText, _ := os.ReadFile("scan.xml")
				outputs := map[string]string{"JSON": string(document), "JUnit": string(junitText), "SARIF": string(raw)}
				if format != "issue" {
					outputs["stdout"] = stdout
				}
				for output, content := range outputs {
					for _, want := range tc.want {
						if !strings.Contains(content, want) {
							t.Errorf("%s does not say %q", output, want)
						}
					}
				}
				outputs["stdout"], outputs["stderr"] = stdout, stderr
				for output, content := range outputs {
					if strings.Contains(content, "canary") {
						t.Errorf("%s repeats unknown helper text:\n%s", output, content)
					}
				}
				if format == "markdown" && !strings.Contains(stdout, "\n\n## Findings\n\n- kept\n") {
					t.Errorf("the rest of the report is gone:\n%s", stdout)
				}
				validateSamples(t, []contractSample{{"scan-result", document, true}, {"sarif", raw, true}})
			})
		}
	}
}

// Everything the helper can really say passes unchanged, byte for byte.
func TestScanKeepsKnownReasonsAndLimits(t *testing.T) {
	directory := filepath.Join(contracttest.RunnerRoot(), "internal", "browsercheck", "helper")
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(directory, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	literals := func(source, pattern string, least int) []string {
		var found []string
		for _, match := range regexp.MustCompile(pattern).FindAllStringSubmatch(source, -1) {
			text := strings.ReplaceAll(match[1], "${missing.join(', ')}", "Cumulative Layout Shift, First Contentful Paint")
			text = strings.ReplaceAll(text, "${httpStatus}", "503")
			found = append(found, regexp.MustCompile(`\$\{[^}]*\}`).ReplaceAllString(text, "12"))
		}
		if len(found) < least {
			t.Fatalf("%q finds only %q in the helper", pattern, found)
		}
		return found
	}
	scan, coverage := read("scan-url.js"), read("coverage.js")
	limits := append(literals(scan, "limits: \\[['`]([^'\n]+)['`]\\]", 2), literals(scan, "limits\\.push\\(`(.+)`\\)", 3)...)
	if declared := strings.Count(scan, "limits: [") + strings.Count(scan, "limits.push("); declared != len(limits) {
		t.Errorf("the helper declares %d limits, this test reads %d", declared, len(limits))
	}
	for _, limit := range limits {
		if !coverageLimit.MatchString(limit) {
			t.Errorf("limit %q is withheld", limit)
		}
	}
	reasons := slices.Concat(literals(scan, "reason: ['`](.+)['`] \\}", 3), literals(coverage, "(?:return|reason:|\\?|:) ['`](the [^'`]+)['`]", 8))
	for _, reason := range reasons {
		if safeCoverageReason(reason) != reason {
			t.Errorf("reason %q is withheld", reason)
		}
	}
	if !strings.Contains(scan, "'"+excludedReason+"'") {
		t.Error("the helper gives another reason for an excluded check")
	}
	quoted, _ := json.Marshal(limits)
	result := json.RawMessage(scanResult(t, linksDone, `{ "check":"links","status":"completed","total":2,"examined":2,"limits":`+string(quoted)+`}`))
	if clean, _, withheld, err := safeCoverage(result); err != nil || withheld || !bytes.Equal(clean, result) {
		t.Errorf("an ordinary result changed (%v, %v): %s", withheld, err, clean)
	}
}

// The rewritten coverage section is the one the helper writes for the same
// coverage, whatever surrounds it.
func TestScanCoverageTextMatchesTheHelper(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("NINELIVES_REQUIRE_BROWSER") == "1" {
			t.Fatal(err)
		}
		t.Skip("node is not installed")
	}
	render := func(result json.RawMessage) string {
		command := exec.Command(node, "-e", `const {renderReport} = require(process.argv[1]); process.stdout.write(renderReport(JSON.parse(require('fs').readFileSync(0, 'utf8'))))`,
			filepath.Join(contracttest.RunnerRoot(), "internal", "browsercheck", "helper", "report.js"))
		command.Stdin = bytes.NewReader(result)
		output, err := command.Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(output)
	}
	raw := json.RawMessage(foreignCoverage(t))
	clean, coverage, withheld, err := safeCoverage(raw)
	if err != nil || !withheld {
		t.Fatalf("%v, withheld %v", err, withheld)
	}
	before, want := render(raw), render(clean)
	if got := coverageText(before, coverage); !strings.Contains(before, "canary") || got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// A real refused load and a real unreachable one, through the browser helper.
func TestScanOfARefusedOrUnreachablePageClaimsNothing(t *testing.T) {
	root := browserProject(t)
	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer denied.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	t.Chdir(root)
	write(t, "state.json", emptyState)
	for _, target := range []string{denied.URL, closed.URL} {
		code, _, stderr := runScan(t, target, "--allow-private-network", "--checks", "seo", "--storage-state", "state.json", "--acknowledge-private-content", "--json", "scan.json", "--junit", "scan.xml", "--sarif", "scan.sarif")
		scan, cases, log, raw := readReports(t)
		agree(t, scan, cases, log)
		if code != exitIncomplete || !scan.Scope.StorageStateProvided || strings.Contains(strings.Join(scan.Limitations, "\n")+string(raw), "was observed") {
			t.Errorf("exit %d, %q: %s", code, scan.Limitations, stderr)
		}
	}
}
