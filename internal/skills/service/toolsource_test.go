package service

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Karlsk/murmur/internal/platform/tool"
)

func TestResolveForAgent_AndUseSkillToolSource(t *testing.T) {
	skillA := Skill{Name: "bgp-peer-diagnosis", Description: "BGP 排错", Body: "# BGP Full SOP", ContentHash: "ha", Version: 2, Enabled: true}
	skillA.ID = 1
	skillDisabled := Skill{Name: "disabled-sop", Description: "已停用", Body: "# Secret Disabled", ContentHash: "hb", Version: 1, Enabled: false}
	skillDisabled.ID = 2

	var queriedIDs []uint64
	st := &stubStore{
		listByIDsFn: func(_ context.Context, ids []uint64) ([]Skill, error) {
			queriedIDs = ids
			return []Skill{skillA, skillDisabled}, nil
		},
	}
	svc := New(st)

	// 传重复 ID [1, 2, 1]：应去重，且仅返回 enabled=true 的 skillA
	summaries, src, err := svc.ResolveForAgent(context.Background(), []uint64{1, 2, 1})
	require.NoError(t, err)
	assert.Equal(t, []uint64{1, 2}, queriedIDs)
	require.Len(t, summaries, 1)
	assert.Equal(t, "1", summaries[0].ID)
	assert.Equal(t, "bgp-peer-diagnosis", summaries[0].Name)

	// 校验暴露的工具定义与冻结 Schema
	defs, err := src.Tools(context.Background())
	require.NoError(t, err)
	require.Len(t, defs, 1)
	assert.Equal(t, "use_skill", defs[0].Name)
	assert.JSONEq(t, `{"type":"object","properties":{"skill_name":{"type":"string"}},"required":["skill_name"]}`, string(defs[0].InputSchema))

	// 可被 platform/tool.NewRegistry 合法入册
	reg, err := tool.NewRegistry(context.Background(), src)
	require.NoError(t, err)

	// 合法读取白名单启用技能
	okRes := reg.Invoke(context.Background(), tool.ToolCall{
		ID:        "c1",
		Name:      "use_skill",
		Arguments: json.RawMessage(`{"skill_name":"bgp-peer-diagnosis"}`),
	})
	assert.False(t, okRes.IsError)
	assert.Equal(t, "c1", okRes.CallID)
	assert.Equal(t, "use_skill", okRes.Name)
	assert.Equal(t, "# BGP Full SOP", okRes.Content)

	// 越权读取已停用技能 → IsError=true 且绝不泄露正文
	disabledRes := reg.Invoke(context.Background(), tool.ToolCall{
		ID:        "c2",
		Name:      "use_skill",
		Arguments: json.RawMessage(`{"skill_name":"disabled-sop"}`),
	})
	assert.True(t, disabledRes.IsError)
	assert.Equal(t, "skill not allowed or not found", disabledRes.Content)
	assert.NotContains(t, disabledRes.Content, "Secret Disabled")

	// 越权读取未绑定技能 → IsError=true
	unboundRes := reg.Invoke(context.Background(), tool.ToolCall{
		ID:        "c3",
		Name:      "use_skill",
		Arguments: json.RawMessage(`{"skill_name":"other-secret-skill"}`),
	})
	assert.True(t, unboundRes.IsError)
	assert.Equal(t, "skill not allowed or not found", unboundRes.Content)

	// 非法 JSON / 空 skill_name / 未知工具名 → IsError=true
	badJSON := src.Invoke(context.Background(), tool.ToolCall{ID: "c4", Name: "use_skill", Arguments: json.RawMessage(`{bad`)})
	assert.True(t, badJSON.IsError)
	emptyName := src.Invoke(context.Background(), tool.ToolCall{ID: "c5", Name: "use_skill", Arguments: json.RawMessage(`{"skill_name":""}`)})
	assert.True(t, emptyName.IsError)
	wrongTool := src.Invoke(context.Background(), tool.ToolCall{ID: "c6", Name: "other_tool", Arguments: json.RawMessage(`{}`)})
	assert.True(t, wrongTool.IsError)

	// 并发调用零竞态
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := src.Invoke(context.Background(), tool.ToolCall{
				ID: "cx", Name: "use_skill", Arguments: json.RawMessage(`{"skill_name":"bgp-peer-diagnosis"}`),
			})
			assert.False(t, r.IsError)
			assert.Equal(t, "# BGP Full SOP", r.Content)
		}()
	}
	wg.Wait()
}

func TestResolveForAgent_EmptyOrAllDisabledExposesNoTools(t *testing.T) {
	svc := New(&stubStore{})
	summaries, src, err := svc.ResolveForAgent(context.Background(), nil)
	require.NoError(t, err)
	require.NotNil(t, summaries)
	assert.Empty(t, summaries)

	defs, err := src.Tools(context.Background())
	require.NoError(t, err)
	assert.Empty(t, defs, "无可用技能时不应暴露 use_skill 工具")
}
