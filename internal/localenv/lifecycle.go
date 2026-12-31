package localenv

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/appenv"
)

const (
	stopPoll = 500 * time.Millisecond
	// keepStopped is how long a stopped record can still show, and let
	// Reconcile delete, a resource that appeared late. An interrupted build
	// is tracked as long, from the first attempt to clean it up.
	keepStopped = 7 * 24 * time.Hour
)

// failure is why provisioning ended, as the record will say it.
type failure struct {
	reason  appenv.Reason
	message string
}

func (f failure) Error() string { return "local environment: " + string(f.reason) + ": " + f.message }

var errStopRequested = errors.New("stop requested")

// Start creates one new environment, or the next generation of the stopped
// environment restart, and returns when it is ready. If it does not become
// ready, it is stopped again and the returned record says what is known about
// its resources. Canceling ctx is a stop request.
func (e *Engine) Start(ctx context.Context, source Source, restart string) (appenv.Environment, error) {
	none := appenv.Environment{}
	c, approval, err := e.authorized(ctx, source)
	if err != nil {
		return none, err
	}
	secrets, err := e.secrets(c.recipe)
	if err != nil {
		return none, err
	}
	docker, err := e.connect(ctx)
	if err != nil {
		return none, err
	}
	if err := docker.capable(ctx, c); err != nil {
		return none, err
	}
	preparation, err := e.prepared(ctx, docker, c.recipe, approval)
	if err != nil {
		return none, err
	}
	var entry *entry
	if restart != "" {
		if entry, err = e.store.open(environmentsDir, restart); err != nil {
			return none, err
		}
		defer entry.close()
	}
	var environment appenv.Environment
	if entry == nil {
		if environment, err = appenv.Start(c.recipe, c.inputs, approval, preparation.Preparation, local, e.now()); err != nil {
			return none, err
		}
		if entry, err = e.store.create(environmentsDir, environment.ID); err != nil {
			return none, err
		}
		defer entry.close()
	}
	lease, err := entry.leaseNow()
	if err != nil {
		return none, err
	}
	defer lease.Close()
	if restart != "" {
		previous, err := e.cleared(ctx, docker, entry)
		if err != nil {
			return none, err
		}
		if environment, err = previous.Restart(c.recipe, c.inputs, approval, preparation.Preparation, e.now()); err != nil {
			return none, err
		}
	}
	if err := entry.begin(environment, c.raw); err != nil {
		return none, err
	}
	s := &session{
		engine: e, docker: docker, entry: entry, source: c, environment: environment,
		images: references(c.recipe, preparation.Preparation), secrets: secrets,
		origins: map[string]string{}, probes: map[string]netip.AddrPort{},
	}
	return s.start(ctx)
}

// cleared deletes what earlier generations of a stopped environment still own
// and returns its record. A restart that cannot confirm this is refused.
func (e *Engine) cleared(ctx context.Context, docker docker, entry *entry) (appenv.Environment, error) {
	previous, err := entry.environment()
	if err != nil || previous.State != appenv.StateStopped {
		return previous, err // Restart refuses any other state
	}
	recipe, err := entry.recipe(previous)
	if err != nil {
		return previous, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(recipe.Limits.StopSeconds)*time.Second)
	defer cancel()
	return e.cleanup(ctx, docker, entry, recipe, false)
}

// secrets resolves the declared references from the operator's environment.
// The values stay in memory.
func (e *Engine) secrets(recipe appenv.Recipe) (map[string]string, error) {
	values := map[string]string{}
	for _, secret := range recipe.Secrets {
		variable := strings.TrimPrefix(secret.Reference, "env:")
		value, ok := e.lookup(variable)
		if !ok || value == "" {
			return nil, problem("secret-missing", "set "+variable+" to a synthetic value for this environment")
		}
		if !passable(value) {
			return nil, problem("secret-unusable", variable+" must be one line of printable text of at most 32 KiB")
		}
		values[secret.Name] = value
	}
	return values, nil
}

