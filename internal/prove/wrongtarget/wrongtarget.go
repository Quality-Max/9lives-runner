// Package wrongtarget runs a bounded, built-in wrong-target proof.
package wrongtarget

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/adapters/playwright"
	"github.com/Quality-Max/9lives-runner/internal/prove"
	"github.com/Quality-Max/9lives-runner/internal/reclaim"
	"github.com/Quality-Max/9lives-runner/internal/runner"
	healingtargets "github.com/Quality-Max/9lives-runner/testdata/healing-targets"
)

//go:embed records.spec.ts
var spec string

//go:embed playwright.config.cjs
var config string

const (
	DefaultTimeout = 20 * time.Second
	MaxTimeout     = 30 * time.Second
	maxOutput      = 128 << 10
	intended       = "record-a"
	title          = "open the intended record editor"
)

type Selection struct {
	Profile     string `json:"profile"`
	Action      string `json:"action"`
	Alternative string `json:"alternative"`
}

func (selection Selection) Validate() error {
	if selection.Profile != "weak" && selection.Profile != "strong" {
		return errors.New("profile must be weak or strong")
	}
	if selection.Action != "open-editor" {
		return errors.New("action must be open-editor")
	}
	if selection.Alternative != "record-b" && selection.Alternative != "record-missing" {
		return errors.New("alternative must be record-b or record-missing")
	}
	return nil
}

type Attempt struct {
	RunID           string               `json:"runId,omitempty"`
	AttemptID       string               `json:"attemptId,omitempty"`
	ReceiptPath     string               `json:"receiptPath,omitempty"`
	TestID          string               `json:"testId,omitempty"`
	Status          runner.ReceiptStatus `json:"status,omitempty"`
	Validated       bool                 `json:"validated"`
	ObservedRecord  string               `json:"observedRecord,omitempty"`
	AssertionFailed bool                 `json:"assertionFailed"`
	Reason          string               `json:"reason,omitempty"`
}

type Report struct {
	Version        int       `json:"version"`
	Kind           string    `json:"kind"`
	Selection      Selection `json:"selection"`
	IntendedRecord string    `json:"intendedRecord"`
	SourceSHA256   string    `json:"sourceSha256"`
	Baseline       Attempt   `json:"baseline"`
	Mutant         *Attempt  `json:"mutant,omitempty"`
	Injected       bool      `json:"injected"`
	Result         string    `json:"result"`
	Limits         string    `json:"limits"`
	Path           string    `json:"path,omitempty"`
}

func (report Report) Complete() bool {
	return report.Result == prove.Caught || report.Result == prove.Survived
}

func Run(ctx context.Context, selection Selection, receiptDir string, timeout time.Duration) (Report, error) {
	return run(ctx, selection, receiptDir, timeout, "")
}

// control is internal to the fixture qualification tests.
func run(ctx context.Context, selection Selection, receiptDir string, timeout time.Duration, control string) (Report, error) {
	if err := selection.Validate(); err != nil {
		return Report{}, err
	}
	if timeout <= 0 || timeout > MaxTimeout {
		return Report{}, fmt.Errorf("timeout must be positive and at most %s", MaxTimeout)
	}
	digest := sha256.Sum256([]byte(spec + "\x00" + config + "\x00" + healingtargets.Source))
	report := Report{
		Version: 1, Kind: "wrong-target", Selection: selection, IntendedRecord: intended,
		SourceSHA256: hex.EncodeToString(digest[:]), Result: prove.Incomplete,
		Limits: "One selected click in a disposable two-record fixture. The verdict applies to this action, alternative and assertion profile only.",
	}
	scratch, err := reclaim.New(ctx, reclaim.Proof)
	if err != nil {
		return report, errors.New("could not create disposable fixture")
	}
	defer scratch.Close()
	dir, err := filepath.EvalSymlinks(scratch.Path)
	if err != nil {
		return report, errors.New("could not resolve disposable fixture path")
	}
	specPath, err := install(dir)
	if err != nil {
		return report, err
	}

	report.Baseline = execute(ctx, specPath, selection.Profile, intended, receiptDir, timeout, "")
	if report.Baseline.Status != runner.StatusPassed || !report.Baseline.Validated || report.Baseline.ObservedRecord != intended {
		if report.Baseline.Reason == "" {
			report.Baseline.Reason = "baseline-not-established"
		}
		return report, nil
	}

	mutant := execute(ctx, specPath, selection.Profile, selection.Alternative, receiptDir, timeout, control)
	report.Mutant = &mutant
	if !mutant.Validated || mutant.TestID != report.Baseline.TestID {
		if mutant.Reason == "" {
			mutant.Reason = "unattributed-test"
		}
		return report, nil
	}
	report.Injected = mutant.ObservedRecord == selection.Alternative
	if mutant.Reason != "" && mutant.Reason != "missing-target" {
		return report, nil
	}
	outcome := "unexpected"
	if mutant.Status == runner.StatusPassed {
		outcome = "expected"
	}
	facts := prove.TestFacts{Outcome: outcome, Attempts: 1, AssertionFailed: mutant.AssertionFailed}
	if report.Injected {
		facts.Applied = 1
	} else if mutant.Reason == "" {
		mutant.Reason = "uninjected"
	}
	report.Result, _ = prove.Classify(prove.RunFacts{Validated: true, Tests: map[string]prove.TestFacts{mutant.TestID: facts}})
	return report, nil
}

