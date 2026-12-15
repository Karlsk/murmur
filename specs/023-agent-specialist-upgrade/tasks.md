# Tasks: 统一一等公民 Agent 升级、专家绑定与单专家独立试跑

**Input**: Design documents from `/specs/023-agent-specialist-upgrade/`  
**Prerequisites**: `plan.md`, `spec.md`, `research.md`, `data-model.md`, `contracts/agent-specialist-api.md`, `quickstart.md`

**Tests**: 本 feature 遵循 `spec-dev` 门禁强制采用 TDD（RED → GREEN → REFACTOR），所有测试任务与实现任务配对并满足 `internal/agent/...` 及 `internal/platform/swarmtypes/...` 覆盖率 ≥80%、`-race` 全绿。

**Organization**: 按用户故事分阶段组织（P1 US1 → P1 US2 → P2 US3），每个阶段可独立编译与独立测试。

---

## Phase 1: Setup (环境与分支基线)

**Purpose**: 确认特性分支与全仓测试基线

- [x] T001 确认已切至特性分支 `023-agent-specialist-upgrade`、`.specify/feature.json` 指向 `specs/023-agent-specialist-upgrade`，并验证基线 `go build ./... && go vet ./... && go test ./... -race -count=1` 全绿

---

## Phase 2: Foundational (阻塞前置基建)

**Purpose**: 落盘跨模块冻结纯类型包与数据库迁移 SQL（所有用户故事的前置依赖）

**⚠️ CRITICAL**: 仅在本阶段完成后方可开始 US1 / US2 / US3 实现。

- [x] T002 [P] 按 `contracts/agent-specialist-api.md` §C0（逐字取自 `docs/design/swarm-architecture-adr.md` §3）新增纯标准库类型包 `internal/platform/swarmtypes/types.go`，并在 `internal/platform/swarmtypes/types_test.go` 补充 JSON 序列化与常量枚举单测（严禁任何 `internal/` 导入）
- [x] T003 [P] 按 `docs/changelog/swarm-phase1/db_model.md` §2.2 与 `data-model.md` §1 逐字创建迁移文件 `migrations/00024_agent_specialist_upgrade.sql`（`agents` 新增 `role`/`runtime_kind`/`when_to_use`/`max_rounds`/`permission_group_id`/`labels` 与索引、新建 `agent_skills`/`agent_mcp_servers`/`agent_test_traces` 及配套 `+goose Down` 回滚段）

**Checkpoint**: `internal/platform/swarmtypes` 编译与单测通过，`00024` SQL 语法完整；可进入用户故事实现。

---

## Phase 3: User Story 1 - 一等公民专家配置、多能力绑定与向后兼容管理 (Priority: P1) 🎯 MVP

**Goal**: 增量扩展 `agent` 四层的角色模型、执行形态、专长说明、轮数上限、权限组配置位、标签与 `mcp_server_ids`/`skill_ids` 多对多绑定，放宽精细工具绑定上限至 64，支持按 `role` 筛选分页列表与 4 项绑定批量计数，并保持旧请求 100% 向后兼容。

**Independent Test**: 运行 `go test -race ./internal/agent/...`，验证旧版最小请求体自动补默认值、全字段创建/更新事务原子替换 4 张绑定表、64 工具 / 32 Server / 32 Skill 校验、按 `role` 过滤与批量聚合计数以及不存在 Skill / MCP Server 翻译为明确 404。

### Tests for User Story 1 (TDD RED)

