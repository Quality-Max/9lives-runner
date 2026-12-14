package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

func TestMCPRunTargetValidation(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "transfer.spec.ts"), "")
	outside := filepath.Join(t.TempDir(), "other.config.ts")
	writeTestFile(t, outside, "")
	h := startMCP(t, root, func(s *mcpServer) { s.allowedOrigins = []string{"http://127.0.0.1:8080"} })
	for i, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"target": nil}, "target"},
		{map[string]any{"target": ""}, "target"},
		{map[string]any{"target": []string{"web:finance"}}, "target"},
		{map[string]any{"target": "web:*"}, "target"},
		{map[string]any{"target": "--project=ios:finance"}, "target"},
		{map[string]any{"target": "unknown:finance"}, "target"},
		{map[string]any{"target": "android:finance"}, "--allow-origin"},
		{map[string]any{"target": "android-fake:finance"}, "--allow-origin"},
		{map[string]any{"target": "ios:finance"}, "--allow-origin"},
		{map[string]any{"config": "playwright.config.ts"}, "requires target"},
		{map[string]any{"target": "web:finance", "config": outside}, "outside"},
		{map[string]any{"target": "web:finance", "config": "."}, "regular file"},
		{map[string]any{"target": "web:finance", "config": "missing.ts"}, "path not found"},
		{map[string]any{"target": "web:finance", "config": nil}, "config"},
	} {
		tc.args["spec"] = "transfer.spec.ts"
		payload, failed := h.toolCall(t, i+1, "run_test", tc.args)
		if !failed || !strings.Contains(payload["error"].(string), tc.want) {
			t.Errorf("case %d: want error containing %q, got %v", i, tc.want, payload["error"])
		}
	}
}

func TestMCPRunTargetRequiresSDK(t *testing.T) {
	root := writeProject(t, "printf started > sentinel\n", map[string]string{"transfer.spec.ts": "export {};"})
	h := startMCP(t, root)
	payload, failed := h.toolCall(t, 1, "run_test", map[string]any{"spec": "transfer.spec.ts", "target": "web:finance"})
	if !failed || !strings.Contains(payload["error"].(string), "@9l/playwright is not installed") {
		t.Fatal("missing SDK did not return a setup error")
	}
	if _, err := os.Stat(filepath.Join(root, "sentinel")); !os.IsNotExist(err) {
		t.Fatal("fell back to ordinary Playwright")
	}
}

func TestMCPRunTargetRequiresEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		exitCode     int
	}{
		{"stdout", "echo 'worker output marker'\nexit 0\n", 0},
		{"startup error", "echo 'Error: worker output marker' >&2\nexit 1\n", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := writeProject(t, tc.script, map[string]string{"transfer.spec.ts": "export {};"})
			writeTestFile(t, filepath.Join(root, "node_modules/@9l/playwright/dist/reporter.js"), "")
			h := startMCP(t, root)
			payload, failed := h.toolCall(t, 1, "run_test", map[string]any{"spec": "transfer.spec.ts", "target": "ios:finance"})
			if failed || payload["status"] != "incomplete" || payload["validated"] != false || payload["targetAssertions"] != float64(0) || payload["target"] != "ios:finance" {
				t.Fatalf("missing evidence: status=%v validated=%v target=%v checks=%v", payload["status"], payload["validated"], payload["target"], payload["targetAssertions"])
			}
			raw, err := os.ReadFile(payload["receipt"].(string))
			if err != nil {
				t.Fatal(err)
			}
			var receipt runner.Receipt
			if err := json.Unmarshal(raw, &receipt); err != nil {
				t.Fatal(err)
			}
			if !receipt.Executed || receipt.ExitCode != tc.exitCode || receipt.Error == "" || payload["reason"] != receipt.Error {
				t.Fatal("expected worker exit and a receipt explaining the missing evidence")
			}
			if strings.Contains(mustJSON(t, payload), "worker output marker") {
				t.Error("returned raw SDK worker output")
			}
			if strings.Contains(string(raw), "worker output marker") {
				t.Error("stored raw SDK worker output in the receipt")
			}
		})
	}
}

