---

description: "Actionable, dependency-ordered TDD tasks for platform/reactloop harness9 upgrade (swarm-phase1 spec 01)"
---

# Tasks: 平台 ReAct 循环内核升级（吸收 harness9 核心能力）

**Input**: Design documents from `/specs/021-reactloop-harness-upgrade/`  
**Prerequisites**: `plan.md`, `spec.md`, `research.md`, `data-model.md`, `contracts/reactloop-api.md`, `quickstart.md`

**Tests**: 本 feature 严格按 TDD（RED → GREEN → REFACTOR）执行，每个 User Story 均先写失败测试，再实现最小代码转绿。

**Organization**: 严格按 User Story 组织并对齐 `docs/changelog/swarm-phase1/impl_spec_01_reactloop_harness_upgrade.md` §5 实施顺序与 §2 交付物清单。

## Format: `[ID] [P?] [Story] Description`

- **[P]**: 可并行执行（不同文件、无未完成依赖）
- **[Story]**: 对应 `spec.md` 中的 User Story（US1~US5）

---

## Phase 1: Setup（环境与基线确认）

**Purpose**: 确认目录结构、分支与既有基线状态（已在前置核查通过，无新增目录或迁移）。

- [x] T001 确认 feature 分支 `021-reactloop-harness-upgrade`、零迁移状态（最新 `migrations/00022_workflow_react_node.sql`）与既有全仓测试基线绿

---

## Phase 2: Foundational（`platform/tool` Hook 契约基座）

**Purpose**: 落地 spec §3.1 冻结的 `tool.ToolHook` 契约，作为 US2 与 `reactloop.Config.ToolHooks` 的阻塞前提。

- [x] T002 [P] 编写 `ToolHook` / `HookAction` / `HookDecision` 契约与零值行为单元测试（TDD RED）in `internal/platform/tool/hook_test.go`
- [x] T003 实现 `HookAction`（`HookAllow`/`HookAsk`/`HookDeny`）、`HookDecision`（对齐 `data-model.md` 中 `HookDecision.Action`、`HookDecision.Reason`、`HookDecision.RiskLevel`、`HookDecision.RuleID`）与 `ToolHook` 接口（纯标准库，逐字对齐 `contracts/reactloop-api.md` C1）in `internal/platform/tool/hook.go`

**Checkpoint**: `go test -race -cover ./internal/platform/tool/...` 全绿且覆盖率 ≥80%。

---

## Phase 3: User Story 3 - 五档渐进式上下文压缩、孤立工具对修复与计划锚点免疫 (Priority: P1)

**Goal**: 搬迁并适配 `harness9` 基础压缩器族与 `ProgressiveCompactor` 五档压缩器至 `llm.Message`，保证零本地磁盘 I/O 与双向孤立工具对修复，并在 `reactloop.Run` 中接入 `Compactor` 与 `PinnedMessages` 免疫注入。

**Independent Test**: `go test -race -v -run 'Test.*Compact|TestEstimate|TestRepairOrphaned|TestAnchor|TestProgressive|TestRunCompactor|TestRunPinned' ./internal/platform/reactloop/...` 全绿。

### Tests for User Story 3 (TDD RED) ⚠️

- [x] T004 [P] [US3] 编写基础压缩器族单元测试（`EstimateTokens`、`EstimateToolTokens`、`FormatTokenCount`、`SlidingWindowCompactor` 边界回溯、`TokenBudgetCompactor` 预算裁剪与 `CompactForce` 首条任务锚点保护、`repairOrphanedToolPairs` 双向修复含 `llm.RoleTool` 与 `ToolName`）in `internal/platform/reactloop/compaction_test.go`
- [x] T005 [P] [US3] 编写 `ProgressiveCompactor` 与结构化锚点单元测试（`ParseAnchorsAndSummary` 五项固定顺序与 N/A 填充、`MergeAnchors` 增量覆盖、`<60%/60-70%/70-80%/80-95%/≥95%` 五档触发、`TierWarn` 回调式 Offload 与无外存器纯内存截断且不污染入参切片、摘要失败回退 `Fallback`、`TierEmergency` 强截断、`CompactWithRecord` 审计字段）in `internal/platform/reactloop/compaction_test.go`

### Implementation for User Story 3 (TDD GREEN)