- [x] T004 [P] [US1] 在 `internal/agent/api/schema_test.go` 编写校验失败用例（TDD RED）：覆盖 `CreateAgentReq.ToolIDs`/`UpdateAgentReq.ToolIDs`/`BindToolsReq.ToolIDs` 放宽至 `MaxToolBindings=64`（含 64 通过、65 拒绝、重复 ID 拒绝），以及 `CreateAgentReq.Role`/`UpdateAgentReq.Role`/`ListAgentsReq.Role`、`CreateAgentReq.RuntimeKind`/`UpdateAgentReq.RuntimeKind`、`CreateAgentReq.WhenToUse`/`UpdateAgentReq.WhenToUse`、`CreateAgentReq.MaxRounds`/`UpdateAgentReq.MaxRounds`、`CreateAgentReq.PermissionGroupID`/`UpdateAgentReq.PermissionGroupID`、`CreateAgentReq.MCPServerIDs`/`UpdateAgentReq.MCPServerIDs`、`CreateAgentReq.SkillIDs`/`UpdateAgentReq.SkillIDs`、`CreateAgentReq.Labels`/`UpdateAgentReq.Labels` 的边界校验（字段约束以 `data-model.md` §3 为准）
- [x] T005 [P] [US1] 在 `internal/agent/store/store_test.go` 更新 `selectAgent` 列断言并新增 `sqlmock` 单测（TDD RED）：覆盖 `ListAgents` 带 `role` 条件过滤、`ListAgentsByIDs` 批量查询、`agent_skills` 与 `agent_mcp_servers` 读写与全量替换、以及按页批量 `GROUP BY` 统计 `CountSkillsByAgentIDs` / `CountMCPServersByAgentIDs`
- [x] T006 [P] [US1] 在 `internal/agent/service/service_test.go` 编写服务层单测（TDD RED）：覆盖旧版最小请求自动补齐默认值（`specialist`/`local_react`/`8`/`{}`）、全字段创建/更新事务同步 4 张绑定表与详情缓存失效、按 `role` 列表与 `skill_count`/`mcp_server_count` 批量组装、以及 `23503` 外键冲突按约束名翻译为 `skillsapi.ErrSkillNotFound` / `mcpapi.ErrMCPServerNotFound`

### Implementation for User Story 1 (TDD GREEN)

- [x] T007 [US1] 扩展 `internal/agent/api/schema.go` 与 `internal/agent/api/errors.go`：按 `data-model.md` §3 放宽 `MaxToolBindings=64`、补齐 `CreateAgentReq`/`UpdateAgentReq`/`ListAgentsReq`/`AgentSummarySchema`/`AgentDetailSchema` 新增字段（显式遵循 `data-model.md` §3 对 `CreateAgentReq.*`/`UpdateAgentReq.*`/`BindToolsReq.ToolIDs`/`ListAgentsReq.Role` 的全部约束），并新增哨兵错误 `ErrTestTraceNotFound`
- [x] T008 [US1] 扩展 `internal/agent/service/model.go`：按 `data-model.md` §2 扩展 `Agent` 字段（`Agent.Role`、`Agent.RuntimeKind`、`Agent.WhenToUse`、`Agent.MaxRounds`、`Agent.PermissionGroupID`、`Agent.Labels`；严禁对 `MaxRounds` 加 GORM `default:` tag），新增 `AgentSkill`（`AgentSkill.AgentID`、`AgentSkill.SkillID`、`AgentSkill.CreatedAt`）与 `AgentMCPServer`（`AgentMCPServer.AgentID`、`AgentMCPServer.MCPServerID`、`AgentMCPServer.CreatedAt`），并在 `Store` 接口声明新方法
- [x] T009 [US1] 实现 `internal/agent/store/store.go`：扩展 `selectAgent` 显式列清单（禁 `SELECT *`）、在 `ListAgents` 增加 `role` 可选过滤、实现 `ListAgentsByIDs` 与 `agent_skills`/`agent_mcp_servers` 的 `List`/`Replace`/`CountByAgentIDs`（确保 `T005` 转绿）
- [x] T010 [US1] 实现 `internal/agent/service/service.go`：将 `New` 升级为向后兼容函数式选项 `New(store, models, tools, cm, opts ...Option)`（支持 `WithSkills`/`WithLLMClients`/`WithExecutions`/`WithToolHooks`，保持既有单测零破坏），在 `Create`/`Update`/`Get`/`List` 中完成默认值填充、4 张绑定表原子事务替换、`23503` 外键约束翻译（`fk_agent_skills_skill_id` / `agent_skills_skill_id_fkey` → `skillsapi.ErrSkillNotFound`、`agent_mcp_servers_mcp_server_id_fkey` → `mcpapi.ErrMCPServerNotFound`）、`role` 透传与批量计数（确保 `T004`、`T006` 转绿）
- [x] T011 [US1] 更新 `internal/agent/handler/handler.go` 与 `internal/agent/handler/handler_test.go`：透传 `ListAgentsReq.Role`（校验非法 `role` 返 400），在 `failAgent` 映射 `skillsapi.ErrSkillNotFound`（404 `SKILL_NOT_FOUND`）与 `mcpapi.ErrMCPServerNotFound`（404 `MCP_SERVER_NOT_FOUND`）并补齐对应 Handler 单测

