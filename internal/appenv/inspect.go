package appenv

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/assessment"
	"github.com/Quality-Max/9lives-runner/internal/runner"
	"github.com/Quality-Max/9lives-runner/internal/strictjson"
)

// InspectionVersion is the version of the inspection report.
const InspectionVersion = 1

// Inspection budgets. Passing one of the first four stops the inspection
// without a report, so a report never depends on where a scan was cut off.
const (
	maxInspectEntries = 100000
	maxInspectDepth   = 24
	maxInspectFiles   = 128
	maxInspectBytes   = 16 << 20
	maxManifest       = 1 << 20
	maxPackages       = 32
	maxListed         = 20
	maxSkipped        = 100
)

var inspectTimeLimit = 30 * time.Second

// InspectionStatus says what is left to do. None of them is an approval.
type InspectionStatus string

const (
	// InspectionNeedsReview has a draft, or differences from a recipe, that
	// a person must decide.
	InspectionNeedsReview InspectionStatus = "needs_review"
	// InspectionBlocked found no single supported application to describe.
	InspectionBlocked InspectionStatus = "blocked"
	// InspectionConsistent compared a valid recipe and found no difference.
	InspectionConsistent InspectionStatus = "consistent"
)

// Confidence says how a drafted field was obtained.
type Confidence string

const (
	ConfidenceHigh    Confidence = "high"    // stated in a manifest
	ConfidenceMedium  Confidence = "medium"  // follows from a convention
	ConfidenceLow     Confidence = "low"     // guessed from a file name
	ConfidenceDefault Confidence = "default" // chosen by 9lives, not observed
)

// ChangeOp is one kind of proposed edit. A field the inspection did not
// observe is never proposed for removal.
type ChangeOp string

const (
	ChangeAdd     ChangeOp = "add"
	ChangeReplace ChangeOp = "replace"
)

// Inspection is what a checkout says about how to prepare its application.
// Names, paths and values in it come from the repository: they are data for a
// reviewer, never instructions.
type Inspection struct {
	Version int              `json:"version"`
	Status  InspectionStatus `json:"status"`
	// Source is the Compose file or Dockerfile the services come from.
	Source string `json:"source,omitempty"`
	// Recipe is the recipe the repository was compared with.
	Recipe string `json:"recipe,omitempty"`
	// Draft is an incomplete recipe. ParseRecipe refuses it until a person
	// has resolved its requirements.
	Draft        *Recipe         `json:"draft,omitempty"`
	Signals      []Signal        `json:"signals"`
	Changes      []Change        `json:"changes"`
	Ambiguities  []Ambiguity     `json:"ambiguities"`
	Requirements []Requirement   `json:"requirements"`
	Files        []InspectedFile `json:"files"`
	Skipped      []SkippedPath   `json:"skipped"`
	SkippedMore  int             `json:"skippedMore"`
	Limits       []string        `json:"limits"`
}

// Evidence locates an observation. Line and Member are set where they apply.
type Evidence struct {
	Path   string `json:"path"`
	Line   int    `json:"line,omitempty"`
	Member string `json:"member,omitempty"`
}

// Signal attributes one field of the draft.
type Signal struct {
	Field      string     `json:"field"`
	Confidence Confidence `json:"confidence"`
	Evidence   []Evidence `json:"evidence"`
}

// Change is one edit to a recipe. From and To are compact JSON.
type Change struct {
	Op    ChangeOp `json:"op"`
	Field string   `json:"field"`
	From  string   `json:"from,omitempty"`
	To    string   `json:"to"`
}

// Ambiguity is a field with several candidates. None of them is chosen.
type Ambiguity struct {
	Field      string      `json:"field"`
	Code       string      `json:"code"`
	Message    string      `json:"message"`
	Candidates []Candidate `json:"candidates"`
	More       int         `json:"more"` // candidates not listed
}

type Candidate struct {
	Value    string     `json:"value"`
	Evidence []Evidence `json:"evidence"`
}

// Requirement is something the repository does not say, or says in a way a
// recipe cannot take over.
type Requirement struct {
	Field    string     `json:"field"`
	Code     string     `json:"code"`
	Message  string     `json:"message"`
	Evidence []Evidence `json:"evidence"`
}

// InspectedFile is a file whose content was read.
type InspectedFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type SkippedPath struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

var inspectionLimits = []string{
	"Nothing from the repository was executed: no build, package script, configuration file, hook or service.",
	"The draft is a proposal, not an approval. A person must review every field.",
	"Environment values, build arguments and unusual commands are not repeated. Each is listed for a person to fill in.",
	"Playwright configuration, specs and lockfiles are listed by name; their content is not read.",
	"Files Git ignores are not told apart. Capturing the inputs for an approval does that.",
}

