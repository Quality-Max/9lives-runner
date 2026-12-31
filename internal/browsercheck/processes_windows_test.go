package browsercheck

import (
	"errors"
	"os"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ownedProcesses returns this test's running descendants. Each keeps a handle
// open for the rest of the test, so its ID cannot be reused by another
// process before alive is asked.
func ownedProcesses(t *testing.T, _ string) []ownedProcess {
	t.Helper()
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(snapshot)
	var entries []windows.ProcessEntry32
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		entries = append(entries, entry)
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		t.Fatal(err)
	}
	self := uint32(os.Getpid())
	owned := map[uint32]bool{self: true}
	for grew := true; grew; {
		grew = false
		for _, entry := range entries {
			if entry.ProcessID != 0 && !owned[entry.ProcessID] && owned[entry.ParentProcessID] {
				owned[entry.ProcessID], grew = true, true
			}
		}
	}
	var processes []ownedProcess
	for _, entry := range entries {
		if !owned[entry.ProcessID] || entry.ProcessID == self {
			continue
		}
		name := windows.UTF16ToString(entry.ExeFile[:])
		handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, entry.ProcessID)
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			continue // It exited after the snapshot.
		}
		if err != nil {
			t.Fatalf("open %s: %v", name, err)
		}
		t.Cleanup(func() { windows.CloseHandle(handle) })
		alive := func() bool {
			state, err := windows.WaitForSingleObject(handle, 0)
			return err != nil || state != windows.WAIT_OBJECT_0
		}
		if alive() {
			processes = append(processes, ownedProcess{name, alive})
		}
	}
	return processes
}