**Checkpoint**: US1 全部单测在 `-race` 下通过，旧版客户端与 `chat`/`workflow` 零回归。

---

## Phase 4: User Story 2 - 隔离式单专家独立试跑与结构化 Trace 回溯 (Priority: P1)

**Goal**: 实现与对话会话严格隔离的单专家独立试跑 `POST /api/v1/agents/:id/test`，自动装配主模型、MCP Server 整服 + 精细工具并集与绑定启用技能（目录索引 + `use_skill` 工具），经升级版 `reactloop` 执行并预留 `toolHooks` 注入位，同时写入 `executions` 与 `agent_test_traces`（成功/失败均落盘），并提供游标分页历史列表与归属校验详情查询接口。

**Independent Test**: 运行 `go test -race ./internal/agent/...`，使用 stub `llm.Streamer`、`mcp.ToolSourceFor` 与 `skills.SkillService` 验证单专家试跑完整链路（含并发工具调用、Skill 目录注入与 `use_skill` 执行、失败路径落盘、`executions` 记录、零会话表触碰、游标分页不含 `events` 与跨 `agent_id` 查 Trace 返回 404）。

### Tests for User Story 2 (TDD RED)

- [x] T012 [P] [US2] 在 `internal/agent/api/schema_test.go` 补充单专家试跑与 Trace 请求契约单测（TDD RED）：覆盖 `TestAgentReq.AgentID`/`TestAgentReq.Prompt`、`ListTestTracesReq.AgentID`/`ListTestTracesReq.Limit`/`ListTestTracesReq.Cursor`、`GetTestTraceReq.AgentID`/`GetTestTraceReq.TraceID` 的校验边界（约束以 `data-model.md` §3 为准）
- [x] T013 [P] [US2] 在 `internal/agent/store/store_test.go` 补充 `agent_test_traces` `sqlmock` 单测（TDD RED）：覆盖 `CreateTestTrace`、`ListTestTraces` keyset 游标分页（`(created_at DESC, id DESC)`、显式列清单排除 `events`、支持 `cursor` 与 `limit+1` 判定 `has_more`）以及 `GetTestTrace` 联合过滤 `WHERE id = $1 AND agent_id = $2`
- [x] T014 [P] [US2] 创建 `internal/agent/service/testrunner_test.go` 编写单专家试跑与 Trace 查询单测（TDD RED）：覆盖成功多轮试跑（验证系统提示词追加 Skill 目录、`mcp.ToolSourceFor` 同时传入 `ToolIDs` 与 `ServerIDs`、`use_skill` 工具可被调用、采集 `llm_call`/`tool_call`/`tool_result` 递增 `seq` 事件、`executions` 写入且 `ConversationID==nil`、`agent_test_traces` 落盘且返回 `trace_id`）、模型报错失败路径（仍落盘 `status=failed` 与 `error_msg`）、`toolHooks` 透传给 `reactloop`、Trace 落盘失败降级记告警不掩盖结果、`ListTestTraces` 游标编解码与 `GetTestTrace` 跨 Agent 返回 `ErrTestTraceNotFound`
- [x] T015 [P] [US2] 在 `internal/agent/handler/handler_test.go` 补充 3 条新路由单测（TDD RED）：覆盖 `POST /api/v1/agents/:id/test`（200 成功/失败信封、400 空 prompt、404 Agent/Model 不存在）、`GET /api/v1/agents/:id/test-traces`（200 游标列表、400 非法 cursor/limit、404 Agent 不存在）与 `GET /api/v1/agents/:id/test-traces/:traceId`（200 完整事件流、404 `AGENT_TEST_TRACE_NOT_FOUND`）

### Implementation for User Story 2 (TDD GREEN)

