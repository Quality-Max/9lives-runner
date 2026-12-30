package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/confirm"
	"github.com/Quality-Max/9lives-runner/internal/runner"
	"github.com/Quality-Max/9lives-runner/internal/strictjson"
)

const (
	approvalLegacy     = "legacy"
	approvalElicit     = "elicit"
	approvalUnattended = "unattended"
	approvalReuseInput = "inputs"
	approvalTTL        = 2 * time.Minute

	// approvalReuseScope is shown on every form whose acceptance is reusable.
	approvalReuseScope = "Approval also covers later calls with the same SHA-256, without asking again, until this server stops. " +
		"The SHA-256 covers only the captured inputs. Changes to modules imported through a path alias or a computed import, to data files, or to installed dependencies can go unnoticed and run without another form."
)

var executionAnnotations = map[string]any{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false, "openWorldHint": true}

type mcpApproval struct {
	mode        string
	key         [32]byte
	client      string
	elicitation bool
	initialized bool
	pending     map[string]chan mcpMessage
	timeout     time.Duration
	// reuse is set only from the server's startup flags. grants holds the
	// digests a client accepted or is being asked about. It is guarded by the
	// server's mu and is never written to disk.
	reuse  bool
	grants map[string]*approvalGrant
}

// approvalGrant is one digest's consent. done closes when its form settles;
// at stays zero unless the form was accepted.
type approvalGrant struct {
	done chan struct{}
	at   time.Time
}

func (a *mcpApproval) mechanism() string {
	if a.mode == "" {
		return approvalLegacy
	}
	return a.mode
}

func (a *mcpApproval) instructions() string {
	switch a.mechanism() {
	case approvalElicit:
		if a.reuse {
			return " Execution authorization: elicit, reused for unchanged inputs. The first execution of a launch digest requires client form approval, which covers identical executions until this server stops. Changed captured inputs, every commit comparison and every healing candidate require a new approval."
		}
		return " Execution authorization: elicit. Each execution requires client form approval."
	case approvalUnattended:
		return " Execution authorization: unattended. The process-start flag authorizes execution without prompting."
	default:
		return " Execution authorization: legacy. The server accepts execution calls without prompting."
	}
}

// initializeApproval is called by the transport reader. Locking makes the
// negotiated capability and the client label immutable for the session.
func (s *mcpServer) initializeApproval(protocol string, raw json.RawMessage) {
	var params struct {
		ClientInfo   struct{ Name string }
		Capabilities struct{ Elicitation map[string]json.RawMessage }
	}
	valid := json.Unmarshal(raw, &params) == nil
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.approval.initialized {
		return
	}
	s.approval.initialized = true
	s.approval.client = boundedTo(params.ClientInfo.Name, 128)
	// 2025-06-18 advertised form support through the elicitation object.
	s.approval.elicitation = valid && protocol == mcpLatestProtocol && params.Capabilities.Elicitation != nil
}

func (s *mcpServer) approvalReply(message mcpMessage, line []byte) {
	var id string
	if message.JSONRPC != "2.0" || json.Unmarshal(message.ID, &id) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if reply := s.approval.pending[id]; reply != nil {
		delete(s.approval.pending, id)
		if strictjson.Value(json.NewDecoder(bytes.NewReader(line))) != nil {
			message.Result = nil
		}
		reply <- message
	}
}