- [x] T006 [US3] 搬迁并适配基础压缩器族（`Compactor`、`ForceCompactor`、`RecordedCompactor`、`EstimateTokens`、`EstimateToolTokens`、`FormatTokenCount`、`SlidingWindowCompactor`、`TokenBudgetCompactor`、`repairOrphanedToolPairs`——约束引用 `data-model.md` `SlidingWindowCompactor` 与 `TokenBudgetCompactor`）in `internal/platform/reactloop/compaction.go`
- [x] T007 [US3] 搬迁并适配五档渐进压缩器与结构化锚点（`CompactionTier`、`AnchorType`、`Anchor`、`ParseAnchorsAndSummary`、`MergeAnchors`、`OffloadEntry`、`OffloadFunc`、`CompactionRecord`、`Summarizer`、`ProgressiveCompactor`——约束引用 `data-model.md` `CompactionRecord.*`、`OffloadEntry.*` 与 `ProgressiveCompactor`，严禁本地磁盘写）in `internal/platform/reactloop/progressive_compactor.go`
- [x] T008 [US3] 编写 `reactloop.Run` 集成 `Compactor`（写回 `seq` 且零入参副作用）与 `PinnedMessages`（每轮压缩后原样追加至临时发送视图末尾且不入 `seq`、支持轮内动态更新）的单元测试（TDD RED）in `internal/platform/reactloop/loop_test.go`
- [x] T009 [US3] 扩展 `reactloop.Config` 增加 `Compactor` 与 `PinnedMessages`（约束引用 `data-model.md` `Config.Compactor`、`Config.PinnedMessages`）并在 `Run` 每轮 LLM 调用前接入写回式压缩与瞬态锚点末尾追加 in `internal/platform/reactloop/loop.go`

**Checkpoint**: 压缩器族、五档渐进压缩、孤立工具对修复与 `PinnedMessages` 免疫测试全绿。

---

## Phase 4: User Story 1 - 有界并发工具执行与确定性结果保序 (Priority: P1) 🎯 MVP

**Goal**: 在 `reactloop.Run` 中实现 `MaxConcurrentTools` 有界信号量并发工具执行、确定性原序结果回写与单工具独立 `ToolTimeout` 超时控制。

**Independent Test**: `go test -race -v -run 'TestRunConcurrent|TestRunToolTimeout' ./internal/platform/reactloop/...` 全绿且零竞态。

### Tests for User Story 1 (TDD RED) ⚠️

- [x] T010 [US1] 编写并发工具调度单元测试（并发度严格 ≤ `MaxConcurrentTools`、后发起先完成仍严格按原序 `[0,1,2]` 触发 `OnToolResult` 与写回 `seq`、同轮单工具触发 `ToolTimeout` 仅该工具超时失败不影响同轮其余工具、并发模式下 `OnToolCall` 返回 error 立即中止且零工具调用、`MaxConcurrentTools <= 1` 保持串行语义）in `internal/platform/reactloop/loop_test.go`

### Implementation for User Story 1 (TDD GREEN)

- [x] T011 [US1] 扩展 `reactloop.Config` 增加 `MaxConcurrentTools`、`ToolTimeout`（约束引用 `data-model.md` `Config.MaxConcurrentTools`、`Config.ToolTimeout`）并实现有界信号量并发执行、每工具独立 `WithTimeout` 子 ctx 与按原索引收集后确定性顺序回调/写回 in `internal/platform/reactloop/loop.go`

**Checkpoint**: 并发保序、独立超时与竞态测试全绿，既有 10 个回归用例零失败。

---

## Phase 5: User Story 2 - 工具执行前/后三态拦截与非阻塞审批挂起 (Priority: P1)

**Goal**: 在 `reactloop.Run` 中接入 `ToolHooks` 洋葱链，实现 `HookAllow` / `HookDeny`（`"BLOCKED: " + reason`）/ `HookAsk`（非阻塞返回 `Result.WaitingApproval` + `nil` error）与审批/工具超时 ctx 隔离。

**Independent Test**: `go test -race -v -run 'TestRunToolHooks' ./internal/platform/reactloop/...` 全绿。

### Tests for User Story 2 (TDD RED) ⚠️

- [x] T012 [US2] 编写 `ToolHooks` 单元测试（多 hook `BeforeExecute` 正序 + `AfterExecute` 逆序洋葱模型与结果改写、`AfterExecute` 收到未截断原始输出再由 loop 统一截断、`HookDeny` 立即短路返回 `"BLOCKED: " + reason` 且跳过后续 hook/工具/`AfterExecute`、`HookAsk` 立即退出本轮返回 `Result.WaitingApproval` 与 `nil` error 且同轮未执行工具零副作用、`BeforeExecute` 返回 error 时 Fail-Closed 阻断执行、`BeforeExecute` 耗时超过 `ToolTimeout` 仍不触发工具超时证明父会话 ctx 隔离）in `internal/platform/reactloop/loop_test.go`

### Implementation for User Story 2 (TDD GREEN)

- [x] T013 [US2] 扩展 `reactloop.Config` 增加 `ToolHooks`、新增 `ApprovalSignal` 结构体与 `Result.WaitingApproval` 字段（约束引用 `data-model.md` `Config.ToolHooks`、`ApprovalSignal.*`、`Result.WaitingApproval`，逐字对齐 `contracts/reactloop-api.md` C2），实现串行前置预检（父 ctx）+ 逆序后置 `AfterExecute` + 非阻塞 `HookAsk` 挂起返回 in `internal/platform/reactloop/loop.go`

