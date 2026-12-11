# 一期群智运维平台接口契约（swarm-phase1 / api_contract）

> 状态：**接口契约定稿，待分篇实施**（2026-12-11）；前置数据模型见 [db_model.md](./db_model.md)；上位架构见 [swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)。  
> 通用约定严格对齐本仓 `CLAUDE.md`：统一信封 `respond.Result`（`success / data / error / meta`）、ID 字符串化、时间 RFC 3339 UTC、列表空返 `[]` 禁 `null`、配置表偏移分页（`page`/`page_size`）、大轨迹表游标分页。

---

## 1. 路由总表

### 1.1 Skills 模块（`internal/skills`）
| 方法 | 路径 | 语义 | 成功码 |
|---|---|---|---|
| POST | `/api/v1/skills` | 创建 Skill（`SKILL.md`） | 201 |
| GET | `/api/v1/skills` | 列表（偏移分页，不含全文 `body`） | 200 |
| GET | `/api/v1/skills/{id}` | 详情（含完整 `body` 与 `version`） | 200 |
| PUT | `/api/v1/skills/{id}` | 更新（自动递增 `version` 并重算 `content_hash`） | 200 |
| DELETE | `/api/v1/skills/{id}` | 删除（被 Agent 绑定返回 409 `SKILL_IN_USE`） | 204 |

### 1.2 升级版 Agent / 专家库模块（`internal/agent`）
| 方法 | 路径 | 语义 | 成功码 |
|---|---|---|---|
| POST/GET/PUT/DELETE | `/api/v1/agents` & `/api/v1/agents/{id}` | 扩展现有 CRUD：支持 `role`/`runtime_kind`/`when_to_use`/`max_rounds`/`permission_group_id`/`skill_ids`/`mcp_server_ids`/`tool_ids`/`workflow_tool_ids`/`labels`；`GET /agents?role=specialist` 支持按角色筛选 | 201/200/204 |
| POST | `/api/v1/agents/{id}/test` | 单专家独立试跑（阻塞返回终答 + 结构化 `trace_id`） | 200 |
| GET | `/api/v1/agents/{id}/test-traces` | 单专家试跑历史列表（游标分页） | 200 |
| GET | `/api/v1/agents/{id}/test-traces/{traceId}` | 单专家试跑详细事件流 | 200 |

### 1.3 安全护栏、权限组与证据模块（`internal/guardrail`）
| 方法 | 路径 | 语义 | 成功码 |
|---|---|---|---|
| POST/GET/PUT/DELETE | `/api/v1/permission-groups` & `/{id}` | 权限组 CRUD（含内嵌 `rules[]` 整组保存；被引用删返 409） | 201/200/204 |
| POST | `/api/v1/permission-groups/{id}/evaluate` | 干跑测试护栏命中（输入 `tool_name` + `args` 返回 `allow/ask/deny` 与命中规则） | 200 |
| GET | `/api/v1/evidences/{evidenceId}` | 按 `evidence_id` 查询原始证据（含 `raw_content`、`raw_sha256`、来源工具与参数） | 200 |

### 1.4 群体智能战队与运行模块（`internal/swarm`）
| 方法 | 路径 | 语义 | 成功码 |
|---|---|---|---|
| POST | `/api/v1/swarm/teams` | 创建群智战队（默认 `draft`） | 201 |
| GET | `/api/v1/swarm/teams` | 战队列表（偏移分页） | 200 |
| GET | `/api/v1/swarm/teams/{id}` | 战队详情（含主控、专家成员与评审成员） | 200 |
| PUT | `/api/v1/swarm/teams/{id}` | 更新战队配置（不改 `status`） | 200 |
| DELETE | `/api/v1/swarm/teams/{id}` | 删除战队（保留历史 `swarm_runs`） | 204 |
| POST | `/api/v1/swarm/teams/{id}/publish` | 发布前强校验（主控存在、至少 1 专家、若开启变更评审需至少 1 `reviewer`）→ `published` | 200 |
| POST | `/api/v1/swarm/teams/{id}/disable` | 停用战队 → `disabled` | 200 |
| POST | `/api/v1/swarm/teams/{id}/runs` | 启动一次群智运行（支持 `stream: true` 返回 SSE 或异步返回 `run_id`） | 200/202 |
| GET | `/api/v1/swarm/runs` | 运行列表（按 `team_id`/`status` 筛选，游标分页） | 200 |
| GET | `/api/v1/swarm/runs/{runId}` | 运行详情（含最终结论、Token/耗时汇总与状态） | 200 |
| GET | `/api/v1/swarm/runs/{runId}/stream` | 订阅/重连运行实时 SSE 事件流（支持 `Last-Event-ID` 断点补发） | 200 (SSE) |
| POST | `/api/v1/swarm/runs/{runId}/cancel` | 中止运行中的群智任务（级联取消并发专家） | 200 |
| GET | `/api/v1/swarm/runs/{runId}/blackboard` | 获取共享认知黑板全量快照（`plan_steps`/`hypotheses`/`findings`/`assist_requests`/`evidences` 摘要） | 200 |
| GET | `/api/v1/swarm/runs/{runId}/audit-trace` | 获取全链路决策因果审计流（`trace_events` 顺序回放） | 200 |
| GET | `/api/v1/swarm/approvals` | 待处理审批列表（`status=pending`） | 200 |
| POST | `/api/v1/swarm/approvals/{approvalId}/decide` | 人工审批决策（`decision: approve | reject`，触发挂起 Run 恢复或终止） | 200 |

