package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Karlsk/murmur/internal/platform/tool"
	workflowapi "github.com/Karlsk/murmur/internal/workflow/api"
)

// echoTaskGraph 构造一个纯 end 节点回显输入（或字段模板）的 task 工作流快照，零 LLM 交互。
func echoTaskGraph(id uint64, name, desc, status, wfType string, inputSchema *string, endOutput string) *graphSnapshot {
	wf := &Workflow{
		Name:         name,
		Description:  desc,
		StartNodeKey: "done",
		Status:       status,
		Type:         wfType,
		InputSchema:  inputSchema,
	}
	wf.ID = id
	return &graphSnapshot{
		wf: wf,
		nodes: []WorkflowNode{
			{NodeKey: "done", Type: string(workflowapi.NodeEnd), Config: `{"output":` + mustJSONStr(endOutput) + `}`},
		},
	}
}

func mustJSONStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func newToolSourceEnv(t *testing.T, graphs map[uint64]*graphSnapshot) (*nestedEnv, *int32) {
	t.Helper()
	env := newNestedEnv(t, graphs, singleGen("unused"))
	var listCalls int32
	env.st.listByIDsFn = func(ids []uint64) ([]Workflow, error) {
		atomic.AddInt32(&listCalls, 1)
		out := make([]Workflow, 0, len(ids))
		for _, id := range ids {
			if g, ok := graphs[id]; ok {
				out = append(out, *g.wf)
			}
		}
		return out, nil
	}
	return env, &listCalls
}

func TestWorkflowToolSource_ToolsSchemaAndFiltering(t *testing.T) {
	schemaJSON := `[
		{"name":"device","type":"string","required":true,"description":"设备名"},
		{"name":"threshold","type":"number","required":false,"description":"告警阈值","default":80},
		{"name":"dry_run","type":"boolean","required":true,"description":"是否演练"}
	]`
	graphs := map[uint64]*graphSnapshot{
		10: echoTaskGraph(10, "巡检任务", "执行 BGP 巡检", "published", "task", strPtr(schemaJSON), `{{input}}`),
		11: echoTaskGraph(11, "纯文本任务", "", "published", "task", nil, `{{input}}`),
		12: echoTaskGraph(12, "草稿任务", "不可见", "draft", "task", nil, `{{input}}`),
		13: echoTaskGraph(13, "停用任务", "不可见", "disabled", "task", nil, `{{input}}`),
		14: echoTaskGraph(14, "对话流", "非 task 不可见", "published", "chat", nil, `{{input}}`),
	}
	env, listCalls := newToolSourceEnv(t, graphs)
	src := env.svc.ToolSourceFor([]uint64{10, 11, 10, 12, 13, 14, 999})

	defs, err := src.Tools(context.Background())
	require.NoError(t, err)
	require.Len(t, defs, 2, "仅放行 published && task，且去重保序")
	assert.Equal(t, int32(1), atomic.LoadInt32(listCalls))

	assert.Equal(t, "wf__10", defs[0].Name)
	assert.Equal(t, "执行 BGP 巡检", defs[0].Description)
	var s10 map[string]any
	require.NoError(t, json.Unmarshal(defs[0].InputSchema, &s10))
	assert.Equal(t, "object", s10["type"])
	props := s10["properties"].(map[string]any)
	assert.Equal(t, map[string]any{"type": "string", "description": "设备名"}, props["device"])
	assert.Equal(t, map[string]any{"type": "number", "description": "告警阈值"}, props["threshold"])
	assert.Equal(t, map[string]any{"type": "boolean", "description": "是否演练"}, props["dry_run"])
	assert.ElementsMatch(t, []any{"device", "dry_run"}, s10["required"].([]any))

	assert.Equal(t, "wf__11", defs[1].Name)
	assert.Equal(t, "纯文本任务", defs[1].Description, "description 为空时回退 name")
	assert.JSONEq(t, `{"type":"object","properties":{"input":{"type":"string"}},"required":["input"]}`, string(defs[1].InputSchema))

	// 二次读取命中单轮内存缓存，不重复查库
	defs2, err := src.Tools(context.Background())
	require.NoError(t, err)
	assert.Len(t, defs2, 2)
	assert.Equal(t, int32(1), atomic.LoadInt32(listCalls))
}

