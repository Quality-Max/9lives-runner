package runner

import (
	"path/filepath"
	"strings"
	"testing"
)

// Only a copy the receipt says 9l kept, named as retainAttachments names it
// and inside this attempt's attachments directory, resolves to a path below
// the receipt directory (#387).
func TestKeptAttachmentPathTrustsOnlyThisAttemptsCopies(t *testing.T) {
	receipt := Receipt{RunID: "run-20261211T120000Z-0123456789ab", JobID: "job-001", AttemptID: "job-001-attempt-001"}
	sum := strings.Repeat("ab", 32)
	own := ".9lives/receipts/" + receipt.RunID + "/job-001/job-001-attempt-001/attachments/01-trace.zip"
	if path, ok := KeptAttachmentPath("/r", receipt, TestAttachment{Path: own, Retained: true, SHA256: sum, Bytes: 4}); !ok ||
		path != filepath.Join("/r", receipt.RunID, "job-001", "job-001-attempt-001", "attachments", "01-trace.zip") {
		t.Fatalf("own copy: %q %v", path, ok)
	}
	for name, attachment := range map[string]TestAttachment{
		"not kept":            {Path: own, SHA256: sum},
		"no digest":           {Path: own, Retained: true},
		"other attempt":       {Path: ".9lives/receipts/" + receipt.RunID + "/job-001/job-001-attempt-002/attachments/01-trace.zip", Retained: true, SHA256: sum},
		"other run":           {Path: ".9lives/receipts/run-other/job-001/job-001-attempt-001/attachments/01-trace.zip", Retained: true, SHA256: sum},
		"outside attachments": {Path: ".9lives/receipts/" + receipt.RunID + "/job-001/job-001-attempt-001/01-trace.zip", Retained: true, SHA256: sum},
		"unsafe name":         {Path: ".9lives/receipts/" + receipt.RunID + "/job-001/job-001-attempt-001/attachments/receipt.json", Retained: true, SHA256: sum},
		"traversal":           {Path: ".9lives/receipts/" + receipt.RunID + "/job-001/job-001-attempt-001/attachments/..", Retained: true, SHA256: sum},
	} {
		if path, ok := KeptAttachmentPath("/r", receipt, attachment); ok {
			t.Errorf("%s resolved to %q", name, path)
		}
	}
	if _, ok := KeptAttachmentPath("/r", Receipt{RunID: "../x", JobID: "job-001", AttemptID: "job-001-attempt-001"}, TestAttachment{Path: own, Retained: true, SHA256: sum}); ok {
		t.Error("an invalid run ID resolved")
	}
}
