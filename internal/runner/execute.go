package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Quality-Max/9lives-runner/internal/jevcost"
	"github.com/Quality-Max/9lives-runner/internal/reclaim"
)

type ExecuteOptions struct {
	// OnStarted runs after durable initialization, before any jobs start.
	OnStarted func()
	// BeforeJobs runs after OnStarted, inside the stored run and under its
	// cancellation and deadline, before any job starts; the CLI waits for
	// --wait-for targets here. An error while the run is still live means no
	// job may start: each planned job gets an error receipt reading "not
	// started: " and the error text, which is persisted and so must carry
	// nothing secret. If the run was canceled or its deadline passed, the
	// jobs are reported canceled or timed out as for any interrupted run.
	BeforeJobs      func(context.Context) error
	AgentProvenance *AgentProvenance
	// Approval records the local authorization for this attempt. BeforeLaunch
	// rechecks the approved inputs immediately before invoking the executor.
	Approval     *ExecutionApproval
	BeforeLaunch func(context.Context, Job, map[string]string) error
	// Verifier performs independent postcondition checks after the attempt's
	// process tree stopped. It requires exactly one planned job: a job
	// running beside it could change the state the checks observe. Nothing
	// about it reaches the worker's environment or arguments.
	Verifier       PostconditionVerifier
	Workers        int
	Timeout        time.Duration
	RunDeadline    time.Duration
	MaxAttempts    int
	MaxOutputBytes int
	// PassEnv names caller variables forwarded to test processes in addition
	// to the inherited runtime environment.
	PassEnv []string
	// PassEnvValues supplies a resolved, read-only snapshot for PassEnv. A nil
	// map keeps the CLI lookup behavior. Missing keys remain unset.
	PassEnvValues map[string]string `json:"-"`
	// OmitWorkerDiagnostics keeps test titles, messages, attachments, startup
	// errors and observed browser origins out of receipts. The adapter still validates
	// its private protocol and controls whether any of that protocol is persisted.
	OmitWorkerDiagnostics bool
	// OmitWorkerStartupErrors suppresses process and stderr text in receipt
	// errors while retaining validated evidence such as browser origins.
	OmitWorkerStartupErrors bool
	// KeepAttachments copies each failed test's attachments into the attempt's
	// receipt directory. Without it they are only referenced, because they
	// can hold page content.
	KeepAttachments bool
	// LiveOutput, when set, receives each worker's stdout and stderr while the
	// attempt runs, line by line with a job and stream prefix, terminal escapes
	// removed and best-effort redaction applied. It is a view for a person, not
	// evidence: nothing written here is persisted or validated, a failing or
	// stalled writer never changes an attempt's outcome, and an attempt's
	// lines are written before it finishes unless the writer is too slow,
	// when the rest are abandoned with a note. It applies only to the default
	// executor.
	LiveOutput io.Writer
	// LiveSecrets are exact values, of at most 32 KiB and one line each, that
	// LiveOutput must not show. With any, a line is held back until it is
	// complete, and one longer than 64 KiB is withheld.
	LiveSecrets []string `json:"-"`
	// ProgressOutput mirrors persisted progress events, in order, through
	// the default store. The writer must be drained while the run executes.
	ProgressOutput io.Writer
	ReceiptDir     string
	Adapters       []Adapter
	Store          Store
	Executor       ProcessExecutor
	Services       AttemptServiceFactory
	// TrackJevUsage collects usage across every provider call in this run.
	TrackJevUsage bool
	// ProjectSettings names the project file the run's options came from,
	// recorded in the result; nil when there was none.
	ProjectSettings *ProjectSettings

	passEnvReport *passEnvReport
	isolation     *isolationRun
	concurrency   *attemptConcurrency
}

// SetupError is a plan or option problem found before any process starts.
// The caller can fix it by changing the invocation, so the CLI reports it as a
// usage error and writes no run result.
type SetupError struct{ Err error }

func (err SetupError) Error() string { return err.Err.Error() }
func (err SetupError) Unwrap() error { return err.Err }

const defaultReceiptDir = ".9lives/receipts"

