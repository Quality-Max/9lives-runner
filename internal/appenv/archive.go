package appenv

import (
	"archive/tar"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// WriteContext writes the build context of one service as a tar archive of
// exactly the files inputs identifies, relative to the context directory. It
// fails when the checkout no longer has them. The caller must not hand the
// archive to a builder before WriteContext returned nil: only then are its
// bytes the approved ones.
func WriteContext(ctx context.Context, workspace string, inputs Inputs, service string, w io.Writer) error {
	if err := inputs.validate(); err != nil {
		return err
	}
	index := slices.IndexFunc(inputs.Contexts, func(c ContextIdentity) bool { return c.Service == service })
	if index < 0 {
		return reject("unknown-reference", "service")
	}
	approved := inputs.Contexts[index]
	ctx, cancel := context.WithTimeout(ctx, captureTimeLimit)
	defer cancel()
	top, commit, err := runner.GitCheckout(ctx, workspace)
	if err != nil {
		return reject("source-unavailable", "")
	}
	if commit != inputs.Commit {
		return reject("approval-stale", "commit")
	}
	if top, err = filepath.EvalSymlinks(top); err != nil {
		return reject("source-unavailable", "")
	}
	root, err := os.OpenRoot(top)
	if err != nil {
		return reject("source-unavailable", "")
	}
	defer root.Close()
	c := &capture{ctx: ctx, root: root, top: top, read: map[string]workingFile{}, changes: map[string]Uncommitted{}}
	if err := c.list(commit); err != nil {
		return err
	}
	archive := tar.NewWriter(w)
	current, err := c.context(service, approved.Path, archive)
	if err != nil {
		return err
	}
	if current != approved {
		return reject("approval-stale", "context:"+service)
	}
	if archive.Close() != nil {
		return reject("output-unavailable", "context:"+service)
	}
	return nil
}

// archiveFile omits owner and time, which are not part of the identity.
func archiveFile(archive *tar.Writer, directory, name string, file workingFile, content []byte) error {
	header := &tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644, Size: file.size}
	if directory != "." {
		header.Name = strings.TrimPrefix(name, directory+"/")
	}
	if file.mode == "100755" {
		header.Mode = 0o755
	}
	if int64(len(content)) != file.size {
		return reject("input-changed", name)
	}
	if err := archive.WriteHeader(header); err != nil {
		return reject("output-unavailable", name)
	}
	if _, err := archive.Write(content); err != nil {
		return reject("output-unavailable", name)
	}
	return nil
}
