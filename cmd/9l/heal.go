package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/adapters/playwright"
	"github.com/Quality-Max/9lives-runner/internal/healing"
	"github.com/Quality-Max/9lives-runner/internal/healing/tier2"
	"github.com/Quality-Max/9lives-runner/internal/jev"
	"github.com/Quality-Max/9lives-runner/internal/jevassist"
	"github.com/Quality-Max/9lives-runner/internal/jevcost"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// healOptions are the inputs of one native healing session, shared by
// `9l heal` and the MCP heal_test tool.
// newRepairDecider builds the attempt-bound Jev client for a grounded
// proposal. Tests replace it; production always uses the fixed J1 endpoint.
var newRepairDecider = func(config jev.Config) jevassist.NewDecider {
	return func(ctx context.Context, identity runner.AttemptIdentity, revision, source string) (jevassist.Decider, func(), error) {
		limits := jev.DefaultLimits()
		limits.MaxRequests, limits.MaxQuestions, limits.Timeout, limits.MaxEvidenceAge = 1, 3, 45*time.Second, time.Minute
		client, err := jev.New(ctx, config, identity, revision, source, limits)
		if err != nil {
			return nil, func() {}, err
		}
		return client, client.Close, nil
	}
}

type healOptions struct {
	Spec string
	// Provider proposes Tier 2 candidates; nil heals with offline Tier 1 only.
	Provider         tier2.Provider
	Model            string
	MaxProposals     int
	RunTimeout       time.Duration
	ReceiptDir       string
	PassEnv          []string
	PassEnvValues    map[string]string
	Apply            bool
	Interactive      func(context.Context) bool
	Preview          func(original, candidate string)
	PreviewTarget    func(*healing.TargetReview)
	ReviewTrace      bool
	CheckCompetition bool
	// Grounded is the optional Jev proposer; nil keeps healing unchanged.
	Grounded      tier2.GroundedProposer
	passEnvReport **runner.PassedEnvironment
	approve       func(context.Context, runner.Job, string, string, *runner.ExecuteOptions) error
}

