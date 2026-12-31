package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/browsercheck"
	"github.com/Quality-Max/9lives-runner/internal/contracttest"
	"github.com/Quality-Max/9lives-runner/internal/report/junit"
	"github.com/Quality-Max/9lives-runner/internal/report/sarif"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

// What a consumer that knows only the format reads from each file.
type junitFile struct {
	Tests    int `xml:"tests,attr"`
	Failures int `xml:"failures,attr"`
	Errors   int `xml:"errors,attr"`
	Skipped  int `xml:"skipped,attr"`
	Suites   []struct {
		Name  string `xml:"name,attr"`
		Cases []struct {
			Name    string    `xml:"name,attr"`
			Failure *struct{} `xml:"failure"`
			Error   *struct {
				Message string `xml:"message,attr"`
			} `xml:"error"`
			Skipped *struct {
				Message string `xml:"message,attr"`
			} `xml:"skipped"`
			SystemOut string `xml:"system-out"`
		} `xml:"testcase"`
	} `xml:"testsuite"`
}

type sarifFile struct {
	Version string
	Runs    []struct {
		Tool struct {
			Driver struct {
				Name, Version string
				Rules         []struct{ ID string }
			}
		}
		Invocations []struct {
			ExecutionSuccessful        bool
			ToolExecutionNotifications []struct {
				Level      string
				Properties struct{ Check, Status string }
			}
		}
		Results []struct {
			RuleID              string
			RuleIndex           int
			Level               string
			PartialFingerprints map[string]string
			BaselineState       string
			Locations           []map[string]any
			Properties          struct{ ViolatesPolicy bool }
		}
		Properties struct {
			Verdict string
			Summary scanresult.Summary
		}
	}
}

