package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/adapters/playwright"
	"github.com/Quality-Max/9lives-runner/internal/adapters/playwrightsdk"
	"github.com/Quality-Max/9lives-runner/internal/browsercheck"
	"github.com/Quality-Max/9lives-runner/internal/confirm"
	"github.com/Quality-Max/9lives-runner/internal/healing/tier2"
	"github.com/Quality-Max/9lives-runner/internal/meter"
	"github.com/Quality-Max/9lives-runner/internal/prove/wrongtarget"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// MCPToolResultVersion is the version of the JSON each MCP tool returns.
const MCPToolResultVersion = 1

const (
	mcpLatestProtocol = "2025-06-18"
	// One JSON-RPC message per line; a longer line is discarded unread.
	mcpMaxMessage = 4 << 20
	// Tool calls beyond this many in flight are refused rather than queued.
	mcpMaxCalls = 4
	// Bounded diagnostics returned to the agent.
	mcpMaxText = 4 << 10
)

var mcpProtocols = map[string]bool{"2025-06-18": true, "2025-03-26": true, "2024-11-05": true}

const mcpInstructions = "9lives Go runner. run_test executes one Playwright spec with bounded time and validated receipts, optionally on one explicit SDK target; " +
	"only status passed with complete evidence means the test passed. heal_test re-runs a failing spec and repairs a drifted " +
	"selector (offline Tier 1, then the configured agent CLI or API), verifying the candidate in an isolated copy before " +
	"saving it as <spec>.healed or, with apply=true, writing it in place. The opt-in competition check requires human review. " +
	"needs_human means an assertion failed: a possible " +
	"real bug that healing will not mask. assess_test statically reviews a spec or directory for weak or missing assertions " +
	"and analysis limits without running it. confirm_finding compares a reproduction spec across two environment variants or across Git revisions; only verdict confirmed means its assertions failed before " +
	"and passed after, and even that does not show the spec tests the finding. scan_url loads a page once in Chromium and reports " +
	"console, link, accessibility, Core Web Vitals, SEO, security-header, cookie, mixed-content and page-weight findings; " +
	"inspect_page returns the page's structure and ranked role/name locators. Both are observations, not authorization to change " +
	"a site; loopback targets need allow_private_network. inspect_screen ranks the controls on an attached Android device's or " +
	"booted iOS Simulator's screen by their test IDs; it taps and types nothing. generate_playwright_repro writes a deterministic spec for a finding, URL " +
	"or goal and runs nothing; run it with run_test, or generate it with sdk true and use confirm_finding. Paths must be inside " +
	"the server's working directory."

