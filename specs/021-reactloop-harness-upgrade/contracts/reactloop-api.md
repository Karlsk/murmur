# Contracts: `platform/tool` Hook 与 `platform/reactloop` 升级契约

**Source of Truth**: [docs/changelog/swarm-phase1/impl_spec_01_reactloop_harness_upgrade.md](../../../docs/changelog/swarm-phase1/impl_spec_01_reactloop_harness_upgrade.md) §3 & §4。

---

## C1. `internal/platform/tool/hook.go`（冻结自 spec §3.1）

```go
package tool

import "context"

type HookAction string

const (
	HookAllow HookAction = "allow"
	HookAsk   HookAction = "ask"  // 触发审批挂起（由 reactloop 返回 Result.WaitingApproval）
	HookDeny  HookAction = "deny" // 拒绝执行，作为 IsError observation 喂回 LLM 自纠错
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

> 契约保真检查：类型名、字段名、常量值、方法签名与 spec §3.1 逐字一致；保持 `internal/platform/tool` 纯标准库零三方依赖。

---

## C2. `internal/platform/reactloop/loop.go`（冻结自 spec §3.2）

```go
type Config struct {
	MaxRounds          int                    // 现有字段，<=0 取 DefaultMaxRounds(8)
	Stream             bool                   // 现有字段
	MaxConcurrentTools int                    // 新增：<=1 保持串行；>1 用信号量并发执行同轮工具（结果严格按原序写回 seq）
	ToolTimeout        time.Duration          // 新增：单工具调用超时；<=0 继承父 ctx
	GenerateRetries    int                    // 新增：流中途断连应用层重试次数；<=1 不重试
	StallWindow        int                    // 新增：连续 N 轮未调用进展工具注入瞬态停滞 Nudge；<=0 关闭
	StallNudgeText     string                 // 新增：停滞提示词
	ProgressTools      []string               // 新增：判定“有进展”的工具名集合（如 update_plan / record_finding）
	Compactor          Compactor              // 新增：每轮发往 LLM 前执行上下文裁剪（保留 system 与 pinned 锚点）
	ToolHooks          []tool.ToolHook        // 新增：按声明序串行执行 BeforeExecute，逆序执行 AfterExecute
	PinnedMessages     func() []llm.Message   // [待 Step 5 确认] 对齐 spec §4.4/§1：每轮原样追加至临时发送视图末尾，免疫压缩
}

type ApprovalSignal struct {
	Call     tool.ToolCall
	Args     map[string]any
	Decision tool.HookDecision
}

type Result struct {
	Content         string
	Usage           llm.Usage
	HitLimit        bool
	Cancelled       bool
	Aborted         bool
	Rounds          int
	FinishReason    string
	WaitingApproval *ApprovalSignal // 新增：命中 HookAsk 时非 nil，且 Run 返回 nil error
}
```

### 函数签名（零破坏不变）

```go
func Run(ctx context.Context, client *llm.Client, reg *tool.Registry, msgs []llm.Message,
	opts *llm.CallOptions, cfg Config, h Hooks) (Result, error)
```

---

## C3. `internal/platform/reactloop/compaction.go` & `progressive_compactor.go`

```go
type Compactor interface {
	Compact(msgs []llm.Message) []llm.Message
}

type ForceCompactor interface {
	Compactor
	CompactForce(msgs []llm.Message) []llm.Message
}

type RecordedCompactor interface {
	Compactor
	CompactWithRecord(msgs []llm.Message) ([]llm.Message, CompactionRecord)
}

type Summarizer interface {
	Generate(ctx context.Context, msgs []llm.Message, opts *llm.CallOptions) (*llm.Final, error)
}

type OffloadFunc func(ctx context.Context, msg llm.Message) (OffloadEntry, string, error)

func EstimateTokens(msgs []llm.Message) int
func EstimateToolTokens(defs []tool.ToolDef) int
func FormatTokenCount(n int) string
func ParseAnchorsAndSummary(text string) ([]Anchor, string)
func MergeAnchors(oldAnchors, newAnchors []Anchor) []Anchor

func NewTokenBudgetCompactor(contextWindow int) *TokenBudgetCompactor
func NewProgressiveCompactor(p Summarizer, contextWindow int, opts ...ProgressiveOption) *ProgressiveCompactor
```

---

## C4. 行为不变量（冻结自 spec §4）

1. **并发保序 + 超时隔离**：`MaxConcurrentTools > 1` 时并发调用上限严格受控；`OnToolResult` 与 `seq` 写入严格按原始调用序 `0..N-1`；`BeforeExecute` 运行在父会话 `ctx`，`reg.Invoke` 运行在独立 `WithTimeout(hookCtx, ToolTimeout)`。
2. **Hook 短路与洋葱模型**：`BeforeExecute` 正序、`AfterExecute` 逆序；`HookDeny` 返回 `ToolResult{IsError: true, Content: "BLOCKED: " + dec.Reason}`；`HookAsk` 立即中止未执行调用并返回 `Result{WaitingApproval: &ApprovalSignal{...}}, nil`；`BeforeExecute` 返回 error 时 Fail-Closed 为 `IsError: true`。
3. **五档压缩 + 双向工具对修复**：`<60% TierNone`、`60%–70% TierWarn`、`70%–80% TierSoft`、`80%–95% TierFull`、`≥95% TierEmergency`；每次裁剪后均执行 `repairOrphanedToolPairs`（`llm.RoleTool`）。
4. **Plan/黑板锚点免疫**：`PinnedMessages` 每轮原样追加至临时发送视图末尾，永不进入 `seq`、永不被压缩摘要抹除。
5. **向后零回归**：现有 `chat` 与 `workflow` 零代码修改即可编译并通过全部既有测试。
