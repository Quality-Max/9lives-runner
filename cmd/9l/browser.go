package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/assessment"
	"github.com/Quality-Max/9lives-runner/internal/browsercheck"
	"github.com/Quality-Max/9lives-runner/internal/realpath"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
	"github.com/Quality-Max/9lives-runner/internal/repro"
)

var severities = []string{"critical", "high", "medium", "low", "info"}

type browserViewport struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type weightBudget struct {
	TotalBytes     *int `json:"total_bytes,omitempty"`
	RequestCount   *int `json:"request_count,omitempty"`
	RenderBlocking *int `json:"render_blocking,omitempty"`
	ImageBytes     *int `json:"image_bytes,omitempty"`
	ScriptBytes    *int `json:"script_bytes,omitempty"`
}

// pageArguments are shared by scan_url and inspect_page.
type pageArguments struct {
	URL                       string           `json:"url"`
	AllowPrivateNetwork       bool             `json:"allow_private_network"`
	StorageStatePath          string           `json:"storage_state_path"`
	AcknowledgePrivateContent *bool            `json:"acknowledge_private_content"`
	Viewport                  *browserViewport `json:"viewport"`
	Timeout                   *int             `json:"timeout"`
}

type scanArguments struct {
	pageArguments
	Checks       []string        `json:"checks"`
	Baseline     json.RawMessage `json:"baseline"`
	MaxLinks     *int            `json:"max_links"`
	Screenshot   bool            `json:"screenshot"`
	WeightBudget *weightBudget   `json:"weight_budget"`
	Format       string          `json:"format"`
	MinSeverity  string          `json:"min_severity"`
	// What the scanned page is called in other scans; see scan_comparison.go.
	Environment map[string]string `json:"environment"`
	Route       string            `json:"route"`
	AuthContext string            `json:"auth_context"`
	// AcceptedBaseline compares with what the project accepted for this page;
	// see scan_accepted.go. MeasuredOn labels what measures the metrics, and is
	// an option of the CLI only.
	AcceptedBaseline bool   `json:"accepted_baseline"`
	MeasuredOn       string `json:"-"`
}

type inspectArguments struct {
	pageArguments
	IncludeAccessibilityTree *bool  `json:"include_accessibility_tree"`
	IncludeForms             *bool  `json:"include_forms"`
	Format                   string `json:"format"`
}

// helperArgs validates the arguments both tools share and converts them to
// the helper's names. Files are resolved inside root and passed relative to
// it; the helper confines them to its working directory again.
func (a pageArguments) helperArgs(root string) (map[string]any, error) {
	parsed, err := url.Parse(a.URL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, toolError{"url must be an absolute http or https URL"}
	}
	if parsed.User != nil {
		return nil, toolError{"URLs containing credentials are not permitted"}
	}
	args := map[string]any{"url": a.URL}
	if a.AllowPrivateNetwork {
		args["allowPrivateNetwork"] = true
	}
	if a.AcknowledgePrivateContent != nil && !*a.AcknowledgePrivateContent {
		return nil, toolError{"acknowledge_private_content can only be true; omit it otherwise"}
	}
	if a.StorageStatePath != "" {
		if a.AcknowledgePrivateContent == nil {
			return nil, toolError{"storage_state_path requires acknowledge_private_content: true, because the result may contain private page content"}
		}
		relative, err := workspaceFile(root, a.StorageStatePath, "storage_state_path")
		if err != nil {
			return nil, err
		}
		args["storageStatePath"], args["acknowledgePrivateContent"] = relative, true
	}
	if a.Viewport != nil {
		if a.Viewport.Width < 320 || a.Viewport.Width > 3840 || a.Viewport.Height < 320 || a.Viewport.Height > 2400 {
			return nil, toolError{"viewport width must be 320 to 3840 and height 320 to 2400"}
		}
		args["viewport"] = map[string]int{"width": a.Viewport.Width, "height": a.Viewport.Height}
	}
	return args, nil
}

func (a pageArguments) timeout(fallback time.Duration) (time.Duration, error) {
	if a.Timeout == nil {
		return fallback, nil
	}
	if *a.Timeout < 1 {
		return 0, toolError{"timeout must be at least 1 second"}
	}
	return time.Duration(*a.Timeout) * time.Second, nil
}

// sessionLinksExcluded reports whether links are left out because the scan has
// a stored session. They would be requested as the signed-in user, so naming
// the check is the consent. The helper applies the same rule.
func (a scanArguments) sessionLinksExcluded() bool {
	return a.StorageStatePath != "" && !slices.Contains(a.Checks, "links")
}

