package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/report/junit"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// reportFile is a file a command writes next to its result, named by an
// option such as --junit or --view.
type reportFile struct {
	// option is the flag as typed, noun what it writes ("XML file") and
	// probe the pattern of its temporary files.
	option, noun, probe string
	path                string
	mode                os.FileMode
}

// newReportFile checks a report path without touching the file system: it
// names a file, not a directory, below an existing directory or one that
// can be created. A path that fails here is a usage error, found before any
// test process starts.
func newReportFile(option, noun, probe string, mode os.FileMode, raw string) (reportFile, error) {
	needsPath := errors.New(option + " needs the path of the " + noun + " to write")
	if strings.TrimSpace(raw) == "" || strings.ContainsAny(raw, "\x00\r\n") || strings.HasSuffix(raw, "/") || strings.HasSuffix(raw, string(filepath.Separator)) {
		return reportFile{}, needsPath
	}
	path, err := filepath.Abs(raw)
	if err != nil {
		return reportFile{}, needsPath
	}
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return reportFile{}, errors.New(option + " names a directory or special file, not a report file")
	}
	// The nearest existing ancestor decides whether the directory can exist.
	for directory := filepath.Dir(path); ; directory = filepath.Dir(directory) {
		info, err := os.Stat(directory)
		if err == nil && !info.IsDir() {
			return reportFile{}, errors.New(option + " names a file below something that is not a directory")
		}
		if err == nil || filepath.Dir(directory) == directory {
			break
		}
	}
	return reportFile{option: option, noun: noun, probe: probe, path: path, mode: mode}, nil
}

// prepare creates the report's directory and proves a file can be written
// there, so a run does not finish only to find its report has nowhere to go.
func (file reportFile) prepare() error {
	directory := filepath.Dir(file.path)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return errors.New(file.option + ": the report directory cannot be created")
	}
	probe, err := os.CreateTemp(directory, file.probe)
	if err != nil {
		return errors.New(file.option + ": the report directory is not writable")
	}
	_ = probe.Close()
	_ = os.Remove(probe.Name())
	return nil
}

// replace writes the report atomically, so a reader never sees half of one.
func (file reportFile) replace(content []byte) error {
	temporary, err := os.CreateTemp(filepath.Dir(file.path), file.probe)
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	if _, err = temporary.Write(content); err == nil {
		err = temporary.Chmod(file.mode)
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temporary.Name(), file.path)
	}
	return err
}

// finished returns the command's exit code after an attempt to write the
// report. A report that cannot be written makes an otherwise successful
// command exit incomplete; it never lowers a code that already says the run
// failed, was misused or is incomplete.
func (file reportFile) finished(err error, code int, errOut io.Writer) int {
	if err != nil {
		fmt.Fprintf(errOut, "9l: %s: the report was not written: %v\n", file.option, err)
		if code == exitPassed {
			return exitIncomplete
		}
	}
	return code
}

// junitReport is the --junit option of `9l run` and `9l result`: a JUnit XML
// file written from the run result, readable by whatever uploads it.
type junitReport struct {
	path string
}

func (report *junitReport) file() reportFile {
	return reportFile{option: "--junit", noun: "XML file", probe: ".junit-*", mode: 0o644, path: report.path}
}

func newJUnitReport(raw string) (*junitReport, error) {
	file, err := newReportFile("--junit", "XML file", ".junit-*", 0o644, raw)
	if err != nil {
		return nil, err
	}
	return &junitReport{path: file.path}, nil
}

func (report *junitReport) prepare() error { return report.file().prepare() }

// write replaces the report. It holds only what the receipts hold, redacted
// again on the way out.
func (report *junitReport) write(summary runner.RunSummary) error {
	// Suites and classnames are named by the spec. A path below the working
	// directory is written relative to it and with forward slashes, so a
	// dashboard sees the same name on every machine and no home directory.
	receipts := make([]runner.Receipt, len(summary.Receipts))
	for index, receipt := range summary.Receipts {
		receipts[index] = receipt.WithSpecNames(func(spec string) string { return filepath.ToSlash(displayPath(spec)) })
	}
	summary.Receipts = receipts
	// Not-selected inputs name the same specs, so they use the same form;
	// a job that ran is then recognized and not listed twice.
	notSelected := make([]runner.Skipped, len(summary.NotSelected))
	for index, input := range summary.NotSelected {
		input.Input = filepath.ToSlash(displayPath(input.Input))
		notSelected[index] = input
	}
	summary.NotSelected = notSelected
	content, err := junit.Render(summary)
	if err != nil {
		return err
	}
	return report.file().replace(content)
}

// finish writes the report after a run or a loaded result and returns the
// exit code; see reportFile.finished.
func (report *junitReport) finish(summary runner.RunSummary, code int, errOut io.Writer) int {
	if report == nil {
		return code
	}
	return report.file().finished(report.write(summary), code, errOut)
}