func Execute(ctx context.Context, plan Plan, opts ExecuteOptions) (RunSummary, error) {
	started := time.Now().UTC()
	summary := RunSummary{Version: RunSummaryVersion, Outcome: OutcomeIncomplete, RunID: plan.RunID, StartedAt: started, Complete: len(plan.Jobs) > 0 && len(plan.Skipped) == 0, PlannedJobs: len(plan.Jobs), SkippedInputs: len(plan.Skipped), Skipped: plan.Skipped, NotSelected: plan.NotSelected, AllowEmpty: plan.AllowEmpty, Receipts: []Receipt{}}
	if err := validateRunID(plan.RunID); err != nil {
		summary.Complete = false
		return summary, SetupError{err}
	}
	if opts.AgentProvenance != nil {
		raw, _ := json.Marshal(opts.AgentProvenance)
		if _, err := ParseAgentProvenance(raw); err != nil || len(plan.Jobs) != 1 || len(plan.Skipped) != 0 {
			summary.Complete = false
			return summary, SetupError{errors.New("agent provenance requires one exact spec and a valid creation record")}
		}
	}
	if opts.Verifier != nil {
		if len(plan.Jobs) != 1 || len(plan.Skipped) != 0 {
			summary.Complete = false
			return summary, SetupError{errors.New("independent verification requires one exact spec planned as one job")}
		}
		if _, err := plannedVerifications(opts.Verifier, VerificationReasonNotValidated); err != nil {
			summary.Complete = false
			return summary, SetupError{err}
		}
	}
	if plan.Limits.MaxJobs > 0 && len(plan.Jobs) > plan.Limits.MaxJobs {
		summary.Complete = false
		return summary, SetupError{fmt.Errorf("planned jobs (%d) exceed run-wide job budget (%d)", len(plan.Jobs), plan.Limits.MaxJobs)}
	}
	orderedJobs, hasDependencies, err := orderJobs(plan.Jobs)
	if err != nil {
		return summary, SetupError{err}
	}
	if opts.Workers < 1 {
		opts.Workers = max(1, plan.Limits.MaxParallel)
	}
	if plan.Limits.MaxParallel > 0 && opts.Workers > plan.Limits.MaxParallel {
		opts.Workers = plan.Limits.MaxParallel
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 5 * time.Minute
	}
	if opts.MaxAttempts < 1 {
		opts.MaxAttempts = max(1, plan.Limits.MaxAttempts)
	}
	if plan.Limits.MaxAttempts > 0 && opts.MaxAttempts > plan.Limits.MaxAttempts {
		opts.MaxAttempts = plan.Limits.MaxAttempts
	}
	if err := validateCanonicalPlanIdentifiers(plan, opts.MaxAttempts); err != nil {
		summary.Complete = false
		return summary, SetupError{err}
	}
	if opts.MaxOutputBytes < 1 {
		opts.MaxOutputBytes = max(1024, plan.Limits.MaxOutputBytes)
	}
	if plan.Limits.MaxOutputBytes > 0 && opts.MaxOutputBytes > plan.Limits.MaxOutputBytes {
		opts.MaxOutputBytes = plan.Limits.MaxOutputBytes
	}
	plannedDeadline := time.Duration(plan.Limits.DeadlineMS) * time.Millisecond
	if opts.RunDeadline <= 0 || (plannedDeadline > 0 && opts.RunDeadline > plannedDeadline) {
		opts.RunDeadline = plannedDeadline
	}
	if opts.ReceiptDir == "" {
		opts.ReceiptDir = defaultReceiptDir
	}
	// The initial scheduler takes the conservative path for dependency graphs:
	// topologically ordered jobs execute serially. Independent plans retain
	// bounded parallelism. QUA-1925 owns the later durable DAG scheduler.
	if hasDependencies {
		opts.Workers = 1
	}
	store := opts.Store
	if store == nil {
		local := newRunStore(opts.ReceiptDir, plan.RunID)
		local.progress = opts.ProgressOutput
		local.recover = true
		store = local
	}
	executor := opts.Executor
	if executor == nil {
		local := localProcessExecutor{}
		if opts.LiveOutput != nil {
			local.live = newLiveSink(opts.LiveOutput, opts.LiveSecrets...)
		}
		executor = local
	}
	initErr := store.Initialize(plan)
	if local, ok := store.(*runStore); ok && local.lease != nil {
		defer local.lease.Close()
	}
	if initErr != nil {
		return summary, initErr
	}
	ctx = reclaim.WithRunID(ctx, plan.RunID)
	if err := store.AppendEvent(ProgressEvent{Type: "run_started"}); err != nil {
		return summary, err
	}
	if opts.OnStarted != nil {
		opts.OnStarted()
	}
	var usage *jevcost.Tracker
	if opts.TrackJevUsage {
		ctx, usage = jevcost.WithTracker(ctx)
	}
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	if opts.RunDeadline > 0 {
		var cancelDeadline context.CancelFunc
		runCtx, cancelDeadline = context.WithTimeout(runCtx, opts.RunDeadline)
		defer cancelDeadline()
	}
	// The heartbeat outlives runCtx: after a deadline or cancellation the
	// runner is still terminating process groups and persisting receipts, and
	// must not look interrupted to `9l status` while it does.
	beat := func() {}
	if heartbeats, ok := store.(heartbeatStore); ok {
		beat = func() { _ = heartbeats.Heartbeat() }
	}
	beat()
	watchDone, stopWatch := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(watchDone)
		ticker := time.NewTicker(50 * time.Millisecond)
		heartbeat := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()
		defer heartbeat.Stop()
		for {
			select {
			case <-stopWatch:
				return
			case <-ticker.C:
				if runCtx.Err() == nil && store.CancellationRequested() {
					_ = store.AppendEvent(ProgressEvent{Type: "cancellation_observed"})
					cancelRun()
				}
			case <-heartbeat.C:
				beat()
			}
		}
	}()
	opts.concurrency = &attemptConcurrency{}
	notStarted := ""
	if opts.BeforeJobs != nil {
		if err := opts.BeforeJobs(runCtx); err != nil && runCtx.Err() == nil {
			notStarted = "not started: " + err.Error()
		}
	}
	if len(opts.PassEnv) > 0 {
		opts.passEnvReport = newPassEnvReport(opts.PassEnv)
	}
	// Dependency plans are deliberately serial. A failed prerequisite produces
	// a durable blocked receipt for descendants rather than running them.
	if notStarted != "" {
		// No process starts; every planned job still has a terminal receipt.
		for _, job := range orderedJobs {
			receipt := Receipt{Version: ReceiptVersion, RunID: plan.RunID, JobID: job.ID, AttemptID: fmt.Sprintf("%s-attempt-%03d", job.ID, 1), Attempt: 1, Target: job.Target, Spec: job.Spec, Specs: plannedOutcomes(job), Adapter: job.Adapter, Status: StatusError, Error: notStarted, StartedAt: time.Now().UTC(), ExitCode: -1, Evidence: Evidence{Artifacts: []ArtifactReference{}}}
			summary.Receipts = append(summary.Receipts, persistAttempt(receipt, store, nil, nil))
		}
	} else if hasDependencies {
		completed := map[string]Receipt{}
		for _, job := range orderedJobs {
			if runCtx.Err() != nil {
				// A canceled or expired run reports descendants as canceled or
				// timed out, not as blocked by the prerequisite it interrupted.
				receipt := executeJob(runCtx, plan.RunID, job, opts, store, executor)
				completed[job.ID] = receipt
				summary.Receipts = append(summary.Receipts, receipt)
				continue
			}
			blocked := ""
			for _, dependency := range job.DependsOn {
				if completed[dependency].Status != StatusPassed {
					blocked = dependency
					break
				}
			}
			if blocked != "" {
				receipt := Receipt{Version: ReceiptVersion, RunID: plan.RunID, JobID: job.ID, AttemptID: fmt.Sprintf("%s-attempt-%03d", job.ID, 1), Attempt: 1, Spec: job.Spec, Specs: plannedOutcomes(job), Adapter: job.Adapter, Status: StatusError, Error: "blocked by unsuccessful dependency " + blocked, StartedAt: time.Now().UTC(), ExitCode: -1, Evidence: Evidence{Artifacts: []ArtifactReference{}}}
				receipt = persistAttempt(receipt, store, nil, nil)
				completed[job.ID] = receipt
				summary.Receipts = append(summary.Receipts, receipt)
				continue
			}
			receipt := executeJob(runCtx, plan.RunID, job, opts, store, executor)
			completed[job.ID] = receipt
			summary.Receipts = append(summary.Receipts, receipt)
		}
	} else {
		// Queue every reserved job. Cancellation therefore produces terminal
		// canceled receipts for jobs that had not started yet instead of dropping
		// them from the accounting.
		jobs := make(chan Job, len(orderedJobs))
		for _, job := range orderedJobs {
			jobs <- job
		}
		close(jobs)
		receipts := make(chan Receipt, len(plan.Jobs))

		var workers sync.WaitGroup
		for range min(opts.Workers, max(1, len(plan.Jobs))) {
			workers.Add(1)
			go func() {
				defer workers.Done()
				for job := range jobs {
					receipts <- executeJob(runCtx, plan.RunID, job, opts, store, executor)
				}
			}()
		}
		go func() { workers.Wait(); close(receipts) }()
		for receipt := range receipts {
			summary.Receipts = append(summary.Receipts, receipt)
		}
	}

	sort.Slice(summary.Receipts, func(i, j int) bool { return summary.Receipts[i].JobID < summary.Receipts[j].JobID })
	selected := 0
	for _, receipt := range summary.Receipts {
		// What the job's own run showed to be not selected is listed beside
		// the plan's not-selected inputs.
		summary.NotSelected = append(summary.NotSelected, notSelectedSpecs(receipt)...)
		switch receipt.Status {
		case StatusPassed:
			summary.Passed++
		case StatusPartial:
			summary.Partial++
		case StatusFailed:
			summary.Failed++
		case StatusCanceled:
			summary.Canceled++
		case StatusTimedOut:
			summary.TimedOut++
		case StatusError:
			summary.Errors++
		case StatusNotSelected:
			continue
		}
		selected++
		if receipt.Status != StatusPassed {
			summary.Complete = false
		}
	}
	if len(summary.Receipts) != len(plan.Jobs) || selected == 0 {
		summary.Complete = false
	}
	// All reserved jobs have settled. Join the watcher before finalization
	// so a late cancel cannot change the run or follow the terminal event.
	close(stopWatch)
	<-watchDone
	runErr := runCtx.Err()
	summary.FinishedAt = time.Now().UTC()
	summary.DurationMS = summary.FinishedAt.Sub(started).Milliseconds()
	summary.Outcome = classifyRun(summary, runErr != nil || notStarted != "")
	summary.JevUsage = usage.Summary()
	summary.ParallelTimeouts = parallelTimeouts(summary.Receipts, opts.concurrency.peak)
	if opts.passEnvReport != nil {
		summary.PassEnv = opts.passEnvReport.summary()
	}
	summary.ProjectSettings = opts.ProjectSettings
	if provider, ok := opts.Services.(interface{ GoalProviderConfig() GoalProviderConfig }); ok {
		summary.GoalProviderEgress = summarizeGoalEgress(provider.GoalProviderConfig(), summary.Receipts, summary.JevUsage)
	}
	if err := store.Finalize(summary); err != nil {
		summary.Outcome = OutcomeIncomplete
		return summary, err
	}
	_ = store.AppendEvent(ProgressEvent{Type: "run_finished"})
	return summary, runErr
}

