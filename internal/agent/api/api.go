// Package api 是 agent 模块的契约层（纯包，无实现）：跨模块调用接口、Req/Schema、
// Validate 与哨兵错误。跨模块调用与 HTTP 请求复用同一套接口；实现在 service 包，
// 由组合根注入 handler 与上游模块（chat / workflow）。
package api

import (
	"context"

	"github.com/Karlsk/murmur/internal/platform/swarmtypes"
)

// AgentService 是 agent 模块对外的唯一接口。方法签名固定
// (ctx context.Context, req XxxReq) (*XxxSchema, error)。
type AgentService interface {
	// Create 创建 Agent（含工具绑定，同一事务内落库：agent 行 + agent_tools 行）。
	// 错误：providerapi.ErrModelNotFound（主/备用模型不存在）、
	// ErrToolNotFound（tool_ids 含不存在的工具，FK 兜底）。
	Create(ctx context.Context, req CreateAgentReq) (*AgentSchema, error)

	// Get 详情（含绑定工具 id）。
	// 错误：ErrAgentNotFound。
	Get(ctx context.Context, req GetAgentReq) (*AgentDetailSchema, error)

	// List 偏移分页（id 升序）。
	List(ctx context.Context, req ListAgentsReq) (*AgentListResult, error)

	// Update 整体更新（PUT 语义：全量覆盖，绑定在同一事务内先删后插）。
	// 错误：ErrAgentNotFound、providerapi.ErrModelNotFound、ErrToolNotFound。
	Update(ctx context.Context, req UpdateAgentReq) (*AgentSchema, error)

	// Delete 真删（无软删）：绑定行由 FK CASCADE 清理；有历史会话 → ErrAgentInUse
	// 挡删（可先删会话或改停用）。
	// 错误：ErrAgentNotFound、ErrAgentInUse。
	Delete(ctx context.Context, req DeleteAgentReq) error

	// BindTools 全量替换 Agent 的工具绑定（PUT /agents/{id}/mcp-tools；空数组 =
	// 解绑全部，事务内先删后插）。绑定校验经 mcp api：工具存在且所属 server 启用
	//（server_mgmt_spec.md §5）。
	// 错误：ErrAgentNotFound、ErrToolNotFound（工具不存在）；
	// server 停用为校验错误（400 VALIDATION_FAILED，非哨兵）。
	BindTools(ctx context.Context, req BindToolsReq) (*BindToolsSchema, error)

	// TestRun 单专家隔离试跑（POST /agents/{id}/test）：装配主模型、MCP Server/Tool 并集
	// 与启用技能渐进披露，经升级版 reactloop 执行，严禁写 conversations/messages，
	// 仅落盘 executions 与 agent_test_traces。
	// 错误：ErrAgentNotFound、providerapi.ErrModelNotFound。
	TestRun(ctx context.Context, req TestAgentReq) (*TestAgentResult, error)

	// ListTestTraces 单专家试跑历史列表（游标分页、按 created_at DESC, id DESC，不含 events）。
	// 错误：ErrAgentNotFound、errs.ErrValidationFailed（非法 cursor）。
	ListTestTraces(ctx context.Context, req ListTestTracesReq) (*TestTraceListResult, error)

	// GetTestTrace 单专家试跑详情（含完整 events 时间线，校验 agent_id 归属防越权）。
	// 错误：ErrTestTraceNotFound。
	GetTestTrace(ctx context.Context, req GetTestTraceReq) (*TestTraceDetailSchema, error)

	// GetAgentCard 导出单个 Agent 的标准能力画像（供 internal/swarm 与二期 edge 消费）。
	// 错误：ErrAgentNotFound。
	GetAgentCard(ctx context.Context, id uint64) (*swarmtypes.AgentCard, error)

	// ListAgentCards 批量导出多个 Agent 的标准能力画像（单 SQL 批量查、入参去重、空入参返空切片）。
	ListAgentCards(ctx context.Context, ids []uint64) ([]swarmtypes.AgentCard, error)
}