- [x] T016 [US2] 扩展 `internal/agent/api/api.go` 与 `internal/agent/api/schema.go`：按 `contracts/agent-specialist-api.md` §C1/§C2 与 `data-model.md` §3 增加 `TraceEventSchema`、`TestAgentReq`（`TestAgentReq.AgentID`、`TestAgentReq.Prompt`）、`TestAgentResult`、`ListTestTracesReq`（`ListTestTracesReq.AgentID`、`ListTestTracesReq.Limit`、`ListTestTracesReq.Cursor`）、`TestTraceSummarySchema`、`TestTraceListResult`、`GetTestTraceReq`（`GetTestTraceReq.AgentID`、`GetTestTraceReq.TraceID`）、`TestTraceDetailSchema`，并在 `AgentService` 接口新增 `TestRun` / `ListTestTraces` / `GetTestTrace`（确保 `T012` 转绿）
- [x] T017 [US2] 扩展 `internal/agent/service/model.go` 与 `internal/agent/store/store.go`：按 `data-model.md` §2 定义 `AgentTestTrace` 模型（`AgentTestTrace.AgentID`、`AgentTestTrace.AgentName`、`AgentTestTrace.Status`、`AgentTestTrace.Prompt`、`AgentTestTrace.ModelName`、`AgentTestTrace.Rounds`、`AgentTestTrace.DurationMs`、`AgentTestTrace.Output`、`AgentTestTrace.ErrorMsg`、`AgentTestTrace.Events`、`AgentTestTrace.CreatedBy`），在 `Store` 接口与 `store.go` 实现 `CreateTestTrace`、`ListTestTraces`（keyset 游标分页、显式排除 `events` 列）与 `GetTestTrace`（`WHERE id = ? AND agent_id = ?`）（确保 `T013` 转绿）
- [x] T018 [US2] 创建 `internal/agent/service/testrunner.go`：实现 `TestRun`、`ListTestTraces`、`GetTestTrace`：加载 Agent 与主模型（`ResolveLLMConfig` + `llm.Manager.Client`）、构造 `mcp.ToolSourceFor(ToolIDs, ServerIDs)` 与 `skills.ResolveForAgent(SkillIDs)`（追加 `FormatSkillsPrompt` 至系统提示词并合并 `use_skill` Source）、经 `reactloop.Run` 执行（`MaxRounds=agent.MaxRounds`、`MaxConcurrentTools=4`、`CompactConfig`、`StallConfig`、预留 `ToolHooks: s.toolHooks`）、在 `reactloop.Hooks` 中采集按 `seq` 递增的 `llm_call`/`tool_call`/`tool_result`（含 20,000 rune 截断保护）、写 `executions`（`ConversationID=nil`）与 `agent_test_traces`（成功/失败均落盘，写库失败仅 WARN）（确保 `T014` 转绿）
- [x] T019 [US2] 更新 `internal/agent/handler/handler.go` 与 `internal/app/server.go`：注册 `POST /api/v1/agents/:id/test`、`GET /api/v1/agents/:id/test-traces`、`GET /api/v1/agents/:id/test-traces/:traceId`，在 `failAgent` 映射 `agentapi.ErrTestTraceNotFound` → 404 `AGENT_TEST_TRACE_NOT_FOUND` 与 `page.ErrInvalidCursor` → 400 `INVALID_PARAM`；在 `internal/app/server.go` 为 `agentsvc.New` 注入 `WithSkills(skillsSvc)`、`WithLLMClients(llmManager)`、`WithExecutions(execStore)`（确保 `T015` 转绿）

**Checkpoint**: US2 完整链路（API → Service → TestRunner → Store → Handler → App 组合根）在 `-race` 下全绿。

---

## Phase 5: User Story 3 - 统一能力画像（AgentCard）导出 (Priority: P2)

**Goal**: 在 `agent/api` 与 `agent/service` 暴露 `GetAgentCard` 和 `ListAgentCards`，将统一 Agent 元数据映射为跨模块共享的 `swarmtypes.AgentCard`（中心本地专家恒设 `Online: true`）。

**Independent Test**: 运行 `go test -race ./internal/agent/...`，验证单条导出、单条不存在返回 `ErrAgentNotFound`、批量去重单 SQL 查询以及空入参返回非 `nil` 空切片。

### Tests for User Story 3 (TDD RED)