// request converts the arguments for the helper and describes what the scan
// looks at. An incomparable baseline is not passed on: its findings would say
// nothing about this page.
func (a scanArguments) request(root string) (browsercheck.Request, *scanComparison, error) {
	args, err := a.helperArgs(root)
	if err != nil {
		return browsercheck.Request{}, nil, err
	}
	viewport := browserViewport{Width: 1366, Height: 900}
	if a.Viewport != nil {
		viewport = *a.Viewport
	}
	args["viewport"] = map[string]int{"width": viewport.Width, "height": viewport.Height}
	if a.Checks != nil {
		if len(a.Checks) == 0 {
			return browsercheck.Request{}, nil, toolError{"checks must name at least one check; omit it to run all"}
		}
		for _, check := range a.Checks {
			if !slices.Contains(browsercheck.Checks, check) {
				return browsercheck.Request{}, nil, toolError{fmt.Sprintf("unknown check %q; supported: %s", check, strings.Join(browsercheck.Checks, ", "))}
			}
		}
		args["checks"] = a.Checks
	}
	if a.MaxLinks != nil {
		if *a.MaxLinks < 0 || *a.MaxLinks > 250 {
			return browsercheck.Request{}, nil, toolError{"max_links must be 0 to 250"}
		}
		args["maxLinks"] = *a.MaxLinks
	}
	if a.Screenshot {
		args["screenshot"] = true
	}
	budget := map[string]int{}
	if a.WeightBudget != nil {
		for _, field := range []struct {
			name  string
			value *int
			min   int
		}{{"totalBytes", a.WeightBudget.TotalBytes, 1}, {"requestCount", a.WeightBudget.RequestCount, 1}, {"renderBlocking", a.WeightBudget.RenderBlocking, 0}, {"imageBytes", a.WeightBudget.ImageBytes, 1}, {"scriptBytes", a.WeightBudget.ScriptBytes, 1}} {
			if field.value == nil {
				continue
			}
			if *field.value < field.min {
				return browsercheck.Request{}, nil, toolError{"weight_budget values must be positive (render_blocking may be 0)"}
			}
			budget[field.name] = *field.value
		}
		args["weightBudget"] = budget
	}
	mappings, err := environmentMappings(a.Environment)
	if err != nil {
		return browsercheck.Request{}, nil, err
	}
	if len(mappings) > 0 {
		args["environment"] = mappings
	}
	checks := uniqueStrings(a.Checks)
	if len(checks) == 0 {
		checks = browsercheck.Checks
	}
	if a.sessionLinksExcluded() {
		checks = slices.DeleteFunc(slices.Clone(checks), func(check string) bool { return check == "links" })
	}
	comparison, err := a.comparison(mappings, checks, viewport, budget)
	if err != nil {
		return browsercheck.Request{}, nil, err
	}
	if a.MaxLinks != nil && *a.MaxLinks == 0 {
		checks = slices.DeleteFunc(slices.Clone(checks), func(check string) bool { return check == "links" })
	}
	baseline := bytes.TrimSpace(a.Baseline)
	provided := len(baseline) > 0 && !bytes.Equal(baseline, []byte("null"))
	switch {
	case a.AcceptedBaseline && provided:
		return browsercheck.Request{}, nil, toolError{"choose the accepted baseline or a baseline file, not both"}
	case a.AcceptedBaseline:
		if args["baseline"], err = comparison.againstAccepted(root, checks); err != nil {
			return browsercheck.Request{}, nil, err
		}
		if args["baseline"] == nil {
			delete(args, "baseline")
		}
	case provided:
		switch baseline[0] {
		case '"':
			var path string
			if json.Unmarshal(baseline, &path) != nil || path == "" {
				return browsercheck.Request{}, nil, toolError{"baseline must be a previous scan result or a path to one"}
			}
			relative, err := workspaceFile(root, path, "baseline")
			if err != nil {
				return browsercheck.Request{}, nil, err
			}
			if baseline, err = readBaselineFile(root, relative); err != nil {
				return browsercheck.Request{}, nil, err
			}
		case '{':
		default:
			return browsercheck.Request{}, nil, toolError{"baseline must be a previous scan result or a path to one"}
		}
		if err := checkBaseline(baseline); err != nil {
			return browsercheck.Request{}, nil, err
		}
		var accepted baselineScan
		if json.Unmarshal(baseline, &accepted) != nil {
			return browsercheck.Request{}, nil, toolError{"baseline must be a previous scan result or a path to one"}
		}
		comparison.against(accepted, checks)
		// The helper gets the findings that were just checked, not the file again.
		if comparison.Baseline.MatchedBy != scanresult.NotMatched {
			// The helper compares what it measured with what the baseline measured.
			args["baseline"] = map[string]any{"findings": accepted.Findings, "unrecorded": comparison.Baseline.MatchedBy == scanresult.ByWording,
				"coverage": map[string]any{"page": map[string]any{"document": comparison.measured}}}
		}
	}
	switch a.Format {
	case "", "json", "markdown", "issue":
	default:
		return browsercheck.Request{}, nil, toolError{"format must be json, markdown or issue"}
	}
	if a.MinSeverity != "" && !slices.Contains(severities, a.MinSeverity) {
		return browsercheck.Request{}, nil, toolError{"min_severity must be one of " + strings.Join(severities, ", ")}
	}
	return browsercheck.Request{Tool: "scan_url", Args: args, Format: a.Format, MinSeverity: a.MinSeverity, Screenshot: a.Screenshot}, comparison, nil
}

