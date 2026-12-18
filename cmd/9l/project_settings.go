package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Quality-Max/9lives-runner/internal/adapters/playwrightsdk"
	"github.com/Quality-Max/9lives-runner/internal/runner"
	"github.com/Quality-Max/9lives-runner/internal/strictjson"
)

// projectSettingsPath is the committed project file, read from the
// directory 9l runs in, beside the default receipt directory (#383).
const projectSettingsPath = ".9lives/config.json"

const (
	maxProjectSettingsBytes = 64 << 10
	maxProjectPassEnvNames  = 256
	maxProjectWorkers       = 256
	maxProjectTargets       = 16
	maxProjectTimeout       = 24 * time.Hour
)

// projectSettings is the closed, data-only schema of the project file. It
// holds environment variable names, never values, and nothing in it runs.
type projectSettings struct {
	Version int                 `json:"version"`
	PassEnv []string            `json:"passEnv,omitempty"`
	Run     *projectRunSettings `json:"run,omitempty"`
}

type projectRunSettings struct {
	Workers *int     `json:"workers,omitempty"`
	Timeout *string  `json:"timeout,omitempty"`
	Targets []string `json:"targets,omitempty"`
}

// loadedSettings is a validated project file, or the zero value when the
// project has none.
type loadedSettings struct {
	Present bool
	SHA256  string
	PassEnv []string
	Workers int           // 0 when the file does not set it
	Timeout time.Duration // 0 when the file does not set it
	Targets []string      // target projects a run uses when its command line names none
}

// reference is what a run result records about the file.
func (settings loadedSettings) reference() *runner.ProjectSettings {
	if !settings.Present {
		return nil
	}
	return &runner.ProjectSettings{Path: projectSettingsPath, SHA256: settings.SHA256}
}

// loadProjectSettings reads and validates the project file in the current
// directory. A missing file is no settings; anything else that is not the
// closed schema is an error, so a typo never silently falls back to a
// default.
func loadProjectSettings() (loadedSettings, error) {
	info, err := os.Lstat(projectSettingsPath)
	if errors.Is(err, fs.ErrNotExist) {
		return loadedSettings{}, nil
	}
	if err != nil {
		return loadedSettings{}, fmt.Errorf("%s: cannot be read", projectSettingsPath)
	}
	if !info.Mode().IsRegular() {
		return loadedSettings{}, fmt.Errorf("%s: must be a regular file", projectSettingsPath)
	}
	file, err := os.Open(projectSettingsPath)
	if err != nil {
		return loadedSettings{}, fmt.Errorf("%s: cannot be read", projectSettingsPath)
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxProjectSettingsBytes+1))
	if err != nil {
		return loadedSettings{}, fmt.Errorf("%s: cannot be read", projectSettingsPath)
	}
	if len(raw) > maxProjectSettingsBytes {
		return loadedSettings{}, fmt.Errorf("%s: larger than %d KiB", projectSettingsPath, maxProjectSettingsBytes>>10)
	}
	return parseProjectSettings(raw)
}

