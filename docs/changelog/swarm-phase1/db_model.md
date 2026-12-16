# 一期群智运维平台数据模型与设计（swarm-phase1 / db_model）

> 状态：**设计定稿，待分篇实施**（2026-12-11）；上位架构见 [docs/design/swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)；HTTP 契约见 [api_contract.md](./api_contract.md)。  
> 迁移号段：`00023` ~ `00029`（紧接现有最新迁移 `00022_workflow_react_node.sql`）。  
> 规范对齐：单租户企业私有化部署；全部表使用 `bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY`、`timestamptz`、`text + CHECK` 枚举（非 PG enum）、禁止软删与预留字段、禁止 GORM AutoMigrate。

---

## 1. 概念模型与表清单（7 个迁移，14 张新表 + 1 张升级表）

```mermaid
erDiagram
    skills ||--o{ agent_skills : "RESTRICT 挡删"
    agents ||--o{ agent_skills : "CASCADE"
    agents ||--o{ agent_mcp_servers : "CASCADE"
    mcp_servers ||--o{ agent_mcp_servers : "RESTRICT 挡删"
    agents ||--o{ agent_workflow_tools : "CASCADE"
    workflows ||--o{ agent_workflow_tools : "RESTRICT 挡删（仅 task 型）"
    permission_groups ||--o{ agents : "SET NULL / RESTRICT"
    permission_groups ||--o{ guardrail_rules : "CASCADE"

    swarm_teams ||--o{ swarm_team_members : "CASCADE"
    agents ||--o{ swarm_team_members : "RESTRICT 挡删"
    swarm_teams ||--o{ swarm_runs : "弱引用（删战队留审计）"
    swarm_runs ||--o{ swarm_plan_steps : "CASCADE"
    swarm_runs ||--o{ tool_evidences : "弱引用 run_id（全网统一证据表）"
    swarm_runs ||--o{ swarm_hypotheses : "CASCADE"
    swarm_runs ||--o{ swarm_findings : "CASCADE"
    swarm_runs ||--o{ swarm_assist_requests : "CASCADE"
    swarm_runs ||--o{ swarm_approvals : "CASCADE"
    swarm_runs ||--o{ swarm_trace_events : "CASCADE"
```

| 迁移文件 | 归属模块 | 新增/修改表 | 核心用途 |
|---|---|---|---|
| `00023_skills_schema.sql` | `skills` | `skills` | `SKILL.md` 资产、内容哈希、版本化 |
| `00024_agent_specialist_upgrade.sql` | `agent` | `agents`（扩展列）、`agent_skills`、`agent_mcp_servers`、`agent_test_traces` | 统一一等公民 Agent 角色/专长/路由/单测轨迹 |
| `00025_guardrail_evidence_schema.sql` | `guardrail` | `permission_groups`、`guardrail_rules`、`tool_evidences` | 权限审批组、参数级正则护栏、全局证据存储 |
| `00026_agent_workflow_tools.sql` | `agent` | `agent_workflow_tools` | `task` 型 Workflow 绑定为专家虚拟工具 |
| `00027_swarm_teams.sql` | `swarm` | `swarm_teams`、`swarm_team_members` | 群智战队定义与成员编排 |
| `00028_swarm_runs_blackboard.sql` | `swarm` | `swarm_runs`、`swarm_plan_steps`、`swarm_hypotheses`、`swarm_findings`、`swarm_assist_requests` | 群智运行主表与共享认知黑板 |
| `00029_swarm_decisions_approvals.sql` | `swarm` | `swarm_approvals`、`swarm_trace_events` | 变更评审/HITL 审批单与全链路决策审计事件 |

---

## 2. 冻结 DDL 终稿

### 2.1 `00023_skills_schema.sql`（Skills 资产表）

```sql
-- +goose Up
CREATE TABLE skills (
    id           bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name         text        NOT NULL,
    description  text        NOT NULL DEFAULT '',
    body         text        NOT NULL,
    content_hash text        NOT NULL,
    version      integer     NOT NULL DEFAULT 1,
    enabled      boolean     NOT NULL DEFAULT true,
    created_by   text        NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX uq_skills_name ON skills (name);

COMMENT ON TABLE  skills IS '可复用 SKILL.md 运维作业指导书资产，支持渐进披露加载';
COMMENT ON COLUMN skills.name IS '全局唯一技能标识（小写字母/数字/连字符），供 use_skill 工具引用';
COMMENT ON COLUMN skills.body IS '完整 SKILL.md 正文，数据库为唯一事实源';

-- +goose Down
DROP TABLE IF EXISTS skills;
```

