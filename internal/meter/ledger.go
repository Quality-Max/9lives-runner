package meter

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// Schema identifies one ledger line.
const Schema = "9l.meter/1"

const (
	SurfaceCLI = "cli"
	SurfaceMCP = "mcp"

	OperationInitialize = "initialize"
	OperationToolsList  = "tools/list"
	OperationToolsCall  = "tools/call"
	// OperationUnparsed is an MCP line too long to parse. It is counted as
	// sent, JSON escapes included.
	OperationUnparsed = "unparsed"
)

// Other replaces a command, operation or tool name that is not a short plain
// identifier, so no free text from arguments or a foreign server is stored.
const Other = "other"

const (
	maxRecordLine = 16 << 10
	maxLedgerSize = 256 << 20
)

var (
	labelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/+-]{0,47}$`)
	namePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/+-]{0,63}$`)
)

// ValidLabel reports whether a label can group ledger records.
func ValidLabel(label string) bool { return labelPattern.MatchString(label) }

// Name returns a stored name unchanged when it is a short identifier.
func Name(raw string) string {
	if namePattern.MatchString(raw) {
		return raw
	}
	return Other
}

// NonText counts result parts whose token cost the estimator cannot judge,
// such as images. Bytes are those of the encoded part.
type NonText struct {
	Items int64 `json:"items"`
	Bytes int64 `json:"bytes"`
}

// Record is one metered exchange: a command invocation, or one MCP
// initialize, tools/list or tools/call. Written is what the agent produced
// (the command line or the tool arguments). Read is what came back for it to
// read (standard output and error, the server instructions, the tool
// definitions in context or the tool result).
type Record struct {
	Schema    string `json:"schema"`
	At        string `json:"at"`
	Label     string `json:"label"`
	Surface   string `json:"surface"`
	Session   string `json:"session,omitempty"`
	Command   string `json:"command"`
	Operation string `json:"operation,omitempty"`
	Tool      string `json:"tool,omitempty"`
	Estimator string `json:"estimator"`
	Written   Count  `json:"written"`
	Read      Count  `json:"read"`
	// Stdout and Stderr split Read for a command.
	Stdout *Count `json:"stdout,omitempty"`
	Stderr *Count `json:"stderr,omitempty"`
	// Tools is the number of definitions a tools/list record covers.
	Tools   int      `json:"tools,omitempty"`
	NonText *NonText `json:"nonText,omitempty"`
	IsError bool     `json:"isError,omitempty"`
	// Unanswered marks an MCP request that was canceled, or still had no
	// response when it was forgotten or its session ended. Its Read is empty.
	Unanswered bool  `json:"unanswered,omitempty"`
	ExitCode   *int  `json:"exitCode,omitempty"`
	DurationMs int64 `json:"durationMs"`
}

// Stamp completes a record with the schema, the estimator and its time.
func (r *Record) Stamp(at time.Time) {
	r.Schema, r.Estimator = Schema, EstimatorID
	r.At = at.UTC().Format(time.RFC3339Nano)
}

// Append adds one line to the ledger, creating a private file and directory
// when needed. It refuses a path that is not a regular file. Each record is
// one write, so concurrent commands can share a ledger.
func Append(path string, record Record) error {
	if path == "" {
		return errors.New("meter ledger path is empty")
	}
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("meter ledger is not a regular file")
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return errors.New("meter ledger directory cannot be created")
		}
	}
	line, err := json.Marshal(record)
	if err != nil || len(line) >= maxRecordLine {
		return errors.New("meter record cannot be encoded")
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return errors.New("meter ledger cannot be opened")
	}
	_, writeErr := file.Write(append(line, '\n'))
	if closeErr := file.Close(); writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		return errors.New("meter ledger cannot be written")
	}
	return nil
}

// Read returns the valid records of a ledger in file order and the number of
// lines it skipped: other schemas or estimators, damaged or over-long lines
// and records with unsafe names or negative counts.
func Read(path string) (records []Record, skipped int, err error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, 0, fmt.Errorf("meter ledger %s cannot be read", filepath.Base(path))
	}
	if !info.Mode().IsRegular() || info.Size() > maxLedgerSize {
		return nil, 0, fmt.Errorf("meter ledger %s is not a regular file under %d MiB", filepath.Base(path), maxLedgerSize>>20)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, fmt.Errorf("meter ledger %s cannot be read", filepath.Base(path))
	}
	defer file.Close()
	reader := bufio.NewReaderSize(io.LimitReader(file, maxLedgerSize), maxRecordLine)
	for {
		line, tooLong, readErr := readLine(reader)
		if line = bytes.TrimSpace(line); tooLong {
			skipped++
		} else if len(line) != 0 {
			var record Record
			if json.Unmarshal(line, &record) == nil && record.valid() {
				records = append(records, record)
			} else {
				skipped++
			}
		}
		if readErr != nil {
			return records, skipped, nil
		}
	}
}

// readLine returns the next line, or tooLong when it does not fit the
// reader's buffer; the rest of such a line is discarded.
func readLine(reader *bufio.Reader) (line []byte, tooLong bool, err error) {
	for {
		chunk, err := reader.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			tooLong = true
			continue
		}
		if tooLong {
			return nil, true, err
		}
		return chunk, false, err
	}
}

func (r Record) valid() bool {
	if r.Schema != Schema || r.Estimator != EstimatorID || !ValidLabel(r.Label) {
		return false
	}
	if r.Surface != SurfaceCLI && r.Surface != SurfaceMCP {
		return false
	}
	for _, name := range []string{r.Command, r.Operation, r.Tool, r.Session} {
		if name != "" && !namePattern.MatchString(name) {
			return false
		}
	}
	if r.Command == "" || r.Tools < 0 || r.DurationMs < 0 {
		return false
	}
	counts := []Count{r.Written, r.Read}
	for _, count := range []*Count{r.Stdout, r.Stderr} {
		if count != nil {
			counts = append(counts, *count)
		}
	}
	if r.NonText != nil {
		counts = append(counts, Count{Bytes: r.NonText.Bytes, Tokens: r.NonText.Items})
	}
	for _, count := range counts {
		// A token never spans less than a byte, which also bounds the sums.
		if count.Bytes < 0 || count.Tokens < 0 || count.Tokens > count.Bytes || count.Bytes > 1<<40 {
			return false
		}
	}
	return true
}
