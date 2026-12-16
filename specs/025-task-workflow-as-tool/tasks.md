# Tasks — Swarm 一期 spec 05 任务型工作流工具

[需求](spec.md) · [计划](plan.md) · [决策](research.md) · [数据约束](data-model.md) · [调用契约](contracts/workflow-tool.md) · [验收](quickstart.md)

以下均为待执行项。按分篇 §4 顺序，将第 5 步测试分配至相应实现之前。每次先运行对应测试，记录预期 RED，完成最小实现并重构，GREEN 后再跑 `go build ./... && go vet ./... && go test ./... -race -count=1`。同组测试与实现待全仓通过后才能勾选。已有行为回归可直接绿，禁止人为制造失败。

## Phase 1 — 准备

- [X] T001 核实 `go.mod`、`migrations/00025_guardrail_evidence_schema.sql`、功能分支与工作区，仅用隔离 PG17 在添加 00026 前实际执行 make migrate-up 和 make migrate-status，确认 25 applied、无 pending，重跑 Go 基线。

## Phase 2 — 共享迁移

- [X] T002 先按 `specs/025-task-workflow-as-tool/quickstart.md` 在隔离库准备目录断言，确认旧版缺新表、局部索引与 tool/swarm 取值。准备两种失败场景，分别模拟并发索引残留、已有新来源历史时 Down。
- [X] T003 新增 `migrations/00026_agent_workflow_tools.sql`，对齐 [data-model.md](data-model.md) 的 `agent_workflow_tools.agent_id`、`agent_workflow_tools.workflow_id`、`agent_workflow_tools.tool_alias`、`agent_workflow_tools.created_at` 和 `workflow_runs.trigger_source`。保留复合键与反查索引，补表及全列 COMMENT ON。按 D1 使用 NO TRANSACTION、原子 DDL 组及 CREATE INDEX CONCURRENTLY 创建 idx_workflow_runs_conv_msg。
- [X] T004 按 `specs/025-task-workflow-as-tool/data-model.md` 验证 up → down → up、重复 up、索引残留重试、indisvalid、谓词、CASCADE/RESTRICT、CHECK 及回滚失败不丢绑定和历史。26 applied 后进入 US1。

## Phase 3 — US1 独立调用任务（P1，最小可验证范围）

目标为 FR-001 至 FR-004。独立验收用授权清单及回显图，核对输入、输出、触发来源、深度和拒绝时零执行。

- [X] T005 [P] [US1] 在 `internal/workflow/service/toolsource_test.go` 先测绑定内路由、wf__ 数字名、描述回退、三种字段及 required、空 schema 解包 input、原文转义、错误参数、默认值、并发加载一次和失败重试。覆盖停用、草稿、非 task、未知名、加载后停用与 IsError 锚点。
- [X] T006 [P] [US1] 在 `internal/workflow/service/execute_test.go` 与 `internal/workflow/handler/handler_test.go` 先测 TriggerSource 优先级、禁止 HTTP 覆盖、tool 不得借 trial 放行、旧 console/chat/workflow 与取消。测试替身通过 ReAct 回调重入自身和间接回环，混合普通子流，深度 2 可达、3 拒绝且无新增 IO 或运行记录。
- [X] T007 [P] [US1] 在 `internal/workflow/store/store_test.go` 先用 sqlmock 验证批量元数据查询只选必要列、空集零 IO、缺失 ID、数据库错误透传。
- [X] T008 [US1] 在 `internal/workflow/api/schema.go`、`internal/workflow/service/execute.go` 落实内部可选 TriggerSource 和工具快照校验。Execute 从 ctx 读取深度，walk 向子节点传 ec.depth，executeChild 保持单次递增，原运行来源与手动试运行语义不变。
- [X] T009 [US1] 在 `internal/workflow/service/service.go`、`internal/workflow/store/store.go` 实现批量元数据查询，更新 `internal/workflow/service/service_test.go` 的 Store 替身。只读 workflows，保留实际调用时实时读图。
- [X] T010 [US1] 在 `internal/workflow/api/api.go` 和 `internal/workflow/service/toolsource.go` 实现 ToolSourceFor、惰性清单、SchemaField 映射、调用名白名单、错误截断及结果回填。Invoke 先校验 ctx 深度 +1 不超 maxNestLevel，空 schema 传解包字符串，其余传对象 JSON，Execute 显式传 TriggerSource="tool"。同步 `internal/workflow/handler/handler_test.go` 接口替身并验收 SC-001。

