// Package localenv is the local provider of application environments. It
// builds and starts an approved recipe with the Docker daemon of this
// machine, keeps a record of what it created and deletes exactly that.
//
// The contract, its records and every state transition belong to
// internal/appenv; this package only performs provider calls and reports what
// it observed. Test runs borrow an environment and never own it.
//
// Local Docker is not a sandbox for a hostile repository.
package localenv

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/appenv"
	"github.com/Quality-Max/9lives-runner/internal/reclaim"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// Error is a refusal or a failure of this provider. Neither field holds
// process output, an environment value or unchecked repository text.
type Error struct{ Code, Message string }

func (e *Error) Error() string { return "local environment: " + e.Code + ": " + e.Message }

func problem(code, message string) error { return &Error{code, message} }

var local = appenv.Target{Provider: appenv.ProviderLocal}

// Options configure an engine. Progress receives short fixed messages with
// recipe names. Output, when set, receives the redacted tail of a failed
// build, service or step, and the smoke's live output; nothing stores it.
type Options struct {
	State    string // state directory; empty selects DefaultState
	Version  string // engine version, part of every approval
	Progress func(string)
	Output   io.Writer
}

// Engine runs local environments. It is not safe for concurrent use; several
// engines, also in several processes, may share a state directory.
type Engine struct {
	options Options
	store   *store
	scratch *reclaim.Scratch
	docker  docker
	plan    func(smokeRequest) (runner.Plan, error)
	smoke   smokeRunner
	lookup  func(string) (string, bool)
	now     func() time.Time
}

func Open(options Options) (*Engine, error) {
	if options.State == "" {
		var err error
		if options.State, err = DefaultState(); err != nil {
			return nil, err
		}
	}
	if options.Progress == nil {
		options.Progress = func(string) {}
	}
	store, err := openStore(options.State)
	if err != nil {
		return nil, err
	}
	return &Engine{options: options, store: store, plan: planPlaywright, smoke: playwrightSmoke, lookup: os.LookupEnv, now: time.Now}, nil
}

func (e *Engine) Close() {
	if e.scratch != nil {
		e.scratch.Close()
	}
	e.store.close()
}

func (e *Engine) scratchPath(ctx context.Context) (string, error) {
	if e.scratch == nil {
		scratch, err := reclaim.New(ctx, reclaim.Environment)
		if err != nil {
			return "", problem("state-unavailable", "no scratch directory")
		}
		e.scratch = scratch
	}
	return e.scratch.Path, nil
}

func (e *Engine) connect(ctx context.Context) (docker, error) {
	if e.docker == nil {
		scratch, err := e.scratchPath(ctx)
		if err != nil {
			return nil, err
		}
		if e.docker, err = connectDocker(ctx, scratch); err != nil {
			return nil, err
		}
	}
	return e.docker, nil
}

func (e *Engine) progress(format string, args ...any) {
	e.options.Progress(fmt.Sprintf(format, args...))
}

func (e *Engine) time() time.Time { return e.now().UTC().Truncate(time.Second) }

// Source selects a recipe in a Git checkout.
type Source struct {
	Workspace string
	Recipe    string // relative to the checkout's root
}

// captured is one fresh reading of a source.
type captured struct {
	source Source
	top    string
	key    string // of the approval of this checkout and recipe
	recipe appenv.Recipe
	raw    []byte
	inputs appenv.Inputs
}

// capture lists uncommitted inputs instead of refusing them. Whether they
// are acceptable is decided by the approval, which names each of them.
func (e *Engine) capture(ctx context.Context, source Source) (captured, error) {
	c := captured{source: source}
	var err error
	c.recipe, c.inputs, err = appenv.Capture(ctx, appenv.CaptureOptions{
		Workspace: source.Workspace, Recipe: source.Recipe, Engine: e.options.Version,
		Platform: appenv.Platform("linux/" + runtime.GOARCH), AllowUncommitted: true,
	})
	if err != nil {
		return c, err
	}
	if c.top, _, err = runner.GitCheckout(ctx, source.Workspace); err != nil {
		return c, problem("source-unavailable", "Git could not confirm the checkout after input capture")
	}
	if c.top, err = filepath.EvalSymlinks(c.top); err != nil {
		return c, problem("source-unavailable", "the checkout path could not be resolved")
	}
	if err := e.store.outside(c.top); err != nil {
		return c, err
	}
	root, err := os.OpenRoot(c.top)
	if err != nil {
		return c, problem("source-unavailable", "the checkout root could not be opened")
	}
	defer root.Close()
	var raw bytes.Buffer
	digest, _, err := runner.HashWorkspaceFile(root, source.Recipe, appenv.MaxRecipeBytes, func(int64) io.Writer { return &raw })
	if err != nil || digest != c.inputs.Recipe.SHA256 {
		return c, problem("input-changed", "the recipe changed while it was read")
	}
	c.raw = raw.Bytes()
	sum := sha256.Sum256([]byte(c.top + "\x00" + source.Recipe))
	c.key = hex.EncodeToString(sum[:])
	return c, nil
}

