package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"log"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// reproCase is one page rule: broken has the finding, fixed does not.
type reproCase struct {
	name string
	// check and message select the finding from a real scan of the broken page.
	check, message string
	scan           map[string]any
	broken, fixed  string
	// headers are set as "Name: value"; a cookie is a Set-Cookie header.
	brokenHeaders, fixedHeaders []string
	// method picks one of several findings with the same message.
	method string
}

// hiddenValue stands for a secret in a URL query. The scan withholds it, so
// neither a generated spec nor any run output may contain it.
const hiddenValue = "synthetic-withheld-value"

const reproPage = `<!doctype html><html lang="en"><head><title>Reproduction fixture</title></head><body><h1>Shop</h1>%s</body></html>`

// reproImage is a valid image of about 40 kB: Chromium stops loading one it
// cannot decode, which would make the measured bytes depend on timing.
var reproImage = func() []byte {
	picture := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	rand.New(rand.NewSource(1)).Read(picture.Pix)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, picture); err != nil {
		panic(err)
	}
	return encoded.Bytes()
}()

func filler(size int) string { return strings.Repeat("a", size) }

// serveRepro answers the page and the subresources the cases use. broken
// selects the page's state, so the URL is the same before and after the fix.
func serveRepro(cases []reproCase, broken *atomic.Bool) http.Handler {
	byPath := map[string]reproCase{}
	for _, c := range cases {
		byPath["/"+strings.ReplaceAll(c.name, " ", "-")] = c
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, ok := byPath[r.URL.Path]; ok {
			body, headers := c.fixed, c.fixedHeaders
			if broken.Load() {
				body, headers = c.broken, c.brokenHeaders
			}
			for _, header := range headers {
				name, value, _ := strings.Cut(header, ": ")
				w.Header().Add(name, value)
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if !strings.HasPrefix(body, "<!doctype") {
				body = fmt.Sprintf(reproPage, body)
			}
			_, _ = w.Write([]byte(body))
			return
		}
		switch {
		case r.URL.Path == "/state" || r.URL.Path == "/api/1/envelope/":
			// Broken only with its query, which a finding's URL leaves out.
			if broken.Load() && r.URL.RawQuery != "" {
				http.NotFound(w, r)
			}
		case r.URL.Path == "/submit":
			// POST is the defect. Once it is fixed, GET fails instead.
			if (r.Method == http.MethodPost) == broken.Load() {
				http.NotFound(w, r)
			}
		case r.URL.Path == "/drop-post":
			if (r.Method == http.MethodPost) == broken.Load() {
				panic(http.ErrAbortHandler)
			}
		case r.URL.Path == "/drop":
			if broken.Load() {
				panic(http.ErrAbortHandler)
			}
		case r.URL.Path == "/set-partner":
			w.Header().Set("Set-Cookie", "partner=1; Path=/; HttpOnly; Secure; SameSite=None")
		case strings.HasPrefix(r.URL.Path, "/image"):
			// Another origin's size is known only from this header.
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Content-Length", strconv.Itoa(len(reproImage)))
			_, _ = w.Write(reproImage)
		case strings.HasPrefix(r.URL.Path, "/script"):
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write([]byte("//" + filler(40_000)))
		case r.URL.Path == "/small.js":
			w.Header().Set("Content-Type", "text/javascript")
		default:
			http.NotFound(w, r)
		}
	})
}

