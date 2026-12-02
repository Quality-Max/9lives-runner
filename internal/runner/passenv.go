package runner

import (
	"errors"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// A run may prepare several workers. Prefer the most actionable observation
// for each name, regardless of worker or retry order.
type passEnvDisposition int

const (
	passEnvUnobserved passEnvDisposition = iota
	passEnvForwarded
	passEnvUnset
	passEnvOverridden
	passEnvWithheld
)

type passEnvReport struct {
	mu       sync.Mutex
	names    map[string]passEnvDisposition
	omitted  int
	prepared bool
}

func newPassEnvReport(names []string) *passEnvReport {
	report := &passEnvReport{names: make(map[string]passEnvDisposition)}
	for _, name := range names {
		report.names[name] = passEnvUnobserved
	}
	for name := range report.names {
		if !reportableEnvName(name) {
			delete(report.names, name)
			report.omitted++
		}
	}
	return report
}

func (report *passEnvReport) observe(caller, overrides map[string]string, credentials []string) {
	report.mu.Lock()
	defer report.mu.Unlock()
	report.prepared = true
	for name, previous := range report.names {
		_, set := caller[name]
		disposition := passEnvForwarded
		switch {
		case isServiceCredential(name, credentials):
			disposition = passEnvWithheld
		case workerOverridesEnv(name, caller, overrides):
			disposition = passEnvOverridden
		case !set:
			disposition = passEnvUnset
		}
		report.names[name] = max(previous, disposition)
	}
}

func isServiceCredential(name string, credentials []string) bool {
	return slices.ContainsFunc(credentials, func(credential string) bool { return strings.EqualFold(name, credential) })
}

func workerOverridesEnv(name string, caller, overrides map[string]string) bool {
	if runtime.GOOS != "windows" {
		_, overridden := overrides[name]
		return overridden
	}
	// controlledEnvironment sorts the keys, and os/exec keeps the last
	// value when Windows treats case variants as the same name.
	key := strings.ToLower(name)
	var lastCaller string
	for candidate := range caller {
		if candidate > lastCaller && strings.ToLower(candidate) == key {
			lastCaller = candidate
		}
	}
	for candidate := range overrides {
		if candidate >= lastCaller && strings.ToLower(candidate) == key {
			return true
		}
	}
	return false
}

// summary is called after all attempts settle.
func (report *passEnvReport) summary() *PassedEnvironment {
	if !report.prepared {
		return nil
	}
	result := &PassedEnvironment{Forwarded: []string{}, Unset: []string{}, Omitted: report.omitted}
	for name, disposition := range report.names {
		switch disposition {
		case passEnvForwarded:
			result.Forwarded = append(result.Forwarded, name)
		case passEnvUnset:
			result.Unset = append(result.Unset, name)
		case passEnvOverridden:
			result.Overridden = append(result.Overridden, name)
		case passEnvWithheld:
			result.Withheld = append(result.Withheld, name)
		}
	}
	room := MaxPassEnvNames
	for _, list := range []*[]string{&result.Withheld, &result.Overridden, &result.Unset, &result.Forwarded} {
		slices.Sort(*list)
		if len(*list) > room {
			result.Omitted += len(*list) - room
			*list = (*list)[:room]
		}
		room -= len(*list)
	}
	return result
}

// Validate checks a saved name record before displaying it.
func (report PassedEnvironment) Validate() error {
	if report.Forwarded == nil || report.Unset == nil || report.Omitted < 0 ||
		len(report.Forwarded)+len(report.Unset)+len(report.Withheld)+len(report.Overridden) > MaxPassEnvNames {
		return errors.New("passEnv is not a bounded name record")
	}
	all := map[string]bool{}
	for _, list := range [][]string{report.Forwarded, report.Unset, report.Withheld, report.Overridden} {
		if !slices.IsSorted(list) {
			return errors.New("passEnv names are not sorted")
		}
		for _, name := range list {
			if !reportableEnvName(name) || all[name] {
				return errors.New("passEnv holds an invalid or duplicate name")
			}
			all[name] = true
		}
	}
	return nil
}

func reportableEnvName(name string) bool {
	if name == "" || len(name) > maxPassEnvNameBytes || !utf8.ValidString(name) || strings.ContainsRune(name, '=') {
		return false
	}
	return !strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) || r == utf8.RuneError })
}
