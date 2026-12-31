package browsercheck

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"
)

// processTable lists running processes from /proc/<pid>/stat, which holds
// neither arguments nor environments. Its start time is in clock ticks since
// boot, so it does not shift with the wall clock.
func processTable(t *testing.T) []processRow {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatalf("list processes: %v", err)
	}
	var rows []processRow
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ESRCH) {
			continue // It exited after the listing.
		}
		if err != nil {
			t.Fatalf("read process %s: %v", entry.Name(), err)
		}
		row, state, ok := parseProcStat(string(raw))
		if !ok {
			t.Fatalf("unreadable identity of process %s", entry.Name())
		}
		if state != "Z" && state != "X" {
			rows = append(rows, row)
		}
	}
	return rows
}
