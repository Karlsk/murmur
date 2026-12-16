package store

import (
	"context"
	"database/sql/driver"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	agentsvc "github.com/Karlsk/murmur/internal/agent/service"
	"github.com/Karlsk/murmur/internal/platform/page"
)

// store 测试：sqlmock 注入 mock DB，验证 GORM 生成的 SQL 形态（显式列 / WHERE /
// ORDER BY / 真删 DELETE）与错误原样上抛；业务翻译（哨兵 / 23503）在 service 层测试覆盖。

func newMockDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	mockDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: mockDB}), &gorm.Config{})
	if err != nil {
		t.Fatalf("gorm open: %v", err)
	}
	t.Cleanup(func() { mockDB.Close() })
	return db, mock
}

// 列清单（与 store.go 的 selectAgent 一致，供 NewRows 用）。
var agentCols = []string{
	"id", "name", "description", "model_id", "fallback_model_id", "system_prompt",
	"temperature", "max_output_tokens", "max_context_turns", "enabled",
	"rag_top_k", "rag_min_similarity", "workflow_id",
	"role", "runtime_kind", "when_to_use", "max_rounds", "permission_group_id", "labels",
	"created_at", "updated_at",
}

// avals 展开为 agents 一行（列序 = agentCols）；基础列填典型值，变体由参数带入。
// max_context_turns=10 / enabled=true / rag 3、0.75 / role=specialist / runtime_kind=local_react / max_rounds=8。
func avals(id, modelID uint64, fallback, maxTok *int64, wf *uint64, now time.Time) []driver.Value {
	return []driver.Value{
		id, "客服助手", "回答售后问题", modelID, fallback, "你是售后客服",
		0.7, maxTok, 10, true, 3, 0.75, wf,
		"specialist", "local_react", "售后咨询", 8, nil, `{"domain":"support"}`,
		now, now,
	}
}

// agentRows 单行 agents 结果集。
func agentRows(vals []driver.Value) *sqlmock.Rows {
	return sqlmock.NewRows(agentCols).AddRow(vals...)
}

const getAgentByIDSQL = `SELECT id, name, description, model_id, fallback_model_id, system_prompt, temperature, max_output_tokens, max_context_turns, enabled, rag_top_k, rag_min_similarity, workflow_id, role, runtime_kind, when_to_use, max_rounds, permission_group_id, labels, created_at, updated_at FROM "agents" WHERE "agents"."id" = $1 ORDER BY "agents"."id" LIMIT $2`

const listAgentsCountSQL = `SELECT count(*) FROM "agents"`

const listAgentsRoleCountSQL = `SELECT count(*) FROM "agents" WHERE role = $1`

const listAgentsPageSQL = `SELECT id, name, description, model_id, fallback_model_id, system_prompt, temperature, max_output_tokens, max_context_turns, enabled, rag_top_k, rag_min_similarity, workflow_id, role, runtime_kind, when_to_use, max_rounds, permission_group_id, labels, created_at, updated_at FROM "agents" ORDER BY id LIMIT $1`

const listAgentsRolePageSQL = `SELECT id, name, description, model_id, fallback_model_id, system_prompt, temperature, max_output_tokens, max_context_turns, enabled, rag_top_k, rag_min_similarity, workflow_id, role, runtime_kind, when_to_use, max_rounds, permission_group_id, labels, created_at, updated_at FROM "agents" WHERE role = $1 ORDER BY id LIMIT $2`

const listAgentsByIDsSQL = `SELECT id, name, description, model_id, fallback_model_id, system_prompt, temperature, max_output_tokens, max_context_turns, enabled, rag_top_k, rag_min_similarity, workflow_id, role, runtime_kind, when_to_use, max_rounds, permission_group_id, labels, created_at, updated_at FROM "agents" WHERE id IN ($1,$2) ORDER BY id`

const deleteAgentSQL = `DELETE FROM "agents" WHERE "agents"."id" = $1`