// supported refuses what this provider cannot enforce, before anything runs.
func supported(recipe appenv.Recipe) error {
	if len(recipe.Egress.Build) > 0 || len(recipe.Egress.Runtime) > 0 {
		return problem("unsupported-egress", "the local provider denies all external traffic and cannot enforce an allowlist; egress.build and egress.runtime must be empty")
	}
	// Networks, the volume holder, and a forwarder per endpoint and probe.
	resources := 3 + len(recipe.Steps) + len(recipe.Endpoints)
	for _, service := range recipe.Services {
		resources += 2 + len(service.Volumes)
	}
	if resources > maxResources {
		return problem("too-many-resources", "the recipe needs more resources than one record can hold")
	}
	return nil
}

const maxResources = 256

// Review is what a person reads before approving.
type Review struct {
	Recipe appenv.Recipe
	Inputs appenv.Inputs
	Digest string
}

// Review captures the inputs an approval would cover. It approves nothing.
func (e *Engine) Review(ctx context.Context, source Source) (Review, error) {
	c, err := e.capture(ctx, source)
	if err != nil {
		return Review{}, err
	}
	return Review{c.recipe, c.inputs, c.inputs.Digest()}, supported(c.recipe)
}

// Approve records the caller's decision about the inputs with this digest.
// The digest must be the one of a fresh capture, so an approval never covers
// something that changed after its review.
func (e *Engine) Approve(ctx context.Context, source Source, digest string, validFor time.Duration) (appenv.Approval, error) {
	c, err := e.capture(ctx, source)
	if err != nil {
		return appenv.Approval{}, err
	}
	if err := supported(c.recipe); err != nil {
		return appenv.Approval{}, err
	}
	if digest != c.inputs.Digest() {
		return appenv.Approval{}, problem("inputs-differ", "the reviewed digest is not the one of the current inputs; review them again")
	}
	approval, err := appenv.Approve(c.inputs, local, e.now(), validFor)
	if err != nil {
		return appenv.Approval{}, err
	}
	return approval, e.store.saveApproval(c.key, approval)
}

// authorized captures the source again and requires a current approval.
func (e *Engine) authorized(ctx context.Context, source Source) (captured, appenv.Approval, error) {
	c, err := e.capture(ctx, source)
	if err != nil {
		return c, appenv.Approval{}, err
	}
	approval, err := e.store.approval(c.key)
	if err != nil {
		return c, approval, err
	}
	if err := approval.Authorize(c.inputs, local, e.now()); err != nil {
		return c, approval, err
	}
	return c, approval, supported(c.recipe)
}

// capable compares the recipe's limits with the daemon.
func (d docker) capable(ctx context.Context, c captured) error {
	host, err := d.inspectHost(ctx)
	if err != nil {
		return err
	}
	if host.platform != string(c.inputs.Platform) {
		return problem("docker-unsupported", "the daemon's platform is not the approved one")
	}
	cpus, memory := 0, 0
	for _, service := range c.recipe.Services {
		cpus += service.Resources.CPUMillis
		memory += service.Resources.MemoryMiB + service.Resources.DiskMiB
	}
	if cpus > host.cpuMillis || memory > host.memoryMiB {
		return problem("insufficient-capacity", "the daemon has less CPU or memory than the recipe's services require; storage counts as memory")
	}
	return nil
}

// Preparation is a stored preparation with the ID that owns its images.
type Preparation struct {
	ID string
	appenv.Preparation
}

const preparationFile = "preparation.json"

