package store

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	guardrailsvc "github.com/Karlsk/murmur/internal/guardrail/service"
	"github.com/Karlsk/murmur/internal/platform/page"
)

func newMockDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	mockDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: mockDB}), &gorm.Config{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = mockDB.Close() })
	return db, mock
}

var (
	groupCols = []string{"id", "name", "description", "safety_mode", "created_by", "created_at", "updated_at"}
	ruleCols  = []string{"id", "permission_group_id", "tool_pattern", "risk_level", "action", "arg_regex", "reason", "priority", "enabled", "created_at", "updated_at"}
	evSumCols = []string{"id", "evidence_id", "run_id", "conversation_id", "message_id", "producer_agent_id", "device_id", "source_type", "source_tool", "args_json", "summary", "raw_truncated", "raw_sha256", "is_error", "blocked_reason", "duration_ms", "collected_at"}
	evDetCols = []string{"id", "evidence_id", "run_id", "conversation_id", "message_id", "producer_agent_id", "device_id", "source_type", "source_tool", "args_json", "summary", "raw_content", "raw_truncated", "raw_sha256", "is_error", "blocked_reason", "duration_ms", "collected_at"}
)

const (
	getGroupSQL    = `SELECT id, name, description, safety_mode, created_by, created_at, updated_at FROM "permission_groups" WHERE "permission_groups"."id" = $1 ORDER BY "permission_groups"."id" LIMIT $2`
	countGroupsSQL = `SELECT count(*) FROM "permission_groups"`
	listGroupsSQL  = `SELECT id, name, description, safety_mode, created_by, created_at, updated_at FROM "permission_groups" ORDER BY id LIMIT $1`
	deleteGroupSQL = `DELETE FROM "permission_groups" WHERE "permission_groups"."id" = $1`

	listRulesSQL   = `SELECT id, permission_group_id, tool_pattern, risk_level, action, arg_regex, reason, priority, enabled, created_at, updated_at FROM "guardrail_rules" WHERE permission_group_id = $1 ORDER BY priority ASC, id ASC`
	countRulesSQL  = `SELECT permission_group_id, COUNT(*) AS cnt FROM "guardrail_rules" WHERE permission_group_id IN ($1,$2) GROUP BY "permission_group_id"`
	deleteRulesSQL = `DELETE FROM "guardrail_rules" WHERE permission_group_id = $1`

	getEvidenceByEIDSQL = `SELECT id, evidence_id, run_id, conversation_id, message_id, producer_agent_id, device_id, source_type, source_tool, args_json, summary, raw_content, raw_truncated, raw_sha256, is_error, blocked_reason, duration_ms, collected_at FROM "tool_evidences" WHERE evidence_id = $1 ORDER BY "tool_evidences"."id" LIMIT $2`
	listEvIDsByRunIDSQL = `SELECT "evidence_id" FROM "tool_evidences" WHERE run_id = $1 AND evidence_id IN ($2,$3)`
	listEvByRunIDSQL    = `SELECT id, evidence_id, run_id, conversation_id, message_id, producer_agent_id, device_id, source_type, source_tool, args_json, summary, raw_truncated, raw_sha256, is_error, blocked_reason, duration_ms, collected_at FROM "tool_evidences" WHERE run_id = $1 ORDER BY id ASC`
	listEvByConvMsgSQL  = `SELECT id, evidence_id, run_id, conversation_id, message_id, producer_agent_id, device_id, source_type, source_tool, args_json, summary, raw_truncated, raw_sha256, is_error, blocked_reason, duration_ms, collected_at FROM "tool_evidences" WHERE conversation_id = $1 AND message_id = $2 ORDER BY id ASC`
)

