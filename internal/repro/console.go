package repro

import (
	"regexp"
	"strings"
	"unicode"
)

// The scan reduces every absolute URL in a console text to scheme, host and
// path. A spec has to recognize the original text, whose URLs still carry
// what was removed, without containing or printing it.

var (
	urlScheme    = regexp.MustCompile(`(?i)(?:https?|wss?)://`)
	volatileText = regexp.MustCompile(`\[REDACTED\]|[0-9a-fA-F-]{8,}|[0-9]+`)
	letters      = regexp.MustCompile(`\pL`)
)

// nextURL finds the first absolute URL of a text as the scan delimits it: up
// to its closing quote when it is quoted, else up to whitespace. quote is
// zero for an unquoted one.
func nextURL(text string) (start, body, end int, quote byte, ok bool) {
	scheme := urlScheme.FindStringIndex(text)
	if scheme == nil {
		return 0, 0, 0, 0, false
	}
	start, body = scheme[0], scheme[1]
	if start > 0 && strings.IndexByte("\"'`", text[start-1]) >= 0 {
		if length := strings.IndexByte(text[body:], text[start-1]); length >= 0 {
			return start, body, body + length, text[start-1], true
		}
	}
	length := strings.IndexFunc(text[body:], unicode.IsSpace)
	if length < 0 {
		length = len(text) - body
	}
	return start, body, body + length, 0, true
}

// withoutURLSecrets removes credentials, query and fragment from every
// absolute URL. It changes nothing in a finding the scan reported.
func withoutURLSecrets(text string) string {
	var result strings.Builder
	for {
		_, body, end, _, ok := nextURL(text)
		if !ok {
			result.WriteString(text)
			return result.String()
		}
		address := text[body:end]
		rest := ""
		if cut := strings.IndexFunc(address, func(r rune) bool { return unicode.IsSpace(r) || r == '?' || r == '#' }); cut >= 0 {
			if address[cut] != '?' && address[cut] != '#' {
				rest = address[cut:]
			}
			address = address[:cut]
		}
		authority, path, slash := strings.Cut(address, "/")
		authority = authority[strings.LastIndexByte(authority, '@')+1:]
		if slash {
			path = "/" + withoutURLSecrets(path)
		}
		result.WriteString(text[:body] + authority + path)
		text = rest + text[end:]
	}
}

// messagePattern matches a reported console text in later page loads. Each
// URL may carry the credentials, query and fragment the scan removed, and
// outside URLs numbers, long hexadecimal IDs and redacted values may differ.
// Everything else has to be the same, a URL's host and path included. It is
// empty when nothing but redacted text identifies the message.
func messagePattern(text string) string {
	if !letters.MatchString(strings.ReplaceAll(text, redacted, "")) {
		if strings.Contains(text, redacted) {
			return ""
		}
		return "^" + regexp.QuoteMeta(text) + "$"
	}
	// The scan keeps the first 1000 characters of a message and redaction can
	// shorten those, so the end of a long text is not the end of the message.
	limit := 900
	if strings.Contains(text, redacted) {
		limit = 200
	}
	whole := len(text) < limit
	var pattern strings.Builder
	pattern.WriteString("^")
	for {
		_, body, end, quote, ok := nextURL(text)
		if !ok {
			pattern.WriteString(generalized(text))
			break
		}
		// body follows the scheme, which generalized leaves as it is.
		pattern.WriteString(generalized(text[:body]) + `(?:[^\s/?#]*@)?`)
		pattern.WriteString(strings.ReplaceAll(regexp.QuoteMeta(text[body:end]), regexp.QuoteMeta(redacted), `\S+`))
		if quote != 0 {
			pattern.WriteString(`(?:[?#][^` + string(quote) + `]*)?`)
		} else {
			pattern.WriteString(`(?:[?#]\S*)?`)
		}
		text = text[end:]
	}
	if whole {
		pattern.WriteString("$")
	}
	return pattern.String()
}

func generalized(text string) string {
	var pattern strings.Builder
	last := 0
	for _, span := range volatileText.FindAllStringIndex(text, -1) {
		pattern.WriteString(regexp.QuoteMeta(text[last:span[0]]))
		switch token := text[span[0]:span[1]]; {
		case token == redacted:
			pattern.WriteString(`\S+`)
		case !strings.ContainsAny(token, "0123456789"):
			pattern.WriteString(regexp.QuoteMeta(token))
		case len(token) >= 8:
			pattern.WriteString(`[0-9a-fA-F-]+`)
		default:
			pattern.WriteString(`[0-9]+`)
		}
		last = span[1]
	}
	pattern.WriteString(regexp.QuoteMeta(text[last:]))
	return pattern.String()
}

// scanID is the identity a scan gives each finding. Without it the message is
// the caller's own wording, which the page need not log literally.
var scanID = regexp.MustCompile(`^[0-9a-f]{12}$`)

func fromScan(finding map[string]any) bool { return scanID.MatchString(findingString(finding, "id")) }