// Prepare makes the approved images available. It starts nothing. An intact
// earlier preparation of the same approval is returned as it is.
func (e *Engine) Prepare(ctx context.Context, source Source) (Preparation, error) {
	c, approval, err := e.authorized(ctx, source)
	if err != nil {
		return Preparation{}, err
	}
	docker, err := e.connect(ctx)
	if err != nil {
		return Preparation{}, err
	}
	if err := docker.capable(ctx, c); err != nil {
		return Preparation{}, err
	}
	if earlier, err := e.prepared(ctx, docker, c.recipe, approval); err == nil {
		return earlier, nil
	}
	id, err := newID()
	if err != nil {
		return Preparation{}, err
	}
	// The entry exists before the first build, so an interrupted build
	// leaves a name to look for.
	entry, err := e.store.create(preparationsDir, id)
	if err != nil {
		return Preparation{}, err
	}
	defer entry.close()
	lease, err := entry.lease(ctx)
	if err != nil {
		return Preparation{}, err
	}
	defer lease.Close()
	bounded, cancel := context.WithTimeout(ctx, time.Duration(c.recipe.Limits.BuildSeconds)*time.Second)
	defer cancel()
	artifacts, uncertain, err := e.build(bounded, docker, c, id)
	if err == nil {
		// Fetched here, so that a start needs no network.
		_, err = docker.published(bounded, helperImage, string(c.inputs.Platform))
	}
	if err == nil {
		var made appenv.Preparation
		if made, err = appenv.Prepared(approval, c.inputs, local, artifacts, e.now()); err == nil {
			if err = writeRecord(entry.root, preparationFile, made); err == nil {
				return Preparation{id, made}, nil
			}
		}
	}
	if bounded.Err() != nil {
		err = problem("build-stopped", "the build was canceled or exceeded buildSeconds")
	}
	if docker.removeImages(ctx, id) && !uncertain {
		return Preparation{}, errors.Join(err, entry.remove())
	}
	if !uncertain {
		// Without this note, recovery only waits longer than it needs to.
		_ = writeRecord(entry.root, recoveryFile, recovery{Since: e.time(), Settled: true})
	}
	return Preparation{}, errors.Join(err, problem("cleanup-unknown", "a stopped build may still leave an image; run 9l env reconcile"))
}

// build returns one artifact per service. uncertain means that a build was
// cut off and the daemon may still finish it.
func (e *Engine) build(ctx context.Context, docker docker, c captured, id string) (artifacts []appenv.Artifact, uncertain bool, err error) {
	for _, service := range c.recipe.Services {
		var found image
		if service.Build == nil {
			e.progress("image of %s", service.Name)
			found, err = docker.published(ctx, service.Image, string(c.inputs.Platform))
			_, found.id, _ = strings.Cut(service.Image, "@")
		} else {
			e.progress("build %s", service.Name)
			found, err = e.buildImage(ctx, docker, c, service, id)
			uncertain = uncertain || ctx.Err() != nil
		}
		if err != nil {
			return nil, uncertain, err
		}
		if found.platform != string(c.inputs.Platform) {
			return nil, uncertain, problem("artifact-mismatch", "the image of "+service.Name+" is for another platform")
		}
		// Docker would create an unlabelled, unbounded volume for it.
		for _, declared := range found.volumes {
			if !slices.ContainsFunc(service.Volumes, func(v appenv.Volume) bool { return v.Path == declared }) {
				return nil, uncertain, problem("undeclared-volume", "the image of "+service.Name+" declares a volume the recipe does not list for that service")
			}
		}
		artifacts = append(artifacts, appenv.Artifact{Service: service.Name, Digest: found.id})
	}
	return artifacts, uncertain, nil
}

// published pulls a pinned image unless it is present. Registry credentials
// are not used. The image is shared with the user and never deleted.
func (d docker) published(ctx context.Context, reference, platform string) (image, error) {
	if found, err := d.inspectImage(ctx, reference); err == nil && found.platform == platform {
		return found, nil
	}
	if _, err := d(ctx, call{args: []string{"pull", "--quiet", "--platform", platform, reference}}); err != nil {
		return image{}, problem("image-unavailable", "a pinned image is neither present nor publicly available")
	}
	found, err := d.inspectImage(ctx, reference)
	if err != nil {
		return image{}, problem("image-unavailable", "a pulled image cannot be inspected")
	}
	return found, nil
}