func (s *mcpServer) elicitApproval(ctx context.Context, prompt string) error {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return toolError{"could not create execution approval request"}
	}
	id := "9l-approval-" + hex.EncodeToString(nonce[:])
	reply := make(chan mcpMessage, 1)
	s.mu.Lock()
	if s.approval.pending == nil {
		s.approval.pending = make(map[string]chan mcpMessage)
	}
	s.approval.pending[id] = reply
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.approval.pending, id)
		s.mu.Unlock()
	}()
	if ctx.Err() != nil {
		return toolError{"execution approval expired or was canceled"}
	}
	s.send(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": "elicitation/create",
		"params": map[string]any{
			"message": prompt,
			"requestedSchema": map[string]any{
				"type": "object", "required": []string{"approved"},
				"properties": map[string]any{"approved": map[string]any{"type": "boolean", "title": "Approve execution"}},
			},
		},
	})
	select {
	case message := <-reply:
		if ctx.Err() != nil {
			return toolError{"execution approval expired or was canceled"}
		}
		var result, fields map[string]json.RawMessage
		var action string
		var approved bool
		if len(message.Error) == 0 &&
			json.Unmarshal(message.Result, &result) == nil &&
			json.Unmarshal(result["action"], &action) == nil && action == "accept" &&
			json.Unmarshal(result["content"], &fields) == nil &&
			json.Unmarshal(fields["approved"], &approved) == nil && approved {
			return nil
		}
		return toolError{"execution approval was declined, canceled, or invalid"}
	case <-ctx.Done():
		return toolError{"execution approval expired or was canceled"}
	}
}

// claimApproval returns the time an identical launch was approved, or a new
// grant whose form the caller must present and settle. Callers arriving while
// that form is open wait for it: acceptance covers them, anything else leaves
// each to ask for itself. ctx bounds the whole wait, however many forms for
// the digest open and close in it.
func (s *mcpServer) claimApproval(ctx context.Context, digest string) (time.Time, *approvalGrant, error) {
	for ctx.Err() == nil {
		s.mu.Lock()
		current := s.approval.grants[digest]
		if current == nil {
			if s.approval.grants == nil {
				s.approval.grants = make(map[string]*approvalGrant)
			}
			grant := &approvalGrant{done: make(chan struct{})}
			s.approval.grants[digest] = grant
			s.mu.Unlock()
			return time.Time{}, grant, nil
		}
		s.mu.Unlock()
		select {
		case <-current.done:
			if !current.at.IsZero() && ctx.Err() == nil {
				return current.at, nil, nil
			}
		case <-ctx.Done():
		}
	}
	return time.Time{}, nil, toolError{"execution approval expired or was canceled"}
}

// settleApproval publishes an accepted form's time, or, for the zero time,
// forgets the digest so that the next identical call asks.
func (s *mcpServer) settleApproval(digest string, grant *approvalGrant, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	grant.at = at
	if at.IsZero() {
		delete(s.approval.grants, digest)
	}
	close(grant.done)
}

// approvalExecution is populated beside ExecuteOptions, after final option
// resolution. PassEnvValues may hold the exact per-call snapshot; nil uses
// the process environment. Extra holds additional resolved options (including
// per-variant settings), and is committed privately along with environment.
type approvalExecution struct {
	Job                runner.Job
	PassEnv            []string
	PassEnvValues      map[string]string
	BrowserOrigins     []string
	Timeout            time.Duration
	Extra              any
	ExpectedSpecSHA256 string
}

type approvalFile struct {
	Path     string
	Resolved string
	SHA256   string
}

type approvalLaunch struct {
	Target                                                       string `json:"target,omitempty"`
	Spec, Config, Executable, Runtime, Interpreter, Reporter     approvalFile
	WorkDir, ResolvedWorkDir, Root, Commit, Branch, Dependencies string
	Adapter, Selection, ConfigDependencies                       string
	Command, PassEnv                                             []string
	OptionsCommitment                                            string
	Timeout                                                      time.Duration
}

var (
	errApprovalDrift   = errors.New("execution approval digest mismatch; approved inputs changed")
	errApprovalExpired = errors.New("execution approval expired or was canceled; execution refused")
)