func readReports(t *testing.T) (scanresult.Document, junitFile, sarifFile, []byte) {
	t.Helper()
	read := func(name string) []byte {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	document, err := scanresult.Decode(read("scan.json"))
	if err != nil {
		t.Fatalf("%v: %s", err, read("scan.json"))
	}
	var cases junitFile
	if err := xml.Unmarshal(read("scan.xml"), &cases); err != nil {
		t.Fatal(err)
	}
	var log sarifFile
	raw := read("scan.sarif")
	if err := json.Unmarshal(raw, &log); err != nil || len(log.Runs) != 1 || len(log.Runs[0].Invocations) != 1 {
		t.Fatalf("%v: %s", err, raw)
	}
	return document, cases, log, raw
}

// agree checks that the three files of one scan state the same verdict,
// checks, findings and movement.
func agree(t *testing.T, scan scanresult.Document, cases junitFile, log sarifFile) {
	t.Helper()
	run := log.Runs[0]
	if run.Properties.Verdict != string(scan.Verdict) || fmt.Sprint(run.Properties.Summary.Checks) != fmt.Sprint(scan.Summary.Checks) || run.Tool.Driver.Version != scan.Tool.Version {
		t.Errorf("SARIF properties %+v, scan %s %+v", run.Properties, scan.Verdict, scan.Summary)
	}
	if run.Invocations[0].ExecutionSuccessful != (scan.Coverage.Complete && scan.Verdict != scanIncomplete) {
		t.Errorf("executionSuccessful %v for %s, coverage %+v", run.Invocations[0].ExecutionSuccessful, scan.Verdict, scan.Coverage)
	}
	if (cases.Failures > 0) != (scan.Verdict == scanFail) || (scan.Verdict == scanPass && cases.Errors > 0) || (scan.Verdict == scanIncomplete && cases.Errors == 0) {
		t.Errorf("%s with %d failure(s) and %d error(s)", scan.Verdict, cases.Failures, cases.Errors)
	}
	for _, check := range scan.Coverage.Checks {
		notified := ""
		for _, each := range run.Invocations[0].ToolExecutionNotifications {
			if each.Properties.Check == check.Check && notified != "error" {
				notified = each.Level
			}
		}
		found := false
		for _, suite := range cases.Suites {
			if suite.Name != "9l scan "+check.Check {
				continue
			}
			found = true
			first := suite.Cases[0]
			if (first.Error != nil) != (check.Status == scanresult.Unfinished) || (check.Status == scanresult.NotRun && first.Skipped == nil) || first.Failure != nil {
				t.Errorf("%s is %s, testcase %+v", check.Check, check.Status, first)
			}
		}
		if !found || (notified == "error") != (check.Status == scanresult.Unfinished) || (check.Status == scanresult.NotRun && notified != "note") {
			t.Errorf("%s is %s: JUnit suite %v, SARIF notification %q", check.Check, check.Status, found, notified)
		}
	}
	var findings []scanresult.Finding
	if scan.Findings != nil {
		findings = *scan.Findings
	}
	if len(run.Results) != len(findings) {
		t.Fatalf("%d SARIF results for %d findings", len(run.Results), len(findings))
	}
	states := map[scanresult.Movement]string{scanresult.New: "new", scanresult.Accepted: "unchanged"}
	for index, finding := range findings {
		result := run.Results[index]
		if result.RuleID != finding.Rule || run.Tool.Driver.Rules[result.RuleIndex].ID != finding.Rule || result.PartialFingerprints[sarif.FingerprintName] != finding.ID ||
			result.BaselineState != states[scan.Movement(finding.ID)] || result.Properties.ViolatesPolicy != scan.Violates(finding.ID) || result.RuleID == finding.ID {
			t.Errorf("finding %+v, SARIF %+v", finding, result)
		}
		for _, location := range result.Locations {
			if len(location) != 1 || location["logicalLocations"] == nil {
				t.Errorf("a runtime finding claims a source location: %v", location)
			}
		}
		failures, listed := 0, 0
		for _, suite := range cases.Suites {
			listed += strings.Count(suite.Cases[0].SystemOut, " "+finding.ID+":")
			for _, each := range suite.Cases {
				if each.Failure != nil && strings.HasSuffix(each.Name, "["+finding.ID+"]") {
					failures++
				}
			}
		}
		if violates := scan.Violates(finding.ID); failures+listed != 1 || (failures == 1) != violates {
			t.Errorf("finding %s violates: %v; %d JUnit failure(s), listed %d time(s)", finding.ID, violates, failures, listed)
		}
	}
}

type contractSample struct {
	Schema   string          `json:"schema"`
	Document json.RawMessage `json:"document"`
	Valid    bool            `json:"valid"`
}

// validateSamples checks documents with an independent JSON Schema validator.
func validateSamples(t *testing.T, samples []contractSample) {
	t.Helper()
	python := contracttest.Python(t, "jsonschema")
	input, err := json.Marshal(samples)
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(python, filepath.Join(contracttest.RunnerRoot(), "scripts", "validate-cli-contracts.py"))
	command.Stdin = bytes.NewReader(input)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
}

func TestScanReportsAgreeAcrossFormats(t *testing.T) {
	root := browserProject(t)
	server := scanPolicyServer(t)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	t.Chdir(root)
	for name, page := range map[string]string{"clean.json": "/clean", "broken.json": "/broken", "links.json": "/links"} {
		if code, _, stderr := runScan(t, server+page, "--allow-private-network", "--checks", "seo,console,security_headers,links", "--json", name); code != exitPassed {
			t.Fatalf("baseline %s: exit %d: %s", name, code, stderr)
		}
	}
	var samples []contractSample
	for _, tc := range []struct {
		name, url, args string
		code            int
		counts          [4]int // JUnit tests, failures, errors, skipped
		movement        string // new, accepted, fixed, not compared
	}{
		{"no policy", server + "/broken", "--checks seo,console", exitPassed, [4]int{2, 0, 0, 0}, ""},
		{"new finding", server + "/broken", "--checks seo,console --baseline clean.json --fail-on-new", exitFailed, [4]int{3, 1, 0, 0}, "1 0 0 4"},
		{"accepted finding", server + "/broken", "--checks seo,console --baseline broken.json --fail-on-new", exitPassed, [4]int{2, 0, 0, 0}, "0 1 0 4"},
		{"accepted finding over the threshold", server + "/broken", "--checks seo,console --baseline broken.json --fail-on-new --fail-on high", exitFailed, [4]int{3, 1, 0, 0}, "0 1 0 4"},
		{"fixed finding", server + "/clean", "--checks seo,console,security_headers --baseline broken.json --fail-on-new", exitPassed, [4]int{3, 0, 0, 0}, "0 4 1 0"},
		{"links beyond the limit are not fixed", server + "/links", "--checks links --max-links 1 --baseline links.json --fail-on-new", exitPassed, [4]int{1, 0, 0, 0}, "0 0 0 5"},
		{"unfinished check", server + "/partial", "--checks accessibility,seo", exitIncomplete, [4]int{2, 0, 1, 0}, ""},
		{"violation next to an unfinished check", server + "/partial-broken", "--checks accessibility,console --fail-on high", exitFailed, [4]int{3, 1, 1, 0}, ""},
		{"error page", server + "/unavailable", "--checks seo,security_headers --fail-on low", exitIncomplete, [4]int{2, 0, 2, 0}, ""},
		{"excluded check", server + "/links", "--checks links,seo --max-links 0", exitPassed, [4]int{2, 0, 0, 1}, ""},
		{"nothing ran", server + "/links", "--checks links --max-links 0", exitIncomplete, [4]int{2, 0, 1, 1}, ""},
		{"inapplicable check", server + "/clean", "--checks mixed_content,seo", exitPassed, [4]int{2, 0, 0, 1}, ""},
		{"no result", closed.URL + "/?token=canary", "--checks seo,links", exitIncomplete, [4]int{2, 0, 2, 0}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{tc.url, "--allow-private-network", "--json", "scan.json", "--junit", "scan.xml", "--sarif", "scan.sarif"}, strings.Fields(tc.args)...)
			code, stdout, stderr := runScan(t, args...)
			scan, cases, log, raw := readReports(t)
			if code != tc.code || decisionExit(scan) != tc.code || !strings.Contains(stdout, "**Result: "+string(scan.Verdict)+"**") {
				t.Fatalf("exit %d, %s: %s\n%s", code, scan.Verdict, stderr, stdout)
			}
			if got := [4]int{cases.Tests, cases.Failures, cases.Errors, cases.Skipped}; got != tc.counts {
				t.Errorf("JUnit counts %v, want %v", got, tc.counts)
			}
			movement := ""
			if counts := scan.Summary.Findings; counts != nil && counts.New != nil {
				movement = fmt.Sprint(*counts.New, *counts.Accepted, *counts.Fixed, *counts.NotCompared)
			}
			if movement != tc.movement {
				t.Errorf("movement %q, want %q", movement, tc.movement)
			}
			agree(t, scan, cases, log)
			document, _ := os.ReadFile("scan.json")
			junitText, _ := os.ReadFile("scan.xml")
			if strings.Contains(string(document)+string(junitText)+string(raw)+stdout, "canary") {
				t.Error("a report repeats a query value or the page's error text")
			}
			// The files are functions of the JSON result.
			again, err := junit.RenderScan(scan)
			if err != nil || !bytes.Equal(again, junitText) {
				t.Errorf("JUnit differs when rendered again: %v", err)
			}
			if again, err = sarif.Render(scan); err != nil || !bytes.Equal(again, raw) {
				t.Errorf("SARIF differs when rendered again: %v", err)
			}
			samples = append(samples, contractSample{"scan-result", document, true}, contractSample{"sarif", raw, true})
		})
	}
	validateSamples(t, samples)
}

