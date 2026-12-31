package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/acceptedbaseline"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

// `9l baseline` is the only writer of accepted baselines. Every change names
// the result or entry it is about; no scan and no MCP tool makes one.

const baselineUsage = `9l: baseline takes one of:
  create <scan.json>                 accept a PASS result of a page nothing is accepted for yet
  promote <scan.json> [--accept-new] replace what is accepted for its page
  suppress <scan.json> --finding INSTANCE --reason TEXT --until YYYY-MM-DD
  list | show <key> | remove <key> [--finding INSTANCE]`

func baselineCommand(args []string, out, errOut io.Writer) int {
	action := ""
	if len(args) > 0 {
		action, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("baseline "+action, flag.ContinueOnError)
	fs.SetOutput(errOut)
	var acceptNew bool
	var finding, reason, until string
	switch action {
	case "promote":
		fs.BoolVar(&acceptNew, "accept-new", false, "also accept findings that are new or more severe than what is accepted")
	case "suppress":
		fs.StringVar(&reason, "reason", "", "why the finding is accepted for now; it appears in every report")
		fs.StringVar(&until, "until", "", "last day, in UTC, on which it is accepted, at most 365 days ahead")
		fallthrough
	case "remove":
		fs.StringVar(&finding, "finding", "", "the finding's instance in the scan result")
	case "create", "list", "show":
	default:
		fmt.Fprintln(errOut, baselineUsage)
		return exitUsage
	}
	if err := fs.Parse(flagsFirst(args, map[string]bool{"--finding": true, "--reason": true, "--until": true})); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitPassed
		}
		return exitUsage
	}
	operands := 1
	if action == "list" {
		operands = 0
	}
	findingSet := false
	fs.Visit(func(f *flag.Flag) { findingSet = findingSet || f.Name == "finding" })
	if fs.NArg() != operands {
		fmt.Fprintln(errOut, baselineUsage)
		return exitUsage
	}
	root, err := workingRoot()
	if err != nil {
		fmt.Fprintln(errOut, "9l: baseline cannot resolve its working directory")
		return exitUsage
	}
	// An explicitly empty value, such as an unset CI variable, must not widen
	// a removal from one finding to the whole baseline.
	if findingSet && !scanresult.ValidInstance(finding) {
		fmt.Fprintln(errOut, "9l: --finding takes the instance of a finding, 16 hexadecimal digits")
		return exitUsage
	}
	store := acceptedbaseline.NewStore(root)
	switch action {
	case "create":
		err = createBaseline(store, root, fs.Arg(0), out)
	case "promote":
		err = promoteBaseline(store, root, fs.Arg(0), acceptNew, out)
	case "suppress":
		if !findingSet {
			err = errors.New("suppress needs --finding, --reason and --until")
			break
		}
		err = suppressFinding(store, root, fs.Arg(0), acceptedbaseline.Debt{Finding: acceptedbaseline.Finding{Instance: finding}, Reason: reason, Expires: until}, out)
	case "remove":
		err = removeBaseline(store, fs.Arg(0), finding, out)
	case "list":
		err = listBaselines(store, out)
	case "show":
		var data []byte
		if data, err = store.Read(fs.Arg(0)); err == nil {
			if _, err = decodeAccepted(fs.Arg(0), data); err == nil {
				_, err = out.Write(data)
			}
		}
	}
	if err != nil {
		fmt.Fprintln(errOut, "9l:", err)
		return exitUsage
	}
	return exitPassed
}

// reviewedScan is a complete scan result a person named, that a later scan
// can be compared with.
type reviewedScan struct {
	document scanresult.Document
	accepted acceptedbaseline.Baseline
	key      string
}