const listToolIDsSQL = `SELECT "tool_id" FROM "agent_tools" WHERE agent_id = $1 ORDER BY id`

const deleteToolsSQL = `DELETE FROM "agent_tools" WHERE agent_id = $1`

const listKBIDsSQL = `SELECT "knowledge_base_id" FROM "agent_knowledge_bases" WHERE agent_id = $1 ORDER BY knowledge_base_id`

const deleteKBsSQL = `DELETE FROM "agent_knowledge_bases" WHERE agent_id = $1`

const countKBsSQL = `SELECT agent_id, COUNT(*) AS cnt FROM "agent_knowledge_bases" WHERE agent_id IN ($1,$2) GROUP BY "agent_id"`

const listSkillIDsSQL = `SELECT "skill_id" FROM "agent_skills" WHERE agent_id = $1 ORDER BY skill_id`

const deleteSkillsSQL = `DELETE FROM "agent_skills" WHERE agent_id = $1`

const countSkillsSQL = `SELECT agent_id, COUNT(*) AS cnt FROM "agent_skills" WHERE agent_id IN ($1,$2) GROUP BY "agent_id"`

const listMCPServerIDsSQL = `SELECT "mcp_server_id" FROM "agent_mcp_servers" WHERE agent_id = $1 ORDER BY mcp_server_id`

const deleteMCPServersSQL = `DELETE FROM "agent_mcp_servers" WHERE agent_id = $1`

const countMCPServersSQL = `SELECT agent_id, COUNT(*) AS cnt FROM "agent_mcp_servers" WHERE agent_id IN ($1,$2) GROUP BY "agent_id"`

// ---- agent ----

