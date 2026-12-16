# Frontend API Contract — Agent Specialist Studio

对齐后端：[internal/agent/api/schema.go](../../../internal/agent/api/schema.go)、[internal/agent/handler/handler.go](../../../internal/agent/handler/handler.go)、[internal/workflow/api/schema.go](../../../internal/workflow/api/schema.go)。

## 1. `web/src/api/agent.ts`

### 枚举与常量
- `AgentRole = 'coordinator' | 'specialist' | 'reviewer' | 'edge_device'`
- `AgentRuntimeKind = 'local_react' | 'workflow_backed' | 'remote_edge'`
- `TraceEventType = 'llm_call' | 'tool_call' | 'tool_result'`
- `AGENT_MAX_TOOLS = 64`、`AGENT_MAX_MCP_SERVERS = 32`、`AGENT_MAX_SKILLS = 32`、`AGENT_MAX_WORKFLOW_TOOLS = 32`、`AGENT_MAX_KBS = 10`、`AGENT_MIN_ROUNDS = 1`、`AGENT_MAX_ROUNDS = 32`、`AGENT_MAX_WHEN_TO_USE = 2000`、`AGENT_MAX_TEST_PROMPT = 16000`

### 核心类型（响应全 snake_case + 字符串 ID；请求外键为 number）
- `AgentBase`：保留全部既有字段，新增 `role: AgentRole`、`runtime_kind: AgentRuntimeKind`、`when_to_use: string`、`max_rounds: number`、`permission_group_id: string | null`、`labels: Record<string, string>`
- `AgentItem`: `AgentBase & { model_name: string; tool_count: number; kb_count: number; skill_count: number; mcp_server_count: number }`
- `AgentDetail`: `AgentBase & { tool_ids: string[]; knowledge_base_ids: string[]; mcp_server_ids: string[]; skill_ids: string[]; workflow_tool_ids: string[] }`
- `AgentSaveData`：保留全部既有字段，新增 `role?: AgentRole`、`runtime_kind?: AgentRuntimeKind`、`when_to_use?: string`、`max_rounds?: number`、`permission_group_id?: number`、`mcp_server_ids?: number[]`、`skill_ids?: number[]`、`workflow_tool_ids?: number[]`、`labels?: Record<string, string>`
- `AgentListQuery`: `PageQuery & { role?: AgentRole }`
- `TraceEvent`: `{ seq: number; type: TraceEventType; round: number; started_at: string; duration_ms: number; status: 'succeeded' | 'failed'; model?: string; tool_name?: string; tool_call_id?: string; args?: Record<string, unknown>; output?: string; error?: string; is_error?: boolean; token_in?: number; token_out?: number; evidence_id?: string }`
- `TestAgentResult`: `{ trace_id: string; status: 'succeeded' | 'failed'; model_name: string; rounds: number; duration_ms: number; output: string; error_msg?: string; events: TraceEvent[] }`
- `TestTraceSummary`: `{ id: string; agent_id: string; agent_name: string; status: 'succeeded' | 'failed'; prompt: string; model_name: string; rounds: number; duration_ms: number; output: string; error_msg?: string; created_by: string; created_at: string }`
- `TestTraceDetail`: `TestTraceSummary & { events: TraceEvent[] }`

### 请求方法
| 方法 | HTTP | 路径 | 返回 |
|---|---|---|---|
| `getAgentList(params?: AgentListQuery)` | GET | `/agents` | `Promise<PageResult<AgentItem>>` |
| `getAgent(id: string)` | GET | `/agents/${id}` | `Promise<AgentDetail>` |
| `createAgent(data: AgentSaveData)` | POST | `/agents` | `Promise<AgentBase>` |
| `updateAgent(id: string, data: AgentSaveData)` | PUT | `/agents/${id}` | `Promise<AgentBase>` |
| `deleteAgent(id: string)` | DELETE | `/agents/${id}` | `Promise<void>` |
| `bindMcpTools(id: string, toolIds: number[])` | PUT | `/agents/${id}/mcp-tools` | `Promise<BindToolsResult>` |
| `testAgent(id: string, prompt: string)` | POST | `/agents/${id}/test` | `Promise<TestAgentResult>`（`timeout: 300_000`） |
| `listAgentTestTraces(id: string, params?: { limit?: number; cursor?: string })` | GET | `/agents/${id}/test-traces` | `Promise<CursorResult<TestTraceSummary>>` |
| `getAgentTestTrace(id: string, traceId: string)` | GET | `/agents/${id}/test-traces/${traceId}` | `Promise<TestTraceDetail>` |

## 2. `web/src/api/workflow.ts` 增量补充
- `WorkflowItem` 补充 `input_schema?: SchemaField[] | null`（后端列表接口已返回，仅补全 TS 类型）。
