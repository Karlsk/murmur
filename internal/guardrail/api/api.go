// Package api 是 guardrail 模块的契约层（纯包，无实现）：定义 GuardrailService、
// EvidenceService、审批放行 ctx 辅助、请求/响应 Schema、正则保存期校验与哨兵错误。
// 仅依赖 Go 标准库与 internal/platform/{schema,swarmtypes,tool}，零 gin/gorm 依赖。
package api

import (
	"context"

	"github.com/Karlsk/murmur/internal/platform/tool"
)

// GuardrailService 权限组管理、干跑评估与运行时 ToolHook 构造接口（spec 04 §2）。
type GuardrailService interface {
	Create(ctx context.Context, req UpsertPermissionGroupReq) (*PermissionGroupDetailSchema, error)
	List(ctx context.Context, req ListPermissionGroupsReq) (*PermissionGroupListResult, error)
	Get(ctx context.Context, id uint64) (*PermissionGroupDetailSchema, error)
	Update(ctx context.Context, id uint64, req UpsertPermissionGroupReq) (*PermissionGroupDetailSchema, error)
	Delete(ctx context.Context, id uint64) error
	Evaluate(ctx context.Context, req EvaluateReq) (*EvaluateResult, error)
	// BuildToolHook 按运行上下文构造实现 platform/tool.ToolHook 的护栏实例：
	// 前置执行安全模式锁、缺失组 Fail-Closed、规则链双名匹配、内置防呆、审批放行令牌
	// 与 15s 只读幂等缓存；后置自动落盘不可变 tool_evidences 并注入 evidence_id 头部。
	BuildToolHook(scope HookScope) tool.ToolHook
}

// EvidenceService 全局不可变证据查询与防伪引用校验接口（spec 04 §2 & §3.2）。
type EvidenceService interface {
	GetByEvidenceID(ctx context.Context, evidenceID string) (*EvidenceDetailSchema, error)
	// ValidateCitations 核验 evidenceIDs 是否全部属于 runID 且真实存在；
	// 返回缺失或跨 Run 伪造的 evidence_id 切片（全合法返回空非 nil 切片）。
	ValidateCitations(ctx context.Context, runID uint64, evidenceIDs []string) (missing []string, err error)
	ListByRunID(ctx context.Context, runID uint64) ([]EvidenceSummarySchema, error)
	ListByConversationMessage(ctx context.Context, conversationID, messageID uint64) ([]EvidenceSummarySchema, error)
}

// HookScope 标识一次运行期 GuardrailHook 绑定的策略作用域与证据归属元数据。
type HookScope struct {
	PermissionGroupID *uint64
	// SafetyMode 可选会话/运行级安全模式覆盖（如 SwarmRun 的 STRICT_READ_ONLY，只严不松）。
	SafetyMode      string
	RunID           *uint64
	ConversationID  *uint64
	MessageID       *uint64
	ProducerAgentID *uint64
	DeviceID        string
	// SourceType 证据来源（mcp | workflow_tool | edge_agent | sandbox）；空时按工具名自动推导。
	SourceType string
}

type approvedCallIDKey struct{}

// WithApprovedCallID 将 HITL 审批通过的一次性 ToolCall.ID 注入 ctx，
// 使对应单次工具调用在 GuardrailHook.BeforeExecute 中跳过 HookAsk 放行一次。
func WithApprovedCallID(ctx context.Context, callID string) context.Context {
	return context.WithValue(ctx, approvedCallIDKey{}, callID)
}

// ApprovedCallIDFrom 从 ctx 提取已审批的一次性 ToolCall.ID。
func ApprovedCallIDFrom(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(approvedCallIDKey{}).(string)
	return id, ok && id != ""
}
