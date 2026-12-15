# Contracts: 统一一等公民 Agent 升级与单专家试跑（spec 03）

**Source of Truth**:
- [impl_spec_03_agent_specialist_upgrade.md](../../../docs/changelog/swarm-phase1/impl_spec_03_agent_specialist_upgrade.md) §3 & §4
- [api_contract.md](../../../docs/changelog/swarm-phase1/api_contract.md) §1.2 & §2.1
- [swarm-architecture-adr.md](../../../docs/design/swarm-architecture-adr.md) §3

---

## C0. `internal/platform/swarmtypes/types.go`（逐字取自 ADR §3，待 Step 5 确认提前落盘）

```go
package swarmtypes

import "time"

type AgentRole string

const (
	RoleCoordinator AgentRole = "coordinator"
	RoleSpecialist  AgentRole = "specialist"
	RoleReviewer    AgentRole = "reviewer"
	RoleEdgeDevice  AgentRole = "edge_device"
)

type RuntimeKind string

const (
	RuntimeLocalReact     RuntimeKind = "local_react"
	RuntimeWorkflowBacked RuntimeKind = "workflow_backed"
	RuntimeRemoteEdge     RuntimeKind = "remote_edge"
)

type RiskLevel string

const (
	RiskReadOnly   RiskLevel = "L0_READ_ONLY"
	RiskLowWrite   RiskLevel = "L1_LOW_WRITE"
	RiskHighChange RiskLevel = "L2_HIGH_CHANGE"
)

type EvidenceEnvelope struct {
	EvidenceID      string    `json:"evidence_id"`
	RunID           string    `json:"run_id"`
	ProducerAgentID string    `json:"producer_agent_id"`
	DeviceID        string    `json:"device_id,omitempty"`
	SourceType      string    `json:"source_type"`
	SourceTool      string    `json:"source_tool"`
	ArgsJSON        string    `json:"args_json"`
	Summary         string    `json:"summary"`
	RawSHA256       string    `json:"raw_sha256"`
	CollectedAt     time.Time `json:"collected_at"`
}

type AgentCard struct {
	AgentID     string            `json:"agent_id"`
	Name        string            `json:"name"`
	Role        AgentRole         `json:"role"`
	RuntimeKind RuntimeKind       `json:"runtime_kind"`
	WhenToUse   string            `json:"when_to_use"`
	Labels      map[string]string `json:"labels,omitempty"`
	Online      bool              `json:"online"`
}
```

---

## C1. `internal/agent/api/api.go` 扩展方法

在保留既有 `Create` / `Get` / `List` / `Update` / `Delete` / `BindTools` 零变化的前提下，新增：

```go
GetAgentCard(ctx context.Context, id uint64) (*swarmtypes.AgentCard, error)
ListAgentCards(ctx context.Context, ids []uint64) ([]swarmtypes.AgentCard, error)
TestRun(ctx context.Context, req TestAgentReq) (*TestAgentResult, error)
ListTestTraces(ctx context.Context, req ListTestTracesReq) (*TestTraceListResult, error)
GetTestTrace(ctx context.Context, req GetTestTraceReq) (*TestTraceDetailSchema, error)
```

---

## C2. 单专家试跑与 Trace Schema（冻结自 spec 03 §3.2）

```go
type TraceEventSchema struct {
	Seq        int            `json:"seq"`
	Type       string         `json:"type"` // llm_call | tool_call | tool_result
	Round      int            `json:"round"`
	StartedAt  time.Time      `json:"started_at"`
	DurationMs int            `json:"duration_ms"`
	Status     string         `json:"status"` // succeeded | failed
	Model      string         `json:"model,omitempty"`
	ToolName   string         `json:"tool_name,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	Args       map[string]any `json:"args,omitempty"`
	Output     string         `json:"output,omitempty"`
	Error      string         `json:"error,omitempty"`
	IsError    bool           `json:"is_error,omitempty"`
	TokenIn    int64          `json:"token_in,omitempty"`
	TokenOut   int64          `json:"token_out,omitempty"`
}

type TestAgentReq struct {
	AgentID uint64 `json:"-"`
	Prompt  string `json:"prompt" binding:"required,min=1,max=16000"`
}

type TestAgentResult struct {
	TraceID    string             `json:"trace_id"`
	Status     string             `json:"status"` // succeeded | failed
	ModelName  string             `json:"model_name"`
	Rounds     int                `json:"rounds"`
	DurationMs int                `json:"duration_ms"`
	Output     string             `json:"output"`
	ErrorMsg   string             `json:"error_msg,omitempty"`
	Events     []TraceEventSchema `json:"events"`
}
```

---

## C3. REST 路由扩展（`/api/v1/agents`）

| 方法 | 路径 | 语义 | 成功码 | 错误映射 |
|---|---|---|---|---|
| `GET` | `/api/v1/agents?role=...` | 既有列表增加可选 `role` 筛选与 `skill_count`/`mcp_server_count` | 200 | 400 |
| `POST` | `/api/v1/agents/:id/test` | 单专家独立试跑（阻塞返回 `TestAgentResult`） | 200 | 400, 404 (`AGENT_NOT_FOUND`/`MODEL_NOT_FOUND`) |
| `GET` | `/api/v1/agents/:id/test-traces` | 单专家试跑历史列表（游标分页，不含 `events`） | 200 | 400, 404 (`AGENT_NOT_FOUND`) |
| `GET` | `/api/v1/agents/:id/test-traces/:traceId` | 单专家试跑详细事件流（校验 `agent_id` 归属） | 200 | 400, 404 (`AGENT_TEST_TRACE_NOT_FOUND`) |

新增哨兵：`ErrTestTraceNotFound = errors.New("AGENT_TEST_TRACE_NOT_FOUND")`（404）；绑定不存在技能/MCP Server 时在 `failAgent` 中复用映射 `skillsapi.ErrSkillNotFound`（404 `SKILL_NOT_FOUND`）与 `mcpapi.ErrMCPServerNotFound`（404 `MCP_SERVER_NOT_FOUND`）。
