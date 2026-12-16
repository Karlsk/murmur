// Package service 是 agent 模块的业务层：实现 api 的 AgentService（CRUD + 工具绑定维护），
// 定义 Store 数据层接口（本包定义、store 包实现、组合根注入——依赖倒置）。
// model（GORM 实体）模块私有，禁止跨模块；schema↔model 转换、哨兵错误翻译
// （含 PG 23503 FK）发生在实现 api 接口的边界上。
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	agentapi "github.com/Karlsk/murmur/internal/agent/api"
	guardrailapi "github.com/Karlsk/murmur/internal/guardrail/api"
	mcpapi "github.com/Karlsk/murmur/internal/mcp/api"
	"github.com/Karlsk/murmur/internal/platform/cache"
	"github.com/Karlsk/murmur/internal/platform/errs"
	"github.com/Karlsk/murmur/internal/platform/llm"
	"github.com/Karlsk/murmur/internal/platform/logging"
	"github.com/Karlsk/murmur/internal/platform/page"
	"github.com/Karlsk/murmur/internal/platform/swarmtypes"
	"github.com/Karlsk/murmur/internal/platform/tool"
	providerapi "github.com/Karlsk/murmur/internal/provider/api"
	skillsapi "github.com/Karlsk/murmur/internal/skills/api"
)

// Store 是 agent 模块的数据层接口，只操作本模块声明的表（agents / agent_tools）。
// 错误原样上抛（可 %w 加上下文），业务翻译在 service 层；未找到返回 gorm.ErrRecordNotFound。
type Store interface {
	// CreateAgent 插入 Agent（id / created_at / updated_at 由 DB 生成并经 RETURNING 回填）。
	CreateAgent(ctx context.Context, a *Agent) error
	// GetAgentByID 按主键查（无软删——行恒可见）；未找到返回 gorm.ErrRecordNotFound。
	GetAgentByID(ctx context.Context, id uint64) (*Agent, error)
	// ListAgents 偏移分页（id 升序，支持可选 role 过滤）。agents 是极小配置表，
	// 按接口规范走偏移分页（keyset 强制规则的例外表）。
	ListAgents(ctx context.Context, p page.OffsetParams, role string) (page.OffsetResult[Agent], error)
	// ListAgentsByIDs 批量按主键查 Agent（id 升序）；空列表返回空切片零 SQL。
	ListAgentsByIDs(ctx context.Context, ids []uint64) ([]Agent, error)
	// UpdateAgent 全量 Save（PUT 语义，零值一并覆盖）。前置：a.ID 有效
	// （service 先 GetAgentByID 确认存在）。
	UpdateAgent(ctx context.Context, a *Agent) error
	// DeleteAgent 硬删（真 DELETE）：agent_tools / agent_knowledge_bases 绑定由 FK
	// CASCADE 清理；仍有会话时 PG 抛 23503（conversations FK RESTRICT），由调用方
	// （service.Delete）翻译 ErrAgentInUse。RowsAffected=0 返回 gorm.ErrRecordNotFound。
	DeleteAgent(ctx context.Context, id uint64) error
	// ListToolIDsByAgent 读某 Agent 绑定的工具 id 列表（按绑定先后，id 升序）。
	ListToolIDsByAgent(ctx context.Context, agentID uint64) ([]uint64, error)
	// CountToolsByAgentIDs 列表聚合用批量计数：绑定工具数按 Agent 分组
	// （GROUP BY + 聚合，一条查询覆盖当页全部 id，防 N+1——踩坑 #3）。map 无键 = 0。
	CountToolsByAgentIDs(ctx context.Context, ids []uint64) (map[uint64]int64, error)
	// DeleteToolsByAgent 清空某 Agent 的全部绑定（硬删——append-only 表无软删）。
	// 更新路径在事务内先删后插，uq(agent_id, tool_id) 保证幂等。
	DeleteToolsByAgent(ctx context.Context, agentID uint64) error
	// CreateTools 批量绑定（GORM 切片插入 = 单条多 VALUES INSERT）；空列表直接返回。
	CreateTools(ctx context.Context, agentID uint64, toolIDs []uint64) error
	// ListKBIDsByAgent 读某 Agent 绑定的知识库 id 列表（knowledge_base_id 升序，
	// 顺序稳定供 chat 检索注入）。
	ListKBIDsByAgent(ctx context.Context, agentID uint64) ([]uint64, error)
	// CountKBsByAgentIDs 列表聚合用批量计数：绑定 KB 数按 Agent 分组（GROUP BY +
	// 聚合，一条查询覆盖当页全部 id，防 N+1）。map 无键 = 0。
	CountKBsByAgentIDs(ctx context.Context, ids []uint64) (map[uint64]int64, error)
	// DeleteKBsByAgent 清空某 Agent 的全部 KB 绑定（更新路径事务内先删后插；
	// 复合 PK 保证幂等）。
	DeleteKBsByAgent(ctx context.Context, agentID uint64) error
	// CreateKBs 批量绑定 KB（切片插入 = 单条多 VALUES INSERT）；空列表直接返回。
	// kb_id 不存在时 FK 23503 由 service 翻译（kb 存在性的唯一校验机制）。
	CreateKBs(ctx context.Context, agentID uint64, kbIDs []uint64) error
	// ListSkillIDsByAgent 读某 Agent 绑定的运维技能 id 列表（skill_id 升序）。
	ListSkillIDsByAgent(ctx context.Context, agentID uint64) ([]uint64, error)
	// CountSkillsByAgentIDs 列表聚合用批量计数（GROUP BY 单 SQL）。
	CountSkillsByAgentIDs(ctx context.Context, ids []uint64) (map[uint64]int64, error)
	// DeleteSkillsByAgent 清空某 Agent 的全部技能绑定。
	DeleteSkillsByAgent(ctx context.Context, agentID uint64) error
	// CreateSkills 批量绑定技能；skill_id 不存在时 FK 23503 翻译为 skillsapi.ErrSkillNotFound。
	CreateSkills(ctx context.Context, agentID uint64, skillIDs []uint64) error
	// ListMCPServerIDsByAgent 读某 Agent 绑定的 MCP Server id 列表（mcp_server_id 升序）。
	ListMCPServerIDsByAgent(ctx context.Context, agentID uint64) ([]uint64, error)
	// CountMCPServersByAgentIDs 列表聚合用批量计数（GROUP BY 单 SQL）。
	CountMCPServersByAgentIDs(ctx context.Context, ids []uint64) (map[uint64]int64, error)
	// DeleteMCPServersByAgent 清空某 Agent 的全部 MCP Server 绑定。
	DeleteMCPServersByAgent(ctx context.Context, agentID uint64) error
	// CreateMCPServers 批量绑定 MCP Server；mcp_server_id 不存在时 FK 23503 翻译为 mcpapi.ErrMCPServerNotFound。
	CreateMCPServers(ctx context.Context, agentID uint64, serverIDs []uint64) error
	// ListWorkflowToolsByAgent 读某 Agent 绑定的 task 型工作流明细（含 tool_alias，workflow_id 升序）。
	ListWorkflowToolsByAgent(ctx context.Context, agentID uint64) ([]AgentWorkflowTool, error)
	// SyncWorkflowTools 在事务内同步某 Agent 的 task 型工作流绑定：删除集合外行，保留交集行别名与创建时间。
	SyncWorkflowTools(ctx context.Context, agentID uint64, workflowIDs []uint64) error
	// CreateTestTrace 落盘单专家独立试跑 Trace（成功与失败均落盘）。
	CreateTestTrace(ctx context.Context, trace *AgentTestTrace) error
	// ListTestTracesByCursor 游标分页查单专家历史试跑摘要（排除 events 大列）。
	ListTestTracesByCursor(ctx context.Context, agentID uint64, beforeCreatedAt time.Time, beforeID uint64, limit int) ([]AgentTestTrace, error)
	// GetTestTrace 按 (id, agent_id) 联合查询单条 Trace 详情（含 events）。
	GetTestTrace(ctx context.Context, agentID, traceID uint64) (*AgentTestTrace, error)
	// WithTx 事务包装：fn 拿到共享同一 tx 句柄的 Store（仍以 Store 接口身份传入）。
	// 事务只包必须原子化的写（agent 行 + 绑定行），事务内禁外部调用。
	WithTx(ctx context.Context, fn func(tx Store) error) error
}

