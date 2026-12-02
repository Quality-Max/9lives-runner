package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/Quality-Max/9lives-runner/internal/assessment"
)

type assessmentComparison struct {
	baseline *assessment.Baseline
	write    string
	since    string
	gate     bool
}

func loadAssessmentComparison(fs *flag.FlagSet, baseline, write, since string, gate bool, read func(string, int64) ([]byte, error)) (assessmentComparison, error) {
	result := assessmentComparison{write: write, since: since, gate: gate}
	var empty string
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "baseline", "write-baseline", "since":
			if f.Value.String() == "" {
				empty = f.Name
			}
		}
	})
	switch {
	case empty != "":
		return result, fmt.Errorf("--%s requires a value", empty)
	case gate && baseline == "":
		return result, errors.New("--fail-on-new requires --baseline")
	case write != "" && (baseline != "" || since != ""):
		return result, errors.New("--write-baseline requires an unfiltered assessment without --baseline or --since")
	case baseline == "":
		return result, nil
	}
	data, err := read(baseline, assessment.MaxBaselineBytes)
	if err != nil {
		return result, errors.New("assessment baseline unavailable or exceeds limit")
	}
	snapshot, err := assessment.LoadBaseline(data)
	result.baseline = &snapshot
	return result, err
}

func (c assessmentComparison) apply(ctx context.Context, inputs []string, report *assessment.Report, suite *assessment.SuiteReport) (int, error) {
	if c.baseline == nil && c.write == "" && c.since == "" {
		return 0, nil
	}
	findings, err := assessment.NewFindingSet(report, suite, inputs)
	if err != nil {
		return 2, err
	}
	if (c.baseline != nil || c.write != "") && !findings.Complete {
		return 2, errors.New("assessment finding inventory is incomplete; baseline comparison or writing requires a complete assessment")
	}
	if c.write != "" {
		if err := writeAssessmentBaseline(c.write, findings.Snapshot()); err != nil {
			return 2, err
		}
		return 0, nil
	}
	var changed func(assessment.FindingOrigin) bool
	if c.since != "" {
		changed, err = assessment.ChangedOrigins(ctx, c.since, findings.Origins())
		if err != nil {
			return 2, err
		}
	}
	fresh := 0
	if c.baseline != nil {
		fresh, err = findings.Compare(*c.baseline, changed)
		if err != nil {
			return 2, err
		}
	}
	if changed != nil {
		findings.Filter(changed)
	}
	if c.gate && fresh > 0 {
		return 1, nil
	}
	return 0, nil
}

func writeAssessmentBaseline(path string, snapshot assessment.Baseline) error {
	data, err := json.Marshal(snapshot)
	if err != nil || len(data)+1 > assessment.MaxBaselineBytes {
		return errors.New("assessment baseline exceeds size limit")
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".assessment-baseline-*")
	if err != nil {
		return errors.New("cannot create assessment baseline")
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(append(data, '\n'))
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil || os.Rename(file.Name(), path) != nil {
		return errors.New("cannot save assessment baseline")
	}
	return nil
}

func writeResolvedAssessmentFindings(out io.Writer, findings []assessment.BaselineFinding) {
	for _, finding := range findings {
		label := assessment.FindingRule(assessment.Finding{Rule: finding.Rule, Code: finding.Code})
		fmt.Fprintf(out, "resolved %s at %s:%d:%d\n", label,
			strconv.Quote(finding.Origin.Path), finding.Origin.Line, finding.Origin.Column)
	}
}
