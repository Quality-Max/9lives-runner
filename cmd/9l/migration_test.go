package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The fixtures in testdata/qmax-mcp-0.9.2 were recorded from the version
// used in docs/migrate-from-qmax-mcp.md.
// tools.json from its tools/list, scan.json from its scan of browserFixture.
const retiredFixtures = "testdata/qmax-mcp-0.9.2"

func migrationFile(t *testing.T, path ...string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
}

func migrationGuide(t *testing.T) string {
	return string(migrationFile(t, "..", "..", "docs", "migrate-from-qmax-mcp.md"))
}

func retiredTools(t *testing.T) map[string][]string {
	t.Helper()
	var tools map[string][]string
	if err := json.Unmarshal(migrationFile(t, retiredFixtures, "tools.json"), &tools); err != nil {
		t.Fatal(err)
	}
	return tools
}

// hasArgument reports whether a tool advertises a dotted argument path.
func hasArgument(tool, argument string) bool {
	for _, definition := range mcpTools {
		if definition["name"] != tool {
			continue
		}
		schema, _ := definition["inputSchema"].(map[string]any)
		for _, name := range strings.Split(argument, ".") {
			properties, _ := schema["properties"].(map[string]any)
			next, ok := properties[name].(map[string]any)
			if !ok {
				return false
			}
			schema = next
		}
		return true
	}
	return false
}

func TestMigrationGuideMapsEveryRetiredArgument(t *testing.T) {
	documented := map[string]string{}
	for _, row := range regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\| `([A-Za-z.]+)` \\| (.+) \\|$").FindAllStringSubmatch(migrationGuide(t), -1) {
		key := row[1] + " " + row[2]
		if documented[key] != "" {
			t.Errorf("%s is documented twice", key)
		}
		documented[key] = row[3]
	}
	named := regexp.MustCompile("^`([a-z_.]+)`")
	count := 0
	for tool, arguments := range retiredTools(t) {
		current := tool
		if tool == "run_playwright_test" {
			current = "run_test"
		}
		for _, argument := range arguments {
			count++
			key := tool + " " + argument
			replacement, listed := documented[key]
			delete(documented, key)
			if hasArgument(current, argument) {
				if listed {
					t.Errorf("%s kept its name but is listed as changed", key)
				}
				continue
			}
			if !listed {
				t.Errorf("%s has no row in the guide", key)
				continue
			}
			if strings.HasPrefix(replacement, "None. ") {
				continue
			}
			match := named.FindStringSubmatch(replacement)
			if match == nil || !hasArgument(current, match[1]) {
				t.Errorf("%s maps to %q, which %s does not accept", key, replacement, current)
			}
		}
	}
	if count == 0 {
		t.Fatal("no recorded arguments")
	}
	for key := range documented {
		t.Errorf("%s is documented but qmax-mcp 0.9.2 did not have it", key)
	}
}

