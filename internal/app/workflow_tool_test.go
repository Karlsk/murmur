package app

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/cloudwego/eino/schema"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	agentapi "github.com/Karlsk/murmur/internal/agent/api"
	agentsvc "github.com/Karlsk/murmur/internal/agent/service"
	chatapi "github.com/Karlsk/murmur/internal/chat/api"
	chatsvc "github.com/Karlsk/murmur/internal/chat/service"
	guardrailapi "github.com/Karlsk/murmur/internal/guardrail/api"
	guardrailsvc "github.com/Karlsk/murmur/internal/guardrail/service"
	"github.com/Karlsk/murmur/internal/platform/authctx"
	"github.com/Karlsk/murmur/internal/platform/errs"
	"github.com/Karlsk/murmur/internal/platform/llm"
	"github.com/Karlsk/murmur/internal/platform/logging"
	"github.com/Karlsk/murmur/internal/platform/page"
	"github.com/Karlsk/murmur/internal/platform/redisx"
	providerapi "github.com/Karlsk/murmur/internal/provider/api"
	workflowapi "github.com/Karlsk/murmur/internal/workflow/api"
	workflowsvc "github.com/Karlsk/murmur/internal/workflow/service"
)

// ---- 内存测试替身（仅用于跨模块端到端装配联调，零真实 PG / LLM / 网络）----

type appNoopCache struct{}

func (appNoopCache) Get(context.Context, string, string, any) (bool, error) { return false, nil }
func (appNoopCache) Set(context.Context, string, string, any) error         { return nil }
func (appNoopCache) Delete(context.Context, string, string) error           { return nil }

type appStubModels struct {
	providerapi.ModelService
}

func (appStubModels) Get(_ context.Context, req providerapi.GetModelReq) (*providerapi.ModelSchema, error) {
	return &providerapi.ModelSchema{Name: "gpt-4o", ModelID: "gpt-4o"}, nil
}

func (appStubModels) ResolveLLMConfig(_ context.Context, _ providerapi.ResolveLLMConfigReq) (*providerapi.LLMConfig, error) {
	return &providerapi.LLMConfig{ProviderName: "openai", Kind: "openai", ModelID: "gpt-4o", APIKey: "sk-test"}, nil
}

type appNoopExecs struct{}

func (appNoopExecs) Create(context.Context, *logging.Execution) error { return nil }

// appWFStore 内存 Workflow Store
type appWFStore struct {
	mu      sync.Mutex
	wfs     map[uint64]*workflowsvc.Workflow
	nodes   map[uint64][]workflowsvc.WorkflowNode
	edges   map[uint64][]workflowsvc.WorkflowEdge
	runs    []*workflowsvc.WorkflowRun
	nextRun uint64
}

func (s *appWFStore) Create(context.Context, *workflowsvc.Workflow, []workflowsvc.WorkflowNode, []workflowsvc.WorkflowEdge) error {
	return nil
}
func (s *appWFStore) GetByID(_ context.Context, id uint64) (*workflowsvc.Workflow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	wf, ok := s.wfs[id]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	cp := *wf
	return &cp, nil
}
func (s *appWFStore) ListByIDs(_ context.Context, ids []uint64) ([]workflowsvc.Workflow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]workflowsvc.Workflow, 0, len(ids))
	for _, id := range ids {
		if wf, ok := s.wfs[id]; ok {
			out = append(out, *wf)
		}
	}
	return out, nil
}
func (s *appWFStore) List(context.Context, int, int) ([]workflowsvc.Workflow, int64, error) {
	return nil, 0, nil
}
func (s *appWFStore) ReplaceGraph(context.Context, *workflowsvc.Workflow, []workflowsvc.WorkflowNode, []workflowsvc.WorkflowEdge) (bool, error) {
	return false, nil
}
func (s *appWFStore) Delete(context.Context, uint64) (bool, error) { return false, nil }
func (s *appWFStore) UpdateStatus(context.Context, uint64, []string, string) (bool, error) {
	return false, nil
}
func (s *appWFStore) ListNodes(_ context.Context, workflowID uint64) ([]workflowsvc.WorkflowNode, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]workflowsvc.WorkflowNode(nil), s.nodes[workflowID]...), nil
}
func (s *appWFStore) ListEdges(_ context.Context, workflowID uint64) ([]workflowsvc.WorkflowEdge, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]workflowsvc.WorkflowEdge(nil), s.edges[workflowID]...), nil
}
func (s *appWFStore) CreateRun(_ context.Context, run *workflowsvc.WorkflowRun, _ []workflowsvc.WorkflowNodeRun) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextRun++
	run.ID = s.nextRun
	cp := *run
	s.runs = append(s.runs, &cp)
	return nil
}
func (s *appWFStore) DeleteRunsBefore(context.Context, time.Time, int) (int64, error) { return 0, nil }
func (s *appWFStore) UpdateParentRunIDs(context.Context, uint64, []uint64) error      { return nil }
func (s *appWFStore) ListRuns(context.Context, uint64, time.Time, uint64, int) ([]workflowsvc.WorkflowRun, error) {
	return nil, nil
}
func (s *appWFStore) GetRunByID(context.Context, uint64, uint64) (*workflowsvc.WorkflowRun, error) {
	return nil, gorm.ErrRecordNotFound
}
func (s *appWFStore) ListNodeRuns(context.Context, uint64) ([]workflowsvc.WorkflowNodeRun, error) {
	return nil, nil
}

