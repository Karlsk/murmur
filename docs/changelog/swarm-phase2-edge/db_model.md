# 二期云边分布式群智数据模型与设计（swarm-phase2-edge / db_model）

> 状态：**设计定稿，待二期实施**（2026-12-11）；上位架构见 [docs/design/swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)（ADR-06 / ADR-07）；HTTP 与云边流协议契约见 [api_contract.md](./api_contract.md)。  
> 迁移号段：`00030` ~ `00032`（紧接一期 `00029_swarm_decisions_approvals.sql`）。

---

## 1. 概念模型与表清单（3 个迁移，4 张新表 + 1 张扩展表）

```mermaid
erDiagram
    agents ||--o| edge_nodes : "1:1 映射 runtime_kind=remote_edge 的设备 Agent"
    edge_nodes ||--o{ edge_capability_tokens : "签发短时作用域变更令牌"
    edge_nodes ||--o{ edge_action_logs : "设备端动作与自动回滚审计"
    swarm_approvals ||--o{ edge_capability_tokens : "人类审批通过后签发"
    swarm_runs ||--o{ edge_action_logs : "归属同一次分布式群智排障/变更"
```

| 迁移文件 | 归属模块 | 新增/修改表 | 核心用途 |
|---|---|---|---|
| `00030_edge_nodes_registry.sql` | `edge` | `edge_nodes`、`edge_heartbeats` | 设备端 Agent 注册档案、mTLS 证书指纹、能力画像、拓扑标签、在线态 |
| `00031_edge_capability_tokens.sql` | `edge` | `edge_capability_tokens`、`edge_action_logs` | 中心 Ed25519 签发的短时变更能力令牌、吊销与设备死人开关回滚日志 |
| `00032_distributed_swarm_evidence_ext.sql` | `guardrail` / `swarm` | `tool_evidences`（扩展列）、`swarm_runs`（扩展列） | 记录设备端采集链路模式（`edge_direct | oob_fallback`）与离线降级计数 |

---

## 2. 冻结 DDL 终稿

### 2.1 `00030_edge_nodes_registry.sql`

```sql
-- +goose Up
CREATE TABLE edge_nodes (
    id                bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    device_id         text        NOT NULL,
    agent_id          bigint      NOT NULL REFERENCES agents(id) ON DELETE RESTRICT,
    vendor            text        NOT NULL DEFAULT '',
    model_name        text        NOT NULL DEFAULT '',
    region            text        NOT NULL DEFAULT '',
    mgmt_ip           text        NOT NULL DEFAULT '',
    cert_fingerprint  text        NOT NULL,
    agent_version     text        NOT NULL DEFAULT '',
    status            text        NOT NULL DEFAULT 'offline'
        CHECK (status IN ('online','offline','revoked')),
    capabilities_json jsonb       NOT NULL DEFAULT '[]'::jsonb,
    labels            jsonb       NOT NULL DEFAULT '{}'::jsonb,
    last_heartbeat_at timestamptz,
    connected_at      timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX uq_edge_nodes_device_id ON edge_nodes (device_id);
CREATE UNIQUE INDEX uq_edge_nodes_agent_id ON edge_nodes (agent_id);
CREATE INDEX idx_edge_nodes_status_region ON edge_nodes (status, region);

CREATE TABLE edge_heartbeats (
    id            bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    edge_node_id  bigint      NOT NULL REFERENCES edge_nodes(id) ON DELETE CASCADE,
    cpu_pct       real        NOT NULL DEFAULT 0,
    mem_mb        integer     NOT NULL DEFAULT 0,
    active_tasks  integer     NOT NULL DEFAULT 0,
    buffered_evs  integer     NOT NULL DEFAULT 0,
    recorded_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX idx_edge_heartbeats_node_time ON edge_heartbeats (edge_node_id, recorded_at DESC);

COMMENT ON TABLE  edge_nodes IS '网络设备端分布式 Agent 注册表；每台设备对应 agents 表中一条 runtime_kind=remote_edge 的一等公民记录';
COMMENT ON COLUMN edge_nodes.cert_fingerprint IS 'mTLS 客户端证书 SHA-256 指纹，用于零信任鉴权与吊销校验';
COMMENT ON COLUMN edge_nodes.capabilities_json IS '设备上报的本地工具/能力清单（只读采集、日志摘要、支持死人开关回滚等）';

-- +goose Down
DROP TABLE IF EXISTS edge_heartbeats;
DROP TABLE IF EXISTS edge_nodes;
```