func decisionExit(scan scanresult.Document) int {
	return scanDecision{Decision: scan.Decision}.exitCode()
}

// failedScan is a FAIL document as the CLI writes it, without a browser.
func failedScan(t *testing.T, result string) (scanresult.Document, json.RawMessage) {
	t.Helper()
	result = strings.ReplaceAll(result, `"category":"seo",`, `"category":"seo","rule":"seo/title",`)
	decision := decideScan(scanPolicy{FailOnNew: true}, []string{"seo", "links"}, false, json.RawMessage(result))
	document, response, err := decision.document(scanArguments{Baseline: json.RawMessage(`{}`)}.scope(), browsercheck.Response{Result: json.RawMessage(result)})
	if err != nil || document.Verdict != scanFail {
		t.Fatalf("%v: %+v", err, decision)
	}
	return document, response.Result
}

func TestScanSchemasRefuseInvalidDocuments(t *testing.T) {
	document, raw := failedScan(t, scanResult(t))
	log, err := sarif.Render(document)
	if err != nil {
		t.Fatal(err)
	}
	empty, emptyRaw := incompleteScan(scanPolicy{}, []string{"seo"}, "the scan was cancelled").emptyDocument(scanArguments{}.scope(), "https://user:pass@example.com/?q=1#f")
	if empty.URL != "https://example.com/" {
		t.Fatalf("url %q", empty.URL)
	}
	samples := []contractSample{{"scan-result", raw, true}, {"scan-result", emptyRaw, true}, {"sarif", log, true}}
	mutate := func(schema string, source []byte, edits map[string]func(map[string]any)) {
		for name, edit := range edits {
			var value map[string]any
			if err := json.Unmarshal(source, &value); err != nil {
				t.Fatal(err)
			}
			edit(value)
			changed, _ := json.Marshal(value)
			samples = append(samples, contractSample{schema, changed, false})
			if schema == "scan-result" {
				if _, err := scanresult.Decode(changed); err == nil {
					t.Errorf("%s: the engine reads a document its schema refuses", name)
				}
			}
		}
	}
	at := func(value map[string]any, path ...string) map[string]any {
		for _, name := range path {
			if list, ok := value[name].([]any); ok {
				value = list[0].(map[string]any)
			} else {
				value = value[name].(map[string]any)
			}
		}
		return value
	}
	mutate("scan-result", raw, map[string]func(map[string]any){
		"version":              func(v map[string]any) { v["version"] = 2 },
		"no version":           func(v map[string]any) { delete(v, "version") },
		"no verdict":           func(v map[string]any) { delete(v, "verdict") },
		"verdict":              func(v map[string]any) { v["verdict"] = "pass" },
		"PASS over a finding":  func(v map[string]any) { v["verdict"] = "PASS" },
		"no reasons":           func(v map[string]any) { delete(v, "verdictReasons") },
		"no violations":        func(v map[string]any) { delete(at(v, "policy"), "violations") },
		"no findings":          func(v map[string]any) { delete(v, "findings") },
		"null findings":        func(v map[string]any) { v["findings"] = nil },
		"no score":             func(v map[string]any) { delete(v, "score") },
		"no coverage":          func(v map[string]any) { delete(v, "coverage") },
		"no tool version":      func(v map[string]any) { delete(at(v, "tool"), "version") },
		"no limitations":       func(v map[string]any) { delete(v, "limitations") },
		"check status":         func(v map[string]any) { at(v, "coverage", "checks")["status"] = "skipped" },
		"severity":             func(v map[string]any) { at(v, "findings")["severity"] = "blocker" },
		"finding without id":   func(v map[string]any) { delete(at(v, "findings"), "id") },
		"finding without rule": func(v map[string]any) { delete(at(v, "findings"), "rule") },
		"unknown member":       func(v map[string]any) { v["accepted"] = 1 },
		"unknown finding line": func(v map[string]any) { at(v, "findings")["line"] = 1 },
		"text count":           func(v map[string]any) { at(v, "summary", "checks")["completed"] = "two" },
	})
	mutate("sarif", log, map[string]func(map[string]any){
		"no runs":          func(v map[string]any) { delete(v, "runs") },
		"version":          func(v map[string]any) { v["version"] = "2.0.0" },
		"no driver name":   func(v map[string]any) { delete(at(v, "runs", "tool", "driver"), "name") },
		"no message":       func(v map[string]any) { delete(at(v, "runs", "results"), "message") },
		"level":            func(v map[string]any) { at(v, "runs", "results")["level"] = "high" },
		"baseline state":   func(v map[string]any) { at(v, "runs", "results")["baselineState"] = "accepted" },
		"no success state": func(v map[string]any) { delete(at(v, "runs", "invocations"), "executionSuccessful") },
	})
	validateSamples(t, samples)
}

