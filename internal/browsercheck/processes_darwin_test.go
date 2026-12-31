package browsercheck

import (
	"testing"

	"golang.org/x/sys/unix"
)

// processTable lists running processes from the kernel's process records,
// which hold neither arguments nor environments.
func processTable(t *testing.T) []processRow {
	t.Helper()
	processes, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		t.Fatalf("list processes: %v", err)
	}
	const zombie = 5 // SZOMB
	var rows []processRow
	for _, process := range processes {
		if process.Proc.P_stat == zombie {
			continue
		}
		rows = append(rows, processRow{
			pid: int(process.Proc.P_pid), parent: int(process.Eproc.Ppid),
			started: process.Proc.P_starttime.Nano(), name: unix.ByteSliceToString(process.Proc.P_comm[:]),
		})
	}
	return rows
}
