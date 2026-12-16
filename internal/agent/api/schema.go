package api

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Karlsk/murmur/internal/platform/schema"
	"github.com/Karlsk/murmur/internal/platform/swarmtypes"
)

// 本文件是 agent 模块的请求 / 响应契约：binding tag 管字段格式，Validate() 管跨字段规则。
// ID 约定：请求侧 FK 用数字（前端把字符串 id 转 Number 后提交），响应侧一律字符串
// （JS 2^53 精度保护，接口规范《字段命名与类型》）。

// ---- 响应 Schema ----

// AgentSchema Agent 响应（创建 / 更新）。不含绑定工具——tool_ids 需要逐行
// 查询（N+1），绑定明细走 Get 详情（AgentDetailSchema）。
type AgentSchema struct {
	schema.BaseSchema         // id 字符串化 + created_at / updated_at
	Name              string  `json:"name"`
	Description       string  `json:"description"`
	ModelID           string  `json:"model_id"`          // 主模型（字符串化外键）
	FallbackModelID   *string `json:"fallback_model_id"` // null=未设置（一期配置位不启用）
	SystemPrompt      string  `json:"system_prompt"`
	Temperature       float64 `json:"temperature"`
	MaxOutputTokens   *int64  `json:"max_output_tokens"` // null=跟随模型默认
	MaxContextTurns   int     `json:"max_context_turns"` // 多轮对话携带的最大历史轮数
	Enabled           bool    `json:"enabled"`           // false=停用（保留配置，新会话被拒）
	// RAGTopK / RAGMinSimilarity RAG 检索注入参数（chat buildSystemPrompt 读此值）。
	RAGTopK          int     `json:"rag_top_k"`
	RAGMinSimilarity float64 `json:"rag_min_similarity"`
	// WorkflowID 绑定的工作流（null=未绑定，字符串化外键）。
	WorkflowID *string `json:"workflow_id"`
	// 一等公民专家扩展字段（swarm-phase1 spec 03 / 00024）：
	Role              string            `json:"role"`                // coordinator | specialist | reviewer | edge_device
	RuntimeKind       string            `json:"runtime_kind"`        // local_react | workflow_backed | remote_edge
	WhenToUse         string            `json:"when_to_use"`         // 专长边界与触发说明
	MaxRounds         int               `json:"max_rounds"`          // ReAct 工具调用轮数上限（1~32）
	PermissionGroupID *string           `json:"permission_group_id"` // null=未绑定权限组（外键由 00025 补加）
	Labels            map[string]string `json:"labels"`              // 标签键值对（非 nil，空为 {}）
}

// AgentListItem 列表项：AgentSchema + 当页批量现读的聚合列（模型展示名 / 绑定工具数，
// service List 聚合，防 N+1——provider 模块踩坑 #3 先例）。
// ModelName 为空串表示悬空引用（模型已被删），前端 fallback 显示 model_id。
type AgentListItem struct {
	AgentSchema
	ModelName      string `json:"model_name"`       // 关联模型展示名（悬空引用为 ""）
	ToolCount      int64  `json:"tool_count"`       // 绑定 MCP 工具数
	KBCount        int64  `json:"kb_count"`         // 绑定知识库数（chat 检索注入的召回范围）
	SkillCount     int64  `json:"skill_count"`      // 绑定运维技能数（agent_skills）
	MCPServerCount int64  `json:"mcp_server_count"` // 绑定 MCP Server 整服数（agent_mcp_servers）
}

// AgentDetailSchema Agent 详情：AgentSchema + 绑定工具 / 知识库 / Server / 技能 id 列表。
// 嵌入字段 JSON 展平；全部绑定切片由 service 保证非 nil（空绑定返 []，不返 null，
// 接口规范《空值约定》）。
type AgentDetailSchema struct {
	AgentSchema
	ToolIDs          []string `json:"tool_ids"`           // 绑定的 mcp_tools.id（字符串化）
	KnowledgeBaseIDs []string `json:"knowledge_base_ids"` // 绑定的 knowledge_bases.id（字符串化）
	MCPServerIDs     []string `json:"mcp_server_ids"`     // 绑定的 mcp_servers.id（字符串化）
	SkillIDs         []string `json:"skill_ids"`          // 绑定的 skills.id（字符串化）
	WorkflowToolIDs  []string `json:"workflow_tool_ids"`  // 绑定的 task 型 workflows.id（字符串化，spec 05）
}

