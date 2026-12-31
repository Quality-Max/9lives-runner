package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/meter"
)

const (
	// meterEnv names a ledger file. When set, every 9l command and the MCP
	// server record their own token counts there.
	meterEnv        = "NINELIVES_METER"
	meterLabelEnv   = "NINELIVES_METER_LABEL"
	defaultLedger   = ".9lives/meter.jsonl"
	defaultLabel    = "9lives"
	meterMaxMCPLine = 32 << 20
	meterWaitDelay  = 2 * time.Second
)

func meterCommand(args []string, in io.Reader, out, errOut io.Writer) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprint(out, `9l meter — experimental: estimate the tokens an agent writes and reads

  9l meter run [--ledger FILE] [--label NAME] [--operation NAME] -- <command> [args...]
          # run any command unchanged and count its command line, stdout and stderr
  9l meter mcp [--ledger FILE] [--label NAME] -- <server command> [args...]
          # relay any stdio MCP server unchanged and count instructions, tool definitions, arguments and results
  9l meter report [--ledger FILE]... [--baseline LABEL] [--format text|json]
          [--input-usd-per-mtok N --output-usd-per-mtok N]

Set NINELIVES_METER=FILE to have every 9l command and 9l mcp record itself
under the label 9lives (NINELIVES_METER_LABEL changes it). The ledger holds
counts only. Tokens are estimates, not a provider's billed usage.
`)
		return 0
	}
	switch args[0] {
	case "run":
		return meterRunCommand(args[1:], out, errOut)
	case "mcp":
		return meterMCPCommand(args[1:], in, out, errOut)
	case "report":
		return meterReportCommand(args[1:], out, errOut)
	}
	fmt.Fprintln(errOut, "9l: meter needs run, mcp or report")
	return exitUsage
}

type meterTarget struct {
	ledger, label, operation string
	command                  []string
}

// meterWrapped parses the options of `meter run` and `meter mcp`. The
// wrapped command follows "--" so its own flags are never read as ours.
func meterWrapped(name string, args []string, operation bool, errOut io.Writer) (meterTarget, int) {
	fs := flag.NewFlagSet("meter "+name, flag.ContinueOnError)
	fs.SetOutput(errOut)
	ledger := fs.String("ledger", "", "ledger file (default: $"+meterEnv+" or "+defaultLedger+")")
	label := fs.String("label", "", "label that groups these records in the report (default: the command name)")
	var operationName *string
	if operation {
		operationName = fs.String("operation", "", "short name for what this command does, shown in the report")
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return meterTarget{}, 0
		}
		return meterTarget{}, exitUsage
	}
	target := meterTarget{ledger: *ledger, label: *label, command: fs.Args()}
	if len(target.command) == 0 || target.command[0] == "" {
		fmt.Fprintf(errOut, "9l: meter %s needs a command after --\n", name)
		return meterTarget{}, exitUsage
	}
	if target.ledger == "" {
		target.ledger = ledgerPath()
	}
	tool := commandName(target.command[0])
	if target.label == "" {
		if target.label = tool; tool == "9l" {
			target.label = defaultLabel
		}
	}
	if !meter.ValidLabel(target.label) {
		fmt.Fprintln(errOut, "9l: --label needs up to 48 letters, digits or . _ : / + -, starting with a letter or digit")
		return meterTarget{}, exitUsage
	}
	if operation {
		if target.operation = *operationName; target.operation == "" && tool == "9l" && len(target.command) > 1 {
			target.operation = meterOperation(target.command[1:])
		}
		if target.operation != "" && meter.Name(target.operation) != target.operation {
			fmt.Fprintln(errOut, "9l: --operation needs a short name of letters, digits or . _ : / + -")
			return meterTarget{}, exitUsage
		}
	}
	return target, -1
}

func ledgerPath() string {
	if path := os.Getenv(meterEnv); path != "" {
		return path
	}
	return defaultLedger
}

