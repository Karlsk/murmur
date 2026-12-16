package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// 钉住测试：哨兵 code、应用层常量（与 DB CHECK / 前端枚举对齐）防漂移；
// 响应 JSON 形态（id 字符串化、空列表返 []）防前端契约被无意改坏。

// jsonTime 测试用固定时间（BaseSchema 时间字段只需非零可序列化）。
var jsonTime = time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)

func TestConstantsPinned(t *testing.T) {
	// 哨兵 code = Error() 字符串，与 CLAUDE.md 错误码表命名空间一致。
	assert.Equal(t, "AGENT_NOT_FOUND", ErrAgentNotFound.Error())
	assert.Equal(t, "TOOL_NOT_FOUND", ErrToolNotFound.Error())
	assert.Equal(t, "KNOWLEDGE_BASE_NOT_FOUND", ErrKnowledgeBaseNotFound.Error())
	assert.Equal(t, "AGENT_TEST_TRACE_NOT_FOUND", ErrTestTraceNotFound.Error())

	// 温度边界与 migrations 00004 的 CHECK (temperature BETWEEN 0 AND 2) 对齐。
	assert.Equal(t, 0.0, TemperatureMin)
	assert.Equal(t, 2.0, TemperatureMax)
	assert.Equal(t, 0.7, DefaultTemperature)

	// 上下文轮数边界与 migrations 00009 的 DEFAULT 10 / binding 1-100 对齐。
	assert.Equal(t, 1, MaxContextTurnsMin)
	assert.Equal(t, 100, MaxContextTurnsMax)
	assert.Equal(t, 10, DefaultMaxContextTurns)

	// 绑定上限 = 64（swarm-phase1 spec 03：放宽自 10，支持多工具专家；
	// binding tag max=64 与本常量对齐）。
	assert.Equal(t, 64, MaxToolBindings)
	assert.Equal(t, 32, MaxMCPServerBindings)
	assert.Equal(t, 32, MaxSkillBindings)
	assert.Equal(t, 32, MaxWorkflowToolBindings)
	assert.Equal(t, 1, MaxRoundsMin)
	assert.Equal(t, 32, MaxRoundsMax)
	assert.Equal(t, 8, DefaultMaxRounds)
	assert.Equal(t, "specialist", DefaultRole)
	assert.Equal(t, "local_react", DefaultRuntimeKind)

	// KB 绑定上限 = ragapi.MaxRetrieveKBs（绑超则 chat 检索必撞 kb_ids 上限，绑定期挡）。
	assert.Equal(t, 10, MaxKBBindings)
}

func TestValidateAgent_Create(t *testing.T) {
	newReq := func(mutate func(*CreateAgentReq)) CreateAgentReq {
		r := CreateAgentReq{Name: "客服助手", ModelID: 5}
		mutate(&r)
		return r
	}

	t.Run("最小合法", func(t *testing.T) {
		assert.NoError(t, newReq(func(*CreateAgentReq) {}).Validate())
	})
	t.Run("备用模型等于主模型被拒", func(t *testing.T) {
		r := newReq(func(r *CreateAgentReq) { fb := uint64(5); r.FallbackModelID = &fb })
		assert.ErrorContains(t, r.Validate(), "fallback_model_id")
	})
	t.Run("备用模型不同则合法", func(t *testing.T) {
		r := newReq(func(r *CreateAgentReq) { fb := uint64(6); r.FallbackModelID = &fb })
		assert.NoError(t, r.Validate())
	})
	t.Run("tool_ids 重复被拒", func(t *testing.T) {
		r := newReq(func(r *CreateAgentReq) { r.ToolIDs = []uint64{10, 12, 10} })
		assert.ErrorContains(t, r.Validate(), "重复")
	})
	t.Run("tool_ids 不重复则合法", func(t *testing.T) {
		r := newReq(func(r *CreateAgentReq) { r.ToolIDs = []uint64{10, 12} })
		assert.NoError(t, r.Validate())
	})
	t.Run("knowledge_base_ids 重复被拒", func(t *testing.T) {
		r := newReq(func(r *CreateAgentReq) { r.KnowledgeBaseIDs = []uint64{7, 8, 7} })
		assert.ErrorContains(t, r.Validate(), "重复")
	})
	t.Run("knowledge_base_ids 不重复则合法", func(t *testing.T) {
		r := newReq(func(r *CreateAgentReq) { r.KnowledgeBaseIDs = []uint64{7, 8} })
		assert.NoError(t, r.Validate())
	})
}