### 1.5 Chat 对话轨迹聚合（`internal/chat`，spec 14）
| 方法 | 路径 | 语义 | 成功码 |
|---|---|---|---|
| GET | `/api/v1/conversations/{id}/messages/{messageId}/trace` | 聚合查询单轮对话轨迹（`executions` 每轮 LLM 耗时/Token + `tool_evidences` 工具/护栏/证据链 + 关联 `workflow_run` / `swarm_run` 摘要） | 200 |

---

## 2. 核心 Go 契约 Schema

> **全仓 ID 序列化冻结规则（与 `synapse-os-all` 既有约定严格对齐）**：
> - **顶层 REST 请求体中的外键 ID**：传数值 `uint64`（与 `agent/api/schema.go` 一致）；
> - **`workflow` 节点 `jsonb config` 内嵌外键**（如 `model_id`/`workflow_id`）：保持 `,string` 字符串化；
> - **全部 HTTP 响应体中的 ID**：一律字符串化（`string`），保护前端 JS `2^53` 精度。

### 2.1 Skills 与升级版 Agent（节选增量字段）
```go
type CreateSkillReq struct {
    Name        string `json:"name" binding:"required,min=1,max=64"`
    Description string `json:"description" binding:"omitempty,max=512"`
    Body        string `json:"body" binding:"required,min=1,max=65536"`
    Enabled     *bool  `json:"enabled"`
}

// CreateAgentReq 在现有字段上做纯增量扩展（全部新字段带默认值，存量请求向后兼容）。
type AgentSpecialistExtension struct {
    Role              string            `json:"role" binding:"omitempty,oneof=coordinator specialist reviewer edge_device"`
    RuntimeKind       string            `json:"runtime_kind" binding:"omitempty,oneof=local_react workflow_backed remote_edge"`
    WhenToUse         string            `json:"when_to_use" binding:"omitempty,max=2000"`
    MaxRounds         *int              `json:"max_rounds" binding:"omitempty,min=1,max=32"`
    PermissionGroupID *uint64           `json:"permission_group_id" binding:"omitempty,gt=0"`
    MCPServerIDs      []uint64          `json:"mcp_server_ids" binding:"omitempty,max=32,dive,gt=0"`
    SkillIDs          []uint64          `json:"skill_ids" binding:"omitempty,max=32,dive,gt=0"`
    WorkflowToolIDs   []uint64          `json:"workflow_tool_ids" binding:"omitempty,max=32,dive,gt=0"`
    Labels            map[string]string `json:"labels" binding:"omitempty"`
}
```
> 同步调整 `agent/api/schema.go`：`MaxToolBindings` 由 `10` 放宽至 `64`（并支持 `mcp_server_ids` 整服动态全量绑定 + `tool_ids` 精细白名单并集）。

### 2.2 PermissionGroup & Guardrail 规则
```go
type UpsertPermissionGroupReq struct {
    Name        string             `json:"name" binding:"required,min=1,max=64"`
    Description string             `json:"description" binding:"omitempty,max=512"`
    SafetyMode  string             `json:"safety_mode" binding:"required,oneof=STRICT_READ_ONLY APPROVAL_ON_WRITE PERMISSIVE"`
    Rules       []GuardrailRuleReq `json:"rules" binding:"required,max=100,dive"`
}

type GuardrailRuleReq struct {
    ToolPattern string `json:"tool_pattern" binding:"required,max=128"` // 同时匹配逻辑名 (<server_name>__<tool> / <tool>) 与运行时派生名 (s{serverID}__<tool> / wf__<slug>)，支持 * 通配
    RiskLevel   string `json:"risk_level" binding:"required,oneof=L0_READ_ONLY L1_LOW_WRITE L2_HIGH_CHANGE"`
    Action      string `json:"action" binding:"required,oneof=allow ask deny"`
    ArgRegex    string `json:"arg_regex" binding:"omitempty,max=512"`   // 正则合法性保存期校验
    Reason      string `json:"reason" binding:"omitempty,max=256"`
    Priority    int    `json:"priority" binding:"omitempty,min=1,max=10000"`
    Enabled     *bool  `json:"enabled"`
}
```

