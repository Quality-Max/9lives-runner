package meter

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
)

// ReportVersion is the version of the `9l meter report --format json` output.
const ReportVersion = 1

// Report compares the labels of one or more ledgers.
type Report struct {
	Version   int    `json:"version"`
	Estimator string `json:"estimator"`
	Records   int    `json:"records"`
	Skipped   int    `json:"skipped"`
	// Baseline is the label every other label is compared with.
	Baseline string  `json:"baseline,omitempty"`
	Rates    *Rates  `json:"rates,omitempty"`
	Labels   []Label `json:"labels"`
}

// Rates are the caller's prices in USD per million tokens. Read tokens are
// priced as model input and written tokens as model output.
type Rates struct {
	InputUSDPerMTok  float64 `json:"inputUSDPerMTok"`
	OutputUSDPerMTok float64 `json:"outputUSDPerMTok"`
}

// Label totals one label. Tokens is Written plus Read. Read holds command
// output, tool results and, once per MCP session, the instructions and the
// tool definitions that session ended with.
type Label struct {
	Label   string `json:"label"`
	Calls   int64  `json:"calls"`
	Written Count  `json:"written"`
	Read    Count  `json:"read"`
	Tokens  int64  `json:"tokens"`
	// Context is the part of Read that is instructions and definitions.
	Context     Count    `json:"context"`
	MCPSessions int      `json:"mcpSessions,omitempty"`
	NonText     *NonText `json:"nonText,omitempty"`
	Errors      int64    `json:"errors,omitempty"`
	// Unanswered counts MCP requests that were canceled or got no response.
	Unanswered int64 `json:"unanswered,omitempty"`
	// VsBaseline is Tokens divided by the baseline label's Tokens.
	VsBaseline       *float64 `json:"vsBaseline,omitempty"`
	EstimatedCostUSD *float64 `json:"estimatedCostUSD,omitempty"`
	Operations       []Line   `json:"operations"`
}

// Line totals one command, operation or tool within a label.
type Line struct {
	Surface   string `json:"surface"`
	Command   string `json:"command"`
	Operation string `json:"operation,omitempty"`
	Tool      string `json:"tool,omitempty"`
	Calls     int64  `json:"calls"`
	Written   Count  `json:"written"`
	Read      Count  `json:"read"`
	Errors    int64  `json:"errors,omitempty"`
	// Unanswered counts MCP requests that were canceled or got no response.
	Unanswered int64 `json:"unanswered,omitempty"`
}

type lineKey struct{ surface, command, operation, tool string }

type sessionKey struct{ label, command, session, operation string }

// Summarize totals records per label. baseline may be empty. rates may be nil.
func Summarize(records []Record, skipped int, baseline string, rates *Rates) Report {
	report := Report{Version: ReportVersion, Estimator: EstimatorID, Records: len(records), Skipped: skipped, Rates: rates, Labels: []Label{}}
	labels := map[string]*Label{}
	lines := map[string]map[lineKey]*Line{}
	sessions := map[string]map[string]bool{}
	// The last answered initialize and tools/list record of a session describe
	// the context that session carries; earlier ones are superseded. One that
	// failed or got no response changed nothing and is counted as a call.
	context := map[sessionKey]Record{}
	label := func(name string) *Label {
		if labels[name] == nil {
			labels[name] = &Label{Label: name, Operations: []Line{}}
			lines[name], sessions[name] = map[lineKey]*Line{}, map[string]bool{}
		}
		return labels[name]
	}
	line := func(record Record) *Line {
		key := lineKey{record.Surface, record.Command, record.Operation, record.Tool}
		if lines[record.Label][key] == nil {
			lines[record.Label][key] = &Line{Surface: key.surface, Command: key.command, Operation: key.operation, Tool: key.tool}
		}
		return lines[record.Label][key]
	}
	for _, record := range records {
		total := label(record.Label)
		if record.Surface == SurfaceMCP {
			sessions[record.Label][record.Command+"\x00"+record.Session] = true
			if (record.Operation == OperationInitialize || record.Operation == OperationToolsList) && !record.IsError && !record.Unanswered {
				context[sessionKey{record.Label, record.Command, record.Session, record.Operation}] = record
				continue
			}
		}
		entry := line(record)
		entry.Calls++
		entry.Written.add(record.Written)
		entry.Read.add(record.Read)
		total.Calls++
		total.Written.add(record.Written)
		total.Read.add(record.Read)
		if record.IsError || (record.ExitCode != nil && *record.ExitCode != 0) {
			entry.Errors++
			total.Errors++
		}
		if record.Unanswered {
			entry.Unanswered++
			total.Unanswered++
		}
		if record.NonText != nil {
			if total.NonText == nil {
				total.NonText = &NonText{}
			}
			total.NonText.Items += record.NonText.Items
			total.NonText.Bytes += record.NonText.Bytes
		}
	}
	for _, record := range context {
		total, entry := label(record.Label), line(record)
		entry.Calls++
		entry.Read.add(record.Read)
		total.Read.add(record.Read)
		total.Context.add(record.Read)
	}
	for name, total := range labels {
		total.MCPSessions = len(sessions[name])
		total.Tokens = total.Written.Tokens + total.Read.Tokens
		for _, entry := range lines[name] {
			total.Operations = append(total.Operations, *entry)
		}
		sort.Slice(total.Operations, func(i, j int) bool {
			a, b := total.Operations[i], total.Operations[j]
			if a.Surface != b.Surface {
				return a.Surface < b.Surface
			}
			if a.Command != b.Command {
				return a.Command < b.Command
			}
			if a.Operation != b.Operation {
				return a.Operation < b.Operation
			}
			return a.Tool < b.Tool
		})
		if rates != nil {
			cost := (float64(total.Read.Tokens)*rates.InputUSDPerMTok + float64(total.Written.Tokens)*rates.OutputUSDPerMTok) / 1e6
			total.EstimatedCostUSD = &cost
		}
		report.Labels = append(report.Labels, *total)
	}
	if base := labels[baseline]; base != nil && base.Tokens > 0 {
		report.Baseline = baseline
		for i := range report.Labels {
			ratio := float64(report.Labels[i].Tokens) / float64(base.Tokens)
			report.Labels[i].VsBaseline = &ratio
		}
	}
	sort.Slice(report.Labels, func(i, j int) bool {
		a, b := report.Labels[i], report.Labels[j]
		if (a.Label == report.Baseline) != (b.Label == report.Baseline) {
			return a.Label == report.Baseline
		}
		if a.Tokens != b.Tokens {
			return a.Tokens < b.Tokens
		}
		return a.Label < b.Label
	})
	return report
}