func (s *session) start(ctx context.Context) (appenv.Environment, error) {
	limits := s.source.recipe.Limits
	bounded, stop := context.WithDeadlineCause(ctx, s.environment.StartDeadline, context.DeadlineExceeded)
	defer stop()
	bounded, cancel := context.WithCancelCause(bounded)
	defer cancel(nil)
	watching := make(chan struct{})
	go func() {
		defer close(watching)
		s.watch(bounded, cancel)
	}()
	err := s.provision(bounded)
	cause := context.Cause(bounded)
	cancel(nil)
	<-watching
	if err == nil {
		return s.environment, nil
	}
	var known failure
	switch {
	case errors.Is(cause, context.DeadlineExceeded):
		known = failure{appenv.ReasonDeadline, "it was not ready within startSeconds"}
	case cause != nil:
		known = failure{appenv.ReasonCanceled, "it was stopped before it was ready"}
	case !errors.As(err, &known):
		known = failure{appenv.ReasonProvider, "a Docker request or a record failed"}
		var refused *Error
		if errors.As(err, &refused) {
			known.message = refused.Code + ": " + refused.Message
		}
	}
	s.engine.progress("not ready (%s); deleting its resources", known.reason)
	_, _ = s.apply(appenv.Event{Type: appenv.EventFailed, Reason: known.reason})
	_, _ = s.apply(appenv.Event{Type: appenv.EventStopRequested})
	cleanup, stopCleanup := context.WithTimeout(context.WithoutCancel(ctx), time.Duration(limits.StopSeconds)*time.Second)
	defer stopCleanup()
	record, cleanupErr := s.engine.cleanup(cleanup, s.docker, s.entry, s.source.recipe, s.uncertain)
	return record, errors.Join(known, cleanupErr)
}

// watch cancels provisioning once another process recorded a stop request.
func (s *session) watch(ctx context.Context, cancel context.CancelCauseFunc) {
	ticker := time.NewTicker(stopPoll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if current, err := s.entry.environment(); err == nil && current.StopRequested {
				cancel(errStopRequested)
				return
			}
		}
	}
}

// record applies one event to the stored record.
func (e *Engine) record(entry *entry, recipe appenv.Recipe, event appenv.Event) (appenv.Environment, error) {
	return entry.update(func(current appenv.Environment) (appenv.Environment, error) {
		return current.Apply(recipe, e.observed(current, event))
	})
}

// observed binds an event to the current generation and time.
func (e *Engine) observed(current appenv.Environment, event appenv.Event) appenv.Event {
	event.Environment, event.Generation, event.At = current.ID, current.Generation, e.time()
	if event.At.Before(current.UpdatedAt) {
		event.At = current.UpdatedAt // the clock was set back
	}
	return event
}

// owned lists every resource that a generation of this environment up to last
// labelled. One listing per kind covers any number of generations, so a late
// resource of an earlier one stays visible for as long as the record exists.
// The daemon filters by the label's name only; the value is compared here,
// exactly. An error means that the listing is not complete.
func (d docker) owned(ctx context.Context, id string, last int) ([]appenv.Resource, error) {
	filter := "label=" + environmentLabel
	// JSON keeps a label with a line break on one line.
	label := ` {{json (.Label "` + environmentLabel + `")}}`
	found := []appenv.Resource{}
	for _, kind := range []struct {
		kind appenv.ResourceKind
		args []string
	}{
		{appenv.ResourceContainer, []string{"container", "ls", "--all", "--no-trunc", "--filter", filter, "--format", "{{.ID}}" + label}},
		{appenv.ResourceVolume, []string{"volume", "ls", "--filter", filter, "--format", "{{.Name}}" + label}},
		{appenv.ResourceNetwork, []string{"network", "ls", "--no-trunc", "--filter", filter, "--format", "{{.ID}}" + label}},
	} {
		output, err := d(ctx, call{args: kind.args})
		if err != nil {
			return nil, err
		}
		for _, line := range lines(strings.TrimSpace(output)) {
			resource, encoded, _ := strings.Cut(line, " ")
			var owner string
			if resource == "" || json.Unmarshal([]byte(encoded), &owner) != nil {
				return nil, problem("docker-unavailable", "the daemon's listing cannot be read")
			}
			if ownedBy(owner, id, last) {
				found = append(found, appenv.Resource{Kind: kind.kind, ID: resource})
			}
		}
	}
	return found, nil
}