func TestWorkflowToolSource_EmptyIDsAndErrorRetry(t *testing.T) {
	env, listCalls := newToolSourceEnv(t, map[uint64]*graphSnapshot{})
	emptySrc := env.svc.ToolSourceFor(nil)
	defs, err := emptySrc.Tools(context.Background())
	require.NoError(t, err)
	assert.Empty(t, defs)
	assert.Equal(t, int32(0), atomic.LoadInt32(listCalls), "空 IDs 零查库")

	// DB 故障不缓存，后续重试成功
	boom := errors.New("db down")
	var attempts int32
	graphs := map[uint64]*graphSnapshot{
		21: echoTaskGraph(21, "恢复任务", "desc", "published", "task", nil, `{{input}}`),
	}
	env2 := newNestedEnv(t, graphs, singleGen("unused"))
	env2.st.listByIDsFn = func(ids []uint64) ([]Workflow, error) {
		if atomic.AddInt32(&attempts, 1) == 1 {
			return nil, boom
		}
		return []Workflow{*graphs[21].wf}, nil
	}
	src := env2.svc.ToolSourceFor([]uint64{21})
	_, err = src.Tools(context.Background())
	require.ErrorIs(t, err, boom)

	defs, err = src.Tools(context.Background())
	require.NoError(t, err)
	require.Len(t, defs, 1)
	assert.Equal(t, "wf__21", defs[0].Name)
}

func TestWorkflowToolSource_ConcurrentEnsureSingleLoad(t *testing.T) {
	graphs := map[uint64]*graphSnapshot{
		31: echoTaskGraph(31, "并发任务", "desc", "published", "task", nil, `{{input}}`),
	}
	env, listCalls := newToolSourceEnv(t, graphs)
	src := env.svc.ToolSourceFor([]uint64{31})

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defs, err := src.Tools(context.Background())
			assert.NoError(t, err)
			assert.Len(t, defs, 1)
		}()
	}
	wg.Wait()
	assert.Equal(t, int32(1), atomic.LoadInt32(listCalls), "并发 ensure 只查一次库")
}

func TestWorkflowToolSource_InvokeEmptySchemaUnpacksInputVerbatim(t *testing.T) {
	graphs := map[uint64]*graphSnapshot{
		21: echoTaskGraph(21, "文本回显", "回显文本", "published", "task", nil, `{{input}}`),
	}
	env, _ := newToolSourceEnv(t, graphs)
	src := env.svc.ToolSourceFor([]uint64{21})

	rawText := "机房 \"A\"\n第二行\\path"
	argsBytes, err := json.Marshal(map[string]string{"input": rawText})
	require.NoError(t, err)

	res := src.Invoke(context.Background(), tool.ToolCall{
		ID:        "call_raw_1",
		Name:      "wf__21",
		Arguments: argsBytes,
	})
	assert.False(t, res.IsError, res.Content)
	assert.Equal(t, "call_raw_1", res.CallID)
	assert.Equal(t, "wf__21", res.Name)
	assert.Equal(t, rawText, res.Content, "空 schema 须解包 args[input] 原文，严禁双重 JSON 包裹")
	require.Len(t, env.runs, 1)
	assert.Equal(t, "tool", env.runs[0].TriggerSource)
}

func TestWorkflowToolSource_InvokeStructuredSchemaAndDefaults(t *testing.T) {
	schemaJSON := `[
		{"name":"device","type":"string","required":true,"description":"设备"},
		{"name":"threshold","type":"number","required":false,"description":"阈值","default":80},
		{"name":"dry_run","type":"boolean","required":true,"description":"演练"}
	]`
	graphs := map[uint64]*graphSnapshot{
		22: echoTaskGraph(22, "结构化巡检", "巡检", "published", "task", strPtr(schemaJSON),
			`{{input.device}}|{{input.threshold}}|{{input.dry_run}}`),
	}
	env, _ := newToolSourceEnv(t, graphs)
	src := env.svc.ToolSourceFor([]uint64{22})

	res := src.Invoke(context.Background(), tool.ToolCall{
		ID:        "call_struct_1",
		Name:      "wf__22",
		Arguments: json.RawMessage(`{"device":"sw-core-01","dry_run":true}`),
	})
	assert.False(t, res.IsError, res.Content)
	assert.Equal(t, "sw-core-01|80|true", res.Content, "缺省 optional 字段应补默认值，bool/number 保持原类型")
	require.Len(t, env.runs, 1)
	assert.Equal(t, "tool", env.runs[0].TriggerSource)
}