func TestMCPRunTargetApproval(t *testing.T) {
	for _, target := range []string{"android:finance", "ios:finance"} {
		t.Run(target, func(t *testing.T) {
			root := writeProject(t, "printf started > sentinel\nexit 1\n", map[string]string{
				"transfer.spec.ts": "export {};", "playwright.config.ts": "export default {};", "mobile.config.ts": "export default {};",
			})
			writeTestFile(t, filepath.Join(root, "node_modules/@9l/playwright/dist/reporter.js"), "")
			h := startMCP(t, root, func(s *mcpServer) { s.approval.mode = approvalElicit })
			initializeApprovalTest(t, h, `{"elicitation":{}}`)
			prompt := beginApprovalTest(t, h, "run_test", map[string]any{"spec": "transfer.spec.ts", "target": target, "config": "mobile.config.ts"})
			if prompt["method"] != "elicitation/create" {
				t.Fatal("missing approval prompt")
			}
			message := prompt["params"].(map[string]any)["message"].(string)
			for _, want := range []string{"target: " + target, "mobile.config.ts", "playwright-sdk"} {
				if !strings.Contains(message, want) {
					t.Errorf("missing %q in prompt", want)
				}
			}
			answerApprovalTest(t, h, prompt, "decline", false)
			if !strings.Contains(approvalToolText(t, h.next(t)), "declined") {
				t.Fatal("expected decline")
			}
			if _, err := os.Stat(filepath.Join(root, "sentinel")); !os.IsNotExist(err) {
				t.Fatal("unapproved launch")
			}
		})
	}
}

func TestMCPRunTargetTransfer(t *testing.T) {
	root := browserProject(t)
	if _, err := os.Stat(filepath.Join(root, "node_modules/@9l/playwright/dist/reporter.js")); err != nil {
		if os.Getenv("NINELIVES_REQUIRE_BROWSER") == "1" {
			t.Fatal(err)
		}
		t.Skip("npm run build to run the SDK target test")
	}
	for _, file := range []string{"transfer.spec.ts", "transfer.html", "playwright.config.ts"} {
		src, err := os.ReadFile(filepath.Join("..", "..", "demo", "transfer", file))
		if err != nil {
			t.Fatal(err)
		}
		if file == "playwright.config.ts" {
			file = "finance.config.ts"
		}
		writeTestFile(t, filepath.Join(root, file), string(src))
	}
	writeTestFile(t, filepath.Join(root, "playwright.config.ts"), "throw new Error('wrong config')")
	h := startMCP(t, root, func(s *mcpServer) {
		s.allowEnv = []string{"TRANSFER_CASE"}
		s.approval.mode = approvalUnattended
	})
	for i, tc := range []struct {
		mode, status string
		checks       float64
	}{
		{"healthy", "passed", 3}, {"defect", "failed", 2},
	} {
		payload, failed := h.toolCall(t, i+1, "run_test", map[string]any{
			"spec": "transfer.spec.ts", "config": "finance.config.ts", "target": "web:finance",
			"env": map[string]string{"TRANSFER_CASE": tc.mode},
		})
		if failed || payload["status"] != tc.status || payload["target"] != "web:finance" || payload["validated"] != true || payload["executedTests"] != float64(1) || payload["targetAssertions"] != tc.checks {
			t.Fatalf("%s: status=%v target=%v validated=%v executed=%v checks=%v error=%v reason=%v", tc.mode, payload["status"], payload["target"], payload["validated"], payload["executedTests"], payload["targetAssertions"], payload["error"], payload["reason"])
		}
		raw, err := os.ReadFile(payload["receipt"].(string))
		if err != nil {
			t.Fatal(err)
		}
		var receipt runner.Receipt
		if err := json.Unmarshal(raw, &receipt); err != nil {
			t.Fatal(err)
		}
		if receipt.Target != payload["target"] || receipt.Validated != payload["validated"] || float64(receipt.TargetAssertions) != tc.checks || receipt.Attempt != 1 || receipt.Adapter != "playwright-sdk" {
			t.Fatalf("%s: wrong SDK receipt", tc.mode)
		}
		if origins, ok := payload["browserOrigins"].([]any); !ok || len(origins) != 1 || len(receipt.BrowserOrigins) != 1 {
			t.Fatal("missing validated browser origin summary")
		}
		if tc.mode == "defect" {
			if payload["failure"] != nil || payload["failures"] != nil || payload["failureContext"] != nil {
				t.Fatal("raw failure details in target result")
			}
			summary := payload["failureSummary"].(map[string]any)
			test := summary["tests"].([]any)[0].(map[string]any)
			if test["operation"] != "assert-text" || test["class"] != "assertion" {
				t.Errorf("unexpected summary: %v", summary)
			}
		}
	}
}