## Phase 4 — US2 管理授权（P1）

目标为 FR-005 至 FR-007。独立验收覆盖增查改删、类型与数量、别名保留、回滚、空列表和删除冲突，不调用真实模型。

- [X] T011 [P] [US2] 在 `internal/agent/api/schema_test.go` 与 `internal/agent/handler/handler_test.go` 先测 workflow_tool_ids 的 0/1/32/33 项、零值和重复 ID，写入数值、响应字符串、空数组与 400/404 信封。
- [X] T012 [P] [US2] 在 `internal/agent/store/store_test.go` 先测按专家读取、交集行保留别名及时间、批量添加、按范围删除、清空和异常回滚。
- [X] T013 [P] [US2] 在 `internal/agent/service/service_test.go` 与 `internal/agent/service/toolsource_test.go` 先测管道仅 chat、工具仅 task、缺失目标、检查失败、23503、事务原子性、缓存版本与失效。覆盖同任务异别名、同别名不同专家、重名冲突、原名越权和过期授权清单。
- [X] T014 [P] [US2] 在 `internal/workflow/service/service_test.go` 和 `internal/workflow/handler/handler_test.go` 用 agent_workflow_tools_workflow_id_fkey 验证删除返回 409 WORKFLOW_IN_USE、失败不删缓存，保留旧 FK 和 23505 回归。
- [X] T015 [US2] 在 `internal/agent/api/schema.go` 与 `internal/agent/service/model.go` 增加创建、更新、详情的 WorkflowToolIDs 与绑定模型，按 `specs/025-task-workflow-as-tool/contracts/workflow-tool.md` 实现 Validate，保持旧请求兼容。
- [X] T016 [US2] 在 `internal/agent/service/service.go`、`internal/agent/store/store.go` 扩展 Store 和事务同步，按 [data-model.md](data-model.md) 的 `agent_workflow_tools.agent_id`、`agent_workflow_tools.workflow_id` 限定集合，保留 `agent_workflow_tools.tool_alias`、`agent_workflow_tools.created_at`，同步 `internal/agent/service/service_test.go` 替身。
- [X] T017 [US2] 在 `internal/agent/service/service.go` 定义 WorkflowTypeChecker 和 WorkflowToolSourceFactory，仅使用标准库与 platform/tool。事务外校验类型及存在性，分别映射 400 VALIDATION_FAILED、404 WORKFLOW_NOT_FOUND，事务内处理关联表 FK 竞态。详情用 detail:v3:%d，成功后失效，未绑返 []。
- [X] T018 [US2] 在 `internal/agent/service/toolsource.go` 按 D2 封装两个入口共用的当前专家绑定解析、ID 交集、别名双向路由及名称冲突拒绝。保留公开名和 CallID，不引入 workflow/api，验收 SC-002 及 SC-004 删除保护。

## Phase 5 — US3 试跑、普通对话与证据（P1）

目标为 FR-008 至 FR-010。独立验收用固定应答和实际 Guardrail Hook，核查每个入口的可用工具、权限拦截、试跑隔离及证据编号。

