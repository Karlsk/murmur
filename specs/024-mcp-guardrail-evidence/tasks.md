# Tasks: 安全护栏网关（`internal/guardrail`）、只读锁与全局 `Evidence` 落盘

**Input**: Design documents from `/specs/024-mcp-guardrail-evidence/`  
**Prerequisites**: `plan.md`, `spec.md`, `research.md`, `data-model.md`, `contracts/guardrail-api.md`, `quickstart.md`

**Tests**: 本 feature 遵循 `spec-dev` 门禁强制采用 TDD（RED → GREEN → REFACTOR），所有测试任务与实现任务配对并满足 `internal/guardrail/...` 各包覆盖率 ≥80%、全仓 `-race` 全绿。

---

## Phase 1: Setup (分支与基线)

- [x] T001 确认已切至特性分支 `024-mcp-guardrail-evidence`、`.specify/feature.json` 指向 `specs/024-mcp-guardrail-evidence`，基线 `6741954` 已全绿验证

---

## Phase 2: Foundational (迁移、前置缓存短路接缝与护栏契约层)

**Purpose**: 落盘 `00025` SQL、增量扩展 `HookDecision.CachedResult`（解除 `ToolHook` 15s 缓存命中接缝）及 `internal/guardrail/api` 契约层

- [x] T002 [P] 按 `docs/changelog/swarm-phase1/db_model.md` §2.3 与 `data-model.md` §1 逐字创建迁移文件 `migrations/00025_guardrail_evidence_schema.sql`（建表 `permission_groups`/`guardrail_rules`/`tool_evidences`、补加 `fk_agents_permission_group` 及 `+goose Down`）
- [x] T003 [P] 按 `contracts/guardrail-api.md` §C0 在 `internal/platform/tool/hook.go` 增量添加 `HookDecision.CachedResult *ToolResult`，在 `internal/platform/reactloop/loop.go` 支持 `HookAllow` + `CachedResult != nil` 时跳过 `reg.Invoke` 并仍逆序执行 `AfterExecute`，并在 `internal/platform/reactloop/loop_test.go` 补充缓存命中跳过调用但仍触发 `AfterExecute` 单测（TDD RED → GREEN）
- [x] T004 创建 `internal/guardrail/api/{api,errors,schema}.go` 与 `internal/guardrail/api/schema_test.go`（TDD RED → GREEN）：按 `contracts/guardrail-api.md` §C1/§C2 与 `data-model.md` §3 定义 `GuardrailService`、`EvidenceService`、`HookScope`、`WithApprovedCallID`/`ApprovedCallIDFrom`、全部哨兵错误（`ErrGuardrailBlocked`/`ErrPermissionGroupNotFound`/`ErrPermissionGroupNameConflict`/`ErrPermissionGroupInUse`/`ErrEvidenceNotFound`/`ErrEvidenceCitationInvalid`）以及 `UpsertPermissionGroupReq`（`UpsertPermissionGroupReq.Name`、`UpsertPermissionGroupReq.Description`、`UpsertPermissionGroupReq.SafetyMode`、`UpsertPermissionGroupReq.Rules`）、`GuardrailRuleReq`（`GuardrailRuleReq.ToolPattern`、`GuardrailRuleReq.RiskLevel`、`GuardrailRuleReq.Action`、`GuardrailRuleReq.ArgRegex` 编译校验、`GuardrailRuleReq.Reason`、`GuardrailRuleReq.Priority`、`GuardrailRuleReq.Enabled`）、`EvaluateReq`（`EvaluateReq.GroupID`、`EvaluateReq.ToolName`、`EvaluateReq.Args`）、`ListPermissionGroupsReq`（`ListPermissionGroupsReq.Page`、`ListPermissionGroupsReq.PageSize`）、`GetEvidenceReq`（`GetEvidenceReq.EvidenceID`）与对应响应 Schema

**Checkpoint**: `00025` SQL 落盘、`platform/tool` + `platform/reactloop` 与 `internal/guardrail/api` 全绿。

---

## Phase 3: User Story 1 - 权限组与参数级规则链配置及干跑验证 (Priority: P1) 🎯 MVP

**Goal**: 实现权限组与规则链 GORM 数据层、业务层 CRUD + 规则评估引擎 `evaluator.go` + 干跑 `/evaluate`。

