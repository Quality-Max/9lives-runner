package tier2

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Quality-Max/9lives-runner/internal/healing"
	"github.com/Quality-Max/9lives-runner/internal/jevcost"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// RunFunc executes exactly the supplied physical spec and returns a verified
// result. The caller supplies runner-backed execution so Tier 2 cannot invent
// receipts or accidentally reuse an earlier run's artifacts.
type RunFunc func(context.Context, string, string) RunResult
type RunResult struct {
	Review        *healing.TargetReview `json:"targetReview,omitempty"`
	Passed        bool                  `json:"passed"`
	ExecutedTests int                   `json:"executedTests"`
	Failure       string                `json:"failure,omitempty"`
	Receipt       string                `json:"receipt,omitempty"`
	// Snapshot is the page's ARIA snapshot at failure, when the run captured
	// one. It is page content: it feeds Tier 1 and the provider prompt and is
	// never part of the session result.
	Snapshot string `json:"-"`
	// Attempt is the run's receipt, for proposers that need its attempt-bound
	// evidence. It is never part of the session result.
	Attempt *runner.Receipt `json:"-"`
	// Captured is the first failed test's attachment contents, read as soon
	// as the run ended: the next run in the same project clears Playwright's
	// output directory and the attachment files with it. Page content, never
	// part of the session result.
	Captured *CapturedFailure `json:"-"`
}

// CapturedFailure is a failed test's accessible snapshot and failure
// screenshot, read from its attachments while they still exist.
type CapturedFailure struct {
	Snapshot   string
	Screenshot []byte
}

// GroundedProposer proposes a new literal for the failed locator from the
// original run's attempt-bound evidence, or abstains with "". Its candidate
// passes the same exact-literal boundary and isolated verification as every
// other proposal; the decision is recorded, never trusted.
type GroundedProposer interface {
	Name() string
	Propose(ctx context.Context, source, failure string, original RunResult) (candidate string, decision any, err error)
}

// MaxSourceBytes is the largest spec native healing reads.
const MaxSourceBytes = 1 << 20

type SessionOptions struct {
	Spec, Framework, Model string
	MaxProposals           int
	CheckCompetition       bool // caller attests to the reset and target identity fixture contract
	Apply                  bool
	Interactive            func(context.Context) bool
	Preview                func(original, candidate string)
	PreviewTarget          func(*healing.TargetReview)
	// RunBound receives the hash of the source the healing session intends to verify.
	RunBound     func(context.Context, string, string, healing.ActionLocation, string) RunResult
	RunCandidate func(context.Context, string, string, healing.ActionLocation) RunResult
	Provider     Provider
	Run          RunFunc
	// Grounded is optional and runs after Tier 1, before any Tier 2 provider.
	Grounded GroundedProposer
}

const (
	// Original and Tier 1 retain the broad local-file limit. Tier 2 additionally
	// limits provider admission so an argv/API prompt is predictably bounded.
	maxPromptSourceBytes = MaxSourceBytes
	maxTier2SourceBytes  = 8 << 10
	maxTier2PromptBytes  = 32 << 10
	maxFailureBytes      = 4 << 10
	maxPageHTMLBytes     = 3000
	maxConsoleEntries    = 10
	maxConsoleEntryBytes = 1 << 10
	maxConsoleBytes      = 4 << 10
)

