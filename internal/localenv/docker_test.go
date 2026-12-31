package localenv

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/appenv"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// These tests start real containers from public images on the local daemon.
// They run only on request and delete everything they create except the
// pulled images.
const dockerTests = "NINELIVES_DOCKER_TESTS"

func realEngine(t *testing.T, state string) *Engine {
	t.Helper()
	if os.Getenv(dockerTests) != "1" {
		t.Skipf("set %s=1 to use the local Docker daemon", dockerTests)
	}
	engine := openEngine(t, state, nil)
	engine.smoke = signIn
	return engine
}

func realShop(t *testing.T, edits ...string) (*Engine, Source) {
	t.Helper()
	engine := realEngine(t, filepath.Join(t.TempDir(), "state"))
	source := approve(t, engine, shop(t, edits...))
	return engine, source
}

func prepareReal(t *testing.T, engine *Engine, source Source) Preparation {
	t.Helper()
	preparation, err := engine.Prepare(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := engine.Discard(context.Background(), preparation.ID); err != nil {
			t.Error(err)
		}
	})
	return preparation
}

// signIn is the smoke without a browser; cmd/9l runs the Playwright one.
func signIn(ctx context.Context, request smokeRequest) (runner.RunSummary, error) {
	form := url.Values{"name": {"robin"}, "password": {request.values["SHOPPER_PASSWORD"]}}
	post, err := http.NewRequestWithContext(ctx, http.MethodPost, request.values["BASE_URL"]+"/sign-in", strings.NewReader(form.Encode()))
	if err != nil {
		return runner.RunSummary{}, err
	}
	response, err := http.DefaultClient.Do(post)
	if err != nil {
		return runner.RunSummary{}, err
	}
	defer response.Body.Close()
	if body, _ := io.ReadAll(response.Body); !strings.Contains(string(body), "Welcome, robin") {
		return smokeSummary(runner.OutcomeFailed, 1), nil
	}
	return passingSmoke(request), nil
}

func nothingLeft(t *testing.T, engine *Engine, environment appenv.Environment) {
	t.Helper()
	if left, err := engine.docker.owned(context.Background(), environment.ID, environment.Generation); err != nil || len(left) != 0 {
		t.Errorf("left %v (%v)", left, err)
	}
}

// inside runs a command in a service's container and returns its output.
func inside(t *testing.T, engine *Engine, environment appenv.Environment, service string, command ...string) string {
	t.Helper()
	var output tail
	output.limit = 4096
	args := append([]string{"container", "exec", environment.Owner() + "-service-" + service}, command...)
	_, _ = engine.docker(context.Background(), call{args: args, output: &output})
	return string(output.data)
}

func TestDockerLifecycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	engine, source := realShop(t)
	prepareReal(t, engine, source)
	first, second := started(t, engine, source), started(t, engine, source)
	for _, environment := range []appenv.Environment{first, second} {
		t.Cleanup(func() { _, _ = engine.Stop(ctx, environment.ID) })
	}
	response, err := http.Get(first.Endpoints[0].Origin + "/origin")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if string(body) != first.Endpoints[0].Origin {
		t.Errorf("the application was told origin %s", body)
	}
	for name, check := range map[string]struct {
		command []string
		want    string
	}{
		"internet":    {[]string{"wget", "-T", "3", "-O", "-", "http://1.1.1.1"}, "unreachable"},
		"public DNS":  {[]string{"nslookup", "example.com"}, "can't find"},
		"host":        {[]string{"nc", "-w", "3", "-z", "host.docker.internal", "22"}, "bad address"},
		"socket":      {[]string{"ls", "/var/run/docker.sock"}, "No such file"},
		"file system": {[]string{"touch", "/srv/app/x"}, "Read-only"},
		"disk":        {[]string{"dd", "if=/dev/zero", "of=/data/x", "bs=1M", "count=64"}, "No space left"},
	} {
		if got := inside(t, engine, first, "app", check.command...); !strings.Contains(got, check.want) {
			t.Errorf("%s: %q", name, got)
		}
	}
	// The other environment has its own network and state.
	if got := inside(t, engine, first, "app", "nc", "-w", "3", "-z", second.Owner()+"-service-db", "5432"); !strings.Contains(got, "bad address") {
		t.Errorf("the environments are connected: %q", got)
	}
	psql := []string{"psql", "-U", "postgres", "-d", "shop", "-tAc"}
	inside(t, engine, first, "db", append(psql, "INSERT INTO orders VALUES (155)")...)
	if got := inside(t, engine, first, "db", append(psql, "SELECT id FROM orders")...); strings.TrimSpace(got) != "155" {
		t.Errorf("first: %q", got)
	}
	if got := inside(t, engine, second, "db", append(psql, "SELECT count(*) FROM orders")...); strings.TrimSpace(got) != "0" {
		t.Errorf("second: %q", got)
	}
	stopped, err := engine.Stop(ctx, first.ID)
	if err != nil || stopped.State != appenv.StateStopped {
		t.Fatalf("state=%s err=%v", stopped.State, err)
	}
	nothingLeft(t, engine, first)
	if _, usable, err := engine.Status(ctx, second.ID); usable != nil || err != nil {
		t.Fatalf("stopping one environment affected the other: %v %v", usable, err)
	}
	next, err := engine.Start(ctx, source, first.ID)
	if err != nil || next.Generation != 2 {
		t.Fatal(err)
	}
	if got := inside(t, engine, next, "db", append(psql, "SELECT count(*) FROM orders")...); strings.TrimSpace(got) != "0" {
		t.Errorf("generation 2 has old state: %q", got)
	}
	for _, environment := range []appenv.Environment{next, second} {
		if stopped, err := engine.Stop(ctx, environment.ID); err != nil || stopped.State != appenv.StateStopped {
			t.Errorf("state=%s err=%v", stopped.State, err)
		}
		nothingLeft(t, engine, environment)
	}
}

