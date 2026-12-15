package service

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	guardrailapi "github.com/Karlsk/murmur/internal/guardrail/api"
	"github.com/Karlsk/murmur/internal/platform/swarmtypes"
)

// builtinDangerRule 内置运维防呆高危参数规则（借鉴 harness9 danger_hook.go + 网络运维高危模板）。
type builtinDangerRule struct {
	name    string
	pattern *regexp.Regexp
	reason  string
}

var builtinDangerRules = []builtinDangerRule{
	{
		name:    "builtin:net_undo",
		pattern: regexp.MustCompile(`(?i)\bundo\s+[a-z0-9_/-]+`),
		reason:  "内置防呆拦截：禁止执行网络设备 undo 删除/回退配置命令",
	},
	{
		name:    "builtin:net_reset_bgp",
		pattern: regexp.MustCompile(`(?i)\breset\s+bgp\b`),
		reason:  "内置防呆拦截：禁止执行 reset bgp 会话复位命令",
	},
	{
		name:    "builtin:reboot",
		pattern: regexp.MustCompile(`(?i)\b(reboot|reload)\b`),
		reason:  "内置防呆拦截：禁止执行设备重启命令（reboot/reload）",
	},
	{
		name:    "builtin:shutdown",
		pattern: regexp.MustCompile(`(?i)\bshutdown\b`),
		reason:  "内置防呆拦截：禁止执行接口/设备 shutdown 关机命令",
	},
	{
		name:    "builtin:delete_format",
		pattern: regexp.MustCompile(`(?i)\b(delete\s+(?:/unreserved\s+)?\S+|format\s+\S+)`),
		reason:  "内置防呆拦截：禁止执行存储删除或格式化命令（delete/format）",
	},
	{
		name:    "builtin:shell_destructive",
		pattern: regexp.MustCompile(`(?i)(rm\s+-[a-z]*r[a-z]*f|rm\s+-r\s+/|\|\s*(ba)?sh\b|dd\s+if=|>\s*/dev/|:\(\)\{\s*:\|:)`),
		reason:  "内置防呆拦截：检测到破坏性 Shell 命令模式",
	},
}

// derivedMCPNamePattern 解析本仓 toolsource.go 冻结派生调用名 s{serverID}__{toolName}。
var derivedMCPNamePattern = regexp.MustCompile(`^s(\d+)__(.+)$`)

// parseDerivedMCPName 若 callName 符合 s{serverID}__{toolName}，返回 (serverID, rawToolName, true)。
func parseDerivedMCPName(callName string) (uint64, string, bool) {
	m := derivedMCPNamePattern.FindStringSubmatch(callName)
	if len(m) != 3 {
		return 0, "", false
	}
	id, err := strconv.ParseUint(m[1], 10, 64)
	if err != nil || id == 0 {
		return 0, "", false
	}
	return id, m[2], true
}

