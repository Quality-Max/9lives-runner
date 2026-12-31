package appenv

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestApprovalBindsEveryIdentity(t *testing.T) {
	recipe, inputs, approval, _, _ := kitStart(t, local)
	other := strings.Repeat("e", 64)
	for name, edit := range map[string]func(*Inputs){
		"engine":                        func(i *Inputs) { i.Engine = "0.12.2" },
		"platform":                      func(i *Inputs) { i.Platform = "linux/amd64" },
		"commit":                        func(i *Inputs) { i.Commit = strings.Repeat("d", 40) },
		"recipe":                        func(i *Inputs) { i.Recipe.SHA256 = other },
		"context:app":                   func(i *Inputs) { i.Contexts[0].SHA256 = other },
		"file:app/package-lock.json":    func(i *Inputs) { i.Files[2].SHA256 = other },
		"file:app/fixtures/seed-ü.json": func(i *Inputs) { i.Files = slices.Delete(i.Files, 1, 2) },
		"image:app":                     func(i *Inputs) { i.Images[1].Reference = "node:24@sha256:" + other },
		"uncommitted:app/extra.js":      func(i *Inputs) { i.Uncommitted = []Uncommitted{{"app/extra.js", ChangeAdded, other}} },
		"order":                         func(i *Inputs) { slices.Reverse(i.Images) },
	} {
		t.Run(name, func(t *testing.T) {
			current := kitInputs(recipe)
			edit(&current)
			err := approval.Authorize(current, local, kitTime)
			if code(err) != "approval-stale" || !strings.HasSuffix(err.Error(), " at "+name) {
				t.Fatalf("got %v", err)
			}
		})
	}
	if err := approval.Authorize(inputs, local, kitTime); err != nil {
		t.Fatal(err)
	}
	// A new identity field must be covered by the cases above.
	if fields := reflect.TypeFor[Inputs]().NumField(); fields != 9 {
		t.Fatalf("Inputs has %d fields; extend this test and Changes", fields)
	}
}

func TestApprovalTargetAndTime(t *testing.T) {
	hosted := Target{Provider: "e2b", Tenant: "team-1"}
	_, inputs, approval, _, _ := kitStart(t, hosted)
	for _, test := range []struct {
		name   string
		target Target
		at     time.Time
		code   string
	}{
		{"same target", hosted, kitTime, ""},
		{"another tenant", Target{"e2b", "team-2"}, kitTime, "approval-target"},
		{"another provider", Target{"other", "team-1"}, kitTime, "approval-target"},
		{"local", local, kitTime, "approval-target"},
		{"last moment", hosted, kitTime.Add(time.Hour - time.Second), ""},
		{"expired", hosted, kitTime.Add(time.Hour), "approval-expired"},
		{"before the approval", hosted, kitTime.Add(-time.Second), "approval-expired"},
	} {
		if err := approval.Authorize(inputs, test.target, test.at); code(err) != test.code {
			t.Errorf("%s: got %v, want %q", test.name, err, test.code)
		}
	}
	for name, target := range map[string]Target{"hosted without a tenant": {"e2b", ""}, "local with a tenant": {ProviderLocal, "team-1"}, "invalid provider": {"E2B!", "team-1"}, "invalid tenant": {"e2b", "../team"}} {
		if _, err := Approve(inputs, target, kitTime, time.Hour); code(err) != "invalid-target" {
			t.Errorf("%s: got %v", name, err)
		}
	}
	for _, validFor := range []time.Duration{0, -time.Hour, 31 * 24 * time.Hour} {
		if _, err := Approve(inputs, local, kitTime, validFor); code(err) != "invalid-time" {
			t.Errorf("%s: got %v", validFor, err)
		}
	}
	dirty := inputs
	dirty.Uncommitted = []Uncommitted{{"app/extra.js", ChangeAdded, strings.Repeat("e", 64)}}
	if _, err := Approve(dirty, local, kitTime, time.Hour); err != nil {
		t.Error(err)
	}
	if _, err := Approve(dirty, hosted, kitTime, time.Hour); code(err) != "uncommitted-input" {
		t.Errorf("hosted approval of uncommitted inputs: %v", err)
	}
}

