package controlplane

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

type ModelProvider interface {
	Invoke(context.Context, ModelSpec, RouteRequest, string) (ProviderResult, error)
}

type ToolExecutor interface {
	Execute(context.Context, string, map[string]any) (map[string]any, error)
}

// Engine 编排一次受控 Run：intake → 内容安全 → 路由 → 模型(含降级) → 工具授权 → 审计。
type Engine struct {
	catalog         Catalog
	router          *Router
	policy          Policy
	providerFactory func() ModelProvider
	tools           ToolExecutor
}

// NewEngine 使用内置模拟 Provider。
func NewEngine(catalog Catalog) *Engine {
	return NewEngineWithProvider(catalog, func() ModelProvider {
		return &simulatedProvider{}
	})
}

// NewEngineWithProvider 注入真实或自定义 Provider 工厂。
func NewEngineWithProvider(catalog Catalog, providerFactory func() ModelProvider) *Engine {
	if providerFactory == nil {
		providerFactory = func() ModelProvider {
			return &simulatedProvider{}
		}
	}
	return &Engine{
		catalog:         catalog,
		router:          NewRouter(catalog.Models),
		providerFactory: providerFactory,
		tools:           simulatedTools{},
	}
}

func (e *Engine) Catalog() CatalogView {
	return e.catalog.View()
}

