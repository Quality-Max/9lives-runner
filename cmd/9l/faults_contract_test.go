package main

import (
	"reflect"

	"github.com/Quality-Max/9lives-runner/internal/faults"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

func init() {
	contractEnums[reflect.TypeFor[faults.Kind]()] = names(faults.Kinds)
	contractEnums[reflect.TypeFor[faults.Action]()] = names(faults.Actions)
	contractEnums[reflect.TypeFor[faults.State]()] = names(faults.States)
	contractEnums[reflect.TypeFor[faults.Observed]()] = names(faults.AllObserved)
	contractEnums[reflect.TypeFor[faults.ExpectationStatus]()] = names(faults.ExpectationStatuses)
	contractEnums[reflect.TypeFor[faults.ResourceType]()] = names(faults.ResourceTypes)
	contractEnums[reflect.TypeFor[faults.RequestOutcome]()] = names(faults.RequestOutcomes)
	publishedContracts = append(publishedContracts, []struct {
		file, title, description string
		root                     reflect.Type
		version                  int
		closed                   bool
	}{
		{"fault-scenarios", "9l faults --scenarios", "Faults, steps and expectations to check an application with. A document this schema accepts must still pass the rules in docs/faults.md.", reflect.TypeFor[faults.File](), faults.ScenariosVersion, true},
		{"fault-result", "9l faults --format json", "What each declared fault scenario established. PASS needs a request that received the fault and every expectation met.", reflect.TypeFor[faults.Document](), faults.ResultVersion, true},
	}...)
	contractRules["fault-result"] = faultRules()
}

// faultRules tie a verdict to the evidence it needs, for the document and for
// each scenario.
func faultRules() []any {
	verdict := func(value scanresult.Verdict) object {
		return object{"properties": object{"verdict": object{"const": string(value)}}, "required": []string{"verdict"}}
	}
	injected := object{"properties": object{"injected": object{"minimum": 1}}}
	return []any{
		object{"if": verdict(scanPass), "then": object{"properties": object{
			"summary":   object{"properties": object{"failed": object{"const": 0}, "incomplete": object{"const": 0}, "passed": object{"minimum": 1}}},
			"scenarios": object{"minItems": 1, "items": verdict(scanPass)},
		}}},
		object{"if": verdict(scanFail), "then": object{"properties": object{
			"summary":   object{"properties": object{"failed": object{"minimum": 1}}},
			"scenarios": object{"contains": verdict(scanFail)},
		}}},
		object{"properties": object{"scenarios": object{"items": object{"allOf": []any{
			object{
				"if": verdict(scanPass),
				"then": object{"not": object{"required": []string{"reasons"}}, "properties": object{
					"requests":     injected,
					"expectations": object{"minItems": 1, "items": object{"properties": object{"status": object{"const": string(faults.Met)}}}},
				}},
				"else": object{"required": []string{"reasons"}, "properties": object{"reasons": object{"minItems": 1}}},
			},
			object{"if": verdict(scanFail), "then": object{"properties": object{
				"requests":     injected,
				"expectations": object{"contains": object{"properties": object{"status": object{"const": string(faults.Unmet)}}}},
			}}},
		}}}}},
	}
}
