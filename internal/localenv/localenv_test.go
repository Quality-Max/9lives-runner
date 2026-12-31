package localenv

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/appenv"
	"github.com/Quality-Max/9lives-runner/internal/reclaim"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

func code(err error) string {
	var known *Error
	if errors.As(err, &known) {
		return known.Code
	}
	var contract *appenv.Error
	if errors.As(err, &contract) {
		return contract.Code
	}
	if err != nil {
		return "other"
	}
	return ""
}

func TestUnsupportedHostIsRefused(t *testing.T) {
	if reclaim.Supported {
		t.Skip("this host is supported")
	}
	if _, err := Open(Options{State: t.TempDir()}); code(err) != "unsupported-host" {
		t.Fatal(err)
	}
}

func TestLifecycleOwnsExactlyWhatItCreated(t *testing.T) {
	t.Parallel()
	engine, d, source := prepared(t)
	unrelated := map[string]string{"io.9lives.environment": "9l-env-somebody-else", "com.example": "customer"}
	for _, kind := range []string{"container", "network", "volume", "image"} {
		d.add(kind, "customer-"+kind, unrelated)
	}
	var seen smokeRequest
	engine.smoke = func(_ context.Context, request smokeRequest) (runner.RunSummary, error) {
		seen = request
		return passingSmoke(request), nil
	}
	environment := started(t, engine, source)
	if want := "http://" + d.web; environment.Endpoints[0].Origin != want || seen.values["BASE_URL"] != want || seen.values["SHOPPER_PASSWORD"] != shopperCanary || len(seen.values) != 2 {
		t.Fatalf("endpoints=%v", environment.Endpoints)
	}
	if len(environment.Resources) != ownedCount(d)-4 {
		t.Fatalf("%d recorded, %d exist", len(environment.Resources), ownedCount(d)-4)
	}
	if _, usable, err := engine.Status(context.Background(), environment.ID); usable != nil || err != nil {
		t.Fatal(usable, err)
	}
	// Declared order: every dependency is created before its dependents.
	owner, order := environment.Owner(), []string{}
	for _, args := range d.calls {
		if args[0]+args[1] == "containercreate" {
			order = append(order, strings.TrimPrefix(flag(args, "--name")[0], owner+"-"))
		}
	}
	if want := []string{"holder", "endpoint-web", "service-db", "step-migrate-db", "step-migrate-app", "step-seed", "service-app"}; !slices.Equal(order, want) {
		t.Fatalf("order %v", order)
	}
	stopped, err := engine.Stop(context.Background(), environment.ID)
	if err != nil || stopped.State != appenv.StateStopped || len(stopped.Resources) != 0 {
		t.Fatalf("state=%s err=%v", stopped.State, err)
	}
	left := d.left()
	for _, kind := range []string{"container", "network", "volume", "image"} {
		if !slices.Contains(left, "customer-"+kind) {
			t.Errorf("unrelated %s was deleted", kind)
		}
	}
	if len(left) != 5 || d.count("prune") != 0 { // and the prepared image
		t.Fatalf("left %v", left)
	}
	// Stopping again changes nothing.
	if again, err := engine.Stop(context.Background(), environment.ID); err != nil || again.State != appenv.StateStopped {
		t.Fatalf("again: %s %v", again.State, err)
	}
	if _, usable, _ := engine.Status(context.Background(), environment.ID); usable == nil {
		t.Fatal("a stopped environment is usable")
	}
}

