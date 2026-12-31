package scanresult

import (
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

const document = `{"version":1,"tool":{"name":"9l","version":"1.0.0","browserCheckProtocol":1},` +
	`"verdict":"FAIL","policy":{"failOnNew":true,"newFindings":1,"violations":["a1"]},"verdictReasons":["1 new finding(s) since baseline"],` +
	`"summary":{"checks":{"requested":1,"completed":1,"incomplete":0,"notRun":0},"findings":{"total":1,"new":1,"accepted":0,"fixed":1,"notCompared":0}},` +
	`"limitations":["one page load"],"scope":{"viewport":{"width":1366,"height":900},"maxLinks":50,"storageStateProvided":false,"baselineProvided":true},` +
	`"url":"https://example.com/","score":96,"checks":["seo"],` +
	`"coverage":{"complete":true,"page":{"served":true,"httpStatus":200,"loaded":true,"networkIdle":true},"checks":[{"check":"seo","status":"completed"}]},` +
	`"findingCount":1,"findings":[{"severity":"low","category":"seo","rule":"seo/title","message":"m","id":"a1"}],` +
	`"delta":{"fixed":[{"severity":"low","category":"seo","message":"old","id":"b2","writtenByAnOlderRelease":1}],` +
	`"new":[{"severity":"low","category":"seo","rule":"seo/title","message":"m","id":"a1"}],"unchanged":[],"verdict":"v"}}`

func TestDecodeRefusesADocumentWithoutTheDocumentedShape(t *testing.T) {
	read, err := Decode([]byte(document))
	if err != nil || read.Movement("a1") != New || !read.Violates("a1") || read.Delta.Fixed[0].ID != "b2" {
		t.Fatalf("%v: %+v", err, read)
	}
	for name, edit := range map[string][2]string{
		"another version":           {`"version":1,`, `"version":2,`},
		"no version":                {`"version":1,`, ``},
		"unknown member":            {`"version":1,`, `"version":1,"extra":true,`},
		"unknown finding member":    {`"message":"m","id":"a1"}],"delta"`, `"message":"m","id":"a1","line":3}],"delta"`},
		"unknown verdict":           {`"verdict":"FAIL"`, `"verdict":"MAYBE"`},
		"PASS with a violation":     {`"verdict":"FAIL"`, `"verdict":"PASS"`},
		"FAIL without a violation":  {`,"violations":["a1"]`, ``},
		"violation of no finding":   {`"violations":["a1"]`, `"violations":["zz"]`},
		"no reasons":                {`"verdictReasons":["1 new finding(s) since baseline"],`, ``},
		"no limitations":            {`"limitations":["one page load"]`, `"limitations":[]`},
		"wrong check count":         {`"completed":1`, `"completed":2`},
		"wrong finding count":       {`"total":1`, `"total":0`},
		"findings without a count":  {`"findingCount":1,`, ``},
		"no score":                  {`"score":96,`, ``},
		"finding without a rule":    {`"rule":"seo/title",`, ``},
		"unlisted rule":             {`"rule":"seo/title"`, `"rule":"seo/invented"`},
		"rule of another category":  {`"rule":"seo/title"`, `"rule":"console/error"`},
		"second document":           {`"verdict":"v"}}`, `"verdict":"v"}}{}`},
		"findings of a failed scan": {`"findingCount":1,"findings":[{"severity":"low","category":"seo","rule":"seo/title","message":"m","id":"a1"}],`, ``},
	} {
		if !strings.Contains(document, edit[0]) {
			t.Fatalf("%s: %q is not in the document", name, edit[0])
		}
		if _, err := Decode([]byte(strings.Replace(document, edit[0], edit[1], 1))); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
