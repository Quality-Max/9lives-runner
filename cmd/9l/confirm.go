package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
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
	"strings"
	"syscall"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/adapters/playwrightsdk"
	"github.com/Quality-Max/9lives-runner/internal/confirm"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// confirmExecutor lets tests replace process execution; nil runs real processes.
var confirmExecutor runner.ProcessExecutor

var findingIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._#:/-]{0,63}$`)

const maxFindingBytes = 64 << 10

type confirmOptions struct {
	allowedOrigins []string
	spec           string
	unfixed        string
	fixed          string
	finding        string
	findingID      string
	environments   *confirmEnvironments
	// The rest bound each of the two runs.
	workers        int
	timeout        time.Duration
	maxOutputBytes int
	passEnv        []string
	passEnvValues  map[string]string
	passEnvReport  **runner.PassedEnvironment
	receiptDir     string
	approval       *runner.ExecutionApproval
	approve        func(context.Context, confirm.Repository, confirm.Revision, confirm.Revision, [2]runner.Plan) (approvedExecution, error)
}

func confirmCommand(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("confirm", flag.ContinueOnError)
	fs.SetOutput(errOut)
	options := confirmOptions{}
	format := fs.String("format", "text", "text or json")
	fs.StringVar(&options.unfixed, "unfixed", "", "revision the finding was reported against")
	unfixedEnv := fs.String("unfixed-env", "", "JSON environment file for the unfixed side")
	fixedEnv := fs.String("fixed-env", "", "JSON environment file for the fixed side")
	fs.StringVar(&options.fixed, "fixed", "", "revision that claims to fix it (default: the working tree)")
	fs.StringVar(&options.finding, "finding", "", "finding text; only its SHA-256 is recorded")
	fs.StringVar(&options.findingID, "finding-id", "", "short finding label recorded as given, such as an issue key")
	fs.IntVar(&options.workers, "workers", 1, "maximum concurrent jobs per run")
	fs.DurationVar(&options.timeout, "timeout", 2*time.Minute, "per-run timeout")
	deadline := fs.Duration("deadline", 0, "shared deadline for both runs (0 is unlimited)")
	fs.IntVar(&options.maxOutputBytes, "max-output-bytes", 4<<20, "captured bytes per output stream")
	fs.StringVar(&options.receiptDir, "receipt-dir", ".9lives/receipts", "directory for run receipts and the confirmation report")
	var passEnv envNames
	fs.Var(&passEnv, "pass-env", "forward this environment variable to test processes (repeatable or comma-separated)")
	normalized := flagsFirst(args, map[string]bool{
		"-format": true, "--format": true, "-unfixed": true, "--unfixed": true, "-fixed": true, "--fixed": true,
		"-finding": true, "--finding": true, "-finding-id": true, "--finding-id": true, "-workers": true, "--workers": true,
		"-timeout": true, "--timeout": true, "-deadline": true, "--deadline": true,
		"-max-output-bytes": true, "--max-output-bytes": true, "-receipt-dir": true, "--receipt-dir": true,
		"-pass-env": true, "--pass-env": true,
		"-unfixed-env": true, "--unfixed-env": true, "-fixed-env": true, "--fixed-env": true,
	})
	if err := fs.Parse(normalized); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return exitUsage
	}
	// The project's committed names come first; --pass-env adds to them.
	if _, ok := applyProjectPassEnv(&passEnv, errOut); !ok {
		return exitUsage
	}
	if fs.NArg() != 1 || (*format != "text" && *format != "json") {
		fmt.Fprintln(errOut, "9l: confirm requires exactly one reproduction spec and text or json format")
		return exitUsage
	}
	present := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { present[f.Name] = true })
	if err := validateConfirmMode(options.unfixed != "", present["unfixed-env"], present["fixed-env"], present["unfixed"] || present["fixed"]); err != nil {
		fmt.Fprintln(errOut, "9l: confirm:", err)
		return exitUsage
	}
	if options.workers < 1 || options.timeout <= 0 || *deadline < 0 || options.maxOutputBytes < 1024 {
		fmt.Fprintln(errOut, "9l: invalid limits; workers, timeout and max-output-bytes must be positive")
		return exitUsage
	}
	options.spec, options.passEnv = fs.Arg(0), passEnv
	if present["unfixed-env"] {
		unfixed, err := loadConfirmEnv(*unfixedEnv, passEnv)
		if err != nil {
			fmt.Fprintln(errOut, "9l: confirm: unfixed environment:", err)
			return exitUsage
		}
		fixed, err := loadConfirmEnv(*fixedEnv, passEnv)
		if err != nil {
			fmt.Fprintln(errOut, "9l: confirm: fixed environment:", err)
			return exitUsage
		}
		options.environments = &confirmEnvironments{unfixed: unfixed, fixed: fixed}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *deadline > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *deadline)
		defer cancel()
	}
	progress := errOut
	if *format == "text" {
		progress = out
	}
	report, saved, err := confirmFinding(ctx, options, progress)
	var setup confirm.SetupError
	if errors.As(err, &setup) {
		fmt.Fprintln(errOut, "9l: confirm:", setup.Message)
		return exitUsage
	}
	if err != nil {
		fmt.Fprintln(errOut, "9l: confirm:", err)
		return exitIncomplete
	}
	if *format == "json" {
		_ = json.NewEncoder(out).Encode(report)
	} else {
		printConfirmation(out, report, saved)
	}
	if saved == "" {
		return exitIncomplete
	}
	switch report.Verdict {
	case confirm.Confirmed:
		return 0
	case confirm.Inconclusive:
		return exitIncomplete
	default:
		return 1
	}
}