// ownedBy reports whether owner is exactly the label of generation 1 to last
// of the environment id.
func ownedBy(owner, id string, last int) bool {
	number, ok := strings.CutPrefix(owner, "9l-env-"+id+"-")
	generation, err := strconv.Atoi(number)
	return ok && err == nil && generation >= 1 && generation <= last &&
		owner == appenv.Environment{ID: id, Generation: generation}.Owner()
}

// remove deletes what generations 1 to last own until a listing is empty or
// ctx ends. It returns the last complete listing; listed is false without one.
func (d docker) remove(ctx context.Context, id string, last int) (remaining []appenv.Resource, listed bool) {
	remaining, err := d.owned(ctx, id, last)
	if err != nil {
		return nil, false
	}
	// The daemon deletes in dependency order only.
	remove := map[appenv.ResourceKind][]string{
		appenv.ResourceContainer: {"container", "rm", "--force", "--volumes"},
		appenv.ResourceVolume:    {"volume", "rm"},
		appenv.ResourceNetwork:   {"network", "rm"},
	}
	for len(remaining) > 0 && ctx.Err() == nil {
		for _, resource := range remaining {
			_, _ = d(ctx, call{args: append(slices.Clone(remove[resource.Kind]), resource.ID)})
		}
		again, err := d.owned(ctx, id, last)
		if err != nil {
			break // the previous, complete listing stands
		}
		if remaining = again; len(remaining) > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(stopPoll):
			}
		}
	}
	return remaining, true
}

func cleanupUnknown(id string) error {
	return problem("cleanup-unknown", "deletion is not confirmed; run 9l env reconcile "+id)
}

// cleanup deletes what carries a label of this environment, of the current or
// an earlier generation, and records the last thing the daemon confirmed. Recorded IDs are
// not deleted by themselves: everything this package creates is labelled, and
// an edited record must not select somebody else's resource. uncertain means
// that a create may still complete, so an empty listing proves nothing yet.
func (e *Engine) cleanup(ctx context.Context, docker docker, entry *entry, recipe appenv.Recipe, uncertain bool) (appenv.Environment, error) {
	current, err := entry.environment()
	if err != nil {
		return current, err
	}
	remaining, listed := docker.remove(ctx, current.ID, current.Generation)
	if uncertain && len(remaining) == 0 {
		listed = false
	}
	unknown := cleanupUnknown(current.ID)
	if !listed && current.State == appenv.StateStopped {
		return current, unknown // an unanswered query withdraws nothing
	}
	event := appenv.Event{Type: appenv.EventCleanup, Listed: listed}
	if listed {
		// A record holds no more; the state still says that something is left.
		event.Remaining = remaining[:min(len(remaining), maxResources)]
	}
	next, err := e.record(entry, recipe, event)
	if err != nil {
		return next, err
	}
	if next.State != appenv.StateStopped {
		return next, unknown
	}
	return next, nil
}

// Stop ends use at once and then deletes the environment's resources. It is
// idempotent. While another process starts the environment, Stop asks it to
// end and waits for it.
func (e *Engine) Stop(ctx context.Context, id string) (appenv.Environment, error) {
	entry, err := e.store.open(environmentsDir, id)
	if err != nil {
		return appenv.Environment{}, err
	}
	defer entry.close()
	// Another process can publish a generation with another recipe at any
	// time, so the recipe is read under the lock that orders the records.
	var recipe appenv.Recipe
	current, err := entry.update(func(current appenv.Environment) (appenv.Environment, error) {
		var err error
		if recipe, err = entry.recipe(current); err != nil {
			return current, err
		}
		return current.Apply(recipe, e.observed(current, appenv.Event{Type: appenv.EventStopRequested}))
	})
	if err != nil {
		return current, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(recipe.Limits.StopSeconds)*time.Second)
	defer cancel()
	lease, err := entry.lease(ctx)
	if err != nil {
		return current, err
	}
	defer lease.Close()
	return e.settle(ctx, entry)
}

