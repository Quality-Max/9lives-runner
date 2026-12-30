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
func finishApprovalCall(t *testing.T, h *mcpHarness, id int, inspect ...func(form string)) (int, map[string]any) {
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
		for _, check := range inspect {
			check(message["params"].(map[string]any)["message"].(string))
		}
		answerApprovalTest(t, h, message, "accept", true)
	}
}

// offersReuse reports whether a form asks for reusable consent, and fails if
// such a form leaves out what the digest does not cover.
func offersReuse(t *testing.T, form string) bool {
	t.Helper()
	if !strings.Contains(form, "also covers later calls") {
		return false
	}
	for _, uncovered := range []string{"only the captured inputs", "path alias", "computed import", "data files", "installed dependencies", "without another form"} {
		if !strings.Contains(form, uncovered) {
			t.Fatalf("reusable form does not mention %q: %s", uncovered, form)
		}
	}
	return true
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
		forms, payload := finishApprovalCall(t, h, id, func(form string) {
			if !offersReuse(t, form) {
				t.Fatalf("form does not ask for reusable consent: %s", form)
			}
		})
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
				forms, payload := finishApprovalCall(t, h, id, func(form string) {
					if offersReuse(t, form) {
						t.Fatalf("single-use form offers reuse: %s", form)
					}
				})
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
		var reusable []bool
		forms, payload := finishApprovalCall(t, h, call+2, func(form string) { reusable = append(reusable, offersReuse(t, form)) })
		if reusable[len(reusable)-1] || (call == 0 && !reusable[0]) {
			t.Fatalf("heal %d: forms offering reuse = %v", call, reusable)
		}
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
			var server *mcpServer
			h := startApprovalReuse(t, root, func(s *mcpServer) { server, s.allowEnv = s, []string{confirmVariantKey} })
			environments, last := tc.name == "environments", ""
			tc.args["spec"] = "tests/repro.spec.ts"
			for call, want := range []int{1, tc.second} {
				sendApprovalCall(t, h, call+2, "confirm_finding", tc.args)
				forms, payload := finishApprovalCall(t, h, call+2, func(form string) {
					if offersReuse(t, form) != environments {
						t.Fatalf("form offers reuse = %t: %s", !environments, form)
					}
				})
				approval, _ := payload["approval"].(map[string]any)
				reused, _ := approval["reused"].(bool)
				if forms != want || reused != (want == 0) || payload["report"].(map[string]any)["verdict"] != "confirmed" {
					t.Fatalf("comparison %d: forms=%d payload=%v", call, forms, payload)
				}
				at, _ := approval["approvedAt"].(string)
				if at == "" || (call > 0 && (at == last) != environments) {
					t.Fatalf("comparison %d: approvedAt %q after %q", call, at, last)
				}
				last = at
			}
			if environments {
				tc.args["unfixed_env"] = map[string]string{confirmVariantKey: "worse"}
				sendApprovalCall(t, h, 9, "confirm_finding", tc.args)
				if forms, _ := finishApprovalCall(t, h, 9); forms != 1 {
					t.Fatalf("changed variant: forms=%d", forms)
				}
			}
			h.in.Close()
			<-h.done
			if want := map[bool]int{true: 2, false: 0}[environments]; len(server.approval.grants) != want {
				t.Fatalf("remembered %d approvals, want %d", len(server.approval.grants), want)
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

const (
	invalidUTF8Value     = "synthetic-\xff"
	replacementCharValue = "synthetic-\uFFFD"
)

// JSON strings cannot tell these values apart; the worker can.
func TestMCPApprovalReuseDistinguishesInvalidUTF8(t *testing.T) {
	// Per-call overrides may not use the reserved NINELIVES_ prefix.
	const name = "REUSE_FIXTURE_VALUE"
	root := approvalReuseProject(t)
	t.Setenv(name, invalidUTF8Value)
	h := startApprovalReuse(t, root, func(s *mcpServer) {
		s.passEnv, s.allowEnv = []string{name}, []string{name}
	})
	startup := map[string]any{"spec": "local.spec.ts"}
	override := map[string]any{"spec": "local.spec.ts", "env": map[string]string{name: replacementCharValue}}
	for call, step := range []struct {
		args  map[string]any
		forms int
	}{{startup, 1}, {startup, 0}, {override, 1}, {override, 0}, {startup, 0}} {
		sendApprovalCall(t, h, call+2, "run_test", step.args)
		forms, payload := finishApprovalCall(t, h, call+2, func(form string) {
			if strings.Contains(form, "synthetic-") {
				t.Fatal("form discloses a forwarded value")
			}
		})
		raw, err := os.ReadFile(runReceiptPath(payload))
		if err != nil || forms != step.forms || bytes.Contains(raw, []byte("synthetic-")) || strings.Contains(mustJSON(t, payload), "synthetic-") {
			t.Fatalf("call %d: forms=%d want %d, err=%v", call, forms, step.forms, err)
		}
	}
	if got := approvalLaunches(t, root); got != 5 {
		t.Fatalf("launches = %d, want 5", got)
	}
}

func TestMCPApprovalPrelaunchDistinguishesInvalidUTF8(t *testing.T) {
	server, job := approvalReuseUnit(t)
	server.approval.mode = approvalUnattended
	values := func(value string) map[string]string { return map[string]string{approvalReuseEnv: value} }
	ctx := context.Background()
	job.Env = values(invalidUTF8Value)
	execution := approvalExecution{Job: job, PassEnv: []string{approvalReuseEnv}, PassEnvValues: values(invalidUTF8Value), Timeout: time.Minute}
	approved, err := server.approveExecution(ctx, "run_test", job.Spec, "", nil, []approvalExecution{execution}, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := approved.check(ctx, 0, job, values(invalidUTF8Value)); err != nil {
		t.Fatal("unchanged values were refused", err)
	}
	if err := approved.check(ctx, 0, job, values(replacementCharValue)); !errors.Is(err, errApprovalDrift) {
		t.Fatal("a changed forwarded value was launched", err)
	}
	changed := job
	changed.Env = values(replacementCharValue)
	if err := approved.check(ctx, 0, changed, values(invalidUTF8Value)); !errors.Is(err, errApprovalDrift) {
		t.Fatal("a changed job value was launched", err)
	}
}

// approvalReuseUnit is a reuse server without a transport, and one job.
func approvalReuseUnit(t *testing.T) (*mcpServer, runner.Job) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spec, worker := filepath.Join(root, "a.spec.ts"), filepath.Join(root, "worker")
	writeTestFile(t, spec, "export {};\n")
	writeTestFile(t, worker, "// worker\n")
	return &mcpServer{root: root, out: io.Discard, approval: mcpApproval{mode: approvalElicit, reuse: true, elicitation: true}},
		runner.Job{Spec: spec, WorkDir: root, Adapter: "playwright", Command: []string{worker, "test"}}
}

type approvalOutcome struct {
	approved approvedExecution
	err      error
	elapsed  time.Duration
}

// holdApproval opens the job's digest as another call's form would, and
// returns it with a function that starts a call for the same digest.
func holdApproval(t *testing.T, server *mcpServer, job runner.Job) (string, *approvalGrant, func(context.Context) <-chan approvalOutcome) {
	t.Helper()
	call := func(ctx context.Context) <-chan approvalOutcome {
		outcome := make(chan approvalOutcome, 1)
		go func() {
			start := time.Now()
			approved, err := server.approveExecution(ctx, "run_test", job.Spec, "", nil, []approvalExecution{{Job: job, PassEnvValues: map[string]string{}, Timeout: time.Minute}}, true, nil)
			outcome <- approvalOutcome{approved, err, time.Since(start)}
		}()
		return outcome
	}
	mode := server.approval.mode
	server.approval.mode = approvalUnattended
	probe := <-call(context.Background())
	server.approval.mode = mode
	if probe.err != nil {
		t.Fatal(probe.err)
	}
	_, grant, err := server.claimApproval(context.Background(), probe.approved.record.Digest)
	if err != nil || grant == nil {
		t.Fatal("could not hold the digest", err)
	}
	return probe.approved.record.Digest, grant, call
}

func pendingApprovals(server *mcpServer) (replies []chan mcpMessage) {
	server.mu.Lock()
	defer server.mu.Unlock()
	for _, reply := range server.approval.pending {
		replies = append(replies, reply)
	}
	return replies
}

// Declines that always lose the next form to another call must not keep a
// waiter past its own window, and an answer after that does not revive it.
func TestMCPApprovalReuseWaitIsBounded(t *testing.T) {
	server, job := approvalReuseUnit(t)
	const window = time.Second
	server.approval.timeout = window
	digest, grant, call := holdApproval(t, server, job)
	ctx, cancel := context.WithTimeout(context.Background(), 10*window)
	defer cancel()
	waiter := call(ctx)
	var outcome approvalOutcome
	for waiting := true; waiting; {
		select {
		case outcome = <-waiter:
			waiting = false
		case <-time.After(20 * time.Millisecond):
			// A decline whose digest a new contender claims at once.
			next := &approvalGrant{done: make(chan struct{})}
			server.mu.Lock()
			server.approval.grants[digest] = next
			close(grant.done)
			server.mu.Unlock()
			grant = next
		}
	}
	if outcome.err == nil || !strings.Contains(outcome.err.Error(), "expired") || outcome.elapsed < window/2 || outcome.elapsed > 5*window {
		t.Fatalf("waiter ended after %s with %v", outcome.elapsed, outcome.err)
	}
	if len(pendingApprovals(server)) != 0 {
		t.Fatal("an expired waiter opened a form")
	}
	at := time.Now().UTC()
	server.settleApproval(digest, grant, at)
	if outcome.approved.record != nil || outcome.approved.check != nil {
		t.Fatal("an expired waiter carries an approval")
	}
	if later := <-call(ctx); later.err != nil || !later.approved.record.Reused || !later.approved.record.ApprovedAt.Equal(at) {
		t.Fatalf("call after the late answer: %+v %v", later.approved.record, later.err)
	}
}

func TestMCPApprovalReuseWaitIsCancellable(t *testing.T) {
	server, job := approvalReuseUnit(t)
	digest, grant, call := holdApproval(t, server, job)
	ctx, cancel := context.WithCancel(context.Background())
	waiter := call(ctx)
	cancel()
	select {
	case outcome := <-waiter:
		if outcome.err == nil {
			t.Fatal("a canceled call was approved")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a canceled call kept waiting")
	}
	server.settleApproval(digest, grant, time.Time{})
	// Nor may a call that is already canceled claim the free digest.
	if _, claimed, err := server.claimApproval(ctx, digest); err == nil || claimed != nil || len(server.approval.grants) != 0 {
		t.Fatal("a canceled call claimed a form", err)
	}
}

// A call that waited most of its window still gets a full one for its form.
func TestMCPApprovalReuseWinnerGetsAFreshWindow(t *testing.T) {
	server, job := approvalReuseUnit(t)
	const window = 3 * time.Second
	server.approval.timeout = window
	digest, grant, call := holdApproval(t, server, job)
	waiter := call(context.Background())
	time.Sleep(window / 2)
	server.settleApproval(digest, grant, time.Time{})
	time.Sleep(window * 2 / 3) // past the window the call arrived with
	replies := pendingApprovals(server)
	if len(replies) != 1 {
		t.Fatalf("open forms = %d, want the winner's", len(replies))
	}
	replies[0] <- mcpMessage{Result: json.RawMessage(`{"action":"accept","content":{"approved":true}}`)}
	if outcome := <-waiter; outcome.err != nil || outcome.approved.record.Reused || outcome.elapsed < window {
		t.Fatalf("winner after %s: %+v %v", outcome.elapsed, outcome.approved.record, outcome.err)
	}
}

// Over the transport: the first form expires unanswered, the waiting call is
// asked, and a late answer to the first form approves neither.
func TestMCPApprovalReuseLateAnswer(t *testing.T) {
	root := approvalReuseProject(t)
	h := startApprovalReuse(t, root, func(s *mcpServer) { s.approval.timeout = 3 * time.Second })
	args := map[string]any{"spec": "local.spec.ts"}
	sendApprovalCall(t, h, 2, "run_test", args)
	first := h.next(t)
	time.Sleep(time.Second)
	sendApprovalCall(t, h, 3, "run_test", args)
	expired, asked := h.next(t), h.next(t)
	if expired["method"] != nil {
		expired, asked = asked, expired
	}
	if expired["id"] != float64(2) || !strings.Contains(approvalToolText(t, expired), "expired") {
		t.Fatalf("unanswered call: %v", expired)
	}
	answerApprovalTest(t, h, first, "accept", true)
	assertNoForm(t, h)
	if approvalLaunches(t, root) != 0 {
		t.Fatal("a late answer launched")
	}
	answerApprovalTest(t, h, asked, "accept", true)
	if forms, payload := finishApprovalCall(t, h, 3); forms != 0 || payload["approval"].(map[string]any)["reused"] != nil || approvalLaunches(t, root) != 1 {
		t.Fatalf("waiting call: forms=%d payload=%v", forms, payload)
	}
}
