# Frontend API Contract — Skills & Guardrail

对齐后端真实实现：[internal/skills/api/schema.go](../../../internal/skills/api/schema.go)、[internal/skills/handler/handler.go](../../../internal/skills/handler/handler.go)、[internal/guardrail/api/schema.go](../../../internal/guardrail/api/schema.go)、[internal/guardrail/handler/handler.go](../../../internal/guardrail/handler/handler.go)。

## 1. `web/src/api/skills.ts`

### 类型定义（snake_case，ID 全字符串）
- `SkillSummary`: `{ id, name, description, content_hash, version, enabled, created_by, created_at, updated_at }`
- `SkillDetail`: `SkillSummary & { body: string }`
- `SkillSaveData`: `{ name: string; description?: string; body: string; enabled: boolean }`
- 校验常量：`SKILL_NAME_RE = /^[a-z0-9][a-z0-9_-]{0,63}$/`、`SKILL_MAX_NAME = 64`、`SKILL_MAX_DESC = 512`、`SKILL_MAX_BODY = 65536`

### 请求方法（基于 `@/utils/request`）
| 方法 | HTTP | 路径 | 返回 |
|---|---|---|---|
| `getSkillList(params?: PageQuery)` | GET | `/skills` | `Promise<PageResult<SkillSummary>>`（经 `getList`） |
| `getSkill(id: string)` | GET | `/skills/${id}` | `Promise<SkillDetail>` |
| `createSkill(data: SkillSaveData)` | POST | `/skills` | `Promise<SkillDetail>` |
| `updateSkill(id: string, data: SkillSaveData)` | PUT | `/skills/${id}` | `Promise<SkillDetail>` |
| `deleteSkill(id: string)` | DELETE | `/skills/${id}` | `Promise<void>` |

## 2. `web/src/api/guardrail.ts`

### 类型与枚举常量
- `SafetyMode = 'STRICT_READ_ONLY' | 'APPROVAL_ON_WRITE' | 'PERMISSIVE'`
- `RiskLevel = 'L0_READ_ONLY' | 'L1_LOW_WRITE' | 'L2_HIGH_CHANGE'`
- `GuardrailAction = 'allow' | 'ask' | 'deny'`
- `PermissionGroupItem`: `{ id, name, description, safety_mode, created_by, created_at, updated_at, rule_count }`
- `GuardrailRuleItem`: `{ id, permission_group_id, tool_pattern, risk_level, action, arg_regex, reason, priority, enabled, created_at, updated_at }`
- `PermissionGroupDetail`: `Omit<PermissionGroupItem, 'rule_count'> & { rules: GuardrailRuleItem[] }`
- `GuardrailRuleSaveData`: `{ tool_pattern: string; risk_level: RiskLevel; action: GuardrailAction; arg_regex?: string; reason?: string; priority?: number; enabled?: boolean }`
- `PermissionGroupSaveData`: `{ name: string; description?: string; safety_mode: SafetyMode; rules: GuardrailRuleSaveData[] }`（`rules` 恒为数组，空传 `[]`）
- `EvaluateGuardrailData`: `{ tool_name: string; args?: Record<string, unknown> }`
- `EvaluateGuardrailResult`: `{ action: GuardrailAction; risk_level: RiskLevel; reason: string; matched_rule_id?: string; matched_pattern?: string; builtin_triggered?: boolean; candidate_names: string[] }`
- `EvidenceDetail`: `{ id, evidence_id, run_id?, conversation_id?, message_id?, producer_agent_id?, device_id?, source_type, source_tool, args_json, summary, raw_content, raw_truncated, raw_sha256, is_error, blocked_reason?, duration_ms, collected_at }`（同步导出 `getEvidence(evidenceId)` 供后续 spec 11/13/14 复用）

### 请求方法（基于 `@/utils/request`）
| 方法 | HTTP | 路径 | 返回 |
|---|---|---|---|
| `getPermissionGroupList(params?: PageQuery)` | GET | `/permission-groups` | `Promise<PageResult<PermissionGroupItem>>`（经 `getList`） |
| `getPermissionGroup(id: string)` | GET | `/permission-groups/${id}` | `Promise<PermissionGroupDetail>` |
| `createPermissionGroup(data: PermissionGroupSaveData)` | POST | `/permission-groups` | `Promise<PermissionGroupDetail>` |
| `updatePermissionGroup(id: string, data: PermissionGroupSaveData)` | PUT | `/permission-groups/${id}` | `Promise<PermissionGroupDetail>` |
| `deletePermissionGroup(id: string)` | DELETE | `/permission-groups/${id}` | `Promise<void>` |
| `evaluatePermissionGroup(id: string, data: EvaluateGuardrailData)` | POST | `/permission-groups/${id}/evaluate` | `Promise<EvaluateGuardrailResult>` |
| `getEvidence(evidenceId: string)` | GET | `/evidences/${evidenceId}` | `Promise<EvidenceDetail>` |