func (e *Engine) open(id string) (*entry, appenv.Recipe, appenv.Environment, error) {
	entry, err := e.store.open(environmentsDir, id)
	if err != nil {
		return nil, appenv.Recipe{}, appenv.Environment{}, err
	}
	current, err := entry.environment()
	if err == nil {
		var recipe appenv.Recipe
		if recipe, err = entry.recipe(current); err == nil {
			return entry, recipe, current, nil
		}
	}
	entry.close()
	return nil, appenv.Recipe{}, current, err
}

// settle stops an environment whose lease the caller holds. It reads the
// record and its recipe itself: the generation can have changed while the
// caller waited for the lease, and cannot change any more.
func (e *Engine) settle(ctx context.Context, entry *entry) (appenv.Environment, error) {
	current, err := entry.environment()
	if err != nil {
		return current, err
	}
	recipe, err := entry.recipe(current)
	if err != nil {
		return current, err
	}
	if current.State == appenv.StateRequested || current.State == appenv.StateProvisioning {
		// Its process no longer holds the lease, so nobody will finish it.
		if current, err = e.record(entry, recipe, appenv.Event{Type: appenv.EventFailed, Reason: appenv.ReasonInterrupted}); err != nil {
			return current, err
		}
	}
	if !current.StopRequested {
		if current, err = e.record(entry, recipe, appenv.Event{Type: appenv.EventStopRequested}); err != nil {
			return current, err
		}
	}
	docker, err := e.connect(ctx)
	if err != nil {
		if current.State != appenv.StateStopped {
			current, _ = e.record(entry, recipe, appenv.Event{Type: appenv.EventCleanup})
		}
		return current, err
	}
	return e.cleanup(ctx, docker, entry, recipe, false)
}

// Status reads the record and reports whether a test run may borrow the
// environment now. It changes nothing.
func (e *Engine) Status(ctx context.Context, id string) (current appenv.Environment, usable, err error) {
	entry, recipe, current, err := e.open(id)
	if err != nil {
		return current, nil, err
	}
	defer entry.close()
	if usable := current.Usable(recipe, e.now()); usable != nil {
		return current, usable, nil
	}
	docker, err := e.connect(ctx)
	if err != nil {
		return current, err, nil
	}
	alive, err := docker.alive(ctx, current.Owner(), recipe)
	if err != nil {
		return current, problem("docker-unavailable", "the daemon does not answer"), nil
	}
	if !alive {
		return current, problem("not-running", "a service or endpoint is no longer running"), nil
	}
	return current, nil, nil
}

// alive reports whether every service and every forwarder still runs.
func (d docker) alive(ctx context.Context, owner string, recipe appenv.Recipe) (bool, error) {
	for role, want := range map[string]int{roleService: len(recipe.Services), roleForward: len(forwards(recipe))} {
		output, err := d.quick(ctx, "container", "ls", "--quiet", "--filter", "status=running",
			"--filter", "label="+environmentLabel+"="+owner, "--filter", "label="+roleLabel+"="+role)
		if err != nil {
			return false, err
		}
		if len(lines(output)) != want {
			return false, nil
		}
	}
	return true, nil
}

// Environments lists the stored records.
func (e *Engine) Environments() ([]appenv.Environment, error) {
	ids, err := e.store.list(environmentsDir)
	if err != nil {
		return nil, err
	}
	var all []appenv.Environment
	for _, id := range ids {
		entry, _, current, err := e.open(id)
		if err != nil {
			continue
		}
		entry.close()
		all = append(all, current)
	}
	return all, nil
}

