package localenv

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/appenv"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

func appPlatform() string { return "linux/" + runtime.GOARCH }

func TestHealthProbeUsesOnlyItsAssignedLoopbackPort(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.RequestURI == "/check%2Fready" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(w, r, "/check%2Fready", http.StatusFound)
	}))
	defer server.Close()
	port := netip.MustParseAddrPort(server.Listener.Addr().String())
	if !probe(t.Context(), port, "/check%2Fready", http.StatusNoContent) {
		t.Fatal("the escaped readiness path was not preserved")
	}
	if probe(t.Context(), port, "/redirect", http.StatusNoContent) {
		t.Fatal("followed a redirect")
	}
	for _, path := range []string{"", "@localhost/check", "//localhost/check", server.URL, "/bad%zz", "/check?x", "/check#x"} {
		if probe(t.Context(), port, path, http.StatusFound) {
			t.Error("accepted a non-path")
		}
	}
	if calls.Load() != 2 {
		t.Fatal("a refused path or redirect made an extra request")
	}
}

// on answers calls whose arguments contain every word.
func on(answer func(ctx context.Context) (string, error), words ...string) func(context.Context, []string) (bool, string, error) {
	return func(ctx context.Context, args []string) (bool, string, error) {
		line := strings.Join(args, " ")
		if slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(line, word) }) {
			return false, "", nil
		}
		output, err := answer(ctx)
		return true, output, err
	}
}

func refuse(context.Context) (string, error) { return "", exitError{1} }

func block(ctx context.Context) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