func TestWorkflowToolSource_InvokeRejectsInvalidArgsAndUnauthorizedNames(t *testing.T) {
	schemaJSON := `[{"name":"count","type":"number","required":true,"description":"数量"}]`
	graphs := map[uint64]*graphSnapshot{
		21: echoTaskGraph(21, "文本任务", "desc", "published", "task", nil, `{{input}}`),
		22: echoTaskGraph(22, "计数任务", "desc", "published", "task", strPtr(schemaJSON), `{{input.count}}`),
		99: echoTaskGraph(99, "未授权任务", "desc", "published", "task", nil, `{{input}}`),
	}
	env, _ := newToolSourceEnv(t, graphs)
	src := env.svc.ToolSourceFor([]uint64{21, 22})

	cases := []struct {
		name string
		call tool.ToolCall
	}{
		{"未授权 ID 名不得路由", tool.ToolCall{ID: "c1", Name: "wf__99", Arguments: json.RawMessage(`{"input":"hi"}`)}},
		{"未知工具名", tool.ToolCall{ID: "c2", Name: "wf__unknown", Arguments: json.RawMessage(`{"input":"hi"}`)}},
		{"空 schema 缺 input", tool.ToolCall{ID: "c3", Name: "wf__21", Arguments: json.RawMessage(`{}`)}},
		{"空 schema input 为 null", tool.ToolCall{ID: "c4", Name: "wf__21", Arguments: json.RawMessage(`{"input":null}`)}},
		{"空 schema input 非字符串", tool.ToolCall{ID: "c5", Name: "wf__21", Arguments: json.RawMessage(`{"input":123}`)}},
		{"结构化 schema 缺 required", tool.ToolCall{ID: "c6", Name: "wf__22", Arguments: json.RawMessage(`{}`)}},
		{"结构化 schema 字段类型错误", tool.ToolCall{ID: "c7", Name: "wf__22", Arguments: json.RawMessage(`{"count":"not-a-number"}`)}},
		{"参数非 JSON 对象", tool.ToolCall{ID: "c8", Name: "wf__22", Arguments: json.RawMessage(`[1,2]`)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := src.Invoke(context.Background(), tc.call)
			assert.True(t, res.IsError, "应返回 IsError")
			assert.Equal(t, tc.call.ID, res.CallID)
			assert.Equal(t, tc.call.Name, res.Name)
			assert.NotEmpty(t, res.Content)
		})
	}
	assert.Empty(t, env.runs, "全部非法调用均不得触发执行")
}

func TestWorkflowToolSource_InvokeDisabledAfterLoadReturnsIsError(t *testing.T) {
	graphs := map[uint64]*graphSnapshot{
		25: echoTaskGraph(25, "会停用的任务", "desc", "published", "task", nil, `{{input}}`),
	}
	env, _ := newToolSourceEnv(t, graphs)
	src := env.svc.ToolSourceFor([]uint64{25})

	defs, err := src.Tools(context.Background())
	require.NoError(t, err)
	require.Len(t, defs, 1)

	// 清单加载后被管理员停用
	graphs[25].wf.Status = string(workflowapi.StatusDisabled)

	res := src.Invoke(context.Background(), tool.ToolCall{
		ID:        "call_disabled",
		Name:      "wf__25",
		Arguments: json.RawMessage(`{"input":"check"}`),
	})
	assert.True(t, res.IsError)
	assert.Equal(t, "call_disabled", res.CallID)
	assert.Equal(t, "wf__25", res.Name)
	assert.Contains(t, strings.ToLower(res.Content), "disabled")
	assert.Empty(t, env.runs, "把关拒绝不落运行记录")
}
