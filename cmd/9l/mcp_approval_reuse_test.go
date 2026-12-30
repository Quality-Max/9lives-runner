package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

const approvalReuseEnv = "NINELIVES_APPROVAL_REUSE_VALUE"

// approvalReuseProject counts its launches in approval-start.
func approvalReuseProject(t *testing.T) string {
	t.Helper()
	return writeProject(t, "printf x >> approval-start\nexit 1\n", map[string]string{
		"local.spec.ts": "import './fixture';\n", "fixture.ts": "export {};\n",
		"playwright.config.ts": "import './settings';\n", "settings.ts": "export {};\n",
		"package-lock.json": "{}\n",
	})
}

func startApprovalReuse(t *testing.T, root string, configure ...func(*mcpServer)) *mcpHarness {
	t.Helper()
	h := startMCP(t, root, append([]func(*mcpServer){func(s *mcpServer) {
		s.approval.mode, s.approval.reuse = approvalElicit, true
	}}, configure...)...)
	initializeApprovalTest(t, h, `{"elicitation":{}}`)
	return h
}

func sendApprovalCall(t *testing.T, h *mcpHarness, id int, tool string, args map[string]any) {
	t.Helper()
	h.send(t, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":%s}`, id, mustJSON(t, map[string]any{"name": tool, "arguments": args})))
}

// finishApprovalCall accepts every form until call id is answered, and
// returns the number of forms with the decoded result.
func finishApprovalCall(t *testing.T, h *mcpHarness, id int) (int, map[string]any) {
	t.Helper()
	for forms := 0; ; forms++ {
		message := h.next(t)
		if message["method"] == nil {
			var payload map[string]any
			if message["id"] != float64(id) || json.Unmarshal([]byte(approvalToolText(t, message)), &payload) != nil {
				t.Fatalf("unexpected answer to call %d: %v", id, message)
			}
			return forms, payload
		}
		answerApprovalTest(t, h, message, "accept", true)
	}
}

func approvalLaunches(t *testing.T, root string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "approval-start"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return len(data)
}

func assertNoForm(t *testing.T, h *mcpHarness) {
	t.Helper()
	select {
	case message := <-h.lines:
		t.Fatalf("a call waiting for an open form was answered or asked: %v", message)
	case <-time.After(400 * time.Millisecond):
	}
}

func TestMCPApprovalReuseAsksOncePerInputs(t *testing.T) {
	root := approvalReuseProject(t)
	const first, second = "synthetic-reuse-value-one", "synthetic-reuse-value-two"
	t.Setenv(approvalReuseEnv, first)
	h := startApprovalReuse(t, root, func(s *mcpServer) { s.passEnv = []string{approvalReuseEnv} })
	args := map[string]any{"spec": "local.spec.ts"}
	id := 1
	call := func(args map[string]any) (int, runner.ExecutionApproval) {
		t.Helper()
		id++
		sendApprovalCall(t, h, id, "run_test", args)
		forms, payload := finishApprovalCall(t, h, id)
		raw, err := os.ReadFile(runReceiptPath(payload))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(first)) || bytes.Contains(raw, []byte(second)) || strings.Contains(mustJSON(t, payload), "synthetic-reuse-value") {
			t.Fatal("a forwarded value was disclosed")
		}
		receipt := runReceipt(t, payload)
		if receipt.Approval == nil || receipt.Approval.Mechanism != approvalElicit || receipt.Approval.ApprovedAt == nil ||
			mustJSON(t, payload["approval"]) == "null" || receipt.ApprovalRefused || !receipt.Executed {
			t.Fatalf("receipt approval = %+v, payload %v", receipt.Approval, payload)
		}
		var result runner.ExecutionApproval
		if json.Unmarshal([]byte(mustJSON(t, payload["approval"])), &result) != nil || mustJSON(t, result) != mustJSON(t, receipt.Approval) {
			t.Fatalf("result and receipt disagree: %+v %+v", result, receipt.Approval)
		}
		return forms, *receipt.Approval
	}

	before := time.Now()
	forms, original := call(args)
	after := time.Now()
	if forms != 1 || original.Reused || original.ApprovedAt.Before(before) || original.ApprovedAt.After(after) {
		t.Fatalf("first call: forms=%d approval=%+v", forms, original)
	}
	for range 4 {
		forms, reuse := call(args)
		if forms != 0 || !reuse.Reused || reuse.Digest != original.Digest || !reuse.ApprovedAt.Equal(*original.ApprovedAt) || reuse.Client != original.Client {
			t.Fatalf("unchanged call: forms=%d approval=%+v, original %+v", forms, reuse, original)
		}
	}
	if got := approvalLaunches(t, root); got != 5 {
		t.Fatalf("launches = %d, want 5", got)
	}

	fresh := func(name string, args map[string]any) {
		t.Helper()
		forms, approval := call(args)
		if forms != 1 || approval.Reused || approval.Digest == original.Digest || !approval.ApprovedAt.After(*original.ApprovedAt) {
			t.Fatalf("%s: forms=%d approval=%+v", name, forms, approval)
		}
	}
	unchanged := func(name string) {
		t.Helper()
		if forms, approval := call(args); forms != 0 || !approval.ApprovedAt.Equal(*original.ApprovedAt) {
			t.Fatalf("restoring %s: forms=%d approval=%+v", name, forms, approval)
		}
	}
	for _, file := range []string{"local.spec.ts", "fixture.ts", "playwright.config.ts", "settings.ts", "package-lock.json"} {
		path := filepath.Join(root, file)
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, path, string(source)+" ")
		fresh(file, args)
		writeTestFile(t, path, string(source))
		unchanged(file)
	}
	fresh("option", map[string]any{"spec": "local.spec.ts", "run_timeout": 59})
	t.Setenv(approvalReuseEnv, second)
	fresh("environment", args)
	t.Setenv(approvalReuseEnv, first)
	unchanged("environment")

	// The caller is the agent: it can neither ask for reuse nor turn it off.
	id++
	sendApprovalCall(t, h, id, "run_test", map[string]any{"spec": "local.spec.ts", "approval_reuse": "inputs"})
	if reply := approvalToolText(t, h.next(t)); !strings.Contains(reply, "invalid arguments") {
		t.Fatalf("approval_reuse argument: %s", reply)
	}

	// Another process knows nothing about these approvals.
	h.in.Close()
	<-h.done
	h = startApprovalReuse(t, root, func(s *mcpServer) { s.passEnv = []string{approvalReuseEnv} })
	if forms, approval := call(args); forms != 1 || approval.Reused || !approval.ApprovedAt.After(*original.ApprovedAt) {
		t.Fatalf("restarted server: forms=%d approval=%+v", forms, approval)
	}
}