func TestValidateAgent_Update(t *testing.T) {
	t.Run("缺 id 被拒", func(t *testing.T) {
		r := UpdateAgentReq{Name: "客服助手", ModelID: 5}
		assert.ErrorContains(t, r.Validate(), "id 必填")
	})
	t.Run("带 id 合法", func(t *testing.T) {
		r := UpdateAgentReq{ID: 1, Name: "客服助手", ModelID: 5}
		assert.NoError(t, r.Validate())
	})
}

// ---- 工具绑定（mcp server 管理批：PUT /agents/{id}/mcp-tools 全量替换）----

func TestValidateBindTools(t *testing.T) {
	t.Run("缺 id 被拒", func(t *testing.T) {
		r := BindToolsReq{ToolIDs: []uint64{10}}
		assert.ErrorContains(t, r.Validate(), "id 必填")
	})
	t.Run("空数组合法（= 解绑全部）", func(t *testing.T) {
		r := BindToolsReq{ID: 1}
		assert.NoError(t, r.Validate())
	})
	t.Run("tool_ids 重复被拒", func(t *testing.T) {
		r := BindToolsReq{ID: 1, ToolIDs: []uint64{10, 12, 10}}
		assert.ErrorContains(t, r.Validate(), "重复")
	})
	t.Run("去重后合法", func(t *testing.T) {
		r := BindToolsReq{ID: 1, ToolIDs: []uint64{10, 12}}
		assert.NoError(t, r.Validate())
	})
}

func TestBindToolsSchema_JSON(t *testing.T) {
	t.Run("tool_ids 字符串化", func(t *testing.T) {
		b, err := json.Marshal(BindToolsSchema{ToolIDs: []string{"10", "12"}})
		assert.NoError(t, err)
		var m map[string]any
		assert.NoError(t, json.Unmarshal(b, &m))
		assert.Equal(t, []any{"10", "12"}, m["tool_ids"])
	})
	t.Run("nil ToolIDs 序列化为 null——service 必须保证非 nil（空绑定返 []）", func(t *testing.T) {
		b, err := json.Marshal(BindToolsSchema{})
		assert.NoError(t, err)
		var m map[string]any
		assert.NoError(t, json.Unmarshal(b, &m))
		assert.Nil(t, m["tool_ids"])
	})
}

// ---- workflow 绑定（spec 05：可空外键，Create/PUT 字段化）----

func TestWorkflowID_ReqJSON(t *testing.T) {
	// 请求侧数值进：缺省 / null 均为 nil（PUT 全量语义下 = 解绑），显式传值为指针；
	// CreateAgentReq / UpdateAgentReq 两处同款（impl spec 05 §4.2）。
	unmarshal := func(body string) (create CreateAgentReq, update UpdateAgentReq) {
		assert.NoError(t, json.Unmarshal([]byte(body), &create))
		assert.NoError(t, json.Unmarshal([]byte(body), &update))
		return
	}

	absentC, absentU := unmarshal(`{"name":"x","model_id":5}`)
	assert.Nil(t, absentC.WorkflowID, "Create 缺省 = 不绑定")
	assert.Nil(t, absentU.WorkflowID, "Update 缺省 = 解绑（PUT 全量提交约定）")

	nullC, nullU := unmarshal(`{"name":"x","model_id":5,"workflow_id":null}`)
	assert.Nil(t, nullC.WorkflowID, "Create 显式 null = 不绑定")
	assert.Nil(t, nullU.WorkflowID, "Update 显式 null = 解绑")

	boundC, boundU := unmarshal(`{"name":"x","model_id":5,"workflow_id":3}`)
	if assert.NotNil(t, boundC.WorkflowID, "Create 带 workflow_id 落指针") {
		assert.Equal(t, uint64(3), *boundC.WorkflowID)
	}
	if assert.NotNil(t, boundU.WorkflowID, "Update 带 workflow_id 落指针") {
		assert.Equal(t, uint64(3), *boundU.WorkflowID)
	}
}