// AgentListResult Agent 偏移分页结果。agents 是极小配置表，按接口规范走偏移分页
// （keyset 强制规则的例外表）；Items 由 service 保证非 nil。
type AgentListResult struct {
	Items    []AgentListItem `json:"items"`
	Page     int             `json:"page"`
	PageSize int             `json:"page_size"`
	Total    int64           `json:"total"`
}

// ---- 请求 Req ----

// TemperatureBounds 与 maxToolBindings 是应用层校验常量（与 DB CHECK 对齐 / 防提示词膨胀），
// 钉住测试防漂移。
const (
	// TemperatureMin / TemperatureMax 与 migrations 00004 的
	// CHECK (temperature BETWEEN 0 AND 2) 对齐。
	TemperatureMin = 0.0
	TemperatureMax = 2.0
	// DefaultTemperature 创建/更新未传 temperature 时的缺省（与 DB DEFAULT 0.7 对齐）。
	DefaultTemperature = 0.7
	// MaxContextTurnsMin / MaxContextTurnsMax 与 migrations 00009 的
	// CHECK 一致性约定对齐（1-100 轮）；DefaultMaxContextTurns 未传时的缺省
	// （与 DB DEFAULT 10 对齐）。
	MaxContextTurnsMin     = 1
	MaxContextTurnsMax     = 100
	DefaultMaxContextTurns = 10
	// MaxToolBindings 单 Agent 绑定精细工具数上限（swarm-phase1 spec 03 从 10 放宽至 64；
	// binding tag max=64 与本常量对齐）。
	MaxToolBindings = 64
	// MaxMCPServerBindings 单 Agent 绑定 MCP Server 整服上限（binding tag max=32 与本常量对齐）。
	MaxMCPServerBindings = 32
	// MaxSkillBindings 单 Agent 绑定运维技能上限（binding tag max=32 与本常量对齐）。
	MaxSkillBindings = 32
	// MaxWorkflowToolBindings 单 Agent 绑定 task 型工作流虚拟工具上限（binding tag max=32 与本常量对齐，spec 05）。
	MaxWorkflowToolBindings = 32
	// MaxWhenToUseLen when_to_use 专长说明最大字符数。
	MaxWhenToUseLen = 2000
	// MaxTestPromptLen 单专家试跑输入 prompt 最大字符数（api_contract §2.1）。
	MaxTestPromptLen = 16000
	// MaxRoundsMin / MaxRoundsMax / DefaultMaxRounds 与 00024 CHECK (max_rounds BETWEEN 1 AND 32) 对齐。
	MaxRoundsMin     = 1
	MaxRoundsMax     = 32
	DefaultMaxRounds = 8
	// DefaultRole / DefaultRuntimeKind 与 00024 列 DEFAULT 对齐（旧版请求缺省值）。
	DefaultRole        = string(swarmtypes.RoleSpecialist)
	DefaultRuntimeKind = string(swarmtypes.RuntimeLocalReact)
	// MaxKBBindings 单 Agent 绑定知识库数上限 = ragapi.MaxRetrieveKBs：检索一次最多
	// 10 个 KB，绑超则 chat 注入的 Retrieve 必撞 kb_ids 上限、运行期才爆——绑定期挡
	//（binding tag max=10 与本常量对齐；数值取等）。
	MaxKBBindings = 10
	// DefaultRAGTopK / DefaultRAGMinSimilarity RAG 检索注入默认参数（与 DB DEFAULT 对齐）。
	// chat buildSystemPrompt 读 Agent 配置值，未传时取此默认。
	DefaultRAGTopK          = 3
	DefaultRAGMinSimilarity = 0.75
)

