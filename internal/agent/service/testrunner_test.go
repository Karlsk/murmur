package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	agentapi "github.com/Karlsk/murmur/internal/agent/api"
	guardrailapi "github.com/Karlsk/murmur/internal/guardrail/api"
	mcpapi "github.com/Karlsk/murmur/internal/mcp/api"
	"github.com/Karlsk/murmur/internal/platform/authctx"
	"github.com/Karlsk/murmur/internal/platform/errs"
	"github.com/Karlsk/murmur/internal/platform/llm"
	"github.com/Karlsk/murmur/internal/platform/logging"
	"github.com/Karlsk/murmur/internal/platform/tool"
	providerapi "github.com/Karlsk/murmur/internal/provider/api"
	skillsapi "github.com/Karlsk/murmur/internal/skills/api"
)

type fakeGenStreamer struct {
	mu    sync.Mutex
	calls int
	msgs  [][]*schema.Message
	opts  []*llm.CallOptions
	gen   func(ctx context.Context, call int) (*schema.Message, error)
}

func (f *fakeGenStreamer) Stream(context.Context, []*schema.Message, *llm.CallOptions) (*schema.StreamReader[*schema.Message], error) {
	return nil, errors.New("not implemented")
}

func (f *fakeGenStreamer) Generate(ctx context.Context, msgs []*schema.Message, opts *llm.CallOptions) (*schema.Message, error) {
	f.mu.Lock()
	f.calls++
	call := f.calls
	f.msgs = append(f.msgs, msgs)
	f.opts = append(f.opts, opts)
	f.mu.Unlock()
	return f.gen(ctx, call)
}

type fakeClientFactory struct {
	client *llm.Client
	err    error
}

func (f *fakeClientFactory) Client(_ string, _ llm.UpstreamOptions) (*llm.Client, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.client, nil
}

type fakeExecWriter struct {
	mu   sync.Mutex
	rows []*logging.Execution
	err  error
}

func (w *fakeExecWriter) Create(_ context.Context, e *logging.Execution) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != nil {
		return w.err
	}
	cp := *e
	w.rows = append(w.rows, &cp)
	return nil
}

type staticToolSource struct {
	defs   []tool.ToolDef
	invoke func(ctx context.Context, call tool.ToolCall) tool.ToolResult
}

func (s *staticToolSource) Tools(context.Context) ([]tool.ToolDef, error) { return s.defs, nil }
func (s *staticToolSource) Invoke(ctx context.Context, call tool.ToolCall) tool.ToolResult {
	return s.invoke(ctx, call)
}

type fakeSkillResolver struct {
	gotIDs    []uint64
	summaries []skillsapi.SkillSummarySchema
	src       tool.Source
	err       error
}

func (r *fakeSkillResolver) ResolveForAgent(_ context.Context, skillIDs []uint64) ([]skillsapi.SkillSummarySchema, tool.Source, error) {
	r.gotIDs = append([]uint64(nil), skillIDs...)
	return r.summaries, r.src, r.err
}

type recordingHook struct {
	mu     sync.Mutex
	before []string
	after  []string
	deny   map[string]string
}

func (h *recordingHook) BeforeExecute(ctx context.Context, call tool.ToolCall, _ map[string]any) (context.Context, tool.HookDecision, error) {
	h.mu.Lock()
	h.before = append(h.before, call.Name)
	reason, blocked := h.deny[call.Name]
	h.mu.Unlock()
	if blocked {
		return ctx, tool.HookDecision{Action: tool.HookDeny, Reason: reason}, nil
	}
	return ctx, tool.HookDecision{Action: tool.HookAllow}, nil
}

func (h *recordingHook) AfterExecute(_ context.Context, call tool.ToolCall, _ map[string]any, res tool.ToolResult) tool.ToolResult {
	h.mu.Lock()
	h.after = append(h.after, call.Name)
	h.mu.Unlock()
	return res
}

func fastLLMProfile() llm.Profile {
	p := llm.DefaultProfile()
	p.MaxRetries = 0
	p.TTFT, p.Idle, p.Overall = 500*time.Millisecond, 500*time.Millisecond, 2*time.Second
	p.AcquireTimeout, p.BackoffBase, p.BackoffCap = 100*time.Millisecond, time.Millisecond, 5*time.Millisecond
	p.BreakerAfter, p.BreakerCooldown = 10, 100*time.Millisecond
	return p
}