func TestWorkflowID_SchemaJSON(t *testing.T) {
	// 响应侧字符串化外键（JS 2^53 精度保护），null=未绑定——与 fallback_model_id 同款两态。
	t.Run("未绑定 → null", func(t *testing.T) {
		b, err := json.Marshal(AgentSchema{})
		assert.NoError(t, err)
		var m map[string]any
		assert.NoError(t, json.Unmarshal(b, &m))
		assert.Nil(t, m["workflow_id"], "存量 agent 默认态 → null")
	})
	t.Run("已绑定 → 字符串化", func(t *testing.T) {
		wid := "3"
		b, err := json.Marshal(AgentSchema{WorkflowID: &wid})
		assert.NoError(t, err)
		var m map[string]any
		assert.NoError(t, json.Unmarshal(b, &m))
		assert.Equal(t, "3", m["workflow_id"])
	})
}

func TestValidateAgent_WorkflowID(t *testing.T) {
	// 拍板 C2 叠加语义：workflow_id 无跨字段规则，带值不影响 Validate，
	// 且与 tool_ids / knowledge_base_ids 并存合法（零新增规则）。
	wid := uint64(3)
	c := CreateAgentReq{Name: "客服助手", ModelID: 5, WorkflowID: &wid,
		ToolIDs: []uint64{10}, KnowledgeBaseIDs: []uint64{7}}
	assert.NoError(t, c.Validate())

	u := UpdateAgentReq{ID: 1, Name: "客服助手", ModelID: 5, WorkflowID: &wid}
	assert.NoError(t, u.Validate())
}

func TestAgentSchema_JSON(t *testing.T) {
	// 响应形态：id / model_id 字符串化，可空字段显式 null，snake_case 字段名。
	s := AgentSchema{}
	s.ID = "42"
	s.CreatedAt = jsonTime
	s.Name = "客服助手"
	s.ModelID = "5"
	s.Temperature = 0.7
	s.MaxContextTurns = 10
	s.Enabled = true

	b, err := json.Marshal(s)
	assert.NoError(t, err)
	var m map[string]any
	assert.NoError(t, json.Unmarshal(b, &m))

	assert.Equal(t, "42", m["id"])
	assert.Equal(t, "5", m["model_id"])
	assert.Equal(t, "客服助手", m["name"])
	assert.Equal(t, 0.7, m["temperature"])
	assert.Equal(t, float64(10), m["max_context_turns"])
	assert.Equal(t, true, m["enabled"])
	assert.Nil(t, m["fallback_model_id"], "未设置备用模型 → null")
	assert.Nil(t, m["max_output_tokens"], "跟随模型默认 → null")
	assert.Contains(t, m, "created_at")
	assert.Contains(t, m, "updated_at")
}

func TestAgentListItem_JSON(t *testing.T) {
	// 列表项 = AgentSchema 展平 + 聚合列；悬空引用 ModelName=""（前端 fallback model_id）。
	it := AgentListItem{ModelName: "gpt-4o", ToolCount: 2, KBCount: 1}
	it.ID = "1"
	it.ModelID = "5"
	b, err := json.Marshal(it)
	assert.NoError(t, err)
	var m map[string]any
	assert.NoError(t, json.Unmarshal(b, &m))

	assert.Equal(t, "gpt-4o", m["model_name"], "聚合列展平在列表项上")
	assert.Equal(t, float64(2), m["tool_count"])
	assert.Equal(t, float64(1), m["kb_count"])
	assert.Contains(t, m, "name", "嵌入 AgentSchema 字段展平")
	assert.Contains(t, m, "enabled")
}

func TestAgentDetailSchema_JSONToolIDs(t *testing.T) {
	t.Run("绑定列表字符串化", func(t *testing.T) {
		d := AgentDetailSchema{ToolIDs: []string{"10", "12"}}
		d.ID = "1"
		b, err := json.Marshal(d)
		assert.NoError(t, err)
		var m map[string]any
		assert.NoError(t, json.Unmarshal(b, &m))

		tools, ok := m["tool_ids"].([]any)
		assert.True(t, ok, "tool_ids 是数组")
		assert.Equal(t, []any{"10", "12"}, tools)
		// 嵌入展平：detail 同时含 agent 自身字段。
		assert.Contains(t, m, "name")
		assert.Contains(t, m, "system_prompt")
	})
	t.Run("nil ToolIDs 序列化为 null——service 必须保证非 nil", func(t *testing.T) {
		// 此钉住测试描述契约责任：空绑定必须返 [] 不返 null（接口规范《空值约定》）。
		// service 的 toSchema 负责初始化切片；这里断言 nil 的危险形态，防止有人删掉初始化逻辑。
		d := AgentDetailSchema{}
		b, err := json.Marshal(d)
		assert.NoError(t, err)
		var m map[string]any
		assert.NoError(t, json.Unmarshal(b, &m))
		assert.Nil(t, m["tool_ids"], "nil 切片会序列化成 null——toSchema 必须用 make 初始化")
		assert.Nil(t, m["knowledge_base_ids"], "同上——toDetailSchema 必须用 make 初始化")
		assert.Nil(t, m["mcp_server_ids"], "同上——toDetailSchema 必须用 make 初始化")
		assert.Nil(t, m["skill_ids"], "同上——toDetailSchema 必须用 make 初始化")
	})
}

