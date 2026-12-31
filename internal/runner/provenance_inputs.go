package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	DependencyInput      = "input"
	provenanceMaxInputs  = 32
	provenanceInputLimit = 8 << 20
	provenanceInputBytes = 32 << 20
)

func validProvenanceInputPath(path string) bool {
	if !validDependencyPath(path) || strings.Contains(path, ":") {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		if strings.EqualFold(part, ".git") || strings.TrimRight(part, ". ") != part {
			return false
		}
	}
	_, err := filepath.Localize(path)
	return err == nil
}

func captureProvenanceInputs(ctx context.Context, workspace string, paths []string) ([]ProvenanceDependency, error) {
	if len(paths) == 0 || len(paths) > provenanceMaxInputs {
		return nil, errors.New("agent provenance requires 1 to 32 explicit input files")
	}
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		if !validProvenanceInputPath(path) {
			return nil, errors.New("invalid agent provenance input path; use a clean workspace-relative file path")
		}
		if seen[path] {
			return nil, errors.New("duplicate agent provenance input path")
		}
		seen[path] = true
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, errors.New("agent provenance input workspace unavailable")
	}
	defer root.Close()
	deps := make([]ProvenanceDependency, 0, len(paths))
	remaining := int64(provenanceInputBytes)
	for _, path := range paths {
		if ctx.Err() != nil {
			return nil, errors.New("provenance capture canceled")
		}
		digest, size, err := hashProvenanceInput(root, filepath.FromSlash(path), min(provenanceInputLimit, remaining))
		if err != nil {
			return nil, err
		}
		remaining -= size
		deps = append(deps, ProvenanceDependency{Path: path, Kind: DependencyInput, SHA256: digest})
	}
	if ctx.Err() != nil {
		return nil, errors.New("provenance capture canceled")
	}
	return deps, nil
}

// statProvenanceInput rejects links in both the file and its parents. Root
// also confines lookup if a component is replaced during capture.
func statProvenanceInput(root *os.Root, path string) (os.FileInfo, error) {
	for dir := filepath.Dir(path); dir != "."; dir = filepath.Dir(dir) {
		info, err := root.Lstat(dir)
		if err != nil || !info.IsDir() {
			return nil, errors.New("agent provenance input is unavailable or has a symlink parent")
		}
	}
	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("agent provenance input is unavailable or is not a regular file")
	}
	return info, nil
}

func hashProvenanceInput(root *os.Root, path string, limit int64) (string, int64, error) {
	return hashInputFile(root, path, limit, nil)
}

// hashInputFile also copies the bytes it hashes to the writer observe
// returns for the file's size, when observe is set.
func hashInputFile(root *os.Root, path string, limit int64, observe func(size int64) io.Writer) (string, int64, error) {
	info, err := statProvenanceInput(root, path)
	if err != nil {
		return "", 0, err
	}
	tooLarge := errors.New("agent provenance inputs exceed 8 MiB per file or 32 MiB total")
	if info.Size() > limit {
		return "", 0, tooLarge
	}
	file, err := root.OpenFile(path, provenanceInputOpenFlags, 0)
	if err != nil {
		return "", 0, errors.New("agent provenance input unavailable")
	}
	defer file.Close()
	changed := errors.New("agent provenance input changed during capture")
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return "", 0, changed
	}
	hash := sha256.New()
	sink := io.Writer(hash)
	if observe != nil {
		sink = io.MultiWriter(hash, observe(opened.Size()))
	}
	n, err := io.Copy(sink, io.LimitReader(file, limit+1))
	if err != nil {
		return "", 0, errors.New("agent provenance input unavailable")
	}
	if n > limit {
		return "", 0, tooLarge
	}
	after, err := statProvenanceInput(root, path)
	if err != nil || !os.SameFile(opened, after) || n != opened.Size() || n != after.Size() || !opened.ModTime().Equal(after.ModTime()) {
		return "", 0, changed
	}
	return hex.EncodeToString(hash.Sum(nil)), n, nil
}
