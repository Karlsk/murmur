package api

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Karlsk/murmur/internal/platform/schema"
	"github.com/Karlsk/murmur/internal/platform/swarmtypes"
)

// 安全模式、动作与校验常量（与 migrations 00025 CHECK / api_contract §2.2 对齐）。
const (
	SafetyModeStrictReadOnly  = "STRICT_READ_ONLY"
	SafetyModeApprovalOnWrite = "APPROVAL_ON_WRITE"
	SafetyModePermissive      = "PERMISSIVE"

	ActionAllow = "allow"
	ActionAsk   = "ask"
	ActionDeny  = "deny"

	SourceTypeMCP          = "mcp"
	SourceTypeWorkflowTool = "workflow_tool"
	SourceTypeEdgeAgent    = "edge_agent"
	SourceTypeSandbox      = "sandbox"

	MaxGroupNameLen     = 64
	MaxDescriptionLen   = 512
	MaxRulesPerGroup    = 100
	MaxToolPatternLen   = 128
	MaxArgRegexLen      = 512
	MaxReasonLen        = 256
	PriorityMin         = 1
	PriorityMax         = 10000
	DefaultRulePriority = 100
)

// ---- 响应 Schema ----

// PermissionGroupSchema 权限组基础响应。
type PermissionGroupSchema struct {
	schema.BaseSchema        // id 字符串化 + created_at / updated_at
	Name              string `json:"name"`
	Description       string `json:"description"`
	SafetyMode        string `json:"safety_mode"`
	CreatedBy         string `json:"created_by"`
}

// PermissionGroupListItem 权限组列表项（附当页批量聚合 rule_count）。
type PermissionGroupListItem struct {
	PermissionGroupSchema
	RuleCount int64 `json:"rule_count"`
}

// PermissionGroupListResult 权限组偏移分页结果；Items 恒非 nil。
type PermissionGroupListResult struct {
	Items    []PermissionGroupListItem `json:"items"`
	Page     int                       `json:"page"`
	PageSize int                       `json:"page_size"`
	Total    int64                     `json:"total"`
}

// GuardrailRuleSchema 单条护栏规则响应。
type GuardrailRuleSchema struct {
	schema.BaseSchema        // id 字符串化 + created_at / updated_at
	PermissionGroupID string `json:"permission_group_id"`
	ToolPattern       string `json:"tool_pattern"`
	RiskLevel         string `json:"risk_level"`
	Action            string `json:"action"`
	ArgRegex          string `json:"arg_regex"`
	Reason            string `json:"reason"`
	Priority          int    `json:"priority"`
	Enabled           bool   `json:"enabled"`
}

// PermissionGroupDetailSchema 权限组详情（含按 priority ASC, id ASC 排序的规则链）。
type PermissionGroupDetailSchema struct {
	PermissionGroupSchema
	Rules []GuardrailRuleSchema `json:"rules"`
}

// EvaluateResult 干跑测试护栏评估结果（POST /permission-groups/:id/evaluate）。
type EvaluateResult struct {
	Action           string   `json:"action"`                      // allow | ask | deny
	RiskLevel        string   `json:"risk_level"`                  // L0_READ_ONLY | L1_LOW_WRITE | L2_HIGH_CHANGE
	Reason           string   `json:"reason"`                      // 拦截/审批/放行原因
	MatchedRuleID    *string  `json:"matched_rule_id,omitempty"`   // 命中自定义规则时的字符串化 id
	MatchedPattern   string   `json:"matched_pattern,omitempty"`   // 命中的 tool_pattern 或内置模式
	BuiltinTriggered bool     `json:"builtin_triggered,omitempty"` // 是否由内置运维高危防呆触发
	CandidateNames   []string `json:"candidate_names"`             // 实际参与双匹配的候选工具名集合
}

