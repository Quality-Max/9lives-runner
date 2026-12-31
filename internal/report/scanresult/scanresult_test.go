package scanresult

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The rules the embedded browser checks can report are exactly the listed ones.
func TestRulesMatchTheBrowserChecks(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("..", "..", "browsercheck", "helper", "rules.js"))
	if err != nil {
		t.Fatal(err)
	}
	_, list, _ := strings.Cut(string(source), "exports.RULES = [")
	var emitted, listed []string
	for _, match := range regexp.MustCompile(`'([a-z0-9_/-]+)'`).FindAllStringSubmatch(list, -1) {
		emitted = append(emitted, match[1])
	}
	for _, rule := range Rules {
		if rule.Title == "" || !regexp.MustCompile(`^[a-z_]+/[a-z0-9-]+$`).MatchString(rule.ID) || slices.Contains(listed, rule.ID) {
			t.Errorf("rule %+v", rule)
		}
		listed = append(listed, rule.ID)
	}
	if len(emitted) == 0 || !slices.Equal(emitted, listed) {
		t.Fatalf("the helper reports %v, the contract lists %v", emitted, listed)
	}
}

const comparedContext = `"comparison":{"context":{"version":1,"rules":1,"scanner":"1.0.0","page":"https://example.com/","scheme":"https","auth":{"state":"anonymous"},"viewport":{"width":1366,"height":900},"settings":{}},`

const document = `{"version":1,"tool":{"name":"9l","version":"1.0.0","browserCheckProtocol":1},` +
	`"verdict":"FAIL","policy":{"failOnNew":true,"newFindings":1,"violations":["00000000000000a1"]},"verdictReasons":["1 new finding(s) since baseline"],` +
	`"summary":{"checks":{"requested":1,"completed":1,"incomplete":0,"notRun":0},"findings":{"total":1,"new":1,"accepted":0,"fixed":1,"notCompared":0}},` +
	`"limitations":["one page load"],"scope":{"viewport":{"width":1366,"height":900},"maxLinks":50,"storageStateProvided":false,"baselineProvided":true},` +
	`"url":"https://example.com/","score":96,"checks":["seo"],` +
	`"coverage":{"complete":true,"page":{"served":true,"httpStatus":200,"loaded":true,"networkIdle":true},"checks":[{"check":"seo","status":"completed"}]},` +
	comparedContext + `"baseline":{"status":"compared","matchedBy":"instance"}},` +
	`"findingCount":1,"findings":[{"severity":"low","category":"seo","rule":"seo/title","message":"m","id":"a1","instance":"00000000000000a1"}],` +
	`"delta":{"fixed":[{"severity":"low","category":"seo","message":"old","id":"b2","writtenByAnOlderRelease":1}],` +
	`"new":[{"severity":"low","category":"seo","rule":"seo/title","message":"m","id":"a1","instance":"00000000000000a1"}],"unchanged":[],"verdict":"v"}}`

func TestObservationChecksDebtAgainstTheObservedFindings(t *testing.T) {
	// Use just the observation fields of the compared fixture.
	var o Observation
	if err := json.Unmarshal([]byte(document), &o); err != nil {
		t.Fatal(err)
	}
	check := func(wantOK bool) {
		t.Helper()
		raw, err := json.Marshal(o)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := DecodeObservation(raw); (err == nil) != wantOK {
			t.Fatalf("want valid=%v, got %v", wantOK, err)
		}
	}
	check(true)
	f := o.Findings[0]
	b := o.Comparison.Baseline
	b.Accepted = true
	b.Debt = []Debt{{
		Instance: f.Instance, Rule: f.Rule, Severity: f.Severity,
		Reason: "pending fix", Expires: "2020-01-01", State: DebtExpired, Observed: Present,
	}}
	check(true)
	b.Debt[0].Observed = Absent
	check(false)
}

func TestDecodeRefusesADocumentWithoutTheDocumentedShape(t *testing.T) {
	read, err := Decode([]byte(document))
	if err != nil || read.Movement("00000000000000a1") != New || !read.Violates("00000000000000a1") || read.Delta.Fixed[0].ID != "b2" {
		t.Fatalf("%v: %+v", err, read)
	}
	for name, edit := range map[string][2]string{
		"another version":           {`"version":1,`, `"version":2,`},
		"no version":                {`"version":1,`, ``},
		"unknown member":            {`"version":1,`, `"version":1,"extra":true,`},
		"unknown finding member":    {`"message":"m","id":"a1","instance":"00000000000000a1"}],"delta"`, `"message":"m","id":"a1","instance":"00000000000000a1","line":3}],"delta"`},
		"unknown verdict":           {`"verdict":"FAIL"`, `"verdict":"MAYBE"`},
		"PASS with a violation":     {`"verdict":"FAIL"`, `"verdict":"PASS"`},
		"FAIL without a violation":  {`,"violations":["00000000000000a1"]`, ``},
		"violation of no finding":   {`"violations":["00000000000000a1"]`, `"violations":["a1"]`},
		"no reasons":                {`"verdictReasons":["1 new finding(s) since baseline"],`, ``},
		"no limitations":            {`"limitations":["one page load"]`, `"limitations":[]`},
		"wrong check count":         {`"completed":1`, `"completed":2`},
		"wrong finding count":       {`"total":1`, `"total":0`},
		"findings without a count":  {`"findingCount":1,`, ``},
		"no score":                  {`"score":96,`, ``},
		"finding without a rule":    {`"rule":"seo/title",`, ``},
		"unlisted rule":             {`"rule":"seo/title"`, `"rule":"seo/invented"`},
		"rule of another category":  {`"rule":"seo/title"`, `"rule":"console/error"`},
		"finding without instance":  {`"id":"a1","instance":"00000000000000a1"}],"delta"`, `"id":"a1"}],"delta"`},
		"no comparison":             {comparedContext + `"baseline":{"status":"compared","matchedBy":"instance"}},`, ``},
		"unstated baseline":         {`,"baseline":{"status":"compared","matchedBy":"instance"}`, ``},
		"incomplete without reason": {`"status":"compared"`, `"status":"incomplete"`},
		"compared with reasons":     {`"matchedBy":"instance"`, `"matchedBy":"instance","reasons":["r"]`},
		"delta of nothing matched":  {`"status":"compared","matchedBy":"instance"`, `"status":"incomplete","matchedBy":"none","reasons":["r"]`},
		"compared by wording":       {`"matchedBy":"instance"`, `"matchedBy":"wording"`},
		"fixed by wording":          {`"status":"compared","matchedBy":"instance"`, `"status":"incomplete","matchedBy":"wording","reasons":["r"]`},
		"change of no finding":      {`"unchanged":[]`, `"unchanged":[],"changed":[{"id":"a1","instance":"00000000000000a1","severity":"low","message":"m","previousSeverity":"info","previousMessage":"m"}]`},
		"unknown context member":    {`"scanner":"1.0.0"`, `"scanner":"1.0.0","host":"x"`},
		"second document":           {`"verdict":"v"}}`, `"verdict":"v"}}{}`},
		"findings of a failed scan": {`"findingCount":1,"findings":[{"severity":"low","category":"seo","rule":"seo/title","message":"m","id":"a1","instance":"00000000000000a1"}],`, ``},
	} {
		if !strings.Contains(document, edit[0]) {
			t.Fatalf("%s: %q is not in the document", name, edit[0])
		}
		if _, err := Decode([]byte(strings.Replace(document, edit[0], edit[1], 1))); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