// mcpTools are advertised by tools/list.
var mcpTools = []map[string]any{
	{
		"name":        "prove_wrong_target",
		"title":       "Prove sensitivity to one wrong-target action",
		"description": "Run a passing baseline and redirect one selected Edit click in the built-in disposable two-record fixture. Caught and survived apply only to the selected action, alternate record and assertion profile. No project specs or external sites are run.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"profile":     map[string]any{"type": "string", "enum": []string{"weak", "strong"}},
				"action":      map[string]any{"type": "string", "enum": []string{"open-editor"}},
				"alternative": map[string]any{"type": "string", "enum": []string{"record-b", "record-missing"}},
				"run_timeout": map[string]any{"type": "integer", "minimum": 1, "maximum": int(wrongtarget.MaxTimeout / time.Second), "description": "Seconds per run (default 20)"},
			},
			"required":             []string{"profile", "action", "alternative"},
			"additionalProperties": false,
		},
	},
	{
		"name":        "run_test",
		"title":       "Run a Playwright spec",
		"description": "Execute one Playwright spec through the installed project with a bounded timeout. Returns status passed, failed or incomplete, test counts and the receipt path. With target, runs one SDK project with retries disabled and reports target, validated, targetAssertions and a metadata-only failureSummary on failure. Ordinary runs include each failed test with its failing line and error, Playwright's error context for the first failure (error, ARIA snapshot of the page, marked source). A test.fail() test that passed is listed as failed with expectedStatus failed, status passed and the message 'Expected to fail, but passed.'; it has no error context. incomplete is never a pass.",
		"annotations": executionAnnotations,
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"env":         mcpEnvSchema,
				"spec":        map[string]any{"type": "string", "description": "Path to the spec file"},
				"target":      map[string]any{"type": "string", "description": "One exact @9l/playwright target project: web:<alias>, android:<alias>, ios:<alias> or android-fake:<alias> (synthetic). Only web targets support --allow-origin."},
				"config":      map[string]any{"type": "string", "description": "Optional path to the Playwright configuration file for this target. Requires target."},
				"run_timeout": map[string]any{"type": "integer", "minimum": 1, "description": "Max seconds for the run (default 300, or NINELIVES_RUN_TIMEOUT)"},
			},
			"required":             []string{"spec"},
			"additionalProperties": false,
		},
	},
	{
		"name":        "heal_test",
		"title":       "Heal a failing Playwright spec",
		"description": "Execute the code in a Playwright spec and, if a locator action failed, propose a selector-only repair, verify it in an isolated copy and return the diff with candidate target review evidence when available. state is passed, verified (saved as savedPath), applied, needs_human, unverified, provider_error, canceled, ambiguous or inconclusive. needs_human means a failing assertion: do not force the test green.",
		"annotations": executionAnnotations,
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"env":               mcpEnvSchema,
				"spec":              map[string]any{"type": "string", "description": "Path to the spec file"},
				"check_competition": map[string]any{"type": "boolean", "default": false, "description": "Check one competing repair only for test fixtures that reset state on each run and use stable unique control keys. Requires human review."},
				"review_trace":      map[string]any{"type": "boolean", "default": false, "description": "Save a local masked pre-input action diagram"},
				"apply":             map[string]any{"type": "boolean", "default": false, "description": "Write the verified candidate to the spec in place (default: save <spec>.healed)"},
				"max_proposals":     map[string]any{"type": "integer", "minimum": 1, "maximum": 5, "default": 1, "description": "Maximum Tier 2 proposals"},
				"run_timeout":       map[string]any{"type": "integer", "minimum": 1, "description": "Max seconds for each verification run (default 300, or NINELIVES_RUN_TIMEOUT)"},
			},
			"required":             []string{"spec"},
			"additionalProperties": false,
		},
	},
	{
		"name":        "assess_test",
		"title":       "Assess a spec's assertions",
		"description": "Statically review a spec file, or every spec in a directory, for missing, unawaited or weak assertions, fixed waits, disabled tests, debugging leftovers, fragile selectors and analysis limits. Advisory; nothing is executed.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":         map[string]any{"type": "string", "description": "Spec file or directory"},
				"requirements": map[string]any{"type": "string", "description": "Optional reviewed requirement contract JSON"},
				"screens":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 64, "description": "Optional saved inspect_screen or `9l inspect --format json` results; target tests' test IDs are checked against them"},
			},
			"required":             []string{"path"},
			"additionalProperties": false,
		},
	},
	{
		"name":        "confirm_finding",
		"title":       "Confirm a reported finding",
		"description": "Execute the code in a reproduction spec, which must import test from @9l/playwright, across Git revisions or on the working tree with two allowlisted environment variants. verdict is confirmed (assertion failed before, passed after), not-reproduced, fix-ineffective, regressed or inconclusive. Write the reproduction before fixing a finding; do not call a finding confirmed without this verdict.",
		"annotations": executionAnnotations,
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"unfixed_env": mcpEnvSchema,
				"fixed_env":   mcpEnvSchema,
				"spec":        map[string]any{"type": "string", "description": "Path to the reproduction spec in the working tree"},
				"unfixed":     map[string]any{"type": "string", "description": "Git revision the finding was reported against, such as HEAD or main"},
				"fixed":       map[string]any{"type": "string", "description": "Git revision with the fix (default: the working tree)"},
				"finding_id":  map[string]any{"type": "string", "description": "Short label recorded as given, such as an issue key"},
				"finding":     map[string]any{"type": "string", "description": "Finding text; only its SHA-256 is recorded"},
				"run_timeout": map[string]any{"type": "integer", "minimum": 1, "description": "Max seconds for each of the two runs (default 300, or NINELIVES_RUN_TIMEOUT)"},
			},
			"required":             []string{"spec"},
			"additionalProperties": false,
		},
	},
	{
		"name":        "scan_url",
		"title":       "Scan a URL",
		"description": "Load a URL once in Chromium and report console errors, failed requests, broken links, accessibility, Core Web Vitals (INP is not measured), SEO, security headers, cookies and trackers, mixed content and page weight, with a 0-100 score (100 minus 35, 20, 10, 4 and 0 points per critical, high, medium, low and info finding after deduplication, floored at 0; A from 90, B from 75, C from 60, D from 40, else F; the result's scoring object states these with the grade), graded findings, reproduction steps and suggested fixes. Repeated prefetch and RSC aborts by the page's own router are one info finding with occurrences and a capped urls list. Makes outbound requests. baseline (a previous JSON result or a path to one) adds a delta of new, fixed and unchanged findings. format markdown returns a graded report; issue returns one tracker-ready block per finding. storage_state_path loads a Playwright storage-state file for an authenticated page and requires acknowledge_private_content true; its credentials are never returned. screenshot writes a temporary file.",
		"annotations": map[string]any{"readOnlyHint": false, "destructiveHint": false, "idempotentHint": false, "openWorldHint": true},
		"inputSchema": map[string]any{
			"type": "object",
			"properties": mergeProperties(pageProperties, map[string]any{
				"checks":     map[string]any{"type": "array", "minItems": 1, "items": map[string]any{"type": "string", "enum": browsercheck.Checks}, "description": "Checks to run (default: all)"},
				"baseline":   map[string]any{"type": []string{"string", "object"}, "description": "A previous scan result, or a path to one saved as JSON"},
				"max_links":  map[string]any{"type": "integer", "minimum": 0, "maximum": 250, "description": "Maximum links to check (default 50)"},
				"screenshot": map[string]any{"type": "boolean", "description": "Capture a screenshot to a temporary file"},
				"weight_budget": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"total_bytes":     map[string]any{"type": "integer", "minimum": 1},
						"request_count":   map[string]any{"type": "integer", "minimum": 1},
						"render_blocking": map[string]any{"type": "integer", "minimum": 0},
						"image_bytes":     map[string]any{"type": "integer", "minimum": 1},
						"script_bytes":    map[string]any{"type": "integer", "minimum": 1},
					},
					"additionalProperties": false,
					"description":          "Page-weight budget to scan against",
				},
				"format":       map[string]any{"type": "string", "enum": []string{"json", "markdown", "issue"}, "default": "json"},
				"min_severity": map[string]any{"type": "string", "enum": severities, "description": "With format issue, only findings at or above this severity"},
			}),
			"required":             []string{"url"},
			"additionalProperties": false,
		},
	},
	{
		"name":        "inspect_page",
		"title":       "Inspect a page",
		"description": "Load a URL in Chromium and return its title, headings, forms and interactive controls with ranked role/name, label and test-id locators, each control's locator stability, a page testability verdict and, on request, Chromium's accessibility tree. Makes outbound requests; does not intentionally change the page. storage_state_path loads a Playwright storage-state file for an authenticated page and requires acknowledge_private_content true; its credentials are never returned.",
		"annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": false, "openWorldHint": true},
		"inputSchema": map[string]any{
			"type": "object",
			"properties": mergeProperties(pageProperties, map[string]any{
				"include_accessibility_tree": map[string]any{"type": "boolean", "description": "Include Chromium's accessibility tree"},
				"include_forms":              map[string]any{"type": "boolean", "description": "Include form structure"},
				"format":                     map[string]any{"type": "string", "enum": []string{"json", "markdown"}, "default": "json"},
			}),
			"required":             []string{"url"},
			"additionalProperties": false,
		},
	},
	{
		"name":        "inspect_screen",
		"title":       "Inspect a device screen",
		"description": "Rank each control on a device screen by the handle the 9lives driver would find it with: stable (a unique test ID, used with app.getByTestId), repeated (an ID other elements share, which getByTestId refuses as ambiguous), copy (only its text or label; on Android with the controls alias that reaches it, on iOS unreachable for the 9lives driver) or none (coordinates only), plus the share with a unique test ID. android reads the active window of an attached device with one uiautomator dump over adb, installs nothing and fails while an Appium or UiAutomator2 session holds uiautomator. ios reads the foreground app of a booted Simulator through a private Appium session that names no app, so the app is not launched, reset or terminated; WebDriverAgent is installed on the simulator, needs the pinned iOS tools (NINELIVES_IOS_TOOLS) and starts in seconds with NINELIVES_IOS_WDA_PRODUCTS, minutes without. Nothing is tapped or typed; the result quotes on-screen text.",
		"annotations": map[string]any{"readOnlyHint": false, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false},
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"platform": map[string]any{"type": "string", "enum": []string{"android", "ios"}},
				"serial":   map[string]any{"type": "string", "description": "Android: adb serial; required when several devices are attached"},
				"package":  map[string]any{"type": "string", "description": "Android: report only controls of this package"},
				"udid":     map[string]any{"type": "string", "description": "iOS: simulator UDID; required when several simulators are booted"},
				"format":   map[string]any{"type": "string", "enum": []string{"json", "markdown"}, "default": "json"},
				"timeout":  map[string]any{"type": "integer", "minimum": 1, "description": "Seconds"},
			},
			"required":             []string{"platform"},
			"additionalProperties": false,
		},
	},
	{
		"name":        "generate_playwright_repro",
		"title":       "Generate a Playwright reproduction",
		"description": "Write a minimal Playwright spec for a scan finding, URL or plain-language goal from deterministic templates. Makes no network request and runs nothing. output_path is relative to the server's working directory and must name a .spec or .test file (default: a new file below .9lives/repros); an existing file is replaced only with overwrite true. sdk true imports from @9l/playwright, as confirm_finding requires. Review the selectors and assertions before relying on it.",
		"annotations": map[string]any{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false, "openWorldHint": false},
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url":         map[string]any{"type": "string", "format": "uri", "description": "Page the reproduction opens"},
				"goal":        map[string]any{"type": "string", "description": "What the reproduction should show"},
				"finding":     map[string]any{"type": "object", "description": "A finding from scan_url"},
				"test_name":   map[string]any{"type": "string", "description": "Test title"},
				"output_path": map[string]any{"type": "string", "description": "Spec path relative to the working directory"},
				"overwrite":   map[string]any{"type": "boolean", "default": false},
				"sdk":         map[string]any{"type": "boolean", "default": false, "description": "Import test and expect from @9l/playwright"},
			},
			"required":             []string{"url"},
			"additionalProperties": false,
		},
	},
}