// EvidenceSummarySchema 不可变证据摘要（供列表与对话轨迹聚合使用，不含巨型 raw_content）。
type EvidenceSummarySchema struct {
	ID              string         `json:"id"`
	EvidenceID      string         `json:"evidence_id"`
	RunID           *string        `json:"run_id,omitempty"`
	ConversationID  *string        `json:"conversation_id,omitempty"`
	MessageID       *string        `json:"message_id,omitempty"`
	ProducerAgentID *string        `json:"producer_agent_id,omitempty"`
	DeviceID        string         `json:"device_id,omitempty"`
	SourceType      string         `json:"source_type"`
	SourceTool      string         `json:"source_tool"`
	ArgsJSON        map[string]any `json:"args_json"`
	Summary         string         `json:"summary"`
	RawTruncated    bool           `json:"raw_truncated"`
	RawSHA256       string         `json:"raw_sha256"`
	IsError         bool           `json:"is_error"`
	BlockedReason   string         `json:"blocked_reason,omitempty"`
	DurationMs      int            `json:"duration_ms"`
	CollectedAt     time.Time      `json:"collected_at"`
}

// EvidenceDetailSchema 不可变证据详情（GET /api/v1/evidences/:evidenceId，含 raw_content）。
type EvidenceDetailSchema struct {
	EvidenceSummarySchema
	RawContent string `json:"raw_content"`
}

// ---- 请求 Req ----

// UpsertPermissionGroupReq 创建/更新权限组请求（api_contract §2.2 冻结）。
type UpsertPermissionGroupReq struct {
	Name        string             `json:"name" binding:"required,min=1,max=64"`
	Description string             `json:"description" binding:"omitempty,max=512"`
	SafetyMode  string             `json:"safety_mode" binding:"required,oneof=STRICT_READ_ONLY APPROVAL_ON_WRITE PERMISSIVE"`
	Rules       []GuardrailRuleReq `json:"rules" binding:"required,max=100,dive"`
}

// GuardrailRuleReq 内嵌单条规则请求（api_contract §2.2 冻结）。
type GuardrailRuleReq struct {
	ToolPattern string `json:"tool_pattern" binding:"required,max=128"`
	RiskLevel   string `json:"risk_level" binding:"required,oneof=L0_READ_ONLY L1_LOW_WRITE L2_HIGH_CHANGE"`
	Action      string `json:"action" binding:"required,oneof=allow ask deny"`
	ArgRegex    string `json:"arg_regex" binding:"omitempty,max=512"`
	Reason      string `json:"reason" binding:"omitempty,max=256"`
	Priority    int    `json:"priority" binding:"omitempty,min=1,max=10000"`
	Enabled     *bool  `json:"enabled"`
}

// Validate 校验权限组字段及每条规则的枚举、长度与 arg_regex 编译合法性（非法正则保存期即 400 拒）。
func (r UpsertPermissionGroupReq) Validate() error {
	nameLen := utf8.RuneCountInString(strings.TrimSpace(r.Name))
	if nameLen == 0 || utf8.RuneCountInString(r.Name) > MaxGroupNameLen {
		return fmt.Errorf("name 长度须在 1~%d 之间且非空", MaxGroupNameLen)
	}
	if utf8.RuneCountInString(r.Description) > MaxDescriptionLen {
		return fmt.Errorf("description 长度不能超过 %d", MaxDescriptionLen)
	}
	if !IsValidSafetyMode(r.SafetyMode) {
		return fmt.Errorf("safety_mode 须为 STRICT_READ_ONLY / APPROVAL_ON_WRITE / PERMISSIVE")
	}
	if r.Rules == nil {
		return fmt.Errorf("rules 必填（可传空数组 []）")
	}
	if len(r.Rules) > MaxRulesPerGroup {
		return fmt.Errorf("rules 数量不能超过 %d 条", MaxRulesPerGroup)
	}
	for i, rule := range r.Rules {
		if err := rule.Validate(); err != nil {
			return fmt.Errorf("rules[%d]: %w", i, err)
		}
	}
	return nil
}