func TestTestRun_MultiRoundWithToolsSkillsAndTrace(t *testing.T) {
	agent := sampleAgent(7)
	agent.Name = "BGP 路由专家"
	agent.SystemPrompt = "你是网络排障专家"
	agent.MaxRounds = 6

	var savedTrace *AgentTestTrace
	st := &stubStore{
		getByID:        func(context.Context, uint64) (*Agent, error) { return agent, nil },
		listTools:      func(context.Context, uint64) ([]uint64, error) { return []uint64{10}, nil },
		listMCPServers: func(context.Context, uint64) ([]uint64, error) { return []uint64{3}, nil },
		listSkills:     func(context.Context, uint64) ([]uint64, error) { return []uint64{20}, nil },
		createTestTrace: func(_ context.Context, tr *AgentTestTrace) error {
			tr.ID = 501
			cp := *tr
			savedTrace = &cp
			return nil
		},
	}

	var gotSourceReq mcpapi.ToolSourceReq
	mcpStub := &stubMCPClient{
		toolSourceFor: func(req mcpapi.ToolSourceReq) tool.Source {
			gotSourceReq = req
			return &staticToolSource{
				defs: []tool.ToolDef{{
					Name:        "s3__show_bgp",
					Description: "查看 BGP 邻居状态",
					InputSchema: json.RawMessage(`{"type":"object"}`),
				}},
				invoke: func(_ context.Context, call tool.ToolCall) tool.ToolResult {
					return tool.ToolResult{CallID: call.ID, Name: call.Name, Content: "Neighbor 10.0.0.1 Established"}
				},
			}
		},
	}

	skillStub := &fakeSkillResolver{
		summaries: []skillsapi.SkillSummarySchema{{Name: "bgp-flap-sop", Description: "BGP 震荡排查手册"}},
		src: &staticToolSource{
			defs: []tool.ToolDef{{
				Name:        "use_skill",
				Description: "按名称加载技能全文",
				InputSchema: json.RawMessage(`{"type":"object"}`),
			}},
			invoke: func(_ context.Context, call tool.ToolCall) tool.ToolResult {
				return tool.ToolResult{CallID: call.ID, Name: call.Name, Content: "# BGP SOP\nStep 1: check hold timer"}
			},
		},
	}

	models := &stubModels{
		resolveLLMConfig: func(_ context.Context, req providerapi.ResolveLLMConfigReq) (*providerapi.LLMConfig, error) {
			assert.Equal(t, uint64(5), req.ModelID)
			return &providerapi.LLMConfig{ProviderName: "openai", Kind: "openai", ModelID: "gpt-4o", APIKey: "sk-test"}, nil
		},
	}

	streamer := &fakeGenStreamer{
		gen: func(_ context.Context, call int) (*schema.Message, error) {
			if call == 1 {
				return &schema.Message{
					Role: schema.Assistant,
					ToolCalls: []schema.ToolCall{
						{ID: "c1", Function: schema.FunctionCall{Name: "use_skill", Arguments: `{"skill_name":"bgp-flap-sop"}`}},
						{ID: "c2", Function: schema.FunctionCall{Name: "s3__show_bgp", Arguments: `{}`}},
					},
					ResponseMeta: &schema.ResponseMeta{
						FinishReason: "tool_calls",
						Usage:        &schema.TokenUsage{PromptTokens: 100, CompletionTokens: 30},
					},
				}, nil
			}
			return &schema.Message{
				Role:    schema.Assistant,
				Content: "BGP 邻居 10.0.0.1 已处于 Established 状态。",
				ResponseMeta: &schema.ResponseMeta{
					FinishReason: "stop",
					Usage:        &schema.TokenUsage{PromptTokens: 180, CompletionTokens: 40},
				},
			}, nil
		},
	}

	execRec := &fakeExecWriter{}
	hook := &recordingHook{}
	svc := New(st, models, mcpStub, &stubCache{},
		WithSkills(skillStub),
		WithLLMClients(&fakeClientFactory{client: llm.NewClient("openai", fastLLMProfile(), streamer)}),
		WithExecutions(execRec),
		WithToolHooks(hook),
	)

	ctx := authctx.WithUser(context.Background(), &authctx.User{ID: 1, Username: "ops-alice"})
	res, err := svc.TestRun(ctx, agentapi.TestAgentReq{AgentID: 7, Prompt: "请排查 BGP 邻居"})
	require.NoError(t, err)

	assert.Equal(t, "501", res.TraceID)
	assert.Equal(t, "succeeded", res.Status)
	assert.Equal(t, "gpt-4o", res.ModelName)
	assert.Equal(t, 2, res.Rounds)
	assert.Contains(t, res.Output, "Established")
	assert.Empty(t, res.ErrorMsg)

	// 验证 MCP 并集入参与 Skill 渐进披露注入系统提示词
	assert.Equal(t, mcpapi.ToolSourceReq{ToolIDs: []uint64{10}, ServerIDs: []uint64{3}}, gotSourceReq)
	assert.Equal(t, []uint64{20}, skillStub.gotIDs)
	require.GreaterOrEqual(t, len(streamer.msgs), 1)
	assert.True(t, strings.Contains(streamer.msgs[0][0].Content, "bgp-flap-sop"), "系统提示词须追加技能目录")

	// 验证预留的 ToolHooks 透传给 reactloop
	assert.ElementsMatch(t, []string{"use_skill", "s3__show_bgp"}, hook.before)
	assert.ElementsMatch(t, []string{"use_skill", "s3__show_bgp"}, hook.after)

	// 验证 Trace 落盘（含 llm_call / tool_call / tool_result 顺序事件与 created_by）
	require.NotNil(t, savedTrace)
	assert.Equal(t, "ops-alice", savedTrace.CreatedBy)
	assert.Equal(t, "succeeded", savedTrace.Status)
	assert.Len(t, res.Events, 6, "2 次 llm_call + 2 次 tool_call + 2 次 tool_result")
	for i, ev := range res.Events {
		assert.Equal(t, i+1, ev.Seq)
	}

	// 验证 executions 记录且 ConversationID=nil（严格隔离，绝不污染会话）
	require.Len(t, execRec.rows, 2)
	assert.Nil(t, execRec.rows[0].ConversationID)
	assert.Equal(t, int64(130), execRec.rows[0].TotalTokens)
}

