// Package realpath confines caller-named files to a directory. It follows
// every link on the way to a file, including the Windows directory junctions
// that filepath.EvalSymlinks leaves unresolved.
package realpath

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ErrOutside reports a path that is not below the root it is confined to.
var ErrOutside = errors.New("path is outside the root")

// Join returns the absolute form of raw, taking a relative path from root,
// without touching the file system. It refuses the Windows forms that name
// neither: a drive-relative path (C:x), a rooted path without a drive (\x),
// and a network or device path on another volume than root. Looking up a
// network path would already contact its server.
func Join(root, raw string) (string, error) {
	volume := filepath.VolumeName(filepath.Clean(raw))
	if !filepath.IsAbs(raw) {
		if volume != "" || (raw != "" && os.IsPathSeparator(raw[0])) {
			return "", ErrOutside
		}
		return filepath.Join(root, raw), nil
	}
	drive := len(volume) == 2 && volume[1] == ':'
	if volume != "" && !drive && !strings.EqualFold(volume, filepath.VolumeName(root)) {
		return "", ErrOutside
	}
	return filepath.Clean(raw), nil
}

// Within reports whether path is root or below it. Both must be resolved.
func Within(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
}
