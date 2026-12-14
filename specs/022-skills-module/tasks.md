---

description: "Actionable, dependency-ordered TDD tasks for internal/skills module (swarm-phase1 spec 02)"
---

# Tasks: 技能资产管理与渐进披露模块（Skills）

**Input**: Design documents from `/specs/022-skills-module/`  
**Prerequisites**: `plan.md`, `spec.md`, `research.md`, `data-model.md`, `contracts/skills-api.md`, `quickstart.md`

**Tests**: 本 feature 严格按 TDD（RED → GREEN → REFACTOR）执行，每层均先写失败测试，再实现最小代码转绿。

**Organization**: 按 `impl_spec_02_skills_module.md` §5 实施顺序与 User Story 组织（Phase 2 落盘迁移与 `api` 契约，Phase 3 完成 US1 全生命周期 CRUD 与 HTTP 装配，Phase 4 完成 US2 渐进披露 `use_skill` 工具源与目录渲染，Phase 5 全量门禁验收）。

## Format: `[ID] [P?] [Story] Description`

- **[P]**: 可并行执行（不同文件、无未完成依赖）
- **[Story]**: 对应 `spec.md` 中的 User Story（US1、US2）

---

## Phase 1: Setup（基线与迁移前置确认）

- [x] T001 确认 feature 分支 `022-skills-module`、前置 spec 01 已合入 `main`（`29bf792`）且现有最新迁移为 `migrations/00022_workflow_react_node.sql`

---

## Phase 2: Foundational（数据库迁移 + `skills/api` 契约层）

**Purpose**: 落盘冻结迁移 `00023` 与 `internal/skills/api` 契约（US1 与 US2 的共同阻塞前提）。

- [x] T002 逐字落盘冻结迁移 DDL（对齐 `docs/changelog/swarm-phase1/db_model.md` §2.1 与 `data-model.md` `skills` 表定义）in `migrations/00023_skills_schema.sql`
- [x] T003 [P] 编写 `skills/api` 契约单元测试（`CreateSkillReq`/`UpdateSkillReq` 名称正则 `^[a-z0-9][a-z0-9_-]{0,63}$`、长度边界、ID 必填校验、`SkillSummarySchema` 序列化不含 `body`、`SkillDetailSchema` 含 `body`、三哨兵文案、`FormatSkillsPrompt` 渲染与空切片返回空串）（TDD RED）in `internal/skills/api/schema_test.go`
- [x] T004 实现 `skills/api` 契约层：`errors.go`（`ErrSkillNotFound`/`ErrSkillNameConflict`/`ErrSkillInUse`）、`api.go`（冻结 `SkillService` 接口）、`schema.go`（`SkillSummarySchema`、`SkillDetailSchema`、`SkillListResult`、`CreateSkillReq`、`UpdateSkillReq`、`ListSkillsReq`、`FormatSkillsPrompt`，约束引用 `data-model.md` `CreateSkillReq.*`、`UpdateSkillReq.*`、`ListSkillsReq.*`、`SkillSummarySchema.*`、`SkillDetailSchema.Body`、`SkillListResult.*`）（TDD GREEN）in `internal/skills/api/{errors,api,schema}.go`

**Checkpoint**: `go test -race -cover ./internal/skills/api/...` 全绿且覆盖率 ≥80%。

---

## Phase 3: User Story 1 - 运维技能资产的全生命周期管理与版本化 (Priority: P1) 🎯 MVP

**Goal**: 实现 `skills` 表的 GORM 存储层、CRUD + 版本递增 + 内容哈希 + PG `23505`/`23503` 错误翻译业务层、5 个 `/api/v1/skills` HTTP 端点与组合根装配。

**Independent Test**: `go test -race -cover ./internal/skills/store/... ./internal/skills/service/... ./internal/skills/handler/...` 覆盖全部 CRUD、版本递增、重名 409 与被引用删 409。

### Tests for User Story 1 (TDD RED) ⚠️

- [x] T005 [P] [US1] 编写 `skills/service` 模型实体 `Skill` 与 `Store` 接口声明（约束引用 `data-model.md` `Skill.*`，禁止 GORM 布尔 `default:true`）in `internal/skills/service/model.go`
- [x] T006 [P] [US1] 编写 `skills/store` sqlmock 单元测试（`Create` 含 `enabled`/`content_hash`/`version`/`created_by`、`GetByID` 显式列含 `body`、`List` 偏移分页显式列**不含 `body`**、`ListByIDs` 空入参零查询与 `IN` 批量、`Update` 全量保存、`Delete` 命中与 0 行返回 `gorm.ErrRecordNotFound`）（TDD RED）in `internal/skills/store/store_test.go`
- [x] T007 [P] [US1] 编写 `skills/service` CRUD 单元测试（`Create` 默认启用/显式禁用/`sha256(body)`/`version=1`/`authctx` 记录 `created_by`/23505→`ErrSkillNameConflict`、`List` 偏移分页空返 `[]`、`Get` 存在与 404、`Update` 仅 `body` 或 `description` 变更才递增 `version` 并重算 `content_hash`/仅改 `enabled` 或 `name` 不升版本/23505 冲突/404、`Delete` 成功/404/23503→`ErrSkillInUse`）（TDD RED）in `internal/skills/service/service_test.go`
- [x] T008 [P] [US1] 编写 `skills/handler` httptest 单元测试（`POST/GET/GET:id/PUT:id/DELETE:id` 5 端点状态码 201/200/204、信封格式、路径 `:id` 不被 body `id` 覆盖、非法参数 400、404 `SKILL_NOT_FOUND`、409 `SKILL_NAME_CONFLICT` 与 `SKILL_IN_USE`）（TDD RED）in `internal/skills/handler/handler_test.go`

