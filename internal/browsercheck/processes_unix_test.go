//go:build !windows

package browsercheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type psRow struct {
	pid, parent      int
	started, command string
}

func psRows(t *testing.T) []psRow {
	t.Helper()
	// lstart is five fields; with the pid it identifies one process.
	raw, err := exec.Command("ps", "-axww", "-o", "pid=,ppid=,stat=,lstart=,args=").Output()
	if err != nil {
		t.Fatal(err)
	}
	var rows []psRow
	for line := range strings.Lines(string(raw)) {
		fields := strings.Fields(line)
		if len(fields) < 9 || strings.HasPrefix(fields[2], "Z") {
			continue
		}
		pid, pidErr := strconv.Atoi(fields[0])
		parent, parentErr := strconv.Atoi(fields[1])
		if pidErr != nil || parentErr != nil {
			t.Fatal("unreadable process listing")
		}
		rows = append(rows, psRow{pid, parent, strings.Join(fields[3:8], " "), strings.Join(fields[8:], " ")})
	}
	return rows
}

// ownedProcesses returns this test's descendants, and any process that names
// temp in its arguments, such as a browser helper that left the tree.
func ownedProcesses(t *testing.T, temp string) []ownedProcess {
	t.Helper()
	rows := psRows(t)
	owned := map[int]bool{os.Getpid(): true}
	for grew := true; grew; {
		grew = false
		for _, row := range rows {
			if !owned[row.pid] && (owned[row.parent] || strings.Contains(row.command, temp)) {
				owned[row.pid], grew = true, true
			}
		}
	}
	var processes []ownedProcess
	for _, row := range rows {
		name := filepath.Base(strings.Fields(row.command)[0])
		if !owned[row.pid] || row.pid == os.Getpid() || name == "ps" {
			continue
		}
		processes = append(processes, ownedProcess{name, func() bool {
			for _, current := range psRows(t) {
				if current.pid == row.pid && current.started == row.started {
					return true
				}
			}
			return false
		}})
	}
	return processes
}
