package acceptedbaseline

import (
	"crypto/rand"
	"encoding/hex"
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
	extension     = ".json"
	lockName      = ".lock"
	temporaryName = ".tmp-"
	maxBaselines  = 500
)

var (
	errDirectory = errors.New(Directory + " and the directories above it must be ordinary directories, not links")
	errStorage   = errors.New("the accepted baselines could not be read or written")
	errBusy      = errors.New("another 9l is changing the accepted baselines; if none is running, remove " + Directory + "/" + lockName)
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
// accepted yet and create is false.
func (s Store) open(create bool) (root *os.Root, present bool, err error) {
	root, err = os.OpenRoot(s.root)
	if err != nil {
		return nil, false, errStorage
	}
	for _, name := range parents() {
		info, err := root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			if !create {
				return root, false, nil
			}
			mode := fs.FileMode(0o700)
			if name == parents()[0] {
				mode = 0o755 // Shared with the project's committed settings.
			}
			if err := root.Mkdir(name, mode); err != nil && !errors.Is(err, fs.ErrExist) {
				root.Close()
				return nil, false, errStorage
			}
			info, err = root.Lstat(name)
		}
		if err != nil || !info.IsDir() {
			root.Close()
			return nil, false, errDirectory
		}
	}
	return root, true, nil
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
	root, present, err := s.open(false)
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
	root, present, err := s.open(false)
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
	entries, err := directory.Readdirnames(-1)
	if err != nil {
		return nil, errStorage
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
// before and nothing else is left behind.
func (s Store) Change(key string, change func(present []byte) ([]byte, error)) (err error) {
	if !ValidKey(key) {
		return ErrMissing
	}
	root, _, err := s.open(true)
	if err != nil {
		return err
	}
	defer root.Close()
	// Directories that are empty afterwards were made for nothing; one that is
	// not empty stays, because Remove refuses it.
	defer func() {
		all := parents()
		for index := len(all) - 1; index >= 0; index-- {
			_ = root.Remove(all[index])
		}
	}()
	lock := path.Join(Directory, lockName)
	if err := root.Mkdir(lock, 0o700); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return errBusy
		}
		return errStorage
	}
	defer root.Remove(lock)

	entries, err := names(root)
	if err != nil {
		return err
	}
	for _, name := range entries {
		if strings.HasPrefix(name, temporaryName) {
			_ = root.Remove(path.Join(Directory, name)) // Left by a 9l that was killed.
		}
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
	return replace(root, file(key), next)
}

func replace(root *os.Root, name string, content []byte) error {
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return errStorage
	}
	temporary := path.Join(Directory, temporaryName+hex.EncodeToString(nonce[:]))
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