// Whatever text a page puts into a finding, the files stay well formed and
// hold no credential or control character.
func TestScanReportsSanitizePageText(t *testing.T) {
	hostile, _ := json.Marshal("]]></failure><testcase name=\"x\"/> \x1b[31mred\x07 https://user:hunter2canary@example.com/ Authorization: Bearer canarycanarycanary\n\u2028end " + strings.Repeat("é", 4000))
	document, _ := failedScan(t, scanResult(t, `"message":"m"`, `"message":`+string(hostile), `"message":"m"`, `"message":`+string(hostile)))
	xmlText, err := junit.RenderScan(document)
	if err != nil {
		t.Fatal(err)
	}
	log, err := sarif.Render(document)
	if err != nil {
		t.Fatal(err)
	}
	var cases junitFile
	if err := xml.Unmarshal(xmlText, &cases); err != nil || cases.Tests != 3 || cases.Failures != 1 || !strings.HasSuffix(cases.Suites[0].Cases[1].Name, "[a1]") {
		t.Fatalf("%v: %+v", err, cases)
	}
	for name, output := range map[string][]byte{"JUnit": xmlText, "SARIF": log} {
		if bytes.Contains(output, []byte("canary")) || bytes.ContainsAny(output, "\x1b\x07") || bytes.Contains(output, []byte(`\u001b`)) || len(output) > 32<<10 {
			t.Errorf("%s (%d bytes) repeats a credential or a control character, or is not bounded", name, len(output))
		}
	}
	validateSamples(t, []contractSample{{"sarif", log, true}})
}

