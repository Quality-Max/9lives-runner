package appenv

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/contracttest"
)

// The compatibility kit in testdata/app-environment is data only, so another
// implementation of the contract can run the same cases.
func kitPath(name string) string {
	return filepath.Join(contracttest.RunnerRoot(), "testdata", "app-environment", name)
}

func readKit(t *testing.T, name string, target any) []byte {
	t.Helper()
	raw, err := os.ReadFile(kitPath(name))
	if err != nil {
		t.Fatal(err)
	}
	if target != nil {
		if err := json.Unmarshal(raw, target); err != nil {
			t.Fatal(err)
		}
	}
	return raw
}

type kitCase struct {
	Name        string         `json:"name"`
	Set         map[string]any `json:"set"`
	Remove      []string       `json:"remove"`
	Raw         *string        `json:"raw"`
	Code        string         `json:"code"`
	SchemaValid *bool          `json:"schemaValid"`
}

// document applies removals and then replacements to a copy of the base.
func (c kitCase) document(t *testing.T, base []byte) []byte {
	t.Helper()
	if c.Raw != nil {
		return []byte(*c.Raw)
	}
	var document any
	if err := json.Unmarshal(base, &document); err != nil {
		t.Fatal(err)
	}
	for _, pointer := range c.Remove {
		document = edit(t, document, strings.Split(pointer, "/")[1:], nil, true)
	}
	for pointer, value := range c.Set {
		document = edit(t, document, strings.Split(pointer, "/")[1:], value, false)
	}
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func edit(t *testing.T, node any, path []string, value any, remove bool) any {
	t.Helper()
	last := len(path) == 1
	switch node := node.(type) {
	case map[string]any:
		if _, ok := node[path[0]]; !ok && (remove || !last) {
			t.Fatalf("kit pointer names no member %q", path[0])
		}
		switch {
		case last && remove:
			delete(node, path[0])
		case last:
			node[path[0]] = value
		default:
			node[path[0]] = edit(t, node[path[0]], path[1:], value, remove)
		}
		return node
	case []any:
		index, err := strconv.Atoi(path[0])
		if err != nil || index < 0 || index > len(node) || (index == len(node) && (remove || !last)) {
			t.Fatalf("kit pointer names no item %q", path[0])
		}
		switch {
		case last && remove:
			return append(node[:index:index], node[index+1:]...)
		case last && index == len(node):
			return append(node, value)
		case last:
			node[index] = value
		default:
			node[index] = edit(t, node[index], path[1:], value, remove)
		}
		return node
	}
	t.Fatalf("kit pointer enters a scalar at %q", path[0])
	return nil
}

func code(err error) string {
	if err == nil {
		return ""
	}
	var rejection *Error
	if errors.As(err, &rejection) {
		return rejection.Code
	}
	return "untyped: " + err.Error()
}

func kitCases(t *testing.T, name string) ([]byte, []kitCase) {
	t.Helper()
	var kit struct {
		Base  string    `json:"base"`
		Cases []kitCase `json:"cases"`
	}
	readKit(t, name, &kit)
	if len(kit.Cases) == 0 {
		t.Fatal("no cases")
	}
	return readKit(t, kit.Base, nil), kit.Cases
}

func TestKitRecipes(t *testing.T) {
	base, cases := kitCases(t, "recipe-cases.json")
	recipe, err := ParseRecipe(base)
	if err != nil {
		t.Fatal(err)
	}
	if recipe.SHA256() != sha256Of(base) {
		t.Fatal("recipe digest is not that of its bytes")
	}
	order, err := recipe.StartOrder()
	if err != nil || strings.Join(order, " ") != "db migrate seed app" {
		t.Fatalf("order=%v err=%v", order, err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			_, err := ParseRecipe(c.document(t, base))
			if code(err) != c.Code {
				t.Fatalf("got %v, want %q", err, c.Code)
			}
			if err != nil && strings.Contains(err.Error(), "example-only") {
				t.Fatal("the rejection repeats a rejected credential")
			}
		})
	}
}

func TestKitCompose(t *testing.T) {
	base, cases := kitCases(t, "compose-cases.json")
	if err := CheckCompose(base); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			if err := CheckCompose(c.document(t, base)); code(err) != c.Code {
				t.Fatalf("got %v, want %q", err, c.Code)
			}
		})
	}
}

