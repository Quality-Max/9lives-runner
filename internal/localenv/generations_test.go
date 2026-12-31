package localenv

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/appenv"
)

// late adds one resource of each kind with the owner's label, as a create
// that the daemon finished long after the client gave up.
func late(d *daemon, owner string) (names []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, kind := range []string{"container", "volume", "network"} {
		name := fmt.Sprintf("late-%s-%d", kind, d.sequence)
		d.add(kind, name, map[string]string{environmentLabel: owner})
		names = append(names, name)
	}
	return names
}

func remaining(d *daemon, names []string) (left []string) {
	for _, name := range d.left() {
		if slices.Contains(names, name) {
			left = append(left, name)
		}
	}
	return left
}

func stopped(t *testing.T, engine *Engine, id string) appenv.Environment {
	t.Helper()
	environment, err := engine.Stop(context.Background(), id)
	if err != nil || environment.State != appenv.StateStopped {
		t.Fatalf("state=%s err=%v", environment.State, err)
	}
	return environment
}

func restarted(t *testing.T, engine *Engine, source Source, id string, generation int) appenv.Environment {
	t.Helper()
	environment, err := engine.Start(context.Background(), source, id)
	if err != nil || environment.State != appenv.StateReady || environment.Generation != generation {
		t.Fatalf("state=%s generation=%d err=%v", environment.State, environment.Generation, err)
	}
	return environment
}

func reconciled(t *testing.T, engine *Engine, id string, state appenv.State) {
	t.Helper()
	results, err := engine.Reconcile(context.Background(), id)
	if err != nil || len(results) != 1 || results[0].Err != nil || results[0].Environment.State != state {
		t.Fatalf("%+v %v", results, err)
	}
}

func TestEarlierGenerationsStayRemovable(t *testing.T) {
	// Each of the three starts recaptures a real Git checkout several times.
	// Run this sequence apart from the parallel provision and failure cases.
	engine, d, source := prepared(t)
	first := started(t, engine, source)
	stopped(t, engine, first.ID)

	// Before the restart: the restart itself removes it.
	names := late(d, first.Owner())
	second := restarted(t, engine, source, first.ID, 2)
	if left := remaining(d, names); len(left) != 0 {
		t.Fatalf("the restart kept %v", left)
	}

	// While generation 2 is in use, which stays as it is.
	before := ownedCount(d)
	names = late(d, first.Owner())
	reconciled(t, engine, "", appenv.StateReady)
	if left := remaining(d, names); len(left) != 0 || ownedCount(d) != before {
		t.Fatalf("left %v, %d of %d resources", left, ownedCount(d), before)
	}
	if _, usable, err := engine.Status(context.Background(), second.ID); usable != nil || err != nil {
		t.Fatal(usable, err)
	}

	// At the stop of generation 2.
	names = late(d, first.Owner())
	stopped(t, engine, first.ID)
	if left := remaining(d, names); len(left) != 0 {
		t.Fatalf("the stop kept %v", left)
	}

	// After it, from every earlier generation, until the record goes.
	third := restarted(t, engine, source, first.ID, 3)
	stopped(t, engine, first.ID)
	engine.now = func() time.Time { return time.Now().Add(9 * 24 * time.Hour) }
	names = slices.Concat(late(d, first.Owner()), late(d, second.Owner()), late(d, third.Owner()))
	reconciled(t, engine, "", appenv.StateStopped)
	if left := remaining(d, names); len(left) != 0 {
		t.Fatalf("reconcile kept %v", left)
	}
	if all, err := engine.Environments(); err != nil || len(all) != 1 {
		t.Fatalf("the record went with the resources it had just found: %v %v", all, err)
	}
	if d.count("prune") != 0 {
		t.Fatal("something was pruned")
	}
}

