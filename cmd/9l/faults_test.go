package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/contracttest"
	"github.com/Quality-Max/9lives-runner/internal/faults"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

func recoveryFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(contracttest.RunnerRoot(), "demo", "recovery", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// recoveryApp serves one build of the demo checkout.
func recoveryApp(t *testing.T, build string) string {
	t.Helper()
	page := recoveryFile(t, build+".html")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /checkout", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
	})
	mux.HandleFunc("GET /api/cart", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `[{"name":"Blue mug"}]`) })
	mux.HandleFunc("POST /api/orders", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusCreated) })
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server.URL
}

func runFaults(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(append([]string{"faults"}, args...), &out, &errOut)
	return code, out.String(), errOut.String()
}

func decodeFaults(t *testing.T, raw string) faults.Document {
	t.Helper()
	var document faults.Document
	if err := json.Unmarshal([]byte(raw), &document); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return document
}

func TestFaultsJudgeHealthyAndBrokenRecovery(t *testing.T) {
	root := browserProject(t)
	t.Chdir(root)
	write(t, "recovery.json", string(recoveryFile(t, "recovery.json")))
	var samples []contractSample
	for _, tc := range []struct {
		build   string
		exit    int
		verdict scanresult.Verdict
	}{{"healthy", exitPassed, scanPass}, {"broken", exitFailed, scanFail}} {
		repro, report := tc.build+".spec.ts", tc.build+".xml"
		code, stdout, stderr := runFaults(t, recoveryApp(t, tc.build), "--scenarios", "recovery.json", "--allow-private-network", "--format", "json", "--junit", report, "--repro", repro)
		document := decodeFaults(t, stdout)
		if code != tc.exit || document.Verdict != tc.verdict {
			t.Fatalf("%s: exit %d, %s: %s", tc.build, code, document.Verdict, stderr)
		}
		for _, scenario := range document.Scenarios {
			if scenario.Verdict != tc.verdict || scenario.Requests.Injected == 0 {
				t.Errorf("%s: %s is %s with %d injection(s)", tc.build, scenario.Name, scenario.Verdict, scenario.Requests.Injected)
			}
		}
		if strings.Contains(stdout, "buyer@example.com") {
			t.Errorf("%s: the result repeats a typed value", tc.build)
		}
		var cases junitFile
		data, _ := os.ReadFile(report)
		if err := xml.Unmarshal(data, &cases); err != nil || cases.Tests != 4 || cases.Failures != document.Summary.Failed || cases.Errors != 0 {
			t.Errorf("%s: JUnit %+v, %v", tc.build, cases, err)
		}
		if _, err := os.Stat(repro); (err == nil) != (tc.verdict == scanFail) || (document.Repro == repro) != (tc.verdict == scanFail) {
			t.Errorf("%s: reproduction %q, %v", tc.build, document.Repro, err)
		}
		samples = append(samples, contractSample{"fault-result", json.RawMessage(stdout), true})
	}
	t.Run("schema", func(t *testing.T) { validateSamples(t, samples) })
}

func TestFaultsWithoutEvidenceNeverPass(t *testing.T) {
	root := browserProject(t)
	t.Chdir(root)
	origin := recoveryApp(t, "healthy")
	expect := `"expect":[{"target":{"role":"heading"},"state":"visible"}],"timeoutMs":300}`
	unmatched := `{"name":"unmatched","page":"/checkout","fault":{"kind":"abort","method":"GET","path":"/api/none"},` + expect
	missing := `{"name":"missing page","page":"/none","fault":{"kind":"abort","method":"GET","path":"/api/cart"},` + expect
	matched := `{"name":"matched","page":"/checkout","fault":{"kind":"abort","method":"GET","path":"/api/cart"},` + expect
	write(t, "some.json", `{"version":1,"scenarios":[`+unmatched+`,`+missing+`,`+matched+`]}`)

	code, stdout, _ := runFaults(t, origin, "--scenarios", "some.json", "--allow-private-network", "--format", "json", "--junit", "some.xml")
	document := decodeFaults(t, stdout)
	if code != exitIncomplete || document.Verdict != scanIncomplete || document.Summary != (faults.Summary{Declared: 3, Passed: 1, Incomplete: 2}) {
		t.Fatalf("exit %d, %+v", code, document)
	}
	for index, reason := range []string{"no request received the fault", "HTTP 404"} {
		if !strings.Contains(document.Scenarios[index].Reasons[0], reason) {
			t.Errorf("reasons %q", document.Scenarios[index].Reasons)
		}
	}
	var cases junitFile
	data, _ := os.ReadFile("some.xml")
	if err := xml.Unmarshal(data, &cases); err != nil || cases.Errors != 2 || cases.Failures != 0 {
		t.Errorf("JUnit %+v, %v", cases, err)
	}

	for name, args := range map[string][]string{
		"no consent for loopback": {origin, "--scenarios", "some.json"},
		"time limit":              {origin, "--scenarios", "some.json", "--allow-private-network", "--timeout", "1ms"},
	} {
		code, stdout, stderr := runFaults(t, append(args, "--format", "json")...)
		document := decodeFaults(t, stdout)
		if code != exitIncomplete || document.Summary.Incomplete != 3 {
			t.Errorf("%s: exit %d, %+v: %s", name, code, document.Summary, stderr)
		}
	}
}

