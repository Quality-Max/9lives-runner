package localenv

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/appenv"
	"github.com/Quality-Max/9lives-runner/internal/reclaim"
)

const (
	maxRecordBytes = 1 << 20
	maxRecords     = 256
	recordLockWait = 10 * time.Second

	approvalsDir    = "approvals"
	preparationsDir = "preparations"
	environmentsDir = "environments"
	recordDir       = "record"
)

var recordID = regexp.MustCompile(`^[a-f0-9]{32}$`)

// store keeps approvals, preparations and environments in one private
// directory outside every checkout: an approval a repository can write
// authorizes nothing. It never holds a secret value.
type store struct {
	path string
	root *os.Root
}

// DefaultState is the state directory of the current user.
func DefaultState() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", problem("state-unavailable", "the user configuration directory is unknown")
	}
	return filepath.Join(base, "9lives", "environments"), nil
}

func openStore(path string) (*store, error) {
	if !reclaim.Supported {
		return nil, problem("unsupported-host", "local environments run on macOS and Linux only")
	}
	unusable := problem("state-unavailable", "the state directory must be a private directory (mode 0700) of this user on trusted parents")
	path, err := filepath.Abs(path)
	if err != nil || os.MkdirAll(path, 0o700) != nil {
		return nil, unusable
	}
	parent, err := reclaim.OpenDirectory(filepath.Dir(path))
	if err != nil {
		return nil, unusable
	}
	defer parent.Close()
	root, err := reclaim.OpenChild(parent, filepath.Base(path), true)
	if err != nil {
		return nil, unusable
	}
	for _, name := range []string{approvalsDir, preparationsDir, environmentsDir} {
		if err := root.Mkdir(name, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			root.Close()
			return nil, unusable
		}
	}
	return &store{path, root}, nil
}

func (s *store) close() { _ = s.root.Close() }

// outside refuses a state directory the repository could write or commit.
// Compare directory identities. Even after resolving links, two spellings of
// a directory can differ on a case-insensitive file system.
func (s *store) outside(checkout string) error {
	top, err := os.Stat(checkout)
	if err != nil || !top.IsDir() {
		return problem("source-unavailable", "the checkout directory identity could not be checked")
	}
	state, err := filepath.EvalSymlinks(s.path)
	if err != nil {
		return problem("state-unavailable", "the state directory cannot be resolved")
	}
	for {
		dir, err := os.Stat(state)
		if err != nil || !dir.IsDir() {
			return problem("state-unavailable", "the state directory cannot be resolved")
		}
		if os.SameFile(top, dir) {
			return problem("state-in-checkout", "the state directory must be outside the checkout it holds approvals for")
		}
		parent := filepath.Dir(state)
		if parent == state {
			return nil
		}
		state = parent
	}
}

// approval and saveApproval keep the latest decision per checkout and recipe.
func (s *store) approval(key string) (appenv.Approval, error) {
	raw, err := s.read(approvalsDir, key+".json")
	if errors.Is(err, os.ErrNotExist) {
		return appenv.Approval{}, problem("not-approved", "review the recipe with 9l env approve first")
	}
	if err != nil {
		return appenv.Approval{}, err
	}
	return appenv.ParseApproval(raw)
}

func (s *store) saveApproval(key string, approval appenv.Approval) error {
	dir, err := reclaim.OpenChild(s.root, approvalsDir, true)
	if err != nil {
		return problem("state-unavailable", "approvals cannot be opened")
	}
	defer dir.Close()
	return writeRecord(dir, key+".json", approval)
}

func (s *store) read(directory, name string) ([]byte, error) {
	dir, err := reclaim.OpenChild(s.root, directory, true)
	if err != nil {
		return nil, problem("state-unavailable", directory+" cannot be opened")
	}
	defer dir.Close()
	return readRecord(dir, name)
}

