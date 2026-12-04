package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/healing/tier2"
)

type competitionProvider func(context.Context, string) (string, error)

func (competitionProvider) Name() string { return "fixture" }
func (p competitionProvider) Complete(ctx context.Context, prompt, _ string) (string, error) {
	return p(ctx, prompt)
}

func TestNativeHealingCompetitionChromium(t *testing.T) {
	if os.Getenv("NINELIVES_TEST_HEAL_COMPETITION") != "1" {
		t.Skip("set NINELIVES_TEST_HEAL_COMPETITION=1 to run Chromium qualification")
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
	write("package.json", `{"devDependencies":{"@playwright/test":"1.65.1"}}`)
	write("playwright.config.ts", "import { defineConfig } from '@playwright/test'; export default defineConfig({ retries: 0, workers: 1, timeout: 20000, expect: { timeout: 10000 } });")
	const first = `<button id="save-a" data-choice="a" onclick="document.querySelector('output').textContent='saved'">Save</button>`
	const second = `<button id="save-b" onclick="document.querySelector('output').textContent='saved'">Save</button>`
	const rest = `<button id="failure" onclick="document.querySelector('output').textContent='wrong'">Save</button><button id="unknown" data-9l-mask onclick="document.querySelector('output').textContent='saved'">Save</button><button id="slow" onclick="document.querySelector('output').textContent='slow'">Save</button><output></output>`
	fixture := func(html string) {
		data, _ := json.Marshal(html + rest)
		write("fixture.ts", "export const html = "+string(data)+";\n")
	}
	const source = `import { test, expect } from '@playwright/test';
import { html } from './fixture';
import { writeFileSync } from 'node:fs';
import { join } from 'node:path';
test('save', async ({page}) => {
  await page.setContent(html);
  await page.locator('#missing-control').click({timeout: 500});
  if (await page.locator('output').textContent() === 'slow') {
    writeFileSync(join(__dirname, 'slow-started'), '');
    await new Promise(() => {});
  }
  await expect(page.locator('output')).toHaveText('saved', {timeout: 700});
});
`
	proposal := func(selector string) string {
		candidate := strings.Replace(source, "#missing-control", selector, 1)
		return "```typescript\n" + candidate + "```\n"
	}
	unchanged := func(t *testing.T) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(root, "save.spec.ts"))
		if err != nil || string(got) != source {
			t.Fatal("competition changed the original spec")
		}
		if _, err := os.Stat(filepath.Join(root, "save.spec.ts.healed")); !os.IsNotExist(err) {
			t.Fatal("competition wrote a healed file")
		}
	}
	for i, tc := range []struct {
		name, locator, state, outcome string
	}{
		{"distinct_reordered", "#save-b", "ambiguous", "distinct_passing_targets"},
		{"equivalent_reordered", "[data-choice=a]", "inconclusive", "equivalent_target"},
		{"unknown_identity", "#unknown", "inconclusive", "alternative_identity_unavailable"},
		{"failed_assertion", "#failure", "inconclusive", "failed"},
		{"timeout", "#slow", "inconclusive", "timed_out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture(first + second)
			write("save.spec.ts", source)
			h := startMCP(t, root, func(s *mcpServer) {
				s.provider = competitionProvider(func(_ context.Context, prompt string) (string, error) {
					if !strings.Contains(prompt, "Competition check:") {
						return proposal("#save-a"), nil
					}
					fixture(second + first)
					return proposal(tc.locator), nil
				})
			})
			runTimeout := 20
			if tc.name == "timeout" {
				runTimeout = 10
			}
			payload, isError := h.toolCall(t, i+1, "heal_test", map[string]any{"spec": "save.spec.ts", "apply": true, "check_competition": true, "run_timeout": runTimeout})
			if isError {
				t.Fatalf("MCP competition error: %v", payload["error"])
			}
			raw, _ := json.Marshal(payload)
			var result tier2.Session
			if err := json.Unmarshal(raw, &result); err != nil {
				t.Fatal(err)
			}
			c := result.Competition
			if result.State != tc.state || result.Applied || c == nil || c.Outcome != tc.outcome || c.ProviderCalls != 1 || c.CandidateRuns != 1 ||
				result.ProviderCalls != 2 || result.Verified == nil || !result.Verified.Passed || c.OtherLocator != tc.locator ||
				c.Alternative == nil || c.Alternative.Receipt == "" || c.Alternative.Receipt == result.Verified.Receipt {
				t.Fatalf("unexpected competition report: %s", raw)
			}
			if tc.state == "ambiguous" && (result.Verified.Review.Target.Key.Value != "save-a" || c.Alternative.Target.Target.Key.Value != "save-b") {
				t.Fatal("reordered controls lacked distinct stable action keys")
			}
			if tc.name == "timeout" {
				if _, err := os.Stat(filepath.Join(root, "slow-started")); err != nil {
					t.Fatalf("alternative did not finish its click before the runner deadline: %v", err)
				}
			}
			if tc.name == "failed_assertion" && c.Alternative.Reason != "assertion_failed" {
				t.Fatal("failed assertion was not reported")
			}
			unchanged(t)
		})
	}
	t.Run("cancel_running_alternative", func(t *testing.T) {
		fixture(first + second)
		write("save.spec.ts", source)
		marker := filepath.Join(root, "slow-started")
		if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		marked := make(chan bool, 1)
		go func() {
			tick := time.NewTicker(10 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					marked <- false
					return
				case <-tick.C:
					if _, err := os.Stat(marker); err == nil {
						cancel()
						marked <- true
						return
					}
				}
			}
		}()
		result, err := healSpec(ctx, healOptions{
			Spec: filepath.Join(root, "save.spec.ts"), Apply: true, CheckCompetition: true,
			ReceiptDir: filepath.Join(root, "cancel-receipts"), RunTimeout: 20 * time.Second,
			Provider: competitionProvider(func(_ context.Context, prompt string) (string, error) {
				if strings.Contains(prompt, "Competition check:") {
					return proposal("#slow"), nil
				}
				return proposal("#save-a"), nil
			}),
		})
		cancel()
		check := result.Competition
		if !<-marked || !errors.Is(err, context.Canceled) || result.State != "canceled" || check == nil ||
			check.Outcome != "canceled" || check.ProviderCalls != 1 || check.CandidateRuns != 1 ||
			check.Alternative == nil || check.Alternative.Disposition != "canceled" || check.Alternative.Receipt == "" {
			t.Fatalf("unexpected canceled result: state=%s competition=%+v err=%v", result.State, check, err)
		}
		unchanged(t)
	})
	fixture(first + second)
	write("save.spec.ts", source)
	write("codex", "#!/bin/sh\ncase \"$(cat)\" in\n*'Competition check:'*) cat <<'ALT'\n"+proposal("#save-b")+"ALT\n;;\n*) cat <<'FIRST'\n"+proposal("#save-a")+"FIRST\n;;\nesac\n")
	if err := os.Chmod(filepath.Join(root, "codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	args := []string{"save.spec.ts", "--provider", "codex", "--format", "text", "--yes"}
	if baseline := os.Getenv("NINELIVES_TEST_HEAL_BASELINE"); baseline != "" {
		cmd := exec.Command(baseline, append([]string{"heal"}, args...)...)
		cmd.Dir = root
		output, err := cmd.Output()
		if err != nil || !bytes.Contains(output, []byte("state: applied")) {
			t.Fatalf("stable control did not reproduce first-pass apply: %v", err)
		}
		write("save.spec.ts", source)
	}
	t.Chdir(root)
	var output, diagnostics bytes.Buffer
	// Default still applies the first pass.
	if code := healCommand(args, &output, &diagnostics); code != 0 || !strings.Contains(output.String(), "state: applied") {
		t.Fatalf("default behavior changed: status %d, %s", code, output.String())
	}
	write("save.spec.ts", source)
	output.Reset()
	diagnostics.Reset()
	if code := healCommand(append(args, "--check-competition"), &output, &diagnostics); code != 1 ||
		!strings.Contains(output.String(), "state: ambiguous") || !strings.Contains(output.String(), "1 extra provider calls, 1 extra candidate runs") ||
		!strings.Contains(output.String(), "#save-a") || !strings.Contains(output.String(), "#save-b") {
		t.Fatalf("CLI failed to hold ambiguous repair: status %d, %s", code, output.String())
	}
	unchanged(t)
}
