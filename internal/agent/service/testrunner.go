package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"gorm.io/gorm"

	agentapi "github.com/Karlsk/murmur/internal/agent/api"
	guardrailapi "github.com/Karlsk/murmur/internal/guardrail/api"
	mcpapi "github.com/Karlsk/murmur/internal/mcp/api"
	"github.com/Karlsk/murmur/internal/platform/authctx"
	"github.com/Karlsk/murmur/internal/platform/errs"
	"github.com/Karlsk/murmur/internal/platform/llm"
	"github.com/Karlsk/murmur/internal/platform/logging"
	"github.com/Karlsk/murmur/internal/platform/page"
	"github.com/Karlsk/murmur/internal/platform/reactloop"
	"github.com/Karlsk/murmur/internal/platform/tool"
	providerapi "github.com/Karlsk/murmur/internal/provider/api"
	skillsapi "github.com/Karlsk/murmur/internal/skills/api"
)

const (
	testTraceStatusSucceeded = "succeeded"
	testTraceStatusFailed    = "failed"

	testRunMaxConcurrentTools = 4
	testRunStallWindow        = 3
	testRunContextWindow      = 128_000
	testTracePersistTimeout   = 5 * time.Second
	maxTraceTextRunes         = reactloop.MaxResultRunes
)

// testTraceCursorKey 是 agent_test_traces 游标分页的排序键（(created_at DESC, id DESC)）。
type testTraceCursorKey struct {
	CreatedAt time.Time `json:"created_at"`
	ID        uint64    `json:"id"`
}