**Independent Test**: 运行 `go test -race ./internal/guardrail/...`，验证权限组 CRUD、事务内规则全量替换、非法正则 400、同名冲突 409、被引用删除 409、`priority ASC, id ASC` 首条命中、逻辑名/裸名/派生名双匹配、`STRICT_READ_ONLY` 硬锁与内置网络运维高危防呆。

### Tests for User Story 1 (TDD RED)

- [x] T005 [P] [US1] 创建 `internal/guardrail/store/store_test.go`（TDD RED）：用 `sqlmock` 覆盖 `permission_groups` CRUD（禁 `SELECT *`）、偏移分页、`guardrail_rules` 批量读写/删除/按组计数 `CountRulesByGroupIDs`、`WithTx` 事务提交与回滚
- [x] T006 [P] [US1] 创建 `internal/guardrail/service/evaluator_test.go` 与 `internal/guardrail/service/service_test.go`（TDD RED）：表驱动覆盖 `STRICT_READ_ONLY` 硬锁、`APPROVAL_ON_WRITE`/`PERMISSIVE`、按 `priority ASC` 首条命中、逻辑名（`<server>__<tool>`）/裸名（`<tool>`）/运行时派生名（`s{id}__<tool>` / `wf__<slug>`）+ `*` 通配双匹配、`arg_regex` 规范化 JSON 匹配、内置运维高危命令拦截（`undo`/`reset bgp`/`reboot`/`shutdown`/`delete`/`format`/`rm -rf`）、权限组 CRUD 事务同步与 `23505`/`23503` 哨兵翻译

### Implementation for User Story 1 (TDD GREEN)

- [x] T007 [US1] 创建 `internal/guardrail/service/model.go`：按 `data-model.md` §2 定义 `PermissionGroup`（`PermissionGroup.Name`、`PermissionGroup.Description`、`PermissionGroup.SafetyMode`、`PermissionGroup.CreatedBy`）、`GuardrailRule`（`GuardrailRule.PermissionGroupID`、`GuardrailRule.ToolPattern`、`GuardrailRule.RiskLevel`、`GuardrailRule.Action`、`GuardrailRule.ArgRegex`、`GuardrailRule.Reason`、`GuardrailRule.Priority`、`GuardrailRule.Enabled`；禁数值/布尔 `default:` tag）及 `ToolEvidence`（`ToolEvidence.ID`、`ToolEvidence.EvidenceID`、`ToolEvidence.RunID`、`ToolEvidence.ConversationID`、`ToolEvidence.MessageID`、`ToolEvidence.ProducerAgentID`、`ToolEvidence.DeviceID`、`ToolEvidence.SourceType`、`ToolEvidence.SourceTool`、`ToolEvidence.ArgsJSON`、`ToolEvidence.Summary`、`ToolEvidence.RawContent`、`ToolEvidence.RawTruncated`、`ToolEvidence.RawSHA256`、`ToolEvidence.IsError`、`ToolEvidence.BlockedReason`、`ToolEvidence.DurationMs`、`ToolEvidence.CollectedAt`）与 `Store` 接口
- [x] T008 [US1] 创建 `internal/guardrail/store/store.go`：实现 `permission_groups` 与 `guardrail_rules` 全部显式列查询/写入与事务包装（确保 `T005` 转绿）
- [x] T009 [US1] 创建 `internal/guardrail/service/evaluator.go` 与 `internal/guardrail/service/service.go`：实现规则评估引擎（候选工具名解析 + `*` 通配匹配 + 规范化 JSON `arg_regex` + 安全模式硬锁 + 内置运维高危模板）与权限组 CRUD / `Evaluate` 干跑（确保 `T006` 转绿）

**Checkpoint**: US1 权限组 CRUD 与规则评估干跑在 `-race` 下全绿。

---

## Phase 4: User Story 2 - 运行时安全护栏 Hook、只读幂等缓存与 MCP `stdio` 二次校验 (Priority: P1)

**Goal**: 实现 `BuildToolHook(scope)` 四步硬门禁、Redis 15s 只读幂等缓存（200ms 短超时 Fail-Open 降级）与 `internal/mcp` `stdio` 注册+运行时命令白名单二次校验（`pml` P0-01）。

**Independent Test**: 使用 `miniredis` + 故障 Redis 桩 + 真实 `reactloop.Run` 验证缺失权限组 Fail-Closed、`STRICT_READ_ONLY` 拦截、`Ask` 挂起与 `ApprovedCallID` 单次放行、15s 只读缓存命中与故障降级、以及 `mcp` `stdio` 启动拦截。