// A client that still sends the old contract gets an error, never a result
// that ignored what it asked for.
func TestRetiredToolCallsAreRefused(t *testing.T) {
	tools := retiredTools(t)
	h := startMCP(t, t.TempDir())
	id := 0
	for tool, arguments := range tools {
		if tool == "run_playwright_test" {
			id++
			h.send(t, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":{"testPath":"a.spec.ts"}}}`, id, tool))
			if response := h.next(t); errorCode(response) != -32602 {
				t.Errorf("%s: %v", tool, response)
			}
			continue
		}
		for _, argument := range arguments {
			if hasArgument(tool, argument) || strings.Contains(argument, ".") {
				continue
			}
			id++
			payload, isError := h.toolCall(t, id, tool, map[string]any{"url": "https://example.com/", argument: true})
			if message, _ := payload["error"].(string); !isError || message != "invalid arguments for "+tool {
				t.Errorf("%s %s: %v", tool, argument, payload)
			}
		}
	}
}

func TestMigrationGuideServerEntriesKeepTheApprovalMode(t *testing.T) {
	t.Setenv("NINELIVES_AUTODETECT_PROVIDER", "off")
	guide := migrationGuide(t)
	t.Chdir(t.TempDir())
	var modes []string
	for _, block := range regexp.MustCompile("(?s)```json\n(.*?)```").FindAllStringSubmatch(guide, -1) {
		var config struct {
			Servers map[string]struct {
				Command string   `json:"command"`
				Args    []string `json:"args"`
			} `json:"mcpServers"`
		}
		if err := json.Unmarshal([]byte(block[1]), &config); err != nil {
			t.Fatalf("%v in %s", err, block[1])
		}
		entry := config.Servers["9lives"]
		if entry.Command != "9l" || len(entry.Args) == 0 || entry.Args[0] != "mcp" {
			t.Fatalf("entry %+v", entry)
		}
		in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{}}}` + "\n" +
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"run_test","arguments":{"spec":"a.spec.ts","env":{"BASE_URL":"http://127.0.0.1/"}}}}` + "\n"
		var out, errOut bytes.Buffer
		if code := mcpCommand(entry.Args[1:], strings.NewReader(in), &out, &errOut); code != 0 {
			t.Fatalf("%v: exit %d, %s", entry.Args, code, errOut.String())
		}
		if strings.Contains(out.String(), "not allowed at server startup") {
			t.Fatalf("%v: %s", entry.Args, out.String())
		}
		for _, mode := range []string{approvalElicit, approvalUnattended} {
			if strings.Contains(out.String(), "Execution authorization: "+mode+".") {
				modes = append(modes, mode)
			}
		}
	}
	if !slices.Equal(modes, []string{approvalElicit, approvalUnattended}) {
		t.Fatalf("documented approval modes %v", modes)
	}
}

func TestRetiredLaunchArgumentsStopWithAUsageError(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{{"serve"}, {"proxy"}, {"--clients"}, {"mcp", "serve"}, {"mcp", "--unattended"}} {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != exitUsage || out.Len() != 0 || errOut.Len() == 0 {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, out.String(), errOut.String())
		}
	}
}

func TestScanComparesAgainstARetiredServerBaseline(t *testing.T) {
	root := browserProject(t)
	page := browserServer(t)
	// The recording leaves out the port its server had.
	recorded := bytes.ReplaceAll(migrationFile(t, retiredFixtures, "scan.json"), []byte("http://127.0.0.1/"), []byte(page))
	t.Chdir(root)
	scan := func(baseline []byte) (int, map[string][]any) {
		t.Helper()
		if err := os.WriteFile("baseline.json", baseline, 0o600); err != nil {
			t.Fatal(err)
		}
		var out, errOut bytes.Buffer
		code := run([]string{"scan", page, "--allow-private-network", "--checks", "seo,accessibility,console", "--baseline", "baseline.json", "--fail-on-new", "--format", "json"}, &out, &errOut)
		var result struct {
			Delta map[string]any `json:"delta"`
		}
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatalf("exit %d: %v %s", code, err, errOut.String())
		}
		delta := map[string][]any{}
		for _, name := range []string{"new", "fixed", "unchanged"} {
			delta[name], _ = result.Delta[name].([]any)
		}
		return code, delta
	}
	var baseline map[string]any
	if err := json.Unmarshal(recorded, &baseline); err != nil {
		t.Fatal(err)
	}
	findings := baseline["findings"].([]any)
	// Every finding is recognised, but the recording does not say how the page
	// was looked at, so the comparison cannot pass.
	if code, delta := scan(recorded); code != exitIncomplete || len(delta["new"]) != 0 || len(delta["fixed"]) != 0 || len(delta["unchanged"]) != len(findings) {
		t.Fatalf("exit %d, delta %v", code, delta)
	}
	// A truncated file is invalid. A complete legacy scan with one fewer
	// finding is valid and must still fail the regression gate.
	baseline["findings"] = findings[1:]
	truncated, _ := json.Marshal(baseline)
	if err := checkBaseline(truncated); err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Fatal("expected a truncated baseline to be refused")
	}
	baseline["findingCount"] = len(findings) - 1
	shorter, _ := json.Marshal(baseline)
	if code, delta := scan(shorter); code != exitFailed || len(delta["new"]) != 1 {
		t.Fatalf("exit %d, delta %v", code, delta)
	}
}