func TestContainersAreConfined(t *testing.T) {
	t.Parallel()
	engine, d, source := prepared(t)
	environment := started(t, engine, source)
	containers := 0
	for _, args := range d.calls {
		line := strings.Join(args, "\x00")
		if strings.Contains(line, "canary") {
			t.Fatalf("a secret is an argument of %s %s", args[0], args[1])
		}
		if args[0]+args[1] != "containercreate" {
			continue
		}
		containers++
		for _, want := range []string{"--read-only", "--cap-drop\x00ALL", "no-new-privileges", "--memory\x00", "--memory-swap\x00", "--cpus\x00", "--pids-limit\x00", "--pull\x00never", "--restart\x00no"} {
			if !strings.Contains(line, want) {
				t.Errorf("%s lacks %q", flag(args, "--name")[0], want)
			}
		}
		for _, refused := range []string{"docker.sock", "type=bind", "--volume\x00", "-v\x00", "--privileged", "--publish-all", "0.0.0.0::", "--network\x00host", "--network\x00bridge", "--device"} {
			if strings.Contains(line, refused) {
				t.Errorf("%s has %q", flag(args, "--name")[0], refused)
			}
		}
		for _, port := range flag(args, "--publish") {
			if !strings.HasPrefix(port, "127.0.0.1::") {
				t.Errorf("published %s", port)
			}
		}
	}
	if containers != 7 || d.count("network create", "--internal", "gateway_mode_ipv4=isolated") != 1 {
		t.Fatalf("%d containers", containers)
	}
	// Each secret reaches its declared consumers only.
	for name, input := range d.inputs {
		name = strings.TrimPrefix(name, environment.Owner()+"-")
		if got, want := strings.Contains(input, dbCanary), name == "service-db" || name == "step-migrate-db"; got != want {
			t.Errorf("db secret in %s: %v", name, got)
		}
		if got, want := strings.Contains(input, shopperCanary), name == "step-seed"; got != want {
			t.Errorf("shopper secret in %s: %v", name, got)
		}
	}
	if state := stateBytes(t, engine); strings.Contains(state, "canary") {
		t.Fatal("a secret value was stored")
	}
}

func TestStorageLimitIsNotExceeded(t *testing.T) {
	for _, disk := range []int{1, 32, 1024} {
		for volumes := range 4 {
			split := divide(appenv.Service{Volumes: make([]appenv.Volume, volumes), Resources: appenv.Resources{DiskMiB: disk}})
			if sum := split.run + split.temporary + volumes*split.volume; sum > disk<<10 || split.run < 1 || split.temporary < 1 || (volumes > 0 && split.volume < 1) {
				t.Errorf("disk=%d volumes=%d: %+v", disk, volumes, split)
			}
		}
	}
}

func TestNothingRunsWithoutACurrentApproval(t *testing.T) {
	t.Parallel()
	needsHost(t)
	ctx := context.Background()
	created := func(d *daemon) int { return d.count("create") + d.count("build") + d.count("pull") }
	t.Run("never approved", func(t *testing.T) {
		t.Parallel()
		d := newDaemon(t)
		engine := openEngine(t, filepath.Join(t.TempDir(), "state"), d.run)
		source := Source{shop(t), recipeFile}
		if _, err := engine.Prepare(ctx, source); code(err) != "not-approved" {
			t.Fatal(err)
		}
		if _, err := engine.Start(ctx, source, ""); code(err) != "not-approved" || created(d) != 0 {
			t.Fatal(err)
		}
		if _, err := engine.Approve(ctx, source, strings.Repeat("0", 64), time.Hour); code(err) != "inputs-differ" {
			t.Fatal(err)
		}
	})
	t.Run("approved, not prepared", func(t *testing.T) {
		t.Parallel()
		d := newDaemon(t)
		engine := openEngine(t, filepath.Join(t.TempDir(), "state"), d.run)
		if _, err := engine.Start(ctx, approve(t, engine, shop(t)), ""); code(err) != "not-prepared" || created(d) != 0 {
			t.Fatal(err)
		}
	})
	for name, change := range map[string]func(*testing.T, string){
		"dockerfile": func(t *testing.T, dir string) {
			replace(t, filepath.Join(dir, "app", "Dockerfile"), "compileall -q", "compileall")
		},
		"source": func(t *testing.T, dir string) {
			replace(t, filepath.Join(dir, "app", "server.py"), "robin", "alex")
		},
		"added file": func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, "app", "new.py"), []byte("x = 1\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"recipe": func(t *testing.T, dir string) {
			replace(t, filepath.Join(dir, recipeFile), `"migrate.py"`, `"seed.py"`)
		},
		"smoke": func(t *testing.T, dir string) {
			replace(t, filepath.Join(dir, "tests", "signed-in.spec.ts"), "Welcome", "Hello")
		},
		"commit": func(t *testing.T, dir string) { git(t, dir, "commit", "-q", "--allow-empty", "-m", "next") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			engine, d, source := prepared(t)
			before := created(d)
			change(t, source.Workspace)
			if _, err := engine.Prepare(ctx, source); code(err) != "approval-stale" {
				t.Fatal(err)
			}
			if _, err := engine.Start(ctx, source, ""); code(err) != "approval-stale" || created(d) != before {
				t.Fatal(err)
			}
		})
	}
	t.Run("expired", func(t *testing.T) {
		t.Parallel()
		engine, d, source := prepared(t)
		before := created(d)
		engine.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
		if _, err := engine.Start(ctx, source, ""); code(err) != "approval-expired" || created(d) != before {
			t.Fatal(err)
		}
	})
	t.Run("another engine version", func(t *testing.T) {
		t.Parallel()
		engine, _, source := prepared(t)
		engine.options.Version = "0.12.2"
		if _, err := engine.Start(ctx, source, ""); code(err) != "approval-stale" {
			t.Fatal(err)
		}
	})
}

