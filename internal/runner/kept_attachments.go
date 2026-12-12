package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The name retainAttachments gives a kept copy: a sequence number and the
// original base name reduced to safe characters.
var keptAttachmentName = regexp.MustCompile(`^[0-9]{2,}-[A-Za-z0-9._-]{1,80}$`)

var errKeptAttachment = errors.New("not a kept attachment of this attempt")

// KeptAttachments lists an attempt's attachments in the order a run page
// shows them: failure by failure, each failure's attachments in order. The
// position in this list identifies an attachment of the attempt.
func KeptAttachments(receipt Receipt) []TestAttachment {
	var all []TestAttachment
	for _, failure := range receipt.Failures {
		all = append(all, failure.Attachments...)
	}
	return all
}

// keptAttachmentRelative is where retainAttachments put the attachment's
// copy, relative to the receipt directory, when the receipt says it was kept
// there. The receipt's own path names the copy; only its base name is used,
// and only when the path ends in this attempt's attachments directory.
func keptAttachmentRelative(receipt Receipt, attachment TestAttachment) (string, bool) {
	if !attachment.Retained || attachment.Bytes < 0 || len(attachment.SHA256) != sha256.Size*2 ||
		validateRunID(receipt.RunID) != nil {
		return "", false
	}
	if _, valid := savedAttemptNumber(receipt.JobID, receipt.AttemptID); !valid {
		return "", false
	}
	path := filepath.ToSlash(attachment.Path)
	base := path[strings.LastIndex(path, "/")+1:]
	if !keptAttachmentName.MatchString(base) {
		return "", false
	}
	suffix := strings.Join([]string{"", receipt.RunID, receipt.JobID, receipt.AttemptID, "attachments", base}, "/")
	if !strings.HasSuffix("/"+path, suffix) {
		return "", false
	}
	return filepath.Join(receipt.RunID, receipt.JobID, receipt.AttemptID, "attachments", base), true
}

// KeptAttachmentPath is the kept copy of an attachment below receiptDir, or
// false when the receipt does not say 9l kept it.
func KeptAttachmentPath(receiptDir string, receipt Receipt, attachment TestAttachment) (string, bool) {
	relative, ok := keptAttachmentRelative(receipt, attachment)
	if !ok {
		return "", false
	}
	return filepath.Join(receiptDir, relative), true
}

// OpenKeptAttachment opens the attachment at index (see KeptAttachments) of
// one attempt of a saved run, only when that attempt's receipt says 9l kept
// it, and only when the file below receiptDir is still the one the receipt
// recorded: a regular file of the recorded size and SHA-256. Nothing else
// under the receipt directory can be opened through it. The file is
// positioned at its start.
func OpenKeptAttachment(receiptDir, runID, attemptID string, index int) (*os.File, TestAttachment, error) {
	status, events, err := LoadDashboardRun(receiptDir, runID)
	if err != nil {
		return nil, TestAttachment{}, err
	}
	if status.Plan == nil {
		return nil, TestAttachment{}, ErrRunNotFound
	}
	summary := RunSummary{RunID: status.RunID, StartedAt: status.Plan.CreatedAt}
	if status.Result != nil {
		summary = *status.Result
	}
	attempts, _, err := LoadViewAttempts(receiptDir, summary, *status.Plan, events)
	if err != nil {
		return nil, TestAttachment{}, err
	}
	for _, receipt := range attempts {
		if receipt.AttemptID != attemptID || receipt.RunID != runID {
			continue
		}
		listed := KeptAttachments(receipt)
		if index < 0 || index >= len(listed) {
			return nil, TestAttachment{}, errKeptAttachment
		}
		attachment := listed[index]
		relative, ok := keptAttachmentRelative(receipt, attachment)
		if !ok {
			return nil, TestAttachment{}, errKeptAttachment
		}
		file, err := openRecordedFile(receiptDir, relative, attachment)
		return file, attachment, err
	}
	return nil, TestAttachment{}, errKeptAttachment
}

func openRecordedFile(receiptDir, relative string, attachment TestAttachment) (*os.File, error) {
	root, err := os.OpenRoot(receiptDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(relative)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != attachment.Bytes {
		return nil, errKeptAttachment
	}
	file, err := root.Open(relative)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) || opened.Size() != attachment.Bytes {
		file.Close()
		return nil, errKeptAttachment
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, io.LimitReader(file, attachment.Bytes+1)); err != nil {
		file.Close()
		return nil, err
	}
	if hex.EncodeToString(hash.Sum(nil)) != strings.ToLower(attachment.SHA256) {
		file.Close()
		return nil, errKeptAttachment
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}
