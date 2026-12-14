# Data Model: `platform/tool` 与 `platform/reactloop` 内存实体

**Feature**: `021-reactloop-harness-upgrade` | **Date**: 2026-12-14  
**Storage**: 纯内存平台契约类型（零数据库表、零 SQL 迁移）。

---

## 1. `internal/platform/tool/hook.go`

### Entity: `HookAction`
- 类型：`type HookAction string`
- 枚举常量（冻结自 spec §3.1）：
  - `HookAllow HookAction = "allow"` — 放行工具执行
  - `HookAsk   HookAction = "ask"` — 触发审批挂起
  - `HookDeny  HookAction = "deny"` — 拒绝执行，作为 `IsError` 观察回喂 LLM

### Entity: `HookDecision`
| Field | Type | Constraint / Semantics |
|---|---|---|
| `HookDecision.Action` | `HookAction` | 决策动作：`HookAllow` / `HookAsk` / `HookDeny`（空串按 `HookAllow` 兼容处理） |
| `HookDecision.Reason` | `string` | 拒绝或需审批原因；`HookDeny` 时拼装为 `"BLOCKED: " + Reason` |
| `HookDecision.RiskLevel` | `string` | 风险级别标识（如 `L0_READ_ONLY` / `L1_LOW_WRITE` / `L2_HIGH_CHANGE`） |
| `HookDecision.RuleID` | `uint64` | 命中的护栏规则 ID（0 表示默认/内置策略） |

### Interface: `ToolHook`
- `BeforeExecute(ctx context.Context, call ToolCall, args map[string]any) (context.Context, HookDecision, error)`
- `AfterExecute(ctx context.Context, call ToolCall, args map[string]any, res ToolResult) ToolResult`

---

## 2. `internal/platform/reactloop/loop.go`

### Entity: `Config`（增量扩展，全部新增字段零值兼容）
| Field | Type | Constraint / Semantics |
|---|---|---|
| `Config.MaxRounds` | `int` | 既有；`<=0` 取 `DefaultMaxRounds`（8） |
| `Config.Stream` | `bool` | 既有；`true` 走 `Stream`，`false` 走 `Generate` |
| `Config.MaxConcurrentTools` | `int` | 新增；`<=1` 串行；`>1` 信号量有界并发，结果严格按原序写回 |
| `Config.ToolTimeout` | `time.Duration` | 新增；`>0` 为每次工具调用派生独立超时 ctx；`<=0` 继承父 ctx；不包住 `BeforeExecute` |
| `Config.GenerateRetries` | `int` | 新增；`<=1` 不重试；`>1` 开启流中途断连/瞬时调用失败应用层退避重试 |
| `Config.StallWindow` | `int` | 新增；`<=0` 关闭停滞检测；`>0` 连续 N 轮无进展/重复调用触发停滞 Nudge |
| `Config.StallNudgeText` | `string` | 新增；停滞提示词（空时回退 `DefaultStallNudgeText`） |
| `Config.ProgressTools` | `[]string` | 新增；进展工具名集合；空时退化为连续 N 轮相同 `(tool_name, canonical_args)` 判停滞 |
| `Config.Compactor` | `Compactor` | 新增；非 nil 时每轮发往 LLM 前执行上下文裁剪 |
| `Config.ToolHooks` | `[]tool.ToolHook` | 新增；按声明序串行执行 `BeforeExecute`，逆序执行 `AfterExecute` |
| `Config.PinnedMessages` | `func() []llm.Message` | 补充（对齐 spec §4.4 与 §1，待 Step 5 确认）；非 nil 时每轮将返回消息原样追加至临时发送视图末尾，免疫压缩且不入持久 `seq` |

### Entity: `ApprovalSignal`
| Field | Type | Constraint / Semantics |
|---|---|---|
| `ApprovalSignal.Call` | `tool.ToolCall` | 触发 `HookAsk` 的原始工具调用 |
| `ApprovalSignal.Args` | `map[string]any` | 已解析的参数映射（非 nil） |
| `ApprovalSignal.Decision` | `tool.HookDecision` | 触发挂起的前置拦截决策 |

### Entity: `Result`（增量扩展）
- 保留既有全部 7 个字段（`Content`、`Usage`、`HitLimit`、`Cancelled`、`Aborted`、`Rounds`、`FinishReason`）。
- 新增字段：
  - `Result.WaitingApproval *ApprovalSignal`：非 nil 表示命中 `HookAsk` 挂起退出，此时 `Run` 返回 `err == nil`。

---

## 3. `internal/platform/reactloop/compaction.go` & `progressive_compactor.go`

### Interface: `Compactor` / `ForceCompactor` / `RecordedCompactor`
- `Compactor`: `Compact(msgs []llm.Message) []llm.Message`
- `ForceCompactor`: 嵌入 `Compactor` + `CompactForce(msgs []llm.Message) []llm.Message`
- `RecordedCompactor`: 嵌入 `Compactor` + `CompactWithRecord(msgs []llm.Message) ([]llm.Message, CompactionRecord)`

