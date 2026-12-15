# Data Model: 统一一等公民 Agent 升级（spec 03）

**Feature**: `023-agent-specialist-upgrade` | **Date**: 2026-12-14  
**Migration**: `migrations/00024_agent_specialist_upgrade.sql`（逐字取自 `docs/changelog/swarm-phase1/db_model.md` §2.2）

---

## 1. 数据库变更（`00024_agent_specialist_upgrade.sql`）

### `agents` 新增列
| Column | PG Type | Constraints |
|---|---|---|
| `role` | `text` | `NOT NULL DEFAULT 'specialist' CHECK (role IN ('coordinator','specialist','reviewer','edge_device'))` + `idx_agents_role` |
| `runtime_kind` | `text` | `NOT NULL DEFAULT 'local_react' CHECK (runtime_kind IN ('local_react','workflow_backed','remote_edge'))` |
| `when_to_use` | `text` | `NOT NULL DEFAULT ''` |
| `max_rounds` | `integer` | `NOT NULL DEFAULT 8 CHECK (max_rounds BETWEEN 1 AND 32)` |
| `permission_group_id` | `bigint` | 可空（FK 由 `00025` 补加）+ `idx_agents_permission_group_id` |
| `labels` | `jsonb` | `NOT NULL DEFAULT '{}'::jsonb` |

### 新增表 `agent_skills`
- `agent_id bigint NOT NULL REFERENCES agents(id) ON DELETE CASCADE`
- `skill_id bigint NOT NULL REFERENCES skills(id) ON DELETE RESTRICT`
- `created_at timestamptz NOT NULL DEFAULT now()`
- `PRIMARY KEY (agent_id, skill_id)` + `idx_agent_skills_skill_id`

### 新增表 `agent_mcp_servers`
- `agent_id bigint NOT NULL REFERENCES agents(id) ON DELETE CASCADE`
- `mcp_server_id bigint NOT NULL REFERENCES mcp_servers(id) ON DELETE RESTRICT`
- `created_at timestamptz NOT NULL DEFAULT now()`
- `PRIMARY KEY (agent_id, mcp_server_id)` + `idx_agent_mcp_servers_server_id`

### 新增表 `agent_test_traces`
- `id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY`
- `agent_id bigint NOT NULL`（弱引用，删 Agent 后留档）
- `agent_name text NOT NULL`
- `status text NOT NULL CHECK (status IN ('succeeded','failed'))`
- `prompt text NOT NULL`
- `model_name text NOT NULL DEFAULT ''`
- `rounds integer NOT NULL DEFAULT 0`
- `duration_ms integer NOT NULL DEFAULT 0`
- `output text NOT NULL DEFAULT ''`
- `error_msg text NOT NULL DEFAULT ''`
- `events jsonb NOT NULL DEFAULT '[]'::jsonb`
- `created_by text NOT NULL DEFAULT ''`
- `created_at timestamptz NOT NULL DEFAULT now()`
- `idx_agent_test_traces_agent_created ON (agent_id, created_at DESC)`

---

## 2. GORM 私有模型（`internal/agent/service/model.go`）

### Entity: `Agent`（增量字段）
- `Agent.Role` (`string`, `gorm:"not null"`)
- `Agent.RuntimeKind` (`string`, `gorm:"not null"`)
- `Agent.WhenToUse` (`string`, `gorm:"not null"`)
- `Agent.MaxRounds` (`int`, `gorm:"not null"` — 禁 GORM default tag)
- `Agent.PermissionGroupID` (`*uint64`)
- `Agent.Labels` (`map[string]string`, `gorm:"type:jsonb;serializer:json"`)

### Entity: `AgentSkill`
- `AgentSkill.AgentID` (`uint64`, `gorm:"primaryKey;not null"`)
- `AgentSkill.SkillID` (`uint64`, `gorm:"primaryKey;not null"`)
- `AgentSkill.CreatedAt` (`time.Time`, `gorm:"type:timestamptz;not null;default:now()"`)
- `TableName() string` → `"agent_skills"`