### 2.2 `00031_edge_capability_tokens.sql`

```sql
-- +goose Up
CREATE TABLE edge_capability_tokens (
    id                 bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    token_id           text        NOT NULL,
    edge_node_id       bigint      NOT NULL REFERENCES edge_nodes(id) ON DELETE CASCADE,
    run_id             bigint,
    approval_id        bigint      NOT NULL,
    scope_commands     jsonb       NOT NULL,
    command_sha256     text        NOT NULL,
    deadman_timeout_s  integer     NOT NULL DEFAULT 180 CHECK (deadman_timeout_s BETWEEN 30 AND 1800),
    expires_at         timestamptz NOT NULL,
    status             text        NOT NULL DEFAULT 'issued'
        CHECK (status IN ('issued','consumed','confirmed','rolled_back','revoked','expired')),
    issued_by          text        NOT NULL DEFAULT '',
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX uq_edge_cap_tokens_tid ON edge_capability_tokens (token_id);
CREATE INDEX idx_edge_cap_tokens_node_status ON edge_capability_tokens (edge_node_id, status);

CREATE TABLE edge_action_logs (
    id                bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    edge_node_id      bigint      NOT NULL REFERENCES edge_nodes(id) ON DELETE CASCADE,
    token_id          text        NOT NULL DEFAULT '',
    run_id            bigint,
    action_type       text        NOT NULL
        CHECK (action_type IN ('read_collect','change_apply','change_confirm','deadman_rollback','manual_rollback')),
    command_summary   text        NOT NULL DEFAULT '',
    status            text        NOT NULL CHECK (status IN ('succeeded','failed','rolled_back')),
    evidence_id       text        NOT NULL DEFAULT '',
    detail_json       jsonb       NOT NULL DEFAULT '{}'::jsonb,
    executed_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX idx_edge_action_logs_node_time ON edge_action_logs (edge_node_id, executed_at DESC);
CREATE INDEX idx_edge_action_logs_run_id ON edge_action_logs (run_id);

COMMENT ON TABLE edge_capability_tokens IS '中心经人工审批后签发的 Ed25519 短时变更能力令牌；单次消费、强绑定设备与命令白名单哈希';
COMMENT ON COLUMN edge_capability_tokens.deadman_timeout_s IS '设备端死人开关超时秒数：变更应用后若超时未收到中心 confirm，设备端强制自动回滚';

-- +goose Down
DROP TABLE IF EXISTS edge_action_logs;
DROP TABLE IF EXISTS edge_capability_tokens;
```

### 2.3 `00032_distributed_swarm_evidence_ext.sql`

```sql
-- +goose Up
ALTER TABLE tool_evidences
    ADD COLUMN collect_mode text NOT NULL DEFAULT 'central_mcp'
        CHECK (collect_mode IN ('central_mcp','edge_direct','edge_buffered','oob_fallback')),
    ADD COLUMN edge_node_id bigint;

CREATE INDEX idx_tool_evidences_device_collected ON tool_evidences (device_id, collected_at DESC);

ALTER TABLE swarm_runs
    ADD COLUMN unreachable_devices jsonb NOT NULL DEFAULT '[]'::jsonb;

COMMENT ON COLUMN tool_evidences.collect_mode IS '证据采集路径：中心 MCP / 设备直连 / 设备断网缓存补传 / 失联回退带外代理';
COMMENT ON COLUMN swarm_runs.unreachable_devices IS '本次运行中失联设备 device_id 列表（显式记录证据缺失，防止误判正常）';

-- +goose Down
ALTER TABLE swarm_runs DROP COLUMN IF EXISTS unreachable_devices;
DROP INDEX IF EXISTS idx_tool_evidences_device_collected;
ALTER TABLE tool_evidences
    DROP COLUMN IF EXISTS edge_node_id,
    DROP COLUMN IF EXISTS collect_mode;
```