func validateCanonicalPlanIdentifiers(plan Plan, maxAttempts int) error {
	for _, job := range plan.Jobs {
		if len(job.ID) > canonicalIdentifierLimit {
			return fmt.Errorf("job ID exceeds canonical identifier limit (%d): %q", canonicalIdentifierLimit, job.ID)
		}
		attemptID := fmt.Sprintf("%s-attempt-%03d", job.ID, maxAttempts)
		if len(attemptID) > canonicalIdentifierLimit {
			return fmt.Errorf("attempt ID exceeds canonical identifier limit (%d) for job %q", canonicalIdentifierLimit, job.ID)
		}
		if len(job.Adapter) > canonicalIdentifierLimit {
			return fmt.Errorf("adapter revision exceeds canonical identifier limit (%d): %q", canonicalIdentifierLimit, job.Adapter)
		}
	}
	return nil
}

func orderJobs(jobs []Job) ([]Job, bool, error) {
	byID := make(map[string]Job, len(jobs))
	hasDependencies := false
	for _, job := range jobs {
		if !validComponent.MatchString(job.ID) {
			return nil, false, fmt.Errorf("planned job has invalid ID %q", job.ID)
		}
		if _, exists := byID[job.ID]; exists {
			return nil, false, fmt.Errorf("duplicate planned job ID %q", job.ID)
		}
		byID[job.ID] = job
		hasDependencies = hasDependencies || len(job.DependsOn) > 0
	}
	for _, job := range jobs {
		for _, dependency := range job.DependsOn {
			if _, ok := byID[dependency]; !ok {
				return nil, false, fmt.Errorf("job %q depends on unknown job %q", job.ID, dependency)
			}
		}
	}
	ordered := make([]Job, 0, len(jobs))
	done := map[string]bool{}
	for len(ordered) < len(jobs) {
		progress := false
		for _, job := range jobs {
			if done[job.ID] {
				continue
			}
			ready := true
			for _, dependency := range job.DependsOn {
				if !done[dependency] {
					ready = false
					break
				}
			}
			if ready {
				ordered = append(ordered, job)
				done[job.ID], progress = true, true
			}
		}
		if !progress {
			return nil, false, fmt.Errorf("planned job dependencies contain a cycle")
		}
	}
	return ordered, hasDependencies, nil
}

func executeJob(parent context.Context, runID string, job Job, opts ExecuteOptions, store Store, executor ProcessExecutor) Receipt {
	var receipt Receipt
	for attempt := 1; attempt <= opts.MaxAttempts; attempt++ {
		receipt = executeAttempt(parent, runID, job, attempt, opts, store, executor)
		// An interrupted goal may already have changed the application. Never
		// replay the entire worker automatically after an uncertain effect.
		if job.Target != "" || receipt.ApprovalRefused || receipt.Status != StatusError || parent.Err() != nil || len(receipt.Goals) > 0 || receipt.GoalFailed || (receipt.AgentProvenance != nil && receipt.AgentProvenance.Status != "matched") || verificationDecided(receipt) {
			break
		}
	}
	return receipt
}