// Validate 校验单条规则字段与 arg_regex 正则编译合法性。
func (r GuardrailRuleReq) Validate() error {
	pat := strings.TrimSpace(r.ToolPattern)
	if pat == "" || utf8.RuneCountInString(r.ToolPattern) > MaxToolPatternLen {
		return fmt.Errorf("tool_pattern 长度须在 1~%d 之间", MaxToolPatternLen)
	}
	if !IsValidRiskLevel(r.RiskLevel) {
		return fmt.Errorf("risk_level 须为 L0_READ_ONLY / L1_LOW_WRITE / L2_HIGH_CHANGE")
	}
	if !IsValidAction(r.Action) {
		return fmt.Errorf("action 须为 allow / ask / deny")
	}
	if utf8.RuneCountInString(r.ArgRegex) > MaxArgRegexLen {
		return fmt.Errorf("arg_regex 长度不能超过 %d", MaxArgRegexLen)
	}
	if r.ArgRegex != "" {
		if _, err := regexp.Compile(r.ArgRegex); err != nil {
			return fmt.Errorf("arg_regex 正则语法非法: %w", err)
		}
	}
	if utf8.RuneCountInString(r.Reason) > MaxReasonLen {
		return fmt.Errorf("reason 长度不能超过 %d", MaxReasonLen)
	}
	if r.Priority != 0 && (r.Priority < PriorityMin || r.Priority > PriorityMax) {
		return fmt.Errorf("priority 须在 %d~%d 之间", PriorityMin, PriorityMax)
	}
	return nil
}

// GetPermissionGroupReq / DeletePermissionGroupReq 路径 id 绑定。
type GetPermissionGroupReq struct {
	ID uint64 `uri:"id" binding:"required"`
}

func (r GetPermissionGroupReq) Validate() error { return nil }

// ListPermissionGroupsReq 权限组偏移分页列表请求。
type ListPermissionGroupsReq struct {
	Page     int `form:"page" binding:"omitempty,min=1"`
	PageSize int `form:"page_size" binding:"omitempty,min=1,max=100"`
}

func (r ListPermissionGroupsReq) Validate() error { return nil }

// EvaluateReq 干跑测试护栏评估请求（POST /permission-groups/:id/evaluate）。
type EvaluateReq struct {
	GroupID  uint64         `json:"-"`
	ToolName string         `json:"tool_name" binding:"required,min=1,max=128"`
	Args     map[string]any `json:"args"`
}

func (r EvaluateReq) Validate() error {
	if r.GroupID == 0 {
		return fmt.Errorf("group_id 必填")
	}
	if strings.TrimSpace(r.ToolName) == "" || utf8.RuneCountInString(r.ToolName) > MaxToolPatternLen {
		return fmt.Errorf("tool_name 长度须在 1~%d 之间", MaxToolPatternLen)
	}
	return nil
}

// GetEvidenceReq 按 evidence_id 查询原始证据请求。
type GetEvidenceReq struct {
	EvidenceID string `uri:"evidenceId" binding:"required,min=1,max=64"`
}

func (r GetEvidenceReq) Validate() error {
	if strings.TrimSpace(r.EvidenceID) == "" || len(r.EvidenceID) > 64 {
		return fmt.Errorf("evidence_id 必填且不超过 64 字符")
	}
	return nil
}

// IsValidSafetyMode 判断 safety_mode 枚举是否合法。
func IsValidSafetyMode(mode string) bool {
	switch mode {
	case SafetyModeStrictReadOnly, SafetyModeApprovalOnWrite, SafetyModePermissive:
		return true
	default:
		return false
	}
}

// IsValidRiskLevel 判断 risk_level 枚举是否合法。
func IsValidRiskLevel(level string) bool {
	switch swarmtypes.RiskLevel(level) {
	case swarmtypes.RiskReadOnly, swarmtypes.RiskLowWrite, swarmtypes.RiskHighChange:
		return true
	default:
		return false
	}
}

// IsValidAction 判断 action 枚举是否合法。
func IsValidAction(action string) bool {
	switch action {
	case ActionAllow, ActionAsk, ActionDeny:
		return true
	default:
		return false
	}
}