// CreateAgentReq 创建 Agent 请求：主资源 body 内嵌 tool_ids（db_model.md §4.3），
// 事务内一并落库。Temperature / Enabled / MaxContextTurns 用指针区分「未传（取缺省）」
// 与「显式零值」（temperature=0 严谨模式 / enabled=false 停用）。
type CreateAgentReq struct {
	Name            string   `json:"name" binding:"required,min=1,max=128"`
	Description     string   `json:"description" binding:"omitempty,max=512"`
	ModelID         uint64   `json:"model_id" binding:"required"`
	FallbackModelID *uint64  `json:"fallback_model_id" binding:"omitempty,gt=0"`
	SystemPrompt    string   `json:"system_prompt" binding:"omitempty,max=32000"`
	Temperature     *float64 `json:"temperature" binding:"omitempty,gte=0,lte=2"`
	MaxOutputTokens *int64   `json:"max_output_tokens" binding:"omitempty,min=1"`
	MaxContextTurns *int     `json:"max_context_turns" binding:"omitempty,min=1,max=100"`
	Enabled         *bool    `json:"enabled"` // 未传 = true（创建即启用）
	ToolIDs         []uint64 `json:"tool_ids" binding:"omitempty,max=64,dive,gt=0"`
	// KnowledgeBaseIDs 绑定的知识库（RAG 召回范围，多对多）；kb 不存在时 FK 23503
	// 由 service 翻译 ErrKnowledgeBaseNotFound（agent 不依赖 rag，FK 是唯一校验）。
	KnowledgeBaseIDs []uint64 `json:"knowledge_base_ids" binding:"omitempty,max=10,dive,gt=0"`
	// RAGTopK / RAGMinSimilarity RAG 检索注入参数（可选，nil=取默认 3/0.75）。
	// chat buildSystemPrompt 读此值替代钉死常量。
	RAGTopK          *int     `json:"rag_top_k" binding:"omitempty,min=1,max=20"`
	RAGMinSimilarity *float64 `json:"rag_min_similarity" binding:"omitempty,gte=0,lte=1"`
	// WorkflowID 绑定的工作流（可空；nil = 不绑定 / PUT 全量语义下 = 解绑）。
	// workflow 不存在时 FK 23503 由 service 翻译 ErrWorkflowNotFound（agent 不得
	// 依赖 workflow（依赖清单），FK 是存在性的唯一校验——与 KnowledgeBaseIDs 同款）。
	WorkflowID *uint64 `json:"workflow_id" binding:"omitempty,gt=0"`
	// 一等公民专家扩展字段（缺省由 service 按向后兼容默认值补齐）：
	Role              string            `json:"role" binding:"omitempty,oneof=coordinator specialist reviewer edge_device"`
	RuntimeKind       string            `json:"runtime_kind" binding:"omitempty,oneof=local_react workflow_backed remote_edge"`
	WhenToUse         string            `json:"when_to_use" binding:"omitempty,max=2000"`
	MaxRounds         *int              `json:"max_rounds" binding:"omitempty,min=1,max=32"`
	PermissionGroupID *uint64           `json:"permission_group_id" binding:"omitempty,gt=0"`
	MCPServerIDs      []uint64          `json:"mcp_server_ids" binding:"omitempty,max=32,dive,gt=0"`
	SkillIDs          []uint64          `json:"skill_ids" binding:"omitempty,max=32,dive,gt=0"`
	WorkflowToolIDs   []uint64          `json:"workflow_tool_ids" binding:"omitempty,max=32,dive,gt=0"`
	Labels            map[string]string `json:"labels"`
}

// Validate 跨字段校验（字段格式由 binding tag 管）。
func (r CreateAgentReq) Validate() error {
	return validateAgent(r.ModelID, r.FallbackModelID, r.Role, r.RuntimeKind, r.WhenToUse, r.MaxRounds, r.PermissionGroupID,
		r.ToolIDs, r.KnowledgeBaseIDs, r.MCPServerIDs, r.SkillIDs, r.WorkflowToolIDs)
}

