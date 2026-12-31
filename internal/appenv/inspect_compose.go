package appenv

import (
	"encoding/json"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var memorySize = regexp.MustCompile(`^([0-9]{1,6})(m|mb|g|gb)$`)

// compose drafts services from a Compose file. Each member goes through the
// contract's own Compose check by itself, so every problem is reported and a
// refused member never reaches the draft.
func (i *inspection) compose(source string, raw []byte) {
	document, err := readYAML(raw, source)
	if err != nil {
		i.rejected("source", err, Evidence{Path: source})
		return
	}
	top, _ := document.value.(map[string]any)
	services, _ := top["services"].(map[string]any)
	if len(services) == 0 || len(services) > maxServices {
		i.require("services", "invalid-count", Evidence{Path: source, Line: document.line("services")})
		return
	}
	before := len(i.report.Requirements)
	for _, member := range slices.Sorted(maps.Keys(top)) {
		if member == "services" {
			continue
		}
		probe := map[string]any{"services": map[string]any{"probe": map[string]any{"image": "probe"}}, member: top[member]}
		if err := checkComposeValue(probe); err != nil {
			i.rejected("source", err, Evidence{Path: source, Line: document.line(member)})
		}
	}
	if name, _ := top["name"].(string); namePattern.MatchString(name) && shareable(name) {
		i.draft.Name = name
		i.signal("name", ConfidenceHigh, Evidence{Path: source, Line: document.line("name"), Member: "name"})
	}
	volumes := map[string]bool{}
	declared, _ := top["volumes"].(map[string]any)
	for name, options := range declared {
		// YAML writes a volume without options as null; the subset wants {}.
		if settings, ok := options.(map[string]any); options == nil || ok && len(settings) == 0 {
			volumes[name] = true
		}
	}
	c := composeDraft{inspection: i, source: source, document: document, services: services, volumes: volumes, names: map[string]string{}, owners: map[string]int{}}
	c.rename()
	for _, name := range slices.Sorted(maps.Keys(c.names)) {
		c.service(name)
	}
	// The complete check has the last word: anything it refuses that the
	// single checks let through must still reach the reviewer.
	if len(i.report.Requirements) == before {
		if err := checkComposeValue(top); err != nil {
			i.rejected("source", err, Evidence{Path: source})
		}
	}
}

// checkComposeValue applies the subset to a value read from YAML. YAML writes
// a member without options as null where the subset expects an empty object,
// and the subset's JSON reader refuses null before it can name the member.
func checkComposeValue(top map[string]any) error {
	raw, err := json.Marshal(withoutNull(top))
	if err != nil {
		return reject("invalid-schema", "document")
	}
	return CheckCompose(raw)
}

func withoutNull(value any) any {
	switch value := value.(type) {
	case nil:
		return map[string]any{}
	case map[string]any:
		object := make(map[string]any, len(value))
		for name, item := range value {
			object[name] = withoutNull(item)
		}
		return object
	case []any:
		items := make([]any, len(value))
		for index, item := range value {
			items[index] = withoutNull(item)
		}
		return items
	}
	return value
}

type composeDraft struct {
	*inspection
	source   string
	document *yamlDocument
	services map[string]any
	volumes  map[string]bool
	names    map[string]string // Compose name to recipe name
	owners   map[string]int    // named volume to the number of its users
}

func (c *composeDraft) evidence(parts ...string) Evidence {
	return Evidence{Path: c.source, Line: c.document.line(append([]string{"services"}, parts...)...)}
}

// rename maps service names to recipe names. A changed name matters, because
// other services use it as a host name.
func (c *composeDraft) rename() {
	used := map[string]bool{smokeConsumer: true, string(StepMigrate): true, string(StepSeed): true}
	for _, name := range slices.Sorted(maps.Keys(c.services)) {
		recipeName := strings.ReplaceAll(name, "_", "-")
		if !composeName.MatchString(name) || !namePattern.MatchString(recipeName) || !shareable(name) || used[recipeName] {
			c.require("services", "invalid-name", c.evidence(name))
			continue
		}
		used[recipeName] = true
		c.names[name] = recipeName
		if recipeName != name {
			c.require("services."+recipeName, "service-renamed", c.evidence(name))
		}
		service, _ := c.services[name].(map[string]any)
		mounts, _ := service["volumes"].([]any)
		for _, mount := range mounts {
			text, _ := mount.(string)
			volume, _, _ := strings.Cut(text, ":")
			c.owners[volume]++
		}
	}
}

// check applies the contract's service check to one member.
func (c *composeDraft) check(name, member string, value any) error {
	probe := map[string]any{member: value}
	if member != "image" && member != "build" {
		probe["image"] = "probe"
	}
	at := "services." + name
	if err := composeLiterals(value, at+"."+member); err != nil {
		return err
	}
	services := maps.Clone(c.services)
	services[name] = probe
	return composeCheckService(services, name, c.volumes)
}

func (c *composeDraft) service(name string) {
	at := "services." + c.names[name]
	members, ok := c.services[name].(map[string]any)
	if !ok {
		c.require(at, "invalid-schema", c.evidence(name))
		return
	}
	service := newService(c.names[name])
	accepted := map[string]any{}
	for _, member := range slices.Sorted(maps.Keys(members)) {
		value := members[member]
		if member == "environment" {
			accepted[member] = value // checked per variable below
			continue
		}
		if err := c.check(name, member, value); err != nil {
			field := at
			if known := slices.Concat(composeService, composePrivileged, composeNetwork, composeSecrets, []string{"extends", "volumes_from", "tmpfs"}); slices.Contains(known, member) {
				field += "." + member
			}
			c.rejected(field, err, c.evidence(name, member))
			continue
		}
		accepted[member] = value
	}
	_, image := members["image"]
	_, build := members["build"]
	if image == build {
		c.require(at, "image-or-build", c.evidence(name))
		delete(accepted, "image")
		delete(accepted, "build")
	}
	c.image(&service, at, name, accepted)
	var facts dockerFacts
	if value, ok := accepted["build"]; ok {
		facts = c.build(&service, at, name, value)
	}
	c.start(&service, at, name, accepted)
	c.environment(&service, at, name, accepted["environment"])
	c.dependencies(&service, at, name, accepted["depends_on"])
	c.ports(&service, at, name, accepted, facts)
	c.health(&service, at, name, accepted, image && !build)
	c.mounts(&service, at, name, accepted["volumes"])
	c.resources(&service, at, name, accepted)
	for _, member := range []string{"user", "init"} {
		if _, ok := accepted[member]; ok {
			c.require(at+"."+member, "unsupported-feature", c.evidence(name, member))
		}
	}
	c.draft.Services = append(c.draft.Services, service)
}

func isPostgres(image string) bool { return imageName(image) == "postgres" }

// imageName is an image's repository without Docker Hub's default prefixes,
// tag and digest.
func imageName(image string) string {
	image, _, _ = strings.Cut(image, "@")
	if slash := strings.LastIndex(image, "/"); strings.LastIndex(image, ":") > slash {
		image = image[:strings.LastIndex(image, ":")]
	}
	return strings.TrimPrefix(strings.TrimPrefix(image, "docker.io/"), "library/")
}

func (c *composeDraft) image(service *Service, at, name string, accepted map[string]any) {
	image, _ := accepted["image"].(string)
	if image == "" {
		return
	}
	evidence := c.evidence(name, "image")
	if !looseImage.MatchString(image) || !shareable(image) {
		c.require(at+".image", "invalid-image", evidence)
		return
	}
	service.Image = image
	c.signal(at+".image", ConfidenceHigh, evidence)
	if !pinnedImage.MatchString(image) {
		c.require(at+".image", "image-not-pinned", evidence)
	}
	if !isPostgres(image) {
		c.require(at+".image", "unverified-service", evidence)
	}
}

func (c *composeDraft) build(service *Service, at, name string, value any) dockerFacts {
	settings, ok := value.(map[string]any)
	if !ok {
		settings = map[string]any{"context": value}
	}
	at += ".build"
	evidence := func(member string) Evidence { return c.evidence(name, "build", member) }
	directory, _ := settings["context"].(string)
	directory = strings.TrimSuffix(strings.TrimPrefix(directory, "./"), "/")
	directory = path.Join(path.Dir(c.source), directory)
	dockerfile, ok := settings["dockerfile"].(string)
	if !ok {
		dockerfile = "Dockerfile"
	}
	dockerfile = path.Join(directory, dockerfile)
	build := Build{Context: directory, Dockerfile: dockerfile, Args: []BuildArg{}, Lockfiles: []string{}}
	build.Target, _ = settings["target"].(string)
	if err := build.validate(at); err != nil {
		c.rejected(at, err, evidence("context"))
		return dockerFacts{}
	}
	if !shareable(dockerfile) || !c.supportedInput(dockerfile) || !dockerfileAny.MatchString(path.Base(dockerfile)) {
		c.require(at+".dockerfile", "unsupported-input", evidence("dockerfile"))
		return dockerFacts{}
	}
	c.signal(at+".context", ConfidenceHigh, evidence("context"))
	confidence := ConfidenceMedium // the default name
	if ok {
		confidence = ConfidenceHigh
	}
	c.signal(at+".dockerfile", confidence, evidence("dockerfile"))
	if build.Target != "" {
		c.signal(at+".target", ConfidenceHigh, evidence("target"))
	}
	for _, item := range assignments(settings["args"]) {
		where := c.evidence(name, "build", "args", item.key)
		if !envName.MatchString(item.name) || !shareable(item.name) {
			c.require(at+".args", "invalid-name", where)
			continue
		}
		field := at + ".args." + item.name
		c.observed = append(c.observed, observation{service: service.Name, field: field, argument: item.name, value: item.value, line: where.Line})
		if !conventionalValue(item.name, item.value) {
			code := "value-required"
			if withheld(item.name, item.value) {
				code = "secret-literal"
			}
			c.require(field, code, where)
			continue
		}
		candidate := build
		candidate.Args = append(slices.Clone(build.Args), BuildArg{item.name, item.value})
		if err := candidate.validate(at); err != nil {
			c.rejected(at+".args", err, where)
			continue
		}
		build = candidate
		c.signal(at+".args", ConfidenceHigh, where)
	}
	service.Build = &build
	return c.dockerfile("services."+service.Name, build, evidence("dockerfile"))
}

type assignmentItem struct {
	key, name, value string // key locates the item in the YAML document
	set              bool
}

// assignments reads both spellings of environment and args.
func assignments(value any) []assignmentItem {
	var items []assignmentItem
	switch value := value.(type) {
	case map[string]any:
		for _, name := range slices.Sorted(maps.Keys(value)) {
			item := assignmentItem{key: name, name: name, set: isScalar(value[name])}
			switch scalar := value[name].(type) {
			case string:
				item.value = scalar
			case bool:
				item.value = strconv.FormatBool(scalar)
			case float64:
				item.value = strconv.FormatFloat(scalar, 'f', -1, 64)
			}
			items = append(items, item)
		}
	case []any:
		for index, entry := range value {
			text, _ := entry.(string)
			name, assigned, ok := strings.Cut(text, "=")
			items = append(items, assignmentItem{strconv.Itoa(index), name, assigned, ok})
		}
	}
	return items
}

// observation is a value or command of the source as written. Exactly one of
// variable, argument and command is set.
type observation struct {
	service, field     string
	variable, argument string
	value              string
	line               int
	unset              bool // decided outside the source, so there is no value
	command            *Command
}

// conventionalValue lists the only assignments a report repeats: a few names
// whose complete set of values says nothing about the project.
func conventionalValue(name, value string) bool {
	switch name {
	case "NODE_ENV", "RAILS_ENV", "RACK_ENV":
		return slices.Contains([]string{"development", "test", "production"}, value)
	case "PORT":
		port, err := strconv.Atoi(value)
		return err == nil && port > 0 && port <= 65535 && strconv.Itoa(port) == value
	}
	return false
}

var (
	commandPrograms = []string{"node", "npm", "yarn", "pnpm", "bun", "deno", "python", "python3", "ruby", "bundle", "rails", "php", "java", "go", "gunicorn", "uvicorn", "nginx", "postgres", "pg_isready", "redis-server"}
	commandWords    = []string{"run", "start", "serve", "server", "exec", "dev", "test", "preview", "-m", "-jar", "-h", "--host", "-p", "--port", "localhost", "127.0.0.1", "0.0.0.0"}
	commandFile     = regexp.MustCompile(`^(?:\./|/)?(?:[A-Za-z0-9_-]+/)*[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+)?\.(?:[cm]?js|ts|py|rb|php|jar)$`)
	commandWorkdir  = regexp.MustCompile(`^(?:/[A-Za-z0-9_-]+)*$`)
	commandNumber   = regexp.MustCompile(`^[0-9]{1,5}$`)
)

// conventionalCommand reports whether every part of a command is a known
// program or word, a port or a source file. Any other argument can carry a
// value, so the command is not repeated.
func conventionalCommand(command *Command) bool {
	if command == nil || len(command.Args) == 0 || !slices.Contains(commandPrograms, command.Args[0]) || !commandWorkdir.MatchString(command.Workdir) ||
		slices.ContainsFunc(append(slices.Clone(command.Args), command.Workdir), func(arg string) bool {
			return argumentSecret.MatchString(arg) || opaqueValue.MatchString(arg)
		}) {
		return false
	}
	return !slices.ContainsFunc(command.Args[1:], func(arg string) bool {
		return !slices.Contains(commandWords, arg) && !commandFile.MatchString(arg) && !commandNumber.MatchString(arg)
	})
}

// withheld reports whether a value or its name looks like a credential. It is
// wider than the recipe's own rule and only decides between a secret and an
// open value: neither is repeated.
func withheld(name, value string) bool {
	return value != "" && (looseSecret.MatchString(name) || urlUserinfo.MatchString(value) || opaqueValue.MatchString(value) || credentialText(value))
}

func credentialText(value string) bool {
	err, ok := literal(value, "").(*Error)
	return ok && err.Code == "secret-literal"
}

func (c *composeDraft) environment(service *Service, at, name string, value any) {
	at += ".environment"
	if value == nil {
		return
	}
	switch value.(type) {
	case map[string]any, []any:
	default:
		c.require(at, "invalid-schema", c.evidence(name, "environment"))
		return
	}
	for _, item := range assignments(value) {
		evidence := c.evidence(name, "environment", item.key)
		if !envName.MatchString(item.name) || !shareable(item.name) || slices.ContainsFunc(service.Environment, func(v EnvVar) bool { return v.Name == item.name }) {
			c.require(at, "invalid-name", evidence)
			continue
		}
		if len(service.Environment) == maxList {
			c.require(at, "too-large", evidence)
			return
		}
		field := at + "." + item.name
		c.observed = append(c.observed, observation{service: service.Name, field: field, variable: item.name, value: item.value, line: evidence.Line, unset: !item.set || strings.Contains(item.value, "$")})
		switch {
		case withheld(item.name, item.value) || looseSecret.MatchString(item.name):
			if secret := c.secret(item.name, service.Name, evidence); secret != "" {
				service.Environment = append(service.Environment, EnvVar{Name: item.name, Secret: secret})
				c.signal(field, ConfidenceLow, evidence)
			}
		case !item.set:
			c.require(field, "host-environment", evidence)
		default:
			if err := assignment(item.name, item.value, field); err != nil {
				c.rejected(field, err, evidence)
				continue
			}
			// Without a source the entry is invalid until a person fills it in.
			variable := EnvVar{Name: item.name}
			if conventionalValue(item.name, item.value) {
				variable.Value = &item.value
			} else {
				c.require(field, "value-required", evidence)
			}
			service.Environment = append(service.Environment, variable)
			c.signal(field, ConfidenceHigh, evidence)
		}
	}
}

// secret declares the operator variable behind a withheld value. Services
// using one variable name share it; whether their values were equal is not
// revealed.
func (c *composeDraft) secret(variable, consumer string, evidence Evidence) string {
	name := strings.ToLower(strings.Trim(strings.ReplaceAll(variable, "_", "-"), "-"))
	if !namePattern.MatchString(name) {
		c.require("secrets", "invalid-name", evidence)
		return ""
	}
	field := "secrets." + name
	index := slices.IndexFunc(c.draft.Secrets, func(s Secret) bool { return s.Name == name })
	if index < 0 {
		if len(c.draft.Secrets) == maxList {
			c.require("secrets", "too-large", evidence)
			return ""
		}
		secret := Secret{Name: name, Consumers: []string{}}
		if controlPlaneEnv.MatchString(variable) || processEnv.MatchString(variable) {
			c.require(field, "reserved-environment", evidence)
		} else {
			secret.Reference = "env:" + variable
		}
		index = len(c.draft.Secrets)
		c.draft.Secrets = append(c.draft.Secrets, secret)
		c.signal(field, ConfidenceLow, evidence)
	}
	if consumers := &c.draft.Secrets[index].Consumers; !slices.Contains(*consumers, consumer) {
		*consumers = append(*consumers, consumer)
	}
	c.require(field, "secret-reference", evidence)
	return name
}

func (c *composeDraft) start(service *Service, at, name string, accepted map[string]any) {
	workdir, _ := accepted["working_dir"].(string)
	if _, ok := accepted["entrypoint"]; ok {
		c.require(at+".start", "entrypoint-override", c.evidence(name, "entrypoint"))
		return
	}
	args := stringItems(accepted["command"])
	if args == nil {
		if workdir != "" {
			c.require(at+".working_dir", "unsupported-feature", c.evidence(name, "working_dir"))
		}
		return
	}
	c.command(service.Name, &service.Start, Command{args, workdir}, at+".start", c.evidence(name, "command"))
}

// command drafts a conventional command and leaves any other one open.
func (c *composeDraft) command(service string, target **Command, command Command, field string, evidence Evidence) {
	c.observed = append(c.observed, observation{service: service, field: field, command: &command, line: evidence.Line})
	if err := command.validate(field); err != nil {
		c.rejected(field, err, evidence)
		return
	}
	if slices.ContainsFunc(command.Args, func(arg string) bool {
		return argumentSecret.MatchString(arg) || urlUserinfo.MatchString(arg) || opaqueValue.MatchString(arg)
	}) {
		c.require(field, "secret-literal", evidence)
		return
	}
	if !conventionalCommand(&command) {
		c.require(field, "value-required", evidence)
		return
	}
	*target = &command
	c.signal(field, ConfidenceHigh, evidence)
}

func stringItems(value any) []string {
	items, _ := value.([]any)
	var texts []string
	for _, item := range items {
		text, _ := item.(string)
		texts = append(texts, text)
	}
	return texts
}

func (c *composeDraft) dependencies(service *Service, at, name string, value any) {
	names := stringItems(value)
	if object, ok := value.(map[string]any); ok {
		names = slices.Sorted(maps.Keys(object))
	}
	for _, dependency := range names {
		if recipeName, ok := c.names[dependency]; ok && recipeName != service.Name && !slices.Contains(service.DependsOn, recipeName) {
			service.DependsOn = append(service.DependsOn, recipeName)
		} else {
			c.require(at+".dependsOn", "unknown-reference", c.evidence(name, "depends_on"))
		}
	}
	if len(service.DependsOn) > 0 {
		c.signal(at+".dependsOn", ConfidenceHigh, c.evidence(name, "depends_on"))
	}
}

func (c *composeDraft) ports(service *Service, at, name string, accepted map[string]any, facts dockerFacts) {
	var numbers []int
	var evidence []Evidence
	for _, member := range []string{"ports", "expose"} {
		ports, _ := accepted[member].([]any)
		for index, port := range ports {
			number := 0
			switch port := port.(type) {
			case float64:
				number = int(port)
			case string:
				number, _ = strconv.Atoi(strings.TrimSuffix(port[strings.LastIndex(port, ":")+1:], "/tcp"))
			}
			if number < 1 || number > 65535 || slices.Contains(numbers, number) || len(numbers) == maxList {
				continue
			}
			numbers = append(numbers, number)
			evidence = append(evidence, c.evidence(name, member, strconv.Itoa(index)))
		}
	}
	confidence := ConfidenceHigh
	if len(numbers) == 0 {
		numbers, evidence, confidence = facts.ports, facts.evidence, ConfidenceMedium
	} else if len(facts.ports) > 0 && slices.ContainsFunc(numbers, func(n int) bool { return !slices.Contains(facts.ports, n) }) {
		var candidates []Candidate
		for index, number := range numbers {
			candidates = append(candidates, Candidate{strconv.Itoa(number), evidence[index : index+1]})
		}
		for index, number := range facts.ports {
			candidates = append(candidates, Candidate{strconv.Itoa(number), facts.evidence[index : index+1]})
		}
		c.ambiguous(at+".ports", "conflicting-ports", candidates)
		return
	}
	if len(numbers) == 0 {
		return
	}
	service.Ports = namedPorts(numbers, isPostgres(service.Image))
	c.signal(at+".ports", confidence, evidence...)
}

func (c *composeDraft) health(service *Service, at, name string, accepted map[string]any, image bool) {
	at += ".health"
	evidence := c.evidence(name, "healthcheck")
	settings, ok := accepted["healthcheck"].(map[string]any)
	if !ok {
		if image && isPostgres(service.Image) {
			// Over TCP, because the image's first start answers on its local
			// socket before the database exists.
			service.Health.Command = &Command{Args: []string{"pg_isready", "-h", "127.0.0.1"}}
			c.signal(at+".command", ConfidenceMedium, c.evidence(name, "image"))
			return
		}
		c.require(at, "health-missing", c.evidence(name))
		return
	}
	c.command(service.Name, &service.Health.Command, Command{Args: stringItems(settings["test"])[1:]}, at+".command", evidence)
	if text, ok := settings["interval"].(string); ok {
		if interval, err := time.ParseDuration(text); err == nil && interval >= time.Second && interval%time.Second == 0 && int(interval/time.Second) <= service.Health.TimeoutSeconds {
			service.Health.IntervalSeconds = int(interval / time.Second)
		} else {
			c.require(at, "health-timing", c.evidence(name, "healthcheck", "interval"))
		}
	}
	for _, member := range []string{"timeout", "retries", "start_period"} {
		if _, ok := settings[member]; ok {
			c.require(at, "health-timing", c.evidence(name, "healthcheck", member))
		}
	}
}

func (c *composeDraft) mounts(service *Service, at, name string, value any) {
	at += ".volumes"
	for index, mount := range stringItems(value) {
		evidence := c.evidence(name, "volumes", strconv.Itoa(index))
		match := composeVolume.FindStringSubmatch(mount)
		volume := strings.ToLower(strings.NewReplacer("_", "-", ".", "-").Replace(match[1]))
		switch {
		case c.owners[match[1]] > 1:
			c.require(at, "shared-volume", evidence)
		case strings.HasSuffix(mount, ":ro"):
			c.require(at, "unsupported-feature", evidence)
		case !namePattern.MatchString(volume) || !shareable(volume) || slices.ContainsFunc(c.draft.Services, func(s Service) bool {
			return slices.ContainsFunc(s.Volumes, func(v Volume) bool { return v.Name == volume })
		}):
			c.require(at, "invalid-name", evidence)
		default:
			service.Volumes = append(service.Volumes, Volume{volume, match[2]})
		}
	}
	if len(service.Volumes) > 0 {
		c.signal(at, ConfidenceHigh, c.evidence(name, "volumes"))
	}
}

func (c *composeDraft) resources(service *Service, at, name string, accepted map[string]any) {
	at += ".resources"
	confidence, evidence := ConfidenceDefault, []Evidence{}
	if value, ok := accepted["cpus"]; ok {
		number, isNumber := value.(float64)
		if text, ok := value.(string); ok {
			parsed, err := strconv.ParseFloat(text, 64)
			number, isNumber = parsed, err == nil
		}
		if millis := number * 1000; isNumber && millis >= 1 && millis <= maxCPUMillis && millis == float64(int(millis)) {
			service.Resources.CPUMillis = int(millis)
			confidence, evidence = ConfidenceHigh, append(evidence, c.evidence(name, "cpus"))
		} else {
			c.require(at, "limit-out-of-range", c.evidence(name, "cpus"))
		}
	}
	if value, ok := accepted["mem_limit"].(string); ok {
		size := 0
		if match := memorySize.FindStringSubmatch(strings.ToLower(value)); match != nil {
			size, _ = strconv.Atoi(match[1])
			if match[2][0] == 'g' {
				size *= 1024
			}
		}
		if size >= 1 && size <= maxMemoryMiB {
			service.Resources.MemoryMiB = size
			confidence, evidence = ConfidenceHigh, append(evidence, c.evidence(name, "mem_limit"))
		} else {
			c.require(at, "limit-out-of-range", c.evidence(name, "mem_limit"))
		}
	}
	c.signal(at, confidence, evidence...)
}
