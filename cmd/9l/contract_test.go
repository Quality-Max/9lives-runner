package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/acceptedbaseline"
	"github.com/Quality-Max/9lives-runner/internal/appenv"
	"github.com/Quality-Max/9lives-runner/internal/assessment"
	"github.com/Quality-Max/9lives-runner/internal/contracttest"
	"github.com/Quality-Max/9lives-runner/internal/report/inspectresult"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

var contractEnums = map[reflect.Type][]string{
	reflect.TypeFor[runner.ReceiptStatus]():          {"passed", "failed", "canceled", "timed_out", "error", "partial", "not_selected"},
	reflect.TypeFor[runner.RunOutcome]():             {"passed", "failed", "incomplete", "empty"},
	reflect.TypeFor[runner.VerificationResult]():     {"verified", "contradicted", "unreachable", "not_run"},
	reflect.TypeFor[scanresult.Verdict]():            {scanPass, scanFail, scanIncomplete},
	reflect.TypeFor[inspectresult.PartName]():        names(inspectresult.PartNames),
	reflect.TypeFor[inspectresult.Stability]():       names(inspectresult.Stabilities),
	reflect.TypeFor[inspectresult.ScreenStability](): names(inspectresult.ScreenStabilities),
	reflect.TypeFor[inspectresult.Platform]():        {string(inspectresult.Android), string(inspectresult.IOS)},
	reflect.TypeFor[scanresult.CheckStatus]():        {"completed", "incomplete", "not_run"},
	reflect.TypeFor[scanresult.Severity]():           severities,
	reflect.TypeFor[scanresult.ComparisonStatus]():   {"compared", "incomplete"},
	reflect.TypeFor[scanresult.Matching]():           {"instance", "wording", "none"},
	reflect.TypeFor[appenv.Platform]():               {"linux/amd64", "linux/arm64"},
	reflect.TypeFor[appenv.StepKind]():               {"migrate", "seed"},
	reflect.TypeFor[appenv.FileKind]():               {"dockerfile", "lockfile", "fixture", "smoke", "smoke-input"},
	reflect.TypeFor[appenv.ImageRole]():              {"service", "base"},
	reflect.TypeFor[appenv.ChangeKind]():             {"modified", "added", "deleted"},
	reflect.TypeFor[appenv.State]():                  {"requested", "provisioning", "ready", "failed", "stopped", "cleanup_unknown"},
	reflect.TypeFor[appenv.Reason]():                 {"provider_failed", "resource_limit", "service_unhealthy", "step_failed", "smoke_failed", "deadline_exceeded", "canceled", "interrupted"},
	reflect.TypeFor[appenv.InspectionStatus]():       {"needs_review", "blocked", "consistent"},
	reflect.TypeFor[appenv.Confidence]():             {"high", "medium", "low", "default"},
	reflect.TypeFor[appenv.ChangeOp]():               {"add", "replace"},
	reflect.TypeFor[appenv.ResourceKind]():           {"container", "network", "volume", "image", "sandbox"},
	reflect.TypeFor[scanresult.DebtState]():          {"active", "exceeded", "expired"},
	reflect.TypeFor[scanresult.DebtObservation]():    {"present", "absent", "unknown"},
}