// appGuardrailStore 内存 Guardrail & Evidence Store
type appGuardrailStore struct {
	guardrailsvc.Store
	mu           sync.Mutex
	groups       map[uint64]*guardrailsvc.PermissionGroup
	rules        map[uint64][]guardrailsvc.GuardrailRule
	evidences    map[string]*guardrailsvc.ToolEvidence
	failEvidence error
}

func (s *appGuardrailStore) GetGroupByID(_ context.Context, id uint64) (*guardrailsvc.PermissionGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.groups[id]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	cp := *g
	return &cp, nil
}
func (s *appGuardrailStore) ListRulesByGroup(_ context.Context, groupID uint64) ([]guardrailsvc.GuardrailRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]guardrailsvc.GuardrailRule(nil), s.rules[groupID]...), nil
}
func (s *appGuardrailStore) CreateEvidence(_ context.Context, ev *guardrailsvc.ToolEvidence) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failEvidence != nil {
		return s.failEvidence
	}
	if s.evidences == nil {
		s.evidences = map[string]*guardrailsvc.ToolEvidence{}
	}
	cp := *ev
	s.evidences[ev.EvidenceID] = &cp
	return nil
}
func (s *appGuardrailStore) GetEvidenceByEID(_ context.Context, evidenceID string) (*guardrailsvc.ToolEvidence, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ev, ok := s.evidences[evidenceID]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	cp := *ev
	return &cp, nil
}

// appAgentStore 内存 Agent Store
type appAgentStore struct {
	mu      sync.Mutex
	nextID  uint64
	agents  map[uint64]*agentsvc.Agent
	wfTools map[uint64][]agentsvc.AgentWorkflowTool
	traces  []*agentsvc.AgentTestTrace
}

