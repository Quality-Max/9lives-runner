//go:build darwin || linux || windows

package browsercheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// processRow identifies one process: its ID, its parent's, and when it
// started, in units that only compare within a platform. No listing here
// reads another process's arguments or environment.
type processRow struct {
	pid, parent int
	started     int64
	// name is for diagnostics and may be truncated, renamed or hold spaces.
	name string
}

// ownedProcess is one process of a running check. alive reports whether that
// same process, not a later one that reused its ID, still runs.
type ownedProcess struct {
	pid  int
	name string
	// direct is a child of this test; marked names the marker in its arguments.
	direct, marked bool
	alive          func() bool
}

func (p ownedProcess) String() string {
	name := []rune(p.name)
	return strconv.Itoa(p.pid) + " " + strconv.Quote(string(name[:min(len(name), 40)]))
}

// Chromium's builds are named chrome-headless-shell, headless_shell and
// similar. Linux keeps only the first 15 bytes.
var chromiumName = regexp.MustCompile(`(?i)chrom|headless`)

func (p ownedProcess) chromium() bool { return chromiumName.MatchString(p.name) }

// descendants returns the processes below self, and the marked ones with those
// below them. With reusedParents, a recorded parent ID may have been reused since
// the real parent exited, as on Windows, so a process that started before the
// one now holding that ID is not its child.
func descendants(rows []processRow, self int, marked []int, reusedParents bool) []processRow {
	byPID := map[int]processRow{}
	for _, row := range rows {
		byPID[row.pid] = row
	}
	owned := map[int]bool{self: true}
	for _, pid := range marked {
		owned[pid] = true
	}
	for grew := true; grew; {
		grew = false
		for _, row := range rows {
			parent, known := byPID[row.parent]
			if owned[row.pid] || !known || !owned[row.parent] || row.pid == row.parent || (reusedParents && row.started < parent.started) {
				continue
			}
			owned[row.pid], grew = true, true
		}
	}
	var found []processRow
	for _, row := range rows {
		if owned[row.pid] && row.pid != self {
			found = append(found, row)
		}
	}
	return found
}

func TestDescendantsIgnoreOlderProcessesOnAReusedParentID(t *testing.T) {
	rows := []processRow{
		{pid: 0, parent: 0, started: 0, name: "idle"},
		{pid: 100, parent: 4, started: 1000, name: "test"},
		{pid: 200, parent: 100, started: 1010, name: "node"},
		{pid: 300, parent: 200, started: 1020, name: "chrome"},
		{pid: 310, parent: 300, started: 1020, name: "same tick as its parent"},
		// Their parents exited long ago; 100 and 200 took over those IDs.
		{pid: 500, parent: 100, started: 5, name: "winlogon"},
		{pid: 510, parent: 200, started: 6, name: "csrss"},
		// Younger than node, but a child of the unrelated process.
		{pid: 520, parent: 510, started: 1030, name: "unrelated child"},
		{pid: 600, parent: 999, started: 1040, name: "orphan"},
		{pid: 610, parent: 600, started: 1050, name: "child of the orphan"},
	}
	for _, tc := range []struct {
		name          string
		marked        []int
		reusedParents bool
		want          []int
	}{
		{"reused parent IDs", nil, true, []int{200, 300, 310}},
		{"live parent IDs", nil, false, []int{200, 300, 310, 500, 510, 520}},
		{"marked orphan", []int{600}, true, []int{200, 300, 310, 600, 610}},
	} {
		// The order of a listing carries no meaning.
		for range 2 {
			var got []int
			for _, row := range descendants(rows, 100, tc.marked, tc.reusedParents) {
				got = append(got, row.pid)
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
			}
			slices.Reverse(rows)
		}
	}
}

