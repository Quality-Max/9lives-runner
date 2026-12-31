package localenv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/appenv"
	"github.com/Quality-Max/9lives-runner/internal/contracttest"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

const smokeReport = `{"stats":{"duration":5},"suites":[{"title":"signed-in.spec.ts","specs":[
	{"title":"a seeded shopper signs in","tests":[{"status":"expected","expectedStatus":"passed","results":[{"status":"passed","duration":40}]}]}]}]}`

// stubbed gives the shop a Playwright binary that records that it ran and
// writes the report. Planning, launch and evidence are the runner's own.
func stubbed(t *testing.T, engine *Engine, source Source) (launched func() bool) {
	t.Helper()
	bin, outside := filepath.Join(source.Workspace, "node_modules", ".bin"), t.TempDir()
	marker, report := filepath.Join(outside, "launched"), filepath.Join(outside, "report.json")
	script := "#!/bin/sh\n: > '" + marker + "'\ncat '" + report + "' > \"$PLAYWRIGHT_JSON_OUTPUT_FILE\"\n"
	if err := errors.Join(os.MkdirAll(bin, 0o755), os.WriteFile(report, []byte(smokeReport), 0o644), os.WriteFile(filepath.Join(bin, "playwright"), []byte(script), 0o755)); err != nil {
		t.Fatal(err)
	}
	engine.plan, engine.smoke = planPlaywright, playwrightSmoke
	return func() bool { _, err := os.Stat(marker); return err == nil }
}

