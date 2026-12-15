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
COMMENT ON COLUMN agents.when_to_use IS '专长边界与触发条件说明，注入主控与自组织撮合提示词';
COMMENT ON TABLE  agent_test_traces IS '单专家独立试跑结构化 Trace（弱引用 agents，删除后留档）';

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