### 2.3 SwarmTeam & SwarmRun & 审批
```go
type UpsertSwarmTeamReq struct {
    Name                string                `json:"name" binding:"required,min=1,max=128"`
    Description         string                `json:"description" binding:"omitempty,max=1000"`
    CoordinatorAgentID  uint64                `json:"coordinator_agent_id" binding:"required,gt=0"`
    SafetyMode          string                `json:"safety_mode" binding:"required,oneof=STRICT_READ_ONLY APPROVAL_ON_WRITE"`
    MaxAssistDepth      *int                  `json:"max_assist_depth" binding:"omitempty,min=0,max=5"`
    MaxWorkerCalls      *int                  `json:"max_worker_calls" binding:"omitempty,min=1,max=64"`
    RequireReviewChange *bool                 `json:"require_review_change"`
    OutputSchema        []SchemaField         `json:"output_schema" binding:"omitempty"`
    Members             []SwarmTeamMemberReq  `json:"members" binding:"required,min=1,max=64,dive"`
}

type SwarmTeamMemberReq struct {
    AgentID    uint64 `json:"agent_id" binding:"required,gt=0"`
    MemberRole string `json:"member_role" binding:"required,oneof=specialist reviewer edge_device"`
    Priority   int    `json:"priority" binding:"omitempty,min=1,max=1000"`
}

type StartSwarmRunReq struct {
    Input         string         `json:"input" binding:"required,min=1,max=32000"`
    Context       map[string]any `json:"context" binding:"omitempty"`
    SafetyMode    string         `json:"safety_mode" binding:"omitempty,oneof=STRICT_READ_ONLY APPROVAL_ON_WRITE"`
    TriggerSource string         `json:"trigger_source" binding:"omitempty,oneof=console chat webhook api"`
    Stream        bool           `json:"stream"`
}

type DecideApprovalReq struct {
    Decision string `json:"decision" binding:"required,oneof=approve reject"`
    Comment  string `json:"comment" binding:"omitempty,max=1000"`
}
```

---

## 3. SwarmRun SSE 事件流契约

端点：`POST /api/v1/swarm/teams/{id}/runs`（当 `stream=true`）或 `GET /api/v1/swarm/runs/{runId}/stream`。  
响应头：`Content-Type: text/event-stream`、`Cache-Control: no-store`、`X-Accel-Buffering: no`。  
每帧均带单调递增 `id: <seq>`，支持浏览器 `Last-Event-ID` 断线重连补发：

| `event` 类型 | 触发时机 | 关键载荷字段 |
|---|---|---|
| `run_started` | Run 启动 | `run_id`, `team_name`, `safety_mode` |
| `plan_updated` | 主控制定/更新计划（Plan/Re-plan） | `plan_version`, `steps[]` |
| `agent_dispatched` | 派发专家或评审员 | `agent_id`, `agent_name`, `role`, `step_key`, `instruction` |
| `agent_delta` | 专家/主控流式输出分片 | `agent_id`, `agent_name`, `delta` |
| `tool_call` / `tool_result` | 工具调用与返回 | `agent_id`, `tool_name`, `args`, `evidence_id`, `is_error`, `blocked_reason` |
| `blackboard_updated` | 新增 `finding` 或 `hypothesis` 状态变化 | `kind` (`finding`/`hypothesis`/`conflict`), `record` |
| `assist_requested` | 专家发起受控自组织协查 | `from_agent_id`, `target_domain`, `depth`, `status` |
| `review_completed` | 变更方案独立评审完成 | `reviewer_agent_id`, `verdict` (`approved`/`vetoed`), `comment` |
| `approval_required` | 命中高危操作或变更方案待人工拍板 | `approval_id`, `approval_type`, `title`, `proposal`, `evidence_ids` |
| `run_finished` | Run 终态（`succeeded`/`failed`/`cancelled`） | `status`, `final_output`, `final_structured`, `usage`, `error` |