// pageProperties are the scan_url and inspect_page arguments that choose and load the page.
var pageProperties = map[string]any{
	"url":                         map[string]any{"type": "string", "format": "uri", "description": "http or https URL"},
	"allow_private_network":       map[string]any{"type": "boolean", "description": "Permit a loopback target such as a locally started app; other private addresses stay blocked"},
	"storage_state_path":          map[string]any{"type": "string", "description": "Playwright storage-state file inside the working directory, for an authenticated page"},
	"acknowledge_private_content": map[string]any{"type": "boolean", "const": true, "description": "Required with storage_state_path: the result may contain private page content"},
	"viewport": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"width":  map[string]any{"type": "integer", "minimum": 320, "maximum": 3840},
			"height": map[string]any{"type": "integer", "minimum": 320, "maximum": 2400},
		},
		"required":             []string{"width", "height"},
		"additionalProperties": false,
	},
	"timeout": map[string]any{"type": "integer", "minimum": 1, "description": "Max seconds for the check (default 300, or NINELIVES_RUN_TIMEOUT)"},
}

func mergeProperties(sets ...map[string]any) map[string]any {
	merged := map[string]any{}
	for _, set := range sets {
		for name, schema := range set {
			merged[name] = schema
		}
	}
	return merged
}

// mcpToolNames are the tools tools/call accepts.
var mcpToolNames = func() map[string]bool {
	names := map[string]bool{}
	for _, tool := range mcpTools {
		names[tool["name"].(string)] = true
	}
	return names
}()

// textResult is a tool result returned as its text rather than as JSON.
type textResult string

type mcpMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type mcpServer struct {
	approval       mcpApproval
	allowedOrigins []string
	// root contains every tool path; empty when NINELIVES_MCP_UNRESTRICTED=1.
	root        string
	workspace   string
	passEnv     []string
	allowEnv    []string
	provider    tier2.Provider
	model       string
	runTimeout  time.Duration
	receiptDir  string
	healReceipt string
	out         io.Writer
	log         io.Writer
	// meter counts what an agent reads and writes; nil unless NINELIVES_METER is set.
	meter *meter.MCP

	writeMu sync.Mutex
	// Heals run one at a time. A queued heal waits on this one-slot channel
	// rather than a mutex, so cancelling it frees its request slot at once.
	healSlot chan struct{}
	mu       sync.Mutex
	calls    map[string]context.CancelFunc
	wg       sync.WaitGroup
}

// toolError is returned to the agent as an isError tool result.
type toolError struct{ message string }

func (e toolError) Error() string { return e.message }

// failedResult is a complete tool result reported with isError, so a failed
// call still returns its evidence.
type failedResult struct{ payload any }

func (failedResult) Error() string { return "tool failed" }

