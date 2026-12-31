package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/appenv"
	"github.com/Quality-Max/9lives-runner/internal/localenv"
)

// envStateVariable selects another state directory, for example one per CI
// job. It must be private and outside the checkout.
const envStateVariable = "NINELIVES_ENV_STATE"

type envLocalFlags struct {
	set                                *flag.FlagSet
	recipe, inputs, restart, directory string
	format                             string
	validFor                           time.Duration
	output                             bool
}

// envLocalCommand runs one lifecycle operation of the local provider.
func envLocalCommand(ctx context.Context, name string, args []string, out, errOut io.Writer) int {
	f := envLocalFlags{set: flag.NewFlagSet("env "+name, flag.ContinueOnError)}
	f.set.SetOutput(errOut)
	f.set.StringVar(&f.format, "format", "text", "text or json")
	source := name == "approve" || name == "prepare" || name == "start"
	if source {
		f.set.StringVar(&f.recipe, "recipe", "", "recipe file, relative to the checkout's root")
		f.set.StringVar(&f.directory, "directory", ".", "a directory of the checkout")
	}
	switch name {
	case "approve":
		f.set.StringVar(&f.inputs, "inputs", "", "approve the inputs with this digest, printed by a review without this flag")
		f.set.DurationVar(&f.validFor, "valid-for", 7*24*time.Hour, "how long the approval is valid, at most 720h")
	case "start":
		f.set.StringVar(&f.restart, "restart", "", "start the next generation of this stopped environment, with fresh state")
	}
	if name == "prepare" || name == "start" {
		f.set.BoolVar(&f.output, "show-output", false, "print the redacted end of a failed build, service or step, and the smoke's output, to stderr")
	}
	values := map[string]bool{"--format": true, "--recipe": true, "--directory": true, "--inputs": true, "--valid-for": true, "--restart": true}
	if err := f.set.Parse(flagsFirst(args, values)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return exitUsage
	}
	wantsID := map[string][2]int{"status": {0, 1}, "stop": {1, 1}, "reconcile": {0, 1}, "discard": {1, 1}}[name]
	if count := f.set.NArg(); count < wantsID[0] || count > wantsID[1] || (f.format != "text" && f.format != "json") ||
		(source && f.recipe == "") || (name == "approve" && f.format == "json" && f.inputs == "") || (name == "discard" && f.format == "json") {
		fmt.Fprintf(errOut, "9l: invalid arguments for env %s; see 9l help\n", name)
		return exitUsage
	}
	options := localenv.Options{State: os.Getenv(envStateVariable), Version: version, Progress: func(message string) { fmt.Fprintln(errOut, "9l:", message) }}
	if f.output {
		options.Output = errOut
	}
	engine, err := localenv.Open(options)
	if err != nil {
		fmt.Fprintln(errOut, "9l:", err)
		return exitUsage
	}
	defer engine.Close()
	from := localenv.Source{Workspace: f.directory, Recipe: f.recipe}
	switch name {
	case "approve":
		return envApprove(ctx, engine, from, f, out, errOut)
	case "prepare":
		preparation, err := engine.Prepare(ctx, from)
		if err != nil {
			fmt.Fprintln(errOut, "9l:", err)
			return envLocalExit(err)
		}
		if f.format == "json" {
			// The contract does not name the local entry that discard needs.
			return envJSON(out, struct {
				ID          string             `json:"id"`
				Preparation appenv.Preparation `json:"preparation"`
			}{preparation.ID, preparation.Preparation})
		}
		fmt.Fprintf(out, "Prepared %s. Nothing was started.\nDelete its images with: 9l env discard %s\n", preparation.ID, preparation.ID)
		return 0
	case "start":
		environment, err := engine.Start(ctx, from, f.restart)
		return envRecord(out, errOut, f.format, environment, err, appenv.StateReady)
	case "stop":
		environment, err := engine.Stop(ctx, f.set.Arg(0))
		return envRecord(out, errOut, f.format, environment, err, appenv.StateStopped)
	case "status":
		return envStatus(ctx, engine, f, out, errOut)
	case "reconcile":
		return envReconcile(ctx, engine, f, out, errOut)
	default: // discard
		if err := engine.Discard(ctx, f.set.Arg(0)); err != nil {
			fmt.Fprintln(errOut, "9l:", err)
			return envLocalExit(err)
		}
		fmt.Fprintln(out, "Deleted the preparation and the images it built.")
		return 0
	}
}

