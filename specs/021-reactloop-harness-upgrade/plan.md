# Implementation Plan: 平台 ReAct 循环内核升级（吸收 harness9 核心能力）

**Branch**: `021-reactloop-harness-upgrade` | **Date**: 2026-12-14 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/021-reactloop-harness-upgrade/spec.md` 与上位定稿文档 [docs/changelog/swarm-phase1/impl_spec_01_reactloop_harness_upgrade.md](../../docs/changelog/swarm-phase1/impl_spec_01_reactloop_harness_upgrade.md)（ADR-02）。

## Summary

以零迁移、零破坏向后兼容的方式升级 `internal/platform/reactloop` 并扩展 `internal/platform/tool`，定向搬迁 `harness9`（`v2.0.0`）经过验证的核心 Loop 能力：有界信号量并发工具调度（按原序写回 + 单工具独立超时且审批 ctx 隔离）、`ToolHook` 三态前置/后置拦截链（`Allow` / `Ask` 非阻塞挂起返回 `Result.WaitingApproval` / `Deny` 构造 `BLOCKED:` 错误回喂）、五档分级渐进式上下文压缩（`ProgressiveCompactor` + 5 项固定 `Anchor` + `TokenBudgetCompactor` / `SlidingWindowCompactor` + `repairOrphanedToolPairs` + `EstimateTokens` + 回调式无磁盘 Offload）、`PinnedMessages` 压缩免疫注入、可配置进展工具集与重复调用降级停滞检测（`StallNudge`）、以及按需开启的流式断连应用层重试（`GenerateRetries`）。现有 `chat`（流式）与 `workflow` `react` 节点（非流式）零代码改动保持全部回归全绿。

## Technical Context

**Language/Version**: Go 1.26（零新增第三方依赖；`platform/tool` 维持纯标准库叶子包，`platform/reactloop` 仅依赖标准库 + `platform/llm` + `platform/tool`，生产代码零 `cloudwego/eino` 与 `go-sdk` import）

**Primary Dependencies**: Go 标准库（`context`、`encoding/json`、`fmt`、`io`、`strings`、`sync`、`time`、`sort`）、`internal/platform/llm`、`internal/platform/tool`；测试复用现有 `github.com/stretchr/testify` 与 `github.com/cloudwego/eino/schema`（test 豁免面，沿用 `loop_test.go` 现有 stub 模式）

**Storage**: N/A（零数据库迁移；当前最新迁移 `00022_workflow_react_node.sql` 保持不变；压缩期大结果外存通过回调接口注入，不写本地磁盘，后续 spec 04 接入 PG `tool_evidences`）

**Testing**: 同包 `*_test.go`（`internal/platform/reactloop/{loop,compaction}_test.go`、`internal/platform/tool/hook_test.go`），纯内存 stub 隔离，零真实 PG / Redis / 网络 / LLM；硬门禁：`go build ./... && go vet ./... && go test ./... -race -count=1` + 目标包覆盖率 ≥80%

**Target Platform**: Linux / macOS 服务端（Docker Compose 单机 2C4G）

**Project Type**: 模块化单体平台共享内核（`internal/platform/reactloop` + `internal/platform/tool`）

**Performance Goals**: 单轮多工具并行受 `MaxConcurrentTools` 信号量有界控制，避免 goroutine 爆发；`EstimateTokens` 与 `repairOrphanedToolPairs` 均为 $O(N)$ 线性内存操作；压缩期零本地磁盘 I/O

**Constraints**: 现有 `reactloop.Run(...)` 签名零破坏；所有新增 `Config` / `Result` 字段零值向后兼容；`BeforeExecute` 审批绝不阻塞等待人类按键（立即返回 `WaitingApproval`）；`chat` 默认 `GenerateRetries=0` 严格遵守 SSE 首 token 后不重试纪律

**Scale/Scope**: 4 个交付物组（`internal/platform/tool/hook.go`、`internal/platform/reactloop/compaction.go`、`internal/platform/reactloop/progressive_compactor.go`、`internal/platform/reactloop/loop.go` 及配套单测）

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| 宪法条款 | 判定 | 依据与说明 |
|---|---|---|
| **I. Simplicity First** | PASS | 复用 `harness9` 已验证的成熟内核算法，不引入新服务/新依赖/重型框架；新增字段全部可选、零值关闭 |
| **II. 模块化单体与单向依赖** | PASS | 所有改动均位于 `internal/platform/{reactloop,tool}`；`platform/tool` 仍为纯标准库叶子包；`platform/reactloop` 仅依赖 `platform/llm` 与 `platform/tool`，对任何业务域零依赖，绝不 import `chat`/`workflow`/`guardrail`/`swarm` |
| **III. 统一 LLM 接入层（`platform/llm` 单点）** | PASS（带说明，见 Complexity Tracking） | 所有 LLM 调用仍经 `*llm.Client`（含摘要器 `Summarizer` 接口直接兼容 `*llm.Client.Generate`）；`Config.GenerateRetries` 默认 ≤1 不重试，现有 `chat` SSE 链路严格遵守「首 token 后不重试」，仅在调用方（如后台 `swarm` 专家）显式配置 `>1` 时启用 `platform/reactloop` 内部应用层流中途断连重试（见 ADR-02 与 Complexity Tracking） |
| **IV. SSE 流式链路完整性** | PASS | `chat` 流式调用零改动，断连仍立即通过 `ctx` 取消上游并由 `OnDelta` error 中止循环；重试退避严格响应 `ctx.Done()` |
| **V. 数据库纪律（PG17 + pgvector）** | PASS | 本篇零迁移，不修改任何既有迁移文件，不引入 GORM AutoMigrate，不引入 SQLite 或本地文件持久化 |
| **VI. 可观测与成本护栏** | PASS | 保留 `OnRound` / `OnToolRoundStart` / `OnToolCall` / `OnToolResult` 全部既有回调缝；`CompactionRecord` 提供完整压缩前后 Token/消息/锚点/外存审计字段 |
| **VII. 统一契约与安全基线** | PASS | 无 HTTP 路由与密钥处理；`ToolHook` 前置拦截返回错误时 Fail-Closed（绝不放行未检工具）；`HookAsk` 不阻塞 goroutine 且不伪造执行错误 |

## 模块落位与参考代码吸收/剥离映射

### 模块落位（对照 spec §2 交付物表）

| # | 交付物 | 目标路径 | 依赖红线 |
|---|---|---|---|
| 1 | 工具前置/后置拦截协议（`HookAction` / `HookDecision` / `ToolHook`） | `internal/platform/tool/hook.go`<br>`internal/platform/tool/hook_test.go` | 纯标准库（仅 `context`），零业务域与三方依赖 |
| 2 | 基础上下文压缩器族（`Compactor` / `ForceCompactor` / `RecordedCompactor` / `TokenBudgetCompactor` / `SlidingWindowCompactor` / `EstimateTokens` / `EstimateToolTokens` / `FormatTokenCount` / `repairOrphanedToolPairs`） | `internal/platform/reactloop/compaction.go`<br>`internal/platform/reactloop/compaction_test.go` | 仅标准库 + `platform/llm` + `platform/tool` |
| 3 | 五档分级渐进压缩器与结构化锚点（`ProgressiveCompactor` / `CompactionTier` / `CompactionRecord` / `AnchorType` / `Anchor` / `ParseAnchorsAndSummary` / `MergeAnchors` / `OffloadEntry` / `OffloadFunc` / `Summarizer`） | `internal/platform/reactloop/progressive_compactor.go`<br>`internal/platform/reactloop/compaction_test.go` | 仅标准库 + `platform/llm`；零本地磁盘 I/O（不 import `os`/`filepath`） |
| 4 | `reactloop` 升级（`Config` 增量字段、`ApprovalSignal`、`Result.WaitingApproval`、有界并发工具调度 + 独立 `ToolTimeout` + 审批 ctx 隔离、`ToolHooks` 洋葱链、`Compactor` + `PinnedMessages` 免疫、`StallNudge` 双模式、`GenerateRetries` 有界退避重试） | `internal/platform/reactloop/loop.go`<br>`internal/platform/reactloop/loop_test.go` | 仅标准库 + `platform/llm` + `platform/tool`；生产代码零 `eino` import；不改动 `internal/chat` / `internal/workflow` |

### 参考代码吸收与剥离映射（三方核对结论）

1. **近乎原样移植算法（适配 `schema.Message` → `llm.Message`）**：
   - `harness9/internal/memory/token.go` → `compaction.go`：`EstimateTokens`、`EstimateToolTokens`、`FormatTokenCount`（按字节数÷4 保守估算；适配 `llm.Message` 的 `ToolName` 与 `tool.ToolDef.InputSchema` 为 `json.RawMessage`）。
   - `harness9/internal/memory/compaction.go` → `compaction.go`：`Compactor`、`ForceCompactor`、`RecordedCompactor`、`SlidingWindowCompactor`、`TokenBudgetCompactor`（含 `CompactForce` 保留首条任务锚点 + 从尾向前贪心纳入）、`repairOrphanedToolPairs`（**关键适配**：`murmur` 工具结果角色为 `llm.RoleTool` 并携带 `ToolCallID` + `ToolName`，占位消息必须使用 `llm.RoleTool` 且填充 `ToolName: tc.Name`）。
   - `harness9/internal/memory/anchor.go` + `record_store.go`（仅枚举与 `CompactionRecord`） + `progressive_compactor.go` → `progressive_compactor.go`：`ProgressiveCompactor`（60%/70%/80%/95% 五档 `TierNone`/`TierWarn`/`TierSoft`/`TierFull`/`TierEmergency`）、5 项固定 `Anchor` 解析与 `MergeAnchors`、防切片别名污染的 `offloadHead` 防御拷贝、`Summarizer` 失败自动回退 `Fallback`；`Summarizer` 接口直接对齐 `*llm.Client.Generate(ctx, msgs, opts)`；`Offload` 改为可注入回调 `OffloadFunc` + 无外存器时默认纯内存安全截断占位（零磁盘写）。
   - `harness9/internal/engine/tools_exec.go` + `retry.go` + `nudge.go` → `loop.go`：有界信号量并发执行 + 按索引 `results[i]` 收集后严格按原序回调与写回；`backoffDelay`（含防移位溢出封顶）与 `ctx.Done()` 感知退避重试；瞬态 `appendUserNudge`（只进本轮发送视图副本，不污染 `seq`）。
2. **仅借鉴思想、按服务端模型重写的机制**：
   - `harness9/internal/hooks/{hook,decision}.go` → `internal/platform/tool/hook.go` + `loop.go`：采用 spec §3.1 冻结的 `ToolHook`（签名带已解析 `args map[string]any`）与 `HookDecision{Action, Reason, RiskLevel, RuleID}`；**彻底摒弃 `ApprovalFunc` 阻塞等待**，改为前置串行预检命中 `HookAsk` 时立即中止本批次并返回 `Result{WaitingApproval: &ApprovalSignal{...}}, nil`。
   - `harness9/internal/engine/nudge.go` → `loop.go`：移除硬编码 `write_file`/`edit_file`；支持 `Config.ProgressTools` 注入，未配置时退化为连续 `StallWindow` 轮调用完全相同的 `(tool_name, canonical_args)` 签名判停滞。
   - `harness9/internal/planning/plan.go` → `loop.go`：不在本篇搬迁 `PlanStore` 实体（归属 spec 07），而是在 `reactloop.Config` 提供压缩免疫注入点 `PinnedMessages`，每轮压缩后原样追加到临时发送视图末尾（不写入持久 `seq`）。
3. **明确剥离红线（绝不搬迁）**：
   - `harness9` 的 `sqlite_session.go`、`FileRecordStore` / 本地 JSONL、`CompactionOffloader` / `OffloadHook` 本地磁盘写文件、`provider/*.go`、TUI / Wails、`sandbox/`、`ApprovalFunc` 阻塞终端审批、硬编码 `progressToolNames`。

## Project Structure

### Documentation (this feature)

```text
specs/021-reactloop-harness-upgrade/
├── spec.md                     # Feature 规格（WHAT/WHY）
├── checklists/
│   └── requirements.md         # 规格质量自检清单
├── plan.md                     # 本实施计划
├── research.md                 # 三方差异调研与架构决策
├── data-model.md               # 平台内存实体与字段约束
├── contracts/
│   └── reactloop-api.md        # 冻结契约与待确认补充项
├── quickstart.md               # 验证命令与验收场景
└── tasks.md                    # 依赖有序 TDD 任务清单（/speckit-tasks 生成）
```

### Source Code (repository root)

```text
internal/platform/
├── tool/
│   ├── tool.go                 # 现有（不改）
│   ├── registry.go             # 现有（不改）
│   ├── registry_test.go        # 现有（不改）
│   ├── hook.go                 # 新增：HookAction / HookDecision / ToolHook
│   └── hook_test.go            # 新增：Hook 契约与辅助单测
└── reactloop/
    ├── loop.go                 # 升级：Config / ApprovalSignal / Result / 并发 / Hook / 停滞 / 重试 / 压缩 / PinnedMessages
    ├── compaction.go           # 新增：Compactor 接口族、TokenBudgetCompactor、SlidingWindowCompactor、EstimateTokens、repairOrphanedToolPairs
    ├── progressive_compactor.go # 新增：ProgressiveCompactor、Anchor、CompactionTier、CompactionRecord、OffloadFunc
    ├── loop_test.go            # 扩展：保留全部 10 个既有回归用例 + 新增并发保序/超时隔离/Hook三态/停滞双模式/流重试/PinnedMessages 竞态测试
    └── compaction_test.go      # 新增：五档压缩、Anchor 解析合并、Offload 回调与无盘降级、孤立工具对双向修复、Token 估算测试
```

**Structure Decision**: 严格收敛在既有 `internal/platform/tool` 与 `internal/platform/reactloop` 两个平台包内，文件划分 1:1 对齐 spec §2 交付物表，不新增多余子包、不触碰任何业务模块文件。

## Complexity Tracking

> **Constitution Check 差异登记**

| Violation | Why Needed | Simpler Alternative Rejected Because |
|---|---|---|
| Constitution III 规定重试集中在 `platform/llm` 且首 token 后不重试，而本篇在 `platform/reactloop` 新增 `Config.GenerateRetries`（流中途断连应用层重试） | ADR-02 与 `impl_spec_01` §3.2 明确要求为后台长程群智/专家运行吸收 `harness9/internal/engine/retry.go` 的流中途断连容错；`platform/llm` 的 `doStream` 仅覆盖首 chunk 之前，无法恢复流中途 EOF/断连。该能力通过 `GenerateRetries <= 1` 默认关闭，现有 `chat` SSE 保持零重试、100% 遵守 Constitution III。 | 若把整轮流中段重放放进 `platform/llm.Stream`，会直接破坏 `chat` SSE 严禁首 token 后重放 delta 的红线；放在 `reactloop` 作为按需开启选项，可清晰隔离实时 SSE 聊天与后台专家容错。 |
