package localenv

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/appenv"
	"github.com/Quality-Max/9lives-runner/internal/reclaim"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

const (
	recipeFile    = "app-environment.json"
	dbCanary      = "synthetic-db-canary-1"
	shopperCanary = "synthetic-shopper-canary-2"
)

func needsHost(t *testing.T) {
	t.Helper()
	if !reclaim.Supported {
		t.Skip("local environments run on macOS and Linux only")
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + os.DevNull}, args...)...)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v: %s", args[0], err, output)
	}
}

// shop commits a copy of the synthetic application. edits are pairs of old
// and new text in the recipe.
func shop(t *testing.T, edits ...string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "shop"))); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "gitignore"), filepath.Join(dir, ".gitignore")); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < len(edits); index += 2 {
		replace(t, filepath.Join(dir, recipeFile), edits[index], edits[index+1])
	}
	git(t, dir, "init", "-q")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "fixture")
	return dir
}

func replace(t *testing.T, path, old, new string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), old) {
		t.Fatalf("%s does not contain %q (%v)", filepath.Base(path), old, err)
	}
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(raw), old, new)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func openEngine(t *testing.T, state string, d docker) *Engine {
	t.Helper()
	engine, err := Open(Options{State: state, Version: "0.12.1"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(engine.Close)
	engine.docker = d
	engine.lookup = func(name string) (string, bool) {
		value, ok := map[string]string{"SHOP_DB_PASSWORD": dbCanary, "SHOP_SHOPPER_PASSWORD": shopperCanary}[name]
		return value, ok
	}
	engine.plan = func(request smokeRequest) (runner.Plan, error) {
		return runner.Plan{
			Version: runner.PlanVersion, RunID: "run-fixture", CreatedAt: time.Now(),
			Jobs: []runner.Job{{ID: "job-001", Spec: request.spec, Adapter: "playwright"}},
		}, nil
	}
	engine.smoke = func(_ context.Context, request smokeRequest) (runner.RunSummary, error) {
		return passingSmoke(request), nil
	}
	return engine
}

// passingSmoke is what the runner returns for the request's plan when its
// one test passed.
func passingSmoke(request smokeRequest) runner.RunSummary {
	plan, now := request.plan, time.Now()
	job := plan.Jobs[0]
	return runner.RunSummary{
		Version: runner.RunSummaryVersion, RunID: plan.RunID, Outcome: runner.OutcomePassed, Complete: true,
		StartedAt: now, FinishedAt: now, PlannedJobs: 1, Passed: 1,
		Receipts: []runner.Receipt{{
			Version: runner.ReceiptVersion, RunID: plan.RunID, JobID: job.ID, Attempt: 1, AttemptID: job.ID + "-attempt-001",
			Spec: job.Spec, Adapter: job.Adapter, Status: runner.StatusPassed, StartedAt: now, FinishedAt: now,
			Executed: true, Validated: true, ExecutedTests: 1,
		}},
	}
}

// smokeSummary only claims an outcome. No plan or receipt supports it.
func smokeSummary(outcome runner.RunOutcome, executed int) runner.RunSummary {
	return runner.RunSummary{Version: runner.RunSummaryVersion, RunID: "run-fixture", Outcome: outcome, Complete: outcome == runner.OutcomePassed, Receipts: []runner.Receipt{{ExecutedTests: executed}}}
}

func approve(t *testing.T, engine *Engine, dir string) Source {
	t.Helper()
	source := Source{dir, recipeFile}
	review, err := engine.Review(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Approve(context.Background(), source, review.Digest, time.Hour); err != nil {
		t.Fatal(err)
	}
	return source
}

// daemon is an in-memory Docker daemon behind the same argument lists.
type daemon struct {
	mu       sync.Mutex
	objects  []*object
	calls    [][]string
	inputs   map[string]string // container name to its environment file
	sequence int
	web      string // what every published port leads to
	exits    map[string]int
	oom      map[string]bool
	volumes  string // declared by built images
	// intercept, when set, may answer a call itself.
	intercept func(ctx context.Context, args []string) (handled bool, output string, err error)
}

type object struct {
	kind, id, name string
	labels         map[string]string
	running        bool
}

func newDaemon(t *testing.T) *daemon {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ok") }))
	t.Cleanup(server.Close)
	return &daemon{web: strings.TrimPrefix(server.URL, "http://"), inputs: map[string]string{}, exits: map[string]int{}, oom: map[string]bool{}, volumes: `{"/data":{}}`}
}

func (d *daemon) add(kind, name string, labels map[string]string) *object {
	d.sequence++
	o := &object{kind: kind, id: fmt.Sprintf("%064x", d.sequence), name: name, labels: labels}
	if kind == "volume" {
		o.id = name
	}
	if kind == "image" {
		o.id = "sha256:" + o.id
	}
	d.objects = append(d.objects, o)
	return o
}

func (d *daemon) find(reference string) *object {
	for _, o := range d.objects {
		if o.id == reference || o.name == reference {
			return o
		}
	}
	return nil
}

// left lists what still exists, apart from published images.
func (d *daemon) left() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var names []string
	for _, o := range d.objects {
		names = append(names, o.name)
	}
	return names
}

func (d *daemon) count(words ...string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	count := 0
	for _, args := range d.calls {
		if line := strings.Join(args, " "); !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(line, word) }) {
			count++
		}
	}
	return count
}

