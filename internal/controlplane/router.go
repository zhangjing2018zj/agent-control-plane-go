package controlplane

import (
	"math"
	"sort"
	"strings"
)

type Router struct {
	models []ModelSpec
}

func NewRouter(models []ModelSpec) *Router {
	copied := append([]ModelSpec(nil), models...)
	return &Router{models: copied}
}

func (r *Router) Route(request RouteRequest, unavailable map[string]bool) RouteDecision {
	decision := RouteDecision{
		Fallbacks: make([]Candidate, 0),
		Rejected:  make([]Rejection, 0),
	}
	candidates := make([]Candidate, 0, len(r.models))

	for _, model := range r.models {
		if unavailable[model.ID] {
			decision.Rejected = append(decision.Rejected, Rejection{
				Model:  model.ID,
				Reason: "运行时不可用",
			})
			continue
		}
		if missing := model.MissingCapabilities(request.RequiredCapabilities); len(missing) > 0 {
			decision.Rejected = append(decision.Rejected, Rejection{
				Model:  model.ID,
				Reason: "缺少能力: " + strings.Join(missing, ", "),
			})
			continue
		}
		if !allowedForData(model, request.DataClassification) {
			decision.Rejected = append(decision.Rejected, Rejection{
				Model:  model.ID,
				Reason: "数据等级 " + string(request.DataClassification) + " 不允许出可信域",
			})
			continue
		}
		cost := estimateCost(model, request)
		if cost > request.BudgetUSD {
			decision.Rejected = append(decision.Rejected, Rejection{
				Model:  model.ID,
				Reason: "预计成本超过预算",
			})
			continue
		}

		costScore := 1.0
		if cost > 0 {
			costScore = math.Max(0, 1-(cost/math.Max(request.BudgetUSD, 0.0001)))
		}
		latencyScore := math.Max(0, 1-float64(model.LatencyMS)/2500)
		providerBonus := 0.0
		if request.PreferredProvider != "" && request.PreferredProvider == model.Provider {
			providerBonus = 0.04
		}
		score := model.Quality*0.58 + costScore*0.22 + latencyScore*0.20 + providerBonus
		candidates = append(candidates, Candidate{
			Spec:             model,
			Model:            model.ID,
			Provider:         model.Provider,
			Region:           model.Region,
			Quality:          model.Quality,
			LatencyMS:        model.LatencyMS,
			EstimatedCostUSD: roundUSD(cost),
			Score:            math.Round(score*1000) / 1000,
			Notes:            model.Notes,
		})
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].Score > candidates[j].Score
	})
	if len(candidates) == 0 {
		return decision
	}
	selected := candidates[0]
	decision.Selected = &selected
	if len(candidates) > 1 {
		end := min(len(candidates), 3)
		decision.Fallbacks = append(decision.Fallbacks, candidates[1:end]...)
	}
	return decision
}

func allowedForData(model ModelSpec, classification DataClass) bool {
	switch classification {
	case Restricted:
		return model.TrustZone == "private"
	case Confidential:
		return model.TrustZone == "private" || model.TrustZone == "approved-cloud"
	default:
		return true
	}
}

func estimateCost(model ModelSpec, request RouteRequest) float64 {
	return costForTokens(model, request.EstimatedInputTokens, request.EstimatedOutputTokens)
}

func costForTokens(model ModelSpec, inputTokens, outputTokens int) float64 {
	return (float64(inputTokens)*model.InputUSDPerMillion +
		float64(outputTokens)*model.OutputUSDPerMillion) / 1_000_000
}

func roundUSD(value float64) float64 {
	return math.Round(value*1_000_000_000) / 1_000_000_000
}
