# Research & 3-Way Diff Decisions: `platform/reactloop` 升级

**Feature**: `021-reactloop-harness-upgrade` | **Date**: 2026-12-14  
**Reference Sources**:
- 上位定稿 spec：`docs/changelog/swarm-phase1/impl_spec_01_reactloop_harness_upgrade.md`
- 架构总纲：`docs/design/swarm-architecture-adr.md`（ADR-02）
- 参考源码：`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/{engine,memory,hooks,planning,tools}`（全部 17 个参考文件已实读核验）
- 现有基线：`internal/platform/reactloop/loop.go`、`internal/platform/tool/{tool,registry}.go`、`internal/platform/llm/{types,client}.go`

---

## Decision 1: 工具结果消息角色适配（`harness9` vs `murmur`）

- **Decision**: 压缩器族（`SlidingWindowCompactor`、`TokenBudgetCompactor`、`ProgressiveCompactor`、`repairOrphanedToolPairs`、`EstimateTokens`）全部基于本仓 `llm.Message` 实现；工具结果判定以 `m.Role == llm.RoleTool || m.ToolCallID != ""` 为准，双向修复补齐的占位消息使用 `llm.Message{Role: llm.RoleTool, Content: "[工具结果不可用：上下文已被压缩]", ToolCallID: tc.ID, ToolName: tc.Name}`。
- **Rationale**: `harness9` 沿用 Anthropic 风格将工具结果存为 `RoleUser + ToolCallID`，而 `murmur` 统一模型 `llm.Message`（见 `internal/platform/llm/types.go` 与 `loop.go:173`）使用 `RoleTool + ToolCallID + ToolName`。若直接照搬 `RoleUser` 会导致 `platform/llm/convert.go` 转换异常或上游 OpenAI/Gemini API 返回 400。
- **Alternatives considered**: 无；必须严格匹配本仓 `llm.Message` 契约。

## Decision 2: 并发工具调度 + `ToolHooks` 洋葱链 + `HookAsk` 非阻塞挂起编排

- **Decision**: 在单轮工具阶段采用两段式确定性编排：
  1. **前置预检段（主 goroutine、父会话 `ctx`、按原始调用序 `0..N-1`）**：
     - 对每条有效参数的调用，按 `ToolHooks` 声明顺序串行执行 `BeforeExecute(hookCtx, v.Call, v.Args)`：
       - 若返回非 `nil` error：Fail-Closed，立即短路为 `ToolResult{CallID, Name, IsError: true, Content: err.Error()}`，跳过后续 hook、目标工具与 `AfterExecute`。
       - 若 `dec.Action == tool.HookDeny`：立即短路为 `ToolResult{CallID, Name, IsError: true, Content: "BLOCKED: " + dec.Reason}`（对齐 spec §4.2），跳过后续 hook、目标工具与 `AfterExecute`。
       - 若 `dec.Action == tool.HookAsk`：立即终止整个工具批次（尚未触发任何并发工具执行，零半执行副作用），返回 `Result{Usage: usage, Rounds: round + 1, WaitingApproval: &ApprovalSignal{Call: v.Call, Args: v.Args, Decision: dec}}, nil`（对齐 spec §3.2 与 §4.2）。
       - 若 `dec.Action == tool.HookAllow`（或零值默认放行）：传递更新后的 `hookCtx` 给下一个 hook。
     - 对 `ArgsValid == false` 的调用跳过 `ToolHooks`，标记为直接返回 `InvalidArgsText` 错误结果（兼容现有 `TestRunInvalidArgsNoInvoke`）。
  2. **执行与回调段**：
     - **串行模式（`MaxConcurrentTools <= 1`）**：若无 `ToolHooks` 或全部通过预检后，逐调用保持 `OnToolCall → Invoke(+ToolTimeout) → AfterExecute(逆序) → truncateRunes → OnToolResult → seq 追加`（若某调用已在预检段被 Deny/错误短路，则 `OnToolCall → OnToolResult(短路结果) → seq 追加`，不调用 `Invoke`/`AfterExecute`）。完全保留既有 `TestRunHookAbort` 等所有串行中止语义。
     - **并发模式（`MaxConcurrentTools > 1`）**：先在主 goroutine 按原序触发全部 `OnToolCall(v)`（任一返回 error 立即 abort 且不启动任何工具）；再以容量为 `MaxConcurrentTools` 的 buffered channel 信号量并发执行所有待调用项，每个 goroutine 独立派生 `toolCtx`（`ToolTimeout > 0` 时基于该调用的 `hookCtx` 派生 `context.WithTimeout`，确保 `BeforeExecute` 判定时间绝不计入 `ToolTimeout`），执行 `reg.Invoke(toolCtx, v.Call)` 后按逆序对已执行的前置 hook 调用 `AfterExecute`（让后置护栏看到完整原始输出以便计算 `raw_sha256` 与落 `Evidence`），最后 `truncateRunes` 写入 `results[i]`；`wg.Wait()` 全部完成后，在主 goroutine 严格按 `0..N-1` 原序触发 `OnToolResult` 并追加至 `seq`。