func TestScanReportFilesAreCheckedBeforeABrowserStarts(t *testing.T) {
	t.Chdir(t.TempDir())
	fakeHelper(t, `{"version":1,"error":"the browser must not start"}`, "")
	if err := os.WriteFile("accepted.json", []byte(`{"findings":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("directory", 0o700); err != nil {
		t.Fatal(err)
	}
	for args, want := range map[string]string{
		"--junit=":                                       "--junit needs the path",
		"--sarif directory":                              "--sarif names a directory",
		"--json accepted.json/x.json":                    "--json names a file below something that is not a directory",
		"--junit a.xml --sarif ./a.xml":                  "--junit and --sarif name the same file",
		"--json a.json --out a.json":                     "--out and --json name the same file",
		"--junit same --json new/../same":                "--json and --junit name the same file",
		"--baseline accepted.json --junit accepted.json": "--junit names the baseline",
	} {
		code, stdout, stderr := runScan(t, append([]string{"https://example.com/"}, strings.Fields(args)...)...)
		if code != exitUsage || stdout != "" || !strings.Contains(stderr, want) {
			t.Errorf("%s: exit %d, %q %q", args, code, stdout, stderr)
		}
	}
	names := []string{}
	entries, _ := os.ReadDir(".")
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Equal(names, []string{"accepted.json", "directory"}) {
		t.Errorf("refused scans left %v", names)
	}
}

// A scan that proved nothing overwrites an earlier report, never its baseline.
func TestScanReportFilesOfAnIncompleteScan(t *testing.T) {
	t.Chdir(t.TempDir())
	accepted := []byte(scanResult(t))
	for name, data := range map[string][]byte{"accepted.json": accepted, "scan.xml": []byte("<testsuites/>"), "scan.sarif": []byte("{}")} {
		if err := os.WriteFile(name, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fakeHelper(t, `{"version":1,"error":"Target could not be reached."}`, "")
	code, _, stderr := runScan(t, "https://example.com/", "--checks", "seo", "--baseline", "accepted.json", "--json", "accepted.json", "--junit", "scan.xml", "--sarif", "scan.sarif")
	after, _ := os.ReadFile("accepted.json")
	xmlText, _ := os.ReadFile("scan.xml")
	log, _ := os.ReadFile("scan.sarif")
	if code != exitIncomplete || !bytes.Equal(after, accepted) || !strings.Contains(stderr, "--json names the baseline, which an incomplete scan does not replace") ||
		!bytes.Contains(xmlText, []byte("<error")) || !bytes.Contains(log, []byte(`"executionSuccessful": false`)) {
		t.Fatalf("exit %d: %s\n%s\n%s", code, stderr, xmlText, log)
	}
}

// A finding the contract does not describe is not reported as if it were.
func TestScanWithAnUndocumentedFindingIsIncomplete(t *testing.T) {
	for name, edit := range map[string]string{"no rule": `"category":"seo",`, "unlisted rule": `"category":"seo","rule":"seo/invented",`, "source line": `"category":"seo","rule":"seo/title","line":3,`} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			fakeHelper(t, `{"version":1,"text":"# QA Scan\n\nall good\n","result":`+strings.ReplaceAll(scanResult(t), `"category":"seo",`, edit)+`}`, "")
			code, stdout, _ := runScan(t, "https://example.com/", "--checks", "seo,links", "--json", "scan.json")
			data, _ := os.ReadFile("scan.json")
			document, err := scanresult.Decode(data)
			if code != exitIncomplete || err != nil || document.Verdict != scanIncomplete || document.Findings != nil || strings.Contains(stdout, "all good") {
				t.Fatalf("exit %d, %v: %s\n%s", code, err, data, stdout)
			}
		})
	}
}

// The scope states the browser helper's defaults, so they must be the same.
func TestScanScopeStatesTheHelperDefaults(t *testing.T) {
	helper, err := os.ReadFile(filepath.Join(contracttest.RunnerRoot(), "internal", "browsercheck", "helper", "common.js"))
	if err != nil || !strings.Contains(string(helper), fmt.Sprintf("DEFAULT_VIEWPORT = { width: %d, height: %d }", defaultViewportWidth, defaultViewportHeight)) {
		t.Fatalf("default viewport: %v", err)
	}
	limit, bytesLimit := 7, 1000
	scope := scanArguments{MaxLinks: &limit, WeightBudget: &weightBudget{TotalBytes: &bytesLimit}, pageArguments: pageArguments{Viewport: &browserViewport{Width: 390, Height: 844}, StorageStatePath: "state.json"}}.scope()
	if scope.MaxLinks != 7 || scope.Viewport.Width != 390 || !scope.StorageStateProvided || scope.BaselineProvided || fmt.Sprint(scope.WeightBudget) != "map[total_bytes:1000]" {
		t.Fatalf("%+v", scope)
	}
}