var scannedRepros = []reproCase{
	{name: "console error", check: "console", message: "error: total was 12",
		broken: `<script>console.error('total was 12, request 3f9a01bc77de')</script>`, fixed: `<script>console.error('an unrelated error')</script>`},
	{name: "console warning", check: "console", message: "warning: ", broken: `<script>console.warn('deprecated call')</script>`, fixed: ``},
	{name: "page error", check: "console", message: "error: cart", broken: `<script>throw new Error('cart is undefined')</script>`, fixed: ``},
	{name: "missing resource", check: "console", message: "error: Failed to load resource",
		broken: `<script src="/state?v=1"></script>`, fixed: `<script src="/state?v=1"></script><script src="/other.js"></script>`},
	{name: "missing resource by method", check: "console", message: "error: Failed to load resource", method: "POST",
		broken: `<script>fetch('/submit', {method: 'POST'}); fetch('/submit')</script>`, fixed: `<script>fetch('/submit', {method: 'POST'}); fetch('/submit')</script>`},
	{name: "failed request by method", check: "console", message: "Request failed: ", method: "POST",
		broken: `<script>for (const method of ['POST', 'GET']) fetch('/drop-post', {method}).catch(() => {})</script>`, fixed: `<script>for (const method of ['POST', 'GET']) fetch('/drop-post', {method}).catch(() => {})</script>`},
	{name: "console error with a URL", check: "console", message: "error: Sync failed",
		broken: `<script>console.error('Sync failed for https://user:' + '` + hiddenValue + `@api.example.test/v1/items?token=` + hiddenValue + `#x after 12 ms')</script>`,
		fixed:  `<script>console.error('Sync failed for https://api.example.test/v1/users?token=` + hiddenValue + ` after 12 ms')</script>`},
	{name: "console error with a quoted URL", check: "console", message: "error: Sync failed",
		broken: `<script>console.error('Sync failed for "https://api.example.test/v1/items?token=` + hiddenValue + `", giving up')</script>`, fixed: ``},
	{name: "thrown error with a URL", check: "console", message: "error: Cannot load",
		broken: `<script>throw new Error('Cannot load https://api.example.test/v1/items?token=` + hiddenValue + `')</script>`,
		fixed:  `<script>throw new Error('Cannot parse https://api.example.test/v1/items?token=` + hiddenValue + `')</script>`},
	{name: "failed request", check: "console", message: "Request failed: ", broken: `<script>fetch('/drop').catch(() => {})</script>`, fixed: `<script>fetch('/drop').catch(() => {})</script>`},
	{name: "telemetry", check: "console", message: "Sentry", broken: `<script>fetch('/api/1/envelope/?sentry_key=stub')</script>`, fixed: `<script>fetch('/api/1/envelope/?sentry_key=stub')</script>`},
	{name: "links", check: "links", message: "Link returned HTTP 404.", broken: `<a href="/state?id=7">Help</a>`, fixed: `<a href="/state?id=7">Help</a>`},
	{name: "image alt", check: "accessibility", message: "Image is missing", broken: `<img src="/image">`, fixed: `<img src="/image" alt="A shop">`},
	{name: "image alt by test attribute", check: "accessibility", message: "Image is missing", broken: `<img data-test="hero" src="/image">`, fixed: `<img data-test="hero" src="/image" alt="A shop">`},
	{name: "control label", check: "accessibility", message: "Form control", broken: `<input id="email">`, fixed: `<label for="email">Email</label><input id="email">`},
	{name: "control name", check: "accessibility", message: "Interactive element", broken: `<button id="buy"></button>`, fixed: `<button id="buy">Buy</button>`},
	{name: "keyboard trap", check: "accessibility", message: "Element appears clickable", broken: `<div id="more" style="cursor:pointer">More</div>`, fixed: `<div id="more" role="button" tabindex="0" style="cursor:pointer">More</div>`},
	{name: "headings", check: "accessibility", message: "Expected exactly one h1", broken: `<h1>Second</h1>`, fixed: ``},
	{name: "title", check: "seo", message: "Page title", broken: `<!doctype html><title>Shop</title><h1>Shop</h1>`, fixed: ``},
	{name: "description", check: "seo", message: "Meta description", broken: ``, fixed: `<meta name="description" content="` + filler(60) + `">`},
	{name: "policy header", check: "security_headers", message: "Missing content-security-policy", fixedHeaders: []string{"Content-Security-Policy: default-src 'self'"}},
	{name: "sniffing header", check: "security_headers", message: "Missing x-content-type-options", fixedHeaders: []string{"X-Content-Type-Options: nosniff"}},
	{name: "referrer header", check: "security_headers", message: "Missing referrer-policy", fixedHeaders: []string{"Referrer-Policy: no-referrer"}},
	{name: "session cookie", check: "cookies", message: "1 session or authentication cookie",
		brokenHeaders: []string{"Set-Cookie: sid=1; SameSite=Lax", "Set-Cookie: theme=1; SameSite=Lax"}, fixedHeaders: []string{"Set-Cookie: sid=1; SameSite=Lax; HttpOnly", "Set-Cookie: theme=1; SameSite=Lax"}},
	{name: "script cookie", check: "cookies", message: "1 cookie is missing HttpOnly",
		brokenHeaders: []string{"Set-Cookie: theme=1; SameSite=Lax"}, fixedHeaders: []string{"Set-Cookie: theme=1; SameSite=Lax; HttpOnly"}},
	{name: "layout shift", check: "performance", message: "Cumulative Layout Shift",
		broken: `<div id="late"></div><p style="height:500px;background:#ccc">Text</p><script>setTimeout(() => { document.getElementById('late').style.height = '400px' }, 200)</script>`,
		fixed:  `<div id="late" style="height:400px"></div><p style="height:500px;background:#ccc">Text</p>`},
	{name: "total bytes", check: "weight", message: "Page transfers", scan: map[string]any{"total_bytes": 60_123}, broken: `<img src="/image1"><img src="/image2">`, fixed: `<img src="/image1">`},
	{name: "requests", check: "weight", message: "Page makes", scan: map[string]any{"request_count": 3}, broken: `<img src="/image1"><img src="/image2"><img src="/image3">`, fixed: `<img src="/image1"><img src="/image2">`},
	{name: "render blocking", check: "weight", message: "2 render-blocking", scan: map[string]any{"render_blocking": 1},
		broken: `<!doctype html><head><title>Reproduction</title><script src="/small.js"></script><script src="/small.js?2"></script></head><h1>Shop</h1>`,
		fixed:  `<!doctype html><head><title>Reproduction</title><script src="/small.js"></script><script defer src="/small.js?2"></script></head><h1>Shop</h1>`},
	{name: "image bytes", check: "weight", message: "1 image exceeds", scan: map[string]any{"image_bytes": 39_600}, broken: `<img src="/image1">`, fixed: ``},
	{name: "script bytes", check: "weight", message: "1 script exceeds", scan: map[string]any{"script_bytes": 30_000}, broken: `<script src="/script1"></script>`, fixed: `<script src="/small.js"></script>`},
	{name: "compression", check: "weight", message: "1 text resource", broken: `<script src="/script1"></script>`, fixed: `<script src="/small.js"></script>`},
}