func TestStoredRecordsRejectEdits(t *testing.T) {
	_, _, approval, preparation, _ := kitStart(t, local)
	raw, err := json.Marshal(approval)
	if err != nil {
		t.Fatal(err)
	}
	if stored, err := ParseApproval(raw); err != nil || !reflect.DeepEqual(stored, approval) || stored.Digest() != approval.Digest() {
		t.Fatalf("stored approval differs: %v", err)
	}
	for name, test := range map[string]struct{ old, new, code string }{
		"changed input":  {`"engine":"0.12.1"`, `"engine":"0.12.2"`, "digest-mismatch"},
		"unknown member": {`"target":`, `"note":"x","target":`, "invalid-schema"},
		"newer version":  {`{"version":1,"target"`, `{"version":2,"target"`, "unsupported-version"},
		"newer inputs":   {`"inputs":{"version":1`, `"inputs":{"version":2`, "unsupported-version"},
		"longer expiry":  {`"expiresAt":"2026-12-01`, `"expiresAt":"2027-12-01`, "invalid-time"},
	} {
		edited := strings.Replace(string(raw), test.old, test.new, 1)
		if edited == string(raw) {
			t.Fatalf("%s: edit did not apply", name)
		}
		if _, err := ParseApproval([]byte(edited)); code(err) != test.code {
			t.Errorf("%s: got %v, want %q", name, err, test.code)
		}
	}
	raw, err = json.Marshal(preparation)
	if err != nil {
		t.Fatal(err)
	}
	if stored, err := ParsePreparation(raw); err != nil || !reflect.DeepEqual(stored, preparation) {
		t.Fatalf("stored preparation differs: %v", err)
	}
	if _, err := ParsePreparation([]byte(strings.Replace(string(raw), "sha256:"+strings.Repeat("9", 64), "shop:latest", 1))); code(err) != "artifact-not-pinned" {
		t.Errorf("artifact by tag: %v", err)
	}
	if _, err := ParseApproval(make([]byte, maxRecordBytes+1)); code(err) != "too-large" {
		t.Errorf("oversized record: %v", err)
	}
}