func executeAttempt(parent context.Context, runID string, job Job, attempt int, opts ExecuteOptions, store Store, executor ProcessExecutor) Receipt {
	started := time.Now().UTC()
	receipt := Receipt{
		Target:  job.Target,
		Version: ReceiptVersion, RunID: runID, JobID: job.ID, Spec: job.Spec, Specs: plannedOutcomes(job),
		Attempt: attempt, AttemptID: fmt.Sprintf("%s-attempt-%03d", job.ID, attempt),
		Adapter: job.Adapter, StartedAt: started, ExitCode: -1,
		Evidence:        Evidence{Command: redactArguments(job.Command), Artifacts: []ArtifactReference{}},
		KeepAttachments: opts.KeepAttachments, Approval: opts.Approval,
	}
	if runID == "" || job.ID == "" || len(job.Command) == 0 {
		receipt.Status, receipt.Error = StatusError, "invalid planned job"
		return persistAttempt(receipt, store, nil, nil)
	}
	if parent.Err() != nil {
		receipt.Status, receipt.Error = statusFor(parent.Err()), parent.Err().Error()
		receipt.Termination = terminationFor(parent.Err())
		return persistAttempt(receipt, store, nil, nil)
	}
	opts.concurrency.start()
	defer opts.concurrency.finish()
	_ = store.AppendEvent(ProgressEvent{Type: "attempt_started", JobID: job.ID, AttemptID: receipt.AttemptID})
	// Infrastructure that fails before the worker starts is an error, never a
	// test verdict, and still closes the attempt in the event log.
	infrastructureError := func(reason string) Receipt {
		receipt.Status, receipt.Error = StatusError, reason
		receipt = persistAttempt(receipt, store, nil, nil)
		_ = store.AppendEvent(ProgressEvent{Type: "attempt_finished", JobID: job.ID, AttemptID: receipt.AttemptID, Detail: string(receipt.Status)})
		return receipt
	}

	ctx, cancel := context.WithTimeout(parent, opts.Timeout)
	defer cancel()
	if opts.AgentProvenance != nil {
		unknown := UnknownAgentProvenance()
		receipt.AgentProvenance = &unknown
		actual, err := CaptureAgentProvenanceFor(ctx, job.Spec, *opts.AgentProvenance)
		if err != nil {
			reason := "agent branch/source provenance unavailable; execution refused"
			if graph := (ImportGraphError{}); errors.As(err, &graph) {
				// Our own bounded message: repo-relative paths, never raw Git output.
				reason = "agent branch/source provenance unavailable (" + graph.Error() + "); execution refused"
			}
			return infrastructureError(reason)
		}
		checked := CompareAgentProvenance(*opts.AgentProvenance, actual)
		receipt.AgentProvenance = &checked
		if checked.Status != "matched" {
			return infrastructureError("checkout differs from the agent creation snapshot; execution refused")
		}
	}
	var callerEnv map[string]string
	if opts.PassEnvValues == nil {
		callerEnv = passedEnvironment(opts.PassEnv)
	} else {
		callerEnv = make(map[string]string, len(opts.PassEnv))
		for _, name := range opts.PassEnv {
			if value, ok := opts.PassEnvValues[name]; ok {
				callerEnv[name] = value
			}
		}
	}
	// Keep the plan for the process-start check. The runner adds attempt-owned
	// identities and ephemeral evidence paths to its execution copy.
	plannedJob := job
	job.Env = mergeMaps(job.Env, map[string]string{"CI": "1", "NINELIVES_RUN_ID": runID, "NINELIVES_JOB_ID": job.ID, "NINELIVES_ATTEMPT_ID": receipt.AttemptID})
	if job.Target != "" {
		deadline, _ := ctx.Deadline()
		job.Env["NINELIVES_TARGET_DEADLINE_MS"] = fmt.Sprint(deadline.UnixMilli())
	}
	var service AttemptService
	var credentials []string
	if opts.Services != nil {
		var err error
		service, err = opts.Services.Start(ctx, AttemptIdentity{RunID: runID, JobID: job.ID, AttemptID: receipt.AttemptID, Target: job.Target})
		if err != nil {
			return infrastructureError("goal engine could not start")
		}
		job.Env = mergeMaps(job.Env, service.Environment())
		credentials = opts.Services.CredentialNames()
		withholdEnv(job.Env, credentials)
	}
	// The CLI mode and its worker limits are planned together. Forwarding
	// a caller variable must not opt in or change evidence validation.
	withheld := append([]string{deviceReuseEnv}, credentials...)
	withholdEnv(callerEnv, withheld)
	evidencePath, diagnosticsPath, nativeScratch := "", "", ""
	isolationPath, isolationOutput := "", ""
	if channel, ok := adapterNamed(opts.Adapters, job.Adapter).(EvidenceChannel); ok {
		scratchDir, err := reclaim.New(ctx, reclaim.Evidence)
		if err != nil {
			if service != nil {
				receipt.Goals = service.Close()
			}
			return infrastructureError("engine evidence channel could not be created")
		}
		defer scratchDir.Close()
		directory := scratchDir.Path
		if opts.OmitWorkerDiagnostics && job.Target == "" {
			job.Command = append(job.Command, "--output="+filepath.Join(directory, "playwright-output"))
		}
		if strings.HasPrefix(job.Target, "android:") || strings.HasPrefix(job.Target, "ios:") {
			scratch := filepath.Join(directory, "native")
			if err := os.Mkdir(scratch, 0o700); err != nil {
				if service != nil {
					receipt.Goals = service.Close()
				}
				return infrastructureError("native scratch directory could not be created")
			}
			job.Env["NINELIVES_TARGET_SCRATCH_DIR"] = scratch
			nativeScratch = scratch
			job.Env["PLAYWRIGHT_NO_COPY_PROMPT"] = "1"
			job.Command = append(job.Command, "--output="+filepath.Join(scratch, "playwright-output"))
			// The Android emulator console and the iOS device agent need
			// short Unix socket paths even under a deep attempt directory.
			sockets, err := reclaim.New(ctx, reclaim.NativeSocket)
			if err != nil {
				if service != nil {
					receipt.Goals = service.Close()
				}
				return infrastructureError("native socket directory could not be created")
			}
			defer sockets.Close()
			job.Env[TargetSocketDirEnv] = sockets.Path
		}
		evidencePath = filepath.Join(directory, "events.ndjson")
		job.Env[channel.EvidenceEnv()] = evidencePath
		if diagnostics, ok := channel.(DiagnosticsChannel); ok && diagnostics.DiagnosticsEnv() != "" {
			diagnosticsPath = filepath.Join(directory, "diagnostics.json")
			job.Env[diagnostics.DiagnosticsEnv()] = diagnosticsPath
		}
		// An opted-in native failure capture is taken only when this attempt
		// will keep it: failures listed (--failure-details) and their
		// attachments retained (--keep-attachments). Always set here, so a
		// value from the caller's environment never decides it.
		keeps := "0"
		if nativeScratch != "" && opts.KeepAttachments && diagnosticsPath != "" {
			keeps = "1"
		}
		job.Env[FailureCaptureKeptEnv] = keeps
		if opts.isolation != nil {
			isolationPath, isolationOutput, err = prepareIsolationEvidence(directory, &job, nativeScratch)
			if err != nil {
				if service != nil {
					receipt.Goals = service.Close()
				}
				return infrastructureError("isolation evidence channel could not be created")
			}
		}
	}
	if opts.passEnvReport != nil {
		opts.passEnvReport.observe(callerEnv, job.Env, withheld)
	}
	if opts.BeforeLaunch != nil {
		if err := opts.BeforeLaunch(ctx, plannedJob, callerEnv); err != nil {
			receipt.ApprovalRefused = true
			if service != nil {
				receipt.Goals = service.Close()
			}
			return infrastructureError(err.Error())
		}
	}
	job.Env = mergeMaps(callerEnv, job.Env)
	output := executor.Run(ctx, job, opts.MaxOutputBytes)
	// Whether the attempt was canceled or ran out of time is decided by the
	// moment its worker stopped. Releasing what the worker left behind can
	// take long enough to cross the deadline, and must not turn an attempt
	// that finished in time into a timeout or skip validating its report.
	stopped := ctx.Err()
	if service != nil {
		receipt.Goals = service.Close()
	}
	// The worker's process tree has stopped, whether it finished, was
	// canceled, timed out or died. Release what it registered outside that
	// tree before the scratch that records it is removed.
	if reclaimer, ok := adapterNamed(opts.Adapters, job.Adapter).(TargetReclaimer); ok && nativeScratch != "" {
		receipt.TargetCleanup = reclaimer.ReclaimTarget(nativeScratch, job.Env)
	}
	if evidencePath != "" {
		// Worker stdout is ordinary process output here; only the private
		// channel is validated and persisted as the evidence stream.
		output.Stdout, output.StdoutTruncated = readEvidence(evidencePath, opts.MaxOutputBytes)
	}
	receipt.Executed, receipt.ExitCode = output.Executed, output.ExitCode
	// Keep actual cleanup attempts as local evidence even when the leader
	// exited normally before its owned descendants were reaped.
	receipt.Termination = output.Termination
	omitStartupErrors := opts.OmitWorkerDiagnostics || opts.OmitWorkerStartupErrors
	if stopped != nil {
		receipt.Status, receipt.Error = statusFor(stopped), stopped.Error()
		if len(job.Specs) > 0 && receipt.Status == StatusTimedOut && parent.Err() == nil {
			receipt.Error += fmt.Sprintf("; the %s timeout bounds the whole group of %d specs", opts.Timeout, len(job.Specs))
		}
		if receipt.Termination == nil {
			receipt.Termination = terminationFor(stopped)
		}
	} else if output.Err != nil && output.ExitCode < 0 {
		receipt.Status, receipt.Error = StatusError, "worker process failed to start"
		if !omitStartupErrors {
			receipt.Error = output.Err.Error()
		}
	}

	// failedTests is the engine's own account of the failed tests, kept for
	// the failure summary only when the evidence validated.
	var failedTests []FailedTestSummary
	var tests []TestOutcome
	if receipt.Status == "" {
		adapter := adapterNamed(opts.Adapters, job.Adapter)
		if adapter == nil {
			receipt.Status, receipt.Error = StatusError, "planned adapter is not registered"
		} else {
			var validation Validation
			var validationErr error
			if len(job.Specs) > 0 {
				if grouper, ok := adapter.(GroupAdapter); ok {
					validation, validationErr = grouper.ValidateGroup(output.Stdout, plannedJob)
				} else {
					validationErr = errors.New("this adapter cannot attribute a grouped report")
				}
				if output.StdoutTruncated {
					validation = Validation{}
					validationErr = errors.New("structured report exceeded capture limit; raise --max-output-bytes for a group this large")
				}
				if validationErr == nil {
					validationErr = validateSpecOutcomes(plannedJob, validation)
				}
				if len(validation.Specs) > 0 {
					receipt.Specs = validation.Specs
				}
			} else if bound, ok := adapter.(AttemptValidator); ok {
				validation, validationErr = bound.ValidateAttempt(output.Stdout, AttemptIdentity{RunID: runID, JobID: job.ID, AttemptID: receipt.AttemptID, Target: job.Target})
				if output.StdoutTruncated {
					validationErr = fmt.Errorf("engine protocol output exceeded capture limit")
				}
			} else {
				validation, validationErr = adapter.Validate(output.Stdout)
				// A truncated report never validates, even when the prefix
				// happens to parse; name the limit rather than a parse error.
				if output.StdoutTruncated {
					validationErr = fmt.Errorf("structured report exceeded capture limit")
				}
			}
			// A runner that exits before writing its report, such as Playwright
			// with an unknown --project or a broken config, says why on stderr.
			if validationErr != nil && len(output.Stdout) == 0 && receipt.ExitCode != 0 {
				// Fixed text, so it is kept where worker output is omitted.
				if reason := missingRuntime(receipt.ExitCode, output.Stderr); reason != "" {
					validationErr = errors.New(reason)
				} else if reason := runnerErrorLine(output.Stderr); reason != "" && !omitStartupErrors {
					validationErr = fmt.Errorf("%w; the test runner reported: %s", validationErr, reason)
				}
			}
			if validationErr != nil && job.Selection != "" && strings.Contains(validationErr.Error(), "found no tests") {
				validationErr = fmt.Errorf("%w; the test selection (%s) may match none of its tests", validationErr, job.Selection)
			}
			var noTests NoTestsInSpecError
			if validationErr != nil && job.Changed && !job.TestFiltered && errors.As(validationErr, &noTests) {
				// --changed-since chose the spec, but the config or its projects
				// select no test in it, and nothing failed to load. That is a
				// selection fact, not a failure to run (#385). A title filter
				// that matches nothing stays an error: it is never green.
				receipt.Status, receipt.Error, receipt.Validation = StatusNotSelected, validationErr.Error(), "no test in the changed spec is selected"
			} else if validationErr != nil {
				receipt.Status, receipt.Error, receipt.Validation = StatusError, validationErr.Error(), invalidReport
			} else if err := validateDeviceMode(plannedJob.Env[deviceReuseEnv], validation); err != nil {
				receipt.Status, receipt.Error, receipt.Validation = StatusError, err.Error(), invalidReport
			} else if err := validateValidation(validation); err != nil {
				receipt.Status, receipt.Error, receipt.Validation = StatusError, err.Error(), invalidReport
			} else {
				receipt.Validated = true
				if !opts.OmitWorkerDiagnostics {
					receipt.BrowserOrigins = validation.BrowserOrigins
				}
				receipt.FailureCount = validation.FailureCount
				receipt.GoalFailed = validation.GoalFailed
				receipt.NonGoalFailureCount = validation.NonGoalFailureCount
				receipt.ExecutedTests = validation.ExecutedTests
				receipt.SkippedTests = validation.SkippedTests
				receipt.PartialTests = validation.PartialTests
				receipt.FlakyTests = validation.FlakyTests
				receipt.VerifiedAssertions = validation.VerifiedAssertions
				receipt.TargetAssertions = validation.TargetAssertions
				receipt.AndroidRuntimes = validation.AndroidRuntimes
				receipt.IOSRuntimes = validation.IOSRuntimes
				receipt.TargetSetup = validation.TargetSetup
				receipt.TargetDiagnostics = validation.TargetDiagnostics
				receipt.TargetLayers = validation.TargetLayers
				receipt.AssertionCoverage = validation.AssertionCoverage
				receipt.ReportedAssertions = validation.ReportedAssertions
				receipt.PassedWithoutAssertions = validation.PassedWithoutAssertions
				receipt.RuntimeExpectedFailures = validation.RuntimeExpectedFailures
				receipt.SkippedAfterAssertions = validation.SkippedAfterAssertions
				receipt.Validation = validation.Description
				failedTests, tests = validation.FailedTests, validation.Tests
				if receipt.Executed && receipt.ExitCode == 0 && validation.FailureCount == 0 {
					receipt.Status = StatusPassed
				} else if receipt.ExitCode != 0 && validation.FailureCount == 0 {
					receipt.Status = StatusError
					receipt.Error = fmt.Sprintf("test process exited %d without a reported test failure", receipt.ExitCode)
				} else {
					receipt.Status = StatusFailed
				}
				settleSpecs(&receipt)
			}
			if !receipt.Validated {
				receipt.Specs = withoutOutcomes(receipt.Specs)
			}
		}
	}
	receipt.Evidence.StdoutTruncated = output.StdoutTruncated
	if receipt.Status == StatusPassed {
		for _, goal := range receipt.Goals {
			if goal.Status != "completed" {
				receipt.Status, receipt.Error = StatusFailed, "goal did not complete; see bounded goal receipt"
				receipt.GoalFailed = true
				break
			}
		}
	}
	if receipt.GoalFailed && receipt.Status == StatusPassed {
		receipt.Status, receipt.Error = StatusFailed, "goal invocation failed; see bounded goal evidence"
	}
	receipt.Evidence.StderrTruncated = output.StderrTruncated
	if opts.AgentProvenance != nil {
		actual, err := CaptureAgentProvenanceFor(parent, job.Spec, *opts.AgentProvenance)
		if err != nil {
			unknown := UnknownAgentProvenance()
			unknown.Expected, unknown.Before = receipt.AgentProvenance.Expected, receipt.AgentProvenance.Before
			receipt.AgentProvenance = &unknown
		} else {
			checked := CompareAgentProvenance(*opts.AgentProvenance, actual)
			receipt.AgentProvenance.After = &actual
			receipt.AgentProvenance.Status = checked.Status
			receipt.AgentProvenance.Branch, receipt.AgentProvenance.Commit = checked.Branch, checked.Commit
			receipt.AgentProvenance.Source, receipt.AgentProvenance.Repository = checked.Source, checked.Repository
			receipt.AgentProvenance.Dependencies, receipt.AgentProvenance.DependencyChanges = checked.Dependencies, checked.DependencyChanges
		}
		if receipt.AgentProvenance.Status != "matched" {
			receipt.Validated = false
			if receipt.Status != StatusCanceled && receipt.Status != StatusTimedOut {
				receipt.Status = StatusError
			}
			receipt.Error = "agent creation provenance changed or became unavailable during execution"
		}
	}
	// Independent checks run last among the things that decide the status:
	// the worker's tree has stopped, its evidence is validated or not, and
	// provenance has been rechecked. They use the run's context, not the
	// attempt's, so an attempt that finished in time is still checked.
	if opts.Verifier != nil {
		receipt = applyVerification(parent, receipt, opts.Verifier)
	}
	// Per-test details come from the framework's own report: the evidence
	// itself, or a separate diagnostics report beside an engine stream.
	detailReport := output.Stdout
	var detailReportTruncated bool
	if diagnosticsPath != "" {
		detailReport, detailReportTruncated = readEvidence(diagnosticsPath, opts.MaxOutputBytes)
		if reporter, ok := adapterNamed(opts.Adapters, job.Adapter).(PartialTestsReporter); ok && receipt.Validated && !detailReportTruncated && len(detailReport) > 0 {
			receipt.PartialTests = reporter.PartialTests(detailReport, receipt)
		}
	} else if _, engine := adapterNamed(opts.Adapters, job.Adapter).(DiagnosticsChannel); engine {
		detailReport = nil // an engine stream carries no titles or annotations
	}
	if opts.OmitWorkerDiagnostics {
		detailReport = nil
	}
	if reporter, ok := adapterNamed(opts.Adapters, job.Adapter).(AnnotationReporter); ok && receipt.Validated && detailReport != nil {
		receipt.Annotations, receipt.AnnotationsTruncated = reporter.Annotations(detailReport)
	}
	if reporter, ok := adapterNamed(opts.Adapters, job.Adapter).(FailureReporter); ok && receipt.Validated && receipt.FailureCount > 0 && detailReport != nil {
		// A native target's attachments, such as an opted-in failure capture,
		// are in its private scratch: reported only to be retained.
		nativeOutput := ""
		if nativeScratch != "" && opts.KeepAttachments {
			nativeOutput = filepath.Join(nativeScratch, "playwright-output")
		}
		if within, ok := reporter.(AttachmentRootReporter); ok && nativeOutput != "" {
			receipt.Failures = within.FailuresWithin(detailReport, job.WorkDir, []string{nativeOutput})
			// Only the capture's own two files leave that output: a trace,
			// error context, video or screenshot there can embed screen
			// content unredacted and is deleted with the scratch.
			keepNativeCaptures(receipt.Failures, nativeOutput)
		} else if within, ok := reporter.(AttachmentRootReporter); ok && isolationOutput != "" && opts.KeepAttachments {
			receipt.Failures = within.FailuresWithin(detailReport, job.WorkDir, []string{isolationOutput})
		} else {
			receipt.Failures = reporter.Failures(detailReport, job.WorkDir)
		}
		if len(job.Specs) > 0 {
			specs := NewSpecIndex(job.Specs)
			for index := range receipt.Failures {
				failure := &receipt.Failures[index]
				if spec, ok := specs.Lookup(failure.SourceFile); ok {
					failure.Spec = spec
				} else {
					failure.Spec = failure.SourceFile
				}
			}
		}
		if opts.KeepAttachments {
			retainAttachments(filepath.Join(opts.ReceiptDir, runID, job.ID, receipt.AttemptID, "attachments"), receipt.Failures)
		}
		if nativeOutput != "" {
			dropScratchReferences(receipt.Failures, nativeOutput)
		}
		if isolationOutput != "" {
			dropScratchReferences(receipt.Failures, isolationOutput)
		}
		for _, failure := range receipt.Failures {
			receipt.FailureAttachments += len(failure.Attachments)
			for _, attachment := range failure.Attachments {
				if attachment.Retained {
					receipt.RetainedAttachments++
				}
			}
		}
	}
	// The test list belongs to validated evidence only: an attempt whose
	// validation was withdrawn above reports no test outcomes.
	if receipt.Validated && len(tests) > 0 {
		if reporter, ok := adapterNamed(opts.Adapters, job.Adapter).(TestDetailsReporter); ok && !detailReportTruncated && detailReport != nil {
			tests = withTestDetails(tests, reporter.TestDetails(detailReport))
		}
		receipt.Tests, receipt.TestsTruncated = boundTestOutcomes(tests)
	}
	if !receipt.Validated && nativeScratch != "" && plannedJob.Env[deviceReuseEnv] != "" {
		if manifest, ok := adapterNamed(opts.Adapters, job.Adapter).(NativeManifest); ok {
			receipt.IncompleteFlows = manifest.NativeTestIDs(output.Stdout, AttemptIdentity{RunID: runID, JobID: job.ID, AttemptID: receipt.AttemptID, Target: job.Target})
		}
	}
	if sanitizer, ok := adapterNamed(opts.Adapters, job.Adapter).(EvidenceSanitizer); ok {
		output.Stdout, output.Stderr = sanitizer.SanitizeEvidence(output.Stdout, output.Stderr, receipt.Validated)
	}
	for _, cleanup := range receipt.TargetCleanup {
		if cleanup.Outcome != "removed" && cleanup.Outcome != "absent" {
			// The resource may still exist. Keep a cancellation, timeout or
			// proven failure as it is, but never report such an attempt passed
			// or merely not selected.
			if receipt.Status == StatusPassed || receipt.Status == StatusNotSelected {
				receipt.Status = StatusError
			}
			receipt.Error = joinError(receipt.Error, "an owned native target could not be confirmed removed")
			break
		}
	}
	if !receipt.Validated {
		receipt.PartialTests = 0
	}
	if receipt.Status == StatusPassed && receipt.PartialTests > 0 {
		receipt.Status = StatusPartial
	}
	receipt.FailureSummary = summarizeFailure(receipt, failedTests)
	if opts.OmitWorkerDiagnostics {
		receipt = receipt.WithoutDiagnostics()
	}
	receipt = persistAttempt(receipt, store, output.Stdout, output.Stderr)
	if isolationPath != "" {
		opts.isolation.record(isolationPath, opts.MaxOutputBytes, receipt)
	}
	_ = store.AppendEvent(ProgressEvent{Type: "attempt_finished", JobID: job.ID, AttemptID: receipt.AttemptID, Detail: string(receipt.Status)})
	return receipt
}