// secureRepros need an https page, which the scan cannot open with a test
// certificate. finding is the scan's own analyzer called on the broken page's
// facts, so a changed message or evidence format still fails here.
// partner.test resolves to the fixture and every other name to nothing.
var secureRepros = []struct {
	reproCase
	finding string
}{
	{reproCase{name: "hsts", message: "Missing strict-transport-security", fixedHeaders: []string{"Strict-Transport-Security: max-age=60"}},
		`headers({}, page)`},
	{reproCase{name: "secure cookie", message: "1 cookie is missing the Secure flag", brokenHeaders: []string{"Set-Cookie: theme=1; HttpOnly; SameSite=Lax"}, fixedHeaders: []string{"Set-Cookie: theme=1; HttpOnly; SameSite=Lax; Secure"}},
		`cookies({cookies: [{name: 'theme', domain: '127.0.0.1', path: '/', secure: false, httpOnly: true, sameSite: 'Lax'}]})`},
	{reproCase{name: "third party cookie", message: "1 third-party cookie", broken: `<img src="https://partner.test:PORT/set-partner">`},
		`cookies({cookies: [{name: 'partner', domain: 'partner.test', path: '/', secure: true, httpOnly: true, sameSite: 'None'}]})`},
	{reproCase{name: "tracker", message: "1 known third-party tracker", broken: `<img src="https://www.google-analytics.com/collect">`},
		`cookies({requestUrls: ['https://www.google-analytics.com/collect']})`},
	{reproCase{name: "consent", message: "Trackers loaded before", broken: `<img src="https://www.google-analytics.com/collect">`},
		`cookies({requestUrls: ['https://www.google-analytics.com/collect'], consentBanner: {present: true, selector: '#consent'}})`},
	{reproCase{name: "active mixed content", message: "1 active mixed-content", broken: `<script src="http://partner.test/app.js?v=1"></script>`, fixed: `<img src="http://partner.test/a.png">`},
		`mixed([{kind: 'script', url: 'http://partner.test/app.js'}])`},
	{reproCase{name: "passive mixed content", message: "1 passive mixed-content", broken: `<img src="http://partner.test/a.png">`, fixed: `<img src="/image">`},
		`mixed([{kind: 'image', url: 'http://partner.test/a.png'}])`},
	{reproCase{name: "insecure form", message: "1 form submits", broken: `<form action="http://partner.test/pay"></form>`, fixed: `<form action="/pay"></form>`},
		`mixed([{kind: 'form-action', url: 'http://partner.test/pay'}])`},
	{reproCase{name: "third party weight", message: "Third-party origin partner.test", broken: `<img src="https://partner.test:PORT/image">`, fixed: `<img src="/image">`},
		`weight([{url: page, resourceType: 'document', timingAvailable: true, transferSize: 500}, {url: 'https://partner.test/image', resourceType: 'image', timingAvailable: false, contentLength: 40000}])`},
}

