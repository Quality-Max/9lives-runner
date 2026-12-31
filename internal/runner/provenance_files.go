package runner

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// GitCheckout returns the root and commit of the checkout containing dir. It
// passes Git no caller environment except PATH.
func GitCheckout(ctx context.Context, dir string) (root, commit string, err error) {
	root, commit, _, err = provenanceCheckout(ctx, dir)
	if err == nil && !provenanceCommit.MatchString(commit) {
		err = errors.New("Git provenance unavailable")
	}
	return root, commit, err
}

// HashWorkspaceFile digests one slash-separated file below root with the
// checks of an explicit provenance input: no links in the path, a regular
// file, a size bound and no change while it is read. observe, when set,
// receives the size first and returns a writer for the same bytes.
func HashWorkspaceFile(root *os.Root, path string, limit int64, observe func(size int64) io.Writer) (string, int64, error) {
	return hashInputFile(root, filepath.FromSlash(path), limit, observe)
}

// CaptureSourceInputs lists the static local imports and nearest lockfiles
// of a spec in root, the scope agent provenance records.
func CaptureSourceInputs(ctx context.Context, root, source string) ([]ProvenanceDependency, error) {
	rel, err := filepath.Rel(root, source)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, errors.New("source outside execution workspace")
	}
	data, err := readProvenanceSource(source)
	if err != nil {
		return nil, err
	}
	return captureDependencies(ctx, root, source, filepath.ToSlash(rel), data)
}