var runnerEscape = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

var unsupportedNode = regexp.MustCompile(`(?m)^You are running Node\.js (\d{1,3}\.\d{1,3}\.\d{1,3})\.\s*$`)

// The start of env's own complaint about node, which GNU, BSD and BusyBox word
// and quote differently and GNU translates.
var nodeNotFound = regexp.MustCompile(`^(?:/usr/bin/)?env: [^\n]{0,40}\bnode\b`)

const nodeRepair = "Install Node 24 LTS, then restart your terminal and MCP host."

// missingRuntime names the repair when the runner ended before it could write
// evidence because Node is absent or too old, or is "". It reads the message
// of env(1), which starts Playwright's own launcher, or of Playwright's check
// of the Node version; anything else a runner prints keeps its own report.
func missingRuntime(exitCode int, stderr []byte) string {
	text := runnerEscape.ReplaceAllString(string(stderr), "")
	if match := unsupportedNode.FindStringSubmatch(text); match != nil && strings.Contains(text, "Playwright requires Node.js") {
		return "Node " + match[1] + " is too old for the installed Playwright. " + nodeRepair
	}
	if exitCode == 127 && nodeNotFound.MatchString(text) {
		return "Node is missing from PATH. " + nodeRepair
	}
	return ""
}

// runnerErrorLine is the first `Error:` line a test runner printed, redacted
// and at most 300 bytes, or "".
func runnerErrorLine(stderr []byte) string {
	for _, line := range strings.Split(string(stderr), "\n") {
		line = strings.TrimSpace(runnerEscape.ReplaceAllString(line, ""))
		if !strings.HasPrefix(line, "Error: ") {
			continue
		}
		line = RedactText(line)
		if len(line) > 300 {
			cut := 300
			for cut > 0 && !utf8.RuneStart(line[cut]) {
				cut--
			}
			line = line[:cut] + "…"
		}
		return line
	}
	return ""
}

