package repro

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/realpath"
)

func TestGenerateWritesTheFindingTemplateBelowTheDefaultDirectory(t *testing.T) {
	root := t.TempDir()
	result, err := Generate(root, Options{URL: "https://example.com/", Finding: map[string]any{"id": "0123456789ab", "category": "console", "message": "error: </script> \"quoted\"\u2028next"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(result.FilePath, DefaultDir+"/repro-") || !strings.HasSuffix(result.FilePath, ".spec.ts") {
		t.Fatalf("path %q", result.FilePath)
	}
	written, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(result.FilePath)))
	if err != nil || string(written) != result.Code {
		t.Fatalf("written file differs from returned code: %v", err)
	}
	for _, want := range []string{
		"import { test, expect } from '@playwright/test';",
		// The title collapses whitespace, U+2028 included; the message keeps it, escaped.
		`test("error: </script> \"quoted\" next", async ({ page }) => {`,
		`const reported = new RegExp("^</script> \"quoted\"\u2028next$");`,
	} {
		if !strings.Contains(result.Code, want) {
			t.Fatalf("code lacks %q:\n%s", want, result.Code)
		}
	}
}

func TestGenerateTemplates(t *testing.T) {
	root := t.TempDir()
	finding := func(category, message string, more ...any) map[string]any {
		result := map[string]any{"category": category, "message": message}
		for i := 0; i < len(more); i += 2 {
			result[more[i].(string)] = more[i+1]
		}
		return result
	}
	for _, tc := range []struct {
		name    string
		options Options
		want    []string
	}{
		{"a URL the caller names is requested itself", Options{Finding: finding("links", "Support must be reachable", "url", "https://example.com/gone")},
			[]string{`await page.request.get("https://example.com/gone")`, "expect(answer.status()"}},
		{"a scanned link is looked up on the page", Options{Finding: finding("links", "Link returned HTTP 404.", "url", "https://example.com/gone", "id", scanned)},
			[]string{`displayed(href) === displayed("https://example.com/gone")`, "expect(broken"}},
		{"accessibility asserts the selector", Options{Finding: finding("accessibility", "Image is missing alt text.", "selector", `[data-testid="hero"]`)},
			[]string{`"[data-testid=\"hero\"], [data-test=\"hero\"]"`, "expect(offenders"}},
		{"a message without the scan's prefix fails on any error", Options{Finding: finding("console", "checkout breaks\n*/")},
			[]string{"    count += 1;\n", `expect(count, "console errors matching the finding").toBe(0);`, "// Finding: checkout breaks * /"}},
		{"volatile console text is generalized", Options{Finding: finding("console", "warning: took 12ms for id 0f3a-99bc-11 token=[REDACTED] (x)", "id", scanned)},
			[]string{`"^took [0-9]+ms for id [0-9a-fA-F-]+ token=\\S+ \\(x\\)$"`}},
		{"a failed resource is matched by its location", Options{Finding: finding("console", "error: Failed to load resource: 404", "id", scanned, "evidence", map[string]any{"url": "https://example.com/a.js"})},
			[]string{`displayed(msg.location().url) === displayed("https://example.com/a.js")`}},
		{"a served error is its request", Options{Finding: finding("console", "error: Failed to load resource: the server responded with a status of 404 (Not Found)", "id", scanned, "url", "https://example.com/a.js", "evidence", map[string]any{"method": "POST"})},
			[]string{`displayed("https://example.com/a.js")`, `request.method() === "POST"`, "answer.status() >= 400"}},
		{"telemetry covers every method of its endpoint", Options{Finding: finding("telemetry", "Sentry telemetry requests fail on this page.", "id", scanned, "url", "https://example.com/e", "evidence", map[string]any{"method": "POST"})},
			[]string{"=> displayed(request.url()) === target;"}},
		{"an exact byte budget comes from the evidence", Options{Finding: finding("weight", "Page transfers 3.1 MB, over the 1.2 MB budget.", "evidence", map[string]any{"budgetBytes": float64(1_234_567)})},
			[]string{"toBeLessThanOrEqual(1234567)"}},
		{"a default asset budget is exact", Options{Finding: finding("weight", "2 images exceed 500 kB.")}, []string{"toBeLessThanOrEqual(500000)"}},
		{"another asset budget is the least that rounds to it", Options{Finding: finding("weight", "1 script exceeds 40 kB.")}, []string{"toBeLessThanOrEqual(39500)"}},
		{"goal is the title", Options{Goal: "line one\nline two", Finding: finding("seo", "Page title is missing or very short.")}, []string{`test("line one line two"`}},
		{"sdk imports 9lives", Options{SDK: true, Finding: finding("seo", "Page title is missing or very short.")}, []string{"import { test, expect } from '@9l/playwright';"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.options.URL = "https://example.com/"
			result, err := Generate(root, tc.options)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.want {
				if !strings.Contains(result.Code, want) {
					t.Fatalf("code lacks %q:\n%s", want, result.Code)
				}
			}
		})
	}
}

const scanned = "0123456789ab"

// Text a caller passes can hold what the scan would have withheld.
func TestGenerateDoesNotCopyURLSecrets(t *testing.T) {
	root := t.TempDir()
	const text = `Sync of https://user:hidden@example.com/a?token=hidden#hidden and "wss://example.com/s?key=hidden more hidden" failed`
	for _, finding := range []map[string]any{
		{"id": scanned, "category": "console", "message": "error: " + text},
		{"category": "console", "message": text},
		{"category": "links", "message": text, "url": "https://example.com/l"},
		{"category": "network", "message": text, "url": "https://user:hidden@example.com/a?token=hidden#hidden"},
	} {
		result, err := Generate(root, Options{URL: "https://example.com/", Finding: finding})
		if err != nil {
			if strings.Contains(err.Error(), "hidden") {
				t.Fatal("the refusal repeats the URL")
			}
			if finding["category"] == "network" {
				continue
			}
			t.Fatal(err)
		}
		if strings.Contains(fmt.Sprint(result), "hidden") {
			t.Fatalf("copied into the result:\n%s", result.Code)
		}
	}
}

// The scan strips URLs from a console text; the page still logs them whole.
func TestMessagePattern(t *testing.T) {
	for _, tc := range []struct {
		reported         string
		matches, differs []string
	}{
		{"Sync of https://example.com/a/1 failed after 12 ms",
			[]string{"Sync of https://example.com/a/1 failed after 7 ms", "Sync of https://u:p@example.com/a/1?t=x#y failed after 12 ms"},
			[]string{"Sync of https://example.com/a/2 failed after 12 ms", "Sync of https://example.com/a/1/b failed after 12 ms", "Sync of https://other.test/@example.com/a/1 failed after 12 ms", "Sync of https://example.com/a/1 passed after 12 ms"}},
		{`GET "https://example.com/a", retry`, []string{`GET "https://example.com/a?q=two words", retry`}, []string{`GET "https://example.com/b?q=1", retry`, `GET "https://example.com/a" stop`}},
		{"token [REDACTED] expired", []string{"token abc expired"}, []string{"token abc valid"}},
		{"12", []string{"12"}, []string{"13"}},
	} {
		pattern := regexp.MustCompile(messagePattern(tc.reported))
		for _, text := range append(tc.matches, tc.reported) {
			if !pattern.MatchString(text) {
				t.Errorf("%s does not match %q", pattern, text)
			}
		}
		for _, text := range tc.differs {
			if pattern.MatchString(text) {
				t.Errorf("%s matches %q", pattern, text)
			}
		}
	}
	if pattern := messagePattern("[REDACTED] 12"); pattern != "" {
		t.Errorf("redacted text alone gives %q", pattern)
	}
}

// Every message a template accepts, for checks that apply to all of them.
var supported = []map[string]any{
	{"category": "console", "message": "error: %d ‹x› `${y}`"},
	{"category": "console", "message": "warning: w"},
	{"id": scanned, "category": "console", "message": "error: %d ‹x› `${y}` https://example.com/%20?"},
	{"id": scanned, "category": "console", "message": "error: Failed to load resource: x", "evidence": map[string]any{"url": "https://example.com/a%20b"}},
	{"id": scanned, "category": "console", "message": "error: Failed to load resource: x", "url": "https://example.com/a%20b", "evidence": map[string]any{"method": "PUT"}},
	{"category": "network", "message": "Request failed: net::ERR_FAILED", "url": "https://example.com/a%20b"},
	{"category": "telemetry", "message": "Sentry telemetry requests fail on this page.", "url": "https://example.com/e"},
	{"category": "links", "message": "Link returned HTTP 500.", "url": "https://example.com/l", "id": scanned},
	{"category": "links", "message": "Help answers", "url": "https://example.com/l"},
	{"category": "accessibility", "message": "Image is missing alt text.", "selector": "img"},
	{"category": "accessibility", "message": "Form control has no accessible label.", "selector": "input"},
	{"category": "accessibility", "message": "Interactive element has no accessible name.", "selector": "a"},
	{"category": "accessibility", "message": "Element appears clickable but cannot be focused or activated from a keyboard.", "selector": "div"},
	{"category": "accessibility", "message": "Expected exactly one h1, found 0."},
	{"category": "seo", "message": "Page title is missing or very short."},
	{"category": "seo", "message": "Meta description is missing or very short."},
	{"category": "security_headers", "message": "Missing strict-transport-security header."},
	{"category": "cookies", "message": "2 cookies are missing the Secure flag on an HTTPS page."},
	{"category": "cookies", "message": "2 session or authentication cookies are readable from JavaScript."},
	{"category": "cookies", "message": "1 cookie is missing HttpOnly."},
	{"category": "cookies", "message": "1 third-party cookie is set on this page.", "evidence": []any{"id (.ads.test/)"}},
	{"category": "cookies", "message": "2 known third-party trackers contacted during load.", "evidence": []any{"Hotjar — static.hotjar.com (session-replay)"}},
	{"category": "cookies", "message": "Trackers loaded before the consent banner was answered.", "evidence": map[string]any{"trackersBeforeConsent": []any{"static.hotjar.com"}}},
	{"category": "mixed_content", "message": "2 active mixed-content subresources are requested over HTTP."},
	{"category": "mixed_content", "message": "1 passive mixed-content resource is requested over HTTP."},
	{"category": "mixed_content", "message": "2 forms submit to an insecure HTTP endpoint."},
	{"category": "performance", "message": "Cumulative Layout Shift is 0.300 (poor; good is 0.100 or less)."},
	{"category": "weight", "message": "Page transfers 3.0 MB, over the 2.0 MB budget."},
	{"category": "weight", "message": "Page makes 90 requests, over the 80 budget."},
	{"category": "weight", "message": "6 render-blocking resources in <head>, over the 5 budget."},
	{"category": "weight", "message": "1 image exceeds 500 kB."},
	{"category": "weight", "message": "2 text resources are served without compression."},
	{"category": "weight", "message": "Third-party origin cdn.test accounts for 1.0 MB of page weight."},
}

// A .js or .mjs reproduction is plain JavaScript, and text from a finding
// never reads as template syntax.
func TestGeneratedJavaScriptParses(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	root := t.TempDir()
	args := []string{"-e", `const {execFileSync} = require('node:child_process');
for (const file of process.argv.slice(1)) execFileSync(process.execPath, ['--check', file], {stdio: 'inherit'});`}
	for i, finding := range supported {
		result, err := Generate(root, Options{URL: "https://example.com/", Finding: finding, Output: fmt.Sprintf("r%d.spec.mjs", i)})
		if err != nil {
			t.Fatalf("%v: %v", finding, err)
		}
		if strings.Contains(result.Code, "%!") || strings.Count(result.Code, "expect(") < 2 {
			t.Fatalf("%v:\n%s", finding, result.Code)
		}
		args = append(args, filepath.Join(root, result.FilePath))
	}
	if out, err := exec.Command(node, args...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestGenerateRefusesAFindingItCannotAssert(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		url     string
		finding map[string]any
		want    string
	}{
		{"https://example.com/", nil, "a page or a goal alone"},
		{"https://example.com/", map[string]any{"message": "Slow"}, "a page or a goal alone"},
		{"https://example.com/", map[string]any{"category": "layout", "message": "Overlap"}, `category "layout"`},
		{"https://example.com/", map[string]any{"category": "network", "message": "Request failed: x"}, "url of the failing request"},
		{"https://example.com/", map[string]any{"category": "network", "message": "Request failed: x", "url": "https://example.com/[REDACTED]/a"}, "without redacted parts"},
		{"https://example.com/", map[string]any{"category": "network", "message": "Request failed: x", "url": "https://example.com/a", "evidence": map[string]any{"method": "a b"}}, "method is not readable"},
		{"https://example.com/", map[string]any{"category": "network", "message": "More requests failed on this page than are listed individually."}, "without naming them"},
		{"https://example.com/", map[string]any{"category": "console", "message": "error: Failed to load resource: 404", "url": "https://example.com/a", "repro": "This is request 1 of 2 different ones shown with this URL."}, "cannot tell them apart"},
		{"https://example.com/", map[string]any{"category": "console", "message": "error: Failed to load resource: 404"}, "does not name the resource"},
		{"https://example.com/", map[string]any{"id": scanned, "category": "console", "message": "error: [REDACTED]"}, "text is redacted"},
		{"https://example.com/", map[string]any{"category": "links", "message": "Help answers", "url": "https://example.com/a?token=x"}, "url has a query"},
		{"https://example.com/", map[string]any{"category": "network", "message": "Request aborted by the page itself: a prefetch or RSC fetch superseded by navigation.", "url": "https://example.com/x"}, "expected behavior"},
		{"https://example.com/", map[string]any{"category": "links", "message": "Link returned HTTP 404."}, "url of the link"},
		{"https://example.com/", map[string]any{"category": "links", "message": "Link not requested with the session because it looks like it signs out or changes data.", "url": "https://example.com/logout"}, "did not request"},
		{"https://example.com/", map[string]any{"category": "links", "message": "Link check failed: Private address.", "url": "https://example.com/x"}, "network policy"},
		{"https://example.com/", map[string]any{"category": "accessibility", "message": "Image is missing alt text."}, "needs the selector"},
		{"https://example.com/", map[string]any{"category": "accessibility", "message": "Contrast is low.", "selector": "p"}, "accessibility rules"},
		{"https://example.com/", map[string]any{"category": "seo", "message": "No sitemap."}, "title and description"},
		{"http://example.com/", map[string]any{"category": "security_headers", "message": "HSTS does not apply: the page itself was served over HTTP."}, "headers the scan requires"},
		{"http://example.com/", map[string]any{"category": "cookies", "message": "1 cookie is missing the Secure flag on an HTTPS page."}, "only for an https url"},
		{"https://example.com/", map[string]any{"category": "cookies", "message": "2 cookies have no explicit SameSite attribute."}, "cannot observe"},
		{"https://example.com/", map[string]any{"category": "cookies", "message": "1 cookie is SameSite=None without Secure."}, "cannot observe"},
		{"https://example.com/", map[string]any{"category": "cookies", "message": "1 third-party cookie is set on this page."}, "names no cookie domain"},
		{"http://example.com/", map[string]any{"category": "mixed_content", "message": "Mixed content does not apply: the page itself was served over HTTP."}, "insecure subresources"},
		{"http://example.com/", map[string]any{"category": "mixed_content", "message": "1 form submits to an insecure HTTP endpoint."}, "only on an https url"},
		{"https://example.com/", map[string]any{"category": "performance", "message": "Largest Contentful Paint is 5000ms (poor; good is 2500ms or less)."}, "not a deterministic assertion"},
		{"https://example.com/", map[string]any{"category": "weight", "message": "Fonts are large."}, "page-weight rules"},
	} {
		_, err := Generate(root, Options{URL: tc.url, Finding: tc.finding, Goal: "the page works"})
		var refused Error
		if !errors.As(err, &refused) || !strings.Contains(refused.Message, tc.want) || !strings.Contains(refused.Message, "nothing was written") {
			t.Fatalf("%v: %v", tc.finding, err)
		}
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatalf("a refused finding left files: %v", entries)
	}
}

func TestGenerateRefusesUnsafeTargets(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "existing.spec.ts"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	symlinks := os.Symlink(outside, filepath.Join(root, "linked")) == nil &&
		os.Symlink(filepath.Join(outside, "missing"), filepath.Join(root, "nowhere")) == nil &&
		os.Symlink(filepath.Join(outside, "target.spec.ts"), filepath.Join(root, "dangling.spec.ts")) == nil
	cases := []struct{ url, output, want string }{
		{"file:///etc/passwd", "", "http or https"},
		{"https://user:pass@example.com/", "", "credentials"},
		{"https://example.com/", "../escape.spec.ts", "escapes the project root"},
		{"https://example.com/", filepath.Join(outside, "abs.spec.ts"), "relative to the project root"},
		{"https://example.com/", "src/app.ts", ".spec or .test file"},
		{"https://example.com/", "existing.spec.ts", "refusing to overwrite"},
	}
	if symlinks {
		cases = append(cases,
			struct{ url, output, want string }{"https://example.com/", "linked/x.spec.ts", "resolves outside the project root"},
			struct{ url, output, want string }{"https://example.com/", "linked/new/x.spec.ts", "resolves outside the project root"},
			struct{ url, output, want string }{"https://example.com/", "nowhere/new/x.spec.ts", "resolves outside the project root"},
			struct{ url, output, want string }{"https://example.com/", "dangling.spec.ts", "symbolic link"})
	}
	for _, tc := range cases {
		_, err := Generate(root, Options{URL: tc.url, Output: tc.output, Finding: supported[1]})
		var refused Error
		if !errors.As(err, &refused) || !strings.Contains(refused.Message, tc.want) {
			t.Fatalf("%s %s: %v", tc.url, tc.output, err)
		}
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("wrote outside the root: %v", entries)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "existing.spec.ts")); string(data) != "keep" {
		t.Fatal("existing file was replaced without overwrite")
	}
	result, err := Generate(root, Options{URL: "https://example.com/", Output: "existing.spec.ts", Overwrite: true, Finding: supported[1]})
	if err != nil || result.FilePath != "existing.spec.ts" {
		t.Fatalf("overwrite: %v %v", result, err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "existing.spec.ts")); string(data) != result.Code {
		t.Fatal("overwrite did not replace the file")
	}
}

func TestGenerateWritesThroughLinksInsideTheRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	// An absolute link target, which a rooted open alone would refuse.
	if err := os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "linked")); err != nil {
		t.Skip("symlinks unavailable")
	}
	for output, want := range map[string]string{"linked/a.spec.ts": "real/a.spec.ts", "linked/new/deep/b.spec.ts": "real/new/deep/b.spec.ts"} {
		result, err := Generate(root, Options{URL: "https://example.com/", Finding: supported[1], Output: output})
		if err != nil || result.FilePath != want {
			t.Fatalf("%s: %q, %v", output, result.FilePath, err)
		}
		if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(want))); err != nil || string(data) != result.Code {
			t.Fatalf("%s was not written: %v", want, err)
		}
		if _, err := Generate(root, Options{URL: "https://example.com/", Finding: supported[1], Output: output}); err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
			t.Fatalf("%s: second write: %v", output, err)
		}
	}
}