// UpdateAgentReq 整体更新请求（PUT 语义：全量提交，缺省字段按零值覆盖）。
// ID 带 json:"-"：handler 先用 GetAgentReq 绑路径 id 再赋值，防 body 的 {"id":999}
// 大小写不敏感匹配悄悄改写路径值（provider 模块踩坑 #7）。
type UpdateAgentReq struct {
	ID              uint64   `json:"-"`
	Name            string   `json:"name" binding:"required,min=1,max=128"`
	Description     string   `json:"description" binding:"omitempty,max=512"`
	ModelID         uint64   `json:"model_id" binding:"required"`
	FallbackModelID *uint64  `json:"fallback_model_id" binding:"omitempty,gt=0"`
	SystemPrompt    string   `json:"system_prompt" binding:"omitempty,max=32000"`
	Temperature     *float64 `json:"temperature" binding:"omitempty,gte=0,lte=2"`
	MaxOutputTokens *int64   `json:"max_output_tokens" binding:"omitempty,min=1"`
	MaxContextTurns *int     `json:"max_context_turns" binding:"omitempty,min=1,max=100"`
	Enabled         *bool    `json:"enabled"` // 未传 = true（PUT 全量；前端漏发会被置回启用）
	ToolIDs         []uint64 `json:"tool_ids" binding:"omitempty,max=64,dive,gt=0"`
	// KnowledgeBaseIDs 同 CreateAgentReq（PUT 全量覆盖：绑定事务内先删后插）。
	KnowledgeBaseIDs []uint64 `json:"knowledge_base_ids" binding:"omitempty,max=10,dive,gt=0"`
	// RAGTopK / RAGMinSimilarity 同 CreateAgentReq。
	RAGTopK          *int     `json:"rag_top_k" binding:"omitempty,min=1,max=20"`
	RAGMinSimilarity *float64 `json:"rag_min_similarity" binding:"omitempty,gte=0,lte=1"`
	// WorkflowID 同 CreateAgentReq（PUT 全量语义：缺省 / null = 解绑）。
	WorkflowID *uint64 `json:"workflow_id" binding:"omitempty,gt=0"`
	// 一等公民专家扩展字段（PUT 全量覆盖；未传枚举/轮数按缺省值补齐）：
	Role              string            `json:"role" binding:"omitempty,oneof=coordinator specialist reviewer edge_device"`
	RuntimeKind       string            `json:"runtime_kind" binding:"omitempty,oneof=local_react workflow_backed remote_edge"`
	WhenToUse         string            `json:"when_to_use" binding:"omitempty,max=2000"`
	MaxRounds         *int              `json:"max_rounds" binding:"omitempty,min=1,max=32"`
	PermissionGroupID *uint64           `json:"permission_group_id" binding:"omitempty,gt=0"`
	MCPServerIDs      []uint64          `json:"mcp_server_ids" binding:"omitempty,max=32,dive,gt=0"`
	SkillIDs          []uint64          `json:"skill_ids" binding:"omitempty,max=32,dive,gt=0"`
	WorkflowToolIDs   []uint64          `json:"workflow_tool_ids" binding:"omitempty,max=32,dive,gt=0"`
	Labels            map[string]string `json:"labels"`
}

// Validate 跨字段校验；ID>0 由本方法兜底（防绕过 handler 的调用方）。
func (r UpdateAgentReq) Validate() error {
	if r.ID == 0 {
		return fmt.Errorf("id 必填")
	}
	return validateAgent(r.ModelID, r.FallbackModelID, r.Role, r.RuntimeKind, r.WhenToUse, r.MaxRounds, r.PermissionGroupID,
		r.ToolIDs, r.KnowledgeBaseIDs, r.MCPServerIDs, r.SkillIDs, r.WorkflowToolIDs)
}

// GetAgentReq / DeleteAgentReq 单条取 / 删请求（路径参数 id）。
type GetAgentReq struct {
	ID uint64 `uri:"id" binding:"required"`
}

// Validate 跨字段校验；当前无跨字段规则。
func (r GetAgentReq) Validate() error { return nil }

// DeleteAgentReq 删除请求（真删）：绑定行由 FK CASCADE 清理；有历史会话 → 409
// ErrAgentInUse 挡删，可先删会话或改停用（决策 #9 修订）。
type DeleteAgentReq struct {
	ID uint64 `uri:"id" binding:"required"`
}

// Validate 跨字段校验；当前无跨字段规则。
func (r DeleteAgentReq) Validate() error { return nil }

// ListAgentsReq 偏移分页列表请求（支持按 role 筛选一等公民专家）。
type ListAgentsReq struct {
	Page     int    `form:"page" binding:"omitempty,min=1"`
	PageSize int    `form:"page_size" binding:"omitempty,min=1,max=100"`
	Role     string `form:"role" binding:"omitempty,oneof=coordinator specialist reviewer edge_device"`
}

// Validate 校验可选 role 枚举值（直调 service 同样受保护）。
func (r ListAgentsReq) Validate() error {
	if r.Role != "" && !isValidRole(r.Role) {
		return fmt.Errorf("role 须为 coordinator / specialist / reviewer / edge_device")
	}
	return nil
}

// BindToolsSchema 绑定工具结果：生效的 tool_ids（字符串化，全量替换后的最终态）。
// ToolIDs 由 service 保证非 nil（空绑定返 []）。
type BindToolsSchema struct {
	ToolIDs []string `json:"tool_ids"`
}

