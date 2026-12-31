package runner

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// liveCanary is a value of which every part can be recognized.
func liveCanary(size int) string {
	return strings.Repeat("canary-", size/7+1)[:size]
}

func liveStreams(attempt *liveAttempt) map[string]func(string) {
	return map[string]func(string){
		"stdout": func(text string) { _, _ = attempt.Stdout().Write([]byte(text)) },
		"stderr": func(text string) { _, _ = attempt.Stderr().Write([]byte(text)) },
	}
}

func TestLiveSecretsAcrossEveryChunkBoundary(t *testing.T) {
	secret := liveCanary(24)
	text := "before " + secret + " after\n"
	for cut := 1; cut < len(text); cut++ {
		var out recordingWriter
		attempt := newLiveSink(&out, "", secret).startAttempt("job-001")
		for _, write := range liveStreams(attempt) {
			write(text[:cut])
			write(text[cut:])
		}
		attempt.close()
		got := out.lines()
		slices.Sort(got)
		if want := []string{"[job-001 stderr] before [REDACTED] after\n", "[job-001 stdout] before [REDACTED] after\n"}; !slices.Equal(got, want) {
			t.Fatalf("cut at %d: %q", cut, got)
		}
	}
}

func TestLiveSecretsAroundTheLineBounds(t *testing.T) {
	// This checks the emitted bytes. Keep host scheduling delays out of
	// the drain timeout, which has its own slow and blocked writer tests.
	synctest.Test(t, checkLiveSecretBounds)
}

func checkLiveSecretBounds(t *testing.T) {
	for _, size := range []int{12, liveLineLimit - 1, liveLineLimit, liveLineLimit + 1, 32 << 10} {
		for _, before := range []int{0, liveLineLimit - 5, liveLineLimit, liveSecretLine - size} {
			for _, read := range []int{4096, 32 << 10} {
				secret := liveCanary(size)
				line := strings.Repeat("x", before) + secret
				var out recordingWriter
				attempt := newLiveSink(&out, secret).startAttempt("job-001")
				for name, write := range liveStreams(attempt) {
					for start := 0; start < len(line); start += read {
						write(line[start:min(start+read, len(line))])
					}
					write("\nnext " + name + "\n")
				}
				attempt.close()
				// The output boundary may split even the redaction marker.
				var streams = map[string]*strings.Builder{"stdout": {}, "stderr": {}}
				for _, written := range out.lines() {
					prefix, body, ok := strings.Cut(written, "] ")
					dst := streams[strings.TrimPrefix(prefix, "[job-001 ")]
					if !ok || dst == nil || !strings.HasSuffix(body, "\n") || len(body) > liveLineLimit+1 {
						t.Fatalf("malformed line of %d bytes", len(written))
					}
					dst.WriteString(strings.TrimSuffix(body, "\n"))
				}
				for name, got := range streams {
					if got.String() != strings.Repeat("x", before)+"[REDACTED]next "+name {
						t.Fatalf("%s size %d after %d in reads of %d: wrong output (%d bytes)", name, size, before, read, got.Len())
					}
				}
			}
		}
	}
}

func TestLiveSecretsWithholdAnOversizedLine(t *testing.T) {
	secret := liveCanary(40)
	const note = "[9l: a line longer than 64 KiB was withheld]\n"
	for _, read := range []int{1000, 200 << 10} {
		var out recordingWriter
		attempt := newLiveSink(&out, secret).startAttempt("job-001")
		for _, write := range liveStreams(attempt) {
			text := strings.Repeat("y", liveSecretLine-20) + secret + strings.Repeat("y", 50<<10) + secret + "\nafter\n"
			for start := 0; start < len(text); start += read {
				write(text[start:min(start+read, len(text))])
			}
		}
		attempt.close()
		got := out.lines()
		slices.Sort(got)
		want := []string{"[job-001 stderr] " + note, "[job-001 stderr] after\n", "[job-001 stdout] " + note, "[job-001 stdout] after\n"}
		if !slices.Equal(got, want) {
			t.Fatalf("reads of %d: %.300q", read, got)
		}
	}
}

func TestLiveSecretsInTheFinalPartialLine(t *testing.T) {
	secret := liveCanary(30)
	for text, want := range map[string]string{
		"last " + secret:               "last [REDACTED]",
		"last " + secret[:11]:          "last [REDACTED]", // killed while it wrote the value
		"last " + secret + secret[:9]:  "last [REDACTED]",
		"last can":                     "last can",
		"last line":                    "last line",
		"last \x1b[1m" + secret[:12]:   "last [REDACTED]",
		"\x1b[" + secret + " \x1b[31m": "[REDACTED] ",
	} {
		var out recordingWriter
		attempt := newLiveSink(&out, secret).startAttempt("job-001")
		for _, write := range liveStreams(attempt) {
			write(text)
		}
		attempt.close()
		for _, line := range out.lines() {
			if _, body, _ := strings.Cut(line, "] "); strings.Contains(line, "canary") || (body != want+"\n" && !strings.HasPrefix(text, "\x1b[")) {
				t.Errorf("%q: %q", text, line)
			}
		}
		if len(out.lines()) != 2 {
			t.Errorf("%q: %q", text, out.lines())
		}
	}
}