func TestFailedStartsAreExplainedAndCleaned(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		reason appenv.Reason
		edits  []string
		inject func(*Engine, *daemon)
	}{
		{"network refused", appenv.ReasonProvider, nil, func(_ *Engine, d *daemon) { d.intercept = on(refuse, "network create", "outer") }},
		{"volume refused", appenv.ReasonProvider, nil, func(_ *Engine, d *daemon) { d.intercept = on(refuse, "volume create", "app-data") }},
		{"container refused", appenv.ReasonProvider, nil, func(_ *Engine, d *daemon) { d.intercept = on(refuse, "container start") }},
		{"port not on loopback", appenv.ReasonProvider, nil, func(_ *Engine, d *daemon) { d.web = "0.0.0.0:80" }},
		{"service exits", appenv.ReasonServiceUnhealthy, nil, func(_ *Engine, d *daemon) { d.exits["service-db"] = 1 }},
		{"service unhealthy", appenv.ReasonServiceUnhealthy, []string{`"intervalSeconds": 1, "timeoutSeconds": 60`, `"intervalSeconds": 1, "timeoutSeconds": 1`},
			func(_ *Engine, d *daemon) { d.intercept = on(refuse, "container exec") }},
		{"wrong HTTP status", appenv.ReasonServiceUnhealthy, []string{`"status": 200}, "intervalSeconds": 1, "timeoutSeconds": 60`, `"status": 204}, "intervalSeconds": 1, "timeoutSeconds": 1`}, nil},
		{"memory", appenv.ReasonResourceLimit, nil, func(_ *Engine, d *daemon) { d.exits["service-db"], d.oom["service-db"] = 137, true }},
		{"migration", appenv.ReasonStepFailed, nil, func(_ *Engine, d *daemon) { d.exits["step-migrate-db"] = 3 }},
		{"seed", appenv.ReasonStepFailed, nil, func(_ *Engine, d *daemon) { d.exits["step-seed"] = 1 }},
		{"step timeout", appenv.ReasonStepFailed, []string{`"fixtures": ["shoppers"], "timeoutSeconds": 60`, `"fixtures": ["shoppers"], "timeoutSeconds": 1`},
			func(_ *Engine, d *daemon) {
				waits := 0
				d.intercept = func(ctx context.Context, args []string) (bool, string, error) {
					if args[1] != "wait" {
						return false, "", nil
					}
					if waits++; waits < 3 {
						return false, "", nil
					}
					_, err := block(ctx)
					return true, "", err
				}
			}},
		{"start deadline", appenv.ReasonDeadline, []string{`"startSeconds": 180`, `"startSeconds": 60`}, func(e *Engine, d *daemon) {
			// The record is dated back, so its deadline is a moment away.
			e.now = func() time.Time { return time.Now().Add(-58 * time.Second) }
			d.intercept = on(block, "container wait")
		}},
		{"smoke fails", appenv.ReasonSmokeFailed, nil, func(e *Engine, _ *daemon) {
			e.smoke = func(context.Context, smokeRequest) (runner.RunSummary, error) {
				return smokeSummary(runner.OutcomeFailed, 1), nil
			}
		}},
		{"smoke executes nothing", appenv.ReasonSmokeFailed, nil, func(e *Engine, _ *daemon) {
			e.smoke = func(_ context.Context, request smokeRequest) (runner.RunSummary, error) {
				summary := passingSmoke(request)
				summary.Receipts[0].ExecutedTests = 0
				return summary, nil
			}
		}},
		{"service dies in the smoke", appenv.ReasonServiceUnhealthy, nil, func(e *Engine, d *daemon) {
			e.smoke = func(_ context.Context, request smokeRequest) (runner.RunSummary, error) {
				d.mu.Lock()
				defer d.mu.Unlock()
				for _, o := range d.objects {
					o.running = false
				}
				return passingSmoke(request), nil
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			engine, d, source := prepared(t, test.edits...)
			if test.name == "start deadline" {
				// Approval and preparation must not be later than its clock.
				engine.now = func() time.Time { return time.Now().Add(-59 * time.Second) }
				source = approve(t, engine, source.Workspace)
				if _, err := engine.Prepare(context.Background(), source); err != nil {
					t.Fatal(err)
				}
			}
			if test.inject != nil {
				test.inject(engine, d)
			}
			environment, err := engine.Start(context.Background(), source, "")
			if err == nil || environment.State != appenv.StateStopped || environment.Reason != test.reason || environment.Readiness != nil {
				t.Fatalf("state=%s reason=%s err=%v", environment.State, environment.Reason, err)
			}
			if count := ownedCount(d); count != 0 {
				t.Fatalf("%d resources left", count)
			}
			// A failed command is never tried again.
			for _, step := range []string{"step-migrate-db", "step-migrate-app", "step-seed"} {
				if count := d.count("container create", step); count > 1 {
					t.Errorf("%s was created %d times", step, count)
				}
			}
		})
	}
}

func TestSmokeFilesMustStayTheApprovedOnes(t *testing.T) {
	t.Parallel()
	engine, d, source := prepared(t)
	engine.smoke = func(_ context.Context, request smokeRequest) (runner.RunSummary, error) {
		replace(t, filepath.Join(source.Workspace, "tests", "signed-in.spec.ts"), "Welcome", "Hello")
		return passingSmoke(request), nil
	}
	if environment, err := engine.Start(context.Background(), source, ""); err == nil || environment.Reason != appenv.ReasonSmokeFailed || ownedCount(d) != 0 {
		t.Fatalf("reason=%s err=%v", environment.Reason, err)
	}
}

func TestCancellationDeletesWhatExists(t *testing.T) {
	t.Parallel()
	engine, d, source := prepared(t)
	ctx, cancel := context.WithCancel(context.Background())
	d.intercept = on(func(ctx context.Context) (string, error) { cancel(); return block(ctx) }, "container wait")
	environment, err := engine.Start(ctx, source, "")
	if err == nil || environment.State != appenv.StateStopped || environment.Reason != appenv.ReasonCanceled || ownedCount(d) != 0 {
		t.Fatalf("state=%s reason=%s err=%v", environment.State, environment.Reason, err)
	}
}

