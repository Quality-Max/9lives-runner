package runner

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type PlanOptions struct {
	// ChangedSince selects literal spec paths from Git in place of inputs.
	ChangedSince   string
	MaxJobs        int
	MaxParallel    int
	MaxAttempts    int
	MaxOutputBytes int
	Deadline       time.Duration
	Adapters       []Adapter
	// ExtraArgs are appended to every job's command, such as Playwright's
	// --grep filter, and so recorded in its receipt's evidence command.
	ExtraArgs []string
	// Selection describes ExtraArgs for the plan and diagnostics.
	Selection string
	// Reporters are added after the adapter's own reporter in its
	// --reporter= argument, such as Playwright's html reporter.
	Reporters []string
	// Config replaces the configuration file the adapter found, as an
	// absolute path; Projects narrows the run to these configured projects.
	Config      string
	Projects    []string
	Targets     []string
	DeviceReuse string
	// AllowEmpty, with ChangedSince, lets a selection of nothing end with the
	// empty outcome.
	AllowEmpty bool
	// Retries, when set, replaces the project's Playwright retries for every
	// job, so a caller can give Go the whole retry policy with 0.
	Retries *int
	// Group is GroupConfig to plan one job per configuration, or empty for
	// one job per spec. Timeout is the job timeout a grouped plan reports.
	Group   string
	Timeout time.Duration
}

// lineInput matches `<spec>:<line>`.
var lineInput = regexp.MustCompile(`^(.+):([1-9][0-9]{0,6})$`)