func TestKitDockerfiles(t *testing.T) {
	var kit struct {
		Cases []struct {
			Name, Dockerfile, Target, Code string
			Images                         []string
		}
	}
	readKit(t, "dockerfile-cases.json", &kit)
	for _, c := range kit.Cases {
		t.Run(c.Name, func(t *testing.T) {
			images, err := dockerImages([]byte(c.Dockerfile), c.Target, "Dockerfile")
			if code(err) != c.Code || !reflect.DeepEqual(images, c.Images) {
				t.Fatalf("images=%v err=%v, want %q %v", images, err, c.Code, c.Images)
			}
		})
	}
	if len(kit.Cases) == 0 {
		t.Fatal("no cases")
	}
}

var kitTime = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// kitInputs is a complete capture of the kit recipe with synthetic digests.
func kitInputs(recipe Recipe) Inputs {
	digit := func(d string) string { return strings.Repeat(d, 64) }
	return Inputs{
		Version: InputsVersion, Engine: "0.12.1", Platform: "linux/arm64", Commit: strings.Repeat("c", 40),
		Recipe:   RecipeIdentity{"app-environment.json", recipe.SHA256()},
		Contexts: []ContextIdentity{{"app", "app", 3, 120, digit("1")}},
		Files: []FileIdentity{{"app/Dockerfile", FileDockerfile, digit("2")}, {"app/fixtures/seed-ü.json", FileFixture, digit("3")},
			{"app/package-lock.json", FileLockfile, digit("4")}, {"tests/signed-in.spec.ts", FileSmoke, digit("5")}},
		Images: []ImageIdentity{{"db", ImageService, "docker.io/library/postgres:17@sha256:" + digit("a")}, {"app", ImageBase, "node:24@sha256:" + digit("b")}},

		Uncommitted: []Uncommitted{},
	}
}

func kitArtifacts() []Artifact {
	return []Artifact{{"db", "sha256:" + strings.Repeat("a", 64)}, {"app", "sha256:" + strings.Repeat("9", 64)}}
}