// TestRun 单专家隔离试跑（swarm-phase1 spec 03 §3.2 & §4.3）：
// 1. 严禁创建或写入 conversations / messages；
// 2. 装配主模型 + MCP Server/Tool 并集 + 绑定启用技能目录与 use_skill 工具；
// 3. 复用升级版 reactloop（并发工具 + 上下文压缩 + 停滞检测 + 预留 ToolHooks 位）；
// 4. 逐轮记录 executions（ConversationID=nil），并在成功或失败时均落盘 agent_test_traces。
func (s *agentService) TestRun(ctx context.Context, req agentapi.TestAgentReq) (*agentapi.TestAgentResult, error) {
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", errs.ErrValidationFailed, err)
	}
	a, err := s.store.GetAgentByID(ctx, req.AgentID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, agentapi.ErrAgentNotFound
		}
		return nil, fmt.Errorf("get agent %d: %w", req.AgentID, err)
	}
	if s.clients == nil {
		return nil, fmt.Errorf("%w: agent test runner llm client factory not configured", errs.ErrInternal)
	}

	resolved, err := s.models.ResolveLLMConfig(ctx, providerapi.ResolveLLMConfigReq{ModelID: a.ModelID})
	if err != nil {
		return nil, err // 透传 providerapi.ErrModelNotFound 等下游哨兵
	}

	toolIDs, err := s.store.ListToolIDsByAgent(ctx, a.ID)
	if err != nil {
		return nil, fmt.Errorf("list agent tools %d: %w", a.ID, err)
	}
	mcpServerIDs, err := s.store.ListMCPServerIDsByAgent(ctx, a.ID)
	if err != nil {
		return nil, fmt.Errorf("list agent mcp servers %d: %w", a.ID, err)
	}
	skillIDs, err := s.store.ListSkillIDsByAgent(ctx, a.ID)
	if err != nil {
		return nil, fmt.Errorf("list agent skills %d: %w", a.ID, err)
	}

	runStart := time.Now()
	events := make([]agentapi.TraceEventSchema, 0, 8)
	createdBy := usernameFromCtx(ctx)

	failAndPersist := func(rounds int, output string, cause error) (*agentapi.TestAgentResult, error) {
		durationMs := int(time.Since(runStart).Milliseconds())
		errMsg := ""
		if cause != nil {
			errMsg = cause.Error()
		}
		return s.persistTestTrace(ctx, a, resolved.ModelID, req.Prompt, testTraceStatusFailed,
			rounds, durationMs, output, errMsg, events, createdBy), nil
	}

	client, err := s.clients.Client(resolved.ProviderName, llm.UpstreamOptions{
		Kind:    llm.ProviderKind(resolved.Kind),
		BaseURL: resolved.BaseURL,
		APIKey:  resolved.APIKey,
		Model:   resolved.ModelID,
	})
	if err != nil {
		return failAndPersist(0, "", fmt.Errorf("build llm client: %w", err))
	}

	// 装配 MCP Server 整服 + 精细 Tool 白名单并集、task 型工作流虚拟工具，以及绑定启用技能（目录索引 + use_skill 工具）。
	var sources []tool.Source
	if (len(toolIDs) > 0 || len(mcpServerIDs) > 0) && s.tools != nil {
		sources = append(sources, s.tools.ToolSourceFor(mcpapi.ToolSourceReq{
			ToolIDs:   toolIDs,
			ServerIDs: mcpServerIDs,
		}))
	}
	if s.wfTools != nil {
		wfBindings, werr := s.store.ListWorkflowToolsByAgent(ctx, a.ID)
		if werr != nil {
			return failAndPersist(0, "", fmt.Errorf("list agent workflow tools: %w", werr))
		}
		if len(wfBindings) > 0 {
			sources = append(sources, BuildWorkflowToolSource(s.store, s.wfTools, a.ID, nil))
		}
	}
	systemPrompt := a.SystemPrompt
	if len(skillIDs) > 0 && s.skills != nil {
		summaries, skillSrc, serr := s.skills.ResolveForAgent(ctx, skillIDs)
		if serr != nil {
			return failAndPersist(0, "", fmt.Errorf("resolve agent skills: %w", serr))
		}
		if skillSrc != nil {
			sources = append(sources, skillSrc)
		}
		if skillPrompt := skillsapi.FormatSkillsPrompt(summaries); skillPrompt != "" {
			if systemPrompt == "" {
				systemPrompt = skillPrompt
			} else {
				systemPrompt = systemPrompt + "\n\n" + skillPrompt
			}
		}
	}

	var reg *tool.Registry
	if len(sources) > 0 {
		reg, err = tool.NewRegistry(ctx, sources...)
		if err != nil {
			return failAndPersist(0, "", fmt.Errorf("build test tool registry: %w", err))
		}
	}

	msgs := make([]llm.Message, 0, 2)
	if systemPrompt != "" {
		msgs = append(msgs, llm.Message{Role: llm.RoleSystem, Content: systemPrompt})
	}
	msgs = append(msgs, llm.Message{Role: llm.RoleUser, Content: req.Prompt})

	temp := float32(a.Temperature)
	callOpts := &llm.CallOptions{Temperature: &temp}
	if a.MaxOutputTokens != nil && *a.MaxOutputTokens > 0 {
		callOpts.MaxTokens = *a.MaxOutputTokens
	}
	if reg != nil && len(reg.Defs()) > 0 {
		callOpts.Tools = reg.Defs()
	}

	maxRounds := a.MaxRounds
	if maxRounds <= 0 {
		maxRounds = agentapi.DefaultMaxRounds
	}

	var (
		mu          sync.Mutex
		seq         int
		currentRnd  int
		roundStart  = time.Now()
		toolStarted = make(map[string]time.Time)
	)
	appendEvent := func(ev agentapi.TraceEventSchema) {
		mu.Lock()
		seq++
		ev.Seq = seq
		events = append(events, ev)
		mu.Unlock()
	}

	hooks := reactloop.Hooks{
		OnRound: func(round int, _ []llm.Message, fin *llm.Final, callErr error) error {
			mu.Lock()
			started := roundStart
			roundStart = time.Now()
			currentRnd = round + 1
			mu.Unlock()

			dur := int(time.Since(started).Milliseconds())
			ev := agentapi.TraceEventSchema{
				Type:       "llm_call",
				Round:      round + 1,
				StartedAt:  started,
				DurationMs: dur,
				Status:     testTraceStatusSucceeded,
				Model:      resolved.ModelID,
			}
			if fin != nil {
				ev.Output = truncateTraceText(fin.Content)
				ev.TokenIn = fin.Usage.Input
				ev.TokenOut = fin.Usage.Output
			}
			if callErr != nil {
				ev.Status = testTraceStatusFailed
				ev.Error = truncateTraceText(callErr.Error())
			}
			appendEvent(ev)
			s.recordTestExecution(ctx, a, resolved, req.Prompt, round+1, started, fin, callErr)
			return nil
		},
		OnToolRoundStart: func(round int, _ string, _ []reactloop.CallView) error {
			mu.Lock()
			currentRnd = round + 1
			mu.Unlock()
			return nil
		},
		OnToolCall: func(v reactloop.CallView) error {
			now := time.Now()
			mu.Lock()
			rnd := currentRnd
			toolStarted[v.Call.ID] = now
			mu.Unlock()
			appendEvent(agentapi.TraceEventSchema{
				Type:       "tool_call",
				Round:      rnd,
				StartedAt:  now,
				Status:     testTraceStatusSucceeded,
				ToolName:   v.Call.Name,
				ToolCallID: v.Call.ID,
				Args:       v.Args,
			})
			return nil
		},
		OnToolResult: func(v reactloop.CallView, result tool.ToolResult) error {
			now := time.Now()
			mu.Lock()
			rnd := currentRnd
			started, ok := toolStarted[v.Call.ID]
			// 重置下一轮 LLM 计时起点，避免把工具执行耗时混入下一轮 llm_call / executions 的 DurationMs。
			roundStart = now
			mu.Unlock()
			if !ok {
				started = now
			}
			status := testTraceStatusSucceeded
			if result.IsError {
				status = testTraceStatusFailed
			}
			appendEvent(agentapi.TraceEventSchema{
				Type:       "tool_result",
				Round:      rnd,
				StartedAt:  started,
				DurationMs: int(time.Since(started).Milliseconds()),
				Status:     status,
				ToolName:   v.Call.Name,
				ToolCallID: v.Call.ID,
				Output:     truncateTraceText(result.Content),
				IsError:    result.IsError,
			})
			return nil
		},
	}

	effectiveHooks := make([]tool.ToolHook, 0, len(s.toolHooks)+1)
	if s.guardrail != nil {
		agentID := a.ID
		if gh := s.guardrail.BuildToolHook(guardrailapi.HookScope{
			PermissionGroupID: a.PermissionGroupID,
			ProducerAgentID:   &agentID,
		}); gh != nil {
			effectiveHooks = append(effectiveHooks, gh)
		}
	}
	effectiveHooks = append(effectiveHooks, s.toolHooks...)

	loopCfg := reactloop.Config{
		MaxRounds:          maxRounds,
		Stream:             false,
		MaxConcurrentTools: testRunMaxConcurrentTools,
		StallWindow:        testRunStallWindow,
		Compactor:          reactloop.NewTokenBudgetCompactor(testRunContextWindow),
		ToolHooks:          effectiveHooks,
	}

	res, runErr := reactloop.Run(ctx, client, reg, msgs, callOpts, loopCfg, hooks)
	durationMs := int(time.Since(runStart).Milliseconds())

	status := testTraceStatusSucceeded
	errMsg := ""
	switch {
	case runErr != nil:
		status = testTraceStatusFailed
		errMsg = runErr.Error()
	case res.Cancelled:
		status = testTraceStatusFailed
		errMsg = "试跑已取消"
	case res.WaitingApproval != nil:
		status = testTraceStatusFailed
		errMsg = fmt.Sprintf("工具 %s 需要人工审批（单专家独立试跑不支持挂起审批）", res.WaitingApproval.Call.Name)
	}

	return s.persistTestTrace(ctx, a, resolved.ModelID, req.Prompt, status,
		res.Rounds, durationMs, res.Content, errMsg, events, createdBy), nil
}