### Implementation for User Story 1 (TDD GREEN)

- [x] T009 [US1] 实现 `skills/store`（显式列 `selectSkillSummary` 与 `selectSkillDetail` 禁 `SELECT *`、`Create`/`GetByID`/`List`/`ListByIDs`/`Update`/`Delete`）（TDD GREEN）in `internal/skills/store/store.go`
- [x] T010 [US1] 实现 `skills/service` CRUD（`New`、`Create`/`List`/`Get`/`Update`/`Delete`、SHA-256 哈希、条件版本递增、`authctx` 审计提取、PG `23505`/`23503` 哨兵翻译）（TDD GREEN）in `internal/skills/service/service.go`
- [x] T011 [US1] 实现 `skills/handler`（`RegisterRoutes` 挂 `/skills` 5 端点、薄绑定、`failSkill` 哨兵映射）in `internal/skills/handler/handler.go`
- [x] T012 [US1] 在组合根装配 `skills` 模块（`skillstore.New` → `skillsvc.New` → `skillhandler.New(skillSvc).RegisterRoutes(v1)`）in `internal/app/server.go`

**Checkpoint**: US1 四层单测全绿、`/api/v1/skills` 全链编译通过。

---

## Phase 4: User Story 2 - 面向专家的极简目录索引与最小权限渐进披露 (Priority: P1)

**Goal**: 实现 `ResolveForAgent(ctx, skillIDs)` 与受限白名单 `use_skill` 工具源（`tool.Source`），严格拦截未绑定与停用技能读取。

**Independent Test**: `go test -race -v -run 'TestResolveForAgent|TestSkillToolSource' ./internal/skills/service/...` 全绿。

### Tests for User Story 2 (TDD RED) ⚠️

- [x] T013 [US2] 编写 `ResolveForAgent` 与 `use_skill` 工具源单元测试（多 ID 去重、`enabled=false` 自动过滤、空绑定/全停用返回空切片且 `Tools()` 为空、`Tools()` 返回精确 `use_skill` Schema、合法 `skill_name` 返回完整正文、越权读取未绑定/停用/不存在技能返回 `IsError=true` 且内容严格为 `"skill not allowed or not found"`、非法 JSON/空 `skill_name`/非 `use_skill` 工具名返回 `IsError=true`、并发调用 `Invoke` 零竞态）（TDD RED）in `internal/skills/service/toolsource_test.go`

### Implementation for User Story 2 (TDD GREEN)

- [x] T014 [US2] 实现 `ResolveForAgent` 与受限白名单 `skillToolSource`（满足 `platform/tool.Source`、`use_skill` 冻结 Schema 与最小权限校验、零磁盘读写）（TDD GREEN）in `internal/skills/service/toolsource.go`

**Checkpoint**: US2 渐进披露与越权拦截单测全绿。

---

## Phase 5: Polish & Cross-Cutting Verification（门禁与文档同步）

- [x] T015 运行 `go test -race -count=1 -cover ./internal/skills/...` 验证全部 4 个子包全绿且覆盖率均 ≥80%
- [x] T016 运行全仓构建/静态检查/全量竞态测试（`go build ./... && go vet ./... && go test ./... -race -count=1`）及依赖方向/无 `gin`/无磁盘写 grep 核查
- [x] T017 按需同步 `CLAUDE.md` / `AGENTS.md`（确认错误码表与模块登记一致）与 `docs/design/data-model.md`（若适用），核对 `quickstart.md` 与 spec §6 验收门并产出验收报告（含实库迁移 `make migrate-up && make migrate-down && make migrate-up` 人工项说明）

---

## Dependencies & Execution Order

- **Phase 2（迁移 + `api`）**: T002、T003→T004 完成后解锁 Phase 3 与 Phase 4
- **Phase 3（US1 CRUD + Handler + App）**: T005 定义 model/Store 接口后，T006→T009（store）、T007→T010（service）、T008→T011（handler）可按层并行推进，随后 T012 接线 `internal/app/server.go`
- **Phase 4（US2 `ResolveForAgent` + `use_skill`）**: 依赖 T005/T010（`service` 结构体与 `Store.ListByIDs`）
- **Phase 5（门禁验收）**: 依赖 Phase 2~4 全部完成