// confirmFinding runs the unfixed and fixed sides in order, classifies the
// pair and saves the report. A
// confirm.SetupError is something the caller can fix; any other error is
// operational. A report whose save failed is returned with an empty path.
func confirmFinding(ctx context.Context, options confirmOptions, progress io.Writer) (confirm.Report, string, error) {
	var report confirm.Report
	if options.findingID != "" && !findingIDPattern.MatchString(options.findingID) {
		return report, "", confirm.SetupError{Message: "--finding-id must be 1-64 letters, digits or ._#:/- characters"}
	}
	if len(options.finding) > maxFindingBytes {
		return report, "", confirm.SetupError{Message: "--finding text exceeds 64 KiB"}
	}
	repo, err := confirm.Open(ctx, options.spec)
	if err != nil {
		return report, "", err
	}
	unfixed, fixed, err := confirmationSides(ctx, repo, options)
	if err != nil {
		return report, "", err
	}
	receiptDir, err := filepath.Abs(options.receiptDir)
	if err != nil {
		return report, "", confirm.SetupError{Message: "invalid --receipt-dir"}
	}
	options.receiptDir = receiptDir
	id, err := confirmationID()
	if err != nil {
		return report, "", errors.New("confirmation id could not be generated")
	}
	report = confirm.Report{
		Version: confirm.ReportVersion, Policy: confirm.Policy, ID: id, Spec: repo.SpecPath, SpecSHA256: repo.SpecSHA256(),
		FindingID: options.findingID, Unfixed: unfixed, Fixed: fixed,
		Tests: []confirm.TestResult{}, Limits: confirm.Limits,
	}
	if options.finding != "" {
		sum := sha256.Sum256([]byte(options.finding))
		report.FindingSHA256 = hex.EncodeToString(sum[:])
	}
	unfixedCommit, fixedCommit := unfixed.Commit, fixed.Commit

	if options.environments != nil {
		unfixedCommit, fixedCommit = "", ""
		report.Limits = []string{
			"Both variants run the same spec from the working tree; the test must select the application through its environment.",
			"Each variant runs once with Playwright retries disabled; a nondeterministic application can give another verdict.",
			"The verdict describes the reproduction's assertions; review the spec to determine whether it exercises the reported finding.",
		}
	} else {
		report.DependenciesDiffer = repo.DependenciesDiffer(ctx, unfixedCommit) || (options.fixed != "" && repo.DependenciesDiffer(ctx, fixedCommit))
		if options.fixed == "" {
			fixedCommit = ""
		}
	}

	commits := [2]string{unfixedCommit, fixedCommit}
	var plans [2]runner.Plan
	if options.approve != nil {
		for i, commit := range commits {
			plan, closeRevision, err := prepareRevision(ctx, repo, commit, options)
			if err != nil {
				return report, "", err
			}
			defer closeRevision()
			plans[i] = plan
		}
	}
	approved := approvedExecution{record: options.approval}
	if options.approve != nil {
		approved, err = options.approve(ctx, repo, report.Unfixed, report.Fixed, plans)
		if err != nil {
			return report, "", err
		}
	}
	report.Approval = approved.record
	var facts [2]revisionFacts
	for i, revision := range []*confirm.Revision{&report.Unfixed, &report.Fixed} {
		if ctx.Err() != nil {
			break
		}
		fmt.Fprintf(progress, "%s %s (%s)\n", []string{"unfixed", "fixed"}[i], shortCommit(revision.Commit), revision.Ref)
		plan := plans[i]
		var closeRevision func()
		if options.approve == nil {
			plan, closeRevision, err = prepareRevision(ctx, repo, commits[i], options)
			if err != nil {
				return report, "", err
			}
		}
		facts[i], err = runRevision(ctx, repo, plan, options, revision, options.sideEnv(i), approved, i)
		if closeRevision != nil {
			closeRevision()
		}
		if err != nil {
			return report, "", err
		}
		if facts[i].LaunchRefusal != "" {
			break
		}
	}
	report.Verdict, report.InconclusiveReason, report.Tests = confirm.Classify(facts[0].RunFacts, facts[1].RunFacts)
	for _, side := range facts {
		if side.LaunchRefusal != "" {
			report.InconclusiveReason = side.LaunchRefusal
		}
	}
	if report.Tests == nil {
		report.Tests = []confirm.TestResult{}
	}
	saved, saveErr := saveReport(filepath.Join(receiptDir, "confirmations"), report.ID, report)
	if saveErr != nil {
		fmt.Fprintln(progress, "report could not be saved:", saveErr)
		return report, "", nil
	}
	return report, saved, nil
}