// readReviewed refuses a result that establishes nothing or cannot be found
// again. verified also refuses a FAIL: what a policy just refused is not
// accepted by naming its file.
func readReviewed(root, path string, verified bool) (reviewedScan, error) {
	none := reviewedScan{}
	relative, err := workspaceFile(root, path, "the scan result")
	if err != nil {
		return none, err
	}
	data, err := readBaselineFile(filepath.Join(root, filepath.FromSlash(relative)))
	if err != nil {
		return none, errors.New("the scan result could not be read or is larger than 10 MB")
	}
	fields, err := unambiguousJSON(data)
	if err != nil {
		return none, errors.New("the scan result is malformed or contradicts itself")
	}
	document, err := scanresult.Decode(data)
	if err != nil {
		return none, errors.New("the file is not a result this 9l can accept; use `9l scan --json FILE`. A scan_url result states no verdict")
	}
	if document.Verdict == scanresult.Incomplete || document.Findings == nil {
		return none, errors.New("the scan is INCOMPLETE and establishes nothing to accept")
	}
	evidence, err := readScanEvidence(data)
	if err != nil || !policyAgrees(document) {
		return none, errors.New("the scan result is malformed or contradicts itself")
	}
	context := document.Comparison.Context
	switch {
	case !document.Coverage.Complete || !evidence.Coverage.ran():
		return none, errors.New("the scan did not complete every requested check, so it cannot be accepted")
	case verified && document.Verdict != scanresult.Pass:
		return none, errors.New("the scan is a FAIL and is not promoted; fix or suppress its findings, or scan again without the policy to accept them deliberately")
	case context.Version != comparisonVersion || context.Rules != scanRules:
		return none, errors.New("another version of 9l made the scan; scan again")
	case context.Project == "":
		return none, errors.New("the scan does not say which application it is about; scan with --map NAME=URL")
	case len(context.Unnamed) > 0 || !document.Coverage.Page.Document.Named():
		return none, errors.New("the scanned address has a part that is not recorded, such as a query; name the page with --route")
	case context.Auth.State == "session" && context.Auth.Label == "":
		return none, errors.New("the scan used a session without a label; scan with --auth-context")
	}
	texts := []string{context.Route}
	if measured := document.Coverage.Page.Document; measured != nil {
		texts = append(texts, measured.Route, measured.Page)
	}
	for _, text := range texts {
		if acceptedbaseline.LooksSecret(text) {
			return none, errors.New("the route holds what looks like a credential and is not stored; name the page with --route")
		}
	}
	accepted := acceptedFrom(document, fields["metrics"])
	return reviewedScan{document, accepted, acceptedbaseline.Key(context)}, nil
}

// policyAgrees reports whether the verdict follows from the findings.
func policyAgrees(document scanresult.Document) bool {
	violated := false
	for _, finding := range *document.Findings {
		if debt := document.Debt(finding.Instance); debt != nil && debt.Exempts() {
			continue
		}
		violated = violated || document.Policy.FailOn != "" && !moreSevere(document.Policy.FailOn, finding.Severity) ||
			document.Policy.FailOnNew && document.Movement(finding.Instance) == scanresult.New
	}
	return violated == (document.Verdict == scanresult.Fail)
}

// encodeAccepted returns the file, which must read back as what was meant.
func encodeAccepted(key string, accepted acceptedbaseline.Baseline) ([]byte, error) {
	data, err := accepted.Encode()
	if err != nil {
		return nil, err
	}
	if _, err := decodeAccepted(key, data); err != nil {
		return nil, errors.New("the scan result holds something an accepted baseline cannot; nothing was changed")
	}
	return data, nil
}