func TestValidateAgent_SpecialistUpgradeFields(t *testing.T) {
	newReq := func(mutate func(*CreateAgentReq)) CreateAgentReq {
		r := CreateAgentReq{Name: "BGP 路由专家", ModelID: 5}
		mutate(&r)
		return r
	}

	t.Run("全量合法新字段与64工具上限通过", func(t *testing.T) {
		rounds := 16
		pgID := uint64(3)
		tools := make([]uint64, 64)
		for i := range tools {
			tools[i] = uint64(i + 1)
		}
		r := newReq(func(r *CreateAgentReq) {
			r.Role = "coordinator"
			r.RuntimeKind = "local_react"
			r.WhenToUse = "负责根因拆解与专家编排"
			r.MaxRounds = &rounds
			r.PermissionGroupID = &pgID
			r.ToolIDs = tools
			r.MCPServerIDs = []uint64{1, 2}
			r.SkillIDs = []uint64{10, 20}
			r.Labels = map[string]string{"domain": "bgp"}
		})
		assert.NoError(t, r.Validate())
	})
	t.Run("tool_ids 超 64 个被拒", func(t *testing.T) {
		tools := make([]uint64, 65)
		for i := range tools {
			tools[i] = uint64(i + 1)
		}
		r := newReq(func(r *CreateAgentReq) { r.ToolIDs = tools })
		assert.ErrorContains(t, r.Validate(), "tool_ids")
	})
	t.Run("非法 role 被拒", func(t *testing.T) {
		r := newReq(func(r *CreateAgentReq) { r.Role = "superadmin" })
		assert.ErrorContains(t, r.Validate(), "role")
	})
	t.Run("非法 runtime_kind 被拒", func(t *testing.T) {
		r := newReq(func(r *CreateAgentReq) { r.RuntimeKind = "docker" })
		assert.ErrorContains(t, r.Validate(), "runtime_kind")
	})
	t.Run("max_rounds 越界被拒", func(t *testing.T) {
		zero := 0
		r0 := newReq(func(r *CreateAgentReq) { r.MaxRounds = &zero })
		assert.ErrorContains(t, r0.Validate(), "max_rounds")
		tooHigh := 33
		r33 := newReq(func(r *CreateAgentReq) { r.MaxRounds = &tooHigh })
		assert.ErrorContains(t, r33.Validate(), "max_rounds")
	})
	t.Run("mcp_server_ids 重复或超 32 被拒", func(t *testing.T) {
		rDup := newReq(func(r *CreateAgentReq) { r.MCPServerIDs = []uint64{1, 1} })
		assert.ErrorContains(t, rDup.Validate(), "mcp_server_ids")
		over := make([]uint64, 33)
		for i := range over {
			over[i] = uint64(i + 1)
		}
		rOver := newReq(func(r *CreateAgentReq) { r.MCPServerIDs = over })
		assert.ErrorContains(t, rOver.Validate(), "mcp_server_ids")
	})
	t.Run("skill_ids 重复或超 32 被拒", func(t *testing.T) {
		rDup := newReq(func(r *CreateAgentReq) { r.SkillIDs = []uint64{2, 2} })
		assert.ErrorContains(t, rDup.Validate(), "skill_ids")
		over := make([]uint64, 33)
		for i := range over {
			over[i] = uint64(i + 1)
		}
		rOver := newReq(func(r *CreateAgentReq) { r.SkillIDs = over })
		assert.ErrorContains(t, rOver.Validate(), "skill_ids")
	})
	t.Run("ListAgentsReq.Role 枚举校验", func(t *testing.T) {
		assert.NoError(t, ListAgentsReq{Role: "specialist"}.Validate())
		assert.NoError(t, ListAgentsReq{}.Validate())
		assert.ErrorContains(t, ListAgentsReq{Role: "invalid"}.Validate(), "role")
	})
	t.Run("BindToolsReq 支持 64 上限且拒 65", func(t *testing.T) {
		ok64 := make([]uint64, 64)
		for i := range ok64 {
			ok64[i] = uint64(i + 1)
		}
		assert.NoError(t, BindToolsReq{ID: 1, ToolIDs: ok64}.Validate())
		bad65 := append(ok64, 65)
		assert.ErrorContains(t, BindToolsReq{ID: 1, ToolIDs: bad65}.Validate(), "tool_ids")
	})
}

