package meter

import (
	"math/rand"
	"strings"
	"testing"
)

func TestEstimateCountsLexicalRuns(t *testing.T) {
	for _, test := range []struct {
		name, text string
		tokens     int64
	}{
		{"empty", "", 0},
		{"one word", "hello", 1},
		{"single blanks are free", "hello big world", 3},
		{"a long word costs one per 16 letters", strings.Repeat("a", 33), 3},
		{"camel case splits where lower meets upper", "resourceId", 2},
		{"capitals stay with the word they start", "HTTPServer", 1},
		{"digits cost one per two", "12345", 3},
		{"punctuation costs one per four", `{"a":"b"}`, 5},
		{"a line break costs one", "a\nb", 3},
		{"indentation merges with its line break", "a\n    b", 3},
		{"several blanks cost one", "a   b", 3},
		{"non-ASCII characters cost one each", "né日本", 4},
		{"a control character costs one", "a\x00b", 3},
		{"hex digests alternate letters and digits", "a3f9c2", 6},
		{"a ruled line is cheap", strings.Repeat("=", 80), 3},
		{"a repeated mark counts an eighth", `""`, 1},
		{"a drawn box edge is cheap", "╭" + strings.Repeat("─", 96) + "╮", 15},
		{"different non-ASCII characters are not repeats", "éèé", 3},
		{"a repeat is judged within its own run", "─ ─", 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := EstimateString(test.text)
			if got.Tokens != test.tokens || got.Bytes != int64(len(test.text)) {
				t.Fatalf("EstimateString(%q) = %+v, want %d tokens and %d bytes", test.text, got, test.tokens, len(test.text))
			}
			if bytes := Estimate([]byte(test.text)); bytes != got {
				t.Fatalf("Estimate = %+v, EstimateString = %+v", bytes, got)
			}
		})
	}
}

// A stream must count the same however its writes are split, including in
// the middle of a word or a multi-byte character.
func TestEstimatorIsIndependentOfWriteBoundaries(t *testing.T) {
	random := rand.New(rand.NewSource(9))
	alphabet := []string{"a", "Z", "7", " ", "\n", "\t", "{", "\"", "é", "日", "\x01", "word", "CamelCase", "  ", "</node>", "─", "──", "==", "\xff", "\x80"}
	for round := 0; round < 200; round++ {
		var text strings.Builder
		for i := random.Intn(60); i >= 0; i-- {
			text.WriteString(alphabet[random.Intn(len(alphabet))])
		}
		data := []byte(text.String())
		want := Estimate(data)
		if want.Tokens > want.Bytes {
			t.Fatalf("%q: %d tokens exceed %d bytes", data, want.Tokens, want.Bytes)
		}
		var split Estimator
		for rest := data; len(rest) != 0; {
			size := 1 + random.Intn(len(rest))
			_, _ = split.Write(rest[:size])
			// Reading the count mid-stream must not close the open run.
			_ = split.Count()
			rest = rest[size:]
		}
		if got := split.Count(); got != want {
			t.Fatalf("%q: split writes counted %+v, one write %+v", data, got, want)
		}
	}
}
