# Data Model: 安全护栏网关与全局 Evidence（spec 04）

**Feature**: `024-mcp-guardrail-evidence` | **Date**: 2026-12-15  
**Migration**: `migrations/00025_guardrail_evidence_schema.sql`（逐字取自 `docs/changelog/swarm-phase1/db_model.md` §2.3）

---

## 1. 数据库变更（`00025_guardrail_evidence_schema.sql`）

### 表 `permission_groups`
- `id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY`
- `name text NOT NULL`（唯一索引 `uq_permission_groups_name`）
- `description text NOT NULL DEFAULT ''`
- `safety_mode text NOT NULL DEFAULT 'STRICT_READ_ONLY' CHECK (safety_mode IN ('STRICT_READ_ONLY','APPROVAL_ON_WRITE','PERMISSIVE'))`
- `created_by text NOT NULL DEFAULT ''`
- `created_at timestamptz NOT NULL DEFAULT now()`
- `updated_at timestamptz NOT NULL DEFAULT now()`

### `agents` 外键补齐
- `fk_agents_permission_group`: `FOREIGN KEY (permission_group_id) REFERENCES permission_groups(id) ON DELETE RESTRICT`

### 表 `guardrail_rules`
- `id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY`
- `permission_group_id bigint NOT NULL REFERENCES permission_groups(id) ON DELETE CASCADE`
- `tool_pattern text NOT NULL`
- `risk_level text NOT NULL CHECK (risk_level IN ('L0_READ_ONLY','L1_LOW_WRITE','L2_HIGH_CHANGE'))`
- `action text NOT NULL CHECK (action IN ('allow','ask','deny'))`
- `arg_regex text NOT NULL DEFAULT ''`
- `reason text NOT NULL DEFAULT ''`
- `priority integer NOT NULL DEFAULT 100`
- `enabled boolean NOT NULL DEFAULT true`
- `created_at timestamptz NOT NULL DEFAULT now()`
- `updated_at timestamptz NOT NULL DEFAULT now()`
- `idx_guardrail_rules_group_prio ON (permission_group_id, priority ASC, id ASC)`

### 表 `tool_evidences`
- `id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY`
- `evidence_id text NOT NULL`（唯一索引 `uq_tool_evidences_eid`）
- `run_id bigint`（可空，索引 `idx_tool_evidences_run_id (run_id, id ASC)`）
- `conversation_id bigint`（可空）
- `message_id bigint`（可空，联合索引 `idx_tool_evidences_conv_msg (conversation_id, message_id, id ASC)`）
- `producer_agent_id bigint`（可空）
- `device_id text NOT NULL DEFAULT ''`
- `source_type text NOT NULL CHECK (source_type IN ('mcp','workflow_tool','edge_agent','sandbox'))`
- `source_tool text NOT NULL`
- `args_json jsonb NOT NULL DEFAULT '{}'::jsonb`
- `summary text NOT NULL DEFAULT ''`
- `raw_content text NOT NULL DEFAULT ''`
- `raw_truncated boolean NOT NULL DEFAULT false`
- `raw_sha256 text NOT NULL`
- `is_error boolean NOT NULL DEFAULT false`
- `blocked_reason text NOT NULL DEFAULT ''`
- `duration_ms integer NOT NULL DEFAULT 0`
- `collected_at timestamptz NOT NULL DEFAULT now()`

---

## 2. GORM 私有模型（`internal/guardrail/service/model.go`）

### Entity: `PermissionGroup`
- 嵌入 `db.BaseMutable`（`ID`, `CreatedAt`, `UpdatedAt`）
- `PermissionGroup.Name` (`string`, `gorm:"not null"`)
- `PermissionGroup.Description` (`string`, `gorm:"not null"`)
- `PermissionGroup.SafetyMode` (`string`, `gorm:"not null"`)
- `PermissionGroup.CreatedBy` (`string`, `gorm:"not null"`)
- `TableName() string` → `"permission_groups"`

