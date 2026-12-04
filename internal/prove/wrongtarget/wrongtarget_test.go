package wrongtarget

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/prove"
)

func TestBrowserWrongTarget(t *testing.T) {
	if os.Getenv("NINELIVES_WRONG_TARGET_SMOKE") != "1" {
		t.Skip("set NINELIVES_WRONG_TARGET_SMOKE=1 with Playwright and Chromium installed")
	}
	for _, tc := range []struct {
		name, profile, alternative, control, result, reason string
		injected, assertion                                 bool
	}{
		{name: "weak", profile: "weak", alternative: "record-b", result: prove.Survived, injected: true},
		{name: "strong", profile: "strong", alternative: "record-b", result: prove.Caught, injected: true, assertion: true},
		{name: "missing", profile: "strong", alternative: "record-missing", result: prove.NotExercised, reason: "missing-target"},
		{name: "action timeout", profile: "strong", alternative: "record-b", control: "action-timeout", result: prove.Incomplete, reason: "action-timeout"},
		{name: "setup failure", profile: "strong", alternative: "record-b", control: "setup-failure", result: prove.Incomplete, reason: "setup-failure"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report, err := run(t.Context(), Selection{tc.profile, "open-editor", tc.alternative}, t.TempDir(), DefaultTimeout, tc.control)
			if err != nil {
				t.Fatal(err)
			}
			if report.Result != tc.result || report.Injected != tc.injected || report.Mutant == nil ||
				report.Mutant.AssertionFailed != tc.assertion || report.Mutant.Reason != tc.reason {
				raw, _ := json.Marshal(report)
				t.Fatalf("unexpected experiment result: %s", raw)
			}
			if report.Baseline.ObservedRecord != "record-a" || report.Baseline.RunID == report.Mutant.RunID ||
				report.Baseline.TestID == "" || report.Baseline.TestID != report.Mutant.TestID ||
				report.Baseline.ReceiptPath == "" || report.Mutant.ReceiptPath == "" {
				t.Fatal("baseline and mutant must have distinct receipts for the same test")
			}
			if tc.injected && report.Mutant.ObservedRecord != tc.alternative {
				t.Fatal("injected action did not open the selected record")
			}
		})
	}
	t.Run("run timeout", func(t *testing.T) {
		report, err := Run(t.Context(), Selection{"strong", "open-editor", "record-b"}, t.TempDir(), time.Nanosecond)
		if err != nil || report.Baseline.Reason != "run-timeout" || report.Mutant != nil || report.Complete() {
			t.Fatalf("timeout result=%+v err=%v", report, err)
		}
	})
	t.Run("cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		report, err := Run(ctx, Selection{"strong", "open-editor", "record-b"}, t.TempDir(), DefaultTimeout)
		if err != nil || report.Baseline.Reason != "canceled" || report.Mutant != nil || report.Complete() {
			t.Fatalf("cancellation result=%+v err=%v", report, err)
		}
	})
}

func TestObservationRequiresOneAuditedActionInResetState(t *testing.T) {
	const correct = `{"initialRecordIds":["record-a","record-b"],"events":[{"action":"editor-opened","recordId":"record-b"}]}`
	for _, tc := range []struct {
		name   string
		bodies []string
		valid  bool
		record string
	}{
		{name: "observed", bodies: []string{correct}, valid: true, record: "record-b"},
		{name: "absent", valid: true},
		{name: "duplicate", bodies: []string{correct, correct}},
		{name: "changed baseline state", bodies: []string{`{"initialRecordIds":["record-b","record-a"],"events":[{"action":"editor-opened","recordId":"record-b"}]}`}},
		{name: "unknown record", bodies: []string{`{"initialRecordIds":["record-a","record-b"],"events":[{"action":"editor-opened","recordId":"record-c"}]}`}},
		{name: "two actions", bodies: []string{`{"initialRecordIds":["record-a","record-b"],"events":[{"action":"editor-opened","recordId":"record-a"},{"action":"editor-opened","recordId":"record-b"}]}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attachments := []map[string]any{}
			for _, body := range tc.bodies {
				attachments = append(attachments, map[string]any{
					"name": "target-observation", "contentType": "application/json", "body": []byte(body),
				})
			}
			raw, err := json.Marshal(map[string]any{"attachments": attachments})
			if err != nil {
				t.Fatal(err)
			}
			var result browserResult
			if err := json.Unmarshal(raw, &result); err != nil {
				t.Fatal(err)
			}
			if record, valid := result.observedRecord(); record != tc.record || valid != tc.valid {
				t.Fatalf("record=%q valid=%t", record, valid)
			}
		})
	}
}