func parseProjectSettings(raw []byte) (loadedSettings, error) {
	invalid := func(detail string) (loadedSettings, error) {
		return loadedSettings{}, fmt.Errorf("%s: %s", projectSettingsPath, detail)
	}
	if strictjson.Value(json.NewDecoder(bytes.NewReader(raw))) != nil {
		return invalid("not the settings schema: expected JSON without nulls or duplicate members")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var file projectSettings
	if err := decoder.Decode(&file); err != nil {
		return invalid("not the settings schema: " + err.Error())
	}
	if decoder.More() {
		return invalid("holds more than one JSON value")
	}
	// encoding/json matches member names without regard to case; the schema
	// is closed, so "passenv" is an unknown member, not passEnv.
	if member, ok := unknownMember(raw, []string{"version", "passEnv", "run"}, "run", []string{"workers", "timeout", "targets"}); !ok {
		return invalid(fmt.Sprintf("not the settings schema: unknown member %q", member))
	}
	if file.Version != 1 {
		return invalid(`"version" must be 1`)
	}
	sum := sha256.Sum256(raw)
	settings := loadedSettings{Present: true, SHA256: hex.EncodeToString(sum[:])}
	if len(file.PassEnv) > maxProjectPassEnvNames {
		return invalid(fmt.Sprintf(`"passEnv" lists more than %d names`, maxProjectPassEnvNames))
	}
	var names envNames
	for index, name := range file.PassEnv {
		// One name per entry: a comma would read as a list on the command line.
		if strings.IndexFunc(name, unicode.IsSpace) >= 0 || names.Set(name) != nil || len(names) != index+1 {
			return invalid(fmt.Sprintf(`"passEnv" entry %d must be one environment variable name without whitespace`, index+1))
		}
		settings.PassEnv = append(settings.PassEnv, names[len(names)-1])
	}
	if run := file.Run; run != nil {
		if run.Workers != nil {
			if *run.Workers < 1 || *run.Workers > maxProjectWorkers {
				return invalid(fmt.Sprintf(`"run.workers" must be between 1 and %d`, maxProjectWorkers))
			}
			settings.Workers = *run.Workers
		}
		if run.Timeout != nil {
			timeout, err := time.ParseDuration(*run.Timeout)
			if err != nil || timeout <= 0 || timeout > maxProjectTimeout {
				return invalid(`"run.timeout" must be a duration such as "25m", above 0 and at most 24h`)
			}
			settings.Timeout = timeout
		}
		if len(run.Targets) > maxProjectTargets {
			return invalid(fmt.Sprintf(`"run.targets" lists more than %d target projects`, maxProjectTargets))
		}
		for index, target := range run.Targets {
			if !playwrightsdk.ValidTarget(target) || slices.Contains(run.Targets[:index], target) {
				return invalid(fmt.Sprintf(`"run.targets" entry %d must be a distinct web:<app-alias>, android:<app-alias>, ios:<app-alias> or android-fake:<app-alias> project`, index+1))
			}
		}
		settings.Targets = slices.Clone(run.Targets)
	}
	return settings, nil
}

// unknownMember checks the exact member names of the document and of its
// nested object at key, and returns the first one outside the lists.
func unknownMember(raw []byte, top []string, key string, nested []string) (string, bool) {
	var members map[string]json.RawMessage
	if json.Unmarshal(raw, &members) != nil {
		return "", false
	}
	for name := range members {
		if !slices.Contains(top, name) {
			return name, false
		}
	}
	if inner, ok := members[key]; ok && string(bytes.TrimSpace(inner)) != "null" {
		var innerMembers map[string]json.RawMessage
		if json.Unmarshal(inner, &innerMembers) != nil {
			return key, false
		}
		for name := range innerMembers {
			if !slices.Contains(nested, name) {
				return key + "." + name, false
			}
		}
	}
	return "", true
}

// withProjectPassEnv is the file's names followed by the command line's, each
// once. The command line adds to the file's list; it never removes from it.
func withProjectPassEnv(settings loadedSettings, flags []string) envNames {
	merged := envNames{}
	for _, name := range append(slices.Clone(settings.PassEnv), flags...) {
		if !slices.Contains(merged, name) {
			merged = append(merged, name)
		}
	}
	return merged
}

// applyProjectPassEnv loads the project file for a command that forwards
// environment names, and merges its names into passEnv. It reports a usage
// error on errOut and returns false when the file is not valid.
func applyProjectPassEnv(passEnv *envNames, errOut io.Writer) (loadedSettings, bool) {
	settings, err := loadProjectSettings()
	if err != nil {
		fmt.Fprintln(errOut, "9l:", err)
		return loadedSettings{}, false
	}
	*passEnv = withProjectPassEnv(settings, *passEnv)
	return settings, true
}

// setFlags names the flags given on the command line.
func setFlags(flags *flag.FlagSet) map[string]bool {
	set := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { set[f.Name] = true })
	return set
}

// defaultRunWorkers is run's built-in parallelism.
func defaultRunWorkers() int { return min(runtime.GOMAXPROCS(0), 8) }

// defaultRunTimeout is run's built-in per-job timeout.
const defaultRunTimeout = 5 * time.Minute
