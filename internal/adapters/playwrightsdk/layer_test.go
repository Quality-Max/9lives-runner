package playwrightsdk

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// layerCases are shared with the SDK (packages/playwright/test): a record
// one side accepts and the other rejects would be invalid evidence.
type layerCases struct {
	Classified []struct {
		Name     string            `json:"name"`
		Evidence map[string]string `json:"evidence"`
		Layer    string            `json:"layer"`
	} `json:"classified"`
	Invalid []struct {
		Name   string         `json:"name"`
		Record map[string]any `json:"record"`
	} `json:"invalid"`
	AgentCodes struct {
		Record map[string]any `json:"record"`
		Codes  []string       `json:"codes"`
	} `json:"agentCodes"`
}

func readLayerCases(t *testing.T) layerCases {
	t.Helper()
	data, err := os.ReadFile("../../../testdata/target-layer/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases layerCases
	if err := json.Unmarshal(data, &cases); err != nil || len(cases.Classified) == 0 || len(cases.Invalid) == 0 {
		t.Fatalf("shared layer cases: %v", err)
	}
	return cases
}

// layerFrames is a failed native target test whose typed fill operation
// stopped with the given reason, followed by the driver's layer record.
func layerFrames(target, reason string, layer map[string]any) []map[string]any {
	f := targetFrames()
	for _, frame := range f {
		frame["targetId"] = TargetID(target)
	}
	// hello, required_test, test_begin, step_end, [target_layer], test_end, test_result, end
	f[3]["status"], f[3]["category"], f[3]["operation"], f[3]["reason"] = "failed", "action", "fill", reason
	f[4]["status"], f[4]["expectedStatus"] = "failed", "passed"
	f[5]["outcome"] = "unexpected"
	f[6]["status"] = "failed"
	l := map[string]any{"type": "target_layer", "testId": testKey, "retry": 0, "targetId": TargetID(target), "layer": layer}
	return append(f[:4], append([]map[string]any{l}, f[4:]...)...)
}

func layerRecord(evidence map[string]string, layer string) map[string]any {
	record := map[string]any{"operation": "fill", "reason": "missing_test_id", "layer": layer, "probeMs": 420}
	for field, value := range evidence {
		record[field] = value
	}
	return record
}

func native(target string) runner.AttemptIdentity {
	identity := owner
	identity.Target = target
	return identity
}

func TestLayerFollowsFromItsEvidenceByTheSharedCases(t *testing.T) {
	cases := readLayerCases(t)
	seen := map[string]bool{}
	for _, c := range cases.Classified {
		t.Run(c.Name, func(t *testing.T) {
			e := c.Evidence
			record := runner.TargetLayer{Server: e["server"], Agent: e["agent"], Command: e["command"], LookupBefore: e["lookupBefore"], Control: e["control"], Twin: e["twin"], Snapshot: e["snapshot"], AppTree: e["appTree"], AppProcess: e["appProcess"]}
			if got := runner.ClassifyLayer(record); got != c.Layer {
				t.Fatalf("classified %q, want %q", got, c.Layer)
			}
			seen[c.Layer] = true
			v, err := New().ValidateAttempt(stream(layerFrames("ios:finance", "missing_test_id", layerRecord(e, c.Layer))), native("ios:finance"))
			if err != nil || len(v.TargetLayers) != 1 {
				t.Fatalf("valid record rejected: %+v %v", v, err)
			}
			got := v.TargetLayers[0]
			record.TestID, record.Operation, record.Reason, record.Layer, record.ProbeMS = testKey, "fill", "missing_test_id", c.Layer, 420
			if got != record {
				t.Fatalf("record %+v, want %+v", got, record)
			}
			if len(v.FailedTests) != 1 || v.FailedTests[0].Layer != c.Layer || v.FailedTests[0].Validate() != nil {
				t.Fatalf("the failed test does not name its layer: %+v", v.FailedTests)
			}
			// Any other layer for the same evidence is not this record's.
			for _, other := range runner.FailureLayers {
				if other == c.Layer {
					continue
				}
				if _, err := New().ValidateAttempt(stream(layerFrames("ios:finance", "missing_test_id", layerRecord(e, other))), native("ios:finance")); err == nil {
					t.Fatalf("layer %q accepted for evidence that gives %q", other, c.Layer)
				}
			}
		})
	}
	for _, layer := range runner.FailureLayers {
		if !seen[layer] {
			t.Fatalf("no shared case reaches layer %q", layer)
		}
	}
}

func TestLayerRecordIsClosed(t *testing.T) {
	for _, c := range readLayerCases(t).Invalid {
		t.Run(c.Name, func(t *testing.T) {
			// The shared records are written for a tap that failed.
			f := layerFrames("android:finance", "operation_failed", c.Record)
			f[3]["operation"] = "tap"
			if _, err := New().ValidateAttempt(stream(f), native("android:finance")); err == nil {
				t.Fatal("invalid layer record accepted")
			}
		})
	}
	valid := map[string]string{"server": "alive", "agent": "alive", "command": "none", "lookupBefore": "ok", "control": "absent", "twin": "other-type", "snapshot": "ok", "appTree": "present", "appProcess": "running"}
	for name, change := range map[string]func(map[string]any){
		"an operation the contract does not have": func(l map[string]any) { l["operation"] = "screenshot" },
		"a bound test id":                         func(l map[string]any) { l["testId"] = testKey },
		"what the probe saw":                      func(l map[string]any) { l["twin"] = "XCUIElementTypeSecureTextField" },
		"a tree":                                  func(l map[string]any) { l["source"] = "<XCUIElementTypeApplication/>" },
		"a missing probe time":                    func(l map[string]any) { delete(l, "probeMs") },
		"a null token":                            func(l map[string]any) { l["appTree"] = nil },
	} {
		t.Run(name, func(t *testing.T) {
			l := layerRecord(valid, runner.LayerAppAccessibility)
			change(l)
			if _, err := New().ValidateAttempt(stream(layerFrames("ios:finance", "missing_test_id", l)), native("ios:finance")); err == nil {
				t.Fatal("invalid layer record accepted")
			}
		})
	}
}

// The agent's code for a refused fill reaches the receipt and the failed
// test beside it, and only for the native Android driver.
func TestAgentCodeExplainsOneRefusedAndroidFill(t *testing.T) {
	shared := readLayerCases(t).AgentCodes
	if !slices.Equal(shared.Codes, runner.AgentFailureCodes) {
		t.Fatalf("agent codes %v, want %v", runner.AgentFailureCodes, shared.Codes)
	}
	frames := func(target, code string) []map[string]any {
		record := maps.Clone(shared.Record)
		record["agentCode"] = code
		return layerFrames(target, "operation_failed", record)
	}
	for _, code := range shared.Codes {
		v, err := New().ValidateAttempt(stream(frames("android:finance", code)), native("android:finance"))
		if err != nil || len(v.TargetLayers) != 1 || v.TargetLayers[0].AgentCode != code {
			t.Fatalf("%s: record %+v %v", code, v, err)
		}
		// A code explains the failure. It changes neither class nor layer.
		want := runner.FailedTestSummary{TestID: testKey, Class: runner.FailureOther, Status: "failed", Step: "action", Operation: "fill", Reason: "operation_failed",
			Layer: runner.LayerUnknown, AgentCode: code, FailedSteps: 1, Attempts: 1}
		if v.FailureCount != 1 || v.FailedTests[0] != want || want.Validate() != nil {
			t.Fatalf("%s: summary %+v, want %+v", code, v.FailedTests[0], want)
		}
	}
	for _, target := range []string{"ios:finance", "android-fake:finance"} {
		if _, err := New().ValidateAttempt(stream(frames(target, "focusLost")), native(target)); err == nil {
			t.Fatalf("%s: a native Android agent code accepted", target)
		}
	}
	// A failure attributed to another step does not borrow the code.
	other := frames("android:finance", "focusLost")
	other[3]["reason"] = "missing_test_id"
	v, err := New().ValidateAttempt(stream(other), native("android:finance"))
	if err != nil || v.FailedTests[0].Layer != "" || v.FailedTests[0].AgentCode != "" {
		t.Fatalf("an agent code was attributed to another failure: %+v %v", v, err)
	}
}

func TestLayerBelongsToOneFailedNativeTest(t *testing.T) {
	evidence := map[string]string{"server": "alive", "agent": "unreachable", "command": "failed", "lookupBefore": "ok", "control": "unread", "twin": "unread", "snapshot": "unread", "appTree": "unread", "appProcess": "running"}
	frames := func(target string) []map[string]any {
		return layerFrames(target, "operation_failed", func() map[string]any {
			l := layerRecord(evidence, runner.LayerAutomation)
			l["reason"] = "operation_failed"
			return l
		}())
	}
	for _, target := range []string{"ios:finance", "android:finance", "android-fake:finance"} {
		v, err := New().ValidateAttempt(stream(frames(target)), native(target))
		if err != nil || len(v.TargetLayers) != 1 || v.TargetLayers[0].TestID != testKey || v.TargetLayers[0].Layer != runner.LayerAutomation || v.FailureCount != 1 {
			t.Fatalf("%s: layer not bound: %+v %v", target, v, err)
		}
		if !strings.Contains(v.Description, "1 failed test(s) carry a driver-probed failure layer") {
			t.Fatalf("%s: description omits the layer: %s", target, v.Description)
		}
		want := runner.FailedTestSummary{TestID: testKey, Class: runner.FailureOther, Status: "failed", Step: "action", Operation: "fill", Reason: "operation_failed", Layer: runner.LayerAutomation, FailedSteps: 1, Attempts: 1}
		if got := v.FailedTests[0]; got != want {
			t.Fatalf("%s: summary %+v, want %+v", target, got, want)
		}
	}
	web := frames("web:finance")
	if _, err := New().ValidateAttempt(stream(web), native("web:finance")); err == nil {
		t.Fatal("web target accepted a native layer record")
	}
	twice := frames("ios:finance")
	twice = append(twice[:5], append([]map[string]any{twice[4]}, twice[5:]...)...)
	if _, err := New().ValidateAttempt(stream(twice), native("ios:finance")); err == nil {
		t.Fatal("second layer record accepted")
	}
	passing := frames("android-fake:finance")
	passing[3]["status"], passing[3]["category"], passing[3]["operation"] = "passed", "assertion", "assert-text"
	passing[5]["status"], passing[6]["outcome"], passing[7]["status"] = "passed", "expected", "passed"
	delete(passing[3], "reason")
	if _, err := New().ValidateAttempt(stream(passing), native("android-fake:finance")); err == nil || !strings.Contains(err.Error(), "failure layer") {
		t.Fatalf("a passed test cannot carry a failure layer: %v", err)
	}
	foreign := frames("ios:finance")
	foreign[4]["testId"] = strings.Repeat("0", 64)
	if _, err := New().ValidateAttempt(stream(foreign), native("ios:finance")); err == nil {
		t.Fatal("a layer record for another test accepted")
	}
	late := frames("ios:finance")
	late[4], late[5] = late[5], late[4]
	if _, err := New().ValidateAttempt(stream(late), native("ios:finance")); err == nil {
		t.Fatal("a layer record after its test ended accepted")
	}
	extra := frames("ios:finance")
	extra[4]["source"] = "<XCUIElementTypeApplication/>"
	if _, err := New().ValidateAttempt(stream(extra), native("ios:finance")); err == nil {
		t.Fatal("a layer frame with an extra field accepted")
	}
	// A record probed for another operation or reason stays in the receipt
	// and is not put beside the step the failure is attributed to.
	other := frames("ios:finance")
	other[4]["layer"].(map[string]any)["operation"] = "tap"
	v, err := New().ValidateAttempt(stream(other), native("ios:finance"))
	if err != nil || len(v.TargetLayers) != 1 || v.FailedTests[0].Layer != "" {
		t.Fatalf("a layer probed for another operation was attributed: %+v %v", v, err)
	}
}