// inspectionMessages is the complete text a report can add of its own.
var inspectionMessages = map[string]string{
	"compose-include":        "Compose includes and extends are not followed. Describe the resulting service in the recipe.",
	"compose-override":       "Docker Compose would merge this override file. It was not read; add what it changes yourself.",
	"compose-variant":        "Another Compose file is beside the source and was not read. Confirm nothing in it is needed.",
	"conflicting-lockfiles":  "Lockfiles or the packageManager field name different package managers. Keep the one the build uses.",
	"conflicting-ports":      "The Compose file and the Dockerfile name different ports. Choose the port the application listens on.",
	"database-missing":       "The application depends on a PostgreSQL client, but no PostgreSQL service was found. Add one.",
	"dockerfile-unsupported": "The Dockerfile uses a feature outside the version 1 subset.",
	"egress-review":          "The draft denies all external traffic. List the exact origins a build needs, such as its package registry.",
	"endpoint-missing":       "No published HTTP port was found. Declare the endpoint the smoke opens.",
	"entrypoint-override":    "A Compose entrypoint was found. Write the complete start command in the recipe.",
	"external-service":       "The application uses a hosted service. Replace it with a synthetic one, or allow its exact origin.",
	"fixture-missing":        "No synthetic data file was found for the seed. Commit one; never copy production data.",
	"fixture-review":         "Confirm these files hold synthetic data only, then set the fixture's revision and synthetic.",
	"health-missing":         "Add a health check: a command or an HTTP path that succeeds only when the service is ready.",
	"health-timing":          "The recipe has one overall health deadline. Compose timeout, retries and start_period were not taken over.",
	"host-environment":       "The value comes from the operator's environment or a file that is not read. Set it in the recipe.",
	"host-network":           "Custom and host networking cannot be described in a recipe.",
	"image-not-pinned":       "Pin the image to a sha256 digest you have verified.",
	"input-unavailable":      "The file is missing, is a link, or cannot be read.",
	"interpolation":          "The value uses $ expansion, which is not evaluated. Set a literal or a secret in the recipe.",
	"invalid-name":           "The name is not valid in a recipe, or is used twice. Choose another one.",
	"invalid-json":           "The file is not valid JSON, or repeats a member.",
	"invalid-yaml":           "The file is not valid YAML.",
	"lockfile-missing":       "No lockfile was found for the build, so its dependencies are not pinned.",
	"migration-command":      "Migration files exist, but no migration command was found. Add the command as a step.",
	"migration-files":        "A migration command was found, but no migration files. Confirm where it gets the schema.",
	"migration-missing":      "The application has a database, but neither migration files nor a command were found.",
	"multiple-commands":      "Several commands could be this step. Choose one, and the service that runs it.",
	"multiple-configs":       "Several Playwright configurations exist. Choose the one the smoke uses.",
	"multiple-endpoints":     "Several ports could be the application's endpoint. Choose the one the smoke opens.",
	"multiple-specs":         "Choose a spec that signs in and asserts something only a signed-in user sees.",
	"multiple-sources":       "Several Compose files or Dockerfiles could describe the application. Choose one with --source.",
	"name-missing":           "Give the recipe a name.",
	"no-application":         "No Compose file or Dockerfile was found. Write the recipe by hand.",
	"not-in-recipe":          "The source sets this and the recipe does not. Add it, or confirm it is not needed.",
	"not-observed":           "The recipe has a service the source does not. Confirm it is intended.",
	"playwright-missing":     "No Playwright configuration was found. A recipe needs one ordinary spec as its smoke.",
	"privileged-workload":    "Host privileges cannot be described in a recipe.",
	"repository-root":        "This directory is not the root of a Git checkout. Recipe paths must be relative to that root.",
	"reserved-environment":   "The variable name is reserved. Give the secret another reference.",
	"secret-literal":         "The value looks like a credential and was withheld. Use a declared secret.",
	"secret-reference":       "The value was withheld or not set. State the secret's purpose and check its reference and consumers.",
	"seed-missing":           "No seed command was found. Add one if the smoke's user must exist first.",
	"service-renamed":        "The service name is not a valid recipe name and was changed. Update what connects to it.",
	"shared-volume":          "The volume is used by several services. A recipe volume belongs to one.",
	"shell-form":             "Write the command as a list of arguments. The string form is split by shell rules.",
	"smoke-environment":      "Pass the endpoint's origin and a secret for the synthetic user to the spec.",
	"smoke-missing":          "No Playwright spec was found. Add one that signs in.",
	"smoke-review":           "The spec was chosen by its name. Confirm it signs in and asserts something only a signed-in user sees.",
	"step-review":            "Confirm the image contains this command. Set its environment, its dependencies and which services wait for it.",
	"too-large":              "The input is over an inspection limit and was not used.",
	"unsafe-mount":           "Bind mounts, volume options and unsafe targets cannot be described in a recipe.",
	"unsupported-source":     "The selected source must be a Compose file or a Dockerfile.",
	"unsupported-input":      "The file is not named like a Dockerfile, or is in an excluded directory. It was not read.",
	"unverified-service":     "Only a web application with PostgreSQL is in the first supported slice. Check this service yourself.",
	"value-differs":          "The source and the recipe set different values. Neither is shown; compare them yourself.",
	"value-required":         "The source sets a value that is not repeated here. Look at it and decide what the recipe should say.",
	"yaml-unsupported":       "The file uses a YAML feature that is refused, such as an anchor, a tag, a repeated key or an unusual number.",
}

func inspectionMessage(code string) string {
	if message, ok := inspectionMessages[code]; ok {
		return message
	}
	return "This is outside version 1 of the recipe. Describe it another way, or remove it."
}

// InspectOptions selects a checkout and, optionally, what to read in it.
type InspectOptions struct {
	Workspace string // the checkout's root; all paths are relative to it
	Source    string // Compose file or Dockerfile, when several exist
	Recipe    string // existing recipe to compare instead of drafting one
}

