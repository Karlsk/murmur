# Workflow 对齐与工具化闭环数据模型（workflow-alignment / db_model）

> 状态：**设计定稿，待后期闭环实施**（2026-12-11）；上位架构见 [docs/design/swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)（ADR-08 / ADR-09）；HTTP 契约见 [api_contract.md](./api_contract.md)。  
> 注：`task` 型 Workflow 注册为 Agent 虚拟工具（`00026_agent_workflow_tools.sql`）已提前至 [swarm-phase1](../swarm-phase1/) 随一期落地；本目录聚焦 Workflow 引擎本身补齐（确定性数据转换、批处理循环、并行分支、工作流 HITL 挂起恢复）与独立无网代码分析沙箱 Tool。  
> 迁移号段：`00033` ~ `00035`。

---

## 1. 迁移清单（3 个迁移）

| 迁移文件 | 归属模块 | 变更内容 | 核心用途 |
|---|---|---|---|
| `00033_workflow_node_types_align.sql` | `workflow` | 加宽 `workflow_nodes.type` CHECK（新增 `transform` / `foreach` / `parallel`） | 支持确定性数据解析、批量告警巡检循环与并行多源采集 |
| `00034_workflow_hitl_checkpoints.sql` | `workflow` | 扩展 `workflow_runs`（`status` 增加 `waiting_approval`、`checkpoint_state jsonb`、`pending_node_key`）与新增 `workflow_approvals` | 支持工作流中途挂起审批并从原节点恢复继续执行 |
| `00035_sandbox_executions.sql` | `guardrail` / `sandbox` | 新增 `sandbox_executions` 审计表 | 记录无网只读代码分析沙箱每次执行的脚本哈希、资源消耗、挂载证据与产出 `evidence_id` |

---

## 2. 冻结 DDL 终稿

### 2.1 `00033_workflow_node_types_align.sql`

```sql
-- +goose Up
ALTER TABLE workflow_nodes DROP CONSTRAINT IF EXISTS workflow_nodes_type_check;
ALTER TABLE workflow_nodes
    ADD CONSTRAINT workflow_nodes_type_check
    CHECK (type IN (
        'llm','tool','condition','knowledge_retrieval','api','end','workflow','react',
        'transform','foreach','parallel'
    ));

COMMENT ON COLUMN workflow_nodes.type IS '11 类节点：既有 8 类 + transform(确定性提取/映射) / foreach(受控批循环) / parallel(并行扇出扇入)';

-- +goose Down
ALTER TABLE workflow_nodes DROP CONSTRAINT IF EXISTS workflow_nodes_type_check;
ALTER TABLE workflow_nodes
    ADD CONSTRAINT workflow_nodes_type_check
    CHECK (type IN ('llm','tool','condition','knowledge_retrieval','api','end','workflow','react'));
```

### 2.2 `00034_workflow_hitl_checkpoints.sql`

```sql
-- +goose Up
ALTER TABLE workflow_runs DROP CONSTRAINT IF EXISTS workflow_runs_status_check;
ALTER TABLE workflow_runs
    ADD CONSTRAINT workflow_runs_status_check
    CHECK (status IN ('running','waiting_approval','succeeded','failed','cancelled'));

ALTER TABLE workflow_runs
    ADD COLUMN pending_node_key text  NOT NULL DEFAULT '',
    ADD COLUMN checkpoint_state jsonb;

CREATE TABLE workflow_approvals (
    id               bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id           bigint      NOT NULL REFERENCES workflow_runs(id) ON DELETE CASCADE,
    node_key         text        NOT NULL,
    title            text        NOT NULL DEFAULT '',
    payload_json     jsonb       NOT NULL DEFAULT '{}'::jsonb,
    status           text        NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending','approved','rejected','expired')),
    decided_by       text        NOT NULL DEFAULT '',
    decision_comment text        NOT NULL DEFAULT '',
    decided_at       timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX idx_workflow_approvals_run_status ON workflow_approvals (run_id, status);

-- +goose Down
DROP TABLE IF EXISTS workflow_approvals;
ALTER TABLE workflow_runs
    DROP COLUMN IF EXISTS checkpoint_state,
    DROP COLUMN IF EXISTS pending_node_key;
ALTER TABLE workflow_runs DROP CONSTRAINT IF EXISTS workflow_runs_status_check;
ALTER TABLE workflow_runs
    ADD CONSTRAINT workflow_runs_status_check
    CHECK (status IN ('succeeded','failed'));
```

### 2.3 `00035_sandbox_executions.sql`

```sql
-- +goose Up
CREATE TABLE sandbox_executions (
    id                 bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id             bigint,
    agent_id           bigint,
    runtime_image      text        NOT NULL,
    language           text        NOT NULL CHECK (language IN ('python','shell')),
    script_sha256      text        NOT NULL,
    mounted_evidences  jsonb       NOT NULL DEFAULT '[]'::jsonb,
    exit_code          integer     NOT NULL DEFAULT 0,
    stdout_summary     text        NOT NULL DEFAULT '',
    stderr_summary     text        NOT NULL DEFAULT '',
    output_evidence_id text        NOT NULL DEFAULT '',
    duration_ms        integer     NOT NULL DEFAULT 0,
    created_at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX idx_sandbox_executions_run_id ON sandbox_executions (run_id);

COMMENT ON TABLE sandbox_executions IS '独立无网只读代码分析沙箱审计表（--network=none，仅只读挂载证据文件）';

-- +goose Down
DROP TABLE IF EXISTS sandbox_executions;
```
