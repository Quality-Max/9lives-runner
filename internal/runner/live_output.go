package runner

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Live output (`9l run --show-output`) copies each worker's stdout and stderr
// to a caller's writer while the attempt runs. It is a view, never evidence:
// nothing here reaches the evidence stream, receipts, logs or results.
//
// The copy must never change an attempt's outcome. A process output sink that
// fails fails the command, and one that blocks blocks the drain, so the
// writers handed to the process never fail and never wait: bytes go into a
// bounded queue that a goroutine drains into the caller's writer, and what
// does not fit is dropped and counted.
const (
	// liveLineLimit bounds one written line; a longer line is split.
	liveLineLimit = 16 << 10
	// liveQueueChunks and liveQueueBytes bound what waits for the writer.
	liveQueueChunks = 256
	liveQueueBytes  = 1 << 20
	// liveSecretLine bounds a line of a run with exact secret values, which
	// is held back until it is complete. A longer one is withheld. It leaves
	// room for a value of 32 KiB and the text around it.
	liveSecretLine = 64 << 10
)

// liveCloseWait bounds how long an attempt waits for its queued lines to reach
// the writer. When it passes, the attempt's remaining lines are abandoned; a
// writer stuck inside one write for that long is disabled for the rest of the
// run, while one that is merely slow keeps serving later attempts. It is a
// variable so tests can change it.
var liveCloseWait = 2 * time.Second

// liveSink is the caller's writer, shared by every attempt of a run. One mutex
// orders whole lines from parallel workers. The first failed write, or one
// stuck for longer than liveCloseWait, disables it for the rest of the run.
type liveSink struct {
	mu       sync.Mutex
	w        io.Writer
	secrets  []string // exact values that no line may show
	disabled atomic.Bool
	// writing is when the write in progress started, in Unix nanoseconds, or
	// zero; it tells a stuck writer from a slow one.
	writing atomic.Int64
}

func newLiveSink(w io.Writer, secrets ...string) *liveSink {
	return &liveSink{w: w, secrets: slices.DeleteFunc(slices.Clone(secrets), func(value string) bool { return value == "" })}
}

func (s *liveSink) writeLine(line []byte) {
	if s.disabled.Load() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.disabled.Load() {
		return
	}
	s.writing.Store(time.Now().UnixNano())
	n, err := s.w.Write(line)
	s.writing.Store(0)
	if err != nil || n != len(line) {
		s.disabled.Store(true)
	}
}

// stuck reports whether a write has been in progress for at least d.
func (s *liveSink) stuck(d time.Duration) bool {
	started := s.writing.Load()
	return started != 0 && time.Since(time.Unix(0, started)) >= d
}

type liveChunk struct {
	stream int
	data   []byte
	// gap says that output of this stream was dropped before data, and
	// midline that the dropped part ended inside a line.
	gap, midline bool
}

// Why the drain skips the rest of a line.
const (
	skipNothing = iota
	skipAfterDrop
	skipOversized
)

// liveAttempt is one worker's live view: a stdout and a stderr writer that
// queue bytes, and a goroutine that turns them into prefixed, sanitized lines.
type liveAttempt struct {
	sink     *liveSink
	prefixes [2]string
	queue    chan liveChunk
	queued   atomic.Int64
	dropped  atomic.Int64
	stopped  atomic.Bool
	// abandoned is set when close gave up waiting: the drain discards the
	// rest of this attempt's lines instead of writing them late.
	abandoned atomic.Bool
	stop      chan struct{}
	done      chan struct{}
	// pending holds each stream's unfinished line; only the drain uses it.
	pending [2][]byte
	skip    [2]int
	// gaps describe what was dropped since a stream's last queued chunk.
	gapsMu sync.Mutex
	gaps   [2]struct{ open, midline bool }
}