type Session struct {
	Competition             *Competition     `json:"competition,omitempty"`
	AttemptHistory          []HealingAttempt `json:"attemptHistory"`
	AttemptHistoryTruncated int              `json:"attemptHistoryTruncated"`
	AcceptedAttempt         string           `json:"acceptedAttempt,omitempty"`

	OriginalHash  string    `json:"originalHash"`
	CandidateHash string    `json:"candidateHash,omitempty"`
	Original      RunResult `json:"original"`
	// Tier1 is the Tier 1 candidate's verification run and Verified the last
	// Tier 2 candidate's, or the run that verified the candidate. Each is
	// null when the session ended before that stage ran, so a session that
	// stopped at the original run (it passed, ran zero tests or failed an
	// assertion) does not read as a failed verification.
	Tier1    *RunResult `json:"tier1"`
	Verified *RunResult `json:"verified"`
	// Grounded is the grounded candidate's verification run, GroundedBy the
	// proposer and GroundedDecision its recorded, unverified decision.
	Grounded         *RunResult       `json:"grounded,omitempty"`
	GroundedBy       string           `json:"groundedBy,omitempty"`
	GroundedDecision any              `json:"groundedDecision,omitempty"`
	JevUsage         *jevcost.Summary `json:"jevUsage,omitempty"`
	State            string           `json:"state"`
	Applied          bool             `json:"applied"`
	SavedPath        string           `json:"savedPath,omitempty"`
	Reason           string           `json:"reason,omitempty"`
	// Provider is the Tier 2 provider's name ("" when healing was offline) and
	// ProviderCalls how many proposals it was asked for.
	Provider      string `json:"provider,omitempty"`
	ProviderCalls int    `json:"providerCalls"`
	// ProviderDiagnostic is a bounded, redacted account of a failed provider
	// call, such as the CLI's exit code and its last output lines.
	ProviderDiagnostic string `json:"providerDiagnostic,omitempty"`
}