func install(dir string) (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", errors.New("could not resolve working directory")
	}
	for directory := cwd; ; directory = filepath.Dir(directory) {
		modules := filepath.Join(directory, "node_modules")
		if _, err := os.Stat(filepath.Join(modules, "@playwright", "test", "package.json")); err == nil {
			if err := os.Symlink(modules, filepath.Join(dir, "node_modules")); err != nil {
				return "", errors.New("could not link installed Playwright into the fixture")
			}
			break
		}
		if filepath.Dir(directory) == directory {
			return "", errors.New("install @playwright/test and Chromium in the current workspace first")
		}
	}
	for name, content := range map[string]string{
		"records.spec.ts": spec, "playwright.config.cjs": config, "fixture.ts": healingtargets.Source,
		"package.json": `{"private":true,"devDependencies":{"@playwright/test":"*"}}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			return "", errors.New("could not materialize the disposable fixture")
		}
	}
	return filepath.Join(dir, "records.spec.ts"), nil
}

func execute(ctx context.Context, specPath, profile, target, receiptDir string, timeout time.Duration, control string) Attempt {
	adapters := []runner.Adapter{playwright.New()}
	plan, err := runner.BuildPlan([]string{specPath}, runner.PlanOptions{
		MaxJobs: 1, MaxParallel: 1, MaxAttempts: 1, MaxOutputBytes: maxOutput, Adapters: adapters,
		Config: filepath.Join(filepath.Dir(specPath), "playwright.config.cjs"),
	})
	if err != nil || len(plan.Jobs) != 1 || len(plan.Skipped) != 0 {
		return Attempt{Reason: "setup-failure"}
	}
	job := &plan.Jobs[0]
	job.Env = map[string]string{
		"NINELIVES_WRONG_TARGET_RECORD":  target,
		"NINELIVES_WRONG_TARGET_PROFILE": profile,
		"NINELIVES_TARGET_CONTROL":       "baseline",
	}
	switch control {
	case "setup-failure":
		job.Env["NINELIVES_TARGET_CONTROL"] = control
	case "action-timeout":
		job.Env["NINELIVES_WRONG_TARGET_STALL"] = "1"
	}
	summary, err := runner.Execute(ctx, plan, runner.ExecuteOptions{
		Workers: 1, MaxAttempts: 1, Timeout: timeout, MaxOutputBytes: maxOutput, ReceiptDir: receiptDir, Adapters: adapters,
	})
	if len(summary.Receipts) != 1 {
		return Attempt{RunID: summary.RunID, Reason: "execution-incomplete"}
	}
	r := summary.Receipts[0]
	attempt := Attempt{RunID: r.RunID, AttemptID: r.AttemptID, ReceiptPath: r.ReceiptPath, Status: r.Status}
	switch r.Status {
	case runner.StatusCanceled:
		attempt.Reason = "canceled"
	case runner.StatusTimedOut:
		attempt.Reason = "run-timeout"
	case runner.StatusPassed, runner.StatusFailed:
		if err == nil && r.Validated && r.ExecutedTests == 1 && r.SkippedTests == 0 && r.ReceiptPath != "" {
			attempt.readEvidence(r)
			break
		}
		fallthrough
	default:
		attempt.Reason = "execution-incomplete"
	}
	return attempt
}

func assertionLine() int {
	before, _, _ := bytes.Cut([]byte(spec), []byte(".toHaveText('record-a'); // exact-ID assertion"))
	return bytes.Count(before, []byte("\n")) + 1
}