func TestStateCannotBeInsideAnAliasedCheckout(t *testing.T) {
	needsHost(t)
	dir := shop(t)
	parent := t.TempDir()
	link := filepath.Join(parent, "checkout")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	d := newDaemon(t)
	engine := openEngine(t, filepath.Join(dir, "nested", "state"), d.run)
	if _, err := engine.Review(context.Background(), Source{link, recipeFile}); code(err) != "state-in-checkout" {
		t.Fatalf("checkout through a link: %v", err)
	}
	if len(d.calls) != 0 {
		t.Fatal("review contacted Docker")
	}

	// A link destination can also use another spelling on a case-insensitive volume.
	real := filepath.Join(parent, "Work")
	alias := filepath.Join(parent, "work")
	state := filepath.Join(real, "nested", "state")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	s := store{path: state}
	if err := os.Mkdir(alias, 0o700); errors.Is(err, os.ErrExist) {
		if err := s.outside(alias); code(err) != "state-in-checkout" {
			t.Fatalf("different spellings of one directory: %v", err)
		}
	} else if err != nil {
		t.Fatal(err)
	} else if err := s.outside(alias); err != nil {
		t.Fatalf("distinct directories on a case-sensitive volume: %v", err)
	}
}

func TestUnsupportedRequestsAreRefusedBeforeAnythingRuns(t *testing.T) {
	t.Parallel()
	needsHost(t)
	ctx := context.Background()
	for _, list := range []string{`"build": []`, `"runtime": []`} {
		d := newDaemon(t)
		engine := openEngine(t, filepath.Join(t.TempDir(), "state"), d.run)
		dir := shop(t, `"egress": {"build": [], "runtime": []}`, `"egress": {`+strings.Replace(`"build": [], "runtime": []`, list, strings.Replace(list, "[]", `["https://registry.npmjs.org"]`, 1), 1)+`}`)
		if _, err := engine.Review(ctx, Source{dir, recipeFile}); code(err) != "unsupported-egress" || len(d.calls) != 0 {
			t.Fatal(err)
		}
	}
	t.Run("state in the checkout", func(t *testing.T) {
		t.Parallel()
		dir := shop(t)
		engine := openEngine(t, filepath.Join(dir, "state"), newDaemon(t).run)
		if _, err := engine.Review(ctx, Source{dir, recipeFile}); code(err) != "state-in-checkout" {
			t.Fatal(err)
		}
	})
	t.Run("readable state", func(t *testing.T) {
		t.Parallel()
		state := filepath.Join(t.TempDir(), "state")
		if err := os.Mkdir(state, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(Options{State: state}); code(err) != "state-unavailable" {
			t.Fatal(err)
		}
	})
	t.Run("missing secret", func(t *testing.T) {
		t.Parallel()
		engine, d, source := prepared(t)
		for _, value := range []string{"", "two\nlines"} {
			engine.lookup = func(string) (string, bool) { return value, true }
			before := d.count("create")
			if _, err := engine.Start(ctx, source, ""); !strings.HasPrefix(code(err), "secret-") || strings.Contains(err.Error(), "lines") || d.count("create") != before {
				t.Fatal(err)
			}
		}
	})
	for name, answer := range map[string]string{
		"old engine":  "linux arm64 8 17179869184 27.5.1 true true true true",
		"no limits":   "linux arm64 8 17179869184 29.0.0 false true true true",
		"windows":     "windows x86_64 8 17179869184 29.0.0 true true true true",
		"small":       "linux HOST 8 104857600 29.0.0 true true true true",
		"no response": "",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			engine, d, source := prepared(t)
			d.intercept = func(_ context.Context, args []string) (bool, string, error) {
				platform := map[string]string{"amd64": "x86_64"}[strings.TrimPrefix(appPlatform(), "linux/")]
				if platform == "" {
					platform = "aarch64"
				}
				return args[0] == "info", strings.Replace(answer, "HOST", platform, 1), nil
			}
			before := d.count("create")
			if _, err := engine.Start(ctx, source, ""); !slices.Contains([]string{"docker-unsupported", "insufficient-capacity", "docker-unavailable"}, code(err)) || d.count("create") != before {
				t.Fatal(err)
			}
		})
	}
	t.Run("undeclared image volume", func(t *testing.T) {
		t.Parallel()
		d := newDaemon(t)
		d.volumes = `{"/data":{},"/cache":{}}`
		engine := openEngine(t, filepath.Join(t.TempDir(), "state"), d.run)
		if _, err := engine.Prepare(ctx, approve(t, engine, shop(t))); code(err) != "undeclared-volume" || len(d.left()) != 0 {
			t.Fatal(err, d.left())
		}
	})
}