// BindToolsReq 绑定工具请求（PUT /agents/{id}/mcp-tools，全量替换：先删后插，
// 空数组 = 解绑全部）。ID 带 json:"-" 两段绑定同 UpdateAgentReq（防 body 改写路径值）。
// 工具存在性与所属 server 启用状态由 service 经 mcp api 校验（agent 依赖 mcp）：
// 不存在 → ErrToolNotFound（mcpapi.ErrMCPToolNotFound 同义），server 停用 → 400
// VALIDATION_FAILED（server_mgmt_spec.md §5）。
type BindToolsReq struct {
	ID      uint64   `json:"-"`
	ToolIDs []uint64 `json:"tool_ids" binding:"omitempty,max=64,dive,gt=0"`
}

// Validate 跨字段校验；ID>0 兜底 + tool_ids 上限与去重（撞 uq 前提前 400 友好）。
func (r BindToolsReq) Validate() error {
	if r.ID == 0 {
		return fmt.Errorf("id 必填")
	}
	return validateUniqueIDs("tool_ids", r.ToolIDs, MaxToolBindings)
}

// validateAgent 创建/更新共用的跨字段与值域规则。
func validateAgent(modelID uint64, fallback *uint64, role, runtimeKind, whenToUse string,
	maxRounds *int, permissionGroupID *uint64, toolIDs, kbIDs, mcpServerIDs, skillIDs, workflowToolIDs []uint64) error {
	if fallback != nil && *fallback == modelID {
		return fmt.Errorf("fallback_model_id 不得等于 model_id（备用须是另一个模型）")
	}
	if role != "" && !isValidRole(role) {
		return fmt.Errorf("role 须为 coordinator / specialist / reviewer / edge_device")
	}
	if runtimeKind != "" && !isValidRuntimeKind(runtimeKind) {
		return fmt.Errorf("runtime_kind 须为 local_react / workflow_backed / remote_edge")
	}
	if utf8.RuneCountInString(whenToUse) > MaxWhenToUseLen {
		return fmt.Errorf("when_to_use 长度不能超过 %d", MaxWhenToUseLen)
	}
	if maxRounds != nil && (*maxRounds < MaxRoundsMin || *maxRounds > MaxRoundsMax) {
		return fmt.Errorf("max_rounds 须在 %d~%d 之间", MaxRoundsMin, MaxRoundsMax)
	}
	if permissionGroupID != nil && *permissionGroupID == 0 {
		return fmt.Errorf("permission_group_id 须大于 0")
	}
	if err := validateUniqueIDs("tool_ids", toolIDs, MaxToolBindings); err != nil {
		return err
	}
	if err := validateUniqueIDs("knowledge_base_ids", kbIDs, MaxKBBindings); err != nil {
		return err
	}
	if err := validateUniqueIDs("mcp_server_ids", mcpServerIDs, MaxMCPServerBindings); err != nil {
		return err
	}
	if err := validateUniqueIDs("skill_ids", skillIDs, MaxSkillBindings); err != nil {
		return err
	}
	if err := validateUniqueIDs("workflow_tool_ids", workflowToolIDs, MaxWorkflowToolBindings); err != nil {
		return err
	}
	return nil
}

func validateUniqueIDs(field string, ids []uint64, maxLen int) error {
	if len(ids) > maxLen {
		return fmt.Errorf("%s 最多绑定 %d 个", field, maxLen)
	}
	seen := make(map[uint64]struct{}, len(ids))
	for _, id := range ids {
		if id == 0 {
			return fmt.Errorf("%s 不得包含 0", field)
		}
		if _, dup := seen[id]; dup {
			return fmt.Errorf("%s 含重复 id %d", field, id)
		}
		seen[id] = struct{}{}
	}
	return nil
}

func isValidRole(role string) bool {
	switch swarmtypes.AgentRole(role) {
	case swarmtypes.RoleCoordinator, swarmtypes.RoleSpecialist, swarmtypes.RoleReviewer, swarmtypes.RoleEdgeDevice:
		return true
	default:
		return false
	}
}

func isValidRuntimeKind(kind string) bool {
	switch swarmtypes.RuntimeKind(kind) {
	case swarmtypes.RuntimeLocalReact, swarmtypes.RuntimeWorkflowBacked, swarmtypes.RuntimeRemoteEdge:
		return true
	default:
		return false
	}
}

// ---- 单专家隔离试跑与 Trace 契约（swarm-phase1 spec 03 §3.2） ----