// commandName is the stored name of an executable: its base name without a
// Windows extension, or "other" when that is not a plain identifier.
func commandName(executable string) string {
	base := filepath.Base(executable)
	for _, extension := range []string{".exe", ".cmd", ".bat"} {
		if len(base) > len(extension) && strings.EqualFold(base[len(base)-len(extension):], extension) {
			base = base[:len(base)-len(extension)]
		}
	}
	return meter.Name(base)
}

// meterOperation names a 9l invocation by its subcommand. Anything else is
// "other", so no argument text reaches the ledger.
func meterOperation(args []string) string {
	if len(args) == 0 {
		return "help"
	}
	switch args[0] {
	case "--help", "-h":
		return "help"
	case "--version":
		return "version"
	case "gc", "dashboard", "diagnose", "meter":
		return args[0]
	}
	for _, name := range commands {
		if args[0] == name {
			return name
		}
	}
	return meter.Other
}

func commandLine(argv []string) meter.Count { return meter.EstimateString(strings.Join(argv, " ")) }

func appendRecord(ledger string, record meter.Record, errOut io.Writer) {
	if err := meter.Append(ledger, record); err != nil {
		fmt.Fprintln(errOut, "9l: meter:", err)
	}
}

func newCLIRecord(label, command, operation string, argv []string, stdout, stderr meter.Count, code int, started time.Time) meter.Record {
	read := stdout
	read.Bytes, read.Tokens = read.Bytes+stderr.Bytes, read.Tokens+stderr.Tokens
	record := meter.Record{Label: label, Surface: meter.SurfaceCLI, Command: command, Operation: operation,
		Written: commandLine(argv), Read: read, Stdout: &stdout, Stderr: &stderr, ExitCode: &code,
		DurationMs: time.Since(started).Milliseconds()}
	record.Stamp(time.Now())
	return record
}

// countingWriter passes writes through and counts them.
type countingWriter struct {
	mu    sync.Mutex
	w     io.Writer
	count meter.Estimator
}

func (c *countingWriter) Write(data []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, err := c.w.Write(data)
	if n > 0 {
		_, _ = c.count.Write(data[:n])
	}
	return n, err
}

func (c *countingWriter) total() meter.Count {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.count.Count()
}

// meterInvocation makes a 9l command record itself when NINELIVES_METER
// names a ledger. The MCP server meters its own messages, and the meter
// command records the commands it wraps instead of itself.
func meterInvocation(args []string, out, errOut io.Writer) (io.Writer, io.Writer, func(code int)) {
	ledger := os.Getenv(meterEnv)
	if ledger == "" || (len(args) > 0 && (args[0] == "mcp" || args[0] == "meter")) {
		return out, errOut, func(int) {}
	}
	label := meterLabel(errOut)
	started := time.Now()
	stdout, stderr := &countingWriter{w: out}, &countingWriter{w: errOut}
	return stdout, stderr, func(code int) {
		record := newCLIRecord(label, "9l", meterOperation(args), append([]string{"9l"}, args...), stdout.total(), stderr.total(), code, started)
		appendRecord(ledger, record, errOut)
	}
}

func meterLabel(errOut io.Writer) string {
	label := os.Getenv(meterLabelEnv)
	if label == "" {
		return defaultLabel
	}
	if !meter.ValidLabel(label) {
		fmt.Fprintln(errOut, "9l: meter: ignoring an invalid "+meterLabelEnv)
		return defaultLabel
	}
	return label
}

// meterServer returns the meter of the 9l MCP server, or nil when
// NINELIVES_METER is unset.
func meterServer(errOut io.Writer) *meter.MCP {
	ledger := os.Getenv(meterEnv)
	if ledger == "" {
		return nil
	}
	return meter.NewMCP(meterLabel(errOut), "9l", func(record meter.Record) { appendRecord(ledger, record, errOut) })
}

