package runner

import (
	"testing"

	"github.com/Quality-Max/9lives-runner/internal/jevcost"
)

func TestGoalEgressCountsKnownUsageAndLeavesPricesOptional(t *testing.T) {
	receipts := []Receipt{
		{Goals: []GoalReceipt{{Provider: "openai", Decisions: []GoalDecisionReceipt{
			{Outcome: "accepted", Model: "one", InputTokens: 11, OutputTokens: 2, UsageAvailable: true},
			{Outcome: "provider_error", Model: "two", InputTokens: 3, OutputTokens: 1, UsageAvailable: true},
			{Outcome: "canceled", InputTokens: 99},
		}}}},
		{Goals: []GoalReceipt{{Provider: "script", Decisions: []GoalDecisionReceipt{{UsageAvailable: true, InputTokens: 99}}}}},
	}
	config := GoalProviderConfig{Provider: "openai", Host: "fixture.example", InputMicrosPerMillion: 1_000_000, OutputMicrosPerMillion: 2_000_000}
	record := summarizeGoalEgress(config, receipts, nil)
	if record.DecisionCount != 3 || record.DecisionsWithUsage != 2 || record.InputTokens != 14 || record.OutputTokens != 3 ||
		record.EstimatedCostMicros == nil || *record.EstimatedCostMicros != 20 || record.Model != "" {
		t.Fatalf("unexpected egress for metered, failed, and canceled decisions: %+v", record)
	}
	config.InputMicrosPerMillion, config.Model = 0, "configured"
	if record = summarizeGoalEgress(config, receipts, nil); record.EstimatedCostMicros != nil || record.Model != "configured" {
		t.Fatalf("unpriced usage or configured model not represented: %+v", record)
	}
	if record := summarizeGoalEgress(GoalProviderConfig{}, receipts, nil); record != nil {
		t.Fatalf("egress emitted with no configured provider: %+v", record)
	}
	jevUsage := (jevcost.Totals{Requests: 2, RequestsWithUsage: 1, InputTokens: 7}).Summary()
	record = summarizeGoalEgress(GoalProviderConfig{Provider: "jev"}, nil, jevUsage)
	if record.EstimatedInputCostNanoUSD == nil || *record.EstimatedInputCostNanoUSD != 294 || record.EstimatedCostMicros != nil {
		t.Fatalf("Jev's input-only estimate lost: %+v", record)
	}
}