// TraceEventSchema 单次试跑内按序采集的结构化事件（llm_call / tool_call / tool_result）。
type TraceEventSchema struct {
	Seq        int            `json:"seq"`
	Type       string         `json:"type"` // llm_call | tool_call | tool_result
	Round      int            `json:"round"`
	StartedAt  time.Time      `json:"started_at"`
	DurationMs int            `json:"duration_ms"`
	Status     string         `json:"status"` // succeeded | failed
	Model      string         `json:"model,omitempty"`
	ToolName   string         `json:"tool_name,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	Args       map[string]any `json:"args,omitempty"`
	Output     string         `json:"output,omitempty"`
	Error      string         `json:"error,omitempty"`
	IsError    bool           `json:"is_error,omitempty"`
	TokenIn    int64          `json:"token_in,omitempty"`
	TokenOut   int64          `json:"token_out,omitempty"`
}

// TestAgentReq 单专家试跑请求（POST /agents/:id/test）。AgentID 由路径 :id 赋值。
type TestAgentReq struct {
	AgentID uint64 `json:"-"`
	Prompt  string `json:"prompt" binding:"required,min=1,max=16000"`
}

// Validate 校验路径 agent_id 非零及 prompt 长度在 1~16000 之间且非纯空白。
func (r TestAgentReq) Validate() error {
	if r.AgentID == 0 {
		return fmt.Errorf("agent_id 必填")
	}
	trimmed := strings.TrimSpace(r.Prompt)
	n := utf8.RuneCountInString(r.Prompt)
	if trimmed == "" || n > MaxTestPromptLen {
		return fmt.Errorf("prompt 长度须在 1~%d 之间且非纯空白", MaxTestPromptLen)
	}
	return nil
}

// TestAgentResult 单专家试跑响应（动作端点：成功/执行期失败均 200，成败见 Status）。
type TestAgentResult struct {
	TraceID    string             `json:"trace_id"`
	Status     string             `json:"status"` // succeeded | failed
	ModelName  string             `json:"model_name"`
	Rounds     int                `json:"rounds"`
	DurationMs int                `json:"duration_ms"`
	Output     string             `json:"output"`
	ErrorMsg   string             `json:"error_msg,omitempty"`
	Events     []TraceEventSchema `json:"events"`
}

// ListTestTracesReq 单专家试跑历史列表请求（游标分页）。
type ListTestTracesReq struct {
	AgentID uint64 `json:"-"`
	Limit   int    `form:"limit" binding:"omitempty,min=1,max=100"`
	Cursor  string `form:"cursor"`
}

// Validate 校验 agent_id 与 limit 边界。
func (r ListTestTracesReq) Validate() error {
	if r.AgentID == 0 {
		return fmt.Errorf("agent_id 必填")
	}
	if r.Limit < 0 || r.Limit > 100 {
		return fmt.Errorf("limit 须在 1~100 之间")
	}
	return nil
}

// TestTraceSummarySchema 试跑历史列表摘要项（不含 events 大列）。
type TestTraceSummarySchema struct {
	ID         string    `json:"id"`
	AgentID    string    `json:"agent_id"`
	AgentName  string    `json:"agent_name"`
	Status     string    `json:"status"`
	Prompt     string    `json:"prompt"`
	ModelName  string    `json:"model_name"`
	Rounds     int       `json:"rounds"`
	DurationMs int       `json:"duration_ms"`
	Output     string    `json:"output"`
	ErrorMsg   string    `json:"error_msg,omitempty"`
	CreatedBy  string    `json:"created_by"`
	CreatedAt  time.Time `json:"created_at"`
}

// TestTraceListResult 单专家试跑历史游标分页结果；Items 恒非 nil。
type TestTraceListResult struct {
	Items      []TestTraceSummarySchema `json:"items"`
	Limit      int                      `json:"limit"`
	HasMore    bool                     `json:"has_more"`
	NextCursor string                   `json:"next_cursor"`
}

// GetTestTraceReq 单专家试跑详情请求（校验 traceId 归属 agentId 防越权）。
type GetTestTraceReq struct {
	AgentID uint64 `uri:"id" binding:"required"`
	TraceID uint64 `uri:"traceId" binding:"required"`
}

// Validate 校验路径 id 与 traceId 均非零。
func (r GetTestTraceReq) Validate() error {
	if r.AgentID == 0 {
		return fmt.Errorf("agent_id 必填")
	}
	if r.TraceID == 0 {
		return fmt.Errorf("trace_id 必填")
	}
	return nil
}

// TestTraceDetailSchema 单专家试跑详情响应（含完整 events 时间线）。
type TestTraceDetailSchema struct {
	TestTraceSummarySchema
	Events []TraceEventSchema `json:"events"`
}