func TestGenerateStopsAtAParentItCannotInspect(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Generate(root, Options{URL: "https://example.com/", Finding: supported[1], Output: "file/new/x.spec.ts"}); err == nil {
		t.Fatal("a file was accepted as a directory")
	}
	if data, err := os.ReadFile(filepath.Join(root, "file")); err != nil || string(data) != "keep" {
		t.Fatalf("the file changed: %v", err)
	}
	locked := filepath.Join(root, "locked")
	if err := os.Mkdir(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	if _, err := os.Lstat(filepath.Join(locked, "x")); !errors.Is(err, os.ErrPermission) {
		t.Skip("directory permissions do not restrict this account")
	}
	_, err := Generate(root, Options{URL: "https://example.com/", Finding: supported[1], Output: "locked/new/x.spec.ts"})
	if err == nil || !strings.Contains(err.Error(), "cannot be inspected") {
		t.Fatalf("uninspectable parent: %v", err)
	}
}

// The parent can be replaced by a link after it was checked.
func TestWriteBelowRefusesALinkThatAppearedAfterTheCheck(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "existing.spec.ts"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := realpath.Resolve(root)
	if err != nil {
		t.Fatal(err)
	}
	directory, err := locate(root, filepath.Join(root, "tests", "new"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "tests")); err != nil {
		t.Skip("symlinks unavailable")
	}
	if written, err := writeBelow(root, directory, "x.spec.ts", "code", false); err == nil {
		t.Fatalf("wrote %q through a link", written)
	}
	if written, err := writeBelow(root, "tests", "existing.spec.ts", "code", true); err == nil {
		t.Fatalf("overwrote %q through a link", written)
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 1 {
		t.Fatalf("changed the outside directory: %d entries, %v", len(entries), err)
	}
	if data, _ := os.ReadFile(filepath.Join(outside, "existing.spec.ts")); string(data) != "keep" {
		t.Fatal("replaced the outside file")
	}
}