var publishedContracts = []struct {
	file, title, description string
	root                     reflect.Type
	version                  int
	closed                   bool
}{
	{"driver", "9l driver --format json", "Native agent cache state and local prerequisite checks.", reflect.TypeFor[driverReport](), driverReportVersion, false},
	{"version", "9l version --format json", "Implementation, CLI version and the version of every machine-readable output.", reflect.TypeFor[VersionInfo](), VersionInfoVersion, false},
	{"plan", "9l plan --format json", "Resolved jobs and explained skipped inputs, before any process starts.", reflect.TypeFor[runner.Plan](), runner.PlanVersion, false},
	{"run-result", "9l run / 9l result --format json", "Terminal run result. outcome is the normative classification; the run exit code is derived from it.", reflect.TypeFor[runner.RunSummary](), runner.RunSummaryVersion, false},
	{"run-status", "9l status --format json", "Run state from persisted plan, result and events.", reflect.TypeFor[runner.RunStatus](), runner.RunStatusVersion, false},
	{"receipt", "receipt.json", "One attempt's execution receipt, also embedded in the run result.", reflect.TypeFor[runner.Receipt](), runner.ReceiptVersion, false},
	{"progress-event", "9l run --events ndjson / events.jsonl line", "One progress event shared by the live stream and the persisted run log.", reflect.TypeFor[runner.ProgressEvent](), runner.ProgressEventVersion, false},
	{"assess", "9l assess <one spec> --format json", "Advisory single-file source assessment. Static findings do not establish executed assertion coverage.", reflect.TypeFor[assessment.Report](), assessment.ReportVersion, false},
	{"run-repeat", "9l run --repeat N --format json", "Aggregate of a repeated run: pass rate, failure categories and the member run IDs. Each member is an ordinary run with its own result and receipts; outcome is passed only when every requested member ran and passed.", reflect.TypeFor[RepeatSummary](), RepeatSummaryVersion, false},
	{"assess-suite", "9l assess <several specs|dir|glob> --format json", "Advisory combined assessment of several files.", reflect.TypeFor[assessment.SuiteReport](), assessment.SuiteVersion, false},
	{"scan-result", "9l scan --format json", "One page scan: verdict, coverage, findings and their movement since a baseline. Validate a document with the schema of the release named in tool.version.", reflect.TypeFor[scanresult.Document](), scanresult.Version, true},
	{"scan-observation", "scan_url MCP tool result", "The evidence of one page scan without a policy or a verdict. 9l scan --baseline accepts it. Validate a document with the schema of the release named in tool.version.", reflect.TypeFor[scanresult.Observation](), scanresult.ObservationVersion, true},
	{"inspect-result", "9l inspect <url> --format json", "One page inspection: controls with ranked locators, what was requested and what was read. inspect_page returns the same document. Validate a document with the schema of the release named in tool.version.", reflect.TypeFor[inspectresult.Page](), inspectresult.PageVersion, true},
	{"inspect-screen-result", "9l inspect --android|--ios --format json", "One device screen inspection: controls ranked by the handle a 9lives driver has for them. inspect_screen returns the same document. Validate a document with the schema of the release named in tool.version.", reflect.TypeFor[inspectresult.Screen](), inspectresult.ScreenVersion, true},
	{"accepted-baseline", ".9lives/memory/baselines/<key>.json", "The scan findings a project accepted for one page, and its accepted debt. Written only by 9l baseline.", reflect.TypeFor[acceptedbaseline.Baseline](), acceptedbaseline.Version, true},
	{"env-inspect", "9l env inspect --format json", "What a checkout says about preparing its application, and what a person must still decide. The draft is not a valid recipe and nothing in it is an approval. Source values that are not conventional are named, not repeated.", reflect.TypeFor[appenv.Inspection](), appenv.InspectionVersion, false},
	{"app-environment-recipe", "Application environment recipe", "How to prepare one application under test. A document this schema accepts must still pass the rules in docs/app-environments.md.", reflect.TypeFor[appenv.Recipe](), appenv.RecipeVersion, true},
	{"app-environment-approval", "Application environment approval", "The exact inputs a reviewer accepted for one provider and tenant. The record is not signed.", reflect.TypeFor[appenv.Approval](), appenv.ApprovalVersion, true},
	{"app-environment-preparation", "Application environment preparation", "Immutable artifacts built under one approval.", reflect.TypeFor[appenv.Preparation](), appenv.PreparationVersion, true},
	{"app-environment", "Application environment lifecycle record", "State, ownership and readiness evidence of one environment generation.", reflect.TypeFor[appenv.Environment](), appenv.EnvironmentVersion, true},
}

