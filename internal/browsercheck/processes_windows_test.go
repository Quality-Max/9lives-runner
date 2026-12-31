package browsercheck

import (
	"errors"
	"os"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows runs a check in a job object, which no process can leave, so the
// tree is enough and nothing searches for the marker.
const marksProcesses = false

// processTable lists running processes with their creation times. One system
// call returns both, without a handle to any process, so an unrelated process
// that refuses access is still told apart.
func processTable(t *testing.T) []processRow {
	t.Helper()
	buffer := make([]byte, 1<<20)
	for {
		var needed uint32
		err := windows.NtQuerySystemInformation(windows.SystemProcessInformation, unsafe.Pointer(&buffer[0]), uint32(len(buffer)), &needed)
		if err == nil {
			break
		}
		if !errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) || len(buffer) > 64<<20 {
			t.Fatalf("list processes: %v", err)
		}
		// Processes can start between two calls.
		buffer = make([]byte, max(2*len(buffer), int(needed)))
	}
	var rows []processRow
	for offset := 0; ; {
		if offset+int(unsafe.Sizeof(windows.SYSTEM_PROCESS_INFORMATION{})) > len(buffer) {
			t.Fatal("unreadable process listing")
		}
		entry := (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Pointer(&buffer[offset]))
		rows = append(rows, processRow{
			pid: int(entry.UniqueProcessID), parent: int(entry.InheritedFromUniqueProcessID),
			started: entry.CreateTime, name: entry.ImageName.String(),
		})
		if entry.NextEntryOffset == 0 {
			break
		}
		offset += int(entry.NextEntryOffset)
	}
	runtime.KeepAlive(buffer)
	return rows
}

// ownedProcesses returns this test's running descendants. Each keeps a handle
// open for the rest of the test, so its ID cannot be reused by another
// process before alive is asked.
func ownedProcesses(t *testing.T, _ string) []ownedProcess {
	t.Helper()
	var processes []ownedProcess
	for _, row := range descendants(processTable(t), os.Getpid(), nil, true) {
		process := ownedProcess{pid: row.pid, name: row.name, direct: row.parent == os.Getpid()}
		handle, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(row.pid))
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			continue // It exited after the listing.
		}
		if err != nil {
			t.Fatalf("open %v: %v", process, err)
		}
		t.Cleanup(func() { windows.CloseHandle(handle) })
		var created, exited, kernel, user windows.Filetime
		if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
			t.Fatalf("identify %v: %v", process, err)
		}
		if int64(created.HighDateTime)<<32|int64(created.LowDateTime) != row.started {
			continue // It exited, and another process took its ID.
		}
		process.alive = func() bool {
			state, err := windows.WaitForSingleObject(handle, 0)
			return err != nil || state != windows.WAIT_OBJECT_0
		}
		if process.alive() {
			processes = append(processes, process)
		}
	}
	return processes
}
