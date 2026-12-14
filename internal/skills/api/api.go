// Package api 定义 skills 模块的对外契约：SkillService 接口、请求/响应 Schema、
// 哨兵错误与目录提示词渲染函数。纯标准库 + platform/{schema,tool}，无 gin/gorm 依赖。
package api

import (
	"context"

	"github.com/Karlsk/murmur/internal/platform/tool"
)

// SkillService 技能资产管理与渐进披露解析接口（swarm-phase1 spec 02 §3.1 冻结）。
type SkillService interface {
	Create(ctx context.Context, req CreateSkillReq) (*SkillDetailSchema, error)
	List(ctx context.Context, req ListSkillsReq) (*SkillListResult, error)
	Get(ctx context.Context, id uint64) (*SkillDetailSchema, error)
	Update(ctx context.Context, req UpdateSkillReq) (*SkillDetailSchema, error)
	Delete(ctx context.Context, id uint64) error
	// ResolveForAgent 供 agent/swarm 消费：按绑定 IDs 返回启用的技能元数据与受限 use_skill 工具源。
	ResolveForAgent(ctx context.Context, skillIDs []uint64) ([]SkillSummarySchema, tool.Source, error)
}