type object = map[string]any

func names[T ~string](values []T) []string {
	out := make([]string, len(values))
	for index, value := range values {
		out[index] = string(value)
	}
	return out
}

func init() {
	scan := contractRules["scan-result"]
	contractRules["scan-observation"] = []any{scan[3], scan[5], scan[6]}
	contractRules["inspect-result"] = inspectRules()
	platform := func(name string, has, hasNot []any) object {
		return object{
			"if":   object{"properties": object{"platform": object{"const": name}}},
			"then": object{"allOf": has, "not": object{"anyOf": hasNot}},
		}
	}
	required := func(name string) object { return object{"required": []string{name}} }
	member := func(name string) object {
		return object{"properties": object{"controls": object{"contains": required(name)}}, "required": []string{"controls"}}
	}
	contractRules["inspect-screen-result"] = []any{
		platform("android", []any{required("nodeCount")}, []any{required("elementCount"), member("identifier")}),
		platform("ios", []any{required("elementCount")}, []any{required("nodeCount"), member("resourceId"), member("package"),
			object{"properties": object{"scope": required("package")}}}),
	}
}

// inspectRules tie a page inspection to its coverage: every part once, a
// reason exactly for an incomplete one, and nothing that was not requested.
func inspectRules() []any {
	status := func(part string, schema object) object {
		return object{"properties": object{"coverage": object{"properties": object{"parts": object{"contains": object{"properties": object{"part": object{"const": part}, "status": schema}}}}}}}
	}
	incomplete := object{"properties": object{"status": object{"const": "incomplete"}}}
	var parts []any
	for _, part := range inspectresult.PartNames {
		parts = append(parts, object{
			"properties": object{"part": object{"const": string(part)}},
			"if":         incomplete, "then": object{"required": []string{"reason"}}, "else": object{"not": object{"required": []string{"reason"}}},
		})
	}
	rules := []any{
		object{"properties": object{"coverage": object{"properties": object{"parts": object{
			"prefixItems": parts, "minItems": len(parts), "maxItems": len(parts),
		}}}}},
		object{
			"if":   object{"properties": object{"coverage": object{"properties": object{"parts": object{"contains": incomplete}}}}},
			"then": object{"properties": object{"coverage": object{"properties": object{"complete": object{"const": false}}}}},
			"else": object{"properties": object{"coverage": object{"properties": object{"complete": object{"const": true}}}}},
		},
		object{
			"if":   status("accessibility_tree", object{"const": "completed"}),
			"then": object{"required": []string{"accessibilityTree"}},
			"else": object{"not": object{"required": []string{"accessibilityTree"}}},
		},
	}
	for _, each := range [][2]string{{"forms", "forms"}, {"accessibility_tree", "accessibilityTree"}} {
		rules = append(rules, object{
			"if":   object{"properties": object{"scope": object{"properties": object{each[1]: object{"const": true}}}}},
			"then": status(each[0], object{"enum": []string{"completed", "incomplete"}}),
			"else": status(each[0], object{"const": "not_run"}),
		})
	}
	return rules
}

// comparisonIs is the schema of a comparison whose baseline, if any, has this value.
func comparisonIs(member, value string) object {
	return object{"properties": object{"baseline": object{"properties": object{member: object{"const": value}}}}}
}