func mcpCommand(args []string, in io.Reader, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(errOut)
	providerName := fs.String("provider", "", "heal_test Tier 2 provider, or none for offline Tier 1 only; default: an installed agent CLI or configured API key")
	model := fs.String("model", os.Getenv("NINELIVES_MODEL"), "provider model")
	providerURL := fs.String("provider-url", "", "local/provider HTTP URL")
	receiptDir := fs.String("receipt-dir", defaultReceipts, "run_test receipts")
	healReceipts := fs.String("heal-receipt-dir", ".9lives/healing-receipts", "heal_test verification receipts")
	approvalMode := fs.String("execution-approval", "", "authorization for execution tools: elicit or unattended (omitted: legacy)")
	var passEnv, allowEnv envNames
	var originFlags browserOriginFlags
	fs.Var(&originFlags, "allow-origin", "run SDK specs with this browser origin allowed (repeatable)")
	fs.Var(&passEnv, "pass-env", "forward this environment variable to test processes (repeatable or comma-separated)")
	fs.Var(&allowEnv, "allow-env", "allow a per-call test variable without forwarding its startup value (repeatable or comma-separated)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return exitUsage
	}
	// The project's committed names come first; --pass-env adds to them.
	if _, ok := applyProjectPassEnv(&passEnv, errOut); !ok {
		return exitUsage
	}
	if err := originFlags.validate(); err != nil {
		fmt.Fprintln(errOut, "9l:", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(errOut, "9l: mcp takes no arguments; start it in the project directory")
		return exitUsage
	}
	for _, name := range allowEnv {
		if !mcpEnvName.MatchString(name) || reservedMCPEnv(name) {
			fmt.Fprintln(errOut, "9l: --allow-env requires a valid, non-reserved environment variable name")
			return exitUsage
		}
	}
	approval := mcpApproval{mode: *approvalMode}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "execution-approval" && approval.mode == "" {
			approval.mode = "invalid"
		}
	})
	switch approval.mode {
	case "", approvalElicit, approvalUnattended:
	default:
		fmt.Fprintln(errOut, "9l: --execution-approval must be elicit or unattended")
		return exitUsage
	}
	if approval.mode != "" {
		if _, err := rand.Read(approval.key[:]); err != nil {
			fmt.Fprintln(errOut, "9l: could not initialize execution approval")
			return exitUsage
		}
		fmt.Fprintln(errOut, "9l:"+approval.instructions())
	}

	sweepOnStart(*receiptDir, *healReceipts)
	provider, err := resolveHealProvider(*providerName, *model, *providerURL)
	if err != nil {
		if _, settingErr := tier2.AutoDetectEnabled(); settingErr != nil {
			fmt.Fprintln(errOut, "9l:", settingErr)
		} else {
			fmt.Fprintln(errOut, "9l: heal provider unavailable")
		}
		return exitUsage
	}
	server := &mcpServer{approval: approval, allowedOrigins: originFlags.origins, passEnv: passEnv, allowEnv: allowEnv, provider: provider, model: *model, runTimeout: nativeRunTimeout(),
		receiptDir: *receiptDir, healReceipt: *healReceipts, out: out, log: errOut, meter: meterServer(errOut), calls: map[string]context.CancelFunc{}, healSlot: make(chan struct{}, 1)}
	{
		cwd, err := os.Getwd()
		if err == nil {
			cwd, err = filepath.EvalSymlinks(cwd)
		}
		if err != nil {
			fmt.Fprintln(errOut, "9l: mcp cannot resolve its working directory")
			return exitUsage
		}
		server.workspace = cwd
		if os.Getenv("NINELIVES_MCP_UNRESTRICTED") != "1" {
			server.root = cwd
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server.serve(ctx, in)
	return 0
}

// serve answers newline-delimited JSON-RPC until stdin closes or ctx ends,
// then cancels tool calls still running and waits for them.
func (s *mcpServer) serve(ctx context.Context, in io.Reader) {
	lines := make(chan []byte)
	go func() {
		defer close(lines)
		reader := bufio.NewReaderSize(in, 64<<10)
		for {
			line, err := readMessage(reader)
			if line != nil {
				select {
				case lines <- line:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	defer func() {
		s.mu.Lock()
		for _, cancel := range s.calls {
			cancel()
		}
		s.mu.Unlock()
		s.wg.Wait()
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case line, ok := <-lines:
			if !ok {
				return
			}
			s.handle(ctx, line)
		}
	}
}

// readMessage returns the next line. A line over mcpMaxMessage is discarded
// through its newline and returned as oversizedLine, which is answered as a
// parse error.
func readMessage(reader *bufio.Reader) ([]byte, error) {
	var line []byte
	oversized := false
	for {
		chunk, err := reader.ReadSlice('\n')
		if !oversized && len(line)+len(chunk) > mcpMaxMessage {
			oversized, line = true, nil
		}
		if !oversized {
			line = append(line, chunk...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if oversized {
			return oversizedLine, err
		}
		return line, err
	}
}

var oversizedLine = []byte{0}

func (s *mcpServer) handle(ctx context.Context, line []byte) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return
	}
	s.meter.Client(line)
	var message mcpMessage
	if line[0] != '{' {
		code, text := -32700, "Parse error"
		if json.Valid(line) {
			code, text = -32600, "Invalid Request"
		}
		s.send(map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": code, "message": text}})
		return
	}
	if err := json.Unmarshal(line, &message); err != nil {
		s.send(map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32700, "message": "Parse error"}})
		return
	}
	if message.Method == "" && (len(message.Result) != 0 || len(message.Error) != 0) {
		s.approvalReply(message, line)
		return
	}
	notification := len(message.ID) == 0
	switch message.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(message.Params, &params)
		protocol := mcpLatestProtocol
		if mcpProtocols[params.ProtocolVersion] {
			protocol = params.ProtocolVersion
		}
		if !notification && message.JSONRPC == "2.0" {
			s.initializeApproval(protocol, message.Params)
		}
		s.result(message.ID, map[string]any{
			"protocolVersion": protocol,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "9lives", "title": "9lives Go runner", "version": version},
			"instructions":    mcpInstructions + " heal_test provider: " + tier2.Describe(s.provider) + "." + s.approval.instructions(),
		})
	case "ping":
		s.result(message.ID, map[string]any{})
	case "tools/list":
		s.result(message.ID, map[string]any{"tools": mcpTools})
	case "tools/call":
		if notification {
			return
		}
		s.call(ctx, message)
	case "notifications/cancelled":
		var params struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(message.Params, &params) == nil {
			s.mu.Lock()
			if cancel := s.calls[string(params.RequestID)]; cancel != nil {
				cancel()
			}
			s.mu.Unlock()
		}
	default:
		if !notification {
			s.send(map[string]any{"jsonrpc": "2.0", "id": message.ID, "error": map[string]any{"code": -32601, "message": "Method not found"}})
		}
	}
}

// call runs a tool in its own goroutine so cancellation and other requests
// are still read while it runs. A canceled call gets no response.
func (s *mcpServer) call(ctx context.Context, message mcpMessage) {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if json.Unmarshal(message.Params, &params) != nil || !mcpToolNames[params.Name] {
		s.send(map[string]any{"jsonrpc": "2.0", "id": message.ID, "error": map[string]any{"code": -32602, "message": "Unknown tool"}})
		return
	}
	key := string(message.ID)
	callCtx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	if _, duplicate := s.calls[key]; duplicate || len(s.calls) >= mcpMaxCalls {
		s.mu.Unlock()
		cancel()
		s.toolResult(message.ID, map[string]any{"version": MCPToolResultVersion, "error": "too many tool calls in progress or duplicate request id"}, true)
		return
	}
	s.calls[key] = cancel
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			delete(s.calls, key)
			s.mu.Unlock()
			cancel()
		}()
		payload, err := s.runTool(callCtx, params.Name, params.Arguments)
		if callCtx.Err() != nil {
			return
		}
		var failed failedResult
		if errors.As(err, &failed) {
			s.toolResult(message.ID, failed.payload, true)
			return
		}
		if err != nil {
			var tool toolError
			text := "tool failed"
			if errors.As(err, &tool) {
				text = tool.message
			}
			s.toolResult(message.ID, map[string]any{"version": MCPToolResultVersion, "error": text}, true)
			return
		}
		if text, ok := payload.(textResult); ok {
			s.result(message.ID, map[string]any{"content": []map[string]any{{"type": "text", "text": string(text)}}, "isError": false})
			return
		}
		s.toolResult(message.ID, payload, false)
	}()
}

