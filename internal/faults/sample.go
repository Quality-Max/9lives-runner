package faults

import (
	"regexp"
	"slices"
	"strings"
)

const (
	maxSamples = 20
	// maxURLBytes is where the helper cuts a sample's URL.
	maxURLBytes = 512
	redacted    = "[REDACTED]"
	secretName  = `(?:x[_-])?(?:access[_-]?token|refresh[_-]?token|id[_-]?token|api[_-]?key|api[_-]?token|auth(?:orization)?|client[_-]?secret|jwt|password|passwd|secret|session(?:[_-]?id)?|sid|token)`
)

var (
	telemetryToken = regexp.MustCompile("(/array/)[^/\\s'\"`<>]+(/config\\b)")
	urlUserinfo    = regexp.MustCompile(`(?i)(https?://)[^\s/@]+@`)
	parameter      = regexp.MustCompile(`(?i)([?&]` + secretName + `=)[^&#\s]*`)
	assignment     = regexp.MustCompile(`(?i)\b(` + secretName + `[A-Za-z0-9_-]*=)[^\s&]+`)
	webToken       = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{5,}\.eyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]*`)

	// What precedes a redacted value, for a prefix that ends inside it.
	beforeValue = regexp.MustCompile(`(?i)\b` + secretName + `[A-Za-z0-9_-]*=$`)
	// The characters a browser leaves in a path. No query, fragment, space,
	// control character, quote or backslash is among them.
	urlPath = regexp.MustCompile("^/[A-Za-z0-9!$%&'()*+,./:;=@\\[\\]^_{|}~-]*$")
)

// sampleURL is the text the helper reports for a URL without a query: sampleUrl
// in packages/browser-checks/src/fault-scenario.ts. Both are held to
// testdata/faults/sample-urls.json.
func sampleURL(url string) string {
	url = telemetryToken.ReplaceAllString(url, "${1}"+redacted+"${2}")
	url = urlUserinfo.ReplaceAllString(url, "${1}"+redacted+"@")
	url = parameter.ReplaceAllString(url, "${1}"+redacted)
	url = assignment.ReplaceAllString(url, "${1}"+redacted)
	url = webToken.ReplaceAllString(url, redacted)
	return url[:min(len(url), maxURLBytes)]
}

// permits reports whether a sample's URL is one the fault can match, as the
// helper writes it: on the origin, with a path that fits, already redacted.
func (s Check) permits(url string) bool {
	origin := s.Fault.Origin
	if origin == "" {
		origin = s.Origin
	}
	path, found := strings.CutPrefix(url, origin)
	if origin == "" || !found || !urlPath.MatchString(path) || sampleURL(url) != url {
		return false
	}
	prefix, open := strings.CutSuffix(s.Fault.Path, "*")
	if !open {
		return url == sampleURL(origin+prefix)
	}
	return startsWith(path, prefix, len(url) == maxURLBytes)
}

// startsWith reports whether a redacted path can come from one that starts
// with prefix. A marker stands for text only where the redaction puts one, and
// a path that was cut may end early.
func startsWith(path, prefix string, cut bool) bool {
	done := ""
	for prefix != "" {
		switch {
		case path == "":
			return cut
		case path[0] == prefix[0]:
			done += path[:1]
			path, prefix = path[1:], prefix[1:]
			continue
		case !strings.HasPrefix(path, redacted):
			return cut && strings.HasPrefix(redacted, path)
		}
		hidden := -1
		switch {
		case beforeValue.MatchString(done):
			hidden = strings.IndexByte(prefix, '&')
		case strings.HasSuffix(done, "/array/"):
			hidden = strings.IndexByte(prefix, '/')
		case strings.HasSuffix(done, "://"):
			hidden = strings.IndexByte(prefix, '@')
		case strings.HasPrefix(prefix, "eyJ") || strings.HasPrefix("eyJ", prefix):
			hidden = strings.IndexFunc(prefix, func(char rune) bool {
				return !strings.ContainsRune("-_.", char) && (char < '0' || char > '9') && (char < 'A' || char > 'Z') && (char < 'a' || char > 'z')
			})
		default:
			return false
		}
		if hidden < 0 {
			return true
		}
		done += redacted
		path, prefix = path[len(redacted):], prefix[hidden:]
	}
	return true
}

// accounted reports whether the samples are the first matching requests of the
// counts. A request gets the fault until "times" is used up, then passes
// through, and after the fault is lifted there is no other outcome.
func (s Check) accounted(counts Requests) bool {
	total := map[RequestOutcome]int{injected: counts.Injected, passedThrough: counts.PassedThrough, afterLift: counts.AfterLift}
	total[unfinished] = counts.Matched - counts.Injected - counts.PassedThrough - counts.AfterLift
	if total[unfinished] < 0 || len(counts.Samples) != min(counts.Matched, maxSamples) {
		return false
	}
	before := counts.Matched - counts.AfterLift
	faulted := before
	if s.Fault.Times != nil {
		faulted = min(before, *s.Fault.Times)
	}
	if counts.PassedThrough != before-faulted {
		return false
	}
	sampled := map[RequestOutcome]int{}
	for index, sample := range counts.Samples {
		possible := []RequestOutcome{injected, unfinished}
		if index >= before {
			possible = []RequestOutcome{afterLift}
		} else if index >= faulted {
			possible = []RequestOutcome{passedThrough}
		}
		if !slices.Contains(possible, sample.Outcome) || sample.Method != s.Fault.Method ||
			!slices.Contains(ResourceTypes, sample.ResourceType) || !s.permits(sample.URL) {
			return false
		}
		sampled[sample.Outcome]++
	}
	for outcome, count := range total {
		// Requests beyond the samples can only add to a count.
		if sampled[outcome] > count || counts.Matched <= maxSamples && sampled[outcome] != count {
			return false
		}
	}
	return true
}