func TestTestRun_ModelFailureStillPersistsFailedTrace(t *testing.T) {
	var savedTrace *AgentTestTrace
	st := &stubStore{
		getByID: func(context.Context, uint64) (*Agent, error) { return sampleAgent(7), nil },
		createTestTrace: func(_ context.Context, tr *AgentTestTrace) error {
			tr.ID = 602
			cp := *tr
			savedTrace = &cp
			return nil
		},
	}
	models := &stubModels{
		resolveLLMConfig: func(context.Context, providerapi.ResolveLLMConfigReq) (*providerapi.LLMConfig, error) {
			return &providerapi.LLMConfig{ProviderName: "openai", Kind: "openai", ModelID: "gpt-4o", APIKey: "sk-test"}, nil
		},
	}
	streamer := &fakeGenStreamer{
		gen: func(context.Context, int) (*schema.Message, error) {
			return nil, errors.New("upstream 502 bad gateway")
		},
	}

	svc := New(st, models, okTools(), &stubCache{},
		WithLLMClients(&fakeClientFactory{client: llm.NewClient("openai", fastLLMProfile(), streamer)}),
	)

	res, err := svc.TestRun(context.Background(), agentapi.TestAgentReq{AgentID: 7, Prompt: "ping"})
	require.NoError(t, err)
	assert.Equal(t, "602", res.TraceID)
	assert.Equal(t, "failed", res.Status)
	assert.Contains(t, res.ErrorMsg, "502")
	require.NotNil(t, savedTrace)
	assert.Equal(t, "failed", savedTrace.Status)
	assert.NotEmpty(t, savedTrace.Events)
}