// contractRules tie the members of a scan result to its verdict.
var contractRules = map[string][]any{"scan-result": {
	object{
		"if": object{"properties": object{"verdict": object{"const": scanPass}}},
		"then": object{
			"required": []string{"findings"},
			"not":      object{"required": []string{"verdictReasons"}},
			"properties": object{
				"policy":   object{"not": object{"required": []string{"violations"}}},
				"coverage": object{"properties": object{"complete": object{"const": true}}},
				// A pass never rests on an incomplete comparison.
				"comparison": comparisonIs("status", "compared"),
			},
		},
		"else": object{"required": []string{"verdictReasons"}, "properties": object{"verdictReasons": object{"minItems": 1}}},
	},
	object{
		"if": object{"properties": object{"verdict": object{"const": scanFail}}},
		"then": object{
			"required":   []string{"findings"},
			"properties": object{"policy": object{"required": []string{"violations"}, "properties": object{"violations": object{"minItems": 1}}}},
		},
	},
	// The members of a usable result come together or not at all.
	object{
		"if":   object{"required": []string{"findings"}},
		"then": object{"required": []string{"findingCount", "score", "comparison"}, "properties": object{"summary": object{"required": []string{"findings"}}}},
		"else": object{"not": object{"anyOf": []any{object{"required": []string{"findingCount"}}, object{"required": []string{"score"}}, object{"required": []string{"delta"}}, object{"required": []string{"comparison"}}}}},
	},
	// Findings are compared exactly when they could be matched.
	object{
		"if": object{"required": []string{"comparison"}, "properties": object{"comparison": object{"required": []string{"baseline"},
			"properties": object{"baseline": object{"properties": object{"matchedBy": object{"enum": []string{"instance", "wording"}}}}}}}},
		"then": object{"required": []string{"delta"}},
		"else": object{"not": object{"required": []string{"delta"}}},
	},
	object{
		"if":   object{"required": []string{"findings"}, "properties": object{"scope": object{"properties": object{"baselineProvided": object{"const": true}}}}},
		"then": object{"properties": object{"comparison": object{"required": []string{"baseline"}}}},
		"else": object{"properties": object{"comparison": object{"not": object{"required": []string{"baseline"}}}}},
	},
	// An incomplete comparison says why.
	object{
		"if":   object{"required": []string{"comparison"}, "properties": object{"comparison": object{"required": []string{"baseline"}, "properties": object{"baseline": object{"properties": object{"status": object{"const": "incomplete"}}}}}}},
		"then": object{"properties": object{"comparison": object{"properties": object{"baseline": object{"required": []string{"reasons"}, "properties": object{"reasons": object{"minItems": 1}}}}}}},
		"else": object{"properties": object{"comparison": comparisonIs("matchedBy", "instance")}},
	},
	// A baseline without a comparison context cannot show that anything was fixed.
	object{
		"if":   object{"required": []string{"comparison"}, "properties": object{"comparison": object{"required": []string{"baseline"}, "properties": object{"baseline": object{"properties": object{"matchedBy": object{"const": "wording"}}}}}}},
		"then": object{"properties": object{"delta": object{"properties": object{"fixed": object{"maxItems": 0}}}}},
	},
}}

// TestPublishedContractSchemasMatchOutputTypes regenerates every schema under
// docs/contracts from the Go types. Set NINELIVES_UPDATE_CONTRACTS=1 to
// rewrite them after an intended change; bump the version first if the change
// is not additive.
func TestPublishedContractSchemasMatchOutputTypes(t *testing.T) {
	directory := filepath.Join(contracttest.RunnerRoot(), "docs", "contracts")
	for _, contract := range publishedContracts {
		t.Run(contract.file, func(t *testing.T) {
			want, err := contracttest.Schema(contract.root, contracttest.SchemaOptions{
				ID:    "https://github.com/Quality-Max/9lives-runner/blob/main/docs/contracts/" + contract.file + ".schema.json",
				Title: contract.title, Description: contract.description, Version: contract.version, Enums: contractEnums, Closed: contract.closed,
				Open: []reflect.Type{reflect.TypeFor[scanresult.BaselineFinding]()}, Rules: contractRules[contract.file],
			})
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(directory, contract.file+".schema.json")
			if os.Getenv("NINELIVES_UPDATE_CONTRACTS") == "1" {
				if err := os.WriteFile(path, want, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("%s is out of date with %s (err=%v); rerun with NINELIVES_UPDATE_CONTRACTS=1", path, contract.root, err)
			}
		})
	}
}

func TestVersionJSONIdentifiesGoRunnerAndContracts(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"version", "--format", "json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr.String())
	}
	var info VersionInfo
	decoder := json.NewDecoder(&stdout)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&info); err != nil {
		t.Fatal(err)
	}
	if info.Version != VersionInfoVersion || info.Implementation != "go-runner" || info.CLIVersion != version ||
		info.Contracts.RunResult != runner.RunSummaryVersion || info.Contracts.Engine != "9l.engine/1" || info.Contracts.ExecutionReceipt != "execution-receipt/1.0" {
		t.Fatalf("unexpected version info: %+v", info)
	}
	for _, args := range [][]string{{"--version"}, {"version"}, {"version", "--format", "text"}} {
		stdout.Reset()
		if code := run(args, &stdout, &stderr); code != 0 || stdout.String() != "9l "+version+" (Go runner)\n" {
			t.Fatalf("%v: code=%d out=%q", args, code, stdout.String())
		}
	}
	if code := run([]string{"version", "--format", "yaml"}, &stdout, &stderr); code != exitUsage {
		t.Fatalf("invalid format code=%d", code)
	}
}

