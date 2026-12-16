// Package store 是 agent 模块的数据层：实现 service.Store（GORM），只操作
// 本模块声明的表（agents / agent_tools）。错误原样上抛，业务翻译在 service 层。
package store

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	agentapi "github.com/Karlsk/murmur/internal/agent/api"
	agentsvc "github.com/Karlsk/murmur/internal/agent/service"
	"github.com/Karlsk/murmur/internal/platform/page"
)

// selectAgent 显式列清单（禁 SELECT *）：agents 无大文本列，此处主要为对齐全仓规范
// 与防加列耦合。
const (
	selectAgent = "id, name, description, model_id, fallback_model_id, system_prompt, temperature, max_output_tokens, max_context_turns, enabled, rag_top_k, rag_min_similarity, workflow_id, role, runtime_kind, when_to_use, max_rounds, permission_group_id, labels, created_at, updated_at"
	// selectTestTraceSummary 列表查询显式排除大列 events（JSONB 时间线仅在详情接口读取）。
	selectTestTraceSummary = "id, agent_id, agent_name, status, prompt, model_name, rounds, duration_ms, output, error_msg, created_by, created_at"
	selectTestTraceDetail  = selectTestTraceSummary + ", events"
	// selectAgentWorkflowTool agent_workflow_tools 显式列清单（禁 SELECT *）。
	selectAgentWorkflowTool = "agent_id, workflow_id, tool_alias, created_at"
)

// Store 实现 agentsvc.Store。
type Store struct{ db *gorm.DB }

// New 创建 Store。
func New(db *gorm.DB) *Store { return &Store{db: db} }

// 编译期断言：Store 实现了 service.Store 接口。
var _ agentsvc.Store = (*Store)(nil)

// ---- agent ----

// CreateAgent 插入 Agent（id / created_at / updated_at 由 DB 生成并经 RETURNING 回填）。
// Labels 为 nil 时归一为空 map（防 GORM serializer 写 JSON null 绕过列 DEFAULT '{}'）。
func (s *Store) CreateAgent(ctx context.Context, a *agentsvc.Agent) error {
	if a.Labels == nil {
		a.Labels = map[string]string{}
	}
	return s.db.WithContext(ctx).Create(a).Error
}

