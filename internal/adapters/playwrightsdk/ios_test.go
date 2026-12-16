package playwrightsdk

import (
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

func iosRuntimeFrame() map[string]any {
	return map[string]any{"type": "ios_runtime", "testId": testKey, "retry": 0, "targetId": TargetID("ios:finance"), "iosRuntime": map[string]any{
		"bundleId": "dev.ninelives.fixture", "appSHA256": strings.Repeat("a", 64), "version": "1.0", "build": "1",
		"runtime": "com.apple.CoreSimulator.SimRuntime.iOS-18-5", "deviceType": "com.apple.CoreSimulator.SimDeviceType.iPhone-16", "os": "18.5", "architecture": "arm64", "xcode": "16.4", "appium": "3.8.0", "xcuitest": "10.43.1", "worker": strings.Repeat("b", 64), "viewportWidth": "390", "viewportHeight": "844",
	}}
}
func iosFrames() []map[string]any {
	f := targetFrames()
	for _, frame := range f {
		frame["targetId"] = TargetID("ios:finance")
	}
	return append(f[:3], append([]map[string]any{iosRuntimeFrame()}, f[3:]...)...)
}
func TestIOSRuntimeRequiredAndBoundToAttemptTestAndPlatform(t *testing.T) {
	identity := owner
	identity.Target = "ios:finance"
	v, err := New().ValidateAttempt(stream(iosFrames()), identity)
	if err != nil || len(v.IOSRuntimes) != 1 || v.IOSRuntimes[0].TestID != testKey || v.TargetAssertions != 1 || len(v.AndroidRuntimes) != 0 {
		t.Fatalf("runtime attribution: %+v %v", v, err)
	}
	cases := map[string]func([]map[string]any) []map[string]any{
		"missing": func(f []map[string]any) []map[string]any { return append(f[:3], f[4:]...) },
		"duplicate": func(f []map[string]any) []map[string]any {
			return append(f[:4], append([]map[string]any{iosRuntimeFrame()}, f[4:]...)...)
		},
		"foreign test":  func(f []map[string]any) []map[string]any { f[3]["testId"] = strings.Repeat("c", 64); return f },
		"stale attempt": func(f []map[string]any) []map[string]any { f[3]["attemptId"] = "stale"; return f },
		"retry":         func(f []map[string]any) []map[string]any { f[3]["retry"] = 1; return f },
		"late":          func(f []map[string]any) []map[string]any { f[3], f[5] = f[5], f[3]; return f },
		"android payload": func(f []map[string]any) []map[string]any {
			f[3]["type"] = "target_runtime"
			f[3]["runtime"] = f[3]["iosRuntime"]
			delete(f[3], "iosRuntime")
			return f
		},
		"extra content": func(f []map[string]any) []map[string]any {
			f[3]["iosRuntime"].(map[string]any)["screen"] = "private"
			return f
		},
		"wrong runtime": func(f []map[string]any) []map[string]any {
			f[3]["iosRuntime"].(map[string]any)["os"] = "18.4"
			return f
		},
		"wrong tooling": func(f []map[string]any) []map[string]any {
			f[3]["iosRuntime"].(map[string]any)["xcuitest"] = "10.43.2"
			return f
		},
		"missing hash": func(f []map[string]any) []map[string]any {
			delete(f[3]["iosRuntime"].(map[string]any), "appSHA256")
			return f
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := New().ValidateAttempt(stream(change(iosFrames())), identity); err == nil {
				t.Fatal("invalid iOS evidence accepted")
			}
		})
	}
	for _, target := range []string{"android:finance", "web:finance"} {
		identity.Target = target
		f := iosFrames()
		for _, frame := range f {
			frame["targetId"] = TargetID(target)
		}
		if _, err := New().ValidateAttempt(stream(f), identity); err == nil {
			t.Fatal("cross-platform runtime accepted")
		}
	}
}

// CFBundleVersion and CFBundleShortVersionString of shipped apps are often CI
// build numbers or dates; the os and xcode fields keep their tighter bound.
func TestIOSRuntimeAcceptsRealAppBuildNumbers(t *testing.T) {
	base := runner.IOSRuntime{BundleID: "dev.ninelives.fixture", AppSHA256: strings.Repeat("a", 64), Version: "1.0", Build: "1",
		Runtime: "com.apple.CoreSimulator.SimRuntime.iOS-18-5", DeviceType: "com.apple.CoreSimulator.SimDeviceType.iPhone-16", OS: "18.5",
		Architecture: "arm64", Xcode: "16.4", Appium: "3.8.0", XCUITest: "10.43.1", Worker: strings.Repeat("b", 64), ViewportWidth: "390", ViewportHeight: "844"}
	for _, value := range []string{"1234", "20261121", "2026.11.0", "1.2.3.4", "4294967295"} {
		r := base
		r.Build, r.Version = value, value
		if !validIOSRuntime(r) {
			t.Fatalf("version/build %q rejected", value)
		}
	}
	for _, value := range []string{"", "1.2.3.4.5", "12345678901", "1a", "1..2", "1.0 (42)"} {
		r := base
		r.Build = value
		if validIOSRuntime(r) {
			t.Fatalf("build %q accepted", value)
		}
	}
	r := base
	r.OS, r.Runtime = "1800.5", "com.apple.CoreSimulator.SimRuntime.iOS-1800-5"
	if validIOSRuntime(r) {
		t.Fatal("os keeps its tighter bound")
	}
}