// stub replaces the script of the Playwright binary.
func stub(t *testing.T, source Source, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(source.Workspace, "node_modules", ".bin", "playwright"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func refusedSmoke(t *testing.T, engine *Engine, d *daemon, source Source) {
	t.Helper()
	environment, err := engine.Start(context.Background(), source, "")
	if err == nil || environment.State != appenv.StateStopped || environment.Reason != appenv.ReasonSmokeFailed || environment.Readiness != nil || ownedCount(d) != 0 {
		t.Fatalf("state=%s reason=%s err=%v", environment.State, environment.Reason, err)
	}
}

// The smoke's result comes from the ordinary runner. One contradiction
// anywhere in a genuine result is enough to refuse it.
func TestSmokeEvidenceMustProveThePass(t *testing.T) {
	t.Parallel()
	engine, d, source := prepared(t)
	launched := stubbed(t, engine, source)
	var plan runner.Plan
	var genuine runner.RunSummary
	engine.smoke = func(ctx context.Context, request smokeRequest) (runner.RunSummary, error) {
		var err error
		plan = request.plan
		genuine, err = playwrightSmoke(ctx, request)
		return genuine, err
	}
	environment := started(t, engine, source)
	if evidence := environment.Readiness.Smoke; !launched() || evidence.RunID != plan.RunID || evidence.ExecutedTests != 1 {
		t.Fatalf("%+v", evidence)
	}
	raw, err := json.Marshal(genuine)
	if err != nil {
		t.Fatal(err)
	}
	fresh := func() (summary runner.RunSummary) {
		if err := json.Unmarshal(raw, &summary); err != nil {
			t.Fatal(err)
		}
		return summary
	}
	if plan.Limits.MaxAttempts != 1 {
		t.Fatalf("the smoke may run %d times", plan.Limits.MaxAttempts)
	}
	if !fresh().ProvesPass(plan) {
		t.Fatal("the stored genuine result is refused")
	}
	t.Run("a missing job despite passing totals", func(t *testing.T) {
		two := plan
		second := plan.Jobs[0]
		second.ID = "job-002"
		two.Jobs = []runner.Job{plan.Jobs[0], second}
		summary := fresh()
		summary.PlannedJobs, summary.Passed = 2, 2
		if summary.ProvesPass(two) {
			t.Fatal("one receipt proved that two jobs passed")
		}
		receipt := summary.Receipts[0]
		receipt.JobID, receipt.AttemptID = second.ID, second.ID+"-attempt-001"
		summary.Receipts = append(summary.Receipts, receipt)
		if !summary.ProvesPass(two) {
			t.Fatal("matching receipts for both jobs were refused")
		}
	})
	for name, edit := range map[string]func(*runner.RunSummary, *runner.Receipt){
		"summary version":   func(s *runner.RunSummary, _ *runner.Receipt) { s.Version++ },
		"summary run":       func(s *runner.RunSummary, _ *runner.Receipt) { s.RunID = "other" },
		"summary outcome":   func(s *runner.RunSummary, _ *runner.Receipt) { s.Outcome = runner.OutcomeFailed },
		"incomplete":        func(s *runner.RunSummary, _ *runner.Receipt) { s.Complete = false },
		"planned jobs":      func(s *runner.RunSummary, _ *runner.Receipt) { s.PlannedJobs = 2 },
		"skipped input":     func(s *runner.RunSummary, _ *runner.Receipt) { s.SkippedInputs = 1 },
		"nothing passed":    func(s *runner.RunSummary, _ *runner.Receipt) { s.Passed = 0 },
		"too many passed":   func(s *runner.RunSummary, _ *runner.Receipt) { s.Passed = 2 },
		"partial total":     func(s *runner.RunSummary, _ *runner.Receipt) { s.Partial = 1 },
		"failed total":      func(s *runner.RunSummary, _ *runner.Receipt) { s.Failed = 1 },
		"canceled total":    func(s *runner.RunSummary, _ *runner.Receipt) { s.Canceled = 1 },
		"timed out total":   func(s *runner.RunSummary, _ *runner.Receipt) { s.TimedOut = 1 },
		"error total":       func(s *runner.RunSummary, _ *runner.Receipt) { s.Errors = 1 },
		"before the plan":   func(s *runner.RunSummary, _ *runner.Receipt) { s.StartedAt = plan.CreatedAt.Add(-time.Second) },
		"ends before start": func(s *runner.RunSummary, _ *runner.Receipt) { s.FinishedAt = s.StartedAt.Add(-time.Second) },
		"no receipt":        func(s *runner.RunSummary, _ *runner.Receipt) { s.Receipts = nil },
		"second receipt":    func(s *runner.RunSummary, r *runner.Receipt) { s.Receipts = append(s.Receipts, *r) },
		"receipt version":   func(_ *runner.RunSummary, r *runner.Receipt) { r.Version-- },
		"receipt run":       func(_ *runner.RunSummary, r *runner.Receipt) { r.RunID = "other" },
		"receipt job":       func(_ *runner.RunSummary, r *runner.Receipt) { r.JobID = "job-002" },
		"receipt attempt":   func(_ *runner.RunSummary, r *runner.Receipt) { r.Attempt = 0 },
		"attempt beyond the plan": func(_ *runner.RunSummary, r *runner.Receipt) {
			r.Attempt, r.AttemptID = plan.Limits.MaxAttempts+1, fmt.Sprintf("%s-attempt-%03d", r.JobID, plan.Limits.MaxAttempts+1)
		},
		"attempt identity":    func(_ *runner.RunSummary, r *runner.Receipt) { r.AttemptID = "job-002-attempt-001" },
		"receipt spec":        func(_ *runner.RunSummary, r *runner.Receipt) { r.Spec += ".other" },
		"receipt adapter":     func(_ *runner.RunSummary, r *runner.Receipt) { r.Adapter = "other" },
		"receipt target":      func(_ *runner.RunSummary, r *runner.Receipt) { r.Target = "android:other" },
		"receipt failed":      func(_ *runner.RunSummary, r *runner.Receipt) { r.Status = runner.StatusFailed },
		"not selected":        func(_ *runner.RunSummary, r *runner.Receipt) { r.Status = runner.StatusNotSelected },
		"receipt error":       func(_ *runner.RunSummary, r *runner.Receipt) { r.Error = "worker lost" },
		"approval refused":    func(_ *runner.RunSummary, r *runner.Receipt) { r.ApprovalRefused = true },
		"receipt too late":    func(s *runner.RunSummary, r *runner.Receipt) { r.FinishedAt = s.FinishedAt.Add(time.Second) },
		"receipt too early":   func(s *runner.RunSummary, r *runner.Receipt) { r.StartedAt = s.StartedAt.Add(-time.Second) },
		"exit code":           func(_ *runner.RunSummary, r *runner.Receipt) { r.ExitCode = 1 },
		"not executed":        func(_ *runner.RunSummary, r *runner.Receipt) { r.Executed = false },
		"not validated":       func(_ *runner.RunSummary, r *runner.Receipt) { r.Validated = false },
		"no test":             func(_ *runner.RunSummary, r *runner.Receipt) { r.ExecutedTests = 0 },
		"test list disagrees": func(_ *runner.RunSummary, r *runner.Receipt) { r.ExecutedTests = 2 },
		"failure count":       func(_ *runner.RunSummary, r *runner.Receipt) { r.FailureCount = 1 },
		"partial tests":       func(_ *runner.RunSummary, r *runner.Receipt) { r.PartialTests = 1 },
		"negative skips":      func(_ *runner.RunSummary, r *runner.Receipt) { r.SkippedTests = -1 },
		"too many flaky":      func(_ *runner.RunSummary, r *runner.Receipt) { r.FlakyTests, r.Tests = 2, nil },
		"truncated evidence":  func(_ *runner.RunSummary, r *runner.Receipt) { r.Evidence.StdoutTruncated = true },
	} {
		summary := fresh()
		edit(&summary, &summary.Receipts[0])
		if summary.ProvesPass(plan) {
			t.Errorf("%s: accepted", name)
		}
	}
	// A genuine result of another run is foreign evidence.
	previous := genuine
	engine.smoke = func(context.Context, smokeRequest) (runner.RunSummary, error) { return previous, nil }
	if _, err := engine.Stop(context.Background(), environment.ID); err != nil {
		t.Fatal(err)
	}
	refusedSmoke(t, engine, d, source)
	engine.smoke = func(context.Context, smokeRequest) (runner.RunSummary, error) {
		return smokeSummary(runner.OutcomePassed, 1), nil
	}
	refusedSmoke(t, engine, d, source)
}

// The same controls with the installed Playwright and no browser.
func TestSmokeWithInstalledPlaywright(t *testing.T) {
	t.Parallel()
	modules := filepath.Join(contracttest.RunnerRoot(), "node_modules")
	if _, err := os.Stat(filepath.Join(modules, ".bin", "playwright")); err != nil {
		t.Skip("run npm ci to use the installed Playwright")
	}
	for name, test := range map[string]struct {
		body string
		pass bool
	}{
		"passes":  {"expect(process.env.BASE_URL).toContain('http://127.0.0.1:');", true},
		"fails":   {"expect(process.env.BASE_URL).toBe('');", false},
		"skipped": {"test.skip();", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			needsHost(t)
			d := newDaemon(t)
			engine := openEngine(t, filepath.Join(t.TempDir(), "state"), d.run)
			engine.plan, engine.smoke = planPlaywright, playwrightSmoke
			dir := shop(t)
			spec := "import { expect, test } from '@playwright/test';\ntest('origin', () => { " + test.body + " });\n"
			if err := errors.Join(os.Symlink(modules, filepath.Join(dir, "node_modules")), os.WriteFile(filepath.Join(dir, "tests", "signed-in.spec.ts"), []byte(spec), 0o644)); err != nil {
				t.Fatal(err)
			}
			source := approve(t, engine, dir)
			if _, err := engine.Prepare(context.Background(), source); err != nil {
				t.Fatal(err)
			}
			if test.pass {
				started(t, engine, source)
			} else {
				refusedSmoke(t, engine, d, source)
			}
		})
	}
}

// Whatever the approval covers can change while the services start. The
// smoke runs on the host, so the changed code must never get there.
func TestChangedInputsNeverReachTheSmoke(t *testing.T) {
	t.Parallel()
	edits := map[string][3]string{
		"spec":    {"tests/signed-in.spec.ts", "Welcome", "Hello"},
		"config":  {"playwright.config.ts", "testDir: 'tests'", "testDir: 'tests', retries: 1"},
		"recipe":  {recipeFile, `"lifetimeSeconds": 900`, `"lifetimeSeconds": 901`},
		"context": {"app/seed.py", "import", "import os\nimport"},
	}
	for name, edit := range edits {
		change := func(t *testing.T, source Source) {
			replace(t, filepath.Join(source.Workspace, filepath.FromSlash(edit[0])), edit[1], edit[2])
		}
		t.Run(name+" while provisioning", func(t *testing.T) {
			t.Parallel()
			engine, d, source := prepared(t)
			launched, changed := stubbed(t, engine, source), false
			d.intercept = func(_ context.Context, args []string) (bool, string, error) {
				if args[0]+args[1] == "networkcreate" && !changed {
					changed = true
					change(t, source)
				}
				return false, "", nil
			}
			refusedSmoke(t, engine, d, source)
			if !changed || launched() {
				t.Fatalf("changed=%t launched=%t", changed, launched())
			}
		})
		t.Run(name+" while the runner prepares", func(t *testing.T) {
			t.Parallel()
			engine, d, source := prepared(t)
			launched := stubbed(t, engine, source)
			engine.smoke = func(ctx context.Context, request smokeRequest) (runner.RunSummary, error) {
				change(t, source)
				return playwrightSmoke(ctx, request)
			}
			refusedSmoke(t, engine, d, source)
			if launched() {
				t.Fatal("the changed input reached the smoke")
			}
		})
	}
	t.Run("imported helper", func(t *testing.T) {
		t.Parallel()
		needsHost(t)
		d := newDaemon(t)
		engine := openEngine(t, filepath.Join(t.TempDir(), "state"), d.run)
		dir := shop(t)
		helper := filepath.Join(dir, "tests", "helper.ts")
		if err := os.WriteFile(helper, []byte("export const name = 'robin';\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		replace(t, filepath.Join(dir, "tests", "signed-in.spec.ts"), "import { expect", "import './helper';\nimport { expect")
		source := approve(t, engine, dir)
		if _, err := engine.Prepare(context.Background(), source); err != nil {
			t.Fatal(err)
		}
		launched := stubbed(t, engine, source)
		smoke := engine.smoke
		engine.smoke = func(ctx context.Context, request smokeRequest) (runner.RunSummary, error) {
			replace(t, helper, "robin", "wren")
			return smoke(ctx, request)
		}
		refusedSmoke(t, engine, d, source)
		if launched() {
			t.Fatal("the changed helper reached the smoke")
		}
	})
	t.Run("config during the smoke", func(t *testing.T) {
		t.Parallel()
		engine, d, source := prepared(t)
		engine.smoke = func(_ context.Context, request smokeRequest) (runner.RunSummary, error) {
			edit := edits["config"]
			replace(t, filepath.Join(source.Workspace, edit[0]), edit[1], edit[2])
			return passingSmoke(request), nil
		}
		refusedSmoke(t, engine, d, source)
	})
}

// A title can hold a parameter, and so a secret. The kept result has the
// outcome of every test and no title, whoever ran the smoke.
func TestRetainedSmokeHasNoTitles(t *testing.T) {
	t.Parallel()
	const parameter = "synthetic-parameter-5"
	for name, substituted := range map[string]bool{"runner": false, "substituted runner": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			engine, _, source := prepared(t)
			stubbed(t, engine, source)
			report := strings.Replace(smokeReport, "a seeded shopper signs in", "signs in with "+parameter, 1)
			stub(t, source, "cat <<'REPORT' > \"$PLAYWRIGHT_JSON_OUTPUT_FILE\"\n"+report+"\nREPORT\n")
			var result runner.RunSummary
			engine.smoke = func(ctx context.Context, request smokeRequest) (runner.RunSummary, error) {
				var err error
				result, err = playwrightSmoke(ctx, request)
				if err == nil && substituted {
					receipt := &result.Receipts[0]
					receipt.Tests[0].Title = "signs in with " + parameter
					receipt.Annotations = []runner.TestAnnotation{{Test: "signs in with " + parameter, Type: "note"}}
				}
				return result, err
			}
			environment := started(t, engine, source)
			if tests := result.Receipts[0].Tests; !substituted && (len(tests) != 1 || tests[0].Title != "") {
				t.Errorf("the runner returned %+v", tests)
			}
			state := stateBytes(t, engine)
			if strings.Contains(state, parameter) {
				t.Error("the kept result holds the parameter")
			}
			if !strings.Contains(state, `"tests":[{"status":"passed","durationMs":40}]`) || environment.Readiness.Smoke.ExecutedTests != 1 {
				t.Error("the kept result lost the test's outcome")
			}
		})
	}
}

// The live view intentionally abandons queued lines two seconds after exit.
// Keep the stub alive until both long lines have made it through the real
// writer. The final unterminated lines still have to flush on exit.
type smokeDisplay struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	ready string
}

func (d *smokeDisplay) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	n, err := d.buf.Write(p)
	if err == nil && d.ready != "" &&
		bytes.Contains(d.buf.Bytes(), []byte("[job-001 stdout] delivered\n")) &&
		bytes.Contains(d.buf.Bytes(), []byte("[job-001 stderr] delivered\n")) {
		err = os.WriteFile(d.ready, nil, 0o600)
		d.ready = ""
	}
	return n, err
}

func (d *smokeDisplay) String() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.buf.String()
}