### Interface: `Summarizer`
- `Generate(ctx context.Context, msgs []llm.Message, opts *llm.CallOptions) (*llm.Final, error)`（`*llm.Client` 原生实现）

### Type: `OffloadFunc`
- `func(ctx context.Context, msg llm.Message) (OffloadEntry, string, error)`
- 约束：严禁写本地磁盘；返回替换后的上下文占位符文本（如 `[evidence_id: ev_xxx | summary: ...]`）与 `OffloadEntry` 元数据。

### Entity: `CompactionTier`
- `type CompactionTier int`
- 枚举：`TierNone`（<60%） / `TierWarn`（60%–70%） / `TierSoft`（70%–80%） / `TierFull`（80%–95%） / `TierEmergency`（≥95%）

### Entity: `AnchorType` & `Anchor`
- 固定五类：`AnchorUserIntent`（`"user_intent"`）、`AnchorExecutionProgress`（`"execution_progress"`）、`AnchorKeyDecision`（`"key_decision"`）、`AnchorTriedSolution`（`"tried_solution"`）、`AnchorNextStep`（`"next_step"`）。
- `Anchor{Type AnchorType, Content string}`：解析缺失填 `"N/A"`；合并时非 `"N/A"` 新值覆盖旧值，始终输出固定 5 项有序切片。

### Entity: `OffloadEntry`
| Field | Type | Constraint / Semantics |
|---|---|---|
| `OffloadEntry.ToolCallID` | `string` | 被外存的工具调用 ID |
| `OffloadEntry.ToolName` | `string` | 被外存的工具名 |
| `OffloadEntry.Ref` | `string` | 外存引用标识（如 `evidence_id` 或内存截断标识，非本地文件路径） |
| `OffloadEntry.Bytes` | `int` | 原始内容字节数 |
| `OffloadEntry.Lines` | `int` | 原始内容行数 |

### Entity: `CompactionRecord`
| Field | Type | Constraint / Semantics |
|---|---|---|
| `CompactionRecord.Timestamp` | `time.Time` | 压缩完成 UTC 时间 |
| `CompactionRecord.Tier` | `CompactionTier` | 实际触发的压缩档位 |
| `CompactionRecord.TokensBefore` | `int` | 压缩前估算 Token 数 |
| `CompactionRecord.TokensAfter` | `int` | 压缩后估算 Token 数 |
| `CompactionRecord.MsgsBefore` | `int` | 压缩前消息条数 |
| `CompactionRecord.MsgsAfter` | `int` | 压缩后消息条数 |
| `CompactionRecord.Anchors` | `[]Anchor` | 提取并合并后的 5 项结构化锚点 |
| `CompactionRecord.Offloaded` | `[]OffloadEntry` | 本次外存/截断的工具结果条目列表 |
| `CompactionRecord.Summarized` | `int` | 被摘要替代的头部消息条数 |
| `CompactionRecord.PreservedTail` | `int` | 原样保留的尾部非 system 消息条数 |
| `CompactionRecord.SummaryText` | `string` | 摘要正文 |
| `CompactionRecord.CompressionRatio` | `float64` | `TokensAfter / TokensBefore`（`TokensBefore > 0` 时） |
| `CompactionRecord.Duration` | `time.Duration` | 压缩耗时 |
| `CompactionRecord.Error` | `string` | 降级原因（摘要失败或 Emergency 兜底时非空） |

### Entity: `SlidingWindowCompactor` & `TokenBudgetCompactor` & `ProgressiveCompactor`
- `SlidingWindowCompactor{MaxMessages int}`：`MaxMessages <= 0` 默认 100，最小 2；保留 `msgs[0]`（若为 `RoleSystem`）+ 尾部窗口，回溯孤立 `RoleTool` 并执行 `repairOrphanedToolPairs`。
- `TokenBudgetCompactor{MaxTokens int, MinTailMessages int}`：`MaxTokens <= 0` 默认 `160_000`，`MinTailMessages <= 0` 默认 6；`NewTokenBudgetCompactor(contextWindow)` 设 `MaxTokens = contextWindow * 80 / 100`；实现 `Compactor` + `ForceCompactor`（`CompactForce` 无条件保留 `msgs[0]` 与首条任务消息 `rest[0]`，从最新向前贪心纳入后执行 `repairOrphanedToolPairs`）。
- `ProgressiveCompactor`：默认阈值 `0.60 / 0.70 / 0.80 / 0.95`，`MinTailMessages = 6`，`OffloadThreshold = 4000`，`Fallback = NewTokenBudgetCompactor(contextWindow)`；实现 `Compactor` + `ForceCompactor` + `RecordedCompactor`。