func envApprove(ctx context.Context, engine *localenv.Engine, source localenv.Source, f envLocalFlags, out, errOut io.Writer) int {
	if f.inputs != "" {
		approval, err := engine.Approve(ctx, source, f.inputs, f.validFor)
		if err != nil {
			fmt.Fprintln(errOut, "9l:", err)
			return envLocalExit(err)
		}
		if f.format == "json" {
			return envJSON(out, approval)
		}
		fmt.Fprintf(out, "Approved for this machine until %s.\n", approval.ExpiresAt.Format(time.RFC3339))
		return 0
	}
	review, err := engine.Review(ctx, source)
	if err != nil {
		fmt.Fprintln(errOut, "9l:", err)
		return envLocalExit(err)
	}
	writeEnvReview(out, review)
	return exitIncomplete // reviewed, not approved
}

// writeEnvReview prints what would run. Text comes from the repository and is
// quoted.
func writeEnvReview(out io.Writer, review localenv.Review) {
	recipe, inputs := review.Recipe, review.Inputs
	fmt.Fprintf(out, "Review of %q at commit %s for %s. Nothing is approved yet.\n", inputs.Recipe.Path, inputs.Commit, inputs.Platform)
	command := func(label string, command *appenv.Command) {
		if command != nil {
			fmt.Fprintf(out, "    %s: %q", label, command.Args)
			if command.Workdir != "" {
				fmt.Fprintf(out, " in %q", command.Workdir)
			}
			fmt.Fprintln(out)
		}
	}
	environment := func(entries []appenv.EnvVar) {
		for _, entry := range entries {
			switch {
			case entry.Value != nil:
				fmt.Fprintf(out, "    %s=%q\n", entry.Name, *entry.Value)
			case entry.Secret != "":
				fmt.Fprintf(out, "    %s from secret %s\n", entry.Name, entry.Secret)
			default:
				fmt.Fprintf(out, "    %s from endpoint %s\n", entry.Name, entry.Endpoint)
			}
		}
	}
	fmt.Fprintln(out, "\nRuns on this machine's Docker:")
	for _, service := range recipe.Services {
		if service.Build != nil {
			fmt.Fprintf(out, "  service %s: build %q with %q, target %q\n", service.Name, service.Build.Context, service.Build.Dockerfile, service.Build.Target)
			for _, arg := range service.Build.Args {
				fmt.Fprintf(out, "    build argument %s=%q\n", arg.Name, arg.Value)
			}
		} else {
			fmt.Fprintf(out, "  service %s: image %s\n", service.Name, service.Image)
		}
		command("start", service.Start)
		command("health", service.Health.Command)
		if service.Health.HTTP != nil {
			fmt.Fprintf(out, "    health: GET %q answers %d\n", service.Health.HTTP.Path, service.Health.HTTP.Status)
		}
		environment(service.Environment)
		for _, volume := range service.Volumes {
			fmt.Fprintf(out, "    volume %s at %q\n", volume.Name, volume.Path)
		}
		fmt.Fprintf(out, "    limits: %d CPU-millis, %d MiB memory, %d MiB storage\n", service.Resources.CPUMillis, service.Resources.MemoryMiB, service.Resources.DiskMiB)
	}
	for _, step := range recipe.Steps {
		fmt.Fprintf(out, "  %s %s in a container of %s, at most %ds\n", step.Kind, step.Name, step.Service, step.TimeoutSeconds)
		command("command", &step.Command)
		environment(step.Environment)
	}
	fmt.Fprintf(out, "\nRuns as you, outside Docker:\n  smoke %q with %q\n", recipe.Smoke.Spec, recipe.Smoke.Config)
	environment(recipe.Smoke.Environment)
	if len(recipe.Secrets) > 0 {
		fmt.Fprintln(out, "\nSecrets, read when it starts. Use synthetic values only:")
	}
	for _, secret := range recipe.Secrets {
		fmt.Fprintf(out, "  %s from %s for %s: %q\n", secret.Name, secret.Reference, strings.Join(secret.Consumers, ", "), secret.Purpose)
	}
	if len(inputs.Uncommitted) > 0 {
		fmt.Fprintln(out, "\nInputs that differ from the commit:")
	}
	for _, change := range inputs.Uncommitted {
		fmt.Fprintf(out, "  %s %q\n", change.Change, change.Path)
	}
	l := recipe.Limits
	fmt.Fprintf(out, "\nLimits: build %ds, start %ds, stop %ds, lifetime %ds. External traffic: none.\n", l.BuildSeconds, l.StartSeconds, l.StopSeconds, l.LifetimeSeconds)
	fmt.Fprintf(out, "\nReview the Dockerfiles and commands as code. To approve exactly these inputs:\n  9l env approve --recipe %q --inputs %s\n", inputs.Recipe.Path, review.Digest)
}