func createBaseline(store acceptedbaseline.Store, root, path string, out io.Writer) error {
	scan, err := readReviewed(root, path, true)
	if err != nil {
		return err
	}
	err = store.Change(scan.key, func(present []byte) ([]byte, error) {
		if present != nil {
			return nil, fmt.Errorf("a baseline is already accepted for this page (%s); use `9l baseline promote`", scan.key)
		}
		return encodeAccepted(scan.key, scan.accepted)
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Accepted %d finding(s) of %s %s as %s\n", len(scan.accepted.Findings), scan.accepted.Context.Project, scan.accepted.Context.Route, scan.key)
	listFindings(out, "accepted", scan.accepted.Findings)
	return nil
}

func listFindings(out io.Writer, label string, findings []acceptedbaseline.Finding) {
	for _, finding := range findings {
		fmt.Fprintf(out, "  %s: %s %s %s\n", label, finding.Instance, finding.Severity, finding.Rule)
	}
}

// comparable reports why the scan cannot follow what is accepted, or nil. It
// applies the rules of a scan against that baseline.
func (s reviewedScan) comparable(present acceptedbaseline.Baseline) error {
	var checks []string
	for _, check := range s.accepted.Checks {
		checks = append(checks, check.Check)
	}
	comparison := scanComparison{Comparison: scanresult.Comparison{Context: s.accepted.Context}}
	comparison.against(acceptedScan(present, baselineClock()), checks)
	reasons := comparison.Baseline.Reasons
	if comparison.Baseline.MatchedBy == scanresult.ByInstance {
		if s.accepted.Page.Document.Same(present.Page.Document) {
			return nil
		}
		reasons = []string{otherDocument}
	}
	return errors.New("the scan cannot be compared with what is accepted: " + strings.Join(reasons, "; ") + ". To start again, remove the accepted baseline and create one")
}

// readPresent decodes what is accepted for the scan's page.
func (s reviewedScan) readPresent(data []byte) (acceptedbaseline.Baseline, error) {
	if data == nil {
		return acceptedbaseline.Baseline{}, errors.New("nothing is accepted for this application, route, session and viewport; use `9l baseline create`")
	}
	present, err := decodeAccepted(s.key, data)
	if err == nil {
		err = s.comparable(present)
	}
	return present, err
}

func byInstance(findings []acceptedbaseline.Finding) map[string]acceptedbaseline.Finding {
	index := map[string]acceptedbaseline.Finding{}
	for _, finding := range findings {
		index[finding.Instance] = finding
	}
	return index
}

func promoteBaseline(store acceptedbaseline.Store, root, path string, acceptNew bool, out io.Writer) error {
	scan, err := readReviewed(root, path, true)
	if err != nil {
		return err
	}
	next := scan.accepted
	var unaccepted, gone []acceptedbaseline.Finding
	var dropped int
	err = store.Change(scan.key, func(data []byte) ([]byte, error) {
		present, err := scan.readPresent(data)
		if err != nil {
			return nil, err
		}
		for _, was := range present.Checks {
			index := slices.IndexFunc(next.Checks, func(check acceptedbaseline.Check) bool { return check.Check == was.Check })
			if index < 0 {
				return nil, fmt.Errorf("the scan did not run the %s check, which is part of what is accepted", was.Check)
			}
			if is := next.Checks[index]; is.Total != nil && *is.Examined < *is.Total && was.Total != nil && *was.Examined == *was.Total {
				return nil, fmt.Errorf("the scan examined only part of %s, and what is accepted examined all", was.Check)
			}
		}
		now := baselineClock()
		before, current, debts := byInstance(present.Findings), byInstance(next.Findings), map[string]acceptedbaseline.Debt{}
		for _, debt := range present.Debt {
			finding, onPage := current[debt.Instance]
			switch {
			case debt.Expired(now), onPage && moreSevere(finding.Severity, debt.Severity):
				dropped++
			default:
				debts[debt.Instance] = debt
				next.Debt = append(next.Debt, debt)
			}
		}
		// Debt stays debt: it is not accepted for good because time passed.
		next.Findings = slices.DeleteFunc(next.Findings, func(finding acceptedbaseline.Finding) bool {
			_, owed := debts[finding.Instance]
			return owed
		})
		for _, finding := range next.Findings {
			if was, known := before[finding.Instance]; !known || moreSevere(finding.Severity, was.Severity) {
				unaccepted = append(unaccepted, finding)
			}
		}
		for _, finding := range present.Findings {
			if _, onPage := current[finding.Instance]; !onPage {
				gone = append(gone, finding)
			}
		}
		if len(unaccepted) > 0 && !acceptNew {
			listFindings(out, "not accepted yet", unaccepted)
			return nil, fmt.Errorf("%d finding(s) are new, more severe or expired debt; suppress them, or add --accept-new to accept them for good. Nothing was changed", len(unaccepted))
		}
		return encodeAccepted(scan.key, next)
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Promoted %s: %d accepted, %d newly accepted, %d no longer on the page, %d debt kept, %d debt entries ended\n",
		scan.key, len(next.Findings), len(unaccepted), len(gone), len(next.Debt), dropped)
	listFindings(out, "newly accepted", unaccepted)
	listFindings(out, "gone", gone)
	return nil
}

func suppressFinding(store acceptedbaseline.Store, root, path string, debt acceptedbaseline.Debt, out io.Writer) error {
	now := baselineClock()
	if err := errors.Join(acceptedbaseline.CheckReason(debt.Reason), acceptedbaseline.CheckExpiry(debt.Expires, now)); err != nil {
		return err
	}
	if debt.Expired(now) {
		return errors.New("--until is in the past")
	}
	// A FAIL is what a suppression is for; it accepts one finding, not the scan.
	scan, err := readReviewed(root, path, false)
	if err != nil {
		return err
	}
	finding, found := byInstance(scan.accepted.Findings)[debt.Instance]
	if !found {
		return errors.New("the scan result has no finding with this instance")
	}
	debt.Finding = finding
	err = store.Change(scan.key, func(data []byte) ([]byte, error) {
		present, err := scan.readPresent(data)
		if err != nil {
			return nil, err
		}
		category, _, _ := strings.Cut(finding.Rule, "/")
		if !slices.ContainsFunc(present.Checks, func(check acceptedbaseline.Check) bool { return check.Check == scanresult.CheckOf(category) }) {
			return nil, errors.New("the accepted baseline does not cover the check of this finding; promote a scan that ran it first")
		}
		forget(&present, finding.Instance)
		present.Debt = append(present.Debt, debt)
		return encodeAccepted(scan.key, present)
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Suppressed %s %s %s until %s in %s\n", finding.Instance, finding.Severity, finding.Rule, debt.Expires, scan.key)
	return nil
}

// forget removes a finding from what is accepted and reports whether it was there.
func forget(accepted *acceptedbaseline.Baseline, instance string) bool {
	before := len(accepted.Findings) + len(accepted.Debt)
	accepted.Findings = slices.DeleteFunc(accepted.Findings, func(finding acceptedbaseline.Finding) bool { return finding.Instance == instance })
	accepted.Debt = slices.DeleteFunc(accepted.Debt, func(debt acceptedbaseline.Debt) bool { return debt.Instance == instance })
	return len(accepted.Findings)+len(accepted.Debt) < before
}

func removeBaseline(store acceptedbaseline.Store, key, instance string, out io.Writer) error {
	err := store.Change(key, func(data []byte) ([]byte, error) {
		if data == nil {
			return nil, acceptedbaseline.ErrMissing
		}
		if instance == "" {
			return nil, nil // Also a file this 9l cannot read.
		}
		present, err := decodeAccepted(key, data)
		if err != nil {
			return nil, err
		}
		if present.Context.Version != comparisonVersion {
			return nil, acceptedbaseline.ErrUnsupported
		}
		if !forget(&present, instance) {
			return nil, errors.New("this finding is not accepted")
		}
		return encodeAccepted(key, present)
	})
	if err != nil {
		return err
	}
	if instance != "" {
		key = instance + " from " + key
	}
	fmt.Fprintln(out, "Removed", key)
	return nil
}

// describeAccepted is one line about an accepted baseline.
func describeAccepted(accepted acceptedbaseline.Baseline) string {
	context, now := accepted.Context, baselineClock()
	if context.Version != comparisonVersion {
		return "made by another version of 9l; it cannot be compared"
	}
	session := context.Auth.State
	if context.Auth.Label != "" {
		session += " " + context.Auth.Label
	}
	expired := 0
	for _, debt := range accepted.Debt {
		if debt.Expired(now) {
			expired++
		}
	}
	return fmt.Sprintf("%s %s, %s, %dx%d: %d accepted, %d debt, %d of it expired", context.Project, context.Route, session,
		context.Viewport.Width, context.Viewport.Height, len(accepted.Findings), len(accepted.Debt), expired)
}

func listBaselines(store acceptedbaseline.Store, out io.Writer) error {
	keys, err := store.Keys()
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		fmt.Fprintln(out, "No accepted baselines in "+acceptedbaseline.Directory)
	}
	for _, key := range keys {
		accepted, err := loadAccepted(store, key)
		line := describeAccepted(accepted)
		if err != nil {
			line = err.Error()
		}
		fmt.Fprintf(out, "%s  %s\n", key, line)
	}
	return nil
}
