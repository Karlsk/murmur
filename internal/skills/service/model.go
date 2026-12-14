package service

import (
	"context"

	"github.com/Karlsk/murmur/internal/platform/db"
	"github.com/Karlsk/murmur/internal/platform/page"
)

// Skill 对应 skills 表（migrations/00023_skills_schema.sql）：
// 以数据库为唯一事实源存储 SKILL.md 运维作业指导书资产。
//
// 布尔字段不加 GORM default:true tag（避免显式 false 被 GORM 替换为默认值），
// 默认启用语义在 service 层显式赋值。
type Skill struct {
	db.BaseMutable
	Name        string `gorm:"not null"`
	Description string `gorm:"not null"`
	Body        string `gorm:"not null"`
	ContentHash string `gorm:"not null"`
	Version     int    `gorm:"not null"`
	Enabled     bool   `gorm:"not null"`
	CreatedBy   string `gorm:"not null"`
}

// TableName 显式表名（仓规：不依赖 GORM 复数化）。
func (Skill) TableName() string { return "skills" }

// Store 数据访问层接口（依赖倒置：定义在使用方 service 包，store 包实现，组合根注入）。
// 错误原样上抛，哨兵与 PG 错误码（23505/23503）翻译在 service 层完成。
type Store interface {
	Create(ctx context.Context, s *Skill) error
	GetByID(ctx context.Context, id uint64) (*Skill, error)
	List(ctx context.Context, p page.OffsetParams) (page.OffsetResult[Skill], error)
	ListByIDs(ctx context.Context, ids []uint64) ([]Skill, error)
	Update(ctx context.Context, s *Skill) error
	Delete(ctx context.Context, id uint64) error
}
