package reactloop

// 循环本体测试（spec 019 §SC-002，场景族移植自 chat toolloop_test）：轮循环 /
// 上限 nudge 收尾 / 错误即上下文 / 参数非法不发起调用 / 回调中止 / nil 与空清单
// 降级 / 截断保真。stub llm 上游（eino schema 流）+ stub tool.Source——零真实
// LLM / MCP / PG（test 包 import eino 属 grep 纪律豁免面）。

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Karlsk/murmur/internal/platform/llm"
	"github.com/Karlsk/murmur/internal/platform/tool"
)

// ---- stub 基建 ----

// stubUpstream 可编程 fake 上游：Stream / Generate 双脚本（双模式测试共用），
// 记录每轮收到的消息与选项（上下文回放与 opts 断言用）。
type stubUpstream struct {
	mu     sync.Mutex
	calls  int
	msgs   [][]*schema.Message
	opts   []*llm.CallOptions
	stream func(call int) (*schema.StreamReader[*schema.Message], error)
	gen    func(call int) (*schema.Message, error)
}

func (f *stubUpstream) record(msgs []*schema.Message, opts *llm.CallOptions) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.msgs = append(f.msgs, msgs)
	f.opts = append(f.opts, opts)
	return f.calls
}

func (f *stubUpstream) Stream(_ context.Context, msgs []*schema.Message, opts *llm.CallOptions) (*schema.StreamReader[*schema.Message], error) {
	call := f.record(msgs, opts)
	if f.stream == nil {
		return nil, errors.New("stubUpstream: stream not scripted")
	}
	return f.stream(call)
}

func (f *stubUpstream) Generate(_ context.Context, msgs []*schema.Message, opts *llm.CallOptions) (*schema.Message, error) {
	call := f.record(msgs, opts)
	if f.gen == nil {
		return nil, errors.New("stubUpstream: generate not scripted")
	}
	return f.gen(call)
}

func (f *stubUpstream) lastMsgs() []*schema.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.msgs) == 0 {
		return nil
	}
	return f.msgs[len(f.msgs)-1]
}

func (f *stubUpstream) lastOpts() *llm.CallOptions {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.opts) == 0 {
		return nil
	}
	return f.opts[len(f.opts)-1]
}

// chunkStream 把既定 chunks 包装成 eino 流（发完即 EOF）。
func chunkStream(chunks ...*schema.Message) *schema.StreamReader[*schema.Message] {
	r, w := schema.Pipe[*schema.Message](len(chunks) + 1)
	go func() {
		for _, c := range chunks {
			w.Send(c, nil)
		}
		w.Close()
	}()
	return r
}

// failAfterStream 发出 first 后流中报错（流中段失败场景）。
func failAfterStream(first *schema.Message, err error) *schema.StreamReader[*schema.Message] {
	r, w := schema.Pipe[*schema.Message](2)
	go func() {
		w.Send(first, nil)
		w.Send(nil, err)
		w.Close()
	}()
	return r
}

func delta(s string) *schema.Message {
	return &schema.Message{Role: schema.Assistant, Content: s}
}

func tailChunk(prompt, completion int, finish string) *schema.Message {
	return &schema.Message{
		Role:         schema.Assistant,
		ResponseMeta: &schema.ResponseMeta{FinishReason: finish, Usage: &schema.TokenUsage{PromptTokens: prompt, CompletionTokens: completion}},
	}
}

func toolCallChunk(id, name, args string) *schema.Message {
	return &schema.Message{
		Role:      schema.Assistant,
		ToolCalls: []schema.ToolCall{{ID: id, Type: "function", Function: schema.FunctionCall{Name: name, Arguments: args}}},
	}
}

// genMsg Generate 模式的整帧消息（content + 可选 tool calls + usage/finish）。
func genMsg(content string, calls []schema.ToolCall, prompt, completion int, finish string) *schema.Message {
	return &schema.Message{
		Role:         schema.Assistant,
		Content:      content,
		ToolCalls:    calls,
		ResponseMeta: &schema.ResponseMeta{FinishReason: finish, Usage: &schema.TokenUsage{PromptTokens: prompt, CompletionTokens: completion}},
	}
}

// stubSource 可控工具来源（清单 / Invoke 结果 / 调用记录）。
type stubSource struct {
	defs    []tool.ToolDef
	result  tool.ToolResult // 固定结果（CallID/Name 回填）
	invokes []tool.ToolCall
}

func (s *stubSource) Tools(context.Context) ([]tool.ToolDef, error) { return s.defs, nil }

func (s *stubSource) Invoke(_ context.Context, c tool.ToolCall) tool.ToolResult {
	s.invokes = append(s.invokes, c)
	r := s.result
	r.CallID, r.Name = c.ID, c.Name
	return r
}