// parseProcStat reads the identity fields of a Linux /proc/<pid>/stat. The
// name is in parentheses and may itself hold spaces and parentheses.
func parseProcStat(raw string) (row processRow, state string, ok bool) {
	open, end := strings.IndexByte(raw, '('), strings.LastIndexByte(raw, ')')
	if open < 1 || end < open {
		return row, "", false
	}
	fields := strings.Fields(raw[end+1:])
	if len(fields) < 20 {
		return row, "", false
	}
	pid, pidErr := strconv.Atoi(strings.TrimSpace(raw[:open]))
	parent, parentErr := strconv.Atoi(fields[1])
	started, startedErr := strconv.ParseInt(fields[19], 10, 64)
	return processRow{pid, parent, started, raw[open+1 : end]}, fields[0], pidErr == nil && parentErr == nil && startedErr == nil
}

func TestParseProcStatKeepsUnusualNames(t *testing.T) {
	rest := " S 7 1 1 0 -1 4194560 1 0 0 0 1 2 0 0 20 0 11 0 987654 1000 200\n"
	for _, name := range []string{"node", "a b", "x) R 1 (y", ""} {
		row, state, ok := parseProcStat("42 (" + name + ")" + rest)
		if want := (processRow{42, 7, 987654, name}); !ok || state != "S" || row != want {
			t.Errorf("%q: %+v %q %v", name, row, state, ok)
		}
	}
	for _, raw := range []string{"", "42 node S 7", "42 (node) S 7", "42 (node)" + strings.Replace(rest, "987654", "x", 1)} {
		if _, _, ok := parseProcStat(raw); ok {
			t.Errorf("accepted %q", raw)
		}
	}
}

// TestProcessHelper is the body of the processes the tests below start. It
// runs until its marker directory loses the file it wrote there.
func TestProcessHelper(t *testing.T) {
	mode := os.Getenv("NINELIVES_PROCESS_HELPER")
	if mode == "" {
		return
	}
	marker := os.Args[len(os.Args)-1]
	if mode == "orphan" {
		if processHelper("wait", marker).Start() != nil {
			os.Exit(3)
		}
		os.Exit(0)
	}
	// Publish the ID whole: the test may read as soon as the name exists.
	ready := filepath.Join(marker, "ready")
	if os.WriteFile(ready+".tmp", []byte(strconv.Itoa(os.Getpid())), 0o600) != nil || os.Rename(ready+".tmp", ready) != nil {
		os.Exit(4)
	}
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(ready); err != nil {
			os.Exit(0)
		}
	}
	os.Exit(5)
}

func processHelper(mode, marker string) *exec.Cmd {
	command := exec.Command(os.Args[0], "-test.run=^TestProcessHelper$", "--", marker)
	command.Env = append(os.Environ(), "NINELIVES_PROCESS_HELPER="+mode)
	return command
}

func waitUntil(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// helperPID waits for the waiting helper to publish its ID.
func helperPID(t *testing.T, marker string) int {
	t.Helper()
	var pid int
	waitUntil(t, "the helper to start", func() bool {
		raw, err := os.ReadFile(filepath.Join(marker, "ready"))
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(string(raw))
		return err == nil
	})
	return pid
}

func TestOwnedProcessesFollowAChildUntilItExits(t *testing.T) {
	marker := t.TempDir()
	child := processHelper("wait", marker)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	pid := helperPID(t, marker)
	if pid != child.Process.Pid {
		t.Fatalf("helper is %d, started %d", pid, child.Process.Pid)
	}
	owned := ownedProcesses(t, marker)
	index := slices.IndexFunc(owned, func(p ownedProcess) bool { return p.pid == pid })
	if index < 0 || !owned[index].direct || owned[index].name == "" || !owned[index].alive() {
		t.Fatalf("a running child was not observed among %v", owned)
	}
	if err := os.Remove(filepath.Join(marker, "ready")); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err != nil {
		t.Fatal(err)
	}
	if owned[index].alive() {
		t.Fatal("an exited child is reported alive")
	}
	if left := ownedProcesses(t, marker); slices.ContainsFunc(left, func(p ownedProcess) bool { return p.pid == pid }) {
		t.Fatalf("an exited child is still listed among %v", left)
	}
}