func TestTestRun_TraceSaveFailureDoesNotMaskResult(t *testing.T) {
	st := &stubStore{
		getByID:         func(context.Context, uint64) (*Agent, error) { return sampleAgent(7), nil },
		createTestTrace: func(context.Context, *AgentTestTrace) error { return errors.New("disk full") },
	}
	models := &stubModels{
		resolveLLMConfig: func(context.Context, providerapi.ResolveLLMConfigReq) (*providerapi.LLMConfig, error) {
			return &providerapi.LLMConfig{ProviderName: "openai", Kind: "openai", ModelID: "gpt-4o", APIKey: "sk-test"}, nil
		},
	}
	streamer := &fakeGenStreamer{
		gen: func(context.Context, int) (*schema.Message, error) {
			return &schema.Message{Role: schema.Assistant, Content: "ok"}, nil
		},
	}

	svc := New(st, models, okTools(), &stubCache{},
		WithLLMClients(&fakeClientFactory{client: llm.NewClient("openai", fastLLMProfile(), streamer)}),
	)

	res, err := svc.TestRun(context.Background(), agentapi.TestAgentReq{AgentID: 7, Prompt: "hello"})
	require.NoError(t, err)
	assert.Equal(t, "succeeded", res.Status)
	assert.Equal(t, "ok", res.Output)
	assert.Equal(t, "", res.TraceID)
}

func TestTestTraces_ListCursorAndGetOwnership(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	t.Run("ListTestTraces 游标分页与非法游标 400", func(t *testing.T) {
		st := &stubStore{
			getByID: func(context.Context, uint64) (*Agent, error) { return sampleAgent(1), nil },
			listTestTraces: func(_ context.Context, agentID uint64, beforeCreatedAt time.Time, beforeID uint64, limit int) ([]AgentTestTrace, error) {
				assert.Equal(t, uint64(1), agentID)
				assert.Equal(t, 3, limit, "FetchN = Limit+1")
				tr1 := AgentTestTrace{AgentID: 1, AgentName: "a", Status: "succeeded", Prompt: "p1", ModelName: "gpt-4o"}
				tr1.ID, tr1.CreatedAt = 10, now
				tr2 := AgentTestTrace{AgentID: 1, AgentName: "a", Status: "succeeded", Prompt: "p2", ModelName: "gpt-4o"}
				tr2.ID, tr2.CreatedAt = 9, now.Add(-time.Minute)
				tr3 := AgentTestTrace{AgentID: 1, AgentName: "a", Status: "failed", Prompt: "p3", ModelName: "gpt-4o"}
				tr3.ID, tr3.CreatedAt = 8, now.Add(-2*time.Minute)
				return []AgentTestTrace{tr1, tr2, tr3}, nil
			},
		}
		svc := New(st, okModels(), okTools(), &stubCache{})

		res, err := svc.ListTestTraces(context.Background(), agentapi.ListTestTracesReq{AgentID: 1, Limit: 2})
		require.NoError(t, err)
		assert.Len(t, res.Items, 2)
		assert.True(t, res.HasMore)
		assert.NotEmpty(t, res.NextCursor)

		_, err = svc.ListTestTraces(context.Background(), agentapi.ListTestTracesReq{AgentID: 1, Cursor: "%%%bad%%%"})
		assert.ErrorIs(t, err, errs.ErrValidationFailed)
	})

	t.Run("GetTestTrace 返回详情；跨 Agent 或不存在返 ErrTestTraceNotFound", func(t *testing.T) {
		st := &stubStore{
			getTestTrace: func(_ context.Context, agentID, traceID uint64) (*AgentTestTrace, error) {
				if agentID == 1 && traceID == 10 {
					tr := &AgentTestTrace{
						AgentID: 1, AgentName: "a", Status: "succeeded", Prompt: "p1",
						Events: []agentapi.TraceEventSchema{{Seq: 1, Type: "llm_call", Round: 1, Status: "succeeded"}},
					}
					tr.ID, tr.CreatedAt = 10, now
					return tr, nil
				}
				return nil, gorm.ErrRecordNotFound
			},
		}
		svc := New(st, okModels(), okTools(), &stubCache{})

		detail, err := svc.GetTestTrace(context.Background(), agentapi.GetTestTraceReq{AgentID: 1, TraceID: 10})
		require.NoError(t, err)
		assert.Equal(t, "10", detail.ID)
		assert.Len(t, detail.Events, 1)

		_, err = svc.GetTestTrace(context.Background(), agentapi.GetTestTraceReq{AgentID: 2, TraceID: 10})
		assert.ErrorIs(t, err, agentapi.ErrTestTraceNotFound)
	})
}

