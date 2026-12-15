package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	guardrailapi "github.com/Karlsk/murmur/internal/guardrail/api"
	mcpapi "github.com/Karlsk/murmur/internal/mcp/api"
	"github.com/Karlsk/murmur/internal/platform/authctx"
	"github.com/Karlsk/murmur/internal/platform/errs"
	"github.com/Karlsk/murmur/internal/platform/page"
	"github.com/Karlsk/murmur/internal/platform/schema"
)

type stubStore struct {
	createGroup  func(ctx context.Context, g *PermissionGroup) error
	getGroup     func(ctx context.Context, id uint64) (*PermissionGroup, error)
	listGroups   func(ctx context.Context, p page.OffsetParams) (page.OffsetResult[PermissionGroup], error)
	updateGroup  func(ctx context.Context, g *PermissionGroup) error
	deleteGroup  func(ctx context.Context, id uint64) error
	listRules    func(ctx context.Context, groupID uint64) ([]GuardrailRule, error)
	countRules   func(ctx context.Context, ids []uint64) (map[uint64]int64, error)
	deleteRules  func(ctx context.Context, groupID uint64) error
	createRules  func(ctx context.Context, rules []GuardrailRule) error
	createEv     func(ctx context.Context, e *ToolEvidence) error
	getEvByEID   func(ctx context.Context, eid string) (*ToolEvidence, error)
	listEvIDsRun func(ctx context.Context, runID uint64, eids []string) ([]string, error)
	listEvByRun  func(ctx context.Context, runID uint64) ([]ToolEvidence, error)
	listEvByMsg  func(ctx context.Context, convID, msgID uint64) ([]ToolEvidence, error)
}

func (s *stubStore) WithTx(ctx context.Context, fn func(tx Store) error) error { return fn(s) }
func (s *stubStore) CreateGroup(ctx context.Context, g *PermissionGroup) error {
	if s.createGroup != nil {
		return s.createGroup(ctx, g)
	}
	g.ID = 1
	return nil
}
func (s *stubStore) GetGroupByID(ctx context.Context, id uint64) (*PermissionGroup, error) {
	if s.getGroup != nil {
		return s.getGroup(ctx, id)
	}
	g := &PermissionGroup{Name: "default-ro", SafetyMode: guardrailapi.SafetyModeStrictReadOnly}
	g.ID = id
	return g, nil
}
func (s *stubStore) ListGroups(ctx context.Context, p page.OffsetParams) (page.OffsetResult[PermissionGroup], error) {
	if s.listGroups != nil {
		return s.listGroups(ctx, p)
	}
	return page.NewOffsetResult([]PermissionGroup{}, p, 0), nil
}
func (s *stubStore) UpdateGroup(ctx context.Context, g *PermissionGroup) error {
	if s.updateGroup != nil {
		return s.updateGroup(ctx, g)
	}
	return nil
}
func (s *stubStore) DeleteGroup(ctx context.Context, id uint64) error {
	if s.deleteGroup != nil {
		return s.deleteGroup(ctx, id)
	}
	return nil
}
func (s *stubStore) ListRulesByGroup(ctx context.Context, groupID uint64) ([]GuardrailRule, error) {
	if s.listRules != nil {
		return s.listRules(ctx, groupID)
	}
	return []GuardrailRule{}, nil
}
func (s *stubStore) CountRulesByGroupIDs(ctx context.Context, ids []uint64) (map[uint64]int64, error) {
	if s.countRules != nil {
		return s.countRules(ctx, ids)
	}
	return map[uint64]int64{}, nil
}
func (s *stubStore) DeleteRulesByGroup(ctx context.Context, groupID uint64) error {
	if s.deleteRules != nil {
		return s.deleteRules(ctx, groupID)
	}
	return nil
}
func (s *stubStore) CreateRules(ctx context.Context, rules []GuardrailRule) error {
	if s.createRules != nil {
		return s.createRules(ctx, rules)
	}
	return nil
}
func (s *stubStore) CreateEvidence(ctx context.Context, e *ToolEvidence) error {
	if s.createEv != nil {
		return s.createEv(ctx, e)
	}
	e.ID = 10
	e.CollectedAt = time.Now().UTC()
	return nil
}
func (s *stubStore) GetEvidenceByEID(ctx context.Context, eid string) (*ToolEvidence, error) {
	if s.getEvByEID != nil {
		return s.getEvByEID(ctx, eid)
	}
	return nil, gorm.ErrRecordNotFound
}
func (s *stubStore) ListEvidenceIDsByRunID(ctx context.Context, runID uint64, eids []string) ([]string, error) {
	if s.listEvIDsRun != nil {
		return s.listEvIDsRun(ctx, runID, eids)
	}
	return []string{}, nil
}
func (s *stubStore) ListEvidencesByRunID(ctx context.Context, runID uint64) ([]ToolEvidence, error) {
	if s.listEvByRun != nil {
		return s.listEvByRun(ctx, runID)
	}
	return []ToolEvidence{}, nil
}
func (s *stubStore) ListEvidencesByConvMsg(ctx context.Context, convID, msgID uint64) ([]ToolEvidence, error) {
	if s.listEvByMsg != nil {
		return s.listEvByMsg(ctx, convID, msgID)
	}
	return []ToolEvidence{}, nil
}