func testToolDef(name string) tool.ToolDef {
	return tool.ToolDef{
		Name:        name,
		Description: "测试工具 " + name,
		InputSchema: json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}}}`),
	}
}

// fastProfile 测试用快 Profile：单次尝试、毫秒级超时（对齐 chat/workflow 测试先例）。
func fastProfile() llm.Profile {
	p := llm.DefaultProfile()
	p.MaxRetries = 0
	p.TTFT, p.Idle, p.Overall = 500*time.Millisecond, 500*time.Millisecond, 2*time.Second
	p.AcquireTimeout, p.BackoffBase, p.BackoffCap = 100*time.Millisecond, time.Millisecond, 5*time.Millisecond
	p.BreakerAfter, p.BreakerCooldown = 3, 100*time.Millisecond
	return p
}

func newTestClient(up *stubUpstream) *llm.Client {
	return llm.NewClient("test", fastProfile(), up)
}

// recorder 五钩记录器（断言触发序与产物）。
type recorder struct {
	deltas          []string
	roundStarts     []int
	rounds          []roundRec
	toolRoundStarts []toolRoundStartRec
	toolCalls       []CallView
	toolResults     []tool.ToolResult
	abortOnCall     int // >0：第 N 次 OnToolCall 返回错误（中止语义测试）
	callCount       int
}

type roundRec struct {
	round   int
	content string
	calls   int
	err     error
}

type toolRoundStartRec struct {
	round   int
	content string
	calls   []CallView
}

func (r *recorder) hooks() Hooks {
	return Hooks{
		OnDelta: func(d string) error {
			r.deltas = append(r.deltas, d)
			return nil
		},
		OnRoundStart: func(round int) error {
			r.roundStarts = append(r.roundStarts, round)
			return nil
		},
		OnRound: func(round int, _ []llm.Message, res *llm.Final, callErr error) error {
			rec := roundRec{round: round, err: callErr}
			if res != nil {
				rec.content = res.Content
				rec.calls = len(res.ToolCalls)
			}
			r.rounds = append(r.rounds, rec)
			return nil
		},
		OnToolRoundStart: func(round int, content string, calls []CallView) error {
			r.toolRoundStarts = append(r.toolRoundStarts, toolRoundStartRec{round: round, content: content, calls: calls})
			return nil
		},
		OnToolCall: func(v CallView) error {
			r.callCount++
			if r.abortOnCall > 0 && r.callCount == r.abortOnCall {
				return errors.New("hook abort")
			}
			r.toolCalls = append(r.toolCalls, v)
			return nil
		},
		OnToolResult: func(_ CallView, res tool.ToolResult) error {
			r.toolResults = append(r.toolResults, res)
			return nil
		},
	}
}

func testOpts(defs []tool.ToolDef) *llm.CallOptions {
	return &llm.CallOptions{Tools: defs}
}

// ---- 场景族 ----

// ① 两轮工具循环 RoundTrip：消息序追加正确、终稿 / usage 累计、钩子序完整。
func TestRunRoundTrip(t *testing.T) {
	src := &stubSource{defs: []tool.ToolDef{testToolDef("s1__weather")}, result: tool.ToolResult{Content: "北京 晴 25 度"}}
	up := &stubUpstream{stream: func(call int) (*schema.StreamReader[*schema.Message], error) {
		if call == 1 {
			return chunkStream(toolCallChunk("c1", "s1__weather", `{"city":"北京"}`), tailChunk(10, 0, "tool_calls")), nil
		}
		if call == 2 {
			return chunkStream(delta("北京是"), delta("晴天"), tailChunk(8, 4, "stop")), nil
		}
		return nil, errors.New("script: unexpected third call")
	}}
	reg, err := tool.NewRegistry(context.Background(), src)
	require.NoError(t, err)
	rec := &recorder{}

	res, err := Run(context.Background(), newTestClient(up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "北京天气怎么样"}},
		testOpts(reg.Defs()), Config{Stream: true}, rec.hooks())
	require.NoError(t, err)

	assert.Equal(t, "北京是晴天", res.Content)
	assert.Equal(t, llm.Usage{Input: 18, Output: 4}, res.Usage, "两轮累计")
	assert.Equal(t, 2, res.Rounds)
	assert.Equal(t, "stop", res.FinishReason)
	assert.False(t, res.HitLimit)
	assert.False(t, res.Cancelled)
	assert.False(t, res.Aborted)

	// 第二轮上下文：user + assistant(tool_calls) + tool(结果)
	last := up.lastMsgs()
	require.Len(t, last, 3)
	assert.Equal(t, schema.Assistant, last[1].Role)
	require.Len(t, last[1].ToolCalls, 1)
	assert.Equal(t, "s1__weather", last[1].ToolCalls[0].Function.Name)
	assert.JSONEq(t, `{"city":"北京"}`, last[1].ToolCalls[0].Function.Arguments)
	assert.Equal(t, schema.Tool, last[2].Role)
	assert.Equal(t, "北京 晴 25 度", last[2].Content)
	assert.Equal(t, "c1", last[2].ToolCallID)

	// 钩子序：roundStart(0) → round(0, 1 call) → toolRoundStart → toolCall → toolResult → roundStart(1) → round(1, 0 call)
	assert.Equal(t, []int{0, 1}, rec.roundStarts)
	require.Len(t, rec.rounds, 2)
	assert.Equal(t, 1, rec.rounds[0].calls)
	assert.Equal(t, 0, rec.rounds[1].calls)
	require.Len(t, rec.toolRoundStarts, 1)
	assert.Equal(t, 0, rec.toolRoundStarts[0].round)
	require.Len(t, rec.toolRoundStarts[0].calls, 1)
	assert.True(t, rec.toolRoundStarts[0].calls[0].ArgsValid)
	assert.Equal(t, map[string]any{"city": "北京"}, rec.toolRoundStarts[0].calls[0].Args)
	require.Len(t, rec.toolCalls, 1)
	assert.Equal(t, "c1", rec.toolCalls[0].Call.ID)
	require.Len(t, rec.toolResults, 1)
	assert.Equal(t, "北京 晴 25 度", rec.toolResults[0].Content)
	assert.False(t, rec.toolResults[0].IsError)
	assert.Equal(t, []string{"北京是", "晴天"}, rec.deltas, "终答轮 delta 逐帧")

	// 入参 msgs 不被修改（调用方 slice 零副作用）
	assert.Len(t, up.msgs[0], 1, "首轮仅初始消息")
}

// ② 轮上限 nudge 收尾：nudge 瞬态（仅收尾轮可见）+ 摘工具新建 opts + HitLimit +
// finish 标识；工具清单贯穿至上限轮前。
func TestRunRoundsLimit(t *testing.T) {
	src := &stubSource{defs: []tool.ToolDef{testToolDef("t")}, result: tool.ToolResult{Content: "r"}}
	up := &stubUpstream{stream: func(call int) (*schema.StreamReader[*schema.Message], error) {
		if call <= 2 { // 两轮工具调用；第三轮 = 上限收尾轮（摘工具后模型出终答）
			return chunkStream(toolCallChunk("c", "t", `{}`), tailChunk(1, 0, "tool_calls")), nil
		}
		if call == 3 {
			return chunkStream(delta("终答"), tailChunk(2, 1, "stop")), nil
		}
		return nil, errors.New("script: unexpected fourth call")
	}}
	reg, err := tool.NewRegistry(context.Background(), src)
	require.NoError(t, err)
	rec := &recorder{}

	res, err := Run(context.Background(), newTestClient(up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
		testOpts(reg.Defs()), Config{Stream: true, MaxRounds: 2}, rec.hooks())
	require.NoError(t, err)

	assert.True(t, res.HitLimit, "上限触发标识")
	assert.Equal(t, FinishReasonMaxIterations, res.FinishReason)
	assert.Equal(t, "终答", res.Content)
	assert.Equal(t, 3, res.Rounds, "两轮工具 + 一轮收尾")

	// 收尾轮：nudge 在当轮消息尾、opts 无工具；且 nudge 不在工具轮消息里
	last := up.lastMsgs()
	require.NotEmpty(t, last)
	assert.Equal(t, NudgeText, last[len(last)-1].Content, "nudge 瞬态追加在收尾轮")
	assert.Empty(t, up.lastOpts().Tools, "收尾轮摘工具（新建 opts）")
	assert.Len(t, up.opts[0].Tools, 1, "首轮带工具")
	assert.Len(t, up.opts[1].Tools, 1, "第二轮仍带工具")
	// 第二轮消息不含 nudge（瞬态不累积）
	for _, m := range up.msgs[1] {
		assert.NotEqual(t, NudgeText, m.Content, "nudge 不入后续轮上下文")
	}
}

// ③ 错误即上下文：Invoke IsError 喂回、循环不中断、终答正常。
func TestRunErrorFedBack(t *testing.T) {
	src := &stubSource{defs: []tool.ToolDef{testToolDef("t")}, result: tool.ToolResult{Content: "上游炸了", IsError: true}}
	up := &stubUpstream{stream: func(call int) (*schema.StreamReader[*schema.Message], error) {
		if call == 1 {
			return chunkStream(toolCallChunk("c1", "t", `{}`), tailChunk(1, 0, "tool_calls")), nil
		}
		return chunkStream(delta("抱歉失败"), tailChunk(2, 1, "stop")), nil
	}}
	reg, _ := tool.NewRegistry(context.Background(), src)
	rec := &recorder{}

	res, err := Run(context.Background(), newTestClient(up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
		testOpts(reg.Defs()), Config{Stream: true}, rec.hooks())
	require.NoError(t, err, "工具失败不中断循环")
	assert.Equal(t, "抱歉失败", res.Content)
	require.Len(t, rec.toolResults, 1)
	assert.True(t, rec.toolResults[0].IsError)
	// 错误文本回喂进第二轮上下文
	last := up.lastMsgs()
	require.Len(t, last, 3)
	assert.Equal(t, "上游炸了", last[2].Content)
}

// ④ 参数非法不发起调用：InvalidArgs 直喂、Invoke 零记录、Args 归一 {}。
func TestRunInvalidArgsNoInvoke(t *testing.T) {
	src := &stubSource{defs: []tool.ToolDef{testToolDef("t")}, result: tool.ToolResult{Content: "r"}}
	up := &stubUpstream{stream: func(call int) (*schema.StreamReader[*schema.Message], error) {
		if call == 1 {
			return chunkStream(toolCallChunk("c1", "t", `not-json`), tailChunk(1, 0, "tool_calls")), nil
		}
		return chunkStream(delta("终答"), tailChunk(2, 1, "stop")), nil
	}}
	reg, _ := tool.NewRegistry(context.Background(), src)
	rec := &recorder{}

	res, err := Run(context.Background(), newTestClient(up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
		testOpts(reg.Defs()), Config{Stream: true}, rec.hooks())
	require.NoError(t, err)
	assert.Empty(t, src.invokes, "参数非法不发起真实调用")
	require.Len(t, rec.toolResults, 1)
	assert.True(t, rec.toolResults[0].IsError)
	assert.Equal(t, InvalidArgsText, rec.toolResults[0].Content)
	require.Len(t, rec.toolCalls, 1)
	assert.False(t, rec.toolCalls[0].ArgsValid)
	assert.Equal(t, map[string]any{}, rec.toolCalls[0].Args, "非法参数归一 {}（不落 null 形态）")
	assert.Equal(t, "终答", res.Content)
}

// ⑤ 回调错误中止：OnToolCall 返回 error → 剩余调用不执行、Result.Aborted。
func TestRunHookAbort(t *testing.T) {
	src := &stubSource{defs: []tool.ToolDef{testToolDef("t")}, result: tool.ToolResult{Content: "r"}}
	up := &stubUpstream{stream: func(call int) (*schema.StreamReader[*schema.Message], error) {
		if call == 1 {
			return chunkStream(
				toolCallChunk("c1", "t", `{}`),
				toolCallChunk("c2", "t", `{}`),
				tailChunk(1, 0, "tool_calls")), nil
		}
		return nil, errors.New("script: loop must not continue after abort")
	}}
	reg, _ := tool.NewRegistry(context.Background(), src)
	rec := &recorder{abortOnCall: 1}

	res, err := Run(context.Background(), newTestClient(up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
		testOpts(reg.Defs()), Config{Stream: true}, rec.hooks())
	require.Error(t, err, "钩子错误上抛")
	assert.True(t, res.Aborted)
	assert.Empty(t, src.invokes, "中止后零工具调用")
	assert.Equal(t, 1, up.calls, "中止后不再发起 LLM 轮")
}

// ⑥ Registry nil 与空清单：单轮直答、零工具钩子。
func TestRunNoTools(t *testing.T) {
	t.Run("reg nil", func(t *testing.T) {
		up := &stubUpstream{stream: func(call int) (*schema.StreamReader[*schema.Message], error) {
			return chunkStream(toolCallChunk("c1", "ghost", `{}`), tailChunk(1, 0, "tool_calls")), nil
		}}
		rec := &recorder{}
		res, err := Run(context.Background(), newTestClient(up), nil,
			[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
			&llm.CallOptions{}, Config{Stream: true}, rec.hooks())
		require.NoError(t, err)
		assert.Equal(t, 1, res.Rounds, "无工具单轮收尾（幻觉调用不进循环）")
		assert.Empty(t, rec.toolRoundStarts)
	})
	t.Run("空清单 registry", func(t *testing.T) {
		up := &stubUpstream{stream: func(call int) (*schema.StreamReader[*schema.Message], error) {
			return chunkStream(delta("直答"), tailChunk(1, 1, "stop")), nil
		}}
		reg, err := tool.NewRegistry(context.Background(), &stubSource{defs: nil})
		require.NoError(t, err)
		rec := &recorder{}
		res, err := Run(context.Background(), newTestClient(up), reg,
			[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
			&llm.CallOptions{}, Config{Stream: true}, rec.hooks())
		require.NoError(t, err)
		assert.Equal(t, "直答", res.Content)
		assert.Empty(t, rec.toolRoundStarts)
	})
}

// ⑦ 截断保真：超 MaxResultRunes 结果——OnToolResult 收到与回喂消息同一份截断产物。
func TestRunTruncation(t *testing.T) {
	long := strings.Repeat("长", MaxResultRunes+5000)
	src := &stubSource{defs: []tool.ToolDef{testToolDef("t")}, result: tool.ToolResult{Content: long}}
	up := &stubUpstream{stream: func(call int) (*schema.StreamReader[*schema.Message], error) {
		if call == 1 {
			return chunkStream(toolCallChunk("c1", "t", `{}`), tailChunk(1, 0, "tool_calls")), nil
		}
		return chunkStream(delta("终答"), tailChunk(2, 1, "stop")), nil
	}}
	reg, _ := tool.NewRegistry(context.Background(), src)
	rec := &recorder{}

	_, err := Run(context.Background(), newTestClient(up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
		testOpts(reg.Defs()), Config{Stream: true}, rec.hooks())
	require.NoError(t, err)

	require.Len(t, rec.toolResults, 1)
	got := rec.toolResults[0].Content
	assert.LessOrEqual(t, len([]rune(got)), MaxResultRunes+1, "截断 + 省略号")
	assert.True(t, strings.HasSuffix(got, "…"))
	// 回喂消息同一份截断产物
	last := up.lastMsgs()
	require.Len(t, last, 3)
	assert.Equal(t, got, last[2].Content, "回喂与回调同一份截断文本")
}

// ---- spec 019 US3：双模式一致 / 取消语义 / 流中段部分产物（FR-006 / FR-007）----

// twoRoundScripts 双模式共用的两轮工具图景：首轮单调用、次轮终答。
func twoRoundStream(call int) (*schema.StreamReader[*schema.Message], error) {
	if call == 1 {
		return chunkStream(toolCallChunk("c1", "t", `{"k":"v"}`), tailChunk(10, 0, "tool_calls")), nil
	}
	if call == 2 {
		return chunkStream(delta("终答"), tailChunk(8, 4, "stop")), nil
	}
	return nil, errors.New("script: unexpected call")
}

func twoRoundGen(call int) (*schema.Message, error) {
	if call == 1 {
		return genMsg("", []schema.ToolCall{{ID: "c1", Type: "function", Function: schema.FunctionCall{Name: "t", Arguments: `{"k":"v"}`}}}, 10, 0, "tool_calls"), nil
	}
	if call == 2 {
		return genMsg("终答", nil, 8, 4, "stop"), nil
	}
	return nil, errors.New("script: unexpected call")
}

// ⑧ 双模式一致：同图景 Stream / Generate 两跑——Content / Usage / Rounds / 工具轮
// 消息序一致，仅 OnDelta 有无之差。
func TestRunDualModeParity(t *testing.T) {
	run := func(stream bool) (Result, *recorder, *stubUpstream) {
		src := &stubSource{defs: []tool.ToolDef{testToolDef("t")}, result: tool.ToolResult{Content: "r"}}
		up := &stubUpstream{}
		if stream {
			up.stream = twoRoundStream
		} else {
			up.gen = twoRoundGen
		}
		reg, err := tool.NewRegistry(context.Background(), src)
		require.NoError(t, err)
		rec := &recorder{}
		res, err := Run(context.Background(), newTestClient(up), reg,
			[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
			testOpts(reg.Defs()), Config{Stream: stream}, rec.hooks())
		require.NoError(t, err)
		return res, rec, up
	}
	sRes, sRec, sUp := run(true)
	gRes, gRec, gUp := run(false)

	assert.Equal(t, sRes.Content, gRes.Content)
	assert.Equal(t, sRes.Usage, gRes.Usage)
	assert.Equal(t, sRes.Rounds, gRes.Rounds)
	assert.Equal(t, sRes.FinishReason, gRes.FinishReason)
	assert.False(t, gRes.HitLimit)
	assert.Equal(t, []string{"终答"}, sRec.deltas, "流式逐 delta")
	assert.Empty(t, gRec.deltas, "非流式零 delta 回调")
	// 工具轮消息序一致：user + assistant(tool_calls) + tool
	assert.Equal(t, len(sUp.msgs[1]), len(gUp.msgs[1]))
	assert.Equal(t, schema.Tool, gUp.msgs[1][2].Role)
	assert.Equal(t, len(sRec.toolResults), len(gRec.toolResults))
}

// ⑨ 轮间取消：首轮工具轮收尾钩子里取消 ctx → 二轮零 LLM 调用、Result.Cancelled、
// nil error（调用方静默路径标识）。
func TestRunCancelledBetweenRounds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	src := &stubSource{defs: []tool.ToolDef{testToolDef("t")}, result: tool.ToolResult{Content: "r"}}
	up := &stubUpstream{stream: func(call int) (*schema.StreamReader[*schema.Message], error) {
		return chunkStream(toolCallChunk("c1", "t", `{}`), tailChunk(1, 0, "tool_calls")), nil
	}}
	reg, _ := tool.NewRegistry(context.Background(), src)
	rec := &recorder{}
	hooks := rec.hooks()
	origToolResult := hooks.OnToolResult
	hooks.OnToolResult = func(v CallView, r tool.ToolResult) error {
		cancel() // 调用方在工具结果后断连 / 取消
		return origToolResult(v, r)
	}

	res, err := Run(ctx, newTestClient(up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
		testOpts(reg.Defs()), Config{Stream: true}, hooks)
	require.NoError(t, err, "取消不报错（静默路径标识）")
	assert.True(t, res.Cancelled)
	assert.False(t, res.Aborted)
	assert.Equal(t, 1, up.calls, "取消后不再发起下一轮")
	assert.Equal(t, "", res.Content, "取消路径无终答")
}

// ⑩ 流中段失败：第二轮 Recv 中途上游错误 → 部分 Content/Usage 返回 + err 上抛 +
// 首轮工具轮产物完整。
func TestRunMidStreamPartial(t *testing.T) {
	src := &stubSource{defs: []tool.ToolDef{testToolDef("t")}, result: tool.ToolResult{Content: "r"}}
	boom := errors.New("upstream boom")
	up := &stubUpstream{stream: func(call int) (*schema.StreamReader[*schema.Message], error) {
		if call == 1 {
			return chunkStream(toolCallChunk("c1", "t", `{}`), tailChunk(10, 0, "tool_calls")), nil
		}
		return failAfterStream(delta("部分"), boom), nil
	}}
	reg, _ := tool.NewRegistry(context.Background(), src)
	rec := &recorder{}

	res, err := Run(context.Background(), newTestClient(up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
		testOpts(reg.Defs()), Config{Stream: true}, rec.hooks())
	require.ErrorIs(t, err, boom, "流中段错误上抛")
	assert.Equal(t, "部分", res.Content, "已消费部分产物照常返回")
	assert.Equal(t, llm.Usage{Input: 10}, res.Usage, "累计含失败轮已消费部分")
	assert.False(t, res.Aborted)
	assert.False(t, res.Cancelled)
	require.Len(t, rec.toolResults, 1, "首轮工具轮产物完整")
	assert.Equal(t, []string{"部分"}, rec.deltas)
}

// ---- swarm-phase1 spec 01 US3：Compactor 写回与 PinnedMessages 压缩免疫 ----

func TestRunCompactorAndPinnedMessages(t *testing.T) {
	src := &stubSource{defs: []tool.ToolDef{testToolDef("t")}, result: tool.ToolResult{Content: strings.Repeat("x", 800)}}
	up := &stubUpstream{gen: func(call int) (*schema.Message, error) {
		if call == 1 {
			return genMsg("", []schema.ToolCall{{ID: "c1", Type: "function", Function: schema.FunctionCall{Name: "t", Arguments: `{}`}}}, 10, 0, "tool_calls"), nil
		}
		return genMsg("终答", nil, 10, 5, "stop"), nil
	}}
	reg, err := tool.NewRegistry(context.Background(), src)
	require.NoError(t, err)

	planVersion := 1
	pinnedFn := func() []llm.Message {
		if planVersion == 1 {
			return []llm.Message{{Role: llm.RoleUser, Content: "## Plan v1\n[>] step 1"}}
		}
		return []llm.Message{{Role: llm.RoleUser, Content: "## Plan v2\n[>] step 2"}}
	}
	rec := &recorder{}
	hooks := rec.hooks()
	hooks.OnToolResult = func(v CallView, r tool.ToolResult) error {
		planVersion = 2 // 模拟轮内工具更新了 Plan
		return nil
	}

	initMsgs := []llm.Message{
		{Role: llm.RoleSystem, Content: "sys"},
		{Role: llm.RoleUser, Content: strings.Repeat("old", 200)},
		{Role: llm.RoleAssistant, Content: strings.Repeat("ans", 200)},
		{Role: llm.RoleUser, Content: "current question"},
	}
	initSnap := append([]llm.Message(nil), initMsgs...)

	comp := &TokenBudgetCompactor{MaxTokens: 50, MinTailMessages: 2}
	res, err := Run(context.Background(), newTestClient(up), reg, initMsgs,
		testOpts(reg.Defs()), Config{
			Stream:         false,
			Compactor:      comp,
			PinnedMessages: pinnedFn,
		}, hooks)
	require.NoError(t, err)
	assert.Equal(t, "终答", res.Content)

	// 入参 initMsgs 零副作用
	assert.Equal(t, initSnap, initMsgs)

	// 首轮：压缩后末尾应为 Plan v1
	require.Len(t, up.msgs, 2)
	round0 := up.msgs[0]
	assert.Equal(t, schema.System, round0[0].Role)
	assert.Equal(t, "## Plan v1\n[>] step 1", round0[len(round0)-1].Content)

	// 次轮：Plan v1 不得残留（瞬态不入 seq），末尾应更新为 Plan v2
	round1 := up.msgs[1]
	assert.Equal(t, "## Plan v2\n[>] step 2", round1[len(round1)-1].Content)
	for _, m := range round1 {
		assert.NotContains(t, m.Content, "Plan v1", "旧 Plan 不得残留进持久 seq")
	}
}

// ---- swarm-phase1 spec 01 US1：并发工具保序与单工具独立超时 ----

type fnSource struct {
	defs   []tool.ToolDef
	invoke func(ctx context.Context, c tool.ToolCall) tool.ToolResult
}

func (s *fnSource) Tools(context.Context) ([]tool.ToolDef, error) { return s.defs, nil }
func (s *fnSource) Invoke(ctx context.Context, c tool.ToolCall) tool.ToolResult {
	return s.invoke(ctx, c)
}

func TestRunConcurrentToolsBoundedOrder(t *testing.T) {
	var active atomic.Int32
	var maxActive atomic.Int32
	started := make(chan struct{}, 3)

	src := &fnSource{
		defs: []tool.ToolDef{testToolDef("t1"), testToolDef("t2"), testToolDef("t3")},
		invoke: func(_ context.Context, c tool.ToolCall) tool.ToolResult {
			cur := active.Add(1)
			for {
				prev := maxActive.Load()
				if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
					break
				}
			}
			started <- struct{}{}
			defer active.Add(-1)

			// 刻意让先发起的慢、后发起的快，检验结果严格按原序回写
			switch c.Name {
			case "t1":
				time.Sleep(60 * time.Millisecond)
			case "t2":
				time.Sleep(5 * time.Millisecond)
			case "t3":
				time.Sleep(25 * time.Millisecond)
			}
			return tool.ToolResult{CallID: c.ID, Name: c.Name, Content: "res_" + c.Name}
		},
	}
	up := &stubUpstream{gen: func(call int) (*schema.Message, error) {
		if call == 1 {
			return genMsg("", []schema.ToolCall{
				{ID: "c1", Type: "function", Function: schema.FunctionCall{Name: "t1", Arguments: `{}`}},
				{ID: "c2", Type: "function", Function: schema.FunctionCall{Name: "t2", Arguments: `{}`}},
				{ID: "c3", Type: "function", Function: schema.FunctionCall{Name: "t3", Arguments: `{}`}},
			}, 10, 0, "tool_calls"), nil
		}
		return genMsg("并发完成", nil, 10, 5, "stop"), nil
	}}
	reg, err := tool.NewRegistry(context.Background(), src)
	require.NoError(t, err)
	rec := &recorder{}

	res, err := Run(context.Background(), newTestClient(up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
		testOpts(reg.Defs()), Config{MaxConcurrentTools: 2}, rec.hooks())
	require.NoError(t, err)
	assert.Equal(t, "并发完成", res.Content)

	assert.LessOrEqual(t, maxActive.Load(), int32(2), "并发度不得超过 MaxConcurrentTools")
	assert.GreaterOrEqual(t, maxActive.Load(), int32(2), "同轮多工具应实际并发执行")

	// OnToolResult 严格按原序 [c1, c2, c3]
	require.Len(t, rec.toolResults, 3)
	assert.Equal(t, []string{"res_t1", "res_t2", "res_t3"},
		[]string{rec.toolResults[0].Content, rec.toolResults[1].Content, rec.toolResults[2].Content})

	// 次轮发往 LLM 的消息序列严格按原序 [c1, c2, c3]
	last := up.lastMsgs()
	require.Len(t, last, 5) // user + assistant + 3 tool results
	assert.Equal(t, "c1", last[2].ToolCallID)
	assert.Equal(t, "c2", last[3].ToolCallID)
	assert.Equal(t, "c3", last[4].ToolCallID)
}

func TestRunToolTimeoutIsolated(t *testing.T) {
	src := &fnSource{
		defs: []tool.ToolDef{testToolDef("slow"), testToolDef("fast")},
		invoke: func(ctx context.Context, c tool.ToolCall) tool.ToolResult {
			if c.Name == "slow" {
				select {
				case <-ctx.Done():
					return tool.ToolResult{CallID: c.ID, Name: c.Name, IsError: true, Content: "timeout: " + ctx.Err().Error()}
				case <-time.After(2 * time.Second):
					return tool.ToolResult{CallID: c.ID, Name: c.Name, Content: "too late"}
				}
			}
			return tool.ToolResult{CallID: c.ID, Name: c.Name, Content: "fast_ok"}
		},
	}
	up := &stubUpstream{gen: func(call int) (*schema.Message, error) {
		if call == 1 {
			return genMsg("", []schema.ToolCall{
				{ID: "c1", Type: "function", Function: schema.FunctionCall{Name: "slow", Arguments: `{}`}},
				{ID: "c2", Type: "function", Function: schema.FunctionCall{Name: "fast", Arguments: `{}`}},
			}, 10, 0, "tool_calls"), nil
		}
		return genMsg("部分成功", nil, 10, 5, "stop"), nil
	}}
	reg, err := tool.NewRegistry(context.Background(), src)
	require.NoError(t, err)
	rec := &recorder{}

	res, err := Run(context.Background(), newTestClient(up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
		testOpts(reg.Defs()), Config{MaxConcurrentTools: 2, ToolTimeout: 30 * time.Millisecond}, rec.hooks())
	require.NoError(t, err)
	assert.Equal(t, "部分成功", res.Content)
	require.Len(t, rec.toolResults, 2)
	assert.True(t, rec.toolResults[0].IsError)
	assert.Contains(t, rec.toolResults[0].Content, "deadline exceeded")
	assert.False(t, rec.toolResults[1].IsError)
	assert.Equal(t, "fast_ok", rec.toolResults[1].Content)
}

func TestRunConcurrentOnToolCallAbort(t *testing.T) {
	var invoked atomic.Int32
	src := &fnSource{
		defs: []tool.ToolDef{testToolDef("t")},
		invoke: func(_ context.Context, c tool.ToolCall) tool.ToolResult {
			invoked.Add(1)
			return tool.ToolResult{CallID: c.ID, Name: c.Name, Content: "ok"}
		},
	}
	up := &stubUpstream{gen: func(call int) (*schema.Message, error) {
		return genMsg("", []schema.ToolCall{
			{ID: "c1", Type: "function", Function: schema.FunctionCall{Name: "t", Arguments: `{}`}},
			{ID: "c2", Type: "function", Function: schema.FunctionCall{Name: "t", Arguments: `{}`}},
		}, 1, 0, "tool_calls"), nil
	}}
	reg, err := tool.NewRegistry(context.Background(), src)
	require.NoError(t, err)
	rec := &recorder{abortOnCall: 1}

	res, err := Run(context.Background(), newTestClient(up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
		testOpts(reg.Defs()), Config{MaxConcurrentTools: 2}, rec.hooks())
	require.Error(t, err)
	assert.True(t, res.Aborted)
	assert.Equal(t, int32(0), invoked.Load())
}

// ---- swarm-phase1 spec 01 US2：ToolHooks 三态决策、洋葱序与审批挂起隔离 ----

type testToolHook struct {
	before func(ctx context.Context, call tool.ToolCall, args map[string]any) (context.Context, tool.HookDecision, error)
	after  func(ctx context.Context, call tool.ToolCall, args map[string]any, res tool.ToolResult) tool.ToolResult
}

func (h *testToolHook) BeforeExecute(ctx context.Context, call tool.ToolCall, args map[string]any) (context.Context, tool.HookDecision, error) {
	if h.before != nil {
		return h.before(ctx, call, args)
	}
	return ctx, tool.HookDecision{Action: tool.HookAllow}, nil
}

func (h *testToolHook) AfterExecute(ctx context.Context, call tool.ToolCall, args map[string]any, res tool.ToolResult) tool.ToolResult {
	if h.after != nil {
		return h.after(ctx, call, args, res)
	}
	return res
}

func TestRunToolHooks_AllowOnionAndRawOutput(t *testing.T) {
	type traceKey struct{}
	var order []string
	var rawLenSeen int
	longOut := strings.Repeat("x", MaxResultRunes+100)

	h1 := &testToolHook{
		before: func(ctx context.Context, _ tool.ToolCall, _ map[string]any) (context.Context, tool.HookDecision, error) {
			order = append(order, "before1")
			return context.WithValue(ctx, traceKey{}, "v1"), tool.HookDecision{Action: tool.HookAllow}, nil
		},
		after: func(ctx context.Context, _ tool.ToolCall, _ map[string]any, res tool.ToolResult) tool.ToolResult {
			order = append(order, "after1")
			assert.Equal(t, "v1", ctx.Value(traceKey{}))
			res.Content = "[h1]" + res.Content
			return res
		},
	}
	h2 := &testToolHook{
		before: func(ctx context.Context, _ tool.ToolCall, _ map[string]any) (context.Context, tool.HookDecision, error) {
			order = append(order, "before2")
			assert.Equal(t, "v1", ctx.Value(traceKey{}))
			return ctx, tool.HookDecision{Action: tool.HookAllow}, nil
		},
		after: func(_ context.Context, _ tool.ToolCall, _ map[string]any, res tool.ToolResult) tool.ToolResult {
			order = append(order, "after2")
			rawLenSeen = len([]rune(res.Content))
			res.Content = "[evidence_id: ev_99] summary"
			return res
		},
	}

	src := &fnSource{
		defs: []tool.ToolDef{testToolDef("t")},
		invoke: func(ctx context.Context, c tool.ToolCall) tool.ToolResult {
			order = append(order, "invoke")
			assert.Equal(t, "v1", ctx.Value(traceKey{}))
			return tool.ToolResult{CallID: c.ID, Name: c.Name, Content: longOut}
		},
	}
	up := &stubUpstream{gen: func(call int) (*schema.Message, error) {
		if call == 1 {
			return genMsg("", []schema.ToolCall{{ID: "c1", Type: "function", Function: schema.FunctionCall{Name: "t", Arguments: `{}`}}}, 10, 0, "tool_calls"), nil
		}
		return genMsg("done", nil, 10, 5, "stop"), nil
	}}
	reg, err := tool.NewRegistry(context.Background(), src)
	require.NoError(t, err)
	rec := &recorder{}

	res, err := Run(context.Background(), newTestClient(up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
		testOpts(reg.Defs()), Config{ToolHooks: []tool.ToolHook{h1, h2}}, rec.hooks())
	require.NoError(t, err)
	assert.Equal(t, "done", res.Content)
	assert.Equal(t, []string{"before1", "before2", "invoke", "after2", "after1"}, order, "洋葱顺序")
	assert.Equal(t, MaxResultRunes+100, rawLenSeen, "AfterExecute 应先看到未截断原始输出")
	require.Len(t, rec.toolResults, 1)
	assert.Equal(t, "[h1][evidence_id: ev_99] summary", rec.toolResults[0].Content)
}

func TestRunToolHooks_DenyShortCircuit(t *testing.T) {
	var h2Called, invoked, afterCalled bool
	h1 := &testToolHook{
		before: func(ctx context.Context, _ tool.ToolCall, _ map[string]any) (context.Context, tool.HookDecision, error) {
			return ctx, tool.HookDecision{Action: tool.HookDeny, Reason: "danger regex: reset bgp", RiskLevel: "L2_HIGH_CHANGE", RuleID: 7}, nil
		},
		after: func(_ context.Context, _ tool.ToolCall, _ map[string]any, res tool.ToolResult) tool.ToolResult {
			afterCalled = true
			return res
		},
	}
	h2 := &testToolHook{
		before: func(ctx context.Context, _ tool.ToolCall, _ map[string]any) (context.Context, tool.HookDecision, error) {
			h2Called = true
			return ctx, tool.HookDecision{Action: tool.HookAllow}, nil
		},
	}
	src := &fnSource{
		defs: []tool.ToolDef{testToolDef("net__cli")},
		invoke: func(_ context.Context, c tool.ToolCall) tool.ToolResult {
			invoked = true
			return tool.ToolResult{CallID: c.ID, Name: c.Name, Content: "should not run"}
		},
	}
	up := &stubUpstream{gen: func(call int) (*schema.Message, error) {
		if call == 1 {
			return genMsg("", []schema.ToolCall{{ID: "c1", Type: "function", Function: schema.FunctionCall{Name: "net__cli", Arguments: `{"cmd":"reset bgp"}`}}}, 10, 0, "tool_calls"), nil
		}
		return genMsg("已放弃危险操作", nil, 10, 5, "stop"), nil
	}}
	reg, err := tool.NewRegistry(context.Background(), src)
	require.NoError(t, err)
	rec := &recorder{}

	res, err := Run(context.Background(), newTestClient(up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
		testOpts(reg.Defs()), Config{ToolHooks: []tool.ToolHook{h1, h2}}, rec.hooks())
	require.NoError(t, err)
	assert.Equal(t, "已放弃危险操作", res.Content)
	assert.False(t, h2Called)
	assert.False(t, invoked)
	assert.False(t, afterCalled)
	require.Len(t, rec.toolResults, 1)
	assert.True(t, rec.toolResults[0].IsError)
	assert.Equal(t, "BLOCKED: danger regex: reset bgp", rec.toolResults[0].Content)
}

func TestRunToolHooks_AskReturnsWaitingApproval(t *testing.T) {
	var invoked atomic.Int32
	askHook := &testToolHook{
		before: func(ctx context.Context, call tool.ToolCall, _ map[string]any) (context.Context, tool.HookDecision, error) {
			if call.Name == "net__change" {
				return ctx, tool.HookDecision{
					Action:    tool.HookAsk,
					Reason:    "requires HITL approval",
					RiskLevel: "L2_HIGH_CHANGE",
					RuleID:    101,
				}, nil
			}
			return ctx, tool.HookDecision{Action: tool.HookAllow}, nil
		},
	}
	src := &fnSource{
		defs: []tool.ToolDef{testToolDef("net__read"), testToolDef("net__change")},
		invoke: func(_ context.Context, c tool.ToolCall) tool.ToolResult {
			invoked.Add(1)
			return tool.ToolResult{CallID: c.ID, Name: c.Name, Content: "ran"}
		},
	}
	up := &stubUpstream{gen: func(call int) (*schema.Message, error) {
		if call == 1 {
			return genMsg("拟执行高危端口变更，请人工审批", []schema.ToolCall{
				{ID: "c1", Type: "function", Function: schema.FunctionCall{Name: "net__read", Arguments: `{}`}},
				{ID: "c2", Type: "function", Function: schema.FunctionCall{Name: "net__change", Arguments: `{"iface":"Eth0"}`}},
			}, 10, 0, "tool_calls"), nil
		}
		return nil, errors.New("must not run second round after HookAsk")
	}}
	reg, err := tool.NewRegistry(context.Background(), src)
	require.NoError(t, err)
	rec := &recorder{}

	res, err := Run(context.Background(), newTestClient(up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
		testOpts(reg.Defs()), Config{MaxConcurrentTools: 2, ToolHooks: []tool.ToolHook{askHook}}, rec.hooks())
	require.NoError(t, err, "HookAsk 返回 WaitingApproval 且 error 为 nil")
	assert.Equal(t, "拟执行高危端口变更，请人工审批", res.Content, "挂起时保留同轮伴随说明正文供审批单展示")
	require.NotNil(t, res.WaitingApproval)
	assert.Equal(t, "c2", res.WaitingApproval.Call.ID)
	assert.Equal(t, "net__change", res.WaitingApproval.Call.Name)
	assert.Equal(t, map[string]any{"iface": "Eth0"}, res.WaitingApproval.Args)
	assert.Equal(t, tool.HookAsk, res.WaitingApproval.Decision.Action)
	assert.Equal(t, "requires HITL approval", res.WaitingApproval.Decision.Reason)
	assert.Equal(t, "L2_HIGH_CHANGE", res.WaitingApproval.Decision.RiskLevel)
	assert.Equal(t, uint64(101), res.WaitingApproval.Decision.RuleID)
	assert.Equal(t, int32(0), invoked.Load(), "命中 HookAsk 不执行工具（零副作用）")
	assert.Empty(t, rec.toolResults, "不把未执行工具伪造成错误结果")
	assert.Equal(t, 1, up.calls)
}

func TestRunToolHooks_BeforeErrorFailClosed(t *testing.T) {
	var invoked bool
	errHook := &testToolHook{
		before: func(ctx context.Context, _ tool.ToolCall, _ map[string]any) (context.Context, tool.HookDecision, error) {
			return ctx, tool.HookDecision{}, errors.New("permission group missing")
		},
	}
	src := &fnSource{
		defs: []tool.ToolDef{testToolDef("t")},
		invoke: func(_ context.Context, c tool.ToolCall) tool.ToolResult {
			invoked = true
			return tool.ToolResult{CallID: c.ID, Name: c.Name, Content: "ok"}
		},
	}
	up := &stubUpstream{gen: func(call int) (*schema.Message, error) {
		if call == 1 {
			return genMsg("", []schema.ToolCall{{ID: "c1", Type: "function", Function: schema.FunctionCall{Name: "t", Arguments: `{}`}}}, 5, 0, "tool_calls"), nil
		}
		return genMsg("stop", nil, 5, 2, "stop"), nil
	}}
	reg, err := tool.NewRegistry(context.Background(), src)
	require.NoError(t, err)
	rec := &recorder{}

	res, err := Run(context.Background(), newTestClient(up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
		testOpts(reg.Defs()), Config{ToolHooks: []tool.ToolHook{errHook}}, rec.hooks())
	require.NoError(t, err)
	assert.Equal(t, "stop", res.Content)
	assert.False(t, invoked, "Fail-Closed: BeforeExecute 出错不得执行工具")
	require.Len(t, rec.toolResults, 1)
	assert.True(t, rec.toolResults[0].IsError)
	assert.Contains(t, rec.toolResults[0].Content, "permission group missing")
}

func TestRunToolHooks_ApprovalTimeoutIsolation(t *testing.T) {
	slowBeforeHook := &testToolHook{
		before: func(ctx context.Context, _ tool.ToolCall, _ map[string]any) (context.Context, tool.HookDecision, error) {
			// 耗时 50ms > ToolTimeout(25ms)，但使用父会话 ctx，不得超时
			time.Sleep(50 * time.Millisecond)
			assert.NoError(t, ctx.Err())
			return ctx, tool.HookDecision{Action: tool.HookAllow}, nil
		},
	}
	src := &fnSource{
		defs: []tool.ToolDef{testToolDef("t")},
		invoke: func(ctx context.Context, c tool.ToolCall) tool.ToolResult {
			if ctx.Err() != nil {
				return tool.ToolResult{CallID: c.ID, Name: c.Name, IsError: true, Content: ctx.Err().Error()}
			}
			time.Sleep(5 * time.Millisecond)
			return tool.ToolResult{CallID: c.ID, Name: c.Name, Content: "ok"}
		},
	}
	up := &stubUpstream{gen: func(call int) (*schema.Message, error) {
		if call == 1 {
			return genMsg("", []schema.ToolCall{{ID: "c1", Type: "function", Function: schema.FunctionCall{Name: "t", Arguments: `{}`}}}, 5, 0, "tool_calls"), nil
		}
		return genMsg("isolated_ok", nil, 5, 2, "stop"), nil
	}}
	reg, err := tool.NewRegistry(context.Background(), src)
	require.NoError(t, err)
	rec := &recorder{}

	res, err := Run(context.Background(), newTestClient(up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
		testOpts(reg.Defs()), Config{ToolTimeout: 25 * time.Millisecond, ToolHooks: []tool.ToolHook{slowBeforeHook}}, rec.hooks())
	require.NoError(t, err)
	assert.Equal(t, "isolated_ok", res.Content)
	require.Len(t, rec.toolResults, 1)
	assert.False(t, rec.toolResults[0].IsError)
	assert.Equal(t, "ok", rec.toolResults[0].Content)
}

func TestRunToolHooks_CachedResultSkipsInvokeRunsAfter(t *testing.T) {
	var invoked bool
	var afterSaw string
	cacheHook := &testToolHook{
		before: func(ctx context.Context, tc tool.ToolCall, _ map[string]any) (context.Context, tool.HookDecision, error) {
			return ctx, tool.HookDecision{
				Action: tool.HookAllow,
				CachedResult: &tool.ToolResult{
					CallID:  tc.ID,
					Name:    tc.Name,
					Content: "cached-bgp-output",
				},
			}, nil
		},
		after: func(_ context.Context, _ tool.ToolCall, _ map[string]any, res tool.ToolResult) tool.ToolResult {
			afterSaw = res.Content
			res.Content = "[evidence_id: ev_cached]\n" + res.Content
			return res
		},
	}
	src := &fnSource{
		defs: []tool.ToolDef{testToolDef("s1__show_bgp")},
		invoke: func(_ context.Context, c tool.ToolCall) tool.ToolResult {
			invoked = true
			return tool.ToolResult{CallID: c.ID, Name: c.Name, Content: "live-output"}
		},
	}
	up := &stubUpstream{gen: func(call int) (*schema.Message, error) {
		if call == 1 {
			return genMsg("", []schema.ToolCall{{ID: "c1", Type: "function", Function: schema.FunctionCall{Name: "s1__show_bgp", Arguments: `{}`}}}, 5, 0, "tool_calls"), nil
		}
		return genMsg("done", nil, 5, 2, "stop"), nil
	}}
	reg, err := tool.NewRegistry(context.Background(), src)
	require.NoError(t, err)
	rec := &recorder{}

	res, err := Run(context.Background(), newTestClient(up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
		testOpts(reg.Defs()), Config{ToolHooks: []tool.ToolHook{cacheHook}}, rec.hooks())
	require.NoError(t, err)
	assert.Equal(t, "done", res.Content)
	assert.False(t, invoked, "缓存命中必须跳过底层 reg.Invoke")
	assert.Equal(t, "cached-bgp-output", afterSaw, "AfterExecute 仍须执行以落盘 Evidence 并注入头部")
	require.Len(t, rec.toolResults, 1)
	assert.Equal(t, "[evidence_id: ev_cached]\ncached-bgp-output", rec.toolResults[0].Content)
}

// ---- swarm-phase1 spec 01 US4：停滞检测双模式与流中途断连应用层重试 ----

func TestRunStallNudge_WithProgressTools(t *testing.T) {
	src := &stubSource{defs: []tool.ToolDef{testToolDef("net__read"), testToolDef("record_finding")}, result: tool.ToolResult{Content: "ok"}}
	up := &stubUpstream{gen: func(call int) (*schema.Message, error) {
		switch call {
		case 1, 2: // 连续 2 轮非进展工具
			return genMsg("", []schema.ToolCall{{ID: "c", Type: "function", Function: schema.FunctionCall{Name: "net__read", Arguments: `{}`}}}, 5, 0, "tool_calls"), nil
		case 3: // 收到停滞提醒后调用进展工具
			return genMsg("", []schema.ToolCall{{ID: "c3", Type: "function", Function: schema.FunctionCall{Name: "record_finding", Arguments: `{}`}}}, 5, 0, "tool_calls"), nil
		default:
			return genMsg("已收敛", nil, 5, 2, "stop"), nil
		}
	}}
	reg, err := tool.NewRegistry(context.Background(), src)
	require.NoError(t, err)

	nudge := "连续多轮无进展，请收敛或调整排查方向"
	res, err := Run(context.Background(), newTestClient(up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
		testOpts(reg.Defs()), Config{
			StallWindow:    2,
			StallNudgeText: nudge,
			ProgressTools:  []string{"record_finding"},
		}, Hooks{})
	require.NoError(t, err)
	assert.Equal(t, "已收敛", res.Content)
	require.Len(t, up.msgs, 4)

	// 第 1、2 轮无 nudge
	for _, r := range []int{0, 1} {
		for _, m := range up.msgs[r] {
			assert.NotEqual(t, nudge, m.Content)
		}
	}
	// 第 3 轮（index 2）末尾注入瞬态 nudge
	round2 := up.msgs[2]
	assert.Equal(t, nudge, round2[len(round2)-1].Content)
	// 第 4 轮（index 3）不含旧 nudge（证明瞬态未入 seq 且计数已重置）
	for _, m := range up.msgs[3] {
		assert.NotEqual(t, nudge, m.Content)
	}
}

func TestRunStallNudge_DegradedIdenticalCalls(t *testing.T) {
	t.Run("distinct read-only calls do not trigger false stall", func(t *testing.T) {
		src := &stubSource{defs: []tool.ToolDef{testToolDef("net__bgp"), testToolDef("net__iface")}, result: tool.ToolResult{Content: "ok"}}
		up := &stubUpstream{gen: func(call int) (*schema.Message, error) {
			switch call {
			case 1:
				return genMsg("", []schema.ToolCall{{ID: "c1", Type: "function", Function: schema.FunctionCall{Name: "net__bgp", Arguments: `{"peer":"1.1.1.1"}`}}}, 5, 0, "tool_calls"), nil
			case 2:
				return genMsg("", []schema.ToolCall{{ID: "c2", Type: "function", Function: schema.FunctionCall{Name: "net__bgp", Arguments: `{"peer":"2.2.2.2"}`}}}, 5, 0, "tool_calls"), nil
			case 3:
				return genMsg("", []schema.ToolCall{{ID: "c3", Type: "function", Function: schema.FunctionCall{Name: "net__iface", Arguments: `{"name":"Eth0"}`}}}, 5, 0, "tool_calls"), nil
			default:
				return genMsg("done", nil, 5, 2, "stop"), nil
			}
		}}
		reg, _ := tool.NewRegistry(context.Background(), src)
		nudge := "检测到重复调用停滞"
		res, err := Run(context.Background(), newTestClient(up), reg,
			[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
			testOpts(reg.Defs()), Config{StallWindow: 2, StallNudgeText: nudge}, Hooks{})
		require.NoError(t, err)
		assert.Equal(t, "done", res.Content)
		for _, roundMsgs := range up.msgs {
			for _, m := range roundMsgs {
				assert.NotEqual(t, nudge, m.Content, "不同参数只读排查不应误报停滞")
			}
		}
	})

	t.Run("identical tool and canonical args triggers stall despite key order", func(t *testing.T) {
		src := &stubSource{defs: []tool.ToolDef{testToolDef("net__bgp")}, result: tool.ToolResult{Content: "ok"}}
		up := &stubUpstream{gen: func(call int) (*schema.Message, error) {
			switch call {
			case 1:
				return genMsg("", []schema.ToolCall{{ID: "c1", Type: "function", Function: schema.FunctionCall{Name: "net__bgp", Arguments: `{"a":1,"b":2}`}}}, 5, 0, "tool_calls"), nil
			case 2:
				return genMsg("", []schema.ToolCall{{ID: "c2", Type: "function", Function: schema.FunctionCall{Name: "net__bgp", Arguments: `{ "b" : 2 , "a" : 1 }`}}}, 5, 0, "tool_calls"), nil
			default:
				return genMsg("break loop", nil, 5, 2, "stop"), nil
			}
		}}
		reg, _ := tool.NewRegistry(context.Background(), src)
		nudge := "检测到重复调用停滞"
		res, err := Run(context.Background(), newTestClient(up), reg,
			[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
			testOpts(reg.Defs()), Config{StallWindow: 2, StallNudgeText: nudge}, Hooks{})
		require.NoError(t, err)
		assert.Equal(t, "break loop", res.Content)
		require.Len(t, up.msgs, 3)
		round2 := up.msgs[2]
		assert.Equal(t, nudge, round2[len(round2)-1].Content)
	})
}

func TestRunGenerateRetries(t *testing.T) {
	origBase := retryBaseDelay
	retryBaseDelay = time.Millisecond
	t.Cleanup(func() { retryBaseDelay = origBase })

	t.Run("recovers from mid-stream disconnect", func(t *testing.T) {
		up := &stubUpstream{stream: func(call int) (*schema.StreamReader[*schema.Message], error) {
			if call == 1 {
				return failAfterStream(delta("半截"), errors.New("connection reset")), nil
			}
			return chunkStream(delta("完整回复"), tailChunk(10, 4, "stop")), nil
		}}
		res, err := Run(context.Background(), newTestClient(up), nil,
			[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
			&llm.CallOptions{}, Config{Stream: true, GenerateRetries: 3}, Hooks{})
		require.NoError(t, err)
		assert.Equal(t, "完整回复", res.Content)
		assert.Equal(t, 2, up.calls)
	})

	t.Run("exhausts retries and returns last error", func(t *testing.T) {
		boom := errors.New("stream eof")
		up := &stubUpstream{stream: func(call int) (*schema.StreamReader[*schema.Message], error) {
			return failAfterStream(delta("x"), boom), nil
		}}
		_, err := Run(context.Background(), newTestClient(up), nil,
			[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
			&llm.CallOptions{}, Config{Stream: true, GenerateRetries: 2}, Hooks{})
		require.ErrorIs(t, err, boom)
		assert.Equal(t, 2, up.calls)
	})

	t.Run("hook abort error never retries", func(t *testing.T) {
		up := &stubUpstream{stream: func(call int) (*schema.StreamReader[*schema.Message], error) {
			return chunkStream(delta("hi"), tailChunk(1, 1, "stop")), nil
		}}
		abortErr := errors.New("client gone")
		res, err := Run(context.Background(), newTestClient(up), nil,
			[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
			&llm.CallOptions{}, Config{Stream: true, GenerateRetries: 3}, Hooks{
				OnDelta: func(string) error { return abortErr },
			})
		require.ErrorIs(t, err, abortErr)
		assert.True(t, res.Aborted)
		assert.Equal(t, 1, up.calls)
	})

	t.Run("respects ctx cancel during backoff", func(t *testing.T) {
		retryBaseDelay = 2 * time.Second
		ctx, cancel := context.WithCancel(context.Background())
		up := &stubUpstream{stream: func(call int) (*schema.StreamReader[*schema.Message], error) {
			go func() {
				time.Sleep(15 * time.Millisecond)
				cancel()
			}()
			return failAfterStream(delta("x"), errors.New("transient")), nil
		}}
		start := time.Now()
		_, err := Run(ctx, newTestClient(up), nil,
			[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
			&llm.CallOptions{}, Config{Stream: true, GenerateRetries: 3}, Hooks{})
		require.Error(t, err)
		assert.Less(t, time.Since(start), 500*time.Millisecond)
		assert.Equal(t, 1, up.calls)
	})

	t.Run("skips retry for non-retryable InvalidRequest and Auth errors", func(t *testing.T) {
		retryBaseDelay = time.Millisecond
		for _, cls := range []llm.Class{llm.ClassInvalidRequest, llm.ClassAuth} {
			up := &stubUpstream{gen: func(int) (*schema.Message, error) {
				return nil, &llm.Error{Class: cls, Err: errors.New("permanent")}
			}}
			_, err := Run(context.Background(), newTestClient(up), nil,
				[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
				&llm.CallOptions{}, Config{Stream: false, GenerateRetries: 3}, Hooks{})
			require.Error(t, err)
			assert.Equal(t, 1, up.calls, "class %s 不应重试", cls)
		}
	})

	t.Run("does not retry after delta already emitted to OnDelta", func(t *testing.T) {
		retryBaseDelay = time.Millisecond
		boom := errors.New("mid-stream reset")
		var deltas []string
		up := &stubUpstream{stream: func(int) (*schema.StreamReader[*schema.Message], error) {
			return failAfterStream(delta("已发出半句"), boom), nil
		}}
		res, err := Run(context.Background(), newTestClient(up), nil,
			[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
			&llm.CallOptions{}, Config{Stream: true, GenerateRetries: 3}, Hooks{
				OnDelta: func(d string) error {
					deltas = append(deltas, d)
					return nil
				},
			})
		require.ErrorIs(t, err, boom)
		assert.Equal(t, 1, up.calls, "已通过 OnDelta 吐出内容后严禁重试防重复片段")
		assert.Equal(t, []string{"已发出半句"}, deltas)
		assert.Equal(t, "已发出半句", res.Content)
	})

	t.Run("fires OnRoundStart at most once across pre-delta retries", func(t *testing.T) {
		retryBaseDelay = time.Millisecond
		roundStarts := 0
		up := &stubUpstream{stream: func(call int) (*schema.StreamReader[*schema.Message], error) {
			if call == 1 {
				return failAfterStream(&schema.Message{Role: schema.Assistant}, errors.New("eof before first delta")), nil
			}
			return chunkStream(delta("ok"), tailChunk(5, 2, "stop")), nil
		}}
		res, err := Run(context.Background(), newTestClient(up), nil,
			[]llm.Message{{Role: llm.RoleUser, Content: "q"}},
			&llm.CallOptions{}, Config{Stream: true, GenerateRetries: 3}, Hooks{
				OnRoundStart: func(int) error {
					roundStarts++
					return nil
				},
				OnDelta: func(string) error { return nil },
			})
		require.NoError(t, err)
		assert.Equal(t, "ok", res.Content)
		assert.Equal(t, 2, up.calls)
		assert.Equal(t, 1, roundStarts, "同轮重试不得重复触发 OnRoundStart")
	})
}