func (a inspectArguments) request(root string) (browsercheck.Request, error) {
	args, err := a.helperArgs(root)
	if err != nil {
		return browsercheck.Request{}, err
	}
	if a.IncludeAccessibilityTree != nil {
		args["includeAccessibilityTree"] = *a.IncludeAccessibilityTree
	}
	if a.IncludeForms != nil {
		args["includeForms"] = *a.IncludeForms
	}
	if a.Format != "" && a.Format != "json" && a.Format != "markdown" {
		return browsercheck.Request{}, toolError{"format must be json or markdown"}
	}
	return browsercheck.Request{Tool: "inspect_page", Args: args, Format: a.Format}, nil
}

// workspaceFile resolves a file the helper will read, which must be a
// regular file inside root after symbolic links and Windows junctions, and
// returns it relative to root.
func workspaceFile(root, raw, label string) (string, error) {
	absolute, err := realpath.Join(root, raw)
	if err != nil {
		return "", toolError{label + " is outside the working directory"}
	}
	resolved, err := realpath.Resolve(absolute)
	if err != nil {
		return "", toolError{label + " must name an existing file in the working directory"}
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return "", toolError{label + " must name a regular file"}
	}
	relative, err := filepath.Rel(root, resolved)
	if err != nil || !realpath.Within(root, resolved) {
		return "", toolError{label + " is outside the working directory"}
	}
	return filepath.ToSlash(relative), nil
}

// workingRoot is the directory browser checks and reproductions are
// confined to: where 9l was started, after symbolic links and junctions.
func workingRoot() (string, error) {
	cwd, err := os.Getwd()
	if err == nil {
		cwd, err = realpath.Resolve(cwd)
	}
	return cwd, err
}

// browserFailure describes why a check produced no result.
func browserFailure(err error) string {
	var check browsercheck.CheckError
	switch {
	case errors.As(err, &check):
		return bounded(check.Message)
	case errors.Is(err, browsercheck.ErrNodeUnavailable), errors.Is(err, browsercheck.ErrTimeout), errors.Is(err, browsercheck.ErrOutputLimit):
		return err.Error()
	}
	return "browser check failed"
}

// pageFlags are the scan and inspect options that choose and load the page.
type pageFlags struct {
	allowPrivate, acknowledge *bool
	storageState, viewport    *string
	timeout                   *time.Duration
}

func addPageFlags(fs *flag.FlagSet, valued map[string]bool) pageFlags {
	for _, name := range []string{"--storage-state", "--viewport", "--timeout"} {
		valued[name] = true
	}
	return pageFlags{
		allowPrivate: fs.Bool("allow-private-network", false, "permit a loopback target such as a locally started app"),
		storageState: fs.String("storage-state", "", "Playwright storage-state file inside the working directory, for an authenticated page"),
		acknowledge:  fs.Bool("acknowledge-private-content", false, "required with --storage-state: the report may contain private page content"),
		viewport:     fs.String("viewport", "", "browser viewport as WIDTHxHEIGHT, such as 390x844 (default 1366x900)"),
		timeout:      fs.Duration("timeout", nativeRunTimeout(), "maximum time for the check"),
	}
}

func (f pageFlags) arguments(url string) (pageArguments, error) {
	page := pageArguments{URL: url, AllowPrivateNetwork: *f.allowPrivate, StorageStatePath: *f.storageState}
	switch {
	case *f.storageState != "" && !*f.acknowledge:
		return page, errors.New("--storage-state requires --acknowledge-private-content, because the report may contain private page content")
	case *f.storageState == "" && *f.acknowledge:
		return page, errors.New("--acknowledge-private-content applies only with --storage-state")
	case *f.acknowledge:
		page.AcknowledgePrivateContent = f.acknowledge
	}
	if *f.viewport != "" {
		var width, height int
		if n, err := fmt.Sscanf(*f.viewport, "%dx%d", &width, &height); n != 2 || err != nil || fmt.Sprintf("%dx%d", width, height) != *f.viewport {
			return page, errors.New("--viewport must be WIDTHxHEIGHT, such as 390x844")
		}
		page.Viewport = &browserViewport{Width: width, Height: height}
	}
	return page, nil
}

