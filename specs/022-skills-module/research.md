# Research & 3-Way Diff Decisions: `internal/skills` 模块

**Feature**: `022-skills-module` | **Date**: 2026-12-14  
**Reference Sources**:
- 上位定稿 spec：`docs/changelog/swarm-phase1/impl_spec_02_skills_module.md`、`db_model.md`（`00023`）、`api_contract.md`（§1.1 / §2.1）
- 参考源码：`harness9/internal/skills/{use_skill_tool,index,skill}.go`、`harness9/internal/context/builder.go`、`pml-langgraph-agent/app/{models/agent_assets,api/v1/skills}.py`
- 本仓四层样板：`internal/mcp/{api,service,store,handler}`、`internal/app/server.go`

---

## Decision 1: `FormatSkillsPrompt` 目录渲染器落位在 `internal/skills/api`

- **Decision**: 将极简目录提示词渲染函数 `FormatSkillsPrompt(skills []SkillSummarySchema) string` 导出在 `internal/skills/api/schema.go`（纯标准库 `strings` + `fmt`），严格按 spec §3.2 冻结模板渲染：
  ```markdown
  ## Available Skills (Progressive Disclosure)
  仅在需要对应运维 SOP 时调用 `use_skill(skill_name)` 获取全文：
  - `<name>`: <description>
  ```
  当 `len(skills) == 0` 时返回空字符串 `""`（对齐 `harness9/internal/context/builder.go:129` 空则跳过整块）。
- **Rationale**: 消费方 `internal/agent`（spec 03）和 `internal/swarm`（spec 06/07）只能 import `internal/skills/api`（禁止 import `internal/skills/service`）。将无状态的纯格式化函数放在 `skills/api`（与 `SkillSummarySchema` 同包）既保持 `api` 叶子包零额外依赖，又避免下游各自拼接导致格式漂移。
- **Alternatives considered**: 放在 `skills/service`（会导致 `agent`/`swarm` 无法直接调用或被迫扩充 `SkillService` 接口）。

## Decision 2: `use_skill` 工具源采用白名单快照而非按名直查库

- **Decision**: `ResolveForAgent(ctx, skillIDs)` 在一次 `store.ListByIDs(ctx, uniqueIDs)` 批量查询后过滤 `enabled == true` 的技能，构造只读内存快照 `skillToolSource`（持有 `byName map[string]string`），满足 `tool.Source` 接口：
  - `Tools(ctx)`：白名单为空返回 `[]tool.ToolDef{}`（不暴露 `use_skill` 工具）；非空返回单元素切片，工具名 `use_skill`，`InputSchema` 逐字对齐 spec §3.2；
  - `Invoke(ctx, call)`：仅解析 `{"skill_name": "..."}` 并在 `byName` 白名单中查找；命中返回 `ToolResult{CallID, Name, Content: body}`；未命中（含未绑定、停用或不存在）一律返回 `ToolResult{CallID, Name, IsError: true, Content: "skill not allowed or not found"}`。
- **Rationale**:
  - 100% 满足 spec §3.2 最小权限安全边界，物理杜绝通过 `use_skill` 探测或读取未绑定/已停用技能正文；
  - 每次 `ResolveForAgent` 仅 1 次批量 DB 查询，后续模型多轮 `use_skill` 零 DB 往返且并发安全（只读不可变 map）；
  - 彻底剥离 `harness9/internal/skills/index.go` 的本地 `os.ReadFile` 磁盘依赖。
- **Alternatives considered**: `Invoke` 时按 `name` 查 DB 并回查白名单（多一次无意义 DB IO，且快照已覆盖一次 Agent 运行生命周期）。

## Decision 3: `Update` 版本递增与 `content_hash` 计算策略

- **Decision**: `Update` 走 PUT 全量语义（`UpdateSkillReq.ID` 带 `json:"-"` 防 body 覆盖路径 `:id`，对齐 `mcp` 与 `provider` 踩坑 #7）：
  - 先通过 `store.GetByID` 读取既有行（不存在返 `ErrSkillNotFound`）；
  - 若 `existing.Body != req.Body || existing.Description != req.Description`：执行 `existing.Version++` 并重算 `existing.ContentHash = sha256Hex(req.Body)`；否则保持原 `Version` 与 `ContentHash` 不变；
  - 覆盖 `Name`、`Description`、`Body`、`Enabled`（`resolveEnabled(req.Enabled)`，未传默认 `true`），写入 DB；PG `23505` 翻译为 `ErrSkillNameConflict`。
- **Rationale**: 严格逐字对齐 spec §4.2（"`Update` 仅当 `body` 或 `description` 变化时递增 `version` 并重算 `sha256(body)` 写入 `content_hash`"）与 §4.1（名称全局唯一冲突返 `409 SKILL_NAME_CONFLICT`）。

## Decision 4: `Delete` 外键约束 `23503` 翻译（兼容 spec 03 未命名 FK）

- **Decision**: 在 `service.Delete` 中捕获 `*pgconn.PgError` 且 `Code == "23503"` 时统一翻译为 `skillsapi.ErrSkillInUse`。
- **Rationale**: `db_model.md` §2.2（迁移 `00024`）定义 `skill_id bigint NOT NULL REFERENCES skills(id) ON DELETE RESTRICT`（内联 FK，PG 默认命名为 `agent_skills_skill_id_fkey`）。`skills` 表自身无出向外键，`DELETE FROM skills` 触发 `23503` 唯一原因即被子表 `RESTRICT` 挡删。按错误码 `23503` 翻译可与 `00024` 零耦合无缝衔接。

## Decision 5: `created_by` 审计字段来源

- **Decision**: `Create` 时经 `authctx.UserFrom(ctx)` 读取登录用户 `Username`（未注入或为空则存 `""`，对齐 `skills.created_by text NOT NULL DEFAULT ''`）；`Update` 保留原始 `created_by` 不覆盖。
- **Rationale**: 严格遵守 CLAUDE.md《依赖方向》（`skills` 绝不依赖 `auth`，身份经 `platform/authctx` 获取）与单租户审计约定。

## Decision 6: 本地迁移验证说明

- **Decision**: 严格按 `db_model.md` §2.1 逐字落盘 `migrations/00023_skills_schema.sql`；因当前工作环境本地 PG（`127.0.0.1:5433`）未启动，`store_test.go` 用 `sqlmock` 覆盖全部 SQL 列清单与参数断言，实库 `make migrate-up && make migrate-down && make migrate-up` 将在验收报告明确列为环境就绪后的人工验证项（若你在实施前启动本地 PG，可由我自动执行该验证）。