### 2.2 `00024_agent_specialist_upgrade.sql`（统一 Agent 角色升级与专家试跑）

```sql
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
```

### 2.3 `00025_guardrail_evidence_schema.sql`（权限组、参数护栏与全局证据）

```sql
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
```

### 2.4 `00026_agent_workflow_tools.sql`（`task` 型 Workflow 虚拟工具绑定与 `workflow_runs` 对齐）

```sql
-- +goose NO TRANSACTION
-- +goose Up
-- 支撑 spec 14 按 (conversation_id, message_id) 精确查询对话关联工作流轨迹。
-- 按 D1 与仓规（CLAUDE.md §事务与 DDL 规范），已有表加索引走 CONCURRENTLY 避免阻塞写；
-- 先 DROP IF EXISTS 再 CREATE，确保上次中断残留 INVALID 索引时重跑可自动恢复。
DROP INDEX CONCURRENTLY IF EXISTS idx_workflow_runs_conv_msg;
CREATE INDEX CONCURRENTLY idx_workflow_runs_conv_msg
    ON workflow_runs (conversation_id, message_id)
    WHERE conversation_id IS NOT NULL;

-- +goose StatementBegin
DO $$
BEGIN
    CREATE TABLE IF NOT EXISTS agent_workflow_tools (
        agent_id    bigint      NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
        workflow_id bigint      NOT NULL REFERENCES workflows(id) ON DELETE RESTRICT,
        tool_alias  text        NOT NULL DEFAULT '',
        created_at  timestamptz NOT NULL DEFAULT now(),
        PRIMARY KEY (agent_id, workflow_id)
    );

    CREATE INDEX IF NOT EXISTS idx_agent_workflow_tools_wf_id
        ON agent_workflow_tools (workflow_id);

    -- 加宽 00020 的 workflow_runs.trigger_source CHECK，支持 Agent 工具调用（tool）与群智调用（swarm）
    ALTER TABLE workflow_runs DROP CONSTRAINT IF EXISTS workflow_runs_trigger_source_check;
    ALTER TABLE workflow_runs
        ADD CONSTRAINT workflow_runs_trigger_source_check
        CHECK (trigger_source IN ('console','chat','workflow','tool','swarm'));

    COMMENT ON TABLE  agent_workflow_tools IS 'Agent 绑定已发布的 task 型 Workflow 作为可调用虚拟工具（Option 2）；RESTRICT 防止被引用的 task 工作流被误删';
    COMMENT ON COLUMN agent_workflow_tools.agent_id IS '关联 Agent ID（agents 删除时级联清理绑定关系）';
    COMMENT ON COLUMN agent_workflow_tools.workflow_id IS '关联 task 型 Workflow ID（RESTRICT 防止被引用的工作流被误删）';
    COMMENT ON COLUMN agent_workflow_tools.tool_alias IS '可选覆盖工具名 slug；为空时自动按 wf__<workflow_id> 生成';
    COMMENT ON COLUMN agent_workflow_tools.created_at IS '首次绑定时间（UTC，整体更新保留项时不重置）';
END
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    -- 若存在 tool/swarm 历史运行记录，恢复旧 CHECK 会立即报错并回滚本原子块，保留原约束、绑定表与运行历史。
    ALTER TABLE workflow_runs DROP CONSTRAINT IF EXISTS workflow_runs_trigger_source_check;
    ALTER TABLE workflow_runs
        ADD CONSTRAINT workflow_runs_trigger_source_check
        CHECK (trigger_source IN ('console','chat','workflow'));

    DROP TABLE IF EXISTS agent_workflow_tools;
END
$$;
-- +goose StatementEnd

DROP INDEX CONCURRENTLY IF EXISTS idx_workflow_runs_conv_msg;
```

### 2.5 `00027_swarm_teams.sql`（群智战队与成员编排）

