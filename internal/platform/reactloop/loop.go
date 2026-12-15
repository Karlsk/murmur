// Package reactloop 承载 ReAct 多轮工具循环本体（spec 019）：LLM 自主调用工具 →
// 结果喂回 → 循环至文本终答。chat 对话引擎（流式）与 workflow react 节点（非流式，
// spec 020）共用同一实现——循环语义（轮数上限 / nudge 收尾 / 错误即上下文 / 截断 /
// 判定纪律）单点维护，冻结决策承继 docs/changelog/mcp/chat_tool_loop_spec.md。
//
// 边界：本包只消费 platform/llm 与 platform/tool 公开面——超时 / 重试 / 熔断在
// llm client 内部（本包不碰）；SSE / 落库 / executions / Registry 装配与降级链在
// 调用方（经 Hooks 回调缝）。
package reactloop

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/Karlsk/murmur/internal/platform/llm"
	"github.com/Karlsk/murmur/internal/platform/tool"
)

// 冻结常量族（自 chat/service/tools.go 逐字迁入，文案不改——chat_tool_loop_spec 冻结）：
const (
	// DefaultMaxRounds 工具调用轮上限默认值（调用方可经 Config.MaxRounds 覆盖；
	// 值域校验归调用方）：上限轮追加 nudge 摘掉工具逼出文本终答。
	DefaultMaxRounds = 8
	// FinishReasonMaxIterations 上限收尾的终态 finish_reason（区别于模型原生 stop / STOP）。
	FinishReasonMaxIterations = "max_iterations"
	// MaxResultRunes 工具结果文本截断上限：回喂 LLM 与回调产出共用同一份截断文本
	//（先截断再分发，多处一致）。
	MaxResultRunes = 20000
	// NudgeText 上限触发的收尾引导（瞬态：只进收尾轮 LLM 请求，不入循环消息序列持久面）。
	NudgeText = "请基于以上工具返回的信息，直接回答用户的问题；不要再调用工具。"
	// InvalidArgsText 参数非法（非 JSON 对象）的 IsError 结果文本：不发起调用直接喂回 LLM。
	InvalidArgsText = "工具参数不是合法 JSON 对象"
)

const (
	defaultStallNudgeText = "检测到连续多轮未取得新进展或重复调用相同工具，请总结已有证据、调整排查策略或直接给出当前结论。"
	maxGenerateRetryDelay = 30 * time.Second
)

// retryBaseDelay 是流中途断连应用层重试的指数退避基准（包内变量，测试可调短加速）。
var retryBaseDelay = 200 * time.Millisecond

// Config 循环调用配置。新增字段均零值兼容既有调用方（chat / workflow）。
type Config struct {
	// MaxRounds 工具轮上限；<=0 → DefaultMaxRounds。
	MaxRounds int
	// Stream true = client.Stream 逐 delta 经 OnDelta 回调；false = client.Generate
	// 整体终态（零 delta 回调）。两模式共享轮循环 / 工具轮 / 收尾语义。
	Stream bool
	// MaxConcurrentTools 新增：<=1 保持串行；>1 用有界信号量并发执行同轮工具（结果严格按原序写回 seq）。
	MaxConcurrentTools int
	// ToolTimeout 新增：单工具调用超时；<=0 继承父 ctx。
	ToolTimeout time.Duration
	// GenerateRetries 新增：流中途断连应用层重试次数；<=1 不重试。
	GenerateRetries int
	// StallWindow 新增：连续 N 轮未调用进展工具（或无 ProgressTools 时重复相同调用）注入瞬态停滞 Nudge；<=0 关闭。
	StallWindow int
	// StallNudgeText 新增：停滞提示词（空时使用内置默认提醒）。
	StallNudgeText string
	// ProgressTools 新增：判定“有进展”的工具名集合（如 update_plan / record_finding）。
	ProgressTools []string
	// Compactor 可选：每轮发往 LLM 前执行上下文裁剪（保留 system 与 pinned 锚点）。
	Compactor Compactor
	// ToolHooks 可选：按声明序串行执行 BeforeExecute，逆序执行 AfterExecute（洋葱模型）。
	ToolHooks []tool.ToolHook
	// PinnedMessages 可选：每轮原样追加至临时发送视图末尾的固定锚点（如活跃执行 Plan），
	// 免疫上下文压缩且绝不写入持久消息序列。
	PinnedMessages func() []llm.Message
}

