package localenv

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/adapters/playwright"
	"github.com/Quality-Max/9lives-runner/internal/appenv"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

type smokeRequest struct {
	spec, config string // absolute
	values       map[string]string
	timeout      time.Duration
	receipts     string // scratch directory
	output       io.Writer
}

// smokeRunner runs the recipe's smoke once with the ordinary runner.
type smokeRunner func(context.Context, smokeRequest) (runner.RunSummary, error)

func playwrightSmoke(ctx context.Context, request smokeRequest) (runner.RunSummary, error) {
	const outputBytes = 4 << 20
	adapters, retries := []runner.Adapter{playwright.New()}, 0
	plan, err := runner.BuildPlan([]string{request.spec}, runner.PlanOptions{
		MaxJobs: 1, MaxParallel: 1, MaxAttempts: 1, MaxOutputBytes: outputBytes, Adapters: adapters, Config: request.config, Retries: &retries,
	})
	if err != nil || len(plan.Jobs) != 1 {
		return runner.RunSummary{}, errors.New("the smoke spec is not in an installed Playwright project")
	}
	names := slices.Sorted(maps.Keys(request.values))
	return runner.Execute(ctx, plan, runner.ExecuteOptions{
		Workers: 1, Timeout: request.timeout, MaxAttempts: 1, MaxOutputBytes: outputBytes, Adapters: adapters,
		PassEnv: names, PassEnvValues: request.values, ReceiptDir: request.receipts, LiveOutput: request.output,
		// Test messages can hold page content or a filled-in password.
		OmitWorkerDiagnostics: true, OmitWorkerStartupErrors: true,
	})
}

// runSmoke keeps the run result, without worker diagnostics, beside the
// record and returns the evidence that points at it.
func (s *session) runSmoke(ctx context.Context) (appenv.SmokeEvidence, error) {
	smoke := s.source.recipe.Smoke
	scratch, err := s.engine.scratchPath(ctx)
	if err != nil {
		return appenv.SmokeEvidence{}, err
	}
	absolute := func(path string) string { return filepath.Join(s.source.top, filepath.FromSlash(path)) }
	request := smokeRequest{
		spec: absolute(smoke.Spec), config: absolute(smoke.Config), values: s.values(smoke.Environment),
		timeout: time.Duration(smoke.TimeoutSeconds) * time.Second, receipts: filepath.Join(scratch, "smoke"),
	}
	if s.engine.options.Output != nil {
		request.output = &secretWriter{s.engine.options.Output, s.secretValues()}
	}
	summary, err := s.engine.smoke(ctx, request)
	if ctx.Err() != nil {
		return appenv.SmokeEvidence{}, context.Cause(ctx)
	}
	if err != nil || summary.Outcome != runner.OutcomePassed || !summary.Complete || len(summary.Receipts) != 1 || summary.Receipts[0].ExecutedTests < 1 {
		return appenv.SmokeEvidence{}, failure{appenv.ReasonSmokeFailed, "the smoke did not pass with an executed test"}
	}
	// The smoke ran from the checkout. Its files must still be the approved
	// ones, or something else may have run.
	current, err := s.engine.capture(ctx, s.source.source)
	if err != nil || current.inputs.Commit != s.source.inputs.Commit || current.inputs.Recipe != s.source.inputs.Recipe || !slices.Equal(current.inputs.Files, s.source.inputs.Files) {
		return appenv.SmokeEvidence{}, failure{appenv.ReasonSmokeFailed, "the approved smoke files changed while it ran"}
	}
	raw, err := json.Marshal(summary)
	if err != nil {
		return appenv.SmokeEvidence{}, err
	}
	digest := sha256.Sum256(raw)
	name := "smoke-" + hex.EncodeToString(digest[:]) + ".json"
	if err := writeFile(s.entry.root, name, raw); err != nil {
		return appenv.SmokeEvidence{}, err
	}
	return appenv.SmokeEvidence{
		RunID: summary.RunID, ReceiptSHA256: hex.EncodeToString(digest[:]), Outcome: string(summary.Outcome), ExecutedTests: summary.Receipts[0].ExecutedTests,
	}, nil
}

// secretWriter removes exact secret values from the runner's live lines,
// which the runner already redacts by shape and writes whole.
type secretWriter struct {
	out     io.Writer
	secrets []string
}

func (w *secretWriter) Write(p []byte) (int, error) {
	line := &tail{limit: len(p) + 1, data: p}
	if _, err := io.WriteString(w.out, line.redacted(w.secrets)); err != nil {
		return 0, err
	}
	return len(p), nil
}
