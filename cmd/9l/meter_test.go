package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/meter"
)

const (
	meterHelperEnv       = "NINELIVES_METER_TEST_HELPER"
	meterHelperLedgerEnv = "NINELIVES_METER_TEST_LEDGER"
)

func helperProcess(mode string) *exec.Cmd {
	command := exec.Command(os.Args[0], "-test.run=^TestMeterHelperProcess$")
	command.Env = append(os.Environ(), meterHelperEnv+"="+mode)
	return command
}

const (
	helperInstructions = "Tap and read one screen."
	helperTool         = `{"name":"read_screen","description":"Read the screen.","inputSchema":{"type":"object"}}`
	helperScreen       = "<hierarchy>\n  <node resource-id=\"amount\" text=\"5\" />\n</hierarchy>"
)

// TestMeterHelperProcess is the command the meter tests wrap. It does
// nothing when the suite runs it directly.
func TestMeterHelperProcess(t *testing.T) {
	switch os.Getenv(meterHelperEnv) {
	case "emit":
		fmt.Fprintf(os.Stdout, "Flow passed\nmeter=%q\n", os.Getenv(meterEnv))
		fmt.Fprint(os.Stderr, "1 warning\n")
		os.Exit(3)
	case "mcp":
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			var request struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			if json.Unmarshal(scanner.Bytes(), &request) != nil || len(request.ID) == 0 {
				continue
			}
			result := `{}`
			switch request.Method {
			case "initialize":
				result = `{"protocolVersion":"2025-06-18","instructions":"` + helperInstructions + `"}`
			case "tools/list":
				result = `{"tools":[` + helperTool + `]}`
			case "tools/call":
				text, _ := json.Marshal(helperScreen)
				result = `{"content":[{"type":"text","text":` + string(text) + `}]}`
			}
			fmt.Fprintf(os.Stdout, `{"jsonrpc":"2.0","id":%s,"result":%s}`+"\n", request.ID, result)
		}
		os.Exit(0)
	case "mcp-orphan":
		// A server that answers nothing and exits while a process it started
		// still holds its standard output.
		_, _ = io.Copy(io.Discard, os.Stdin)
		holder := helperProcess("hold")
		holder.Stdout = os.Stdout
		if holder.Start() != nil {
			os.Exit(5)
		}
		os.Exit(0)
	case "hold":
		// Keeps the inherited output open and in use until nothing reads it
		// any more.
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if _, err := os.Stdout.Write([]byte("\n")); err != nil {
				break
			}
		}
		os.Exit(0)
	case "wrap":
		// 9l meter run as its own process, around a command that waits for
		// an interrupt.
		os.Setenv(meterHelperEnv, "wait")
		os.Exit(meterRunCommand([]string{"--ledger", os.Getenv(meterHelperLedgerEnv), "--", os.Args[0], "-test.run=^TestMeterHelperProcess$"}, os.Stdout, os.Stderr))
	case "wait":
		interrupts := make(chan os.Signal, 1)
		signal.Notify(interrupts, os.Interrupt)
		fmt.Fprintln(os.Stdout, "ready")
		select {
		case <-interrupts:
			fmt.Fprintln(os.Stdout, "interrupted")
			os.Exit(0)
		case <-time.After(20 * time.Second):
			os.Exit(4)
		}
	}
}

func helperCommand(t *testing.T, mode string, extra ...string) []string {
	t.Helper()
	t.Setenv(meterHelperEnv, mode)
	return append([]string{"--", os.Args[0], "-test.run=^TestMeterHelperProcess$", "--"}, extra...)
}