// ApprovalSignal 当任一 ToolHook.BeforeExecute 返回 HookAsk 时向上层返回的非阻塞挂起信号，
// 供 swarm / workflow 持久化 Checkpoint 挂起并在人工审批后恢复。
type ApprovalSignal struct {
	Call     tool.ToolCall
	Args     map[string]any
	Decision tool.HookDecision
}

// CallView 单次工具调用视图：Args 为循环内一次解析的产物（非法归一 {}，
// 不落 null 形态——调用方落库 / 事件直接消费）。
type CallView struct {
	Call      tool.ToolCall
	Args      map[string]any
	ArgsValid bool
}

// Hooks 过程事件回调缝（全可 nil = 无操作）；任一回调返回 error = 调用方中止信号
// （chat 语义 = SSE emit 失败 / 前端断连）：循环停当前轮剩余工作并整体返回
// （Result.Aborted = true + 该错误）。
type Hooks struct {
	// OnDelta 流式模式逐 delta（非流式不触发）。
	OnDelta func(delta string) error
	// OnRoundStart 单轮 LLM 调用建立后、delta 消费前（chat：首轮 citations 事件）。
	OnRoundStart func(round int) error
	// OnRound 每轮 LLM 终态（sent = 本轮实发消息含 nudge；res 可能为零值 / nil：
	// 建流失败 nil、流中段失败为部分聚合、Final 聚合失败为零值；callErr = 本轮调用 /
	// 消费错误，含钩子中止错误）。chat 在此记 executions。
	OnRound func(round int, sent []llm.Message, res *llm.Final, callErr error) error
	// OnToolRoundStart 工具轮开始：assistant 正文 + 本轮调用清单，先于任何 Invoke
	//（chat 在此落 assistant 中间行）。
	OnToolRoundStart func(round int, content string, calls []CallView) error
	// OnToolCall 单调用前（逐调用；ArgsValid=false 也触发——事件先于合法性判定）。
	OnToolCall func(view CallView) error
	// OnToolResult 单调用后（逐调用；result.Content 已截断、IsError 语义齐备；
	// 参数非法时为直喂结果、无真实调用发生）。
	OnToolResult func(view CallView, result tool.ToolResult) error
}

// Result 循环产物。
type Result struct {
	Content         string          // 终稿（终答轮内容；流中段失败 = 已消费部分；中途 abort / 取消 = 空）
	Usage           llm.Usage       // 各轮累计（含收尾轮与失败轮已消费部分）
	HitLimit        bool            // 上限触发（收尾轮实际执行）
	Cancelled       bool            // 轮间 ctx 取消（调用方静默路径标识）
	Aborted         bool            // 钩子错误中止（chat = 前端断连静默路径）
	Rounds          int             // 实际执行的 LLM 轮数（含收尾轮）
	FinishReason    string          // 末轮原样透传；上限触发 = FinishReasonMaxIterations
	WaitingApproval *ApprovalSignal // 非 nil = 命中 HookAsk 挂起退出（此时 error 为 nil）
}

