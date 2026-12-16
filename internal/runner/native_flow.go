package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const deviceReuseEnv = "NINELIVES_DEVICE_REUSE"

// NativeManifest reads only the complete identity-bound declaration. If a
// worker disappears, none of its partial results count as validated tests.
type NativeManifest interface {
	NativeTestIDs([]byte, AttemptIdentity) []string
}

func (id AttemptIdentity) FlowAttempt(testID string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{id.RunID, id.JobID, id.AttemptID, id.Target, testID}, "\x00")))
	return hex.EncodeToString(sum[:])
}

func (r Receipt) FlowAttempt(testID string) string {
	return (AttemptIdentity{RunID: r.RunID, JobID: r.JobID, AttemptID: r.AttemptID, Target: r.Target}).FlowAttempt(testID)
}

// ValidIncompleteFlows accepts only an entire interrupted native manifest.
// Never expose individual entries from a malformed persisted list.
func (r Receipt) ValidIncompleteFlows() bool {
	if r.Validated || len(r.Tests) != 0 || len(r.IncompleteFlows) == 0 || len(r.IncompleteFlows) > MaxReportedTests ||
		(!strings.HasPrefix(r.Target, "android:") && !strings.HasPrefix(r.Target, "ios:")) {
		return false
	}
	seen := make(map[string]bool, len(r.IncompleteFlows))
	for _, id := range r.IncompleteFlows {
		if !failureTestID.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// The job receipt is the commit point. These projections are meaningful
// only beside that receipt and its evidence. Never copy titles or messages.
func writeFlows(directory string, r Receipt) error {
	type flow struct {
		Version   string `json:"version"`
		RunID     string `json:"runId"`
		JobID     string `json:"jobId"`
		Parent    string `json:"parentAttemptId"`
		Target    string `json:"target"`
		Validated bool   `json:"validated"`
		Evidence  string `json:"evidenceSha256,omitempty"`
		TestOutcome
	}
	write := func(test TestOutcome) error {
		if !failureTestID.MatchString(test.TestID) || test.AttemptID != r.FlowAttempt(test.TestID) {
			return os.ErrInvalid
		}
		test.Title = ""
		dir := filepath.Join(directory, "flows")
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		return writeJSONAtomic(dir, test.AttemptID+".json", flow{"9l.native-flow/1", r.RunID, r.JobID, r.AttemptID, r.Target, r.Validated, r.Evidence.StdoutSHA256, test})
	}
	if len(r.IncompleteFlows) != 0 && !r.ValidIncompleteFlows() {
		return os.ErrInvalid
	}
	if !r.Validated {
		for _, id := range r.IncompleteFlows {
			if err := write(TestOutcome{TestID: id, AttemptID: r.FlowAttempt(id), Status: "incomplete"}); err != nil {
				return err
			}
		}
		return nil
	}
	for _, test := range r.Tests {
		if test.AttemptID != "" {
			if err := write(test); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateDeviceMode(mode string, v Validation) error {
	if mode == "" {
		return nil
	}
	if len(v.Tests) != v.ExecutedTests+v.SkippedTests || len(v.Tests) > MaxReportedTests {
		return os.ErrInvalid
	}
	for _, test := range v.Tests {
		if test.Status == TestPassed && (test.AttemptID == "" || test.TargetAssertions == 0 || !ValidDeviceReuse(test.DeviceReuse) || (mode == "fresh") != (test.DeviceReuse == "fresh")) {
			return errors.New("missing or inconsistent native device evidence; update the CLI and SDK together")
		}
	}
	return nil
}