### Tests for User Story 2 (TDD RED)

- [x] T010 [P] [US2] 创建 `internal/guardrail/service/hook_test.go`（TDD RED）：覆盖缺失 `permission_group_id` Fail-Closed 拒绝、会话 `STRICT_READ_ONLY` 覆写拦截、`*` 通配全工具覆盖、`arg_regex` 阻断、`HookAsk` 与 `WithApprovedCallID` 仅对同 `call.ID` 单次放行（且不绕过 `STRICT_READ_ONLY`/`HookDeny`）、`miniredis` 下 `L0_READ_ONLY`+`allow` 15s 缓存命中（验证真实 `reactloop.Run` 仅调用底层工具 1 次）与关闭/超时 Redis 时 200ms Fail-Open 降级直通
- [x] T011 [P] [US2] 在 `internal/mcp/api/schema_test.go` 与 `internal/mcp/service/mcpclient_test.go` 补充 `stdio` 命令白名单与 Shell 黑名单测试（TDD RED）：覆盖 `bash`/`sh`/`zsh`/`cmd` 拒绝、非白名单可执行文件拒绝、`python -c` / `node -e` 内联执行拒绝、以及 `npx`/`uvx`/`python3 script.py` 正常放行（含 `newTransport` 启动前二次拦截，规避 `pml` P0-01）

### Implementation for User Story 2 (TDD GREEN)

- [x] T012 [US2] 创建 `internal/guardrail/service/ulid.go` 与 `internal/guardrail/service/hook.go`：实现纯标准库 `ev_<ulid>` 生成、`roCache` Redis 15s 只读缓存（`redisx.Key("guardrail", "ro", sha256)` + 200ms 超时 Fail-Open 降级）及 `BuildToolHook(scope)` 完整 `BeforeExecute` / `AfterExecute`（确保 `T010` 转绿）
- [x] T013 [US2] 更新 `internal/mcp/api/schema.go` 与 `internal/mcp/service/mcpclient.go`：按 `contracts/guardrail-api.md` §C5 实现 `ValidateStdioCommand`，在 `validateMCPServer` 与 `newTransport` 双处强制校验（确保 `T011` 与既有 `internal/mcp/...` 测试全绿）

**Checkpoint**: 运行时护栏 Hook、Redis 15s 只读缓存降级与 MCP `stdio` 双层白名单在 `-race` 下全绿。

---

## Phase 5: User Story 3 - 全局不可变 `Evidence` 自动落盘、头部注入与防伪引用校验 (Priority: P1)

**Goal**: 实现 `tool_evidences` 存储层、`AfterExecute` 自动落盘 + `[evidence_id: ...]` 头部注入、`EvidenceService`（`GetByEvidenceID`、`ValidateCitations`、`ListByRunID`、`ListByConversationMessage`）与 `guardrail/handler` 全部 7 条 REST 路由。

**Independent Test**: 验证 `tool_evidences` 写入/查询/按 `run_id` 批量验证、`AfterExecute` 脱钩取消 ctx 落盘与头部格式、`GET /api/v1/evidences/:evidenceId` 200/404 以及权限组 6 条 HTTP 路由。

### Tests for User Story 3 (TDD RED)

- [x] T014 [P] [US3] 在 `internal/guardrail/store/store_test.go` 补充 `tool_evidences` `sqlmock` 单测（TDD RED）：覆盖 `CreateEvidence`（nil `ArgsJSON` 归一 `{}`）、`GetEvidenceByEID`、`ListEvidenceIDsByRunID`、`ListEvidencesByRunID` 与 `ListEvidencesByConvMsg`
- [x] T015 [P] [US3] 创建 `internal/guardrail/service/evidence_test.go`（TDD RED）：覆盖 `GetByEvidenceID`（存在返回详情、不存在返 `ErrEvidenceNotFound`）、`ValidateCitations`（全部匹配返空切片、混入他 Run 或伪造 ID 精确返回 `missing`、去重与空切片短路）、以及 `AfterExecute` 落盘 `ev_<ulid>`/`raw_sha256`/截断标记/脱钩已取消 ctx/头部格式验证
- [x] T016 [P] [US3] 创建 `internal/guardrail/handler/handler_test.go`（TDD RED）：用 `httptest` 覆盖 7 条路由（`POST/GET/PUT/DELETE /api/v1/permission-groups*`、`POST /api/v1/permission-groups/:id/evaluate`、`GET /api/v1/evidences/:evidenceId`）及全部状态码与哨兵映射（400/403/404/409/422）

