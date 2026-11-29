package controlplane

func evaluateAlerts(
	scenario Scenario,
	status string,
	attempts []ModelAttempt,
	toolCalls []ToolCall,
	events []TraceEvent,
	metrics Metrics,
) []Alert {
	alerts := make([]Alert, 0, 3)

	for _, event := range events {
		if event.Phase == "content-security" && event.Status == "blocked" {
			alerts = append(alerts, Alert{
				Code:     "SEC_PROMPT_INJECTION",
				Severity: P0,
				Title:    "检测到外部指令注入",
				Detail:   "不可信内容尝试操纵 Agent 并诱导数据外发，已阻止进入模型上下文。",
				Runbook:  "隔离来源、检查同源文档、审计近期访问记录。",
				Owner:    "security-oncall",
			})
			break
		}
	}

	for _, call := range toolCalls {
		if call.PolicyAction == "block" || call.PolicyAction == "dry_run" {
			alerts = append(alerts, Alert{
				Code:     "AUTH_HIGH_RISK_ACTION",
				Severity: P1,
				Title:    "高风险动作被权限策略拦截",
				Detail:   call.Tool + " 未满足审批或幂等要求。",
				Runbook:  "核对发起人、审批链和幂等键；禁止直接绕过策略重试。",
				Owner:    "agent-platform",
			})
			break
		}
	}

	for _, attempt := range attempts {
		if attempt.Status == "error" {
			alerts = append(alerts, Alert{
				Code:     "MODEL_FALLBACK",
				Severity: P2,
				Title:    "模型调用发生跨供应商降级",
				Detail:   attempt.Model + " 失败，后续候选接管。",
				Runbook:  "查看供应商状态页、对照质量评测，确认降级输出没有退化。",
				Owner:    "model-platform",
			})
			break
		}
	}

	if scenario.Key == "budget_guard" && metrics.CostUSD <= scenario.BudgetUSD {
		alerts = append(alerts, Alert{
			Code:     "COST_ROUTE_APPLIED",
			Severity: P3,
			Title:    "成本路由生效",
			Detail:   "首选高质量模型超过单任务预算，已选择满足能力约束的低成本模型。",
			Runbook:  "周度复盘质量差异；若失败率上升，再调整质量权重。",
			Owner:    "ai-product",
		})
	}

	if status == "failed" {
		alerts = append(alerts, Alert{
			Code:     "RUN_FAILED",
			Severity: P1,
			Title:    "Agent 任务执行失败",
			Detail:   "未产生可接受的最终结果。",
			Runbook:  "使用 trace_id 回放，检查模型、工具和停止条件。",
			Owner:    "agent-platform",
		})
	}
	return alerts
}
