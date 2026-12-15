-- +goose Up
ALTER TABLE agents
    ADD COLUMN role                 text    NOT NULL DEFAULT 'specialist'
        CHECK (role IN ('coordinator','specialist','reviewer','edge_device')),
    ADD COLUMN runtime_kind         text    NOT NULL DEFAULT 'local_react'
        CHECK (runtime_kind IN ('local_react','workflow_backed','remote_edge')),
    ADD COLUMN when_to_use          text    NOT NULL DEFAULT '',
    ADD COLUMN max_rounds           integer NOT NULL DEFAULT 8
        CHECK (max_rounds BETWEEN 1 AND 32),
    ADD COLUMN permission_group_id  bigint,
    ADD COLUMN labels               jsonb   NOT NULL DEFAULT '{}'::jsonb;

CREATE INDEX idx_agents_role ON agents (role);
CREATE INDEX idx_agents_permission_group_id ON agents (permission_group_id);

CREATE TABLE agent_skills (
    agent_id   bigint      NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    skill_id   bigint      NOT NULL REFERENCES skills(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (agent_id, skill_id)
);
CREATE INDEX idx_agent_skills_skill_id ON agent_skills (skill_id);

CREATE TABLE agent_mcp_servers (
    agent_id      bigint      NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    mcp_server_id bigint      NOT NULL REFERENCES mcp_servers(id) ON DELETE RESTRICT,
    created_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (agent_id, mcp_server_id)
);
CREATE INDEX idx_agent_mcp_servers_server_id ON agent_mcp_servers (mcp_server_id);

CREATE TABLE agent_test_traces (
    id          bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    agent_id    bigint      NOT NULL,
    agent_name  text        NOT NULL,
    status      text        NOT NULL CHECK (status IN ('succeeded','failed')),
    prompt      text        NOT NULL,
    model_name  text        NOT NULL DEFAULT '',
    rounds      integer     NOT NULL DEFAULT 0,
    duration_ms integer     NOT NULL DEFAULT 0,
    output      text        NOT NULL DEFAULT '',
    error_msg   text        NOT NULL DEFAULT '',
    events      jsonb       NOT NULL DEFAULT '[]'::jsonb,
    created_by  text        NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX idx_agent_test_traces_agent_created ON agent_test_traces (agent_id, created_at DESC);

COMMENT ON COLUMN agents.role IS '一等公民角色：coordinator(总控)/specialist(领域专家)/reviewer(评审制衡)/edge_device(二期设备端)';
COMMENT ON COLUMN agents.runtime_kind IS '执行形态：local_react(本地ReAct)/workflow_backed(工作流驱动)/remote_edge(二期设备端)';
COMMENT ON COLUMN agents.when_to_use IS '专长边界与触发条件说明，注入主控与自组织撮合提示词';
COMMENT ON COLUMN agents.max_rounds IS 'ReAct 单次运行最大工具调用轮数（1~32，默认 8）';
COMMENT ON COLUMN agents.permission_group_id IS '关联安全权限组 ID（外键由 00025_guardrail_evidence_schema.sql 补加）';
COMMENT ON COLUMN agents.labels IS '标签键值对（jsonb，默认空对象 {}）';

COMMENT ON TABLE  agent_skills IS 'Agent 与 SKILL.md 运维技能资产的多对多绑定关系';
COMMENT ON COLUMN agent_skills.agent_id IS '关联 agents.id（Agent 删除时级联清理）';
COMMENT ON COLUMN agent_skills.skill_id IS '关联 skills.id（RESTRICT 防止被绑定技能误删）';
COMMENT ON COLUMN agent_skills.created_at IS '绑定创建时间（UTC）';

COMMENT ON TABLE  agent_mcp_servers IS 'Agent 与 MCP Server 整服动态工具集的多对多绑定关系';
COMMENT ON COLUMN agent_mcp_servers.agent_id IS '关联 agents.id（Agent 删除时级联清理）';
COMMENT ON COLUMN agent_mcp_servers.mcp_server_id IS '关联 mcp_servers.id（RESTRICT 防止被绑定 Server 误删）';
COMMENT ON COLUMN agent_mcp_servers.created_at IS '绑定创建时间（UTC）';

COMMENT ON TABLE  agent_test_traces IS '单专家独立试跑结构化 Trace（弱引用 agents，删除后留档）';
COMMENT ON COLUMN agent_test_traces.id IS '主键 ID（自增）';
COMMENT ON COLUMN agent_test_traces.agent_id IS '试跑目标 Agent ID（弱引用，不建外键）';
COMMENT ON COLUMN agent_test_traces.agent_name IS '试跑时刻 Agent 名称快照';
COMMENT ON COLUMN agent_test_traces.status IS '试跑终态：succeeded / failed';
COMMENT ON COLUMN agent_test_traces.prompt IS '试跑用户输入提示词';
COMMENT ON COLUMN agent_test_traces.model_name IS '实际调用模型标识快照';
COMMENT ON COLUMN agent_test_traces.rounds IS '实际执行的 ReAct LLM 轮数';
COMMENT ON COLUMN agent_test_traces.duration_ms IS '端到端试跑总耗时（毫秒）';
COMMENT ON COLUMN agent_test_traces.output IS '最终模型回复内容';
COMMENT ON COLUMN agent_test_traces.error_msg IS '失败错误信息（成功为空串）';
COMMENT ON COLUMN agent_test_traces.events IS '按序采集的结构化事件数组（llm_call / tool_call / tool_result）';
COMMENT ON COLUMN agent_test_traces.created_by IS '发起试跑的登录用户名快照';
COMMENT ON COLUMN agent_test_traces.created_at IS '试跑记录落盘时间（UTC）';

-- +goose Down
DROP TABLE IF EXISTS agent_test_traces;
DROP TABLE IF EXISTS agent_mcp_servers;
DROP TABLE IF EXISTS agent_skills;
DROP INDEX IF EXISTS idx_agents_permission_group_id;
DROP INDEX IF EXISTS idx_agents_role;
ALTER TABLE agents
    DROP COLUMN IF EXISTS labels,
    DROP COLUMN IF EXISTS permission_group_id,
    DROP COLUMN IF EXISTS max_rounds,
    DROP COLUMN IF EXISTS when_to_use,
    DROP COLUMN IF EXISTS runtime_kind,
    DROP COLUMN IF EXISTS role;