func analyzedFindings(t *testing.T, checks, page, expression string) []any {
	t.Helper()
	script := `const [dir, page] = process.argv.slice(1); const load = (name) => require(dir + '/' + name);
const headers = (sent, url) => load('scan-url.js').checkSecurityHeaders(sent, url);
const cookies = (input) => load('checks/cookies.js').analyzeCookies({pageUrl: page, cookies: [], requestUrls: [], ...input});
const mixed = (markup) => load('checks/mixed-content.js').analyzeMixedContent({pageUrl: page, markup, resources: []});
const weight = (resources) => load('checks/weight.js').analyzeWeight({pageUrl: page, resources, renderBlocking: []}).findings;
process.stdout.write(JSON.stringify(` + expression + `));`
	out, err := exec.Command("node", "-e", script, checks, page).Output()
	var findings []any
	if err != nil || json.Unmarshal(out, &findings) != nil {
		t.Fatalf("analyzer %s: %v", expression, err)
	}
	return findings
}

func selectFinding(t *testing.T, findings any, message string, method ...string) map[string]any {
	t.Helper()
	list, _ := findings.([]any)
	for _, item := range list {
		finding, _ := item.(map[string]any)
		evidence, _ := finding["evidence"].(map[string]any)
		if strings.HasPrefix(finding["message"].(string), message) && (len(method) == 0 || method[0] == "" || evidence["method"] == method[0]) {
			return finding
		}
	}
	t.Fatalf("no finding %q in %v", message, findings)
	return nil
}