// startMetered starts the wrapped command. It never meters itself a second
// time through an inherited NINELIVES_METER, and it passes a termination
// request on so the command can stop its own children.
func startMetered(command *exec.Cmd, errOut io.Writer) (stop func(), ok bool) {
	command.Env = append(os.Environ(), meterEnv+"=")
	command.WaitDelay = meterWaitDelay
	// Listen before the command starts: a request that arrives in between
	// would end the wrapper and leave the command running. An interrupt that
	// is ignored here is added later, so that the command still inherits that.
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, syscall.SIGTERM)
	if !signal.Ignored(os.Interrupt) {
		signal.Notify(signals, os.Interrupt)
	}
	if err := command.Start(); err != nil {
		signal.Stop(signals)
		fmt.Fprintf(errOut, "9l: meter: cannot start %s\n", commandName(command.Path))
		return nil, false
	}
	// A terminal interrupt already reaches the command, which shares the
	// foreground process group. Without a terminal it is passed on. Standard
	// input from /dev/null is a character device and not a terminal.
	interactive := isTerminal(os.Stdin)
	signal.Notify(signals, os.Interrupt)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case received := <-signals:
				if received == syscall.SIGTERM {
					if command.Process.Signal(syscall.SIGTERM) != nil {
						_ = command.Process.Kill()
					}
				} else if !interactive {
					_ = command.Process.Signal(os.Interrupt)
				}
			case <-done:
				return
			}
		}
	}()
	return func() { signal.Stop(signals); close(done) }, true
}

// exitCodeOf is the wrapped command's own exit code, or 1 when a signal
// ended it.
func exitCodeOf(command *exec.Cmd) int {
	if command.ProcessState != nil {
		if code := command.ProcessState.ExitCode(); code >= 0 {
			return code
		}
	}
	return 1
}

func meterRunCommand(args []string, out, errOut io.Writer) int {
	target, code := meterWrapped("run", args, true, errOut)
	if code >= 0 {
		return code
	}
	started := time.Now()
	stdout, stderr := &countingWriter{w: out}, &countingWriter{w: errOut}
	command := exec.Command(target.command[0], target.command[1:]...)
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, stdout, stderr
	stop, ok := startMetered(command, errOut)
	if !ok {
		return exitUsage
	}
	_ = command.Wait()
	stop()
	code = exitCodeOf(command)
	record := newCLIRecord(target.label, commandName(target.command[0]), target.operation, target.command, stdout.total(), stderr.total(), code, started)
	appendRecord(target.ledger, record, errOut)
	return code
}

func meterMCPCommand(args []string, in io.Reader, out, errOut io.Writer) int {
	target, code := meterWrapped("mcp", args, false, errOut)
	if code >= 0 {
		return code
	}
	session := meter.NewMCP(target.label, commandName(target.command[0]), func(record meter.Record) { appendRecord(target.ledger, record, errOut) })
	fromServer := &lineRelay{destination: out, limit: meterMaxMCPLine, observe: session.Server, oversized: func(count meter.Count) { session.Unparsed(true, count) }}
	command := exec.Command(target.command[0], target.command[1:]...)
	// The command copies its output into the relay, so Wait ends with the
	// server: output a descendant still holds open is drained for at most
	// meterWaitDelay and never keeps the wrapper running.
	command.Stdout, command.Stderr = fromServer, errOut
	toServer, err := command.StdinPipe()
	if err != nil {
		fmt.Fprintln(errOut, "9l: meter: cannot connect the server")
		return exitUsage
	}
	stop, ok := startMetered(command, errOut)
	if !ok {
		return exitUsage
	}
	go func() {
		// The host closing its side ends the server's input too.
		relayLines(in, toServer, meterMaxMCPLine, session.Client, func(count meter.Count) { session.Unparsed(false, count) })
		_ = toServer.Close()
	}()
	_ = command.Wait()
	stop()
	fromServer.flush()
	session.Close()
	return exitCodeOf(command)
}

// lineRelay forwards a newline-delimited stream as it is written. It hands
// each complete line to observe before forwarding the chunk that ends it, so
// the other side cannot answer a message, or reuse its ID, before the meter
// has seen it. The start of a line is forwarded as it arrives. A line over
// limit bytes is still forwarded in full; it is counted as sent and handed
// to oversized instead.
type lineRelay struct {
	destination io.Writer
	limit       int
	observe     func([]byte)
	oversized   func(meter.Count)

	mu   sync.Mutex
	line []byte
	long *meter.Estimator
	// gone is set once the destination refuses a write. What follows is
	// taken and dropped, so the writing side never blocks on a reader that
	// has left.
	gone bool
}

