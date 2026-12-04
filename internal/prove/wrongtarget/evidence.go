package wrongtarget

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

type observation struct {
	InitialRecordIDs []string `json:"initialRecordIds"`
	Events           []struct {
		Action   string `json:"action"`
		RecordID string `json:"recordId"`
	} `json:"events"`
}

type browserResult struct {
	Status string `json:"status"`
	Retry  int    `json:"retry"`
	Errors []struct {
		Message  string `json:"message"`
		Location struct {
			File string `json:"file"`
			Line int    `json:"line"`
		} `json:"location"`
	} `json:"errors"`
	Attachments []struct {
		Name        string `json:"name"`
		ContentType string `json:"contentType"`
		Body        []byte `json:"body"`
	} `json:"attachments"`
}

func (attempt *Attempt) readEvidence(receipt runner.Receipt) {
	attempt.Reason = "invalid-evidence"
	if receipt.Evidence.StdoutTruncated {
		return
	}
	file, err := os.Open(receipt.Evidence.StdoutPath)
	if err != nil {
		return
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxOutput+1))
	hash := sha256.Sum256(raw)
	if err != nil || len(raw) > maxOutput || hex.EncodeToString(hash[:]) != receipt.Evidence.StdoutSHA256 {
		return
	}

	var report struct {
		Errors []json.RawMessage `json:"errors"`
		Suites []struct {
			File   string            `json:"file"`
			Suites []json.RawMessage `json:"suites"`
			Specs  []struct {
				ID    string `json:"id"`
				Title string `json:"title"`
				Tests []struct {
					ExpectedStatus string          `json:"expectedStatus"`
					Results        []browserResult `json:"results"`
				} `json:"tests"`
			} `json:"specs"`
		} `json:"suites"`
	}
	if json.Unmarshal(raw, &report) != nil || len(report.Errors) != 0 || len(report.Suites) != 1 {
		return
	}
	suite := report.Suites[0]
	if suite.File != filepath.Base(receipt.Spec) || len(suite.Suites) != 0 || len(suite.Specs) != 1 {
		return
	}
	spec := suite.Specs[0]
	if spec.ID == "" || spec.Title != title || len(spec.Tests) != 1 || spec.Tests[0].ExpectedStatus != "passed" ||
		len(spec.Tests[0].Results) != 1 || spec.Tests[0].Results[0].Retry != 0 {
		return
	}
	result := spec.Tests[0].Results[0]
	if (receipt.Status == runner.StatusPassed && (result.Status != "passed" || len(result.Errors) != 0)) ||
		(receipt.Status == runner.StatusFailed && result.Status != "failed" && result.Status != "timedOut") {
		return
	}
	observed, valid := result.observedRecord()
	if !valid {
		return
	}
	attempt.Validated, attempt.TestID, attempt.ObservedRecord, attempt.Reason = true, spec.ID, observed, ""
	switch {
	case result.Status == "timedOut":
		attempt.Reason = "test-timeout"
	case len(result.Errors) == 1:
		failure := result.Errors[0]
		message := runner.StripTerminalEscapes(failure.Message)
		switch {
		case strings.HasPrefix(message, "Error: proof: missing edit target") && observed == "":
			attempt.Reason = "missing-target"
		case strings.HasPrefix(message, "TimeoutError: locator.click:") && observed == "":
			attempt.Reason = "action-timeout"
		case strings.HasPrefix(message, "Error: proof: fixture setup failed") && observed == "":
			attempt.Reason = "setup-failure"
		case strings.HasPrefix(message, "Error: expect(") && strings.Contains(message, ".toHaveText(") &&
			filepath.Clean(failure.Location.File) == receipt.Spec && failure.Location.Line == assertionLine():
			attempt.AssertionFailed = true
		}
	}
}

func (result browserResult) observedRecord() (string, bool) {
	recordID := ""
	for _, attachment := range result.Attachments {
		if attachment.Name != "target-observation" {
			continue
		}
		var observed observation
		if recordID != "" || attachment.ContentType != "application/json" || len(attachment.Body) > 1024 ||
			json.Unmarshal(attachment.Body, &observed) != nil ||
			!slices.Equal(observed.InitialRecordIDs, []string{"record-a", "record-b"}) ||
			len(observed.Events) != 1 || observed.Events[0].Action != "editor-opened" ||
			!slices.Contains(observed.InitialRecordIDs, observed.Events[0].RecordID) {
			return "", false
		}
		recordID = observed.Events[0].RecordID
	}
	return recordID, true
}