// Reconciled is what Reconcile found for one environment or preparation.
type Reconciled struct {
	ID          string
	Preparation bool
	Environment appenv.Environment // zero for a preparation
	Err         error
}

// Reconcile brings records and the daemon together after a crash, an
// unconfirmed cleanup or an expiry. It leaves a usable environment alone, and
// one that another process works on. An empty id selects every record.
func (e *Engine) Reconcile(ctx context.Context, id string) ([]Reconciled, error) {
	ids := []string{id}
	if id == "" {
		var err error
		if ids, err = e.store.list(environmentsDir); err != nil {
			return nil, err
		}
	}
	var results []Reconciled
	for _, id := range ids {
		current, err := e.reconcile(ctx, id)
		results = append(results, Reconciled{ID: id, Environment: current, Err: err})
	}
	if id != "" {
		return results, nil
	}
	preparations, err := e.store.list(preparationsDir)
	if err != nil {
		return results, err
	}
	for _, id := range preparations {
		if _, err := e.preparation(id); err != nil {
			results = append(results, Reconciled{ID: id, Preparation: true, Err: e.unfinished(ctx, id)})
		}
	}
	return results, nil
}

func (e *Engine) reconcile(ctx context.Context, id string) (appenv.Environment, error) {
	entry, err := e.store.open(environmentsDir, id)
	if err != nil {
		return appenv.Environment{}, err
	}
	defer entry.close()
	lease, err := entry.leaseNow()
	if err != nil {
		return appenv.Environment{}, err
	}
	defer lease.Close()
	current, err := entry.environment()
	if errors.Is(err, errNoRecord) {
		return current, entry.remove() // no provider call was made
	}
	if err != nil {
		return current, err
	}
	recipe, err := entry.recipe(current)
	if err != nil {
		return current, err
	}
	docker, err := e.connect(ctx)
	if err != nil {
		return current, err
	}
	switch current.State {
	case appenv.StateReady:
		if current.Usable(recipe, e.now()) != nil {
			break // expired, or a stop was requested
		}
		alive, err := docker.alive(ctx, current.Owner(), recipe)
		if err != nil {
			return current, problem("docker-unavailable", "the daemon does not answer; nothing was changed")
		}
		if alive {
			if current.Generation == 1 {
				return current, nil
			}
			// Earlier generations were stopped, but a resource of theirs can
			// still appear. The usable generation is not touched.
			ctx, cancel := context.WithTimeout(ctx, time.Duration(recipe.Limits.StopSeconds)*time.Second)
			defer cancel()
			if remaining, listed := docker.remove(ctx, current.ID, current.Generation-1); !listed || len(remaining) > 0 {
				return current, cleanupUnknown(current.ID)
			}
			return current, nil
		}
		if current, err = e.record(entry, recipe, appenv.Event{Type: appenv.EventFailed, Reason: appenv.ReasonServiceUnhealthy}); err != nil {
			return current, err
		}
	case appenv.StateStopped:
		// Something that appeared after the confirmation withdraws it.
		late, err := docker.owned(ctx, current.ID, current.Generation)
		if err != nil {
			return current, problem("docker-unavailable", "the daemon does not answer; nothing was changed")
		}
		if len(late) == 0 {
			if e.now().Sub(current.UpdatedAt) > keepStopped {
				return current, entry.remove()
			}
			return current, nil
		}
		if current, err = e.record(entry, recipe, appenv.Event{Type: appenv.EventCleanup, Listed: true, Remaining: late[:min(len(late), maxResources)]}); err != nil {
			return current, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(recipe.Limits.StopSeconds)*time.Second)
	defer cancel()
	return e.settle(ctx, entry)
}

// unfinished removes the images of a build that was cut off, and its entry
// once no image can be expected any more.
func (e *Engine) unfinished(ctx context.Context, id string) error {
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
	if _, err := e.preparation(id); err == nil {
		return nil // finished meanwhile
	}
	return e.forget(ctx, entry)
}