// A create the client gave up on can still succeed. Until it is known not
// to, an empty listing is no confirmation.
func TestLateResourceIsFoundAndDeleted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	engine, d, source := prepared(t)
	var labels map[string]string
	d.intercept = func(_ context.Context, args []string) (bool, string, error) {
		if args[0]+args[1] != "networkcreate" || !strings.HasSuffix(args[len(args)-1], "outer") {
			return false, "", nil
		}
		labels = map[string]string{}
		for _, label := range flag(args, "--label") {
			key, value, _ := strings.Cut(label, "=")
			labels[key] = value
		}
		return true, "", context.DeadlineExceeded
	}
	environment, err := engine.Start(ctx, source, "")
	if err == nil || environment.State != appenv.StateCleanupUnknown || ownedCount(d) != 0 {
		t.Fatalf("state=%s err=%v", environment.State, err)
	}
	d.intercept = nil
	d.add("network", "late", labels)
	results, err := engine.Reconcile(ctx, "")
	if err != nil || len(results) != 1 || results[0].Err != nil || results[0].Environment.State != appenv.StateStopped || ownedCount(d) != 0 {
		t.Fatalf("%+v %v", results, err)
	}
	// Even after a confirmed stop.
	d.add("container", "later", labels)
	if results, _ = engine.Reconcile(ctx, environment.ID); results[0].Err != nil || results[0].Environment.State != appenv.StateStopped || ownedCount(d) != 0 {
		t.Fatalf("%+v", results)
	}
}

func TestUnconfirmedDeletionIsNotReportedAsStopped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, test := range map[string]struct {
		inject    func(context.Context, []string) (bool, string, error)
		remaining bool
	}{
		"listing fails":    {on(refuse, "volume ls"), true},
		"deletion fails":   {on(refuse, "volume rm"), true},
		"daemon is silent": {on(block, "container ls"), true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			engine, d, source := prepared(t, `"stopSeconds": 60`, `"stopSeconds": 1`)
			environment := started(t, engine, source)
			d.intercept = test.inject
			environment, err := engine.Stop(ctx, environment.ID)
			if code(err) != "cleanup-unknown" || environment.State != appenv.StateCleanupUnknown || (len(environment.Resources) > 0) != test.remaining {
				t.Fatalf("state=%s resources=%d err=%v", environment.State, len(environment.Resources), err)
			}
			if _, err := engine.Start(ctx, source, environment.ID); code(err) != "invalid-transition" {
				t.Fatalf("restarted: %v", err)
			}
			d.intercept = nil
			if results, _ := engine.Reconcile(ctx, environment.ID); results[0].Err != nil || results[0].Environment.State != appenv.StateStopped || ownedCount(d) != 0 {
				t.Fatalf("%+v", results)
			}
		})
	}
}

func TestStopFromAnotherProcessEndsAStart(t *testing.T) {
	t.Parallel()
	engine, d, source := prepared(t)
	waiting := make(chan struct{})
	d.intercept = on(func(ctx context.Context) (string, error) { close(waiting); return block(ctx) }, "container wait")
	type result struct {
		environment appenv.Environment
		err         error
	}
	starting := make(chan result, 1)
	go func() {
		environment, err := engine.Start(context.Background(), source, "")
		starting <- result{environment, err}
	}()
	<-waiting
	other := openEngine(t, engine.store.path, d.run)
	running, err := other.Environments()
	if err != nil || len(running) != 1 || running[0].State != appenv.StateProvisioning {
		t.Fatal(running, err)
	}
	id := running[0].ID
	if results, _ := other.Reconcile(context.Background(), id); !errors.Is(results[0].Err, errBusy) {
		t.Fatalf("a live start was reconciled: %+v", results)
	}
	stopped, err := other.Stop(context.Background(), id)
	if err != nil || stopped.State != appenv.StateStopped || stopped.Reason != appenv.ReasonCanceled {
		t.Fatalf("state=%s reason=%s err=%v", stopped.State, stopped.Reason, err)
	}
	if first := <-starting; first.err == nil || first.environment.State != appenv.StateStopped || ownedCount(d) != 0 {
		t.Fatalf("state=%s err=%v", first.environment.State, first.err)
	}
}

