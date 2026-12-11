# Swarm Phase 1 实现 spec 02：`internal/skills` 技能资产与渐进披露模块

> **状态**：待实施 ｜ **端**：后端 ｜ **预估**：1.5 人天  
> **上位契约**：[db_model.md](./db_model.md)（`00023`）、[api_contract.md](./api_contract.md)（§1.1 / §2.1）、[swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)（ADR-02）  
> **前置依赖**：spec 01  
> **迁移**：`migrations/00023_skills_schema.sql`

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| Skill 索引与渐进披露 `use_skill` 工具 | `/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/skills/use_skill_tool.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/skills/index.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/skills/skill.go` | **核心直接搬迁**：`use_skill` 工具定义（按 `skill_name` 按需读取全文）、System Prompt 极简目录渲染（只注入 `name + description`，不把全文塞爆提示词） |
| Skill 数据库资产与内容哈希版本化 | `/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/app/models/agent_assets.py`（`SkillAsset`）<br>`/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/app/api/v1/skills.py` | 参考 DB 为唯一事实源、`content_hash` + `version` 递增语义（不依赖磁盘文件同步） |
| 系统提示词分层装配 | `/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/context/builder.go` | 参考基础指令 + 技能索引 + 活跃计划的分层组装结构 |
| 本仓四层模块样板 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/mcp/{api,service,store,handler}` | 严格复用本仓四层包组织、`respond.Result`、偏移分页与错误映射风格 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 迁移 SQL（逐字取自 `db_model.md` §2.1） | `migrations/00023_skills_schema.sql` |
| 2 | `skills` 契约层（`SkillService`、`SkillSchema`、哨兵错误 `ErrSkillNotFound`/`ErrSkillNameConflict`/`ErrSkillInUse`） | `internal/skills/api/{api,schema,errors}.go` |
| 3 | `skills` 业务层 + 渐进披露工具源 `ToolSourceFor(skillIDs)`（暴露 `use_skill` 工具）+ 目录提示词渲染器 | `internal/skills/service/{model,service,toolsource}.go` |
| 4 | `skills` 存储层（GORM CRUD + 批量按 ID 查询） | `internal/skills/store/store.go` |
| 5 | `skills` HTTP Handler（5 个端点）+ 组合根接线 | `internal/skills/handler/handler.go`<br>`internal/app/server.go` |

---

## 3. 冻结契约

### 3.1 `skills/api/api.go`
```go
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

### 3.2 `use_skill` 渐进披露工具（搬迁自 `harness9/internal/skills/use_skill_tool.go`）
- **工具名**：`use_skill`；
- **参数 Schema**：`{"type":"object","properties":{"skill_name":{"type":"string"}},"required":["skill_name"]}`；
- **最小权限边界**：仅允许读取本次 `ResolveForAgent(skillIDs)` 白名单内且 `enabled=true` 的技能；越权请求返回工具级 `IsError: true`（`skill not allowed or not found`），绝不泄露未绑定技能正文；
- **System Prompt 索引片段格式**：
  ```markdown
  ## Available Skills (Progressive Disclosure)
  仅在需要对应运维 SOP 时调用 `use_skill(skill_name)` 获取全文：
  - `bgp-peer-diagnosis`: BGP 邻居状态震荡与排错标准作业书
  ```

---

## 4. 行为语义

1. **命名规则**：`name` 仅允许 `^[a-z0-9][a-z0-9_-]{0,63}$`（小写、无空格），全局唯一，冲突返 `409 SKILL_NAME_CONFLICT`。
2. **版本递增**：`Update` 仅当 `body` 或 `description` 变化时递增 `version` 并重算 `sha256(body)` 写入 `content_hash`。
3. **安全删除**：被 `agent_skills` 引用时（spec 03 落地 FK `RESTRICT`），捕获 PG `23503` 翻译为 `409 SKILL_IN_USE`。

---

## 5. 任务清单与实施顺序

1. 落盘 `00023_skills_schema.sql` 并验证 `up -> down -> up` 幂等；
2. 实现 `internal/skills/api` 契约与校验；
3. 实现 `internal/skills/store` 与 `internal/skills/service`（含 `ResolveForAgent` 与 `use_skill` 工具源）；
4. 实现 `internal/skills/handler` 并在 `internal/app/server.go` 注册 `/api/v1/skills`；
5. 编写单测覆盖 CRUD、版本递增、越权 `use_skill` 拦截。

---

## 6. 验收门

- [ ] `make migrate up && make migrate down && make migrate up` 幂等通过；
- [ ] `go test -race ./internal/skills/...` 全绿；
- [ ] `go build ./... && go vet ./...` 零告警；
- [ ] 可提交节点：`feat(skills): 00023 技能资产模块与 harness9 渐进披露 use_skill 工具源`。
