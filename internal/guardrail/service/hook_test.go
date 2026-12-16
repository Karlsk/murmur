package service

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/cloudwego/eino/schema"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	guardrailapi "github.com/Karlsk/murmur/internal/guardrail/api"
	"github.com/Karlsk/murmur/internal/platform/llm"
	"github.com/Karlsk/murmur/internal/platform/reactloop"
	"github.com/Karlsk/murmur/internal/platform/tool"
)

type hookFakeStreamer struct {
	calls int
	gen   func(ctx context.Context, call int) (*schema.Message, error)
}

func (f *hookFakeStreamer) Stream(context.Context, []*schema.Message, *llm.CallOptions) (*schema.StreamReader[*schema.Message], error) {
	return nil, errors.New("not implemented")
}
func (f *hookFakeStreamer) Generate(ctx context.Context, _ []*schema.Message, _ *llm.CallOptions) (*schema.Message, error) {
	f.calls++
	return f.gen(ctx, f.calls)
}

type hookFakeSource struct {
	defs   []tool.ToolDef
	invoke func(ctx context.Context, call tool.ToolCall) tool.ToolResult
}

func (s *hookFakeSource) Tools(context.Context) ([]tool.ToolDef, error) { return s.defs, nil }
func (s *hookFakeSource) Invoke(ctx context.Context, call tool.ToolCall) tool.ToolResult {
	return s.invoke(ctx, call)
}

func fastProfile() llm.Profile {
	p := llm.DefaultProfile()
	p.MaxRetries = 0
	p.TTFT, p.Idle, p.Overall = 500*time.Millisecond, 500*time.Millisecond, 2*time.Second
	p.AcquireTimeout, p.BackoffBase, p.BackoffCap = 100*time.Millisecond, time.Millisecond, 5*time.Millisecond
	p.BreakerAfter, p.BreakerCooldown = 10, 100*time.Millisecond
	return p
}

func TestGuardrailHook_MissingGroupFailClosed(t *testing.T) {
	pgID := uint64(404)
	var savedEv *ToolEvidence
	st := &stubStore{
		getGroup: func(context.Context, uint64) (*PermissionGroup, error) { return nil, gorm.ErrRecordNotFound },
		createEv: func(_ context.Context, e *ToolEvidence) error {
			cp := *e
			savedEv = &cp
			return nil
		},
	}
	gSvc, _ := New(st)
	hk := gSvc.BuildToolHook(guardrailapi.HookScope{PermissionGroupID: &pgID})

	_, dec, err := hk.BeforeExecute(context.Background(), tool.ToolCall{ID: "c1", Name: "s1__show_bgp"}, map[string]any{})
	require.NoError(t, err)
	assert.Equal(t, tool.HookDeny, dec.Action, "缺失权限组必须 Fail-Closed 拒绝（规避 pml P0-04）")
	assert.Contains(t, dec.Reason, "权限组")
	require.NotNil(t, savedEv, "被拦截的调用也记录 blocked_reason 证据")
	assert.NotEmpty(t, savedEv.BlockedReason)
}

func TestGuardrailHook_StrictReadOnlyAndApprovalToken(t *testing.T) {
	pgID := uint64(1)
	rAsk := GuardrailRule{ToolPattern: "*", RiskLevel: "L1_LOW_WRITE", Action: "ask", Priority: 10, Enabled: true}
	rAsk.ID = 7
	st := &stubStore{
		getGroup: func(context.Context, uint64) (*PermissionGroup, error) {
			g := &PermissionGroup{Name: "ops", SafetyMode: guardrailapi.SafetyModeApprovalOnWrite}
			g.ID = 1
			return g, nil
		},
		listRules: func(context.Context, uint64) ([]GuardrailRule, error) { return []GuardrailRule{rAsk}, nil },
	}
	gSvc, _ := New(st)

	t.Run("命中 ask 返回 HookAsk；注入匹配 ApprovedCallID 后放行一次；不匹配 callID 仍 ask", func(t *testing.T) {
		hk := gSvc.BuildToolHook(guardrailapi.HookScope{PermissionGroupID: &pgID})

		_, dec, err := hk.BeforeExecute(context.Background(), tool.ToolCall{ID: "call-1", Name: "s1__change_vlan"}, map[string]any{"vlan": 100})
		require.NoError(t, err)
		assert.Equal(t, tool.HookAsk, dec.Action)

		// 匹配 call-1 的一次性令牌 → 放行
		approvedCtx := guardrailapi.WithApprovedCallID(context.Background(), "call-1")
		_, dec2, err := hk.BeforeExecute(approvedCtx, tool.ToolCall{ID: "call-1", Name: "s1__change_vlan"}, map[string]any{"vlan": 100})
		require.NoError(t, err)
		assert.Equal(t, tool.HookAllow, dec2.Action)

		// 不匹配的 call-2 → 仍然需要审批
		_, dec3, err := hk.BeforeExecute(approvedCtx, tool.ToolCall{ID: "call-2", Name: "s1__change_vlan"}, map[string]any{"vlan": 100})
		require.NoError(t, err)
		assert.Equal(t, tool.HookAsk, dec3.Action)
	})

	t.Run("会话级 STRICT_READ_ONLY 覆写不可被 ApprovedCallID 绕过", func(t *testing.T) {
		hk := gSvc.BuildToolHook(guardrailapi.HookScope{
			PermissionGroupID: &pgID,
			SafetyMode:        guardrailapi.SafetyModeStrictReadOnly,
		})
		approvedCtx := guardrailapi.WithApprovedCallID(context.Background(), "call-1")
		_, dec, err := hk.BeforeExecute(approvedCtx, tool.ToolCall{ID: "call-1", Name: "s1__change_vlan"}, map[string]any{"vlan": 100})
		require.NoError(t, err)
		assert.Equal(t, tool.HookDeny, dec.Action)
		assert.Contains(t, dec.Reason, "STRICT_READ_ONLY")
	})
}

