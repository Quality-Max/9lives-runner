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
	"strings"
	"syscall"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/browsercheck"
	"github.com/Quality-Max/9lives-runner/internal/faults"
	"github.com/Quality-Max/9lives-runner/internal/report/junit"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
	"github.com/Quality-Max/9lives-runner/internal/repro"
)

// faultsCommand injects the faults of a scenario file into an application and
// checks the behavior the file declares. The network consent is a flag: a
// scenario file can never grant it.
func faultsCommand(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("faults", flag.ContinueOnError)
	fs.SetOutput(errOut)
	scenarios := fs.String("scenarios", "", "JSON file that declares the faults, steps and expectations")
	format := fs.String("format", "markdown", "markdown or json")
	outPath := fs.String("out", "", "write the report to this file instead of stdout")
	junitPath := fs.String("junit", "", "also write a JUnit XML report to this file")
	reproPath := fs.String("repro", "", "when a scenario fails, write a Playwright spec that reproduces it to this new file in the working directory")
	allowPrivate := fs.Bool("allow-private-network", false, "permit a loopback target such as a locally started app")
	viewport := fs.String("viewport", "", "browser viewport as WIDTHxHEIGHT, such as 390x844 (default 1366x900)")
	timeout := fs.Duration("timeout", nativeRunTimeout(), "maximum time for all scenarios together")
	refuse := func(reason any) int {
		fmt.Fprintln(errOut, "9l:", reason)
		return exitUsage
	}
	if fs.Parse(flagsFirst(args, map[string]bool{"--scenarios": true, "--format": true, "--out": true, "--junit": true, "--repro": true, "--viewport": true, "--timeout": true})) != nil {
		return exitUsage
	}
	if fs.NArg() != 1 || *scenarios == "" || *timeout <= 0 {
		return refuse("faults takes one application origin, --scenarios FILE and a positive --timeout")
	}
	origin, err := faults.HTTPOrigin(fs.Arg(0))
	if err != nil {
		return refuse("faults takes the application's origin, such as http://localhost:3000; the page belongs in the scenario")
	}
	if *format != "markdown" && *format != "json" {
		return refuse("--format must be markdown or json")
	}
	pageArgs, err := pageFlags{allowPrivate: allowPrivate, acknowledge: new(bool), storageState: new(string), viewport: viewport}.arguments(origin)
	if err == nil {
		_, err = pageArgs.helperArgs("")
	}
	if err != nil {
		return refuse(err)
	}
	size := scanresult.Viewport{Width: defaultViewportWidth, Height: defaultViewportHeight}
	if pageArgs.Viewport != nil {
		size = scanresult.Viewport(*pageArgs.Viewport)
	}
	file, err := readScenarios(*scenarios)
	if err != nil {
		return refuse(err)
	}

	// An explicitly empty path, such as an unset CI variable, is a mistake.
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	var reports []reportFile
	paths := []struct{ option, path string }{{"--scenarios", *scenarios}}
	for _, each := range []struct{ name, noun, path string }{{"out", "report", *outPath}, {"junit", "XML file", *junitPath}} {
		if !set[each.name] {
			continue
		}
		report, err := newReportFile("--"+each.name, each.noun, ".faults-*", 0o600, each.path)
		if err != nil {
			return refuse(err)
		}
		reports = append(reports, report)
		paths = append(paths, struct{ option, path string }{report.option, report.path})
	}
	root, err := workingRoot()
	if err != nil {
		return refuse("faults cannot resolve its working directory")
	}
	if set["repro"] {
		if err := repro.CheckSpec(root, *reproPath); err != nil {
			return refuse(fmt.Sprint("--repro: ", err))
		}
		if !strings.HasSuffix(*reproPath, "ts") {
			return refuse("--repro: the spec is TypeScript, so the path must end in .ts, .mts or .cts")
		}
		paths = append(paths, struct{ option, path string }{"--repro", *reproPath})
	}
	for index, each := range paths {
		for _, earlier := range paths[:index] {
			if samePath(each.path, earlier.path) {
				return refuse(earlier.option + " and " + each.option + " name the same file")
			}
		}
	}
	for _, report := range reports {
		if err := report.prepare(); err != nil {
			return refuse(err)
		}
	}

	sweepOnStart()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	results := runScenarios(ctx, file, root, origin, size, *allowPrivate, *timeout, errOut)
	document := faults.NewDocument(scanresult.Tool{Name: "9l", Version: version, BrowserCheckProtocol: browsercheck.ProtocolVersion}, origin, size, results)

	code := map[scanresult.Verdict]int{scanresult.Pass: exitPassed, scanresult.Fail: exitFailed}
	exit, decided := code[document.Verdict]
	if !decided {
		exit = exitIncomplete
	}
	if set["repro"] && document.Verdict == scanresult.Fail {
		var failed []faults.Scenario
		for index, result := range results {
			if result.Verdict == scanresult.Fail {
				failed = append(failed, file.Scenarios[index])
			}
		}
		if document.Repro, err = repro.WriteSpec(root, *reproPath, faults.Repro(origin, size, failed)); err != nil {
			fmt.Fprintln(errOut, "9l: --repro: the reproduction was not written:", err)
		}
	}

	text := []byte(document.Markdown())
	if *format == "json" {
		raw, err := json.Marshal(document)
		if err == nil {
			text, err = indentedJSON(raw)
		}
		if err != nil {
			fmt.Fprintln(errOut, "9l: the result could not be encoded")
			return exitIncomplete
		}
	}
	for _, report := range reports {
		content := text
		var err error
		if report.option == "--junit" {
			content, err = junit.RenderFaults(document)
		}
		if err == nil {
			err = report.replace(content)
		}
		exit = report.finished(err, exit, errOut)
	}
	if !set["out"] {
		if _, err := out.Write(text); err != nil && exit == exitPassed {
			exit = exitIncomplete
		}
	}
	if document.Verdict != scanresult.Pass || set["out"] {
		fmt.Fprintf(errOut, "9l: faults %s: %s\n", document.Verdict, document.Headline())
	}
	return exit
}