func TestCreateAgent(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	now := time.Now()
	wf := uint64(3)
	mock.ExpectBegin()
	// spec 05：INSERT 列清单须含 workflow_id（漏列 → 绑定静默丢）。
	mock.ExpectQuery(`INSERT INTO "agents".*workflow_id`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(1, now, now))
	mock.ExpectCommit()

	a := &agentsvc.Agent{Name: "客服助手", ModelID: 5, SystemPrompt: "你是售后客服", Temperature: 0.7, WorkflowID: &wf}
	err := s.CreateAgent(context.Background(), a)
	assert.NoError(t, err)
	assert.Equal(t, uint64(1), a.ID) // RETURNING 回填主键
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestCreateAgentError(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "agents"`)).
		WillReturnError(errors.New("fk violation"))
	mock.ExpectRollback()

	err := s.CreateAgent(context.Background(), &agentsvc.Agent{Name: "x", ModelID: 5})
	assert.Error(t, err) // 原样上抛，翻译在 service 层
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestGetAgentByID(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	now := time.Now()
	maxTok := int64(4096)
	mock.ExpectQuery(regexp.QuoteMeta(getAgentByIDSQL)).
		WithArgs(uint64(1), 1).
		WillReturnRows(agentRows(avals(1, 5, nil, &maxTok, nil, now)))

	a, err := s.GetAgentByID(context.Background(), 1)
	assert.NoError(t, err)
	assert.Equal(t, "客服助手", a.Name)
	assert.Equal(t, uint64(5), a.ModelID)
	assert.Nil(t, a.FallbackModelID, "未设置备用模型 → nil")
	assert.Nil(t, a.WorkflowID, "未绑定工作流 → nil")
	assert.Equal(t, int64(4096), *a.MaxOutputTokens)
	assert.Equal(t, 3, a.RAGTopK, "rag_top_k 须在列清单内（漏列 → 恒零值，chat 读不到配置）")
	assert.Equal(t, 0.75, a.RAGMinSimilarity, "rag_min_similarity 须在列清单内")
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestGetAgentByID_WorkflowID(t *testing.T) {
	// spec 05：workflow_id 须在 selectAgent 列清单内——漏列 → 恒 nil，
	// 绑定被静默丢（同 rag_top_k 注释的坑）。
	db, mock := newMockDB(t)
	s := New(db)
	now := time.Now()
	wf := uint64(3)
	mock.ExpectQuery(regexp.QuoteMeta(getAgentByIDSQL)).
		WithArgs(uint64(1), 1).
		WillReturnRows(agentRows(avals(1, 5, nil, nil, &wf, now)))

	a, err := s.GetAgentByID(context.Background(), 1)
	assert.NoError(t, err)
	if assert.NotNil(t, a.WorkflowID, "workflow_id 扫描回填") {
		assert.Equal(t, uint64(3), *a.WorkflowID)
	}
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestGetAgentByIDNotFound(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectQuery(regexp.QuoteMeta(getAgentByIDSQL)).
		WithArgs(uint64(999), 1).
		WillReturnError(gorm.ErrRecordNotFound)

	_, err := s.GetAgentByID(context.Background(), 999)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestListAgents(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	now := time.Now()
	mock.ExpectQuery(regexp.QuoteMeta(listAgentsCountSQL)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(regexp.QuoteMeta(listAgentsPageSQL)).
		WillReturnRows(sqlmock.NewRows(agentCols).
			AddRow(avals(1, 5, nil, nil, nil, now)...).
			AddRow(avals(2, 6, nil, nil, nil, now)...))

	res, err := s.ListAgents(context.Background(), page.NewOffset(1, 20), "")
	assert.NoError(t, err)
	assert.Len(t, res.Items, 2)
	assert.Equal(t, int64(2), res.Total)
	assert.Equal(t, "客服助手", res.Items[0].Name) // id 升序
	assert.Equal(t, 3, res.Items[0].RAGTopK)
	assert.Equal(t, 0.75, res.Items[0].RAGMinSimilarity)
	assert.Equal(t, "specialist", res.Items[0].Role)
	assert.Equal(t, "local_react", res.Items[0].RuntimeKind)
	assert.Equal(t, 8, res.Items[0].MaxRounds)
	assert.Equal(t, map[string]string{"domain": "support"}, res.Items[0].Labels)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestListAgentsWithRole(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	now := time.Now()
	mock.ExpectQuery(regexp.QuoteMeta(listAgentsRoleCountSQL)).
		WithArgs("specialist").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta(listAgentsRolePageSQL)).
		WithArgs("specialist", 20).
		WillReturnRows(sqlmock.NewRows(agentCols).
			AddRow(avals(1, 5, nil, nil, nil, now)...))

	res, err := s.ListAgents(context.Background(), page.NewOffset(1, 20), "specialist")
	assert.NoError(t, err)
	assert.Len(t, res.Items, 1)
	assert.Equal(t, int64(1), res.Total)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestListAgentsByIDs(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	now := time.Now()
	mock.ExpectQuery(regexp.QuoteMeta(listAgentsByIDsSQL)).
		WithArgs(uint64(1), uint64(2)).
		WillReturnRows(sqlmock.NewRows(agentCols).
			AddRow(avals(1, 5, nil, nil, nil, now)...).
			AddRow(avals(2, 6, nil, nil, nil, now)...))

	items, err := s.ListAgentsByIDs(context.Background(), []uint64{1, 2})
	assert.NoError(t, err)
	assert.Len(t, items, 2)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestListAgentsByIDsEmpty(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	items, err := s.ListAgentsByIDs(context.Background(), nil)
	assert.NoError(t, err)
	assert.Empty(t, items)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestListAgentsCountError(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectQuery(regexp.QuoteMeta(listAgentsCountSQL)).
		WillReturnError(errors.New("count failed"))

	_, err := s.ListAgents(context.Background(), page.NewOffset(1, 20), "")
	assert.Error(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestUpdateAgent(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectBegin()
	// Save 全量 UPDATE（PUT 语义，零值一并覆盖）；参数序不定，故不校参。
	// spec 05：SET 列清单须含 workflow_id（PUT 解绑 = 写 NULL 也走该列）。
	mock.ExpectExec(`UPDATE "agents" SET.*workflow_id`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	a := &agentsvc.Agent{Name: "改名的助手", ModelID: 6, SystemPrompt: "新提示词", Temperature: 0.2}
	a.ID = 1
	err := s.UpdateAgent(context.Background(), a)
	assert.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestDeleteAgent(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectBegin()
	// 硬删（无软删 mixin）：真 DELETE；绑定行由 FK CASCADE 清理（PG 侧行为，不在此断言）。
	mock.ExpectExec(regexp.QuoteMeta(deleteAgentSQL)).
		WithArgs(uint64(1)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	err := s.DeleteAgent(context.Background(), 1)
	assert.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestDeleteAgentNotFound(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(deleteAgentSQL)).
		WithArgs(uint64(999)).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	err := s.DeleteAgent(context.Background(), 999)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// ---- agent_tools（绑定） ----

func TestListToolIDsByAgent(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectQuery(regexp.QuoteMeta(listToolIDsSQL)).
		WithArgs(uint64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"tool_id"}).AddRow(10).AddRow(12))

	ids, err := s.ListToolIDsByAgent(context.Background(), 1)
	assert.NoError(t, err)
	assert.Equal(t, []uint64{10, 12}, ids)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestDeleteToolsByAgent(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(deleteToolsSQL)).
		WithArgs(uint64(1)).
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectCommit()

	err := s.DeleteToolsByAgent(context.Background(), 1)
	assert.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestCreateTools(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	now := time.Now()
	mock.ExpectBegin()
	// 切片插入 = 单条多 VALUES INSERT（两条 VALUES 一次往返）。
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "agent_tools"`)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(1, now).AddRow(2, now))
	mock.ExpectCommit()

	err := s.CreateTools(context.Background(), 1, []uint64{10, 12})
	assert.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestCreateToolsEmpty(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)

	err := s.CreateTools(context.Background(), 1, nil)
	assert.NoError(t, err)                        // 空列表零 SQL
	assert.NoError(t, mock.ExpectationsWereMet()) // 且不产生任何期望
}