// Heal runs original, then at most one caller-provided Tier 1 verification,
// then, when a provider is given, each Tier 2 candidate in a fresh owned copy. A candidate is verified
// only when a non-zero test count passed in its own run.
func Heal(ctx context.Context, opts SessionOptions, tier1 func(source, failure, snapshot string) (string, bool)) (result Session, err error) {
	result.AttemptHistory = []HealingAttempt{}
	if (opts.Run == nil && opts.RunBound == nil) || opts.Spec == "" {
		return result, errors.New("native healing requires spec and runner")
	}
	if opts.MaxProposals <= 0 {
		opts.MaxProposals = 1
	}
	original, err := os.ReadFile(opts.Spec)
	if err != nil {
		return result, err
	}
	if len(original) > maxPromptSourceBytes {
		return result, errors.New("source file exceeds native healing input limit")
	}
	cleanupStaleOwnedCopies(opts.Spec)
	if opts.Provider != nil {
		result.Provider = opts.Provider.Name()
	}
	result.OriginalHash = hash(original)
	if opts.RunBound != nil {
		result.Original = opts.RunBound(ctx, opts.Spec, "original", healing.ActionLocation{}, result.OriginalHash)
	} else {
		result.Original = opts.Run(ctx, opts.Spec, "original")
	}
	if err := ctx.Err(); err != nil {
		result.State = "canceled"
		return result, err
	}
	if result.Original.Passed && result.Original.ExecutedTests > 0 {
		result.State = "passed"
		return result, nil
	}
	if result.Original.ExecutedTests == 0 {
		result.State = "unverified"
		result.Reason = "original run completed zero tests"
		return result, nil
	}
	if healing.Classify(result.Original.Failure, "") == "assertion_failed" {
		result.State = "needs_human"
		result.Reason = "assertion failure is outside native healing"
		return result, nil
	}
	originalSelector, editable := editableFailure(result.Original.Failure)
	if !editable {
		result.State = "unverified"
		result.Reason = "original failure is not an editable locator action: " + notEditableReason(result.Original.Failure)
		return result, nil
	}
	// Every proposed edit passes the same byte-for-byte source boundary and
	// runs in isolation. Record only the outcome and allowlisted metadata.
	try := func(attempt HealingAttempt, source, candidate, selector string) *RunResult {
		method := healing.LocatorReplacementMethod(source, candidate, selector, opts.Framework)
		if method == "" {
			attempt.Disposition, attempt.Reason = "rejected", "outside_locator_literal"
			if ok, _ := healing.EditableLocatorAction(source, selector, opts.Framework); !ok {
				attempt.Reason = "unsupported_locator_action"
			}
			result.recordAttempt(attempt)
			return nil
		}
		attempt.Locator = &ProposedLocatorMetadata{Method: method, Redacted: true}
		if err := ctx.Err(); err != nil {
			attempt.interrupted(err, "before_verification")
			result.recordAttempt(attempt)
			return nil
		}
		var action healing.ActionLocation
		if opts.RunCandidate != nil || opts.RunBound != nil {
			action = healing.PlaywrightRepairAction(source, candidate, selector)
		}
		verified := verify(ctx, opts, candidate, attempt.ID, action)
		attempt.Target = verified.Review
		attempt.recordRun(verified, result.Original.ExecutedTests, ctx.Err())
		result.recordAttempt(attempt)
		if attempt.Disposition == "passed" {
			result.AcceptedAttempt = attempt.ID
		}
		return &verified
	}
	finishCandidate := func(candidate string, verified RunResult) (Session, error) {
		if opts.CheckCompetition {
			return checkCompetition(ctx, opts, string(original), originalSelector, candidate, verified, result)
		}
		return finish(ctx, opts, original, candidate, verified, result)
	}
	if proposal, ok := tier1(string(original), result.Original.Failure, result.Original.Snapshot); ok {
		proposal = preserveNewlines(string(original), proposal)
		result.Tier1 = try(HealingAttempt{ID: "tier1", Origin: "offline"}, string(original), proposal, originalSelector)
		if result.AcceptedAttempt != "" {
			return finishCandidate(proposal, *result.Tier1)
		}
		if ctx.Err() == nil && result.Tier1 != nil && result.stopAfterFailedVerification(*result.Tier1, result.Original.ExecutedTests) {
			return result, nil
		}
	}
	if ctx.Err() != nil {
		result.State = "canceled"
		return result, ctx.Err()
	}
	if opts.Grounded != nil {
		result.GroundedBy = opts.Grounded.Name()
		candidate, decision, groundErr := opts.Grounded.Propose(ctx, string(original), result.Original.Failure, result.Original)
		result.GroundedDecision = decision
		if groundErr == nil && candidate != "" {
			candidate = preserveNewlines(string(original), candidate)
			result.Grounded = try(HealingAttempt{ID: "grounded", Origin: "provider"}, string(original), candidate, originalSelector)
			if result.AcceptedAttempt != "" {
				return finishCandidate(candidate, *result.Grounded)
			}
			if ctx.Err() == nil && result.Grounded != nil && result.stopAfterFailedVerification(*result.Grounded, result.Original.ExecutedTests) {
				return result, nil
			}
		}
		if ctx.Err() != nil {
			result.State = "canceled"
			return result, ctx.Err()
		}
	}
	// Without a provider, healing is offline Tier 1 and grounded proposals only.
	if opts.Provider == nil {
		result.State = "unverified"
		result.Reason = "Tier 1 found no verified candidate and no Tier 2 provider is available"
		if opts.Grounded != nil {
			result.Reason = "Tier 1 and the grounded proposal found no verified candidate, and no Tier 2 provider is available"
		}
		return result, nil
	}
	latestSource, latestFailure, latestSnapshot := string(original), result.Original.Failure, result.Original.Snapshot
	for attempt := 0; attempt < opts.MaxProposals; attempt++ {
		if len(latestSource) > maxTier2SourceBytes {
			result.State = "unverified"
			result.Reason = "source file exceeds native Tier 2 provider limit"
			return result, nil
		}
		failedSelector, editable := editableFailure(latestFailure)
		if !editable {
			if healing.Classify(latestFailure, "") == "assertion_failed" {
				result.State = "needs_human"
				result.Reason = "candidate verification reached an assertion failure"
			} else {
				result.State = "unverified"
				result.Reason = "failed run is not an editable locator action: " + notEditableReason(latestFailure)
			}
			return result, nil
		}
		// Verification can only admit a selector change in a direct locator
		// action. Asking a provider for any other source shape spends a paid
		// call whose answer must be discarded.
		if ok, why := healing.EditableLocatorAction(latestSource, failedSelector, opts.Framework); !ok {
			result.State = "unverified"
			result.Reason = "Tier 2 was not asked: " + why
			return result, nil
		}
		prompt := PromptWithContext(opts.Framework, latestSource, latestFailure, latestSnapshot, nil)
		if len(prompt) > maxTier2PromptBytes {
			result.State = "unverified"
			result.Reason = "native Tier 2 prompt exceeds provider limit"
			return result, nil
		}
		if err := ctx.Err(); err != nil {
			result.State = "canceled"
			return result, err
		}
		entry := HealingAttempt{ID: fmt.Sprintf("tier2-%d", attempt+1), Origin: "provider"}
		result.ProviderCalls++
		response, callErr := opts.Provider.Complete(ctx, prompt, opts.Model)
		if callErr != nil {
			if ctx.Err() != nil || errors.Is(callErr, context.Canceled) || errors.Is(callErr, context.DeadlineExceeded) {
				interruption := callErr
				if ctx.Err() != nil {
					interruption = ctx.Err()
				}
				entry.interrupted(interruption, "provider")
				result.recordAttempt(entry)
				result.State = "canceled"
				return result, callErr
			}
			entry.Disposition, entry.Reason = "provider_error", "provider_call_failed"
			result.recordAttempt(entry)
			result.State = "provider_error"
			result.Reason = "provider call failed"
			result.ProviderDiagnostic = providerDiagnostic(callErr)
			if result.ProviderDiagnostic != "" {
				result.Reason += ": " + result.ProviderDiagnostic
			}
			return result, callErr
		}
		candidate, parseErr := ParseCandidate(response, latestSource)
		if parseErr != nil {
			entry.Disposition, entry.Reason = "rejected", "malformed_proposal"
			result.recordAttempt(entry)
			result.Reason = "provider candidate refused: " + parseErr.Error()
			continue
		}
		candidate = preserveNewlines(string(original), candidate)
		verified := try(entry, latestSource, candidate, failedSelector)
		if result.AcceptedAttempt != "" {
			return finishCandidate(candidate, *verified)
		}
		if ctx.Err() != nil {
			if verified != nil {
				result.Verified = verified
			}
			result.State = "canceled"
			return result, ctx.Err()
		}
		if verified == nil {
			result.Reason = "provider candidate changed more than the failed locator's literal (changed " + changedLines(latestSource, candidate) + ")"
			continue
		}
		result.Verified = verified
		if !opts.CheckCompetition {
			latestSource, latestFailure, latestSnapshot = candidate, verified.Failure, verified.Snapshot
		}
		if result.stopAfterFailedVerification(*verified, result.Original.ExecutedTests) {
			return result, nil
		}
	}
	if err := ctx.Err(); err != nil {
		result.State = "canceled"
		return result, err
	}
	result.State = "unverified"
	return result, nil
}

