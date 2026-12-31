//go:build darwin || linux

package browsercheck

import (
	"errors"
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

// marksProcesses reports that ownedProcesses also finds processes by marker.
const marksProcesses = true

// exitSignalBound is zero: a process leaves the process table, or becomes a
// zombie, before its owner can see it stopped, so none may still be listed.
const exitSignalBound = 0

// markedPIDs returns the processes that name marker in their arguments.
// pgrep compares the arguments itself and prints only matching IDs.
func markedPIDs(t *testing.T, marker string) []int {
	t.Helper()
	raw, err := exec.Command("pgrep", "-f", "--", regexp.QuoteMeta(marker)).Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return nil // No process matches.
	}
	if err != nil {
		t.Fatalf("search for marked processes: %v", err)
	}
	var pids []int
	for _, field := range strings.Fields(string(raw)) {
		pid, err := strconv.Atoi(field)
		if err != nil {
			t.Fatal("pgrep printed something other than process IDs")
		}
		pids = append(pids, pid)
	}
	return pids
}

// ownedProcesses returns this test's descendants, and any process that names
// marker in its arguments, such as a browser helper that left the tree.
func ownedProcesses(t *testing.T, marker string) []ownedProcess {
	t.Helper()
	before := processTable(t)
	marked := markedPIDs(t, marker)
	rows := processTable(t)
	// An ID counts only while one process held it throughout the search.
	marked = slices.DeleteFunc(marked, func(pid int) bool {
		return !slices.ContainsFunc(rows, func(row processRow) bool {
			return row.pid == pid && slices.ContainsFunc(before, row.same)
		})
	})
	var processes []ownedProcess
	for _, row := range descendants(rows, os.Getpid(), marked, false) {
		processes = append(processes, ownedProcess{
			pid: row.pid, name: row.name, direct: row.parent == os.Getpid(), marked: slices.Contains(marked, row.pid),
			exited: func(time.Duration) (bool, error) {
				return !slices.ContainsFunc(processTable(t), row.same), nil
			},
		})
	}
	return processes
}

func (row processRow) same(other processRow) bool {
	return row.pid == other.pid && row.started == other.started
}

func TestOwnedProcessesFindAnOrphanByItsMarker(t *testing.T) {
	// The marker is matched literally, whatever pgrep's patterns mean by it.
	marker := filepath.Join(t.TempDir(), "a b (c+d) [e] $f.g|h")
	if err := os.Mkdir(marker, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := processHelper("orphan", marker).Run(); err != nil {
		t.Fatal(err)
	}
	pid := helperPID(t, marker)
	find := func(marker string) int {
		return slices.IndexFunc(ownedProcesses(t, marker), func(p ownedProcess) bool { return p.pid == pid })
	}
	owned := ownedProcesses(t, marker)
	index := slices.IndexFunc(owned, func(p ownedProcess) bool { return p.pid == pid })
	if index < 0 || owned[index].direct || !owned[index].marked || !owned[index].alive(t) {
		t.Fatalf("a running orphan was not observed among %v", owned)
	}
	if find(marker+"-other") >= 0 {
		t.Fatal("the orphan was found without its marker")
	}
	if err := os.Remove(filepath.Join(marker, "ready")); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the orphan to exit", func() bool { return !owned[index].alive(t) })
	if find(marker) >= 0 {
		t.Fatal("an exited orphan is still listed")
	}
}
