// Package plain prepares free text for a report: page text, test output and
// error messages that a reader's tool will display.
package plain

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// Text is value without terminal escapes or characters XML 1.0 forbids,
// redacted and bounded on a rune boundary.
func Text(value string, limit int) string {
	return Bound(runner.RedactText(Printable(value)), limit)
}

// OneLine is Text on a single line, for names and attribute values.
func OneLine(value string, limit int) string {
	return Bound(strings.Join(strings.Fields(Text(value, math.MaxInt)), " "), limit)
}

// Printable is value without terminal escapes or characters XML 1.0 forbids.
func Printable(value string) string {
	value = strings.ToValidUTF8(runner.StripTerminalEscapes(value), "")
	return strings.Map(func(char rune) rune {
		switch {
		case char == '\t' || char == '\n':
			return char
		case char == '\r':
			return -1
		case char < 0x20 || char == 0x7f || (char >= 0x80 && char <= 0x9f) || char == 0xfffe || char == 0xffff || char == utf8.RuneError:
			return -1
		}
		return char
	}, value)
}

// Bound cuts value to limit bytes on a rune boundary and marks the cut.
func Bound(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	const ellipsis = "…"
	cut := max(limit-len(ellipsis), 0)
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut] + ellipsis
}