var receiptLabel = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// healSpec runs the original spec, then verifies each candidate in its own
// owned copy before saving or applying it.
func healSpec(ctx context.Context, o healOptions) (tier2.Session, error) {
	runCount := 0
	runSpec := func(ctx context.Context, spec, label string, action healing.ActionLocation, expectedSHA string) (result tier2.RunResult) {
		candidate := label != "original"
		if candidate {
			defer func() {
				if result.Review == nil {
					result.Review = targetReview(nil, result.Attempt, action, false)
				}
			}()
		}
		runCount++
		// tier2.Heal labels runs "original", "tier1" and "tier2-<n>"; anything
		// else must not become a path component of the receipt directory.
		if !receiptLabel.MatchString(label) {
			label = "run"
		}
		plan, err := runner.BuildPlan([]string{spec}, runner.PlanOptions{MaxJobs: 1, MaxParallel: 1, MaxAttempts: 1, MaxOutputBytes: 4 << 20, Adapters: []runner.Adapter{playwright.New()}})
		if err != nil || len(plan.Jobs) != 1 {
			return tier2.RunResult{Failure: "spec is not an installed Playwright project"}
		}
		scratch := prepareTargetReview(ctx, &plan.Jobs[0], action, o.ReviewTrace, o.PassEnv)
		if scratch != nil {
			defer scratch.Close()
		}
		dir := filepath.Join(o.ReceiptDir, fmt.Sprintf("%02d-%s", runCount, label))
		execution := runner.ExecuteOptions{Workers: 1, Timeout: o.RunTimeout, MaxAttempts: 1, MaxOutputBytes: 4 << 20, PassEnv: o.PassEnv, PassEnvValues: o.PassEnvValues, ReceiptDir: dir, Adapters: []runner.Adapter{playwright.New()}}
		if o.approve != nil {
			if err := o.approve(ctx, plan.Jobs[0], label, expectedSHA, &execution); err != nil {
				return tier2.RunResult{Failure: err.Error()}
			}
		}
		summary, execErr := runner.Execute(ctx, plan, execution)
		if o.passEnvReport != nil && label == "original" {
			*o.passEnvReport = summary.PassEnv
		}
		if len(summary.Receipts) != 1 {
			return tier2.RunResult{Failure: "verification did not complete"}
		}
		receipt := summary.Receipts[0]
		// The engine returns the terminal receipt and a context error when an
		// in-flight run is interrupted. Keep the receipt without treating the
		// interrupted run as a pass or trusting other execution errors.
		if execErr != nil && receipt.Status != runner.StatusCanceled && receipt.Status != runner.StatusTimedOut && !receipt.ApprovalRefused {
			return tier2.RunResult{Failure: "verification did not complete"}
		}
		failure := string(receipt.Status)
		if receipt.Approval != nil && !receipt.Executed && receipt.Error != "" {
			failure = receipt.Error
		}
		if receipt.Evidence.StdoutPath != "" && receipt.Status != runner.StatusPassed {
			if raw, readErr := os.ReadFile(receipt.Evidence.StdoutPath); readErr == nil {
				if diagnostic := playwright.FailureContext(raw); diagnostic != "" {
					failure = diagnostic
				}
			}
		}
		// Read the ARIA snapshot now: the next verification run clears
		// Playwright's output directory. For the same reason the original
		// run's evidence for a grounded proposer is captured here too.
		result = tier2.RunResult{Passed: receipt.Status == runner.StatusPassed && receipt.Validated && receipt.ExecutedTests > 0, ExecutedTests: receipt.ExecutedTests, Failure: failure, Receipt: receipt.ReceiptPath, Snapshot: playwright.PageSnapshot(receipt.Failures), Attempt: &receipt}
		if candidate {
			result.Review = targetReview(scratch, &receipt, action, o.ReviewTrace)
		}
		if o.Grounded != nil && label == "original" && !result.Passed {
			captured := jevassist.CaptureFailure(receipt)
			result.Captured = &captured
		}
		return result
	}
	return tier2.Heal(ctx, tier2.SessionOptions{Spec: o.Spec, Framework: "playwright", Model: o.Model, MaxProposals: o.MaxProposals, CheckCompetition: o.CheckCompetition, Apply: o.Apply, Interactive: o.Interactive, Preview: o.Preview, PreviewTarget: o.PreviewTarget, Provider: o.Provider, RunBound: runSpec, Grounded: o.Grounded}, func(source, failure, snapshot string) (string, bool) {
		proposal := healing.Heal(healing.Request{Version: healing.Version, Framework: "playwright", ErrorMessage: failure, FailedSelector: healing.FailedLocator(failure), TestCode: source, AriaSnapshot: snapshot})
		if old, _ := proposal.Metadata["oldSelector"].(string); healing.EquivalentSelectors(old, fmt.Sprint(proposal.Metadata["newSelector"])) {
			return "", false // selects the same missing element; skip its verification run
		}
		return proposal.ProposedCode, proposal.Decision == "propose"
	})
}

// resolveHealProvider returns the Tier 2 provider. A provider named with
// --provider or NINELIVES_PROVIDER must resolve. Otherwise an installed agent
// CLI or configured API key is used when present, and nil means healing is
// offline Tier 1 only.
func resolveHealProvider(name, model, baseURL string) (tier2.Provider, error) {
	// "none" keeps healing offline even when an agent CLI or API key is
	// present, without stripping PATH or the environment.
	explicit := strings.ToLower(strings.TrimSpace(name))
	if explicit == "none" || explicit == "" && tier2.EnvironmentProvider() == "none" {
		return nil, nil
	}
	if _, err := tier2.AutoDetectEnabled(); err != nil {
		return nil, err
	}
	provider, err := tier2.Resolve(tier2.Options{Name: name, Model: model, BaseURL: baseURL})
	if err != nil {
		if name != "" || os.Getenv("NINELIVES_PROVIDER") != "" {
			return nil, err
		}
		return nil, nil
	}
	return provider, nil
}

// offlineNotice explains why healing has no Tier 2 provider.
func offlineNotice(providerName string) string {
	switch autoDetect, _ := tier2.AutoDetectEnabled(); {
	case strings.EqualFold(strings.TrimSpace(providerName), "none") || providerName == "" && tier2.EnvironmentProvider() == "none":
		return "provider none: healing with offline Tier 1 only"
	case !autoDetect:
		return "provider auto-detection is off (NINELIVES_AUTODETECT_PROVIDER=off): healing with offline Tier 1 only; name one with --provider"
	default:
		return "no Tier 2 provider found; healing with offline Tier 1 only"
	}
}

// runTimeoutFlag accepts a Go duration such as 5m, or whole seconds as the
// Python CLI's --run-timeout did.
type runTimeoutFlag struct{ value *time.Duration }