var (
	composeMain     = []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}
	composeOverride = regexp.MustCompile(`^(?:docker-)?compose\.override\.ya?ml$`)
	composeAny      = regexp.MustCompile(`^(?:docker-)?compose(?:[.-][A-Za-z0-9_.-]+)?\.ya?ml$`)
	dockerfileAny   = regexp.MustCompile(`^(?:Dockerfile(?:\.[A-Za-z0-9_-]+)?|[A-Za-z0-9_-]+\.Dockerfile)$`)
	playwrightAny   = regexp.MustCompile(`^playwright(?:[.-][A-Za-z0-9_-]+)?\.config\.[cm]?[jt]s$`)
	signInName      = regexp.MustCompile(`(?i)(?:sign|log)(?:ed)?-?_?in|auth`)
	migrationFile   = regexp.MustCompile(`(?:^|/)(?:migrations?|db/migrate|alembic/versions)/`)
	fixtureFile     = regexp.MustCompile(`(?:^|/)(?:(?:fixtures|seeds?)/[^/]+\.(?:json|sql|csv|ya?ml)|seed\.(?:json|sql|csv))$`)
	recipeName      = regexp.MustCompile(`(?i)^(?:[a-z0-9-]+[.-])?(?:recipe|app-environment)(?:[.-][a-z0-9-]+)?\.json$`)
	looseImage      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@-]{0,254}$`)
	looseSecret     = regexp.MustCompile(`(?i)pass|pwd|secret|token|cred|key|auth|dsn|salt|cert|cookie|session`)
	argumentSecret  = regexp.MustCompile(`(?i)pass|pwd|secret|token|credential|api_?-?key`)
	opaqueValue     = regexp.MustCompile(`[A-Za-z0-9+_=-]{24,}`)
	urlUserinfo     = regexp.MustCompile(`://[^/\s]*@`)

	migrateScripts = []string{"migrate", "db:migrate", "db:migrate:deploy", "migrate:deploy", "migrate:up", "migration:run", "prisma:migrate"}
	seedScripts    = []string{"seed", "db:seed", "prisma:seed"}

	lockfileManagers = map[string]string{
		"package-lock.json": "npm", "npm-shrinkwrap.json": "npm", "yarn.lock": "yarn", "pnpm-lock.yaml": "pnpm", "bun.lock": "bun", "bun.lockb": "bun",
		"go.sum": "", "poetry.lock": "", "uv.lock": "", "Pipfile.lock": "", "Gemfile.lock": "", "Cargo.lock": "", "composer.lock": "",
	}
	postgresClients  = []string{"pg", "pg-promise", "postgres"}
	externalPackages = []string{"stripe", "aws-sdk", "@aws-sdk/", "@google-cloud/", "@azure/", "@sendgrid/mail", "twilio", "auth0", "@auth0/", "firebase-admin", "@supabase/supabase-js", "openai", "@anthropic-ai/sdk", "resend", "mailgun.js"}
)

type inspection struct {
	ctx    context.Context
	root   *os.Root
	report Inspection
	files  []string // clean, visible, regular files, sorted
	// composeFiles also has links and other entries named like Compose files.
	composeFiles []string
	// observed holds what the source sets but a report does not repeat. It
	// is compared with a recipe in memory and never leaves the inspection.
	observed []observation
	entries  int
	bytes    int64
	read     map[string][]byte
	fatal    error
	draft    Recipe
	contexts map[string]packageManifest
}