func (s *mcpServer) approvalSnapshot(ctx context.Context, execution approvalExecution, values map[string]string) (approvalLaunch, error) {
	job := execution.Job
	launch := approvalLaunch{Target: job.Target, WorkDir: job.WorkDir, Command: job.Command, Timeout: execution.Timeout, Adapter: job.Adapter, Selection: job.Selection}
	var err error
	launch.ResolvedWorkDir, err = filepath.EvalSymlinks(job.WorkDir)
	if err != nil {
		return launch, err
	}
	launch.PassEnv = slices.Clone(execution.PassEnv)
	slices.Sort(launch.PassEnv)
	launch.PassEnv = slices.Compact(launch.PassEnv)
	if values == nil {
		values = execution.PassEnvValues
	}
	if values == nil {
		values = make(map[string]string)
		for _, name := range launch.PassEnv {
			if value, ok := os.LookupEnv(name); ok {
				values[name] = value
			}
		}
	}
	raw, err := json.Marshal([]any{approvalEnvironment(values), execution.BrowserOrigins, execution.Extra, approvalEnvironment(job.Env)})
	if err != nil {
		return launch, err
	}
	mac := hmac.New(sha256.New, s.approval.key[:])
	mac.Write(raw)
	launch.OptionsCommitment = hex.EncodeToString(mac.Sum(nil))

	launch.Spec.Path = job.Spec
	launch.Spec.Resolved, err = filepath.EvalSymlinks(job.Spec)
	if err != nil {
		return launch, err
	}
	launch.Root = job.WorkDir
	workspace := s.workspace
	if workspace == "" {
		workspace = s.root
	}
	if rel, err := filepath.Rel(workspace, launch.Spec.Resolved); workspace != "" && err == nil && filepath.IsLocal(rel) {
		launch.Root = workspace
	}
	for dir := filepath.Dir(launch.Spec.Resolved); ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			launch.Root = dir
			launch.Commit, launch.Branch, err = (confirm.Repository{Root: dir}).ExecutionRevision(ctx)
			if err != nil {
				return launch, err
			}
			break
		} else if !os.IsNotExist(err) {
			return launch, err
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	launch.Root, err = filepath.EvalSymlinks(launch.Root)
	if err != nil {
		return launch, err
	}
	launch.Spec.SHA256, launch.Dependencies, err = runner.CaptureExecutionSource(ctx, launch.Root, launch.Spec.Resolved)
	if err != nil {
		return launch, err
	}
	if execution.ExpectedSpecSHA256 != "" && execution.ExpectedSpecSHA256 != launch.Spec.SHA256 {
		return launch, errApprovalDrift
	}
	config, err := approvalConfig(job)
	if err != nil {
		return launch, err
	}
	for dest, path := range map[*approvalFile]string{&launch.Config: config, &launch.Executable: job.Command[0]} {
		*dest, err = approvalHashFile(path)
		if err != nil {
			return launch, err
		}
	}
	if launch.Config.Resolved != "" {
		configRoot := launch.Root
		if rel, err := filepath.Rel(configRoot, launch.Config.Resolved); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			configRoot = filepath.Dir(launch.Config.Resolved)
		}
		configHash, dependencies, err := runner.CaptureExecutionSource(ctx, configRoot, launch.Config.Resolved)
		if err != nil || configHash != launch.Config.SHA256 {
			return launch, errApprovalDrift
		}
		launch.ConfigDependencies = dependencies
	}
	// POSIX Playwright uses the installed CLI's shebang. Bind the Node
	// interpreter selected by the worker's effective PATH.
	file, err := os.Open(launch.Executable.Resolved)
	if err != nil {
		return launch, err
	}
	first, _ := bufio.NewReader(file).ReadSlice('\n')
	file.Close()
	if strings.TrimSpace(string(first)) == "#!/usr/bin/env node" {
		node, err := approvalNode(job, values)
		if err != nil {
			return launch, err
		}
		if launch.Interpreter, err = approvalHashFile(node); err != nil {
			return launch, err
		}
	}
	// The Windows adapter starts Node with the installed JS entry point.
	if len(job.Command) > 2 && job.Command[2] == "test" {
		if launch.Runtime, err = approvalHashFile(job.Command[1]); err != nil {
			return launch, err
		}
	}
	for _, arg := range job.Command {
		if reporter, ok := strings.CutPrefix(arg, "--reporter="); ok && filepath.IsAbs(reporter) {
			if launch.Reporter, err = approvalHashFile(reporter); err != nil {
				return launch, err
			}
		}
	}
	return launch, ctx.Err()
}