func (s *appAgentStore) CreateAgent(_ context.Context, a *agentsvc.Agent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	a.ID = s.nextID
	cp := *a
	s.agents[a.ID] = &cp
	return nil
}
func (s *appAgentStore) GetAgentByID(_ context.Context, id uint64) (*agentsvc.Agent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.agents[id]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	cp := *a
	return &cp, nil
}
func (s *appAgentStore) ListAgents(context.Context, page.OffsetParams, string) (page.OffsetResult[agentsvc.Agent], error) {
	return page.OffsetResult[agentsvc.Agent]{}, nil
}
func (s *appAgentStore) ListAgentsByIDs(context.Context, []uint64) ([]agentsvc.Agent, error) {
	return nil, nil
}
func (s *appAgentStore) UpdateAgent(_ context.Context, a *agentsvc.Agent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *a
	s.agents[a.ID] = &cp
	return nil
}
func (s *appAgentStore) DeleteAgent(context.Context, uint64) error { return nil }
func (s *appAgentStore) ListToolIDsByAgent(context.Context, uint64) ([]uint64, error) {
	return nil, nil
}
func (s *appAgentStore) CountToolsByAgentIDs(context.Context, []uint64) (map[uint64]int64, error) {
	return map[uint64]int64{}, nil
}
func (s *appAgentStore) DeleteToolsByAgent(context.Context, uint64) error    { return nil }
func (s *appAgentStore) CreateTools(context.Context, uint64, []uint64) error { return nil }
func (s *appAgentStore) ListKBIDsByAgent(context.Context, uint64) ([]uint64, error) {
	return nil, nil
}
func (s *appAgentStore) CountKBsByAgentIDs(context.Context, []uint64) (map[uint64]int64, error) {
	return map[uint64]int64{}, nil
}
func (s *appAgentStore) DeleteKBsByAgent(context.Context, uint64) error    { return nil }
func (s *appAgentStore) CreateKBs(context.Context, uint64, []uint64) error { return nil }
func (s *appAgentStore) ListSkillIDsByAgent(context.Context, uint64) ([]uint64, error) {
	return nil, nil
}
func (s *appAgentStore) CountSkillsByAgentIDs(context.Context, []uint64) (map[uint64]int64, error) {
	return map[uint64]int64{}, nil
}
func (s *appAgentStore) DeleteSkillsByAgent(context.Context, uint64) error    { return nil }
func (s *appAgentStore) CreateSkills(context.Context, uint64, []uint64) error { return nil }
func (s *appAgentStore) ListMCPServerIDsByAgent(context.Context, uint64) ([]uint64, error) {
	return nil, nil
}
func (s *appAgentStore) CountMCPServersByAgentIDs(context.Context, []uint64) (map[uint64]int64, error) {
	return map[uint64]int64{}, nil
}
func (s *appAgentStore) DeleteMCPServersByAgent(context.Context, uint64) error    { return nil }
func (s *appAgentStore) CreateMCPServers(context.Context, uint64, []uint64) error { return nil }
func (s *appAgentStore) ListWorkflowToolsByAgent(_ context.Context, agentID uint64) ([]agentsvc.AgentWorkflowTool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]agentsvc.AgentWorkflowTool(nil), s.wfTools[agentID]...), nil
}
func (s *appAgentStore) SyncWorkflowTools(_ context.Context, agentID uint64, workflowIDs []uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	existing := make(map[uint64]agentsvc.AgentWorkflowTool)
	for _, b := range s.wfTools[agentID] {
		existing[b.WorkflowID] = b
	}
	next := make([]agentsvc.AgentWorkflowTool, 0, len(workflowIDs))
	for _, wid := range workflowIDs {
		if old, ok := existing[wid]; ok {
			next = append(next, old)
		} else {
			next = append(next, agentsvc.AgentWorkflowTool{AgentID: agentID, WorkflowID: wid, CreatedAt: time.Now()})
		}
	}
	s.wfTools[agentID] = next
	return nil
}
func (s *appAgentStore) CreateTestTrace(_ context.Context, trace *agentsvc.AgentTestTrace) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	trace.ID = uint64(len(s.traces) + 1)
	cp := *trace
	s.traces = append(s.traces, &cp)
	return nil
}
func (s *appAgentStore) ListTestTracesByCursor(context.Context, uint64, time.Time, uint64, int) ([]agentsvc.AgentTestTrace, error) {
	return nil, nil
}
func (s *appAgentStore) GetTestTrace(context.Context, uint64, uint64) (*agentsvc.AgentTestTrace, error) {
	return nil, gorm.ErrRecordNotFound
}
func (s *appAgentStore) WithTx(_ context.Context, fn func(tx agentsvc.Store) error) error {
	return fn(s)
}

// appChatStore 内存 Chat Store
type appChatStore struct {
	chatsvc.Store
	mu      sync.Mutex
	nextCID uint64
	nextMID uint64
	convs   map[uint64]*chatsvc.Conversation
	msgs    map[uint64][]chatsvc.Message
}

func (s *appChatStore) CreateConversation(_ context.Context, c *chatsvc.Conversation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextCID++
	c.ID = s.nextCID
	cp := *c
	s.convs[c.ID] = &cp
	return nil
}
func (s *appChatStore) GetConversationByID(_ context.Context, id uint64) (*chatsvc.Conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.convs[id]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	cp := *c
	return &cp, nil
}
func (s *appChatStore) TouchConversation(context.Context, uint64) error { return nil }
func (s *appChatStore) UpdateConversationTitle(context.Context, uint64, string) error {
	return nil
}
func (s *appChatStore) CreateMessage(_ context.Context, m *chatsvc.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextMID++
	m.ID = s.nextMID
	s.msgs[m.ConversationID] = append(s.msgs[m.ConversationID], *m)
	return nil
}
func (s *appChatStore) ListRecentMessages(context.Context, uint64, int) ([]chatsvc.Message, error) {
	return nil, nil
}

