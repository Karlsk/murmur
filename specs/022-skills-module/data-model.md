# Data Model: `internal/skills` 技能资产

**Feature**: `022-skills-module` | **Date**: 2026-12-14  
**Migration**: `migrations/00023_skills_schema.sql`（逐字取自 `docs/changelog/swarm-phase1/db_model.md` §2.1）

---

## 1. 数据库表 `skills`

| Column | PG Type | Constraints | Semantics |
|---|---|---|---|
| `id` | `bigint` | `GENERATED ALWAYS AS IDENTITY PRIMARY KEY` | 代理主键（HTTP 响应序列化为 string） |
| `name` | `text` | `NOT NULL` + `UNIQUE INDEX uq_skills_name` | 全局唯一技能标识，`^[a-z0-9][a-z0-9_-]{0,63}$` |
| `description` | `text` | `NOT NULL DEFAULT ''` | 技能简介（≤512 字符，注入 System Prompt 索引） |
| `body` | `text` | `NOT NULL` | 完整 `SKILL.md` 正文（1~65536 字符，DB 为唯一事实源） |
| `content_hash` | `text` | `NOT NULL` | `sha256(body)` 64 位小写十六进制摘要 |
| `version` | `integer` | `NOT NULL DEFAULT 1` | 单调版本号（创建为 1；`body` 或 `description` 变化时 +1） |
| `enabled` | `boolean` | `NOT NULL DEFAULT true` | 可逆下架开关（`false` 时 `ResolveForAgent` 自动过滤） |
| `created_by` | `text` | `NOT NULL DEFAULT ''` | 创建者用户名（取自 `authctx.UserFrom(ctx)`） |
| `created_at` | `timestamptz` | `NOT NULL DEFAULT now()` | 创建时间（UTC RFC 3339） |
| `updated_at` | `timestamptz` | `NOT NULL DEFAULT now()` | 更新时间（GORM `autoUpdateTime` 维护） |

---

## 2. GORM 私有模型（`internal/skills/service/model.go`）

### Entity: `Skill`
- 嵌入 `db.BaseMutable`（`ID`、`CreatedAt`、`UpdatedAt`）
- `Skill.Name` (`string`, `gorm:"not null"`)
- `Skill.Description` (`string`, `gorm:"not null"`)
- `Skill.Body` (`string`, `gorm:"not null"`)
- `Skill.ContentHash` (`string`, `gorm:"not null"`)
- `Skill.Version` (`int`, `gorm:"not null"`)
- `Skill.Enabled` (`bool`, `gorm:"not null"` — **禁止**写 `default:true`，防显式 `false` 被 GORM 覆盖)
- `Skill.CreatedBy` (`string`, `gorm:"not null"`)
- `TableName() string` 返回 `"skills"`

---

## 3. 公开 API 契约实体（`internal/skills/api/schema.go`）

### Entity: `SkillSummarySchema`
| Field | Go Type | JSON Tag | Constraint / Semantics |
|---|---|---|---|
| `SkillSummarySchema.BaseSchema` | `schema.BaseSchema` | embedded | `id` (string)、`created_at`、`updated_at` |
| `SkillSummarySchema.Name` | `string` | `json:"name"` | 全局唯一技能名 |
| `SkillSummarySchema.Description` | `string` | `json:"description"` | 简介（列表与 System Prompt 目录展示，不含 `body`） |
| `SkillSummarySchema.ContentHash` | `string` | `json:"content_hash"` | `sha256(body)` hex |
| `SkillSummarySchema.Version` | `int` | `json:"version"` | 版本号（≥1） |
| `SkillSummarySchema.Enabled` | `bool` | `json:"enabled"` | 启用状态 |
| `SkillSummarySchema.CreatedBy` | `string` | `json:"created_by"` | 创建者审计标识 |

### Entity: `SkillDetailSchema`
- 嵌入 `SkillSummarySchema`
- `SkillDetailSchema.Body` (`string`, `json:"body"`) — 完整 `SKILL.md` 正文

### Entity: `SkillListResult`
- `SkillListResult.Items` (`[]SkillSummarySchema`, `json:"items"` — 恒非 nil，空返 `[]`)
- `SkillListResult.Page` (`int`, `json:"page"`)
- `SkillListResult.PageSize` (`int`, `json:"page_size"`)
- `SkillListResult.Total` (`int64`, `json:"total"`)

### Entity: `CreateSkillReq`
| Field | Go Type | Tags / Validation |
|---|---|---|
| `CreateSkillReq.Name` | `string` | `json:"name" binding:"required,min=1,max=64"` + 正则 `^[a-z0-9][a-z0-9_-]{0,63}$` |
| `CreateSkillReq.Description` | `string` | `json:"description" binding:"omitempty,max=512"` |
| `CreateSkillReq.Body` | `string` | `json:"body" binding:"required,min=1,max=65536"` |
| `CreateSkillReq.Enabled` | `*bool` | `json:"enabled"`（`nil` 默认 `true`） |

### Entity: `UpdateSkillReq`
| Field | Go Type | Tags / Validation |
|---|---|---|
| `UpdateSkillReq.ID` | `uint64` | `json:"-"`（仅路径 `:id` 赋值，防 body 覆盖；`Validate()` 校验 `ID > 0`） |
| `UpdateSkillReq.Name` | `string` | `json:"name" binding:"required,min=1,max=64"` + 正则 `^[a-z0-9][a-z0-9_-]{0,63}$` |
| `UpdateSkillReq.Description` | `string` | `json:"description" binding:"omitempty,max=512"` |
| `UpdateSkillReq.Body` | `string` | `json:"body" binding:"required,min=1,max=65536"` |
| `UpdateSkillReq.Enabled` | `*bool` | `json:"enabled"`（PUT 全量，`nil` 默认 `true`） |

### Entity: `ListSkillsReq`
| Field | Go Type | Tags / Validation |
|---|---|---|
| `ListSkillsReq.Page` | `int` | `form:"page" binding:"omitempty,min=1"` |
| `ListSkillsReq.PageSize` | `int` | `form:"page_size" binding:"omitempty,min=1,max=100"` |