// decodeArguments decodes a tool's arguments into its own struct, so an
// argument another tool takes is refused like any unknown one, as each
// schema's additionalProperties: false declares.
func decodeArguments(name string, raw json.RawMessage, target any) error {
	if len(raw) == 0 {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(target) != nil {
		return toolError{"invalid arguments for " + name}
	}
	return nil
}

func (s *mcpServer) timeoutArgument(seconds *int) (time.Duration, error) {
	if seconds == nil {
		return s.runTimeout, nil
	}
	if *seconds < 1 {
		return 0, toolError{"run_timeout must be at least 1 second"}
	}
	if int64(*seconds) > int64((1<<63-1)/time.Second) {
		return 0, toolError{"run_timeout is too large"}
	}
	return time.Duration(*seconds) * time.Second, nil
}

func (s *mcpServer) runTool(ctx context.Context, name string, raw json.RawMessage) (any, error) {
	switch name {
	case "prove_wrong_target":
		if len(s.allowedOrigins) > 0 {
			return nil, toolError{"prove_wrong_target requires its own dynamic loopback origins and is unavailable with --allow-origin"}
		}
		var args struct {
			wrongtarget.Selection
			RunTimeout *int `json:"run_timeout"`
		}
		if err := decodeArguments(name, raw, &args); err != nil {
			return nil, err
		}
		timeout := wrongtarget.DefaultTimeout
		if args.RunTimeout != nil {
			if *args.RunTimeout < 1 || *args.RunTimeout > int(wrongtarget.MaxTimeout/time.Second) {
				return nil, toolError{"run_timeout must be between 1 and 30 seconds"}
			}
			timeout = time.Duration(*args.RunTimeout) * time.Second
		}
		if err := args.Selection.Validate(); err != nil {
			return nil, toolError{err.Error()}
		}
		report, err := runWrongTarget(ctx, args.Selection, s.receiptDir, timeout)
		if err != nil {
			return nil, toolError{err.Error()}
		}
		return report, nil
	case "run_test":
		var args mcpRunArgs
		if err := decodeArguments(name, raw, &args); err != nil {
			return nil, err
		}
		return s.runTest(ctx, args)
	case "heal_test":
		if len(s.allowedOrigins) > 0 {
			return nil, toolError{"heal_test uses the ordinary Playwright path and is unavailable with --allow-origin"}
		}
		var args struct {
			Env              json.RawMessage `json:"env"`
			Spec             string          `json:"spec"`
			Apply            bool            `json:"apply"`
			ReviewTrace      bool            `json:"review_trace"`
			CheckCompetition bool            `json:"check_competition"`
			MaxProposals     *int            `json:"max_proposals"`
			RunTimeout       *int            `json:"run_timeout"`
		}
		if err := decodeArguments(name, raw, &args); err != nil {
			return nil, err
		}
		timeout, err := s.timeoutArgument(args.RunTimeout)
		if err != nil {
			return nil, err
		}
		spec, err := s.contained(args.Spec, false)
		if err != nil {
			return nil, err
		}
		proposals := 1
		if args.MaxProposals != nil {
			if *args.MaxProposals < 1 || *args.MaxProposals > 5 {
				return nil, toolError{"max_proposals must be 1 to 5"}
			}
			proposals = *args.MaxProposals
		}
		env, err := s.resolveCallEnv(args.Env)
		if err != nil {
			return nil, err
		}
		return s.healTest(ctx, spec, args.Apply, proposals, timeout, args.ReviewTrace, args.CheckCompetition, env)
	case "confirm_finding":
		var args struct {
			Spec       string          `json:"spec"`
			Unfixed    json.RawMessage `json:"unfixed"`
			Fixed      json.RawMessage `json:"fixed"`
			UnfixedEnv json.RawMessage `json:"unfixed_env"`
			FixedEnv   json.RawMessage `json:"fixed_env"`
			FindingID  string          `json:"finding_id"`
			Finding    string          `json:"finding"`
			RunTimeout *int            `json:"run_timeout"`
		}
		if err := decodeArguments(name, raw, &args); err != nil {
			return nil, err
		}
		timeout, err := s.timeoutArgument(args.RunTimeout)
		if err != nil {
			return nil, err
		}
		options := confirmOptions{
			finding: args.Finding, findingID: args.FindingID, workers: 1, timeout: timeout,
			maxOutputBytes: 4 << 20, receiptDir: s.receiptDir,
		}
		envMode := args.UnfixedEnv != nil || args.FixedEnv != nil
		if err := validateConfirmMode(args.Unfixed != nil, args.UnfixedEnv != nil, args.FixedEnv != nil, args.Unfixed != nil || args.Fixed != nil); err != nil {
			return nil, toolError{err.Error()}
		}
		if envMode {
			unfixed, err := s.resolveCallEnv(args.UnfixedEnv)
			if err != nil {
				return nil, err
			}
			fixed, err := s.resolveCallEnv(args.FixedEnv)
			if err != nil {
				return nil, err
			}
			options.environments = &confirmEnvironments{unfixed: unfixed, fixed: fixed}
		} else {
			env, err := s.resolveCallEnv(nil)
			if err != nil {
				return nil, err
			}
			options.passEnv, options.passEnvValues = env.Names, env.Values
			if json.Unmarshal(args.Unfixed, &options.unfixed) != nil || options.unfixed == "" {
				return nil, toolError{"unfixed is required and must be a non-empty revision"}
			}
			if args.Fixed != nil && json.Unmarshal(args.Fixed, &options.fixed) != nil {
				return nil, toolError{"fixed must be a revision string"}
			}
		}
		options.spec, err = s.contained(args.Spec, false)
		if err != nil {
			return nil, err
		}
		return s.confirmFinding(ctx, options)
	case "scan_url", "inspect_page", "inspect_screen", "generate_playwright_repro":
		return s.browserTool(ctx, name, raw)
	default:
		var args struct {
			Path         string   `json:"path"`
			Requirements string   `json:"requirements"`
			Screens      []string `json:"screens"`
		}
		if err := decodeArguments(name, raw, &args); err != nil {
			return nil, err
		}
		path, err := s.contained(args.Path, true)
		if err != nil {
			return nil, err
		}
		requirements := ""
		if args.Requirements != "" {
			if requirements, err = s.contained(args.Requirements, false); err != nil {
				return nil, err
			}
		}
		screens := make([]string, 0, len(args.Screens))
		for _, screen := range args.Screens {
			contained, err := s.contained(screen, false)
			if err != nil {
				return nil, err
			}
			screens = append(screens, contained)
		}
		return s.assessTest(ctx, path, requirements, screens)
	}
}

// contained resolves a tool path, which must exist inside the server's root.
// Running or healing a spec executes it, so an agent cannot point the server
// at files elsewhere unless NINELIVES_MCP_UNRESTRICTED=1.
func (s *mcpServer) contained(raw string, allowDir bool) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", toolError{"a path is required"}
	}
	absolute, err := filepath.Abs(raw)
	if err == nil {
		absolute, err = filepath.EvalSymlinks(absolute)
	}
	if err != nil {
		return "", toolError{"path not found: " + raw}
	}
	info, err := os.Stat(absolute)
	if err != nil || !(info.Mode().IsRegular() || (allowDir && info.IsDir())) {
		return "", toolError{"not a regular file: " + raw}
	}
	if s.root != "" {
		relative, err := filepath.Rel(s.root, absolute)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return "", toolError{"path is outside the server's working directory: " + raw + "; start `9l mcp` in the project root or set NINELIVES_MCP_UNRESTRICTED=1"}
		}
	}
	return absolute, nil
}

