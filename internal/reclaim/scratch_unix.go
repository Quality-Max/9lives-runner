//go:build darwin || linux

package reclaim

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const (
	recordName      = "owner"
	shortSocketTemp = "/tmp"
	// MaxNativeSocketBytes is the longest socket path the Android emulator
	// connects to on macOS: it fails at 103 bytes although sockaddr_un holds
	// 103 and Node binds it (#389). The driver refuses longer paths.
	MaxNativeSocketBytes = 102
	// nativeSocketName is the longest socket name a driver needs in a
	// NativeSocket directory: the apksim simulator's control socket, whose
	// path below its private home is fixed by the simulator.
	nativeSocketName = "sim-000000/.apksim/run/9l/control.sock"
)

var (
	entryName = regexp.MustCompile(`^r-[0-9a-f]{16}$`)
	runID     = regexp.MustCompile(`^run-[A-Za-z0-9][A-Za-z0-9._-]{0,155}$`)
	// apksim passes its agent socket through adb shell as one unquoted
	// argument. Keep the path within the Android agent's ASCII allowlist.
	nativeSocketTemp = regexp.MustCompile(`^/[A-Za-z0-9_./-]*$`)
)

func namespaceName(prefix string) string { return fmt.Sprintf("%s-%d", prefix, os.Geteuid()) }

func namespace(tempPath, name string, create bool) (*os.Root, string, error) {
	tempPath, err := filepath.Abs(tempPath)
	if err != nil {
		return nil, "", err
	}
	temp, err := OpenDirectory(tempPath)
	if err != nil {
		return nil, "", err
	}
	defer temp.Close()
	if create {
		if err := temp.Mkdir(name, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, "", err
		}
	}
	root, err := OpenChild(temp, name, true)
	return root, filepath.Join(tempPath, name), err
}

func newScratch(kind Kind, id string) (*Scratch, error) {
	if id != "" && !runID.MatchString(id) {
		return nil, errors.New("invalid scratch run ID")
	}
	temp, err := filepath.Abs(os.TempDir())
	if err != nil {
		return nil, err
	}
	scope := namespaceName("9l-gc")
	// AF_UNIX needs an absolute socket path that fits in sockaddr_un. The
	// ownership envelope adds path components beyond the socket itself.
	if kind == GoalSocket && len(filepath.Join(temp, scope, "r-0000000000000000", "d", "s")) >= len(unix.RawSockaddrUnix{}.Path) ||
		kind == NativeSocket && (!nativeSocketTemp.MatchString(temp) ||
			len(filepath.Join(temp, scope, "r-0000000000000000", "d", nativeSocketName)) > MaxNativeSocketBytes) {
		temp, scope = shortSocketTemp, namespaceName("9l-gs")
	}
	root, path, err := namespace(temp, scope, true)
	if err != nil {
		return nil, err
	}
	token := make([]byte, 8)
	rand.Read(token)
	name := "r-" + hex.EncodeToString(token)
	if err := root.Mkdir(name, 0o700); err != nil {
		root.Close()
		return nil, err
	}
	dir, err := OpenChild(root, name, true)
	if err != nil {
		root.Close()
		return nil, err
	}
	lease, err := Lock(dir)
	if err != nil {
		dir.Close()
		root.Close()
		return nil, err
	}
	closeAll := func() {
		lease.Close()
		dir.Close()
		root.Close()
	}
	record := "9l-scratch-v1 " + name + " " + string(kind) + " " + id + "\n"
	if err := CreateFile(dir, recordName, []byte(record)); err != nil {
		closeAll()
		return nil, err
	}
	if err := dir.Mkdir("d", 0o700); err != nil {
		closeAll()
		return nil, err
	}
	// Refresh the envelope while leased so old allocations get the same
	// interruption grace as fresh ones when the owning process dies.
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		pulse := time.NewTicker(time.Second)
		defer pulse.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-pulse.C:
				_ = dir.Chtimes(".", now, now)
			}
		}
	}()
	var once sync.Once
	var retainErr error
	return &Scratch{Path: filepath.Join(path, name, "d"), release: func(retain bool) error {
		once.Do(func() {
			defer closeAll()
			close(stop)
			<-stopped
			if retain && kind == Screenshot {
				// The grace period starts on successful capture, not allocation.
				retainErr = CreateFile(dir, "retained", []byte("9l-screenshot-v1\n"))
				if retainErr == nil {
					return
				}
			}
			if checkSameDirectory(root, name, lease) == nil && dir.RemoveAll("d") == nil {
				if dir.Remove(recordName) == nil {
					_ = root.Remove(name)
				}
			}
		})
		return retainErr
	}}, nil
}