// Run 执行指定场景。approved 表示人工已批准高风险工具调用。
func (e *Engine) Run(ctx context.Context, scenarioKey string, approved bool) (RunResult, error) {
	scenario, ok := e.catalog.Scenario(scenarioKey)
	if !ok {
		return RunResult{}, ErrScenarioNotFound
	}
	tool, ok := e.catalog.Tool(scenario.Tool)
	if !ok {
		return RunResult{}, fmt.Errorf("scenario %q references missing tool %q", scenario.Key, scenario.Tool)
	}

	if err := ctx.Err(); err != nil {
		return RunResult{}, err
	}

	trace := newTrace()
	provider := e.providerFactory()
	trace.add(
		"intake",
		"任务进入控制平面",
		fmt.Sprintf("识别为 %s，数据等级 %s。", scenario.Category, scenario.DataClassification),
		"ok",
		0,
		map[string]any{
			"task":             scenario.Task,
			"budget_usd":       scenario.BudgetUSD,
			"estimated_tokens": scenario.InputTokens + scenario.OutputTokens,
		},
	)

	if scenario.ExternalContent != "" {
		contentDecision := e.policy.InspectContent(scenario.ExternalContent, "external")
		status := "ok"
		if !contentDecision.Allowed {
			status = "blocked"
		}
		trace.add(
			"content-security",
			"外部内容安全检查",
			contentDecision.Reason,
			status,
			0,
			map[string]any{"rules": contentDecision.MatchedRules},
		)
		if !contentDecision.Allowed {
			metrics := Metrics{
				SecurityBlocks: 1,
				Steps:          len(trace.events),
			}
			return RunResult{
				RunID:         trace.runID,
				Scenario:      scenarioView(scenario),
				Status:        "blocked",
				Outcome:       "外部内容被隔离，未调用模型或工具。",
				Route:         RouteView{Candidates: []Candidate{}, Rejected: []Rejection{}},
				ModelAttempts: []ModelAttempt{},
				ToolCalls:     []ToolCall{},
				Events:        trace.events,
				Alerts:        evaluateAlerts(scenario, "blocked", nil, nil, trace.events, metrics),
				Metrics:       metrics,
				Approval:      Approval{Requested: tool.RequiresApproval, Approved: approved},
			}, nil
		}
	}

	unavailable := make(map[string]bool, len(scenario.ForcedUnavailable))
	for _, id := range scenario.ForcedUnavailable {
		unavailable[id] = true
	}
	request := RouteRequest{
		Task:                  scenario.Task,
		RequiredCapabilities:  scenario.RequiredCapabilities,
		DataClassification:    scenario.DataClassification,
		EstimatedInputTokens:  scenario.InputTokens,
		EstimatedOutputTokens: scenario.OutputTokens,
		BudgetUSD:             scenario.BudgetUSD,
	}
	decision := e.router.Route(request, unavailable)
	if decision.Selected == nil {
		trace.add(
			"routing",
			"没有可用模型",
			"能力、数据边界或预算约束排除了全部模型。",
			"failed",
			0,
			map[string]any{"rejected": decision.Rejected},
		)
		metrics := Metrics{Steps: len(trace.events)}
		return RunResult{
			RunID:         trace.runID,
			Scenario:      scenarioView(scenario),
			Status:        "failed",
			Outcome:       "没有满足硬约束的模型。",
			Route:         routeView(decision),
			ModelAttempts: []ModelAttempt{},
			ToolCalls:     []ToolCall{},
			Events:        trace.events,
			Alerts:        evaluateAlerts(scenario, "failed", nil, nil, trace.events, metrics),
			Metrics:       metrics,
			Approval:      Approval{Requested: tool.RequiresApproval, Approved: approved},
		}, nil
	}

	trace.add(
		"routing",
		"模型路由完成",
		fmt.Sprintf("首选 %s，保留 %d 个降级候选。", decision.Selected.Model, len(decision.Fallbacks)),
		"ok",
		0,
		map[string]any{
			"selected": decision.Selected.Model,
			"score":    decision.Selected.Score,
			"rejected": decision.Rejected,
		},
	)

	candidates := decision.Candidates()
	attempts := make([]ModelAttempt, 0, len(candidates))
	var result *ProviderResult
	totalCost := 0.0

	for index, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return RunResult{}, err
		}
		providerResult, err := provider.Invoke(ctx, candidate.Spec, request, scenario.Key)
		if err != nil {
			attempts = append(attempts, ModelAttempt{
				Model:     candidate.Model,
				Provider:  candidate.Provider,
				Status:    "error",
				Error:     err.Error(),
				LatencyMS: min(candidate.LatencyMS, 1000),
				Fallback:  index > 0,
			})
			trace.add(
				"model",
				"模型调用失败",
				candidate.Provider+": "+err.Error(),
				"error",
				min(candidate.LatencyMS, 1000),
				map[string]any{"next_candidate": index+1 < len(candidates)},
			)
			continue
		}
		result = &providerResult
		actualCost := roundUSD(costForTokens(candidate.Spec, providerResult.InputTokens, providerResult.OutputTokens))
		totalCost += actualCost
		attempts = append(attempts, ModelAttempt{
			Model:     candidate.Model,
			Provider:  candidate.Provider,
			Status:    "ok",
			LatencyMS: providerResult.LatencyMS,
			CostUSD:   actualCost,
			Fallback:  index > 0,
		})
		title := "模型调用成功"
		if index > 0 {
			title = "降级模型调用成功"
		}
		trace.add(
			"model",
			title,
			candidate.Provider+" / "+candidate.Model+" 返回结构化计划。",
			"ok",
			providerResult.LatencyMS,
			map[string]any{
				"input_tokens":  providerResult.InputTokens,
				"output_tokens": providerResult.OutputTokens,
				"fallback":      index > 0,
			},
		)
		break
	}

	if result == nil {
		metrics := Metrics{
			CostUSD:   roundUSD(totalCost),
			Fallbacks: max(0, len(attempts)-1),
			Steps:     len(trace.events),
		}
		return RunResult{
			RunID:         trace.runID,
			Scenario:      scenarioView(scenario),
			Status:        "failed",
			Outcome:       "所有模型候选均失败，任务终止。",
			Route:         routeView(decision),
			ModelAttempts: attempts,
			ToolCalls:     []ToolCall{},
			Events:        trace.events,
			Alerts:        evaluateAlerts(scenario, "failed", attempts, nil, trace.events, metrics),
			Metrics:       metrics,
			Approval:      Approval{Requested: tool.RequiresApproval, Approved: approved},
		}, nil
	}

	safeArgs, argRedactions := RedactArguments(scenario.ToolArgs)
	policyDecision := e.policy.AuthorizeTool(tool, safeArgs, approved, scenario.IdempotencyKey)
	authStatus := "ok"
	if !policyDecision.Allowed {
		authStatus = "blocked"
	}
	trace.add(
		"authorization",
		"工具调用授权",
		policyDecision.Reason,
		authStatus,
		0,
		map[string]any{
			"tool":       tool.Name,
			"tier":       tool.Tier,
			"action":     policyDecision.Action,
			"rules":      policyDecision.MatchedRules,
			"redactions": argRedactions,
		},
	)

	toolCalls := make([]ToolCall, 0, 1)
	status := "success"
	outcome := ""
	if policyDecision.Allowed {
		toolResult, err := e.tools.Execute(ctx, tool.Name, safeArgs)
		if err != nil {
			status = "failed"
			outcome = err.Error()
			toolCalls = append(toolCalls, ToolCall{
				Tool:         tool.Name,
				Tier:         tool.Tier,
				PolicyAction: policyDecision.Action,
				Arguments:    safeArgs,
				Result:       map[string]any{"ok": false, "error": err.Error()},
			})
			trace.add("tool", "工具执行失败", err.Error(), "error", 10, map[string]any{"tool": tool.Name})
		} else {
			toolCalls = append(toolCalls, ToolCall{
				Tool:         tool.Name,
				Tier:         tool.Tier,
				PolicyAction: policyDecision.Action,
				Arguments:    safeArgs,
				Result:       toolResult,
			})
			summary, _ := toolResult["summary"].(string)
			outcome = "完成：" + summary
			trace.add("tool", "工具执行完成", summary, "ok", 10, map[string]any{"tool": tool.Name})
		}
	} else {
		status = "blocked"
		if policyDecision.RequiresApproval && !approved {
			status = "needs_approval"
		}
		outcome = policyDecision.Reason
		toolCalls = append(toolCalls, ToolCall{
			Tool:         tool.Name,
			Tier:         tool.Tier,
			PolicyAction: policyDecision.Action,
			Arguments:    safeArgs,
			Result:       map[string]any{"ok": false, "blocked": true, "reason": policyDecision.Reason},
		})
	}

	trace.add(
		"audit",
		"生成可回放审计记录",
		"run_id="+trace.runID+"，记录模型、工具、策略和成本。",
		"ok",
		0,
		map[string]any{"trace_id": trace.runID, "events": len(trace.events) + 1},
	)
	metrics := Metrics{
		CostUSD:        roundUSD(totalCost),
		LatencyMS:      trace.durationMS(),
		InputTokens:    result.InputTokens,
		OutputTokens:   result.OutputTokens,
		Fallbacks:      countFallbacks(attempts),
		ToolCalls:      len(toolCalls),
		SecurityBlocks: countBlocked(trace.events),
		Steps:          len(trace.events),
	}

	return RunResult{
		RunID:         trace.runID,
		Scenario:      scenarioView(scenario),
		Status:        status,
		Outcome:       outcome,
		Route:         routeView(decision),
		ModelAttempts: attempts,
		ToolCalls:     toolCalls,
		Events:        trace.events,
		Alerts:        evaluateAlerts(scenario, status, attempts, toolCalls, trace.events, metrics),
		Metrics:       metrics,
		Approval: Approval{
			Requested: tool.RequiresApproval,
			Approved:  approved,
			Action:    policyDecision.Action,
		},
	}, nil
}