type mcpRunArgs struct {
	Spec       string          `json:"spec"`
	Env        json.RawMessage `json:"env"`
	RunTimeout *int            `json:"run_timeout"`
	// Distinguish omission from null: malformed targeting must never run the default project.
	Target json.RawMessage `json:"target"`
	Config json.RawMessage `json:"config"`
}

type mcpTargetResult struct {
	Target           string                 `json:"target"`
	Validated        bool                   `json:"validated"`
	TargetAssertions int                    `json:"targetAssertions"`
	FailureSummary   *runner.FailureSummary `json:"failureSummary,omitempty"`
}

type mcpRunResult struct {
	*mcpTargetResult
	BrowserOrigins []runner.BrowserOrigins `json:"browserOrigins,omitempty"`
	Version        int                     `json:"version"`
	Spec           string                  `json:"spec"`
	Status         string                  `json:"status"`
	RunID          string                  `json:"runId"`
	ExecutedTests  int                     `json:"executedTests"`
	FailureCount   int                     `json:"failureCount"`
	SkippedTests   int                     `json:"skippedTests"`
	Reason         string                  `json:"reason,omitempty"`
	Failure        string                  `json:"failure,omitempty"`
	// Failures names each failed test with its failing line, error start and
	// attachments; FailureContext is the first failure's Playwright
	// error-context.md (error, ARIA snapshot of the page, marked source).
	Failures       []runner.TestFailure `json:"failures,omitempty"`
	FailureContext string               `json:"failureContext,omitempty"`
	Receipt        string               `json:"receipt,omitempty"`
	// PassEnv describes the listed names in the worker environment.
	PassEnv  *runner.PassedEnvironment `json:"passEnv,omitempty"`
	Approval *runner.ExecutionApproval `json:"approval,omitempty"`
}

const mcpMaxFailureContext = 8 << 10

func (s *mcpServer) runTestOptions(args mcpRunArgs) (runner.PlanOptions, error) {
	opts := runner.PlanOptions{
		MaxJobs: 1, MaxParallel: 1, MaxAttempts: 1, MaxOutputBytes: 4 << 20,
		Adapters: []runner.Adapter{playwright.New()},
	}
	if args.Target != nil {
		var target string
		if json.Unmarshal(args.Target, &target) != nil || !playwrightsdk.ValidTarget(target) {
			return runner.PlanOptions{}, toolError{"target must be one exact web:<alias>, android:<alias>, ios:<alias> or android-fake:<alias> project"}
		}
		if len(s.allowedOrigins) > 0 && !strings.HasPrefix(target, "web:") {
			return runner.PlanOptions{}, toolError{"--allow-origin supports web targets only"}
		}
		opts.Targets = []string{target}
	}
	if args.Config != nil {
		if len(opts.Targets) == 0 {
			return runner.PlanOptions{}, toolError{"config requires target"}
		}
		var config string
		if json.Unmarshal(args.Config, &config) != nil || config == "" {
			return runner.PlanOptions{}, toolError{"config must be a non-empty path"}
		}
		path, err := s.contained(config, false)
		if err != nil {
			return runner.PlanOptions{}, err
		}
		opts.Config = path
	}
	if len(opts.Targets) > 0 || len(s.allowedOrigins) > 0 {
		opts.Adapters = []runner.Adapter{playwrightsdk.New().WithOrigins(s.allowedOrigins)}
	}
	return opts, nil
}