func (s *store) list(directory string) ([]string, error) {
	dir, err := reclaim.OpenChild(s.root, directory, true)
	if err != nil {
		return nil, problem("state-unavailable", directory+" cannot be opened")
	}
	defer dir.Close()
	handle, err := dir.Open(".")
	if err != nil {
		return nil, problem("state-unavailable", directory+" cannot be listed")
	}
	defer handle.Close()
	names, err := handle.Readdirnames(-1)
	if err != nil {
		return nil, problem("state-unavailable", directory+" cannot be listed")
	}
	names = slices.DeleteFunc(names, func(name string) bool { return !recordID.MatchString(name) })
	slices.Sort(names)
	return names, nil
}

// entry is the directory of one environment or one preparation. Whoever
// changes its provider resources holds the lease; the operating system
// releases it when the process dies, however it dies.
type entry struct {
	id     string
	parent *os.Root
	root   *os.Root
}

func newID() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", problem("identity-unavailable", "no random identity")
	}
	return hex.EncodeToString(raw), nil
}

func (s *store) create(directory, id string) (*entry, error) {
	names, err := s.list(directory)
	if err != nil {
		return nil, err
	}
	if len(names) >= maxRecords {
		return nil, problem("too-many-records", "stop environments, or discard preparations, that are no longer needed, then run 9l env reconcile")
	}
	parent, err := reclaim.OpenChild(s.root, directory, true)
	if err != nil {
		return nil, problem("state-unavailable", directory+" cannot be opened")
	}
	if err := parent.Mkdir(id, 0o700); err != nil {
		parent.Close()
		return nil, problem("state-unavailable", "no record can be created")
	}
	return openEntry(parent, id)
}

func (s *store) open(directory, id string) (*entry, error) {
	missing := problem("unknown-record", "no such "+map[string]string{environmentsDir: "environment", preparationsDir: "preparation"}[directory])
	if !recordID.MatchString(id) {
		return nil, missing
	}
	parent, err := reclaim.OpenChild(s.root, directory, true)
	if err != nil {
		return nil, problem("state-unavailable", directory+" cannot be opened")
	}
	if _, err := parent.Lstat(id); errors.Is(err, os.ErrNotExist) {
		parent.Close()
		return nil, missing
	}
	return openEntry(parent, id)
}

func openEntry(parent *os.Root, id string) (*entry, error) {
	root, err := reclaim.OpenChild(parent, id, true)
	if err != nil {
		parent.Close()
		return nil, problem("state-unavailable", "the record cannot be opened")
	}
	if err := root.Mkdir(recordDir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		root.Close()
		parent.Close()
		return nil, problem("state-unavailable", "the record cannot be opened")
	}
	return &entry{id, parent, root}, nil
}

func (e *entry) close() {
	_ = e.root.Close()
	_ = e.parent.Close()
}

// remove forgets the entry. The caller holds its lease.
func (e *entry) remove() error {
	if e.parent.RemoveAll(e.id) != nil {
		return problem("state-unavailable", "the record cannot be removed")
	}
	return nil
}

var errBusy = problem("in-progress", "another 9l process is working on it")

// lease waits until ctx ends for the exclusive right to change provider
// resources.
func (e *entry) lease(ctx context.Context) (*os.File, error) {
	return lock(ctx, e.root)
}

// leaseNow does not wait for another owner. Its short grace covers a child
// process of this one that was forked, but has not yet closed its copy of a
// lease that was just released.
func (e *entry) leaseNow() (*os.File, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return e.lease(ctx)
}