func confirmationSides(ctx context.Context, repo confirm.Repository, options confirmOptions) (unfixed, fixed confirm.Revision, err error) {
	if options.environments != nil {
		head, err := repo.Head(ctx)
		if err != nil {
			return unfixed, fixed, err
		}
		dirty, err := repo.Dirty(ctx)
		if err != nil {
			return unfixed, fixed, err
		}
		unfixed = confirm.Revision{Ref: "working-tree", Commit: head, Dirty: dirty, Spec: confirm.SpecSame}
		fixed = unfixed
		unfixed.Environment, fixed.Environment, err = environmentEvidence(*options.environments)
		return unfixed, fixed, err
	}
	unfixedCommit, err := repo.Resolve(ctx, options.unfixed)
	if err != nil {
		return unfixed, fixed, err
	}
	fixed = confirm.Revision{Ref: "working-tree"}
	if options.fixed != "" {
		if fixed.Commit, err = repo.Resolve(ctx, options.fixed); err != nil {
			return unfixed, fixed, err
		}
		fixed.Ref = options.fixed
		if fixed.Commit == unfixedCommit {
			return unfixed, fixed, confirm.SetupError{Message: "--unfixed and --fixed name the same commit"}
		}
	} else {
		if fixed.Commit, err = repo.Head(ctx); err != nil {
			return unfixed, fixed, err
		}
		if fixed.Dirty, err = repo.Dirty(ctx); err != nil {
			return unfixed, fixed, err
		}
		if !fixed.Dirty && fixed.Commit == unfixedCommit {
			return unfixed, fixed, confirm.SetupError{Message: "the working tree has no changes beyond the reproduction spec since " + options.unfixed + "; make the fix or pass --fixed"}
		}
	}
	unfixed = confirm.Revision{Ref: options.unfixed, Commit: unfixedCommit, Spec: repo.SpecAt(ctx, unfixedCommit)}
	fixed.Spec = confirm.SpecSame
	if options.fixed != "" {
		fixed.Spec = repo.SpecAt(ctx, fixed.Commit)
	}
	return unfixed, fixed, nil
}

func (options confirmOptions) sideEnv(index int) mcpCallEnv {
	if options.environments == nil {
		return mcpCallEnv{Names: options.passEnv, Values: options.passEnvValues}
	}
	return [2]mcpCallEnv{options.environments.unfixed, options.environments.fixed}[index]
}