// CreateFile writes a new marker in an already validated directory. Callers
// publish their payload only after the marker has been written successfully.
func CreateFile(dir *os.Root, name string, data []byte) error {
	file, err := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return errors.Join(err, file.Close())
}

func Sweep(now time.Time, dryRun bool) (Report, error) {
	report, err := sweepNamespace(os.TempDir(), namespaceName("9l-gc"), now, dryRun)
	sockets, socketErr := sweepNamespace(shortSocketTemp, namespaceName("9l-gs"), now, dryRun)
	report.Actions = append(report.Actions, sockets.Actions...)
	report.Skipped += sockets.Skipped
	report.Limited = report.Limited || sockets.Limited
	return report, errors.Join(err, socketErr)
}

func sweepNamespace(temp, scope string, now time.Time, dryRun bool) (Report, error) {
	var report Report
	root, path, err := namespace(temp, scope, false)
	if errors.Is(err, os.ErrNotExist) {
		return report, nil
	}
	if err != nil {
		return report, err
	}
	defer root.Close()
	directory, err := root.Open(".")
	if err != nil {
		return report, err
	}
	defer directory.Close()
	names, err := directory.Readdirnames(MaxEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return report, err
	}
	report.Limited = len(names) > MaxEntries
	nodes := MaxEntries * 4
	for _, name := range names[:min(len(names), MaxEntries)] {
		if !entryName.MatchString(name) {
			continue
		}
		if nodes <= 0 {
			report.Limited = true
			break
		}
		removed, err := sweepEntry(root, name, now, dryRun, &nodes)
		if err != nil {
			report.Skipped++
		} else if removed {
			report.Actions = append(report.Actions, Action{Path: filepath.Join(path, name, "d"), Operation: "remove"})
		}
	}
	report.Limited = report.Limited || nodes <= 0
	return report, nil
}