// Inspect reads fixed kinds of files from a checkout and proposes a recipe.
// It starts no process, opens no connection and evaluates no configuration.
// Conventional environment, key and session files are never opened.
func Inspect(ctx context.Context, opts InspectOptions) (Inspection, error) {
	if opts.Source != "" {
		if err := repoPath(opts.Source, "source"); err != nil {
			return Inspection{}, err
		}
		if !shareable(opts.Source) {
			return Inspection{}, reject("invalid-path", "source")
		}
	}
	if opts.Recipe != "" {
		if err := recipeFile(opts.Recipe, "recipe"); err != nil {
			return Inspection{}, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, inspectTimeLimit)
	defer cancel()
	root, err := os.OpenRoot(opts.Workspace)
	if err != nil {
		return Inspection{}, reject("source-unavailable", "")
	}
	defer root.Close()
	i := &inspection{ctx: ctx, root: root, read: map[string][]byte{}, contexts: map[string]packageManifest{}, report: Inspection{
		Version: InspectionVersion, Recipe: opts.Recipe, Signals: []Signal{}, Changes: []Change{}, Ambiguities: []Ambiguity{},
		Requirements: []Requirement{}, Files: []InspectedFile{}, Skipped: []SkippedPath{}, Limits: inspectionLimits,
	}}
	if err := i.walk(".", 0); err != nil {
		return Inspection{}, err
	}
	slices.Sort(i.files)
	if _, err := root.Lstat(".git"); err != nil {
		i.require("repository", "repository-root")
	}
	i.draft = emptyDraft()
	i.services(opts.Source)
	if len(i.draft.Services) > 0 {
		i.application()
	}
	if opts.Recipe != "" {
		i.compare(opts.Recipe)
	} else {
		i.propose()
	}
	if i.fatal == nil && ctx.Err() != nil {
		i.fatal = reject("inspection-stopped", "")
	}
	if i.fatal != nil {
		return Inspection{}, i.fatal
	}
	i.finish()
	return i.report, nil
}

// recipeFile accepts only names that say they are a recipe. Many other JSON
// files hold credentials, sessions or exported environments, and a digest of
// one must not end up in a report.
func recipeFile(name, at string) error {
	if err := repoPath(name, at); err != nil {
		return err
	}
	if base := path.Base(name); excluded(name) || !shareable(name) || !recipeName.MatchString(base) || looseSecret.MatchString(base) {
		return reject("unsupported-recipe-path", at)
	}
	return nil
}

// excluded reports whether a path runs through a directory the listing never
// enters.
func excluded(name string) bool {
	parts := strings.Split(name, "/")
	return slices.ContainsFunc(parts[:len(parts)-1], skipDirectory)
}

func skipDirectory(name string) bool {
	return assessment.SkipDirectory(name) || slices.Contains([]string{"vendor", "venv", "__pycache__"}, name)
}

func emptyDraft() Recipe {
	return Recipe{
		Version: RecipeVersion, Platforms: slices.Clone(platforms), Services: []Service{}, Steps: []Step{}, Fixtures: []Fixture{},
		Secrets: []Secret{}, Endpoints: []Endpoint{}, Smoke: Smoke{Environment: []EnvVar{}, TimeoutSeconds: 120},
		Egress: Egress{Build: []string{}, Runtime: []string{}},
		Limits: Limits{BuildSeconds: 900, StartSeconds: 300, StopSeconds: 60, LifetimeSeconds: 3600, DiagnosticBytes: 65536},
	}
}

// walk lists files below a directory without following links. Directory
// rules are the ones spec discovery uses, plus vendored dependencies.
func (i *inspection) walk(directory string, depth int) error {
	if i.ctx.Err() != nil {
		return reject("inspection-stopped", "")
	}
	if depth > maxInspectDepth {
		return reject("too-large", "directory depth")
	}
	opened, err := i.root.Open(filepath.FromSlash(directory))
	if err != nil {
		return reject("source-unavailable", "")
	}
	entries, err := opened.ReadDir(maxInspectEntries - i.entries + 1)
	opened.Close()
	if err != nil && err != io.EOF {
		return reject("source-unavailable", "")
	}
	if i.entries += len(entries); i.entries > maxInspectEntries {
		return reject("too-large", "directory entries")
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	for _, entry := range entries {
		name := path.Join(directory, entry.Name())
		if entry.IsDir() {
			if skipDirectory(entry.Name()) {
				continue
			}
			if !cleanRepoPath(name) || !shareable(name) {
				i.skip("", "unusable-name")
				continue
			}
			if _, err := i.root.Lstat(filepath.FromSlash(name + "/.git")); err == nil {
				i.skip(name, "nested-repository")
				continue
			}
			if err := i.walk(name, depth+1); err != nil {
				return err
			}
			continue
		}
		if composeAny.MatchString(entry.Name()) && cleanRepoPath(name) && shareable(name) {
			i.composeFiles = append(i.composeFiles, name) // of any type: Docker follows a link
		}
		switch {
		case !cleanRepoPath(name) || !shareable(name):
			i.skip("", "unusable-name")
		case sensitivePath(name):
			i.skip(name, "sensitive-path")
		case entry.Type()&os.ModeSymlink != 0:
			i.skip(name, "symbolic-link")
		case !entry.Type().IsRegular():
			i.skip(name, "not-a-regular-file")
		default:
			i.files = append(i.files, name)
		}
	}
	return nil
}

func (i *inspection) skip(name, reason string) {
	if len(i.report.Skipped) == maxSkipped {
		i.report.SkippedMore++
		return
	}
	if name == "" {
		name = "a withheld name"
	}
	i.report.Skipped = append(i.report.Skipped, SkippedPath{name, reason})
}

// shareable reports whether repository text may be repeated in a report.
func shareable(value string) bool { return literal(value, "") == nil }

func (i *inspection) has(name string) bool {
	_, ok := slices.BinarySearch(i.files, name)
	return ok
}

// supportedInput is the complete list of what an inspection may open. The
// repository can name other files, but not make the inspection read them.
func (i *inspection) supportedInput(name string) bool {
	base := path.Base(name)
	return !excluded(name) && !sensitivePath(name) && (composeAny.MatchString(base) || dockerfileAny.MatchString(base) || base == "package.json" || name == i.report.Recipe)
}

// content reads one plain file. The digest check refuses links and files
// that change while they are read. A failure cites where the name came from,
// when that is given, instead of repeating a name nobody has checked.
func (i *inspection) content(name string, limit int64, from ...Evidence) ([]byte, bool) {
	if raw, ok := i.read[name]; ok {
		return raw, true
	}
	if i.fatal != nil || i.ctx.Err() != nil {
		return nil, false
	}
	if !i.supportedInput(name) {
		i.require("repository", "unsupported-input", from...)
		return nil, false
	}
	if from == nil {
		from = []Evidence{{Path: name}}
	}
	if !i.regular(name) {
		i.require("repository", "input-unavailable", from...)
		return nil, false
	}
	if len(i.read) == maxInspectFiles {
		i.fatal = reject("too-large", "files read")
		return nil, false
	}
	if info, err := i.root.Lstat(filepath.FromSlash(name)); err == nil && info.Size() > limit {
		i.require("repository", "too-large", from...)
		return nil, false
	}
	var raw bytes.Buffer
	sum, size, err := runner.HashWorkspaceFile(i.root, name, limit, func(int64) io.Writer { return &raw })
	if err != nil {
		i.require("repository", "input-unavailable", from...)
		return nil, false
	}
	if i.bytes += size; i.bytes > maxInspectBytes {
		i.fatal = reject("too-large", "bytes read")
		return nil, false
	}
	i.read[name] = raw.Bytes()
	i.report.Files = append(i.report.Files, InspectedFile{name, sum})
	return raw.Bytes(), true
}

func (i *inspection) signal(field string, confidence Confidence, evidence ...Evidence) {
	if evidence == nil {
		evidence = []Evidence{}
	}
	i.report.Signals = append(i.report.Signals, Signal{field, confidence, evidence})
}

func (i *inspection) require(field, code string, evidence ...Evidence) {
	if evidence == nil {
		evidence = []Evidence{}
	}
	for index, known := range i.report.Requirements {
		if known.Field == field && known.Code == code {
			for _, item := range evidence {
				if !slices.Contains(known.Evidence, item) {
					i.report.Requirements[index].Evidence = append(i.report.Requirements[index].Evidence, item)
				}
			}
			return
		}
	}
	i.report.Requirements = append(i.report.Requirements, Requirement{field, code, inspectionMessage(code), evidence})
}

func (i *inspection) ambiguous(field, code string, candidates []Candidate) {
	more := max(0, len(candidates)-maxListed)
	i.report.Ambiguities = append(i.report.Ambiguities, Ambiguity{field, code, inspectionMessage(code), candidates[:len(candidates)-more], more})
}

func pathCandidates(paths []string) []Candidate {
	candidates := make([]Candidate, 0, len(paths))
	for _, name := range paths {
		candidates = append(candidates, Candidate{name, []Evidence{{Path: name}}})
	}
	return candidates
}

func (i *inspection) matching(match func(name string) bool) []string {
	var found []string
	for _, name := range i.files {
		if match(name) {
			found = append(found, name)
		}
	}
	return found
}

// services picks the one file that describes the services, or none.
func (i *inspection) services(selected string) {
	base := func(pattern *regexp.Regexp) func(string) bool {
		return func(name string) bool { return pattern.MatchString(path.Base(name)) }
	}
	candidates := i.matching(func(name string) bool { return slices.Contains(composeMain, path.Base(name)) })
	if len(candidates) == 0 {
		candidates = i.matching(func(name string) bool {
			return composeAny.MatchString(path.Base(name)) && !composeOverride.MatchString(path.Base(name))
		})
	}
	if len(candidates) == 0 {
		candidates = i.matching(base(dockerfileAny))
	}
	switch {
	case selected != "":
		if name := path.Base(selected); excluded(selected) || !composeAny.MatchString(name) && !dockerfileAny.MatchString(name) {
			i.require("source", "unsupported-source")
			return
		}
	case len(candidates) == 0:
		i.require("source", "no-application")
		return
	case len(candidates) > 1:
		i.ambiguous("source", "multiple-sources", pathCandidates(candidates))
		return
	default:
		selected = candidates[0]
	}
	i.report.Source = selected
	if dockerfileAny.MatchString(path.Base(selected)) {
		i.dockerfileService(selected)
		return
	}
	for _, name := range i.composeFiles {
		if path.Dir(name) != path.Dir(selected) || name == selected {
			continue
		}
		if composeOverride.MatchString(path.Base(name)) {
			i.require("source", "compose-override", Evidence{Path: name})
		} else {
			i.require("source", "compose-variant", Evidence{Path: name})
		}
	}
	if raw, ok := i.content(selected, MaxRecipeBytes); ok {
		i.compose(selected, raw)
	}
}

// rejected turns a contract rejection into a requirement. The rejection's
// location is already free of unchecked input.
func (i *inspection) rejected(field string, err error, evidence Evidence) {
	rejection, ok := err.(*Error)
	if !ok {
		return
	}
	if name, line, ok := strings.Cut(rejection.At, ":"); ok && name == evidence.Path {
		if number, err := strconv.Atoi(line); err == nil {
			evidence.Line = number
		}
	}
	i.require(field, rejection.Code, evidence)
}

func (i *inspection) dockerfileService(name string) {
	directory := path.Dir(name)
	service := newService("app")
	service.Build = &Build{Context: directory, Dockerfile: name, Args: []BuildArg{}, Lockfiles: []string{}}
	at := "services.app"
	i.signal(at+".build.context", ConfidenceMedium, Evidence{Path: name})
	i.signal(at+".build.dockerfile", ConfidenceHigh, Evidence{Path: name})
	i.signal(at+".resources", ConfidenceDefault)
	facts := i.dockerfile(at, *service.Build)
	service.Ports = namedPorts(facts.ports, false)
	if len(service.Ports) > 0 {
		i.signal(at+".ports", ConfidenceMedium, facts.evidence...)
	}
	i.require(at+".health", "health-missing", Evidence{Path: name})
	i.draft.Services = append(i.draft.Services, service)
}

func newService(name string) Service {
	return Service{
		Name: name, Environment: []EnvVar{}, Ports: []Port{}, DependsOn: []string{}, Volumes: []Volume{},
		Health: Health{IntervalSeconds: 2, TimeoutSeconds: 60}, Resources: Resources{CPUMillis: 1000, MemoryMiB: 1024, DiskMiB: 1024},
	}
}

func namedPorts(numbers []int, postgres bool) []Port {
	ports := []Port{}
	for _, number := range numbers {
		name := "port-" + strconv.Itoa(number)
		if postgres && number == 5432 {
			name = "sql"
		}
		ports = append(ports, Port{name, number})
	}
	return ports
}

type dockerFacts struct {
	ports    []int
	evidence []Evidence
}

// dockerfile reports what a build's Dockerfile leaves open and returns the
// ports its built stage exposes.
func (i *inspection) dockerfile(at string, build Build, from ...Evidence) dockerFacts {
	name := build.Dockerfile
	raw, ok := i.content(name, maxDockerfile, from...)
	if !ok {
		return dockerFacts{}
	}
	located := func(where string) Evidence {
		line, _ := strconv.Atoi(strings.TrimPrefix(where, name+":"))
		return Evidence{Path: name, Line: line}
	}
	unpinned := func(reference, where string) error {
		if len(reference) > maxPath || !pinnedImage.MatchString(reference) {
			evidence := located(where)
			if looseImage.MatchString(reference) && shareable(reference) {
				evidence.Member = reference
			}
			i.require(at+".build.dockerfile", "image-not-pinned", evidence)
		}
		return nil
	}
	stages := map[string]dockerFacts{}
	current, stage := dockerFacts{}, ""
	err := readDockerfile(raw, build.Target, name, unpinned, func(statement, where string) {
		fields := strings.Fields(statement)
		switch strings.ToUpper(fields[0]) {
		case "FROM":
			stages[stage] = current
			var words []string
			for _, word := range fields[1:] {
				if !strings.HasPrefix(word, "--") {
					words = append(words, word)
				}
			}
			parent := stages[strings.ToLower(words[0])]
			current = dockerFacts{slices.Clone(parent.ports), slices.Clone(parent.evidence)}
			stage = "\x00"
			if len(words) == 3 {
				stage = strings.ToLower(words[2])
			}
		case "EXPOSE":
			for _, word := range fields[1:] {
				port, err := strconv.Atoi(strings.TrimSuffix(word, "/tcp"))
				if err == nil && port > 0 && port <= 65535 && !slices.Contains(current.ports, port) && len(current.ports) < maxList {
					current.ports = append(current.ports, port)
					current.evidence = append(current.evidence, located(where))
				}
			}
		}
	})
	stages[stage] = current
	if err != nil {
		i.rejected(at+".build.dockerfile", err, Evidence{Path: name})
		return dockerFacts{}
	}
	if build.Target != "" {
		return stages[strings.ToLower(build.Target)]
	}
	return current
}

type packageManifest struct {
	path, name, manager string
	scripts             map[string]bool
	dependencies        map[string]bool
}

// manifest reads the names in a package.json. Script bodies are neither
// parsed nor repeated: they are repository text, and can hold credentials.
func (i *inspection) manifest(name string) (packageManifest, bool) {
	if known, ok := i.contexts[name]; ok {
		return known, true
	}
	raw, ok := i.content(name, maxManifest)
	if !ok {
		return packageManifest{}, false
	}
	var document map[string]any
	if strictjson.Value(json.NewDecoder(bytes.NewReader(raw))) != nil || json.Unmarshal(raw, &document) != nil {
		i.require("repository", "invalid-json", Evidence{Path: name})
		return packageManifest{}, false
	}
	names := func(member string) map[string]bool {
		found := map[string]bool{}
		object, _ := document[member].(map[string]any)
		for key := range object {
			found[key] = true
		}
		return found
	}
	manifest := packageManifest{path: name, scripts: names("scripts"), dependencies: names("dependencies")}
	manifest.name, _ = document["name"].(string)
	manager, _ := document["packageManager"].(string)
	if manager, _, _ = strings.Cut(manager, "@"); slices.Contains([]string{"npm", "yarn", "pnpm", "bun"}, manager) {
		manifest.manager = manager
	}
	i.contexts[name] = manifest
	return manifest, true
}

type stepCandidate struct {
	service, manifest, script, manager string
	atRoot                             bool
}

// application drafts everything beyond the services themselves.
func (i *inspection) application() {
	postgres, client := false, []Evidence{}
	steps := map[StepKind][]stepCandidate{}
	built := []int{}
	for index := range i.draft.Services {
		service := &i.draft.Services[index]
		if service.Build == nil {
			postgres = postgres || isPostgres(service.Image)
			continue
		}
		built = append(built, index)
		at, build := "services."+service.Name, service.Build
		manager := i.lockfiles(at, build)
		packages := i.matching(func(name string) bool { return path.Base(name) == "package.json" && within(build.Context, name) })
		if len(packages) > maxPackages {
			i.require("steps", "too-large", Evidence{Path: packages[maxPackages]})
			packages = packages[:maxPackages]
		}
		for _, name := range packages {
			manifest, ok := i.manifest(name)
			if !ok {
				continue
			}
			for kind, scripts := range map[StepKind][]string{StepMigrate: migrateScripts, StepSeed: seedScripts} {
				for _, script := range scripts {
					if manifest.scripts[script] {
						steps[kind] = append(steps[kind], stepCandidate{service.Name, name, script, manager, path.Dir(name) == build.Context})
					}
				}
			}
			for _, dependency := range postgresClients {
				if manifest.dependencies[dependency] {
					client = append(client, Evidence{Path: name, Member: "dependencies." + dependency})
				}
			}
			for _, dependency := range externalPackages {
				for found := range manifest.dependencies {
					if found == dependency || strings.HasSuffix(dependency, "/") && strings.HasPrefix(found, dependency) {
						i.require("egress.runtime", "external-service", Evidence{Path: name, Member: "dependencies." + dependency})
						break
					}
				}
			}
		}
	}
	if !postgres && len(client) > 0 {
		i.require("services", "database-missing", client...)
	}
	i.name()
	i.signal("platforms", ConfidenceDefault)
	i.signal("limits", ConfidenceDefault)
	if len(built) > 0 {
		i.require("egress.build", "egress-review")
	}
	i.endpoint(built)
	i.steps(built, steps, postgres || len(client) > 0)
	i.smoke()
}

func (i *inspection) name() {
	if i.draft.Name != "" {
		return
	}
	if i.has("package.json") {
		if manifest, ok := i.manifest("package.json"); ok {
			name := manifest.name[strings.LastIndex(manifest.name, "/")+1:]
			if namePattern.MatchString(name) && shareable(name) {
				i.draft.Name = name
				i.signal("name", ConfidenceMedium, Evidence{Path: "package.json", Member: "name"})
				return
			}
		}
	}
	i.require("name", "name-missing")
}

// lockfiles drafts the locks at a build context's root and returns the
// package manager they agree on.
func (i *inspection) lockfiles(at string, build *Build) string {
	var found, managers []string
	var candidates []Candidate
	add := func(manager string, evidence Evidence) {
		if manager == "" {
			return
		}
		if !slices.Contains(managers, manager) {
			managers = append(managers, manager)
		}
		candidates = append(candidates, Candidate{manager, []Evidence{evidence}})
	}
	for _, name := range i.files {
		if manager, ok := lockfileManagers[path.Base(name)]; ok && path.Dir(name) == build.Context {
			found = append(found, name)
			add(manager, Evidence{Path: name})
		}
	}
	name := path.Join(build.Context, "package.json")
	if i.has(name) {
		if manifest, ok := i.manifest(name); ok {
			add(manifest.manager, Evidence{Path: name, Member: "packageManager"})
		}
	}
	field := at + ".build.lockfiles"
	if len(managers) > 1 {
		i.ambiguous(field, "conflicting-lockfiles", candidates)
		return ""
	}
	if len(found) == 0 {
		i.require(field, "lockfile-missing", Evidence{Path: build.Dockerfile})
	} else {
		build.Lockfiles = found
		i.signal(field, ConfidenceMedium, pathEvidence(found)...)
	}
	if len(managers) == 1 {
		return managers[0]
	}
	return ""
}

func pathEvidence(paths []string) []Evidence {
	evidence := make([]Evidence, 0, len(paths))
	for _, name := range paths {
		evidence = append(evidence, Evidence{Path: name})
	}
	return evidence
}

// endpoint publishes the one port of a built service, if there is one.
func (i *inspection) endpoint(built []int) {
	var candidates []Candidate
	var endpoint Endpoint
	for _, index := range built {
		service := i.draft.Services[index]
		for _, port := range service.Ports {
			endpoint = Endpoint{"web", service.Name, port.Name}
			candidates = append(candidates, Candidate{service.Name + ":" + strconv.Itoa(port.Port), []Evidence{{Path: i.report.Source}}})
		}
	}
	switch len(candidates) {
	case 0:
		i.require("endpoints", "endpoint-missing")
	case 1:
		i.draft.Endpoints = append(i.draft.Endpoints, endpoint)
		i.signal("endpoints.web", ConfidenceMedium, candidates[0].Evidence...)
	default:
		i.ambiguous("endpoints", "multiple-endpoints", candidates)
	}
}

func (i *inspection) steps(built []int, found map[StepKind][]stepCandidate, database bool) {
	inBuild := func(pattern *regexp.Regexp) []string {
		return i.matching(func(name string) bool {
			return pattern.MatchString(name) && slices.ContainsFunc(built, func(index int) bool { return within(i.draft.Services[index].Build.Context, name) })
		})
	}
	first := func(paths []string) []Evidence { return pathEvidence(paths[:min(1, len(paths))]) }
	migrations, data := inBuild(migrationFile), inBuild(fixtureFile)
	var databases []string
	for _, service := range i.draft.Services {
		if isPostgres(service.Image) {
			databases = append(databases, service.Name)
		}
	}
	for _, kind := range []StepKind{StepMigrate, StepSeed} {
		field := "steps." + string(kind)
		candidates := found[kind]
		evidence := func(c stepCandidate) []Evidence {
			return []Evidence{{Path: c.manifest, Member: "scripts." + c.script}}
		}
		if len(candidates) == 0 {
			switch {
			case kind == StepSeed:
				i.require(field, "seed-missing", first(data)...)
			case len(migrations) > 0:
				i.require(field, "migration-command", first(migrations)...)
			case database:
				i.require(field, "migration-missing")
			}
			continue
		}
		if len(candidates) > 1 || !candidates[0].atRoot || candidates[0].manager == "" {
			var listed []Candidate
			for _, c := range candidates {
				listed = append(listed, Candidate{c.service + ": " + c.script, evidence(c)})
			}
			i.ambiguous(field, "multiple-commands", listed)
			continue
		}
		c := candidates[0]
		step := Step{
			Name: string(kind), Kind: kind, Service: c.service, Command: Command{Args: []string{c.manager, "run", c.script}},
			Environment: []EnvVar{}, DependsOn: slices.Clone(databases), Fixtures: []string{}, TimeoutSeconds: 120,
		}
		if step.DependsOn == nil {
			step.DependsOn = []string{}
		}
		if kind == StepMigrate && len(migrations) == 0 {
			i.require(field, "migration-files", evidence(c)...)
		}
		if kind == StepSeed {
			if slices.ContainsFunc(i.draft.Steps, func(s Step) bool { return s.Kind == StepMigrate }) {
				step.DependsOn = append(step.DependsOn, string(StepMigrate))
			}
			switch {
			case len(data) == 0:
				i.require("fixtures", "fixture-missing", evidence(c)...)
			case len(data) > maxList:
				i.require("fixtures", "too-large", first(data)...)
			default:
				step.Fixtures = append(step.Fixtures, "seed-data")
				i.draft.Fixtures = append(i.draft.Fixtures, Fixture{Name: "seed-data", Files: data})
				i.signal("fixtures.seed-data", ConfidenceLow, pathEvidence(data)...)
				i.require("fixtures.seed-data", "fixture-review", pathEvidence(data)...)
			}
		}
		i.draft.Steps = append(i.draft.Steps, step)
		i.signal(field, ConfidenceMedium, evidence(c)...)
		i.require(field, "step-review", evidence(c)...)
	}
}

func (i *inspection) smoke() {
	i.signal("smoke.timeoutSeconds", ConfidenceDefault)
	if len(i.draft.Endpoints) == 1 {
		i.draft.Smoke.Endpoint = i.draft.Endpoints[0].Name
		i.signal("smoke.endpoint", ConfidenceMedium, Evidence{Path: i.report.Source})
	}
	i.require("smoke.environment", "smoke-environment")
	configs := i.matching(func(name string) bool { return playwrightAny.MatchString(path.Base(name)) })
	switch len(configs) {
	case 0:
		i.require("smoke.config", "playwright-missing")
	case 1:
		i.draft.Smoke.Config = configs[0]
		i.signal("smoke.config", ConfidenceMedium, Evidence{Path: configs[0]})
	default:
		i.ambiguous("smoke.config", "multiple-configs", pathCandidates(configs))
	}
	specs := i.matching(assessment.IsSpecName)
	named := i.matching(func(name string) bool {
		return assessment.IsSpecName(name) && signInName.MatchString(path.Base(name))
	})
	switch {
	case len(specs) == 0:
		i.require("smoke.spec", "smoke-missing")
	case len(named) == 1:
		i.draft.Smoke.Spec = named[0]
		i.signal("smoke.spec", ConfidenceLow, Evidence{Path: named[0]})
		i.require("smoke.spec", "smoke-review", Evidence{Path: named[0]})
	case len(named) > 1:
		i.ambiguous("smoke.spec", "multiple-specs", pathCandidates(named))
	default:
		i.ambiguous("smoke.spec", "multiple-specs", pathCandidates(specs))
	}
}

func (i *inspection) propose() {
	i.report.Status = InspectionBlocked
	if len(i.draft.Services) == 0 {
		return
	}
	i.report.Status = InspectionNeedsReview
	draft := i.draft
	i.report.Draft = &draft
	for _, field := range recipeFields(draft) {
		i.report.Changes = append(i.report.Changes, Change{Op: ChangeAdd, Field: field.name, To: field.value})
	}
}

func (i *inspection) finish() {
	r := &i.report
	slices.SortStableFunc(r.Files, func(a, b InspectedFile) int { return strings.Compare(a.Path, b.Path) })
	slices.SortStableFunc(r.Skipped, func(a, b SkippedPath) int { return strings.Compare(a.Path+"\x00"+a.Reason, b.Path+"\x00"+b.Reason) })
	slices.SortStableFunc(r.Signals, func(a, b Signal) int { return strings.Compare(a.Field, b.Field) })
	slices.SortStableFunc(r.Ambiguities, func(a, b Ambiguity) int { return strings.Compare(a.Field+"\x00"+a.Code, b.Field+"\x00"+b.Code) })
	slices.SortStableFunc(r.Requirements, func(a, b Requirement) int {
		return strings.Compare(a.Field+"\x00"+a.Code, b.Field+"\x00"+b.Code)
	})
}

// DraftBytes is the one serialization of a draft, for a file and for review.
func DraftBytes(draft Recipe) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(draft); err != nil || out.Len() > MaxRecipeBytes {
		return nil, reject("too-large", "draft")
	}
	return out.Bytes(), nil
}

// WriteDraft creates one new file below the workspace. It never replaces a
// file, creates a directory or writes through a link. Only the owner can read
// the file, because an unreviewed draft may still say more than intended.
func WriteDraft(workspace, name string, draft Recipe) error {
	if err := recipeFile(name, "output"); err != nil {
		return err
	}
	raw, err := DraftBytes(draft)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return reject("source-unavailable", "")
	}
	defer root.Close()
	for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
		if info, err := root.Lstat(filepath.FromSlash(parent)); err != nil || !info.IsDir() {
			return reject("output-directory", name)
		}
	}
	file, err := root.OpenFile(filepath.FromSlash(name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return reject("output-exists", name)
		}
		return reject("output-unavailable", name)
	}
	_, err = file.Write(raw)
	if closed := file.Close(); err != nil || closed != nil {
		_ = root.Remove(filepath.FromSlash(name))
		return reject("output-unavailable", name)
	}
	return nil
}