// WriteText prints the comparison and each label's breakdown.
func (report Report) WriteText(w io.Writer) {
	fmt.Fprintf(w, "9lives token meter — estimated tokens (%s), not provider-billed usage\n", report.Estimator)
	fmt.Fprintf(w, "%d records", report.Records)
	if report.Skipped != 0 {
		fmt.Fprintf(w, ", %d unreadable lines skipped", report.Skipped)
	}
	fmt.Fprintln(w)
	if len(report.Labels) == 0 {
		return
	}
	header := []string{"label", "calls", "written", "read", "tokens"}
	if report.Baseline != "" {
		header = append(header, "vs "+report.Baseline)
	}
	if report.Rates != nil {
		header = append(header, "est. USD")
	}
	rows := [][]string{header}
	for _, label := range report.Labels {
		row := []string{label.Label, group(label.Calls), group(label.Written.Tokens), group(label.Read.Tokens), group(label.Tokens)}
		if report.Baseline != "" {
			row = append(row, ratio(label.VsBaseline))
		}
		if report.Rates != nil && label.EstimatedCostUSD != nil {
			row = append(row, strconv.FormatFloat(*label.EstimatedCostUSD, 'f', 6, 64))
		}
		rows = append(rows, row)
	}
	fmt.Fprintln(w)
	table(w, rows, "")
	for _, label := range report.Labels {
		fmt.Fprintf(w, "\n%s", label.Label)
		if label.MCPSessions != 0 {
			fmt.Fprintf(w, " — %d MCP session(s), %s tokens of instructions and tool definitions in context", label.MCPSessions, group(label.Context.Tokens))
		}
		if label.Errors != 0 {
			fmt.Fprintf(w, " — %d call(s) ended in an error", label.Errors)
		}
		if label.Unanswered != 0 {
			fmt.Fprintf(w, " — %d call(s) got no response", label.Unanswered)
		}
		fmt.Fprintln(w)
		rows = [][]string{{"surface", "command", "operation", "calls", "written", "read"}}
		for _, line := range label.Operations {
			operation := line.Operation
			if line.Tool != "" {
				operation = line.Tool
			}
			if operation == "" {
				operation = "-"
			}
			rows = append(rows, []string{line.Surface, line.Command, operation, group(line.Calls), group(line.Written.Tokens), group(line.Read.Tokens)})
		}
		table(w, rows, "  ")
		if label.NonText != nil {
			fmt.Fprintf(w, "  %d non-text result part(s), %s bytes, not counted as tokens\n", label.NonText.Items, group(label.NonText.Bytes))
		}
	}
	if report.Rates != nil {
		fmt.Fprintf(w, "\nCost uses your rates: read tokens at $%s and written tokens at $%s per million.\n",
			strconv.FormatFloat(report.Rates.InputUSDPerMTok, 'f', -1, 64), strconv.FormatFloat(report.Rates.OutputUSDPerMTok, 'f', -1, 64))
	}
}

// table left-aligns the first columns of text and right-aligns numbers.
func table(w io.Writer, rows [][]string, indent string) {
	widths := map[int]int{}
	for _, row := range rows {
		for i, cell := range row {
			if size := len([]rune(cell)); size > widths[i] {
				widths[i] = size
			}
		}
	}
	for _, row := range rows {
		var line strings.Builder
		line.WriteString(indent)
		for i, cell := range row {
			pad := strings.Repeat(" ", widths[i]-len([]rune(cell)))
			if i != 0 {
				line.WriteString("  ")
			}
			if _, err := strconv.ParseFloat(strings.TrimSuffix(strings.ReplaceAll(cell, ",", ""), "×"), 64); err == nil {
				line.WriteString(pad + cell)
			} else {
				line.WriteString(cell + pad)
			}
		}
		fmt.Fprintln(w, strings.TrimRight(line.String(), " "))
	}
}

func group(n int64) string {
	digits := strconv.FormatInt(n, 10)
	var out strings.Builder
	for i, digit := range digits {
		if i != 0 && (len(digits)-i)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteRune(digit)
	}
	return out.String()
}

func ratio(value *float64) string {
	if value == nil || math.IsNaN(*value) || math.IsInf(*value, 0) {
		return "-"
	}
	return strconv.FormatFloat(*value, 'f', 2, 64) + "×"
}
