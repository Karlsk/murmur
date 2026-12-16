package service

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Karlsk/murmur/internal/platform/tool"
)

type stubInnerWFSource struct {
	defs     []tool.ToolDef
	err      error
	invokeFn func(ctx context.Context, call tool.ToolCall) tool.ToolResult
	lastCall tool.ToolCall
}

func (s *stubInnerWFSource) Tools(_ context.Context) ([]tool.ToolDef, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.defs, nil
}

func (s *stubInnerWFSource) Invoke(ctx context.Context, call tool.ToolCall) tool.ToolResult {
	s.lastCall = call
	if s.invokeFn != nil {
		return s.invokeFn(ctx, call)
	}
	return tool.ToolResult{CallID: call.ID, Name: call.Name, Content: "ok:" + call.Name}
}

type stubWFSourceFactory struct {
	sources map[string]*stubInnerWFSource
	gotIDs  []uint64
	buildFn func(ids []uint64) tool.Source
}

func (f *stubWFSourceFactory) ToolSourceFor(ids []uint64) tool.Source {
	f.gotIDs = append([]uint64(nil), ids...)
	if f.buildFn != nil {
		return f.buildFn(ids)
	}
	defs := make([]tool.ToolDef, 0, len(ids))
	for _, id := range ids {
		defs = append(defs, tool.ToolDef{
			Name:        fmt.Sprintf("wf__%d", id),
			Description: fmt.Sprintf("wf %d", id),
			InputSchema: json.RawMessage(`{"type":"object","properties":{"input":{"type":"string"}},"required":["input"]}`),
		})
	}
	src := &stubInnerWFSource{defs: defs}
	if f.sources == nil {
		f.sources = map[string]*stubInnerWFSource{}
	}
	f.sources["last"] = src
	return src
}

func TestBuildWorkflowToolSource_AliasRoutingAndIsolation(t *testing.T) {
	t.Run("设置 tool_alias 后仅公开别名，反向路由回 wf__id 并还原公开名与 CallID", func(t *testing.T) {
		st := &stubStore{
			listWorkflowTools: func(_ context.Context, agentID uint64) ([]AgentWorkflowTool, error) {
				if agentID == 1 {
					return []AgentWorkflowTool{
						{AgentID: 1, WorkflowID: 21, ToolAlias: "bgp_inspect"},
						{AgentID: 1, WorkflowID: 22, ToolAlias: ""},
					}, nil
				}
				return []AgentWorkflowTool{
					{AgentID: 2, WorkflowID: 31, ToolAlias: "bgp_inspect"},
				}, nil
			},
		}
		fac1 := &stubWFSourceFactory{}
		src1 := BuildWorkflowToolSource(st, fac1, 1, []uint64{21, 22})
		defs1, err := src1.Tools(context.Background())
		require.NoError(t, err)
		require.Len(t, defs1, 2)
		assert.Equal(t, "wf__bgp_inspect", defs1[0].Name)
		assert.Equal(t, "wf__22", defs1[1].Name)

		// 调用公开别名路由回 wf__21，返回值 Name 恢复为 wf__bgp_inspect
		res := src1.Invoke(context.Background(), tool.ToolCall{
			ID:        "c1",
			Name:      "wf__bgp_inspect",
			Arguments: json.RawMessage(`{"input":"r1"}`),
		})
		assert.False(t, res.IsError)
		assert.Equal(t, "c1", res.CallID)
		assert.Equal(t, "wf__bgp_inspect", res.Name)
		assert.Equal(t, "ok:wf__21", res.Content)
		assert.Equal(t, "wf__21", fac1.sources["last"].lastCall.Name)

		// 已设别名时不得用原名 wf__21 绕过
		resBypass := src1.Invoke(context.Background(), tool.ToolCall{
			ID:        "c2",
			Name:      "wf__21",
			Arguments: json.RawMessage(`{"input":"r1"}`),
		})
		assert.True(t, resBypass.IsError)
		assert.Equal(t, "c2", resBypass.CallID)

		// 不同专家用同一别名各自路由到自己的 workflow
		fac2 := &stubWFSourceFactory{}
		src2 := BuildWorkflowToolSource(st, fac2, 2, []uint64{31})
		res2 := src2.Invoke(context.Background(), tool.ToolCall{
			ID:        "c3",
			Name:      "wf__bgp_inspect",
			Arguments: json.RawMessage(`{"input":"r1"}`),
		})
		assert.False(t, res2.IsError)
		assert.Equal(t, "ok:wf__31", res2.Content)
	})

	t.Run("过期授权清单取当前绑定交集过滤已解绑项", func(t *testing.T) {
		st := &stubStore{
			listWorkflowTools: func(context.Context, uint64) ([]AgentWorkflowTool, error) {
				return []AgentWorkflowTool{{AgentID: 1, WorkflowID: 21}}, nil
			},
		}
		fac := &stubWFSourceFactory{}
		src := BuildWorkflowToolSource(st, fac, 1, []uint64{21, 99})
		defs, err := src.Tools(context.Background())
		require.NoError(t, err)
		require.Len(t, defs, 1)
		assert.Equal(t, []uint64{21}, fac.gotIDs, "仅向 workflow 传交集 ID")
	})

	t.Run("同专家两项别名重名或非法字符阻止清单建立", func(t *testing.T) {
		stDup := &stubStore{
			listWorkflowTools: func(context.Context, uint64) ([]AgentWorkflowTool, error) {
				return []AgentWorkflowTool{
					{AgentID: 1, WorkflowID: 21, ToolAlias: "dup"},
					{AgentID: 1, WorkflowID: 22, ToolAlias: "dup"},
				}, nil
			},
		}
		_, err := BuildWorkflowToolSource(stDup, &stubWFSourceFactory{}, 1, []uint64{21, 22}).Tools(context.Background())
		require.Error(t, err)

		stBad := &stubStore{
			listWorkflowTools: func(context.Context, uint64) ([]AgentWorkflowTool, error) {
				return []AgentWorkflowTool{{AgentID: 1, WorkflowID: 21, ToolAlias: "bad alias!"}}, nil
			},
		}
		_, err = BuildWorkflowToolSource(stBad, &stubWFSourceFactory{}, 1, []uint64{21}).Tools(context.Background())
		require.Error(t, err)
	})
}
