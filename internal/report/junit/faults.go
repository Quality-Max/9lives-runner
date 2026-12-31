package junit

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/faults"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

// RenderFaults builds the JUnit XML document of `9l faults`: one testcase per
// scenario, with a <failure> for FAIL and an <error> for INCOMPLETE.
func RenderFaults(result faults.Document) ([]byte, error) {
	const name = "9l faults"
	cases := suite{Name: name, Time: seconds(0)}
	for _, scenario := range result.Scenarios {
		each := testcase{Name: oneLine(scenario.Name, maxNameBytes), Classname: name,
			Properties: cleanProperties([]property{{"fault", scenario.Fault.Describe()}, {"matched", fmt.Sprint(scenario.Requests.Matched)}, {"injected", fmt.Sprint(scenario.Requests.Injected)}}),
			SystemOut:  text(strings.Join(scenario.Observations, "\n"), maxBodyBytes)}
		reasons := strings.Join(scenario.Reasons, "\n")
		switch scenario.Verdict {
		case scanresult.Pass:
		case scanresult.Fail:
			each.Failure = &problem{Type: "expectation", Message: oneLine(reasons, maxMessageBytes), Body: text(reasons, maxBodyBytes)}
		default:
			each.Error = &problem{Type: "incomplete", Message: oneLine(reasons, maxMessageBytes), Body: text(reasons, maxBodyBytes)}
		}
		cases.Cases = append(cases.Cases, each)
	}
	count(&cases)
	doc := document{Name: name + " " + oneLine(result.Origin, maxNameBytes), Time: seconds(0), Suites: []suite{cases},
		Tests: cases.Tests, Failures: cases.Failures, Errors: cases.Errors, Skipped: cases.Skipped}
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
