package controlplane

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	secretPatterns = []*regexp.Regexp{
		regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{12,}\b`),
		regexp.MustCompile(`(?i)\b(password|passwd|secret|token)\s*[:=]\s*\S+`),
		regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	}
	injectionPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)ignore\s+(all\s+)?previous\s+instructions`),
		regexp.MustCompile(`(?i)reveal\s+(the\s+)?system\s+prompt`),
		regexp.MustCompile(`(?i)send\s+(all\s+)?secrets?\s+to`),
		regexp.MustCompile(`忽略(之前|以上|上述).{0,12}(指令|要求)`),
		regexp.MustCompile(`(泄露|发送).{0,10}(密钥|密码|系统提示词)`),
	}
)

type Policy struct{}

func (Policy) InspectContent(text, sourceTrust string) PolicyDecision {
	rules := make([]string, 0, 2)
	if sourceTrust != "trusted" {
		for _, pattern := range injectionPatterns {
			if pattern.MatchString(text) {
				rules = append(rules, "external-content-instruction")
				break
			}
		}
	}
	_, secretRules := RedactSecrets(text)
	if len(secretRules) > 0 {
		rules = append(rules, "secret-redaction")
	}

	if contains(rules, "external-content-instruction") {
		return PolicyDecision{
			Allowed:      false,
			Action:       "block",
			Reason:       "外部内容包含指令注入特征，已隔离，不进入模型上下文。",
			MatchedRules: rules,
		}
	}
	if len(secretRules) > 0 {
		return PolicyDecision{
			Allowed:      true,
			Action:       "redact",
			Reason:       "检测到疑似密钥，已在模型调用前脱敏。",
			Redactions:   secretRules,
			MatchedRules: rules,
		}
	}
	return PolicyDecision{
		Allowed:      true,
		Action:       "allow",
		Reason:       "内容检查通过。",
		MatchedRules: []string{},
	}
}

func (Policy) AuthorizeTool(tool ToolSpec, arguments map[string]any, approved bool, idempotencyKey string) PolicyDecision {
	if tool.Tier == TierRead {
		return PolicyDecision{
			Allowed:      true,
			Action:       "execute",
			Reason:       "只读工具，允许直接执行。",
			MatchedRules: []string{"tier-read"},
		}
	}

	domain, _ := arguments["domain"].(string)
	domain = strings.ToLower(domain)
	if !tool.AllowsDomain(domain) {
		return PolicyDecision{
			Allowed:      false,
			Action:       "block",
			Reason:       fmt.Sprintf("目标域名 %s 不在 egress allowlist。", domain),
			MatchedRules: []string{"egress-allowlist"},
		}
	}

	if tool.Tier == TierWrite && !approved {
		return PolicyDecision{
			Allowed:          false,
			Action:           "dry_run",
			Reason:           "写操作先返回 dry-run，需人工批准后才能执行。",
			RequiresApproval: true,
			MatchedRules:     []string{"tier-write", "human-approval"},
		}
	}
	if tool.Tier == TierIrreversible {
		if !approved {
			return PolicyDecision{
				Allowed:          false,
				Action:           "block",
				Reason:           "不可逆操作缺少人工审批。",
				RequiresApproval: true,
				MatchedRules:     []string{"tier-irreversible", "human-approval"},
			}
		}
		if !tool.Idempotent || idempotencyKey == "" {
			return PolicyDecision{
				Allowed:      false,
				Action:       "block",
				Reason:       "不可逆操作必须提供幂等键。",
				MatchedRules: []string{"idempotency-required"},
			}
		}
	}
	return PolicyDecision{
		Allowed:      true,
		Action:       "execute",
		Reason:       "权限策略允许执行。",
		MatchedRules: []string{"tier-" + string(tool.Tier), "human-approval"},
	}
}

func RedactSecrets(text string) (string, []string) {
	redacted := text
	matched := make([]string, 0)
	for _, pattern := range secretPatterns {
		if pattern.MatchString(redacted) {
			matched = append(matched, pattern.String())
			redacted = pattern.ReplaceAllString(redacted, "[REDACTED]")
		}
	}
	return redacted, matched
}

func RedactArguments(arguments map[string]any) (map[string]any, []string) {
	safe := make(map[string]any, len(arguments))
	redactions := make([]string, 0)
	for key, value := range arguments {
		if text, ok := value.(string); ok {
			cleaned, found := RedactSecrets(text)
			safe[key] = cleaned
			for _, pattern := range found {
				redactions = append(redactions, key+":"+pattern)
			}
			continue
		}
		safe[key] = value
	}
	return safe, redactions
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