```sql
-- +goose Up
CREATE TABLE swarm_teams (
    id                    bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name                  text        NOT NULL,
    description           text        NOT NULL DEFAULT '',
    coordinator_agent_id  bigint      NOT NULL REFERENCES agents(id) ON DELETE RESTRICT,
    safety_mode           text        NOT NULL DEFAULT 'STRICT_READ_ONLY'
        CHECK (safety_mode IN ('STRICT_READ_ONLY','APPROVAL_ON_WRITE')),
    max_assist_depth      integer     NOT NULL DEFAULT 3 CHECK (max_assist_depth BETWEEN 0 AND 5),
    max_worker_calls      integer     NOT NULL DEFAULT 16 CHECK (max_worker_calls BETWEEN 1 AND 64),
    require_review_change boolean     NOT NULL DEFAULT true,
    output_schema         jsonb,
    status                text        NOT NULL DEFAULT 'draft'
        CHECK (status IN ('draft','published','disabled')),
    created_by            text        NOT NULL DEFAULT '',
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX uq_swarm_teams_name ON swarm_teams (name);
CREATE INDEX idx_swarm_teams_coordinator ON swarm_teams (coordinator_agent_id);

CREATE TABLE swarm_team_members (
    team_id     bigint      NOT NULL REFERENCES swarm_teams(id) ON DELETE CASCADE,
    agent_id    bigint      NOT NULL REFERENCES agents(id) ON DELETE RESTRICT,
    member_role text        NOT NULL CHECK (member_role IN ('specialist','reviewer','edge_device')),
    priority    integer     NOT NULL DEFAULT 100,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (team_id, agent_id)
);
CREATE INDEX idx_swarm_team_members_agent_id ON swarm_team_members (agent_id);

-- +goose Down
DROP TABLE IF EXISTS swarm_team_members;
DROP TABLE IF EXISTS swarm_teams;
```

### 2.6 `00028_swarm_runs_blackboard.sql`（群智运行与共享认知黑板）

```sql
-- +goose Up
CREATE TABLE swarm_runs (
    id               bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    team_id          bigint      NOT NULL,
    team_name        text        NOT NULL,
    trigger_source   text        NOT NULL CHECK (trigger_source IN ('console','chat','webhook','api')),
    conversation_id  bigint,
    message_id       bigint,
    safety_mode      text        NOT NULL,
    status           text        NOT NULL DEFAULT 'running'
        CHECK (status IN ('running','waiting_approval','succeeded','failed','cancelled')),
    input_prompt     text        NOT NULL,
    input_context    jsonb       NOT NULL DEFAULT '{}'::jsonb,
    final_output     text        NOT NULL DEFAULT '',
    final_structured jsonb,
    error_msg        text        NOT NULL DEFAULT '',
    worker_calls     integer     NOT NULL DEFAULT 0,
    total_tokens_in  integer     NOT NULL DEFAULT 0,
    total_tokens_out integer     NOT NULL DEFAULT 0,
    trace_id         text        NOT NULL DEFAULT '',
    created_by       text        NOT NULL DEFAULT '',
    started_at       timestamptz NOT NULL DEFAULT now(),
    finished_at      timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX idx_swarm_runs_team_created ON swarm_runs (team_id, created_at DESC);
CREATE INDEX idx_swarm_runs_status ON swarm_runs (status);
CREATE INDEX idx_swarm_runs_conv_msg ON swarm_runs (conversation_id, message_id);

CREATE TABLE swarm_plan_steps (
    id              bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id          bigint      NOT NULL REFERENCES swarm_runs(id) ON DELETE CASCADE,
    plan_version    integer     NOT NULL DEFAULT 1,
    step_key        text        NOT NULL,
    goal            text        NOT NULL,
    target_agent_id bigint,
    status          text        NOT NULL CHECK (status IN ('pending','running','done','skipped','failed')),
    reason          text        NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX uq_swarm_plan_steps_run_ver_key ON swarm_plan_steps (run_id, plan_version, step_key);

CREATE TABLE swarm_hypotheses (
    id                    bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id                bigint      NOT NULL REFERENCES swarm_runs(id) ON DELETE CASCADE,
    hypothesis_key        text        NOT NULL,
    statement             text        NOT NULL,
    status                text        NOT NULL CHECK (status IN ('open','confirmed','refuted','uncertain')),
    confidence            real        NOT NULL DEFAULT 0.5 CHECK (confidence >= 0 AND confidence <= 1),
    supporting_evidences  jsonb       NOT NULL DEFAULT '[]'::jsonb,
    refuting_evidences    jsonb       NOT NULL DEFAULT '[]'::jsonb,
    proposed_by_agent_id  bigint,
    updated_at            timestamptz NOT NULL DEFAULT now(),
    created_at            timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX uq_swarm_hypotheses_run_key ON swarm_hypotheses (run_id, hypothesis_key);

CREATE TABLE swarm_findings (
    id              bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id          bigint      NOT NULL REFERENCES swarm_runs(id) ON DELETE CASCADE,
    step_key        text        NOT NULL DEFAULT '',
    agent_id        bigint      NOT NULL,
    agent_name      text        NOT NULL,
    domain          text        NOT NULL DEFAULT '',
    target_entity   text        NOT NULL DEFAULT '',
    verdict         text        NOT NULL CHECK (verdict IN ('normal','abnormal','uncertain','unreachable')),
    summary         text        NOT NULL,
    evidence_ids    jsonb       NOT NULL DEFAULT '[]'::jsonb,
    conflict_with   bigint,
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX idx_swarm_findings_run_id ON swarm_findings (run_id, id ASC);

CREATE TABLE swarm_assist_requests (
    id              bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id          bigint      NOT NULL REFERENCES swarm_runs(id) ON DELETE CASCADE,
    from_agent_id   bigint      NOT NULL,
    target_domain   text        NOT NULL,
    target_agent_id bigint,
    depth           integer     NOT NULL DEFAULT 1,
    question        text        NOT NULL,
    evidence_ids    jsonb       NOT NULL DEFAULT '[]'::jsonb,
    status          text        NOT NULL CHECK (status IN ('pending','dispatched','resolved','rejected_budget')),
    result_summary  text        NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX idx_swarm_assist_requests_run_id ON swarm_assist_requests (run_id, id ASC);

-- +goose Down
DROP TABLE IF EXISTS swarm_assist_requests;
DROP TABLE IF EXISTS swarm_findings;
DROP TABLE IF EXISTS swarm_hypotheses;
DROP TABLE IF EXISTS swarm_plan_steps;
DROP TABLE IF EXISTS swarm_runs;
```