// prepareRevision retains the actual checkout and plan for execution.
func prepareRevision(ctx context.Context, repo confirm.Repository, commit string, options confirmOptions) (runner.Plan, func(), error) {
	closeRevision := func() {}
	spec := filepath.Join(repo.Root, filepath.FromSlash(repo.SpecPath))
	if commit != "" {
		checkout, err := repo.Checkout(ctx, commit)
		if err != nil {
			return runner.Plan{}, nil, err
		}
		closeRevision = checkout.Close
		spec = checkout.Spec
	}
	plan, err := buildConfirmationPlan(spec, options)
	if err != nil {
		closeRevision()
		return runner.Plan{}, nil, err
	}
	return plan, closeRevision, nil
}

// The same planner is used for previewing a launch and executing it. The
// resolved environment is supplied separately and never enters the plan.
func buildConfirmationPlan(spec string, options confirmOptions) (runner.Plan, error) {
	plan, err := runner.BuildPlan([]string{spec}, runner.PlanOptions{MaxJobs: 1, MaxParallel: options.workers, MaxAttempts: 1, MaxOutputBytes: options.maxOutputBytes, Adapters: []runner.Adapter{playwrightsdk.New().WithOrigins(options.allowedOrigins)}})
	if err != nil {
		return runner.Plan{}, confirm.SetupError{Message: "plan: " + err.Error()}
	}
	if len(plan.Skipped) != 0 {
		return runner.Plan{}, confirm.SetupError{Message: "the reproduction spec cannot run: " + plan.Skipped[0].Reason}
	}
	if len(plan.Jobs) != 1 {
		return runner.Plan{}, confirm.SetupError{Message: "the reproduction spec is not a Playwright spec this runner can execute"}
	}
	// A retry would hide whether the first attempt failed.
	plan.Jobs[0].Command = append(plan.Jobs[0].Command, "--retries=0")
	return plan, nil
}

type revisionFacts struct {
	confirm.RunFacts
	LaunchRefusal string
}

func runRevision(ctx context.Context, repo confirm.Repository, plan runner.Plan, options confirmOptions, revision *confirm.Revision, env mcpCallEnv, approved approvedExecution, index int) (revisionFacts, error) {
	facts := revisionFacts{RunFacts: confirm.RunFacts{Tests: map[string]confirm.TestFacts{}}}
	spec := filepath.Join(repo.Root, filepath.FromSlash(repo.SpecPath))
	var evidence playwrightsdk.AssertionFacts
	adapters := []runner.Adapter{playwrightsdk.New().WithOrigins(options.allowedOrigins)}
	if options.environments != nil {
		if !sameConfirmationSpec(spec, repo.Spec) {
			return facts, errors.New("working-tree reproduction spec changed during confirmation")
		}
		adapters[0] = privateConfirmAdapter{Adapter: playwrightsdk.New().WithOrigins(options.allowedOrigins), evidence: &evidence}
	}
	execution := runner.ExecuteOptions{
		Workers: options.workers, Timeout: options.timeout, MaxAttempts: 1, MaxOutputBytes: options.maxOutputBytes,
		PassEnv: env.Names, PassEnvValues: env.Values, ReceiptDir: options.receiptDir,
		OmitWorkerDiagnostics: options.environments != nil, Adapters: adapters, Executor: confirmExecutor,
	}
	approved.attach(&execution, index)
	summary, execErr := runner.Execute(ctx, plan, execution)
	var setup runner.SetupError
	if errors.As(execErr, &setup) {
		return facts, confirm.SetupError{Message: setup.Error()}
	}
	if revision.Environment != nil {
		revision.Environment.PassEnv = summary.PassEnv
	} else if options.passEnvReport != nil && *options.passEnvReport == nil {
		*options.passEnvReport = summary.PassEnv
	}
	revision.RunID = summary.RunID
	if len(summary.Receipts) != 1 {
		if execErr != nil && ctx.Err() == nil {
			return facts, fmt.Errorf("execution: %w", execErr)
		}
		return facts, nil
	}
	receipt := summary.Receipts[0]
	if execution.BeforeLaunch != nil && receipt.ApprovalRefused {
		facts.LaunchRefusal = receipt.Error
	}
	revision.Status, revision.ExecutedTests = string(receipt.Status), receipt.ExecutedTests
	// A goal that failed or stopped leaves the run incomplete even when
	// Playwright reports the test as expected; neither side may count it.
	facts.Validated = execErr == nil && receipt.Validated && !receipt.GoalFailed && (receipt.Status == runner.StatusPassed || receipt.Status == runner.StatusFailed)
	if !facts.Validated {
		return facts, nil
	}
	if options.environments != nil {
		if !sameConfirmationSpec(spec, repo.Spec) {
			return facts, errors.New("working-tree reproduction spec changed during confirmation")
		}
		facts.Validated = evidence.Tests != nil
	} else {
		raw, err := os.ReadFile(receipt.Evidence.StdoutPath)
		var factsErr error
		evidence, factsErr = playwrightsdk.Assertions(raw)
		facts.Validated = err == nil && factsErr == nil
	}
	if !facts.Validated {
		return facts, nil
	}
	for id, test := range evidence.Tests {
		facts.Tests[id] = confirm.TestFacts{Outcome: test.Outcome, Attempts: test.Attempts, AssertionFailed: test.AssertionFailed}
	}
	return facts, nil
}