func (s *mcpServer) runTest(ctx context.Context, args mcpRunArgs) (any, error) {
	timeout, err := s.timeoutArgument(args.RunTimeout)
	if err != nil {
		return nil, err
	}
	spec, err := s.contained(args.Spec, false)
	if err != nil {
		return nil, err
	}
	env, err := s.resolveCallEnv(args.Env)
	if err != nil {
		return nil, err
	}

	opts, err := s.runTestOptions(args)
	if err != nil {
		return nil, err
	}
	plan, err := runner.BuildPlan([]string{spec}, opts)
	if err != nil {
		return nil, toolError{"plan: " + err.Error()}
	}
	if len(plan.Jobs) != 1 {
		if len(opts.Targets) > 0 && len(plan.Skipped) == 1 {
			return nil, toolError{"plan: " + bounded(plan.Skipped[0].Reason)}
		}
		return nil, toolError{"not a Playwright spec this runner can execute: " + spec}
	}
	options := runner.ExecuteOptions{
		Workers: opts.MaxParallel, Timeout: timeout, MaxAttempts: opts.MaxAttempts, MaxOutputBytes: opts.MaxOutputBytes,
		PassEnv: env.Names, PassEnvValues: env.Values, ReceiptDir: s.receiptDir, Adapters: opts.Adapters,
		OmitWorkerStartupErrors: len(opts.Targets) > 0,
	}
	approved, err := s.approveExecution(ctx, "run_test", spec, "", nil, []approvalExecution{{Job: plan.Jobs[0], Timeout: options.Timeout, PassEnv: options.PassEnv, PassEnvValues: options.PassEnvValues, BrowserOrigins: s.allowedOrigins}}, nil)
	if err != nil {
		return nil, err
	}
	approved.attach(&options, 0)
	summary, err := runner.Execute(ctx, plan, options)
	var setup runner.SetupError
	if errors.As(err, &setup) {
		return nil, toolError{setup.Error()}
	}
	result := mcpRunResult{Version: MCPToolResultVersion, Spec: spec, RunID: summary.RunID, PassEnv: summary.PassEnv, Approval: approved.record}
	switch runExitCode(summary, err != nil) {
	case exitPassed:
		result.Status = "passed"
	case exitFailed:
		result.Status = "failed"
	default:
		result.Status = "incomplete"
	}
	if len(summary.Receipts) > 0 {
		receipt := summary.Receipts[len(summary.Receipts)-1]
		result.ExecutedTests, result.FailureCount, result.SkippedTests = receipt.ExecutedTests, receipt.FailureCount, receipt.SkippedTests
		result.BrowserOrigins = receipt.BrowserOrigins
		result.Reason, result.Receipt = bounded(receipt.Error), receipt.ReceiptPath
		if len(opts.Targets) > 0 {
			// Do not parse the SDK worker's stdout as a Playwright failure report.
			result.mcpTargetResult = &mcpTargetResult{
				Target: receipt.Target, Validated: receipt.Validated,
				TargetAssertions: receipt.TargetAssertions, FailureSummary: receipt.FailureSummary,
			}
			return result, nil
		}
		if receipt.Status != runner.StatusPassed && receipt.Evidence.StdoutPath != "" {
			if raw, readErr := os.ReadFile(receipt.Evidence.StdoutPath); readErr == nil {
				result.Failure = bounded(playwright.FailureContext(raw))
			}
		}
		result.Failures = receipt.Failures
		result.FailureContext = firstFailureContext(receipt.Failures)
	} else if err != nil {
		result.Reason = "execution did not complete"
	}
	return result, nil
}

type mcpHealResult struct {
	Version int    `json:"version"`
	Spec    string `json:"spec"`
	tier2.Session
	Diff  string `json:"diff,omitempty"`
	Note  string `json:"note,omitempty"`
	Error string `json:"error,omitempty"`
	// PassEnv describes the listed names from the original run.
	PassEnv  *runner.PassedEnvironment `json:"passEnv,omitempty"`
	Approval *runner.ExecutionApproval `json:"approval,omitempty"`
}

