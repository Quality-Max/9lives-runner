package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/Quality-Max/9lives-runner/native"
)

const driverUsage = `Usage:
  9l driver install <android|ios|--all> [--paths] [--format text|json]
  9l driver list [android|ios] [--paths] [--format text|json]
  9l driver doctor [android|ios] [--paths] [--format text|json]

Build experimental native agents locally with the Android SDK and JDK 17+
or full Xcode on Apple silicon. List verifies the cache offline. Doctor
also checks local tools and emulator or Simulator availability. Use --paths
to show artifact locations. Set NINELIVES_DRIVER_DIR to override the cache.`

const driverReportVersion = 1

type driverReport struct {
	Version  int             `json:"version"`
	Command  string          `json:"command"`
	CLI      string          `json:"cliVersion"`
	Protocol string          `json:"deviceProtocol"`
	Drivers  []native.Result `json:"drivers"`
}

func driverCommand(args []string, out, errOut io.Writer) int {
	if len(args) > 0 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(out, driverUsage)
		return 0
	}
	if len(args) == 0 || (args[0] != "install" && args[0] != "list" && args[0] != "doctor") {
		fmt.Fprintln(errOut, driverUsage)
		return 2
	}
	action := args[0]
	flags := flag.NewFlagSet("driver "+action, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	format := flags.String("format", "text", "")
	paths := flags.Bool("paths", false, "")
	all := flags.Bool("all", false, "")
	err := flags.Parse(flagsFirst(args[1:], map[string]bool{"--format": true, "-format": true}))
	if err == flag.ErrHelp {
		fmt.Fprintln(out, driverUsage)
		return 0
	}
	if err != nil || (*format != "text" && *format != "json") || flags.NArg() > 1 ||
		(*all && flags.NArg() != 0) || (flags.NArg() == 0 && !*all && action == "install") ||
		(flags.NArg() == 1 && flags.Arg(0) != "android" && flags.Arg(0) != "ios") {
		fmt.Fprintln(errOut, driverUsage)
		return 2
	}
	platforms := flags.Args()
	if len(platforms) == 0 {
		platforms = []string{"android", "ios"}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	report := driverReport{Version: driverReportVersion, Command: action, CLI: version, Protocol: native.Protocol}
	code := 0
	for _, p := range platforms {
		result := native.Manage(ctx, action, p, version, *paths)
		report.Drivers = append(report.Drivers, result)
		if !result.OK() {
			code = 1
		}
	}
	if *format == "json" {
		if err := json.NewEncoder(out).Encode(report); err != nil {
			return 1
		}
		return code
	}
	fmt.Fprintf(out, "9l %s  %s  (experimental)\n", version, native.Protocol)
	for _, r := range report.Drivers {
		fmt.Fprintf(out, "%-8s %s\n", r.Platform, r.Status)
		if r.Path != "" {
			fmt.Fprintf(out, "  %s\n", r.Path)
		}
		for _, c := range r.Checks {
			if c.OK {
				fmt.Fprintf(out, "  ok    %s\n", c.Name)
			} else {
				fmt.Fprintf(out, "  fail  %s  %s\n", c.Name, c.Fix)
			}
		}
	}
	return code
}