// GetAgentByID 按主键查（无软删——行恒可见，删除即真删）；
// 未找到返回 gorm.ErrRecordNotFound。
func (s *Store) GetAgentByID(ctx context.Context, id uint64) (*agentsvc.Agent, error) {
	var a agentsvc.Agent
	err := s.db.WithContext(ctx).Select(selectAgent).First(&a, id).Error
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// ListAgents 偏移分页（id 升序，支持可选 role 过滤）：先 Count 再取当页。
func (s *Store) ListAgents(ctx context.Context, p page.OffsetParams, role string) (page.OffsetResult[agentsvc.Agent], error) {
	var (
		items []agentsvc.Agent
		total int64
	)
	base := func() *gorm.DB {
		q := s.db.WithContext(ctx).Model(&agentsvc.Agent{})
		if role != "" {
			q = q.Where("role = ?", role)
		}
		return q
	}
	if err := base().Count(&total).Error; err != nil {
		return page.OffsetResult[agentsvc.Agent]{}, err
	}
	if err := p.Apply(base()).
		Select(selectAgent).
		Order("id").
		Find(&items).Error; err != nil {
		return page.OffsetResult[agentsvc.Agent]{}, err
	}
	return page.NewOffsetResult(items, p, total), nil
}

// ListAgentsByIDs 批量按主键查 Agent（id 升序）；空列表零 SQL。
func (s *Store) ListAgentsByIDs(ctx context.Context, ids []uint64) ([]agentsvc.Agent, error) {
	if len(ids) == 0 {
		return []agentsvc.Agent{}, nil
	}
	var items []agentsvc.Agent
	err := s.db.WithContext(ctx).
		Select(selectAgent).
		Where("id IN ?", ids).
		Order("id").
		Find(&items).Error
	if err != nil {
		return nil, err
	}
	return items, nil
}

// UpdateAgent 全量 Save（PUT 语义，零值一并覆盖）；updated_at 由 autoUpdateTime 维护。
// 前置：a.ID 必须有效（service 层先 GetAgentByID 取得）。
func (s *Store) UpdateAgent(ctx context.Context, a *agentsvc.Agent) error {
	if a.Labels == nil {
		a.Labels = map[string]string{}
	}
	return s.db.WithContext(ctx).Save(a).Error
}

// DeleteAgent 硬删（无软删 mixin：真 DELETE）。agent_tools / agent_knowledge_bases
// 绑定由 FK CASCADE 同步清理；仍有会话（conversations.agent_id FK RESTRICT）时 PG
// 抛 23503，由 service 翻译 ErrAgentInUse。RowsAffected=0（不存在）返回
// gorm.ErrRecordNotFound。
func (s *Store) DeleteAgent(ctx context.Context, id uint64) error {
	res := s.db.WithContext(ctx).Delete(&agentsvc.Agent{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// ---- agent_tools（绑定） ----

// ListToolIDsByAgent 读绑定工具 id 列表（id 升序 = 绑定先后）。
func (s *Store) ListToolIDsByAgent(ctx context.Context, agentID uint64) ([]uint64, error) {
	var ids []uint64
	err := s.db.WithContext(ctx).
		Model(&agentsvc.AgentTool{}).
		Where("agent_id = ?", agentID).
		Order("id").
		Pluck("tool_id", &ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// CountToolsByAgentIDs 列表聚合用批量计数：绑定工具数按 Agent 分组
// （GROUP BY + 聚合，一条查询覆盖当页全部 id）。map 无键 = 0。
// IN 而非 ANY：GORM 对 slice 参数按逗号展开，`= ANY($1,$2)` 是非法语法
// （provider CountEnabledModelsByProviderIDs 同款写法；页大小 ≤100 在 IN 上限内）。
func (s *Store) CountToolsByAgentIDs(ctx context.Context, ids []uint64) (map[uint64]int64, error) {
	counts := make(map[uint64]int64, len(ids))
	if len(ids) == 0 {
		return counts, nil
	}
	var rows []struct {
		AgentID uint64
		Cnt     int64
	}
	err := s.db.WithContext(ctx).
		Model(&agentsvc.AgentTool{}).
		Select("agent_id, COUNT(*) AS cnt").
		Where("agent_id IN ?", ids).
		Group("agent_id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		counts[r.AgentID] = r.Cnt
	}
	return counts, nil
}

// DeleteToolsByAgent 清空绑定（硬删，append-only 表无软删语义）。
func (s *Store) DeleteToolsByAgent(ctx context.Context, agentID uint64) error {
	return s.db.WithContext(ctx).
		Where("agent_id = ?", agentID).
		Delete(&agentsvc.AgentTool{}).Error
}

// CreateTools 批量绑定：GORM 切片插入 = 单条多 VALUES INSERT；空列表直接返回。
// tool_id 不存在时 FK 23503 由 service 层翻译（本期工具存在性的唯一校验机制）。
func (s *Store) CreateTools(ctx context.Context, agentID uint64, toolIDs []uint64) error {
	if len(toolIDs) == 0 {
		return nil
	}
	rows := make([]agentsvc.AgentTool, 0, len(toolIDs))
	for _, tid := range toolIDs {
		rows = append(rows, agentsvc.AgentTool{AgentID: agentID, ToolID: tid})
	}
	return s.db.WithContext(ctx).Create(&rows).Error
}

// ---- agent_knowledge_bases（KB 绑定） ----

// ListKBIDsByAgent 读绑定 KB id 列表（knowledge_base_id 升序——复合 PK 表无代理 id，
// 按键列排序保证顺序稳定，chat 检索注入依赖该确定性）。
func (s *Store) ListKBIDsByAgent(ctx context.Context, agentID uint64) ([]uint64, error) {
	var ids []uint64
	err := s.db.WithContext(ctx).
		Model(&agentsvc.AgentKnowledgeBase{}).
		Where("agent_id = ?", agentID).
		Order("knowledge_base_id").
		Pluck("knowledge_base_id", &ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// CountKBsByAgentIDs 列表聚合用批量计数（GROUP BY 一条查询覆盖当页，防 N+1；
// IN 写法理由同 CountToolsByAgentIDs）。
func (s *Store) CountKBsByAgentIDs(ctx context.Context, ids []uint64) (map[uint64]int64, error) {
	counts := make(map[uint64]int64, len(ids))
	if len(ids) == 0 {
		return counts, nil
	}
	var rows []struct {
		AgentID uint64
		Cnt     int64
	}
	err := s.db.WithContext(ctx).
		Model(&agentsvc.AgentKnowledgeBase{}).
		Select("agent_id, COUNT(*) AS cnt").
		Where("agent_id IN ?", ids).
		Group("agent_id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		counts[r.AgentID] = r.Cnt
	}
	return counts, nil
}

// DeleteKBsByAgent 清空绑定（硬删；DELETE 带 WHERE，仓规）。
func (s *Store) DeleteKBsByAgent(ctx context.Context, agentID uint64) error {
	return s.db.WithContext(ctx).
		Where("agent_id = ?", agentID).
		Delete(&agentsvc.AgentKnowledgeBase{}).Error
}

// CreateKBs 批量绑定 KB：切片插入 = 单条多 VALUES INSERT；空列表直接返回。
// kb_id 不存在时 FK 23503 由 service 层翻译 ErrKnowledgeBaseNotFound。
func (s *Store) CreateKBs(ctx context.Context, agentID uint64, kbIDs []uint64) error {
	if len(kbIDs) == 0 {
		return nil
	}
	rows := make([]agentsvc.AgentKnowledgeBase, 0, len(kbIDs))
	for _, kid := range kbIDs {
		rows = append(rows, agentsvc.AgentKnowledgeBase{AgentID: agentID, KnowledgeBaseID: kid})
	}
	return s.db.WithContext(ctx).Create(&rows).Error
}

// ---- agent_skills（运维技能绑定，00024） ----

// ListSkillIDsByAgent 读绑定技能 id 列表（skill_id 升序，顺序稳定）。
func (s *Store) ListSkillIDsByAgent(ctx context.Context, agentID uint64) ([]uint64, error) {
	var ids []uint64
	err := s.db.WithContext(ctx).
		Model(&agentsvc.AgentSkill{}).
		Where("agent_id = ?", agentID).
		Order("skill_id").
		Pluck("skill_id", &ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// CountSkillsByAgentIDs 列表聚合用批量计数（GROUP BY 单 SQL，防 N+1）。
func (s *Store) CountSkillsByAgentIDs(ctx context.Context, ids []uint64) (map[uint64]int64, error) {
	counts := make(map[uint64]int64, len(ids))
	if len(ids) == 0 {
		return counts, nil
	}
	var rows []struct {
		AgentID uint64
		Cnt     int64
	}
	err := s.db.WithContext(ctx).
		Model(&agentsvc.AgentSkill{}).
		Select("agent_id, COUNT(*) AS cnt").
		Where("agent_id IN ?", ids).
		Group("agent_id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		counts[r.AgentID] = r.Cnt
	}
	return counts, nil
}

// DeleteSkillsByAgent 清空某 Agent 的全部技能绑定（硬删，带 WHERE）。
func (s *Store) DeleteSkillsByAgent(ctx context.Context, agentID uint64) error {
	return s.db.WithContext(ctx).
		Where("agent_id = ?", agentID).
		Delete(&agentsvc.AgentSkill{}).Error
}

// CreateSkills 批量绑定技能；空列表直接返回。skill_id 不存在时 FK 23503 由 service 翻译。
func (s *Store) CreateSkills(ctx context.Context, agentID uint64, skillIDs []uint64) error {
	if len(skillIDs) == 0 {
		return nil
	}
	rows := make([]agentsvc.AgentSkill, 0, len(skillIDs))
	for _, sid := range skillIDs {
		rows = append(rows, agentsvc.AgentSkill{AgentID: agentID, SkillID: sid})
	}
	return s.db.WithContext(ctx).Create(&rows).Error
}

// ---- agent_mcp_servers（MCP Server 整服绑定，00024） ----

// ListMCPServerIDsByAgent 读绑定 MCP Server id 列表（mcp_server_id 升序）。
func (s *Store) ListMCPServerIDsByAgent(ctx context.Context, agentID uint64) ([]uint64, error) {
	var ids []uint64
	err := s.db.WithContext(ctx).
		Model(&agentsvc.AgentMCPServer{}).
		Where("agent_id = ?", agentID).
		Order("mcp_server_id").
		Pluck("mcp_server_id", &ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// CountMCPServersByAgentIDs 列表聚合用批量计数（GROUP BY 单 SQL，防 N+1）。
func (s *Store) CountMCPServersByAgentIDs(ctx context.Context, ids []uint64) (map[uint64]int64, error) {
	counts := make(map[uint64]int64, len(ids))
	if len(ids) == 0 {
		return counts, nil
	}
	var rows []struct {
		AgentID uint64
		Cnt     int64
	}
	err := s.db.WithContext(ctx).
		Model(&agentsvc.AgentMCPServer{}).
		Select("agent_id, COUNT(*) AS cnt").
		Where("agent_id IN ?", ids).
		Group("agent_id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		counts[r.AgentID] = r.Cnt
	}
	return counts, nil
}

// DeleteMCPServersByAgent 清空某 Agent 的全部 MCP Server 绑定（硬删，带 WHERE）。
func (s *Store) DeleteMCPServersByAgent(ctx context.Context, agentID uint64) error {
	return s.db.WithContext(ctx).
		Where("agent_id = ?", agentID).
		Delete(&agentsvc.AgentMCPServer{}).Error
}

// CreateMCPServers 批量绑定 MCP Server；空列表直接返回。mcp_server_id 不存在时 FK 23503 由 service 翻译。
func (s *Store) CreateMCPServers(ctx context.Context, agentID uint64, serverIDs []uint64) error {
	if len(serverIDs) == 0 {
		return nil
	}
	rows := make([]agentsvc.AgentMCPServer, 0, len(serverIDs))
	for _, sid := range serverIDs {
		rows = append(rows, agentsvc.AgentMCPServer{AgentID: agentID, MCPServerID: sid})
	}
	return s.db.WithContext(ctx).Create(&rows).Error
}

// ---- agent_workflow_tools（task 型工作流虚拟工具绑定，00026） ----

// ListWorkflowToolsByAgent 读某 Agent 绑定的 task 型工作流明细（含 tool_alias，按 workflow_id 升序）。
func (s *Store) ListWorkflowToolsByAgent(ctx context.Context, agentID uint64) ([]agentsvc.AgentWorkflowTool, error) {
	var rows []agentsvc.AgentWorkflowTool
	err := s.db.WithContext(ctx).
		Select(selectAgentWorkflowTool).
		Where("agent_id = ?", agentID).
		Order("workflow_id").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// SyncWorkflowTools 同步某 Agent 的 task 型工作流绑定：
//   - 空列表按 agent_id 硬删全清；
//   - 非空先删不在集合内的旧行，再批量 INSERT ... ON CONFLICT (agent_id, workflow_id) DO NOTHING，
//     保留未解绑行的 tool_alias 与 created_at。workflow_id 不存在时 FK 23503 原样上抛由 service 翻译。
func (s *Store) SyncWorkflowTools(ctx context.Context, agentID uint64, workflowIDs []uint64) error {
	if len(workflowIDs) == 0 {
		return s.db.WithContext(ctx).
			Where("agent_id = ?", agentID).
			Delete(&agentsvc.AgentWorkflowTool{}).Error
	}
	if err := s.db.WithContext(ctx).
		Where("agent_id = ? AND workflow_id NOT IN ?", agentID, workflowIDs).
		Delete(&agentsvc.AgentWorkflowTool{}).Error; err != nil {
		return err
	}
	rows := make([]agentsvc.AgentWorkflowTool, 0, len(workflowIDs))
	for _, wid := range workflowIDs {
		rows = append(rows, agentsvc.AgentWorkflowTool{AgentID: agentID, WorkflowID: wid})
	}
	return s.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "agent_id"}, {Name: "workflow_id"}},
			DoNothing: true,
		}).
		Create(&rows).Error
}

// ---- agent_test_traces（单专家独立试跑 Trace，00024） ----

// CreateTestTrace 落盘单专家试跑 Trace；Events 为 nil 时归一为空切片（防 JSON null）。
func (s *Store) CreateTestTrace(ctx context.Context, trace *agentsvc.AgentTestTrace) error {
	if trace.Events == nil {
		trace.Events = make([]agentapi.TraceEventSchema, 0)
	}
	return s.db.WithContext(ctx).Create(trace).Error
}

// ListTestTracesByCursor 游标分页查询某 Agent 的历史试跑摘要（排除 events 大列，禁 OFFSET）：
// WHERE agent_id = $1 [AND (created_at, id) < ($2, $3)] ORDER BY created_at DESC, id DESC LIMIT $n。
func (s *Store) ListTestTracesByCursor(ctx context.Context, agentID uint64, beforeCreatedAt time.Time, beforeID uint64, limit int) ([]agentsvc.AgentTestTrace, error) {
	q := s.db.WithContext(ctx).
		Select(selectTestTraceSummary).
		Where("agent_id = ?", agentID)
	if !beforeCreatedAt.IsZero() {
		q = q.Where("(created_at, id) < (?, ?)", beforeCreatedAt, beforeID)
	}
	var items []agentsvc.AgentTestTrace
	err := q.Order("created_at DESC, id DESC").Limit(limit).Find(&items).Error
	return items, err
}

// GetTestTrace 按 (id, agent_id) 联合条件查单条试跑详情（含 events），防跨 Agent IDOR。
func (s *Store) GetTestTrace(ctx context.Context, agentID, traceID uint64) (*agentsvc.AgentTestTrace, error) {
	var t agentsvc.AgentTestTrace
	err := s.db.WithContext(ctx).
		Select(selectTestTraceDetail).
		Where("id = ? AND agent_id = ?", traceID, agentID).
		First(&t).Error
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// WithTx 事务包装：fn 拿到包装了 tx 句柄的 Store（仍以 service.Store 接口身份传入）。
func (s *Store) WithTx(ctx context.Context, fn func(tx agentsvc.Store) error) error {
	return s.db.WithContext(ctx).Transaction(func(gtx *gorm.DB) error {
		return fn(&Store{db: gtx})
	})
}