func TestIOSAgentAttribution(t *testing.T) {
	identity := owner
	identity.Target = "ios:finance"
	native := func() []map[string]any {
		frames := iosFrames()
		rt := frames[3]["iosRuntime"].(map[string]any)
		delete(rt, "appium")
		delete(rt, "xcuitest")
		rt["deviceProtocol"] = "9l.device/1"
		rt["agentSHA256"] = strings.Repeat("c", 64)
		return frames
	}
	v, err := New().ValidateAttempt(stream(native()), identity)
	if err != nil || len(v.IOSRuntimes) != 1 || v.IOSRuntimes[0].DeviceProtocol != "9l.device/1" ||
		v.IOSRuntimes[0].Appium != "" || v.IOSRuntimes[0].AgentSHA256 != strings.Repeat("c", 64) {
		t.Fatalf("native runtime attribution: %+v %v", v, err)
	}
	for name, change := range map[string]func(map[string]any){
		"mixed":     func(r map[string]any) { r["appium"] = "3.8.0" },
		"missing":   func(r map[string]any) { delete(r, "agentSHA256") },
		"foreign":   func(r map[string]any) { r["deviceProtocol"] = "9l.device/2" },
		"malformed": func(r map[string]any) { r["agentSHA256"] = "unknown" },
		"null":      func(r map[string]any) { r["deviceProtocol"] = nil },
	} {
		t.Run(name, func(t *testing.T) {
			f := native()
			change(f[3]["iosRuntime"].(map[string]any))
			if _, err := New().ValidateAttempt(stream(f), identity); err == nil {
				t.Fatal("invalid agent evidence accepted")
			}
		})
	}
}

func TestNativeFlowEvidence(t *testing.T) {
	id := owner
	id.Target = "ios:finance"
	second := strings.Repeat("d", 64)
	batch := func() []map[string]any {
		a, b := iosFrames(), iosFrames()
		a[0]["totalTests"] = 2
		for _, f := range [][]map[string]any{a, b} {
			r := f[3]["iosRuntime"].(map[string]any)
			delete(r, "appium")
			delete(r, "xcuitest")
			r["deviceProtocol"] = "9l.device/1"
			r["agentSHA256"] = strings.Repeat("c", 64)
		}
		for _, frame := range b {
			if frame["testId"] != nil {
				frame["testId"] = second
			}
		}
		b[4]["stepId"] = "step-2"
		a[5]["deviceReuse"] = "first"
		b[5]["deviceReuse"] = "reused"
		return []map[string]any{a[0], a[1], b[1], a[2], a[3], a[4], a[5], b[2], b[3], b[4], b[5], a[6], b[6], a[7]}
	}
	raw := stream(batch())
	v, err := New().ValidateAttempt(raw, id)
	if err != nil || len(v.Tests) != 2 || v.Tests[1].DeviceReuse != "reused" || v.Tests[1].TargetAssertions != 1 || v.Tests[1].AttemptID != id.FlowAttempt(second) || v.Tests[0].AttemptID == v.Tests[1].AttemptID {
		t.Fatalf("invalid flow evidence: %v %+v", err, v.Tests)
	}
	for name, change := range map[string]func([]map[string]any){
		"foreign worker":  func(f []map[string]any) { f[8]["iosRuntime"].(map[string]any)["worker"] = second },
		"other build":     func(f []map[string]any) { f[8]["iosRuntime"].(map[string]any)["appSHA256"] = second },
		"first reuse":     func(f []map[string]any) { f[6]["deviceReuse"] = "reused" },
		"unknown":         func(f []map[string]any) { f[10]["deviceReuse"] = "unexpected" },
		"concurrent":      func(f []map[string]any) { f[6], f[7] = f[7], f[6] },
		"duplicate owner": func(f []map[string]any) { f[10]["deviceReuse"] = "fresh" },
	} {
		f := batch()
		change(f)
		if _, err := New().ValidateAttempt(stream(f), id); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if ids := New().NativeTestIDs(stream(batch()[:4]), id); len(ids) != 2 || ids[1] != second {
		t.Fatal("missing interrupted manifest")
	}
	if ids := New().NativeTestIDs(stream(batch()[:2]), id); len(ids) != 0 {
		t.Fatal("truncated manifest accepted")
	}
	id.JobID = "other"
	if ids := New().NativeTestIDs(raw, id); len(ids) != 0 {
		t.Fatal("foreign manifest accepted")
	}
}
