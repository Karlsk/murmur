-- +goose Up
CREATE TABLE permission_groups (
    id          bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name        text        NOT NULL,
    description text        NOT NULL DEFAULT '',
    safety_mode text        NOT NULL DEFAULT 'STRICT_READ_ONLY'
        CHECK (safety_mode IN ('STRICT_READ_ONLY','APPROVAL_ON_WRITE','PERMISSIVE')),
    created_by  text        NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX uq_permission_groups_name ON permission_groups (name);

ALTER TABLE agents
    ADD CONSTRAINT fk_agents_permission_group
    FOREIGN KEY (permission_group_id) REFERENCES permission_groups(id) ON DELETE RESTRICT;

CREATE TABLE guardrail_rules (
    id                  bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    permission_group_id bigint      NOT NULL REFERENCES permission_groups(id) ON DELETE CASCADE,
    tool_pattern        text        NOT NULL,
    risk_level          text        NOT NULL
        CHECK (risk_level IN ('L0_READ_ONLY','L1_LOW_WRITE','L2_HIGH_CHANGE')),
    action              text        NOT NULL
        CHECK (action IN ('allow','ask','deny')),
    arg_regex           text        NOT NULL DEFAULT '',
    reason              text        NOT NULL DEFAULT '',
    priority            integer     NOT NULL DEFAULT 100,
    enabled             boolean     NOT NULL DEFAULT true,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX idx_guardrail_rules_group_prio ON guardrail_rules (permission_group_id, priority ASC, id ASC);

CREATE TABLE tool_evidences (
    id                bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    evidence_id       text        NOT NULL,
    run_id            bigint,
    conversation_id   bigint,
    message_id        bigint,
    producer_agent_id bigint,
    device_id         text        NOT NULL DEFAULT '',
    source_type       text        NOT NULL
        CHECK (source_type IN ('mcp','workflow_tool','edge_agent','sandbox')),
    source_tool       text        NOT NULL,
    args_json         jsonb       NOT NULL DEFAULT '{}'::jsonb,
    summary           text        NOT NULL DEFAULT '',
    raw_content       text        NOT NULL DEFAULT '',
    raw_truncated     boolean     NOT NULL DEFAULT false,
    raw_sha256        text        NOT NULL,
    is_error          boolean     NOT NULL DEFAULT false,
    blocked_reason    text        NOT NULL DEFAULT '',
    duration_ms       integer     NOT NULL DEFAULT 0,
    collected_at      timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX uq_tool_evidences_eid ON tool_evidences (evidence_id);
CREATE INDEX idx_tool_evidences_run_id ON tool_evidences (run_id, id ASC);
CREATE INDEX idx_tool_evidences_conv_msg ON tool_evidences (conversation_id, message_id, id ASC);

COMMENT ON TABLE guardrail_rules IS '按优先级自上而下匹配：先匹配 tool_pattern（支持 * 通配），再匹配 arg_regex（空串表示匹配任意参数）';
COMMENT ON TABLE tool_evidences IS '全网同构不可变证据表：每次工具采集自动落盘并颁发 evidence_id，支撑结论溯源与事后审计';

-- +goose Down
DROP TABLE IF EXISTS tool_evidences;
DROP TABLE IF EXISTS guardrail_rules;
ALTER TABLE agents DROP CONSTRAINT IF EXISTS fk_agents_permission_group;
DROP TABLE IF EXISTS permission_groups;