func (r *lineRelay) Write(data []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for rest := data; len(rest) != 0 && !r.gone; {
		chunk := rest
		end := bytes.IndexByte(rest, '\n')
		if end >= 0 {
			chunk = rest[:end+1]
		}
		rest = rest[len(chunk):]
		if r.long == nil && len(r.line)+len(chunk) > r.limit {
			r.long = &meter.Estimator{}
			_, _ = r.long.Write(r.line)
			r.line = r.line[:0]
		}
		if r.long != nil {
			_, _ = r.long.Write(chunk)
		} else {
			r.line = append(r.line, chunk...)
		}
		if end >= 0 {
			r.finish()
		}
		if _, err := r.destination.Write(chunk); err != nil {
			r.gone = true
		}
	}
	return len(data), nil
}

// finish hands the line collected so far to its observer.
func (r *lineRelay) finish() {
	if r.long != nil {
		r.oversized(r.long.Count())
	} else if len(r.line) != 0 {
		r.observe(r.line)
	}
	r.line, r.long = r.line[:0], nil
}

// flush hands on a last line that did not end in a newline.
func (r *lineRelay) flush() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.finish()
}

// relayLines copies a newline-delimited stream through a lineRelay until the
// source ends.
func relayLines(source io.Reader, destination io.Writer, limit int, observe func([]byte), oversized func(meter.Count)) {
	relay := &lineRelay{destination: destination, limit: limit, observe: observe, oversized: oversized}
	_, _ = io.Copy(relay, source)
	relay.flush()
}

func meterReportCommand(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("meter report", flag.ContinueOnError)
	fs.SetOutput(errOut)
	var ledgers stringList
	fs.Var(&ledgers, "ledger", "ledger file to read (repeatable; default: $"+meterEnv+" or "+defaultLedger+")")
	baseline := fs.String("baseline", defaultLabel, "label the others are compared with")
	format := fs.String("format", "text", "text or json")
	inputRate := fs.Float64("input-usd-per-mtok", 0, "your price for a million tokens the model reads")
	outputRate := fs.Float64("output-usd-per-mtok", 0, "your price for a million tokens the model writes")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return exitUsage
	}
	if fs.NArg() != 0 || (*format != "text" && *format != "json") {
		fmt.Fprintln(errOut, "9l: meter report takes --ledger files and --format text or json")
		return exitUsage
	}
	var rates *meter.Rates
	if flagWasSet(fs, "input-usd-per-mtok") || flagWasSet(fs, "output-usd-per-mtok") {
		if !flagWasSet(fs, "input-usd-per-mtok") || !flagWasSet(fs, "output-usd-per-mtok") || !validRate(*inputRate) || !validRate(*outputRate) {
			fmt.Fprintln(errOut, "9l: meter report needs both --input-usd-per-mtok and --output-usd-per-mtok, each from 0 to 1000000")
			return exitUsage
		}
		rates = &meter.Rates{InputUSDPerMTok: *inputRate, OutputUSDPerMTok: *outputRate}
	}
	if len(ledgers) == 0 {
		ledgers = stringList{ledgerPath()}
	}
	var records []meter.Record
	skipped := 0
	for _, path := range ledgers {
		read, bad, err := meter.Read(path)
		if err != nil {
			fmt.Fprintln(errOut, "9l:", err)
			return exitUsage
		}
		records, skipped = append(records, read...), skipped+bad
	}
	report := meter.Summarize(records, skipped, *baseline, rates)
	if *format == "json" {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(report); err != nil {
			return exitUsage
		}
		return 0
	}
	report.WriteText(out)
	return 0
}

func validRate(rate float64) bool { return rate >= 0 && rate <= 1e6 }
