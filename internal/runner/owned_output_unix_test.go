//go:build unix

package runner

import (
	"context"
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// These tests simulate a writer that outlives the stopped process group and
// still holds a pipe open. That happens on Unix, where a process can leave the
// group (setsid). On Windows every owned process stays in a job object that is
// stopped before the drain, and pipeHeldEmpty does not inspect pipes there.

// pipeHeldEmpty is what lets the drain close a pipe without losing output, so
// each of its three states is checked with poll.
func TestPipeHeldEmptyTellsPendingDataHeldEmptyAndEndOfFile(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	if _, err := writer.WriteString("pending"); err != nil {
		t.Fatal(err)
	}
	if held, err := pipeHeldEmpty(reader); err != nil || held {
		t.Fatalf("pipe with unread data: held=%v err=%v, want false, nil", held, err)
	}
	buffer := make([]byte, 64)
	if n, err := reader.Read(buffer); err != nil || string(buffer[:n]) != "pending" {
		t.Fatalf("read %q, %v", buffer[:n], err)
	}
	if held, err := pipeHeldEmpty(reader); err != nil || !held {
		t.Fatalf("empty pipe whose write end is still open: held=%v err=%v, want true, nil", held, err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if held, err := pipeHeldEmpty(reader); err != nil || held {
		t.Fatalf("pipe at end of file: held=%v err=%v, want false, nil", held, err)
	}
	if _, err := reader.Read(buffer); err == nil {
		t.Fatal("pipe at end of file returned data")
	}
}

// Releasing a held, empty pipe must end a copy blocked in Read on it, and that
// read error is the drain's own close rather than a read failure.
func TestOwnedStreamReleaseEndsAPendingRead(t *testing.T) {
	output := &ownedOutput{done: make(chan copyResult, 2)}
	sink := &slowSink{}
	childEnd, err := output.attach(sink)
	if err != nil {
		t.Fatal(err)
	}
	writer := childEnd.(*os.File)
	defer writer.Close()
	if _, err := writer.WriteString("before\n"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for sink.String() != "before\n" {
		if time.Now().After(deadline) {
			t.Fatalf("copy did not deliver output: %q", sink.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	// The copy is now blocked reading a pipe whose write end is still open.
	time.Sleep(50 * time.Millisecond)
	if cut := output.streams[0].release(); cut {
		t.Fatal("releasing a pipe shown to be empty reported a cut")
	}
	select {
	case result := <-output.done:
		if result.readErr != nil || result.sinkErr != nil {
			t.Fatalf("release reported as a failure: %+v", result)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("closing the read end did not end the pending read")
	}
}

// gatedSink records each write and holds it until the test sends to next, or
// closes it to let everything through.
type gatedSink struct {
	stalledSink
	next chan struct{}
}

func (s *gatedSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	n, err := s.data.Write(p)
	s.mu.Unlock()
	<-s.next
	return n, err
}

// A writer outside the stopped group that keeps the pipe readable must not
// keep the drain reading forever. After the window the drain reads at most
// the byte allowance a finite backlog can need, then closes the pipe and
// reports that output may be incomplete.
//
// One look at an empty pipe rightly ends the drain as complete, so a writer
// the host paused made this test fail (#232). On the fake clock the drain
// looks only when the test lets time pass, and the test does so only with the
// copy held in its sink and a chunk unread in the pipe.
func TestOwnedOutputStopsReadingAWriterThatNeverStops(t *testing.T) {
	// Two chunks are in the pipe at most: any pipe holds them.
	const chunk = 1024
	const window, limit = 50 * time.Millisecond, time.Minute
	limitOutputBacklog(t, limit, 2*chunk)
	synctest.Test(t, func(t *testing.T) {
		output := &ownedOutput{done: make(chan copyResult, 2)}
		sink := &gatedSink{next: make(chan struct{})}
		childEnd, err := output.attach(sink)
		if err != nil {
			t.Fatal(err)
		}
		writer := childEnd.(*os.File)
		// However the test ends, these let the copy and the drain finish.
		defer close(sink.next)
		defer writer.Close()
		var written strings.Builder
		write := func(letter string) {
			t.Helper()
			text := strings.Repeat(letter, chunk)
			if _, err := writer.WriteString(text); err != nil {
				t.Fatal(err)
			}
			written.WriteString(text)
		}
		// read lets the copy take the chunk in the pipe, then adds another. No
		// time passes in between, so the drain never sees the pipe empty.
		read := func(letter string) {
			t.Helper()
			sink.next <- struct{}{}
			synctest.Wait()
			if got := sink.String(); got != written.String() {
				t.Fatalf("the copy delivered %d bytes, want %d", len(got), written.Len())
			}
			write(letter)
		}
		open := func(when string) {
			t.Helper()
			time.Sleep(time.Second)
			synctest.Wait()
			if output.streams[0].releasedByDrain() {
				t.Fatalf("the pipe was closed %s", when)
			}
		}

		write("a")
		synctest.Wait() // The copy holds "a" in the sink.
		write("b")
		result := make(chan error, 1)
		go func() { result <- output.drain(context.Background(), window) }()
		open("before the copy read anything after the window")
		read("c")
		open("within the allowance")
		read("d")
		open("at the allowance, which a finite backlog can need")
		read("e")
		time.Sleep(2 * outputReleasePoll)
		synctest.Wait()
		if !output.streams[0].releasedByDrain() {
			t.Fatal("the drain kept the pipe open past the allowance")
		}
		if _, err := writer.WriteString("f"); !errors.Is(err, syscall.EPIPE) {
			t.Fatalf("writing to the closed pipe: err=%v, want EPIPE", err)
		}
		sink.next <- struct{}{}
		if err := <-result; !errors.Is(err, ErrOutputIncomplete) {
			t.Fatalf("err=%v, want ErrOutputIncomplete", err)
		}
		// Everything read was delivered, and "e" was written but lost.
		if got, want := sink.String(), written.String()[:4*chunk]; got != want {
			t.Fatalf("delivered %d bytes, want %d", len(got), len(want))
		}
	})
}

// Bytes still queued when the backlog time limit ends, because the sink is
// stalled and a writer outside the group still holds the pipe, cannot be
// shown to have been delivered: the drain closes the pipe and reports it.
func TestOwnedOutputCutsBacklogPastTheTimeLimit(t *testing.T) {
	limitOutputBacklog(t, 150*time.Millisecond, 1<<20)
	output := &ownedOutput{done: make(chan copyResult, 2)}
	sink := &stalledSink{stall: 1500 * time.Millisecond}
	childEnd, err := output.attach(sink)
	if err != nil {
		t.Fatal(err)
	}
	writer := childEnd.(*os.File)
	defer writer.Close()
	if _, err := writer.WriteString("first\n"); err != nil {
		t.Fatal(err)
	}
	// Let the copy take "first" into its stalled write, then queue more.
	time.Sleep(100 * time.Millisecond)
	if _, err := writer.WriteString("queued\n"); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	err = output.drain(context.Background(), 50*time.Millisecond)
	if !errors.Is(err, ErrOutputIncomplete) {
		t.Fatalf("err=%v, want ErrOutputIncomplete", err)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("drain took %s", elapsed)
	}
	if got := sink.String(); got != "first\n" {
		t.Fatalf("sink=%q, want only the output read before the cut", got)
	}
}

// Cancelling the command while the drain waits for a writer outside the group
// to close a pipe ends the wait at once and fails the command. A pipe shown to
// be empty is released, so nothing already written is lost.
func TestOwnedOutputCancellationEndsTheDrainWindow(t *testing.T) {
	output := &ownedOutput{done: make(chan copyResult, 2)}
	sink := &slowSink{}
	childEnd, err := output.attach(sink)
	if err != nil {
		t.Fatal(err)
	}
	writer := childEnd.(*os.File)
	defer writer.Close()
	if _, err := writer.WriteString("kept\n"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	timer := time.AfterFunc(200*time.Millisecond, cancel)
	defer timer.Stop()
	started := time.Now()
	err = output.drain(ctx, 30*time.Second)
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("cancellation did not end the drain window: %s", elapsed)
	}
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrOutputIncomplete) {
		t.Fatalf("err=%v, want context.Canceled without ErrOutputIncomplete", err)
	}
	if got := sink.String(); !strings.Contains(got, "kept\n") {
		t.Fatalf("output written before cancellation was lost: %q", got)
	}
}
