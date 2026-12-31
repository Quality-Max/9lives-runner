package playwrightsdk

import (
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// setupFrames is a failed native target test whose driver classified the
// device as locked before any application operation.
func setupFrames(target string, setup map[string]any) []map[string]any {
	f := targetFrames()
	for _, frame := range f {
		frame["targetId"] = TargetID(target)
	}
	// hello, required_test, test_begin, [target_setup], step_end, test_end, test_result, end
	f[3]["status"] = "failed"
	f[4]["status"], f[4]["expectedStatus"] = "failed", "passed"
	f[5]["outcome"] = "unexpected"
	f[6]["status"] = "failed"
	s := map[string]any{"type": "target_setup", "testId": testKey, "retry": 0, "targetId": TargetID(target), "setup": setup}
	return append(f[:3], append([]map[string]any{s}, f[3:]...)...)
}

func blocked() map[string]any {
	return map[string]any{"classification": "blocked", "reason": "device-locked", "stage": "open"}
}

func TestSetupClassificationIsBoundAndKeepsTheTestFailed(t *testing.T) {
	for _, target := range []string{"android:finance", "android-fake:finance"} {
		identity := owner
		identity.Target = target
		v, err := New().ValidateAttempt(stream(setupFrames(target, blocked())), identity)
		if err != nil || len(v.TargetSetup) != 1 || v.TargetSetup[0].TestID != testKey || v.TargetSetup[0].Classification != runner.SetupBlocked || v.TargetSetup[0].Reason != "device-locked" || v.FailureCount != 1 {
			t.Fatalf("%s: setup classification not bound: %+v %v", target, v, err)
		}
		if !strings.Contains(v.Description, "1 test(s) carry a driver setup classification") {
			t.Fatalf("%s: description omits the classification: %s", target, v.Description)
		}
	}
	identity := owner
	identity.Target = "web:finance"
	if _, err := New().ValidateAttempt(stream(setupFrames("web:finance", blocked())), identity); err == nil {
		t.Fatal("web target accepted a native setup classification")
	}
}

func TestOpenPhaseNamesOnlyTheFailedOpen(t *testing.T) {
	identity := owner
	identity.Target = "android:finance"
	for _, phase := range runner.SetupPhases {
		setup := map[string]any{"classification": "unknown", "reason": "device-state-unknown", "stage": "open", "phase": phase}
		f := setupFrames(identity.Target, setup)
		f[4]["category"], f[4]["operation"], f[4]["reason"] = "action", "open", "operation_timeout"
		v, err := New().ValidateAttempt(stream(f), identity)
		if err != nil || len(v.FailedTests) != 1 || v.FailedTests[0].SetupPhase != phase || v.FailedTests[0].Class != runner.FailureActionTimeout || v.FailedTests[0].Validate() != nil {
			t.Fatalf("failed open in %s: %+v %v", phase, v.FailedTests, err)
		}
		v, err = New().ValidateAttempt(stream(setupFrames(identity.Target, setup)), identity)
		if err != nil || len(v.FailedTests) != 1 || v.FailedTests[0].SetupPhase != "" {
			t.Fatalf("unrelated failed assertion in %s: %+v %v", phase, v.FailedTests, err)
		}
	}
}

func TestHostGatewayFailureIsBoundToGatewayOrLegacyBoot(t *testing.T) {
	identity := owner
	identity.Target = "android:finance"
	s := map[string]any{"classification": "blocked", "reason": "host-gateway-unreachable", "stage": "open"}
	for _, phase := range []string{"gateway", "boot"} {
		s["phase"] = phase
		v, err := New().ValidateAttempt(stream(setupFrames(identity.Target, s)), identity)
		if err != nil || len(v.TargetSetup) != 1 || v.TargetSetup[0].Reason != s["reason"] || v.FailureCount != 1 {
			t.Fatalf("expected failed setup, got %+v %v", v, err)
		}
	}
	for _, phase := range []string{"", "metadata"} {
		s["phase"] = phase
		if _, err := New().ValidateAttempt(stream(setupFrames(identity.Target, s)), identity); err == nil {
			t.Fatalf("accepted host gateway failure in phase %q", phase)
		}
	}
}

func TestUnclearGatewayAnswerIsBoundToTheGatewayPhase(t *testing.T) {
	identity := owner
	identity.Target = "android:finance"
	for _, reason := range []string{"gateway-ping-error", "gateway-route-changed", "gateway-adb-failed", "gateway-reply-unrecognized"} {
		s := map[string]any{"classification": "unknown", "reason": reason, "stage": "open", "phase": "gateway"}
		v, err := New().ValidateAttempt(stream(setupFrames(identity.Target, s)), identity)
		if err != nil || len(v.TargetSetup) != 1 || v.TargetSetup[0].Reason != reason || v.FailureCount != 1 {
			t.Fatalf("expected failed setup, got %+v %v", v, err)
		}
		for name, change := range map[string]map[string]any{
			"other phase": {"phase": "boot"}, "no phase": {"phase": ""}, "blocked": {"classification": "blocked"}, "recheck": {"stage": "recheck"},
		} {
			bad := map[string]any{}
			for k, value := range s {
				bad[k] = value
			}
			for k, value := range change {
				bad[k] = value
			}
			if _, err := New().ValidateAttempt(stream(setupFrames(identity.Target, bad)), identity); err == nil {
				t.Fatalf("accepted %s with %s", reason, name)
			}
		}
	}
}

func TestRejectedDriverConfigurationIsSetupBeforeOpen(t *testing.T) {
	record := func(change map[string]any) map[string]any {
		s := map[string]any{"classification": "mismatch", "reason": "driver-configuration", "stage": "open"}
		for k, value := range change {
			s[k] = value
		}
		return s
	}
	for _, target := range []string{"android:finance", "ios:finance"} {
		identity := owner
		identity.Target = target
		// The factory throws inside the fixture, so no target operation ran.
		f := setupFrames(target, record(nil))
		f[4]["category"] = "fixture"
		delete(f[4], "operation")
		v, err := New().ValidateAttempt(stream(f), identity)
		if err != nil || len(v.TargetSetup) != 1 || v.FailureCount != 1 || len(v.FailedTests) != 1 {
			t.Fatalf("%s: rejected configuration not recorded: %+v %v", target, v, err)
		}
		if got := v.FailedTests[0]; got.Class != runner.FailureSetup || got.Setup != runner.SetupMismatch || got.Step != "fixture" || got.Operation != "" || got.Layer != "" || got.Validate() != nil {
			t.Fatalf("%s: rejected configuration reads as another failure: %+v", target, got)
		}
		for name, change := range map[string]map[string]any{
			"a phase": {"phase": "artifact"}, "a recheck": {"stage": "recheck"}, "another class": {"classification": "unknown"},
		} {
			if _, err := New().ValidateAttempt(stream(setupFrames(target, record(change))), identity); err == nil {
				t.Fatalf("%s: accepted a driver configuration with %s", target, name)
			}
		}
	}
	identity := owner
	identity.Target = "web:finance"
	if _, err := New().ValidateAttempt(stream(setupFrames("web:finance", record(nil))), identity); err == nil {
		t.Fatal("web target accepted a native driver configuration")
	}
}

func TestSetupClassificationRejectsPassingTestsUnlessRecovered(t *testing.T) {
	identity := owner
	identity.Target = "android-fake:finance"
	passing := func(setup map[string]any) []map[string]any {
		f := setupFrames("android-fake:finance", setup)
		f[4]["status"], f[5]["status"], f[6]["outcome"], f[7]["status"] = "passed", "passed", "expected", "passed"
		return f
	}
	if _, err := New().ValidateAttempt(stream(passing(blocked())), identity); err == nil || !strings.Contains(err.Error(), "unrecovered setup classification") {
		t.Fatalf("a locked device cannot pass: %v", err)
	}
	dirty := map[string]any{"classification": "dirty", "reason": "extra-window", "stage": "open", "recovery": map[string]any{"method": "back", "presses": 2, "restored": true}}
	v, err := New().ValidateAttempt(stream(passing(dirty)), identity)
	if err != nil || v.FailureCount != 0 || len(v.TargetSetup) != 1 || v.TargetSetup[0].Recovery == nil || !v.TargetSetup[0].Recovery.Restored || v.TargetSetup[0].Recovery.Presses != 2 {
		t.Fatalf("recovered baseline must let the test pass with its record: %+v %v", v, err)
	}
	unrestored := map[string]any{"classification": "dirty", "reason": "extra-window", "stage": "open", "recovery": map[string]any{"method": "back", "presses": 3, "restored": false}}
	if _, err := New().ValidateAttempt(stream(passing(unrestored)), identity); err == nil {
		t.Fatal("an unrestored recovery cannot pass")
	}
	if v, err := New().ValidateAttempt(stream(setupFrames("android-fake:finance", unrestored)), identity); err != nil || v.FailureCount != 1 {
		t.Fatalf("an unrestored recovery keeps a failed test failed: %+v %v", v, err)
	}
}

func TestSetupClassificationIsClosed(t *testing.T) {
	identity := owner
	identity.Target = "android-fake:finance"
	cases := map[string]map[string]any{
		"unknown classification": {"classification": "flaky", "reason": "device-locked", "stage": "open"},
		"reason outside class":   {"classification": "dirty", "reason": "device-locked", "stage": "open"},
		"mismatch has no reason": {"classification": "mismatch", "reason": "device-locked", "stage": "open"},
		"unknown stage":          {"classification": "blocked", "reason": "device-locked", "stage": "teardown"},
		"content":                {"classification": "blocked", "reason": "PIN 1234 shown on lock screen", "stage": "open"},
		"extra field":            {"classification": "blocked", "reason": "device-locked", "stage": "open", "screen": "content"},
		"bound test id":          {"classification": "blocked", "reason": "device-locked", "stage": "open", "testId": testKey},
		"recovery for blocked":   {"classification": "blocked", "reason": "device-locked", "stage": "open", "recovery": map[string]any{"method": "back", "presses": 1, "restored": true}},
		"recovery on recheck":    {"classification": "dirty", "reason": "extra-window", "stage": "recheck", "recovery": map[string]any{"method": "back", "presses": 1, "restored": true}},
		"unknown recovery":       {"classification": "dirty", "reason": "extra-window", "stage": "open", "recovery": map[string]any{"method": "clear-data", "presses": 1, "restored": true}},
		"unbounded presses":      {"classification": "dirty", "reason": "extra-window", "stage": "open", "recovery": map[string]any{"method": "back", "presses": 17, "restored": true}},
		"open recovery":          {"classification": "dirty", "reason": "extra-window", "stage": "open", "recovery": map[string]any{"method": "back", "presses": 1, "restored": true, "note": "x"}},
		"unknown phase":          {"classification": "unknown", "reason": "device-state-unknown", "stage": "open", "phase": "open_install"},
		"phase content":          {"classification": "unknown", "reason": "device-state-unknown", "stage": "open", "phase": "/Users/me/App.app"},
		"empty phase":            {"classification": "unknown", "reason": "device-state-unknown", "stage": "open", "phase": ""},
		"phase on recheck":       {"classification": "observer", "reason": "window-gone-element-displayed", "stage": "recheck", "phase": "session"},
		"phase with recovery":    {"classification": "dirty", "reason": "extra-window", "stage": "open", "phase": "install", "recovery": map[string]any{"method": "back", "presses": 1, "restored": true}},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := New().ValidateAttempt(stream(setupFrames("android-fake:finance", setup)), identity); err == nil {
				t.Fatal("invalid setup classification accepted")
			}
		})
	}
	for name, change := range map[string]func([]map[string]any) []map[string]any{
		"duplicate": func(f []map[string]any) []map[string]any {
			return append(f[:4], append([]map[string]any{f[3]}, f[4:]...)...)
		},
		"before begin": func(f []map[string]any) []map[string]any { f[2], f[3] = f[3], f[2]; return f },
		"after end":    func(f []map[string]any) []map[string]any { f[3], f[4], f[5] = f[4], f[5], f[3]; return f },
		"foreign test": func(f []map[string]any) []map[string]any { f[3]["testId"] = strings.Repeat("c", 64); return f },
		"wrong retry":  func(f []map[string]any) []map[string]any { f[3]["retry"] = 1; return f },
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := New().ValidateAttempt(stream(change(setupFrames("android-fake:finance", blocked()))), identity); err == nil {
				t.Fatal("misplaced setup classification accepted")
			}
		})
	}
}