func TestPreparationMustMatchApprovedServices(t *testing.T) {
	recipe, inputs, approval, preparation, _ := kitStart(t, local)
	good := kitArtifacts()
	for name, artifacts := range map[string][]Artifact{
		"missing service":     good[:1],
		"unknown service":     append(slices.Clone(good), Artifact{"cache", good[0].Digest}),
		"other pinned digest": {{"db", "sha256:" + strings.Repeat("7", 64)}, good[1]},
	} {
		if _, err := Prepared(approval, inputs, local, artifacts, kitTime); code(err) != "artifact-mismatch" {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if _, err := Prepared(approval, inputs, local, append(slices.Clone(good), good[0]), kitTime); code(err) != "invalid-name" {
		t.Errorf("duplicate service: got %v", err)
	}
	if _, err := Prepared(approval, inputs, local, good, kitTime.Add(2*time.Hour)); code(err) != "approval-expired" {
		t.Errorf("build after expiry: got %v", err)
	}

	// A preparation cannot move to a later approval of the same inputs.
	renewed, err := Approve(inputs, local, kitTime.Add(time.Minute), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Start(recipe, inputs, renewed, preparation, local, kitTime.Add(time.Minute)); code(err) != "preparation-stale" {
		t.Errorf("preparation under another approval: got %v", err)
	}
	unparsed := recipe
	unparsed.digest = ""
	if _, err := Start(unparsed, inputs, approval, preparation, local, kitTime); code(err) != "recipe-changed" {
		t.Errorf("recipe that was not parsed: got %v", err)
	}
	changed := kitInputs(recipe)
	changed.Commit = strings.Repeat("d", 40)
	if _, err := Start(recipe, changed, approval, preparation, local, kitTime); code(err) != "approval-stale" {
		t.Errorf("source changed between prepare and start: got %v", err)
	}
}

func TestGenerationsAreUniqueAndSequential(t *testing.T) {
	recipe, inputs, approval, preparation, first := kitStart(t, local)
	second, err := Start(recipe, inputs, approval, preparation, local, kitTime)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == second.ID || first.Owner() == second.Owner() {
		t.Fatal("two environments share an identity")
	}
	apply := func(e Environment, event Event) Environment {
		t.Helper()
		event.Environment, event.Generation, event.At = e.ID, e.Generation, kitTime.Add(time.Second)
		next, err := e.Apply(recipe, event)
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
	restart := func(e Environment) (Environment, error) {
		return e.Restart(recipe, inputs, approval, preparation, kitTime.Add(time.Minute))
	}
	running := apply(apply(first, Event{Type: EventProvisioning}), Event{Type: EventResource, Resource: &Resource{ResourceContainer, "ctr-1"}})
	unknown := apply(apply(running, Event{Type: EventStopRequested}), Event{Type: EventCleanup})
	for _, e := range []Environment{first, running, unknown} {
		if _, err := restart(e); code(err) != "invalid-transition" {
			t.Errorf("restart from %s: got %v", e.State, err)
		}
	}
	next, err := restart(apply(unknown, Event{Type: EventCleanup, Listed: true}))
	if err != nil {
		t.Fatal(err)
	}
	if next.ID != first.ID || next.Generation != 2 || next.State != StateRequested || next.Owner() == first.Owner() {
		t.Fatalf("restart: generation=%d state=%s", next.Generation, next.State)
	}
	late := Event{Type: EventProvisioning, Environment: first.ID, Generation: 1, At: kitTime.Add(2 * time.Minute)}
	if _, err := next.Apply(recipe, late); code(err) != "foreign-event" {
		t.Errorf("event of the previous generation: got %v", err)
	}
}

func TestUsableEndsWithStopAndLifetime(t *testing.T) {
	recipe, _, _, _, e := kitStart(t, local)
	at := kitTime
	for _, event := range []Event{
		{Type: EventProvisioning}, {Type: EventResource, Resource: &Resource{ResourceContainer, "ctr-1"}},
		{Type: EventReady, Endpoints: []EndpointOrigin{{"web", "http://127.0.0.1:41000"}}, Readiness: kitReadiness()},
	} {
		if err := e.Usable(recipe, at); code(err) != "not-ready" {
			t.Fatalf("while %s: %v", e.State, err)
		}
		event.Environment, event.Generation, event.At = e.ID, 1, at
		var err error
		if e, err = e.Apply(recipe, event); err != nil {
			t.Fatal(err)
		}
	}
	for at, want := range map[time.Time]string{at: "", e.ExpiresAt.Add(-time.Second): "", e.ExpiresAt: "expired", at.Add(-time.Second): "expired"} {
		if err := e.Usable(recipe, at); code(err) != want {
			t.Errorf("at %s: got %v, want %q", at, err, want)
		}
	}
	stopping, err := e.Apply(recipe, Event{Type: EventStopRequested, Environment: e.ID, Generation: 1, At: at})
	if err != nil || stopping.State != StateReady || code(stopping.Usable(recipe, at)) != "stop-requested" {
		t.Fatalf("a stop request must end borrowing before cleanup: %v %v", stopping.State, err)
	}
}

func TestHostedEndpointsRequireTLS(t *testing.T) {
	recipe, _, _, _, e := kitStart(t, Target{"e2b", "team-1"})
	for _, event := range []Event{{Type: EventProvisioning}, {Type: EventResource, Resource: &Resource{ResourceSandbox, "sbx-1"}}} {
		event.Environment, event.Generation, event.At = e.ID, 1, kitTime
		var err error
		if e, err = e.Apply(recipe, event); err != nil {
			t.Fatal(err)
		}
	}
	for origin, want := range map[string]string{"https://3000-sbx.example.com": "", "http://3000-sbx.example.com": "invalid-origin", "https://localhost:3000": "invalid-origin", "https://user@sbx.example.com": "invalid-origin", "https://sbx.example.com/?token=x": "invalid-origin"} {
		_, err := e.Apply(recipe, Event{Type: EventReady, Environment: e.ID, Generation: 1, At: kitTime, Endpoints: []EndpointOrigin{{"web", origin}}, Readiness: kitReadiness()})
		if code(err) != want {
			t.Errorf("got %v, want %q", err, want)
		}
	}
}

func TestStoredEnvironmentCannotClaimMoreThanItsEvidence(t *testing.T) {
	_, _, _, _, e := kitStart(t, local)
	for name, edit := range map[string]func(*Environment){
		"ready without readiness":   func(e *Environment) { e.State = StateReady },
		"stopped without a request": func(e *Environment) { e.State = StateStopped },
		"stopped with resources": func(e *Environment) {
			e.State, e.StopRequested, e.Resources = StateStopped, true, []Resource{{ResourceContainer, "ctr-1"}}
		},
		"failed without a reason": func(e *Environment) { e.State = StateFailed },
	} {
		edited := e
		edit(&edited)
		raw, err := json.Marshal(edited)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ParseEnvironment(raw); code(err) != "invalid-state" {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
