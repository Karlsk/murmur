# Contracts: 安全护栏网关与全局 Evidence（spec 04）

**Source of Truth**:
- [impl_spec_04_mcp_guardrail_evidence.md](../../../docs/changelog/swarm-phase1/impl_spec_04_mcp_guardrail_evidence.md) §2 & §3
- [api_contract.md](../../../docs/changelog/swarm-phase1/api_contract.md) §1.3 & §2.2
- [db_model.md](../../../docs/changelog/swarm-phase1/db_model.md) §2.3

---

## C0. `internal/platform/tool/hook.go` 纯增量字段（待 Step 5 确认）

```go
type HookDecision struct {
	Action       HookAction
	Reason       string
	RiskLevel    string
	RuleID       uint64
	// CachedResult 非 nil 且 Action == HookAllow 时表示前置缓存命中：
	// reactloop 跳过 reg.Invoke，仍逆序调用 AfterExecute（保证 Evidence 落盘与头部注入）。
	CachedResult *ToolResult
}
```

---

## C1. `internal/guardrail/api` 公开接口与审批放行上下文

```go
type GuardrailService interface {
	Create(ctx context.Context, req UpsertPermissionGroupReq) (*PermissionGroupDetailSchema, error)
	List(ctx context.Context, req ListPermissionGroupsReq) (*PermissionGroupListResult, error)
	Get(ctx context.Context, id uint64) (*PermissionGroupDetailSchema, error)
	Update(ctx context.Context, id uint64, req UpsertPermissionGroupReq) (*PermissionGroupDetailSchema, error)
	Delete(ctx context.Context, id uint64) error
	Evaluate(ctx context.Context, req EvaluateReq) (*EvaluateResult, error)
	BuildToolHook(scope HookScope) tool.ToolHook
}

type EvidenceService interface {
	GetByEvidenceID(ctx context.Context, evidenceID string) (*EvidenceDetailSchema, error)
	ValidateCitations(ctx context.Context, runID uint64, evidenceIDs []string) (missing []string, err error)
	ListByRunID(ctx context.Context, runID uint64) ([]EvidenceSummarySchema, error)
	ListByConversationMessage(ctx context.Context, conversationID, messageID uint64) ([]EvidenceSummarySchema, error)
}

type HookScope struct {
	PermissionGroupID *uint64
	SafetyMode        string // 可选覆盖（如 SwarmRun 级 STRICT_READ_ONLY，只严不松）
	RunID             *uint64
	ConversationID    *uint64
	MessageID         *uint64
	ProducerAgentID   *uint64
	DeviceID          string
	SourceType        string // mcp | workflow_tool | edge_agent | sandbox（空时按工具名推导）
}

// 审批一次性放行令牌（由 HITL 恢复流程注入 ctx，仅跳过对应 callID 的 HookAsk）。
func WithApprovedCallID(ctx context.Context, callID string) context.Context
func ApprovedCallIDFrom(ctx context.Context) (string, bool)
```

---

## C2. 哨兵错误（`internal/guardrail/api/errors.go`）

| 哨兵 | Code (`Error()`) | HTTP 状态码 | 触发场景 |
|---|---|---|---|
| `ErrGuardrailBlocked` | `GUARDRAIL_BLOCKED` | 403 | 命中只读锁、工具拒绝或高危参数拦截 |
| `ErrPermissionGroupNotFound` | `PERMISSION_GROUP_NOT_FOUND` | 404 | 权限组不存在（含 `fk_agents_permission_group` 23503） |
| `ErrPermissionGroupNameConflict` | `PERMISSION_GROUP_NAME_CONFLICT` | 409 | 权限组名称唯一约束 `uq_permission_groups_name` 23505 |
| `ErrPermissionGroupInUse` | `PERMISSION_GROUP_IN_USE` | 409 | 权限组被 Agent 引用删除受 `fk_agents_permission_group` RESTRICT 挡 |
| `ErrEvidenceNotFound` | `EVIDENCE_NOT_FOUND` | 404 | 按 `evidence_id` 查询不存在 |
| `ErrEvidenceCitationInvalid` | `EVIDENCE_CITATION_INVALID` | 422 | 结案结论引用了伪造或非本 Run 的 `evidence_id` |

---

## C3. REST 路由（`/api/v1`）

| 方法 | 路径 | 语义 | 成功码 | 错误映射 |
|---|---|---|---|---|
| `POST` | `/api/v1/permission-groups` | 创建权限组（含内嵌 `rules[]`） | 201 | 400（含非法 `arg_regex`）, 409 `PERMISSION_GROUP_NAME_CONFLICT` |
| `GET` | `/api/v1/permission-groups` | 权限组列表（偏移分页 + `rule_count` 批量计数） | 200 | 400 |
| `GET` | `/api/v1/permission-groups/:id` | 权限组详情（含按 `priority ASC, id ASC` 排序的 `rules[]`） | 200 | 400, 404 `PERMISSION_GROUP_NOT_FOUND` |
| `PUT` | `/api/v1/permission-groups/:id` | 整体更新权限组与规则链（事务内原子先删后插） | 200 | 400, 404, 409 |
| `DELETE` | `/api/v1/permission-groups/:id` | 真删（级联删 `guardrail_rules`；被 Agent 引用返 409） | 204 | 400, 404, 409 `PERMISSION_GROUP_IN_USE` |
| `POST` | `/api/v1/permission-groups/:id/evaluate` | 干跑测试护栏命中 | 200 | 400, 404 `PERMISSION_GROUP_NOT_FOUND` |
| `GET` | `/api/v1/evidences/:evidenceId` | 按 `evidence_id` 查询原始证据详情 | 200 | 400, 404 `EVIDENCE_NOT_FOUND` |

---

## C4. `AfterExecute` 证据头部格式（冻结自 spec 04 §3.2）

```text
[evidence_id: ev_01JXYZ... | tool: s1__display_bgp_peer | collected_at: 2026-12-15T03:00:00Z]
<工具输出内容>
```

---

## C5. MCP `stdio` 命令安全策略（`internal/mcp/api` + `internal/mcp/service/mcpclient.go`）

- 导出函数：`mcpapi.ValidateStdioCommand(command string) error`
- 规则：
  1. 空命令拒绝；
  2. 可执行文件 basename（去 `.exe`、转小写）严禁命中 Shell 黑名单：`sh`, `bash`, `zsh`, `dash`, `fish`, `ksh`, `csh`, `tcsh`, `cmd`, `powershell`, `pwsh`；
  3. 可执行文件 basename 须在默认白名单 `{npx, uvx, uv, node, python, python3, deno, bun, docker}` 中；
  4. 禁止内联代码执行参数：`python`/`python3` 的 `-c`、`node` 的 `-e`/`--eval`/`-p`/`--print`。
- 执行点：注册/更新 `validateMCPServer` 与 `mcpclient.go` `newTransport` 拉起子进程前双处强制校验。
