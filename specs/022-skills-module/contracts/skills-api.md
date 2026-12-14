# Contracts: `internal/skills` 契约定义

**Source of Truth**:
- [impl_spec_02_skills_module.md](../../../docs/changelog/swarm-phase1/impl_spec_02_skills_module.md) §3 & §4
- [api_contract.md](../../../docs/changelog/swarm-phase1/api_contract.md) §1.1 & §2.1
- [db_model.md](../../../docs/changelog/swarm-phase1/db_model.md) §2.1

---

## C1. 哨兵错误（`internal/skills/api/errors.go`）

```go
package api

import "errors"

var (
	ErrSkillNotFound     = errors.New("SKILL_NOT_FOUND")     // 404
	ErrSkillNameConflict = errors.New("SKILL_NAME_CONFLICT") // 409
	ErrSkillInUse        = errors.New("SKILL_IN_USE")        // 409
)
```

---

## C2. 服务接口（`internal/skills/api/api.go`，冻结自 spec §3.1）

```go
package api

import (
	"context"

	"github.com/Karlsk/murmur/internal/platform/tool"
)

type SkillService interface {
	Create(ctx context.Context, req CreateSkillReq) (*SkillDetailSchema, error)
	List(ctx context.Context, req ListSkillsReq) (*SkillListResult, error)
	Get(ctx context.Context, id uint64) (*SkillDetailSchema, error)
	Update(ctx context.Context, req UpdateSkillReq) (*SkillDetailSchema, error)
	Delete(ctx context.Context, id uint64) error
	// ResolveForAgent 供 agent/swarm 消费：按绑定 IDs 返回启用的技能元数据与受限 use_skill 工具源。
	ResolveForAgent(ctx context.Context, skillIDs []uint64) ([]SkillSummarySchema, tool.Source, error)
}
```

---

## C3. 渐进披露工具与目录提示词渲染（冻结自 spec §3.2）

- **工具名**：`use_skill`
- **参数 Schema**：`{"type":"object","properties":{"skill_name":{"type":"string"}},"required":["skill_name"]}`
- **白名单越权错误**：`ToolResult{CallID: call.ID, Name: call.Name, IsError: true, Content: "skill not allowed or not found"}`
- **目录提示词渲染函数**（`skillsapi.FormatSkillsPrompt(skills []SkillSummarySchema) string`）：
  - 空切片返回 `""`
  - 非空返回：
    ```markdown
    ## Available Skills (Progressive Disclosure)
    仅在需要对应运维 SOP 时调用 `use_skill(skill_name)` 获取全文：
    - `<name>`: <description>
    ```

---

## C4. REST 路由表（`/api/v1/skills`，挂载于 `authH.Middleware()` 之后）

| 方法 | 路径 | 请求绑定 | 成功响应 | 业务错误映射 |
|---|---|---|---|---|
| `POST` | `/api/v1/skills` | `BindJSON(&CreateSkillReq)` | `201` `SkillDetailSchema` | `400 VALIDATION_FAILED`, `409 SKILL_NAME_CONFLICT` |
| `GET` | `/api/v1/skills` | `BindQuery(&ListSkillsReq)` | `200` `OKWithOffset(Items)`（不含 `body`） | `400 VALIDATION_FAILED` |
| `GET` | `/api/v1/skills/:id` | `BindUri(&skillIDReq)` | `200` `SkillDetailSchema` | `400 VALIDATION_FAILED`, `404 SKILL_NOT_FOUND` |
| `PUT` | `/api/v1/skills/:id` | `BindUri` + `BindJSON(&UpdateSkillReq)` | `200` `SkillDetailSchema` | `400 VALIDATION_FAILED`, `404 SKILL_NOT_FOUND`, `409 SKILL_NAME_CONFLICT` |
| `DELETE` | `/api/v1/skills/:id` | `BindUri(&skillIDReq)` | `204` 无响应体 | `400 VALIDATION_FAILED`, `404 SKILL_NOT_FOUND`, `409 SKILL_IN_USE` |
