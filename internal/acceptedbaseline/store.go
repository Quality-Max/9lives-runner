package acceptedbaseline

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
)

// Directory holds the files, below the project's working directory.
const Directory = ".9lives/memory/baselines"

const (
	extension = ".json"
	lockName  = ".lock"
	// One name is enough, because only the holder of the lock writes. It is
	// also why a file left by a 9l that was killed is found without a search.
	temporaryName = ".9l-baseline-write.tmp"
	maxBaselines  = 500
	// maxEntries bounds a listing, whatever else is in the directory.
	maxEntries = 5000
)

var (
	errDirectory = errors.New(Directory + " and the directories above it must be ordinary directories, not links")
	errStorage   = errors.New("the accepted baselines could not be read or written")
	errBusy      = errors.New("another 9l is changing the accepted baselines; if none is running, remove " + Directory + "/" + lockName)
	errCrowded   = errors.New(Directory + " holds too many entries to list; move out the files that are not accepted baselines")
	errTooMany   = errors.New("there are too many accepted baselines; remove those no longer used")
)

// Store reads and writes the files of one project. It never follows a link
// and never leaves the project's directory.
type Store struct{ root string }

func NewStore(root string) Store { return Store{root} }

// parents are the directories from the project down to Directory.
func parents() []string {
	parts := strings.Split(Directory, "/")
	names := make([]string, len(parts))
	for index := range parts {
		names[index] = strings.Join(parts[:index+1], "/")
	}
	return names
}

// open returns the project's directory. present is false when nothing has been
// accepted yet and create is false. created are the directories this call made,
// the outermost first; the caller removes those it did not need.
func (s Store) open(create bool) (root *os.Root, present bool, created []string, err error) {
	root, err = os.OpenRoot(s.root)
	if err != nil {
		return nil, false, nil, errStorage
	}
	fail := func(err error) (*os.Root, bool, []string, error) {
		removeEmpty(root, created)
		root.Close()
		return nil, false, nil, err
	}
	for _, name := range parents() {
		info, err := root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			if !create {
				return root, false, nil, nil
			}
			mode := fs.FileMode(0o700)
			if name == parents()[0] {
				mode = 0o755 // Shared with the project's committed settings.
			}
			if err := root.Mkdir(name, mode); err == nil {
				created = append(created, name)
			} else if !errors.Is(err, fs.ErrExist) {
				return fail(errStorage)
			}
			info, err = root.Lstat(name)
		}
		if err != nil || !info.IsDir() {
			return fail(errDirectory)
		}
	}
	return root, true, created, nil
}

// removeEmpty removes the directories that are still empty, the innermost
// first. Remove refuses one that is not.
func removeEmpty(root *os.Root, directories []string) {
	for _, name := range slices.Backward(directories) {
		_ = root.Remove(name)
	}
}

func file(key string) string { return path.Join(Directory, key+extension) }

func read(root *os.Root, key string) ([]byte, error) {
	info, err := root.Lstat(file(key))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrMissing
	}
	if err != nil {
		return nil, errStorage
	}
	if !info.Mode().IsRegular() || info.Size() > maxFileBytes {
		return nil, ErrInvalid
	}
	opened, err := root.Open(file(key))
	if err != nil {
		return nil, errStorage
	}
	defer opened.Close()
	data, err := io.ReadAll(io.LimitReader(opened, maxFileBytes+1))
	if err != nil {
		return nil, errStorage
	}
	return data, nil
}

// Read returns the bytes of one file. ErrMissing says that there is none.
func (s Store) Read(key string) ([]byte, error) {
	if !ValidKey(key) {
		return nil, ErrMissing
	}
	root, present, _, err := s.open(false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if !present {
		return nil, ErrMissing
	}
	return read(root, key)
}

// Keys lists the accepted baselines in a stable order.
func (s Store) Keys() ([]string, error) {
	root, present, _, err := s.open(false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if !present {
		return nil, nil
	}
	return keys(root)
}

func names(root *os.Root) ([]string, error) {
	directory, err := root.Open(Directory)
	if err != nil {
		return nil, errStorage
	}
	defer directory.Close()
	entries, err := directory.Readdirnames(maxEntries + 1)
	if err != nil && err != io.EOF {
		return nil, errStorage
	}
	if len(entries) > maxEntries {
		return nil, errCrowded
	}
	slices.Sort(entries)
	return entries, nil
}

func keys(root *os.Root) ([]string, error) {
	entries, err := names(root)
	if err != nil {
		return nil, err
	}
	var found []string
	for _, name := range entries {
		if key, ok := strings.CutSuffix(name, extension); ok && ValidKey(key) {
			found = append(found, key)
		}
	}
	return found, nil
}

// Change replaces the file of key with what change returns for its present
// bytes, which are nil when there is none; returning nil removes it. No other
// 9l changes the files meanwhile. When change or a write fails the file is as
// before, and what this call made besides it is gone. Nothing else in the
// directories is touched.
func (s Store) Change(key string, change func(present []byte) ([]byte, error)) (err error) {
	if !ValidKey(key) {
		return ErrMissing
	}
	root, _, created, err := s.open(true)
	if err != nil {
		return err
	}
	defer root.Close()
	defer removeEmpty(root, created)
	lock := path.Join(Directory, lockName)
	if err := root.Mkdir(lock, 0o700); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return errBusy
		}
		return errStorage
	}
	defer root.Remove(lock)

	temporary := path.Join(Directory, temporaryName)
	if info, err := root.Lstat(temporary); err == nil && info.Mode().IsRegular() {
		_ = root.Remove(temporary) // Left by a 9l that was killed.
	}
	present, err := read(root, key)
	missing := errors.Is(err, ErrMissing)
	// A file that is too large or no file can still be removed, never replaced.
	if err != nil && !missing && !errors.Is(err, ErrInvalid) {
		return err
	}
	if errors.Is(err, ErrInvalid) {
		present = []byte{}
	}
	next, err := change(present)
	if err != nil {
		return err
	}
	if next == nil {
		if root.Remove(file(key)) != nil && !missing {
			return errStorage
		}
		return nil
	}
	if missing {
		all, err := keys(root)
		if err != nil {
			return err
		}
		if len(all) >= maxBaselines {
			return errTooMany
		}
	}
	return replace(root, temporary, file(key), next)
}

func replace(root *os.Root, temporary, name string, content []byte) error {
	written, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errStorage
	}
	_, err = written.Write(content)
	if err == nil {
		err = written.Sync()
	}
	if closeErr := written.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = root.Rename(temporary, name)
	}
	if err != nil {
		_ = root.Remove(temporary)
		return errStorage
	}
	return nil
}