// appEchoToolStreamer 固定首轮调用指定工具名，次轮回传工具观察文本作为终答（支持 Generate 和 Stream）。
type appEchoToolStreamer struct {
	mu       sync.Mutex
	toolName string
	argsJSON string
	lastTool string
}

func (f *appEchoToolStreamer) Generate(_ context.Context, msgs []*schema.Message, _ *llm.CallOptions) (*schema.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	last := msgs[len(msgs)-1]
	if last.Role == schema.Tool {
		f.lastTool = last.Content
		return &schema.Message{Role: schema.Assistant, Content: "FINAL:" + last.Content}, nil
	}
	return &schema.Message{
		Role: schema.Assistant,
		ToolCalls: []schema.ToolCall{
			{ID: "call_1", Function: schema.FunctionCall{Name: f.toolName, Arguments: f.argsJSON}},
		},
	}, nil
}

func (f *appEchoToolStreamer) Stream(_ context.Context, msgs []*schema.Message, _ *llm.CallOptions) (*schema.StreamReader[*schema.Message], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sr, sw := schema.Pipe[*schema.Message](4)
	last := msgs[len(msgs)-1]
	if last.Role == schema.Tool {
		f.lastTool = last.Content
		sw.Send(&schema.Message{
			Role:         schema.Assistant,
			Content:      "CHAT_FINAL:" + last.Content,
			ResponseMeta: &schema.ResponseMeta{FinishReason: "stop", Usage: &schema.TokenUsage{PromptTokens: 10, CompletionTokens: 5}},
		}, nil)
	} else {
		idx := 0
		sw.Send(&schema.Message{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{
				{Index: &idx, ID: "call_chat_1", Function: schema.FunctionCall{Name: f.toolName, Arguments: f.argsJSON}},
			},
			ResponseMeta: &schema.ResponseMeta{FinishReason: "tool_calls", Usage: &schema.TokenUsage{PromptTokens: 8}},
		}, nil)
	}
	sw.Close()
	return sr, nil
}

type appClientFactory struct{ client *llm.Client }

func (f appClientFactory) Client(string, llm.UpstreamOptions) (*llm.Client, error) {
	return f.client, nil
}

var evidenceIDRe = regexp.MustCompile(`\[evidence_id:\s*(ev_[A-Z0-9]+)\s*\|`)

func newFastLLMClient(st llm.Streamer) *llm.Client {
	p := llm.DefaultProfile()
	p.MaxRetries = 0
	p.TTFT, p.Idle, p.Overall = 500*time.Millisecond, 500*time.Millisecond, 2*time.Second
	p.AcquireTimeout, p.BackoffBase, p.BackoffCap = 100*time.Millisecond, time.Millisecond, 5*time.Millisecond
	p.BreakerAfter, p.BreakerCooldown = 10, 100*time.Millisecond
	return llm.NewClient("openai", p, st)
}

