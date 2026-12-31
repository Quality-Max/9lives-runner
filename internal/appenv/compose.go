package appenv

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/strictjson"
)

// The version 1 Compose subset. A Compose file is only ever an input to
// writing a recipe: the engine never hands one to Docker, so whatever is not
// listed here cannot take effect. Members outside the subset are rejected
// rather than ignored, because dropping one would change the application.
var (
	composeTop     = []string{"name", "version", "services", "volumes"}
	composeService = []string{"image", "build", "command", "entrypoint", "working_dir", "user", "init", "environment", "depends_on", "healthcheck", "ports", "expose", "volumes", "cpus", "mem_limit", "restart"}
	composeBuild   = []string{"context", "dockerfile", "target", "args"}
	composeHealth  = []string{"test", "interval", "timeout", "retries", "start_period"}

	// Members that give a workload host privileges, named separately so the
	// rejection says why.
	composePrivileged = []string{"privileged", "cap_add", "devices", "device_cgroup_rules", "pid", "ipc", "userns_mode", "uts", "cgroup", "cgroup_parent", "security_opt", "sysctls", "gpus", "runtime", "credential_spec", "use_api_socket"}
	composeNetwork    = []string{"network_mode", "networks", "extra_hosts", "links", "external_links", "dns"}
	composeSecrets    = []string{"env_file", "secrets", "configs"}

	composePort   = regexp.MustCompile(`^(?:(?:127\.0\.0\.1:)?[0-9]{0,5}:)?[0-9]{1,5}(?:/tcp)?$`)
	composeVolume = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9_.-]*):(/[^:]*)(?::(?:rw|ro))?$`)
	composeName   = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9_-]{0,62})$`)
)