- **Rationale**:
  - 彻底满足 spec §4.1（有界并发、按原序回写、单工具独立超时、审批与工具超时隔离）与 §4.2（`HookDeny` 返回 `"BLOCKED: " + reason`、`HookAsk` 不执行工具也不伪造错误立即返回 `WaitingApproval`）。
  - 所有 `Hooks` 回调（`OnToolCall`/`OnToolResult`）均只在主 goroutine 执行，天然避免调用方闭包（如 `chat` 的 `midPersisted` 或单测 `recorder`）出现并发数据竞争。
- **Alternatives considered**:
  - 在每个并发 goroutine 内执行 `BeforeExecute`：若 `c1` 放行开始写变更而 `c2` 返回 `HookAsk`，会造成部分副作用已发生且多个 `HookAsk` 竞态，因此否决。

## Decision 3: `Config.PinnedMessages` 压缩免疫注入形态（需 Step 5 确认）

- **Decision**: 在 `reactloop.Config` 增加字段 `PinnedMessages func() []llm.Message`（零值 `nil` 表示无固定锚点消息）。每轮在 `Compactor.Compact` 执行之后、发往 LLM 之前，若 `cfg.PinnedMessages != nil`，调用该函数获取当前活跃锚点（如 `PlanStore.FormatPlan()` 包装的 `llm.Message`）并原样追加到临时发送视图 `roundMsgs` 末尾，绝不写入 `seq`。
- **Rationale**:
  - Spec §4.4 明确要求 "`PinnedMessages`（含活跃执行 Plan）每轮原样注入发往 LLM 的临时发送视图末尾，永不被压缩摘要抹除"，Spec §1 明确要求 "`PlanStore.FormatPlan()` 权威计划段每轮原样注入发送视图末尾"。
  - Spec §3.2 结构体代码片段中遗漏了该字段声明（仅在 `Compactor` 注释中提及 `保留 system 与 pinned 锚点`）。
  - 使用函数类型 `func() []llm.Message` 既支持动态计划（轮内工具更新 `PlanStore` 后下一轮自动读到最新 Plan，对齐 `harness9/internal/engine/loop_phases.go:212`），也一行兼容静态消息（`func() []llm.Message { return pinned }`）。
- **Alternatives considered**:
  - `PinnedMessages []llm.Message`（静态切片）：无法感知轮内 `plan_write` 工具对活跃计划的更新，不满足 §1 的动态计划注入需求。本点在 Step 5 软停点向用户显式确认。

## Decision 4: `ProgressiveCompactor` 摘要器与无磁盘 Offload 回调设计

- **Decision**:
  - `Summarizer` 接口定义为 `Generate(ctx context.Context, msgs []llm.Message, opts *llm.CallOptions) (*llm.Final, error)` —— 本仓 `*llm.Client` 直接原生满足，零适配层。
  - `OffloadFunc` 定义为 `func(ctx context.Context, msg llm.Message) (OffloadEntry, string, error)`，通过 `WithProgressiveOffloader(fn OffloadFunc)` 注入 `ProgressiveCompactor`。当未注入 `OffloadFunc` 时，在 `TierWarn`/`TierSoft`/`TierFull` 遇到超过 `OffloadThreshold` 的 `tool_result` 消息时，默认提供**纯内存安全预览截断占位符**（不写本地磁盘，零 `os`/`filepath` 依赖），并记录 `OffloadEntry`；当后续 spec 04 接入 PG `tool_evidences` 时，只需注入写库并返回 `[evidence_id: ev_xxx | summary: ...]` 的 `OffloadFunc` 即可。
  - `ProgressiveCompactor.Compact(msgs)` 与 `CompactWithRecord(msgs)` 保持对 `Compactor` 接口的零侵入实现，同时提供 `CompactWithContext(ctx, msgs)` / `CompactWithRecordContext(ctx, msgs)` 以便 `reactloop.Run` 透传会话 `ctx`（取消会话时立即取消摘要 LLM 调用，不再死等 60s `context.Background()`）。
- **Rationale**: 既 100% 遵守 spec §1 避坑红线 #3（严禁写本地磁盘）与宪法原则 II（`platform` 不依赖 `guardrail`），又修复了 `harness9` 中摘要调用硬编码 `context.Background()` 无法感知会话取消的缺陷。
- **Alternatives considered**: 仅在无 offloader 时跳过 `TierWarn` offload（会导致 `TierWarn` 成为空操作）。采用默认内存截断占位符可使 `TierWarn` 在零外部依赖单测与未接 PG 场景下依然有效缩减上下文。

