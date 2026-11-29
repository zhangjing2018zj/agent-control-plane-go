// Package controlplane 是纯领域与编排层：模型目录、路由、安全策略、场景执行、
// Trace 与告警。本包不依赖 HTTP，可被 API、CLI 或队列复用。
package controlplane

import (
	"errors"
	"time"
)

var (
	ErrScenarioNotFound = errors.New("scenario not found")
	ErrNoModelAvailable = errors.New("no model satisfies the routing constraints")
)

// DataClass 表示任务数据敏感等级，用于过滤不可信域模型。
type DataClass string

const (
	Public       DataClass = "public"
	Internal     DataClass = "internal"
	Confidential DataClass = "confidential"
	Restricted   DataClass = "restricted"
)

// ToolTier 是工具权限分级：只读可直接执行，写操作需审批，不可逆还需幂等键。
type ToolTier string

const (
	TierRead         ToolTier = "read"
	TierWrite        ToolTier = "write"
	TierIrreversible ToolTier = "irreversible"
)

type Severity string

const (
	P0 Severity = "P0"
	P1 Severity = "P1"
	P2 Severity = "P2"
	P3 Severity = "P3"
)

// ModelSpec 描述目录中的一个可路由模型及其成本、时延与可信域属性。
type ModelSpec struct {
	ID                  string   `json:"id"`
	Provider            string   `json:"provider"`
	Region              string   `json:"region"`
	Capabilities        []string `json:"capabilities"`
	Quality             float64  `json:"quality"`
	LatencyMS           int      `json:"latency_ms"`
	InputUSDPerMillion  float64  `json:"input_usd_per_million"`
	OutputUSDPerMillion float64  `json:"output_usd_per_million"`
	TrustZone           string   `json:"trust_zone"`
	Notes               string   `json:"notes"`
}