// CheckCompose reports whether a Compose document is inside the version 1
// subset. It takes the JSON form of the file as written, before anything
// interpolates, merges or includes. A YAML reader in front of it must refuse
// duplicate keys, anchors, aliases, merge keys and custom tags, and must not
// use `docker compose config`, which reads .env and expands variables.
func CheckCompose(raw []byte) error {
	if len(raw) > MaxRecipeBytes {
		return reject("too-large", "")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if strictjson.Value(d) != nil {
		return reject("invalid-json", "")
	}
	if _, err := d.Token(); err != io.EOF {
		return reject("invalid-json", "")
	}
	var document any
	if json.Unmarshal(raw, &document) != nil {
		return reject("invalid-json", "")
	}
	top, ok := document.(map[string]any)
	if !ok {
		return reject("invalid-schema", "document")
	}
	if err := composeMembers(top, composeTop, "document"); err != nil {
		return err
	}
	if err := composeLiterals(document, "document"); err != nil {
		return err
	}
	for _, name := range []string{"name", "version"} {
		if value, ok := top[name]; ok && !isString(value) {
			return reject("invalid-schema", name)
		}
	}
	declared := map[string]bool{}
	if value, ok := top["volumes"]; ok {
		volumes, ok := value.(map[string]any)
		if !ok {
			return reject("invalid-schema", "volumes")
		}
		for name, options := range volumes {
			// Driver options can turn a named volume into a host bind mount,
			// and an external volume belongs to something else.
			if settings, ok := options.(map[string]any); !ok || len(settings) > 0 {
				return reject("unsafe-mount", "volumes")
			}
			declared[name] = true
		}
	}
	services, ok := top["services"].(map[string]any)
	if !ok || len(services) == 0 || len(services) > maxServices {
		return reject("invalid-count", "services")
	}
	names := make([]string, 0, len(services))
	for name := range services {
		if !composeName.MatchString(name) {
			return reject("invalid-name", "services")
		}
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if err := composeCheckService(services, name, declared); err != nil {
			return err
		}
	}
	return nil
}

func composeCheckService(services map[string]any, name string, volumes map[string]bool) error {
	at := "services." + name
	service, ok := services[name].(map[string]any)
	if !ok {
		return reject("invalid-schema", at)
	}
	if err := composeMembers(service, composeService, at); err != nil {
		return err
	}
	_, image := service["image"]
	build, built := service["build"]
	if image == built {
		return reject("image-or-build", at)
	}
	if image && !isString(service["image"]) {
		return reject("invalid-schema", at+".image")
	}
	if built {
		if err := composeCheckBuild(build, at+".build"); err != nil {
			return err
		}
	}
	for _, member := range []string{"command", "entrypoint"} {
		// The string form is split by shell rules; the recipe has none.
		if value, ok := service[member]; ok && !stringList(value) {
			return reject("shell-form", at+"."+member)
		}
	}
	for _, member := range []string{"working_dir", "user", "mem_limit"} {
		if value, ok := service[member]; ok && !isString(value) {
			return reject("invalid-schema", at+"."+member)
		}
	}
	if value, ok := service["restart"]; ok && value != "no" {
		return reject("unsupported-feature", at+".restart")
	}
	if value, ok := service["init"]; ok {
		if _, ok := value.(bool); !ok {
			return reject("invalid-schema", at+".init")
		}
	}
	if value, ok := service["cpus"]; ok && !isScalar(value) {
		return reject("invalid-schema", at+".cpus")
	}
	if value, ok := service["environment"]; ok {
		if err := composeAssignments(value, at+".environment"); err != nil {
			return err
		}
	}
	if err := composeCheckDependencies(services, service["depends_on"], at+".depends_on"); err != nil {
		return err
	}
	if value, ok := service["healthcheck"]; ok {
		health, ok := value.(map[string]any)
		if !ok {
			return reject("invalid-schema", at+".healthcheck")
		}
		if err := composeMembers(health, composeHealth, at+".healthcheck"); err != nil {
			return err
		}
		test, ok := health["test"].([]any)
		if !ok || !stringList(health["test"]) || len(test) < 2 || test[0] != "CMD" {
			return reject("shell-form", at+".healthcheck.test")
		}
	}
	for _, member := range []string{"ports", "expose"} {
		if err := composeCheckPorts(service[member], member == "ports", at+"."+member); err != nil {
			return err
		}
	}
	if value, ok := service["volumes"]; ok {
		mounts, ok := value.([]any)
		if !ok {
			return reject("invalid-schema", at+".volumes")
		}
		for i, mount := range mounts {
			// Only "name:/path". The long form adds bind, cluster and npipe
			// types, and a source with a separator is a host path.
			text, _ := mount.(string)
			match := composeVolume.FindStringSubmatch(text)
			if match == nil || !volumes[match[1]] || !safeMountTarget(match[2]) {
				return reject("unsafe-mount", indexed(at+".volumes", i))
			}
		}
	}
	return nil
}

func composeCheckBuild(value any, at string) error {
	build, ok := value.(map[string]any)
	if !ok {
		context, ok := value.(string)
		if !ok {
			return reject("invalid-schema", at)
		}
		build = map[string]any{"context": context}
	}
	if err := composeMembers(build, composeBuild, at); err != nil {
		return err
	}
	context, _ := build["context"].(string)
	// "./app" is the usual spelling; anything else must already be clean.
	if context = strings.TrimSuffix(strings.TrimPrefix(context, "./"), "/"); context != "." && context != "" && !cleanRepoPath(context) || build["context"] == nil || build["context"] == "" || build["context"] == "/" {
		return reject("invalid-path", at+".context")
	}
	if dockerfile, ok := build["dockerfile"]; ok {
		if text, _ := dockerfile.(string); !cleanRepoPath(text) {
			return reject("invalid-path", at+".dockerfile")
		}
	}
	if target, ok := build["target"]; ok && !isString(target) {
		return reject("invalid-schema", at+".target")
	}
	if args, ok := build["args"]; ok {
		return composeAssignments(args, at+".args")
	}
	return nil
}

func composeCheckDependencies(services map[string]any, value any, at string) error {
	var names []string
	switch value := value.(type) {
	case nil:
	case []any:
		for _, item := range value {
			name, _ := item.(string)
			names = append(names, name)
		}
	case map[string]any:
		for name, settings := range value {
			options, ok := settings.(map[string]any)
			if !ok || len(options) != 1 || !slices.Contains([]any{"service_started", "service_healthy", "service_completed_successfully"}, options["condition"]) {
				return reject("unsupported-feature", at)
			}
			names = append(names, name)
		}
	default:
		return reject("invalid-schema", at)
	}
	for _, name := range names {
		if _, ok := services[name]; !ok {
			return reject("unknown-reference", at)
		}
	}
	return nil
}

func composeCheckPorts(value any, published bool, at string) error {
	if value == nil {
		return nil
	}
	ports, ok := value.([]any)
	if !ok {
		return reject("invalid-schema", at)
	}
	for i, port := range ports {
		at := indexed(at, i)
		switch port := port.(type) {
		case float64:
			if port < 1 || port > 65535 || port != float64(int(port)) {
				return reject("invalid-port", at)
			}
		case string:
			if !composePort.MatchString(port) || (!published && strings.Contains(port, ":")) {
				return reject("invalid-port", at)
			}
		default:
			return reject("unsupported-feature", at)
		}
	}
	return nil
}

// composeAssignments accepts both spellings of environment and args. A name
// without a value copies the caller's variable into the workload.
func composeAssignments(value any, at string) error {
	switch value := value.(type) {
	case map[string]any:
		for _, item := range value {
			if !isScalar(item) {
				return reject("invalid-schema", at)
			}
		}
	case []any:
		for i, item := range value {
			text, ok := item.(string)
			if !ok {
				return reject("invalid-schema", indexed(at, i))
			}
			if !strings.Contains(text, "=") {
				return reject("host-environment", indexed(at, i))
			}
		}
	default:
		return reject("invalid-schema", at)
	}
	return nil
}

// composeMembers names the reason for a known dangerous member and never
// echoes an unknown one.
func composeMembers(object map[string]any, allowed []string, at string) error {
	for _, group := range []struct {
		code    string
		members []string
	}{
		{"privileged-workload", composePrivileged}, {"host-network", composeNetwork}, {"host-environment", composeSecrets},
		{"compose-include", []string{"include", "extends"}}, {"unsafe-mount", []string{"volumes_from", "tmpfs"}},
	} {
		for _, member := range group.members {
			if _, ok := object[member]; ok && !slices.Contains(allowed, member) {
				return reject(group.code, at+"."+member)
			}
		}
	}
	for member := range object {
		if !slices.Contains(allowed, member) {
			return reject("unsupported-feature", at)
		}
	}
	return nil
}

// composeLiterals rejects "$" in every string and member name. "$$" is the
// Compose escape, which would mean something else in a recipe.
func composeLiterals(value any, at string) error {
	switch value := value.(type) {
	case string:
		if strings.Contains(value, "$") {
			return reject("interpolation", at)
		}
	case []any:
		for _, item := range value {
			if err := composeLiterals(item, at); err != nil {
				return err
			}
		}
	case map[string]any:
		for member, item := range value {
			if strings.Contains(member, "$") {
				return reject("interpolation", at)
			}
			if err := composeLiterals(item, at); err != nil {
				return err
			}
		}
	}
	return nil
}

func isString(value any) bool { _, ok := value.(string); return ok }

func isScalar(value any) bool {
	switch value.(type) {
	case string, bool, float64:
		return true
	}
	return false
}

func stringList(value any) bool {
	items, ok := value.([]any)
	return ok && len(items) > 0 && !slices.ContainsFunc(items, func(item any) bool { return !isString(item) })
}