type fakeGuardrailBuilder struct {
	gotScope guardrailapi.HookScope
	hook     tool.ToolHook
}

func (b *fakeGuardrailBuilder) BuildToolHook(scope guardrailapi.HookScope) tool.ToolHook {
	b.gotScope = scope
	return b.hook
}

func TestTestRun_WithGuardrailHookBlocksDeniedTool(t *testing.T) {
	pgID := uint64(12)
	agent := sampleAgent(7)
	agent.PermissionGroupID = &pgID

	st := &stubStore{
		getByID:   func(context.Context, uint64) (*Agent, error) { return agent, nil },
		listTools: func(context.Context, uint64) ([]uint64, error) { return []uint64{10}, nil },
	}
	var invoked bool
	mcpStub := &stubMCPClient{
		toolSourceFor: func(mcpapi.ToolSourceReq) tool.Source {
			return &staticToolSource{
				defs: []tool.ToolDef{{Name: "s1__reset_bgp", Description: "reset", InputSchema: json.RawMessage(`{"type":"object"}`)}},
				invoke: func(_ context.Context, call tool.ToolCall) tool.ToolResult {
					invoked = true
					return tool.ToolResult{CallID: call.ID, Name: call.Name, Content: "executed"}
				},
			}
		},
	}
	models := &stubModels{
		resolveLLMConfig: func(context.Context, providerapi.ResolveLLMConfigReq) (*providerapi.LLMConfig, error) {
			return &providerapi.LLMConfig{ProviderName: "openai", Kind: "openai", ModelID: "gpt-4o", APIKey: "sk-test"}, nil
		},
	}
	streamer := &fakeGenStreamer{
		gen: func(_ context.Context, call int) (*schema.Message, error) {
			if call == 1 {
				return &schema.Message{
					Role:      schema.Assistant,
					ToolCalls: []schema.ToolCall{{ID: "c1", Function: schema.FunctionCall{Name: "s1__reset_bgp", Arguments: `{}`}}},
				}, nil
			}
			return &schema.Message{Role: schema.Assistant, Content: "该操作已被安全护栏拒绝"}, nil
		},
	}
	gb := &fakeGuardrailBuilder{
		hook: &recordingHook{deny: map[string]string{"s1__reset_bgp": "STRICT_READ_ONLY 模式下禁止非只读工具"}},
	}

	svc := New(st, models, mcpStub, &stubCache{},
		WithGuardrail(gb),
		WithLLMClients(&fakeClientFactory{client: llm.NewClient("openai", fastLLMProfile(), streamer)}),
	)

	res, err := svc.TestRun(context.Background(), agentapi.TestAgentReq{AgentID: 7, Prompt: "重置 BGP"})
	require.NoError(t, err)
	assert.False(t, invoked, "GuardrailHook 拒绝后不得执行底层工具")
	require.NotNil(t, gb.gotScope.PermissionGroupID)
	assert.Equal(t, uint64(12), *gb.gotScope.PermissionGroupID)
	require.NotNil(t, gb.gotScope.ProducerAgentID)
	assert.Equal(t, uint64(7), *gb.gotScope.ProducerAgentID)
	assert.Equal(t, "succeeded", res.Status)
}

