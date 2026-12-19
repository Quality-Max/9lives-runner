package meter

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func cliRecord(label string, written, read int64) Record {
	record := Record{Label: label, Surface: SurfaceCLI, Command: "tool", Written: Count{Bytes: written * 4, Tokens: written}, Read: Count{Bytes: read * 4, Tokens: read}}
	record.Stamp(time.Unix(1, 0))
	return record
}

func TestAppendCreatesAPrivateLedgerAndReadReturnsItsRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "meter.jsonl")
	var wait sync.WaitGroup
	for i := 0; i < 20; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if err := Append(path, cliRecord("9lives", 3, 40)); err != nil {
				t.Error(err)
			}
		}()
	}
	wait.Wait()
	records, skipped, err := Read(path)
	if err != nil || skipped != 0 || len(records) != 20 {
		t.Fatalf("records=%d skipped=%d err=%v", len(records), skipped, err)
	}
	if records[0].Schema != Schema || records[0].Estimator != EstimatorID || records[0].Read.Tokens != 40 {
		t.Fatalf("record = %+v", records[0])
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("ledger mode = %v, err = %v", info.Mode().Perm(), err)
		}
		if directory, err := os.Stat(filepath.Dir(path)); err != nil || directory.Mode().Perm() != 0o700 {
			t.Fatalf("directory mode = %v, err = %v", directory.Mode().Perm(), err)
		}
	}
}

func TestAppendRefusesAPathThatIsNotARegularFile(t *testing.T) {
	directory := t.TempDir()
	if err := Append(directory, cliRecord("9lives", 1, 1)); err == nil {
		t.Fatal("a directory was accepted as a ledger")
	}
	if err := Append("", cliRecord("9lives", 1, 1)); err == nil {
		t.Fatal("an empty path was accepted")
	}
	if runtime.GOOS == "windows" {
		return
	}
	target := filepath.Join(directory, "elsewhere")
	if err := os.WriteFile(target, []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(directory, "meter.jsonl")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := Append(link, cliRecord("9lives", 1, 1)); err == nil {
		t.Fatal("a symbolic link was followed")
	}
	if content, _ := os.ReadFile(target); string(content) != "keep\n" {
		t.Fatalf("the link target was changed to %q", content)
	}
	if _, _, err := Read(link); err == nil {
		t.Fatal("a symbolic link was read as a ledger")
	}
}

func TestReadSkipsLinesItCannotTrust(t *testing.T) {
	path := filepath.Join(t.TempDir(), "meter.jsonl")
	if err := Append(path, cliRecord("9lives", 2, 10)); err != nil {
		t.Fatal(err)
	}
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(good))
	bad := []string{
		"not json",
		strings.Replace(line, Schema, "9l.meter/2", 1),
		strings.Replace(line, EstimatorID, "other-est/1", 1),
		strings.Replace(line, `"label":"9lives"`, `"label":"\u001b[31mred"`, 1),
		strings.Replace(line, `"command":"tool"`, `"command":"rm -rf /"`, 1),
		strings.Replace(line, `"surface":"cli"`, `"surface":"web"`, 1),
		strings.Replace(line, `"read":{"bytes":40,"tokens":10}`, `"read":{"bytes":40,"tokens":-10}`, 1),
		// More tokens than bytes cannot come from the estimator.
		strings.Replace(line, `"read":{"bytes":40,"tokens":10}`, `"read":{"bytes":4,"tokens":9000000}`, 1),
		`{"schema":"9l.meter/1","pad":"` + strings.Repeat("x", maxRecordLine) + `"}`,
	}
	content := strings.Join(bad, "\n") + "\n\n" + line + "\n" + line
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	records, skipped, err := Read(path)
	if err != nil || len(records) != 2 || skipped != len(bad) {
		t.Fatalf("records=%d skipped=%d (want 2 and %d) err=%v", len(records), skipped, len(bad), err)
	}
	if _, _, err := Read(filepath.Join(t.TempDir(), "absent.jsonl")); err == nil {
		t.Fatal("a missing ledger was read")
	}
}

func TestNameKeepsOnlyShortIdentifiers(t *testing.T) {
	for raw, want := range map[string]string{
		"run_test": "run_test", "tools/call": "tools/call", "mobile-mcp.tap": "mobile-mcp.tap",
		"": Other, "two words": Other, "--password=hunter2": Other, "naïve": Other, strings.Repeat("a", 65): Other,
	} {
		if got := Name(raw); got != want {
			t.Errorf("Name(%q) = %q, want %q", raw, got, want)
		}
	}
	if ValidLabel("") || ValidLabel("a b") || ValidLabel(strings.Repeat("a", 49)) || !ValidLabel("appium-mcp") {
		t.Fatal("label validation changed")
	}
}
