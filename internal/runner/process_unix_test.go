//go:build unix

package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Output an exited process already wrote must reach the caller even when the
// reader falls behind; exec.Cmd.WaitDelay used to discard it 50ms after exit,
// which lost provider diagnostics and reported truncated stdout as success.
func TestOwnedCommandKeepsOutputWrittenBeforeExit(t *testing.T) {
	for _, status := range []string{"0", "1"} {
		stdout, stderr := &stalledSink{}, &stalledSink{}
		command := exec.Command("/bin/sh", "-c", "printf 'out-1\\n'; printf 'err-1\\n' >&2; sleep 0.2; printf 'out-2\\n'; printf 'err-2\\n' >&2; exit "+status)
		command.Stdout, command.Stderr = stdout, stderr
		err := RunOwnedCommand(context.Background(), command)
		if status == "0" && err != nil || status == "1" && (err == nil || !strings.Contains(err.Error(), "exit status 1")) {
			t.Fatalf("exit %s: err=%v", status, err)
		}
		if stdout.String() != "out-1\nout-2\n" || stderr.String() != "err-1\nerr-2\n" {
			t.Fatalf("exit %s lost output: stdout=%q stderr=%q", status, stdout.String(), stderr.String())
		}
	}
}

// A writer that left the owned process group can hold the pipe open forever;
// the drain stays bounded and keeps what the leader wrote.
func TestOwnedCommandBoundsOutputHeldOutsideTheGroup(t *testing.T) {
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("perl provides setsid for the escaped writer")
	}
	shortenOutputDrain(t, 200*time.Millisecond)
	var stdout bytes.Buffer
	// The leader exits only once the escaped writer has flushed its line and
	// left a marker: a fixed sleep let a slowly starting perl be stopped with
	// the group before it printed, on loaded hosted runners (#232).
	marker := filepath.Join(t.TempDir(), "written")
	command := exec.Command("/bin/sh", "-c", `perl -MPOSIX -e 'POSIX::setsid(); print "$$\n"; STDOUT->flush; open(my $m, ">", $ARGV[0]) or die; close $m; sleep 30' "$1" & i=0; while [ ! -e "$1" ] && [ $i -lt 200 ]; do sleep 0.05; i=$((i+1)); done; echo leader`, "sh", marker)
	command.Stdout = &stdout
	started := time.Now()
	if err := RunOwnedCommand(context.Background(), command); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("drain was not bounded: %s", elapsed)
	}
	// Both writers' lines are kept; their order depends on when perl starts,
	// which on a loaded machine can be after the leader has printed.
	var pid int
	leader := false
	for _, line := range strings.Fields(stdout.String()) {
		if line == "leader" {
			leader = true
		} else if n, err := strconv.Atoi(line); err == nil {
			pid = n
		}
	}
	if pid > 0 {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	if len(strings.Fields(stdout.String())) != 2 || !leader || pid == 0 {
		t.Fatalf("stdout=%q", stdout.String())
	}
}

// The drain window bounds only a pipe a writer outside the group still holds
// open. When every writer has exited, bytes already in the pipe must reach a
// slow sink however long it takes; cutting them and reporting exit 0 as
// success returned truncated output as complete.
func TestOwnedCommandKeepsPendingOutputPastTheDrainWindow(t *testing.T) {
	shortenOutputDrain(t, 100*time.Millisecond)
	stdout := &slowSink{delay: 400 * time.Millisecond}
	command := exec.Command("/bin/sh", "-c", "printf 'out-1\\n'; sleep 0.05; printf 'out-2\\n'; sleep 0.05; printf 'out-3\\n'")
	command.Stdout = stdout
	if err := RunOwnedCommand(context.Background(), command); err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "out-1\nout-2\nout-3\n" {
		t.Fatalf("pending output was cut: stdout=%q", stdout.String())
	}
}

// A sink that could not accept output fails an otherwise successful command,
// even when a writer outside the group keeps the other stream open until the
// drain window ends.
func TestOwnedCommandReportsSinkFailureWhileAnotherStreamIsHeld(t *testing.T) {
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("perl provides setsid for the escaped writer")
	}
	shortenOutputDrain(t, 200*time.Millisecond)
	stderr := &slowSink{}
	command := exec.Command("/bin/sh", "-c", `perl -MPOSIX -e 'POSIX::setsid(); print STDERR "$$\n"; STDERR->flush; sleep 30' >/dev/null & sleep 0.3; echo leader`)
	command.Stdout, command.Stderr = failingSink{}, stderr
	err := RunOwnedCommand(context.Background(), command)
	if pid, convErr := strconv.Atoi(strings.TrimSpace(stderr.String())); convErr == nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	if !errors.Is(err, errSinkRejected) {
		t.Fatalf("sink failure was not reported: err=%v stderr=%q", err, stderr.String())
	}
}