// Run 执行 ReAct 工具循环（spec 019 FR-001~FR-007，契约见 contracts/reactloop-api.md C1/C2）。
// reg 为 nil 或工具清单空 = 无工具单轮直答（幻觉调用不进循环）；opts 带工具清单
// （调用方以 reg.Defs() 装配）；收尾轮循环内部以标量新建无工具 opts（调用方 opts 不被
// 修改——CallOptions 构造后不可变，eino 转换缓存前提）；msgs 入参零副作用（内部副本追加）。
//
// 返回语义：callErr 非 nil = 循环自身错误（建流 / Generate / 流中段失败，Result 携带
// 已消费部分产物）；Result.Cancelled = 轮间 ctx 取消（nil error）；Result.Aborted =
// 钩子中止（error = 钩子错误）。
func Run(ctx context.Context, client *llm.Client, reg *tool.Registry, msgs []llm.Message,
	opts *llm.CallOptions, cfg Config, h Hooks) (Result, error) {
	limit := cfg.MaxRounds
	if limit <= 0 {
		limit = DefaultMaxRounds
	}
	hasTools := reg != nil && len(reg.Defs()) > 0
	seq := append([]llm.Message(nil), msgs...)
	stall := newStallTracker(cfg)
	var usage llm.Usage

	for round := 0; ; round++ {
		// 断连不空转：轮间 ctx 检查（首轮不查——调用尚未发生）。
		if round > 0 && ctx.Err() != nil {
			return Result{Cancelled: true, Usage: usage, Rounds: round}, nil
		}
		atLimit := round >= limit
		if cfg.Compactor != nil {
			seq = applyCompaction(ctx, cfg.Compactor, seq)
		}
		roundMsgs, roundOpts := seq, opts
		if !atLimit && stall.consumeNudge() {
			roundMsgs = appendTransient(roundMsgs, llm.Message{Role: llm.RoleUser, Content: stall.nudgeText()})
		}
		if atLimit {
			// 上限收尾：nudge 瞬态（仅本轮可见，不入 seq 持久面）+ 摘工具新建 opts。
			roundMsgs = appendTransient(roundMsgs, llm.Message{Role: llm.RoleUser, Content: NudgeText})
			roundOpts = scalarOpts(opts)
		}
		if cfg.PinnedMessages != nil {
			if pinned := cfg.PinnedMessages(); len(pinned) > 0 {
				roundMsgs = appendTransient(roundMsgs, pinned...)
			}
		}

		fin, callErr, hookErr := runRoundWithRetry(ctx, client, roundMsgs, roundOpts, cfg, h, round)
		if h.OnRound != nil {
			roundErr := callErr
			if roundErr == nil {
				roundErr = hookErr
			}
			if herr := h.OnRound(round, roundMsgs, fin, roundErr); herr != nil {
				return partialResult(fin, usage, round, true), herr
			}
		}
		if fin != nil {
			usage.Input += fin.Usage.Input
			usage.Output += fin.Usage.Output
		}
		if hookErr != nil {
			return partialResult(fin, usage, round, true), hookErr
		}
		if callErr != nil {
			return partialResult(fin, usage, round, false), callErr
		}

		// 判定纪律：只看工具调用清单非空（finish_reason 各厂字符串不同，仅遥测）。
		// atLimit / 无工具兜底：无工具可用仍幻觉出调用按终答收尾，不再进循环。
		if len(fin.ToolCalls) == 0 || atLimit || !hasTools {
			finish := fin.FinishReason
			if atLimit {
				finish = FinishReasonMaxIterations
			}
			return Result{Content: fin.Content, Usage: usage, HitLimit: atLimit,
				Rounds: round + 1, FinishReason: finish}, nil
		}

		// ---- 工具轮：解析一次 → 前置 Hook 预检 → 钩子序 → 串行/并发 Invoke → 消息追加 ----
		views := parseViews(fin.ToolCalls)
		prepared, waitSignal := preflightTools(ctx, views, cfg.ToolHooks)
		if waitSignal != nil {
			return Result{Content: fin.Content, Usage: usage, Rounds: round + 1, WaitingApproval: waitSignal}, nil
		}
		stall.observe(views)
		if h.OnToolRoundStart != nil {
			if herr := h.OnToolRoundStart(round, fin.Content, views); herr != nil {
				return Result{Usage: usage, Aborted: true, Rounds: round + 1}, herr
			}
		}
		seq = append(seq, llm.Message{Role: llm.RoleAssistant, Content: fin.Content, ToolCalls: fin.ToolCalls})
		var abortErr error
		if cfg.MaxConcurrentTools > 1 && len(prepared) > 1 {
			seq, abortErr = executeToolsConcurrent(reg, prepared, seq, cfg, h)
		} else {
			seq, abortErr = executeToolsSerial(reg, prepared, seq, cfg, h)
		}
		if abortErr != nil {
			return Result{Usage: usage, Aborted: true, Rounds: round + 1}, abortErr
		}
	}
}