// die ends the owning process at a Docker call: the lease is released and no
// cleanup runs.
func die(t *testing.T, operation func()) {
	t.Helper()
	defer func() {
		if recover() != "process death" {
			t.Fatal("the operation did not reach the call")
		}
	}()
	operation()
}

func TestReconcileAfterProcessDeath(t *testing.T) {
	t.Parallel()
	for _, words := range [][]string{{"network create", "inner"}, {"container create", "holder"}, {"container wait"}} {
		t.Run(strings.Join(words, " "), func(t *testing.T) {
			t.Parallel()
			engine, d, source := prepared(t)
			d.intercept = on(func(context.Context) (string, error) { panic("process death") }, words...)
			die(t, func() { _, _ = engine.Start(context.Background(), source, "") })
			d.intercept = nil
			next := openEngine(t, engine.store.path, d.run)
			all, err := next.Environments()
			if err != nil || len(all) != 1 || all[0].State != appenv.StateProvisioning {
				t.Fatal(all, err)
			}
			if _, usable, _ := next.Status(context.Background(), all[0].ID); usable == nil {
				t.Fatal("an unfinished environment is usable")
			}
			results, err := next.Reconcile(context.Background(), "")
			if err != nil || len(results) != 1 || results[0].Err != nil || results[0].Environment.State != appenv.StateStopped || results[0].Environment.Reason != appenv.ReasonInterrupted || ownedCount(d) != 0 {
				t.Fatalf("%+v %v", results, err)
			}
		})
	}
}