// parseWeightBudget reads --weight-budget total_bytes=500000,request_count=40.
func parseWeightBudget(raw string) (*weightBudget, error) {
	budget := &weightBudget{}
	fields := map[string]**int{"total_bytes": &budget.TotalBytes, "request_count": &budget.RequestCount, "render_blocking": &budget.RenderBlocking, "image_bytes": &budget.ImageBytes, "script_bytes": &budget.ScriptBytes}
	for _, item := range strings.Split(raw, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(item), "=")
		target := fields[key]
		number, err := strconv.Atoi(value)
		if !ok || target == nil || err != nil {
			return nil, errors.New("--weight-budget takes NAME=VALUE pairs for total_bytes, request_count, render_blocking, image_bytes and script_bytes")
		}
		*target = &number
	}
	return budget, nil
}

func scanCommand(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(errOut)
	checks := fs.String("checks", "", "comma-separated checks to run (default all, but with --storage-state links only when named, because it requests them as that user): "+strings.Join(browsercheck.Checks, ", "))
	maxLinks := fs.Int("max-links", 50, "maximum links to check (0 to 250)")
	screenshot := fs.Bool("screenshot", false, "capture a screenshot to a temporary file")
	format := fs.String("format", "markdown", "markdown, json or issue")
	minSeverity := fs.String("min-severity", "", "with --format issue, export only findings at or above this severity")
	outPath := fs.String("out", "", "write the report to this file instead of stdout")
	baseline := fs.String("baseline", "", "previous --format json result to report new and fixed findings against")
	accepted := fs.Bool("accepted-baseline", false, "with --map, compare against what `9l baseline` accepted for this page")
	measuredOn := fs.String("measured-on", "", "a label for the machine and browser that measure, such as ci-large; metrics are compared only between equal labels")
	failOnNew := fs.Bool("fail-on-new", false, "exit 1 when the scan finds anything absent from --baseline or --accepted-baseline")
	failOn := fs.String("fail-on", "", "exit 1 when any finding is at or above this severity: "+strings.Join(severities, ", "))
	budget := fs.String("weight-budget", "", "page-weight budget as NAME=VALUE pairs: total_bytes, request_count, render_blocking, image_bytes, script_bytes")
	environment := map[string]string{}
	fs.Func("map", "NAME=URL: treat this base address as application NAME, also at another address in a baseline (repeatable)", func(value string) error {
		name, address, ok := strings.Cut(value, "=")
		if _, repeated := environment[name]; !ok || repeated {
			return errors.New("takes NAME=URL, each name once")
		}
		environment[name] = address
		return nil
	})
	route := fs.String("route", "", "with --map, the page's logical route when its path does not identify it, such as /orders")
	authContext := fs.String("auth-context", "", "with --storage-state, a label for who is signed in, such as admin; never a credential")
	jsonPath := fs.String("json", "", "also write the versioned JSON result to this file")
	junitPath := fs.String("junit", "", "also write a JUnit XML report to this file")
	sarifPath := fs.String("sarif", "", "also write a SARIF 2.1.0 log to this file")
	valued := map[string]bool{"--measured-on": true, "--map": true, "--route": true, "--auth-context": true, "--checks": true, "--max-links": true, "--format": true, "--min-severity": true, "--out": true, "--baseline": true, "--fail-on": true, "--weight-budget": true, "--json": true, "--junit": true, "--sarif": true}
	page := addPageFlags(fs, valued)
	timeout := page.timeout
	if fs.Parse(flagsFirst(args, valued)) != nil {
		return exitUsage
	}
	if fs.NArg() != 1 || *timeout <= 0 {
		fmt.Fprintln(errOut, "9l: scan takes one URL and a positive --timeout")
		return exitUsage
	}
	if *failOnNew && *baseline == "" && !*accepted {
		fmt.Fprintln(errOut, "9l: --fail-on-new needs --baseline or --accepted-baseline to compare against")
		return exitUsage
	}
	policy := scanPolicy{FailOn: scanresult.Severity(*failOn), FailOnNew: *failOnNew}
	// An explicitly empty value, such as an unset CI variable, must not turn the gate off.
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["fail-on"] && !slices.Contains(severities, *failOn) {
		fmt.Fprintln(errOut, "9l: --fail-on must be one of "+strings.Join(severities, ", "))
		return exitUsage
	}
	files, err := newScanFiles(map[string]string{"json": *jsonPath, "junit": *junitPath, "sarif": *sarifPath}, set,
		scanPaths{out: *outPath, baseline: *baseline, storageState: *page.storageState, outJSON: *format == "json"})
	if err != nil {
		fmt.Fprintln(errOut, "9l:", err)
		return exitUsage
	}
	root, err := workingRoot()
	if err != nil {
		fmt.Fprintln(errOut, "9l: scan cannot resolve its working directory")
		return exitUsage
	}
	pageArgs, err := page.arguments(fs.Arg(0))
	if err != nil {
		fmt.Fprintln(errOut, "9l:", err)
		return exitUsage
	}
	scan := scanArguments{pageArguments: pageArgs, MaxLinks: maxLinks, Screenshot: *screenshot, Format: *format, MinSeverity: *minSeverity, Environment: environment, Route: *route, AuthContext: *authContext, AcceptedBaseline: *accepted, MeasuredOn: *measuredOn}
	if *budget != "" {
		if scan.WeightBudget, err = parseWeightBudget(*budget); err != nil {
			fmt.Fprintln(errOut, "9l:", err)
			return exitUsage
		}
	}
	if *checks != "" {
		scan.Checks = []string{}
		for _, check := range strings.Split(*checks, ",") {
			if check = strings.TrimSpace(check); check != "" {
				scan.Checks = append(scan.Checks, check)
			}
		}
	}
	if *baseline != "" {
		scan.Baseline, _ = json.Marshal(*baseline)
	}
	request, comparison, err := scan.request(root)
	if err != nil {
		fmt.Fprintln(errOut, "9l:", err)
		return exitUsage
	}
	if comparison.unlabelled() {
		fmt.Fprintln(errOut, "9l:", unlabelledSession+"; use --auth-context with a non-sensitive role name")
	}
	required := scan.Checks
	if len(required) == 0 {
		required = browsercheck.Checks
	}
	if err := files.prepare(); err != nil {
		fmt.Fprintln(errOut, "9l:", err)
		return exitUsage
	}
	response, err := browserCheck(request, root, *timeout, errOut)
	var decision scanDecision
	if err != nil {
		decision = scanWithoutResult(policy, required, err)
	} else {
		response.Result = comparison.withComparison(response.Result)
		decision = decideScan(policy, required, *maxLinks == 0 || scan.sessionLinksExcluded(), response.Result)
	}
	scope := scan.scope()
	var document scanresult.Document
	if decision.usable {
		if document, response, err = decision.document(scope, response); err == nil {
			response.Text = decision.annotate(response.Text, *format, document)
		} else {
			decision = incompleteScan(policy, required, errScanEvidence.Error())
		}
	}
	if !decision.usable {
		document, response.Result = decision.emptyDocument(scope, fs.Arg(0))
		response.Text = decision.emptyReport(fs.Arg(0), *format)
	}
	code := files.write(decision, document, response.Result, *baseline, errOut)
	if !decision.complete && *outPath != "" && *baseline != "" && samePath(*outPath, *baseline) {
		fmt.Fprintln(errOut, "9l: --out names the baseline, which an incomplete scan does not replace")
	} else if writeReport(response, *format == "json", *outPath, out, errOut) != nil {
		return exitIncomplete
	}
	if decision.Verdict != scanPass || *outPath != "" {
		fmt.Fprintln(errOut, "9l: scan", decision.summary())
	}
	return code
}