**Checkpoint**: Hook 三态决策、洋葱序、审批挂起与超时隔离测试全绿。

---

## Phase 6: User Story 4 - 停滞检测引导与流式断连应用层重试 (Priority: P2)

**Goal**: 实现双模式停滞检测（`ProgressTools` 注入 + 无配置时重复 `(tool_name, canonical_args)` 退化检测）与按需开启的应用层流中途断连重试（`GenerateRetries`）。

**Independent Test**: `go test -race -v -run 'TestRunStall|TestRunGenerateRetry' ./internal/platform/reactloop/...` 全绿。

### Tests for User Story 4 (TDD RED) ⚠️

- [x] T014 [US4] 编写停滞检测与流重试单元测试（配置 `ProgressTools` 连续 `StallWindow` 轮未调进展工具注入瞬态 Nudge 并重置计数、调进展工具计数归零；未配置 `ProgressTools` 时连续相同工具与等价不同键序 JSON 参数触发停滞、不同参数不误报；停滞 Nudge 不污染持久 `seq`；`GenerateRetries > 1` 流中途断连自动重试成功、耗尽返回错误、退避期 `ctx` 取消立即停止、`hookErr` 绝不重试、`GenerateRetries <= 1` 保持不重试）in `internal/platform/reactloop/loop_test.go`

### Implementation for User Story 4 (TDD GREEN)

- [x] T015 [US4] 扩展 `reactloop.Config` 增加 `GenerateRetries`、`StallWindow`、`StallNudgeText`、`ProgressTools`（约束引用 `data-model.md` `Config.GenerateRetries`、`Config.StallWindow`、`Config.StallNudgeText`、`Config.ProgressTools`），实现双模式停滞追踪（含规范化 JSON 参数签名）、瞬态停滞 Nudge 注入与 `runRoundWithRetry` 有界指数退避重试 in `internal/platform/reactloop/loop.go`

**Checkpoint**: 停滞双模式与流重试测试全绿。

---

## Phase 7: User Story 5 & Polish（零回归验收、覆盖率与依赖门禁）

**Purpose**: 验证既有 `chat` / `workflow` 零代码改动全绿、全仓门禁、覆盖率 ≥80%、依赖方向与反污染 grep 核查。

- [x] T016 [US5] 运行目标包覆盖率与竞态门禁：`go test -race -count=1 -cover ./internal/platform/reactloop/... ./internal/platform/tool/...`（确认两包覆盖率均 ≥80%，必要时补充边界单测）
- [x] T017 [US5] 运行既有消费方回归门禁：`go test -race -count=1 ./internal/chat/... ./internal/workflow/...`（确认零代码改动全绿）
- [x] T018 运行全仓构建/静态检查/全量竞态测试与反污染 grep 核查（`go build ./... && go vet ./... && go test ./... -race -count=1`、无生产 `eino` 泄漏、无业务域依赖、无本地磁盘写）并对照 `quickstart.md` 与 spec §6 验收门汇总验收报告

---

## Dependencies & Execution Order

### Phase Dependencies

- **Phase 1 (Setup)**: 已完成
- **Phase 2 (Foundational - `tool/hook.go`)**: 独立，无前置阻塞；完成后解锁 Phase 5 (US2)
- **Phase 3 (US3 - Compaction + PinnedMessages)**: 独立于 Phase 2，可与 Phase 2 并行；先落地 `compaction.go` + `progressive_compactor.go`，再接线 `loop.go`
- **Phase 4 (US1 - 并发工具执行 + ToolTimeout)**: 在 `loop.go` 上推进（紧接 T009，避免同文件冲突）
- **Phase 5 (US2 - ToolHooks + ApprovalSignal)**: 依赖 Phase 2 (`tool/hook.go`) 与 Phase 4 (`loop.go` 工具调度结构)
- **Phase 6 (US4 - StallNudge + GenerateRetries)**: 依赖 Phase 3~5 (`loop.go`)
- **Phase 7 (US5 & Polish)**: 依赖 Phase 2~6 全部完成

### Parallel Opportunities

- `T002`/`T003`（`internal/platform/tool/hook*.go`）可与 `T004`/`T005`/`T006`/`T007`（`internal/platform/reactloop/{compaction,progressive_compactor}*.go`）完全并行（不同包、不同文件）。
- `loop.go` 上的增量能力（T009 → T011 → T013 → T015）按 TDD 串行推进，每步写完测试转绿即过 `go test -race` 门禁。

## Implementation Strategy

- **MVP 增量**：完成 Phase 2 + Phase 3 + Phase 4 + Phase 5（全部 P1 Story）即交付完整的并发、压缩、锚点免疫与安全护栏 Hook 底座。
- **完整交付**：随后补齐 Phase 6（P2：停滞检测双模式与流重试）与 Phase 7（零回归 + 全仓门禁 + 验收报告）。