func sweepEntry(root *os.Root, name string, now time.Time, dryRun bool, nodes *int) (bool, error) {
	dir, err := OpenChild(root, name, true)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer dir.Close()
	// Allocators publish the owner marker after taking the lease. Leave
	// unmarked entries alone so a sweep cannot take a new entry's lease first.
	if _, err := FileInfo(dir, recordName); err != nil {
		return false, err
	}
	lease, err := Lock(dir)
	if LeaseBusy(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer lease.Close()
	if err := checkSameDirectory(root, name, lease); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	raw, info, err := ReadFile(dir, recordName, 256)
	if err != nil {
		return false, err
	}
	fields := strings.Split(strings.TrimSuffix(string(raw), "\n"), " ")
	if len(fields) != 4 || fields[0] != "9l-scratch-v1" || fields[1] != name ||
		!Kind(fields[2]).valid() || (fields[3] != "" && !runID.MatchString(fields[3])) ||
		!strings.HasSuffix(string(raw), "\n") {
		return false, ErrUntrusted
	}
	age := now.Sub(info.ModTime())
	info, err = lease.Stat()
	if err != nil {
		return false, err
	}
	age = min(age, now.Sub(info.ModTime()))
	retained := false
	if Kind(fields[2]) == Screenshot {
		raw, marker, err := ReadFile(dir, "retained", 64)
		switch {
		case err == nil && string(raw) == "9l-screenshot-v1\n":
			age = now.Sub(marker.ModTime())
			retained = true
			if age < ScreenshotRetention {
				return false, nil
			}
		case !errors.Is(err, os.ErrNotExist):
			return false, ErrUntrusted
		}
	}
	if age < StaleAfter {
		return false, nil
	}
	file, err := dir.Open(".")
	if err != nil {
		return false, err
	}
	defer file.Close()
	names, err := file.Readdirnames(4)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	for _, name := range names {
		if name != recordName && name != "d" && !(retained && name == "retained") {
			return false, ErrUntrusted
		}
	}
	st, _ := owner(info)
	*nodes--
	tree, err := inspectTree(dir, "d", uint64(st.Dev), 0, nodes)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if err := checkSameDirectory(root, name, lease); err != nil {
		return false, err
	}
	if dryRun {
		return true, nil
	}
	if tree != nil {
		if err := tree.remove(dir, "d"); err != nil {
			return false, err
		}
	}
	if retained {
		if err := dir.Remove("retained"); err != nil {
			return false, err
		}
	}
	if err := dir.Remove(recordName); err != nil {
		return false, err
	}
	return true, root.Remove(name)
}

type checkedEntry struct {
	info     os.FileInfo
	children map[string]*checkedEntry
}

// Validate the complete tree before removing anything. Each name is relative
// to an open parent, so replacing an ancestor cannot redirect traversal.
func inspectTree(dir *os.Root, name string, dev uint64, depth int, nodes *int) (*checkedEntry, error) {
	if depth > 32 {
		return nil, ErrUntrusted
	}
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	st, owned := owner(info)
	if !owned || uint64(st.Dev) != dev || info.Mode().Perm()&0o022 != 0 {
		return nil, ErrUntrusted
	}
	if !info.IsDir() {
		if depth != 0 && ((info.Mode().IsRegular() && st.Nlink == 1) || info.Mode().Type() == os.ModeSocket) {
			return &checkedEntry{info: info}, nil
		}
		return nil, ErrUntrusted
	}
	childRoot, err := checkedDirectory(dir, name, info)
	if err != nil {
		return nil, err
	}
	defer childRoot.Close()
	file, err := childRoot.Open(".")
	if err != nil {
		return nil, err
	}
	defer file.Close()
	children, err := file.Readdirnames(*nodes + 1)
	*nodes -= len(children)
	if (err != nil && !errors.Is(err, io.EOF)) || *nodes < 0 {
		return nil, ErrUntrusted
	}
	tree := &checkedEntry{info: info, children: make(map[string]*checkedEntry, len(children))}
	for _, child := range children {
		entry, err := inspectTree(childRoot, child, dev, depth+1, nodes)
		if err != nil {
			return nil, ErrUntrusted
		}
		tree.children[child] = entry
	}
	return tree, nil
}

func (entry *checkedEntry) remove(parent *os.Root, name string) error {
	if entry.info.IsDir() {
		dir, err := checkedDirectory(parent, name, entry.info)
		if err != nil {
			return err
		}
		defer dir.Close()
		for child, checked := range entry.children {
			if err := checked.remove(dir, child); err != nil {
				return err
			}
		}
	}
	current, err := parent.Lstat(name)
	if err != nil || !os.SameFile(entry.info, current) || current.Mode() != entry.info.Mode() {
		return ErrUntrusted
	}
	return parent.Remove(name)
}

func checkedDirectory(parent *os.Root, name string, expected os.FileInfo) (*os.Root, error) {
	current, err := parent.Lstat(name)
	if err != nil || !os.SameFile(expected, current) || current.Mode() != expected.Mode() {
		return nil, ErrUntrusted
	}
	return openSameDirectory(parent, name, current)
}