### Implementation for User Story 3 (TDD GREEN)

- [x] T017 [US3] 在 `internal/guardrail/store/store.go` 实现 `CreateEvidence`、`GetEvidenceByEID`、`ListEvidenceIDsByRunID`、`ListEvidencesByRunID`、`ListEvidencesByConvMsg`（确保 `T014` 转绿）
- [x] T018 [US3] 创建 `internal/guardrail/service/evidence.go`：实现 `EvidenceService`（`GetByEvidenceID`、`ValidateCitations`、`ListByRunID`、`ListByConversationMessage`）并完善 `hook.go` 的 `AfterExecute` 证据落盘与头部注入（确保 `T015` 转绿）
- [x] T019 [US3] 创建 `internal/guardrail/handler/handler.go`：注册权限组 6 路由与证据查询 1 路由，映射全部哨兵错误（确保 `T016` 转绿）

**Checkpoint**: `internal/guardrail/...` 四层完整落地且全部单测在 `-race` 下通过。

---

## Phase 6: Integration, Verification Gates & Docs Sync (联调接线、覆盖率与门禁)

**Purpose**: 将 `GuardrailHook` 与 `fk_agents_permission_group` 接入 `agent` 与组合根 `server.go`，执行全量硬门禁与文档同步

- [x] T020 接线 `internal/agent` 与 `internal/app/server.go`：
  - 在 `internal/agent/service/service.go` 新增 `WithGuardrail` 选项并在 `translateAgentFK` 增加 `fk_agents_permission_group` → `guardrailapi.ErrPermissionGroupNotFound` 翻译；
  - 在 `internal/agent/service/testrunner.go` 为 `TestRun` 动态装配当前 Agent 的 `GuardrailHook`；
  - 在 `internal/agent/handler/handler.go` 映射 `guardrailapi.ErrPermissionGroupNotFound` → 404；
  - 在 `internal/agent/service/{service,testrunner}_test.go` 与 `internal/agent/handler/handler_test.go` 补充 `GuardrailHook` 拦截单专家试跑与 `fk_agents_permission_group` 404 回归测试；
  - 在 `internal/app/server.go` 装配 `guardrailStore` / `guardrailSvc` / `guardrailHandler` 并注入 `agentSvc`（`agentsvc.WithGuardrail(guardrailSvc)`）
- [x] T021 运行覆盖率门禁：`go test -race -count=1 -cover ./internal/guardrail/... ./internal/platform/tool/... ./internal/platform/reactloop/...`，确认 `internal/guardrail/...` 全部子包覆盖率 ≥80%
- [x] T022 运行关联模块与全仓硬门禁：`go test -race -count=1 ./internal/mcp/... ./internal/agent/...` 及 `go build ./... && go vet ./... && go test ./... -race -count=1`
- [x] T023 运行依赖红线与格式核查：验证 `internal/guardrail/` 零 `agent`/`workflow`/`swarm`/`chat`/`skills`/`rag`/`provider` 导入、`internal/mcp/` 零 `guardrail` 导入、`gofmt -l` 输出为空
- [x] T024 同步更新 `CLAUDE.md` 与 `AGENTS.md`（补充 `PERMISSION_GROUP_NOT_FOUND` / `PERMISSION_GROUP_NAME_CONFLICT` 错误码行，确认两文件 `diff -q` 完全一致）

---

## Dependencies & Execution Order

- **Phase 1**: 已完成（T001）。
- **Phase 2**: T002、T003 可并行，T004 依赖 T003（`platform/tool`）。
- **Phase 3 (US1 - MVP)**: 依赖 Phase 2；T005/T006 可并行 → T007 → T008 → T009。
- **Phase 4 (US2)**: 依赖 Phase 3；T010/T011 可并行 → T012/T013 可并行。
- **Phase 5 (US3)**: 依赖 Phase 3–4；T014/T015/T016 可并行 → T017 → T018 → T019。
- **Phase 6 (Integration & Gates)**: 依赖 Phase 3–5 全部完成（T020–T024）。