// canonicalArgsJSON 将参数 map 序列化为键序稳定的规范 JSON 字符串（nil/空归一 "{}"），
// 同时供 arg_regex 匹配与 Redis 15s 只读缓存 key 哈希复用。
func canonicalArgsJSON(args map[string]any) string {
	if len(args) == 0 {
		return "{}"
	}
	b, err := json.Marshal(args)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// matchToolPattern 判断 pattern（支持 * 通配，大小写不敏感）是否匹配任意候选工具名。
func matchToolPattern(pattern string, candidates []string) bool {
	p := strings.ToLower(strings.TrimSpace(pattern))
	if p == "" {
		return false
	}
	for _, c := range candidates {
		cl := strings.ToLower(strings.TrimSpace(c))
		if cl == "" {
			continue
		}
		if p == "*" || p == cl {
			return true
		}
		if matchWildcard(p, cl) {
			return true
		}
	}
	return false
}

// matchWildcard 支持多段 * 通配符匹配（不受 path.Match 斜杠限制）。
func matchWildcard(pattern, s string) bool {
	if !strings.Contains(pattern, "*") {
		return pattern == s
	}
	if !strings.Contains(s, "/") && !strings.Contains(pattern, "/") {
		if ok, err := path.Match(pattern, s); err == nil {
			return ok
		}
	}
	parts := strings.Split(pattern, "*")
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	rem := s[len(parts[0]):]
	for i := 1; i < len(parts)-1; i++ {
		idx := strings.Index(rem, parts[i])
		if idx < 0 {
			return false
		}
		rem = rem[idx+len(parts[i]):]
	}
	return strings.HasSuffix(rem, parts[len(parts)-1])
}

// matchArgRegex 匹配规则的 arg_regex（空串表示匹配任意参数；非法正则按 Fail-Closed 视为命中拦截，仅防御历史脏数据）。
func matchArgRegex(argRegex, canonicalArgs string) (matched bool, badRegex error) {
	if argRegex == "" {
		return true, nil
	}
	re, err := regexp.Compile(argRegex)
	if err != nil {
		return false, err
	}
	return re.MatchString(canonicalArgs), nil
}

// matchBuiltinDanger 检查规范化参数字符串是否命中内置运维高危命令防呆模式。
func matchBuiltinDanger(canonicalArgs string) (builtinDangerRule, bool) {
	if canonicalArgs == "" || canonicalArgs == "{}" {
		return builtinDangerRule{}, false
	}
	for _, dr := range builtinDangerRules {
		if dr.pattern.MatchString(canonicalArgs) {
			return dr, true
		}
	}
	return builtinDangerRule{}, false
}

// evaluatePolicy 按 spec 04 §3.1 确定性顺序执行护栏策略评估（纯函数，无 IO）：
//  1. 按 rules 既有顺序（priority ASC, id ASC）查找首条启用且 (tool_pattern ∧ arg_regex) 均命中的规则；
//  2. 若处于 STRICT_READ_ONLY：任何未命中规则、或命中规则的 risk_level != L0_READ_ONLY、或 action != allow，一律拒绝；
//  3. 检查内置运维高危参数防呆：即使未配置自定义规则（或处于 PERMISSIVE），命中毁灭性命令即拒绝；
//  4. 无自定义规则命中且未触发内置防呆时，按安全模式兜底：
//     - STRICT_READ_ONLY → deny
//     - APPROVAL_ON_WRITE → ask（默认需审批）
//     - PERMISSIVE / 空 → allow
func evaluatePolicy(safetyMode string, rules []GuardrailRule, candidates []string, args map[string]any) guardrailapi.EvaluateResult {
	canonArgs := canonicalArgsJSON(args)
	out := guardrailapi.EvaluateResult{
		CandidateNames: append([]string(nil), candidates...),
	}

	var (
		matchedRule *GuardrailRule
	)
	for i := range rules {
		r := &rules[i]
		if !r.Enabled {
			continue
		}
		if !matchToolPattern(r.ToolPattern, candidates) {
			continue
		}
		ok, err := matchArgRegex(r.ArgRegex, canonArgs)
		if err != nil {
			// 库中历史脏正则 Fail-Closed 拦截
			rid := strconv.FormatUint(r.ID, 10)
			out.Action = guardrailapi.ActionDeny
			out.RiskLevel = r.RiskLevel
			out.MatchedRuleID = &rid
			out.MatchedPattern = r.ToolPattern
			out.Reason = fmt.Sprintf("护栏规则 #%d 正则编译失败（Fail-Closed）: %v", r.ID, err)
			return out
		}
		if ok {
			matchedRule = r
			break
		}
	}

	// 内置运维高危参数兜底检查：若命中毁灭性命令，优先于放行决策生效（自定义 deny 保留自定义原因）。
	if danger, hit := matchBuiltinDanger(canonArgs); hit {
		if matchedRule != nil && matchedRule.Action == guardrailapi.ActionDeny {
			rid := strconv.FormatUint(matchedRule.ID, 10)
			out.Action = guardrailapi.ActionDeny
			out.RiskLevel = matchedRule.RiskLevel
			out.MatchedRuleID = &rid
			out.MatchedPattern = matchedRule.ToolPattern
			out.Reason = matchedRule.Reason
			if out.Reason == "" {
				out.Reason = fmt.Sprintf("命中拒绝规则 %s", matchedRule.ToolPattern)
			}
			return out
		}
		out.Action = guardrailapi.ActionDeny
		out.RiskLevel = string(swarmtypes.RiskHighChange)
		out.MatchedPattern = danger.name
		out.BuiltinTriggered = true
		out.Reason = danger.reason
		return out
	}

	if matchedRule != nil {
		rid := strconv.FormatUint(matchedRule.ID, 10)
		out.MatchedRuleID = &rid
		out.MatchedPattern = matchedRule.ToolPattern
		out.RiskLevel = matchedRule.RiskLevel
		out.Reason = matchedRule.Reason

		// STRICT_READ_ONLY 硬锁：非 L0_READ_ONLY 一律强制拒绝（即使规则误配为 allow/ask）。
		if safetyMode == guardrailapi.SafetyModeStrictReadOnly && matchedRule.RiskLevel != string(swarmtypes.RiskReadOnly) {
			out.Action = guardrailapi.ActionDeny
			out.Reason = "STRICT_READ_ONLY 模式下禁止非只读工具"
			return out
		}

		out.Action = matchedRule.Action
		if out.Reason == "" {
			switch out.Action {
			case guardrailapi.ActionDeny:
				out.Reason = fmt.Sprintf("命中拒绝规则 %s", matchedRule.ToolPattern)
			case guardrailapi.ActionAsk:
				out.Reason = fmt.Sprintf("命中审批规则 %s，需人工确认", matchedRule.ToolPattern)
			default:
				out.Reason = fmt.Sprintf("命中放行规则 %s", matchedRule.ToolPattern)
			}
		}
		return out
	}

	// 未命中任何自定义规则时的安全模式兜底：
	switch safetyMode {
	case guardrailapi.SafetyModeStrictReadOnly:
		out.Action = guardrailapi.ActionDeny
		out.RiskLevel = string(swarmtypes.RiskLowWrite)
		out.Reason = "STRICT_READ_ONLY 模式下禁止非只读工具"
	case guardrailapi.SafetyModeApprovalOnWrite:
		out.Action = guardrailapi.ActionAsk
		out.RiskLevel = string(swarmtypes.RiskLowWrite)
		out.Reason = "APPROVAL_ON_WRITE 模式下未标注只读的工具需人工审批"
	default:
		out.Action = guardrailapi.ActionAllow
		// 未命中任何规则时不视作已证明只读，避免 PERMISSIVE/无组模式下的写工具误进 15s 只读缓存。
		out.RiskLevel = string(swarmtypes.RiskLowWrite)
		out.Reason = "默认放行"
	}
	return out
}

// stricterSafetyMode 合并组级与会话/运行级安全模式，遵循“只严不松”原则：
// STRICT_READ_ONLY > APPROVAL_ON_WRITE > PERMISSIVE > ""。
func stricterSafetyMode(a, b string) string {
	rank := func(m string) int {
		switch m {
		case guardrailapi.SafetyModeStrictReadOnly:
			return 3
		case guardrailapi.SafetyModeApprovalOnWrite:
			return 2
		case guardrailapi.SafetyModePermissive:
			return 1
		default:
			return 0
		}
	}
	if rank(b) > rank(a) {
		return b
	}
	return a
}
