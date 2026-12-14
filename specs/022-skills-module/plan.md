# Implementation Plan: 技能资产管理与渐进披露模块（Skills）

**Branch**: `022-skills-module` | **Date**: 2026-12-14 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/022-skills-module/spec.md` 与上位定稿文档 [impl_spec_02_skills_module.md](../../docs/changelog/swarm-phase1/impl_spec_02_skills_module.md)、[db_model.md](../../docs/changelog/swarm-phase1/db_model.md)（`00023`）、[api_contract.md](../../docs/changelog/swarm-phase1/api_contract.md)（§1.1 / §2.1）。

## Summary

新建完整四层业务模块 `internal/skills/{api,service,store,handler}` 并落盘冻结迁移 `migrations/00023_skills_schema.sql`：以 PG `skills` 表为唯一事实源管理 `SKILL.md` 资产（全局唯一规范名称、`sha256(body)` 内容哈希、`body`/`description` 变更递增 `version`、被引用删返 409 `SKILL_IN_USE`），并在组合根 `internal/app/server.go` 挂载 `/api/v1/skills` 5 个受认证保护端点；同时搬迁 `harness9` 渐进披露机制至 `ResolveForAgent(ctx, skillIDs)` 与 `use_skill` 受限白名单 `tool.Source` 及极简目录提示词渲染器 `FormatSkillsPrompt`，供后续 `agent`（spec 03）与 `swarm`（spec 06/07）跨模块经 `skills/api` 消费。

## Technical Context

**Language/Version**: Go 1.26 + Gin + GORM（pgx 驱动，唯一冲突 `23505` / FK `23503` 经 `*pgconn.PgError` 判定与分发）。迁移走 goose SQL 只增不改（最新既有迁移为 `00022_workflow_react_node.sql`，本篇新增 `00023_skills_schema.sql`）。禁 AutoMigrate。

**Primary Dependencies**: Go 标准库（`context`、`crypto/sha256`、`encoding/hex`、`encoding/json`、`errors`、`fmt`、`net/http`、`regexp`、`strconv`、`strings`）、`github.com/gin-gonic/gin`（仅 `handler`）、`gorm.io/gorm` + `github.com/jackc/pgx/v5/pgconn`（仅 `store`/`service`）、本仓 `internal/platform/{authctx,db,errs,page,respond,schema,tool}`；测试用 `github.com/stretchr/testify`、`github.com/DATA-DOG/go-sqlmock`、`net/http/httptest`。零新增第三方依赖。

**Storage**: PostgreSQL 17（`migrations/00023_skills_schema.sql` 新建 `skills` 表 + 唯一索引 `uq_skills_name`）；本篇不引入 Redis 缓存（配置表极小、按需增补，对齐 Simplicity First；若后续压测需要可在 `service` 透明加 Cache-Aside 而不改接口）。

**Testing**: 同包 `*_test.go`（`api/schema_test.go`、`store/store_test.go`、`service/service_test.go`、`service/toolsource_test.go`、`handler/handler_test.go`），`sqlmock` / `httptest` / `Store` stub 隔离，零真实 PG / Redis / 网络 / LLM；覆盖率各层 ≥80%。

**Target Platform**: Linux / macOS 服务端（Docker Compose 单机 2C4G）

**Project Type**: 模块化单体业务域模块（四层子包 `api/service/store/handler` + 组合根装配）

**Performance Goals**: 列表查询显式排除大列 `body`，单次 `ResolveForAgent` 仅执行一次 `WHERE id IN (...)` 批量 SQL；`use_skill` 执行零额外 DB I/O（内存白名单快照）

**Constraints**: `skills` 仅允许依赖 `platform`（CLAUDE.md 依赖方向铁律）；禁止本地磁盘同步读写；`api` 包禁止 import `gin`/`gorm`；`service` 禁止出现 `*gin.Context`

**Scale/Scope**: 1 份 SQL 迁移 + 4 层子包 + 组合根装配（`internal/app/server.go`）+ 配套单测

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| 宪法条款 | 判定 | 依据与说明 |
|---|---|---|
| **I. Simplicity First** | PASS | 严格复用本仓四层模板（对齐 `internal/mcp`），不引入磁盘双写、工作区同步或 LLM 草稿生成等 spec 外能力 |
| **II. 模块化单体与单向依赖** | PASS | `skills → platform` 单向依赖；`api/` 纯标准库 + `platform/{schema,tool}`；`service/` 实现 `api.SkillService` 并定义 `Store` 倒置接口；`store/` 只操作 `skills` 表；`handler/` 薄绑定仅持 `skillsapi.SkillService` |
| **III. 统一 LLM 接入层** | PASS | 本模块不直接调用 LLM |
| **IV. SSE 流式链路完整性** | PASS | 本模块均为普通 JSON REST 端点，无 SSE |
| **V. 数据库纪律（PG17 + pgvector）** | PASS | 走 `migrations/00023_skills_schema.sql`（goose Up/Down），标准表头 `bigint GENERATED ALWAYS AS IDENTITY` + `timestamptz`，无软删（`enabled` 可逆下架 + DELETE 真删），显式列清单禁 `SELECT *`，DML 必带 WHERE |
| **VI. 可观测与成本护栏** | PASS | `use_skill` 渐进披露避免把全部 SOP 塞入 System Prompt，直接降低 LLM Token 消耗；服务异常遵循结构化日志与错误链上抛 |
| **VII. 统一契约与安全基线** | PASS | 走 `respond` 信封、ID 字符串化、`[]` 非 `null`、哨兵错误码 `SKILL_NOT_FOUND`/`SKILL_NAME_CONFLICT`/`SKILL_IN_USE`、`authH.Middleware()` 登录保护、`use_skill` 严格白名单最小权限防越权泄露 |

## 模块落位与参考代码吸收/剥离映射

### 模块落位（对照 spec §2 交付物表）

| # | 交付物 | 目标路径 | 依赖红线 |
|---|---|---|---|
| 1 | 冻结迁移 SQL（逐字取自 `db_model.md` §2.1） | `migrations/00023_skills_schema.sql` | 紧接 `00022`，只增不改既有迁移 |
| 2 | 契约层（`SkillService`、`SkillSummarySchema`/`SkillDetailSchema`/`SkillListResult`、请求校验、`FormatSkillsPrompt`、三哨兵错误） | `internal/skills/api/{api,schema,errors}.go`<br>`internal/skills/api/schema_test.go` | 仅标准库 + `platform/schema` + `platform/tool`（禁 gin/gorm） |
| 3 | 存储层（GORM CRUD + 列表去 `body` 显式列 + `ListByIDs`） | `internal/skills/store/store.go`<br>`internal/skills/store/store_test.go` | 仅 `skills/service` + `platform/page` + `gorm`；禁 `SELECT *` |
| 4 | 业务层（`Skill` model、CRUD + `sha256(body)` + `version` 递增 + `23505`/`23503` 翻译、`ResolveForAgent`、`use_skill` 受限工具源） | `internal/skills/service/{model,service,toolsource}.go`<br>`internal/skills/service/{service,toolsource}_test.go` | 仅 `skills/api` + `platform/{authctx,db,errs,page,tool}` + `gorm`/`pgconn`；无 gin |
| 5 | HTTP Handler（5 个 `/api/v1/skills` 端点）+ 组合根装配 | `internal/skills/handler/handler.go`<br>`internal/skills/handler/handler_test.go`<br>`internal/app/server.go` | Handler 仅持 `skillsapi.SkillService`；组合根按 `store → service → handler` 注册 |

### 参考代码吸收与剥离映射（三方核对结论）

1. **近乎原样移植算法**：
   - `harness9/internal/skills/use_skill_tool.go` + `index.go` → `internal/skills/service/toolsource.go` + `internal/skills/api/schema.go`：`use_skill` 工具名、`skill_name` 参数 JSON Schema、渐进披露按需加载语义、System Prompt 极简目录渲染（按 spec §3.2 冻结 Markdown 模板渲染，空切片返回 `""`）。
2. **仅借鉴思想、按本仓 Go 四层规范重写**：
   - `pml-langgraph-agent/app/models/agent_assets.py`（`SkillAsset`）与 `app/api/v1/skills.py`：仅吸取 DB 为唯一事实源、`sha256(body)` 内容哈希、`version` 递增与 `created_by` 审计语义；100% 按本仓 Go 四层包、代理 `uint64` 主键、PUT 语义与 `respond` 信封重写。
   - `harness9/internal/context/builder.go`：吸取空索引跳过整段的分层组装原则，供后续 `agent`/`swarm` 拼装系统提示词调用 `skillsapi.FormatSkillsPrompt`。
3. **明确剥离红线（绝不搬迁）**：
   - `harness9/internal/skills/index.go` 的 `os.ReadFile(s.filePath)` 本地磁盘读取与 YAML frontmatter 扫描；
   - `pml-langgraph-agent` 的双存储（disk copy）、`/refresh`、`/workspace-sync`、`/generate` LLM 草稿接口与 Python/SQLModel 实现。

## Project Structure

### Documentation (this feature)

```text
specs/022-skills-module/
├── spec.md
├── checklists/
│   └── requirements.md
├── plan.md
├── research.md
├── data-model.md
├── contracts/
│   └── skills-api.md
├── quickstart.md
└── tasks.md
```

### Source Code (repository root)

```text
migrations/
└── 00023_skills_schema.sql

internal/skills/
├── api/
│   ├── api.go
│   ├── errors.go
│   ├── schema.go
│   └── schema_test.go
├── service/
│   ├── model.go
│   ├── service.go
│   ├── service_test.go
│   ├── toolsource.go
│   └── toolsource_test.go
├── store/
│   ├── store.go
│   └── store_test.go
└── handler/
    ├── handler.go
    └── handler_test.go

internal/app/
└── server.go                   # 注册 skills 模块 store → service → handler
```

**Structure Decision**: 严格遵循 CLAUDE.md《包结构》与《模块内部结构》四层子包模板（与 `internal/mcp` 同构），在 `internal/app/server.go` 单点装配。

## Complexity Tracking

无 Constitution Check 违规项。