// runRound 单轮 LLM 调用（双模式分叉点）：返回（终态 / 调用错误 / 钩子错误 / 是否已向 OnDelta 吐出内容）。
// 建流失败 fin=nil；流中段失败 fin=部分聚合；Final 聚合失败 fin=零值（忠实 chat
// consumeStream：聚合失败不单独上抛）。roundStarted 保证同轮多次重试时 OnRoundStart 至多触发一次。
func runRound(ctx context.Context, client *llm.Client, msgs []llm.Message, opts *llm.CallOptions,
	cfg Config, h Hooks, round int, roundStarted *bool) (fin *llm.Final, callErr error, hookErr error, emitted bool) {
	if !cfg.Stream {
		fin, callErr = client.Generate(ctx, msgs, opts)
		if callErr == nil && h.OnRoundStart != nil && !*roundStarted {
			*roundStarted = true
			hookErr = h.OnRoundStart(round)
		}
		return fin, callErr, hookErr, false
	}
	stream, serr := client.Stream(ctx, msgs, opts)
	if serr != nil {
		return nil, serr, nil, false
	}
	if h.OnRoundStart != nil && !*roundStarted {
		*roundStarted = true
		if herr := h.OnRoundStart(round); herr != nil {
			_ = stream.Close() // 取消上游（省 token）+ 释放槽位
			return nil, nil, herr, false
		}
	}
	fin, callErr, hookErr, emitted = consumeStream(stream, h.OnDelta)
	_ = stream.Close() // 幂等：EOF 已自动收尾，错误 / 中止路径显式释放槽位
	return fin, callErr, hookErr, emitted
}

// consumeStream 收流：delta 逐个回调（空帧跳过——纯工具调用增量等）；钩子错误 =
// 调用方断连（停止收流、保留已消费部分）；终态从 Stream.Final 聚合；emitted 标记
// 是否已通过 onDelta 向调用方吐出至少一个非空片段（避免重试重放重复文本）。
func consumeStream(stream *llm.Stream, onDelta func(string) error) (fin *llm.Final, callErr error, hookErr error, emitted bool) {
	for {
		delta, rerr := stream.Recv()
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			callErr = rerr // 流中失败（首 token 后不重试，llm 重试纪律）
			break
		}
		if delta == "" {
			continue
		}
		if onDelta != nil {
			emitted = true
			if herr := onDelta(delta); herr != nil {
				hookErr = herr
				break
			}
		}
	}
	return finalOf(stream), callErr, hookErr, emitted
}

// finalOf Stream.Final 聚合（值类型 → 指针统一面）；聚合失败零值终态（不单独上抛——
// chat 现状忠实）。
func finalOf(stream *llm.Stream) *llm.Final {
	if f, ferr := stream.Final(); ferr == nil {
		return &f
	}
	return &llm.Final{}
}

// partialResult 失败 / 中止路径的部分产物（fin 非 nil 时携带已消费内容与终态遥测）。
func partialResult(fin *llm.Final, usage llm.Usage, round int, aborted bool) Result {
	res := Result{Usage: usage, Aborted: aborted, Rounds: round + 1}
	if fin != nil {
		res.Content = fin.Content
		res.FinishReason = fin.FinishReason
	}
	return res
}

// scalarOpts 标量复制新建无工具 opts（收尾轮摘工具；不动调用方 opts 与其 eino 缓存）。
func scalarOpts(opts *llm.CallOptions) *llm.CallOptions {
	if opts == nil {
		return &llm.CallOptions{}
	}
	return &llm.CallOptions{Temperature: opts.Temperature, TopP: opts.TopP, MaxTokens: opts.MaxTokens}
}

// parseViews 调用参数一次解析（合法性判定 + 归一 {} 形态）：空 / null / {} = 无参合法；
// 非 JSON 对象（数组 / 字符串 / 截断 JSON）→ ArgsValid=false 且 Args 归一 {}。
func parseViews(calls []tool.ToolCall) []CallView {
	views := make([]CallView, 0, len(calls))
	for _, c := range calls {
		args, ok := parseArgs(c.Arguments)
		views = append(views, CallView{Call: c, Args: args, ArgsValid: ok})
	}
	return views
}