func TestEditedRecordSelectsNoForeignResource(t *testing.T) {
	t.Parallel()
	engine, d, source := prepared(t)
	environment := started(t, engine, source)
	foreign := d.add("volume", "customer-database", map[string]string{"com.example": "customer"})
	entry, err := engine.store.open(environmentsDir, environment.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer entry.close()
	if _, err := entry.update(func(e appenv.Environment) (appenv.Environment, error) {
		e.Resources = append(e.Resources, appenv.Resource{Kind: appenv.ResourceVolume, ID: foreign.id})
		return e, nil
	}); err != nil {
		t.Fatal(err)
	}
	if stopped, err := engine.Stop(context.Background(), environment.ID); err != nil || stopped.State != appenv.StateStopped {
		t.Fatal(err)
	}
	if !slices.Contains(d.left(), "customer-database") {
		t.Fatal("a foreign volume was deleted")
	}
}

func TestExpiredAndDeadEnvironmentsAreReconciled(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("alive", func(t *testing.T) {
		t.Parallel()
		engine, d, source := prepared(t)
		environment := started(t, engine, source)
		before := ownedCount(d)
		if results, _ := engine.Reconcile(ctx, ""); results[0].Err != nil || results[0].Environment.State != appenv.StateReady || ownedCount(d) != before {
			t.Fatalf("%s: %+v", environment.ID, results)
		}
	})
	t.Run("expired", func(t *testing.T) {
		t.Parallel()
		engine, d, source := prepared(t)
		environment := started(t, engine, source)
		engine.now = func() time.Time { return time.Now().Add(16 * time.Minute) }
		if _, usable, _ := engine.Status(ctx, environment.ID); code(usable) != "expired" {
			t.Fatal(usable)
		}
		if results, _ := engine.Reconcile(ctx, ""); results[0].Err != nil || results[0].Environment.State != appenv.StateStopped || ownedCount(d) != 0 {
			t.Fatalf("%+v", results)
		}
		// Much later the record itself goes.
		engine.now = func() time.Time { return time.Now().Add(9 * 24 * time.Hour) }
		if _, err := engine.Reconcile(ctx, ""); err != nil {
			t.Fatal(err)
		}
		if all, _ := engine.Environments(); len(all) != 0 {
			t.Fatal(all)
		}
	})
	t.Run("dead", func(t *testing.T) {
		t.Parallel()
		engine, d, source := prepared(t)
		environment := started(t, engine, source)
		d.find(environment.Owner() + "-service-app").running = false
		if _, usable, _ := engine.Status(ctx, environment.ID); code(usable) != "not-running" {
			t.Fatal(usable)
		}
		if results, _ := engine.Reconcile(ctx, ""); results[0].Environment.State != appenv.StateStopped || results[0].Environment.Reason != appenv.ReasonServiceUnhealthy || ownedCount(d) != 0 {
			t.Fatalf("%+v", results)
		}
	})
}

func TestEnvironmentsAreIndependentAndRestartIsFresh(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	engine, d, source := prepared(t)
	first, second := started(t, engine, source), started(t, engine, source)
	each := ownedCount(d) / 2
	if first.ID == second.ID {
		t.Fatal("a duplicate start returned the same environment")
	}
	if _, err := engine.Start(ctx, source, first.ID); code(err) != "invalid-transition" {
		t.Fatalf("a running environment was started again: %v", err)
	}
	if _, err := engine.Stop(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, usable, err := engine.Status(ctx, second.ID); usable != nil || err != nil || ownedCount(d) != each {
		t.Fatal(usable, err, ownedCount(d))
	}
	next, err := engine.Start(ctx, source, first.ID)
	if err != nil || next.ID != first.ID || next.Generation != 2 || next.State != appenv.StateReady {
		t.Fatalf("%+v %v", next, err)
	}
	for _, resource := range next.Resources {
		if slices.Contains(first.Resources, resource) {
			t.Fatalf("generation 2 reuses %s", resource.Kind)
		}
	}
}

func TestInterruptedBuildLeavesNothingUnknown(t *testing.T) {
	t.Parallel()
	needsHost(t)
	d := newDaemon(t)
	engine := openEngine(t, filepath.Join(t.TempDir(), "state"), d.run)
	source := approve(t, engine, shop(t))
	ctx, cancel := context.WithCancel(context.Background())
	var id string
	d.intercept = func(ctx context.Context, args []string) (bool, string, error) {
		if args[0] != "buildx" {
			return false, "", nil
		}
		_, id, _ = strings.Cut(flag(args, "--label")[0], "=")
		cancel()
		_, err := block(ctx)
		return true, "", err
	}
	if _, err := engine.Prepare(ctx, source); !strings.Contains(err.Error(), "cleanup-unknown") {
		t.Fatal(err)
	}
	d.intercept = nil
	d.add("image", "late", map[string]string{preparationLabel: id})
	results, err := engine.Reconcile(context.Background(), "")
	if err != nil || len(results) != 1 || !results[0].Preparation || results[0].Err != nil || len(d.left()) != 0 {
		t.Fatalf("%+v %v %v", results, err, d.left())
	}
	// A refused build is certain and leaves no record.
	d.intercept = on(refuse, "buildx build")
	if _, err := engine.Prepare(context.Background(), source); code(err) != "build-failed" {
		t.Fatal(err)
	}
	if results, _ := engine.Reconcile(context.Background(), ""); len(results) != 0 {
		t.Fatalf("%+v", results)
	}
}

func TestPreparationIsReusedAndDiscarded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	engine, d, source := prepared(t)
	again, err := engine.Prepare(ctx, source)
	if err != nil || d.count("buildx build") != 1 {
		t.Fatal(err)
	}
	d.intercept = on(refuse, "image rm") // a container uses it
	if err := engine.Discard(ctx, again.ID); code(err) != "cleanup-unknown" {
		t.Fatal(err)
	}
	d.intercept = nil
	if err := engine.Discard(ctx, again.ID); err != nil || len(d.left()) != 0 {
		t.Fatal(err)
	}
	if _, err := engine.Start(ctx, source, ""); code(err) != "not-prepared" {
		t.Fatal(err)
	}
	if err := engine.Discard(ctx, "../"+again.ID); code(err) != "unknown-record" {
		t.Fatal(err)
	}
}