// Without the reuse flag nothing changes: elicit asks for every call,
// unattended never does, and neither adds a field.
func TestMCPApprovalReuseIsOptIn(t *testing.T) {
	for mode, want := range map[string]int{approvalElicit: 1, approvalUnattended: 0} {
		t.Run(mode, func(t *testing.T) {
			h := startMCP(t, approvalReuseProject(t), func(s *mcpServer) { s.approval.mode = mode })
			initializeApprovalTest(t, h, `{"elicitation":{}}`)
			for id := 2; id < 4; id++ {
				sendApprovalCall(t, h, id, "run_test", map[string]any{"spec": "local.spec.ts"})
				forms, payload := finishApprovalCall(t, h, id)
				raw, err := os.ReadFile(runReceiptPath(payload))
				if err != nil || forms != want || bytes.Contains(raw, []byte(`"approvedAt"`)) || bytes.Contains(raw, []byte(`"reused"`)) {
					t.Fatalf("call %d: forms=%d err=%v payload=%v", id, forms, err, payload)
				}
			}
		})
	}
}

func TestMCPApprovalReuseForgetsRefusals(t *testing.T) {
	for _, refusal := range []string{"decline", "cancel", "unchecked", "call-canceled", "expired"} {
		t.Run(refusal, func(t *testing.T) {
			root := approvalReuseProject(t)
			h := startApprovalReuse(t, root, func(s *mcpServer) {
				if refusal == "expired" {
					s.approval.timeout = time.Second
				}
			})
			args := map[string]any{"spec": "local.spec.ts"}
			sendApprovalCall(t, h, 2, "run_test", args)
			form := h.next(t)
			switch refusal {
			case "call-canceled":
				h.send(t, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":2}}`)
				// A late acceptance must not become a remembered approval.
				answerApprovalTest(t, h, form, "accept", true)
			case "expired":
				if reply := approvalToolText(t, h.next(t)); !strings.Contains(reply, "expired") {
					t.Fatal(reply)
				}
				answerApprovalTest(t, h, form, "accept", true)
			default:
				action := refusal
				if refusal == "unchecked" {
					action = "accept"
				}
				answerApprovalTest(t, h, form, action, false)
				if reply := approvalToolText(t, h.next(t)); !strings.Contains(reply, "declined") {
					t.Fatal(reply)
				}
			}
			if approvalLaunches(t, root) != 0 {
				t.Fatal("a refused call launched")
			}
			sendApprovalCall(t, h, 3, "run_test", args)
			if forms, payload := finishApprovalCall(t, h, 3); forms != 1 || payload["approval"].(map[string]any)["reused"] != nil {
				t.Fatalf("call after refusal: forms=%d payload=%v", forms, payload)
			}
		})
	}
}

func TestMCPApprovalReuseConcurrentCalls(t *testing.T) {
	args := map[string]any{"spec": "local.spec.ts"}
	t.Run("accept", func(t *testing.T) {
		root := approvalReuseProject(t)
		h := startApprovalReuse(t, root)
		sendApprovalCall(t, h, 2, "run_test", args)
		form := h.next(t)
		sendApprovalCall(t, h, 3, "run_test", args)
		sendApprovalCall(t, h, 4, "run_test", args)
		assertNoForm(t, h)
		if approvalLaunches(t, root) != 0 {
			t.Fatal("a waiting call launched before approval")
		}
		answerApprovalTest(t, h, form, "accept", true)
		reused, times := 0, map[string]bool{}
		for range 3 {
			var payload struct{ Approval runner.ExecutionApproval }
			if err := json.Unmarshal([]byte(approvalToolText(t, h.next(t))), &payload); err != nil || payload.Approval.ApprovedAt == nil {
				t.Fatal("missing approval", err)
			}
			if payload.Approval.Reused {
				reused++
			}
			times[payload.Approval.ApprovedAt.String()] = true
		}
		if reused != 2 || len(times) != 1 || approvalLaunches(t, root) != 3 {
			t.Fatalf("reused=%d times=%v launches=%d", reused, times, approvalLaunches(t, root))
		}
	})
	t.Run("decline", func(t *testing.T) {
		root := approvalReuseProject(t)
		h := startApprovalReuse(t, root)
		sendApprovalCall(t, h, 2, "run_test", args)
		form := h.next(t)
		sendApprovalCall(t, h, 3, "run_test", args)
		assertNoForm(t, h)
		answerApprovalTest(t, h, form, "decline", false)
		declined, asked := h.next(t), h.next(t)
		if declined["method"] != nil {
			declined, asked = asked, declined
		}
		if declined["id"] != float64(2) || !strings.Contains(approvalToolText(t, declined), "declined") || approvalLaunches(t, root) != 0 {
			t.Fatalf("declined call: %v", declined)
		}
		answerApprovalTest(t, h, asked, "accept", true)
		if _, payload := finishApprovalCall(t, h, 3); payload["approval"].(map[string]any)["reused"] != nil {
			t.Fatalf("the waiting call was asked but recorded reuse: %v", payload)
		}
	})
	t.Run("waiter canceled", func(t *testing.T) {
		root := approvalReuseProject(t)
		h := startApprovalReuse(t, root)
		sendApprovalCall(t, h, 2, "run_test", args)
		form := h.next(t)
		sendApprovalCall(t, h, 3, "run_test", args)
		assertNoForm(t, h)
		h.send(t, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":3}}`)
		assertNoForm(t, h)
		answerApprovalTest(t, h, form, "accept", true)
		finishApprovalCall(t, h, 2)
		h.in.Close()
		<-h.done
		if got := approvalLaunches(t, root); got != 1 {
			t.Fatalf("launches = %d, want only the approved call", got)
		}
	})
}

// A reused approval is still bound to the inputs captured for its own call.
func TestMCPApprovalReuseRechecksBeforeLaunch(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spec, worker := filepath.Join(root, "a.spec.ts"), filepath.Join(root, "worker")
	writeTestFile(t, spec, "export {};\n")
	writeTestFile(t, worker, "// worker\n")
	ctx := context.Background()
	server := mcpServer{root: root, out: io.Discard, approval: mcpApproval{mode: approvalElicit, reuse: true, elicitation: true}}
	job := runner.Job{Spec: spec, WorkDir: root, Adapter: "playwright", Command: []string{worker, "test"}}
	execution := []approvalExecution{{Job: job, PassEnvValues: map[string]string{}, Timeout: time.Minute}}
	server.approval.timeout = 50 * time.Millisecond
	if _, err := server.approveExecution(ctx, "run_test", spec, "", nil, execution, true, nil); err == nil {
		t.Fatal("an unanswered form approved a launch")
	}
	server.approval.timeout = time.Minute
	approve := func(reusable bool) (approvedExecution, error) {
		answered := make(chan struct{})
		stop := make(chan struct{})
		go func() {
			defer close(answered)
			for {
				select {
				case <-stop:
					return
				case <-time.After(time.Millisecond):
				}
				server.mu.Lock()
				for id, reply := range server.approval.pending {
					delete(server.approval.pending, id)
					reply <- mcpMessage{Result: json.RawMessage(`{"action":"accept","content":{"approved":true}}`)}
				}
				server.mu.Unlock()
			}
		}()
		approved, err := server.approveExecution(ctx, "run_test", spec, "", nil, execution, reusable, nil)
		close(stop)
		<-answered
		return approved, err
	}
	if approved, err := approve(true); err != nil || approved.record.Reused {
		t.Fatal(approved.record, err)
	}
	// A launch that is not reusable neither uses nor leaves an approval.
	if approved, err := approve(false); err != nil || approved.record.Reused {
		t.Fatal(approved.record, err)
	}
	approved, err := server.approveExecution(ctx, "run_test", spec, "", nil, execution, true, nil)
	if err != nil || !approved.record.Reused {
		t.Fatal(approved.record, err)
	}
	if err := approved.check(ctx, 0, job, map[string]string{}); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, spec, "export {}; \n")
	if err := approved.check(ctx, 0, job, map[string]string{}); !errors.Is(err, errApprovalDrift) {
		t.Fatal("a reused approval launched an edited spec", err)
	}
	if approved, err := approve(false); err != nil || approved.record.Reused {
		t.Fatal(approved.record, err)
	}
	if approved, err := approve(true); err != nil || approved.record.Reused {
		t.Fatal("reused an approval given to a launch that is not reusable", err)
	}
}

func TestMCPApprovalReuseAsksForEveryHealCandidate(t *testing.T) {
	original := "import { test, expect } from '@playwright/test';\ntest('save', async ({ page }) => {\n  await page.locator('#old').click();\n  await expect(page.locator('#other')).toBeVisible();\n});\n"
	candidate := strings.Replace(original, "#old", "#new", 1)
	passed := `{"stats":{"duration":1},"suites":[{"specs":[{"tests":[{"status":"expected","results":[{"status":"passed"}]}]}]}]}`
	failed := `{"stats":{"duration":1},"suites":[{"specs":[{"tests":[{"status":"unexpected","results":[{"status":"failed","error":{"message":"TimeoutError: locator.click: Timeout 1000ms exceeded.\nCall log:\n  - waiting for locator(\u0027#old\u0027)"}}]}]}]}]}`
	root := writeProject(t, `case "$2" in
  *9lives-heal-*)
    printf '%s' '`+passed+`' > "$PLAYWRIGHT_JSON_OUTPUT_FILE"
    exit 0 ;;
esac
printf '%s' '`+failed+`' > "$PLAYWRIGHT_JSON_OUTPUT_FILE"
exit 1
`, map[string]string{"login.spec.ts": original})
	var server *mcpServer
	h := startApprovalReuse(t, root, func(s *mcpServer) {
		server = s
		s.provider = scriptedProvider{"```typescript\n" + candidate + "```"}
	})
	for call, want := range []int{2, 1, 1} {
		sendApprovalCall(t, h, call+2, "heal_test", map[string]any{"spec": "login.spec.ts"})
		forms, payload := finishApprovalCall(t, h, call+2)
		reused, _ := payload["approval"].(map[string]any)["reused"].(bool)
		if forms != want || payload["state"] != "verified" || reused != (call > 0) {
			t.Fatalf("heal %d: forms=%d payload=%v", call, forms, payload)
		}
		raw, err := os.ReadFile(payload["verified"].(map[string]any)["receipt"].(string))
		var receipt runner.Receipt
		if err != nil || json.Unmarshal(raw, &receipt) != nil || receipt.Approval == nil || receipt.Approval.Reused || receipt.Approval.ApprovedAt == nil {
			t.Fatalf("candidate receipt: %v %+v", err, receipt.Approval)
		}
	}
	// An approved original does not carry a candidate past a refusal.
	sendApprovalCall(t, h, 9, "heal_test", map[string]any{"spec": "login.spec.ts"})
	answerApprovalTest(t, h, h.next(t), "decline", false)
	if reply := approvalToolText(t, h.next(t)); !strings.Contains(reply, "declined") || strings.Contains(reply, `"state":"verified"`) {
		t.Fatal(reply)
	}
	h.in.Close()
	<-h.done
	if len(server.approval.grants) != 1 {
		t.Fatalf("remembered %d approvals, want only the original's", len(server.approval.grants))
	}
}

func TestMCPApprovalReuseConfirm(t *testing.T) {
	for _, tc := range []struct {
		name   string
		args   map[string]any
		second int
	}{
		{"environments", map[string]any{"unfixed_env": map[string]string{confirmVariantKey: "bad"}, "fixed_env": map[string]string{confirmVariantKey: ""}}, 0},
		{"commits", map[string]any{"unfixed": "HEAD~1"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _, _ := confirmRepository(t)
			worker := &fakeConfirmWorker{outcome: shopOutcome}
			if tc.name == "environments" {
				worker = &fakeConfirmWorker{runEnv: func(job runner.Job) runner.ProcessOutput {
					output := runner.ProcessOutput{Executed: true}
					if job.Env[confirmVariantKey] != "" {
						output.ExitCode = 1
					}
					return output
				}}
			}
			confirmExecutor = worker
			t.Cleanup(func() { confirmExecutor = nil })
			h := startApprovalReuse(t, root, func(s *mcpServer) { s.allowEnv = []string{confirmVariantKey} })
			tc.args["spec"] = "tests/repro.spec.ts"
			for call, want := range []int{1, tc.second} {
				sendApprovalCall(t, h, call+2, "confirm_finding", tc.args)
				forms, payload := finishApprovalCall(t, h, call+2)
				approval, _ := payload["approval"].(map[string]any)
				reused, _ := approval["reused"].(bool)
				if forms != want || reused != (want == 0) || payload["report"].(map[string]any)["verdict"] != "confirmed" {
					t.Fatalf("comparison %d: forms=%d payload=%v", call, forms, payload)
				}
			}
			if tc.name == "environments" {
				tc.args["unfixed_env"] = map[string]string{confirmVariantKey: "worse"}
				sendApprovalCall(t, h, 9, "confirm_finding", tc.args)
				if forms, _ := finishApprovalCall(t, h, 9); forms != 1 {
					t.Fatalf("changed variant: forms=%d", forms)
				}
			}
		})
	}
}

func TestMCPApprovalReuseFlag(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{"--approval-reuse=inputs"},
		{"--approval-reuse="},
		{"--execution-approval=unattended", "--approval-reuse=inputs"},
		{"--execution-approval=elicit", "--approval-reuse="},
		{"--execution-approval=elicit", "--approval-reuse=always"},
	} {
		var out, errOut bytes.Buffer
		if code := mcpCommand(args, strings.NewReader(""), &out, &errOut); code != exitUsage || !strings.Contains(errOut.String(), "--approval-reuse must be inputs and requires --execution-approval=elicit") {
			t.Fatalf("%v: code=%d stderr=%q", args, code, errOut.String())
		}
	}
	initialize := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":%q,"capabilities":{"elicitation":{}}}}`+"\n", mcpLatestProtocol)
	for _, reuse := range []bool{false, true} {
		args := []string{"--provider=none", "--execution-approval=elicit"}
		if reuse {
			args = append(args, "--approval-reuse=inputs")
		}
		var out, errOut bytes.Buffer
		if code := mcpCommand(args, strings.NewReader(initialize), &out, &errOut); code != 0 {
			t.Fatalf("%v: code=%d stderr=%q", args, code, errOut.String())
		}
		const disclosure = "reused for unchanged inputs"
		if strings.Contains(out.String(), disclosure) != reuse || strings.Contains(errOut.String(), disclosure) != reuse {
			t.Fatalf("%v: reuse disclosed wrongly", args)
		}
	}
}