func inspectCommand(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	fs.SetOutput(errOut)
	format := fs.String("format", "markdown", "markdown or json")
	outPath := fs.String("out", "", "write the report to this file instead of stdout")
	tree := fs.Bool("accessibility-tree", false, "include Chromium's accessibility tree")
	android := fs.Bool("android", false, "inspect the screen of an attached Android device instead of a URL")
	ios := fs.Bool("ios", false, "inspect the foreground app of a booted iOS Simulator instead of a URL")
	serial := fs.String("serial", "", "with --android, the adb serial of the device (required when several are attached)")
	appPackage := fs.String("package", "", "with --android, report only controls of this package")
	udid := fs.String("udid", "", "with --ios, the simulator's UDID (required when several are booted)")
	wdaProducts := fs.String("wda-products", "", "with --ios, the WebDriverAgent Build/Products directory from scripts/build-ios-wda.cjs (default $NINELIVES_IOS_WDA_PRODUCTS)")
	valued := map[string]bool{"--format": true, "--out": true, "--serial": true, "--package": true, "--udid": true, "--wda-products": true}
	page := addPageFlags(fs, valued)
	timeout := page.timeout
	if fs.Parse(flagsFirst(args, valued)) != nil {
		return exitUsage
	}
	screen := screenArguments{Serial: *serial, Package: *appPackage, UDID: *udid, WDAProducts: *wdaProducts, Format: *format}
	switch {
	case *android && *ios:
		fmt.Fprintln(errOut, "9l: choose one of --android and --ios")
		return exitUsage
	case *android:
		screen.Platform = "android"
	case *ios:
		screen.Platform = "ios"
	}
	if (*serial != "" || *appPackage != "") && !*android {
		fmt.Fprintln(errOut, "9l: --serial and --package apply only with --android")
		return exitUsage
	}
	if (*udid != "" || *wdaProducts != "") && !*ios {
		fmt.Fprintln(errOut, "9l: --udid and --wda-products apply only with --ios")
		return exitUsage
	}
	if screen.Platform != "" {
		return inspectScreenCommand(fs, screen, *outPath, *timeout, out, errOut)
	}
	if fs.NArg() != 1 || *timeout <= 0 {
		fmt.Fprintln(errOut, "9l: inspect takes one URL and a positive --timeout")
		return exitUsage
	}
	root, err := workingRoot()
	if err != nil {
		fmt.Fprintln(errOut, "9l: inspect cannot resolve its working directory")
		return exitUsage
	}
	pageArgs, err := page.arguments(fs.Arg(0))
	if err != nil {
		fmt.Fprintln(errOut, "9l:", err)
		return exitUsage
	}
	if *outPath != "" && pageArgs.StorageStatePath != "" && samePath(*outPath, pageArgs.StorageStatePath) {
		fmt.Fprintln(errOut, "9l: --out names the storage state")
		return exitUsage
	}
	inspect := inspectArguments{pageArguments: pageArgs, Format: *format}
	if *tree {
		inspect.IncludeAccessibilityTree = tree
	}
	request, err := inspect.request(root)
	if err != nil {
		fmt.Fprintln(errOut, "9l:", err)
		return exitUsage
	}
	response, err := browserCheck(request, root, *timeout, errOut)
	if err != nil {
		return exitIncomplete
	}
	if response, err = inspect.document(response); err != nil {
		fmt.Fprintln(errOut, "9l:", browserFailure(err))
		return exitIncomplete
	}
	if writeReport(response, *format == "json", *outPath, out, errOut) != nil {
		return exitIncomplete
	}
	return exitPassed
}