func TestOnlyExactGenerationsAreSelected(t *testing.T) {
	t.Parallel()
	engine, d, source := prepared(t)
	first := started(t, engine, source)
	stopped(t, engine, first.ID)
	restarted(t, engine, source, first.ID, 2)
	prefix := "9l-env-" + first.ID
	other := started(t, engine, source)
	otherCount := len(other.Resources)
	var foreign []string
	for _, owner := range []string{
		prefix, prefix + "-", prefix + "-0", prefix + "-01", prefix + "-+1", prefix + "--1", prefix + "-1 ", prefix + "-1-2", prefix + "-1x",
		prefix + "-3", prefix + "-99", prefix + "-99999999999999999999", "x" + prefix + "-1", strings.ToUpper(prefix) + "-1",
		"9l-env-" + strings.Repeat("0", len(first.ID)) + "-1", "9l-env-somebody-else", "",
		"x\n" + strings.Repeat("a", 64) + ` "` + prefix + `-1"`,
	} {
		foreign = append(foreign, late(d, owner)...)
	}
	d.mu.Lock()
	unlabelled := d.add("volume", "customer-database", map[string]string{"com.example": prefix + "-1"})
	d.mu.Unlock()
	foreign = append(foreign, unlabelled.name)
	reconciled(t, engine, first.ID, appenv.StateReady)
	stopped(t, engine, first.ID)
	reconciled(t, engine, first.ID, appenv.StateStopped)
	restarted(t, engine, source, first.ID, 3) // now -3 is its own
	if left := remaining(d, foreign); len(left) != len(foreign) {
		t.Fatalf("%d of %d foreign objects are left", len(left), len(foreign))
	}
	if left, err := docker(d.run).owned(context.Background(), other.ID, other.Generation); err != nil || len(left) != otherCount {
		t.Fatalf("another environment lost resources: %d of %d, %v", len(left), otherCount, err)
	}
}

// What cannot be confirmed about generation 1 is never reported as done.
func TestUnconfirmedEarlierGeneration(t *testing.T) {
	t.Parallel()
	for name, inject := range map[string]func(context.Context, []string) (bool, string, error){
		"listing fails":      on(refuse, "volume ls"),
		"listing unreadable": on(func(context.Context) (string, error) { return "0123 <no value>\n", nil }, "volume ls"),
		"deletion fails":     on(refuse, "volume rm"),
		"daemon is silent":   on(block, "volume ls"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			engine, d, source := prepared(t, `"stopSeconds": 60`, `"stopSeconds": 1`)
			first := started(t, engine, source)
			stopped(t, engine, first.ID)
			names := late(d, first.Owner())

			// Before the restart: there is none.
			d.intercept = inject
			creates := d.count("create")
			if environment, err := engine.Start(ctx, source, first.ID); code(err) != "cleanup-unknown" || environment.State == appenv.StateReady || d.count("create") != creates {
				t.Fatalf("state=%s err=%v", environment.State, err)
			}
			if len(remaining(d, names)) == 0 {
				t.Fatal("the control removed everything")
			}
			d.intercept = nil
			reconciled(t, engine, first.ID, appenv.StateStopped)
			if left := remaining(d, names); len(left) != 0 {
				t.Fatalf("left %v", left)
			}

			// After it: generation 2 stays usable, with an error.
			second := restarted(t, engine, source, first.ID, 2)
			names = late(d, first.Owner())
			d.intercept = inject
			results, err := engine.Reconcile(ctx, "")
			if err != nil || len(results) != 1 || code(results[0].Err) != "cleanup-unknown" || results[0].Environment.State != appenv.StateReady {
				t.Fatalf("%+v %v", results, err)
			}
			if _, usable, err := engine.Status(ctx, second.ID); usable != nil || err != nil {
				t.Fatal(usable, err)
			}
			if environment, err := engine.Stop(ctx, first.ID); code(err) != "cleanup-unknown" || environment.State != appenv.StateCleanupUnknown {
				t.Fatalf("state=%s err=%v", environment.State, err)
			}
			d.intercept = nil
			reconciled(t, engine, "", appenv.StateStopped)
			if left := remaining(d, names); len(left) != 0 || ownedCount(d) != 0 {
				t.Fatalf("left %v", left)
			}
		})
	}
}

