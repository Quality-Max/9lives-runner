package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/healing"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

func TestNativeHealingTargetChromium(t *testing.T) {
	if os.Getenv("NINELIVES_TEST_HEAL_REVIEW") != "1" {
		t.Skip("set NINELIVES_TEST_HEAL_REVIEW=1 to run the real Chromium qualification")
	}
	modules, err := filepath.Abs("../../node_modules")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.Symlink(modules, filepath.Join(root, "node_modules")); err != nil {
		t.Fatal(err)
	}
	write := func(name, contents string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("package.json", `{"devDependencies":{"@playwright/test":"1.66.0"}}`)
	const rowA = `<tr id="record-a"><th scope="row">Alpha</th><td><button id="edit-a"><span>Edit</span></button></td></tr>`
	const rowB = `<tr id="record-b"><th scope="row">Beta</th><td><button id="edit-b" data-9l-mask><span>Edit</span></button></td></tr>`
	var previous healing.TargetReview
	for index, tc := range []struct {
		name, selector, rowKey, rowName, tag string
		reorder, masked, visual, repeat      bool
	}{
		{name: "first", selector: "#record-a button", rowKey: "record-a", rowName: "Alpha", tag: "button", visual: true},
		{name: "reordered", selector: "#record-a button", rowKey: "record-a", rowName: "Alpha", tag: "button", reorder: true},
		{name: "nested_other", selector: "#record-b button span", rowKey: "record-b", rowName: "Beta", tag: "span"},
		{name: "no_context", selector: "#standalone", tag: "button"},
		{name: "masked", selector: "#record-b button span", masked: true},
		{name: "repeated", selector: "#record-a button", repeat: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := "import { defineConfig } from '@playwright/test'; export default defineConfig({ retries: 0, workers: 1 });"
			if tc.repeat {
				config = strings.Replace(config, "retries: 0", "retries: 0, repeatEach: 2", 1)
			}
			write("playwright.config.ts", config)
			a, b := rowA, rowB
			if !tc.masked {
				b = strings.ReplaceAll(b, " data-9l-mask", "")
			}
			if tc.reorder {
				a, b = b, a
			}
			html := "<table>" + a + b + "</table><button id=standalone>Edit</button><output></output><script>document.querySelectorAll('button').forEach(button => button.onclick = () => document.querySelector('output').textContent = 'opened');</script>"
			literal, _ := json.Marshal(html)
			write("fixture.ts", "export const html = "+string(literal)+";\n")
			source := "import { test, expect } from '@playwright/test';\nimport { html } from './fixture';\ntest('edit', async ({page}) => {\n  await page.setContent(html);\n  await page.locator('#missing-control').click({timeout: 500});\n  await expect(page.locator('output')).toHaveText('opened');\n  await page.locator('#standalone').click();\n});\n"
			candidate := strings.Replace(source, "#missing-control", tc.selector, 1)
			write("edit.spec.ts", source)
			h := startMCP(t, root, func(s *mcpServer) { s.provider = scriptedProvider{"```typescript\n" + candidate + "```"} })
			payload, isError := h.toolCall(t, index+1, "heal_test", map[string]any{"spec": "edit.spec.ts", "review_trace": tc.visual})
			verified, _ := payload["verified"].(map[string]any)
			if isError || verified["passed"] != true {
				t.Fatalf("real verification failed: state=%v reason=%v error=%v", payload["state"], payload["reason"], payload["error"])
			}
			raw, _ := json.Marshal(verified["targetReview"])
			var review healing.TargetReview
			if err := json.Unmarshal(raw, &review); err != nil {
				t.Fatal(err)
			}
			if review.OriginalTarget != "unknown" || review.Receipt != verified["receipt"] || review.AttemptID == "" || review.RunID == "" || review.RunID == previous.RunID {
				t.Fatalf("unbound review: %+v", review)
			}
			if tc.masked || tc.repeat {
				if review.Status != "unavailable" || review.Target != nil || review.Artifact != "" || review.VisualTrace != "" {
					t.Fatalf("unavailable action leaked evidence: %+v", review)
				}
				return
			}
			target := review.Target
			if review.Status != "observed" || target == nil || target.Tag != tc.tag || target.Role != "button" || target.Name != "Edit" ||
				target.SemanticAncestor != (tc.tag == "span") || review.ObservedLine != 5 || review.ObservedColumn < 9 {
				t.Fatalf("unexpected review: %+v target=%+v", review, target)
			}
			if tc.rowKey == "" {
				if target.ContextStatus != "unavailable" || target.Context != nil {
					t.Fatalf("unexpected context: %+v", target)
				}
			} else if target.ContextStatus != "observed" || target.Context == nil || target.Context.Kind != "row" ||
				target.Context.Key == nil || target.Context.Key.Value != tc.rowKey || target.Context.Name != tc.rowName {
				t.Fatalf("unexpected row context: %+v", target.Context)
			}
			if filepath.Dir(review.Artifact) != filepath.Dir(review.Receipt) || (review.VisualTrace != "") != tc.visual {
				t.Fatalf("unexpected artifacts: %+v", review)
			}
			for _, artifact := range []string{review.Artifact, review.VisualTrace} {
				if artifact == "" {
					continue
				}
				data, err := os.ReadFile(artifact)
				if err != nil || strings.Contains(string(data), "document.querySelector") {
					t.Fatalf("invalid artifact %q: %v", artifact, err)
				}
			}
			previous = review
			if index == 0 {
				// Exercise native CLI argument handling plus the renderer using a provider
				// stand-in that returns one deterministic local response.
				write("codex", "#!/bin/sh\ncat >/dev/null\ncat <<'CANDIDATE'\n```typescript\n"+candidate+"```\nCANDIDATE\n")
				if err := os.Chmod(filepath.Join(root, "codex"), 0o700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
				args := []string{"edit.spec.ts", "--provider", "codex", "--format", "text"}
				var output, diagnostics bytes.Buffer
				if code := healCommand(append(args, "--review-trace"), &output, &diagnostics); code != 0 {
					t.Fatalf("native CLI status %d: %s", code, diagnostics.String())
				}
				for _, want := range []string{"candidate target: observed", "original target: unknown", "record-a", "#missing-control", "local masked action trace"} {
					if !strings.Contains(output.String(), want) {
						t.Fatalf("CLI review omitted %q", want)
					}
				}
				preview := diagnostics.String()
				if diff, evidence := strings.Index(preview, "#missing-control"), strings.Index(preview, "candidate target: observed"); diff < 0 || evidence <= diff {
					t.Fatal("candidate action evidence did not follow the preview diff")
				}
				if baseline := os.Getenv("NINELIVES_TEST_HEAL_BASELINE"); baseline != "" {
					cmd := exec.Command(baseline, append([]string{"heal"}, args...)...)
					baselineOutput, err := cmd.Output()
					if err != nil || !bytes.Contains(baselineOutput, []byte("#record-a button")) || bytes.Contains(baselineOutput, []byte("candidate target:")) {
						t.Fatalf("expected original CLI to verify and render the diff without target evidence: %v", err)
					}
				}
			}
		})
	}
}

func TestTargetObservationRejectsForeignAndAmbiguousEvidence(t *testing.T) {
	action := healing.ActionLocation{Method: "click", StartLine: 4, EndLine: 4, StartColumn: 9, EndColumn: 30}
	receipt := runner.Receipt{RunID: "run", JobID: "job", AttemptID: "attempt"}
	matched := nativeTargetObservation{Version: 1, RunID: "run", JobID: "job", AttemptID: "attempt", Method: "click", Line: 4, Column: 12, Target: healing.ObservedTarget{Tag: "button"}}
	for _, tc := range []struct {
		name      string
		mutate    func(*nativeTargetObservation)
		ambiguous bool
		accept    bool
		raw       string
	}{
		{name: "matched", accept: true},
		{name: "wrongRun", mutate: func(r *nativeTargetObservation) { r.RunID = "foreign" }},
		{name: "wrongJob", mutate: func(r *nativeTargetObservation) { r.JobID = "foreign" }},
		{name: "wrongAttempt", mutate: func(r *nativeTargetObservation) { r.AttemptID = "foreign" }},
		{name: "wrongAction", mutate: func(r *nativeTargetObservation) { r.Method = "dblclick" }},
		{name: "outsideSourceRange", mutate: func(r *nativeTargetObservation) { r.Column = 31 }},
		{name: "duplicate", ambiguous: true},
		{name: "truncated", raw: `{"version":`},
		{name: "oversized", raw: strings.Repeat(" ", 4097)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			sample := matched
			if tc.mutate != nil {
				tc.mutate(&sample)
			}
			raw, err := json.Marshal(sample)
			if err != nil {
				t.Fatal(err)
			}
			if tc.raw != "" {
				raw = []byte(tc.raw)
			}
			if err := os.WriteFile(filepath.Join(dir, "observed.json"), raw, 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.ambiguous {
				if err := os.WriteFile(filepath.Join(dir, "ambiguous"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := readTargetObservation(dir, receipt, action); (got != nil) != tc.accept {
				t.Fatalf("unexpected evidence admission: %+v", got)
			}
		})
	}
}