func reproProject(t *testing.T, config string) string {
	t.Helper()
	root := browserProject(t)
	for name, content := range map[string]string{
		"package.json":         `{"private":true,"devDependencies":{"@playwright/test":"*"}}`,
		"playwright.config.ts": config,
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

var reproCalls atomic.Int64

// nextReproID keeps request IDs distinct across one server's calls.
func nextReproID() int { return int(reproCalls.Add(1)) }

// reproduce generates the case's spec on the default path and runs it with
// run_test against the broken and then the fixed page.
func reproduce(t *testing.T, h *mcpHarness, broken *atomic.Bool, page string, finding map[string]any, sdk bool) {
	t.Helper()
	generated, isError := h.toolCall(t, nextReproID(), "generate_playwright_repro", map[string]any{"url": page, "finding": finding, "sdk": sdk})
	if isError {
		t.Fatalf("generate: %v", generated)
	}
	if text, _ := json.Marshal([]any{finding, generated}); bytes.Contains(text, []byte(hiddenValue)) {
		t.Fatal("the finding or its reproduction holds text the scan withheld")
	}
	spec := generated["filePath"].(string)
	if !strings.HasPrefix(spec, "e2e/specs/repro-") {
		t.Fatalf("the default path is outside the testDir: %s", spec)
	}
	assessed := generated["assessment"].(map[string]any)
	if assessed["assertions"] == nil || assessed["assertions"].(float64) < 2 || len(assessed["findings"].([]any)) != 0 {
		t.Fatalf("assessment of the generated spec: %v\n%s", assessed, generated["code"])
	}
	for _, state := range []struct {
		broken bool
		status string
	}{{true, "failed"}, {false, "passed"}} {
		broken.Store(state.broken)
		result, _ := h.toolCall(t, nextReproID(), "run_test", map[string]any{"spec": spec, "run_timeout": 60})
		if text, _ := json.Marshal(result); bytes.Contains(text, []byte(hiddenValue)) {
			t.Fatalf("broken=%v: the run result holds text the scan withheld", state.broken)
		}
		if result["status"] != state.status || result["executedTests"] != float64(1) {
			t.Fatalf("broken=%v: %v\n%s", state.broken, result, generated["code"])
		}
		// Failing to load the page, or a script error, would not show the finding.
		if text, _ := json.Marshal(result); state.broken && (!strings.Contains(string(text), "expect(") || strings.Contains(string(text), "Error: the page must load")) {
			t.Fatalf("failed without the finding's assertion: %s", text)
		}
	}
}

const reproConfig = `import { defineConfig, devices } from '@playwright/test';
export default defineConfig({
  testDir: './e2e/specs',
  use: { ignoreHTTPSErrors: true, launchOptions: { args: ['--host-resolver-rules=MAP partner.test 127.0.0.1, MAP * ~NOTFOUND, EXCLUDE 127.0.0.1'] } },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
});
`

func TestGeneratedReprosFailOnTheScannedPageAndPassOnceItIsFixed(t *testing.T) {
	root := reproProject(t, reproConfig)
	broken := &atomic.Bool{}
	server := httptest.NewServer(serveRepro(scannedRepros, broken))
	t.Cleanup(server.Close)
	h := startMCP(t, root)
	for _, c := range scannedRepros {
		t.Run(c.name, func(t *testing.T) {
			page := server.URL + "/" + strings.ReplaceAll(c.name, " ", "-")
			broken.Store(true)
			args := map[string]any{"url": page, "allow_private_network": true, "checks": []string{c.check}}
			if c.scan != nil {
				args["weight_budget"] = c.scan
			}
			scanned, isError := h.toolCall(t, nextReproID(), "scan_url", args)
			if isError {
				t.Fatalf("scan: %v", scanned)
			}
			reproduce(t, h, broken, page, selectFinding(t, scanned["findings"], c.message, c.method), c.name == "image alt")
		})
	}
	typecheckRepros(t, root)
	assertNothingHolds(t, root, hiddenValue)
}

// assertNothingHolds searches everything the calls left in the project.
func assertNothingHolds(t *testing.T, root, value string) {
	t.Helper()
	files := 0
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Name() == "node_modules" {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		files++
		data, err := os.ReadFile(path)
		if bytes.Contains(data, []byte(value)) {
			t.Errorf("%s holds text the scan withheld", path)
		}
		return err
	})
	if err != nil || files < 3 {
		t.Fatalf("searched %d files: %v", files, err)
	}
}

// Findings whose request a spec could not tell from another one.
func TestScannedFailuresThatNameNoSingleRequestAreRefused(t *testing.T) {
	root := reproProject(t, reproConfig)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/siblings":
			_, _ = fmt.Fprintf(w, reproPage, `<script>fetch('/gone?a=1'); fetch('/gone?a=2')</script>`)
		case "/many":
			_, _ = fmt.Fprintf(w, reproPage, `<script>for (let i = 0; i < 25; i++) fetch('/gone/' + i)</script>`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	h := startMCP(t, root)
	for _, tc := range []struct{ path, message, want string }{
		{"/siblings", "error: Failed to load resource", "cannot tell them apart"},
		{"/many", "More requests failed", "without naming them"},
	} {
		page := server.URL + tc.path
		scanned, isError := h.toolCall(t, nextReproID(), "scan_url", map[string]any{"url": page, "allow_private_network": true, "checks": []string{"console"}})
		if isError {
			t.Fatalf("scan: %v", scanned)
		}
		refused, isError := h.toolCall(t, nextReproID(), "generate_playwright_repro", map[string]any{"url": page, "finding": selectFinding(t, scanned["findings"], tc.message)})
		if text, _ := refused["error"].(string); !isError || !strings.Contains(text, tc.want) || !strings.Contains(text, "nothing was written") {
			t.Fatalf("%s: %v", tc.path, refused)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "e2e")); !os.IsNotExist(err) {
		t.Fatalf("a refused finding left files: %v", err)
	}
}

func TestGeneratedReprosOfAnHTTPSPageFailBrokenAndPassFixed(t *testing.T) {
	// Resolved before the server changes the working directory.
	checks, err := filepath.Abs(filepath.Join("..", "..", "internal", "browsercheck", "helper"))
	if err != nil {
		t.Fatal(err)
	}
	root := reproProject(t, reproConfig)
	broken := &atomic.Bool{}
	server := httptest.NewUnstartedServer(nil)
	port := server.Listener.Addr().String()[strings.LastIndex(server.Listener.Addr().String(), ":")+1:]
	cases := []reproCase{}
	for _, c := range secureRepros {
		c.broken = strings.ReplaceAll(c.broken, "PORT", port)
		cases = append(cases, c.reproCase)
	}
	server.Config.Handler = serveRepro(cases, broken)
	// The runner refuses the test certificate before it ignores the error.
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	t.Cleanup(server.Close)
	h := startMCP(t, root)
	for _, c := range secureRepros {
		t.Run(c.name, func(t *testing.T) {
			page := server.URL + "/" + strings.ReplaceAll(c.name, " ", "-")
			var findings any = analyzedFindings(t, checks, page, c.finding)
			reproduce(t, h, broken, page, selectFinding(t, findings, c.message), false)
		})
	}
	typecheckRepros(t, root)
}

// typecheckRepros keeps the generated TypeScript valid in a strict project.
func typecheckRepros(t *testing.T, root string) {
	t.Helper()
	specs, _ := filepath.Glob(filepath.Join(root, "e2e", "specs", "*.spec.ts"))
	if len(specs) == 0 {
		t.Fatal("no generated specs to check")
	}
	args := append([]string{filepath.Join(root, "node_modules", "typescript", "bin", "tsc"), "--noEmit", "--strict", "--skipLibCheck", "--target", "ES2022",
		"--lib", "ES2022,DOM,DOM.Iterable", "--module", "nodenext", "--moduleResolution", "nodenext"}, specs...)
	command := exec.Command("node", args...)
	command.Dir = root
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("generated specs do not type-check: %v\n%s", err, out)
	}
}

// The documented path for one finding: scan the running page, generate an SDK
// reproduction, fix the working tree and confirm across the two revisions,
// each served from its own checkout by the project's webServer.
func TestAScannedFindingIsConfirmedAcrossItsFix(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	page := "http://" + address + "/"
	port := address[strings.LastIndex(address, ":")+1:]
	root := reproProject(t, `import { defineConfig } from '@playwright/test';
export default defineConfig({ testDir: './e2e/specs', webServer: { command: 'node server.cjs', url: '`+page+`' } });
`)
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "node_modules\n.9lives\ntest-results\n")
	write("server.cjs", `const html = require('node:fs').readFileSync(__dirname + '/index.html');
require('node:http').createServer((request, response) => response.setHeader('content-type', 'text/html').end(html)).listen(`+port+`, '127.0.0.1');
`)
	write("index.html", fmt.Sprintf(reproPage, `<input id="email">`))
	for _, args := range [][]string{{"init", "--quiet"}, {"add", "."}, {"commit", "--quiet", "-m", "broken"}} {
		command := exec.Command("git", append([]string{"-c", "user.name=9lives", "-c", "user.email=9lives@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		command.Dir = root
		if out, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	h := startMCP(t, root)
	app := exec.Command("node", "server.cjs")
	app.Dir = root
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			_ = app.Process.Kill()
			_ = app.Wait()
		}
	}
	t.Cleanup(stop)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if response, err := http.Get(page); err == nil {
			response.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the application did not start")
		}
	}
	scanned, isError := h.toolCall(t, nextReproID(), "scan_url", map[string]any{"url": page, "allow_private_network": true, "checks": []string{"accessibility"}})
	if isError {
		t.Fatalf("scan: %v", scanned)
	}
	stop()
	generated, isError := h.toolCall(t, nextReproID(), "generate_playwright_repro", map[string]any{"url": page, "sdk": true, "finding": selectFinding(t, scanned["findings"], "Form control")})
	if isError {
		t.Fatalf("generate: %v", generated)
	}
	write("index.html", fmt.Sprintf(reproPage, `<label>Email <input id="email"></label>`))
	confirmed, isError := h.toolCall(t, nextReproID(), "confirm_finding", map[string]any{"spec": generated["filePath"], "unfixed": "HEAD", "run_timeout": 60})
	report, _ := confirmed["report"].(map[string]any)
	if isError || report["verdict"] != "confirmed" {
		t.Fatalf("confirm: %v", confirmed)
	}
}

// The config throws when executed: reading its testDir must not run it.
func TestReproDefaultPathFollowsAConfigThatIsNeverExecuted(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	finding := map[string]any{"category": "seo", "message": "Page title is missing or very short."}
	for _, tc := range []struct{ name, config, dir, note string }{
		{"literal", "throw new Error('executed');\nexport default { testDir: './checks/e2e' };\n", "checks/e2e/", "config was not executed"},
		{"default", "throw new Error('executed');\nexport default {};\n", "tests/", "default testDir"},
		{"filtered", "export default { testDir: 'checks', testMatch: '*.e2e.ts' };\n", "checks/", "may still exclude"},
		{"computed", "export default { testDir: process.env.DIR };\n", ".9lives/repros/", "computes testDir"},
		{"outside", "export default { testDir: '../elsewhere' };\n", ".9lives/repros/", "outside the working directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for name, content := range map[string]string{"package.json": `{"devDependencies":{"@playwright/test":"*"}}`, "playwright.config.ts": tc.config} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			h := startMCP(t, root)
			payload, isError := h.toolCall(t, 1, "generate_playwright_repro", map[string]any{"url": "https://example.com/", "finding": finding})
			notes, _ := json.Marshal(payload["assumptions"])
			if isError || !strings.HasPrefix(payload["filePath"].(string), tc.dir+"repro-") || !bytes.Contains(notes, []byte(tc.note)) {
				t.Fatalf("payload %v", payload)
			}
		})
	}
}

func TestReproTestDirCannotLeadOutsideTheProject(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
		t.Skip("symlinks unavailable")
	}
	for name, content := range map[string]string{"package.json": `{"devDependencies":{"@playwright/test":"*"}}`, "playwright.config.ts": "export default { testDir: './linked/specs' };\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h := startMCP(t, root)
	payload, isError := h.toolCall(t, 1, "generate_playwright_repro", map[string]any{"url": "https://example.com/", "finding": map[string]any{"category": "seo", "message": "Page title is missing or very short."}})
	notes, _ := json.Marshal(payload["assumptions"])
	if isError || !strings.HasPrefix(payload["filePath"].(string), ".9lives/repros/") || !bytes.Contains(notes, []byte("symbolic link")) {
		t.Fatalf("payload %v", payload)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("wrote outside the root: %v", entries)
	}
}