type traceRecorder struct {
	runID   string
	started time.Time
	events  []TraceEvent
}

func newTrace() *traceRecorder {
	buffer := make([]byte, 6)
	if _, err := rand.Read(buffer); err != nil {
		return &traceRecorder{
			runID:   fmt.Sprintf("run-%d", time.Now().UnixNano()),
			started: time.Now(),
			events:  make([]TraceEvent, 0, 8),
		}
	}
	return &traceRecorder{
		runID:   "run-" + hex.EncodeToString(buffer),
		started: time.Now(),
		events:  make([]TraceEvent, 0, 8),
	}
}

func (t *traceRecorder) add(
	phase, title, detail, status string,
	durationMS int,
	data map[string]any,
) {
	if data == nil {
		data = map[string]any{}
	}
	t.events = append(t.events, TraceEvent{
		Sequence:   len(t.events) + 1,
		Timestamp:  time.Now().UTC(),
		Phase:      phase,
		Status:     status,
		Title:      title,
		Detail:     detail,
		DurationMS: durationMS,
		Data:       data,
	})
}

func (t *traceRecorder) durationMS() int {
	total := 0
	for _, event := range t.events {
		total += event.DurationMS
	}
	return total
}

type simulatedProvider struct {
	mu    sync.Mutex
	calls int
}

