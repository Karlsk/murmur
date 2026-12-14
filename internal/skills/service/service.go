// Package service 是 skills 模块的业务层：实现 skills/api.SkillService，
// 负责资产校验、SHA-256 内容哈希、条件版本递增、PG 错误翻译与渐进披露工具源构建。
package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	"github.com/Karlsk/murmur/internal/platform/authctx"
	"github.com/Karlsk/murmur/internal/platform/errs"
	"github.com/Karlsk/murmur/internal/platform/page"
	skillsapi "github.com/Karlsk/murmur/internal/skills/api"
)

const (
	pgCodeUniqueViolation = "23505"
	pgCodeFKViolation     = "23503"
)

type service struct {
	store Store
}

var _ skillsapi.SkillService = (*service)(nil)

// New 构造 skills 业务服务（返回对外 api 接口）。
func New(store Store) skillsapi.SkillService {
	return &service{store: store}
}

// Create 创建技能：计算 sha256(body)、version=1、默认 enabled=true、记录创建者。
func (s *service) Create(ctx context.Context, req skillsapi.CreateSkillReq) (*skillsapi.SkillDetailSchema, error) {
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", errs.ErrValidationFailed, err)
	}
	createdBy := ""
	if u, ok := authctx.UserFrom(ctx); ok && u != nil {
		createdBy = u.Username
	}
	row := &Skill{
		Name:        req.Name,
		Description: req.Description,
		Body:        req.Body,
		ContentHash: sha256Hex(req.Body),
		Version:     1,
		Enabled:     resolveEnabled(req.Enabled),
		CreatedBy:   createdBy,
	}
	if err := s.store.Create(ctx, row); err != nil {
		if isPGCode(err, pgCodeUniqueViolation) {
			return nil, skillsapi.ErrSkillNameConflict
		}
		return nil, fmt.Errorf("create skill: %w", err)
	}
	out := toDetailSchema(row)
	return &out, nil
}

// List 偏移分页查询技能摘要（不含全文 body；空页返回 [] 非 nil）。
func (s *service) List(ctx context.Context, req skillsapi.ListSkillsReq) (*skillsapi.SkillListResult, error) {
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", errs.ErrValidationFailed, err)
	}
	res, err := s.store.List(ctx, page.NewOffset(req.Page, req.PageSize))
	if err != nil {
		return nil, fmt.Errorf("list skills: %w", err)
	}
	items := make([]skillsapi.SkillSummarySchema, 0, len(res.Items))
	for i := range res.Items {
		items = append(items, toSummarySchema(&res.Items[i]))
	}
	return &skillsapi.SkillListResult{
		Items:    items,
		Page:     res.Page,
		PageSize: res.PageSize,
		Total:    res.Total,
	}, nil
}

// Get 按 ID 查询技能详情（含完整 body）。
func (s *service) Get(ctx context.Context, id uint64) (*skillsapi.SkillDetailSchema, error) {
	if id == 0 {
		return nil, fmt.Errorf("%w: id 必填", errs.ErrValidationFailed)
	}
	row, err := s.store.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, skillsapi.ErrSkillNotFound
		}
		return nil, fmt.Errorf("get skill %d: %w", id, err)
	}
	out := toDetailSchema(row)
	return &out, nil
}

// Update 整体更新技能（PUT 语义）：仅当 body 或 description 发生变化时递增 version 并重算 content_hash。
func (s *service) Update(ctx context.Context, req skillsapi.UpdateSkillReq) (*skillsapi.SkillDetailSchema, error) {
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", errs.ErrValidationFailed, err)
	}
	row, err := s.store.GetByID(ctx, req.ID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, skillsapi.ErrSkillNotFound
		}
		return nil, fmt.Errorf("get skill %d: %w", req.ID, err)
	}
	if row.Body != req.Body || row.Description != req.Description {
		row.Version++
		row.ContentHash = sha256Hex(req.Body)
	}
	row.Name = req.Name
	row.Description = req.Description
	row.Body = req.Body
	row.Enabled = resolveEnabled(req.Enabled)

	if err := s.store.Update(ctx, row); err != nil {
		if isPGCode(err, pgCodeUniqueViolation) {
			return nil, skillsapi.ErrSkillNameConflict
		}
		return nil, fmt.Errorf("update skill %d: %w", req.ID, err)
	}
	out := toDetailSchema(row)
	return &out, nil
}

// Delete 硬删技能；被 agent_skills FK RESTRICT 挡删时翻译 PG 23503 为 ErrSkillInUse。
func (s *service) Delete(ctx context.Context, id uint64) error {
	if id == 0 {
		return fmt.Errorf("%w: id 必填", errs.ErrValidationFailed)
	}
	if err := s.store.Delete(ctx, id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return skillsapi.ErrSkillNotFound
		}
		if isPGCode(err, pgCodeFKViolation) {
			return skillsapi.ErrSkillInUse
		}
		return fmt.Errorf("delete skill %d: %w", id, err)
	}
	return nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func resolveEnabled(e *bool) bool {
	if e == nil {
		return true
	}
	return *e
}

func isPGCode(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}

func toSummarySchema(row *Skill) skillsapi.SkillSummarySchema {
	out := skillsapi.SkillSummarySchema{
		Name:        row.Name,
		Description: row.Description,
		ContentHash: row.ContentHash,
		Version:     row.Version,
		Enabled:     row.Enabled,
		CreatedBy:   row.CreatedBy,
	}
	out.ID = strconv.FormatUint(row.ID, 10)
	out.CreatedAt = row.CreatedAt
	out.UpdatedAt = row.UpdatedAt
	return out
}

func toDetailSchema(row *Skill) skillsapi.SkillDetailSchema {
	return skillsapi.SkillDetailSchema{
		SkillSummarySchema: toSummarySchema(row),
		Body:               row.Body,
	}
}