// changedLines names the first lines where candidate differs from source,
// such as "lines 2, 3", or "the line count" when lines were added or removed.
func changedLines(source, candidate string) string {
	a, b := strings.Split(source, "\n"), strings.Split(candidate, "\n")
	if len(a) != len(b) {
		return fmt.Sprintf("the line count from %d to %d", len(a), len(b))
	}
	var lines []string
	for i := range a {
		if a[i] != b[i] {
			if len(lines) == 5 {
				lines = append(lines, "…")
				break
			}
			lines = append(lines, fmt.Sprint(i+1))
		}
	}
	if len(lines) == 1 {
		return "line " + lines[0]
	}
	return "lines " + strings.Join(lines, ", ")
}

// providerDiagnostic describes a failed call without the prompt or local
// paths: CallError text is bounded and redacted, and HTTP transport errors
// are fixed strings such as "provider returned HTTP 401".
func providerDiagnostic(err error) string {
	return truncate(err.Error(), 1<<10)
}

// Every executed candidate must remain an editable locator failure before
// another proposal is attempted, including Tier 1 and the last Tier 2 attempt.
func (result *Session) stopAfterFailedVerification(verified RunResult, expectedTests int) bool {
	if healing.Classify(verified.Failure, "") == "assertion_failed" {
		result.State = "needs_human"
		result.Reason = "candidate verification reached an assertion failure"
		return true
	}
	if verified.ExecutedTests != expectedTests {
		result.State = "unverified"
		result.Reason = "candidate verification did not execute the original test count"
		return true
	}
	if _, editable := editableFailure(verified.Failure); !editable {
		result.State = "unverified"
		result.Reason = "candidate run is not an editable locator action: " + notEditableReason(verified.Failure)
		return true
	}
	return false
}