func lock(ctx context.Context, dir *os.Root) (*os.File, error) {
	for {
		file, err := reclaim.Lock(dir)
		if err == nil {
			return file, nil
		}
		if !reclaim.LeaseBusy(err) {
			return nil, problem("state-unavailable", "the record cannot be locked")
		}
		select {
		case <-ctx.Done():
			return nil, errBusy
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// environment reads the record. A write replaces the file, so a reader
// needs no lock.
func (e *entry) environment() (appenv.Environment, error) {
	record, err := reclaim.OpenChild(e.root, recordDir, true)
	if err != nil {
		return appenv.Environment{}, problem("state-unavailable", "the record cannot be opened")
	}
	defer record.Close()
	raw, err := readRecord(record, "environment.json")
	if errors.Is(err, os.ErrNotExist) {
		return appenv.Environment{}, errNoRecord
	}
	if err != nil {
		return appenv.Environment{}, err
	}
	found, err := appenv.ParseEnvironment(raw)
	if err == nil && found.ID != e.id {
		err = problem("state-unavailable", "the record belongs to another environment")
	}
	return found, err
}

// errNoRecord is an entry whose process died before the first record. The
// provider was asked for nothing.
var errNoRecord = problem("unknown-record", "the environment was never requested")

// update applies one change to the current record under a short lock, so a
// stop request from another process is never lost.
func (e *entry) update(change func(appenv.Environment) (appenv.Environment, error)) (appenv.Environment, error) {
	record, err := reclaim.OpenChild(e.root, recordDir, true)
	if err != nil {
		return appenv.Environment{}, problem("state-unavailable", "the record cannot be opened")
	}
	defer record.Close()
	ctx, cancel := context.WithTimeout(context.Background(), recordLockWait)
	defer cancel()
	held, err := lock(ctx, record)
	if err != nil {
		return appenv.Environment{}, err
	}
	defer held.Close()
	current, err := e.environment()
	if err != nil {
		return current, err
	}
	next, err := change(current)
	if err != nil {
		return current, err
	}
	if err := writeRecord(record, "environment.json", next); err != nil {
		return current, err
	}
	return next, nil
}

// begin stores the first record of a generation with the recipe it follows.
func (e *entry) begin(environment appenv.Environment, recipe []byte) error {
	if err := writeFile(e.root, recipeName(environment.RecipeSHA256), recipe); err != nil {
		return err
	}
	record, err := reclaim.OpenChild(e.root, recordDir, true)
	if err != nil {
		return problem("state-unavailable", "the record cannot be opened")
	}
	defer record.Close()
	ctx, cancel := context.WithTimeout(context.Background(), recordLockWait)
	defer cancel()
	held, err := lock(ctx, record)
	if err != nil {
		return err
	}
	defer held.Close()
	return writeRecord(record, "environment.json", environment)
}

func recipeName(digest string) string { return "recipe-" + digest + ".json" }

// recipe reads the recipe an environment was started from. The checkout may
// have changed or gone since, and stopping must not depend on it.
func (e *entry) recipe(environment appenv.Environment) (appenv.Recipe, error) {
	raw, err := readRecord(e.root, recipeName(environment.RecipeSHA256))
	if err != nil {
		return appenv.Recipe{}, problem("state-unavailable", "the stored recipe cannot be read")
	}
	return appenv.ParseRecipe(raw)
}

func readRecord(dir *os.Root, name string) ([]byte, error) {
	raw, _, err := reclaim.ReadFile(dir, name, maxRecordBytes)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, problem("state-unavailable", "a record cannot be read")
	}
	return raw, err
}

func writeRecord(dir *os.Root, name string, value any) error {
	var raw bytes.Buffer
	encoder := json.NewEncoder(&raw)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(value) != nil {
		return problem("state-unavailable", "a record cannot be written")
	}
	return writeFile(dir, name, raw.Bytes())
}

// writeFile replaces name in one step and returns after the bytes are
// durable: a resource is recorded before anything depends on it.
func writeFile(dir *os.Root, name string, raw []byte) error {
	failed := problem("state-unavailable", "a record cannot be written")
	suffix, err := newID()
	if err != nil {
		return err
	}
	temporary := "." + suffix
	file, err := dir.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return failed
	}
	_, err = file.Write(raw)
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		_ = dir.Remove(temporary)
		return failed
	}
	if dir.Rename(temporary, name) != nil {
		_ = dir.Remove(temporary)
		return failed
	}
	if parent, err := dir.Open("."); err == nil {
		_ = parent.Sync()
		_ = parent.Close()
	}
	return nil
}