// screenEnv names the variables a device inspection needs, on top of the
// helper's own allowlist: where adb and its server are, and where Xcode, the
// pinned iOS tools and a prebuilt WebDriverAgent are.
var screenEnv = map[string][]string{
	"android": {"ANDROID_HOME", "ANDROID_SDK_ROOT", "HOMEBREW_PREFIX", "ANDROID_ADB_SERVER_PORT"},
	"ios":     {"DEVELOPER_DIR", "NINELIVES_IOS_TOOLS", "NINELIVES_IOS_WDA_PRODUCTS"},
}

// inspectScreenCommand ranks the controls on an attached Android device's
// active window or a booted simulator's foreground app.
func inspectScreenCommand(fs *flag.FlagSet, screen screenArguments, outPath string, timeout time.Duration, out, errOut io.Writer) int {
	if fs.NArg() != 0 || timeout <= 0 {
		fmt.Fprintf(errOut, "9l: inspect --%s takes no URL and a positive --timeout\n", screen.Platform)
		return exitUsage
	}
	var pageOnly []string
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "accessibility-tree", "allow-private-network", "storage-state", "acknowledge-private-content", "viewport":
			pageOnly = append(pageOnly, "--"+f.Name)
		}
	})
	if len(pageOnly) > 0 {
		fmt.Fprintf(errOut, "9l: %s: only for a URL, not with --%s\n", strings.Join(pageOnly, ", "), screen.Platform)
		return exitUsage
	}
	if screen.Format != "markdown" && screen.Format != "json" {
		fmt.Fprintln(errOut, "9l: --format must be markdown or json")
		return exitUsage
	}
	if screen.WDAProducts != "" {
		absolute, err := filepath.Abs(screen.WDAProducts)
		if err != nil {
			fmt.Fprintln(errOut, "9l: --wda-products cannot be resolved")
			return exitUsage
		}
		screen.WDAProducts = absolute
	}
	root, err := workingRoot()
	if err != nil {
		fmt.Fprintln(errOut, "9l: inspect cannot resolve its working directory")
		return exitUsage
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	response, err := runScreenCheck(ctx, screen, root, timeout)
	if err != nil {
		fmt.Fprintln(errOut, "9l:", browserFailure(err))
		return exitIncomplete
	}
	if writeReport(response, screen.Format == "json", outPath, out, errOut) != nil {
		return exitIncomplete
	}
	return exitPassed
}

// screenArguments are the inspect_screen tool's arguments and the
// `9l inspect --android|--ios` flags. WDAProducts is a CLI flag only; the
// tool takes it from NINELIVES_IOS_WDA_PRODUCTS.
type screenArguments struct {
	Platform    string `json:"platform"`
	Serial      string `json:"serial"`
	Package     string `json:"package"`
	UDID        string `json:"udid"`
	WDAProducts string `json:"-"`
	Format      string `json:"format"`
	Timeout     *int   `json:"timeout"`
}

