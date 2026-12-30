package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

func initializeApprovalTest(t *testing.T, h *mcpHarness, capability string) {
	t.Helper()
	h.send(t, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":%q,"clientInfo":{"name":"local-test"},"capabilities":%s}}`, mcpLatestProtocol, capability))
	if h.next(t)["result"] == nil {
		t.Fatal("initialize failed")
	}
}

func beginApprovalTest(t *testing.T, h *mcpHarness, tool string, args map[string]any) map[string]any {
	t.Helper()
	h.send(t, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":`+mustJSON(t, map[string]any{"name": tool, "arguments": args})+"}")
	return h.next(t)
}

func answerApprovalTest(t *testing.T, h *mcpHarness, prompt map[string]any, action string, approve bool) {
	t.Helper()
	if prompt["method"] != "elicitation/create" {
		t.Fatalf("expected form prompt, got %v", prompt)
	}
	h.send(t, fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":{"action":%q,"content":{"approved":%t}}}`, prompt["id"], action, approve))
}

func TestMCPExecutionApproval(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sentinel uses a POSIX Playwright stand-in")
	}
	for _, tc := range []struct {
		name, tool, mode, action, drift, want string
		capable, starts                       bool
	}{
		{name: "missing", mode: approvalElicit, want: "form elicitation"},
		{name: "decline", mode: approvalElicit, capable: true, action: "decline", want: "declined"},
		{name: "cancel", mode: approvalElicit, capable: true, action: "cancel", want: "canceled"},
		{name: "duplicate", mode: approvalElicit, capable: true, want: "invalid"},
		{name: "call-canceled", mode: approvalElicit, capable: true},
		{name: "false", mode: approvalElicit, capable: true, action: "accept", want: "invalid"},
		{name: "expired", mode: approvalElicit, capable: true, want: "expired"},
		{name: "spec-drift", mode: approvalElicit, capable: true, action: "accept", drift: "local.spec.ts", want: "digest mismatch"},
		{name: "config-drift", mode: approvalElicit, capable: true, action: "accept", drift: "playwright.config.ts", want: "digest mismatch"},
		{name: "import-drift", mode: approvalElicit, capable: true, action: "accept", drift: "fixture.ts", want: "digest mismatch"},
		{name: "frozen-env", mode: approvalElicit, capable: true, action: "accept", drift: "env", starts: true, want: `"mechanism":"elicit"`},
		{name: "heal-decline", tool: "heal_test", mode: approvalElicit, capable: true, action: "decline", want: "declined"},
		{name: "accepted", mode: approvalElicit, capable: true, action: "accept", starts: true, want: `"mechanism":"elicit"`},
		{name: "unattended", mode: approvalUnattended, starts: true, want: `"mechanism":"unattended"`},
		// A call nobody was asked about carries no approval; its receipt
		// records that it ran without one.
		{name: "legacy", starts: true, want: `"status":"incomplete"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const synthetic = "local-approval-fixture-value"
			const name = "NINELIVES_APPROVAL_TEST_VALUE"
			t.Setenv(name, synthetic)
			worker := fmt.Sprintf("#!/bin/sh\n[ \"$%s\" = %q ] || exit 2\nprintf started >> approval-start\nexit 1\n", name, synthetic)
			root := writeProject(t, worker, map[string]string{
				"local.spec.ts": "import './fixture';\n", "playwright.config.ts": "// local configuration\n",
				"fixture.ts": "export {};\n",
			})
			h := startMCP(t, root, func(s *mcpServer) {
				s.approval.mode = tc.mode
				s.passEnv = []string{name}
				if tc.name == "expired" {
					s.approval.timeout = 750 * time.Millisecond
				}
			})
			capability := "{}"
			if tc.capable {
				capability = `{"elicitation":{}}`
			}
			initializeApprovalTest(t, h, capability)
			tool := tc.tool
			if tool == "" {
				tool = "run_test"
			}
			message := beginApprovalTest(t, h, tool, map[string]any{"spec": "local.spec.ts"})
			if tc.capable {
				if message["method"] != "elicitation/create" {
					t.Fatalf("wanted elicitation, got %v", message)
				}
				params := mustJSON(t, message["params"])
				if !strings.Contains(params, name) || strings.Contains(params, synthetic) {
					t.Fatal("elicitation lacks environment names or disclosed a value")
				}
				switch tc.drift {
				case "":
				case "env":
					t.Setenv(name, "changed-local-approval-fixture-value")
				default:
					if err := os.WriteFile(filepath.Join(root, tc.drift), []byte("// changed\n"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				switch tc.name {
				case "call-canceled":
					h.send(t, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":2}}`)
					answerApprovalTest(t, h, message, "accept", true)
					h.in.Close()
					<-h.done
					if _, err := os.Stat(filepath.Join(root, "approval-start")); !os.IsNotExist(err) {
						t.Fatal("canceled request started a test process")
					}
					return
				case "duplicate":
					h.send(t, fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":{"action":"accept","content":{"approved":false,"approved":true}}}`, message["id"]))
				default:
					if tc.action != "" {
						answerApprovalTest(t, h, message, tc.action, tc.name != "false")
					}
				}
				message = h.next(t)
			}
			// Extract the tool text to avoid double escaping its JSON properties.
			reply := approvalToolText(t, message)
			if message["id"] != float64(2) || !strings.Contains(reply, tc.want) || strings.Contains(reply, synthetic) {
				t.Fatalf("unexpected tool response: %s", reply)
			}
			if tc.name == "legacy" {
				var payload map[string]any
				if err := json.Unmarshal([]byte(reply), &payload); err != nil || payload["approval"] != nil {
					t.Fatalf("legacy result %s: %v", reply, err)
				}
				if receipt := runReceipt(t, payload); receipt.Approval == nil || receipt.Approval.Mechanism != approvalLegacy {
					t.Fatalf("legacy receipt approval = %+v", receipt.Approval)
				}
			}
			data, err := os.ReadFile(filepath.Join(root, "approval-start"))
			if tc.starts {
				if err != nil || string(data) != "started" {
					t.Fatal("expected exactly one process start", err)
				}
			} else if !os.IsNotExist(err) {
				t.Fatal("refusal started a process")
			}
		})
	}
}