// ListTestTraces 游标分页查询单专家历史试跑摘要（不含 events 大列）。
func (s *agentService) ListTestTraces(ctx context.Context, req agentapi.ListTestTracesReq) (*agentapi.TestTraceListResult, error) {
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", errs.ErrValidationFailed, err)
	}
	if _, err := s.store.GetAgentByID(ctx, req.AgentID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, agentapi.ErrAgentNotFound
		}
		return nil, fmt.Errorf("get agent %d: %w", req.AgentID, err)
	}
	params := page.NewCursor(req.Limit, req.Cursor)
	key, err := page.DecodeCursor[testTraceCursorKey](params.Cursor)
	if err != nil {
		return nil, fmt.Errorf("%w: cursor: %v", errs.ErrValidationFailed, err)
	}
	rows, err := s.store.ListTestTracesByCursor(ctx, req.AgentID, key.CreatedAt, key.ID, params.FetchN())
	if err != nil {
		return nil, fmt.Errorf("list agent test traces %d: %w", req.AgentID, err)
	}
	cursorRes, err := page.NewCursorResult(rows, params.Limit, func(t AgentTestTrace) testTraceCursorKey {
		return testTraceCursorKey{CreatedAt: t.CreatedAt, ID: t.ID}
	})
	if err != nil {
		return nil, fmt.Errorf("build test trace cursor: %w", err)
	}
	items := make([]agentapi.TestTraceSummarySchema, 0, len(cursorRes.Items))
	for i := range cursorRes.Items {
		items = append(items, toTestTraceSummary(&cursorRes.Items[i]))
	}
	return &agentapi.TestTraceListResult{
		Items:      items,
		Limit:      cursorRes.Limit,
		HasMore:    cursorRes.HasMore,
		NextCursor: cursorRes.NextCursor,
	}, nil
}

