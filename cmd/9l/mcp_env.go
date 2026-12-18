package main

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

const (
	mcpEnvNamePattern   = "^[A-Za-z_][A-Za-z0-9_]{0,127}$"
	mcpMaxEnvValueBytes = 8 << 10
	mcpMaxEnvBytes      = 32 << 10
)

var mcpEnvName = regexp.MustCompile(mcpEnvNamePattern)

// mcpEnvSchema is what a client is told about a per-call environment. The
// name pattern, the count and the size limits are enforced by
// resolveEnvironment, whose errors state them; repeating them in each of the
// four places the schema is advertised would cost every session their tokens.
var mcpEnvSchema = map[string]any{
	"type":                 "object",
	"description":          "Test environment for this call. Names must be enabled at server startup.",
	"additionalProperties": map[string]any{"type": "string"},
}

type mcpCallEnv struct {
	Names  []string
	Values map[string]string `json:"-"`
}

// resolveCallEnv captures exactly the listed values that execution can use.
// The map stays private to the call, including through healing reruns.
func (s *mcpServer) resolveCallEnv(raw json.RawMessage) (mcpCallEnv, error) {
	return resolveEnvironment(raw, s.passEnv, func(name string) bool { return slices.Contains(s.allowEnv, name) })
}

func resolveEnvironment(raw json.RawMessage, passEnv []string, allowed func(string) bool) (mcpCallEnv, error) {
	env := mcpCallEnv{Names: slices.Clone(passEnv), Values: make(map[string]string, len(passEnv))}
	for _, name := range passEnv {
		if value, ok := os.LookupEnv(name); ok {
			env.Values[name] = value
		}
	}
	if len(raw) == 0 {
		slices.Sort(env.Names)
		return env, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if opening, err := decoder.Token(); err != nil || opening != json.Delim('{') {
		return mcpCallEnv{}, toolError{"env must be an object"}
	}
	seen := map[string]bool{}
	total := 0
	for decoder.More() {
		key, err := decoder.Token()
		name, ok := key.(string)
		if err != nil || !ok || !mcpEnvName.MatchString(name) {
			return mcpCallEnv{}, toolError{"invalid env variable name"}
		}
		if reservedMCPEnv(name) {
			return mcpCallEnv{}, toolError{"env variable is reserved"}
		}
		// Exact spelling is required, including on Windows, where aliases of
		// the same OS key could otherwise produce an ambiguous snapshot.
		if runtime.GOOS == "windows" {
			for _, configured := range env.Names {
				if configured != name && strings.EqualFold(configured, name) {
					return mcpCallEnv{}, toolError{"env variable conflicts with a configured name"}
				}
			}
		}
		if seen[name] || len(seen) == runner.MaxPassEnvNames {
			return mcpCallEnv{}, toolError{"env must contain at most 64 distinct keys with no duplicates"}
		}
		forwarded := slices.Contains(passEnv, name)
		if !forwarded && !allowed(name) {
			return mcpCallEnv{}, toolError{"env variable is not allowed at server startup"}
		}
		var value *string
		if decoder.Decode(&value) != nil || value == nil {
			return mcpCallEnv{}, toolError{"env values must be strings"}
		}
		total += len(name) + len(*value)
		if len(*value) > mcpMaxEnvValueBytes || total > mcpMaxEnvBytes || strings.ContainsRune(*value, 0) {
			return mcpCallEnv{}, toolError{"env values must be NUL-free and fit within 8 KiB per value and 32 KiB across keys and values"}
		}
		seen[name] = true
		if !forwarded {
			env.Names = append(env.Names, name)
		}
		env.Values[name] = *value
	}
	slices.Sort(env.Names)
	return env, nil
}

func reservedMCPEnv(name string) bool {
	name = strings.ToUpper(name)
	if runner.InheritedByWorkers(name) {
		return true
	}
	switch name {
	case "CI", "PWD", "OLDPWD", "ENV", "BASH_ENV", "GCONV_PATH", "BASHOPTS", "SHELLOPTS", "ELECTRON_RUN_AS_NODE":
		return true
	}
	for _, prefix := range []string{"NINELIVES_", "PLAYWRIGHT_", "PW_", "NODE_", "NPM_", "LD_", "DYLD_", "BASH_FUNC_", "TS_NODE_", "TSX_"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}