### Entity: `AgentMCPServer`
- `AgentMCPServer.AgentID` (`uint64`, `gorm:"primaryKey;not null"`)
- `AgentMCPServer.MCPServerID` (`uint64`, `gorm:"primaryKey;not null;column:mcp_server_id"`)
- `AgentMCPServer.CreatedAt` (`time.Time`, `gorm:"type:timestamptz;not null;default:now()"`)
- `TableName() string` → `"agent_mcp_servers"`

### Entity: `AgentTestTrace`
- 嵌入 `db.BaseAppendOnly`（`ID`, `CreatedAt`）
- `AgentTestTrace.AgentID` (`uint64`, `gorm:"not null"`)
- `AgentTestTrace.AgentName` (`string`, `gorm:"not null"`)
- `AgentTestTrace.Status` (`string`, `gorm:"not null"`)
- `AgentTestTrace.Prompt` (`string`, `gorm:"not null"`)
- `AgentTestTrace.ModelName` (`string`, `gorm:"not null"`)
- `AgentTestTrace.Rounds` (`int`, `gorm:"not null"`)
- `AgentTestTrace.DurationMs` (`int`, `gorm:"not null"`)
- `AgentTestTrace.Output` (`string`, `gorm:"not null"`)
- `AgentTestTrace.ErrorMsg` (`string`, `gorm:"not null"`)
- `AgentTestTrace.Events` (`[]agentapi.TraceEventSchema`, `gorm:"type:jsonb;serializer:json"`)
- `AgentTestTrace.CreatedBy` (`string`, `gorm:"not null"`)
- `TableName() string` → `"agent_test_traces"`

---

## 3. 请求与响应字段约束（`internal/agent/api/schema.go`）

- `CreateAgentReq.ToolIDs` / `UpdateAgentReq.ToolIDs` / `BindToolsReq.ToolIDs`：上限 `MaxToolBindings = 64`（放宽自 10），去重且元素 `>0`。
- `CreateAgentReq.Role` / `UpdateAgentReq.Role` / `ListAgentsReq.Role`：枚举 `coordinator | specialist | reviewer | edge_device`（创建/更新缺省为 `specialist`）。
- `CreateAgentReq.RuntimeKind` / `UpdateAgentReq.RuntimeKind`：枚举 `local_react | workflow_backed | remote_edge`（缺省为 `local_react`）。
- `CreateAgentReq.WhenToUse` / `UpdateAgentReq.WhenToUse`：最大长度 2000。
- `CreateAgentReq.MaxRounds` / `UpdateAgentReq.MaxRounds`：范围 `1..32`（缺省为 `8`）。
- `CreateAgentReq.PermissionGroupID` / `UpdateAgentReq.PermissionGroupID`：可选 `>0`。
- `CreateAgentReq.MCPServerIDs` / `UpdateAgentReq.MCPServerIDs`：最多 32 个，元素 `>0` 且去重。
- `CreateAgentReq.SkillIDs` / `UpdateAgentReq.SkillIDs`：最多 32 个，元素 `>0` 且去重。
- `CreateAgentReq.Labels` / `UpdateAgentReq.Labels`：可选 `map[string]string`（写库与响应均归一非 nil `{}`）。
- `TestAgentReq.AgentID`（`json:"-"`，必填 `>0`）、`TestAgentReq.Prompt`（`1..16000`）。
- `ListTestTracesReq.AgentID`（`json:"-"`，必填 `>0`）、`ListTestTracesReq.Limit`（`1..100`，默认 20）、`ListTestTracesReq.Cursor`（不透明 base64）。
- `GetTestTraceReq.AgentID`（`uri:"id"`, `>0`）、`GetTestTraceReq.TraceID`（`uri:"traceId"`, `>0`）。
