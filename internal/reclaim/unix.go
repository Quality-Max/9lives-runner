//go:build darwin || linux

package reclaim

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const Supported = true

var ErrUntrusted = errors.New("untrusted cleanup state")

func owner(info os.FileInfo) (*syscall.Stat_t, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	return st, ok && st.Uid == uint32(os.Geteuid())
}

func OpenDirectory(path string) (*os.Root, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	// macOS exposes its standard temporary paths through system aliases.
	if runtime.GOOS == "darwin" && (absolute == "/var" || absolute == "/tmp" ||
		strings.HasPrefix(absolute, "/var/") || strings.HasPrefix(absolute, "/tmp/")) {
		absolute = "/private" + absolute
	}
	root, err := os.OpenRoot("/")
	if err != nil {
		return nil, err
	}
	for component := range strings.SplitSeq(strings.TrimPrefix(absolute, "/"), "/") {
		if component == "" {
			continue
		}
		child, err := OpenChild(root, component, false)
		root.Close()
		if err != nil {
			return nil, err
		}
		root = child
	}
	return root, nil
}

func OpenChild(root *os.Root, name string, private bool) (*os.Root, error) {
	if name == "." || name == ".." || filepath.Base(name) != name {
		return nil, ErrUntrusted
	}
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	st, owned := owner(info)
	if st == nil || !info.IsDir() || (private && (!owned || info.Mode().Perm() != 0o700)) ||
		(!private && ((!owned && st.Uid != 0) || (info.Mode().Perm()&0o022 != 0 && info.Mode()&os.ModeSticky == 0))) {
		return nil, ErrUntrusted
	}
	if private {
		parent, err := root.Stat(".")
		if err != nil {
			return nil, err
		}
		parentStat, _ := owner(parent)
		if parentStat == nil || parentStat.Dev != st.Dev {
			return nil, ErrUntrusted
		}
	}
	return openSameDirectory(root, name, info)
}

func openSameDirectory(root *os.Root, name string, info os.FileInfo) (*os.Root, error) {
	child, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := child.Stat(".")
	if err != nil || !os.SameFile(info, opened) || info.Mode() != opened.Mode() {
		child.Close()
		return nil, ErrUntrusted
	}
	current, err := root.Lstat(name)
	if err != nil || !os.SameFile(opened, current) || opened.Mode() != current.Mode() {
		child.Close()
		return nil, ErrUntrusted
	}
	return child, nil
}

// Lock is an exclusive, nonblocking lease on the open directory's inode.
// The OS releases it on process death. Closing the file releases the lease.
func Lock(dir *os.Root) (*os.File, error) {
	file, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func LeaseBusy(err error) bool { return errors.Is(err, unix.EWOULDBLOCK) }

func FileInfo(dir *os.Root, name string) (os.FileInfo, error) {
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	st, owned := owner(info)
	if !owned || !info.Mode().IsRegular() || st.Nlink != 1 || info.Mode().Perm()&0o022 != 0 {
		return nil, ErrUntrusted
	}
	return info, nil
}

func ReadFile(dir *os.Root, name string, limit int64) ([]byte, os.FileInfo, error) {
	info, err := FileInfo(dir, name)
	if err != nil {
		return nil, nil, err
	}
	if info.Size() > limit {
		return nil, nil, ErrUntrusted
	}
	// Open relative to the already checked directory, without following
	// links or blocking on a FIFO substituted for the checked regular file.
	parent, err := dir.Open(".")
	if err != nil {
		return nil, nil, err
	}
	defer parent.Close()
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, nil, ErrUntrusted
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(data)) > limit {
		return nil, nil, ErrUntrusted
	}
	return data, info, nil
}

func checkSameDirectory(parent *os.Root, name string, leased *os.File) error {
	current, err := parent.Lstat(name)
	if err != nil {
		return err
	}
	original, err := leased.Stat()
	if err != nil || !os.SameFile(current, original) {
		return fmt.Errorf("%w: directory changed", ErrUntrusted)
	}
	return nil
}