func consoleTemplate(finding map[string]any, message string, typescript bool) (template, error) {
	kind, text, prefixed := "error", message, false
	for _, prefix := range []string{"error", "warning"} {
		if rest, ok := strings.CutPrefix(message, prefix+": "); ok {
			kind, text, prefixed = prefix, rest, true
		}
	}
	condition, setup := "msg.type() === "+quote(kind), ""
	// Every failed resource logs the same text; only its location differs.
	if strings.HasPrefix(text, "Failed to load resource") {
		if findingString(finding, "url") != "" {
			return requestTemplate(finding, message, typescript)
		}
		location := findingURL(findingString(nested(finding, "evidence"), "url"))
		if location == "" {
			return template{}, unsupported("console", "it does not name the resource that failed, and other resources log the same text")
		}
		setup = code(typescript, displayedURL)
		condition += " && displayed(msg.location().url) === displayed(" + quote(location) + ")"
	}
	matches, assumption := "", "The finding has no scan id, so its message is not taken as the literal console text: any console "+kind+" fails the spec."
	if prefixed && fromScan(finding) {
		pattern := messagePattern(text)
		if pattern == "" {
			return template{}, unsupported("console", "its text is redacted, so nothing tells it from another message")
		}
		setup += "  const reported = new RegExp(" + quote(pattern) + ");\n"
		matches = "reported.test(text)"
		assumption = "Matches the reported console text. Numbers and long hexadecimal IDs outside URLs may differ, and URLs may carry a query; widen the pattern if other parts change between loads."
	}
	count := "count += 1;"
	seen := func(text string) string {
		if matches == "" {
			return count
		}
		return "if (" + strings.Replace(matches, "text", text, 1) + ") " + count
	}
	before := setup + `  // Counted, not printed: a console text can contain what the scan withheld.
  let count = 0;
  page.on('console', (msg) => {
    if (!(` + condition + `)) return;
    ` + seen("msg.text()") + `
  });
`
	if kind == "error" {
		before += "  page.on('pageerror', (error) => {\n    " + seen("error.message") + "\n  });\n"
	}
	return template{
		before:      before,
		after:       "  expect(count, " + quote("console "+kind+"s matching the finding") + ").toBe(0);\n",
		assumptions: []string{assumption},
	}, nil
}

var (
	hiddenSibling = regexp.MustCompile(`This is request [0-9]+ of [0-9]+ different ones`)
	requestMethod = regexp.MustCompile(`^[A-Za-z-]{1,40}$`)
)

// requestTemplate asserts that one request, by URL and method, neither fails
// nor is answered with an error.
func requestTemplate(finding map[string]any, message string, typescript bool) (template, error) {
	category := findingString(finding, "category")
	target := findingURL(findingString(finding, "url"))
	switch {
	case strings.HasPrefix(message, "Request aborted by the page itself"):
		return template{}, unsupported(category, "a superseded prefetch is expected behavior, not a defect")
	case strings.HasPrefix(message, "More requests failed on this page"):
		return template{}, unsupported(category, "it counts requests without naming them; fix the listed ones and scan again")
	case hiddenSibling.MatchString(findingString(finding, "repro")):
		return template{}, unsupported(category, "it is one of several requests whose difference the scan does not show, so a spec cannot tell them apart; fix one and scan again")
	case target == "":
		return template{}, unsupported(category, "it needs the absolute http or https url of the failing request, without redacted parts")
	}
	mine, label := "displayed(request.url()) === target", "failures of "+target
	// One telemetry finding covers its endpoint for every method.
	if method := findingString(nested(finding, "evidence"), "method"); method != "" && category != "telemetry" {
		if !requestMethod.MatchString(method) {
			return template{}, unsupported(category, "its request method is not readable")
		}
		mine += " && request.method() === " + quote(method)
		label = "failures of " + method + " " + target
	}
	// A request the page cancels is a failure only when that was the finding.
	aborted := " && reason !== 'net::ERR_ABORTED'"
	if strings.Contains(message, "net::ERR_ABORTED") || strings.Contains(findingString(nested(finding, "evidence"), "failure"), "net::ERR_ABORTED") {
		aborted = ""
	}
	return template{
		before: code(typescript, displayedURL+`  const target = displayed(%s);
  const reported = (request‹: { url(): string; method(): string }›) => %s;
  const failures‹: string[]› = [];
  page.on('requestfailed', (request) => {
    const reason = request.failure()?.errorText ?? 'request failed';
    if (reported(request)%s) failures.push(reason);
  });
  page.on('response', (answer) => {
    if (reported(answer.request()) && answer.status() >= 400) failures.push('HTTP ' + answer.status());
  });
`, quote(target), mine, aborted),
		after:       code(typescript, "  expect(failures, %s).toEqual([]);\n", quote(label)),
		assumptions: []string{"Covers every request to this URL with the reported method, whatever its query; the spec also passes once the page no longer makes one."},
	}, nil
}