func (f runTimeoutFlag) String() string {
	if f.value == nil {
		return ""
	}
	return f.value.String()
}

func (f runTimeoutFlag) Set(raw string) error {
	if seconds, err := strconv.Atoi(raw); err == nil {
		*f.value = time.Duration(seconds) * time.Second
		return nil
	}
	parsed, err := time.ParseDuration(raw)
	if err != nil {
		return errors.New("use a duration such as 5m or whole seconds")
	}
	*f.value = parsed
	return nil
}

func healCommand(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("heal", flag.ContinueOnError)
	fs.SetOutput(errOut)
	providerName := fs.String("provider", "", "Tier 2 provider (claude, codex, opencode, anthropic, openai, or none for offline Tier 1 only); default: an installed agent CLI or configured API key")
	model := fs.String("model", os.Getenv("NINELIVES_MODEL"), "provider model")
	providerURL := fs.String("provider-url", "", "local/provider HTTP URL")
	yes := fs.Bool("yes", false, "apply verified candidate without interactive approval")
	maxProposals := fs.Int("max-proposals", 1, "maximum Tier 2 proposals")
	runTimeout := nativeRunTimeout()
	fs.Var(runTimeoutFlag{&runTimeout}, "run-timeout", "per verification run timeout, as a duration or whole seconds")
	deadline := fs.Duration("deadline", 0, "session deadline")
	receipts := fs.String("receipt-dir", ".9lives/healing-receipts", "isolated verification receipts")
	var passEnv envNames
	fs.Var(&passEnv, "pass-env", "forward this environment variable only to test processes (repeatable or comma-separated)")
	format := fs.String("format", "json", "json (the session result) or text (state, reason and the candidate diff)")
	checkCompetition := fs.Bool("check-competition", false, "check one competing repair in a resettable test fixture with stable control keys")
	reviewTrace := fs.Bool("review-trace", false, "save a local masked pre-input action diagram beside candidate review evidence")
	useJev := fs.Bool("jev", false, "after Tier 1, let Jev choose among observed accessible names for a failed getByRole/getByLabel action (one paid request; requires TYPESAFE_API_KEY)")
	jevModel := fs.String("jev-model", jev.DefaultModel, "explicit Jev model")
	jevImages := fs.String("jev-images", "off", "off, or synthetic to upload the failure screenshot of test-only data")
	normalized := flagsFirst(args, map[string]bool{
		"-jev-model": true, "--jev-model": true, "-jev-images": true, "--jev-images": true,
		"-provider": true, "--provider": true, "-model": true, "--model": true, "-provider-url": true, "--provider-url": true,
		"-max-proposals": true, "--max-proposals": true, "-run-timeout": true, "--run-timeout": true, "-deadline": true, "--deadline": true,
		"-receipt-dir": true, "--receipt-dir": true, "-pass-env": true, "--pass-env": true, "-format": true, "--format": true,
	})
	if err := fs.Parse(normalized); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		if name, unknown := strings.CutPrefix(err.Error(), "flag provided but not defined: -"); unknown {
			fmt.Fprintln(errOut, "9l: "+unknownHealOption(name))
		}
		return 2
	}
	// The project's committed names come first; --pass-env adds to them.
	if _, ok := applyProjectPassEnv(&passEnv, errOut); !ok {
		return exitUsage
	}
	if *format != "json" && *format != "text" {
		fmt.Fprintln(errOut, "9l: --format must be text or json")
		return 2
	}
	if fs.NArg() != 1 || *maxProposals < 1 || runTimeout <= 0 || *deadline < 0 {
		fmt.Fprintln(errOut, "9l: heal requires one spec and valid limits")
		return 2
	}
	jevOptions := false
	fs.Visit(func(f *flag.Flag) { jevOptions = jevOptions || f.Name == "jev-model" || f.Name == "jev-images" })
	var grounded tier2.GroundedProposer
	if jevOptions && !*useJev || (*jevImages != "off" && *jevImages != "synthetic") {
		fmt.Fprintln(errOut, "9l: heal takes --jev with --jev-model and --jev-images off|synthetic")
		return 2
	}
	if *useJev {
		if forwardsJevCredential(passEnv) {
			fmt.Fprintln(errOut, "9l: heal --jev keeps "+jev.CredentialName+" in the 9l process; do not forward it with --pass-env; no test was run")
			return 2
		}
		config := jev.Config{Enabled: true, Model: *jevModel, Images: *jevImages}
		if preflight, err := jev.CheckConfig(config); err != nil || preflight.Status != "configured" {
			fmt.Fprintln(errOut, "9l: heal --jev needs a valid model and "+jev.CredentialName+" in this process; no test was run")
			return 2
		}
		source, _ := readSource(fs.Arg(0))
		revision, _ := sourceRevision(fs.Arg(0), hex.EncodeToString(sha256Of(source)))
		grounded = jevassist.Repairer{New: newRepairDecider(config), Images: *jevImages, Revision: revision}
		fmt.Fprintf(errOut, "9l: a locator failure may send the error, a redacted accessible snapshot%s to Jev (%s); its choice is verified in an isolated run before any save\n", map[bool]string{true: " and the failure screenshot", false: ""}[*jevImages == "synthetic"], config.Model)
	}
	provider, err := resolveHealProvider(*providerName, *model, *providerURL)
	if err != nil {
		if _, settingErr := tier2.AutoDetectEnabled(); settingErr != nil {
			fmt.Fprintln(errOut, "9l:", settingErr)
		} else {
			fmt.Fprintln(errOut, "9l: heal provider unavailable")
		}
		return 2
	}
	if provider != nil {
		// A provider call sends the spec source and failure text off the
		// machine and may bill the account; say which before any call.
		fmt.Fprintf(errOut, "9l: healing provider: %s; a proposal sends the spec, the failure and a redacted page snapshot; --provider none heals offline\n", tier2.Describe(provider))
	} else {
		fmt.Fprintln(errOut, "9l: "+offlineNotice(*providerName))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var usage *jevcost.Tracker
	if grounded != nil {
		ctx, usage = jevcost.WithTracker(ctx)
	}
	if *deadline > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *deadline)
		defer cancel()
	}
	spec := fs.Arg(0)
	// The text report diffs the candidate against the bytes that were healed,
	// so read them before an approved apply replaces them.
	var original []byte
	if *format == "text" {
		original, _ = readSource(spec)
	}
	sweepOnStart(*receipts)
	result, err := healSpec(ctx, healOptions{Spec: spec, Provider: provider, Model: *model, MaxProposals: *maxProposals, RunTimeout: runTimeout, ReceiptDir: *receipts, PassEnv: passEnv, Grounded: grounded, Apply: *yes, Interactive: terminalApproval(os.Stdin, errOut), Preview: previewDiff(errOut), PreviewTarget: func(review *healing.TargetReview) { printTargetReview(errOut, review) }, ReviewTrace: *reviewTrace, CheckCompetition: *checkCompetition})
	result.JevUsage = usage.Summary()
	if *format == "text" {
		if writeErr := printHealText(out, spec, original, result); writeErr != nil {
			return 1
		}
	} else if encodeErr := json.NewEncoder(out).Encode(result); encodeErr != nil {
		return 1
	}
	if err != nil && ctx.Err() == nil {
		fmt.Fprintln(errOut, "9l: heal:", healFailure(result, *yes))
	} else if err == nil && *format == "json" && (result.State == "unverified" || result.State == "needs_human") && result.Reason != "" {
		// The text report already carries the state and reason on stdout.
		fmt.Fprintf(errOut, "9l: heal: %s: %s\n", result.State, result.Reason)
	}
	if err != nil || (!result.Applied && result.SavedPath == "" && result.State != "passed") {
		return 1
	}
	return 0
}