// runScreenCheck reads one device screen through the helper. The helper
// bounds its own device calls by the same timeout; Go's bound adds a margin
// for node's start and stops the whole process tree.
func runScreenCheck(ctx context.Context, a screenArguments, root string, timeout time.Duration) (browsercheck.Response, error) {
	if a.Format == "" {
		a.Format = "json"
	}
	if a.Format != "json" && a.Format != "markdown" {
		return browsercheck.Response{}, toolError{"format must be json or markdown"}
	}
	args := map[string]any{"timeoutMs": timeout.Milliseconds()}
	set := func(name, value string) {
		if value != "" {
			args[name] = value
		}
	}
	switch a.Platform {
	case "android":
		if a.UDID != "" {
			return browsercheck.Response{}, toolError{"udid applies only to platform ios"}
		}
		set("serial", a.Serial)
		set("package", a.Package)
	case "ios":
		if a.Serial != "" || a.Package != "" {
			return browsercheck.Response{}, toolError{"serial and package apply only to platform android"}
		}
		set("udid", a.UDID)
		set("wdaProducts", a.WDAProducts)
	default:
		return browsercheck.Response{}, toolError{"platform must be android or ios"}
	}
	request := browsercheck.Request{Tool: "inspect_" + a.Platform, Args: args, Format: a.Format}
	response, err := browsercheck.Run(ctx, request, browsercheck.Options{Root: root, Timeout: timeout + 5*time.Second, Env: screenEnv[a.Platform]})
	if err != nil {
		return response, err
	}
	return a.document(response)
}

// browserCheck runs one helper check and prints why it gave no result.
func browserCheck(request browsercheck.Request, root string, timeout time.Duration, errOut io.Writer) (browsercheck.Response, error) {
	sweepOnStart()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	response, err := browsercheck.Run(ctx, request, browsercheck.Options{Root: root, Timeout: timeout})
	if err != nil {
		fmt.Fprintln(errOut, "9l:", browserFailure(err))
	}
	return response, err
}

func indentedJSON(raw json.RawMessage) ([]byte, error) {
	var indented bytes.Buffer
	if err := json.Indent(&indented, raw, "", "  "); err != nil {
		return nil, err
	}
	indented.WriteByte('\n')
	return indented.Bytes(), nil
}