// escape is a leader command and the writer it starts outside its process tree.
type escape struct {
	*exec.Cmd
	base string
}

// escapedWriter returns a leader that starts perl, running body, in a new
// session the owned process tree does not adopt, and then, once released,
// runs after and exits. The leader double-forks, so perl's parent is gone.
//
// Until perl has left the group the runner rightly owns it and stops it with
// the group, which ends the output instead of holding it open. A perl that
// needed 0.7 s to start was still in the group at the next periodic snapshot,
// and the tests failed with no error at all (#232). So ps is wrapped: perl
// starts only after the start-up snapshot, periodic snapshots fail until it
// has escaped, which the runner tolerates, and the final one is always real.
// The test's cleanup kills the writer.
func escapedWriter(t *testing.T, body, after string) escape {
	t.Helper()
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("perl provides setsid for the escaped writer")
	}
	ps, err := exec.LookPath("ps")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	base := filepath.Join(dir, "writer")
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	wrapper := "#!/bin/sh\nbase=" + quote(base) + "\nps=" + quote(ps) + `
if [ -e "$base.escaped" ]; then exec "$ps" "$@"; fi
if [ -e "$base.observed" ]; then exit 1; fi
"$ps" "$@" && : > "$base.observed"
`
	if err := os.WriteFile(filepath.Join(dir, "ps"), []byte(wrapper), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := `while [ ! -e "$0.observed" ]; do sleep 0.01; done
(perl -MPOSIX -e 'POSIX::setsid(); open(my $f, ">", "$ARGV[0].tmp") or die; print $f $$; close $f; rename("$ARGV[0].tmp", "$ARGV[0].pid") or die; $| = 1; ` + body + `' "$0" &)
while [ ! -s "$0.pid" ]; do sleep 0.01; done
: > "$0.escaped"
while [ ! -e "$0.release" ]; do sleep 0.01; done
` + after
	writer := escape{exec.Command("/bin/sh", "-c", script, base), base}
	t.Cleanup(writer.kill)
	return writer
}