func (e *Engine) buildImage(ctx context.Context, docker docker, c captured, service appenv.Service, id string) (image, error) {
	scratch, err := e.scratchPath(ctx)
	if err != nil {
		return image{}, err
	}
	unavailable := problem("state-unavailable", "no scratch space for the build context")
	archivePath, digestPath := filepath.Join(scratch, "context.tar"), filepath.Join(scratch, "image.id")
	archive, err := os.OpenFile(archivePath, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o600)
	if err != nil {
		return image{}, unavailable
	}
	defer os.Remove(archivePath)
	defer archive.Close()
	// The complete archive is checked before the builder sees any of it.
	if err := appenv.WriteContext(ctx, c.top, c.inputs, service.Name, archive); err != nil {
		return image{}, err
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return image{}, unavailable
	}
	_ = os.Remove(digestPath)
	dockerfile := service.Build.Dockerfile
	if service.Build.Context != "." {
		dockerfile = strings.TrimPrefix(dockerfile, service.Build.Context+"/")
	}
	args := []string{
		"buildx", "build", "--builder", "default", "--load", "--network", "none", "--provenance=false", "--sbom=false", "--progress", "plain",
		"--platform", string(c.inputs.Platform), "--file", dockerfile, "--iidfile", digestPath,
		"--label", preparationLabel + "=" + id, "--tag", "9l-env-" + id + ":" + service.Name,
		// Cache mounts of other projects stay out of reach.
		"--build-arg", "BUILDKIT_CACHE_MOUNT_NS=" + id,
	}
	if service.Build.Target != "" {
		args = append(args, "--target", service.Build.Target)
	}
	for _, arg := range service.Build.Args {
		args = append(args, "--build-arg", arg.Name+"="+arg.Value)
	}
	output := &tail{limit: c.recipe.Limits.DiagnosticBytes}
	if _, err := docker(ctx, call{args: append(args, "-"), stdin: archive, output: output}); err != nil {
		e.show("build "+service.Name, output, nil)
		return image{}, problem("build-failed", "the build of "+service.Name+" did not succeed; --show-output prints its last lines")
	}
	raw, err := os.ReadFile(digestPath)
	if err != nil {
		return image{}, problem("build-failed", "the builder reported no image for "+service.Name)
	}
	found, err := docker.inspectImage(ctx, strings.TrimSpace(string(raw)))
	if err != nil || found.id != strings.TrimSpace(string(raw)) {
		return image{}, problem("build-failed", "the built image of "+service.Name+" is not in the daemon")
	}
	return found, nil
}

// show prints diagnostics only when the operator asked for them.
func (e *Engine) show(what string, output *tail, secrets []string) {
	if e.options.Output == nil {
		return
	}
	text := strings.TrimRight(output.redacted(secrets), "\n")
	fmt.Fprintf(e.options.Output, "--- %s (last output, redacted)\n%s\n---\n", what, text)
}

// ownedImages lists the images with this preparation's label.
func (d docker) ownedImages(ctx context.Context, id string) ([]string, error) {
	output, err := d.quick(ctx, "image", "ls", "--all", "--no-trunc", "--filter", "label="+preparationLabel+"="+id, "--format", "{{.Repository}}:{{.Tag}} {{.ID}}")
	if err != nil {
		return nil, err
	}
	var references []string
	for _, line := range lines(output) {
		reference, digest, _ := strings.Cut(line, " ")
		if strings.Contains(reference, "<none>") {
			reference = digest
		}
		references = append(references, reference)
	}
	return references, nil
}

// removeImages reports whether the daemon confirmed that none is left. It
// never forces: Docker keeps an image that a container uses.
func (d docker) removeImages(ctx context.Context, id string) bool {
	references, err := d.ownedImages(ctx, id)
	if err != nil {
		return false
	}
	for _, reference := range references {
		_, _ = d.quick(ctx, "image", "rm", reference)
	}
	references, err = d.ownedImages(ctx, id)
	return err == nil && len(references) == 0
}