func readLedger(t *testing.T, path string) ([]meter.Record, string) {
	t.Helper()
	records, skipped, err := meter.Read(path)
	if err != nil || skipped != 0 {
		t.Fatalf("ledger: skipped=%d err=%v", skipped, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return records, string(raw)
}

func TestMeterRunRelaysTheCommandAndRecordsCountsOnly(t *testing.T) {
	ledger := filepath.Join(t.TempDir(), "meter.jsonl")
	// An inherited ledger must not make a wrapped 9l record itself as well.
	t.Setenv(meterEnv, filepath.Join(t.TempDir(), "inherited.jsonl"))
	var out, errOut bytes.Buffer
	args := append([]string{"--ledger", ledger, "--label", "other-tool", "--operation", "flow"}, helperCommand(t, "emit", "--token=s3cr3t-value")...)
	if code := meterRunCommand(args, &out, &errOut); code != 3 {
		t.Fatalf("exit code = %d, want the command's own 3; stderr %q", code, errOut.String())
	}
	wantOut, wantErr := "Flow passed\nmeter=\"\"\n", "1 warning\n"
	if out.String() != wantOut || errOut.String() != wantErr {
		t.Fatalf("relayed stdout %q stderr %q", out.String(), errOut.String())
	}
	records, raw := readLedger(t, ledger)
	if len(records) != 1 {
		t.Fatalf("records = %+v", records)
	}
	record := records[0]
	if record.Label != "other-tool" || record.Surface != meter.SurfaceCLI || record.Operation != "flow" || record.ExitCode == nil || *record.ExitCode != 3 {
		t.Fatalf("record = %+v", record)
	}
	if *record.Stdout != meter.EstimateString(wantOut) || *record.Stderr != meter.EstimateString(wantErr) ||
		record.Read.Tokens != record.Stdout.Tokens+record.Stderr.Tokens || record.Read.Bytes != int64(len(wantOut)+len(wantErr)) {
		t.Fatalf("read = %+v stdout = %+v stderr = %+v", record.Read, record.Stdout, record.Stderr)
	}
	if want := meter.EstimateString(strings.Join(args[7:], " ")); record.Written != want {
		t.Fatalf("written = %+v, want the command line's %+v", record.Written, want)
	}
	for _, private := range []string{"s3cr3t", "Flow passed", "warning", "TestMeterHelperProcess"} {
		if strings.Contains(raw, private) {
			t.Fatalf("the ledger holds text %q: %s", private, raw)
		}
	}
}

func TestMeterRunRefusesBadUsageWithoutALedger(t *testing.T) {
	directory := t.TempDir()
	ledger := filepath.Join(directory, "meter.jsonl")
	for name, args := range map[string][]string{
		"no command":       {"--ledger", ledger},
		"empty command":    {"--ledger", ledger, "--", ""},
		"unsafe label":     {"--ledger", ledger, "--label", "two words", "--", "true"},
		"unsafe operation": {"--ledger", ledger, "--operation", "tap login", "--", "true"},
		"missing command":  {"--ledger", ledger, "--", filepath.Join(directory, "absent-tool")},
		"unknown flag":     {"--nope", "--", "true"},
	} {
		var out, errOut bytes.Buffer
		if code := meterRunCommand(args, &out, &errOut); code != exitUsage || errOut.Len() == 0 {
			t.Errorf("%s: code=%d stderr=%q", name, code, errOut.String())
		}
	}
	if _, err := os.Stat(ledger); !os.IsNotExist(err) {
		t.Fatalf("a refused command wrote a ledger: %v", err)
	}
	var out, errOut bytes.Buffer
	if code := meterCommand([]string{"nope"}, strings.NewReader(""), &out, &errOut); code != exitUsage {
		t.Fatalf("unknown subcommand code=%d", code)
	}
	if code := meterCommand(nil, strings.NewReader(""), &out, &errOut); code != 0 || !strings.Contains(out.String(), "9l meter report") {
		t.Fatalf("help code=%d out=%q", code, out.String())
	}
}

func TestMeterMCPRelaysAServerUnchangedAndRecordsItsSession(t *testing.T) {
	ledger := filepath.Join(t.TempDir(), "meter.jsonl")
	arguments := `{"package":"com.example.app"}`
	requests := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n" +
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"read_screen","arguments":` + arguments + `}}` + "\n"
	var out, errOut bytes.Buffer
	args := append([]string{"--ledger", ledger, "--label", "other-mcp"}, helperCommand(t, "mcp")...)
	if code := meterMCPCommand(args, strings.NewReader(requests), &out, &errOut); code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errOut.String())
	}
	screen, _ := json.Marshal(helperScreen)
	want := `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18","instructions":"` + helperInstructions + `"}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"result":{"tools":[` + helperTool + `]}}` + "\n" +
		`{"jsonrpc":"2.0","id":3,"result":{"content":[{"type":"text","text":` + string(screen) + `}]}}` + "\n"
	if out.String() != want {
		t.Fatalf("the relay changed the server's output:\n%s\nwant\n%s", out.String(), want)
	}
	records, raw := readLedger(t, ledger)
	if len(records) != 3 {
		t.Fatalf("records = %+v", records)
	}
	initialize, list, call := records[0], records[1], records[2]
	if initialize.Operation != meter.OperationInitialize || initialize.Read != meter.EstimateString(helperInstructions) {
		t.Fatalf("initialize = %+v", initialize)
	}
	if list.Operation != meter.OperationToolsList || list.Tools != 1 || list.Read != meter.EstimateString(helperTool) {
		t.Fatalf("tools/list = %+v", list)
	}
	if call.Tool != "read_screen" || call.Read != meter.EstimateString(helperScreen) || call.Written != meter.EstimateString("read_screen "+arguments) {
		t.Fatalf("tools/call = %+v", call)
	}
	if call.Session == "" || call.Session != list.Session || call.Label != "other-mcp" || call.Surface != meter.SurfaceMCP {
		t.Fatalf("session identity = %+v", call)
	}
	for _, private := range []string{"com.example.app", "hierarchy", "Tap and read"} {
		if strings.Contains(raw, private) {
			t.Fatalf("the ledger holds text %q: %s", private, raw)
		}
	}
}