func parseArgs(raw json.RawMessage) (args map[string]any, ok bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return map[string]any{}, true
	}
	if err := json.Unmarshal(raw, &args); err != nil || args == nil {
		return map[string]any{}, false
	}
	return args, true
}

type preparedCall struct {
	view          CallView
	hookCtx       context.Context
	executedHooks int
	shortCircuit  bool
	cached        bool
	result        tool.ToolResult
}

// preflightTools 在父会话 ctx 上按声明序串行执行所有 ToolHook.BeforeExecute：
//   - 与单工具 ToolTimeout 隔离（审批判断绝不计入工具超时）；
//   - 遇 HookAsk 立即中止未执行调用并返回 ApprovalSignal（零副作用、不伪造错误）；
//   - 遇 HookDeny 短路为 "BLOCKED: " + Reason 的 IsError 结果；
//   - 遇 BeforeExecute error Fail-Closed 短路为 IsError 结果。
func preflightTools(ctx context.Context, views []CallView, hooks []tool.ToolHook) ([]preparedCall, *ApprovalSignal) {
	out := make([]preparedCall, len(views))
	for i, v := range views {
		if !v.ArgsValid {
			out[i] = preparedCall{
				view:         v,
				hookCtx:      ctx,
				shortCircuit: true,
				result: tool.ToolResult{
					CallID:  v.Call.ID,
					Name:    v.Call.Name,
					IsError: true,
					Content: truncateRunes(InvalidArgsText),
				},
			}
			continue
		}
		hookCtx := ctx
		executed := 0
		short := false
		cached := false
		var shortRes tool.ToolResult
		for _, hk := range hooks {
			if hk == nil {
				continue
			}
			nextCtx, dec, err := hk.BeforeExecute(hookCtx, v.Call, v.Args)
			if err != nil {
				short = true
				shortRes = tool.ToolResult{
					CallID:  v.Call.ID,
					Name:    v.Call.Name,
					IsError: true,
					Content: truncateRunes(err.Error()),
				}
				break
			}
			switch dec.Action {
			case tool.HookAsk:
				return nil, &ApprovalSignal{Call: v.Call, Args: v.Args, Decision: dec}
			case tool.HookDeny:
				short = true
				shortRes = tool.ToolResult{
					CallID:  v.Call.ID,
					Name:    v.Call.Name,
					IsError: true,
					Content: truncateRunes("BLOCKED: " + dec.Reason),
				}
			default:
				if nextCtx != nil {
					hookCtx = nextCtx
				}
				executed++
				if dec.CachedResult != nil {
					cached = true
					shortRes = *dec.CachedResult
				}
			}
			if short || cached {
				break
			}
		}
		out[i] = preparedCall{
			view:          v,
			hookCtx:       hookCtx,
			executedHooks: executed,
			shortCircuit:  short,
			cached:        cached,
			result:        shortRes,
		}
	}
	return out, nil
}

// runPreparedCall 执行单条已过前置预检的工具调用：
// 独立派生 ToolTimeout 子 ctx → reg.Invoke → 逆序执行 AfterExecute（先见未截断原文）→ truncateRunes。
func runPreparedCall(reg *tool.Registry, p preparedCall, hooks []tool.ToolHook, timeout time.Duration) tool.ToolResult {
	if p.shortCircuit {
		return p.result
	}
	var result tool.ToolResult
	if p.cached {
		result = p.result
	} else {
		toolCtx := p.hookCtx
		var cancel context.CancelFunc
		if timeout > 0 {
			toolCtx, cancel = context.WithTimeout(p.hookCtx, timeout)
			defer cancel()
		}
		result = reg.Invoke(toolCtx, p.view.Call)
	}
	// 按洋葱模型逆序调用已通过的 AfterExecute（让后置护栏如 Evidence 落盘看到完整原始输出）。
	if p.executedHooks > 0 {
		applied := 0
		active := make([]tool.ToolHook, 0, p.executedHooks)
		for _, hk := range hooks {
			if hk == nil {
				continue
			}
			active = append(active, hk)
			applied++
			if applied == p.executedHooks {
				break
			}
		}
		for i := len(active) - 1; i >= 0; i-- {
			result = active[i].AfterExecute(p.hookCtx, p.view.Call, p.view.Args, result)
		}
	}
	result.Content = truncateRunes(result.Content)
	return result
}