// A held request is still waiting when the command is cancelled.
func TestCancelledFaultsAreIncomplete(t *testing.T) {
	root := browserProject(t)
	t.Chdir(root)
	scenario := func(name string) string {
		return `{"name":"` + name + `","page":"/checkout","fault":{"kind":"delay","method":"GET","path":"/api/cart","delayMs":30000},"expect":[{"target":{"role":"heading"},"state":"visible"}]}`
	}
	file, err := faults.Parse([]byte(`{"version":1,"scenarios":[` + scenario("held") + `,` + scenario("next") + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	timer := time.AfterFunc(2*time.Second, cancel)
	defer timer.Stop()
	started := time.Now()
	results := runScenarios(ctx, file, root, recoveryApp(t, "healthy"), scanresult.Viewport{Width: 800, Height: 600}, true, time.Minute, io.Discard)
	if elapsed := time.Since(started); elapsed > 20*time.Second {
		t.Errorf("cancellation took %s", elapsed)
	}
	for index, reason := range []string{"the command was cancelled", "not run: the command was cancelled"} {
		if results[index].Verdict != scanIncomplete || results[index].Reasons[0] != reason {
			t.Errorf("scenario %d: %s %q", index, results[index].Verdict, results[index].Reasons)
		}
	}
}

func TestFaultsArgumentsAreRefusedBeforeABrowserStarts(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", "")
	content := string(recoveryFile(t, "recovery.json"))
	write(t, "recovery.json", content)
	write(t, "bad.json", `{"version":1,"scenarios":[]}`)
	write(t, "taken.spec.ts", "kept")
	const origin = "http://localhost:1"
	for name, args := range map[string][]string{
		"no scenarios":        {origin},
		"no origin":           {"--scenarios", "recovery.json"},
		"origin with a path":  {origin + "/checkout", "--scenarios", "recovery.json"},
		"credentials":         {"http://user:pass@localhost:1", "--scenarios", "recovery.json"},
		"other scheme":        {"ws://localhost:1", "--scenarios", "recovery.json"},
		"missing file":        {origin, "--scenarios", "none.json"},
		"directory":           {origin, "--scenarios", "."},
		"invalid file":        {origin, "--scenarios", "bad.json"},
		"format":              {origin, "--scenarios", "recovery.json", "--format", "xml"},
		"viewport":            {origin, "--scenarios", "recovery.json", "--viewport", "1x1"},
		"timeout":             {origin, "--scenarios", "recovery.json", "--timeout", "0s"},
		"empty junit":         {origin, "--scenarios", "recovery.json", "--junit", ""},
		"out is the input":    {origin, "--scenarios", "recovery.json", "--out", "./recovery.json"},
		"same outputs":        {origin, "--scenarios", "recovery.json", "--out", "a.xml", "--junit", "a.xml"},
		"repro exists":        {origin, "--scenarios", "recovery.json", "--repro", "taken.spec.ts"},
		"repro escapes":       {origin, "--scenarios", "recovery.json", "--repro", "../a.spec.ts"},
		"repro is not a spec": {origin, "--scenarios", "recovery.json", "--repro", "a.ts"},
	} {
		if code, stdout, stderr := runFaults(t, args...); code != exitUsage || stdout != "" || strings.Contains(stderr, "user:pass") {
			t.Errorf("%s: exit %d: %s%s", name, code, stdout, stderr)
		}
	}
	for path, want := range map[string]string{"recovery.json": content, "taken.spec.ts": "kept"} {
		if data, _ := os.ReadFile(path); string(data) != want {
			t.Errorf("%s changed", path)
		}
	}
	// Without Node nothing is established either.
	if code, stdout, _ := runFaults(t, origin, "--scenarios", "recovery.json"); code != exitIncomplete || !strings.Contains(stdout, "**Result: INCOMPLETE**") {
		t.Errorf("without Node: exit %d", code)
	}
}

func TestFaultSchemasBindTheVerdictToItsEvidence(t *testing.T) {
	input := recoveryFile(t, "recovery.json")
	file, err := faults.Parse(input)
	if err != nil {
		t.Fatal(err)
	}
	scenario := file.Scenarios[1]
	judge := func(observed string) faults.Result {
		return scenario.Judge(json.RawMessage(`{"page":{"httpStatus":200},"stepsCompleted":1,"requests":{"matched":1,"injected":1,"passedThrough":0,"afterLift":0,"samples":[{"method":"POST","url":"http://localhost/api/orders","resourceType":"fetch","outcome":"injected"}]},"observed":["` + observed + `"],"notes":{"pageErrors":1,"noText":false}}`))
	}
	encode := func(results ...faults.Result) string {
		raw, err := json.Marshal(faults.NewDocument(scanresult.Tool{Name: "9l", Version: version, BrowserCheckProtocol: 1}, "http://localhost", scanresult.Viewport{Width: 800, Height: 600}, results))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	pass, fail := encode(judge("visible")), encode(judge("absent"), judge("visible"))
	samples := []contractSample{
		{"fault-scenarios", input, true},
		{"fault-scenarios", json.RawMessage(strings.Replace(string(input), `"kind": "status"`, `"kind": "stutas"`, 1)), false},
		{"fault-result", json.RawMessage(pass), true},
		{"fault-result", json.RawMessage(fail), true},
		{"fault-result", json.RawMessage(encode(scenario.Incomplete("stopped"))), true},
	}
	for _, edit := range [][3]string{
		{pass, `"injected":1`, `"injected":0`}, {pass, `"status":"met"`, `"status":"unknown"`},
		{pass, `"verdict":"PASS","summary"`, `"verdict":"FAIL","summary"`}, {fail, `"status":"unmet"`, `"status":"met"`},
		{encode(scenario.Incomplete("stopped")), `"verdict":"INCOMPLETE"`, `"verdict":"PASS"`},
	} {
		changed := strings.Replace(edit[0], edit[1], edit[2], 1)
		if changed == edit[0] {
			t.Fatalf("%q was not found", edit[1])
		}
		samples = append(samples, contractSample{"fault-result", json.RawMessage(changed), false})
	}
	validateSamples(t, samples)
}

func TestFaultsDiscoveryCases(t *testing.T) {
	repository := contracttest.RunnerRoot()
	data, err := os.ReadFile(filepath.Join(repository, "testdata", "discovery", "faults.json"))
	if err != nil {
		t.Fatal(err)
	}
	var suite struct {
		Cases []struct {
			Intent, Document, Command, Build, Verdict string
			Exit                                      int
		}
	}
	if err := json.Unmarshal(data, &suite); err != nil || len(suite.Cases) == 0 {
		t.Fatalf("cases: %v", err)
	}
	for _, tc := range suite.Cases {
		document, err := os.ReadFile(filepath.Join(repository, filepath.FromSlash(tc.Document)))
		if err != nil || !strings.Contains(string(document), strings.Replace(tc.Command, "<origin>", "http://localhost:3000", 1)+"\n") {
			t.Errorf("%s: %s does not show %q", tc.Intent, tc.Document, tc.Command)
		}
	}
	t.Chdir(browserProject(t))
	write(t, "recovery.json", string(recoveryFile(t, "recovery.json")))
	origins := map[string]string{"healthy": recoveryApp(t, "healthy"), "broken": recoveryApp(t, "broken")}
	for _, tc := range suite.Cases {
		args := strings.Fields(strings.Replace(tc.Command, "<origin>", origins[tc.Build], 1))[2:]
		if code, stdout, stderr := runFaults(t, args...); code != tc.Exit || !strings.Contains(stdout, "**Result: "+tc.Verdict+"**") {
			t.Errorf("%s: exit %d: %s", tc.Intent, code, stderr)
		}
	}
}