func verify(ctx context.Context, opts SessionOptions, candidate, label string, action healing.ActionLocation) RunResult {
	copyPath, err := ownedCopy(opts.Spec, []byte(candidate))
	if err != nil {
		unavailable := RunResult{Failure: "could not create isolated candidate"}
		if opts.RunCandidate != nil || opts.RunBound != nil {
			unavailable.Review = &healing.TargetReview{Version: 1, Action: action, OriginalTarget: "unknown", Status: "unavailable"}
		}
		return unavailable
	}
	defer removeOwnedCopy(copyPath)
	if opts.RunBound != nil {
		return opts.RunBound(ctx, copyPath, label, action, hash([]byte(candidate)))
	}
	if opts.RunCandidate != nil {
		return opts.RunCandidate(ctx, copyPath, label, action)
	}
	return opts.Run(ctx, copyPath, label)
}
func finish(ctx context.Context, opts SessionOptions, original []byte, candidate string, verified RunResult, result Session) (Session, error) {
	result.Verified = &verified
	result.CandidateHash = hash([]byte(candidate))
	result.State = "verified"
	result.Reason = ""
	if opts.Preview != nil && !opts.Apply {
		opts.Preview(string(original), candidate)
	}
	if opts.PreviewTarget != nil && !opts.Apply {
		opts.PreviewTarget(verified.Review)
	}
	approved := opts.Apply || (opts.Interactive != nil && opts.Interactive(ctx))
	if err := ctx.Err(); err != nil {
		result.State = "canceled"
		return result, err
	}
	if !approved {
		path := opts.Spec + ".healed"
		if err := writeAtomically(path, []byte(candidate), 0600); err != nil {
			return result, err
		}
		result.SavedPath = path
		return result, nil
	}
	current, err := os.ReadFile(opts.Spec)
	if err != nil {
		return result, err
	}
	if hash(current) != hash(original) {
		result.State = "concurrent_edit"
		return result, errors.New("source changed during healing; refusing apply")
	}
	info, err := os.Stat(opts.Spec)
	if err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		result.State = "canceled"
		return result, err
	}
	if err := writeAtomically(opts.Spec, []byte(candidate), info.Mode()); err != nil {
		return result, err
	}
	result.Applied = true
	result.State = "applied"
	return result, nil
}