func executeToolsSerial(reg *tool.Registry, prepared []preparedCall, seq []llm.Message,
	cfg Config, h Hooks) ([]llm.Message, error) {
	for _, p := range prepared {
		if h.OnToolCall != nil {
			if herr := h.OnToolCall(p.view); herr != nil {
				return seq, herr
			}
		}
		result := runPreparedCall(reg, p, cfg.ToolHooks, cfg.ToolTimeout)
		if h.OnToolResult != nil {
			if herr := h.OnToolResult(p.view, result); herr != nil {
				return seq, herr
			}
		}
		seq = append(seq, llm.Message{Role: llm.RoleTool, Content: result.Content,
			ToolCallID: p.view.Call.ID, ToolName: p.view.Call.Name})
	}
	return seq, nil
}

// executeToolsConcurrent 以有界信号量并发执行同轮工具调用，按原始索引收集结果，
// 全部完成后在主 goroutine 严格按原序触发 OnToolResult 并写入 seq。
func executeToolsConcurrent(reg *tool.Registry, prepared []preparedCall, seq []llm.Message,
	cfg Config, h Hooks) ([]llm.Message, error) {
	if h.OnToolCall != nil {
		for _, p := range prepared {
			if herr := h.OnToolCall(p.view); herr != nil {
				return seq, herr
			}
		}
	}
	results := make([]tool.ToolResult, len(prepared))
	sem := make(chan struct{}, cfg.MaxConcurrentTools)
	var wg sync.WaitGroup
	for i, p := range prepared {
		wg.Add(1)
		go func(idx int, pc preparedCall) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[idx] = runPreparedCall(reg, pc, cfg.ToolHooks, cfg.ToolTimeout)
		}(i, p)
	}
	wg.Wait()

	for i, p := range prepared {
		result := results[i]
		if h.OnToolResult != nil {
			if herr := h.OnToolResult(p.view, result); herr != nil {
				return seq, herr
			}
		}
		seq = append(seq, llm.Message{Role: llm.RoleTool, Content: result.Content,
			ToolCallID: p.view.Call.ID, ToolName: p.view.Call.Name})
	}
	return seq, nil
}

// truncateRunes 工具结果按 rune 截断（中文不裂半字），超长以省略号标记。
func truncateRunes(s string) string {
	r := []rune(s)
	if len(r) <= MaxResultRunes {
		return s
	}
	return string(r[:MaxResultRunes]) + "…"
}

type contextCompactor interface {
	CompactWithContext(ctx context.Context, msgs []llm.Message) []llm.Message
}

func applyCompaction(ctx context.Context, c Compactor, seq []llm.Message) []llm.Message {
	if cc, ok := c.(contextCompactor); ok {
		return cc.CompactWithContext(ctx, seq)
	}
	return c.Compact(seq)
}

// appendTransient 返回在 base 副本末尾追加瞬态消息的新切片，绝不修改 base 底层数组。
func appendTransient(base []llm.Message, extra ...llm.Message) []llm.Message {
	out := make([]llm.Message, len(base), len(base)+len(extra))
	copy(out, base)
	return append(out, extra...)
}