type stubMCPServerGetter struct {
	servers map[uint64]string
}

func (g *stubMCPServerGetter) Get(_ context.Context, req mcpapi.GetMCPServerReq) (*mcpapi.MCPServerDetailSchema, error) {
	name, ok := g.servers[req.ID]
	if !ok {
		return nil, mcpapi.ErrMCPServerNotFound
	}
	return &mcpapi.MCPServerDetailSchema{
		MCPServerSchema: mcpapi.MCPServerSchema{
			BaseSchema: schema.BaseSchema{ID: fmt.Sprintf("%d", req.ID)},
			Name:       name,
		},
	}, nil
}

func TestPermissionGroupService_CRUDAndSentinels(t *testing.T) {
	t.Run("Create 原子落盘组与规则，记录 created_by 并补默认 priority=100 / enabled=true", func(t *testing.T) {
		var createdRules []GuardrailRule
		st := &stubStore{
			createRules: func(_ context.Context, rules []GuardrailRule) error {
				createdRules = rules
				return nil
			},
			listRules: func(_ context.Context, _ uint64) ([]GuardrailRule, error) {
				return createdRules, nil
			},
		}
		gSvc, _ := New(st)
		ctx := authctx.WithUser(context.Background(), &authctx.User{ID: 1, Username: "sec-admin"})

		res, err := gSvc.Create(ctx, guardrailapi.UpsertPermissionGroupReq{
			Name:       "net-ro",
			SafetyMode: guardrailapi.SafetyModeStrictReadOnly,
			Rules: []guardrailapi.GuardrailRuleReq{
				{ToolPattern: "display_*", RiskLevel: "L0_READ_ONLY", Action: "allow"},
			},
		})
		require.NoError(t, err)
		assert.Equal(t, "sec-admin", res.CreatedBy)
		require.Len(t, res.Rules, 1)
		assert.Equal(t, 100, res.Rules[0].Priority)
		assert.True(t, res.Rules[0].Enabled)
	})

	t.Run("非法正则保存即返回 ErrValidationFailed", func(t *testing.T) {
		gSvc, _ := New(&stubStore{})
		_, err := gSvc.Create(context.Background(), guardrailapi.UpsertPermissionGroupReq{
			Name:       "bad",
			SafetyMode: guardrailapi.SafetyModeStrictReadOnly,
			Rules:      []guardrailapi.GuardrailRuleReq{{ToolPattern: "*", RiskLevel: "L2_HIGH_CHANGE", Action: "deny", ArgRegex: "[bad("}},
		})
		assert.ErrorIs(t, err, errs.ErrValidationFailed)
	})

	t.Run("23505 同名冲突翻译 ErrPermissionGroupNameConflict；23503 删除被引用翻译 ErrPermissionGroupInUse", func(t *testing.T) {
		stDup := &stubStore{
			createGroup: func(context.Context, *PermissionGroup) error {
				return fmt.Errorf("dup: %w", &pgconn.PgError{Code: "23505"})
			},
		}
		gSvcDup, _ := New(stDup)
		_, err := gSvcDup.Create(context.Background(), guardrailapi.UpsertPermissionGroupReq{
			Name: "dup", SafetyMode: guardrailapi.SafetyModeStrictReadOnly, Rules: []guardrailapi.GuardrailRuleReq{},
		})
		assert.ErrorIs(t, err, guardrailapi.ErrPermissionGroupNameConflict)

		stInUse := &stubStore{
			deleteGroup: func(context.Context, uint64) error {
				return fmt.Errorf("fk: %w", &pgconn.PgError{Code: "23503"})
			},
		}
		gSvcUse, _ := New(stInUse)
		assert.ErrorIs(t, gSvcUse.Delete(context.Background(), 1), guardrailapi.ErrPermissionGroupInUse)
	})

	t.Run("Evaluate 干跑结合 mcpServerGetter 逻辑名解析命中规则", func(t *testing.T) {
		r1 := GuardrailRule{ToolPattern: "net_mcp__display_*", RiskLevel: "L0_READ_ONLY", Action: "allow", Priority: 10, Enabled: true}
		r1.ID = 88
		st := &stubStore{
			listRules: func(context.Context, uint64) ([]GuardrailRule, error) { return []GuardrailRule{r1}, nil },
		}
		gSvc, _ := New(st, WithMCPServers(&stubMCPServerGetter{servers: map[uint64]string{3: "net_mcp"}}))

		res, err := gSvc.Evaluate(context.Background(), guardrailapi.EvaluateReq{
			GroupID:  1,
			ToolName: "s3__display_bgp_peer",
			Args:     map[string]any{"vrf": "default"},
		})
		require.NoError(t, err)
		assert.Equal(t, guardrailapi.ActionAllow, res.Action)
		require.NotNil(t, res.MatchedRuleID)
		assert.Equal(t, "88", *res.MatchedRuleID)
		assert.Contains(t, res.CandidateNames, "net_mcp__display_bgp_peer")
	})

	t.Run("List / Get / Update / Delete 全路径覆盖", func(t *testing.T) {
		g1 := PermissionGroup{Name: "ro-1", SafetyMode: guardrailapi.SafetyModeStrictReadOnly}
		g1.ID = 1
		var deletedRules, createdRules int
		st := &stubStore{
			listGroups: func(_ context.Context, p page.OffsetParams) (page.OffsetResult[PermissionGroup], error) {
				return page.NewOffsetResult([]PermissionGroup{g1}, p, 1), nil
			},
			countRules: func(_ context.Context, ids []uint64) (map[uint64]int64, error) {
				assert.Equal(t, []uint64{1}, ids)
				return map[uint64]int64{1: 4}, nil
			},
			getGroup: func(_ context.Context, id uint64) (*PermissionGroup, error) {
				if id == 1 {
					cp := g1
					return &cp, nil
				}
				return nil, gorm.ErrRecordNotFound
			},
			deleteRules: func(context.Context, uint64) error { deletedRules++; return nil },
			createRules: func(context.Context, []GuardrailRule) error { createdRules++; return nil },
			deleteGroup: func(_ context.Context, id uint64) error {
				if id == 999 {
					return gorm.ErrRecordNotFound
				}
				return nil
			},
		}
		gSvc, _ := New(st)

		listRes, err := gSvc.List(context.Background(), guardrailapi.ListPermissionGroupsReq{Page: 1, PageSize: 20})
		require.NoError(t, err)
		require.Len(t, listRes.Items, 1)
		assert.Equal(t, int64(4), listRes.Items[0].RuleCount)

		got, err := gSvc.Get(context.Background(), 1)
		require.NoError(t, err)
		assert.Equal(t, "ro-1", got.Name)

		_, err = gSvc.Get(context.Background(), 999)
		assert.ErrorIs(t, err, guardrailapi.ErrPermissionGroupNotFound)
		_, err = gSvc.Get(context.Background(), 0)
		assert.ErrorIs(t, err, guardrailapi.ErrPermissionGroupNotFound)

		disabled := false
		upd, err := gSvc.Update(context.Background(), 1, guardrailapi.UpsertPermissionGroupReq{
			Name:       "ro-updated",
			SafetyMode: guardrailapi.SafetyModeApprovalOnWrite,
			Rules:      []guardrailapi.GuardrailRuleReq{{ToolPattern: "*", RiskLevel: "L1_LOW_WRITE", Action: "ask", Enabled: &disabled}},
		})
		require.NoError(t, err)
		assert.Equal(t, "ro-updated", upd.Name)
		assert.Equal(t, 1, deletedRules)
		assert.Equal(t, 1, createdRules)

		_, err = gSvc.Update(context.Background(), 999, guardrailapi.UpsertPermissionGroupReq{
			Name: "x", SafetyMode: guardrailapi.SafetyModePermissive, Rules: []guardrailapi.GuardrailRuleReq{},
		})
		assert.ErrorIs(t, err, guardrailapi.ErrPermissionGroupNotFound)

		assert.NoError(t, gSvc.Delete(context.Background(), 1))
		assert.ErrorIs(t, gSvc.Delete(context.Background(), 999), guardrailapi.ErrPermissionGroupNotFound)
		assert.ErrorIs(t, gSvc.Delete(context.Background(), 0), guardrailapi.ErrPermissionGroupNotFound)
	})
}