func kitStart(t *testing.T, target Target) (Recipe, Inputs, Approval, Preparation, Environment) {
	t.Helper()
	recipe, err := ParseRecipe(readKit(t, "recipe.json", nil))
	if err != nil {
		t.Fatal(err)
	}
	inputs := kitInputs(recipe)
	approval, err := Approve(inputs, target, kitTime, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	preparation, err := Prepared(approval, inputs, target, kitArtifacts(), kitTime)
	if err != nil {
		t.Fatal(err)
	}
	environment, err := Start(recipe, inputs, approval, preparation, target, kitTime)
	if err != nil {
		t.Fatal(err)
	}
	return recipe, inputs, approval, preparation, environment
}

var local = Target{Provider: ProviderLocal}

type kitEvent struct {
	Event
	At          *int    `json:"at"`
	Environment *string `json:"environment"`
	Generation  *int    `json:"generation"`
}

func TestKitLifecycle(t *testing.T) {
	var kit struct {
		Cases []struct {
			Name      string
			Events    []kitEvent
			State     State
			Code      string
			Resources []Resource
		}
	}
	readKit(t, "lifecycle-cases.json", &kit)
	if len(kit.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range kit.Cases {
		t.Run(c.Name, func(t *testing.T) {
			recipe, _, _, _, environment := kitStart(t, local)
			for i, step := range c.Events {
				event := step.Event
				event.Environment, event.Generation, event.At = environment.ID, environment.Generation, kitTime.Add(time.Duration(i+1)*time.Second)
				if step.At != nil {
					event.At = kitTime.Add(time.Duration(*step.At) * time.Second)
				}
				if step.Environment != nil {
					event.Environment = *step.Environment
				}
				if step.Generation != nil {
					event.Generation = *step.Generation
				}
				before := environment
				next, err := environment.Apply(recipe, event)
				want := ""
				if i == len(c.Events)-1 {
					want = c.Code
				}
				if code(err) != want {
					t.Fatalf("event %d: got %v, want %q", i, err, want)
				}
				if err != nil && !reflect.DeepEqual(next, before) {
					t.Fatal("a refused event changed the record")
				}
				// A record survives storage exactly, whatever its state.
				raw, err := json.Marshal(next)
				if err != nil {
					t.Fatal(err)
				}
				stored, err := ParseEnvironment(raw)
				if err != nil || !reflect.DeepEqual(stored, next) {
					t.Fatalf("event %d: stored record differs: %v", i, err)
				}
				environment = next
			}
			if environment.State != c.State || (c.Resources != nil && !reflect.DeepEqual(environment.Resources, c.Resources)) {
				t.Fatalf("state=%s resources=%v", environment.State, environment.Resources)
			}
		})
	}
}

// TestPublishedSchemasAndDigestsWithPython checks the kit with an independent
// JSON Schema validator and recomputes every digest without Go.
func TestPublishedSchemasAndDigestsWithPython(t *testing.T) {
	python := contracttest.Python(t, "jsonschema")
	recipe, _, approval, preparation, environment := kitStart(t, local)
	environments := []Environment{environment}
	for _, event := range []Event{
		{Type: EventProvisioning}, {Type: EventResource, Resource: &Resource{ResourceSandbox, "sandbox-1"}},
		{Type: EventReady, Endpoints: []EndpointOrigin{{"web", "http://127.0.0.1:41000"}}, Readiness: kitReadiness()},
	} {
		event.Environment, event.Generation, event.At = environment.ID, 1, kitTime
		next, err := environment.Apply(recipe, event)
		if err != nil {
			t.Fatal(err)
		}
		environment = next
		environments = append(environments, next)
	}
	type sample struct {
		Name, Schema string
		Raw          string
		Valid        bool
	}
	var samples []sample
	add := func(name, schema string, value any, valid bool) {
		raw, ok := value.([]byte)
		if !ok {
			var err error
			if raw, err = json.Marshal(value); err != nil {
				t.Fatal(err)
			}
		}
		samples = append(samples, sample{name, schema, string(raw), valid})
	}
	base, cases := kitCases(t, "recipe-cases.json")
	add("recipe", "app-environment-recipe", base, true)
	for _, c := range cases {
		if c.SchemaValid == nil || (*c.SchemaValid == false && c.Code == "") {
			t.Fatalf("%s: schemaValid is missing or contradicts the code", c.Name)
		}
		if c.Raw == nil { // duplicate members are not visible to a schema
			add(c.Name, "app-environment-recipe", c.document(t, base), *c.SchemaValid)
		}
	}
	add("approval", "app-environment-approval", approval, true)
	add("preparation", "app-environment-preparation", preparation, true)
	for _, e := range environments {
		add("environment "+string(e.State), "app-environment", e, true)
	}
	add("approval as a preparation", "app-environment-preparation", approval, false)
	payload, err := json.Marshal(map[string]any{
		"samples": samples,
		"digests": []map[string]any{
			{"domain": inputsDomain, "record": approval.Inputs, "sha256": approval.InputsSHA256},
			{"domain": approvalDomain, "record": approval, "sha256": preparation.ApprovalSHA256},
			{"domain": preparationDomain, "record": preparation, "sha256": environment.PreparationSHA256},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// A Windows pipe can default to a legacy code page. Exercise that case
	// everywhere with the non-ASCII fixture name in kitInputs. The wire
	// format is UTF-8 regardless of the console's encoding.
	t.Setenv("PYTHONIOENCODING", "cp1252")
	command := exec.Command(python, "-c", `import hashlib,json,sys,jsonschema
from pathlib import Path
data=json.load(sys.stdin.buffer)
for s in data["samples"]:
    schema=json.loads((Path(sys.argv[1])/"docs/contracts"/(s["Schema"]+".schema.json")).read_text(encoding="utf-8"))
    jsonschema.Draft202012Validator.check_schema(schema)
    valid=jsonschema.Draft202012Validator(schema,format_checker=jsonschema.FormatChecker()).is_valid(json.loads(s["Raw"]))
    if valid!=s["Valid"]: sys.exit("schema disagrees: "+s["Name"])
for d in data["digests"]:
    text=json.dumps(d["record"],sort_keys=True,separators=(",",":"),ensure_ascii=False)
    if hashlib.sha256((d["domain"]+"\n"+text).encode()).hexdigest()!=d["sha256"]: sys.exit("digest disagrees: "+d["domain"])
`, contracttest.RunnerRoot())
	command.Stdin = strings.NewReader(string(payload))
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
}

func kitReadiness() *Readiness {
	return &Readiness{Services: []string{"app", "db"}, Steps: []string{"seed", "migrate"}, Smoke: SmokeEvidence{"run-1", strings.Repeat("d", 64), "passed", 1}}
}
