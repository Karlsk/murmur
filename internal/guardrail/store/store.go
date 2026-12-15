// Package store 是 guardrail 模块的数据层：实现 service.Store（GORM），
// 只操作 permission_groups / guardrail_rules / tool_evidences 三张表。
package store

import (
	"context"

	"gorm.io/gorm"

	guardrailsvc "github.com/Karlsk/murmur/internal/guardrail/service"
	"github.com/Karlsk/murmur/internal/platform/page"
)

const (
	selectGroup           = "id, name, description, safety_mode, created_by, created_at, updated_at"
	selectRule            = "id, permission_group_id, tool_pattern, risk_level, action, arg_regex, reason, priority, enabled, created_at, updated_at"
	selectEvidenceSummary = "id, evidence_id, run_id, conversation_id, message_id, producer_agent_id, device_id, source_type, source_tool, args_json, summary, raw_truncated, raw_sha256, is_error, blocked_reason, duration_ms, collected_at"
	selectEvidenceDetail  = "id, evidence_id, run_id, conversation_id, message_id, producer_agent_id, device_id, source_type, source_tool, args_json, summary, raw_content, raw_truncated, raw_sha256, is_error, blocked_reason, duration_ms, collected_at"
)

// Store 实现 guardrailsvc.Store。
type Store struct{ db *gorm.DB }

// New 创建 Store。
func New(db *gorm.DB) *Store { return &Store{db: db} }

var _ guardrailsvc.Store = (*Store)(nil)

// ---- permission_groups ----

func (s *Store) CreateGroup(ctx context.Context, g *guardrailsvc.PermissionGroup) error {
	return s.db.WithContext(ctx).Create(g).Error
}

func (s *Store) GetGroupByID(ctx context.Context, id uint64) (*guardrailsvc.PermissionGroup, error) {
	var g guardrailsvc.PermissionGroup
	if err := s.db.WithContext(ctx).Select(selectGroup).First(&g, id).Error; err != nil {
		return nil, err
	}
	return &g, nil
}

func (s *Store) ListGroups(ctx context.Context, p page.OffsetParams) (page.OffsetResult[guardrailsvc.PermissionGroup], error) {
	var (
		items []guardrailsvc.PermissionGroup
		total int64
	)
	base := func() *gorm.DB {
		return s.db.WithContext(ctx).Model(&guardrailsvc.PermissionGroup{})
	}
	if err := base().Count(&total).Error; err != nil {
		return page.OffsetResult[guardrailsvc.PermissionGroup]{}, err
	}
	if err := p.Apply(base()).Select(selectGroup).Order("id").Find(&items).Error; err != nil {
		return page.OffsetResult[guardrailsvc.PermissionGroup]{}, err
	}
	return page.NewOffsetResult(items, p, total), nil
}

func (s *Store) UpdateGroup(ctx context.Context, g *guardrailsvc.PermissionGroup) error {
	return s.db.WithContext(ctx).Save(g).Error
}

func (s *Store) DeleteGroup(ctx context.Context, id uint64) error {
	res := s.db.WithContext(ctx).Delete(&guardrailsvc.PermissionGroup{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// ---- guardrail_rules ----

func (s *Store) ListRulesByGroup(ctx context.Context, groupID uint64) ([]guardrailsvc.GuardrailRule, error) {
	var rules []guardrailsvc.GuardrailRule
	err := s.db.WithContext(ctx).
		Select(selectRule).
		Where("permission_group_id = ?", groupID).
		Order("priority ASC, id ASC").
		Find(&rules).Error
	if err != nil {
		return nil, err
	}
	return rules, nil
}

func (s *Store) CountRulesByGroupIDs(ctx context.Context, ids []uint64) (map[uint64]int64, error) {
	counts := make(map[uint64]int64, len(ids))
	if len(ids) == 0 {
		return counts, nil
	}
	var rows []struct {
		PermissionGroupID uint64
		Cnt               int64
	}
	err := s.db.WithContext(ctx).
		Model(&guardrailsvc.GuardrailRule{}).
		Select("permission_group_id, COUNT(*) AS cnt").
		Where("permission_group_id IN ?", ids).
		Group("permission_group_id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		counts[r.PermissionGroupID] = r.Cnt
	}
	return counts, nil
}

func (s *Store) DeleteRulesByGroup(ctx context.Context, groupID uint64) error {
	return s.db.WithContext(ctx).
		Where("permission_group_id = ?", groupID).
		Delete(&guardrailsvc.GuardrailRule{}).Error
}

func (s *Store) CreateRules(ctx context.Context, rules []guardrailsvc.GuardrailRule) error {
	if len(rules) == 0 {
		return nil
	}
	return s.db.WithContext(ctx).Create(&rules).Error
}

// ---- tool_evidences ----

func (s *Store) CreateEvidence(ctx context.Context, e *guardrailsvc.ToolEvidence) error {
	if e.ArgsJSON == nil {
		e.ArgsJSON = map[string]any{}
	}
	return s.db.WithContext(ctx).Create(e).Error
}

func (s *Store) GetEvidenceByEID(ctx context.Context, evidenceID string) (*guardrailsvc.ToolEvidence, error) {
	var e guardrailsvc.ToolEvidence
	err := s.db.WithContext(ctx).
		Select(selectEvidenceDetail).
		Where("evidence_id = ?", evidenceID).
		First(&e).Error
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (s *Store) ListEvidenceIDsByRunID(ctx context.Context, runID uint64, evidenceIDs []string) ([]string, error) {
	if len(evidenceIDs) == 0 {
		return []string{}, nil
	}
	var found []string
	err := s.db.WithContext(ctx).
		Model(&guardrailsvc.ToolEvidence{}).
		Where("run_id = ? AND evidence_id IN ?", runID, evidenceIDs).
		Pluck("evidence_id", &found).Error
	if err != nil {
		return nil, err
	}
	return found, nil
}

func (s *Store) ListEvidencesByRunID(ctx context.Context, runID uint64) ([]guardrailsvc.ToolEvidence, error) {
	var items []guardrailsvc.ToolEvidence
	err := s.db.WithContext(ctx).
		Select(selectEvidenceSummary).
		Where("run_id = ?", runID).
		Order("id ASC").
		Find(&items).Error
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (s *Store) ListEvidencesByConvMsg(ctx context.Context, conversationID, messageID uint64) ([]guardrailsvc.ToolEvidence, error) {
	var items []guardrailsvc.ToolEvidence
	err := s.db.WithContext(ctx).
		Select(selectEvidenceSummary).
		Where("conversation_id = ? AND message_id = ?", conversationID, messageID).
		Order("id ASC").
		Find(&items).Error
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (s *Store) WithTx(ctx context.Context, fn func(tx guardrailsvc.Store) error) error {
	return s.db.WithContext(ctx).Transaction(func(gtx *gorm.DB) error {
		return fn(&Store{db: gtx})
	})
}
