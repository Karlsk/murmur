package tool

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubHook struct {
	before func(ctx context.Context, call ToolCall, args map[string]any) (context.Context, HookDecision, error)
	after  func(ctx context.Context, call ToolCall, args map[string]any, res ToolResult) ToolResult
}

func (s *stubHook) BeforeExecute(ctx context.Context, call ToolCall, args map[string]any) (context.Context, HookDecision, error) {
	if s.before != nil {
		return s.before(ctx, call, args)
	}
	return ctx, HookDecision{Action: HookAllow}, nil
}

func (s *stubHook) AfterExecute(ctx context.Context, call ToolCall, args map[string]any, res ToolResult) ToolResult {
	if s.after != nil {
		return s.after(ctx, call, args, res)
	}
	return res
}

func TestHookActionConstants(t *testing.T) {
	assert.Equal(t, HookAction("allow"), HookAllow)
	assert.Equal(t, HookAction("ask"), HookAsk)
	assert.Equal(t, HookAction("deny"), HookDeny)
}

func TestToolHookContract(t *testing.T) {
	type ctxKey struct{}
	var h ToolHook = &stubHook{
		before: func(ctx context.Context, call ToolCall, args map[string]any) (context.Context, HookDecision, error) {
			return context.WithValue(ctx, ctxKey{}, "tagged"), HookDecision{
				Action:    HookAsk,
				Reason:    "high risk change",
				RiskLevel: "L2_HIGH_CHANGE",
				RuleID:    42,
			}, nil
		},
		after: func(ctx context.Context, call ToolCall, args map[string]any, res ToolResult) ToolResult {
			if v, _ := ctx.Value(ctxKey{}).(string); v == "tagged" {
				res.Content = "[evidence_id: ev_1] " + res.Content
			}
			return res
		},
	}

	call := ToolCall{ID: "c1", Name: "net__bgp", Arguments: json.RawMessage(`{"peer":"10.0.0.1"}`)}
	args := map[string]any{"peer": "10.0.0.1"}

	nextCtx, dec, err := h.BeforeExecute(context.Background(), call, args)
	require.NoError(t, err)
	assert.Equal(t, HookAsk, dec.Action)
	assert.Equal(t, "high risk change", dec.Reason)
	assert.Equal(t, "L2_HIGH_CHANGE", dec.RiskLevel)
	assert.Equal(t, uint64(42), dec.RuleID)

	out := h.AfterExecute(nextCtx, call, args, ToolResult{CallID: "c1", Name: "net__bgp", Content: "ok"})
	assert.Equal(t, "[evidence_id: ev_1] ok", out.Content)
}