// An agent harness runs commands without a terminal, often with standard
// input from /dev/null, which is a character device. An interrupt sent to
// the wrapper alone must still reach the command it wraps.
func TestMeterRunPassesAnInterruptOnWithoutATerminal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("an interrupt cannot be sent to one process on Windows")
	}
	wrapper := helperProcess("wrap")
	wrapper.Env = append(wrapper.Env, meterHelperLedgerEnv+"="+filepath.Join(t.TempDir(), "meter.jsonl"))
	stdout, err := wrapper.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := wrapper.Start(); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(stdout)
	if line, err := reader.ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("the wrapped command did not start: %q %v", line, err)
	}
	if err := wrapper.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	rest, _ := io.ReadAll(reader)
	if err := wrapper.Wait(); err != nil || string(rest) != "interrupted\n" {
		t.Fatalf("the interrupt did not reach the wrapped command: output %q, %v", rest, err)
	}
}

// The wrapper ends with its server. Output that a descendant of the server
// still holds open is drained for a bounded time, and a call the server
// never answered is still in the ledger.
func TestMeterMCPEndsWithItsServerAndRecordsAnUnansweredCall(t *testing.T) {
	ledger := filepath.Join(t.TempDir(), "meter.jsonl")
	arguments := `{"package":"com.example.app"}`
	request := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_screen","arguments":` + arguments + `}}` + "\n"
	args := append([]string{"--ledger", ledger}, helperCommand(t, "mcp-orphan")...)
	var out, errOut bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- meterMCPCommand(args, strings.NewReader(request), &out, &errOut) }()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("code=%d stderr=%q", code, errOut.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the wrapper kept waiting for output after its server had exited")
	}
	records, _ := readLedger(t, ledger)
	if len(records) != 1 || !records[0].Unanswered || records[0].Tool != "read_screen" || records[0].Written != meter.EstimateString("read_screen "+arguments) || records[0].Read != (meter.Count{}) {
		t.Fatalf("records = %+v", records)
	}
}

type writerFunc func([]byte) (int, error)

func (write writerFunc) Write(data []byte) (int, error) { return write(data) }

// A complete line is seen by the meter before the chunk that ends it is
// forwarded, so a fast server cannot answer a request the meter has not
// registered. The start of a line is forwarded as it arrives.
func TestLineRelayObservesALineBeforeForwardingItsEnd(t *testing.T) {
	var events []string
	relay := &lineRelay{limit: 100,
		destination: writerFunc(func(data []byte) (int, error) {
			events = append(events, "forward "+string(data))
			return len(data), nil
		}),
		observe:   func(line []byte) { events = append(events, "observe "+string(line)) },
		oversized: func(meter.Count) { events = append(events, "oversized") }}
	for _, chunk := range []string{`{"id":1`, "}\n" + `{"id":2}` + "\n" + `{"id"`} {
		if n, err := relay.Write([]byte(chunk)); n != len(chunk) || err != nil {
			t.Fatalf("write = %d %v", n, err)
		}
	}
	relay.flush()
	want := []string{`forward {"id":1`, `observe {"id":1}` + "\n", "forward }\n", `observe {"id":2}` + "\n", `forward {"id":2}` + "\n", `forward {"id"`, `observe {"id"`}
	if strings.Join(events, "|") != strings.Join(want, "|") {
		t.Fatalf("events = %q\nwant     %q", events, want)
	}

	// A reader that has left does not stop the writer: the rest is taken
	// and dropped.
	writes := 0
	gone := &lineRelay{limit: 100, observe: func([]byte) {}, oversized: func(meter.Count) {},
		destination: writerFunc(func([]byte) (int, error) { writes++; return 0, io.ErrClosedPipe })}
	for range 3 {
		if n, err := gone.Write([]byte("{}\n{}\n")); n != 6 || err != nil {
			t.Fatalf("write to a closed destination = %d %v", n, err)
		}
	}
	if writes != 1 {
		t.Fatalf("the relay kept writing to a closed destination: %d writes", writes)
	}
}

