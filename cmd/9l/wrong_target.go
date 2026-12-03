package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/prove/wrongtarget"
)

func wrongTargetCommand(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("prove --wrong-target", flag.ContinueOnError)
	fs.SetOutput(errOut)
	var selection wrongtarget.Selection
	fs.StringVar(&selection.Profile, "profile", "", "fixture assertion profile: weak or strong")
	fs.StringVar(&selection.Action, "action", "", "selected action: open-editor")
	fs.StringVar(&selection.Alternative, "alternative", "", "alternate record: record-b or record-missing")
	format := fs.String("format", "text", "text or json")
	timeout := fs.Duration("timeout", wrongtarget.DefaultTimeout, "per-run timeout (maximum 30s)")
	receiptDir := fs.String("receipt-dir", defaultReceipts, "directory for receipts and proof report")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 || (*format != "text" && *format != "json") {
		fmt.Fprintln(errOut, "9l: wrong-target takes fixture options and text or json format")
		return 2
	}
	if err := selection.Validate(); err != nil {
		fmt.Fprintln(errOut, "9l: wrong-target:", err)
		return 2
	}
	if *timeout <= 0 || *timeout > wrongtarget.MaxTimeout {
		fmt.Fprintln(errOut, "9l: wrong-target: timeout must be positive and at most 30s")
		return 2
	}
	sweepOnStart(*receiptDir)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	report, err := runWrongTarget(ctx, selection, *receiptDir, *timeout)
	if err != nil {
		fmt.Fprintln(errOut, "9l: wrong-target:", err)
		return 1
	}
	if *format == "json" {
		if err := json.NewEncoder(out).Encode(report); err != nil {
			return 1
		}
	} else {
		fmt.Fprintf(out, "Wrong-target %s (%s): %s → %s: %s (injected: %t)\n", selection.Action, selection.Profile,
			report.IntendedRecord, selection.Alternative, report.Result, report.Injected)
		if report.Baseline.Reason != "" {
			fmt.Fprintln(out, "Baseline:", report.Baseline.Reason)
		}
		if report.Mutant != nil && report.Mutant.Reason != "" {
			fmt.Fprintln(out, "Mutant:", report.Mutant.Reason)
		}
		fmt.Fprintln(out, report.Limits)
		if report.Path != "" {
			fmt.Fprintln(out, "Report:", report.Path)
		}
	}
	if !report.Complete() {
		return 1
	}
	return 0
}

func runWrongTarget(ctx context.Context, selection wrongtarget.Selection, receiptDir string, timeout time.Duration) (wrongtarget.Report, error) {
	report, err := wrongtarget.Run(ctx, selection, receiptDir, timeout)
	if err != nil {
		return report, err
	}
	if report.Baseline.RunID != "" {
		path, err := saveReport(filepath.Join(receiptDir, "proofs"), report.Baseline.RunID, report)
		if err != nil {
			return report, fmt.Errorf("proof report could not be saved: %w", err)
		}
		report.Path = path
	}
	return report, nil
}
