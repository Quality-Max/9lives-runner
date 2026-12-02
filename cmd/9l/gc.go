package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/reclaim"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

const defaultReceipts = ".9lives/receipts"

func sweepOnStart(receiptDirs ...string) {
	if !reclaim.Supported {
		return
	}
	now := time.Now()
	_, _ = reclaim.Sweep(now, false)
	for _, dir := range receiptDirs {
		_, _ = runner.SweepInterrupted(dir, now, false)
	}
}

func gcCommand(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("gc", flag.ContinueOnError)
	fs.SetOutput(errOut)
	dryRun := fs.Bool("dry-run", false, "show cleanup actions without changing anything")
	receipts := fs.String("receipt-dir", defaultReceipts, "directory containing run state")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return exitUsage
	}
	if fs.NArg() != 0 || *receipts == "" {
		fmt.Fprintln(errOut, "9l: gc accepts --dry-run and --receipt-dir DIR")
		return exitUsage
	}
	if !reclaim.Supported {
		fmt.Fprintln(errOut, "9l: interrupted-run cleanup is unavailable on this operating system")
		return exitUsage
	}
	now := time.Now()
	scratch, scratchErr := reclaim.Sweep(now, *dryRun)
	runs, runErr := runner.SweepInterrupted(*receipts, now, *dryRun)
	count := 0
	for _, report := range []reclaim.Report{scratch, runs} {
		for _, action := range report.Actions {
			prefix := ""
			if *dryRun {
				prefix = "would "
			}
			fmt.Fprintf(out, "%s%s %q\n", prefix, action.Operation, action.Path)
			count++
		}
	}
	if count == 0 {
		fmt.Fprintln(out, "No eligible cleanup actions.")
	}
	if skipped := scratch.Skipped + runs.Skipped; skipped > 0 {
		fmt.Fprintf(errOut, "9l: gc skipped %d entries with invalid state or filesystem errors\n", skipped)
	}
	if scratch.Limited || runs.Limited {
		fmt.Fprintln(errOut, "9l: gc reached its sweep limit")
	}
	if scratchErr != nil || runErr != nil {
		fmt.Fprintln(errOut, "9l: gc could not safely open or read a cleanup directory")
		return exitUsage
	}
	return 0
}
