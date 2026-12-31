package appenv

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha1" // Git object names, never an identity of our own
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// InputsVersion is the version of the captured identities.
const InputsVersion = 1

const (
	contextDomain = "9l.app-environment-context/1"
	inputsDomain  = "9l.app-environment-inputs/1"

	maxContextFiles  = 20000
	maxContextBytes  = 512 << 20
	maxFileBytes     = 64 << 20
	maxDockerfile    = 1 << 20
	maxInputFiles    = 1024
	maxUncommitted   = 256
	maxGitListBytes  = 32 << 20
	captureTimeLimit = 2 * time.Minute
)

// FileKind says why a file outside or inside a build context is listed.
type FileKind string

const (
	FileDockerfile FileKind = "dockerfile"
	FileLockfile   FileKind = "lockfile"
	FileFixture    FileKind = "fixture"
	FileSmoke      FileKind = "smoke"
	FileSmokeInput FileKind = "smoke-input"
)

// ImageRole separates an image a service runs from one a build reads.
type ImageRole string

const (
	ImageService ImageRole = "service"
	ImageBase    ImageRole = "base"
)

// ChangeKind is how a working file differs from the recorded commit.
type ChangeKind string

const (
	ChangeModified ChangeKind = "modified"
	ChangeAdded    ChangeKind = "added"
	ChangeDeleted  ChangeKind = "deleted"
)

// Inputs is everything that can change what a recipe prepares. Digest binds
// all of it, so two captures are equal only when every identity is.
type Inputs struct {
	Version     int               `json:"version"`
	Engine      string            `json:"engine"`
	Platform    Platform          `json:"platform"`
	Commit      string            `json:"commit"`
	Recipe      RecipeIdentity    `json:"recipe"`
	Contexts    []ContextIdentity `json:"contexts"`
	Files       []FileIdentity    `json:"files"`
	Images      []ImageIdentity   `json:"images"`
	Uncommitted []Uncommitted     `json:"uncommitted"`
}

type RecipeIdentity struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// ContextIdentity digests the path, mode, size and content of every file a
// provider may send to the builder of one service.
type ContextIdentity struct {
	Service string `json:"service"`
	Path    string `json:"path"`
	Files   int    `json:"files"`
	Bytes   int64  `json:"bytes"`
	SHA256  string `json:"sha256"`
}

type FileIdentity struct {
	Path   string   `json:"path"`
	Kind   FileKind `json:"kind"`
	SHA256 string   `json:"sha256"`
}

type ImageIdentity struct {
	Service   string    `json:"service"`
	Role      ImageRole `json:"role"`
	Reference string    `json:"reference"`
}

// Uncommitted identifies one relevant file that is not the one in Commit.
// SHA256 is absent for a deleted file.
type Uncommitted struct {
	Path   string     `json:"path"`
	Change ChangeKind `json:"change"`
	SHA256 string     `json:"sha256,omitempty"`
}

// Digest is the identity an approval covers.
func (i Inputs) Digest() string { return digest(inputsDomain, i) }

// CaptureOptions selects a recipe in a Git checkout.
type CaptureOptions struct {
	Workspace string // any directory of the checkout
	Recipe    string // path of the recipe relative to the checkout's root
	Engine    string // version of the engine that will prepare it
	Platform  Platform
	// AllowUncommitted lists relevant files that differ from the commit in
	// the identity instead of refusing them.
	AllowUncommitted bool
}