func TestValidateTestRunAndTraces(t *testing.T) {
	t.Run("TestAgentReq 校验", func(t *testing.T) {
		assert.NoError(t, TestAgentReq{AgentID: 1, Prompt: "请检查 BGP 邻居状态"}.Validate())
		assert.ErrorContains(t, TestAgentReq{Prompt: "hi"}.Validate(), "agent_id")
		assert.ErrorContains(t, TestAgentReq{AgentID: 1, Prompt: "   "}.Validate(), "prompt")
		longPrompt := make([]rune, MaxTestPromptLen+1)
		for i := range longPrompt {
			longPrompt[i] = 'a'
		}
		assert.ErrorContains(t, TestAgentReq{AgentID: 1, Prompt: string(longPrompt)}.Validate(), "prompt")
	})

	t.Run("ListTestTracesReq 校验", func(t *testing.T) {
		assert.NoError(t, ListTestTracesReq{AgentID: 1, Limit: 20}.Validate())
		assert.NoError(t, ListTestTracesReq{AgentID: 1}.Validate())
		assert.ErrorContains(t, ListTestTracesReq{Limit: 20}.Validate(), "agent_id")
		assert.ErrorContains(t, ListTestTracesReq{AgentID: 1, Limit: 101}.Validate(), "limit")
	})

	t.Run("GetTestTraceReq 校验", func(t *testing.T) {
		assert.NoError(t, GetTestTraceReq{AgentID: 1, TraceID: 2}.Validate())
		assert.ErrorContains(t, GetTestTraceReq{TraceID: 2}.Validate(), "agent_id")
		assert.ErrorContains(t, GetTestTraceReq{AgentID: 1}.Validate(), "trace_id")
	})
}

func TestValidateWorkflowToolIDsAndJSON(t *testing.T) {
	t.Run("Create/Update workflow_tool_ids 边界 0/1/32 合法，33/0值/重复被拒", func(t *testing.T) {
		ok32 := make([]uint64, 32)
		for i := range ok32 {
			ok32[i] = uint64(i + 1)
		}
		assert.NoError(t, CreateAgentReq{Name: "a", ModelID: 5}.Validate())
		assert.NoError(t, CreateAgentReq{Name: "a", ModelID: 5, WorkflowToolIDs: []uint64{10}}.Validate())
		assert.NoError(t, CreateAgentReq{Name: "a", ModelID: 5, WorkflowToolIDs: ok32}.Validate())
		assert.NoError(t, UpdateAgentReq{ID: 1, Name: "a", ModelID: 5, WorkflowToolIDs: ok32}.Validate())

		over33 := append(append([]uint64(nil), ok32...), 33)
		assert.ErrorContains(t, CreateAgentReq{Name: "a", ModelID: 5, WorkflowToolIDs: over33}.Validate(), "workflow_tool_ids")
		assert.ErrorContains(t, UpdateAgentReq{ID: 1, Name: "a", ModelID: 5, WorkflowToolIDs: over33}.Validate(), "workflow_tool_ids")
		assert.ErrorContains(t, CreateAgentReq{Name: "a", ModelID: 5, WorkflowToolIDs: []uint64{10, 0}}.Validate(), "workflow_tool_ids")
		assert.ErrorContains(t, CreateAgentReq{Name: "a", ModelID: 5, WorkflowToolIDs: []uint64{10, 10}}.Validate(), "workflow_tool_ids")
	})

	t.Run("AgentDetailSchema workflow_tool_ids 空切片序列化为 []", func(t *testing.T) {
		d := AgentDetailSchema{
			ToolIDs:          []string{},
			KnowledgeBaseIDs: []string{},
			MCPServerIDs:     []string{},
			SkillIDs:         []string{},
			WorkflowToolIDs:  []string{},
		}
		raw, err := json.Marshal(d)
		assert.NoError(t, err)
		assert.Contains(t, string(raw), `"workflow_tool_ids":[]`)
	})
}
