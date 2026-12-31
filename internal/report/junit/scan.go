package junit

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

// RenderScan builds the JUnit XML document of a page scan: one testsuite per
// requested check. Its first testcase says whether the check ran: passed,
// <skipped> when the caller excluded it or it does not apply to the page, and
// <error> when it did not finish. Every finding that violates the policy adds
// a <failure>. The other findings are listed in the check's output, so a
// document has a failure exactly when the verdict is FAIL and only an
// INCOMPLETE scan, or a FAIL with an unfinished check or comparison, has an
// error. An incomplete comparison with a baseline is a suite of its own.
func RenderScan(scan scanresult.Document) ([]byte, error) {
	target := oneLine(scan.URL, maxNameBytes)
	doc := document{Name: "9l scan " + target, Time: seconds(0)}
	for _, check := range scan.Coverage.Checks {
		doc.Suites = append(doc.Suites, checkSuite(scan, check))
	}
	add := func(each *suite) {
		count(each)
		doc.Tests, doc.Failures, doc.Errors, doc.Skipped = doc.Tests+each.Tests, doc.Failures+each.Failures, doc.Errors+each.Errors, doc.Skipped+each.Skipped
	}
	for index := range doc.Suites {
		add(&doc.Suites[index])
	}
	if scan.ComparisonGap() {
		const name = "9l scan baseline"
		gap := suite{Name: name, Time: seconds(0), Cases: []testcase{{Name: "baseline comparison", Classname: name, Properties: cleanProperties(comparisonFacts(scan)),
			Error: &problem{Type: "incomplete", Message: oneLine("the comparison is incomplete: "+strings.Join(scan.BaselineComparison().Reasons, "; "), maxMessageBytes)}}}}
		add(&gap)
		doc.Suites = append(doc.Suites, gap)
	}
	if scan.Verdict == scanresult.Incomplete && doc.Errors == 0 {
		// No check says why, for example when every check was excluded: the
		// document still must not read as a pass.
		unproven := suite{Name: "9l scan", Time: seconds(0), Cases: []testcase{{Name: "scan verdict", Classname: "9l scan",
			Error: &problem{Type: "incomplete", Message: oneLine("the scan is incomplete: "+strings.Join(scan.Reasons, "; "), maxMessageBytes)}}}}
		add(&unproven)
		doc.Suites = append(doc.Suites, unproven)
	}
	var out bytes.Buffer
	out.WriteString(xml.Header)
	encoder := xml.NewEncoder(&out)
	encoder.Indent("", "  ")
	if err := encoder.Encode(doc); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// comparisonFacts say how the scan was compared with its baseline.
func comparisonFacts(scan scanresult.Document) []property {
	baseline := scan.BaselineComparison()
	if baseline == nil {
		return nil
	}
	facts := []property{{"comparison", string(baseline.Status)}, {"matchedBy", string(baseline.MatchedBy)}}
	for _, limit := range baseline.Limits {
		facts = append(facts, property{"comparisonLimit", limit})
	}
	return facts
}

func checkSuite(scan scanresult.Document, check scanresult.Check) suite {
	name := "9l scan " + oneLine(check.Check, 64)
	facts := []property{{"target", scan.URL}, {"verdict", string(scan.Verdict)}, {"cliVersion", scan.Tool.Version}, {"failOnNew", strconv.FormatBool(scan.Policy.FailOnNew)}}
	if scan.Policy.FailOn != "" {
		facts = append(facts, property{"failOn", string(scan.Policy.FailOn)})
	}
	facts = append(facts, comparisonFacts(scan)...)
	result := suite{Name: name, Time: seconds(0), Properties: cleanProperties(facts)}
	ran := testcase{Name: check.Check + " check", Classname: name}
	own := []property{{"status", string(check.Status)}}
	for _, limit := range check.Limits {
		own = append(own, property{"limit", limit})
	}
	inapplicable := ""
	var failed []testcase
	var listed []string
	var findings []scanresult.Finding
	if scan.Findings != nil {
		findings = *scan.Findings
	}
	for _, finding := range findings {
		if scanresult.CheckOf(finding.Category) != check.Check {
			continue
		}
		if scan.Violates(finding.Instance) {
			failed = append(failed, findingCase(scan, finding, name))
			continue
		}
		state := "not judged"
		if movement := scan.Movement(finding.Instance); movement != scanresult.NoBaseline {
			state = string(movement)
		}
		if change := scan.Changed(finding.Instance); change != nil {
			state += ", changed from " + string(change.PreviousSeverity)
		}
		if debt := scan.Debt(finding.Instance); debt != nil {
			state += ", " + debtFact(debt)
		}
		listed = append(listed, fmt.Sprintf("%s: %s %s %s: %s", state, finding.Severity, finding.Rule, finding.Instance, oneLine(finding.Message, maxMessageBytes)))
		if rule := scanresult.RuleIndex(finding.Rule); rule >= 0 && scanresult.Rules[rule].Inapplicable() {
			inapplicable = finding.Message
		}
	}
	switch check.Status {
	case scanresult.Completed:
		// Only a check that found nothing else had nothing to examine.
		if inapplicable != "" && len(listed)+len(failed) == 1 {
			ran.Skipped = &skipped{Message: "not applicable: " + oneLine(inapplicable, maxMessageBytes-32)}
		}
	case scanresult.NotRun:
		ran.Skipped = &skipped{Message: "not run: " + oneLine(check.Reason, maxMessageBytes-32)}
	default:
		ran.Error = &problem{Type: "incomplete", Message: "the check did not finish: " + oneLine(check.Reason, maxMessageBytes-32)}
	}
	ran.SystemOut = listing(listed)
	ran.Properties = cleanProperties(own)
	result.Cases = append([]testcase{ran}, failed...)
	return result
}

func findingCase(scan scanresult.Document, finding scanresult.Finding, classname string) testcase {
	own := []property{{"instance", finding.Instance}, {"id", finding.ID}, {"rule", finding.Rule}, {"severity", string(finding.Severity)}}
	if movement := scan.Movement(finding.Instance); movement != scanresult.NoBaseline {
		own = append(own, property{"sinceBaseline", string(movement)})
	}
	if debt := scan.Debt(finding.Instance); debt != nil {
		own = append(own, property{"acceptedDebt", debtFact(debt)})
	}
	body := []string{finding.Message}
	if change := scan.Changed(finding.Instance); change != nil {
		own = append(own, property{"previousSeverity", string(change.PreviousSeverity)})
		body = append(body, "Before: "+string(change.PreviousSeverity)+": "+oneLine(change.PreviousMessage, maxMessageBytes))
	}
	for _, url := range append([]string{finding.URL}, finding.URLs...) {
		if url != "" {
			body = append(body, "URL: "+url)
		}
	}
	if finding.OmittedURLs > 0 {
		body = append(body, fmt.Sprintf("and %d more URL(s)", finding.OmittedURLs))
	}
	if finding.Selector != "" {
		body = append(body, "Selector: "+finding.Selector)
	}
	if finding.Suggestion != "" {
		body = append(body, "Fix: "+finding.Suggestion)
	}
	// CI uses the full name for history. Keep hostnames, counts and other
	// mutable wording in the failure details.
	return testcase{
		Name: finding.Rule + " [" + finding.Instance + "]", Classname: classname, Properties: cleanProperties(own),
		Failure: &problem{Type: finding.Rule, Message: string(finding.Severity) + ": " + oneLine(finding.Message, maxMessageBytes-16), Body: text(strings.Join(body, "\n"), maxBodyBytes)},
	}
}

// debtFact says whether a finding is accepted debt that still applies.
func debtFact(debt *scanresult.Debt) string {
	return "accepted debt " + string(debt.State) + ", until " + debt.Expires + ": " + oneLine(debt.Reason, maxMessageBytes)
}

// maxListedBytes bounds a check's list of findings that do not fail the scan.
const maxListedBytes = 16 << 10

// listing joins whole lines up to the bound and counts the rest.
func listing(lines []string) string {
	var out strings.Builder
	for index, line := range lines {
		if out.Len()+len(line) > maxListedBytes {
			fmt.Fprintf(&out, "and %d more finding(s), listed in the JSON result\n", len(lines)-index)
			break
		}
		out.WriteString(line + "\n")
	}
	return out.String()
}