var (
	engineVersion = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]{0,63}$`)
	commitID      = regexp.MustCompile(`^(?:[a-f0-9]{40}|[a-f0-9]{64})$`)
)

// Capture reads a recipe and the identity of all its inputs from a checkout.
// It runs only two read-only Git listings and executes nothing from the
// repository: no hook, filter, build or package script.
func Capture(ctx context.Context, opts CaptureOptions) (Recipe, Inputs, error) {
	fail := func(err error) (Recipe, Inputs, error) { return Recipe{}, Inputs{}, err }
	if !engineVersion.MatchString(opts.Engine) {
		return fail(reject("invalid-engine", ""))
	}
	if err := repoPath(opts.Recipe, "recipe"); err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(ctx, captureTimeLimit)
	defer cancel()
	top, commit, err := runner.GitCheckout(ctx, opts.Workspace)
	if err != nil {
		return fail(reject("source-unavailable", ""))
	}
	if top, err = filepath.EvalSymlinks(top); err != nil {
		return fail(reject("source-unavailable", ""))
	}
	root, err := os.OpenRoot(top)
	if err != nil {
		return fail(reject("source-unavailable", ""))
	}
	defer root.Close()

	var raw bytes.Buffer
	recipeSHA, _, err := runner.HashWorkspaceFile(root, opts.Recipe, MaxRecipeBytes, func(int64) io.Writer { return &raw })
	if err != nil {
		return fail(reject("input-unavailable", opts.Recipe))
	}
	recipe, err := ParseRecipe(raw.Bytes())
	if err != nil {
		return fail(err)
	}
	if !slices.Contains(recipe.Platforms, opts.Platform) {
		return fail(reject("invalid-platform", "platform"))
	}
	c := &capture{ctx: ctx, root: root, top: top, read: map[string]workingFile{}, changes: map[string]Uncommitted{}}
	if err := c.list(commit); err != nil {
		return fail(err)
	}
	inputs := Inputs{
		Version: InputsVersion, Engine: opts.Engine, Platform: opts.Platform, Commit: commit,
		Recipe: RecipeIdentity{opts.Recipe, recipeSHA}, Contexts: []ContextIdentity{}, Files: []FileIdentity{}, Images: []ImageIdentity{}, Uncommitted: []Uncommitted{},
	}
	if err := c.inputs(recipe, &inputs); err != nil {
		return fail(err)
	}
	// The recipe's own bytes are always identified above; list it here too
	// when the commit does not contain them.
	if file, err := c.file(opts.Recipe, nil); err != nil {
		return fail(err)
	} else if file.sha256 != recipeSHA {
		return fail(reject("input-changed", opts.Recipe))
	}
	for _, change := range c.changes {
		inputs.Uncommitted = append(inputs.Uncommitted, change)
	}
	slices.SortFunc(inputs.Uncommitted, func(a, b Uncommitted) int { return strings.Compare(a.Path, b.Path) })
	if len(inputs.Uncommitted) > 0 && !opts.AllowUncommitted {
		return fail(reject("uncommitted-input", inputs.Uncommitted[0].Path))
	}
	if err := inputs.validate(); err != nil {
		return fail(err)
	}
	return recipe, inputs, nil
}

type treeEntry struct{ mode, object string }

type workingFile struct {
	mode, sha256 string
	size         int64
}

type capture struct {
	ctx     context.Context
	root    *os.Root
	top     string
	tree    map[string]treeEntry // files of the commit
	listed  []string             // tree, index and untracked files, sorted
	read    map[string]workingFile
	bytes   int64
	changes map[string]Uncommitted
}

// list reads the commit's tree and the names in the index and working tree.
// Files a committed .gitignore excludes are not inputs: a provider sends the
// listed files to the builder, never the directory.
func (c *capture) list(commit string) error {
	tree, err := c.git("ls-tree", "-r", "-z", "--full-tree", commit)
	if err != nil {
		return err
	}
	c.tree = map[string]treeEntry{}
	for _, record := range tree {
		meta, name, ok := strings.Cut(record, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 {
			return reject("source-unavailable", "")
		}
		c.tree[name] = treeEntry{fields[0], fields[2]}
	}
	// Only .gitignore files are honored: a machine-local exclude file could
	// hide an input from the operator who reviews it.
	working, err := c.git("ls-files", "-z", "--cached", "--others", "--exclude-per-directory=.gitignore")
	if err != nil {
		return err
	}
	for name := range c.tree {
		c.listed = append(c.listed, name)
	}
	c.listed = append(c.listed, working...)
	slices.Sort(c.listed)
	c.listed = slices.Compact(c.listed)
	return nil
}

func (c *capture) git(args ...string) ([]string, error) {
	command := exec.Command("git", append([]string{"--no-replace-objects", "-c", "core.fsmonitor=false", "-C", c.top}, args...)...)
	command.Env = []string{}
	if path, ok := os.LookupEnv("PATH"); ok {
		command.Env = append(command.Env, "PATH="+path)
	}
	out := &boundedOutput{limit: maxGitListBytes}
	command.Stdout, command.Stderr = out, io.Discard
	if runner.RunOwnedCommand(c.ctx, command) != nil || c.ctx.Err() != nil {
		return nil, reject("source-unavailable", "")
	}
	text := strings.TrimSuffix(out.String(), "\x00")
	if text == "" {
		return nil, nil
	}
	return strings.Split(text, "\x00"), nil
}

type boundedOutput struct {
	bytes.Buffer
	limit int
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.limit {
		return 0, errors.New("output limit")
	}
	return b.Buffer.Write(p)
}

func (c *capture) inputs(recipe Recipe, inputs *Inputs) error {
	add := func(path string, kind FileKind, observe io.Writer) error {
		file, err := c.file(path, observe)
		if err != nil {
			return err
		}
		if file.sha256 == "" {
			return reject("input-unavailable", path)
		}
		identity := FileIdentity{path, kind, file.sha256}
		if !slices.Contains(inputs.Files, identity) {
			inputs.Files = append(inputs.Files, identity)
		}
		return nil
	}
	for _, service := range recipe.Services {
		if service.Build == nil {
			inputs.Images = append(inputs.Images, ImageIdentity{service.Name, ImageService, service.Image})
			continue
		}
		var dockerfile bytes.Buffer
		if err := add(service.Build.Dockerfile, FileDockerfile, &dockerfile); err != nil {
			return err
		}
		if dockerfile.Len() > maxDockerfile {
			return reject("too-large", service.Build.Dockerfile)
		}
		images, err := dockerImages(dockerfile.Bytes(), service.Build.Target, service.Build.Dockerfile)
		if err != nil {
			return err
		}
		for _, image := range images {
			inputs.Images = append(inputs.Images, ImageIdentity{service.Name, ImageBase, image})
		}
		for _, lockfile := range service.Build.Lockfiles {
			if err := add(lockfile, FileLockfile, nil); err != nil {
				return err
			}
		}
		identity, err := c.context(service.Name, service.Build.Context, nil)
		if err != nil {
			return err
		}
		inputs.Contexts = append(inputs.Contexts, identity)
	}
	for _, fixture := range recipe.Fixtures {
		for _, file := range fixture.Files {
			if err := add(file, FileFixture, nil); err != nil {
				return err
			}
		}
	}
	for _, source := range []string{recipe.Smoke.Spec, recipe.Smoke.Config} {
		if err := add(source, FileSmoke, nil); err != nil {
			return err
		}
		imports, err := runner.CaptureSourceInputs(c.ctx, c.top, filepath.Join(c.top, filepath.FromSlash(source)))
		if err != nil {
			return reject("input-unavailable", source)
		}
		for _, dependency := range imports {
			if err := repoPath(dependency.Path, "smoke"); err != nil {
				return err
			}
			if err := add(dependency.Path, FileSmokeInput, nil); err != nil {
				return err
			}
		}
	}
	slices.SortFunc(inputs.Files, func(a, b FileIdentity) int {
		return strings.Compare(a.Path+"\x00"+string(a.Kind), b.Path+"\x00"+string(b.Kind))
	})
	return nil
}

// context digests every listed file below a build context. The digest covers
// "mode size sha256 path" lines in byte order of the path. archive, when set,
// receives the same bytes that were hashed.
func (c *capture) context(service, directory string, archive *tar.Writer) (ContextIdentity, error) {
	identity := ContextIdentity{Service: service, Path: directory}
	sum := sha256.New()
	fmt.Fprintln(sum, contextDomain)
	for _, name := range c.listed {
		if !within(directory, name) {
			continue
		}
		// Also refuses an embedded repository, which Git lists as "dir/".
		if !cleanRepoPath(name) {
			return identity, reject("invalid-path", directory)
		}
		if sensitivePath(name) {
			return identity, reject("sensitive-path", name)
		}
		var content bytes.Buffer
		var observe io.Writer
		if archive != nil {
			observe = &content
		}
		file, err := c.file(name, observe)
		if err != nil {
			return identity, err
		}
		if file.sha256 == "" {
			continue // deleted; recorded as uncommitted
		}
		if identity.Files++; identity.Files > maxContextFiles {
			return identity, reject("too-large", directory)
		}
		identity.Bytes += file.size
		fmt.Fprintf(sum, "%s %d %s %s\n", file.mode, file.size, file.sha256, name)
		if archive != nil {
			if err := archiveFile(archive, directory, name, file, content.Bytes()); err != nil {
				return identity, err
			}
		}
	}
	if identity.Files == 0 {
		return identity, reject("input-unavailable", directory)
	}
	identity.SHA256 = hex.EncodeToString(sum.Sum(nil))
	return identity, nil
}

// file reads one working file and compares it with the commit's object by
// content. Git's own status is not used: index flags such as assume-unchanged
// can hide a change, and content filters would run repository configuration.
func (c *capture) file(name string, observe io.Writer) (workingFile, error) {
	if known, ok := c.read[name]; ok && observe == nil {
		return known, nil
	}
	if c.ctx.Err() != nil {
		return workingFile{}, reject("source-unavailable", "")
	}
	entry, committed := c.tree[name]
	if committed && entry.mode != "100644" && entry.mode != "100755" {
		return workingFile{}, reject("link-or-submodule", name)
	}
	native := filepath.FromSlash(name)
	info, err := c.root.Lstat(native)
	if errors.Is(err, os.ErrNotExist) {
		if committed {
			c.changes[name] = Uncommitted{Path: name, Change: ChangeDeleted}
		}
		c.read[name] = workingFile{}
		return workingFile{}, nil
	}
	if err != nil {
		return workingFile{}, reject("input-unavailable", name)
	}
	if !info.Mode().IsRegular() {
		return workingFile{}, reject("link-or-submodule", name)
	}
	if info.Size() > maxFileBytes || c.bytes+info.Size() > maxContextBytes {
		return workingFile{}, reject("too-large", name)
	}
	var object hash.Hash
	sum, size, err := runner.HashWorkspaceFile(c.root, name, maxFileBytes, func(size int64) io.Writer {
		object = sha1.New()
		if len(entry.object) == sha256.Size*2 {
			object = sha256.New()
		}
		fmt.Fprintf(object, "blob %d\x00", size)
		if observe != nil {
			return io.MultiWriter(object, observe)
		}
		return object
	})
	if err != nil {
		return workingFile{}, reject("input-unavailable", name)
	}
	mode := "100644"
	if runtime.GOOS == "windows" {
		if committed {
			mode = entry.mode // Windows has no executable bit to compare
		}
	} else if info.Mode().Perm()&0o100 != 0 {
		mode = "100755"
	}
	file := workingFile{mode, sum, size}
	if known, ok := c.read[name]; ok && known != file {
		return workingFile{}, reject("input-changed", name)
	} else if !ok {
		c.bytes += size
	}
	c.read[name] = file
	switch {
	case !committed:
		c.changes[name] = Uncommitted{name, ChangeAdded, sum}
	case hex.EncodeToString(object.Sum(nil)) != entry.object || mode != entry.mode:
		c.changes[name] = Uncommitted{name, ChangeModified, sum}
	}
	return file, nil
}

// validate checks identities read back from a record. Lists are sorted or
// follow the recipe, and hold no duplicates.
func (i Inputs) validate() error {
	if i.Version != InputsVersion {
		return reject("unsupported-version", "inputs.version")
	}
	if !engineVersion.MatchString(i.Engine) || !slices.Contains(platforms, i.Platform) || !commitID.MatchString(i.Commit) ||
		!cleanRepoPath(i.Recipe.Path) || !sha256Hex.MatchString(i.Recipe.SHA256) {
		return reject("invalid-inputs", "inputs")
	}
	if len(i.Contexts) > maxServices || len(i.Files) > maxInputFiles || len(i.Images) > maxInputFiles || len(i.Uncommitted) > maxUncommitted {
		return reject("invalid-count", "inputs")
	}
	services := map[string]bool{}
	for index, context := range i.Contexts {
		if !namePattern.MatchString(context.Service) || services[context.Service] || (context.Path != "." && !cleanRepoPath(context.Path)) ||
			context.Files < 1 || context.Files > maxContextFiles || context.Bytes < 0 || context.Bytes > maxContextBytes || !sha256Hex.MatchString(context.SHA256) {
			return reject("invalid-inputs", indexed("inputs.contexts", index))
		}
		services[context.Service] = true
	}
	for index, file := range i.Files {
		if !cleanRepoPath(file.Path) || !slices.Contains([]FileKind{FileDockerfile, FileLockfile, FileFixture, FileSmoke, FileSmokeInput}, file.Kind) ||
			!sha256Hex.MatchString(file.SHA256) || slices.Contains(i.Files[:index], file) {
			return reject("invalid-inputs", indexed("inputs.files", index))
		}
	}
	for index, image := range i.Images {
		if !namePattern.MatchString(image.Service) || !pinnedImage.MatchString(image.Reference) || slices.Contains(i.Images[:index], image) ||
			(image.Role != ImageService && image.Role != ImageBase) || (image.Role == ImageBase) != i.builds(image.Service) {
			return reject("invalid-inputs", indexed("inputs.images", index))
		}
		if image.Role == ImageService {
			if services[image.Service] {
				return reject("invalid-inputs", indexed("inputs.images", index))
			}
			services[image.Service] = true
		}
	}
	if len(services) == 0 {
		return reject("invalid-inputs", "inputs")
	}
	for index, change := range i.Uncommitted {
		known := change.Change == ChangeDeleted && change.SHA256 == "" ||
			(change.Change == ChangeModified || change.Change == ChangeAdded) && sha256Hex.MatchString(change.SHA256)
		if !known || !cleanRepoPath(change.Path) || (index > 0 && i.Uncommitted[index-1].Path >= change.Path) {
			return reject("invalid-inputs", indexed("inputs.uncommitted", index))
		}
	}
	return nil
}

func (i Inputs) builds(service string) bool {
	return slices.ContainsFunc(i.Contexts, func(c ContextIdentity) bool { return c.Service == service })
}