// approvalEnvironment lists variables by name as bytes. JSON strings replace
// invalid UTF-8, which a Unix value may hold, so two values that differ for
// the worker could otherwise share a commitment.
func approvalEnvironment(values map[string]string) [][2][]byte {
	pairs := make([][2][]byte, 0, len(values))
	for _, name := range slices.Sorted(maps.Keys(values)) {
		pairs = append(pairs, [2][]byte{[]byte(name), []byte(values[name])})
	}
	return pairs
}

func approvalNode(job runner.Job, values map[string]string) (string, error) {
	path, present := os.LookupEnv("PATH")
	if value, ok := values["PATH"]; ok {
		path, present = value, true
	}
	if value, ok := job.Env["PATH"]; ok {
		path, present = value, true
	}
	if !present {
		return "", errors.New("cannot establish Node interpreter without PATH")
	}
	for _, dir := range strings.Split(path, string(filepath.ListSeparator)) {
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(job.WorkDir, dir)
		}
		candidate := filepath.Join(dir, "node")
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
			return candidate, nil
		}
	}
	return "", errors.New("cannot resolve Node interpreter in the worker PATH")
}

func approvalConfig(job runner.Job) (string, error) {
	for _, arg := range job.Command {
		if path, ok := strings.CutPrefix(arg, "--config="); ok {
			return path, nil
		}
	}
	// Playwright looks in cwd, in this order, when no config was passed.
	for _, ext := range []string{"ts", "js", "mts", "mjs", "cts", "cjs"} {
		path := filepath.Join(job.WorkDir, "playwright.config."+ext)
		if _, err := os.Stat(path); err == nil {
			return path, nil
		} else if !os.IsNotExist(err) {
			return "", err
		}
	}
	return "", nil
}

func approvalHashFile(path string) (result approvalFile, err error) {
	if path == "" {
		return result, nil
	}
	result.Path = path
	result.Resolved, err = filepath.EvalSymlinks(path)
	if err != nil {
		return result, err
	}
	const limit = 256 << 20
	info, err := os.Stat(result.Resolved)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return result, errors.New("execution input is not a bounded regular file")
	}
	file, err := os.Open(result.Resolved)
	if err != nil {
		return result, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return result, errors.New("execution input changed while opening")
	}
	hash := sha256.New()
	if n, err := io.Copy(hash, io.LimitReader(file, limit+1)); err != nil || n > limit {
		return result, errors.New("execution input could not be hashed")
	}
	result.SHA256 = hex.EncodeToString(hash.Sum(nil))
	return result, nil
}

type approvedExecution struct {
	record *runner.ExecutionApproval
	check  func(context.Context, int, runner.Job, map[string]string) error
}

func (a approvedExecution) attach(options *runner.ExecuteOptions, index int) {
	options.Approval = a.record
	if a.check != nil {
		options.BeforeLaunch = func(ctx context.Context, job runner.Job, values map[string]string) error {
			return a.check(ctx, index, job, values)
		}
	}
}