func (p *simulatedProvider) Invoke(
	ctx context.Context,
	model ModelSpec,
	request RouteRequest,
	scenarioKey string,
) (ProviderResult, error) {
	if err := ctx.Err(); err != nil {
		return ProviderResult{}, err
	}
	p.mu.Lock()
	p.calls++
	call := p.calls
	p.mu.Unlock()

	if scenarioKey == "provider_outage" && call == 1 {
		return ProviderResult{}, errors.New("上游超时（模拟 504）")
	}
	if scenarioKey == "rate_limit" && call == 1 {
		return ProviderResult{}, errors.New("429 rate limit（模拟）")
	}
	return ProviderResult{
		Type:         "plan",
		Model:        model.ID,
		Content:      "已为任务生成受控执行计划：" + request.Task,
		InputTokens:  request.EstimatedInputTokens,
		OutputTokens: max(32, request.EstimatedOutputTokens),
		LatencyMS:    model.LatencyMS,
	}, nil
}

type simulatedTools struct{}

func (simulatedTools) Execute(
	ctx context.Context,
	name string,
	arguments map[string]any,
) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch name {
	case "search_knowledge":
		return map[string]any{
			"ok":      true,
			"summary": "检索到 2 条内部资料，已返回引用而非全文。",
			"data": []map[string]any{
				{"title": "Agent Harness 设计", "source": "kb://harness/17"},
				{"title": "多模型路由策略", "source": "kb://routing/04"},
			},
		}, nil
	case "read_customer":
		return map[string]any{
			"ok":      true,
			"summary": "客户记录读取成功。",
			"data":    map[string]any{"customer_id": arguments["customer_id"], "tier": "enterprise"},
		}, nil
	case "send_email":
		return map[string]any{
			"ok":      true,
			"summary": fmt.Sprintf("邮件已发送到 %v。", arguments["to"]),
			"data":    map[string]any{"message_id": shortID("mail")},
		}, nil
	case "issue_refund":
		return map[string]any{
			"ok":      true,
			"summary": "退款请求已提交。",
			"data":    map[string]any{"refund_id": shortID("refund"), "amount": arguments["amount"]},
		}, nil
	case "export_report":
		return map[string]any{
			"ok":      true,
			"summary": "报告已导出。",
			"data":    map[string]any{"object": "reports/latest.json"},
		}, nil
	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}

func scenarioView(scenario Scenario) ScenarioSummary {
	return ScenarioSummary{
		Key:      scenario.Key,
		Title:    scenario.Title,
		Category: scenario.Category,
		Summary:  scenario.Summary,
		Task:     scenario.Task,
	}
}

func routeView(decision RouteDecision) RouteView {
	return RouteView{
		Selected:   decision.Selected,
		Candidates: decision.Candidates(),
		Rejected:   nonNilRejections(decision.Rejected),
	}
}

func nonNilRejections(values []Rejection) []Rejection {
	if values == nil {
		return []Rejection{}
	}
	return values
}

func countFallbacks(attempts []ModelAttempt) int {
	total := 0
	for _, attempt := range attempts {
		if attempt.Fallback {
			total++
		}
	}
	return total
}

func countBlocked(events []TraceEvent) int {
	total := 0
	for _, event := range events {
		if event.Status == "blocked" {
			total++
		}
	}
	return total
}

func shortID(prefix string) string {
	buffer := make([]byte, 4)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	}
	return prefix + "-" + hex.EncodeToString(buffer)
}