func TestRunExitCodeSeparatesFailureFromIncomplete(t *testing.T) {
	passed := runner.RunSummary{Outcome: runner.OutcomePassed, Complete: true}
	failed := runner.RunSummary{Outcome: runner.OutcomeFailed}
	incomplete := runner.RunSummary{Outcome: runner.OutcomeIncomplete}
	for _, test := range []struct {
		name            string
		result          runner.RunSummary
		executionFailed bool
		want            int
	}{
		{"passed", passed, false, exitPassed},
		{"failed", failed, false, exitFailed},
		{"incomplete", incomplete, false, exitIncomplete},
		{"passed but interrupted", passed, true, exitIncomplete},
		{"failed but interrupted", failed, true, exitIncomplete},
		{"passed outcome without completeness", runner.RunSummary{Outcome: runner.OutcomePassed}, false, exitIncomplete},
		{"unknown outcome", runner.RunSummary{Outcome: "unknown"}, false, exitIncomplete},
	} {
		if got := runExitCode(test.result, test.executionFailed); got != test.want {
			t.Errorf("%s: exit %d, want %d", test.name, got, test.want)
		}
	}
}

func TestRunSetupErrorsWriteNoResultOrCancelHint(t *testing.T) {
	// A syntactically valid creation record with two selected specs reaches
	// Execute's setup validation without launching Playwright or requiring npm.
	dir := t.TempDir()
	specs := []string{filepath.Join(dir, "a.spec.ts"), filepath.Join(dir, "b.spec.ts")}
	for _, spec := range specs {
		if err := os.WriteFile(spec, []byte("// setup-only fixture\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	record := runner.AgentProvenance{Version: 1, Agent: "codex", Branch: "fixture", Commit: strings.Repeat("a", 40), Repository: strings.Repeat("b", 64), Source: strings.Repeat("c", 64), SourcePath: strings.Repeat("d", 64)}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(dir, "creation.json")
	if err := os.WriteFile(snapshot, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"text", "json"} {
		receipts := filepath.Join(dir, format)
		var stdout, stderr bytes.Buffer
		args := append([]string{"run"}, specs...)
		args = append(args, "--agent-provenance", snapshot, "--receipt-dir", receipts, "--format", format)
		if code := run(args, &stdout, &stderr); code != exitUsage || stdout.Len() != 0 || !strings.Contains(stderr.String(), "requires one exact spec") || strings.Contains(stderr.String(), "cancel") || strings.Contains(stderr.String(), "started") {
			t.Fatalf("setup error produced a run: exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
		}
		if _, err := os.Stat(receipts); !os.IsNotExist(err) {
			t.Fatalf("setup error created run storage: %v", err)
		}
	}
}