// cacheManager 是 platform/cache 的窄接口：service 只用读 / 写 / 删三个动作，
// 单测可 stub（组合根传 *cache.Cache，结构化类型天然满足）。
type cacheManager interface {
	Get(ctx context.Context, name, key string, dst any) (bool, error)
	Set(ctx context.Context, name, key string, val any) error
	Delete(ctx context.Context, name, key string) error
}

// agent-cache 的 key 形态（全键 = hify:cache:agent-cache:{以下}，前缀由 cache 包拼接）。
// 只缓存详情（chat 引擎按 id 读配置的路径）；列表是低频管理页查询，不进缓存——
// 失效矩阵只有一条边（detail:v3:{id}，00026 新增 workflow_tool_ids 后升级版本隔离旧缓存），无需维护 list key。
const cacheKeyDetail = "detail:v3:%d"

// pgCodeFKViolation PG 外键违例错误码（constraint_violation 类）。
const pgCodeFKViolation = "23503"

// fkAgentsWorkflow agents.workflow_id 外键约束名（迁移 00018 显式命名，
// agents 行级写语句 23503 的分发依据——见 translateAgentFK）。
const (
	fkAgentsWorkflow        = "fk_agents_workflow"
	fkAgentsPermissionGroup = "fk_agents_permission_group"
)

// WorkflowTypeChecker 校验工作流存在性与分型（chat/task）的窄接口（spec 05 §3.2）。
// 仅使用标准库类型（严禁 internal/agent import internal/workflow/api），由组合根适配注入；
// 工作流不存在时实现方须返回 agentapi.ErrWorkflowNotFound。
type WorkflowTypeChecker interface {
	GetWorkflowType(ctx context.Context, id uint64) (string, error)
}

// WorkflowToolSourceFactory 构造 task 型工作流虚拟工具来源的窄接口（spec 05）。
// 仅使用标准库与 platform/tool 类型，由组合根直接注入 workflowSvc。
type WorkflowToolSourceFactory interface {
	ToolSourceFor(workflowIDs []uint64) tool.Source
}

// 试跑执行器可选依赖窄接口（由组合根经 Option 注入，单测可独立 stub）。
type (
	skillResolver interface {
		ResolveForAgent(ctx context.Context, skillIDs []uint64) ([]skillsapi.SkillSummarySchema, tool.Source, error)
	}
	llmClientFactory interface {
		Client(key string, opts llm.UpstreamOptions) (*llm.Client, error)
	}
	executionWriter interface {
		Create(ctx context.Context, e *logging.Execution) error
	}
	guardrailHookBuilder interface {
		BuildToolHook(scope guardrailapi.HookScope) tool.ToolHook
	}
)

// Option 用于向 New 注入可选能力（保持既有 4 参构造调用零破坏，同时为 spec 04 预留 ToolHooks 位）。
type Option func(*agentService)

// WithSkills 注入技能渐进披露解析器（skillsapi.SkillService）。
func WithSkills(sr skillResolver) Option {
	return func(s *agentService) { s.skills = sr }
}