## Decision 5: 停滞检测（`StallWindow`）双模式与参数规范化

- **Decision**:
  - 当 `cfg.StallWindow > 0`：
    - 提示词：使用 `cfg.StallNudgeText`；若为空字符串，使用内置常量 `DefaultStallNudgeText`（避免调用方只设 `StallWindow` 忘了填文案导致静默失效，同时允许调用方完全自定义）。
    - **模式 A（`len(cfg.ProgressTools) > 0`）**：本轮工具调用中若任意 `call.Name` 命中 `ProgressTools` 集合，重置 `stallCounter = 0`；否则 `stallCounter++`。当 `stallCounter >= cfg.StallWindow`，在下一轮发往 LLM 的临时视图末尾追加瞬态 user 消息并重置 `stallCounter = 0`。
    - **模式 B（`len(cfg.ProgressTools) == 0`，退化模式，spec §1 避坑红线 #2）**：将本轮所有工具调用归一化为确定性签名（按原序或每项 `name + "=" + canonicalJSON(args)` 拼接，其中 `json.Marshal` 对 `map[string]any` 按键字典序输出，天然消除 JSON 键序与空白差异）。若本轮签名与上一轮签名完全相同，则 `repeatStreak++`；否则更新 `lastSig` 并设 `repeatStreak = 1`。当 `repeatStreak >= cfg.StallWindow`（且 `StallWindow >= 1`；若 `StallWindow == 1` 则连续 1 轮即视为已命中？按“连续 N 轮调用完全相同”的语义：第 1 轮首次出现为 streak=1，第 2 轮重复为 streak=2；当 `StallWindow == 1` 时 streak=1 会在下一轮触发；正常配置 `StallWindow >= 2` 时第 1 轮 streak=1 不触发、第 2 轮重复 streak=2 在第 3 轮触发），在下一轮临时发送视图末尾注入停滞 Nudge 并重置 `repeatStreak = 0`、`lastSig = ""`。
- **Rationale**: 严格落地 spec §1 避坑红线 #2，彻底杜绝纯只读运维专家每轮被误判停滞，同时能精准抓出重复调用同一排查命令的死循环。

## Decision 6: `GenerateRetries` 流中途断连应用层重试

- **Decision**:
  - 当 `cfg.GenerateRetries <= 1`：完全不重试（与现有行为 100% 一致，`chat` 零影响）。
  - 当 `cfg.GenerateRetries > 1`：在 `runRound` 外层包装有界指数退避重试（最多尝试 `cfg.GenerateRetries` 次；基准退避默认 200ms 或可配内部测试加速，上限 30s；与 `harness9/internal/engine/retry.go` 的 `backoffDelay` 移位封顶一致）：
    - 仅当 `callErr != nil && hookErr == nil && ctx.Err() == nil` 且 `attempt < cfg.GenerateRetries` 时重试；
    - 钩子中止错误（`hookErr != nil`，如前端断连）与 `ctx.Err() != nil` 绝不重试，立即返回；
    - 退避期间用 `select { case <-ctx.Done(): ... case <-timer.C: ... }` 实时响应取消；
    - 仅在最终尝试结束（成功或耗尽重试）后才计入本轮 `OnRound` 与 `usage` 累加（避免失败重试污染正常轮次统计，或保持每次 `runRound` 内部干净释放 `stream.Close()`）。
- **Rationale**: 对齐 spec §3.2、§6 与 `harness9/internal/engine/retry.go`，同时在单测中可通过包内 `retryBaseDelay` 变量或短退避让重试单测毫秒级跑完（零慢测试）。

## Decision 7: 压缩写回策略与 `seq` 一致性

- **Decision**: 每轮进入 LLM 调用前，若 `cfg.Compactor != nil`：
  - 若实现 `RecordedCompactor` 且返回 `record.Tier != TierNone`，或普通 `Compactor` 返回了新的消息切片，将压缩结果写回 `seq`（对齐 `harness9/internal/engine/loop_phases.go:160` 写回式压缩，避免每轮重复摘要烧 token），同时不修改调用方原始入参 `msgs`（入口已拷贝 `seq`）。
  - 随后在 `seq` 之上构建本轮临时发送视图 `roundMsgs`：按序按需追加瞬态消息——停滞 Nudge（若有）→ 轮上限收尾 `NudgeText`（若 `atLimit`）→ `PinnedMessages`（若有，始终位于视图最末尾，确保免疫压缩且紧贴模型注意力尾端）。所有瞬态消息绝不写入 `seq`。
- **Rationale**: 兼顾写回压缩的成本效益（一次压缩多轮受益）与瞬态 Nudge / 动态 Plan 的无污染语义。
