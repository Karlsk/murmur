package tool

import "context"

// HookAction 表示工具执行前拦截器的三态决策动作（swarm-phase1 spec 01 §3.1 冻结）。
type HookAction string

const (
	// HookAllow 允许工具继续执行（传递更新后的 ctx 至下一拦截器与目标工具）。
	HookAllow HookAction = "allow"
	// HookAsk 触发非阻塞审批挂起（由 reactloop 立即中止未执行调用并返回 WaitingApproval）。
	HookAsk HookAction = "ask"
	// HookDeny 拒绝执行，作为 IsError observation 喂回 LLM 自纠错。
	HookDeny HookAction = "deny"
)

// HookDecision 是 ToolHook.BeforeExecute 返回的结构化策略决策。
type HookDecision struct {
	Action    HookAction
	Reason    string
	RiskLevel string
	RuleID    uint64
	// CachedResult 非 nil 且 Action == HookAllow 时表示只读缓存命中：
	// reactloop 跳过 reg.Invoke，但仍逆序调用已通过 Hook 的 AfterExecute（落盘 Evidence 与注入头部）。
	CachedResult *ToolResult
}

// ToolHook 定义工具执行前/后双向拦截协议（洋葱模型：BeforeExecute 正序、AfterExecute 逆序）。
// 仅依赖标准库 context，供 platform/reactloop、guardrail 与上层编排消费。
type ToolHook interface {
	BeforeExecute(ctx context.Context, call ToolCall, args map[string]any) (context.Context, HookDecision, error)
	AfterExecute(ctx context.Context, call ToolCall, args map[string]any, res ToolResult) ToolResult
}