// Preparations lists the complete preparations.
func (e *Engine) Preparations() ([]Preparation, error) {
	ids, err := e.store.list(preparationsDir)
	if err != nil {
		return nil, err
	}
	var found []Preparation
	for _, id := range ids {
		if preparation, err := e.preparation(id); err == nil {
			found = append(found, Preparation{id, preparation})
		} // otherwise unfinished; Reconcile looks at it
	}
	return found, nil
}

func (e *Engine) preparation(id string) (appenv.Preparation, error) {
	entry, err := e.store.open(preparationsDir, id)
	if err != nil {
		return appenv.Preparation{}, err
	}
	defer entry.close()
	return entry.preparation()
}

func (entry *entry) preparation() (appenv.Preparation, error) {
	raw, err := readRecord(entry.root, preparationFile)
	if err != nil {
		return appenv.Preparation{}, err
	}
	return appenv.ParsePreparation(raw)
}

// prepared finds a preparation of this approval whose images are all there.
func (e *Engine) prepared(ctx context.Context, docker docker, recipe appenv.Recipe, approval appenv.Approval) (Preparation, error) {
	all, err := e.Preparations()
	if err != nil {
		return Preparation{}, err
	}
	for _, preparation := range all {
		if preparation.ApprovalSHA256 != approval.Digest() {
			continue
		}
		intact := true
		for _, reference := range references(recipe, preparation.Preparation) {
			found, err := docker.inspectImage(ctx, reference)
			built := !strings.Contains(reference, "@")
			intact = intact && err == nil && (!built || found.id == reference)
		}
		if intact {
			return preparation, nil
		}
	}
	return Preparation{}, problem("not-prepared", "run 9l env prepare for the current approval first")
}

// references maps each service to the immutable reference its containers run.
func references(recipe appenv.Recipe, preparation appenv.Preparation) map[string]string {
	references := map[string]string{}
	for _, artifact := range preparation.Artifacts {
		references[artifact.Service] = artifact.Digest
	}
	for _, service := range recipe.Services {
		if service.Image != "" {
			references[service.Name] = service.Image
		}
	}
	return references
}

// Discard deletes the images one preparation built and forgets it.
func (e *Engine) Discard(ctx context.Context, id string) error {
	entry, err := e.store.open(preparationsDir, id)
	if err != nil {
		return err
	}
	defer entry.close()
	lease, err := entry.leaseNow()
	if err != nil {
		return err
	}
	defer lease.Close()
	return e.forget(ctx, entry, true)
}

// recoveryFile exists once somebody tried to clean up a build that has no
// preparation record.
const recoveryFile = "recovery.json"

// recovery says how long to look for an image the daemon may still finish.
type recovery struct {
	Since time.Time `json:"since"`
	// Settled means that every build ended with a known result, and only the
	// deletion of an image was not confirmed.
	Settled bool `json:"settled,omitempty"`
}

// forget deletes a preparation's images and then its entry, whose lease the
// caller holds. After an interrupted build an empty listing proves nothing:
// the daemon may publish the image later. The entry then stays, and the
// cleanup unknown, for keepStopped from the first call.
func (e *Engine) forget(ctx context.Context, entry *entry, discard bool) error {
	// Decide under the lease. Only an absent record means unfinished.
	// Reconciliation must leave a completed preparation for its owner.
	_, status := entry.preparation()
	switch {
	case status == nil && !discard:
		return nil
	case status != nil && !errors.Is(status, os.ErrNotExist):
		return problem("cleanup-unknown", "cannot verify the preparation record; restore access or repair the record and retry")
	}
	docker, err := e.connect(ctx)
	if err != nil {
		return err
	}
	var until time.Time
	if status != nil {
		found := recovery{}
		raw, err := readRecord(entry.root, recoveryFile)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err != nil || json.Unmarshal(raw, &found) != nil || found.Since.IsZero() {
			found = recovery{Since: e.time()}
			if err := writeRecord(entry.root, recoveryFile, found); err != nil {
				return err
			}
		}
		if !found.Settled {
			until = found.Since.Add(keepStopped)
		}
	}
	if !docker.removeImages(ctx, entry.id) {
		return problem("cleanup-unknown", "an image of this preparation is in use or its deletion is not confirmed")
	}
	if !until.IsZero() && !e.now().After(until) {
		return problem("cleanup-unknown", "the interrupted build may still leave an image; run 9l env reconcile again, also after "+until.UTC().Format(time.RFC3339))
	}
	return entry.remove()
}