// classifyRun separates a run that proved a failure from one that proved
// nothing. Only validated receipts count, and every planned job must have one.
// A failure must be a reported test failure in a test whose goals completed:
// a goal that did not complete (policy, budget, provider) shows that test
// could not exercise the behavior, not that the behavior is broken, so its
// failure is attributed to the goal. Other tests in the same file still count,
// so one failed goal does not hide a proven defect beside it. A goal failure
// the evidence cannot attribute to a test keeps the receipt incomplete.
// An independent check the engine contradicted is also a proven failure, but
// only for an attempt whose own evidence passed: there the mismatch is
// demonstrated by the engine itself. A passed receipt with a check that is
// not verified is never a pass.
func classifyRun(summary RunSummary, interrupted bool) RunOutcome {
	if interrupted || summary.SkippedInputs > 0 || len(summary.Receipts) != summary.PlannedJobs {
		return OutcomeIncomplete
	}
	outcome := OutcomePassed
	partial := false
	selected := 0
	for _, receipt := range summary.Receipts {
		// Only a job --changed-since chose ends not_selected: its run found
		// no test selected in the spec and nothing that failed to load.
		if receipt.Status == StatusNotSelected {
			continue
		}
		selected++
		failures := receipt.FailureCount
		if receipt.GoalFailed {
			failures = receipt.NonGoalFailureCount
		}
		switch {
		case !receipt.Validated:
			return OutcomeIncomplete
		case receipt.UnaccountedSpecs() > 0:
			// Failures elsewhere in the group do not stand for a requested
			// spec that has no outcome.
			return OutcomeIncomplete
		case receipt.Status == StatusFailed && (failures > 0 || contradictedPass(receipt)):
			outcome = OutcomeFailed
		case receipt.Status == StatusPartial && verificationsHold(receipt):
			partial = true
		case receipt.Status == StatusPassed && !verificationsHold(receipt):
			return OutcomeIncomplete
		case receipt.Status != StatusPassed:
			return OutcomeIncomplete
		}
	}
	// Nothing selected proves nothing. Only a --changed-since run that asked
	// for it with --allow-empty says so with its own outcome.
	if selected == 0 {
		if summary.AllowEmpty {
			return OutcomeEmpty
		}
		return OutcomeIncomplete
	}
	if partial && outcome == OutcomePassed {
		return OutcomeIncomplete
	}
	return outcome
}