func (s *mcpServer) healTest(ctx context.Context, spec string, apply bool, proposals int, timeout time.Duration, reviewTrace, checkCompetition bool, env mcpCallEnv) (any, error) {
	select {
	case s.healSlot <- struct{}{}:
		defer func() { <-s.healSlot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	// Native healing reads at most 1 MiB of source; refuse a larger file
	// before reading it.
	if info, err := os.Stat(spec); err != nil || info.Size() > tier2.MaxSourceBytes {
		return nil, toolError{"spec cannot be read or exceeds the 1 MiB healing input limit"}
	}
	original, err := os.ReadFile(spec)
	if err != nil {
		return nil, toolError{"spec cannot be read"}
	}
	// apply=true requests an automatic write when the session permits it.
	var passEnv *runner.PassedEnvironment
	options := healOptions{Spec: spec, Provider: s.provider, Model: s.model, MaxProposals: proposals, RunTimeout: timeout, ReceiptDir: s.healReceipt, PassEnv: env.Names, PassEnvValues: env.Values, passEnvReport: &passEnv, Apply: apply, ReviewTrace: reviewTrace, CheckCompetition: checkCompetition}
	var approval *runner.ExecutionApproval
	var approvalErr error
	healCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	options.approve = func(ctx context.Context, job runner.Job, label, expectedSHA string, execution *runner.ExecuteOptions) error {
		effects := "May run isolated selector-repair candidates and save a verified repair as <spec>.healed."
		if apply {
			effects = "May run isolated selector-repair candidates and write a verified repair to the original spec."
		}
		details := []any{label, apply, proposals, reviewTrace, checkCompetition, tier2.Describe(s.provider), s.model}
		approved, err := s.approveExecution(ctx, "heal_test", spec, effects, details, []approvalExecution{{Job: job, Timeout: execution.Timeout, PassEnv: execution.PassEnv, PassEnvValues: execution.PassEnvValues, ExpectedSpecSHA256: expectedSHA}}, nil)
		if err != nil {
			approvalErr = err
			cancel()
			return err
		}
		if label == "original" {
			approval = approved.record
		}
		approved.attach(execution, 0)
		if guard := execution.BeforeLaunch; guard != nil {
			execution.BeforeLaunch = func(ctx context.Context, job runner.Job, values map[string]string) error {
				if err := guard(ctx, job, values); err != nil {
					approvalErr = err
					cancel()
					return err
				}
				return nil
			}
		}
		return nil
	}
	session, err := healSpec(healCtx, options)
	if approvalErr != nil && approval == nil {
		return nil, approvalErr
	}
	if err != nil && session.State == "" {
		return nil, toolError{"healing did not start: " + bounded(err.Error())}
	}
	result := mcpHealResult{Version: MCPToolResultVersion, Spec: spec, Session: session, PassEnv: passEnv, Approval: approval}
	result.Original.Failure = bounded(session.Original.Failure)
	result.Tier1, result.Verified = boundedRun(session.Tier1), boundedRun(session.Verified)
	candidatePath := session.SavedPath
	if session.Applied {
		candidatePath = spec
	}
	if candidatePath != "" {
		if candidate, readErr := os.ReadFile(candidatePath); readErr == nil {
			result.Diff = unifiedLines(string(original), string(candidate))
		}
	}
	if session.State == "needs_human" {
		result.Note = "possible real bug: an assertion failed, and healing does not rewrite assertions to force a pass"
	}
	if approvalErr != nil {
		result.Error = approvalErr.Error()
		return nil, failedResult{result}
	}
	if err != nil {
		// The session's evidence stays in the result; nothing was saved or
		// applied unless savedPath or applied says so.
		result.Error = healFailure(session, apply)
		return nil, failedResult{result}
	}
	return result, nil
}

// boundedRun is run with its failure text bounded; a stage that was not
// attempted stays null.
func boundedRun(run *tier2.RunResult) *tier2.RunResult {
	if run == nil {
		return nil
	}
	copied := *run
	copied.Failure = bounded(run.Failure)
	return &copied
}

func (s *mcpServer) assessTest(ctx context.Context, path, requirements string, screens []string) (any, error) {
	args := []string{path, "--format", "json"}
	if requirements != "" {
		args = append(args, "--requirements", requirements)
	}
	for _, screen := range screens {
		args = append(args, "--screens", screen)
	}
	var out, errOut bytes.Buffer
	code := assessContext(ctx, args, s.root, false, &out, &errOut)
	var report json.RawMessage
	if json.Unmarshal(out.Bytes(), &report) != nil {
		return nil, toolError{"assessment failed: " + bounded(strings.TrimSpace(strings.TrimPrefix(errOut.String(), "9l: ")))}
	}
	if code != 0 {
		// A suite report is still written when some files could not be assessed.
		return map[string]any{"version": MCPToolResultVersion, "report": report, "error": bounded(strings.TrimSpace(errOut.String()))}, nil
	}
	return map[string]any{"version": MCPToolResultVersion, "report": report}, nil
}

func (s *mcpServer) confirmFinding(ctx context.Context, options confirmOptions) (any, error) {
	s.mu.Lock()
	capable := s.approval.elicitation
	s.mu.Unlock()
	if s.approval.mechanism() == approvalElicit && !capable {
		return nil, toolError{"execution approval requires an MCP client with form elicitation"}
	}
	var passEnv *runner.PassedEnvironment
	options.passEnvReport = &passEnv
	options.allowedOrigins = s.allowedOrigins
	s.setConfirmApproval(&options)
	report, saved, err := confirmFinding(ctx, options, io.Discard)
	var setup confirm.SetupError
	if errors.As(err, &setup) {
		return nil, toolError{bounded(setup.Message)}
	}
	var refused toolError
	if errors.As(err, &refused) {
		return nil, refused
	}
	if err != nil {
		return nil, toolError{"confirmation failed: " + bounded(err.Error())}
	}
	result := map[string]any{"version": MCPToolResultVersion, "report": report, "approval": report.Approval}
	if passEnv != nil {
		result["passEnv"] = passEnv
	}
	if saved == "" {
		result["error"] = "the confirmation report could not be saved"
		return nil, failedResult{result}
	}
	result["reportPath"] = saved
	return result, nil
}

// firstFailureContext reads the first error-context attachment, sanitized
// and bounded. The file holds page content — including the ARIA snapshot
// with values typed into fields, which are dropped like in a provider
// prompt — so it is returned to the caller and never persisted by this path.
func firstFailureContext(failures []runner.TestFailure) string {
	for _, failure := range failures {
		for _, attachment := range failure.Attachments {
			if attachment.Name != "error-context" || attachment.Bytes > 1<<20 {
				continue
			}
			raw, err := playwright.ReadAttachment(attachment.Path, 1<<20)
			if err != nil {
				return ""
			}
			return boundedTo(playwright.SanitizeAttachmentText(string(raw)), mcpMaxFailureContext)
		}
	}
	return ""
}

// bounded keeps returned diagnostics small, free of terminal escapes and on
// valid UTF-8 boundaries.
func bounded(text string) string { return boundedTo(text, mcpMaxText) }

func boundedTo(text string, limit int) string {
	text = runner.StripTerminalEscapes(text)
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "…"
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }

func (s *mcpServer) result(id json.RawMessage, result any) {
	s.send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func (s *mcpServer) toolResult(id json.RawMessage, payload any, isError bool) {
	text, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		text, isError = []byte(`{"error":"result could not be encoded"}`), true
	}
	s.result(id, map[string]any{"content": []map[string]any{{"type": "text", "text": string(text)}}, "isError": isError})
}

// send writes one message per line; stdout carries nothing else.
func (s *mcpServer) send(message any) {
	data, err := json.Marshal(message)
	if err != nil {
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, _ = s.out.Write(append(data, '\n'))
	s.meter.Server(data)
}
