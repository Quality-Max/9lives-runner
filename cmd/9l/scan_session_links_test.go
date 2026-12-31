package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/browsercheck"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

// A scan with a stored session requests links as that user, so only a caller
// who names the check gets them. A default scan says that it left them out, and
// never calls a broken link of its baseline fixed.
func TestSessionLinksNeedConsent(t *testing.T) {
	root := browserProject(t)
	t.Chdir(root)
	write(t, "state.json", emptyState)
	var mu sync.Mutex
	probed := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(scanPageHead + `<a href="/neutral">Neutral</a></body></html>`))
		case "/neutral":
			mu.Lock()
			probed++
			mu.Unlock()
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(server.Close)
	requests := func() int {
		mu.Lock()
		defer mu.Unlock()
		count := probed
		probed = 0
		return count
	}
	scan := func(t *testing.T, want int, args ...string) (scanresult.Document, string) {
		t.Helper()
		requests()
		code, stdout, stderr := runScan(t, append([]string{server.URL + "/", "--allow-private-network", "--storage-state", "state.json",
			"--acknowledge-private-content", "--auth-context", "member", "--json", "scan.json"}, args...)...)
		if code != want {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		document, _ := readScan(t, "scan.json")
		return document, stdout
	}
	links := func(document scanresult.Document) scanresult.Check {
		index := slices.IndexFunc(document.Coverage.Checks, func(check scanresult.Check) bool { return check.Check == "links" })
		if index < 0 {
			t.Fatal("links are not accounted for")
		}
		return document.Coverage.Checks[index]
	}

	document, stdout := scan(t, exitPassed, "--junit", "scan.xml", "--sarif", "scan.sarif")
	if count := requests(); count != 0 {
		t.Fatalf("a default session scan requested the link %d times", count)
	}
	if check := links(document); check.Status != scanresult.NotRun || check.Reason != sessionLinksReason {
		t.Fatalf("%+v", check)
	}
	if document.Comparison.Context.Settings.MaxLinks != nil || !slices.Contains(document.Limitations, "links: not run, "+sessionLinksReason) {
		t.Fatalf("limitations %q", document.Limitations)
	}
	junitText, _ := os.ReadFile("scan.xml")
	sarifText, _ := os.ReadFile("scan.sarif")
	for name, text := range map[string]string{"Markdown": stdout, "JUnit": string(junitText), "SARIF": string(sarifText)} {
		if !strings.Contains(text, sessionLinksReason) {
			t.Errorf("%s does not say why links were left out", name)
		}
	}

	// Two default scans left the same check out, so they compare.
	write(t, "default.json", readText(t, "scan.json"))
	scan(t, exitPassed, "--baseline", "default.json", "--fail-on-new")

	// Named, the link is checked, also next to every other check.
	document, _ = scan(t, exitPassed, "--checks", strings.Join(browsercheck.Checks, ","))
	if count := requests(); count == 0 || links(document).Status != scanresult.Completed || document.Summary.Findings.Total == 0 {
		t.Fatalf("requested %d times, %+v", count, document.Summary)
	}
	checked := readText(t, "scan.json")
	write(t, "checked.json", checked)
	document, _ = scan(t, exitIncomplete, "--baseline", "checked.json", "--out", "checked.json", "--format", "json", "--fail-on-new")
	if count := requests(); count != 0 {
		t.Fatalf("a baseline with links made a default scan request the link %d times", count)
	}
	counts := document.Summary.Findings
	if counts.Fixed == nil || *counts.Fixed != 0 || *counts.NotCompared != 1 || !slices.Contains(document.Reasons, "comparison: links: in the baseline, not run now") {
		t.Fatalf("%+v, %q", counts, document.Reasons)
	}
	if readText(t, "checked.json") != checked {
		t.Fatal("a scan without links replaced a baseline with them")
	}
	document, _ = scan(t, exitPassed, "--checks", "links,seo", "--max-links", "0")
	if count := requests(); count != 0 || links(document).Reason != excludedReason {
		t.Fatalf("requested %d times, %+v", count, links(document))
	}

	h := startMCP(t, root)
	arguments := map[string]any{"url": server.URL + "/", "allow_private_network": true, "storage_state_path": "state.json", "acknowledge_private_content": true, "auth_context": "member"}
	result, isError := h.toolCall(t, 1, "scan_url", arguments)
	if count := requests(); isError || count != 0 || !strings.Contains(encodeJSON(t, result["coverage"]), sessionLinksReason) {
		t.Fatalf("scan_url requested the link %d times: %v", count, result["coverage"])
	}
	arguments["checks"] = []string{"links"}
	result, isError = h.toolCall(t, 2, "scan_url", arguments)
	if count := requests(); isError || count == 0 || !strings.Contains(encodeJSON(t, result["findings"]), "links/http-error") {
		t.Fatalf("scan_url with links requested the link %d times: %v", count, result["findings"])
	}
}

func readText(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func encodeJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