func TestAppWiring_TaskWorkflowAsToolEndToEnd(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer rdb.Close()

	// 1. 准备 1 个 chat 工作流 (#100) 和 2 个已发布 task 工作流 (#101, #102)
	mkWF := func(id uint64, name, wfType, outputTpl string) (*workflowsvc.Workflow, []workflowsvc.WorkflowNode) {
		wf := &workflowsvc.Workflow{
			Name: name, Description: name + " desc", StartNodeKey: "done", Status: "published", Type: wfType,
		}
		wf.ID = id
		cfg, _ := json.Marshal(map[string]string{"output": outputTpl})
		return wf, []workflowsvc.WorkflowNode{{NodeKey: "done", Type: string(workflowapi.NodeEnd), Config: string(cfg)}}
	}
	wf100, nodes100 := mkWF(100, "chat-pipe", "chat", "PIPE:{{input}}")
	wf101, nodes101 := mkWF(101, "task-alpha", "task", "WF101:{{input}}")
	wf102, nodes102 := mkWF(102, "task-beta", "task", "WF102:{{input}}")

	wfStore := &appWFStore{
		wfs:   map[uint64]*workflowsvc.Workflow{100: wf100, 101: wf101, 102: wf102},
		nodes: map[uint64][]workflowsvc.WorkflowNode{100: nodes100, 101: nodes101, 102: nodes102},
		edges: map[uint64][]workflowsvc.WorkflowEdge{},
	}
	workflowSvc := workflowsvc.New(wfStore, appStubModels{}, nil, appNoopCache{}, nil, appNoopExecs{}, nil, nil, true)

	// 2. 准备 Guardrail（L0_READ_ONLY Allow wf__*，并预先在 Redis 埋入同名只读缓存验证 D2 隔离）
	pgID := uint64(5)
	pg := &guardrailsvc.PermissionGroup{Name: "ops-ro", SafetyMode: guardrailapi.SafetyModeStrictReadOnly}
	pg.ID = pgID
	rule := guardrailsvc.GuardrailRule{
		PermissionGroupID: pgID,
		ToolPattern:       "wf__*",
		RiskLevel:         "L0_READ_ONLY",
		Action:            guardrailapi.ActionAllow,
		Priority:          10,
		Enabled:           true,
	}
	rule.ID = 50
	gStore := &appGuardrailStore{
		groups: map[uint64]*guardrailsvc.PermissionGroup{pgID: pg},
		rules:  map[uint64][]guardrailsvc.GuardrailRule{pgID: {rule}},
	}
	guardrailSvc, evidenceSvc := guardrailsvc.New(gStore, guardrailsvc.WithRedis(rdb))

	// 3. 准备 Agent 与 Chat（按组合根新装配顺序：workflowSvc → agentSvc → chatSvc）
	aStore := &appAgentStore{
		agents:  map[uint64]*agentsvc.Agent{},
		wfTools: map[uint64][]agentsvc.AgentWorkflowTool{},
	}
	streamer := &appEchoToolStreamer{toolName: "wf__inspect", argsJSON: `{"input":"core-01"}`}
	cliFac := appClientFactory{client: newFastLLMClient(streamer)}

	agentSvc := agentsvc.New(aStore, appStubModels{}, nil, appNoopCache{},
		agentsvc.WithGuardrail(guardrailSvc),
		agentsvc.WithLLMClients(cliFac),
		agentsvc.WithExecutions(appNoopExecs{}),
		agentsvc.WithWorkflowTypeChecker(newWorkflowTypeChecker(workflowSvc)),
		agentsvc.WithWorkflowToolSources(workflowSvc),
	)

	cStore := &appChatStore{
		convs: map[uint64]*chatsvc.Conversation{},
		msgs:  map[uint64][]chatsvc.Message{},
	}
	chatSvc := chatsvc.New(cStore, agentSvc, appStubModels{}, cliFac, appNoopExecs{}, nil, workflowSvc, nil,
		chatsvc.WithWorkflowTools(newChatWorkflowToolsAdapter(aStore, workflowSvc)),
		chatsvc.WithToolHooks(newChatToolHookAdapter(guardrailSvc)),
	)

	ctx := authctx.WithUser(context.Background(), &authctx.User{ID: 7, Username: "ops"})

	// 4. 验证类型把关适配器（chat 仅管道、task 仅工具、不存在 404）
	taskID := uint64(101)
	_, err := agentSvc.Create(ctx, agentapi.CreateAgentReq{Name: "bad-pipe", ModelID: 1, WorkflowID: &taskID})
	require.ErrorIs(t, err, errs.ErrValidationFailed)

	_, err = agentSvc.Create(ctx, agentapi.CreateAgentReq{Name: "bad-tool", ModelID: 1, WorkflowToolIDs: []uint64{100}})
	require.ErrorIs(t, err, errs.ErrValidationFailed)

	_, err = agentSvc.Create(ctx, agentapi.CreateAgentReq{Name: "missing-tool", ModelID: 1, WorkflowToolIDs: []uint64{999}})
	require.ErrorIs(t, err, agentapi.ErrWorkflowNotFound)

	// 创建两个专家，均使用同一别名 inspect，但分别绑定 task #101 与 #102
	_, err = agentSvc.Create(ctx, agentapi.CreateAgentReq{
		Name: "Expert-A", ModelID: 1, PermissionGroupID: &pgID, WorkflowToolIDs: []uint64{101},
	})
	require.NoError(t, err)
	_, err = agentSvc.Create(ctx, agentapi.CreateAgentReq{
		Name: "Expert-B", ModelID: 1, PermissionGroupID: &pgID, WorkflowToolIDs: []uint64{102},
	})
	require.NoError(t, err)
	aStore.wfTools[1][0].ToolAlias = "inspect"
	aStore.wfTools[2][0].ToolAlias = "inspect"

	// 预先在 Redis 写入任意只读缓存键（确认 D2 下 wf__ 不读写 Redis 缓存）
	require.NoError(t, mr.Set(redisx.Key("guardrail", "ro", "dummy"), "stale"))

	// 5. 单专家试跑：Expert-A 与 Expert-B 连续以同别名同参数调用，结果必须实时独立且产出可回查的 evidence_id
	resA, err := agentSvc.TestRun(ctx, agentapi.TestAgentReq{AgentID: 1, Prompt: "run"})
	require.NoError(t, err)
	assert.Contains(t, resA.Output, "WF101:core-01")
	mA := evidenceIDRe.FindStringSubmatch(resA.Output)
	require.Len(t, mA, 2, "试跑工具输出须包含真实 evidence_id 头部")
	evA, err := evidenceSvc.GetByEvidenceID(ctx, mA[1])
	require.NoError(t, err)
	assert.Equal(t, guardrailapi.SourceTypeWorkflowTool, evA.SourceType)
	require.NotNil(t, evA.ProducerAgentID)
	assert.Equal(t, "1", *evA.ProducerAgentID)
	assert.Equal(t, "WF101:core-01", evA.RawContent)

	resB, err := agentSvc.TestRun(ctx, agentapi.TestAgentReq{AgentID: 2, Prompt: "run"})
	require.NoError(t, err)
	assert.Contains(t, resB.Output, "WF102:core-01", "两专家同别名同参数严禁串用结果")
	mB := evidenceIDRe.FindStringSubmatch(resB.Output)
	require.Len(t, mB, 2)
	assert.NotEqual(t, mA[1], mB[1])
	evB, err := evidenceSvc.GetByEvidenceID(ctx, mB[1])
	require.NoError(t, err)
	assert.Equal(t, guardrailapi.SourceTypeWorkflowTool, evB.SourceType)
	require.NotNil(t, evB.ProducerAgentID)
	assert.Equal(t, "2", *evB.ProducerAgentID)
	assert.Equal(t, "WF102:core-01", evB.RawContent)

	// 核对 workflow_runs.trigger_source == "tool"
	require.Len(t, wfStore.runs, 2)
	assert.Equal(t, "tool", wfStore.runs[0].TriggerSource)
	assert.Equal(t, "tool", wfStore.runs[1].TriggerSource)

	// 6. 普通对话 Chat 调用同一别名工作流工具 → 证据带 conversation_id / message_id
	conv, err := chatSvc.CreateConversation(ctx, chatapi.CreateConversationReq{AgentID: 1})
	require.NoError(t, err)
	assert.Equal(t, "1", conv.ID)

	streamer.argsJSON = `{"input":"chat-check"}`
	reply, err := chatSvc.SendMessage(ctx, chatapi.SendMessageReq{ConversationID: 1, Content: "帮我巡检"})
	require.NoError(t, err)
	assert.Contains(t, reply.Content, "WF101:chat-check")
	mC := evidenceIDRe.FindStringSubmatch(reply.Content)
	require.Len(t, mC, 2, "Chat 路径须经 Guardrail 颁发 evidence_id")
	evC, err := evidenceSvc.GetByEvidenceID(ctx, mC[1])
	require.NoError(t, err)
	assert.Equal(t, guardrailapi.SourceTypeWorkflowTool, evC.SourceType)
	require.NotNil(t, evC.ConversationID)
	assert.Equal(t, "1", *evC.ConversationID)
	require.NotNil(t, evC.MessageID)
	assert.NotEmpty(t, *evC.MessageID)

	// 7. 证据落盘失败时严禁伪造不可查证的 evidence_id 头部
	gStore.failEvidence = errors.New("db write failed")
	resFailEv, err := agentSvc.TestRun(ctx, agentapi.TestAgentReq{AgentID: 1, Prompt: "run-no-ev"})
	require.NoError(t, err)
	assert.Contains(t, resFailEv.Output, "WF101:chat-check")
	assert.NotContains(t, resFailEv.Output, "[evidence_id:", "证据持久化失败不得伪造 evidence_id 头部")
}