// kill stops the escaped writer, if it has escaped.
func (e escape) kill() {
	if pid := e.pid(); pid > 0 {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

// pid is the escaped writer's process, or zero before it has escaped.
func (e escape) pid() int {
	data, _ := os.ReadFile(e.base + ".pid")
	pid, _ := strconv.Atoi(string(data))
	return pid
}

// release lets the leader finish.
func (e escape) release(t *testing.T) {
	t.Helper()
	e.mark(t, "release")
}

// mark leaves a marker that the leader or the writer waits for.
func (e escape) mark(t *testing.T, name string) {
	t.Helper()
	if err := os.WriteFile(e.base+"."+name, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// run starts the command and waits until its output contains text. The
// context only bounds a fixture that never gets that far.
func (e escape) run(t *testing.T, ctx context.Context, stdout interface {
	io.Writer
	String() string
}, text string) <-chan error {
	t.Helper()
	e.Stdout = stdout
	ctx, cancel := context.WithCancel(ctx)
	result, ended := make(chan error, 1), make(chan struct{})
	go func() {
		defer close(ended)
		result <- RunOwnedCommand(ctx, e.Cmd)
	}()
	// However the test ends, stop the leader and the writer and wait for the
	// command. The test's own deferred cancel has already released a held sink.
	t.Cleanup(func() {
		cancel()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			e.kill()
			select {
			case <-ended:
				return
			default:
			}
			if time.Now().After(deadline) {
				t.Error("the command did not end with its test")
				return
			}
		}
	})
	for !strings.Contains(stdout.String(), text) {
		select {
		case err := <-result:
			t.Fatalf("command ended before %q was written: %v", text, err)
		case <-time.After(5 * time.Millisecond):
		}
	}
	return result
}

// endlessChunk is how many bytes endlessWriter writes at a time. The smallest
// pipe, one page on Linux, holds several.
const endlessChunk = 512

// endlessWriter is an escapedWriter body that, once .go exists, writes until
// its pipe is closed. It adds one byte to .written after each chunk, and
// leaves .cut when a write fails because nobody can read the pipe any more.
// The alarm ends it if the test process dies first.
const endlessWriter = `alarm 120; open(my $w, ">", "$ARGV[0].written") or die; $SIG{PIPE} = "IGNORE"; my $chunk = "y" x 512;
select(undef, undef, undef, 0.01) until -e "$ARGV[0].go";
while (1) {
  my $n = syswrite(STDOUT, $chunk);
  if (!defined $n) { if ($!{EPIPE}) { open(my $c, ">", "$ARGV[0].cut") or die; } last; }
  syswrite($w, ".") if $n == length $chunk;
}`

// written is how many bytes an endlessWriter has certainly put in its pipe.
func (e escape) written() int64 {
	info, err := os.Stat(e.base + ".written")
	if err != nil {
		return 0
	}
	return info.Size() * endlessChunk
}

// wasCut reports whether an endlessWriter found its pipe closed.
func (e escape) wasCut() bool {
	_, err := os.Stat(e.base + ".cut")
	return err == nil
}

// heldSink takes its first write and does not return from it until the
// escaped writer finds the pipe closed, so the copy reads nothing more and
// what the writer adds stays in the pipe. The end of ctx also releases it.
type heldSink struct {
	stalledSink
	ctx    context.Context
	writer escape
}

func (s *heldSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	n, err := s.data.Write(p)
	s.mu.Unlock()
	for !s.writer.wasCut() && s.ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	return n, err
}

// finish returns the command's result, which must come within the drain's
// bounds.
func (e escape) finish(t *testing.T, result <-chan error) error {
	t.Helper()
	started := time.Now()
	select {
	case err := <-result:
		if elapsed := time.Since(started); elapsed > 8*time.Second {
			t.Fatalf("drain took %s", elapsed)
		}
		return err
	case <-time.After(15 * time.Second):
		t.Fatal("the drain kept waiting for an escaped writer")
		return nil
	}
}

// An escaped process that never stops writing keeps the pipe readable
// forever. The drain must still return within its bounds and report
// incomplete output rather than wait for it or claim success.
//
// One look at an empty pipe rightly ends the drain as complete, and a loaded
// host that paused the writer for some tens of milliseconds produced one
// (#232). So nothing here depends on the writer's speed or the pipe's size:
// the sink holds the leader's line, and the leader exits only once the writer
// has left bytes in the pipe that nothing will read. The copy is far below its
// byte allowance, so the time bound has to close the pipe.
// TestOwnedOutputStopsReadingAWriterThatNeverStops covers the byte bound.
func TestOwnedCommandBoundsAnEscapedWriterThatNeverStops(t *testing.T) {
	const window, limit = 200 * time.Millisecond, 500 * time.Millisecond
	shortenOutputDrain(t, window)
	limitOutputBacklog(t, limit, 256<<10)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	writer := escapedWriter(t, endlessWriter, `echo leader; while [ ! -s "$0.written" ]; do sleep 0.01; done`)
	writer.release(t)
	stdout := &heldSink{ctx: ctx, writer: writer}
	result := writer.run(t, ctx, stdout, "leader\n")
	started := time.Now()
	writer.mark(t, "go")
	if err := writer.finish(t, result); !errors.Is(err, ErrOutputIncomplete) {
		t.Fatalf("err=%v, want ErrOutputIncomplete", err)
	}
	if elapsed := time.Since(started); elapsed < window+limit {
		t.Fatalf("the pipe was cut after %s, before its time limit", elapsed)
	}
	// The error is true: the runner closed the pipe on a writer that was still
	// writing, and nothing it had already written arrived.
	if !writer.wasCut() || writer.written() == 0 {
		t.Fatalf("nothing was truncated: cut=%v, %d bytes written", writer.wasCut(), writer.written())
	}
	if got := stdout.String(); got != "leader\n" {
		t.Fatalf("stdout=%.80q, want only the leader's line", got)
	}
}

// An escaped process that wrote and went quiet still holds the pipe, but has
// lost nothing, so the command passes with all of its output.
func TestOwnedCommandAcceptsAnEscapedWriterThatGoesQuiet(t *testing.T) {
	shortenOutputDrain(t, 200*time.Millisecond)
	limitOutputBacklog(t, 2*time.Second, 256<<10)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	writer := escapedWriter(t, `print "y\n"; sleep 600`, "echo leader")
	stdout := &slowSink{delay: 20 * time.Millisecond}
	// The leader exits only after the writer's output has arrived.
	result := writer.run(t, ctx, stdout, "y\n")
	writer.release(t)
	if err := writer.finish(t, result); err != nil {
		t.Fatal(err)
	}
	if got := stdout.String(); got != "y\nleader\n" {
		t.Fatalf("stdout=%q", got)
	}
	if syscall.Kill(writer.pid(), 0) != nil {
		t.Fatal("the writer was stopped, so it never held the pipe")
	}
}

// Cancelling while the drain waits for an escaped writer to close the pipe
// ends the wait and fails the command, keeping the leader's output.
func TestOwnedCommandCancellationEndsTheDrainWindow(t *testing.T) {
	shortenOutputDrain(t, 30*time.Second)
	ctx, stop := context.WithTimeout(context.Background(), time.Minute)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	writer := escapedWriter(t, "sleep 600", "echo leader")
	writer.release(t)
	stdout := &slowSink{}
	result := writer.run(t, ctx, stdout, "leader\n")
	// The leader exits right after its line; give the drain time to begin.
	select {
	case err := <-result:
		t.Fatalf("command ended while the writer held the pipe: %v", err)
	case <-time.After(time.Second):
	}
	canceled := time.Now()
	cancel()
	err := <-result
	if elapsed := time.Since(canceled); elapsed > 10*time.Second {
		t.Fatalf("cancellation did not end the drain window: %s", elapsed)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v, want context.Canceled", err)
	}
	if stdout.String() != "leader\n" {
		t.Fatalf("stdout=%q", stdout.String())
	}
	if syscall.Kill(writer.pid(), 0) != nil {
		t.Fatal("the writer was stopped, so it never held the pipe")
	}
}

func childPID(t *testing.T, output ProcessOutput) int {
	t.Helper()
	pid, err := strconv.Atoi(strings.TrimSpace(string(output.Stdout)))
	if err != nil {
		t.Fatalf("child PID output %q: %v", output.Stdout, err)
	}
	return pid
}

// Model Playwright's webServer launcher: a server creates a separate session,
// so killing the adapter's process group cannot reach it.
func TestUnixDetachedProcessHelper(t *testing.T) {
	if os.Getenv("NINELIVES_UNIX_PROCESS_HELPER") != "1" {
		return
	}
	mode, dir := os.Args[len(os.Args)-2], os.Args[len(os.Args)-1]
	if mode == "server" {
		terminated := make(chan os.Signal, 1)
		signal.Notify(terminated, syscall.SIGTERM)
		go func() {
			for range terminated {
				_ = os.WriteFile(filepath.Join(dir, "term"), nil, 0600)
			}
		}()
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			os.Exit(7)
		}
		data, _ := json.Marshal(struct {
			PID     int
			Address string
		}{os.Getpid(), listener.Addr().String()})
		if os.WriteFile(filepath.Join(dir, "server.json"), data, 0600) != nil {
			os.Exit(8)
		}
		for {
			connection, err := listener.Accept()
			if err != nil {
				os.Exit(9)
			}
			connection.Close()
		}
	}
	child := unixDetachedHelper("server", dir)
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if child.Start() != nil {
		os.Exit(10)
	}
	for {
		if mode == "exit-leader" {
			if _, err := os.Stat(filepath.Join(dir, "exit")); err == nil {
				os.Exit(0)
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func unixDetachedHelper(mode, dir string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestUnixDetachedProcessHelper$", "--", mode, dir)
	cmd.Env = append(os.Environ(), "NINELIVES_UNIX_PROCESS_HELPER=1")
	return cmd
}

// expiringContext reports an exceeded deadline when done closes, so a test
// chooses the moment a deadline passes instead of racing a timer.
type expiringContext struct {
	context.Context
	done chan struct{}
}

func (c *expiringContext) Done() <-chan struct{} { return c.done }

func (c *expiringContext) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func TestUnixOwnedDetachedServer(t *testing.T) {
	for _, mode := range []string{"cancel", "timeout", "normal-exit", "cancel-during-cleanup"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			// An unrelated listener must survive cleanup.
			sentinel, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer sentinel.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			expire := func() {}
			if mode == "timeout" {
				// The deadline passes once the server is ready, so a slow
				// start cannot use it up first (#232).
				expiring := &expiringContext{Context: ctx, done: make(chan struct{})}
				ctx, expire = expiring, sync.OnceFunc(func() { close(expiring.done) })
				defer expire()
			}
			leader := "leader"
			if mode == "normal-exit" || mode == "cancel-during-cleanup" {
				leader = "exit-leader"
			}
			type result struct {
				err         error
				termination *Termination
			}
			done := make(chan result, 1)
			go func() {
				err, termination := startAndWait(ctx, unixDetachedHelper(leader, dir))
				done <- result{err, termination}
			}()
			var server struct {
				PID     int
				Address string
			}
			readyBy := time.Now().Add(30 * time.Second)
			for server.PID == 0 {
				if data, err := os.ReadFile(filepath.Join(dir, "server.json")); err == nil {
					_ = json.Unmarshal(data, &server)
				}
				if time.Now().After(readyBy) {
					t.Fatal("detached server did not become ready")
				}
				time.Sleep(10 * time.Millisecond)
			}
			defer syscall.Kill(server.PID, syscall.SIGKILL)
			connection, err := net.DialTimeout("tcp", server.Address, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			connection.Close()
			// Keep the server observable before the launcher exits or is canceled.
			time.Sleep(750 * time.Millisecond)
			if mode == "cancel" {
				cancel()
			} else if mode == "timeout" {
				expire()
			} else if mode == "normal-exit" || mode == "cancel-during-cleanup" {
				if err := os.WriteFile(filepath.Join(dir, "exit"), nil, 0600); err != nil {
					t.Fatal(err)
				}
				if mode == "cancel-during-cleanup" {
					// TERM proves the successful leader's completion branch is
					// already cleaning up the detached server before cancellation.
					readyBy := time.Now().Add(3 * time.Second)
					for {
						if _, err := os.Stat(filepath.Join(dir, "term")); err == nil {
							break
						}
						if time.Now().After(readyBy) {
							t.Fatal("successful launcher did not begin detached server cleanup")
						}
						time.Sleep(10 * time.Millisecond)
					}
					cancel()
				}
			}
			select {
			case result := <-done:
				kind := map[string]string{"cancel": "canceled", "timeout": "timeout", "normal-exit": "cleanup", "cancel-during-cleanup": "cleanup"}[mode]
				if result.termination == nil || result.termination.Kind != kind || result.termination.EscalationSignal != "SIGKILL" {
					t.Errorf("expected owned detached server cleanup for %s: %+v", mode, result.termination)
				}
				if mode == "normal-exit" && result.err != nil {
					t.Errorf("successful launcher exit: %v", result.err)
				}
				if mode == "cancel-during-cleanup" && !errors.Is(result.err, context.Canceled) {
					t.Errorf("cancellation during completion cleanup must not report success: %v", result.err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("owned command did not finish")
			}
			replacement, err := net.Listen("tcp", server.Address)
			if err != nil {
				t.Fatalf("detached server left its port occupied: %v", err)
			}
			replacement.Close()
			connection, err = net.DialTimeout("tcp", sentinel.Addr().String(), time.Second)
			if err != nil {
				t.Fatalf("unrelated listener was stopped: %v", err)
			}
			connection.Close()
		})
	}
}

func requireGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Fatalf("owned child %d survived runner cleanup", pid)
}

func TestProcessExecutorCleansChildAfterLeaderSuccess(t *testing.T) {
	output := (localProcessExecutor{}).Run(context.Background(), Job{Command: []string{"/bin/sh", "-c", "sleep 30 & echo $!"}}, 1024)
	if output.Err != nil {
		t.Fatal(output.Err)
	}
	requireGone(t, childPID(t, output))
}

func TestUnixOwnershipInspectionFailureCannotPass(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // The command exists, but ps is unavailable.
	err, _ := startAndWait(context.Background(), exec.Command("/bin/sh", "-c", "exit 0"))
	if err == nil || !strings.Contains(err.Error(), "inspect owned process ancestry") {
		t.Fatalf("successful child must not hide failed ownership inspection: %v", err)
	}
}

func TestProcessExecutorEscalatesWhenTerminatedLeaderLeavesChild(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	output := (localProcessExecutor{}).Run(ctx, Job{Command: []string{"/bin/sh", "-c", "trap 'exit 0' TERM; (trap '' TERM; exec sleep 30) & echo $!; while :; do sleep 1; done"}}, 1024)
	if output.Termination == nil || output.Termination.Signal != "SIGTERM" || output.Termination.EscalationSignal != "SIGKILL" {
		t.Fatalf("expected actual TERM then KILL evidence: %#v", output.Termination)
	}
	requireGone(t, childPID(t, output))
}

// A command that exits non-zero keeps its exit status for callers and also
// reports a sink that rejected its output, instead of dropping the drain error.
func TestOwnedCommandJoinsDrainErrorsWithAFailedExit(t *testing.T) {
	command := exec.Command("/bin/sh", "-c", "echo out; exit 3")
	command.Stdout = failingSink{}
	err := RunOwnedCommand(context.Background(), command)
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 || !errors.Is(err, errSinkRejected) {
		t.Fatalf("err=%v, want exit status 3 joined with the sink failure", err)
	}
}
