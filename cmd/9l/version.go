package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/Quality-Max/9lives-runner/internal/acceptedbaseline"
	"github.com/Quality-Max/9lives-runner/internal/adapters/playwrightsdk"
	"github.com/Quality-Max/9lives-runner/internal/appenv"
	"github.com/Quality-Max/9lives-runner/internal/assessment"
	"github.com/Quality-Max/9lives-runner/internal/browsercheck"
	"github.com/Quality-Max/9lives-runner/internal/faults"
	"github.com/Quality-Max/9lives-runner/internal/report/inspectresult"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// VersionInfoVersion is the version of the `9l version --format json` output.
const VersionInfoVersion = 1

// VersionInfo lets a host confirm it found the Go runner, not the Python
// 9lives `9l` command, and that the output contracts it decodes match.
type VersionInfo struct {
	Version        int       `json:"version"`
	Name           string    `json:"name"`
	Implementation string    `json:"implementation"`
	CLIVersion     string    `json:"cliVersion"`
	Contracts      Contracts `json:"contracts"`
	Commands       []string  `json:"commands"`
	// MCPTools are the tools `9l mcp` offers, in the order of tools/list.
	MCPTools []string `json:"mcpTools,omitempty"`
}

// Contracts lists the version of each machine-readable output.
type Contracts struct {
	Driver        int `json:"driver,omitempty"`
	Plan          int `json:"plan"`
	RunResult     int `json:"runResult"`
	RunStatus     int `json:"runStatus"`
	Receipt       int `json:"receipt"`
	ProgressEvent int `json:"progressEvent"`
	Assess        int `json:"assess"`
	AssessSuite   int `json:"assessSuite"`
	RunRepeat     int `json:"runRepeat"`
	FaultResult   int `json:"faultResult,omitempty"`
	ScanResult    int `json:"scanResult,omitempty"`
	// ScanObservation is the scan_url result. InspectResult and
	// InspectScreenResult are those of `9l inspect` and of the inspect_page
	// and inspect_screen tools.
	ScanObservation     int `json:"scanObservation,omitempty"`
	InspectResult       int `json:"inspectResult,omitempty"`
	InspectScreenResult int `json:"inspectScreenResult,omitempty"`
	// MCPResult is every other MCP tool result and every MCP error;
	// MCPRunResult is the run_test result.
	MCPResult    int `json:"mcpResult,omitempty"`
	MCPRunResult int `json:"mcpRunResult,omitempty"`
	// BrowserCheckProtocol joins the binary and its embedded browser helper.
	BrowserCheckProtocol int    `json:"browserCheckProtocol,omitempty"`
	AcceptedBaseline     int    `json:"acceptedBaseline,omitempty"`
	EnvInspect           int    `json:"envInspect,omitempty"`
	ExecutionReceipt     string `json:"executionReceipt"`
	Engine               string `json:"engine"`
}

var commands = []string{"plan", "run", "status", "result", "cancel", "assess", "provenance", "prove", "confirm", "tier1", "heal-native", "heal", "mcp", "scan", "baseline", "inspect", "faults", "env", "doctor", "driver", "version", "update", "star", "meter"}

func versionInfo() VersionInfo {
	return VersionInfo{
		Version: VersionInfoVersion, Name: "9l", Implementation: "go-runner", CLIVersion: version,
		Contracts: Contracts{
			Driver: driverReportVersion,
			Plan:   runner.PlanVersion, RunResult: runner.RunSummaryVersion, RunStatus: runner.RunStatusVersion,
			Receipt: runner.ReceiptVersion, ProgressEvent: runner.ProgressEventVersion,
			Assess: assessment.ReportVersion, AssessSuite: assessment.SuiteVersion, RunRepeat: RepeatSummaryVersion,
			FaultResult: faults.ResultVersion,
			ScanResult:  scanresult.Version, ScanObservation: scanresult.ObservationVersion,
			InspectResult: inspectresult.PageVersion, InspectScreenResult: inspectresult.ScreenVersion,
			MCPResult: MCPToolResultVersion, MCPRunResult: MCPRunResultVersion, BrowserCheckProtocol: browsercheck.ProtocolVersion,
			AcceptedBaseline: acceptedbaseline.Version,
			EnvInspect:       appenv.InspectionVersion,
			ExecutionReceipt: runner.CanonicalReceiptSchema, Engine: playwrightsdk.Version,
		},
		Commands: commands, MCPTools: mcpToolList(),
	}
}

// mcpToolList names the tools tools/list advertises.
func mcpToolList() []string {
	names := make([]string, len(mcpTools))
	for index, tool := range mcpTools {
		names[index] = tool["name"].(string)
	}
	return names
}

func versionCommand(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(errOut)
	format := fs.String("format", "text", "text or json")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return exitUsage
	}
	if fs.NArg() != 0 || (*format != "text" && *format != "json") {
		fmt.Fprintln(errOut, "9l: version takes only --format text|json")
		return exitUsage
	}
	if *format == "json" {
		if err := json.NewEncoder(out).Encode(versionInfo()); err != nil {
			return 1
		}
		return 0
	}
	fmt.Fprintf(out, "9l %s (Go runner)\n", version)
	starHint(out, errOut)
	return 0
}