// WithLLMClients 注入受保护 LLM 客户端工厂（*llm.Manager）。
func WithLLMClients(cf llmClientFactory) Option {
	return func(s *agentService) { s.clients = cf }
}

// WithExecutions 注入模型运行日志写入器（*logging.ExecutionStore）。
func WithExecutions(ew executionWriter) Option {
	return func(s *agentService) { s.execs = ew }
}

// WithToolHooks 预留工具拦截钩子链注入位（spec 03 默认空，spec 04 注入 GuardrailHook）。
func WithToolHooks(hooks ...tool.ToolHook) Option {
	return func(s *agentService) { s.toolHooks = append([]tool.ToolHook(nil), hooks...) }
}

// WithGuardrail 注入安全护栏构造器，在单专家试跑时按当前 Agent 的 permission_group_id 实时构造 GuardrailHook。
func WithGuardrail(g guardrailHookBuilder) Option {
	return func(s *agentService) { s.guardrail = g }
}

// WithWorkflowTypeChecker 注入工作流分型校验器（管道仅 chat / 工具仅 task，spec 05 §3.2）。
func WithWorkflowTypeChecker(c WorkflowTypeChecker) Option {
	return func(s *agentService) { s.wfChecker = c }
}

// WithWorkflowToolSources 注入 task 型工作流虚拟工具源工厂（spec 05）。
func WithWorkflowToolSources(f WorkflowToolSourceFactory) Option {
	return func(s *agentService) { s.wfTools = f }
}

// agentService 实现 agentapi.AgentService。
type agentService struct {
	store     Store
	models    providerapi.ModelService  // 主/备用模型存在性预检 + 试跑期 ResolveLLMConfig
	tools     mcpapi.MCPClientService   // 工具绑定校验 + 试跑期 ToolSourceFor 并集构造
	cache     cacheManager              // 配置类 Cache-Aside（NameAgent，TTL 由 cache 包统一）
	skills    skillResolver             // 可选：技能目录解析与 use_skill 工具源
	clients   llmClientFactory          // 可选：单专家试跑 LLM Client 工厂
	execs     executionWriter           // 可选：单专家试跑 executions 落库
	guardrail guardrailHookBuilder      // 可选：单专家试跑按 Agent 作用域构建安全护栏 Hook（spec 04）
	toolHooks []tool.ToolHook           // 可选：静态追加的工具拦截钩子链
	wfChecker WorkflowTypeChecker       // 可选：工作流分型与存在性预检（spec 05）
	wfTools   WorkflowToolSourceFactory // 可选：工作流虚拟工具源工厂（spec 05）
}