// envRecord prints a lifecycle record. Only the wanted state is a success.
func envRecord(out, errOut io.Writer, format string, environment appenv.Environment, err error, want appenv.State) int {
	if environment.ID != "" {
		if format == "json" {
			if code := envJSON(out, environment); code != 0 {
				return code
			}
		} else {
			writeEnvironment(out, environment)
		}
	}
	if err != nil {
		fmt.Fprintln(errOut, "9l:", err)
		if environment.ID == "" {
			return envLocalExit(err)
		}
	}
	switch {
	case err == nil && environment.State == want:
		return exitPassed
	case environment.State == appenv.StateStopped && environment.Reason != "":
		return exitFailed // it did not become ready, and nothing is left
	}
	return exitIncomplete
}

func writeEnvironment(out io.Writer, environment appenv.Environment) {
	fmt.Fprintf(out, "%s  %s  generation %d", environment.ID, environment.State, environment.Generation)
	if environment.Reason != "" {
		fmt.Fprintf(out, "  %s", environment.Reason)
	}
	fmt.Fprintln(out)
	if environment.State == appenv.StateReady {
		for _, endpoint := range environment.Endpoints {
			fmt.Fprintf(out, "  %s  %s\n", endpoint.Name, endpoint.Origin)
		}
		fmt.Fprintf(out, "  usable until %s; end it with: 9l env stop %s\n", environment.ExpiresAt.Format(time.RFC3339), environment.ID)
	}
	if len(environment.Resources) > 0 && environment.State == appenv.StateCleanupUnknown {
		fmt.Fprintf(out, "  %d resources may still exist\n", len(environment.Resources))
	}
}

func envStatus(ctx context.Context, engine *localenv.Engine, f envLocalFlags, out, errOut io.Writer) int {
	if f.set.NArg() == 1 {
		environment, usable, err := engine.Status(ctx, f.set.Arg(0))
		if err != nil {
			fmt.Fprintln(errOut, "9l:", err)
			return envLocalExit(err)
		}
		if f.format == "json" {
			if code := envJSON(out, environment); code != 0 {
				return code
			}
		} else {
			writeEnvironment(out, environment)
		}
		if usable != nil {
			fmt.Fprintln(errOut, "9l: not usable:", usable)
			return exitIncomplete
		}
		return 0
	}
	environments, err := engine.Environments()
	if err != nil {
		fmt.Fprintln(errOut, "9l:", err)
		return exitUsage
	}
	for _, environment := range environments {
		if f.format == "json" {
			if code := envJSON(out, environment); code != 0 {
				return code
			}
		} else {
			writeEnvironment(out, environment)
		}
	}
	if f.format == "json" {
		return 0
	}
	preparations, err := engine.Preparations()
	if err != nil {
		fmt.Fprintln(errOut, "9l:", err)
		return exitUsage
	}
	for _, preparation := range preparations {
		fmt.Fprintf(out, "%s  prepared %s\n", preparation.ID, preparation.PreparedAt.Format(time.RFC3339))
	}
	if len(environments)+len(preparations) == 0 {
		fmt.Fprintln(out, "No local environments or preparations.")
	}
	return 0
}

func envReconcile(ctx context.Context, engine *localenv.Engine, f envLocalFlags, out, errOut io.Writer) int {
	results, err := engine.Reconcile(ctx, f.set.Arg(0))
	code := 0
	if err != nil {
		fmt.Fprintln(errOut, "9l:", err)
		code = envLocalExit(err)
	}
	for _, result := range results {
		if result.Environment.ID != "" {
			if f.format == "json" {
				if code := envJSON(out, result.Environment); code != 0 {
					return code
				}
			} else {
				writeEnvironment(out, result.Environment)
			}
		}
		if result.Err != nil {
			fmt.Fprintf(errOut, "9l: %s: %v\n", result.ID, result.Err)
			code = max(code, envLocalExit(result.Err))
		} else if result.Preparation && f.format == "text" {
			fmt.Fprintf(out, "%s  removed an unfinished preparation\n", result.ID)
		}
	}
	return code
}

// envLocalExit separates a refusal from an operation without a result.
func envLocalExit(err error) int {
	var known *localenv.Error
	if errors.As(err, &known) {
		switch known.Code {
		case "build-failed", "undeclared-volume", "artifact-mismatch":
			return exitFailed
		case "build-stopped", "cleanup-unknown", "docker-unavailable", "image-unavailable", "in-progress":
			return exitIncomplete
		}
	}
	return exitUsage
}

func envJSON(out io.Writer, value any) int {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(value) != nil {
		return exitUsage
	}
	return 0
}