// BuildPlan resolves every candidate before execution and reserves the
// run-wide job budget up front.
func BuildPlan(inputs []string, opts PlanOptions) (Plan, error) {
	if len(opts.Targets) > 0 && len(opts.Projects) > 0 {
		return Plan{}, fmt.Errorf("explicit targets cannot be combined with projects")
	}
	if len(opts.Targets) > 0 && opts.Retries != nil {
		return Plan{}, fmt.Errorf("explicit targets run without retries and cannot be combined with --retries")
	}
	if opts.Retries != nil && (*opts.Retries < 0 || *opts.Retries > 10) {
		return Plan{}, fmt.Errorf("retries must be between 0 and 10")
	}
	if opts.DeviceReuse != "" && (len(opts.Targets) == 0 || (opts.DeviceReuse != "batch" && opts.DeviceReuse != "fresh")) {
		return Plan{}, fmt.Errorf("--device-reuse requires fresh or batch with an android: or ios: target")
	}
	if opts.Group != "" && opts.Group != GroupConfig {
		return Plan{}, fmt.Errorf("specs can be grouped only by config")
	}
	if opts.Group != "" && len(opts.Targets) > 0 {
		return Plan{}, fmt.Errorf("explicit targets run one job per spec and cannot be grouped by config")
	}
	targetSet := map[string]bool{}
	for _, target := range opts.Targets {
		if target == "" || targetSet[target] {
			return Plan{}, fmt.Errorf("targets must be nonempty and distinct")
		}
		if opts.DeviceReuse != "" && !strings.HasPrefix(target, "android:") && !strings.HasPrefix(target, "ios:") {
			return Plan{}, fmt.Errorf("--device-reuse requires native Android or iOS targets")
		}
		targetSet[target] = true
	}
	plan := Plan{
		Version: PlanVersion, RunID: newRunID(), CreatedAt: time.Now().UTC(), Jobs: []Job{}, Skipped: []Skipped{},
		Limits: Limits{MaxJobs: opts.MaxJobs, MaxParallel: opts.MaxParallel, MaxAttempts: opts.MaxAttempts, MaxOutputBytes: opts.MaxOutputBytes, DeadlineMS: opts.Deadline.Milliseconds()},
	}
	if opts.AllowEmpty && opts.ChangedSince == "" {
		return Plan{}, fmt.Errorf("--allow-empty applies only with --changed-since")
	}
	plan.AllowEmpty = opts.AllowEmpty
	if opts.ChangedSince != "" {
		if len(inputs) != 0 {
			return Plan{}, fmt.Errorf("--changed-since replaces explicit specs, globs and directories")
		}
		var err error
		inputs, err = changedSpecs(opts.ChangedSince, opts.Adapters)
		if err != nil {
			return Plan{}, err
		}
	}
	var lines []int // the requested line of each job
	seen := map[string]bool{}
	for _, input := range inputs {
		pattern, line := input, 0
		var matches []string
		if opts.ChangedSince != "" {
			info, err := os.Lstat(input)
			reason := ""
			switch {
			case os.IsNotExist(err):
				// A spec the branch deleted has no test left to run; listing it
				// keeps the deletion visible without making the run incomplete.
				plan.NotSelected = append(plan.NotSelected, Skipped{Input: input, Reason: "deleted: the changed spec is absent from the working tree"})
				continue
			case err != nil:
				reason = "changed spec could not be inspected"
			case !info.Mode().IsRegular():
				reason = "changed spec is not a regular file"
			default:
				resolved, err := filepath.EvalSymlinks(input)
				if err != nil || resolved != input {
					reason = "changed spec has a symlinked path"
				}
			}
			if reason != "" {
				plan.Skipped = append(plan.Skipped, Skipped{Input: input, Reason: reason})
				continue
			}
			matches = []string{input}
		} else {
			if m := lineInput.FindStringSubmatch(input); m != nil {
				if _, err := os.Stat(input); os.IsNotExist(err) {
					if info, err := os.Stat(m[1]); err == nil && info.Mode().IsRegular() {
						pattern, line = m[1], atoi(m[2])
					}
				}
			}
			var err error
			matches, err = expand(pattern, opts.Adapters)
			if err != nil {
				return Plan{}, fmt.Errorf("%q: %w", input, err)
			}
		}
		if len(matches) == 0 {
			plan.Skipped = append(plan.Skipped, Skipped{Input: input, Reason: "no matching files"})
			continue
		}
		for _, path := range matches {
			absolute, err := filepath.Abs(path)
			if err != nil {
				return Plan{}, err
			}
			key := absolute
			if line > 0 {
				key = fmt.Sprintf("%s:%d", absolute, line)
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			candidate := adapterFor(opts.Adapters, absolute)
			if candidate == nil {
				plan.Skipped = append(plan.Skipped, Skipped{Input: path, Reason: "unsupported spec; currently supported: Playwright .spec/.test JS, JSX, TS, and TSX files"})
				continue
			}
			targets := opts.Targets
			if len(targets) == 0 {
				targets = []string{""}
			}
			for _, target := range targets {
				// Name the omitted target; the input path alone is ambiguous.
				forTarget := ""
				if target != "" {
					forTarget = " for target " + target
				}
				if opts.Group == "" && opts.MaxJobs > 0 && len(plan.Jobs) >= opts.MaxJobs {
					plan.Skipped = append(plan.Skipped, Skipped{Input: path, Reason: "run-wide job budget exhausted" + forTarget})
					continue
				}
				var job Job
				var err error
				if target != "" {
					planner, ok := candidate.(TargetPlanner)
					if !ok {
						return Plan{}, fmt.Errorf("adapter does not support explicit targets")
					}
					job, err = planner.PlanTarget(absolute, input, len(plan.Jobs)+1, target)
				} else {
					job, err = candidate.Plan(absolute, input, len(plan.Jobs)+1)
				}
				if err != nil {
					plan.Skipped = append(plan.Skipped, Skipped{Input: path, Reason: err.Error() + forTarget})
					continue
				}
				var selections []string
				if line > 0 {
					selector, ok := candidate.(LineSelector)
					if !ok {
						plan.Skipped = append(plan.Skipped, Skipped{Input: input, Reason: "this adapter cannot select a test by line"})
						continue
					}
					if job, err = selector.SelectLine(job, line); err != nil {
						plan.Skipped = append(plan.Skipped, Skipped{Input: input, Reason: err.Error()})
						continue
					}
					if opts.Group == "" {
						selections = append(selections, fmt.Sprintf("line %d", line))
					}
				}
				if len(opts.Reporters) > 0 {
					added := false
					for i, argument := range job.Command {
						if strings.HasPrefix(argument, "--reporter=") {
							job.Command = append([]string{}, job.Command...)
							job.Command[i] = argument + "," + strings.Join(opts.Reporters, ",")
							added = true
							break
						}
					}
					if !added {
						plan.Skipped = append(plan.Skipped, Skipped{Input: input, Reason: "this adapter cannot add reporters"})
						continue
					}
				}
				if opts.Config != "" || len(opts.Projects) > 0 || opts.Retries != nil {
					var command []string
					for _, argument := range job.Command {
						if opts.Config == "" || !strings.HasPrefix(argument, "--config=") {
							command = append(command, argument)
						}
					}
					if opts.Retries != nil {
						command = append(command, fmt.Sprintf("--retries=%d", *opts.Retries))
					}
					if opts.Config != "" {
						command = append(command, "--config="+opts.Config)
						selections = append(selections, "config "+filepath.Base(opts.Config))
					}
					for _, project := range opts.Projects {
						command = append(command, "--project="+project)
					}
					if len(opts.Projects) > 0 {
						selections = append(selections, "project "+strings.Join(opts.Projects, ", "))
					}
					job.Command = command
				}
				if len(opts.ExtraArgs) > 0 {
					job.Command = append(job.Command, opts.ExtraArgs...)
					selections = append(selections, opts.Selection)
				}
				if opts.DeviceReuse != "" {
					job.Env = mergeMaps(job.Env, map[string]string{deviceReuseEnv: opts.DeviceReuse})
					job.Command = append(job.Command, "--workers=1", "--max-failures=0")
					selections = append(selections, "device reuse "+opts.DeviceReuse)
				}
				job.Selection = strings.Join(selections, ", ")
				job.TestFiltered = line > 0 || len(opts.ExtraArgs) > 0
				job.Changed = opts.ChangedSince != ""
				plan.Jobs = append(plan.Jobs, job)
				lines = append(lines, line)
			}
		}
	}
	if opts.Group == GroupConfig {
		if err := groupByConfig(&plan, lines, opts); err != nil {
			return Plan{}, err
		}
	}
	// One job keeps the project's own output directory. Several jobs would
	// share it, in parallel or one after another, and each would clear it.
	if len(plan.Jobs) > 1 {
		for index, job := range plan.Jobs {
			if isolator, ok := adapterNamed(opts.Adapters, job.Adapter).(OutputIsolator); ok {
				plan.Jobs[index] = isolator.IsolateOutput(job)
			}
		}
	}
	return plan, nil
}

func expand(input string, adapters []Adapter) ([]string, error) {
	if info, err := os.Stat(input); err == nil {
		if !info.IsDir() {
			return []string{input}, nil
		}
		found := []string{}
		err := filepath.WalkDir(input, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() && path != input && ignoredDirectory(entry.Name()) {
				return filepath.SkipDir
			}
			if !entry.IsDir() && adapterFor(adapters, path) != nil {
				found = append(found, path)
			}
			return nil
		})
		sort.Strings(found)
		return found, err
	} else if !os.IsNotExist(err) && !strings.ContainsAny(input, "*?[") {
		return nil, err
	}
	matches, err := filepath.Glob(input)
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	return matches, nil
}

func atoi(digits string) int {
	value := 0
	for _, digit := range digits {
		value = value*10 + int(digit-'0')
	}
	return value
}

func ignoredDirectory(name string) bool {
	return name == "node_modules" || name == ".git" || name == ".9lives" || strings.HasPrefix(name, ".")
}

func newRunID() string {
	random := make([]byte, 6)
	if _, err := rand.Read(random); err != nil {
		return fmt.Sprintf("run-%d", time.Now().UnixNano())
	}
	return "run-" + time.Now().UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(random)
}