func sameConfirmationSpec(path string, expected []byte) bool {
	actual, err := os.ReadFile(path)
	return err == nil && bytes.Equal(actual, expected)
}

// Keep assertion facts in memory. SDK stdout can include worker-supplied
// metadata, so environment confirmation saves the receipt without raw frames.
type privateConfirmAdapter struct {
	playwrightsdk.Adapter
	evidence *playwrightsdk.AssertionFacts
}

func (adapter privateConfirmAdapter) SanitizeEvidence(stdout, _ []byte, validated bool) ([]byte, []byte) {
	if validated {
		if facts, err := playwrightsdk.Assertions(stdout); err == nil {
			*adapter.evidence = facts
		}
	}
	return nil, nil
}

func confirmationID() (string, error) {
	random := make([]byte, 4)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return "confirm-" + time.Now().UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(random), nil
}

func shortCommit(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

func printConfirmation(w io.Writer, report confirm.Report, saved string) {
	fmt.Fprintf(w, "confirm %s\n", report.Spec)
	for _, side := range []struct {
		label    string
		revision confirm.Revision
	}{{"unfixed", report.Unfixed}, {"fixed", report.Fixed}} {
		ref := side.revision.Ref
		if side.revision.Dirty {
			ref += ", uncommitted changes"
		}
		if env := side.revision.Environment; env != nil {
			fmt.Fprintf(w, "  %-8s environment names %q digest %s\n", side.label, env.Names, env.Digest)
		}
		status := side.revision.Status
		if status == "" {
			status = "not run"
		}
		fmt.Fprintf(w, "  %-8s %s (%s)  run %s: %s\n", side.label, shortCommit(side.revision.Commit), ref, side.revision.RunID, status)
	}
	for _, test := range report.Tests {
		reason := ""
		if test.Reason != "" {
			reason = " (" + test.Reason + ")"
		}
		fmt.Fprintf(w, "  %-15s test %s  unfixed %s, fixed %s%s\n", strings.ToUpper(test.Result), test.TestID[:min(12, len(test.TestID))], test.Unfixed, test.Fixed, reason)
	}
	verdict := report.Verdict
	if report.InconclusiveReason != "" {
		verdict += " (" + report.InconclusiveReason + ")"
	}
	fmt.Fprintf(w, "Verdict: %s\n", verdict)
	if saved != "" {
		fmt.Fprintf(w, "Report: %s\n", saved)
	}
	if report.DependenciesDiffer {
		fmt.Fprintln(w, "  DEPENDENCIES DIFFER: a revision's package manifest or lockfile differs from the installed dependencies both runs used")
	}
	if report.Unfixed.Environment != nil {
		return
	}
	switch report.Verdict {
	case confirm.Confirmed:
		fmt.Fprintln(w, "The spec's assertions failed on the unfixed revision and passed on the fixed one. That shows the spec tells them apart, not that it tests the reported finding.")
	case confirm.NotReproduced, confirm.FixIneffective:
		fmt.Fprintln(w, "Both revisions gave the same result. If the application runs separately from the checkout, both runs exercised the same code; start it from the spec, its fixtures or the Playwright webServer configuration.")
	}
}