// runRoundWithRetry 在 runRound 外层提供按需开启的有界指数退避重试（GenerateRetries <= 1 不重试）。
// 以下情形绝不重试：钩子中止错误（hookErr）、上下文取消（ctx.Err() != nil）、
// 永久性客户端错误（InvalidRequest / Auth）、或已通过 OnDelta 向调用方吐出流式片段（防重复文本）。
func runRoundWithRetry(ctx context.Context, client *llm.Client, msgs []llm.Message, opts *llm.CallOptions,
	cfg Config, h Hooks, round int) (fin *llm.Final, callErr error, hookErr error) {
	var roundStarted bool
	maxAttempts := cfg.GenerateRetries
	if maxAttempts <= 1 {
		fin, callErr, hookErr, _ = runRound(ctx, client, msgs, opts, cfg, h, round, &roundStarted)
		return fin, callErr, hookErr
	}
	for attempt := 1; ; attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err(), nil
		}
		var emitted bool
		fin, callErr, hookErr, emitted = runRound(ctx, client, msgs, opts, cfg, h, round, &roundStarted)
		if callErr == nil || hookErr != nil || ctx.Err() != nil || emitted || !isRetryableRoundErr(callErr) || attempt >= maxAttempts {
			return fin, callErr, hookErr
		}
		delay := backoffDelay(retryBaseDelay, attempt, maxGenerateRetryDelay)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fin, ctx.Err(), nil
		case <-timer.C:
		}
	}
}

// isRetryableRoundErr 判断应用层重试是否应放行该错误：明确归类为永久性请求/鉴权错误时不重试。
func isRetryableRoundErr(err error) bool {
	if class, ok := llm.Classify(err); ok {
		switch class {
		case llm.ClassInvalidRequest, llm.ClassAuth:
			return false
		}
	}
	return true
}

// backoffDelay 计算第 attempt 次失败后的有界指数退避时长（base << (attempt-1)，封顶 maxDelay）。
// 封顶移位数防止 Go 移位溢出导致延迟塌缩为 0。
func backoffDelay(base time.Duration, attempt int, maxDelay time.Duration) time.Duration {
	if base <= 0 {
		base = 200 * time.Millisecond
	}
	shift := attempt - 1
	if shift < 0 {
		shift = 0
	}
	if shift > 32 {
		return maxDelay
	}
	if d := base << uint(shift); d > maxDelay || d <= 0 {
		return maxDelay
	} else {
		return d
	}
}

// stallTracker 维护双模式停滞检测状态：
//   - 配置 ProgressTools 时：统计连续未调用进展工具的轮数；
//   - 未配置 ProgressTools 时（退化模式）：统计连续调用完全相同 (tool_name, canonical_args) 的轮数。
type stallTracker struct {
	window      int
	text        string
	progressSet map[string]bool
	streak      int
	lastSig     string
}

func newStallTracker(cfg Config) *stallTracker {
	t := &stallTracker{
		window: cfg.StallWindow,
		text:   cfg.StallNudgeText,
	}
	if len(cfg.ProgressTools) > 0 {
		t.progressSet = make(map[string]bool, len(cfg.ProgressTools))
		for _, name := range cfg.ProgressTools {
			t.progressSet[name] = true
		}
	}
	return t
}

func (t *stallTracker) nudgeText() string {
	if t.text != "" {
		return t.text
	}
	return defaultStallNudgeText
}

func (t *stallTracker) consumeNudge() bool {
	if t.window <= 0 || t.streak < t.window {
		return false
	}
	t.streak = 0
	t.lastSig = ""
	return true
}

func (t *stallTracker) observe(views []CallView) {
	if t.window <= 0 {
		return
	}
	if len(t.progressSet) > 0 {
		for _, v := range views {
			if t.progressSet[v.Call.Name] {
				t.streak = 0
				return
			}
		}
		t.streak++
		return
	}
	sig := canonicalCallSignature(views)
	if sig == t.lastSig {
		t.streak++
	} else {
		t.lastSig = sig
		t.streak = 1
	}
}

// canonicalCallSignature 将单轮工具调用规范化为确定性签名：
// json.Marshal 对 map[string]any 按键字典序序列化，消除 JSON 键序与空白差异。
func canonicalCallSignature(views []CallView) string {
	parts := make([]string, len(views))
	for i, v := range views {
		var argStr string
		if v.ArgsValid {
			if b, err := json.Marshal(v.Args); err == nil {
				argStr = string(b)
			}
		} else {
			argStr = strings.TrimSpace(string(v.Call.Arguments))
		}
		parts[i] = v.Call.Name + ":" + argStr
	}
	return strings.Join(parts, "|")
}