func TestPermissionGroupCRUD(t *testing.T) {
	now := time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC)

	t.Run("CreateGroup", func(t *testing.T) {
		db, mock := newMockDB(t)
		s := New(db)
		mock.ExpectBegin()
		mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "permission_groups"`)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(1, now, now))
		mock.ExpectCommit()

		g := &guardrailsvc.PermissionGroup{Name: "ro-default", SafetyMode: "STRICT_READ_ONLY"}
		require.NoError(t, s.CreateGroup(context.Background(), g))
		assert.Equal(t, uint64(1), g.ID)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("GetGroupByID", func(t *testing.T) {
		db, mock := newMockDB(t)
		s := New(db)
		mock.ExpectQuery(regexp.QuoteMeta(getGroupSQL)).
			WithArgs(uint64(1), 1).
			WillReturnRows(sqlmock.NewRows(groupCols).AddRow(1, "ro-default", "只读组", "STRICT_READ_ONLY", "admin", now, now))

		g, err := s.GetGroupByID(context.Background(), 1)
		require.NoError(t, err)
		assert.Equal(t, "ro-default", g.Name)
		assert.Equal(t, "STRICT_READ_ONLY", g.SafetyMode)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("ListGroups", func(t *testing.T) {
		db, mock := newMockDB(t)
		s := New(db)
		mock.ExpectQuery(regexp.QuoteMeta(countGroupsSQL)).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		mock.ExpectQuery(regexp.QuoteMeta(listGroupsSQL)).
			WithArgs(20).
			WillReturnRows(sqlmock.NewRows(groupCols).AddRow(1, "ro-default", "", "STRICT_READ_ONLY", "admin", now, now))

		res, err := s.ListGroups(context.Background(), page.NewOffset(1, 20))
		require.NoError(t, err)
		assert.Equal(t, int64(1), res.Total)
		assert.Len(t, res.Items, 1)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("UpdateGroup and DeleteGroup", func(t *testing.T) {
		db, mock := newMockDB(t)
		s := New(db)
		mock.ExpectBegin()
		mock.ExpectExec(`UPDATE "permission_groups" SET`).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		g := &guardrailsvc.PermissionGroup{Name: "ro-v2", SafetyMode: "APPROVAL_ON_WRITE"}
		g.ID = 1
		require.NoError(t, s.UpdateGroup(context.Background(), g))

		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(deleteGroupSQL)).WithArgs(uint64(1)).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()
		require.NoError(t, s.DeleteGroup(context.Background(), 1))

		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(deleteGroupSQL)).WithArgs(uint64(999)).WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectCommit()
		assert.ErrorIs(t, s.DeleteGroup(context.Background(), 999), gorm.ErrRecordNotFound)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestGuardrailRulesStore(t *testing.T) {
	now := time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC)

	t.Run("List / Count / Delete / Create", func(t *testing.T) {
		db, mock := newMockDB(t)
		s := New(db)

		mock.ExpectQuery(regexp.QuoteMeta(listRulesSQL)).
			WithArgs(uint64(1)).
			WillReturnRows(sqlmock.NewRows(ruleCols).AddRow(10, 1, "display_*", "L0_READ_ONLY", "allow", "", "", 10, true, now, now))
		rules, err := s.ListRulesByGroup(context.Background(), 1)
		require.NoError(t, err)
		assert.Len(t, rules, 1)
		assert.Equal(t, "display_*", rules[0].ToolPattern)

		mock.ExpectQuery(regexp.QuoteMeta(countRulesSQL)).
			WithArgs(uint64(1), uint64(2)).
			WillReturnRows(sqlmock.NewRows([]string{"permission_group_id", "cnt"}).AddRow(1, 3))
		counts, err := s.CountRulesByGroupIDs(context.Background(), []uint64{1, 2})
		require.NoError(t, err)
		assert.Equal(t, map[uint64]int64{1: 3}, counts)

		emptyCounts, err := s.CountRulesByGroupIDs(context.Background(), nil)
		require.NoError(t, err)
		assert.Empty(t, emptyCounts)

		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(deleteRulesSQL)).WithArgs(uint64(1)).WillReturnResult(sqlmock.NewResult(0, 2))
		mock.ExpectCommit()
		require.NoError(t, s.DeleteRulesByGroup(context.Background(), 1))

		require.NoError(t, s.CreateRules(context.Background(), nil))

		mock.ExpectBegin()
		mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "guardrail_rules"`)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(11, now, now))
		mock.ExpectCommit()
		require.NoError(t, s.CreateRules(context.Background(), []guardrailsvc.GuardrailRule{
			{PermissionGroupID: 1, ToolPattern: "*", RiskLevel: "L2_HIGH_CHANGE", Action: "deny", Priority: 100, Enabled: true},
		}))
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("WithTx rollback", func(t *testing.T) {
		db, mock := newMockDB(t)
		s := New(db)
		boom := errors.New("boom")
		mock.ExpectBegin()
		mock.ExpectRollback()
		assert.ErrorIs(t, s.WithTx(context.Background(), func(tx guardrailsvc.Store) error { return boom }), boom)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestToolEvidencesStore(t *testing.T) {
	now := time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC)

	t.Run("CreateEvidence 归一 nil ArgsJSON", func(t *testing.T) {
		db, mock := newMockDB(t)
		s := New(db)
		mock.ExpectBegin()
		mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "tool_evidences"`)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "collected_at"}).AddRow(100, now))
		mock.ExpectCommit()

		ev := &guardrailsvc.ToolEvidence{EvidenceID: "ev_01TEST", SourceType: "mcp", SourceTool: "s1__show", RawSHA256: "abc"}
		require.NoError(t, s.CreateEvidence(context.Background(), ev))
		assert.NotNil(t, ev.ArgsJSON)
		assert.Equal(t, uint64(100), ev.ID)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("GetEvidenceByEID / ListEvidenceIDsByRunID / ListByRunID / ListByConvMsg", func(t *testing.T) {
		db, mock := newMockDB(t)
		s := New(db)

		mock.ExpectQuery(regexp.QuoteMeta(getEvidenceByEIDSQL)).
			WithArgs("ev_01TEST", 1).
			WillReturnRows(sqlmock.NewRows(evDetCols).AddRow(100, "ev_01TEST", 10, nil, nil, 7, "", "mcp", "s1__show", `{"vrf":"default"}`, "ok", "full output", false, "sha", false, "", 12, now))
		ev, err := s.GetEvidenceByEID(context.Background(), "ev_01TEST")
		require.NoError(t, err)
		assert.Equal(t, "full output", ev.RawContent)

		mock.ExpectQuery(regexp.QuoteMeta(listEvIDsByRunIDSQL)).
			WithArgs(uint64(10), "ev_A", "ev_B").
			WillReturnRows(sqlmock.NewRows([]string{"evidence_id"}).AddRow("ev_A"))
		found, err := s.ListEvidenceIDsByRunID(context.Background(), 10, []string{"ev_A", "ev_B"})
		require.NoError(t, err)
		assert.Equal(t, []string{"ev_A"}, found)

		mock.ExpectQuery(regexp.QuoteMeta(listEvByRunIDSQL)).
			WithArgs(uint64(10)).
			WillReturnRows(sqlmock.NewRows(evSumCols).AddRow(100, "ev_01TEST", 10, nil, nil, 7, "", "mcp", "s1__show", `{}`, "ok", false, "sha", false, "", 12, now))
		byRun, err := s.ListEvidencesByRunID(context.Background(), 10)
		require.NoError(t, err)
		assert.Len(t, byRun, 1)

		mock.ExpectQuery(regexp.QuoteMeta(listEvByConvMsgSQL)).
			WithArgs(uint64(5), uint64(9)).
			WillReturnRows(sqlmock.NewRows(evSumCols).AddRow(101, "ev_02TEST", nil, 5, 9, 7, "", "mcp", "s1__show", `{}`, "ok", false, "sha", false, "", 15, now))
		byMsg, err := s.ListEvidencesByConvMsg(context.Background(), 5, 9)
		require.NoError(t, err)
		assert.Len(t, byMsg, 1)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}
