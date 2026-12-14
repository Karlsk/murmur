// Package store 是 skills 模块的数据层：实现 service.Store（GORM），仅操作 skills 表。
// 错误原样上抛，哨兵与 PG 错误码（23505/23503）翻译在 service 层完成。
package store

import (
	"context"

	"gorm.io/gorm"

	"github.com/Karlsk/murmur/internal/platform/page"
	skillsvc "github.com/Karlsk/murmur/internal/skills/service"
)

// 显式列清单（禁 SELECT *，仓规红线）：列表查询刻意排除 body 大列，详情与批量解析含 body。
const (
	selectSkillSummary = "id, name, description, content_hash, version, enabled, created_by, created_at, updated_at"
	selectSkillDetail  = "id, name, description, body, content_hash, version, enabled, created_by, created_at, updated_at"
)

// Store 实现 skillsvc.Store。
type Store struct{ db *gorm.DB }

// New 创建 skills Store。
func New(db *gorm.DB) *Store { return &Store{db: db} }

var _ skillsvc.Store = (*Store)(nil)

// Create 插入新技能（id / created_at / updated_at 由 DB 生成并经 RETURNING 回填）。
func (s *Store) Create(ctx context.Context, row *skillsvc.Skill) error {
	return s.db.WithContext(ctx).Create(row).Error
}

// GetByID 按主键查询详情（含完整 body）；未找到返回 gorm.ErrRecordNotFound。
func (s *Store) GetByID(ctx context.Context, id uint64) (*skillsvc.Skill, error) {
	var row skillsvc.Skill
	if err := s.db.WithContext(ctx).Select(selectSkillDetail).First(&row, id).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// List 偏移分页查询摘要（不含 body，id 升序）；Count 与 Find 分别从 base derive 防 GORM 状态污染。
func (s *Store) List(ctx context.Context, p page.OffsetParams) (page.OffsetResult[skillsvc.Skill], error) {
	var (
		items []skillsvc.Skill
		total int64
	)
	base := func() *gorm.DB {
		return s.db.WithContext(ctx).Model(&skillsvc.Skill{})
	}
	if err := base().Count(&total).Error; err != nil {
		return page.OffsetResult[skillsvc.Skill]{}, err
	}
	if err := p.Apply(base()).
		Select(selectSkillSummary).
		Order("id").
		Find(&items).Error; err != nil {
		return page.OffsetResult[skillsvc.Skill]{}, err
	}
	return page.NewOffsetResult(items, p, total), nil
}

// ListByIDs 按主键批量查询（含 body，供 ResolveForAgent 构造白名单）；空切片零查询。
func (s *Store) ListByIDs(ctx context.Context, ids []uint64) ([]skillsvc.Skill, error) {
	if len(ids) == 0 {
		return []skillsvc.Skill{}, nil
	}
	var items []skillsvc.Skill
	if err := s.db.WithContext(ctx).
		Select(selectSkillDetail).
		Where("id IN ?", ids).
		Order("id").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

// Update 全量保存技能（PUT 语义）。
func (s *Store) Update(ctx context.Context, row *skillsvc.Skill) error {
	return s.db.WithContext(ctx).Save(row).Error
}

// Delete 真删技能；0 行受影响返回 gorm.ErrRecordNotFound，外键 RESTRICT 23503 原样上抛。
func (s *Store) Delete(ctx context.Context, id uint64) error {
	res := s.db.WithContext(ctx).Delete(&skillsvc.Skill{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
