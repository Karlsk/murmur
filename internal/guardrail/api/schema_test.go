package api

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSentinelsAndConstantsPinned(t *testing.T) {
	assert.Equal(t, "GUARDRAIL_BLOCKED", ErrGuardrailBlocked.Error())
	assert.Equal(t, "PERMISSION_GROUP_NOT_FOUND", ErrPermissionGroupNotFound.Error())
	assert.Equal(t, "PERMISSION_GROUP_NAME_CONFLICT", ErrPermissionGroupNameConflict.Error())
	assert.Equal(t, "PERMISSION_GROUP_IN_USE", ErrPermissionGroupInUse.Error())
	assert.Equal(t, "EVIDENCE_NOT_FOUND", ErrEvidenceNotFound.Error())
	assert.Equal(t, "EVIDENCE_CITATION_INVALID", ErrEvidenceCitationInvalid.Error())

	assert.Equal(t, "STRICT_READ_ONLY", SafetyModeStrictReadOnly)
	assert.Equal(t, "APPROVAL_ON_WRITE", SafetyModeApprovalOnWrite)
	assert.Equal(t, "PERMISSIVE", SafetyModePermissive)
	assert.Equal(t, 100, DefaultRulePriority)
	assert.Equal(t, 100, MaxRulesPerGroup)
}

func TestUpsertPermissionGroupReq_Validate(t *testing.T) {
	t.Run("合法权限组与空规则数组通过", func(t *testing.T) {
		r := UpsertPermissionGroupReq{
			Name:       "core-ro",
			SafetyMode: SafetyModeStrictReadOnly,
			Rules:      []GuardrailRuleReq{},
		}
		assert.NoError(t, r.Validate())
	})

	t.Run("带合法正则规则通过", func(t *testing.T) {
		r := UpsertPermissionGroupReq{
			Name:       "net-ops",
			SafetyMode: SafetyModeApprovalOnWrite,
			Rules: []GuardrailRuleReq{
				{
					ToolPattern: "s1__display_*",
					RiskLevel:   "L0_READ_ONLY",
					Action:      "allow",
					ArgRegex:    `^\{.*"vrf":"default".*\}$`,
					Priority:    10,
				},
			},
		}
		assert.NoError(t, r.Validate())
	})

	t.Run("非法 arg_regex 保存期即时拒绝", func(t *testing.T) {
		r := UpsertPermissionGroupReq{
			Name:       "bad-regex",
			SafetyMode: SafetyModeStrictReadOnly,
			Rules: []GuardrailRuleReq{
				{
					ToolPattern: "*",
					RiskLevel:   "L2_HIGH_CHANGE",
					Action:      "deny",
					ArgRegex:    "[unclosed(",
				},
			},
		}
		assert.ErrorContains(t, r.Validate(), "arg_regex")
	})

	t.Run("非法 safety_mode / risk_level / action / priority 均被拒", func(t *testing.T) {
		assert.ErrorContains(t, UpsertPermissionGroupReq{
			Name: "g", SafetyMode: "UNKNOWN", Rules: []GuardrailRuleReq{},
		}.Validate(), "safety_mode")

		assert.ErrorContains(t, UpsertPermissionGroupReq{
			Name: "g", SafetyMode: SafetyModeStrictReadOnly,
			Rules: []GuardrailRuleReq{{ToolPattern: "*", RiskLevel: "L9", Action: "deny"}},
		}.Validate(), "risk_level")

		assert.ErrorContains(t, UpsertPermissionGroupReq{
			Name: "g", SafetyMode: SafetyModeStrictReadOnly,
			Rules: []GuardrailRuleReq{{ToolPattern: "*", RiskLevel: "L0_READ_ONLY", Action: "drop"}},
		}.Validate(), "action")

		assert.ErrorContains(t, UpsertPermissionGroupReq{
			Name: "g", SafetyMode: SafetyModeStrictReadOnly,
			Rules: []GuardrailRuleReq{{ToolPattern: "*", RiskLevel: "L0_READ_ONLY", Action: "allow", Priority: 10001}},
		}.Validate(), "priority")
	})

	t.Run("rules 超 100 条被拒", func(t *testing.T) {
		rules := make([]GuardrailRuleReq, MaxRulesPerGroup+1)
		for i := range rules {
			rules[i] = GuardrailRuleReq{ToolPattern: "t", RiskLevel: "L0_READ_ONLY", Action: "allow"}
		}
		assert.ErrorContains(t, UpsertPermissionGroupReq{
			Name: "too-many", SafetyMode: SafetyModePermissive, Rules: rules,
		}.Validate(), "rules")
	})
}

func TestEvaluateAndGetEvidenceReq_Validate(t *testing.T) {
	assert.NoError(t, EvaluateReq{GroupID: 1, ToolName: "s1__show_bgp"}.Validate())
	assert.ErrorContains(t, EvaluateReq{ToolName: "s1__show_bgp"}.Validate(), "group_id")
	assert.ErrorContains(t, EvaluateReq{GroupID: 1, ToolName: "   "}.Validate(), "tool_name")

	assert.NoError(t, GetEvidenceReq{EvidenceID: "ev_01JXYZ"}.Validate())
	assert.ErrorContains(t, GetEvidenceReq{EvidenceID: "   "}.Validate(), "evidence_id")
}

func TestApprovedCallIDContext(t *testing.T) {
	ctx := context.Background()
	_, ok := ApprovedCallIDFrom(ctx)
	assert.False(t, ok)

	ctx = WithApprovedCallID(ctx, "call-42")
	id, ok := ApprovedCallIDFrom(ctx)
	assert.True(t, ok)
	assert.Equal(t, "call-42", id)
}
