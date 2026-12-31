package repro

import (
	"os"
	"path/filepath"
)

// CheckSpec refuses an output path WriteSpec would refuse, so a caller finds
// out before it does the work whose result it wants to write.
func CheckSpec(root, output string) error {
	if filepath.IsAbs(output) || filepath.VolumeName(output) != "" || !within(root, filepath.Join(root, filepath.FromSlash(output))) {
		return Error{"the path must stay inside the working directory and be relative to it"}
	}
	if !specName.MatchString(output) {
		return Error{"the path must name a .spec or .test file, such as tests/recovery.spec.ts"}
	}
	if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(output))); err == nil {
		return Error{"the file already exists; review and remove it, or name another one"}
	}
	return nil
}

// WriteSpec writes a new spec below root under the rules of Generate and
// returns its path relative to root. It never replaces a file.
func WriteSpec(root, output, code string) (string, error) {
	return write(root, output, code, false)
}
