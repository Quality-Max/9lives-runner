package repro

import (
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// A template applies the scan's own rule to a fresh page load, so the spec
// fails while the page still has the finding and passes once it does not. A
// finding without such a rule is refused: a spec that passes on the broken
// page reproduces nothing.
type template struct {
	// before runs ahead of navigation, after once the page settled.
	before, after string
	// scanViewport loads the page at the scan's default viewport, for
	// observables that depend on layout or on responsive images.
	scanViewport bool
	assumptions  []string
}

// Type annotations stand between ‹ and › and are dropped for a JavaScript
// file, which Playwright does not parse as TypeScript.
var typeAnnotation = regexp.MustCompile(`‹([^›]*)›`)

// code renders the fixed source of a template and then its values, so text
// from a finding is never read as template syntax.
func code(typescript bool, source string, values ...any) string {
	replacement := ""
	if typescript {
		replacement = "$1"
	}
	source = typeAnnotation.ReplaceAllString(source, replacement)
	if len(values) == 0 {
		return source
	}
	return fmt.Sprintf(source, values...)
}

const redacted = "[REDACTED]"

const withoutQuery = `  const withoutQuery = (url‹: string›) => url.split(/[?#]/)[0];
`

func templateFor(page *url.URL, finding map[string]any, typescript bool) (template, error) {
	message := findingString(finding, "message")
	switch category := findingString(finding, "category"); category {
	case "console":
		return consoleTemplate(finding, message, typescript), nil
	case "network", "telemetry":
		return requestTemplate(finding, message, typescript)
	case "links":
		return linkTemplate(finding, message, typescript)
	case "accessibility":
		return accessibilityTemplate(finding, message, typescript)
	case "seo":
		return seoTemplate(message, typescript)
	case "security_headers":
		return headerTemplate(message, typescript)
	case "cookies":
		return cookieTemplate(page, finding, message, typescript)
	case "mixed_content":
		return mixedContentTemplate(page, message, typescript)
	case "performance":
		return performanceTemplate(message, typescript)
	case "weight":
		return weightTemplate(finding, message, typescript)
	case "":
		return template{}, Error{"finding must be a scan_url finding with a category; nothing was written, because a spec for a page or a goal alone would pass without reproducing anything"}
	default:
		return template{}, Error{fmt.Sprintf("no reproduction template for category %q; nothing was written", truncate(category, 60))}
	}
}

// unsupported refuses a finding whose category has templates but whose
// message none of them can assert.
func unsupported(category, reason string) error {
	return Error{fmt.Sprintf("no reproduction template for this %s finding: %s; nothing was written", category, reason)}
}

func consoleTemplate(finding map[string]any, message string, typescript bool) template {
	kind, text, scanned := "error", "", false
	for _, prefix := range []string{"error", "warning"} {
		if rest, ok := strings.CutPrefix(message, prefix+": "); ok {
			kind, text, scanned = prefix, rest, true
		}
	}
	condition := "msg.type() === " + quote(kind)
	// Failed resources share one text; only the location tells them apart.
	if location := findingURL(findingString(nested(finding, "evidence"), "url")); scanned && strings.HasPrefix(text, "Failed to load resource") && location != "" {
		condition += " && msg.location().url.split(/[?#]/)[0] === " + quote(location)
	}
	result := template{before: code(typescript, `  const messages‹: string[]› = [];
  page.on('console', (msg) => {
    if (%s) messages.push(msg.text());
  });
`, condition)}
	if kind == "error" {
		result.before += "  page.on('pageerror', (error) => messages.push(error.message));\n"
	}
	if !scanned {
		result.after = code(typescript, "  expect(messages, %s).toEqual([]);\n", quote(firstNonEmpty(message, "the page logs no errors")))
		result.assumptions = []string{"The message does not start with error: or warning: as a scan_url finding does, so any console or page error fails the spec."}
		return result
	}
	result.after = code(typescript, `  const reported = new RegExp(%s);
  expect(messages.filter((text) => reported.test(text)), 'the reported console message').toEqual([]);
`, quote(messagePattern(text)))
	result.assumptions = []string{"Matches the reported console text with its numbers and long hexadecimal IDs generalized; widen the pattern if other parts of the text change between loads."}
	return result
}

var volatileText = regexp.MustCompile(`\[REDACTED\]|[0-9a-fA-F-]{8,}|[0-9]+`)

// messagePattern matches a console text across loads: digits, long
// hexadecimal IDs and redacted values may differ, everything else may not.
func messagePattern(text string) string {
	var pattern strings.Builder
	pattern.WriteString("^")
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
	// The scan keeps the first 1000 characters of a message, and redaction
	// can shorten those.
	if len(text) < 900 {
		pattern.WriteString("$")
	}
	return pattern.String()
}

func requestTemplate(finding map[string]any, message string, typescript bool) (template, error) {
	if strings.HasPrefix(message, "Request aborted by the page itself") {
		return template{}, unsupported("network", "a superseded prefetch is expected behavior, not a defect")
	}
	target := findingURL(findingString(finding, "url"))
	if target == "" {
		return template{}, unsupported("network", "it needs the absolute http or https url of the failing request")
	}
	return template{
		before: code(typescript, withoutQuery+`  const failures‹: string[]› = [];
  page.on('requestfailed', (request) => {
    if (withoutQuery(request.url()) === %[1]s) failures.push(request.failure()?.errorText ?? 'request failed');
  });
  page.on('response', (answer) => {
    if (withoutQuery(answer.url()) === %[1]s && answer.status() >= 400) failures.push('HTTP ' + answer.status());
  });
`, quote(target)),
		after: code(typescript, "  expect(failures, %s).toEqual([]);\n", quote("failed requests to "+target)),
	}, nil
}

var scannedLink = regexp.MustCompile(`^Link returned HTTP [0-9]+\.$`)

func linkTemplate(finding map[string]any, message string, typescript bool) (template, error) {
	target := findingURL(findingString(finding, "url"))
	switch {
	case strings.HasPrefix(message, "Link not requested"):
		return template{}, unsupported("links", "the scan did not request this link, so nothing was observed to be broken")
	case strings.HasPrefix(message, "Link check failed:") && message != "Link check failed: Network request failed.":
		return template{}, unsupported("links", "the scan's network policy or limits stopped the check, so nothing was observed to be broken")
	case target == "":
		return template{}, unsupported("links", "it needs the absolute http or https url of the link")
	case !scannedLink.MatchString(message) && !strings.HasPrefix(message, "Link check failed:"):
		// Not the scan's wording: the caller names a URL that must answer,
		// whether or not the page links to it.
		return template{after: code(typescript, `  const answer = await page.request.get(%s);
  expect(answer.status(), %s).toBeLessThan(400);
`, quote(findingString(finding, "url")), quote(message))}, nil
	}
	// The scan reports a link without its query, so the page's own links
	// supply the full URL. HEAD first, as the scan requests it.
	return template{
		after: code(typescript, withoutQuery+`  const links = await page.locator('a[href]').evaluateAll((anchors) => anchors.map((anchor) => (anchor‹ as HTMLAnchorElement›).href));
  const broken‹: string[]› = [];
  for (const link of new Set(links.filter((href) => withoutQuery(href) === %s))) {
    const answer = await page.request.head(link, { timeout: 10_000 })
      .catch(() => page.request.get(link, { timeout: 10_000 }))
      .catch(() => null);
    if (!answer || answer.status() >= 400) broken.push(answer ? 'HTTP ' + answer.status() : 'no answer');
  }
  expect(broken, %s).toEqual([]);
`, quote(target), quote("broken links to "+target)),
		assumptions: []string{"Checks the page's links to the reported URL; the spec also passes once the page no longer links there."},
	}, nil
}

// The scan's accessibility rules as predicates on one element.
var accessibilityRules = map[string]string{
	"Image is missing alt text.": `el.matches('img') && !el.getAttribute('alt')`,
	"Form control has no accessible label.": `el.matches('input:not([type="hidden"]), textarea, select')
      && !el.getAttribute('aria-label') && !el.getAttribute('aria-labelledby') && !el.closest('label')
      && !(el.id && document.querySelector('label[for="' + CSS.escape(el.id) + '"]'))`,
	"Interactive element has no accessible name.": `el.matches('button, a[href], [role="button"], [role="link"]')
      && !(el.textContent || el.getAttribute('aria-label') || el.getAttribute('title') || '').trim()`,
	"Element appears clickable but cannot be focused or activated from a keyboard.": `{
      const focusable = 'a[href], button, input, select, textarea, [tabindex]:not([tabindex="-1"])';
      const roles = ['button', 'checkbox', 'link', 'menuitem', 'menuitemcheckbox', 'menuitemradio', 'option', 'radio', 'switch', 'tab', 'treeitem'];
      const role = (el.getAttribute('role') || '').trim().split(/\s+/)[0];
      const clickable = roles.includes(role) || (!el.getAttribute('role') && getComputedStyle(el).cursor === 'pointer');
      const label = el.closest('label');
      return clickable && !el.closest(focusable) && !el.querySelector(focusable) && !(label && (label.control || label.querySelector(focusable)));
    }`,
}

var (
	headingCount   = regexp.MustCompile(`^Expected exactly one h1, found [0-9]+\.$`)
	testIDSelector = regexp.MustCompile(`^\[data-testid=(".*")\]$`)
)

func accessibilityTemplate(finding map[string]any, message string, typescript bool) (template, error) {
	if headingCount.MatchString(message) {
		return template{after: `  const headings = await page.evaluate(() => document.querySelectorAll('h1').length);
  expect(headings, 'h1 elements on the page').toBe(1);
`}, nil
	}
	rule, ok := accessibilityRules[message]
	if !ok {
		return template{}, unsupported("accessibility", "its message is not one of the scan's accessibility rules")
	}
	selector := findingString(finding, "selector")
	if selector == "" || strings.Contains(selector, redacted) {
		return template{}, unsupported("accessibility", "it needs the selector of the reported element")
	}
	// The scan writes a data-test attribute as data-testid as well.
	selector = testIDSelector.ReplaceAllString(selector, `[data-testid=$1], [data-test=$1]`)
	return template{
		after: code(typescript, `  const offenders = await page.evaluate((selector) => Array.from(document.querySelectorAll‹<HTMLElement>›(selector))
    .filter((el) => %s).length, %s);
  expect(offenders, %s).toBe(0);
`, rule, quote(selector), quote(message)),
		assumptions: []string{"Checks the element the scan's selector names; the spec also passes once nothing matches that selector, so confirm the element was fixed and not only moved."},
	}, nil
}

func seoTemplate(message string, typescript bool) (template, error) {
	switch message {
	case "Page title is missing or very short.":
		return template{after: "  expect((await page.title()).length, 'characters in the page title').toBeGreaterThanOrEqual(10);\n"}, nil
	case "Meta description is missing or very short.":
		return template{after: `  const description = await page.evaluate(() => document.querySelector('meta[name="description"]')?.getAttribute('content') ?? '');
  expect(description.length, 'characters in the meta description').toBeGreaterThanOrEqual(50);
`}, nil
	}
	return template{}, unsupported("seo", "its message is not one of the scan's title and description rules")
}

var missingHeader = regexp.MustCompile(`^Missing (content-security-policy|strict-transport-security|x-content-type-options|referrer-policy) header\.$`)

func headerTemplate(message string, typescript bool) (template, error) {
	match := missingHeader.FindStringSubmatch(message)
	if match == nil {
		return template{}, unsupported("security_headers", "it does not report one of the headers the scan requires as missing")
	}
	return template{
		after:       code(typescript, "  expect(response?.headers()[%s] ?? '', %s).not.toBe('');\n", quote(match[1]), quote(match[1]+" response header")),
		assumptions: []string{"Asserts that the header is present, as the scan does; assert its value too if a specific policy is required."},
	}, nil
}

const sessionCookie = `/(^|[._-])(sess|session|sid|auth|token|jwt|login|remember|csrf)([._-]|$)/i`

var (
	cookieMessage  = regexp.MustCompile(`^[0-9]+ (?:cookies?|session or authentication cookies?|third-party cookies?|known third-party trackers?) (.+)\.$`)
	cookieEvidence = regexp.MustCompile(` \(([^()/\s]+)/[^()]*\)$`)
	trackerHost    = regexp.MustCompile(` — ([a-z0-9.-]+) \([a-z-]+\)$`)
)

func cookieTemplate(page *url.URL, finding map[string]any, message string, typescript bool) (template, error) {
	if message == "Trackers loaded before the consent banner was answered." {
		return trackerTemplate(findingStrings(nested(finding, "evidence")["trackersBeforeConsent"], nil), typescript)
	}
	rule := ""
	if match := cookieMessage.FindStringSubmatch(message); match != nil {
		rule = strings.TrimPrefix(strings.TrimPrefix(match[1], "is "), "are ")
	}
	condition := ""
	switch rule {
	case "missing the Secure flag on an HTTPS page":
		if page.Scheme != "https" {
			return template{}, unsupported("cookies", "a missing Secure flag is reported only for an https url")
		}
		condition = "!cookie.secure"
	case "readable from JavaScript":
		condition = "!cookie.httpOnly && " + sessionCookie + ".test(cookie.name)"
	case "missing HttpOnly":
		condition = "!cookie.httpOnly && !" + sessionCookie + ".test(cookie.name)"
	case "set on this page":
		domains := findingStrings(finding["evidence"], cookieEvidence)
		if len(domains) == 0 {
			return template{}, unsupported("cookies", "its evidence names no cookie domain")
		}
		condition = quoteAll(domains) + ".includes(cookie.domain)"
	case "contacted during load":
		return trackerTemplate(findingStrings(finding["evidence"], trackerHost), typescript)
	case "SameSite=None without Secure", "has no explicit SameSite attribute", "have no explicit SameSite attribute":
		return template{}, unsupported("cookies", "Chromium drops SameSite=None cookies without Secure and Playwright reports an absent SameSite as Lax, so a spec cannot observe it")
	default:
		return template{}, unsupported("cookies", "its message is not one of the scan's cookie rules")
	}
	return template{after: code(typescript, `  const cookies = await page.context().cookies();
  const flagged = cookies.filter((cookie) => %s);
  expect(flagged.map((cookie) => cookie.name + ' (' + cookie.domain + cookie.path + ')'), %s).toEqual([]);
`, condition, quote(message))}, nil
}

func trackerTemplate(hosts []string, typescript bool) (template, error) {
	if len(hosts) == 0 {
		return template{}, unsupported("cookies", "its evidence names no tracker host")
	}
	return template{
		before: code(typescript, `  const contacted = new Set‹<string>›();
  page.on('request', (request) => {
    const host = new URL(request.url()).hostname;
    if (%s.includes(host)) contacted.add(host);
  });
`, quoteAll(hosts)),
		after:       "  expect(Array.from(contacted), 'trackers contacted without any consent').toEqual([]);\n",
		assumptions: []string{"Nothing on the page is clicked, so the spec asserts that the reported trackers wait for consent or are gone."},
	}, nil
}

var mixedContentMessage = regexp.MustCompile(`^[0-9]+ (active mixed-content subresource|passive mixed-content resource|form)s? `)

func mixedContentTemplate(page *url.URL, message string, typescript bool) (template, error) {
	match := mixedContentMessage.FindStringSubmatch(message)
	if match == nil {
		return template{}, unsupported("mixed_content", "it does not report insecure subresources or form actions")
	}
	if page.Scheme != "https" {
		return template{}, unsupported("mixed_content", "mixed content exists only on an https url")
	}
	if match[1] == "form" {
		return template{after: code(typescript, withoutQuery+`  const actions = await page.evaluate(() => Array.from(document.forms).map((form) => String(form.action)));
  expect(actions.filter((action) => action.startsWith('http:')).map(withoutQuery), 'form actions over HTTP').toEqual([]);
`)}, nil
	}
	types, markup := `['script', 'stylesheet', 'xhr', 'fetch', 'eventsource', 'manifest']`, `script[src], iframe[src], link[rel~="stylesheet"][href]`
	if strings.HasPrefix(match[1], "passive") {
		types, markup = `['image', 'media']`, `img[src], video[src], audio[src], source[src]`
	}
	// Chromium blocks or upgrades insecure subresources, so the markup is
	// read as well as the requests.
	return template{
		before: code(typescript, withoutQuery+`  const insecure = new Set‹<string>›();
  page.on('request', (request) => {
    if (request.url().startsWith('http:') && %s.includes(request.resourceType())) insecure.add(withoutQuery(request.url()));
  });
`, types),
		after: code(typescript, `  const declared = await page.evaluate((selector) => Array.from(document.querySelectorAll(selector))
    .map((el) => String((el‹ as HTMLScriptElement›).src || (el‹ as HTMLLinkElement›).href || '')), %s);
  for (const url of declared) if (url.startsWith('http:')) insecure.add(withoutQuery(url));
  expect(Array.from(insecure), 'subresources over HTTP').toEqual([]);
`, quote(markup)),
	}, nil
}

func performanceTemplate(message string, typescript bool) (template, error) {
	if !strings.HasPrefix(message, "Cumulative Layout Shift is ") {
		return template{}, unsupported("performance", "a paint or response time depends on the machine and network, so a threshold is not a deterministic assertion; compare repeated scans instead")
	}
	return template{
		scanViewport: true,
		before: code(typescript, `  await page.addInitScript(() => {
    const store = window‹ as any›;
    store.reproLayoutShift = 0;
    new PerformanceObserver((list) => {
      for (const entry of list.getEntries()‹ as any[]›) if (!entry.hadRecentInput) store.reproLayoutShift += entry.value;
    }).observe({ type: 'layout-shift', buffered: true });
  });
`),
		after: code(typescript, `  expect(await page.evaluate(() => PerformanceObserver.supportedEntryTypes), 'layout shifts are measured in Chromium only').toContain('layout-shift');
  const shift = await page.evaluate(() => (window‹ as any›).reproLayoutShift‹ as number›);
  expect(shift, 'Cumulative Layout Shift').toBeLessThanOrEqual(0.1);
`),
		assumptions: []string{viewportAssumption},
	}, nil
}

const viewportAssumption = "Loads the page at scan_url's default viewport, 1366x900; change it if the scan used another one."

// weightResources joins responses and resource timing as the scan does.
const weightResources = `  const timings = await page.evaluate(() => (performance.getEntries()‹ as PerformanceResourceTiming[]›)
    .filter((entry) => ['navigation', 'resource'].includes(entry.entryType))
    .map((entry) => ({ url: entry.entryType === 'navigation' ? location.href : entry.name, sent: entry.transferSize, body: entry.encodedBodySize })));
  const measured = new Map(timings.map((timing) => [timing.url, timing]‹ as const›));
  const resources = Array.from(new Set([...responses.keys(), ...measured.keys()])).map((url) => {
    const headers‹: Record<string, string>› = responses.get(url)?.headers() ?? {};
    const timing = measured.get(url);
    return {
      host: new URL(url).hostname, type: responses.get(url)?.request().resourceType(), headers,
      bytes: timing?.sent || Number.parseInt(headers['content-length'] ?? '', 10) || timing?.body || 0,
    };
  });
`

var (
	overBytes       = regexp.MustCompile(`^Page transfers .+, over the ([0-9.]+ (?:B|kB|MB)) budget\.$`)
	overRequests    = regexp.MustCompile(`^Page makes [0-9]+ requests, over the ([0-9]{1,9}) budget\.$`)
	overBlocking    = regexp.MustCompile(`^[0-9]+ render-blocking resources in <head>, over the ([0-9]{1,9}) budget\.$`)
	overAsset       = regexp.MustCompile(`^[0-9]+ (image|script)s? exceeds? ([0-9.]+ (?:B|kB|MB))\.$`)
	uncompressed    = regexp.MustCompile(`^[0-9]+ text resources? (?:is|are) served without compression\.$`)
	thirdPartyShare = regexp.MustCompile(`^Third-party origin ([A-Za-z0-9.-]+) accounts for .+ of page weight\.$`)
)

func weightTemplate(finding map[string]any, message string, typescript bool) (template, error) {
	assertion := ""
	if match := overBlocking.FindStringSubmatch(message); match != nil {
		return template{after: code(typescript, `  const blocking = await page.evaluate(() => Array.from(document.head.querySelectorAll('script[src], link[rel~="stylesheet"][href]'))
    .filter((el) => el instanceof HTMLScriptElement
      ? !el.async && !el.defer && el.type !== 'module'
      : !(el‹ as HTMLLinkElement›).disabled && (el‹ as HTMLLinkElement›).media !== 'print').length);
  expect(blocking, 'render-blocking resources in <head>').toBeLessThanOrEqual(%s);
`, match[1])}, nil
	} else if match := overBytes.FindStringSubmatch(message); match != nil {
		limit := budgetBytes(match[1])
		if exact, ok := nested(finding, "evidence")["budgetBytes"].(float64); ok && exact > 0 && exact <= 1<<53 && exact == math.Trunc(exact) {
			limit = int64(exact)
		}
		assertion = fmt.Sprintf("  expect(resources.reduce((sum, resource) => sum + resource.bytes, 0), 'transferred bytes').toBeLessThanOrEqual(%d);\n", limit)
	} else if match := overRequests.FindStringSubmatch(message); match != nil {
		assertion = fmt.Sprintf("  expect(resources.length, 'requests').toBeLessThanOrEqual(%s);\n", match[1])
	} else if match := overAsset.FindStringSubmatch(message); match != nil {
		assertion = fmt.Sprintf("  const heaviest = Math.max(0, ...resources.filter((resource) => resource.type === '%s').map((resource) => resource.bytes));\n"+
			"  expect(heaviest, 'bytes of the heaviest %s').toBeLessThanOrEqual(%d);\n", match[1], match[1], budgetBytes(match[2]))
	} else if uncompressed.MatchString(message) {
		assertion = `  const plain = resources.filter((resource) => resource.bytes > 10_000
    && /^(text\/|application\/(javascript|json|xml|x-javascript)|image\/svg\+xml)/i.test(resource.headers['content-type'] ?? '')
    && !/\b(gzip|br|deflate|zstd)\b/i.test(resource.headers['content-encoding'] ?? ''));
  expect(plain.length, 'uncompressed text resources over 10 kB').toBe(0);
`
	} else if match := thirdPartyShare.FindStringSubmatch(message); match != nil {
		assertion = fmt.Sprintf(`  const total = resources.reduce((sum, resource) => sum + resource.bytes, 0);
  const share = resources.filter((resource) => resource.host === %s).reduce((sum, resource) => sum + resource.bytes, 0);
  expect(share / Math.max(total, 1), 'share of page weight from this origin').toBeLessThanOrEqual(0.25);
`, quote(match[1]))
	} else {
		return template{}, unsupported("weight", "its message is not one of the scan's page-weight rules")
	}
	return template{
		scanViewport: true,
		before: code(typescript, `  const responses = new Map‹<string, import('@playwright/test').Response>›();
  page.on('response', (answer) => { responses.set(answer.url(), answer); });
`),
		after:       code(typescript, weightResources) + assertion,
		assumptions: []string{viewportAssumption},
	}, nil
}

// budgetBytes reads a budget from a finding's message. The scan's default
// budgets are exact. Another one may have been rounded, and the lowest value
// that rounds to it keeps the spec failing on the reported page.
func budgetBytes(text string) int64 {
	number, unit, _ := strings.Cut(text, " ")
	value, err := strconv.ParseFloat(number, 64)
	if err != nil {
		return 0
	}
	switch {
	case unit == "B":
		return int64(value)
	case text == "2.0 MB" || text == "500 kB" || text == "250 kB":
		return int64(value * map[string]float64{"kB": 1e3, "MB": 1e6}[unit])
	case unit == "kB":
		return int64((value - 0.5) * 1e3)
	default:
		return int64((value - 0.05) * 1e6)
	}
}

// findingURL is an absolute http or https URL without its query and
// fragment, as the scan reports one, or empty.
func findingURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || strings.Contains(raw, redacted) {
		return ""
	}
	raw, _, _ = strings.Cut(raw, "#")
	raw, _, _ = strings.Cut(raw, "?")
	if parsed.Path == "" {
		raw += "/"
	}
	return raw
}

func nested(finding map[string]any, key string) map[string]any {
	value, _ := finding[key].(map[string]any)
	return value
}

// findingStrings reads a bounded list of strings, each reduced to the
// pattern's first group when one is given; others are left out.
func findingStrings(value any, pattern *regexp.Regexp) []string {
	items, _ := value.([]any)
	var result []string
	for _, item := range items[:min(len(items), 50)] {
		text, _ := item.(string)
		if pattern != nil {
			match := pattern.FindStringSubmatch(text)
			if match == nil {
				continue
			}
			text = match[1]
		}
		if text != "" && !slices.Contains(result, text) {
			result = append(result, text)
		}
	}
	return result
}

func quoteAll(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = quote(value)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}