func TestTestRun_Round2DurationExcludesToolLatency(t *testing.T) {
	agent := sampleAgent(7)
	agent.MaxRounds = 4

	st := &stubStore{
		getByID:        func(context.Context, uint64) (*Agent, error) { return agent, nil },
		listMCPServers: func(context.Context, uint64) ([]uint64, error) { return []uint64{1}, nil },
		createTestTrace: func(_ context.Context, tr *AgentTestTrace) error {
			tr.ID = 701
			return nil
		},
	}
	mcpStub := &stubMCPClient{
		toolSourceFor: func(mcpapi.ToolSourceReq) tool.Source {
			return &staticToolSource{
				defs: []tool.ToolDef{{Name: "s1__slow_tool", InputSchema: json.RawMessage(`{"type":"object"}`)}},
				invoke: func(_ context.Context, call tool.ToolCall) tool.ToolResult {
					time.Sleep(80 * time.Millisecond)
					return tool.ToolResult{CallID: call.ID, Name: call.Name, Content: "done"}
				},
			}
		},
	}
	models := &stubModels{
		resolveLLMConfig: func(context.Context, providerapi.ResolveLLMConfigReq) (*providerapi.LLMConfig, error) {
			return &providerapi.LLMConfig{ProviderName: "openai", Kind: "openai", ModelID: "gpt-4o", APIKey: "sk-test"}, nil
		},
	}
	streamer := &fakeGenStreamer{
		gen: func(_ context.Context, call int) (*schema.Message, error) {
			if call == 1 {
				return &schema.Message{
					Role:      schema.Assistant,
					ToolCalls: []schema.ToolCall{{ID: "c1", Function: schema.FunctionCall{Name: "s1__slow_tool", Arguments: `{}`}}},
				}, nil
			}
			return &schema.Message{Role: schema.Assistant, Content: "fast final answer"}, nil
		},
	}
	execRec := &fakeExecWriter{}
	svc := New(st, models, mcpStub, &stubCache{},
		WithLLMClients(&fakeClientFactory{client: llm.NewClient("openai", fastLLMProfile(), streamer)}),
		WithExecutions(execRec),
	)

	res, err := svc.TestRun(context.Background(), agentapi.TestAgentReq{AgentID: 7, Prompt: "run slow tool"})
	require.NoError(t, err)
	assert.Equal(t, "succeeded", res.Status)

	var round2LLMDur, toolDur int
	for _, ev := range res.Events {
		if ev.Type == "tool_result" {
			toolDur = ev.DurationMs
		}
		if ev.Type == "llm_call" && ev.Round == 2 {
			round2LLMDur = ev.DurationMs
		}
	}
	assert.GreaterOrEqual(t, toolDur, 70, "工具耗时应反映真实 80ms 休眠")
	assert.Less(t, round2LLMDur, 60, "第 2 轮 llm_call 耗时不得混入第 1 轮工具执行耗时")
	require.Len(t, execRec.rows, 2)
	assert.Less(t, int(execRec.rows[1].DurationMs), 60, "第 2 轮 execution 耗时不得混入工具耗时")
}

func TestTestRun_CancelledContextStillPersistsTrace(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	agent := sampleAgent(7)
	agent.MaxRounds = 4

	var (
		savedTrace *AgentTestTrace
		persistErr error
	)
	st := &stubStore{
		getByID:        func(context.Context, uint64) (*Agent, error) { return agent, nil },
		listMCPServers: func(context.Context, uint64) ([]uint64, error) { return []uint64{1}, nil },
		createTestTrace: func(tctx context.Context, tr *AgentTestTrace) error {
			persistErr = tctx.Err()
			tr.ID = 702
			cp := *tr
			savedTrace = &cp
			return nil
		},
	}
	mcpStub := &stubMCPClient{
		toolSourceFor: func(mcpapi.ToolSourceReq) tool.Source {
			return &staticToolSource{
				defs: []tool.ToolDef{{Name: "s1__cancel_me", InputSchema: json.RawMessage(`{"type":"object"}`)}},
				invoke: func(_ context.Context, call tool.ToolCall) tool.ToolResult {
					cancel() // 工具执行后模拟客户端取消请求，触发轮间 res.Cancelled
					return tool.ToolResult{CallID: call.ID, Name: call.Name, Content: "partial"}
				},
			}
		},
	}
	models := &stubModels{
		resolveLLMConfig: func(context.Context, providerapi.ResolveLLMConfigReq) (*providerapi.LLMConfig, error) {
			return &providerapi.LLMConfig{ProviderName: "openai", Kind: "openai", ModelID: "gpt-4o", APIKey: "sk-test"}, nil
		},
	}
	streamer := &fakeGenStreamer{
		gen: func(_ context.Context, call int) (*schema.Message, error) {
			return &schema.Message{
				Role:      schema.Assistant,
				ToolCalls: []schema.ToolCall{{ID: "c1", Function: schema.FunctionCall{Name: "s1__cancel_me", Arguments: `{}`}}},
			}, nil
		},
	}

	svc := New(st, models, mcpStub, &stubCache{},
		WithLLMClients(&fakeClientFactory{client: llm.NewClient("openai", fastLLMProfile(), streamer)}),
	)

	res, err := svc.TestRun(ctx, agentapi.TestAgentReq{AgentID: 7, Prompt: "cancel mid-run"})
	require.NoError(t, err)
	assert.NoError(t, persistErr, "取消后落盘 Trace 须使用 WithoutCancel 派生 ctx")
	assert.Equal(t, "702", res.TraceID)
	assert.Equal(t, "failed", res.Status)
	assert.Contains(t, res.ErrorMsg, "取消")
	require.NotNil(t, savedTrace)
	assert.Equal(t, "failed", savedTrace.Status)
}

