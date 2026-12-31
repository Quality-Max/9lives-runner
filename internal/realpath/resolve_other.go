//go:build !windows

package realpath

import "path/filepath"

// Resolve returns the location of an existing path after every link.
func Resolve(path string) (string, error) { return filepath.EvalSymlinks(path) }
