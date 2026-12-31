package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// samePath reports whether two paths name one file, which need not exist yet.
// It is used to refuse an output that would replace an input or another
// output, so it prefers a false "same" over a false "different".
func samePath(a, b string) bool {
	for _, left := range []string{a, filepath.Clean(a)} {
		for _, right := range []string{b, filepath.Clean(b)} {
			if sameLocation(locate(left), locate(right)) {
				return true
			}
		}
	}
	return false
}

// location is the nearest existing file or directory on a path, and the part
// of the path below it that does not exist.
type location struct {
	existing os.FileInfo
	rest     string
}

func sameLocation(a, b location) bool {
	if a.existing == nil || b.existing == nil || !os.SameFile(a.existing, b.existing) {
		return false
	}
	// The default file systems of these two ignore case.
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(a.rest, b.rest)
	}
	return a.rest == b.rest
}

func locate(path string) location {
	path = followLinks(path)
	rest := ""
	for {
		if info, err := os.Stat(path); err == nil {
			return location{info, rest}
		}
		parent := filepath.Dir(path)
		if parent == path {
			return location{}
		}
		rest = filepath.Join(filepath.Base(path), rest)
		path = parent
	}
}

// followLinks resolves every symbolic link on a path, as filepath.EvalSymlinks
// does, but also when the link's target or a directory does not exist.
func followLinks(path string) string {
	if !filepath.IsAbs(path) {
		if cwd, err := os.Getwd(); err == nil {
			// Not filepath.Join: it would drop "link/.." without following the link.
			path = cwd + string(filepath.Separator) + path
		}
	}
	split := func(path string) (string, []string) {
		volume := filepath.VolumeName(path)
		return volume + string(filepath.Separator), strings.Split(filepath.ToSlash(path[len(volume):]), "/")
	}
	resolved, parts := split(path)
	for links := 0; len(parts) > 0; {
		part := parts[0]
		parts = parts[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			resolved = filepath.Dir(resolved)
			continue
		}
		next := filepath.Join(resolved, part)
		target, err := os.Readlink(next)
		if err != nil || links == 255 {
			resolved = next
			continue
		}
		links++
		if filepath.IsAbs(target) {
			var above []string
			resolved, above = split(target)
			parts = append(above, parts...)
		} else {
			parts = append(strings.Split(filepath.ToSlash(target), "/"), parts...)
		}
	}
	return resolved
}
