package repro

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Quality-Max/9lives-runner/internal/realpath"
)

// CheckSpec refuses an output path WriteSpec would refuse, so a caller finds
// out before it does the work whose result it wants to write.
func CheckSpec(root, output string) error {
	if filepath.IsAbs(output) || filepath.VolumeName(output) != "" || (output != "" && os.IsPathSeparator(output[0])) {
		return Error{"the path must stay inside the working directory and be relative to it"}
	}
	if !specName.MatchString(output) {
		return Error{"the path must name a .spec or .test file, such as tests/recovery.spec.ts"}
	}
	root, err := realpath.Resolve(root)
	if err != nil {
		return Error{"the working directory cannot be resolved"}
	}
	candidate := filepath.Join(root, filepath.FromSlash(output))
	if !realpath.Within(root, candidate) {
		return Error{"the path must stay inside the working directory and be relative to it"}
	}
	directory, err := locate(root, filepath.Dir(candidate))
	if err != nil {
		return err
	}
	// Windows reports a path below a regular file as missing, so look at the
	// nearest entry that exists.
	parent := filepath.Join(root, directory)
	info, err := os.Stat(parent)
	for errors.Is(err, fs.ErrNotExist) && parent != root {
		parent = filepath.Dir(parent)
		info, err = os.Stat(parent)
	}
	if err != nil || !info.IsDir() {
		return Error{"the path must be in a directory, or in one that can be created"}
	}
	_, err = os.Lstat(filepath.Join(root, directory, filepath.Base(candidate)))
	switch {
	case err == nil:
		return Error{"the file already exists; review and remove it, or name another one"}
	case !errors.Is(err, fs.ErrNotExist):
		return Error{"the path cannot be inspected"}
	}
	return nil
}

// WriteSpec writes a new spec below root under the rules of Generate and
// returns its path relative to root. It never replaces a file.
func WriteSpec(root, output, code string) (string, error) {
	return write(root, output, code, false)
}