// Dropped output can hold one half of a value. The other half is on a line
// that is shown neither before nor after the drop.
func TestLiveDropWithholdsThePartialLine(t *testing.T) {
	previous := liveCloseWait
	liveCloseWait = time.Minute
	t.Cleanup(func() { liveCloseWait = previous })
	secret := liveCanary(60)
	for _, stream := range []string{"stdout", "stderr"} {
		for name, test := range map[string]struct {
			dropped, resumed string
			want             []string
		}{
			"start and end kept":    {secret[20:40], secret[40:] + " tail\nafter\n", []string{"after"}},
			"line ends in the drop": {secret[20:] + "\n", "whole line\nafter\n", []string{"whole line", "after"}},
			"starts in the drop":    {"\n" + secret[:30], secret[30:] + "\nafter\n", []string{"after"}},
			"nothing follows":       {secret[20:], "", nil},
			"no line end follows":   {secret[20:40], secret[40:], nil},
		} {
			for _, secrets := range [][]string{{secret}, nil} { // the rule needs no known value
				t.Run(fmt.Sprintf("%s/%s/%d", stream, name, len(secrets)), func(t *testing.T) {
					sink := &blockingWriter{release: make(chan struct{})}
					attempt := newLiveSink(sink, secrets...).startAttempt("job-001")
					write := liveStreams(attempt)[stream]
					wait := func(what string, done func() bool) {
						t.Helper()
						for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(time.Millisecond) {
							if time.Now().After(deadline) {
								t.Fatal(what)
							}
						}
					}
					write("first\n")
					wait("the drain is not blocked", func() bool { return attempt.sink.writing.Load() != 0 })
					write("value " + secret[:20])
					for attempt.dropped.Load() == 0 {
						for other, fill := range liveStreams(attempt) {
							if other != stream {
								fill("fill\n")
							}
						}
					}
					write(test.dropped)
					if test.resumed != "" {
						close(sink.release)
						wait("the queue is not drained", func() bool { return attempt.queued.Load() == 0 })
						write(test.resumed)
					} else {
						close(sink.release)
					}
					attempt.close()
					var got []string
					for _, line := range sink.lines() {
						if body, ok := strings.CutPrefix(line, "[job-001 "+stream+"] "); ok {
							got = append(got, strings.TrimSuffix(body, "\n"))
						}
					}
					if want := append([]string{"first"}, test.want...); !slices.Equal(got, want) || strings.Contains(sink.text(), "canary") {
						t.Fatalf("%q", got)
					}
					if !strings.Contains(sink.text(), "bytes of output dropped]") {
						t.Fatal("the drop is not reported")
					}
				})
			}
		}
	}
}

// Without a value in it, output looks the same with and without secrets.
func TestLiveSecretsLeaveOrdinaryOutputAlone(t *testing.T) {
	text := "plain\n\n\x1b[31mred\x1b[0m token=fixture-secret-value\r\n" + strings.Repeat("é", 20<<10) + "\nunterminated"
	var shown []string
	for _, secrets := range [][]string{nil, {liveCanary(50)}} {
		var out recordingWriter
		attempt := newLiveSink(&out, secrets...).startAttempt("job-001")
		for start := 0; start < len(text); start += 999 {
			_, _ = attempt.Stdout().Write([]byte(text[start:min(start+999, len(text))]))
		}
		attempt.close()
		shown = append(shown, out.text())
	}
	if shown[0] != shown[1] || !strings.Contains(shown[0], "red token=[REDACTED]\n") {
		t.Fatalf("%.200q\n%.200q", shown[0], shown[1])
	}
}

func TestRedactValues(t *testing.T) {
	for _, test := range []struct {
		text       string
		values     []string
		unfinished bool
		want       string
	}{
		{"abcdefghi", []string{"abcdef", "defghi"}, false, "[REDACTED]"},
		{"abcabcabc", []string{"abcabc"}, false, "[REDACTED]"},
		{"RED and secret", []string{"secret", "RED"}, false, "[REDACTED] and [REDACTED]"},
		{"long and longer", []string{"long", "longer"}, false, "[REDACTED] and [REDACTED]"},
		{"ends with secr", []string{"secret"}, true, "ends with [REDACTED]"},
		{"ends with secr", []string{"secret"}, false, "ends with secr"},
		{"nothing", []string{"", "secret"}, true, "nothing"},
		// Exhaustion must also withhold the value not yet examined.
		{"before " + strings.Repeat("x", 4097) + " after", []string{"x", "after"}, false, "[REDACTED]"},
		{strings.Repeat("x", 4096) + " unfinished", []string{"x", "unfinished-value"}, true, "[REDACTED]"},
	} {
		if got := RedactValues(test.text, test.values, test.unfinished); got != test.want {
			t.Errorf("%q: %q", test.text, got)
		}
	}
}