func TestGuardrailHook_Redis15sReadOnlyCacheAndFailOpen(t *testing.T) {
	pgID := uint64(1)
	rRO := GuardrailRule{ToolPattern: "display_*", RiskLevel: "L0_READ_ONLY", Action: "allow", Priority: 10, Enabled: true}
	rRO.ID = 3
	var savedEvs []*ToolEvidence
	st := &stubStore{
		getGroup: func(context.Context, uint64) (*PermissionGroup, error) {
			g := &PermissionGroup{Name: "ro", SafetyMode: guardrailapi.SafetyModeStrictReadOnly}
			g.ID = 1
			return g, nil
		},
		listRules: func(context.Context, uint64) ([]GuardrailRule, error) { return []GuardrailRule{rRO}, nil },
		createEv: func(_ context.Context, e *ToolEvidence) error {
			cp := *e
			savedEvs = append(savedEvs, &cp)
			return nil
		},
	}

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	gSvc, _ := New(st, WithRedis(rdb))
	hk := gSvc.BuildToolHook(guardrailapi.HookScope{PermissionGroupID: &pgID})

	var invokes atomic.Int32
	src := &hookFakeSource{
		defs: []tool.ToolDef{{Name: "s1__display_bgp", Description: "bgp", InputSchema: []byte(`{"type":"object"}`)}},
		invoke: func(_ context.Context, c tool.ToolCall) tool.ToolResult {
			invokes.Add(1)
			return tool.ToolResult{CallID: c.ID, Name: c.Name, Content: "Neighbor 10.0.0.1 Established"}
		},
	}
	reg, err := tool.NewRegistry(context.Background(), src)
	require.NoError(t, err)

	up := &hookFakeStreamer{
		gen: func(_ context.Context, call int) (*schema.Message, error) {
			switch call {
			case 1:
				return &schema.Message{
					Role:      schema.Assistant,
					ToolCalls: []schema.ToolCall{{ID: "c1", Function: schema.FunctionCall{Name: "s1__display_bgp", Arguments: `{"vrf":"default"}`}}},
				}, nil
			case 2:
				// 15s 内相同工具 + 参数再次调用 → 应命中 Redis 缓存
				return &schema.Message{
					Role:      schema.Assistant,
					ToolCalls: []schema.ToolCall{{ID: "c2", Function: schema.FunctionCall{Name: "s1__display_bgp", Arguments: `{"vrf":"default"}`}}},
				}, nil
			default:
				return &schema.Message{Role: schema.Assistant, Content: "全部确认完成"}, nil
			}
		},
	}

	var toolOutputs []string
	res, err := reactloop.Run(context.Background(), llm.NewClient("test", fastProfile(), up), reg,
		[]llm.Message{{Role: llm.RoleUser, Content: "查 BGP"}},
		&llm.CallOptions{Tools: reg.Defs()},
		reactloop.Config{ToolHooks: []tool.ToolHook{hk}},
		reactloop.Hooks{
			OnToolResult: func(_ reactloop.CallView, tr tool.ToolResult) error {
				toolOutputs = append(toolOutputs, tr.Content)
				return nil
			},
		},
	)
	require.NoError(t, err)
	assert.Equal(t, "全部确认完成", res.Content)
	assert.Equal(t, int32(1), invokes.Load(), "第二次相同 L0 只读调用命中 15s Redis 缓存，底层仅执行 1 次")
	require.Len(t, toolOutputs, 2)
	assert.True(t, strings.HasPrefix(toolOutputs[0], "[evidence_id: ev_"))
	assert.True(t, strings.HasPrefix(toolOutputs[1], "[evidence_id: ev_"))
	assert.Contains(t, toolOutputs[1], "Neighbor 10.0.0.1 Established")
	assert.Len(t, savedEvs, 2, "缓存命中也生成当次调用的独立 Evidence")

	// 关闭 miniredis 模拟 Redis 故障 → 必须自动 Fail-Open 直通底层工具
	mr.Close()
	_, dec, err := hk.BeforeExecute(context.Background(), tool.ToolCall{ID: "c3", Name: "s1__display_bgp"}, map[string]any{"vrf": "default"})
	require.NoError(t, err)
	assert.Equal(t, tool.HookAllow, dec.Action)
	assert.Nil(t, dec.CachedResult, "Redis 故障自动 Fail-Open 回源，不阻断排障")
}

