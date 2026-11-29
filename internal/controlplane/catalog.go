package controlplane

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

//go:embed catalog.json
var defaultCatalogJSON []byte

type Catalog struct {
	Models    []ModelSpec `json:"models"`
	Tools     []ToolSpec  `json:"tools"`
	Scenarios []Scenario  `json:"scenarios"`
}

func DefaultCatalog() (Catalog, error) {
	return LoadCatalog(defaultCatalogJSON)
}

// DeepSeekCatalog returns the built-in scenarios with one DeepSeek cloud model.
// Prices are illustrative routing inputs and can be overridden with -catalog.
func DeepSeekCatalog() (Catalog, error) {
	catalog, err := DefaultCatalog()
	if err != nil {
		return Catalog{}, err
	}
	catalog.Models = []ModelSpec{
		{
			ID:       "deepseek-chat",
			Provider: "DeepSeek",
			Region:   "global",
			Capabilities: []string{
				"reasoning",
				"tool_calling",
				"structured_output",
				"long_context",
			},
			Quality:             0.90,
			LatencyMS:           1200,
			InputUSDPerMillion:  0.28,
			OutputUSDPerMillion: 1.10,
			TrustZone:           "approved-cloud",
			Notes:               "DeepSeek OpenAI-compatible endpoint",
		},
	}
	if err := catalog.Validate(); err != nil {
		return Catalog{}, err
	}
	return catalog, nil
}

func LoadCatalog(data []byte) (Catalog, error) {
	var catalog Catalog
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&catalog); err != nil {
		return Catalog{}, fmt.Errorf("decode catalog: %w", err)
	}
	if err := catalog.Validate(); err != nil {
		return Catalog{}, err
	}
	return catalog, nil
}

func (c Catalog) Validate() error {
	if len(c.Models) == 0 {
		return fmt.Errorf("catalog requires at least one model")
	}
	if len(c.Tools) == 0 {
		return fmt.Errorf("catalog requires at least one tool")
	}
	if len(c.Scenarios) == 0 {
		return fmt.Errorf("catalog requires at least one scenario")
	}

	modelIDs := make(map[string]struct{}, len(c.Models))
	for _, model := range c.Models {
		if model.ID == "" || model.Provider == "" || model.Region == "" {
			return fmt.Errorf("model id, provider and region are required")
		}
		if _, exists := modelIDs[model.ID]; exists {
			return fmt.Errorf("duplicate model id %q", model.ID)
		}
		modelIDs[model.ID] = struct{}{}
		if model.Quality < 0 || model.Quality > 1 {
			return fmt.Errorf("model %q quality must be between 0 and 1", model.ID)
		}
	}

	tools := make(map[string]ToolSpec, len(c.Tools))
	for _, tool := range c.Tools {
		if tool.Name == "" {
			return fmt.Errorf("tool name is required")
		}
		if _, exists := tools[tool.Name]; exists {
			return fmt.Errorf("duplicate tool %q", tool.Name)
		}
		switch tool.Tier {
		case TierRead, TierWrite, TierIrreversible:
		default:
			return fmt.Errorf("tool %q has invalid tier %q", tool.Name, tool.Tier)
		}
		tools[tool.Name] = tool
	}

	scenarioKeys := make(map[string]struct{}, len(c.Scenarios))
	for _, scenario := range c.Scenarios {
		if scenario.Key == "" || scenario.Title == "" || scenario.Task == "" {
			return fmt.Errorf("scenario key, title and task are required")
		}
		if _, exists := scenarioKeys[scenario.Key]; exists {
			return fmt.Errorf("duplicate scenario key %q", scenario.Key)
		}
		scenarioKeys[scenario.Key] = struct{}{}
		if _, exists := tools[scenario.Tool]; !exists {
			return fmt.Errorf("scenario %q references unknown tool %q", scenario.Key, scenario.Tool)
		}
		if scenario.BudgetUSD <= 0 {
			return fmt.Errorf("scenario %q budget must be positive", scenario.Key)
		}
	}
	return nil
}

func (c Catalog) Scenario(key string) (Scenario, bool) {
	for _, scenario := range c.Scenarios {
		if scenario.Key == key {
			return scenario, true
		}
	}
	return Scenario{}, false
}

func (c Catalog) Tool(name string) (ToolSpec, bool) {
	for _, tool := range c.Tools {
		if tool.Name == name {
			return tool, true
		}
	}
	return ToolSpec{}, false
}

func (c Catalog) View() CatalogView {
	scenarios := make([]ScenarioSummary, 0, len(c.Scenarios))
	for _, scenario := range c.Scenarios {
		needsApproval := false
		if tool, ok := c.Tool(scenario.Tool); ok {
			needsApproval = tool.RequiresApproval
		}
		scenarios = append(scenarios, ScenarioSummary{
			Key:              scenario.Key,
			Title:            scenario.Title,
			Category:         scenario.Category,
			Summary:          scenario.Summary,
			Task:             scenario.Task,
			RequiresApproval: needsApproval,
		})
	}
	return CatalogView{
		Models:    c.Models,
		Tools:     c.Tools,
		Scenarios: scenarios,
	}
}
