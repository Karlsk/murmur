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
