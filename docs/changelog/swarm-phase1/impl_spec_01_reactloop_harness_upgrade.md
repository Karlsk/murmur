# Swarm Phase 1 实现 spec 01：`platform/reactloop` 升级（搬迁 `harness9` 核心 Loop）

> **状态**：待实施 ｜ **端**：后端 ｜ **预估**：1.5 人天  
> **上位契约**：[swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)（ADR-02）  
> **前置依赖**：现有 `internal/platform/reactloop/loop.go`、`internal/platform/tool`、`internal/platform/llm`  
> **迁移假设**：零迁移（纯平台内核演进，向后兼容现有 `chat` 与 `workflow` `react` 节点调用方）

---

## 1. 参考代码位置（可近乎原样搬迁）

| 能力模块 | 参考代码绝对路径 | 搬迁方式说明 |
|---|---|---|
| 并发工具执行 + 流式重试 + 停滞 Nudge + 阶段拆解 | `/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/engine/agent_loop.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/engine/tools_exec.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/engine/loop_phases.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/engine/nudge.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/engine/retry.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/engine/options.go` | **核心逻辑直接搬迁（v2.0.0 模块化拆分版）**：`executeTools` 信号量并发 + 单工具独立超时（且审批 ctx 与工具超时隔离）、`retry.go` 流中途断流重试、`nudge.go` 停滞检测 |
| 五档渐进式上下文压缩 + 结构化锚点 + 孤立工具对双向修复 | `/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/memory/progressive_compactor.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/memory/anchor.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/memory/compaction_offloader.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/memory/compaction.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/memory/summarization.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/memory/token.go` | **近乎原样搬迁**：`ProgressiveCompactor`（60%/70%/80%/95% 五档压缩：`TierNone/Warn/Soft/Full/Emergency`）、5 项固定结构化 `Anchor`、`TokenBudgetCompactor`、`SlidingWindowCompactor`、`repairOrphanedToolPairs`、`EstimateTokens`；把 `schema.Message` 适配为本仓 `llm.Message` |
| Hook 三态决策链 + 工具结果卸载 | `/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/hooks/hook.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/hooks/decision.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/hooks/offload.go` | **核心搬迁**：`ToolHook`（`BeforeExecute` / `AfterExecute`）、`HookDecision`（`Allow/Ask/Deny`）；`Offload` 改为支持回调写入 `Evidence` 或截断指针，不写本地磁盘 |
| 原生 Plan 状态与压缩免疫注入 | `/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/planning/plan.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/tools/plan_write.go` | **接口搬迁**：`PlanStore.FormatPlan()` 权威计划段每轮原样注入发送视图末尾（免疫上下文压缩，不经摘要器转述） |
| 本仓既有基线 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/platform/reactloop/loop.go` | 保持既有 `Run(...)` 签名零破坏，新增可选字段均零值兼容 |

> **明确剥离**：不搬 `harness9` 的 `sqlite_session.go`、`provider/*.go`、TUI/Wails、`sandbox/`。
>
> **搬迁 `harness9` 三条必守避坑红线（TUI 本地模型 → Web 服务端适配）**：
> 1. **审批不得阻塞 goroutine**：`harness9/internal/engine/tools_exec.go` 通过 `ApprovalFn` 同步阻塞等待终端按键；服务端严禁阻塞等待人类半小时，必须按本篇 §3.2 走 **`HookAsk` 立即退出本轮返回 `Result.WaitingApproval` → 上层落 Checkpoint 挂起 → `POST /approvals/{id}/decide` 恢复**。
> 2. **停滞检测不得硬编码编码工具**：`harness9/internal/engine/nudge.go` 将 `progressToolNames` 写死为 `write_file`/`edit_file`，照搬会导致纯只读运维专家每轮误报停滞；必须由调用方经 `Config.ProgressTools` 注入（若未配置 `ProgressTools`，退化为“连续 N 轮调用完全相同的 `(tool_name, canonical_args)`”判停滞）。
> 3. **Offload 写 PG `tool_evidences` 而非本地磁盘**：`harness9/internal/memory/compaction_offloader.go` 写本地文件；本仓服务端统一外存至 PG `tool_evidences` 表并在上下文留 `[evidence_id: ev_xxx | summary: ...]` 指针，天然防重启丢数据并直通审计抽屉。

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | `reactloop` 升级（并发工具执行 + 流式重试 + 停滞检测 + Hook 接入） | `internal/platform/reactloop/loop.go` |
| 2 | 五档分级渐进压缩器族（`ProgressiveCompactor` + 5 项结构化 `Anchor` + `TokenBudgetCompactor` / `SlidingWindowCompactor` / `repairOrphanedToolPairs` / `EstimateTokens`） | `internal/platform/reactloop/compaction.go`<br>`internal/platform/reactloop/progressive_compactor.go` |
| 3 | 工具前置/后置拦截 Hook 协议（`ToolHook` / `Decision{Allow, Ask, Deny}`） | `internal/platform/tool/hook.go` |
| 4 | 并发安全与竞态单测（含孤立工具对修复、Hook Ask 挂起信号、停滞 Nudge、并发顺序保持） | `internal/platform/reactloop/loop_test.go`<br>`internal/platform/reactloop/compaction_test.go` |

---

## 3. 冻结契约

### 3.1 `tool.ToolHook`（`internal/platform/tool/hook.go`）
```go
type HookAction string

const (
    HookAllow HookAction = "allow"
    HookAsk   HookAction = "ask"   // 触发审批挂起（返回 PendingApprovalError）
    HookDeny  HookAction = "deny"  // 拒绝执行，作为 IsError observation 喂回 LLM 自纠错
)

type HookDecision struct {
    Action    HookAction
    Reason    string
    RiskLevel string
    RuleID    uint64
}

type ToolHook interface {
    BeforeExecute(ctx context.Context, call ToolCall, args map[string]any) (context.Context, HookDecision, error)
    AfterExecute(ctx context.Context, call ToolCall, args map[string]any, res ToolResult) ToolResult
}
```

### 3.2 `reactloop.Config` 纯增量扩展（`internal/platform/reactloop/loop.go`）
```go
type Config struct {
    MaxRounds          int           // 现有字段，<=0 取 DefaultMaxRounds(8)
    Stream             bool          // 现有字段
    MaxConcurrentTools int           // 新增：<=1 保持串行；>1 用信号量并发执行同轮工具（结果严格按原序写回 seq）
    ToolTimeout        time.Duration // 新增：单工具调用超时；<=0 继承父 ctx
    GenerateRetries    int           // 新增：流中途断连应用层重试次数；<=1 不重试
    StallWindow        int           // 新增：连续 N 轮未调用进展工具注入瞬态停滞 Nudge；<=0 关闭
    StallNudgeText     string        // 新增：停滞提示词
    ProgressTools      []string      // 新增：判定“有进展”的工具名集合（如 update_plan / record_finding）
    Compactor          Compactor     // 新增：每轮发往 LLM 前执行上下文裁剪（保留 system 与 pinned 锚点）
    ToolHooks          []tool.ToolHook // 新增：按声明序串行执行 BeforeExecute，逆序执行 AfterExecute
}
```
> 新增 `Result.WaitingApproval *ApprovalSignal` 字段：当任一 `ToolHook.BeforeExecute` 返回 `HookAsk` 时，停止继续执行该工具，立即返回 `Result{WaitingApproval: &ApprovalSignal{Call: v.Call, Args: v.Args, Decision: dec}}` 与 `nil` 错误，供上层 `swarm` / `workflow` 持久化 Checkpoint 挂起。

---

## 4. 行为语义与不变量

1. **并发执行但确定性回写 + 审批超时隔离**：单轮 LLM 返回多个 `ToolCalls` 时，通过有界信号量并发调用（`MaxConcurrentTools` 默认建议 4），结果先按原索引 `results[i]` 收集，等待全轮完成后**严格按原始调用序**触发 `OnToolResult` 并追加至 `seq`，杜绝消息乱序导致 LLM/API 400。每个工具使用独立 `toolCtx`（`WithTimeout(ctx, ToolTimeout)`），但 `BeforeExecute` 审批判断与人类等待使用父会话 `ctx`（绝不把人类审批思考时间计入 `ToolTimeout`）。
2. **Hook 短路顺序**：`BeforeExecute` 遇 `HookDeny` 立即构造 `ToolResult{IsError: true, Content: "BLOCKED: " + reason}` 回喂模型；遇 `HookAsk` 立即中止未执行调用并返回 `WaitingApproval`（不把未执行的工具伪造成错误）。
3. **五档渐进压缩 + 孤立工具对修复**：`ProgressiveCompactor` 按上下文占比自动分级：`TierNone(<60%)` → `TierWarn(60%–70%，仅 offload 大 tool_result 零 LLM 消耗)` → `TierSoft(70%–80%，摘要旧头部一半)` → `TierFull(80%–95%，全头摘要 + 提取 User Intent / Execution Progress / Key Decisions / Tried Solutions / Next Steps 5 项结构化 Anchor)` → `TierEmergency(≥95%，跳过 LLM 强制截断保命)`；任意裁剪后均运行 `repairOrphanedToolPairs`，保证不留下孤立 `tool` 消息。
4. **Plan/黑板锚点免疫**：`PinnedMessages`（含活跃执行 Plan）每轮原样注入发往 LLM 的临时发送视图末尾，永不被压缩摘要抹除。
5. **向后零回归**：现有 `chat` 和 `workflow` 的 `react` 节点零代码修改即可编译通过且行为完全一致。

---

## 5. 任务清单与实施顺序

1. 搬迁并适配 `compaction.go`（`TokenBudgetCompactor`、`SlidingWindowCompactor`、`EstimateTokens`、`repairOrphanedToolPairs`）+ 单元测试；
2. 定义 `internal/platform/tool/hook.go`（`ToolHook`、`HookDecision`）；
3. 升级 `internal/platform/reactloop/loop.go`：接入 `Compactor`、有界并发工具调度、`ToolTimeout`、`ToolHooks`（含 `HookAsk` 返回信号）、`StallNudge` 与 `GenerateRetries`；
4. 补齐竞态测试（`go test -race ./internal/platform/reactloop/... ./internal/platform/tool/...`）并验证现有 `chat` / `workflow` 全量测试绿。

---

## 6. 验收门

- [ ] `go test -race ./internal/platform/reactloop/... ./internal/platform/tool/...` 全绿，覆盖并发工具保序、Hook `Allow/Ask/Deny`、孤立工具对修复、停滞 Nudge、流重试；
- [ ] `go test -race ./internal/chat/... ./internal/workflow/...` 零回归；
- [ ] `go build ./... && go vet ./...` 零告警；
- [ ] 可提交节点：`feat(reactloop): 吸收 harness9 并发工具执行、渐进压缩与 Hook 拦截内核`。
