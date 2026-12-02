package main

import (
	"fmt"
	"io"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

func printIsolation(out io.Writer, report runner.IsolationReport) {
	fmt.Fprintln(out, "Isolation check (advisory)")
	for _, spec := range report.Comparisons {
		fmt.Fprintf(out, "  %s", spec.Spec)
		if spec.Target != "" {
			fmt.Fprintf(out, " [%s]", spec.Target)
		}
		fmt.Fprintf(out, " %s", spec.Status)
		if spec.Reason != "" {
			fmt.Fprintf(out, " (%s)", spec.Reason)
		}
		fmt.Fprintln(out)
		for _, test := range spec.Tests {
			if test.Status != "same" {
				fmt.Fprintf(out, "    line %d", test.Line)
				if test.ProjectID != "" {
					fmt.Fprintf(out, " [project %s]", test.ProjectID[:12])
				}
				fmt.Fprintf(out, ", test %s: %s (%s → %s)", test.TestID,
					test.Status, test.Grouped, test.Solo)
				if test.Reason != "" {
					fmt.Fprintf(out, " (%s)", test.Reason)
				}
				fmt.Fprintln(out)
			}
		}
		if spec.Grouped != nil {
			fmt.Fprintf(out, "    grouped receipt %s\n", spec.Grouped.ReceiptPath)
		}
		if spec.Solo != nil {
			fmt.Fprintf(out, "    solo receipt    %s\n", spec.Solo.ReceiptPath)
		}
	}
}