func writeAtomically(path string, contents []byte, mode os.FileMode) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), ".9lives-heal-write-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if _, err := temporary.Write(contents); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Chmod(mode.Perm()); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryPath, path)
}
func ownedCopy(spec string, source []byte) (string, error) {
	random := make([]byte, 6)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	nonce := hex.EncodeToString(random)
	path := ownedCopyPath(spec, nonce)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	_, writeErr := file.Write(source)
	closeErr := file.Close()
	if writeErr != nil {
		_ = os.Remove(path)
		return "", writeErr
	}
	if closeErr != nil {
		_ = os.Remove(path)
		return "", closeErr
	}
	metadata, err := json.Marshal(ownedCopyMetadata{Version: ownedCopyMetadataVersion, Spec: filepath.Clean(spec), PID: os.Getpid(), Nonce: nonce})
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	ownerPath := path + ".owner"
	owner, err := os.OpenFile(ownerPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	if _, err := owner.Write(metadata); err != nil {
		_ = owner.Close()
		_ = os.Remove(ownerPath)
		_ = os.Remove(path)
		return "", err
	}
	if err := owner.Close(); err != nil {
		_ = os.Remove(ownerPath)
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

const ownedCopyMetadataVersion = 1

type ownedCopyMetadata struct {
	Version int
	Spec    string
	PID     int
	Nonce   string
}

func ownedCopyPath(spec, nonce string) string {
	base := filepath.Base(spec)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	owned := ".9lives-heal-" + nonce
	// Keep Playwright's recognised .spec/.test suffix after our owned marker.
	if i := strings.LastIndex(stem, ".spec"); i >= 0 {
		base = stem[:i] + owned + stem[i:] + ext
	} else if i := strings.LastIndex(stem, ".test"); i >= 0 {
		base = stem[:i] + owned + stem[i:] + ext
	} else {
		base = "." + stem + owned + ext
	}
	return filepath.Join(filepath.Dir(spec), base)
}

func validOwnedNonce(nonce string) bool {
	if len(nonce) != 12 {
		return false
	}
	for _, character := range nonce {
		if !(character >= '0' && character <= '9' || character >= 'a' && character <= 'f') {
			return false
		}
	}
	return true
}

func removeOwnedCopy(path string) {
	_ = os.Remove(path)
	_ = os.Remove(path + ".owner")
}

// cleanupStaleOwnedCopies removes only a recognized, same-spec copy whose
// recorded process no longer exists. Unknown metadata and live/reused PIDs are
// deliberately preserved to avoid touching another user's working file.
func cleanupStaleOwnedCopies(spec string) {
	dir := filepath.Dir(spec)
	entries, err := filepath.Glob(filepath.Join(dir, "*.9lives-heal-*.owner"))
	if err != nil {
		return
	}
	cleanSpec := filepath.Clean(spec)
	for _, ownerPath := range entries {
		copyPath := strings.TrimSuffix(ownerPath, ".owner")
		ownerInfo, ownerErr := os.Lstat(ownerPath)
		copyInfo, copyErr := os.Lstat(copyPath)
		if ownerErr != nil || copyErr != nil || !ownerInfo.Mode().IsRegular() || !copyInfo.Mode().IsRegular() {
			continue
		}
		metadataBytes, err := os.ReadFile(ownerPath)
		if err != nil {
			continue
		}
		var metadata ownedCopyMetadata
		if json.Unmarshal(metadataBytes, &metadata) != nil || metadata.Version != ownedCopyMetadataVersion || metadata.Spec != cleanSpec || metadata.PID <= 0 || !validOwnedNonce(metadata.Nonce) || copyPath != ownedCopyPath(cleanSpec, metadata.Nonce) {
			continue
		}
		if pidMayBeAlive(metadata.PID) {
			continue
		}
		removeOwnedCopy(copyPath)
	}
}
func hash(value []byte) string { sum := sha256.Sum256(value); return hex.EncodeToString(sum[:]) }
func preserveNewlines(original, candidate string) string {
	candidate = strings.ReplaceAll(candidate, "\r\n", "\n")
	if !strings.HasSuffix(original, "\n") {
		// A closing Markdown fence conventionally starts after one newline. Remove
		// only that delimiter newline when the executed source had none.
		candidate = strings.TrimSuffix(candidate, "\n")
	}
	if strings.Contains(original, "\r\n") {
		return strings.ReplaceAll(candidate, "\n", "\r\n")
	}
	return candidate
}

// editableShapes is the healing boundary, named in refusals.
const editableShapes = "healing repairs a timed-out or missing locator in page.locator('…').<action>(), page.<action>('…') or a single page.getBy*(…) call with literal arguments"

var waitedFor = regexp.MustCompile(`(?m)waiting for (.+?)[ \t]*$`)

// notEditableReason says why editableFailure refused a failure: what the
// call log waited for, or what kind of failure it was, and the boundary.
func notEditableReason(failure string) string {
	clean := terminalEscape.ReplaceAllString(failure, "")
	lower := strings.ToLower(clean)
	for _, unsafe := range []string{"network", "syntax", "navigation", "flow changed"} {
		if strings.Contains(lower, unsafe) {
			return "the failure reports a " + unsafe + " problem, which a locator edit cannot fix"
		}
	}
	if m := waitedFor.FindStringSubmatch(clean); len(m) == 2 && healing.FailedLocator(failure) == "" {
		return "it waited for " + truncate(m[1], 200) + ", which is not an editable locator (chained or regular-expression locators are not edited); " + editableShapes
	}
	if kind := healing.Classify(failure, ""); kind != "locator_not_found" && kind != "locator_timeout" && kind != "element_not_visible" {
		return "the failure is classified as " + strings.ReplaceAll(kind, "_", " ") + "; " + editableShapes
	}
	return "the failure names no locator; " + editableShapes
}

func editableFailure(failure string) (string, bool) {
	// A locator quoted in a network/syntax/navigation failure is contextual
	// evidence, not an editable locator action. Fail closed before escalation.
	lower := strings.ToLower(failure)
	for _, unsafe := range []string{"network", "syntax", "navigation", "flow changed"} {
		if strings.Contains(lower, unsafe) {
			return "", false
		}
	}
	selector := healing.FailedLocator(failure)
	if selector == "" {
		return "", false
	}
	switch healing.Classify(failure, "") {
	case "locator_not_found", "locator_timeout", "element_not_visible":
		return selector, true
	default:
		return "", false
	}
}

// Prompt carries the native framework contract. Page and console fields are
// optional because the current Playwright adapter has no durable page snapshot
// channel yet; callers may provide bounded diagnostic context without changing
// the complete source supplied for a repair.
func Prompt(framework, source, failure string) string {
	return PromptWithContext(framework, source, failure, "", nil)
}

func PromptWithContext(framework, source, failure, pageHTML string, console []string) string {
	label, language := "Playwright", "javascript"
	switch strings.ToLower(framework) {
	case "cypress":
		label = "Cypress"
	case "selenium", "python", "pytest":
		label, language = "Selenium (Python + pytest)", "python"
	}
	codeFence := fenceDelimiter(source)
	var prompt strings.Builder
	fmt.Fprintf(&prompt, "A %s test is failing. Please suggest a fix.\n\n## Error Details\nError Message: %s\n\n## Test Code\n%s%s\n%s\n%s\n", label, truncate(failure, maxFailureBytes), codeFence, language, source, codeFence)
	if pageHTML != "" {
		pageHTML = truncate(pageHTML, maxPageHTMLBytes)
		pageFence := fenceDelimiter(pageHTML)
		fmt.Fprintf(&prompt, "\n## Page state at failure (snippet)\n%s\n%s\n%s\n", pageFence, pageHTML, pageFence)
	}
	if logs := boundedConsole(console); logs != "" {
		fmt.Fprintf(&prompt, "\n## Console Logs\n%s\n", logs)
	}
	fmt.Fprintf(&prompt, "\n## Instructions\n1. Analyze why the test is failing\n2. Suggest a minimal fix: change only the line(s) that cause THIS failure\n3. Do not edit comments, imports, or other tests; do not reformat or add advice\n4. Do not describe anything as tested or verified — 9lives re-runs the test to verify\n5. Provide the corrected code (the COMPLETE test file)\n6. Keep REASONING and CHANGES concise\n\n## Output Format\nREASONING: <brief analysis>\nCHANGES: <brief list>\nCODE:\n%s%s\n<corrected code>\n%s", codeFence, language, codeFence)
	// The independently bounded fields total well below the provider's 32 KiB
	// admission limit while preserving the complete Tier 2 source.
	return prompt.String()
}

func boundedConsole(console []string) string {
	var b strings.Builder
	for i, entry := range console {
		if i == maxConsoleEntries || b.Len() == maxConsoleBytes {
			break
		}
		entry = truncate(entry, maxConsoleEntryBytes)
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		remaining := maxConsoleBytes - b.Len()
		b.WriteString(truncate(entry, remaining))
	}
	return b.String()
}

func fenceDelimiter(value string) string {
	longest, run := 0, 0
	for _, ch := range value {
		if ch == '`' {
			run++
			if run > longest {
				longest = run
			}
		} else {
			run = 0
		}
	}
	if longest < 2 {
		return "```"
	}
	return strings.Repeat("`", longest+1)
}

// truncate cuts value at a rune boundary so prompts and reasons stay valid
// UTF-8.
func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}