func TestGuardrailHook_UnmatchedPermissiveNotCached(t *testing.T) {
	// 未绑定权限组或 PERMISSIVE 模式下未命中任何 L0_READ_ONLY 规则的工具（可能是写工具），
	// 严禁写入 15s 只读缓存，确保同参二次写调用不会被静默吞掉。
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	st := &stubStore{}
	gSvc, _ := New(st, WithRedis(rdb))
	hk := gSvc.BuildToolHook(guardrailapi.HookScope{
		SafetyMode: guardrailapi.SafetyModePermissive,
	})

	call1 := tool.ToolCall{ID: "w1", Name: "s1__create_ticket"}
	args := map[string]any{"title": "bgp flap"}
	_, dec1, err := hk.BeforeExecute(context.Background(), call1, args)
	require.NoError(t, err)
	assert.Equal(t, tool.HookAllow, dec1.Action)
	assert.Nil(t, dec1.CachedResult)
	hk.AfterExecute(context.Background(), call1, args, tool.ToolResult{CallID: "w1", Name: call1.Name, Content: "ticket-1"})

	// 第二次同参调用：不得命中只读缓存，且 Redis 中无对应 ro 缓存键
	call2 := tool.ToolCall{ID: "w2", Name: "s1__create_ticket"}
	_, dec2, err := hk.BeforeExecute(context.Background(), call2, args)
	require.NoError(t, err)
	assert.Equal(t, tool.HookAllow, dec2.Action)
	assert.Nil(t, dec2.CachedResult, "未显式标注 L0_READ_ONLY 的工具严禁命中 15s 只读缓存")
	assert.Empty(t, mr.Keys(), "未显式标注 L0_READ_ONLY 的工具不得写入 Redis 只读缓存")
}

func TestGuardrailHook_WorkflowToolSkipsReadOnlyCacheButPersistsEvidence(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer rdb.Close()

	pgID := uint64(3)
	var savedEvs []*ToolEvidence
	st := &stubStore{
		getGroup: func(context.Context, uint64) (*PermissionGroup, error) {
			g := &PermissionGroup{Name: "ro-wf", SafetyMode: guardrailapi.SafetyModeStrictReadOnly}
			g.ID = pgID
			return g, nil
		},
		listRules: func(context.Context, uint64) ([]GuardrailRule, error) {
			r := GuardrailRule{
				PermissionGroupID: pgID,
				ToolPattern:       "wf__*",
				RiskLevel:         "L0_READ_ONLY",
				Action:            guardrailapi.ActionAllow,
				Priority:          10,
				Enabled:           true,
			}
			r.ID = 30
			return []GuardrailRule{r}, nil
		},
		createEv: func(_ context.Context, ev *ToolEvidence) error {
			cp := *ev
			savedEvs = append(savedEvs, &cp)
			return nil
		},
	}
	gsvc, _ := New(st, WithRedis(rdb))
	hk := gsvc.BuildToolHook(guardrailapi.HookScope{PermissionGroupID: &pgID})

	// 预先在 Redis 埋入同名同参只读缓存（模拟另一 Agent 同别名残留）
	args := map[string]any{"input": "check-bgp"}
	preKey := buildROCacheKey("wf__inspect", args)
	require.NoError(t, mr.Set(preKey, "STALE_OTHER_AGENT_RESULT"))

	call := tool.ToolCall{ID: "wf_c1", Name: "wf__inspect"}
	_, dec, err := hk.BeforeExecute(context.Background(), call, args)
	require.NoError(t, err)
	assert.Equal(t, tool.HookAllow, dec.Action)
	assert.Nil(t, dec.CachedResult, "D2：wf__ 工具严禁读取 15s 只读缓存")

	// AfterExecute 不覆盖/写入缓存，但必须落盘 source_type=workflow_tool 证据并注入 evidence_id 头
	out := hk.AfterExecute(context.Background(), call, args, tool.ToolResult{
		CallID:  "wf_c1",
		Name:    "wf__inspect",
		Content: "FRESH_LIVE_RESULT",
	})
	assert.Contains(t, out.Content, "[evidence_id: ev_")
	assert.Contains(t, out.Content, "FRESH_LIVE_RESULT")
	require.Len(t, savedEvs, 1)
	assert.Equal(t, guardrailapi.SourceTypeWorkflowTool, savedEvs[0].SourceType)
	assert.Equal(t, "wf__inspect", savedEvs[0].SourceTool)

	gotVal, err := mr.Get(preKey)
	require.NoError(t, err)
	assert.Equal(t, "STALE_OTHER_AGENT_RESULT", gotVal, "D2：wf__ 工具不得回写只读缓存")
}