- [x] T020 [P] [US3] 在 `internal/agent/service/service_test.go` 新增 `GetAgentCard` 与 `ListAgentCards` 单测（TDD RED）：覆盖单条字段映射（`AgentID` 字符串化、`Role`/`RuntimeKind`/`WhenToUse`/`Labels`/`Online=true`）、单条不存在返回 `ErrAgentNotFound`、批量 ID 去重查询、以及空切片入参零 DB 查询直接返回空 `[]swarmtypes.AgentCard{}`

### Implementation for User Story 3 (TDD GREEN)

- [x] T021 [US3] 在 `internal/agent/api/api.go` 添加 `GetAgentCard(ctx context.Context, id uint64) (*swarmtypes.AgentCard, error)` 与 `ListAgentCards(ctx context.Context, ids []uint64) ([]swarmtypes.AgentCard, error)`，在 `internal/agent/service/service.go` 实现两方法（复用 `store.ListAgentsByIDs` 并克隆/归一 `Labels`），同步更新 `internal/agent/handler/handler_test.go` 中的 `mockAgentService`（确保 `T020` 转绿）

**Checkpoint**: 全部三个用户故事均完成且独立测试通过。

---

## Phase 6: Polish & Cross-Cutting Verification (门禁、覆盖率与文档同步)

**Purpose**: 执行全部硬门禁与规范核查，确保零回归、高覆盖率与文档同步

- [x] T022 运行覆盖率核查：`go test -race -count=1 -cover ./internal/agent/... ./internal/platform/swarmtypes/...`，确认全部子包覆盖率 ≥80%，如任一子包不足则补充关键分支单测
- [x] T023 运行关联模块回归与全仓门禁：`go test -race -count=1 ./internal/chat/... ./internal/workflow/... ./internal/mcp/... ./internal/skills/...` 及 `go build ./... && go vet ./... && go test ./... -race -count=1`
- [x] T024 运行依赖方向与格式核查：验证 `internal/agent/` 零 `workflow`/`rag`/`chat`/`guardrail`/`swarm` 导入、`internal/platform/swarmtypes/` 零 `internal/` 导入、`gofmt -l internal/agent internal/platform/swarmtypes internal/app/server.go` 输出为空
- [x] T025 同步更新 `CLAUDE.md` 与 `AGENTS.md` 中的错误码表（补充 `AGENT_TEST_TRACE_NOT_FOUND` 404，保持两文件全量一致），确认 `deploy/backend/Dockerfile` 未被改动

---

## Dependencies & Execution Order

### Phase Dependencies

- **Phase 1 (Setup)**: 已完成（T001）。
- **Phase 2 (Foundational)**: T002、T003 可并行，全部完成后解除阻塞。
- **Phase 3 (US1 - P1 MVP)**: 依赖 Phase 2；内部严格 TDD（T004/T005/T006 可并行 → T007 → T008 → T009 → T010 → T011）。
- **Phase 4 (US2 - P1)**: 依赖 Phase 3（复用了 `Agent` 扩展模型、`agent_skills`/`agent_mcp_servers` 读取与 `New` 选项构造）；内部严格 TDD（T012/T013/T014/T015 可并行 → T016 → T017 → T018 → T019）。
- **Phase 5 (US3 - P2)**: 依赖 Phase 3 的 `Agent` 模型与 `store.ListAgentsByIDs`（T020 → T021）。
- **Phase 6 (Polish)**: 依赖 Phase 3–5 全部完成（T022–T025）。

### Parallel Opportunities

- Phase 2: `T002`（`swarmtypes`）与 `T003`（`00024` SQL）不同目录完全并行。
- US1 RED: `T004`（`api`）、`T005`（`store`）、`T006`（`service`）不同文件可并行编写。
- US2 RED: `T012`（`api`）、`T013`（`store`）、`T014`（`testrunner`）、`T015`（`handler`）不同文件可并行编写。

### Implementation Strategy

- **MVP First**: Phase 1–3 完成后即可独立交付统一一等公民 Agent CRUD + 多能力绑定 + 按角色筛选。
- **Incremental Delivery**: Phase 4 交付独立试跑与结构化 Trace 闭环；Phase 5 交付 `AgentCard` 导出；Phase 6 跑齐覆盖率、依赖红线与全仓回归门禁。