func readScenarios(path string) (faults.File, error) {
	file, err := os.Open(path)
	if err != nil {
		return faults.File{}, errors.New("--scenarios must name a readable file")
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return faults.File{}, errors.New("--scenarios must name a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(file, faults.MaxFileBytes+1))
	if err != nil {
		return faults.File{}, errors.New("--scenarios must name a readable file")
	}
	return faults.Parse(data)
}

// runScenarios runs one browser per scenario, so nothing carries over and a
// scenario that is stopped does not discard the ones before it. They share one
// time limit; those it leaves no time for are INCOMPLETE.
func runScenarios(parent context.Context, file faults.File, root, origin string, viewport scanresult.Viewport, allowPrivate bool, timeout time.Duration, errOut io.Writer) []faults.Result {
	deadline := time.Now().Add(timeout)
	results := make([]faults.Result, 0, len(file.Scenarios))
	reported := map[string]bool{}
	for _, scenario := range file.Scenarios {
		remaining := time.Until(deadline)
		switch {
		case parent.Err() != nil:
			results = append(results, scenario.Incomplete("not run: the command was cancelled"))
			continue
		case remaining <= 0:
			results = append(results, scenario.Incomplete("not run: no time was left within --timeout"))
			continue
		}
		check := scenario.On(origin)
		request := browsercheck.Request{Tool: "fault_scenario", Args: check.Args(viewport, allowPrivate)}
		response, err := browsercheck.Run(parent, request, browsercheck.Options{Root: root, Timeout: remaining})
		if err != nil {
			reason := scanFailureReason(err)
			if errors.Is(err, context.Canceled) {
				reason = "the command was cancelled"
			}
			results = append(results, scenario.Incomplete(reason))
			if message := browserFailure(err); !reported[message] {
				reported[message] = true
				fmt.Fprintln(errOut, "9l:", message)
			}
			continue
		}
		results = append(results, check.Judge(response.Result))
	}
	return results
}