func TestTestRun_WithWorkflowToolOnlyAndAlias(t *testing.T) {
	agent := sampleAgent(7)
	agent.MaxRounds = 4

	var savedTrace *AgentTestTrace
	st := &stubStore{
		getByID:        func(context.Context, uint64) (*Agent, error) { return agent, nil },
		listTools:      func(context.Context, uint64) ([]uint64, error) { return nil, nil },
		listMCPServers: func(context.Context, uint64) ([]uint64, error) { return nil, nil },
		listSkills:     func(context.Context, uint64) ([]uint64, error) { return nil, nil },
		listWorkflowTools: func(context.Context, uint64) ([]AgentWorkflowTool, error) {
			return []AgentWorkflowTool{{AgentID: 7, WorkflowID: 21, ToolAlias: "bgp_audit"}}, nil
		},
		createTestTrace: func(_ context.Context, tr *AgentTestTrace) error {
			tr.ID = 703
			cp := *tr
			savedTrace = &cp
			return nil
		},
	}
	wfFac := &stubWFSourceFactory{
		buildFn: func(ids []uint64) tool.Source {
			assert.Equal(t, []uint64{21}, ids)
			return &staticToolSource{
				defs: []tool.ToolDef{{
					Name:        "wf__21",
					Description: "BGP 巡检工作流",
					InputSchema: json.RawMessage(`{"type":"object","properties":{"input":{"type":"string"}},"required":["input"]}`),
				}},
				invoke: func(_ context.Context, call tool.ToolCall) tool.ToolResult {
					assert.Equal(t, "wf__21", call.Name)
					return tool.ToolResult{CallID: call.ID, Name: call.Name, Content: "BGP_OK"}
				},
			}
		},
	}
	models := &stubModels{
		resolveLLMConfig: func(context.Context, providerapi.ResolveLLMConfigReq) (*providerapi.LLMConfig, error) {
			return &providerapi.LLMConfig{ProviderName: "openai", Kind: "openai", ModelID: "gpt-4o", APIKey: "sk-test"}, nil
		},
	}
	streamer := &fakeGenStreamer{
		gen: func(_ context.Context, call int) (*schema.Message, error) {
			if call == 1 {
				return &schema.Message{
					Role: schema.Assistant,
					ToolCalls: []schema.ToolCall{
						{ID: "tc_wf1", Function: schema.FunctionCall{Name: "wf__bgp_audit", Arguments: `{"input":"core-1"}`}},
					},
				}, nil
			}
			return &schema.Message{Role: schema.Assistant, Content: "巡检结论：BGP 正常"}, nil
		},
	}

	svc := New(st, models, okTools(), &stubCache{},
		WithLLMClients(&fakeClientFactory{client: llm.NewClient("openai", fastLLMProfile(), streamer)}),
		WithWorkflowToolSources(wfFac),
	)

	res, err := svc.TestRun(context.Background(), agentapi.TestAgentReq{AgentID: 7, Prompt: "检查 core-1"})
	require.NoError(t, err)
	assert.Equal(t, "succeeded", res.Status)
	assert.Equal(t, "巡检结论：BGP 正常", res.Output)
	require.NotNil(t, savedTrace)
	foundCall, foundResult := false, false
	for _, ev := range savedTrace.Events {
		if ev.Type == "tool_call" && ev.ToolName == "wf__bgp_audit" {
			foundCall = true
		}
		if ev.Type == "tool_result" && ev.ToolName == "wf__bgp_audit" {
			foundResult = true
			assert.Contains(t, ev.Output, "BGP_OK")
		}
	}
	assert.True(t, foundCall, "Trace 应记录带别名工作流 tool_call 事件")
	assert.True(t, foundResult, "Trace 应记录带别名工作流 tool_result 事件及输出")
}
