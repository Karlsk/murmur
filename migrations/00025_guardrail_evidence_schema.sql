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

COMMENT ON TABLE  permission_groups IS 'Agent 安全权限审批组（定义默认安全模式与下挂参数级护栏规则链）';
COMMENT ON COLUMN permission_groups.id IS '主键 ID（自增）';
COMMENT ON COLUMN permission_groups.name IS '权限组全局唯一名称';
COMMENT ON COLUMN permission_groups.description IS '权限组用途说明';
COMMENT ON COLUMN permission_groups.safety_mode IS '安全模式：STRICT_READ_ONLY(强只读)/APPROVAL_ON_WRITE(写前审批)/PERMISSIVE(默认放行)';
COMMENT ON COLUMN permission_groups.created_by IS '创建者登录用户名快照';
COMMENT ON COLUMN permission_groups.created_at IS '创建时间（UTC）';
COMMENT ON COLUMN permission_groups.updated_at IS '最后更新时间（UTC）';

COMMENT ON TABLE  guardrail_rules IS '按优先级自上而下匹配：先匹配 tool_pattern（支持 * 通配），再匹配 arg_regex（空串表示匹配任意参数）';
COMMENT ON COLUMN guardrail_rules.id IS '主键 ID（自增）';
COMMENT ON COLUMN guardrail_rules.permission_group_id IS '所属权限组 ID（permission_groups 删除时级联清理）';
COMMENT ON COLUMN guardrail_rules.tool_pattern IS '工具名匹配模式（同时匹配逻辑名 <server>__<tool>/裸名 与派生名 s{id}__<tool>/wf__<slug>，支持 * 通配）';
COMMENT ON COLUMN guardrail_rules.risk_level IS '风险等级：L0_READ_ONLY / L1_LOW_WRITE / L2_HIGH_CHANGE';
COMMENT ON COLUMN guardrail_rules.action IS '命中后动作：allow(放行) / ask(人工审批) / deny(硬拦截)';
COMMENT ON COLUMN guardrail_rules.arg_regex IS '参数规范化 JSON 匹配正则（空串表示匹配任意参数，保存期强校验编译）';
COMMENT ON COLUMN guardrail_rules.reason IS '拦截或触发审批时返回给模型与操作员的原因说明';
COMMENT ON COLUMN guardrail_rules.priority IS '匹配优先级（数值越小越先匹配，范围 1~10000，默认 100）';
COMMENT ON COLUMN guardrail_rules.enabled IS '规则启用开关（false 时评估期跳过）';
COMMENT ON COLUMN guardrail_rules.created_at IS '创建时间（UTC）';
COMMENT ON COLUMN guardrail_rules.updated_at IS '最后更新时间（UTC）';

COMMENT ON TABLE  tool_evidences IS '全网同构不可变证据表：每次工具采集自动落盘并颁发 evidence_id，支撑结论溯源与事后审计';
COMMENT ON COLUMN tool_evidences.id IS '主键 ID（自增）';
COMMENT ON COLUMN tool_evidences.evidence_id IS '全局唯一不可变证据标识（ev_<26位ULID>）';
COMMENT ON COLUMN tool_evidences.run_id IS '关联群智运行 ID（弱引用，单专家试跑与普通对话为空）';
COMMENT ON COLUMN tool_evidences.conversation_id IS '关联对话会话 ID（弱引用）';
COMMENT ON COLUMN tool_evidences.message_id IS '关联对话消息 ID（弱引用）';
COMMENT ON COLUMN tool_evidences.producer_agent_id IS '产生该证据的 Agent ID（弱引用）';
COMMENT ON COLUMN tool_evidences.device_id IS '二期设备端 Edge Agent 设备标识（中心本地调用为空串）';
COMMENT ON COLUMN tool_evidences.source_type IS '工具来源类型：mcp / workflow_tool / edge_agent / sandbox';
COMMENT ON COLUMN tool_evidences.source_tool IS '运行时实际调用工具名（如 s1__display_bgp_peer / wf__check）';
COMMENT ON COLUMN tool_evidences.args_json IS '工具调用入参快照（jsonb，默认空对象 {}）';
COMMENT ON COLUMN tool_evidences.summary IS '工具返回摘要（截断至 300 字符，用于列表与黑板展示）';
COMMENT ON COLUMN tool_evidences.raw_content IS '工具原始完整输出（超 256KB 按 UTF-8 边界截断）';
COMMENT ON COLUMN tool_evidences.raw_truncated IS '原始输出是否触发 256KB 落盘截断';
COMMENT ON COLUMN tool_evidences.raw_sha256 IS '截断前完整原始输出的 SHA-256 十六进制摘要（防篡改校验）';
COMMENT ON COLUMN tool_evidences.is_error IS '本次工具调用是否失败或被安全护栏拦截';
COMMENT ON COLUMN tool_evidences.blocked_reason IS '被安全护栏拒绝或 Fail-Closed 拦截的具体原因（正常执行为空串）';
COMMENT ON COLUMN tool_evidences.duration_ms IS '工具执行耗时（毫秒）';
COMMENT ON COLUMN tool_evidences.collected_at IS '证据采集完成时间（UTC）';

-- +goose Down
DROP TABLE IF EXISTS tool_evidences;
DROP TABLE IF EXISTS guardrail_rules;
ALTER TABLE agents DROP CONSTRAINT IF EXISTS fk_agents_permission_group;
DROP TABLE IF EXISTS permission_groups;