func TestObserverClassificationOnlyAfterAnAssertion(t *testing.T) {
	identity := owner
	identity.Target = "android-fake:finance"
	observer := map[string]any{"classification": "observer", "reason": "window-gone-element-displayed", "stage": "recheck"}
	v, err := New().ValidateAttempt(stream(setupFrames("android-fake:finance", observer)), identity)
	if err != nil || len(v.TargetSetup) != 1 || v.TargetSetup[0].Classification != runner.SetupObserver || v.FailureCount != 1 {
		t.Fatalf("observer classification not bound: %+v %v", v, err)
	}
	for name, setup := range map[string]map[string]any{
		"at open":        {"classification": "observer", "reason": "window-gone-element-displayed", "stage": "open"},
		"foreign reason": {"classification": "observer", "reason": "device-locked", "stage": "recheck"},
	} {
		if _, err := New().ValidateAttempt(stream(setupFrames("android-fake:finance", setup)), identity); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}

func diagnosticFrames(diagnostic map[string]any) []map[string]any {
	f := setupFrames("android-fake:finance", blocked())
	f[3] = map[string]any{"type": "target_diagnostic", "testId": testKey, "retry": 0, "targetId": TargetID("android-fake:finance"), "diagnostic": diagnostic}
	return f
}

func TestTargetDiagnosticIsBoundedMetadataOnAFailedTest(t *testing.T) {
	identity := owner
	identity.Target = "android-fake:finance"
	full := map[string]any{"operation": "assert-hidden", "reason": "assertion_failed", "elapsedMs": 10000, "x": 390, "y": 790, "point": true, "viewportWidth": 1080, "viewportHeight": 2340, "windowsBefore": 2, "windowsAfter": 1, "focusBefore": "app", "focusAfter": "app"}
	v, err := New().ValidateAttempt(stream(diagnosticFrames(full)), identity)
	if err != nil || len(v.TargetDiagnostics) != 1 || v.TargetDiagnostics[0].TestID != testKey || v.TargetDiagnostics[0].WindowsBefore != 2 || !v.TargetDiagnostics[0].Point || !strings.Contains(v.Description, "1 opt-in failure diagnostic(s)") {
		t.Fatalf("diagnostic not bound: %+v %v", v, err)
	}
	minimal := map[string]any{"operation": "tap-at", "reason": "deadline", "elapsedMs": 5000, "windowsBefore": -1, "windowsAfter": -1}
	if _, err := New().ValidateAttempt(stream(diagnosticFrames(minimal)), identity); err != nil {
		t.Fatalf("minimal diagnostic rejected: %v", err)
	}
	passing := diagnosticFrames(minimal)
	passing[4]["status"], passing[5]["status"], passing[6]["outcome"], passing[7]["status"] = "passed", "passed", "expected", "passed"
	if _, err := New().ValidateAttempt(stream(passing), identity); err == nil {
		t.Fatal("a diagnostic belongs to a failed test only")
	}
	skipped := diagnosticFrames(minimal)
	skipped[4]["status"], skipped[5]["status"], skipped[5]["expectedStatus"], skipped[6]["outcome"], skipped[6]["skipKey"], skipped[7]["status"] = "passed", "skipped", "skipped", "skipped", SkipPinKey("pinned skip"), "passed"
	if _, err := New().ValidateAttempt(stream(skipped), identity); err == nil || !strings.Contains(err.Error(), "failure diagnostic") {
		t.Fatalf("a skipped test cannot carry a failure diagnostic: %v", err)
	}
	for name, change := range map[string]func(map[string]any){
		"unknown operation":  func(d map[string]any) { d["operation"] = "screenshot" },
		"content reason":     func(d map[string]any) { d["reason"] = "Close model picker still displayed" },
		"negative elapsed":   func(d map[string]any) { d["elapsedMs"] = -1 },
		"point without flag": func(d map[string]any) { d["x"] = 5 },
		"flag without y":     func(d map[string]any) { d["point"] = true; d["x"] = 5 },
		"flag alone":         func(d map[string]any) { d["point"] = true },
		"flag false":         func(d map[string]any) { d["point"] = false; d["x"] = 5; d["y"] = 5 },
		"half viewport":      func(d map[string]any) { d["viewportWidth"] = 100 },
		"unbounded windows":  func(d map[string]any) { d["windowsBefore"] = 2000 },
		"focus content":      func(d map[string]any) { d["focusAfter"] = "com.example.Dialog" },
		"extra field":        func(d map[string]any) { d["screenshot"] = "base64" },
		"bound id":           func(d map[string]any) { d["testId"] = testKey },
		"missing windows":    func(d map[string]any) { delete(d, "windowsAfter") },
	} {
		t.Run(name, func(t *testing.T) {
			d := map[string]any{}
			for k, v := range minimal {
				d[k] = v
			}
			change(d)
			if _, err := New().ValidateAttempt(stream(diagnosticFrames(d)), identity); err == nil {
				t.Fatal("invalid diagnostic accepted")
			}
		})
	}
	twice := diagnosticFrames(minimal)
	twice = append(twice[:4], append([]map[string]any{twice[3]}, twice[4:]...)...)
	if _, err := New().ValidateAttempt(stream(twice), identity); err == nil {
		t.Fatal("second diagnostic accepted")
	}
	identity.Target = "web:finance"
	web := diagnosticFrames(minimal)
	for _, frame := range web {
		frame["targetId"] = TargetID("web:finance")
	}
	if _, err := New().ValidateAttempt(stream(web), identity); err == nil {
		t.Fatal("web target accepted a native diagnostic")
	}
}

func TestSetupRecordsPerStage(t *testing.T) {
	identity := owner
	identity.Target = "android-fake:finance"
	recovered := map[string]any{"classification": "dirty", "reason": "extra-window", "stage": "open", "recovery": map[string]any{"method": "back", "presses": 1, "restored": true}}
	rechecked := map[string]any{"classification": "blocked", "reason": "device-locked", "stage": "recheck"}
	with := func(first, second map[string]any) []map[string]any {
		f := setupFrames("android-fake:finance", first)
		s := map[string]any{"type": "target_setup", "testId": testKey, "retry": 0, "targetId": TargetID("android-fake:finance"), "setup": second}
		return append(f[:4], append([]map[string]any{s}, f[4:]...)...)
	}
	v, err := New().ValidateAttempt(stream(with(recovered, rechecked)), identity)
	if err != nil || len(v.TargetSetup) != 2 || v.TargetSetup[0].Stage != runner.SetupStageOpen || v.TargetSetup[1].Stage != runner.SetupStageRecheck {
		t.Fatalf("recovered baseline then lock not kept: %+v %v", v, err)
	}
	if !strings.Contains(v.Description, "1 test(s) carry a driver setup classification") {
		t.Fatalf("two records for one test count as one test: %s", v.Description)
	}
	for name, frames := range map[string][]map[string]any{
		"two rechecks":       with(rechecked, rechecked),
		"two open records":   with(recovered, recovered),
		"open after recheck": with(rechecked, recovered),
	} {
		if _, err := New().ValidateAttempt(stream(frames), identity); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	passing := with(recovered, rechecked)
	passing[5]["status"], passing[6]["status"], passing[7]["outcome"], passing[8]["status"] = "passed", "passed", "expected", "passed"
	if _, err := New().ValidateAttempt(stream(passing), identity); err == nil {
		t.Fatal("a recheck record cannot accompany a passed test")
	}
}

// An open failure names its fixed phase, and a rejected app its closed
// reason, so a receipt says which part of open failed (#289).
func TestSetupOpenPhaseIsRecorded(t *testing.T) {
	identity := owner
	identity.Target = "ios:finance"
	for _, setup := range []map[string]any{
		{"classification": "mismatch", "reason": "build-installed", "stage": "open", "phase": "install"},
		{"classification": "mismatch", "reason": "runtime-metadata", "stage": "open", "phase": "metadata"},
		{"classification": "mismatch", "reason": "build-tree", "stage": "open", "phase": "artifact"},
		{"classification": "mismatch", "reason": "build-platform", "stage": "open", "phase": "artifact"},
		{"classification": "unknown", "reason": "device-state-unknown", "stage": "open", "phase": "session"},
	} {
		v, err := New().ValidateAttempt(stream(setupFrames("ios:finance", setup)), identity)
		if err != nil || len(v.TargetSetup) != 1 || v.TargetSetup[0].Phase != setup["phase"] || v.TargetSetup[0].Reason != setup["reason"] || v.FailureCount != 1 {
			t.Fatalf("%v: phase not recorded: %+v %v", setup, v.TargetSetup, err)
		}
	}
	// A record without a phase (every driver before this one) stays valid.
	if v, err := New().ValidateAttempt(stream(setupFrames("ios:finance", blocked())), identity); err != nil || v.TargetSetup[0].Phase != "" {
		t.Fatalf("phase-less record rejected: %v", err)
	}
}

func TestAndroidLaunchReasonsAreClosedAndScoped(t *testing.T) {
	identity := owner
	identity.Target = "android:finance"
	for _, reason := range []string{"launch-command-failed", "launch-rejected", "launch-invalid-report", "launch-activity-mismatch",
		"launch-am-timeout", "launch-activity-unverified", "launch-window-unverified", "launch-configuration-unsettled"} {
		setup := map[string]any{"classification": "unknown", "reason": reason, "stage": "open", "phase": "launch"}
		f := setupFrames(identity.Target, setup)
		f[4]["category"], f[4]["operation"], f[4]["reason"] = "action", "open", "operation_failed"
		v, err := New().ValidateAttempt(stream(f), identity)
		if err != nil || len(v.TargetSetup) != 1 || v.TargetSetup[0].Reason != reason || v.FailureCount != 1 ||
			len(v.FailedTests) != 1 || v.FailedTests[0].SetupPhase != "launch" || v.FailedTests[0].Reason != "operation_failed" {
			t.Fatalf("launch %s: %+v %v", reason, v, err)
		}
		for _, target := range []string{"ios:finance", "android-fake:finance"} {
			other := identity
			other.Target = target
			if _, err := New().ValidateAttempt(stream(setupFrames(target, setup)), other); err == nil {
				t.Fatalf("accepted %s for %s", reason, target)
			}
		}
		setup["phase"] = "focus"
		if _, err := New().ValidateAttempt(stream(f), identity); err == nil {
			t.Fatalf("accepted %s outside launch", reason)
		}
	}
	setup := map[string]any{"classification": "unknown", "reason": "launch-private", "stage": "open", "phase": "launch"}
	if _, err := New().ValidateAttempt(stream(setupFrames(identity.Target, setup)), identity); err == nil {
		t.Fatal("accepted free-form launch reason")
	}
}
