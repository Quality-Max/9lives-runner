package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDriverUsage(t *testing.T) {
	if !slices.Contains(versionInfo().Commands, "driver") || versionInfo().Contracts.Driver != 1 {
		t.Fatal("missing driver command or contract")
	}
	for _, args := range []string{"driver", "driver build", "driver install", "driver install ios android", "driver install android --all", "driver list other", "driver doctor --format yaml", "driver install --unknown"} {
		var out, errOut bytes.Buffer
		if code := run(strings.Fields(args), &out, &errOut); code != 2 || out.Len() != 0 || !strings.Contains(errOut.String(), "Usage:") {
			t.Errorf("%s: expected usage error, got %d", args, code)
		}
	}
	for _, args := range []string{"driver --help", "driver install --help", "driver list -h", "driver doctor --help"} {
		var out, errOut bytes.Buffer
		if code := run(strings.Fields(args), &out, &errOut); code != 0 || errOut.Len() != 0 || !strings.Contains(out.String(), "driver install") {
			t.Errorf("%s: expected help, got %d", args, code)
		}
	}
}

func TestDriverCommandsMissingPrerequisites(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private-cache")
	t.Setenv("NINELIVES_DRIVER_DIR", dir)
	t.Setenv("ANDROID_HOME", filepath.Join(dir, "no-sdk"))
	t.Setenv("JAVA_HOME", filepath.Join(dir, "no-jdk"))
	for _, test := range []struct {
		args        string
		code, count int
	}{
		{"driver list", 0, 2}, {"driver list ios", 0, 1}, {"driver doctor android", 1, 1}, {"driver install android", 1, 1},
	} {
		var out, errOut bytes.Buffer
		code := run(strings.Fields(test.args+" --format json"), &out, &errOut)
		if code != test.code || errOut.Len() != 0 || strings.Contains(out.String(), dir) {
			t.Fatalf("%s: exit %d or unexpected output", test.args, code)
		}
		var report driverReport
		if json.Unmarshal(out.Bytes(), &report) != nil || report.Version != 1 || report.CLI != version || report.Protocol != "9l.device/1" || len(report.Drivers) != test.count {
			t.Fatalf("%s: invalid report", test.args)
		}
		for _, result := range report.Drivers {
			if result.Status != "missing" || result.OK() != (code == 0) || result.Path != "" || result.SHA256 != "" {
				t.Fatalf("%s: unexpected result %+v", test.args, result)
			}
			for _, check := range result.Checks {
				if !check.OK && check.Fix == "" {
					t.Fatal("missing remediation")
				}
			}
		}
		if test.args != "driver install android" {
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatal("read-only command created cache")
			}
		}
	}
}
