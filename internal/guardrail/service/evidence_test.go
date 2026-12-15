package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	guardrailapi "github.com/Karlsk/murmur/internal/guardrail/api"
	"github.com/Karlsk/murmur/internal/platform/tool"
)

func TestEvidenceService_GetAndValidateCitations(t *testing.T) {
	now := time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC)
	runID := uint64(10)

	st := &stubStore{
		getEvByEID: func(_ context.Context, eid string) (*ToolEvidence, error) {
			if eid == "ev_01VALID" {
				return &ToolEvidence{
					ID: 1, EvidenceID: eid, RunID: &runID, SourceType: "mcp",
					SourceTool: "s1__show_bgp", ArgsJSON: map[string]any{"vrf": "default"},
					Summary: "ok", RawContent: "raw data", RawSHA256: "deadbeef", CollectedAt: now,
				}, nil
			}
			return nil, gorm.ErrRecordNotFound
		},
		listEvIDsRun: func(_ context.Context, rid uint64, eids []string) ([]string, error) {
			assert.Equal(t, uint64(10), rid)
			return []string{"ev_A"}, nil
		},
	}
	_, evSvc := New(st)

	t.Run("GetByEvidenceID 存在返回详情，不存在返回 ErrEvidenceNotFound", func(t *testing.T) {
		det, err := evSvc.GetByEvidenceID(context.Background(), "ev_01VALID")
		require.NoError(t, err)
		assert.Equal(t, "ev_01VALID", det.EvidenceID)
		assert.Equal(t, "raw data", det.RawContent)
		require.NotNil(t, det.RunID)
		assert.Equal(t, "10", *det.RunID)

		_, err = evSvc.GetByEvidenceID(context.Background(), "ev_MISSING")
		assert.ErrorIs(t, err, guardrailapi.ErrEvidenceNotFound)
	})

	t.Run("ValidateCitations 精确返回跨 Run 或伪造的 missing 列表", func(t *testing.T) {
		missing, err := evSvc.ValidateCitations(context.Background(), 10, []string{"ev_A", "ev_OTHER_RUN", "ev_FAKE", "ev_FAKE"})
		require.NoError(t, err)
		assert.Equal(t, []string{"ev_OTHER_RUN", "ev_FAKE"}, missing)

		empty, err := evSvc.ValidateCitations(context.Background(), 10, nil)
		require.NoError(t, err)
		assert.NotNil(t, empty)
		assert.Empty(t, empty)
	})
}

func TestAfterExecute_PersistsDetachedEvidenceAndFormatsHeader(t *testing.T) {
	var persisted *ToolEvidence
	var storeCtxErr error
	st := &stubStore{
		createEv: func(ctx context.Context, e *ToolEvidence) error {
			storeCtxErr = ctx.Err()
			cp := *e
			persisted = &cp
			return nil
		},
	}
	gSvc, _ := New(st)
	runID := uint64(99)
	agentID := uint64(7)
	hk := gSvc.BuildToolHook(guardrailapi.HookScope{
		RunID:           &runID,
		ProducerAgentID: &agentID,
	})

	// 即使请求 ctx 已取消，AfterExecute 也须脱钩取消（context.WithoutCancel）完成落盘
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	rawOut := "BGP neighbor 10.0.0.1 state Established"
	out := hk.AfterExecute(canceledCtx, tool.ToolCall{ID: "c1", Name: "s1__display_bgp_peer"}, map[string]any{"vrf": "default"},
		tool.ToolResult{CallID: "c1", Name: "s1__display_bgp_peer", Content: rawOut})

	require.NoError(t, storeCtxErr, "Evidence 落盘须脱钩父 ctx 取消")
	require.NotNil(t, persisted)
	assert.True(t, strings.HasPrefix(persisted.EvidenceID, "ev_"))
	assert.Equal(t, 29, len(persisted.EvidenceID), "ev_ + 26 位 Crockford Base32 ULID")
	wantHash := sha256.Sum256([]byte(rawOut))
	assert.Equal(t, hex.EncodeToString(wantHash[:]), persisted.RawSHA256)
	assert.Equal(t, guardrailapi.SourceTypeMCP, persisted.SourceType)

	// 验证 spec 04 §3.2 冻结头部格式
	assert.True(t, strings.HasPrefix(out.Content, "[evidence_id: "+persisted.EvidenceID+" | tool: s1__display_bgp_peer | collected_at: "))
	assert.True(t, strings.HasSuffix(out.Content, "\n"+rawOut))
}

func TestEvidenceService_ListByRunAndConvMsgAndHelpers(t *testing.T) {
	now := time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC)
	runID := uint64(10)
	convID := uint64(5)
	msgID := uint64(9)
	st := &stubStore{
		listEvByRun: func(context.Context, uint64) ([]ToolEvidence, error) {
			return []ToolEvidence{{ID: 1, EvidenceID: "ev_1", RunID: &runID, SourceType: "mcp", SourceTool: "s1__a", CollectedAt: now}}, nil
		},
		listEvByMsg: func(context.Context, uint64, uint64) ([]ToolEvidence, error) {
			return []ToolEvidence{{ID: 2, EvidenceID: "ev_2", ConversationID: &convID, MessageID: &msgID, SourceType: "workflow_tool", SourceTool: "wf__check", CollectedAt: now}}, nil
		},
	}
	_, evSvc := New(st)

	byRun, err := evSvc.ListByRunID(context.Background(), 10)
	require.NoError(t, err)
	require.Len(t, byRun, 1)
	assert.Equal(t, "ev_1", byRun[0].EvidenceID)
	assert.NotNil(t, byRun[0].ArgsJSON)

	byMsg, err := evSvc.ListByConversationMessage(context.Background(), 5, 9)
	require.NoError(t, err)
	require.Len(t, byMsg, 1)
	assert.Equal(t, "ev_2", byMsg[0].EvidenceID)
	assert.Equal(t, "5", *byMsg[0].ConversationID)
	assert.Equal(t, "9", *byMsg[0].MessageID)

	assert.Equal(t, guardrailapi.SourceTypeWorkflowTool, resolveSourceType("", "wf__bgp"))
	assert.Equal(t, guardrailapi.SourceTypeSandbox, resolveSourceType("", "sandbox_analyze"))
	assert.Equal(t, guardrailapi.SourceTypeEdgeAgent, resolveSourceType("edge_agent", "s1__x"))
	s, trunc := truncateBytesUTF8("你好世界abc", 7)
	assert.True(t, trunc)
	assert.Equal(t, "你好", s, "UTF-8 截断不得裂半字")
}