// pythonOnlyHealOptions are `9lives heal` options the native command does
// not take, so an unknown option is blamed on the Python CLI only when it is
// one of them.
var pythonOnlyHealOptions = map[string]bool{"framework": true, "cypress": true, "selenium": true, "watch": true, "report": true}

// unknownHealOption explains an option the parser does not define.
func unknownHealOption(name string) string {
	if pythonOnlyHealOptions[name] {
		return "--" + name + " is a Python-only heal option; it needs the Python CLI: `9lives heal`"
	}
	return "unknown heal option --" + name + "; see `9l heal --help`"
}

// readSource is the spec's bytes when it is within native healing's input
// limit. A larger or unreadable spec has no text diff; the session reports
// why it could not be healed.
func readSource(spec string) ([]byte, error) {
	info, err := os.Stat(spec)
	if err != nil {
		return nil, err
	}
	if info.Size() > tier2.MaxSourceBytes {
		return nil, errors.New("source file exceeds native healing input limit")
	}
	return os.ReadFile(spec)
}

// printHealText reports the session as lines: its state and reason, what
// each run did, where a verified candidate went and that candidate's diff
// against the healed source. No JSON. The report is written once, so an
// undelivered report is an error like an unwritable JSON one.
func printHealText(w io.Writer, spec string, original []byte, result tier2.Session) error {
	var out bytes.Buffer
	fmt.Fprintln(&out, "state:", result.State)
	if result.Reason != "" {
		fmt.Fprintln(&out, "reason:", result.Reason)
	}
	if result.Provider != "" {
		fmt.Fprintln(&out, "provider:", result.Provider)
		fmt.Fprintln(&out, "provider calls:", result.ProviderCalls)
	}
	printJevUsage(&out, result.JevUsage)
	fmt.Fprintln(&out, "original:", describeRun(&result.Original))
	fmt.Fprintln(&out, "tier1:", describeRun(result.Tier1))
	fmt.Fprintln(&out, "verified:", describeRun(result.Verified))
	for _, attempt := range result.AttemptHistory {
		fmt.Fprintf(&out, "attempt %s (%s): %s (%s)", attempt.ID, attempt.Origin, attempt.Disposition, attempt.Reason)
		if attempt.Locator != nil {
			fmt.Fprintf(&out, ", %s literal redacted", attempt.Locator.Method)
		}
		if attempt.Receipt != "" {
			fmt.Fprintf(&out, ", receipt: %q", attempt.Receipt)
		}
		fmt.Fprintln(&out)
		if attempt.ID != result.AcceptedAttempt {
			printTargetReview(&out, attempt.Target)
		}
	}
	if check := result.Competition; check != nil {
		fmt.Fprintf(&out, "competition: %s (%d extra provider calls, %d extra candidate runs)\n", check.Outcome, check.ProviderCalls, check.CandidateRuns)
		fmt.Fprintf(&out, "first passing locator argument (%s): %q\n", check.FirstAttempt, check.FirstLocator)
		if other := check.Alternative; other != nil {
			fmt.Fprintf(&out, "alternative locator argument: %q, %s (%s), receipt: %q\n", check.OtherLocator, other.Disposition, other.Reason, other.Receipt)
			printTargetReview(&out, other.Target)
		}
	}
	if result.AttemptHistoryTruncated > 0 {
		fmt.Fprintf(&out, "attempt history truncated: %d omitted\n", result.AttemptHistoryTruncated)
	}
	if result.AcceptedAttempt != "" {
		fmt.Fprintln(&out, "accepted attempt:", result.AcceptedAttempt)
		if result.Verified != nil {
			printTargetReview(&out, result.Verified.Review)
		}
	}
	candidatePath := result.SavedPath
	if result.Applied {
		candidatePath = spec
		fmt.Fprintln(&out, "applied:", spec)
	} else if result.SavedPath != "" {
		fmt.Fprintln(&out, "saved:", result.SavedPath)
	}
	if candidatePath != "" && original != nil {
		if candidate, err := os.ReadFile(candidatePath); err == nil {
			fmt.Fprint(&out, unifiedLines(string(original), string(candidate)))
		}
	}
	_, err := w.Write(out.Bytes())
	return err
}