// GetTestTrace 按 (agent_id, trace_id) 查单条试跑详情（含完整 events 时间线）。
func (s *agentService) GetTestTrace(ctx context.Context, req agentapi.GetTestTraceReq) (*agentapi.TestTraceDetailSchema, error) {
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", errs.ErrValidationFailed, err)
	}
	tr, err := s.store.GetTestTrace(ctx, req.AgentID, req.TraceID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, agentapi.ErrTestTraceNotFound
		}
		return nil, fmt.Errorf("get test trace %d/%d: %w", req.AgentID, req.TraceID, err)
	}
	events := tr.Events
	if events == nil {
		events = []agentapi.TraceEventSchema{}
	}
	return &agentapi.TestTraceDetailSchema{
		TestTraceSummarySchema: toTestTraceSummary(tr),
		Events:                 events,
	}, nil
}

func (s *agentService) persistTestTrace(ctx context.Context, a *Agent, modelName, prompt, status string,
	rounds, durationMs int, output, errMsg string, events []agentapi.TraceEventSchema, createdBy string) *agentapi.TestAgentResult {
	if events == nil {
		events = []agentapi.TraceEventSchema{}
	}
	tr := &AgentTestTrace{
		AgentID:    a.ID,
		AgentName:  a.Name,
		Status:     status,
		Prompt:     prompt,
		ModelName:  modelName,
		Rounds:     rounds,
		DurationMs: durationMs,
		Output:     output,
		ErrorMsg:   errMsg,
		Events:     events,
		CreatedBy:  createdBy,
	}
	traceID := ""
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), testTracePersistTimeout)
	defer cancel()
	if err := s.store.CreateTestTrace(persistCtx, tr); err != nil {
		slog.WarnContext(ctx, "agent test runner: persist trace failed", "agent_id", a.ID, "err", err)
	} else if tr.ID > 0 {
		traceID = strconv.FormatUint(tr.ID, 10)
	}
	return &agentapi.TestAgentResult{
		TraceID:    traceID,
		Status:     status,
		ModelName:  modelName,
		Rounds:     rounds,
		DurationMs: durationMs,
		Output:     output,
		ErrorMsg:   errMsg,
		Events:     events,
	}
}

func (s *agentService) recordTestExecution(ctx context.Context, a *Agent, resolved *providerapi.LLMConfig,
	prompt string, round int, started time.Time, fin *llm.Final, callErr error) {
	if s.execs == nil {
		return
	}
	modelID := a.ModelID
	row := &logging.Execution{
		ConversationID: nil, // 严格隔离：单专家试跑绝不关联 conversations
		ModelID:        &modelID,
		ModelName:      resolved.ModelID,
		Input: map[string]any{
			"source":   "agent_test_run",
			"agent_id": strconv.FormatUint(a.ID, 10),
			"round":    round,
			"prompt":   truncateTraceText(prompt),
		},
		DurationMs: int32(time.Since(started).Milliseconds()),
	}
	if callErr != nil {
		cls := string(classifyTestExecErr(callErr))
		row.ErrorClass = &cls
	} else if fin != nil {
		row.Output = map[string]any{"content": truncateTraceText(fin.Content)}
		row.FinishReason = fin.FinishReason
		row.PromptTokens = fin.Usage.Input
		row.CompletionTokens = fin.Usage.Output
		row.TotalTokens = fin.Usage.Input + fin.Usage.Output
	}
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), testTracePersistTimeout)
	defer cancel()
	if err := s.execs.Create(persistCtx, row); err != nil {
		slog.WarnContext(ctx, "agent test runner: record execution failed", "agent_id", a.ID, "round", round, "err", err)
	}
}

func classifyTestExecErr(err error) llm.Class {
	if cls, ok := llm.Classify(err); ok {
		return cls
	}
	return llm.ClassNetwork
}

func usernameFromCtx(ctx context.Context) string {
	if u, ok := authctx.UserFrom(ctx); ok && u != nil {
		return u.Username
	}
	return ""
}

func truncateTraceText(s string) string {
	r := []rune(s)
	if len(r) <= maxTraceTextRunes {
		return s
	}
	return string(r[:maxTraceTextRunes]) + "…"
}

func toTestTraceSummary(t *AgentTestTrace) agentapi.TestTraceSummarySchema {
	return agentapi.TestTraceSummarySchema{
		ID:         strconv.FormatUint(t.ID, 10),
		AgentID:    strconv.FormatUint(t.AgentID, 10),
		AgentName:  t.AgentName,
		Status:     t.Status,
		Prompt:     t.Prompt,
		ModelName:  t.ModelName,
		Rounds:     t.Rounds,
		DurationMs: t.DurationMs,
		Output:     t.Output,
		ErrorMsg:   t.ErrorMsg,
		CreatedBy:  t.CreatedBy,
		CreatedAt:  t.CreatedAt,
	}
}