func TestRemoteDaemonIsRefused(t *testing.T) {
	needsHost(t)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\necho ssh://customer.example\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, host := range []string{"tcp://10.0.0.1:2375", "ssh://customer.example", ""} { // "" asks the context
		t.Setenv("DOCKER_HOST", host)
		if _, err := connectDocker(context.Background(), t.TempDir()); code(err) != "docker-not-local" {
			t.Fatalf("%q: %v", host, err)
		}
	}
}

func TestDiagnosticsAreOptInBoundedAndRedacted(t *testing.T) {
	t.Parallel()
	output := &tail{limit: 64}
	_, _ = output.Write([]byte("password is " + dbCanary + strings.Repeat("x", 30) + "\n"))
	_, _ = output.Write([]byte("connect with " + dbCanary + "\n"))
	if got := output.redacted([]string{dbCanary}); got != "connect with [REDACTED]\n" {
		t.Fatalf("%q", got)
	}
	engine, d, source := prepared(t)
	d.exits["step-migrate-db"] = 3
	if _, err := engine.Start(context.Background(), source, ""); err == nil || d.count("container logs") != 0 {
		t.Fatal("output was read without a request for it")
	}
	var shown bytes.Buffer
	engine.options.Output = &shown
	engine.docker = func(ctx context.Context, c call) (string, error) {
		if c.args[1] == "logs" {
			_, _ = c.output.Write([]byte("could not use " + dbCanary + "\n"))
		}
		return d.run(ctx, c)
	}
	if _, err := engine.Start(context.Background(), source, ""); err == nil {
		t.Fatal("started")
	}
	if !strings.Contains(shown.String(), "could not use [REDACTED]") || strings.Contains(shown.String()+stateBytes(t, engine), "canary") {
		t.Fatalf("%q", shown.String())
	}
}
