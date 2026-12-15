package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	guardrailapi "github.com/Karlsk/murmur/internal/guardrail/api"
	"github.com/Karlsk/murmur/internal/platform/swarmtypes"
)

func TestEvaluatePolicy_TableDriven(t *testing.T) {
	rule := func(id uint64, pattern, risk, action, regex, reason string, prio int) GuardrailRule {
		r := GuardrailRule{
			ToolPattern: pattern,
			RiskLevel:   risk,
			Action:      action,
			ArgRegex:    regex,
			Reason:      reason,
			Priority:    prio,
			Enabled:     true,
		}
		r.ID = id
		return r
	}

	t.Run("STRICT_READ_ONLY 仅放行明确标注 L0_READ_ONLY 且 allow 的工具", func(t *testing.T) {
		rules := []GuardrailRule{
			rule(1, "display_*", string(swarmtypes.RiskReadOnly), guardrailapi.ActionAllow, "", "只读展示命令", 10),
			rule(2, "set_bgp_*", string(swarmtypes.RiskHighChange), guardrailapi.ActionAllow, "", "配置变更", 20),
		}

		// 1. 派生名 s1__display_bgp_peer 通过裸名 display_bgp_peer 匹配到 L0 + allow → 放行
		res := evaluatePolicy(guardrailapi.SafetyModeStrictReadOnly, rules, []string{"s1__display_bgp_peer", "display_bgp_peer", "net_mcp__display_bgp_peer"}, map[string]any{"vrf": "default"})
		assert.Equal(t, guardrailapi.ActionAllow, res.Action)
		assert.Equal(t, string(swarmtypes.RiskReadOnly), res.RiskLevel)
		require.NotNil(t, res.MatchedRuleID)
		assert.Equal(t, "1", *res.MatchedRuleID)

		// 2. 即使规则写了 allow，但风险级是 L2_HIGH_CHANGE，在 STRICT_READ_ONLY 下仍强拒
		res2 := evaluatePolicy(guardrailapi.SafetyModeStrictReadOnly, rules, []string{"s1__set_bgp_peer", "set_bgp_peer"}, map[string]any{})
		assert.Equal(t, guardrailapi.ActionDeny, res2.Action)
		assert.Contains(t, res2.Reason, "STRICT_READ_ONLY")

		// 3. 未命中任何规则的工具，在 STRICT_READ_ONLY 下默认拒绝
		res3 := evaluatePolicy(guardrailapi.SafetyModeStrictReadOnly, rules, []string{"s1__unknown_tool", "unknown_tool"}, map[string]any{})
		assert.Equal(t, guardrailapi.ActionDeny, res3.Action)
		assert.Contains(t, res3.Reason, "STRICT_READ_ONLY")
	})

	t.Run("逻辑名 <server>__<tool> 与运行时派生名 s{id}__<tool> / wf__<slug> 双匹配及优先级", func(t *testing.T) {
		rules := []GuardrailRule{
			rule(10, "net_mcp__display_*", string(swarmtypes.RiskReadOnly), guardrailapi.ActionAllow, "", "逻辑名匹配", 10),
			rule(20, "wf__*", string(swarmtypes.RiskLowWrite), guardrailapi.ActionAsk, "", "task 工作流需审批", 20),
			rule(30, "*", string(swarmtypes.RiskHighChange), guardrailapi.ActionDeny, "", "兜底拒绝", 100),
		}

		res := evaluatePolicy(guardrailapi.SafetyModeApprovalOnWrite, rules,
			[]string{"s1__display_interface", "display_interface", "net_mcp__display_interface"}, map[string]any{})
		assert.Equal(t, guardrailapi.ActionAllow, res.Action)
		require.NotNil(t, res.MatchedRuleID)
		assert.Equal(t, "10", *res.MatchedRuleID)

		resWF := evaluatePolicy(guardrailapi.SafetyModeApprovalOnWrite, rules, []string{"wf__bgp_check"}, map[string]any{})
		assert.Equal(t, guardrailapi.ActionAsk, resWF.Action)
		require.NotNil(t, resWF.MatchedRuleID)
		assert.Equal(t, "20", *resWF.MatchedRuleID)
	})

	t.Run("arg_regex 参数正则阻断高危参数", func(t *testing.T) {
		rules := []GuardrailRule{
			rule(1, "net_cli*", string(swarmtypes.RiskHighChange), guardrailapi.ActionDeny, `(?i)(reset\s+bgp|undo\s+interface)`, "禁止高危 BGP/接口清除命令", 10),
			rule(2, "net_cli*", string(swarmtypes.RiskReadOnly), guardrailapi.ActionAllow, "", "常规只读命令", 20),
		}

		resBlocked := evaluatePolicy(guardrailapi.SafetyModeApprovalOnWrite, rules, []string{"net_cli_exec"}, map[string]any{"command": "reset bgp all"})
		assert.Equal(t, guardrailapi.ActionDeny, resBlocked.Action)
		assert.Equal(t, "禁止高危 BGP/接口清除命令", resBlocked.Reason)

		resOK := evaluatePolicy(guardrailapi.SafetyModeApprovalOnWrite, rules, []string{"net_cli_exec"}, map[string]any{"command": "display bgp peer"})
		assert.Equal(t, guardrailapi.ActionAllow, resOK.Action)
	})

	t.Run("内置运维防呆兜底：即使无自定义规则也拦截毁灭性网络/系统命令", func(t *testing.T) {
		dangerousCases := []string{
			"undo interface GigabitEthernet0/0/1",
			"reset bgp all",
			"reboot now",
			"shutdown",
			"delete flash:/vrpcfg.zip",
			"format flash:",
			"rm -rf /etc",
		}
		for _, cmd := range dangerousCases {
			res := evaluatePolicy(guardrailapi.SafetyModePermissive, nil, []string{"s1__run_cli", "run_cli"}, map[string]any{"command": cmd})
			assert.Equal(t, guardrailapi.ActionDeny, res.Action, "cmd=%q 须被内置防呆拦截", cmd)
			assert.True(t, res.BuiltinTriggered, "cmd=%q 应标记 builtin_triggered", cmd)
		}
	})

	t.Run("停用规则被跳过", func(t *testing.T) {
		disabled := rule(1, "*", string(swarmtypes.RiskHighChange), guardrailapi.ActionDeny, "", "已停用", 1)
		disabled.Enabled = false
		res := evaluatePolicy(guardrailapi.SafetyModePermissive, []GuardrailRule{disabled}, []string{"s1__ping"}, map[string]any{"host": "10.0.0.1"})
		assert.Equal(t, guardrailapi.ActionAllow, res.Action)
	})
}