func TestDockerFailures(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		edits  []string
		reason appenv.Reason
	}{
		{"migration", []string{"CREATE TABLE orders (id integer)", "CREATE TABLE orders (id nonsense)"}, appenv.ReasonStepFailed},
		{"seed", []string{`"seed.py", "fixtures/seed.json"`, `"seed.py", "fixtures/missing.json"`}, appenv.ReasonStepFailed},
		{"step timeout", []string{`["python", "migrate.py"]`, `["sleep", "600"]`, `"dependsOn": [], "fixtures": [], "timeoutSeconds": 60`, `"dependsOn": [], "fixtures": [], "timeoutSeconds": 1`}, appenv.ReasonStepFailed},
		{"memory", []string{`["python", "migrate.py"]`, `["python", "-c", "x = bytearray(1 << 30)"]`}, appenv.ReasonResourceLimit},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			engine, source := realShop(t, test.edits...)
			prepareReal(t, engine, source)
			environment, err := engine.Start(context.Background(), source, "")
			if err == nil || environment.State != appenv.StateStopped || environment.Reason != test.reason {
				t.Fatalf("state=%s reason=%s err=%v", environment.State, environment.Reason, err)
			}
			nothingLeft(t, engine, environment)
		})
	}
}

func TestDockerBuildHasNoNetworkAndFailsCleanly(t *testing.T) {
	t.Parallel()
	engine := realEngine(t, filepath.Join(t.TempDir(), "state"))
	dir := shop(t)
	replace(t, filepath.Join(dir, "app", "Dockerfile"), "RUN python -m compileall -q .", "RUN nc -w 3 -z 1.1.1.1 443")
	git(t, dir, "commit", "-q", "-a", "-m", "network")
	if _, err := engine.Prepare(context.Background(), approve(t, engine, dir)); code(err) != "build-failed" {
		t.Fatal(err)
	}
	if ids, _ := engine.store.list(preparationsDir); len(ids) != 0 {
		t.Fatalf("%d records left", len(ids))
	}
}

func TestDockerCancellation(t *testing.T) {
	t.Parallel()
	engine, source := realShop(t, `["python", "migrate.py"]`, `["sleep", "600"]`)
	prepareReal(t, engine, source)
	ctx, cancel := context.WithCancel(context.Background())
	engine.options.Progress = func(message string) {
		if strings.HasSuffix(message, "migrate-app") {
			time.AfterFunc(time.Second, cancel)
		}
	}
	environment, err := engine.Start(ctx, source, "")
	if err == nil || environment.State != appenv.StateStopped || environment.Reason != appenv.ReasonCanceled {
		t.Fatalf("state=%s reason=%s err=%v", environment.State, environment.Reason, err)
	}
	nothingLeft(t, engine, environment)
}

const (
	deathState  = "NINELIVES_TEST_DEATH_STATE"
	deathSource = "NINELIVES_TEST_DEATH_SOURCE"
)

// TestDockerProcessDeath kills a real process in the middle of a start.
func TestDockerProcessDeath(t *testing.T) {
	if state := os.Getenv(deathState); state != "" {
		_, _ = realEngine(t, state).Start(context.Background(), Source{os.Getenv(deathSource), recipeFile}, "")
		return
	}
	t.Parallel()
	engine, source := realShop(t, `["python", "migrate.py"]`, `["sleep", "600"]`)
	prepareReal(t, engine, source)
	child := exec.Command(os.Args[0], "-test.run=^TestDockerProcessDeath$")
	child.Env = append(os.Environ(), deathState+"="+engine.store.path, deathSource+"="+source.Workspace)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	var id string
	for deadline := time.Now().Add(time.Minute); id == "" && time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		all, _ := engine.Environments()
		if len(all) == 1 && slices.ContainsFunc(all[0].Resources, func(r appenv.Resource) bool { return r.Kind == appenv.ResourceContainer }) {
			id = all[0].ID
		}
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	if id == "" {
		t.Fatal("the start created no container")
	}
	results, err := engine.Reconcile(context.Background(), id)
	if err != nil || results[0].Err != nil || results[0].Environment.State != appenv.StateStopped || results[0].Environment.Reason != appenv.ReasonInterrupted {
		t.Fatalf("%+v %v", results, err)
	}
	nothingLeft(t, engine, results[0].Environment)
}

// TestDockerLifetimeClosesEndpoints checks the bound that needs no cleanup.
func TestDockerLifetimeClosesEndpoints(t *testing.T) {
	t.Parallel()
	engine, source := realShop(t, `"lifetimeSeconds": 900`, `"lifetimeSeconds": 20`, `"startSeconds": 180`, `"startSeconds": 20`, `"timeoutSeconds": 60`, `"timeoutSeconds": 20`)
	prepareReal(t, engine, source)
	environment := started(t, engine, source)
	t.Cleanup(func() { _, _ = engine.Stop(context.Background(), environment.ID) })
	time.Sleep(time.Until(environment.ExpiresAt.Add(3 * time.Second)))
	if response, err := http.Get(environment.Endpoints[0].Origin); err == nil {
		response.Body.Close()
		t.Error("the endpoint outlived the environment")
	}
	results, err := engine.Reconcile(context.Background(), "")
	if err != nil || results[0].Environment.State != appenv.StateStopped {
		t.Fatalf("%+v %v", results, err)
	}
	nothingLeft(t, engine, results[0].Environment)
}
