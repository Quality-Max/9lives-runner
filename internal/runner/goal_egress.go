package runner

import (
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/jevcost"
)

// GoalProviderConfig is the trusted routing metadata and optional prices of
// the single real goal provider selected for this run.
type GoalProviderConfig struct {
	Provider, Host, Model                         string
	InputMicrosPerMillion, OutputMicrosPerMillion int64
}

// GoalProviderEgress summarizes the provider decision records across the
// run. A decision may send zero, one or several provider requests.
type GoalProviderEgress struct {
	Provider                  string `json:"provider"`
	Host                      string `json:"host,omitempty"`
	Model                     string `json:"model,omitempty"`
	DecisionCount             int64  `json:"decisionCount"`
	DecisionsWithUsage        int64  `json:"decisionsWithUsage"`
	InputTokens               int64  `json:"inputTokens"`
	OutputTokens              int64  `json:"outputTokens"`
	EstimatedCostMicros       *int64 `json:"estimatedCostMicros,omitempty"`
	EstimatedInputCostNanoUSD *int64 `json:"estimatedInputCostNanoUSD,omitempty"`
}

func summarizeGoalEgress(config GoalProviderConfig, receipts []Receipt, jevUsage *jevcost.Summary) *GoalProviderEgress {
	if config.Provider == "" {
		return nil
	}
	result := &GoalProviderEgress{Provider: config.Provider, Host: config.Host, Model: config.Model}
	var reported string
	mixedModels := false
	var estimate int64
	price := func(tokens int, rate int64) int64 { return (int64(tokens)*rate + 999999) / 1000000 }
	for _, receipt := range receipts {
		for _, goal := range receipt.Goals {
			if goal.Provider != config.Provider {
				continue
			}
			for _, decision := range goal.Decisions {
				result.DecisionCount++
				for model := range strings.SplitSeq(decision.Model, ", ") {
					if model != "" {
						mixedModels = mixedModels || (reported != "" && reported != model)
						reported = model
					}
				}
				if !decision.UsageAvailable {
					continue
				}
				result.DecisionsWithUsage++
				result.InputTokens += int64(decision.InputTokens)
				result.OutputTokens += int64(decision.OutputTokens)
				estimate += price(decision.InputTokens, config.InputMicrosPerMillion) + price(decision.OutputTokens, config.OutputMicrosPerMillion)
			}
		}
	}
	if result.Model == "" && !mixedModels {
		result.Model = reported
	}
	if result.DecisionsWithUsage > 0 && config.InputMicrosPerMillion > 0 && config.OutputMicrosPerMillion > 0 {
		result.EstimatedCostMicros = &estimate
	} else if config.Provider == "jev" && jevUsage != nil && jevUsage.InputRateEstimate != nil {
		result.EstimatedInputCostNanoUSD = &jevUsage.InputRateEstimate.EstimatedCostNanoUSD
	}
	return result
}