// ---- agent_knowledge_bases（KB 绑定；CreateKBs 的 FK 23503 翻译在 service 层测） ----

func TestListKBIDsByAgent(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectQuery(regexp.QuoteMeta(listKBIDsSQL)).
		WithArgs(uint64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"knowledge_base_id"}).AddRow(7).AddRow(8))

	ids, err := s.ListKBIDsByAgent(context.Background(), 1)
	assert.NoError(t, err)
	assert.Equal(t, []uint64{7, 8}, ids)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestCountKBsByAgentIDs(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectQuery(regexp.QuoteMeta(countKBsSQL)).
		WithArgs(uint64(1), uint64(2)).
		WillReturnRows(sqlmock.NewRows([]string{"agent_id", "cnt"}).AddRow(1, 2))

	counts, err := s.CountKBsByAgentIDs(context.Background(), []uint64{1, 2})
	assert.NoError(t, err)
	assert.Equal(t, map[uint64]int64{1: 2}, counts) // 无键 agent=2 → 0
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestCountKBsByAgentIDsEmpty(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)

	counts, err := s.CountKBsByAgentIDs(context.Background(), nil)
	assert.NoError(t, err)
	assert.Empty(t, counts) // 空页零 SQL
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestDeleteKBsByAgent(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(deleteKBsSQL)).
		WithArgs(uint64(1)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	err := s.DeleteKBsByAgent(context.Background(), 1)
	assert.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestCreateKBs(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectBegin()
	// 切片插入 = 单条多 VALUES INSERT（复合 PK 表无代理 id，仅回填 created_at）。
	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO "agent_knowledge_bases"`)).
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectCommit()

	err := s.CreateKBs(context.Background(), 1, []uint64{7, 8})
	assert.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestCreateKBsEmpty(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)

	err := s.CreateKBs(context.Background(), 1, nil)
	assert.NoError(t, err) // 空列表零 SQL
	assert.NoError(t, mock.ExpectationsWereMet())
}

// ---- agent_skills（技能绑定，00024） ----

func TestListSkillIDsByAgent(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectQuery(regexp.QuoteMeta(listSkillIDsSQL)).
		WithArgs(uint64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"skill_id"}).AddRow(10).AddRow(20))

	ids, err := s.ListSkillIDsByAgent(context.Background(), 1)
	assert.NoError(t, err)
	assert.Equal(t, []uint64{10, 20}, ids)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestCountSkillsByAgentIDs(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectQuery(regexp.QuoteMeta(countSkillsSQL)).
		WithArgs(uint64(1), uint64(2)).
		WillReturnRows(sqlmock.NewRows([]string{"agent_id", "cnt"}).AddRow(1, 3))

	counts, err := s.CountSkillsByAgentIDs(context.Background(), []uint64{1, 2})
	assert.NoError(t, err)
	assert.Equal(t, map[uint64]int64{1: 3}, counts)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestCountSkillsByAgentIDsEmpty(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	counts, err := s.CountSkillsByAgentIDs(context.Background(), nil)
	assert.NoError(t, err)
	assert.Empty(t, counts)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestDeleteSkillsByAgent(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(deleteSkillsSQL)).
		WithArgs(uint64(1)).
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectCommit()

	assert.NoError(t, s.DeleteSkillsByAgent(context.Background(), 1))
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestCreateSkills(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	now := time.Now()
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "agent_skills"`)).
		WillReturnRows(sqlmock.NewRows([]string{"created_at"}).AddRow(now).AddRow(now))
	mock.ExpectCommit()

	assert.NoError(t, s.CreateSkills(context.Background(), 1, []uint64{10, 20}))
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestCreateSkillsEmpty(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	assert.NoError(t, s.CreateSkills(context.Background(), 1, nil))
	assert.NoError(t, mock.ExpectationsWereMet())
}

// ---- agent_mcp_servers（MCP Server 整服绑定，00024） ----

func TestListMCPServerIDsByAgent(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectQuery(regexp.QuoteMeta(listMCPServerIDsSQL)).
		WithArgs(uint64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"mcp_server_id"}).AddRow(3).AddRow(4))

	ids, err := s.ListMCPServerIDsByAgent(context.Background(), 1)
	assert.NoError(t, err)
	assert.Equal(t, []uint64{3, 4}, ids)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestCountMCPServersByAgentIDs(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectQuery(regexp.QuoteMeta(countMCPServersSQL)).
		WithArgs(uint64(1), uint64(2)).
		WillReturnRows(sqlmock.NewRows([]string{"agent_id", "cnt"}).AddRow(2, 1))

	counts, err := s.CountMCPServersByAgentIDs(context.Background(), []uint64{1, 2})
	assert.NoError(t, err)
	assert.Equal(t, map[uint64]int64{2: 1}, counts)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestCountMCPServersByAgentIDsEmpty(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	counts, err := s.CountMCPServersByAgentIDs(context.Background(), nil)
	assert.NoError(t, err)
	assert.Empty(t, counts)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestDeleteMCPServersByAgent(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(deleteMCPServersSQL)).
		WithArgs(uint64(1)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	assert.NoError(t, s.DeleteMCPServersByAgent(context.Background(), 1))
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestCreateMCPServers(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	now := time.Now()
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "agent_mcp_servers"`)).
		WillReturnRows(sqlmock.NewRows([]string{"created_at"}).AddRow(now).AddRow(now))
	mock.ExpectCommit()

	assert.NoError(t, s.CreateMCPServers(context.Background(), 1, []uint64{3, 4}))
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestCreateMCPServersEmpty(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	assert.NoError(t, s.CreateMCPServers(context.Background(), 1, nil))
	assert.NoError(t, mock.ExpectationsWereMet())
}

// ---- agent_test_traces（单专家试跑 Trace，00024） ----

var traceSummaryCols = []string{
	"id", "agent_id", "agent_name", "status", "prompt", "model_name",
	"rounds", "duration_ms", "output", "error_msg", "created_by", "created_at",
}

var traceDetailCols = append(append([]string(nil), traceSummaryCols...), "events")

const listTracesFirstPageSQL = `SELECT id, agent_id, agent_name, status, prompt, model_name, rounds, duration_ms, output, error_msg, created_by, created_at FROM "agent_test_traces" WHERE agent_id = $1 ORDER BY created_at DESC, id DESC LIMIT $2`

const listTracesWithCursorSQL = `SELECT id, agent_id, agent_name, status, prompt, model_name, rounds, duration_ms, output, error_msg, created_by, created_at FROM "agent_test_traces" WHERE agent_id = $1 AND (created_at, id) < ($2, $3) ORDER BY created_at DESC, id DESC LIMIT $4`

const getTestTraceSQL = `SELECT id, agent_id, agent_name, status, prompt, model_name, rounds, duration_ms, output, error_msg, created_by, created_at, events FROM "agent_test_traces" WHERE id = $1 AND agent_id = $2 ORDER BY "agent_test_traces"."id" LIMIT $3`

func TestCreateTestTrace(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	now := time.Now()
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "agent_test_traces"`)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(101, now))
	mock.ExpectCommit()

	tr := &agentsvc.AgentTestTrace{
		AgentID:   1,
		AgentName: "BGP 路由专家",
		Status:    "succeeded",
		Prompt:    "检查邻居",
		ModelName: "gpt-4o",
		Rounds:    2,
	}
	err := s.CreateTestTrace(context.Background(), tr)
	assert.NoError(t, err)
	assert.Equal(t, uint64(101), tr.ID)
	assert.NotNil(t, tr.Events, "nil Events 归一为非 nil 空切片")
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestListTestTracesByCursor(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	t.Run("首页不含游标条件且排除 events 列", func(t *testing.T) {
		db, mock := newMockDB(t)
		s := New(db)
		mock.ExpectQuery(regexp.QuoteMeta(listTracesFirstPageSQL)).
			WithArgs(uint64(1), 21).
			WillReturnRows(sqlmock.NewRows(traceSummaryCols).
				AddRow(10, 1, "BGP 路由专家", "succeeded", "p1", "gpt-4o", 2, 120, "ok", "", "alice", now))

		items, err := s.ListTestTracesByCursor(context.Background(), 1, time.Time{}, 0, 21)
		assert.NoError(t, err)
		assert.Len(t, items, 1)
		assert.Equal(t, uint64(10), items[0].ID)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("携带游标走 (created_at, id) 行值比较", func(t *testing.T) {
		db, mock := newMockDB(t)
		s := New(db)
		mock.ExpectQuery(regexp.QuoteMeta(listTracesWithCursorSQL)).
			WithArgs(uint64(1), now, uint64(10), 21).
			WillReturnRows(sqlmock.NewRows(traceSummaryCols).
				AddRow(9, 1, "BGP 路由专家", "failed", "p0", "gpt-4o", 1, 50, "", "timeout", "alice", now.Add(-time.Minute)))

		items, err := s.ListTestTracesByCursor(context.Background(), 1, now, 10, 21)
		assert.NoError(t, err)
		assert.Len(t, items, 1)
		assert.Equal(t, uint64(9), items[0].ID)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestGetTestTrace(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	eventsJSON := `[{"seq":1,"type":"llm_call","round":1,"started_at":"2026-12-14T10:00:00Z","duration_ms":30,"status":"succeeded","model":"gpt-4o"}]`
	mock.ExpectQuery(regexp.QuoteMeta(getTestTraceSQL)).
		WithArgs(uint64(10), uint64(1), 1).
		WillReturnRows(sqlmock.NewRows(traceDetailCols).
			AddRow(10, 1, "BGP 路由专家", "succeeded", "p1", "gpt-4o", 1, 30, "ok", "", "alice", now, eventsJSON))

	tr, err := s.GetTestTrace(context.Background(), 1, 10)
	assert.NoError(t, err)
	assert.Equal(t, uint64(10), tr.ID)
	assert.Len(t, tr.Events, 1)
	assert.Equal(t, "llm_call", tr.Events[0].Type)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestWithTx(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(deleteToolsSQL)).
		WithArgs(uint64(1)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	// fn 内拿到的 tx Store 仍是 service.Store 身份（先删后插的更新路径形态）。
	err := s.WithTx(context.Background(), func(tx agentsvc.Store) error {
		return tx.DeleteToolsByAgent(context.Background(), 1)
	})
	assert.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestWithTxRollback(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	boom := errors.New("fn failed")
	mock.ExpectBegin()
	mock.ExpectRollback()

	err := s.WithTx(context.Background(), func(tx agentsvc.Store) error {
		return boom // fn 出错整笔回滚（agent 行 + 绑定行同生共死）
	})
	assert.ErrorIs(t, err, boom)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// ---- agent_workflow_tools（task 型工作流虚拟工具绑定，00026） ----

func TestListWorkflowToolsByAgent(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT agent_id, workflow_id, tool_alias, created_at FROM "agent_workflow_tools" WHERE agent_id = $1 ORDER BY workflow_id`)).
		WithArgs(uint64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"agent_id", "workflow_id", "tool_alias", "created_at"}).
			AddRow(uint64(1), uint64(21), "bgp_check", now).
			AddRow(uint64(1), uint64(22), "", now))

	rows, err := s.ListWorkflowToolsByAgent(context.Background(), 1)
	assert.NoError(t, err)
	assert.Len(t, rows, 2)
	assert.Equal(t, uint64(21), rows[0].WorkflowID)
	assert.Equal(t, "bgp_check", rows[0].ToolAlias)
	assert.Equal(t, uint64(22), rows[1].WorkflowID)
	assert.Equal(t, "", rows[1].ToolAlias)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestSyncWorkflowTools(t *testing.T) {
	t.Run("空集按 agent_id 全量清空", func(t *testing.T) {
		db, mock := newMockDB(t)
		s := New(db)
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "agent_workflow_tools" WHERE agent_id = $1`)).
			WithArgs(uint64(1)).
			WillReturnResult(sqlmock.NewResult(0, 2))
		mock.ExpectCommit()

		assert.NoError(t, s.SyncWorkflowTools(context.Background(), 1, nil))
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("非空集合仅删除移除项，新增项 ON CONFLICT DO NOTHING 保留已有别名与创建时间", func(t *testing.T) {
		db, mock := newMockDB(t)
		s := New(db)
		now := time.Now()
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "agent_workflow_tools" WHERE agent_id = $1 AND workflow_id NOT IN ($2,$3)`)).
			WithArgs(uint64(1), uint64(21), uint64(23)).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		mock.ExpectBegin()
		mock.ExpectQuery(`INSERT INTO "agent_workflow_tools".*ON CONFLICT \("agent_id","workflow_id"\) DO NOTHING`).
			WillReturnRows(sqlmock.NewRows([]string{"created_at"}).AddRow(now))
		mock.ExpectCommit()

		assert.NoError(t, s.SyncWorkflowTools(context.Background(), 1, []uint64{21, 23}))
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("删除阶段报错原样上抛", func(t *testing.T) {
		db, mock := newMockDB(t)
		s := New(db)
		boom := errors.New("delete failed")
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "agent_workflow_tools" WHERE agent_id = $1 AND workflow_id NOT IN ($2)`)).
			WithArgs(uint64(1), uint64(21)).
			WillReturnError(boom)
		mock.ExpectRollback()

		assert.ErrorIs(t, s.SyncWorkflowTools(context.Background(), 1, []uint64{21}), boom)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}
