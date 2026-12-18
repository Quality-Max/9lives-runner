// Package meter estimates the tokens an agent writes and reads when it works
// through a command or an MCP server, and keeps those counts in a local
// ledger. It stores counts only, never the text it counted. A meter record is
// not execution evidence and never changes a result, receipt or exit code.
package meter

// EstimatorID names the counting rules below. A count is an estimate under
// these rules, not a provider's billed usage. Change the rules only with a
// new identifier, so counts from different rules are never summed.
const EstimatorID = "9l-est/1"

// Count is what one stream cost: exact bytes and estimated tokens.
type Count struct {
	Bytes  int64 `json:"bytes"`
	Tokens int64 `json:"tokens"`
}

func (c *Count) add(other Count) {
	c.Bytes += other.Bytes
	c.Tokens += other.Tokens
}

const (
	runNone = iota
	runWord
	runDigit
	runSpace
	runPunct
	runHigh
)

// Estimator counts a byte stream in one pass and keeps no text. It
// approximates byte-pair tokenizers by lexical runs: a word, split where a
// lower-case letter meets an upper-case one, costs one token per 16 letters;
// digits cost one per 2; punctuation runs one per 4; a non-ASCII character
// or a control character one each; whitespace costs one token when it holds
// a line break or more than one blank, and nothing for a single blank. A
// punctuation or non-ASCII character that repeats the one before it, as in
// a ruled line or a drawn box, counts as an eighth of a character.
type Estimator struct {
	bytes  int64
	tokens int64
	kind   int
	length int64 // letters, digits or blanks in the open run
	upper  bool  // the last letter of the current word was upper-case
	broken bool  // the current whitespace run holds a line break
	// fresh and repeats split a punctuation or non-ASCII run into
	// characters that differ from their predecessor and those that repeat it.
	fresh, repeats int64
	last           byte    // the previous punctuation character
	char, previous [4]byte // the non-ASCII character being read and the one before
	size, before   int     // their lengths; before is 0 for a run's first character
}

func (e *Estimator) Write(data []byte) (int, error) {
	e.bytes += int64(len(data))
	for _, b := range data {
		e.step(b)
	}
	return len(data), nil
}

func (e *Estimator) WriteString(text string) {
	e.bytes += int64(len(text))
	for i := 0; i < len(text); i++ {
		e.step(text[i])
	}
}

// Count reports the stream so far, including the run still open.
func (e *Estimator) Count() Count {
	return Count{Bytes: e.bytes, Tokens: e.tokens + e.pending()}
}

func (e *Estimator) step(b byte) {
	switch {
	case b >= 'a' && b <= 'z':
		if e.kind != runWord {
			e.open(runWord)
		}
		e.length, e.upper = e.length+1, false
	case b >= 'A' && b <= 'Z':
		if e.kind != runWord || !e.upper {
			e.open(runWord)
		}
		e.length, e.upper = e.length+1, true
	case b >= '0' && b <= '9':
		if e.kind != runDigit {
			e.open(runDigit)
		}
		e.length++
	case b == ' ' || b == '\t' || b == '\n' || b == '\r':
		if e.kind != runSpace {
			e.open(runSpace)
		}
		e.length++
		e.broken = e.broken || b == '\n' || b == '\r'
	case b >= 0x80:
		if e.kind != runHigh {
			e.open(runHigh)
		} else if b&0xC0 != 0x80 {
			e.closeChar()
		}
		if e.size < len(e.char) {
			e.char[e.size] = b
			e.size++
		}
	case b < 0x20 || b == 0x7F:
		e.open(runNone)
		e.tokens++
	default:
		if e.kind != runPunct {
			e.open(runPunct)
			e.fresh = 1
		} else if b == e.last {
			e.repeats++
		} else {
			e.fresh++
		}
		e.last = b
	}
}

// closeChar files the non-ASCII character just read as fresh or repeated.
func (e *Estimator) closeChar() {
	if e.repeated() {
		e.repeats++
	} else {
		e.fresh++
	}
	e.previous, e.before, e.size = e.char, e.size, 0
}

func (e *Estimator) repeated() bool {
	return e.before != 0 && e.before == e.size && e.previous == e.char
}

func (e *Estimator) open(kind int) {
	e.tokens += e.pending()
	e.kind, e.length, e.upper, e.broken = kind, 0, false, false
	e.fresh, e.repeats, e.size, e.before = 0, 0, 0, 0
}

func (e *Estimator) pending() int64 {
	switch e.kind {
	case runWord:
		return (e.length + 15) / 16
	case runDigit:
		return (e.length + 1) / 2
	case runPunct:
		return (e.fresh*8 + e.repeats + 31) / 32
	case runHigh:
		// The character still being read is not filed yet.
		fresh, repeats := e.fresh, e.repeats
		if e.repeated() {
			repeats++
		} else {
			fresh++
		}
		return fresh + (repeats+7)/8
	case runSpace:
		if e.broken || e.length > 1 {
			return 1
		}
	}
	return 0
}

// Estimate counts one complete text.
func Estimate(data []byte) Count {
	var e Estimator
	_, _ = e.Write(data)
	return e.Count()
}

// EstimateString counts one complete text.
func EstimateString(text string) Count {
	var e Estimator
	e.WriteString(text)
	return e.Count()
}