// approveExecution authorizes executions as one launch. reusable lets a server
// started with approval reuse skip the form for a digest already accepted, and
// remember this one; healing candidates and commit comparisons are never reusable.
func (s *mcpServer) approveExecution(ctx context.Context, tool, spec, effects string, details any, executions []approvalExecution, reusable bool, recheck func(context.Context) error) (approvedExecution, error) {
	s.mu.Lock()
	client, capable := s.approval.client, s.approval.elicitation
	s.mu.Unlock()
	record := &runner.ExecutionApproval{Mechanism: s.approval.mechanism(), Client: client}
	if record.Mechanism == approvalLegacy {
		return approvedExecution{record: record}, nil
	}
	if record.Mechanism == approvalElicit && !capable {
		return approvedExecution{}, toolError{"execution approval requires an MCP client with form elicitation"}
	}
	lifetime := s.approval.timeout
	if lifetime == 0 {
		lifetime = approvalTTL
	}
	expiry := time.Now().Add(lifetime)
	approvalCtx, cancel := context.WithDeadline(ctx, expiry)
	defer cancel()
	snapshots := make([]approvalLaunch, len(executions))
	workspace := s.workspace
	if workspace == "" {
		workspace = s.root
	}
	var prompt strings.Builder
	fmt.Fprintf(&prompt, "%s will execute %s with your user permissions and network reach. %s\nWorkspace: %s", tool, spec, effects, workspace)
	for i, execution := range executions {
		var err error
		snapshots[i], err = s.approvalSnapshot(approvalCtx, execution, nil)
		if errors.Is(err, errApprovalDrift) {
			return approvedExecution{}, toolError{err.Error()}
		}
		if err != nil {
			return approvedExecution{}, toolError{"execution inputs could not be captured for approval"}
		}
		snapshot := snapshots[i]
		fmt.Fprintf(&prompt, "\nLaunch %d: %s; adapter: %s; config: %s; timeout: %s; pass-env names: %s", i+1, snapshot.Spec.Path, snapshot.Adapter, snapshot.Config.Path, snapshot.Timeout, strings.Join(snapshot.PassEnv, ", "))
		if snapshot.Target != "" {
			fmt.Fprintf(&prompt, "; target: %s", snapshot.Target)
		}
		if len(execution.BrowserOrigins) != 0 {
			fmt.Fprintf(&prompt, "; allowed browser origins: %s", strings.Join(execution.BrowserOrigins, ", "))
		}
	}
	raw, err := json.Marshal([]any{"9l-mcp-approval-v1", workspace, s.root, tool, spec, details, snapshots})
	if err != nil {
		return approvedExecution{}, toolError{"execution inputs could not be encoded for approval"}
	}
	sum := sha256.Sum256(raw)
	record.Digest = hex.EncodeToString(sum[:])
	if record.Mechanism == approvalElicit {
		reusable = reusable && s.approval.reuse
		var at time.Time
		var grant *approvalGrant
		if reusable {
			if at, grant, err = s.claimApproval(approvalCtx, record.Digest); err != nil {
				return approvedExecution{}, err
			}
			if grant != nil {
				// Waiting for another call's form may have used up this
				// call's window; its own form gets a full one.
				var cancel context.CancelFunc
				approvalCtx, cancel = context.WithTimeout(ctx, lifetime)
				defer cancel()
			}
			fmt.Fprint(&prompt, "\n"+approvalReuseScope)
		}
		record.Reused = !at.IsZero()
		if !record.Reused {
			fmt.Fprintf(&prompt, "\nSHA-256: %s", record.Digest)
			// JSON preserves the digest and text boundaries. Strip terminal escapes
			// from displayed paths and labels before handing them to the host.
			err := s.elicitApproval(approvalCtx, runner.StripTerminalEscapes(prompt.String()))
			if err == nil {
				at = time.Now().UTC()
			}
			if grant != nil {
				s.settleApproval(record.Digest, grant, at)
			}
			if err != nil {
				return approvedExecution{}, err
			}
		}
		if s.approval.reuse {
			record.ApprovedAt = &at
		}
	}
	// Allow a comparison's second launch the time budget already approved
	// for its first launch, in addition to the fresh launch window.
	launchExpiry := time.Now().Add(lifetime)
	return approvedExecution{record: record, check: func(ctx context.Context, index int, job runner.Job, values map[string]string) error {
		if record.Mechanism == approvalElicit {
			deadline := launchExpiry
			if index > 0 {
				deadline = deadline.Add(executions[0].Timeout)
			}
			var cancel context.CancelFunc
			ctx, cancel = context.WithDeadline(ctx, deadline)
			defer cancel()
		}
		if ctx.Err() != nil {
			return errApprovalExpired
		}
		if recheck != nil && recheck(ctx) != nil {
			if ctx.Err() != nil {
				return errApprovalExpired
			}
			return errApprovalDrift
		}
		// Before the first launch, recheck every approved side of a comparison.
		// Subsequent launches verify their own inputs after the earlier run.
		for i, execution := range executions {
			var actualValues map[string]string
			if i == index {
				if job.Spec != execution.Job.Spec || job.WorkDir != execution.Job.WorkDir || job.Adapter != execution.Job.Adapter || job.Selection != execution.Job.Selection || !slices.Equal(job.Command, execution.Job.Command) {
					return errApprovalDrift
				}
				execution.Job = job
				actualValues = values
			} else if index != 0 {
				continue
			}
			actual, err := s.approvalSnapshot(ctx, execution, actualValues)
			if ctx.Err() != nil {
				return errApprovalExpired
			}
			if err != nil {
				return errApprovalDrift
			}
			got, _ := json.Marshal(actual)
			expected, _ := json.Marshal(snapshots[i])
			if !bytes.Equal(got, expected) {
				return errApprovalDrift
			}
		}
		if ctx.Err() != nil {
			return errApprovalExpired
		}
		return nil
	}}, nil
}

