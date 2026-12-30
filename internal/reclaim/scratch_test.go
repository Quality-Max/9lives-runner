//go:build darwin || linux

package reclaim

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSweepScratch(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	scope := namespaceName("9l-gc")
	now := time.Now()
	old := now.Add(-time.Hour)
	age := func(path string, at time.Time) {
		t.Helper()
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	create := func(kind Kind) *Scratch {
		t.Helper()
		scratch, err := New(WithRunID(context.Background(), "run-test"), kind)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(scratch.Close)
		return scratch
	}
	abandon := func(n int, write func(string)) string {
		t.Helper()
		root, path, err := namespace(temp, scope, true)
		if err != nil {
			t.Fatal(err)
		}
		root.Close()
		name := fmt.Sprintf("r-%016x", n)
		entry := filepath.Join(path, name)
		payload := filepath.Join(entry, "d")
		if err := os.MkdirAll(payload, 0o700); err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(entry, recordName)
		writeFile(t, marker, "9l-scratch-v1 "+name+" "+string(Evidence)+" run-test\n")
		age(marker, old)
		write(payload)
		age(entry, old)
		return payload
	}
	live := create(Evidence)
	age(filepath.Join(filepath.Dir(live.Path), recordName), old)
	retained := create(Screenshot)
	writeFile(t, filepath.Join(retained.Path, "scan.png"), "png")
	if err := retained.Retain(); err != nil {
		t.Fatal(err)
	}
	stale := abandon(1, func(path string) { writeFile(t, filepath.Join(path, "data"), "stale") })
	recent := abandon(2, func(string) {})
	age(filepath.Join(filepath.Dir(recent), recordName), now)
	lastActive := abandon(8, func(string) {})
	age(filepath.Dir(lastActive), now)
	outside := filepath.Join(t.TempDir(), "keep")
	writeFile(t, outside, "outside")
	symlinked := abandon(3, func(path string) {
		writeFile(t, filepath.Join(path, "sibling"), "keep the entire tree")
		if err := os.Symlink(outside, filepath.Join(path, "link")); err != nil {
			t.Fatal(err)
		}
	})
	tampered := abandon(4, func(path string) {
		writeFile(t, filepath.Join(filepath.Dir(path), recordName), "9l-scratch-v1 r-0000000000000001 attempt-evidence ../../outside\n")
	})
	untrustedMode := abandon(5, func(path string) {
		if err := os.Chmod(filepath.Dir(path), 0o777); err != nil {
			t.Fatal(err)
		}
	})
	hardlinked := abandon(6, func(path string) {
		if err := os.Link(outside, filepath.Join(path, "link")); err != nil {
			t.Fatal(err)
		}
	})
	linkedRecord := abandon(7, func(path string) {
		marker := filepath.Join(filepath.Dir(path), recordName)
		if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, marker); err != nil {
			t.Fatal(err)
		}
	})

	checkExists := func(path string) {
		t.Helper()
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	report, err := sweepNamespace(temp, scope, now, true)
	if err != nil || len(report.Actions) != 1 || report.Actions[0].Path != stale || report.Skipped != 5 {
		t.Fatalf("dry run = %+v, %v", report, err)
	}
	checkExists(stale)
	age(filepath.Join(filepath.Dir(retained.Path), "retained"), now.Add(-ScreenshotRetention-time.Hour))
	var wg sync.WaitGroup
	reports := make(chan Report, 4)
	for range cap(reports) {
		wg.Go(func() {
			report, err := sweepNamespace(temp, scope, now, false)
			if err != nil {
				t.Error(err)
			}
			reports <- report
		})
	}
	wg.Wait()
	close(reports)
	actions := map[string]int{}
	for report := range reports {
		for _, action := range report.Actions {
			actions[action.Path]++
		}
	}
	if len(actions) != 2 || actions[stale] != 1 || actions[retained.Path] != 1 {
		t.Fatalf("concurrent cleanup: %v", actions)
	}
	for _, path := range []string{live.Path, recent, lastActive, filepath.Join(symlinked, "sibling"), tampered, untrustedMode, hardlinked, linkedRecord, outside} {
		checkExists(path)
	}
	for _, path := range []string{stale, retained.Path} {
		if _, err := os.Lstat(filepath.Dir(path)); !os.IsNotExist(err) {
			t.Fatalf("allocation still exists: %s (%v)", path, err)
		}
	}
	report, err = sweepNamespace(temp, scope, now, false)
	if err != nil || len(report.Actions) != 0 {
		t.Fatalf("repeated sweep = %+v, %v", report, err)
	}
}

func writeFile(t *testing.T, path, value string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSweepSkipsUnpublishedScratchBeforeTakingLease(t *testing.T) {
	temp := t.TempDir()
	scope := namespaceName("9l-gc")
	root, _, err := namespace(temp, scope, true)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const name = "r-0000000000000001"
	if err := root.Mkdir(name, 0o700); err != nil {
		t.Fatal(err)
	}
	dir, err := OpenChild(root, name, true)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	lease, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()

	// The allocator holds the lease before writing the owner marker.
	report, err := sweepNamespace(temp, scope, time.Now(), false)
	if err != nil || len(report.Actions) != 0 || report.Skipped != 1 {
		t.Fatalf("unpublished entry = %+v, %v", report, err)
	}
}

func TestSweepRejectsSymlinkNamespace(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	outside := t.TempDir()
	path := filepath.Join(os.TempDir(), fmt.Sprintf("9l-gc-%d", os.Geteuid()))
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	if _, err := Sweep(time.Now(), false); err == nil {
		t.Fatal("sweep accepted symlink namespace")
	}
	if _, err := New(context.Background(), Browser); err == nil {
		t.Fatal("allocator accepted symlink namespace")
	}
}

func TestSweepGoalSocketForLongTempPath(t *testing.T) {
	longTemp := filepath.Join(t.TempDir(), strings.Repeat("d", 110))
	if err := os.Mkdir(longTemp, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", longTemp)
	scratch, err := New(WithRunID(context.Background(), "run-test"), GoalSocket)
	if err != nil {
		t.Fatal(err)
	}
	defer scratch.Close()
	if filepath.Dir(filepath.Dir(scratch.Path)) != filepath.Join(shortSocketTemp, namespaceName("9l-gs")) {
		t.Fatalf("socket scratch = %s", scratch.Path)
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(scratch.Path, "s"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	report, err := Sweep(time.Now().Add(time.Hour), true)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range report.Actions {
		if action.Path == scratch.Path {
			t.Fatal("sweep listed a live fallback socket")
		}
	}
}

// The Android emulator cannot connect to a 103-byte console socket path,
// which macOS's default temporary directory reaches through the attempt
// scratch (#389). A native socket directory keeps the driver's longest path
// within the emulator's limit, from /tmp when the temporary path is long.
func TestNativeSocketScratchFitsTheEmulatorConsole(t *testing.T) {
	for _, extra := range []int{0, 20, 40, 60, 110} {
		temp := t.TempDir()
		if extra > 0 {
			temp = filepath.Join(temp, strings.Repeat("d", extra))
			if err := os.Mkdir(temp, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("TMPDIR", temp)
		scratch, err := New(WithRunID(context.Background(), "run-test"), NativeSocket)
		if err != nil {
			t.Fatal(err)
		}
		if longest := filepath.Join(scratch.Path, nativeSocketName); len(longest) > MaxNativeSocketBytes {
			t.Errorf("temp of %d bytes: console path %s is %d bytes", len(temp), longest, len(longest))
		}
		short := filepath.Dir(filepath.Dir(scratch.Path)) == filepath.Join(shortSocketTemp, namespaceName("9l-gs"))
		if fits := len(filepath.Join(temp, namespaceName("9l-gc"), "r-0000000000000000", "d", nativeSocketName)) <= MaxNativeSocketBytes; short == fits {
			t.Errorf("temp of %d bytes: short namespace %v", len(temp), short)
		}
		scratch.Close()
		if _, err := os.Stat(scratch.Path); !os.IsNotExist(err) {
			t.Errorf("socket scratch %s survived Close: %v", scratch.Path, err)
		}
	}
}

func TestNativeSocketScratchForShortTempPaths(t *testing.T) {
	for _, tt := range []struct {
		prefix   string
		fallback bool
	}{
		{"a.b-_", false},
		{"a+b", true},
		{"a b", true},
		{"aé", true},
		{"a$b", true},
	} {
		t.Run(tt.prefix, func(t *testing.T) {
			temp, err := os.MkdirTemp("/tmp", tt.prefix)
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(temp)
			t.Setenv("TMPDIR", temp)
			want := filepath.Join(temp, namespaceName("9l-gc"))
			if len(filepath.Join(want, "r-0000000000000000", "d", nativeSocketName)) > MaxNativeSocketBytes {
				t.Fatal("test must exercise character handling, not the length limit")
			}
			if tt.fallback {
				want = filepath.Join(shortSocketTemp, namespaceName("9l-gs"))
			}
			scratch, err := New(context.Background(), NativeSocket)
			if err != nil {
				t.Fatal(err)
			}
			defer scratch.Close()
			if got := filepath.Dir(filepath.Dir(scratch.Path)); got != want {
				t.Errorf("socket namespace = %q, want %q", got, want)
			}
		})
	}
}