### Entity: `GuardrailRule`
- 嵌入 `db.BaseMutable`（`ID`, `CreatedAt`, `UpdatedAt`）
- `GuardrailRule.PermissionGroupID` (`uint64`, `gorm:"not null"`)
- `GuardrailRule.ToolPattern` (`string`, `gorm:"not null"`)
- `GuardrailRule.RiskLevel` (`string`, `gorm:"not null"`)
- `GuardrailRule.Action` (`string`, `gorm:"not null"`)
- `GuardrailRule.ArgRegex` (`string`, `gorm:"not null"`)
- `GuardrailRule.Reason` (`string`, `gorm:"not null"`)
- `GuardrailRule.Priority` (`int`, `gorm:"not null"` — 禁 GORM default tag)
- `GuardrailRule.Enabled` (`bool`, `gorm:"not null"` — 禁 GORM default tag)
- `TableName() string` → `"guardrail_rules"`

### Entity: `ToolEvidence`
- `ToolEvidence.ID` (`uint64`, `gorm:"primaryKey;autoIncrement"`)
- `ToolEvidence.EvidenceID` (`string`, `gorm:"not null"`)
- `ToolEvidence.RunID` (`*uint64`)
- `ToolEvidence.ConversationID` (`*uint64`)
- `ToolEvidence.MessageID` (`*uint64`)
- `ToolEvidence.ProducerAgentID` (`*uint64`)
- `ToolEvidence.DeviceID` (`string`, `gorm:"not null"`)
- `ToolEvidence.SourceType` (`string`, `gorm:"not null"`)
- `ToolEvidence.SourceTool` (`string`, `gorm:"not null"`)
- `ToolEvidence.ArgsJSON` (`map[string]any`, `gorm:"type:jsonb;serializer:json"`)
- `ToolEvidence.Summary` (`string`, `gorm:"not null"`)
- `ToolEvidence.RawContent` (`string`, `gorm:"not null"`)
- `ToolEvidence.RawTruncated` (`bool`, `gorm:"not null"` — 禁 GORM default tag)
- `ToolEvidence.RawSHA256` (`string`, `gorm:"not null"`)
- `ToolEvidence.IsError` (`bool`, `gorm:"not null"` — 禁 GORM default tag)
- `ToolEvidence.BlockedReason` (`string`, `gorm:"not null"`)
- `ToolEvidence.DurationMs` (`int`, `gorm:"not null"` — 禁 GORM default tag)
- `ToolEvidence.CollectedAt` (`time.Time`, `gorm:"type:timestamptz;not null;default:now()"`)
- `TableName() string` → `"tool_evidences"`

---

## 3. 请求与响应字段约束（`internal/guardrail/api/schema.go`）

- `UpsertPermissionGroupReq.Name`: `required,min=1,max=64`
- `UpsertPermissionGroupReq.Description`: `omitempty,max=512`
- `UpsertPermissionGroupReq.SafetyMode`: `required,oneof=STRICT_READ_ONLY APPROVAL_ON_WRITE PERMISSIVE`
- `UpsertPermissionGroupReq.Rules`: `required,max=100,dive`（可为空数组 `[]` 但不能为 `nil`；单组最多 100 条规则）
- `GuardrailRuleReq.ToolPattern`: `required,max=128`
- `GuardrailRuleReq.RiskLevel`: `required,oneof=L0_READ_ONLY L1_LOW_WRITE L2_HIGH_CHANGE`
- `GuardrailRuleReq.Action`: `required,oneof=allow ask deny`
- `GuardrailRuleReq.ArgRegex`: `omitempty,max=512`（保存期必须 `regexp.Compile` 通过，非法即 400）
- `GuardrailRuleReq.Reason`: `omitempty,max=256`
- `GuardrailRuleReq.Priority`: `omitempty,min=1,max=10000`（未传/0 时默认 100）
- `GuardrailRuleReq.Enabled`: `*bool`（未传默认 `true`）
- `EvaluateReq.GroupID` (`json:"-"`, `>0`), `EvaluateReq.ToolName` (`required,min=1,max=128`), `EvaluateReq.Args` (`map[string]any`)
- `ListPermissionGroupsReq.Page` (`omitempty,min=1`), `ListPermissionGroupsReq.PageSize` (`omitempty,min=1,max=100`)
- `GetEvidenceReq.EvidenceID` (`uri:"evidenceId"`, `required,min=1,max=64`)