- [X] T019 [P] [US3] 在 `internal/guardrail/service/hook_test.go` 先测 D2，显式 L0 Allow 且预置同名缓存时 wf__ 零读写，仍检查缺失组、只读、拒绝、审批与 Evidence。MCP 正常命中和回填写法不变。
- [X] T020 [P] [US3] 在 `internal/agent/service/testrunner_test.go` 先测任务单独绑定、三源并存、同名跨专家、技能目录、审批零执行和 Trace 中的工具结果，断言不写 conversations/messages。
- [X] T021 [P] [US3] 在 `internal/chat/service/toolloop_test.go`、`internal/chat/service/turn_test.go` 先测单独及混合来源、整服并集去重、技能提示与 RAG、权限组及会话消息、WaitingApproval、断连、流式和一次输出、空工具、降级及管道优先。
- [X] T022 [P] [US3] 在 `internal/app/workflow_tool_test.go` 先建跨域联调测试，使用真实服务与假 Store、假模型，贯通已发布 task → 试跑及 Chat → Guardrail → tool_evidences，核对 workflow_tool、evidence_id 与持久化一致、失败不伪造编号、不同专家结果不串用。
- [X] T023 [US3] 在 `internal/guardrail/service/hook.go` 仅对 wf__ 排除只读结果缓存读写，保留完整策略、审批与证据链，不改变 MCP 的 15 秒缓存键和命中条件。
- [X] T024 [US3] 在 `internal/agent/service/testrunner.go` 合并绑定工作流、MCP 精细与整服、Skill 来源进一个 Registry，沿用试跑护栏、Trace 与 executions。
- [X] T025 [US3] 在 `internal/chat/service/service.go` 与 `internal/chat/service/tools.go` 接入窄接口，读取 ToolIDs、MCPServerIDs、WorkflowToolIDs、SkillIDs，聚合三源，保留空集、Registry 降级和 llm.ValidateTools，不直接 import skills 或 guardrail。
- [X] T026 [US3] 在 `internal/chat/service/turn.go` 追加技能目录，按专家、权限组、会话和本轮用户消息注入 ToolHooks。处理待审批零执行及两种输出，保留管道提前返回和已有 SSE 顺序。
- [X] T027 [US3] 在 `internal/app/server.go` 将 ragSvc、workflowSvc 移到 agentSvc 之前，一次性注入类型检查与来源工厂，适配绑定解析、技能及护栏给 Chat。验证 T022 和 SC-003、SC-004，后续 Swarm 可复用来源。

## Phase 6 — 文档与验收

- [X] T028 [P] 同步 `docs/changelog/swarm-phase1/db_model.md`、`docs/changelog/swarm-phase1/impl_spec_05_task_workflow_as_tool.md`、`docs/changelog/swarm-phase1/impl_spec_04_mcp_guardrail_evidence.md` 中已批准的 D1、D2、空输入和全列注释，核对 SQL 等价与用户补充。
- [X] T029 [P] 同步 `CLAUDE.md` 和 `AGENTS.md` 的索引地图、工作流预检及错误码说明，更新 `docs/design/data-model.md` 和 `docs/changelog/workflow/deferred_items.md` 第 3、4 项。保持双份仓规一致。
- [X] T030 依 `specs/025-task-workflow-as-tool/quickstart.md` 执行全仓 build/vet/race、目标包分别 ≥80%、前置回归、DAG grep、仅改动 Go 文件 gofmt、diff 和历史迁移检查。隔离库查 26 applied，核对全部交付文件与测试，清理临时资源。报告证据、review 行号及待人工项，未经授权不提交。

## Dependencies & Execution Order

T001 → T002–T004 → US1 → US2 → US3 → T028、T029 → T030。各阶段先验证测试，再按编号实现。分篇 §4 第 5 步的验收由 T005–T007、T011–T014、T019–T022 先行定义，T030 汇总。

## Parallel Examples

US1 的 T005–T007、US2 的 T011–T014、US3 的 T019–T022 各自可并行编写，使用独立文件。T028 与 T029 可并行。接口替身与实现一起编译，避免把无关编译错误当成预期 RED。

## Implementation Strategy

完成 US1 即可用假授权清单独立演示任务工具。US2 补齐持久授权，US3 交付真实入口。全部通过后才可建议提交。用户要求代码按独立逻辑拆分，文档单独提交。分篇可提交节点为 `feat(workflow): 00026 task 型 Workflow 注册为 Agent 虚拟工具并收紧类型绑定`。