func TestShownSmokeOutputHasNoSecret(t *testing.T) {
	for name, size := range map[string]int{"short": 40, "longer than one written line": 20 << 10, "the largest": maxSecretBytes} {
		t.Run(name, func(t *testing.T) {
			secret := strings.Repeat("canary-", size/7+1)[:size]
			engine, _, source := prepared(t)
			stubbed(t, engine, source)
			engine.lookup = func(string) (string, bool) { return secret, true }
			ready := filepath.Join(t.TempDir(), "delivered")
			shown := smokeDisplay{ready: ready}
			engine.options.Output = &shown
			printed := filepath.Join(t.TempDir(), "printed")
			// The value starts just below the runner's 16 KiB line bound.
			text := "ordinary line\n" + strings.Repeat("x", 16<<10-10) + secret + " after\ndelivered\nlast " + secret
			if err := os.WriteFile(printed, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			// The smoke's own deadline also bounds the handshake.
			stub(t, source, "cat '"+printed+"'\ncat '"+printed+"' >&2\n"+
				"until test -f '"+ready+"'; do sleep 0.05; done\n"+
				"cat <<'REPORT' > \"$PLAYWRIGHT_JSON_OUTPUT_FILE\"\n"+smokeReport+"\nREPORT\n")
			started(t, engine, source)
			got := shown.String()
			if strings.Contains(got, "canary") {
				t.Error("a part of the secret was shown")
			}
			for _, stream := range []string{"stdout", "stderr"} {
				prefix := "[job-001 " + stream + "] "
				var output strings.Builder
				for line := range strings.SplitSeq(got, "\n") {
					if body, ok := strings.CutPrefix(line, prefix); ok {
						output.WriteString(body)
					}
				}
				want := "ordinary line" + strings.Repeat("x", 16<<10-10) + "[REDACTED] afterdeliveredlast [REDACTED]"
				if output.String() != want {
					t.Errorf("%s: missing or incorrect redacted output (%d bytes)", stream, output.Len())
				}
			}
		})
	}
}
