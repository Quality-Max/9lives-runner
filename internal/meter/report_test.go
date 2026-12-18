package meter

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func mcpRecord(label, session, operation, tool string, written, read int64) Record {
	record := Record{Label: label, Surface: SurfaceMCP, Session: session, Command: "server", Operation: operation, Tool: tool,
		Written: Count{Bytes: written * 4, Tokens: written}, Read: Count{Bytes: read * 4, Tokens: read}}
	record.Stamp(time.Unix(1, 0))
	return record
}

func TestSummarizeComparesLabelsWithTheBaseline(t *testing.T) {
	failed := cliRecord("other-tool", 10, 900)
	code := 1
	failed.ExitCode = &code
	image := mcpRecord("other-tool", "s1", OperationToolsCall, "screenshot", 5, 20)
	image.NonText = &NonText{Items: 1, Bytes: 5000}
	records := []Record{
		cliRecord("9lives", 10, 90),
		cliRecord("9lives", 10, 90),
		failed,
		// An earlier listing is superseded by the session's last one.
		mcpRecord("other-tool", "s1", OperationToolsList, "", 0, 400),
		mcpRecord("other-tool", "s1", OperationToolsList, "", 0, 1000),
		mcpRecord("other-tool", "s1", OperationInitialize, "", 0, 50),
		mcpRecord("other-tool", "s2", OperationToolsList, "", 0, 1000),
		mcpRecord("other-tool", "s1", OperationToolsCall, "tap", 5, 20),
		image,
	}
	report := Summarize(records, 3, "9lives", &Rates{InputUSDPerMTok: 2, OutputUSDPerMTok: 10})
	if report.Version != ReportVersion || report.Records != len(records) || report.Skipped != 3 || report.Baseline != "9lives" || len(report.Labels) != 2 {
		t.Fatalf("report = %+v", report)
	}
	base, other := report.Labels[0], report.Labels[1]
	if base.Label != "9lives" || base.Calls != 2 || base.Tokens != 200 || *base.VsBaseline != 1 || base.MCPSessions != 0 {
		t.Fatalf("baseline = %+v", base)
	}
	// 900 output + two calls of 20 + one session's 1000 definitions and 50
	// instructions + the other session's 1000 definitions.
	if other.Calls != 3 || other.Written.Tokens != 20 || other.Read.Tokens != 2990 || other.Context.Tokens != 2050 || other.Tokens != 3010 {
		t.Fatalf("other = %+v", other)
	}
	if other.MCPSessions != 2 || other.Errors != 1 || other.NonText == nil || other.NonText.Bytes != 5000 || *other.VsBaseline != 15.05 {
		t.Fatalf("other = %+v nonText=%+v ratio=%v", other, other.NonText, *other.VsBaseline)
	}
	if want := (2990*2.0 + 20*10.0) / 1e6; *other.EstimatedCostUSD != want {
		t.Fatalf("cost = %v, want %v", *other.EstimatedCostUSD, want)
	}
	var text bytes.Buffer
	report.WriteText(&text)
	for _, want := range []string{"estimated tokens (9l-est/1), not provider-billed usage", "3 unreadable lines skipped", "vs 9lives", "15.05×",
		"2 MCP session(s), 2,050 tokens of instructions and tool definitions in context", "1 call(s) ended in an error",
		"1 non-text result part(s), 5,000 bytes, not counted as tokens", "screenshot", "read tokens at $2 and written tokens at $10 per million"} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("text report lacks %q:\n%s", want, text.String())
		}
	}
}

func TestSummarizeWithoutABaselineOrRecords(t *testing.T) {
	report := Summarize([]Record{cliRecord("maestro", 1, 9)}, 0, "9lives", nil)
	if report.Baseline != "" || report.Labels[0].VsBaseline != nil || report.Labels[0].EstimatedCostUSD != nil {
		t.Fatalf("a ratio or cost was invented: %+v", report.Labels[0])
	}
	empty := Summarize(nil, 0, "9lives", nil)
	var text bytes.Buffer
	empty.WriteText(&text)
	if empty.Labels == nil || len(empty.Labels) != 0 || !strings.Contains(text.String(), "0 records") {
		t.Fatalf("empty report = %+v %q", empty, text.String())
	}
	if group(1234567) != "1,234,567" || group(999) != "999" || group(0) != "0" {
		t.Fatal("digit grouping changed")
	}
}
