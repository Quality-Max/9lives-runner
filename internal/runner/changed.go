package runner

import (
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// changedSpecs resolves Git paths against the working-tree root. An explicit
// base is resolved to a commit first so no ref can be interpreted as a flag
// or path by a later command.
func changedSpecs(ref string, adapters []Adapter) ([]string, error) {
	root, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return nil, errors.New("--changed-since requires Git and a working tree")
	}
	workDir, err := filepath.EvalSymlinks(strings.TrimSuffix(string(root), "\n"))
	if err != nil {
		return nil, errors.New("--changed-since could not resolve the working tree root")
	}
	git := func(args ...string) ([]byte, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = workDir
		return cmd.Output()
	}
	base, err := git("rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return nil, errors.New("--changed-since could not resolve the base ref to a commit")
	}
	mergeBase, err := git("merge-base", "HEAD", strings.TrimSpace(string(base)))
	if err != nil {
		return nil, errors.New("--changed-since could not find a merge base with HEAD")
	}
	diff, err := git("diff", "--name-status", "-z", "--no-ext-diff", "--find-renames", strings.TrimSpace(string(mergeBase)), "--")
	if err != nil {
		return nil, errors.New("--changed-since could not list changed paths")
	}
	untracked, err := git("ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, errors.New("--changed-since could not list untracked paths")
	}
	paths := map[string]bool{}
	add := func(path string) {
		if path != "" && adapterFor(adapters, path) != nil {
			paths[filepath.Join(workDir, filepath.FromSlash(path))] = true
		}
	}
	entries := strings.Split(strings.TrimSuffix(string(diff), "\x00"), "\x00")
	for len(entries) >= 2 {
		status, path := entries[0], entries[1]
		entries = entries[2:]
		if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
			if len(entries) == 0 {
				return nil, errors.New("--changed-since received an incomplete Git path list")
			}
			destination := entries[0]
			entries = entries[1:]
			// A spec moved onto a supported path is runnable there. If
			// moved out of the supported set, account for its removal.
			if strings.HasPrefix(status, "C") || adapterFor(adapters, destination) != nil {
				path = destination
			}
		}
		add(path)
	}
	for path := range strings.SplitSeq(string(untracked), "\x00") {
		add(path)
	}
	out := make([]string, 0, len(paths))
	for path := range paths {
		out = append(out, path)
	}
	slices.Sort(out)
	return out, nil
}
