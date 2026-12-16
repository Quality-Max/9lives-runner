package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

// Evidence redaction is intentionally conservative and best-effort. The runner
// never claims arbitrary process output is safe to publish.
var commonSecret = regexp.MustCompile(`(?i)(["']?(?:api[_-]?key|access[_-]?token|auth[_-]?token|token|secret|password)["']?\s*[:=]\s*["']?)([^\s"',}]+)`)
var URLCredentials = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://[^\s/@:]*:)([^\s@/]+)(@)`)

// authorizationCredential matches an HTTP authorization value, such as
// `Authorization: Bearer <token>` or a bare `Bearer <token>` in an error
// message. Short words ("bearer token expired") are left alone.
var authorizationCredential = regexp.MustCompile(`(?i)(authorization\s*[:=]\s*["']?(?:bearer|basic|token)\s+|\bbearer\s+)([A-Za-z0-9._~+/=-]{8,})`)

func redact(raw []byte) []byte {
	redacted := authorizationCredential.ReplaceAll(raw, []byte("${1}[REDACTED]"))
	redacted = commonSecret.ReplaceAll(redacted, []byte("${1}[REDACTED]"))
	return URLCredentials.ReplaceAll(redacted, []byte("${1}[REDACTED]${3}"))
}

// RedactText applies evidence redaction to a diagnostic string that leaves the
// runner, such as a provider CLI's failure output.
func RedactText(text string) string { return string(redact([]byte(text))) }

// RedactTitle hides the password of a URL with user information in a test
// title, and nothing else. A title is source text the spec's author chose and
// the name every report joins on, so the key-value and authorization patterns
// for process output would rename ordinary titles such as "no token: 401".
// A URL's password is the credential a parameterized title can interpolate.
func RedactTitle(title string) string {
	return URLCredentials.ReplaceAllString(title, "${1}[REDACTED]${3}")
}

// terminalEscapePattern matches ANSI escape sequences: CSI sequences such as
// colors and cursor movement, and OSC sequences such as window titles and
// hyperlinks, which a CSI-only pattern leaves behind. An unterminated OSC
// runs to the end of the text.
var terminalEscapePattern = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\|\z)`)

// StripTerminalEscapes removes ANSI terminal escape sequences from text that
// will be persisted as evidence or returned to a caller.
func StripTerminalEscapes(text string) string {
	return terminalEscapePattern.ReplaceAllString(text, "")
}

func redactArguments(arguments []string) []string {
	redacted := make([]string, len(arguments))
	for index, argument := range arguments {
		redacted[index] = string(redact([]byte(argument)))
	}
	return redacted
}

func writeEvidence(root string, receipt Receipt, stdout, stderr []byte) (Evidence, error) {
	directory := filepath.Join(root, receipt.RunID, receipt.JobID, receipt.AttemptID)
	evidence := receipt.Evidence
	// Bytes, SHA256 and the file all describe the persisted, redacted output.
	stdout, stderr = redact(stdout), redact(stderr)
	evidence.Artifacts = []ArtifactReference{{Kind: "structured-output", Required: true, Present: len(stdout) > 0, Bytes: int64(len(stdout))}}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return evidence, err
	}
	if len(stdout) > 0 {
		path, sum, err := writeAtomic(directory, "stdout.log", stdout)
		if err != nil {
			return evidence, err
		}
		evidence.StdoutPath, evidence.StdoutSHA256 = path, sum
		evidence.Artifacts[0].Path, evidence.Artifacts[0].SHA256 = path, sum
	}
	if len(stderr) > 0 {
		path, sum, err := writeAtomic(directory, "stderr.log", stderr)
		if err != nil {
			return evidence, err
		}
		evidence.StderrPath, evidence.StderrSHA256 = path, sum
		evidence.Artifacts = append(evidence.Artifacts, ArtifactReference{Kind: "terminal-stderr", Path: path, SHA256: sum, Bytes: int64(len(stderr)), Present: true})
	}
	return evidence, nil
}

func writeReceipt(root string, receipt Receipt) (string, error) {
	directory := filepath.Join(root, receipt.RunID, receipt.JobID, receipt.AttemptID)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return "", err
	}
	if err := writeFlows(directory, receipt); err != nil {
		return "", err
	}
	// Keep the on-disk receipt location-independent so it remains portable.
	receipt.ReceiptPath = ""
	raw, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		return "", err
	}
	path, _, err := writeAtomic(directory, "receipt.json", append(raw, '\n'))
	return path, err
}

func writeAtomic(directory, name string, content []byte) (string, string, error) {
	path := filepath.Join(directory, name)
	temporary, err := os.CreateTemp(directory, "."+name+"-*")
	if err != nil {
		return "", "", err
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if _, err = temporary.Write(content); err == nil {
		err = temporary.Chmod(0o600)
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temporaryName, path)
	}
	if err != nil {
		return "", "", fmt.Errorf("write %s: %w", name, err)
	}
	sum := sha256.Sum256(content)
	return path, hex.EncodeToString(sum[:]), nil
}