func flag(args []string, name string) (values []string) {
	for index, arg := range args {
		if arg == name && index+1 < len(args) {
			values = append(values, args[index+1])
		}
	}
	return values
}

func (d *daemon) run(ctx context.Context, c call) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	d.mu.Lock()
	d.calls = append(d.calls, c.args)
	intercept := d.intercept
	d.mu.Unlock()
	if intercept != nil {
		if handled, output, err := intercept(ctx, c.args); handled {
			return output, err
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	last := c.args[len(c.args)-1]
	labels := map[string]string{}
	for _, label := range flag(c.args, "--label") {
		key, value, _ := strings.Cut(label, "=")
		labels[key] = value
	}
	name := append(flag(c.args, "--name"), "")[0]
	refused := exitError{1}
	switch c.args[0] + " " + c.args[1] {
	case "info --format":
		return "linux " + runtime.GOARCH + " 8 17179869184 29.0.0 true true true true", nil
	case "image inspect":
		if strings.Contains(last, "@") {
			_, digest, _ := strings.Cut(last, "@")
			return digest + " linux/" + runtime.GOARCH + ` {"/var/lib/postgresql/data":{}}`, nil
		}
		if o := d.find(last); o != nil {
			return o.id + " linux/" + runtime.GOARCH + " " + d.volumes, nil
		}
		return "", refused
	case "buildx build":
		if _, err := io.ReadAll(c.stdin); err != nil {
			return "", err
		}
		image := d.add("image", flag(c.args, "--tag")[0], labels)
		return "", os.WriteFile(flag(c.args, "--iidfile")[0], []byte(image.id), 0o600)
	case "network create", "volume create":
		return d.add(c.args[0], last, labels).id + "\n", nil
	case "network connect":
		return "", nil
	case "container create":
		if c.stdin != nil {
			raw, err := io.ReadAll(c.stdin)
			if err != nil {
				return "", err
			}
			d.inputs[name] = string(raw)
		}
		return d.add("container", name, labels).id + "\n", nil
	case "container start":
		o := d.find(last)
		_, exited := d.exits[suffix(o.name)]
		o.running = o.labels[roleLabel] != roleStep && !exited
		return "", nil
	case "container wait":
		return "0", nil
	case "container exec", "container logs":
		return "", nil
	case "container port":
		return d.web + "\n", nil
	case "container inspect":
		o := d.find(last)
		return fmt.Sprintf("%t %t %d", o.running, d.oom[suffix(o.name)], d.exits[suffix(o.name)]), nil
	case "container ls", "volume ls", "network ls", "image ls":
		var output strings.Builder
		for _, o := range d.objects {
			matches := o.kind == c.args[0]
			for _, filter := range flag(c.args, "--filter") {
				if label, ok := strings.CutPrefix(filter, "label="); ok {
					key, value, exact := strings.Cut(label, "=")
					found, labelled := o.labels[key]
					matches = matches && labelled && (!exact || found == value)
				} else {
					matches = matches && o.running
				}
			}
			if matches && o.kind == "image" {
				fmt.Fprintf(&output, "%s %s\n", o.name, o.id)
			} else if format := append(flag(c.args, "--format"), "")[0]; matches && format != "" {
				if !strings.HasSuffix(format, `}} {{json (.Label "`+environmentLabel+`")}}`) {
					return "", fmt.Errorf("unexpected format %q", format)
				}
				encoded, _ := json.Marshal(o.labels[environmentLabel])
				fmt.Fprintf(&output, "%s %s\n", o.id, encoded)
			} else if matches {
				fmt.Fprintln(&output, o.id)
			}
		}
		return output.String(), nil
	case "container rm", "volume rm", "network rm", "image rm":
		if d.find(last) == nil {
			return "", refused
		}
		d.objects = slices.DeleteFunc(d.objects, func(o *object) bool { return o.id == last || o.name == last })
		return "", nil
	}
	return "", fmt.Errorf("unexpected docker call %q", c.args)
}

// suffix is a container name without its owner, such as step-seed.
func suffix(name string) string {
	parts := strings.SplitN(name, "-", 5)
	return parts[len(parts)-1]
}

func ownedCount(d *daemon) int {
	count := 0
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, o := range d.objects {
		if o.labels[environmentLabel] != "" {
			count++
		}
	}
	return count
}

// prepared returns an engine with an approved and prepared shop.
func prepared(t *testing.T, edits ...string) (*Engine, *daemon, Source) {
	t.Helper()
	needsHost(t)
	d := newDaemon(t)
	engine := openEngine(t, filepath.Join(t.TempDir(), "state"), d.run)
	source := approve(t, engine, shop(t, edits...))
	if _, err := engine.Prepare(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	return engine, d, source
}

func started(t *testing.T, engine *Engine, source Source) appenv.Environment {
	t.Helper()
	environment, err := engine.Start(context.Background(), source, "")
	if err != nil || environment.State != appenv.StateReady {
		t.Fatalf("state=%s err=%v", environment.State, err)
	}
	return environment
}

func stateBytes(t *testing.T, engine *Engine) string {
	t.Helper()
	var all strings.Builder
	err := filepath.WalkDir(engine.store.path, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		all.Write(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return all.String()
}