### 2.7 `00029_swarm_decisions_approvals.sql`（评审、HITL 审批与决策因果审计）

```sql
-- +goose Up
CREATE TABLE swarm_approvals (
    id                 bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id             bigint      NOT NULL REFERENCES swarm_runs(id) ON DELETE CASCADE,
    approval_type      text        NOT NULL CHECK (approval_type IN ('tool_call','change_plan')),
    title              text        NOT NULL,
    proposal_json      jsonb       NOT NULL,
    evidence_ids       jsonb       NOT NULL DEFAULT '[]'::jsonb,
    review_verdict     text        NOT NULL DEFAULT 'none'
        CHECK (review_verdict IN ('none','approved','vetoed')),
    review_comment     text        NOT NULL DEFAULT '',
    reviewer_agent_id  bigint,
    status             text        NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending','approved','rejected','expired')),
    decided_by         text        NOT NULL DEFAULT '',
    decision_comment   text        NOT NULL DEFAULT '',
    decided_at         timestamptz,
    checkpoint_state   jsonb       NOT NULL DEFAULT '{}'::jsonb,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX idx_swarm_approvals_run_status ON swarm_approvals (run_id, status);

CREATE TABLE swarm_trace_events (
    id          bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id      bigint      NOT NULL REFERENCES swarm_runs(id) ON DELETE CASCADE,
    seq         integer     NOT NULL,
    event_type  text        NOT NULL,
    agent_id    bigint,
    agent_name  text        NOT NULL DEFAULT '',
    step_key    text        NOT NULL DEFAULT '',
    payload     jsonb       NOT NULL DEFAULT '{}'::jsonb,
    duration_ms integer     NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX uq_swarm_trace_events_run_seq ON swarm_trace_events (run_id, seq);

COMMENT ON TABLE swarm_approvals IS '高危工具调用或变更方案的评审意见 + 人类审批门禁 + 挂起恢复快照';
COMMENT ON TABLE swarm_trace_events IS 'Append-only 决策因果链审计流：plan_updated / worker_dispatched / assist_requested / evidence_recorded / conflict_detected / review_completed / approval_decided / run_finished';

-- +goose Down
DROP TABLE IF EXISTS swarm_trace_events;
DROP TABLE IF EXISTS swarm_approvals;
```

---

## 3. 关键设计决策摘要

1. **单租户简洁原则**：全表不引入 `tenant_id`，沿用 `synapse-os-all` 当前登录态 `created_by` 审计字段。
2. **证据表统一归口 `tool_evidences`**：普通单专家试跑、Workflow 工具调用、`SwarmRun` 与二期 `edge_agent` 共享同一张 `tool_evidences` 表（`run_id` 可空，`evidence_id` 全局唯一），天然打通单测、编排与分布式证据溯源。
3. **黑板分表而非单一巨大 JSONB**：`plan_steps` / `hypotheses` / `findings` / `assist_requests` 分表落库，既避免高并发多专家同时回写黑板时发生 JSONB 覆盖写冲突，又便于前端和审计接口按维度检索。
