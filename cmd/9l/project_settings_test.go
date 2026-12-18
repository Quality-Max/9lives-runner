package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

func TestProjectSettingsAreAClosedNamesOnlySchema(t *testing.T) {
	settings, err := parseProjectSettings([]byte(`{"version":1,"passEnv":["API_PORT","API_URL"],"run":{"workers":3,"timeout":"25m"}}`))
	if err != nil || !settings.Present || !reflect.DeepEqual(settings.PassEnv, []string{"API_PORT", "API_URL"}) || settings.Workers != 3 || settings.Timeout != 25*time.Minute || len(settings.SHA256) != 64 {
		t.Fatalf("settings %+v: %v", settings, err)
	}
	if settings, err := parseProjectSettings([]byte(`{"version":1}`)); err != nil || settings.Workers != 0 || settings.Timeout != 0 || settings.PassEnv != nil {
		t.Fatalf("an empty file sets nothing: %+v %v", settings, err)
	}
	tooMany := `{"version":1,"passEnv":[` + strings.TrimSuffix(strings.Repeat(`"N",`, maxProjectPassEnvNames+1), ",") + `]}`
	for name, raw := range map[string]string{
		"unknown member":      `{"version":1,"passenv":["A"]}`,
		"unknown run member":  `{"version":1,"run":{"retries":2}}`,
		"a case variant":      `{"version":1,"run":{"Workers":2}}`,
		"another version":     `{"version":2}`,
		"no version":          `{"passEnv":["A"]}`,
		"a value":             `{"version":1,"passEnv":["TOKEN=secret"]}`,
		"two names in one":    `{"version":1,"passEnv":["A,B"]}`,
		"an empty name":       `{"version":1,"passEnv":[""]}`,
		"no workers":          `{"version":1,"run":{"workers":0}}`,
		"too many workers":    `{"version":1,"run":{"workers":1000}}`,
		"a timeout of words":  `{"version":1,"run":{"timeout":"soon"}}`,
		"a negative timeout":  `{"version":1,"run":{"timeout":"-5m"}}`,
		"a timeout of days":   `{"version":1,"run":{"timeout":"48h"}}`,
		"a number as timeout": `{"version":1,"run":{"timeout":300}}`,
		"two values":          `{"version":1} {"version":1}`,
		"too many names":      tooMany,
		"not JSON":            `version = 1`,
	} {
		if _, err := parseProjectSettings([]byte(raw)); err == nil || !strings.HasPrefix(err.Error(), projectSettingsPath+": ") {
			t.Errorf("%s: accepted or unnamed: %v", name, err)
		}
	}
	if got := withProjectPassEnv(loadedSettings{PassEnv: []string{"A", "B"}}, []string{"C", "A"}); !reflect.DeepEqual([]string(got), []string{"A", "B", "C"}) {
		t.Fatalf("merged %v", got)
	}
}