func TestCancellationAroundARestart(t *testing.T) {
	t.Parallel()
	t.Run("before generation 2", func(t *testing.T) {
		t.Parallel()
		engine, d, source := prepared(t)
		first := started(t, engine, source)
		stopped(t, engine, first.ID)
		names := late(d, first.Owner())
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		d.intercept = on(func(ctx context.Context) (string, error) { cancel(); return block(ctx) }, "container rm")
		if _, err := engine.Start(ctx, source, first.ID); code(err) != "cleanup-unknown" {
			t.Fatal(err)
		}
		d.intercept = nil
		all, err := engine.Environments()
		if err != nil || len(all) != 1 || all[0].Generation != 1 || all[0].State != appenv.StateCleanupUnknown {
			t.Fatalf("%+v %v", all, err)
		}
		reconciled(t, engine, first.ID, appenv.StateStopped)
		if left := remaining(d, names); len(left) != 0 {
			t.Fatalf("left %v", left)
		}
		restarted(t, engine, source, first.ID, 2)
	})
	t.Run("during generation 2", func(t *testing.T) {
		t.Parallel()
		engine, d, source := prepared(t)
		first := started(t, engine, source)
		stopped(t, engine, first.ID)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var names []string
		d.intercept = on(func(ctx context.Context) (string, error) {
			names = late(d, first.Owner())
			cancel()
			return block(ctx)
		}, "container wait")
		environment, err := engine.Start(ctx, source, first.ID)
		if err == nil || environment.Generation != 2 || environment.State != appenv.StateStopped || environment.Reason != appenv.ReasonCanceled {
			t.Fatalf("generation=%d state=%s err=%v", environment.Generation, environment.State, err)
		}
		if left := remaining(d, names); len(names) == 0 || len(left) != 0 || ownedCount(d) != 0 {
			t.Fatalf("left %v", left)
		}
	})
	t.Run("reconcile with generation 2 in use", func(t *testing.T) {
		t.Parallel()
		engine, d, source := prepared(t)
		first := started(t, engine, source)
		stopped(t, engine, first.ID)
		second := restarted(t, engine, source, first.ID, 2)
		names := late(d, first.Owner())
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		d.intercept = on(func(ctx context.Context) (string, error) { cancel(); return block(ctx) }, "container rm")
		results, _ := engine.Reconcile(ctx, first.ID)
		if code(results[0].Err) != "cleanup-unknown" || results[0].Environment.State != appenv.StateReady || len(remaining(d, names)) == 0 {
			t.Fatalf("%+v", results)
		}
		d.intercept = nil
		if _, usable, err := engine.Status(context.Background(), second.ID); usable != nil || err != nil {
			t.Fatal(usable, err)
		}
		reconciled(t, engine, "", appenv.StateReady)
		if left := remaining(d, names); len(left) != 0 {
			t.Fatalf("left %v", left)
		}
	})
}

// A record holds 256 resources. More of them must not turn into an error that
// keeps the last state, which said stopped.
func TestMoreLeftThanARecordHolds(t *testing.T) {
	t.Parallel()
	engine, d, source := prepared(t, `"stopSeconds": 60`, `"stopSeconds": 1`)
	first := started(t, engine, source)
	stopped(t, engine, first.ID)
	for range maxResources {
		late(d, first.Owner())
	}
	d.intercept = func(_ context.Context, args []string) (bool, string, error) { return args[1] == "rm", "", exitError{1} }
	results, _ := engine.Reconcile(context.Background(), first.ID)
	if code(results[0].Err) != "cleanup-unknown" || results[0].Environment.State != appenv.StateCleanupUnknown || len(results[0].Environment.Resources) != maxResources {
		t.Fatalf("state=%s resources=%d err=%v", results[0].Environment.State, len(results[0].Environment.Resources), results[0].Err)
	}
}