func (s *mcpServer) setConfirmApproval(options *confirmOptions) {
	if s.approval.mechanism() == approvalLegacy {
		s.mu.Lock()
		options.approval = &runner.ExecutionApproval{Mechanism: approvalLegacy, Client: s.approval.client}
		s.mu.Unlock()
		return
	}
	spec := options.spec
	options.approve = func(ctx context.Context, repo confirm.Repository, unfixed, fixed confirm.Revision, plans [2]runner.Plan) (approvedExecution, error) {
		effects := fmt.Sprintf("Compare unfixed commit %s with fixed commit %s.", unfixed.Commit, fixed.Commit)
		if options.environments != nil {
			effects = fmt.Sprintf("Compare the same working-tree spec at %s with the unfixed and fixed environment variants, in that order.", unfixed.Commit)
		} else if options.fixed == "" {
			effects = fmt.Sprintf("Compare unfixed commit %s with the working tree at %s.", unfixed.Commit, fixed.Commit)
		}
		executions := make([]approvalExecution, len(plans))
		for i, plan := range plans {
			env := options.sideEnv(i)
			executions[i] = approvalExecution{
				Job: plan.Jobs[0], Timeout: options.timeout, PassEnv: env.Names, PassEnvValues: env.Values,
				ExpectedSpecSHA256: repo.SpecSHA256(),
				BrowserOrigins:     options.allowedOrigins,
				Extra:              []any{options.workers, options.maxOutputBytes, options.environments != nil},
			}
		}
		recheck := func(ctx context.Context) error {
			file, err := approvalHashFile(spec)
			if err != nil || file.SHA256 != repo.SpecSHA256() || file.Resolved != spec {
				return errApprovalDrift
			}
			a, err := repo.Head(ctx)
			if options.environments == nil {
				a, err = repo.Resolve(ctx, unfixed.Ref)
			}
			if err != nil || a != unfixed.Commit {
				return errApprovalDrift
			}
			b, err := repo.Head(ctx)
			if options.fixed != "" {
				b, err = repo.Resolve(ctx, fixed.Ref)
			}
			if err != nil || b != fixed.Commit {
				return errApprovalDrift
			}
			return nil
		}
		if err := recheck(ctx); err != nil {
			return approvedExecution{}, toolError{err.Error()}
		}
		// Commit comparisons run from new checkouts and always ask.
		return s.approveExecution(ctx, "confirm_finding", spec, effects, []any{repo.Root, repo.SpecSHA256(), unfixed.Commit, fixed.Commit, options.fixed == ""}, executions, options.environments != nil, recheck)
	}
}