func TestProjectSettingsFileMustBeARegularBoundedFile(t *testing.T) {
	t.Chdir(t.TempDir())
	if settings, err := loadProjectSettings(); err != nil || settings.Present {
		t.Fatalf("no file: %+v %v", settings, err)
	}
	if err := os.MkdirAll(".9lives", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projectSettingsPath, append([]byte(`{"version":1}`), bytes.Repeat([]byte(" "), maxProjectSettingsBytes)...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadProjectSettings(); err == nil {
		t.Fatal("an oversized file was read")
	}
	if err := os.Remove(projectSettingsPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(projectSettingsPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := loadProjectSettings(); err == nil {
		t.Fatal("a directory was read as the file")
	}
}

func writeProjectSettings(t *testing.T, raw string) string {
	t.Helper()
	if err := os.MkdirAll(".9lives", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projectSettingsPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// In a fresh clone, `9l run` with no flags forwards the project's names and
// uses its parallelism and timeout, and records which file it read (#383).
func TestRunAppliesTheProjectSettings(t *testing.T) {
	root := passEnvProject(t)
	setPassEnvVariables(t)
	t.Chdir(root)
	digest := writeProjectSettings(t, `{"version":1,"passEnv":["QUA135_SIDE_PORT","QUA135_SIDE_BASE_URL"],"run":{"workers":3,"timeout":"30s"}}`)

	var out, errOut bytes.Buffer
	code := run([]string{"run", "side.spec.ts", "--receipt-dir", "receipts", "--format", "json"}, &out, &errOut)
	var result map[string]any
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || code != exitPassed {
		t.Fatalf("code=%d stdout=%s stderr=%s", code, out.String(), errOut.String())
	}
	if !reflect.DeepEqual(result["passEnv"], wantPassEnv) {
		t.Fatalf("the file's names were not forwarded: %v", result["passEnv"])
	}
	if want := map[string]any{"path": projectSettingsPath, "sha256": digest}; !reflect.DeepEqual(result["projectSettings"], want) {
		t.Fatalf("projectSettings %v, want %v", result["projectSettings"], want)
	}
	var text, textErr bytes.Buffer
	if code := run([]string{"result", result["runId"].(string), "--receipt-dir", "receipts", "--format", "text"}, &text, &textErr); code != 0 || !strings.Contains(text.String(), "  project settings: .9lives/config.json\n") {
		t.Fatalf("text result: %s %s", text.String(), textErr.String())
	}
	assertNoPassEnvSecret(t, root, out.String(), errOut.String(), text.String())

	plan := func(args ...string) map[string]any {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := run(append([]string{"plan", "side.spec.ts", "--format", "json"}, args...), &out, &errOut); code != 0 {
			t.Fatalf("plan %v: code=%d %s", args, code, errOut.String())
		}
		var parsed map[string]any
		if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
			t.Fatal(err)
		}
		return parsed["limits"].(map[string]any)
	}
	if limits := plan(); limits["maxParallel"] != float64(3) {
		t.Fatalf("the file's workers were not used: %v", limits)
	}
	if limits := plan("--workers", "2"); limits["maxParallel"] != float64(2) {
		t.Fatalf("the flag did not override the file: %v", limits)
	}
}

// The file's targets are what `9l run <spec>` uses when the command line names
// no project, so a project's usual command needs no flags. A --target or a
// --project on the command line replaces them.
func TestProjectTargetsStandInWhenTheCommandNamesNoProject(t *testing.T) {
	t.Chdir(proveProject(t))
	writeProjectSettings(t, `{"version":1,"run":{"targets":["web:shop","android-fake:shop"]}}`)
	plan := func(args ...string) []runner.Job {
		t.Helper()
		var out, errOut bytes.Buffer
		var plan runner.Plan
		if code := run(append([]string{"plan", "tests/shop.spec.ts", "--format", "json"}, args...), &out, &errOut); code != 0 || json.Unmarshal(out.Bytes(), &plan) != nil {
			t.Fatalf("plan %v: code=%d %s", args, code, errOut.String())
		}
		return plan.Jobs
	}
	jobs := plan()
	if len(jobs) != 2 || jobs[0].Adapter != "playwright-sdk" || jobs[0].Target != "web:shop" || jobs[1].Target != "android-fake:shop" {
		t.Fatalf("the file's targets were not planned: %+v", jobs)
	}
	if jobs := plan("--target", "ios:shop"); len(jobs) != 1 || jobs[0].Target != "ios:shop" {
		t.Fatalf("--target did not replace the file's targets: %+v", jobs)
	}
	if jobs := plan("--project", "chromium"); len(jobs) != 1 || jobs[0].Target != "" || jobs[0].Adapter != "playwright" {
		t.Fatalf("--project did not replace the file's targets: %+v", jobs)
	}

	project := doctorProjectSettings()
	var out bytes.Buffer
	printDoctorProjectSettings(&out, project)
	if !reflect.DeepEqual(project.Targets, []string{"web:shop", "android-fake:shop"}) || !strings.Contains(out.String(), "--target from the file, unless --target or --project is given: web:shop, android-fake:shop\n") {
		t.Fatalf("doctor: %+v\n%s", project, out.String())
	}

	tooMany := `{"version":1,"run":{"targets":[`
	for index := 0; index <= maxProjectTargets; index++ {
		tooMany += fmt.Sprintf(`"web:a%d",`, index)
	}
	for name, raw := range map[string]string{
		"an alias alone":   `{"version":1,"run":{"targets":["shop"]}}`,
		"an unknown kind":  `{"version":1,"run":{"targets":["windows:shop"]}}`,
		"the same twice":   `{"version":1,"run":{"targets":["web:shop","web:shop"]}}`,
		"one string":       `{"version":1,"run":{"targets":"web:shop"}}`,
		"too many targets": strings.TrimSuffix(tooMany, ",") + `]}}`,
	} {
		if _, err := parseProjectSettings([]byte(raw)); err == nil || !strings.HasPrefix(err.Error(), projectSettingsPath+": ") {
			t.Errorf("%s: accepted or unnamed: %v", name, err)
		}
	}
}

// A file that is not the closed schema stops every command that reads it,
// so a typo never falls back to defaults unnoticed.
func TestInvalidProjectSettingsStopTheCommands(t *testing.T) {
	t.Chdir(t.TempDir())
	writeProjectSettings(t, `{"version":1,"passEnv":["API_PORT"],"run":{"worker":3}}`)
	for _, args := range [][]string{
		{"run", "a.spec.ts"}, {"plan", "a.spec.ts"}, {"diagnose", "a.spec.ts"}, {"heal", "a.spec.ts"},
		{"prove", "a.spec.ts"}, {"confirm", "a.spec.ts"}, {"mcp"},
	} {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != exitUsage || !strings.Contains(errOut.String(), "9l: .9lives/config.json: not the settings schema") {
			t.Errorf("%v: code=%d stderr=%q", args, code, errOut.String())
		}
	}
}

func TestDoctorReportsTheEffectiveRunDefaults(t *testing.T) {
	t.Chdir(t.TempDir())
	project := doctorProjectSettings()
	if project.Present || project.Error != "" || project.Workers.Source != "default" || project.Timeout != (doctorSetting{"5m0s", "default"}) {
		t.Fatalf("without a file: %+v", project)
	}
	digest := writeProjectSettings(t, `{"version":1,"passEnv":["API_URL"],"run":{"timeout":"25m"}}`)
	project = doctorProjectSettings()
	if !project.Present || project.SHA256 != digest || project.Workers.Source != "default" || project.Timeout != (doctorSetting{"25m0s", "file"}) || !reflect.DeepEqual(project.PassEnv, []string{"API_URL"}) {
		t.Fatalf("with a file: %+v", project)
	}
	var out bytes.Buffer
	printDoctorProjectSettings(&out, project)
	if !strings.Contains(out.String(), "Project settings [ok]: .9lives/config.json\n") || !strings.Contains(out.String(), "--timeout 25m0s (file)") || !strings.Contains(out.String(), "--pass-env from the file: API_URL") {
		t.Fatalf("doctor text:\n%s", out.String())
	}
	writeProjectSettings(t, `{"version":1,"passEnv":["A=1"]}`)
	if project = doctorProjectSettings(); project.Error == "" {
		t.Fatal("doctor accepted an invalid file")
	}
	out.Reset()
	printDoctorProjectSettings(&out, project)
	if !strings.Contains(out.String(), "Project settings [fail]") {
		t.Fatalf("doctor text:\n%s", out.String())
	}
}

func TestProjectPassEnvDoesNotEchoInvalidEntries(t *testing.T) {
	_, err := parseProjectSettings([]byte(`{"version":1,"passEnv":["PORT","COLOR=violet"]}`))
	if err == nil || strings.Contains(err.Error(), "violet") || !strings.Contains(err.Error(), "passEnv") {
		t.Fatal("expected a safe passEnv diagnostic without the supplied value")
	}
}

func TestProjectSettingsRejectNullAndDuplicateMembers(t *testing.T) {
	for _, raw := range []string{
		`{"version":1,"run":{"workers":null}}`,
		`{"version":1,"run":{"timeout":null}}`,
		`{"version":1,"run":{"Workers":3},"run":{}}`,
		`{"version":1,"run":{"workers":3,"workers":4}}`,
		`{"version":1,"passEnv":null}`,
	} {
		if _, err := parseProjectSettings([]byte(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestProjectPassEnvRejectsWhitespace(t *testing.T) {
	for _, name := range []string{" PORT ", "P\nORT", "PORT\t", "P\u00a0ORT"} {
		raw, _ := json.Marshal(map[string]any{"version": 1, "passEnv": []string{name}})
		if _, err := parseProjectSettings(raw); err == nil {
			t.Errorf("accepted whitespace in %q", name)
		}
	}
}