func TestRelayLinesPassesAnOverlongLineThroughAndCountsItAsSent(t *testing.T) {
	long := `{"jsonrpc":"2.0","id":1,"result":"` + strings.Repeat("ab ", 70_000) + `"}`
	input := `{"id":0}` + "\n" + long + "\n" + `{"id":2}`
	var out bytes.Buffer
	var seen []string
	var oversized []meter.Count
	relayLines(strings.NewReader(input), &out, 100_000, func(line []byte) { seen = append(seen, string(line)) },
		func(count meter.Count) { oversized = append(oversized, count) })
	if out.String() != input {
		t.Fatalf("relayed %d bytes of %d", out.Len(), len(input))
	}
	if len(seen) != 2 || seen[0] != `{"id":0}`+"\n" || seen[1] != `{"id":2}` {
		t.Fatalf("observed lines = %q", seen)
	}
	if want := meter.EstimateString(long + "\n"); len(oversized) != 1 || oversized[0] != want {
		t.Fatalf("oversized = %+v, want %+v", oversized, want)
	}
}

func TestA9lCommandRecordsItselfWhenTheLedgerIsNamed(t *testing.T) {
	directory := t.TempDir()
	t.Chdir(directory)
	ledger := filepath.Join(directory, "state", "meter.jsonl")
	var plainOut, plainErr bytes.Buffer
	args := []string{"plan", "private-flow-name.spec.ts"}
	plainCode := run(args, &plainOut, &plainErr)

	t.Setenv(meterEnv, ledger)
	t.Setenv(meterLabelEnv, "not a label")
	var out, errOut bytes.Buffer
	meteredOut, meteredErr, record := meterInvocation(args, &out, &errOut)
	code := run(args, meteredOut, meteredErr)
	record(code)
	// The run ID differs between two plans; nothing else may.
	if code != plainCode || len(out.String()) != len(plainOut.String()) || !strings.Contains(out.String(), "private-flow-name.spec.ts") {
		t.Fatalf("metering changed the command: code %d/%d\n%s\n%s", code, plainCode, out.String(), plainOut.String())
	}
	if !strings.Contains(errOut.String(), "ignoring an invalid "+meterLabelEnv) {
		t.Fatalf("stderr = %q", errOut.String())
	}
	records, raw := readLedger(t, ledger)
	if len(records) != 1 {
		t.Fatalf("records = %+v", records)
	}
	got := records[0]
	if got.Label != defaultLabel || got.Command != "9l" || got.Operation != "plan" || *got.ExitCode != code || *got.Stdout != meter.EstimateString(out.String()) {
		t.Fatalf("record = %+v", got)
	}
	if got.Written != meter.EstimateString("9l plan private-flow-name.spec.ts") {
		t.Fatalf("written = %+v", got.Written)
	}
	if strings.Contains(raw, "private-flow-name") {
		t.Fatalf("the ledger holds an argument: %s", raw)
	}

	// The server and the meter command count for themselves.
	for _, own := range [][]string{{"mcp"}, {"meter", "report"}} {
		same, _, finish := meterInvocation(own, &out, &errOut)
		finish(0)
		if same != io.Writer(&out) {
			t.Fatalf("%v was wrapped", own)
		}
	}
	t.Setenv(meterEnv, "")
	if same, _, _ := meterInvocation(args, &out, &errOut); same != io.Writer(&out) {
		t.Fatal("a command was wrapped without a ledger")
	}
	if after, _ := readLedger(t, ledger); len(after) != 1 {
		t.Fatalf("records after unmetered commands = %d", len(after))
	}
	for args, want := range map[string]string{"": "help", "--help": "help", "--version": "version", "run": "run", "meter": "meter", "/etc/passwd": meter.Other, "heal-native": "heal-native"} {
		if got := meterOperation(strings.Fields(args)); got != want {
			t.Errorf("meterOperation(%q) = %q, want %q", args, got, want)
		}
	}
}