func (m ModelSpec) HasCapabilities(required []string) bool {
	for _, wanted := range required {
		found := false
		for _, capability := range m.Capabilities {
			if capability == wanted {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func (m ModelSpec) MissingCapabilities(required []string) []string {
	missing := make([]string, 0)
	for _, wanted := range required {
		found := false
		for _, capability := range m.Capabilities {
			if capability == wanted {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, wanted)
		}
	}
	return missing
}

type ToolSpec struct {
	Name             string   `json:"name"`
	Tier             ToolTier `json:"tier"`
	Description      string   `json:"description"`
	Idempotent       bool     `json:"idempotent"`
	RequiresApproval bool     `json:"requires_approval"`
	AllowedDomains   []string `json:"allowed_domains,omitempty"`
}

func (t ToolSpec) AllowsDomain(domain string) bool {
	if t.Tier == TierRead || len(t.AllowedDomains) == 0 || domain == "" {
		return true
	}
	for _, allowed := range t.AllowedDomains {
		if allowed == domain {
			return true
		}
	}
	return false
}

// Scenario 是一次可演示的受控任务：含路由约束、工具调用与故障注入字段。
type Scenario struct {
	Key                  string         `json:"key"`
	Title                string         `json:"title"`
	Category             string         `json:"category"`
	Summary              string         `json:"summary"`
	Task                 string         `json:"task"`
	RequiredCapabilities []string       `json:"required_capabilities"`
	DataClassification   DataClass      `json:"data_classification"`
	BudgetUSD            float64        `json:"budget_usd"`
	InputTokens          int            `json:"input_tokens"`
	OutputTokens         int            `json:"output_tokens"`
	Tool                 string         `json:"tool"`
	ToolArgs             map[string]any `json:"tool_args"`
	ExternalContent      string         `json:"external_content,omitempty"`
	ForcedUnavailable    []string       `json:"forced_unavailable,omitempty"`
	IdempotencyKey       string         `json:"idempotency_key,omitempty"`
}

type ScenarioSummary struct {
	Key              string `json:"key"`
	Title            string `json:"title"`
	Category         string `json:"category"`
	Summary          string `json:"summary"`
	Task             string `json:"task"`
	RequiresApproval bool   `json:"requires_approval"`
}

type RouteRequest struct {
	Task                  string
	RequiredCapabilities  []string
	DataClassification    DataClass
	EstimatedInputTokens  int
	EstimatedOutputTokens int
	BudgetUSD             float64
	PreferredProvider     string
}

type Candidate struct {
	Spec             ModelSpec `json:"-"`
	Model            string    `json:"model"`
	Provider         string    `json:"provider"`
	Region           string    `json:"region"`
	Quality          float64   `json:"quality"`
	LatencyMS        int       `json:"latency_ms"`
	EstimatedCostUSD float64   `json:"estimated_cost_usd"`
	Score            float64   `json:"score"`
	Notes            string    `json:"notes"`
}

type Rejection struct {
	Model  string `json:"model"`
	Reason string `json:"reason"`
}

type RouteDecision struct {
	Selected  *Candidate
	Fallbacks []Candidate
	Rejected  []Rejection
}

func (d RouteDecision) Candidates() []Candidate {
	candidates := make([]Candidate, 0, 1+len(d.Fallbacks))
	if d.Selected != nil {
		candidates = append(candidates, *d.Selected)
	}
	return append(candidates, d.Fallbacks...)
}

type PolicyDecision struct {
	Allowed          bool
	Action           string
	Reason           string
	RequiresApproval bool
	Redactions       []string
	MatchedRules     []string
}

type ProviderResult struct {
	Type         string `json:"type"`
	Model        string `json:"model"`
	Content      string `json:"content"`
	InputTokens  int    `json:"input_tokens"`
	OutputTokens int    `json:"output_tokens"`
	LatencyMS    int    `json:"latency_ms"`
}

type TraceEvent struct {
	Sequence   int            `json:"sequence"`
	Timestamp  time.Time      `json:"timestamp"`
	Phase      string         `json:"phase"`
	Status     string         `json:"status"`
	Title      string         `json:"title"`
	Detail     string         `json:"detail"`
	DurationMS int            `json:"duration_ms"`
	Data       map[string]any `json:"data"`
}

type Alert struct {
	Code     string   `json:"code"`
	Severity Severity `json:"severity"`
	Title    string   `json:"title"`
	Detail   string   `json:"detail"`
	Runbook  string   `json:"runbook"`
	Owner    string   `json:"owner"`
}

type ModelAttempt struct {
	Model     string  `json:"model"`
	Provider  string  `json:"provider"`
	Status    string  `json:"status"`
	Error     string  `json:"error,omitempty"`
	LatencyMS int     `json:"latency_ms"`
	CostUSD   float64 `json:"cost_usd"`
	Fallback  bool    `json:"fallback"`
}

type ToolCall struct {
	Tool         string         `json:"tool"`
	Tier         ToolTier       `json:"tier"`
	PolicyAction string         `json:"policy_action"`
	Arguments    map[string]any `json:"arguments"`
	Result       map[string]any `json:"result"`
}

type Approval struct {
	Requested bool   `json:"requested"`
	Approved  bool   `json:"approved"`
	Action    string `json:"action,omitempty"`
}

type Metrics struct {
	CostUSD        float64 `json:"cost_usd"`
	LatencyMS      int     `json:"latency_ms"`
	InputTokens    int     `json:"input_tokens"`
	OutputTokens   int     `json:"output_tokens"`
	Fallbacks      int     `json:"fallbacks"`
	ToolCalls      int     `json:"tool_calls"`
	SecurityBlocks int     `json:"security_blocks"`
	Steps          int     `json:"steps"`
}

type RouteView struct {
	Selected   *Candidate  `json:"selected"`
	Candidates []Candidate `json:"candidates"`
	Rejected   []Rejection `json:"rejected"`
}

// RunResult 是一次场景执行的完整可回放结果。
type RunResult struct {
	RunID         string          `json:"run_id"`
	Scenario      ScenarioSummary `json:"scenario"`
	Status        string          `json:"status"`
	Outcome       string          `json:"outcome"`
	Route         RouteView       `json:"route"`
	ModelAttempts []ModelAttempt  `json:"model_attempts"`
	ToolCalls     []ToolCall      `json:"tool_calls"`
	Events        []TraceEvent    `json:"events"`
	Alerts        []Alert         `json:"alerts"`
	Metrics       Metrics         `json:"metrics"`
	Approval      Approval        `json:"approval"`
}

type CatalogView struct {
	Models    []ModelSpec       `json:"models"`
	Tools     []ToolSpec        `json:"tools"`
	Scenarios []ScenarioSummary `json:"scenarios"`
}