func validateValidation(validation Validation) error {
	if validation.ExecutedTests <= 0 {
		return errors.New("structured report contains no executed tests")
	}
	if validation.FailureCount < 0 || validation.SkippedTests < 0 || validation.FailureCount > validation.ExecutedTests || validation.NonGoalFailureCount < 0 || validation.NonGoalFailureCount > validation.FailureCount || validation.FlakyTests < 0 || validation.FlakyTests > validation.ExecutedTests-validation.FailureCount {
		return errors.New("structured report has inconsistent test counts")
	}
	if validation.PartialTests < 0 || validation.PartialTests > validation.ExecutedTests-validation.FailureCount {
		return errors.New("structured report has inconsistent partial test count")
	}
	if validation.ExecutedTests > int(^uint(0)>>1)-validation.SkippedTests {
		return errors.New("structured report test counts overflow")
	}
	if validation.VerifiedAssertions < 0 {
		return errors.New("structured report has negative verified assertions")
	}
	if validation.TargetAssertions < 0 {
		return errors.New("structured report has negative target assertions")
	}
	if validation.ReportedAssertions < 0 || validation.PassedWithoutAssertions < 0 || validation.PassedWithoutAssertions > validation.ExecutedTests {
		return errors.New("structured report has inconsistent reported assertion counts")
	}
	if validation.RuntimeExpectedFailures < 0 || validation.RuntimeExpectedFailures > validation.ExecutedTests || validation.SkippedAfterAssertions < 0 || validation.SkippedAfterAssertions > validation.SkippedTests {
		return errors.New("structured report has inconsistent relabeled test counts")
	}
	if len(validation.FailedTests) > validation.FailureCount || len(validation.FailedTests) > MaxFailureSummaryTests {
		return errors.New("structured report describes more failed tests than it failed")
	}
	for _, test := range validation.FailedTests {
		if err := test.Validate(); err != nil {
			return errors.New("structured report has a malformed failed test summary")
		}
	}
	// An adapter that lists its tests lists every one: the list is what
	// per-test reports are built from, so it must agree with the counts.
	if len(validation.Tests) > 0 {
		counts := map[string]int{}
		for _, test := range validation.Tests {
			if err := test.Validate(); err != nil {
				return errors.New("structured report has a malformed test outcome")
			}
			counts[test.Status]++
		}
		if counts[TestFailed] != validation.FailureCount || counts[TestFlaky] != validation.FlakyTests || counts[TestSkipped] != validation.SkippedTests ||
			len(validation.Tests) != validation.ExecutedTests+validation.SkippedTests {
			return errors.New("structured report lists test outcomes that disagree with its counts")
		}
	}
	return nil
}

// WithoutDiagnostics returns the receipt without the text its tests chose:
// titles, annotations, failure messages and visited origins. Outcomes, counts
// and test digests stay. The receipt itself is not changed.
func (receipt Receipt) WithoutDiagnostics() Receipt {
	receipt.Tests = slices.Clone(receipt.Tests)
	for index := range receipt.Tests {
		receipt.Tests[index].Title = ""
	}
	receipt.Annotations, receipt.AnnotationsTruncated = nil, false
	receipt.Failures, receipt.BrowserOrigins = nil, nil
	return receipt
}

// withTestDetails attaches diagnostics by digest, preserving the validated
// outcomes and counts.
func withTestDetails(tests []TestOutcome, details map[string]TestDetails) []TestOutcome {
	if len(details) == 0 {
		return tests
	}
	enriched := slices.Clone(tests)
	for index, test := range enriched {
		if detail, ok := details[test.TestID]; ok && test.TestID != "" {
			enriched[index].Title = TestTitle(detail.Title)
			if detail.DurationMS > 0 && detail.DurationMS <= MaxTestDurationMS {
				enriched[index].DurationMS = detail.DurationMS
			}
		}
	}
	return enriched
}

// statusFor distinguishes a per-job or run-wide deadline from a user
// cancellation, including for queued jobs that never started.
func statusFor(err error) ReceiptStatus {
	if errors.Is(err, context.DeadlineExceeded) {
		return StatusTimedOut
	}
	return StatusCanceled
}

func terminationFor(err error) *Termination {
	if errors.Is(err, context.DeadlineExceeded) {
		return &Termination{Kind: "timeout", Detail: err.Error()}
	}
	return &Termination{Kind: "canceled", Detail: err.Error()}
}