func TestMCPApprovalRechecksResolvedLaunch(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tests := filepath.Join(root, "tests")
	if err := os.Mkdir(tests, 0700); err != nil {
		t.Fatal(err)
	}
	spec, executable := filepath.Join(tests, "approved.spec.ts"), filepath.Join(root, "worker")
	config, helper := filepath.Join(tests, "playwright.config.ts"), filepath.Join(root, "helper.ts")
	for file, source := range map[string]string{
		spec: "import '../helper';\n", config: "import '../helper';\n", helper: "export {};\n", executable: "// worker\n",
	} {
		if err := os.WriteFile(file, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	server := mcpServer{root: root, approval: mcpApproval{mode: approvalUnattended}}
	job := runner.Job{Spec: spec, WorkDir: tests, Adapter: "playwright-sdk", Command: []string{executable, "test", "--config=" + config},
		Env: map[string]string{"NINELIVES_BROWSER_ORIGINS": `["http://127.0.0.1:1234"]`}}
	values := map[string]string{"APPROVAL_VARIANT": "approved"}
	execution := approvalExecution{Job: job, PassEnv: []string{"APPROVAL_VARIANT"}, PassEnvValues: values, Timeout: time.Minute}
	approved, err := server.approveExecution(ctx, "run_test", spec, "", nil, []approvalExecution{execution}, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := approved.check(ctx, 0, job, values); err != nil {
		t.Fatal(err)
	}
	differentPolicy := job
	differentPolicy.Env = map[string]string{"NINELIVES_BROWSER_ORIGINS": `["http://127.0.0.1:4321"]`}
	differentTarget := job
	differentTarget.Target = "ios:finance"
	differentAdapter := job
	differentAdapter.Adapter = "playwright"
	for _, test := range []struct {
		name   string
		job    runner.Job
		values map[string]string
	}{
		{"policy", differentPolicy, values},
		{"adapter", differentAdapter, values},
		{"target", differentTarget, values},
		{"environment", job, map[string]string{"APPROVAL_VARIANT": "changed"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := approved.check(ctx, 0, test.job, test.values); !errors.Is(err, errApprovalDrift) {
				t.Fatal("wanted approval drift", err)
			}
		})
	}
	if err := os.WriteFile(helper, []byte("// changed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := approved.check(ctx, 0, job, values); !errors.Is(err, errApprovalDrift) {
		t.Fatal("wanted approval drift after editing the workspace helper", err)
	}
}

func TestMCPConfirmExecutionApproval(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("comparison stand-in requires local symlinks")
	}
	for _, name := range []string{"decline", "moved-ref", "accepted"} {
		t.Run(name, func(t *testing.T) {
			root, _, git := confirmRepository(t)
			git("branch", "comparison", "HEAD~1")
			before, after := git("rev-parse", "comparison"), git("rev-parse", "HEAD")
			worker := &fakeConfirmWorker{outcome: shopOutcome}
			confirmExecutor = worker
			t.Cleanup(func() { confirmExecutor = nil })
			h := startMCP(t, root, func(s *mcpServer) { s.approval.mode = approvalElicit })
			initializeApprovalTest(t, h, `{"elicitation":{}}`)
			prompt := beginApprovalTest(t, h, "confirm_finding", map[string]any{"spec": "tests/repro.spec.ts", "unfixed": "comparison"})
			switch name {
			case "moved-ref":
				git("branch", "-f", "comparison", "HEAD")
			case "decline", "accepted":
			}
			message := mustJSON(t, prompt["params"])
			if !strings.Contains(message, before) || !strings.Contains(message, after) {
				t.Fatalf("comparison prompt omitted exact commits: %s", message)
			}
			action := "accept"
			if name == "decline" {
				action = "decline"
			}
			answerApprovalTest(t, h, prompt, action, true)
			reply := approvalToolText(t, h.next(t))
			switch name {
			case "decline":
				if !strings.Contains(reply, "declined") || len(worker.workDirs) != 0 {
					t.Fatalf("declined comparison started: %s", reply)
				}
			case "moved-ref":
				if !strings.Contains(reply, "digest mismatch") || len(worker.workDirs) != 0 {
					t.Fatalf("changed comparison started: %s", reply)
				}
			case "accepted":
				if !strings.Contains(reply, `"verdict":"confirmed"`) || !strings.Contains(reply, `"mechanism":"elicit"`) || len(worker.workDirs) != 2 {
					t.Fatalf("approved comparison did not execute both launches: %s", reply)
				}
			}
		})
	}
}

func approvalToolText(t *testing.T, message map[string]any) string {
	t.Helper()
	result, ok := message["result"].(map[string]any)
	if !ok {
		t.Fatalf("expected tool result, got %v", message)
	}
	raw := result["content"].([]any)[0].(map[string]any)["text"].(string)
	var compact bytes.Buffer
	if err := json.Compact(&compact, []byte(raw)); err != nil {
		t.Fatal(err)
	}
	return compact.String()
}