// New 构造 AgentService；store / models / tools 由组合根注入（mcp service 的调用面
// 面孔），cm 传 *cache.Cache（单测可 stub），扩展依赖经 opts 按需注入。
func New(store Store, models providerapi.ModelService, tools mcpapi.MCPClientService, cm cacheManager, opts ...Option) agentapi.AgentService {
	s := &agentService{store: store, models: models, tools: tools, cache: cm}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// ---- AgentService ----

// Create 创建 Agent：模型存在性预检（经 provider api）→ 工具绑定预检（经 mcp api）→
// 同一事务内落 agent 行 + 绑定行（工具 + 知识库）。错误：providerapi.ErrModelNotFound
// （主/备用模型不存在，含预检后被并发删除的 FK 兜底）、agentapi.ErrToolNotFound
// （tool_ids 含不存在的工具——mcp api GetToolsByIDs 预检翻译，FK 23503 兜底并发删）、
// errs.ErrValidationFailed（工具所属 MCP Server 已停用，400）、
// agentapi.ErrKnowledgeBaseNotFound（knowledge_base_ids 含不存在的 KB，FK 23503 翻译——
// agent 不依赖 rag，FK 是 KB 存在性的唯一校验）、agentapi.ErrWorkflowNotFound
// （workflow_id 指向不存在的 workflow，FK 23503 约束名分发翻译——agent 不依赖
// workflow，FK 是其存在性的唯一校验）。
func (s *agentService) Create(ctx context.Context, req agentapi.CreateAgentReq) (*agentapi.AgentSchema, error) {
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("validate create agent: %w", err)
	}
	if err := s.checkModels(ctx, req.ModelID, req.FallbackModelID); err != nil {
		return nil, err
	}
	if err := s.checkTools(ctx, req.ToolIDs); err != nil {
		return nil, err
	}
	if err := s.checkWorkflows(ctx, req.WorkflowID, req.WorkflowToolIDs); err != nil {
		return nil, err
	}

	a := toModelCreate(req)
	err := s.store.WithTx(ctx, func(tx Store) error {
		if err := tx.CreateAgent(ctx, a); err != nil {
			if sent, ok := translateAgentFK(err); ok {
				return sent // 23503 按约束名分发：workflow 不存在 / 模型不存在（含预检后被并发删除的兜底）
			}
			return fmt.Errorf("create agent: %w", err)
		}
		if err := tx.CreateTools(ctx, a.ID, req.ToolIDs); err != nil {
			if isFKViolation(err) {
				return agentapi.ErrToolNotFound // checkTools 预检后被并发删除的兜底（server_mgmt_spec.md §5）
			}
			return fmt.Errorf("bind tools: %w", err)
		}
		if err := tx.CreateKBs(ctx, a.ID, req.KnowledgeBaseIDs); err != nil {
			if isFKViolation(err) {
				return agentapi.ErrKnowledgeBaseNotFound
			}
			return fmt.Errorf("bind knowledge bases: %w", err)
		}
		if err := tx.CreateSkills(ctx, a.ID, req.SkillIDs); err != nil {
			if isFKViolation(err) {
				return skillsapi.ErrSkillNotFound
			}
			return fmt.Errorf("bind skills: %w", err)
		}
		if err := tx.CreateMCPServers(ctx, a.ID, req.MCPServerIDs); err != nil {
			if isFKViolation(err) {
				return mcpapi.ErrMCPServerNotFound
			}
			return fmt.Errorf("bind mcp servers: %w", err)
		}
		if len(req.WorkflowToolIDs) > 0 {
			if err := tx.SyncWorkflowTools(ctx, a.ID, req.WorkflowToolIDs); err != nil {
				if isFKViolation(err) {
					return agentapi.ErrWorkflowNotFound
				}
				return fmt.Errorf("bind workflow tools: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	schema := toSchema(a)
	return &schema, nil
}

// Get 详情（含绑定工具 / KB id）：先查缓存，miss 落库并回填。
// 错误：agentapi.ErrAgentNotFound。
func (s *agentService) Get(ctx context.Context, req agentapi.GetAgentReq) (*agentapi.AgentDetailSchema, error) {
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("validate get agent: %w", err)
	}
	key := fmt.Sprintf(cacheKeyDetail, req.ID)
	var cached agentapi.AgentDetailSchema
	if found, err := s.cache.Get(ctx, cache.NameAgent, key, &cached); err != nil {
		slog.WarnContext(ctx, "read agent cache failed; fallback to db", "key", key, "err", err)
	} else if found {
		return &cached, nil
	}

	a, err := s.store.GetAgentByID(ctx, req.ID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, agentapi.ErrAgentNotFound
		}
		return nil, fmt.Errorf("get agent %d: %w", req.ID, err)
	}
	toolIDs, err := s.store.ListToolIDsByAgent(ctx, req.ID)
	if err != nil {
		return nil, fmt.Errorf("list agent tools %d: %w", req.ID, err)
	}
	kbIDs, err := s.store.ListKBIDsByAgent(ctx, req.ID)
	if err != nil {
		return nil, fmt.Errorf("list agent knowledge bases %d: %w", req.ID, err)
	}
	mcpServerIDs, err := s.store.ListMCPServerIDsByAgent(ctx, req.ID)
	if err != nil {
		return nil, fmt.Errorf("list agent mcp servers %d: %w", req.ID, err)
	}
	skillIDs, err := s.store.ListSkillIDsByAgent(ctx, req.ID)
	if err != nil {
		return nil, fmt.Errorf("list agent skills %d: %w", req.ID, err)
	}
	wfBindings, err := s.store.ListWorkflowToolsByAgent(ctx, req.ID)
	if err != nil {
		return nil, fmt.Errorf("list agent workflow tools %d: %w", req.ID, err)
	}
	wfToolIDs := make([]uint64, 0, len(wfBindings))
	for i := range wfBindings {
		wfToolIDs = append(wfToolIDs, wfBindings[i].WorkflowID)
	}
	detail := toDetailSchema(a, toolIDs, kbIDs, mcpServerIDs, skillIDs, wfToolIDs)
	if err := s.cache.Set(ctx, cache.NameAgent, key, detail); err != nil {
		slog.WarnContext(ctx, "set agent cache failed", "key", key, "err", err)
	}
	return &detail, nil
}

// List 活跃 Agent 偏移分页（id 升序）+ 当页聚合（模型展示名 / 工具数）；
// 绑定明细 tool_ids 不进列表（N+1，走 Get 详情）。
func (s *agentService) List(ctx context.Context, req agentapi.ListAgentsReq) (*agentapi.AgentListResult, error) {
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("validate list agents: %w", err)
	}
	res, err := s.store.ListAgents(ctx, page.NewOffset(req.Page, req.PageSize), req.Role)
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	items := make([]agentapi.AgentListItem, 0, len(res.Items)) // 空页返 [] 不返 null
	for i := range res.Items {
		items = append(items, agentapi.AgentListItem{AgentSchema: toSchema(&res.Items[i])})
	}
	if err := s.withAggregates(ctx, res.Items, items); err != nil {
		return nil, err
	}
	return &agentapi.AgentListResult{
		Items:    items,
		Page:     res.Page,
		PageSize: res.PageSize,
		Total:    res.Total,
	}, nil
}

// withAggregates 当页聚合（批量现读，防 N+1，provider withAggregates 先例）：
// 工具 / KB 数走本模块绑定表分组计数；模型展示名走 provider api（model_id 去重后
// ListByIDs，去重后 ≤ 页大小 100 不超其上限）。缺行（模型被删的悬空引用）不报错，
// ModelName 留零值 ""——前端 fallback 显示 model_id。
func (s *agentService) withAggregates(ctx context.Context, agents []Agent, items []agentapi.AgentListItem) error {
	agentIDs := make([]uint64, len(agents))
	modelIDs := make([]uint64, 0, len(agents))
	seen := make(map[uint64]struct{}, len(agents))
	for i := range agents {
		agentIDs[i] = agents[i].ID
		if _, dup := seen[agents[i].ModelID]; !dup {
			seen[agents[i].ModelID] = struct{}{}
			modelIDs = append(modelIDs, agents[i].ModelID)
		}
	}
	toolCounts, err := s.store.CountToolsByAgentIDs(ctx, agentIDs)
	if err != nil {
		return fmt.Errorf("count agent tools: %w", err)
	}
	kbCounts, err := s.store.CountKBsByAgentIDs(ctx, agentIDs)
	if err != nil {
		return fmt.Errorf("count agent knowledge bases: %w", err)
	}
	skillCounts, err := s.store.CountSkillsByAgentIDs(ctx, agentIDs)
	if err != nil {
		return fmt.Errorf("count agent skills: %w", err)
	}
	mcpServerCounts, err := s.store.CountMCPServersByAgentIDs(ctx, agentIDs)
	if err != nil {
		return fmt.Errorf("count agent mcp servers: %w", err)
	}
	names := make(map[string]string, len(modelIDs))
	if len(modelIDs) > 0 {
		models, err := s.models.ListByIDs(ctx, providerapi.ListModelsByIDsReq{IDs: modelIDs})
		if err != nil {
			return fmt.Errorf("list models by ids: %w", err)
		}
		for i := range models {
			names[models[i].ID] = models[i].Name // 双方同为字符串化 id，键无须回转 uint64
		}
	}
	for i := range items {
		items[i].ToolCount = toolCounts[agents[i].ID]
		items[i].KBCount = kbCounts[agents[i].ID]
		items[i].SkillCount = skillCounts[agents[i].ID]
		items[i].MCPServerCount = mcpServerCounts[agents[i].ID]
		items[i].ModelName = names[items[i].ModelID]
	}
	return nil
}

// Update 整体更新（PUT 语义）：先取实体（区分 404 与静默不命中，且保住 created_at 等
// DB 生成列）→ 模型预检 → 工具绑定预检（与 Create 同款 checkTools）→ 同一事务内 Save +
// 绑定（工具 / KB）先删后插 → 提交后失效缓存。错误：agentapi.ErrAgentNotFound、
// providerapi.ErrModelNotFound、agentapi.ErrToolNotFound（GetToolsByIDs 预检翻译 +
// FK 23503 兜底）、errs.ErrValidationFailed（工具所属 MCP Server 已停用，400）、
// agentapi.ErrKnowledgeBaseNotFound、agentapi.ErrWorkflowNotFound（重绑撞不存在的
// workflow，23503 约束名分发翻译）。
func (s *agentService) Update(ctx context.Context, req agentapi.UpdateAgentReq) (*agentapi.AgentSchema, error) {
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("validate update agent: %w", err)
	}
	a, err := s.store.GetAgentByID(ctx, req.ID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, agentapi.ErrAgentNotFound
		}
		return nil, fmt.Errorf("get agent %d: %w", req.ID, err)
	}
	if err := s.checkModels(ctx, req.ModelID, req.FallbackModelID); err != nil {
		return nil, err
	}
	if err := s.checkTools(ctx, req.ToolIDs); err != nil {
		return nil, err
	}
	if err := s.checkWorkflows(ctx, req.WorkflowID, req.WorkflowToolIDs); err != nil {
		return nil, err
	}

	applyUpdate(a, req)
	err = s.store.WithTx(ctx, func(tx Store) error {
		if err := tx.UpdateAgent(ctx, a); err != nil {
			if sent, ok := translateAgentFK(err); ok {
				return sent // 23503 按约束名分发（与 Create 同款，spec 05 §4.4）
			}
			return fmt.Errorf("update agent %d: %w", req.ID, err)
		}
		if err := tx.DeleteToolsByAgent(ctx, req.ID); err != nil {
			return fmt.Errorf("unbind tools: %w", err)
		}
		if err := tx.CreateTools(ctx, req.ID, req.ToolIDs); err != nil {
			if isFKViolation(err) {
				return agentapi.ErrToolNotFound
			}
			return fmt.Errorf("bind tools: %w", err)
		}
		if err := tx.DeleteKBsByAgent(ctx, req.ID); err != nil {
			return fmt.Errorf("unbind knowledge bases: %w", err)
		}
		if err := tx.CreateKBs(ctx, req.ID, req.KnowledgeBaseIDs); err != nil {
			if isFKViolation(err) {
				return agentapi.ErrKnowledgeBaseNotFound
			}
			return fmt.Errorf("bind knowledge bases: %w", err)
		}
		if err := tx.DeleteSkillsByAgent(ctx, req.ID); err != nil {
			return fmt.Errorf("unbind skills: %w", err)
		}
		if err := tx.CreateSkills(ctx, req.ID, req.SkillIDs); err != nil {
			if isFKViolation(err) {
				return skillsapi.ErrSkillNotFound
			}
			return fmt.Errorf("bind skills: %w", err)
		}
		if err := tx.DeleteMCPServersByAgent(ctx, req.ID); err != nil {
			return fmt.Errorf("unbind mcp servers: %w", err)
		}
		if err := tx.CreateMCPServers(ctx, req.ID, req.MCPServerIDs); err != nil {
			if isFKViolation(err) {
				return mcpapi.ErrMCPServerNotFound
			}
			return fmt.Errorf("bind mcp servers: %w", err)
		}
		if err := tx.SyncWorkflowTools(ctx, req.ID, req.WorkflowToolIDs); err != nil {
			if isFKViolation(err) {
				return agentapi.ErrWorkflowNotFound
			}
			return fmt.Errorf("bind workflow tools: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// 事务提交后失效缓存（写时删 key；失败仅 WARN，TTL 兜底）。
	s.evict(ctx, fmt.Sprintf(cacheKeyDetail, req.ID))
	schema := toSchema(a)
	return &schema, nil
}

// Delete 真删（决策 #9 修订：软删退役）：agent_tools / agent_knowledge_bases 绑定由
// FK CASCADE 同步清理；有历史会话（conversations.agent_id FK RESTRICT → 23503）→
// ErrAgentInUse 挡删，可先删会话或改停用（enabled=false）。
// 错误：agentapi.ErrAgentNotFound、agentapi.ErrAgentInUse。
func (s *agentService) Delete(ctx context.Context, req agentapi.DeleteAgentReq) error {
	if err := req.Validate(); err != nil {
		return fmt.Errorf("validate delete agent: %w", err)
	}
	if err := s.store.DeleteAgent(ctx, req.ID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return agentapi.ErrAgentNotFound
		}
		if isFKViolation(err) {
			return agentapi.ErrAgentInUse // 仍有会话引用，挡删
		}
		return fmt.Errorf("delete agent %d: %w", req.ID, err)
	}
	s.evict(ctx, fmt.Sprintf(cacheKeyDetail, req.ID))
	return nil
}

// BindTools 全量替换 Agent 的工具绑定（PUT /agents/{id}/mcp-tools）：agent 存在性 →
// 工具绑定预检（与 Create / Update 同款 checkTools：存在且所属 server 启用）→ 事务内
// 先删后插 → 提交后失效详情缓存。空数组 = 解绑全部；上限 64（MaxToolBindings）由
// req 的 binding tag + Validate 挡（server_mgmt_spec.md §5）。
// 错误：agentapi.ErrAgentNotFound、agentapi.ErrToolNotFound（GetToolsByIDs 预检翻译 +
// FK 23503 兜底并发删）、errs.ErrValidationFailed（工具所属 MCP Server 已停用，400）。
func (s *agentService) BindTools(ctx context.Context, req agentapi.BindToolsReq) (*agentapi.BindToolsSchema, error) {
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("validate bind tools: %w", err)
	}
	if _, err := s.store.GetAgentByID(ctx, req.ID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, agentapi.ErrAgentNotFound
		}
		return nil, fmt.Errorf("get agent %d: %w", req.ID, err)
	}
	if err := s.checkTools(ctx, req.ToolIDs); err != nil {
		return nil, err
	}
	err := s.store.WithTx(ctx, func(tx Store) error {
		if err := tx.DeleteToolsByAgent(ctx, req.ID); err != nil {
			return fmt.Errorf("unbind tools: %w", err)
		}
		if err := tx.CreateTools(ctx, req.ID, req.ToolIDs); err != nil {
			if isFKViolation(err) {
				return agentapi.ErrToolNotFound // checkTools 预检后被并发删除的兜底
			}
			return fmt.Errorf("bind tools: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.evict(ctx, fmt.Sprintf(cacheKeyDetail, req.ID))
	return &agentapi.BindToolsSchema{ToolIDs: strIDs(req.ToolIDs)}, nil
}

// GetAgentCard 导出单个 Agent 的标准能力画像（swarm-phase1 spec 03 §3.3）。
// 中心本地专家恒设 Online=true；二期 edge_device 状态由 edge 模块叠加维护。
func (s *agentService) GetAgentCard(ctx context.Context, id uint64) (*swarmtypes.AgentCard, error) {
	if id == 0 {
		return nil, agentapi.ErrAgentNotFound
	}
	a, err := s.store.GetAgentByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, agentapi.ErrAgentNotFound
		}
		return nil, fmt.Errorf("get agent %d: %w", id, err)
	}
	card := toAgentCard(a)
	return &card, nil
}

// ListAgentCards 批量导出标准能力画像（入参去重、单次批量查、空切片零查询返 []）。
func (s *agentService) ListAgentCards(ctx context.Context, ids []uint64) ([]swarmtypes.AgentCard, error) {
	if len(ids) == 0 {
		return []swarmtypes.AgentCard{}, nil
	}
	uniq := make([]uint64, 0, len(ids))
	seen := make(map[uint64]struct{}, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		uniq = append(uniq, id)
	}
	if len(uniq) == 0 {
		return []swarmtypes.AgentCard{}, nil
	}
	agents, err := s.store.ListAgentsByIDs(ctx, uniq)
	if err != nil {
		return nil, fmt.Errorf("list agents by ids: %w", err)
	}
	cards := make([]swarmtypes.AgentCard, 0, len(agents))
	for i := range agents {
		cards = append(cards, toAgentCard(&agents[i]))
	}
	return cards, nil
}

func toAgentCard(a *Agent) swarmtypes.AgentCard {
	return swarmtypes.AgentCard{
		AgentID:     strconv.FormatUint(a.ID, 10),
		Name:        a.Name,
		Role:        swarmtypes.AgentRole(resolveRole(a.Role)),
		RuntimeKind: swarmtypes.RuntimeKind(resolveRuntimeKind(a.RuntimeKind)),
		WhenToUse:   a.WhenToUse,
		Labels:      cloneLabels(a.Labels),
		Online:      true,
	}
}

// ---- 内部辅助 ----

// checkModels 校验主/备用模型存在（provider 模块哨兵直接透传）。只挡「引用不存在的
// 模型」；能力（chat/embedding）与启用状态由 chat 引擎运行时把关——配置期不越权判断。
func (s *agentService) checkModels(ctx context.Context, modelID uint64, fallback *uint64) error {
	if _, err := s.models.Get(ctx, providerapi.GetModelReq{ID: modelID}); err != nil {
		if errors.Is(err, providerapi.ErrModelNotFound) {
			return err
		}
		return fmt.Errorf("check model %d: %w", modelID, err)
	}
	if fallback != nil {
		if _, err := s.models.Get(ctx, providerapi.GetModelReq{ID: *fallback}); err != nil {
			if errors.Is(err, providerapi.ErrModelNotFound) {
				return err
			}
			return fmt.Errorf("check fallback model %d: %w", *fallback, err)
		}
	}
	return nil
}

// checkTools 校验工具绑定「工具存在且所属 MCP Server 启用」（server_mgmt_spec.md §5，
// Create / Update / BindTools 三处共用）：缺失 → ErrToolNotFound（404）；停用 →
// errs.ErrValidationFailed 包装（400，提示先启用 server 或换工具）。存在性经 mcp api
// 的 GetToolsByIDs 判定（agent 不依赖 mcp 的表）；FK 23503 只兜底预检后的并发删除。
func (s *agentService) checkTools(ctx context.Context, toolIDs []uint64) error {
	if len(toolIDs) == 0 {
		return nil // 无绑定直接过（KB / 工具均可不绑）
	}
	checks, err := s.tools.GetToolsByIDs(ctx, mcpapi.GetToolsByIDsReq{IDs: toolIDs})
	if err != nil {
		return fmt.Errorf("check tools: %w", err)
	}
	found := make(map[string]bool, len(checks))
	var disabled []string
	for i := range checks {
		found[checks[i].ID] = true // ToolCheck 内嵌 ToolSchema，id 双方同为字符串化形态
		if !checks[i].ServerEnabled {
			disabled = append(disabled, checks[i].Name)
		}
	}
	var missing []uint64
	for _, id := range toolIDs {
		if !found[strconv.FormatUint(id, 10)] {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: %v", agentapi.ErrToolNotFound, missing)
	}
	if len(disabled) > 0 {
		return fmt.Errorf("%w: 工具 %v 所属 MCP Server 已停用，请先启用或移除", errs.ErrValidationFailed, disabled)
	}
	return nil
}

// checkWorkflows 事务外预检工作流存在性与分型（spec 05 §3.2）：
//   - workflow_id（对话管道）：仅允许 type == "chat"；
//   - workflow_tool_ids（虚拟工具绑定）：仅允许 type == "task"；
//
// 不存在透传 agentapi.ErrWorkflowNotFound（404），分型不符返 errs.ErrValidationFailed（400）。
func (s *agentService) checkWorkflows(ctx context.Context, workflowID *uint64, workflowToolIDs []uint64) error {
	if s.wfChecker == nil {
		return nil
	}
	if workflowID != nil {
		typ, err := s.wfChecker.GetWorkflowType(ctx, *workflowID)
		if err != nil {
			if errors.Is(err, agentapi.ErrWorkflowNotFound) {
				return err
			}
			return fmt.Errorf("check workflow %d: %w", *workflowID, err)
		}
		if typ != "chat" {
			return fmt.Errorf("%w: workflow_id %d 仅允许绑定 chat 型工作流（当前为 %s）", errs.ErrValidationFailed, *workflowID, typ)
		}
	}
	for _, wid := range workflowToolIDs {
		typ, err := s.wfChecker.GetWorkflowType(ctx, wid)
		if err != nil {
			if errors.Is(err, agentapi.ErrWorkflowNotFound) {
				return err
			}
			return fmt.Errorf("check workflow tool %d: %w", wid, err)
		}
		if typ != "task" {
			return fmt.Errorf("%w: workflow_tool_ids 中的 %d 仅允许绑定 task 型工作流（当前为 %s）", errs.ErrValidationFailed, wid, typ)
		}
	}
	return nil
}

// evict 事务提交后删缓存 key；失败仅 WARN 不影响业务（TTL 30min 兜底读到旧值的最坏窗口）。
func (s *agentService) evict(ctx context.Context, keys ...string) {
	for _, key := range keys {
		if err := s.cache.Delete(ctx, cache.NameAgent, key); err != nil {
			slog.WarnContext(ctx, "evict agent cache failed; ttl fallback", "key", key, "err", err)
		}
	}
}

// isFKViolation 判断 PG 外键违例（23503）。
func isFKViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgCodeFKViolation
}

// translateAgentFK agents 行级写语句（INSERT / UPDATE）的 23503 按约束名分发：
// fk_agents_workflow → workflow 不存在；model 侧约束（00004 内联 REFERENCES 的 PG
// 自动命名）与无约束名兜底 → 模型不存在（保持既有语义，spec 05 §4.4）。
// 非 23503 / 非 PG 错误返回 false（不翻译，原样包装上抛）。
func translateAgentFK(err error) (error, bool) {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != pgCodeFKViolation {
		return nil, false
	}
	switch pgErr.ConstraintName {
	case fkAgentsWorkflow:
		return agentapi.ErrWorkflowNotFound, true
	case fkAgentsPermissionGroup:
		return guardrailapi.ErrPermissionGroupNotFound, true
	default:
		return providerapi.ErrModelNotFound, true
	}
}

// resolveTemperature 未传 → 缺省 0.7；显式 0（严谨模式）合法，指针区分两者。
func resolveTemperature(t *float64) float64 {
	if t == nil {
		return agentapi.DefaultTemperature
	}
	return *t
}

// resolveMaxContextTurns 未传 → 缺省 10；指针区分「未传」与显式值。
func resolveMaxContextTurns(t *int) int {
	if t == nil {
		return agentapi.DefaultMaxContextTurns
	}
	return *t
}

// resolveEnabled 未传 → true（创建即启用；PUT 全量未传视为启用——
// 显式传 false 才停用，指针防 Go 零值吞掉该语义）。
func resolveEnabled(e *bool) bool {
	if e == nil {
		return true
	}
	return *e
}

// resolveRAGTopK 未传 → 缺省 3（与 DB DEFAULT 对齐）；指针区分「未传」与显式值。
func resolveRAGTopK(v *int) int {
	if v == nil {
		return agentapi.DefaultRAGTopK
	}
	return *v
}

// resolveRAGMinSimilarity 未传 → 缺省 0.75（与 DB DEFAULT 对齐）。
func resolveRAGMinSimilarity(v *float64) float64 {
	if v == nil {
		return agentapi.DefaultRAGMinSimilarity
	}
	return *v
}

func resolveRole(role string) string {
	if role == "" {
		return agentapi.DefaultRole
	}
	return role
}

func resolveRuntimeKind(kind string) string {
	if kind == "" {
		return agentapi.DefaultRuntimeKind
	}
	return kind
}

func resolveMaxRounds(v *int) int {
	if v == nil {
		return agentapi.DefaultMaxRounds
	}
	return *v
}

func cloneLabels(src map[string]string) map[string]string {
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

// toModelCreate 创建请求 → model（id / 时间戳由 DB 生成）。
func toModelCreate(req agentapi.CreateAgentReq) *Agent {
	return &Agent{
		Name:              req.Name,
		Description:       req.Description,
		ModelID:           req.ModelID,
		FallbackModelID:   req.FallbackModelID,
		SystemPrompt:      req.SystemPrompt,
		Temperature:       resolveTemperature(req.Temperature),
		MaxOutputTokens:   req.MaxOutputTokens,
		MaxContextTurns:   resolveMaxContextTurns(req.MaxContextTurns),
		Enabled:           resolveEnabled(req.Enabled),
		RAGTopK:           resolveRAGTopK(req.RAGTopK),
		RAGMinSimilarity:  resolveRAGMinSimilarity(req.RAGMinSimilarity),
		WorkflowID:        req.WorkflowID,
		Role:              resolveRole(req.Role),
		RuntimeKind:       resolveRuntimeKind(req.RuntimeKind),
		WhenToUse:         req.WhenToUse,
		MaxRounds:         resolveMaxRounds(req.MaxRounds),
		PermissionGroupID: req.PermissionGroupID,
		Labels:            cloneLabels(req.Labels),
	}
}

// applyUpdate 在已取实体上就地覆盖业务字段（保住 ID / created_at 等 DB 生成列；
// Go 惯用的指针接收器变更，模块内私有实体无需不可变拷贝）。
func applyUpdate(a *Agent, req agentapi.UpdateAgentReq) {
	a.Name = req.Name
	a.Description = req.Description
	a.ModelID = req.ModelID
	a.FallbackModelID = req.FallbackModelID
	a.SystemPrompt = req.SystemPrompt
	a.Temperature = resolveTemperature(req.Temperature)
	a.MaxOutputTokens = req.MaxOutputTokens
	a.MaxContextTurns = resolveMaxContextTurns(req.MaxContextTurns)
	a.Enabled = resolveEnabled(req.Enabled)
	a.RAGTopK = resolveRAGTopK(req.RAGTopK)
	a.RAGMinSimilarity = resolveRAGMinSimilarity(req.RAGMinSimilarity)
	a.WorkflowID = req.WorkflowID // PUT 全量语义：缺省 / null = 解绑回 nil
	a.Role = resolveRole(req.Role)
	a.RuntimeKind = resolveRuntimeKind(req.RuntimeKind)
	a.WhenToUse = req.WhenToUse
	a.MaxRounds = resolveMaxRounds(req.MaxRounds)
	a.PermissionGroupID = req.PermissionGroupID
	a.Labels = cloneLabels(req.Labels)
}

// toSchema model → 响应 schema（id / 外键字符串化，接口规范）。
func toSchema(a *Agent) agentapi.AgentSchema {
	s := agentapi.AgentSchema{
		Name:             a.Name,
		Description:      a.Description,
		ModelID:          strconv.FormatUint(a.ModelID, 10),
		SystemPrompt:     a.SystemPrompt,
		Temperature:      a.Temperature,
		MaxOutputTokens:  a.MaxOutputTokens,
		MaxContextTurns:  a.MaxContextTurns,
		Enabled:          a.Enabled,
		RAGTopK:          a.RAGTopK,
		RAGMinSimilarity: a.RAGMinSimilarity,
		Role:             resolveRole(a.Role),
		RuntimeKind:      resolveRuntimeKind(a.RuntimeKind),
		WhenToUse:        a.WhenToUse,
		MaxRounds:        a.MaxRounds,
		Labels:           cloneLabels(a.Labels),
	}
	if s.MaxRounds <= 0 {
		s.MaxRounds = agentapi.DefaultMaxRounds
	}
	s.ID = strconv.FormatUint(a.ID, 10)
	s.CreatedAt = a.CreatedAt
	s.UpdatedAt = a.UpdatedAt
	if a.FallbackModelID != nil {
		fb := strconv.FormatUint(*a.FallbackModelID, 10)
		s.FallbackModelID = &fb
	}
	if a.WorkflowID != nil {
		wid := strconv.FormatUint(*a.WorkflowID, 10)
		s.WorkflowID = &wid
	}
	if a.PermissionGroupID != nil {
		pgid := strconv.FormatUint(*a.PermissionGroupID, 10)
		s.PermissionGroupID = &pgid
	}
	return s
}

// toDetailSchema model + 绑定 id（工具 / KB / Server / 技能 / 工作流工具）→ 详情 schema；
// 所有绑定切片均用 make 初始化（空绑定序列化成 [] 而非 null，接口规范《空值约定》）。
func toDetailSchema(a *Agent, toolIDs, kbIDs, mcpServerIDs, skillIDs, workflowToolIDs []uint64) agentapi.AgentDetailSchema {
	return agentapi.AgentDetailSchema{
		AgentSchema:      toSchema(a),
		ToolIDs:          strIDs(toolIDs),
		KnowledgeBaseIDs: strIDs(kbIDs),
		MCPServerIDs:     strIDs(mcpServerIDs),
		SkillIDs:         strIDs(skillIDs),
		WorkflowToolIDs:  strIDs(workflowToolIDs),
	}
}

// strIDs uint64 id 列表 → 字符串化列表（响应契约：id 一律字符串，接口规范）。
func strIDs(ids []uint64) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, strconv.FormatUint(id, 10))
	}
	return out
}