// startAttempt begins a live view for one job's worker. Call close when the
// worker's output has been drained.
func (s *liveSink) startAttempt(jobID string) *liveAttempt {
	a := &liveAttempt{
		sink:     s,
		prefixes: [2]string{"[" + jobID + " stdout] ", "[" + jobID + " stderr] "},
		queue:    make(chan liveChunk, liveQueueChunks),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	go a.run()
	return a
}

// Stdout and Stderr are the writers to tee the worker's streams into. They
// always accept the whole write and return at once.
func (a *liveAttempt) Stdout() io.Writer { return liveStream{a, 0} }
func (a *liveAttempt) Stderr() io.Writer { return liveStream{a, 1} }

type liveStream struct {
	attempt *liveAttempt
	index   int
}

func (s liveStream) Write(p []byte) (int, error) {
	s.attempt.enqueue(s.index, p)
	return len(p), nil
}

func (a *liveAttempt) enqueue(index int, p []byte) {
	if len(p) == 0 || a.sink.disabled.Load() || a.stopped.Load() {
		return
	}
	a.gapsMu.Lock() // held for a moment only: nothing below waits
	defer a.gapsMu.Unlock()
	gap, n := &a.gaps[index], int64(len(p))
	if a.queued.Add(n) <= liveQueueBytes {
		select {
		case a.queue <- liveChunk{stream: index, data: bytes.Clone(p), gap: gap.open, midline: gap.midline}:
			gap.open, gap.midline = false, false
			return
		default:
		}
	}
	a.queued.Add(-n)
	a.dropped.Add(n)
	gap.open, gap.midline = true, p[len(p)-1] != '\n'
}

func (a *liveAttempt) run() {
	defer close(a.done)
	for {
		select {
		case chunk := <-a.queue:
			a.consume(chunk)
		case <-a.stop:
			for {
				select {
				case chunk := <-a.queue:
					a.consume(chunk)
				default:
					if !a.abandoned.Load() {
						a.flush(0)
						a.flush(1)
						a.reportDropped()
					}
					return
				}
			}
		}
	}
}

func (a *liveAttempt) consume(chunk liveChunk) {
	a.queued.Add(-int64(len(chunk.data)))
	if a.abandoned.Load() {
		return
	}
	if chunk.gap {
		a.withholdPending(chunk.stream)
		a.skip[chunk.stream] = skipNothing
		if chunk.midline {
			a.skip[chunk.stream] = skipAfterDrop
		}
	}
	data := chunk.data
	if reason := a.skip[chunk.stream]; reason != skipNothing {
		end := bytes.IndexByte(data, '\n') + 1
		if end > 0 {
			a.skip[chunk.stream] = skipNothing
		} else {
			end = len(data)
		}
		if reason == skipAfterDrop {
			a.dropped.Add(int64(end))
		}
		data = data[end:]
	}
	buffer := append(a.pending[chunk.stream], data...)
	for {
		end := bytes.IndexByte(buffer, '\n')
		if end < 0 {
			break
		}
		a.emit(chunk.stream, buffer[:end])
		buffer = buffer[end+1:]
	}
	if len(a.sink.secrets) > 0 && len(buffer) > liveSecretLine {
		// Its parts cannot be checked for a value that spans them.
		a.emit(chunk.stream, buffer)
		buffer, a.skip[chunk.stream] = nil, skipOversized
	}
	for len(a.sink.secrets) == 0 && len(buffer) >= liveLineLimit {
		cut := runeBoundary(buffer, liveLineLimit)
		a.emit(chunk.stream, buffer[:cut])
		buffer = buffer[cut:]
	}
	a.pending[chunk.stream] = append([]byte(nil), buffer...)
	// The marker follows everything that was queued before the drop.
	if len(a.queue) == 0 {
		a.reportDropped()
	}
}

// withholdPending counts the start of a line whose rest was dropped as
// dropped. Half a line can hold half a secret, which no redaction finds.
func (a *liveAttempt) withholdPending(stream int) {
	a.dropped.Add(int64(len(a.pending[stream])))
	a.pending[stream] = nil
}

// flush writes a stream's unfinished line, as at the end of the process.
func (a *liveAttempt) flush(stream int) {
	a.gapsMu.Lock()
	gap := a.gaps[stream].open
	a.gapsMu.Unlock()
	if gap {
		a.withholdPending(stream)
	}
	if line := a.pending[stream]; len(line) > 0 {
		a.pending[stream] = nil
		if len(a.sink.secrets) > 0 && len(line) <= liveSecretLine {
			line = []byte(RedactValues(string(line), a.sink.secrets, true))
		}
		a.emit(stream, line)
	}
}

func (a *liveAttempt) reportDropped() {
	if n := a.dropped.Swap(0); n > 0 {
		jobPrefix := strings.Replace(a.prefixes[0], " stdout] ", "] ", 1)
		a.sink.writeLine(fmt.Appendf(nil, "%s[9l: %d bytes of output dropped]\n", jobPrefix, n))
	}
}

// emit writes one line, at most liveLineLimit bytes per written line.
func (a *liveAttempt) emit(stream int, line []byte) {
	if len(a.sink.secrets) > 0 {
		a.emitChecked(stream, line)
		return
	}
	for !a.abandoned.Load() {
		piece := line
		if len(piece) > liveLineLimit {
			piece = piece[:runeBoundary(piece, liveLineLimit)]
		}
		a.sink.writeLine([]byte(a.prefixes[stream] + sanitizeLiveLine(piece) + "\n"))
		line = line[len(piece):]
		if len(line) == 0 {
			return
		}
	}
}

// emitChecked removes exact secret values from a whole line before it is
// split. A line above the bound is replaced by a note.
func (a *liveAttempt) emitChecked(stream int, line []byte) {
	var text string
	if len(line) > liveSecretLine {
		text = fmt.Sprintf("[9l: a line longer than %d KiB was withheld]", liveSecretLine>>10)
	} else {
		// Escape sequences are removed in between: one can hide a value, or
		// swallow its first characters.
		text = RedactValues(string(line), a.sink.secrets, false)
		text = RedactText(RedactValues(sanitizeLiveLine([]byte(text)), a.sink.secrets, false))
	}
	for !a.abandoned.Load() {
		cut := len(text)
		if cut > liveLineLimit {
			cut = runeBoundary([]byte(text), liveLineLimit)
		}
		a.sink.writeLine([]byte(a.prefixes[stream] + text[:cut] + "\n"))
		if text = text[cut:]; text == "" {
			return
		}
	}
}

// close stops the view after the worker's output has been drained: queued
// lines and unfinished lines are written, then the goroutine exits. It waits
// at most liveCloseWait. Past that, the attempt's remaining lines are
// abandoned and one line says so; the writer is disabled only when a single
// write has been stuck for that long, so a slow terminal still shows the
// attempts that follow.
func (a *liveAttempt) close() {
	if !a.stopped.CompareAndSwap(false, true) {
		return
	}
	close(a.stop)
	timer := time.NewTimer(liveCloseWait)
	defer timer.Stop()
	select {
	case <-a.done:
	case <-timer.C:
		a.abandoned.Store(true)
		// One line takes a working terminal far less than half the wait.
		if a.sink.stuck(liveCloseWait / 2) {
			a.sink.disabled.Store(true)
			return
		}
		note := func() {
			jobPrefix := strings.Replace(a.prefixes[0], " stdout] ", "] ", 1)
			a.sink.writeLine([]byte(jobPrefix + "[9l: the rest of this attempt's output was not shown in time]\n"))
		}
		// The drain stops at its next line; give it a moment so the note
		// normally precedes whatever the run prints next.
		select {
		case <-a.done:
			note()
		case <-time.After(liveAbandonWait):
			go func() { <-a.done; note() }()
		}
	}
}

// liveAbandonWait bounds the extra wait for an abandoned drain to stop.
const liveAbandonWait = 250 * time.Millisecond

// runeBoundary returns a cut at or below limit that does not split a UTF-8
// sequence, or limit when no boundary is near.
func runeBoundary(b []byte, limit int) int {
	for cut := limit; cut > limit-utf8.UTFMax && cut > 0; cut-- {
		if utf8.RuneStart(b[cut]) {
			return cut
		}
	}
	return limit
}

// sanitizeLiveLine removes terminal escapes and other control characters,
// so worker output cannot move the cursor or retitle the terminal, and then
// applies the evidence redaction. Redaction is best effort.
func sanitizeLiveLine(line []byte) string {
	text := StripTerminalEscapes(strings.ToValidUTF8(string(line), "�"))
	text = strings.Map(func(r rune) rune {
		if r == '\t' || (r >= 0x20 && r != 0x7f && (r < 0x80 || r > 0x9f)) {
			return r
		}
		return -1
	}, text)
	return RedactText(text)
}

// minimumPartialValue is the shortest start of a value that RedactValues
// removes from the end of unfinished text. Shorter ones match by chance.
const minimumPartialValue = 4

// RedactValues replaces every occurrence of the exact values, including
// occurrences that overlap. unfinished text can end inside a value; its start
// is then removed too. If the match list would exceed its budget, withhold
// the whole diagnostic instead of printing a partly checked result.
func RedactValues(text string, values []string, unfinished bool) string {
	// A repeated single byte can match at every position for every entry
	// in the recipe. Keep at most 64 KiB of spans on 64-bit hosts.
	const maxMatches = 4096
	type span struct{ start, end int }
	var spans []span
	for _, value := range values {
		if value == "" {
			continue
		}
		for from := 0; ; {
			at := strings.Index(text[from:], value)
			if at < 0 {
				break
			}
			if len(spans) == maxMatches {
				return "[REDACTED]"
			}
			spans = append(spans, span{from + at, from + at + len(value)})
			from += at + 1
		}
		if unfinished {
			for size := min(len(value)-1, len(text)); size >= minimumPartialValue; size-- {
				if strings.HasSuffix(text, value[:size]) {
					if len(spans) == maxMatches {
						return "[REDACTED]"
					}
					spans = append(spans, span{len(text) - size, len(text)})
					break
				}
			}
		}
	}
	slices.SortFunc(spans, func(a, b span) int { return a.start - b.start })
	var redacted strings.Builder
	end := 0
	for index, s := range spans {
		if index == 0 || s.start > end {
			redacted.WriteString(text[end:s.start])
			redacted.WriteString("[REDACTED]")
		}
		end = max(end, s.end)
	}
	redacted.WriteString(text[end:])
	return redacted.String()
}