func persistAttempt(receipt Receipt, store Store, stdout, stderr []byte) Receipt {
	receipt.FinishedAt = time.Now().UTC()
	receipt.DurationMS = receipt.FinishedAt.Sub(receipt.StartedAt).Milliseconds()
	receipt.Specs = closeSpecs(receipt)
	// Every receipt that did not pass says why, including attempts that
	// never started; the main path has already added its evidence's tests.
	if receipt.FailureSummary == nil {
		receipt.FailureSummary = summarizeFailure(receipt, nil)
	}
	persisted, err := store.PersistAttempt(receipt, stdout, stderr)
	if err != nil {
		receipt.Error = joinError(receipt.Error, "could not persist attempt: "+err.Error())
		receipt.Status = StatusError
		receipt.Specs = withdrawPasses(receipt.Specs, receipt.Error)
		receipt.FailureSummary = withStop(receipt.FailureSummary, StopInfrastructure)
		return receipt
	}
	if persisted.RunID != receipt.RunID || persisted.JobID != receipt.JobID || persisted.AttemptID != receipt.AttemptID || persisted.Attempt != receipt.Attempt {
		receipt.Status = StatusError
		receipt.Error = joinError(receipt.Error, "store returned a receipt with an unreserved identity")
		receipt.Specs = withdrawPasses(receipt.Specs, receipt.Error)
		receipt.FailureSummary = withStop(receipt.FailureSummary, StopInfrastructure)
		return receipt
	}
	return persisted
}

func joinError(left, right string) string {
	if left == "" {
		return right
	}
	return left + "; " + right
}

// localProcessExecutor runs a job's command. With live set it also tees the
// worker's streams into the run's live output view.
type localProcessExecutor struct{ live *liveSink }

func (executor localProcessExecutor) Run(ctx context.Context, job Job, outputLimit int) ProcessOutput {
	result := ProcessOutput{ExitCode: -1}
	command := exec.Command(job.Command[0], job.Command[1:]...)
	command.Dir = job.WorkDir
	command.Env = controlledEnvironment(os.Environ(), job.Env)
	stdout, stderr := newLimitedBuffer(outputLimit), newLimitedBuffer(outputLimit)
	command.Stdout, command.Stderr = stdout, stderr
	if executor.live != nil {
		// The live writers never fail and never block, so the captured
		// buffers and the command's result are the same as without them.
		live := executor.live.startAttempt(job.ID)
		command.Stdout, command.Stderr = io.MultiWriter(stdout, live.Stdout()), io.MultiWriter(stderr, live.Stderr())
		defer live.close()
	}
	err, termination := startAndWait(ctx, command)
	result.Executed = command.Process != nil
	result.Stdout, result.Stderr = stdout.Bytes(), stderr.Bytes()
	result.StdoutTruncated, result.StderrTruncated = stdout.truncated, stderr.truncated
	result.Err = err
	result.Termination = termination
	if err == nil {
		result.ExitCode = 0
	} else {
		var exitError *exec.ExitError
		if errors.As(err, &exitError) {
			result.ExitCode = exitError.ExitCode()
		}
	}
	return result
}

// Names compare case-insensitively, as Windows treats them.
func withholdEnv(env map[string]string, names []string) {
	for key := range env {
		if matchesEnvName(key, names) {
			delete(env, key)
		}
	}
}

// readEvidence returns at most limit bytes of a regular evidence file. A
// missing, non-regular or oversized channel yields output that cannot validate.
func readEvidence(path string, limit int) ([]byte, bool) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, false
	}
	if len(raw) > limit {
		return raw[:limit], true
	}
	return raw, false
}

func mergeMaps(inputs ...map[string]string) map[string]string {
	result := map[string]string{}
	for _, input := range inputs {
		for key, value := range input {
			result[key] = value
		}
	}
	return result
}

type limitedBuffer struct {
	data      []byte
	truncated bool
	limit     int
}

func newLimitedBuffer(limit int) *limitedBuffer { return &limitedBuffer{limit: limit} }

func (buffer *limitedBuffer) Write(payload []byte) (int, error) {
	originalLength := len(payload)
	remaining := buffer.limit - len(buffer.data)
	if remaining > 0 {
		if len(payload) > remaining {
			payload, buffer.truncated = payload[:remaining], true
		}
		buffer.data = append(buffer.data, payload...)
	} else if len(payload) > 0 {
		buffer.truncated = true
	}
	return originalLength, nil
}

func (buffer *limitedBuffer) Bytes() []byte { return buffer.data }

// inheritedEnvironment is what a browser test runner needs to start, find its
// browsers, render, and reach the network. Application settings and
// credentials (BASE_URL, TEST_PASSWORD, ...) are not inherited implicitly;
// callers name them with ExecuteOptions.PassEnv (`9l run --pass-env NAME`).
var inheritedEnvironment = map[string]bool{
	"HOME": true, "PATH": true, "TMPDIR": true, "TEMP": true, "TMP": true,
	"USERPROFILE": true, "LOCALAPPDATA": true, "APPDATA": true,
	"SYSTEMROOT": true, "WINDIR": true, "COMSPEC": true, "PATHEXT": true,
	"USER": true, "LOGNAME": true, "SHELL": true, "TERM": true, "TZ": true,
	"LANG": true, "LANGUAGE": true,
	"DISPLAY": true, "WAYLAND_DISPLAY": true, "XAUTHORITY": true,
	"PLAYWRIGHT_BROWSERS_PATH": true,
	"HTTP_PROXY":               true, "HTTPS_PROXY": true, "NO_PROXY": true, "ALL_PROXY": true,
	"NODE_EXTRA_CA_CERTS": true, "SSL_CERT_FILE": true, "SSL_CERT_DIR": true,
}

var inheritedEnvironmentPrefixes = []string{"LC_", "XDG_"}

func inherited(key string) bool {
	// Proxy variables are conventionally lower-case on Unix; Windows variable
	// names are case-insensitive (Path, SystemRoot).
	upper := strings.ToUpper(key)
	if upper != key && runtime.GOOS != "windows" && !strings.HasSuffix(upper, "_PROXY") {
		return false
	}
	if inheritedEnvironment[upper] {
		return true
	}
	for _, prefix := range inheritedEnvironmentPrefixes {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	return false
}

// InheritedByWorkers reports whether test processes receive the named
// variable from the caller's environment without --pass-env.
func InheritedByWorkers(name string) bool { return inherited(name) }

// passedEnvironment reads the variables a caller explicitly forwarded. Values
// stay in memory; Job.Env is never persisted in the plan or receipts.
func passedEnvironment(names []string) map[string]string {
	values := map[string]string{}
	for _, name := range names {
		if value, ok := os.LookupEnv(name); ok {
			values[name] = value
		}
	}
	return values
}

func controlledEnvironment(base []string, overlays ...map[string]string) []string {
	values := map[string]string{}
	for _, item := range base {
		if key, value, ok := strings.Cut(item, "="); ok && key != "" && inherited(key) {
			values[key] = value
		}
	}
	for _, overlay := range overlays {
		for key, value := range overlay {
			values[key] = value
		}
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]string, 0, len(keys))
	for _, key := range keys {
		result = append(result, key+"="+values[key])
	}
	return result
}