// describeRun is one line for a run: not attempted, passed with its test
// count, or failed with the first line of its failure.
func describeRun(run *tier2.RunResult) string {
	switch {
	case run == nil:
		return "not attempted"
	case run.Passed:
		return fmt.Sprintf("passed (%d tests)", run.ExecutedTests)
	}
	failure, _, _ := strings.Cut(strings.TrimSpace(runner.StripTerminalEscapes(run.Failure)), "\n")
	if failure == "" {
		return fmt.Sprintf("failed (%d tests)", run.ExecutedTests)
	}
	return fmt.Sprintf("failed (%d tests): %s", run.ExecutedTests, failure)
}

// healFailure describes a session that ended with an error, without the
// raw error, which can carry local paths.
func healFailure(session tier2.Session, apply bool) string {
	switch {
	case session.Reason != "":
		return session.Reason
	case session.State == "concurrent_edit":
		return "source changed during healing; the verified candidate was not applied"
	case session.State == "verified" && apply:
		return "the verified candidate could not be applied"
	case session.State == "verified":
		return "the verified candidate could not be saved"
	default:
		return "healing did not complete"
	}
}

// unifiedLines is the line-pair diff previewDiff prints, as a string.
func unifiedLines(original, candidate string) string {
	var diff strings.Builder
	previewDiff(&diff)(original, candidate)
	return diff.String()
}