func writeReport(response browsercheck.Response, asJSON bool, outPath string, out, errOut io.Writer) error {
	text := response.Text
	if asJSON {
		indented, err := indentedJSON(response.Result)
		if err != nil {
			fmt.Fprintln(errOut, "9l: the browser check returned an unreadable result")
			return err
		}
		text = string(indented)
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if outPath == "" {
		_, err := io.WriteString(out, text)
		return err
	}
	// A new file is private: the report can quote a page behind a login. An
	// existing file keeps its mode.
	if err := os.WriteFile(outPath, []byte(text), 0o600); err != nil {
		fmt.Fprintln(errOut, "9l: report could not be written:", outPath)
		return err
	}
	fmt.Fprintln(errOut, "Report written to", outPath)
	return nil
}

// reproDirectory is where a reproduction without an output_path belongs: the
// project's Playwright testDir, so run_test finds it. The helper reads the
// config as text and never executes it. When that does not tell the
// directory, it is empty and the note says why.
func reproDirectory(ctx context.Context, root string, timeout time.Duration) (string, string) {
	response, err := browsercheck.Run(ctx, browsercheck.Request{Tool: "test_dir", Args: map[string]any{}}, browsercheck.Options{Root: root, Timeout: timeout})
	var found struct {
		Directory string `json:"directory"`
		Inherited bool   `json:"inherited"`
		Filtered  bool   `json:"filtered"`
		Reason    string `json:"reason"`
	}
	if err != nil || json.Unmarshal(response.Result, &found) != nil || found.Directory == "" {
		reason := found.Reason
		if reason == "" {
			reason = "the Playwright config could not be read"
		}
		return "", "Written below " + repro.DefaultDir + " because " + bounded(reason) + ". Move it inside the Playwright testDir, or pass output_path there, before run_test."
	}
	note := "Written into the testDir read from the Playwright config as text; the config was not executed."
	if found.Inherited {
		note = "Written into tests; the project uses Playwright's default testDir, which includes it unless .gitignore excludes it."
	}
	if found.Filtered {
		note += " The config also sets testMatch or testIgnore, which may still exclude it from run_test."
	}
	return found.Directory, note
}

// reproAssessment is what assess_test finds in a generated spec, so a weak
// one shows without another call. An assessment that cannot run is said so
// and does not undo the generation.
func (s *mcpServer) reproAssessment(ctx context.Context, path string) map[string]any {
	result, err := s.assessTest(ctx, path, "", nil)
	if err != nil {
		return map[string]any{"error": bounded(err.Error())}
	}
	fields, _ := result.(map[string]any)
	raw, _ := fields["report"].(json.RawMessage)
	var report assessment.Report
	if fields["error"] != nil || json.Unmarshal(raw, &report) != nil || len(report.Tests) != 1 {
		return map[string]any{"error": "the generated spec could not be assessed; run assess_test on it"}
	}
	// Syntax the analyzer does not follow is counted apart from what it found.
	findings, limits := []assessment.Finding{}, 0
	for _, finding := range report.Tests[0].Findings {
		if finding.Classification == "unsupported" {
			limits++
		} else {
			findings = append(findings, finding)
		}
	}
	return map[string]any{"policy": report.Policy, "completeness": report.Completeness, "assertions": report.Tests[0].Assertions.Count, "findings": findings, "analysisLimits": limits}
}

// browserTool runs scan_url, inspect_page, inspect_screen or generate_playwright_repro.
// Files they read or write stay inside the working directory, even with
// NINELIVES_MCP_UNRESTRICTED=1, because the helper confines them there too.
func (s *mcpServer) browserTool(ctx context.Context, name string, raw json.RawMessage) (any, error) {
	root, err := workingRoot()
	if err != nil {
		return nil, toolError{"the server cannot resolve its working directory"}
	}
	if name == "generate_playwright_repro" {
		var args struct {
			URL       string         `json:"url"`
			Goal      string         `json:"goal"`
			Finding   map[string]any `json:"finding"`
			TestName  string         `json:"test_name"`
			Output    string         `json:"output_path"`
			Overwrite bool           `json:"overwrite"`
			SDK       bool           `json:"sdk"`
		}
		if err := decodeArguments(name, raw, &args); err != nil {
			return nil, err
		}
		options := repro.Options{URL: args.URL, Goal: args.Goal, Finding: args.Finding, Name: args.TestName, Output: args.Output, Overwrite: args.Overwrite, SDK: args.SDK}
		note := ""
		if args.Output == "" {
			options.Dir, note = reproDirectory(ctx, root, s.runTimeout)
		}
		result, err := repro.Generate(root, options)
		var refused repro.Error
		if errors.As(err, &refused) {
			return nil, toolError{refused.Message}
		}
		if err != nil {
			return nil, toolError{"reproduction could not be written"}
		}
		if note != "" {
			result.Assumptions = append(result.Assumptions, note)
		}
		return map[string]any{"version": MCPToolResultVersion, "filePath": result.FilePath, "code": result.Code, "assumptions": result.Assumptions,
			"assessment": s.reproAssessment(ctx, filepath.Join(root, filepath.FromSlash(result.FilePath)))}, nil
	}
	if name == "inspect_screen" {
		var args screenArguments
		if err := decodeArguments(name, raw, &args); err != nil {
			return nil, err
		}
		timeout, err := pageArguments{Timeout: args.Timeout}.timeout(s.runTimeout)
		if err != nil {
			return nil, err
		}
		response, err := runScreenCheck(ctx, args, root, timeout)
		var refused toolError
		switch {
		case errors.As(err, &refused):
			return nil, refused
		case err != nil && ctx.Err() != nil:
			return nil, ctx.Err()
		case err != nil:
			return nil, toolError{browserFailure(err)}
		case args.Format == "markdown":
			return textResult(response.Text), nil
		}
		return response.Result, nil
	}
	var request browsercheck.Request
	var timeout time.Duration
	var comparison *scanComparison
	var inspect inspectArguments
	if name == "scan_url" {
		var args scanArguments
		if err := decodeArguments(name, raw, &args); err != nil {
			return nil, err
		}
		if timeout, err = args.timeout(s.runTimeout); err != nil {
			return nil, err
		}
		request, comparison, err = args.request(root)
	} else {
		if err := decodeArguments(name, raw, &inspect); err != nil {
			return nil, err
		}
		if timeout, err = inspect.timeout(s.runTimeout); err != nil {
			return nil, err
		}
		request, err = inspect.request(root)
	}
	if err != nil {
		return nil, err
	}
	response, err := browsercheck.Run(ctx, request, browsercheck.Options{Root: root, Timeout: timeout})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, toolError{browserFailure(err)}
	}
	if comparison != nil {
		response.Result = comparison.withComparison(response.Result)
		response.Text = comparison.withLine(response.Text, request.Format)
		response, err = scanObservation(response)
	} else {
		response, err = inspect.document(response)
	}
	if err != nil {
		return nil, toolError{browserFailure(err)}
	}
	if request.Format == "markdown" || request.Format == "issue" {
		return textResult(response.Text), nil
	}
	return response.Result, nil
}
