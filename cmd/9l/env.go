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
	"slices"
	"strings"
	"syscall"

	"github.com/Quality-Max/9lives-runner/internal/appenv"
)

// envCommand is the experimental application-environment command group.
func envCommand(args []string, out, errOut io.Writer) int {
	operations := []string{"inspect", "approve", "prepare", "start", "status", "stop", "reconcile", "discard"}
	if len(args) == 0 || !slices.Contains(operations, args[0]) {
		fmt.Fprintln(errOut, "9l: env takes one subcommand:", strings.Join(operations, ", "))
		return exitUsage
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if args[0] != "inspect" {
		return envLocalCommand(ctx, args[0], args[1:], out, errOut)
	}
	return envInspectCommand(ctx, args[1:], out, errOut)
}

func envInspectCommand(ctx context.Context, args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("env inspect", flag.ContinueOnError)
	fs.SetOutput(errOut)
	source := fs.String("source", "", "Compose file or Dockerfile that describes the application, relative to DIR")
	recipe := fs.String("recipe", "", "compare this existing recipe, relative to DIR, instead of drafting one")
	write := fs.String("write", "", "also save the draft as this new file, such as recipe.json, relative to DIR; an existing file is never replaced")
	format := fs.String("format", "text", "text or json")
	if err := fs.Parse(flagsFirst(args, map[string]bool{"--source": true, "--recipe": true, "--write": true, "--format": true})); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return exitUsage
	}
	emptyPath := false
	fs.Visit(func(f *flag.Flag) { emptyPath = emptyPath || f.Name != "format" && f.Value.String() == "" })
	if fs.NArg() > 1 || (*format != "text" && *format != "json") || (*recipe != "" && *write != "") || emptyPath {
		fmt.Fprintln(errOut, "9l: env inspect takes one directory, --format text|json, --source FILE, and either --recipe FILE or --write FILE")
		return exitUsage
	}
	directory := "."
	if fs.NArg() == 1 {
		directory = fs.Arg(0)
	}
	report, err := appenv.Inspect(ctx, appenv.InspectOptions{Workspace: directory, Source: *source, Recipe: *recipe})
	if err != nil {
		return envInspectError(errOut, err)
	}
	if *write != "" && report.Draft != nil {
		if err := appenv.WriteDraft(directory, *write, *report.Draft); err != nil {
			return envInspectError(errOut, err)
		}
		fmt.Fprintf(errOut, "9l: wrote the draft to %q. It is not a valid recipe until its requirements are resolved.\n", *write)
	}
	if *format == "json" {
		encoder := json.NewEncoder(out)
		encoder.SetEscapeHTML(false)
		if encoder.Encode(report) != nil {
			return exitUsage
		}
	} else {
		writeEnvInspection(out, report)
	}
	switch {
	case report.Status == appenv.InspectionBlocked:
		return exitIncomplete
	case *recipe != "" && report.Status != appenv.InspectionConsistent:
		return exitFailed
	}
	return 0
}

func envInspectError(errOut io.Writer, err error) int {
	fmt.Fprintln(errOut, "9l:", err)
	var rejection *appenv.Error
	if errors.As(err, &rejection) && rejection.Code == "unsupported-recipe-path" {
		fmt.Fprintln(errOut, "9l: name the recipe like recipe.json, shop-recipe.json or app-environment.json, outside hidden and dependency directories")
	}
	return exitUsage
}

func writeEnvInspection(out io.Writer, report appenv.Inspection) {
	switch report.Status {
	case appenv.InspectionBlocked:
		fmt.Fprintln(out, "Blocked: no recipe could be drafted.")
	case appenv.InspectionConsistent:
		fmt.Fprintln(out, "The recipe is valid and agrees with what was observed. This is not an approval.")
	default:
		if report.Draft != nil {
			fmt.Fprintln(out, "Draft for review. It is not a valid recipe or an approval yet.")
		} else {
			fmt.Fprintln(out, "The recipe needs review.")
		}
	}
	if report.Source != "" {
		fmt.Fprintf(out, "Source: %s\n", report.Source)
	}
	signals := map[string]appenv.Signal{}
	for _, signal := range report.Signals {
		signals[signal.Field] = signal
	}
	if len(report.Changes) > 0 {
		fmt.Fprintln(out, "\nProposed changes (values are repository text):")
	}
	for _, change := range report.Changes {
		if change.From != "" {
			fmt.Fprintf(out, "- %s = %s\n", change.Field, change.From)
		}
		fmt.Fprintf(out, "+ %s = %s", change.Field, change.To)
		if signal, ok := signals[change.Field]; ok {
			fmt.Fprintf(out, "  [%s%s]", signal.Confidence, envEvidence(signal.Evidence, "; "))
		}
		fmt.Fprintln(out)
	}
	if len(report.Ambiguities) > 0 {
		fmt.Fprintln(out, "\nUndecided, nothing was chosen:")
	}
	for _, ambiguity := range report.Ambiguities {
		fmt.Fprintf(out, "? %s (%s): %s\n", ambiguity.Field, ambiguity.Code, ambiguity.Message)
		for _, candidate := range ambiguity.Candidates {
			fmt.Fprintf(out, "    %s%s\n", candidate.Value, envEvidence(candidate.Evidence, "  from "))
		}
		if ambiguity.More > 0 {
			fmt.Fprintf(out, "    and %d more\n", ambiguity.More)
		}
	}
	if len(report.Requirements) > 0 {
		fmt.Fprintln(out, "\nRequired before approval:")
	}
	for _, requirement := range report.Requirements {
		fmt.Fprintf(out, "! %s (%s): %s%s\n", requirement.Field, requirement.Code, requirement.Message, envEvidence(requirement.Evidence, "  from "))
	}
	fmt.Fprintf(out, "\nRead %d files, skipped %d paths. Nothing was executed.\n", len(report.Files), len(report.Skipped)+report.SkippedMore)
}

func envEvidence(evidence []appenv.Evidence, prefix string) string {
	const shown = 3
	var places []string
	for index, item := range evidence {
		if index == shown {
			places = append(places, fmt.Sprintf("%d more", len(evidence)-shown))
			break
		}
		place := item.Path
		if item.Line > 0 {
			place = fmt.Sprintf("%s:%d", place, item.Line)
		}
		if item.Member != "" {
			place += " " + item.Member
		}
		places = append(places, place)
	}
	if len(places) == 0 {
		return ""
	}
	return prefix + strings.Join(places, ", ")
}
