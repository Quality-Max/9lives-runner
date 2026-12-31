package appenv

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	dockerDirective = regexp.MustCompile(`(?i)^#\s*(syntax|escape)\s*=\s*(\S*)`)
	dockerHeredoc   = regexp.MustCompile(`(?:^|\s)[0-9]*<<-?\s*["']?[A-Za-z_]`)
	dockerRemote    = regexp.MustCompile(`(?i)^["\[\s]*(?:[a-z][a-z0-9+.-]*://|git@|github\.com/)`)
	dockerPlatform  = regexp.MustCompile(`^(?:\$BUILDPLATFORM|\$TARGETPLATFORM|\$\{BUILDPLATFORM\}|\$\{TARGETPLATFORM\}|linux/(?:amd64|arm64))$`)
)

// Flags version 1 accepts. An unlisted flag is rejected: it could name
// another image, a host resource or a relaxed sandbox.
var dockerFlags = map[string][]string{
	"FROM": {"platform"},
	"RUN":  {"mount"},
	"COPY": {"from", "chown", "chmod", "link", "parents", "exclude"},
	"ADD":  {"chown", "chmod", "link", "exclude"},
	"HEALTHCHECK": {
		"interval", "timeout", "start-period", "start-interval", "retries",
	},
}

var dockerInstructions = []string{"FROM", "RUN", "COPY", "ADD", "HEALTHCHECK", "ARG", "ENV", "LABEL", "WORKDIR", "USER", "EXPOSE", "VOLUME", "ENTRYPOINT", "CMD", "SHELL", "STOPSIGNAL"}

// dockerImages returns the external images a Dockerfile reads, in order, and
// rejects one that is not pinned by digest. A commit fixes the Dockerfile's
// text but not what a tag in it resolves to, so an approval over an unpinned
// base would cover different builds.
//
// It parses a deliberate subset and refuses what it cannot read with
// certainty. It does not judge what RUN downloads: the build egress list and
// the resulting artifact digest bound that.
func dockerImages(raw []byte, target, at string) ([]string, error) {
	var images []string
	external := func(reference, at string) error {
		if len(reference) > maxPath || !pinnedImage.MatchString(reference) {
			return reject("image-not-pinned", at)
		}
		if !slices.Contains(images, reference) {
			images = append(images, reference)
		}
		return nil
	}
	if err := readDockerfile(raw, target, at, external, nil); err != nil {
		return nil, err
	}
	return images, nil
}

// readDockerfile walks the instructions of the supported subset. external
// receives every image that is not a stage and decides whether to go on;
// observe, when set, receives each accepted instruction and its location.
func readDockerfile(raw []byte, target, at string, external func(reference, at string) error, observe func(statement, at string)) error {
	stages, count := map[string]bool{}, 0
	text := strings.ReplaceAll(strings.TrimPrefix(string(raw), "\ufeff"), "\r\n", "\n")
	if strings.ContainsAny(text, "\r\x00\v\f") {
		return reject("dockerfile-unsupported", at)
	}
	statement, first := "", 0 // the pending instruction and its first line
	started := false
	flush := func() error {
		pending := strings.TrimSpace(statement)
		statement = ""
		if pending == "" {
			return nil
		}
		where := at + ":" + strconv.Itoa(first)
		if err := dockerStatement(pending, where, stages, &count, external); err != nil {
			return err
		}
		if observe != nil {
			observe(pending, where)
		}
		return nil
	}
	continued := false
	for index, line := range strings.Split(text, "\n") {
		where := at + ":" + strconv.Itoa(index+1)
		line = strings.TrimRight(line, " \t")
		trimmed := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(trimmed, "#") {
			if match := dockerDirective.FindStringSubmatch(trimmed); match != nil && !started {
				if strings.EqualFold(match[1], "escape") {
					return reject("dockerfile-unsupported", where)
				}
				if err := external(match[2], where); err != nil {
					return err
				}
			}
			continue // also inside a continued instruction
		}
		if trimmed == "" {
			continue // BuildKit also skips blank lines inside an instruction
		}
		// Whether an escaped backslash continues a line has varied between
		// builders, and a wrong guess would hide the next line.
		if strings.HasSuffix(line, `\\`) {
			return reject("dockerfile-unsupported", where)
		}
		started = true
		if !continued {
			first = index + 1
		}
		statement += strings.TrimSuffix(line, `\`)
		if continued = strings.HasSuffix(line, `\`); continued {
			continue
		}
		if err := flush(); err != nil {
			return err
		}
	}
	if err := flush(); err != nil {
		return err
	}
	if count == 0 {
		return reject("dockerfile-unsupported", at)
	}
	if target != "" && !stages[strings.ToLower(target)] {
		return reject("unknown-reference", at)
	}
	return nil
}

func dockerStatement(statement, at string, stages map[string]bool, count *int, external func(string, string) error) error {
	fields := strings.Fields(statement)
	keyword, rest := strings.ToUpper(fields[0]), fields[1:]
	if !slices.Contains(dockerInstructions, keyword) || (*count == 0 && keyword != "FROM" && keyword != "ARG") {
		return reject("dockerfile-unsupported", at)
	}
	source := func(name string) error {
		if number, err := strconv.Atoi(name); err == nil && number >= 0 && number < *count {
			return nil
		}
		if stages[strings.ToLower(name)] {
			return nil
		}
		return external(name, at)
	}
	for len(rest) > 0 && strings.HasPrefix(rest[0], "--") {
		name, value, _ := strings.Cut(strings.TrimPrefix(rest[0], "--"), "=")
		// BuildKit unquotes and unescapes flags; refuse rather than imitate.
		if !slices.Contains(dockerFlags[keyword], name) || strings.ContainsAny(rest[0], `"'\`) {
			return reject("dockerfile-unsupported", at)
		}
		switch {
		case keyword == "FROM" && !dockerPlatform.MatchString(value):
			return reject("dockerfile-unsupported", at)
		case name == "from":
			if err := source(value); err != nil {
				return err
			}
		case name == "mount":
			for _, option := range strings.Split(value, ",") {
				key, value, _ := strings.Cut(option, "=")
				key = strings.ToLower(key)
				if key == "type" && !slices.Contains([]string{"cache", "tmpfs", "bind"}, value) {
					return reject("dockerfile-unsupported", at)
				}
				if key == "from" {
					if err := source(value); err != nil {
						return err
					}
				}
			}
		}
		rest = rest[1:]
	}
	switch keyword {
	case "FROM":
		if len(rest) != 1 && (len(rest) != 3 || !strings.EqualFold(rest[1], "AS") || !revision.MatchString(rest[2])) {
			return reject("dockerfile-unsupported", at)
		}
		if rest[0] != "scratch" && !stages[strings.ToLower(rest[0])] {
			if err := external(rest[0], at); err != nil {
				return err
			}
		}
		if len(rest) == 3 {
			stages[strings.ToLower(rest[2])] = true
		}
		*count++
	case "RUN", "COPY", "ADD":
		if dockerHeredoc.MatchString(statement) {
			return reject("dockerfile-unsupported", at)
		}
		if keyword == "ADD" && slices.ContainsFunc(rest, func(word string) bool { return dockerRemote.MatchString(word) || strings.Contains(word, "$") }) {
			return reject("dockerfile-unsupported", at)
		}
	}
	return nil
}
