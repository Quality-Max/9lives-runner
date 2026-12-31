package scanresult

import (
	"slices"
	"strings"
)

// Rule is a kind of problem a scan reports.
type Rule struct{ ID, Title string }

// Inapplicable reports whether the rule says that its check had nothing to
// examine on this page, rather than naming a problem.
func (r Rule) Inapplicable() bool { return strings.HasSuffix(r.ID, "not-applicable") }

// Rules lists every rule of the embedded browser checks
// (packages/browser-checks/src/rules.ts) in that order. An ID is never renamed
// or given another meaning: consumers track findings by it.
var Rules = []Rule{
	{"console/error", "JavaScript error in the console"},
	{"console/warning", "Warning in the console"},
	{"console/http-error", "Request answered with an HTTP error"},
	{"network/request-failed", "Request failed"},
	{"network/aborted-by-page", "Request aborted by the page itself"},
	{"network/more-failed-requests", "More failed requests than are listed"},
	{"telemetry/placeholder-credential", "Telemetry SDK uses a placeholder credential"},
	{"telemetry/request-failed", "Telemetry request failed"},
	{"links/http-error", "Link answers with an HTTP error"},
	{"links/no-answer", "Link gave no HTTP answer"},
	{"links/not-requested", "Link not requested because it may change data"},
	{"accessibility/image-alt", "Image without alternative text"},
	{"accessibility/control-label", "Form control without a label"},
	{"accessibility/keyboard-access", "Clickable element out of keyboard reach"},
	{"accessibility/accessible-name", "Interactive element without an accessible name"},
	{"accessibility/single-h1", "Page without exactly one h1"},
	{"performance/largest-contentful-paint", "Slow Largest Contentful Paint"},
	{"performance/cumulative-layout-shift", "High Cumulative Layout Shift"},
	{"performance/time-to-first-byte", "Slow Time to First Byte"},
	{"performance/first-contentful-paint", "Slow First Contentful Paint"},
	{"seo/title", "Page title missing or very short"},
	{"seo/meta-description", "Meta description missing or very short"},
	{"security_headers/content-security-policy", "Content-Security-Policy header missing"},
	{"security_headers/strict-transport-security", "Strict-Transport-Security header missing"},
	{"security_headers/strict-transport-security-not-applicable", "Strict-Transport-Security does not apply to an HTTP page"},
	{"security_headers/x-content-type-options", "X-Content-Type-Options header missing"},
	{"security_headers/referrer-policy", "Referrer-Policy header missing"},
	{"cookies/samesite-none-without-secure", "SameSite=None cookie without Secure"},
	{"cookies/missing-secure", "Cookie without Secure"},
	{"cookies/session-cookie-readable", "Session cookie readable from JavaScript"},
	{"cookies/missing-httponly", "Cookie without HttpOnly"},
	{"cookies/missing-samesite", "Cookie without SameSite"},
	{"cookies/third-party-cookie", "Third-party cookie"},
	{"cookies/third-party-tracker", "Known third-party tracker"},
	{"cookies/tracker-before-consent", "Tracker loaded before consent"},
	{"mixed_content/not-applicable", "Mixed content does not apply to an HTTP page"},
	{"mixed_content/active", "Active mixed content"},
	{"mixed_content/passive", "Passive mixed content"},
	{"mixed_content/form-action", "Form submits over HTTP"},
	{"weight/total-bytes", "Page transfer over budget"},
	{"weight/request-count", "Request count over budget"},
	{"weight/render-blocking", "Render-blocking resources over budget"},
	{"weight/large-image", "Image over budget"},
	{"weight/large-script", "Script over budget"},
	{"weight/uncompressed", "Text served without compression"},
	{"weight/third-party-origin", "Third-party origin dominates page weight"},
}

// RuleIndex returns the position of a rule in Rules, or -1.
func RuleIndex(id string) int {
	return slices.IndexFunc(Rules, func(rule Rule) bool { return rule.ID == id })
}

// KnownRule reports whether id is one of Rules.
func KnownRule(id string) bool { return RuleIndex(id) >= 0 }