func TestMCPServerMetersWhatItSendsAnAgent(t *testing.T) {
	var records []meter.Record
	recorded := make(chan meter.Record, 8)
	h := startMCP(t, t.TempDir(), func(server *mcpServer) {
		server.meter = meter.NewMCP(defaultLabel, "9l", func(record meter.Record) { recorded <- record })
	})
	next := func() meter.Record {
		t.Helper()
		select {
		case record := <-recorded:
			records = append(records, record)
			return record
		case <-time.After(30 * time.Second):
			t.Fatal("the server sent a response without metering it")
		}
		return meter.Record{}
	}
	h.send(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	instructions := h.next(t)["result"].(map[string]any)["instructions"].(string)
	if got := next(); got.Operation != meter.OperationInitialize || got.Read != meter.EstimateString(instructions) || got.Read.Tokens == 0 {
		t.Fatalf("initialize = %+v", got)
	}
	h.send(t, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	h.next(t)
	definitions := meter.Count{}
	for _, tool := range mcpTools {
		raw, err := compactJSON(tool)
		if err != nil {
			t.Fatal(err)
		}
		count := meter.Estimate(raw)
		definitions.Bytes, definitions.Tokens = definitions.Bytes+count.Bytes, definitions.Tokens+count.Tokens
	}
	if got := next(); got.Operation != meter.OperationToolsList || got.Tools != len(mcpTools) || got.Read != definitions {
		t.Fatalf("tools/list = %+v, want %d tools and %+v", got, len(mcpTools), definitions)
	}
	arguments := `{"path":"absent.spec.ts"}`
	h.send(t, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"assess_test","arguments":`+arguments+`}}`)
	result := h.next(t)["result"].(map[string]any)
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	got := next()
	if got.Tool != "assess_test" || got.IsError != result["isError"].(bool) || got.Read != meter.EstimateString(text) || got.Written != meter.EstimateString("assess_test "+arguments) {
		t.Fatalf("tools/call = %+v for result text %q", got, text)
	}
	h.send(t, `{"jsonrpc":"2.0","id":4,"method":"ping"}`)
	h.next(t)
	select {
	case extra := <-recorded:
		t.Fatalf("a ping was recorded: %+v", extra)
	default:
	}
	if records[0].Session == "" || records[0].Session != records[2].Session {
		t.Fatalf("sessions = %q %q", records[0].Session, records[2].Session)
	}
}

func TestMeterReportComparesLabels(t *testing.T) {
	directory := t.TempDir()
	first, second := filepath.Join(directory, "9lives.jsonl"), filepath.Join(directory, "other.jsonl")
	t.Setenv(meterHelperEnv, "emit")
	for ledger, label := range map[string]string{first: defaultLabel, second: "other-tool"} {
		var out, errOut bytes.Buffer
		meterRunCommand([]string{"--ledger", ledger, "--label", label, "--", os.Args[0], "-test.run=^TestMeterHelperProcess$"}, &out, &errOut)
	}
	if err := os.WriteFile(second, append(mustRead(t, second), []byte("damaged line\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	args := []string{"--ledger", first, "--ledger", second, "--format", "json", "--input-usd-per-mtok", "3", "--output-usd-per-mtok", "15"}
	if code := meterReportCommand(args, &out, &errOut); code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errOut.String())
	}
	var report meter.Report
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Version != meter.ReportVersion || report.Records != 2 || report.Skipped != 1 || report.Baseline != defaultLabel || len(report.Labels) != 2 {
		t.Fatalf("report = %+v", report)
	}
	for _, label := range report.Labels {
		if label.VsBaseline == nil || *label.VsBaseline != 1 || label.EstimatedCostUSD == nil || *label.EstimatedCostUSD <= 0 || label.Errors != 1 {
			t.Fatalf("label = %+v", label)
		}
	}
	out.Reset()
	t.Setenv(meterEnv, first)
	if code := meterReportCommand(nil, &out, &errOut); code != 0 || !strings.Contains(out.String(), "1 records") || !strings.Contains(out.String(), "not provider-billed usage") {
		t.Fatalf("text report code=%d out=%q", code, out.String())
	}
	for name, args := range map[string][]string{
		"one rate":        {"--ledger", first, "--input-usd-per-mtok", "3"},
		"negative rate":   {"--ledger", first, "--input-usd-per-mtok", "-1", "--output-usd-per-mtok", "1"},
		"unknown format":  {"--ledger", first, "--format", "xml"},
		"positional":      {first},
		"missing ledger":  {"--ledger", filepath.Join(directory, "absent.jsonl")},
		"directory":       {"--ledger", directory},
		"unknown flag":    {"--nope"},
		"malformed float": {"--ledger", first, "--input-usd-per-mtok", "cheap", "--output-usd-per-mtok", "1"},
	} {
		out.Reset()
		errOut.Reset()
		if code := meterReportCommand(args, &out, &errOut); code != exitUsage || errOut.Len() == 0 || out.Len() != 0 {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", name, code, out.String(), errOut.String())
		}
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// mcpContextBudget is the most estimated tokens the server's instructions and
// tool definitions may cost. Every session pays them before its first call,
// so a description that grows has to fit or raise this number on purpose.
const mcpContextBudget = 2700

func TestMCPInstructionsAndDefinitionsFitTheirTokenBudget(t *testing.T) {
	total := meter.EstimateString(mcpInstructions).Tokens
	for _, tool := range mcpTools {
		raw, err := compactJSON(tool)
		if err != nil {
			t.Fatal(err)
		}
		total += meter.Estimate(raw).Tokens
	}
	if total > mcpContextBudget {
		t.Fatalf("instructions and tool definitions cost %d estimated tokens, over the budget of %d", total, mcpContextBudget)
	}
	// The statements an agent must not lose to a trim.
	definitions := map[string]string{}
	for _, tool := range mcpTools {
		definitions[tool["name"].(string)] = tool["description"].(string)
	}
	for tool, want := range map[string]string{
		"run_test":                  "incomplete is never a pass",
		"heal_test":                 "do not force the test green",
		"confirm_finding":           "do not call a finding confirmed without it",
		"scan_url":                  "Makes outbound requests",
		"inspect_page":              "Makes outbound requests",
		"inspect_screen":            "Nothing is tapped or typed",
		"generate_playwright_repro": "runs nothing",
	} {
		if !strings.Contains(definitions[tool], want) {
			t.Errorf("%s no longer says %q", tool, want)
		}
	}
	if !strings.Contains(mcpInstructions, "Only run_test status passed with complete evidence means a test passed") {
		t.Error("the instructions no longer say what a pass is")
	}
}

// A message is one line a model reads as written: no indentation and no
// \u003c in place of the characters a locator or an error is made of.
func TestMCPMessagesAreCompactAndUnescaped(t *testing.T) {
	raw, err := compactJSON(map[string]any{"text": "<button> & \u2028", "n": []int{1, 2}})
	if err != nil || string(raw) != `{"n":[1,2],"text":"<button> & \u2028"}` {
		t.Fatalf("compactJSON = %s, %v", raw, err)
	}
	var out bytes.Buffer
	server := &mcpServer{out: &out}
	server.toolResult(json.RawMessage(`1`), map[string]any{"locator": "page.locator('a > b')", "version": 1}, false)
	want := `{"id":1,"jsonrpc":"2.0","result":{"content":[{"text":"{\"locator\":\"page.locator('a > b')\",\"version\":1}","type":"text"}],"isError":false}}` + "\n"
	if out.String() != want {
		t.Fatalf("tool result:\n%s\nwant\n%s", out.String(), want)
	}
}

func TestMeterPreservesTerminalDetection(t *testing.T) {
	for _, w := range []io.Writer{os.Stdout, os.Stderr, &bytes.Buffer{}} {
		wrapped := &countingWriter{w: &countingWriter{w: w}}
		if isTerminal(wrapped) != isTerminal(w) {
			t.Fatal("meter changed terminal detection")
		}
	}
}
