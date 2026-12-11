# Swarm Phase 1 实现 spec 14：`/chat` 对话页全链路轨迹可视化（后端聚合 API + 前端 Trace 抽屉）

> **状态**：待实施 ｜ **端**：全栈（后端 0.5d + 前端 1d） ｜ **预估**：1.5 人天  
> **上位契约**：[db_model.md](./db_model.md)（`00025` `tool_evidences` 与 `00028` `swarm_runs` 的 `conversation_id`/`message_id` 关联列）、[api_contract.md](./api_contract.md)（§1.5）、[docs/changelog/chat/tool_events_frontend_spec.md](../chat/tool_events_frontend_spec.md)  
> **前置依赖**：spec 04（`GuardrailHook` 与 `tool_evidences`）、spec 09（`chat` 桥接 `swarm`）、spec 13（`EvidenceViewerDrawer.vue`）  
> **迁移假设**：零新增迁移（复用既有 `executions` / `workflow_runs` 与 `00025` / `00028` 已规划字段）

---

## 1. 背景与痛点

当前 `synapse-os-all` 的 `/chat` 对话页仅在气泡内渲染极简 `ToolActivityCard.vue`（无耗时、无 Token、无每轮 LLM 调用模型/输入输出、无护栏拦截明细、无绑定 Workflow 节点轨迹、历史回放不标 `is_error`），导致用户在日常对话排障时几乎是黑盒。  
本篇补齐 `/chat` 对话单轮与整会话的完整轨迹透视能力，实现与 `SwarmWorkbench`、单专家试跑台同等级的可观测与可审计体验。

---

## 2. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| 对话级 Trace 抽屉交互 | `/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/agent-web/src/views/chat/ChatTraceDrawer.vue`<br>`/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/agent-web/src/views/chat/ChatSubAgentRunDrawer.vue` | 参考按轮次展示 `llm_call`（模型/Token/耗时）+ `tool_call`（参数/返回/错误）的折叠时间线布局 |
| 现有 `executions` 分区表与索引 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/migrations/00007_executions.sql`<br>`/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/platform/logging/` | 直接利用 `idx_executions_conv_time (conversation_id, created_at)` 按回合时间窗查询，不修改分区表 DDL |
| 现有 `chat` 后端与前端基线 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/chat/{api,service,handler}`<br>`/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/web/src/views/chat/ChatView.vue`<br>`/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/web/src/components/chat/{MessageList,ToolActivityCard}.vue` | 在现有消息流与组件上纯增量扩展，零破坏存量对话行为 |

---

## 3. 交付物

| # | 端 | 交付物 | 路径 |
|---|---|---|---|
| 1 | 后端 | `chat` 轨迹聚合契约与只读查询（`GetMessageTrace`）+ `chat` 调 `reactloop` 时向 `GuardrailHook` 注入 `conversation_id` / `message_id` | `internal/chat/api/{api,schema}.go`<br>`internal/chat/service/{trace,turn}.go`<br>`internal/chat/handler/handler.go` |
| 2 | 后端 | `guardrail/api` 新增按 `(conversation_id, message_id)` 查询证据清单方法；`workflow/api` / `swarm/api` 提供按 `(conversation_id, message_id)` 查关联 Run 摘要的窄接口 | `internal/guardrail/api/api.go`<br>`internal/workflow/api/api.go`<br>`internal/swarm/api/api.go` |
| 3 | 前端 | `chat.ts` 新增 `getMessageTrace` API + `ToolActivityCard.vue` 增补 `evidence_id` 与耗时徽标 | `web/src/api/chat.ts`<br>`web/src/components/chat/ToolActivityCard.vue` |
| 4 | 前端 | 对话轨迹抽屉组件 `ChatTraceDrawer.vue` + 在 `MessageList.vue` 每条助手终答气泡底部挂载「查看轨迹」入口（联动 `EvidenceViewerDrawer.vue` 与 Swarm/Workflow 详情跳转） | `web/src/components/chat/ChatTraceDrawer.vue`<br>`web/src/components/chat/MessageList.vue` |

---

## 4. 冻结契约

### 4.1 后端路由与响应 Schema
- **路由**：`GET /api/v1/conversations/{id}/messages/{messageId}/trace`（归属当前登录用户校验，无权或不存在返 `404`）
- **响应结构**：
```go
type MessageTraceSchema struct {
    ConversationID string                 `json:"conversation_id"`
    MessageID      string                 `json:"message_id"`
    Summary        MessageTraceSummary    `json:"summary"`
    LLMRounds      []LLMExecutionTrace    `json:"llm_rounds"`     // 来自 executions（按时间窗归属该回合）
    ToolEvidences  []ToolEvidenceTrace    `json:"tool_evidences"` // 来自 tool_evidences（按 conversation_id+message_id 精确匹配）
    WorkflowRun    *WorkflowRunTraceBrief `json:"workflow_run,omitempty"`
    SwarmRun       *SwarmRunTraceBrief    `json:"swarm_run,omitempty"`
}

type MessageTraceSummary struct {
    ModelName        string `json:"model_name"`
    Rounds           int    `json:"rounds"`
    ToolCalls        int    `json:"tool_calls"`
    BlockedCalls     int    `json:"blocked_calls"`
    PromptTokens     int64  `json:"prompt_tokens"`
    CompletionTokens int64  `json:"completion_tokens"`
    TotalTokens      int64  `json:"total_tokens"`
    TotalDurationMs  int    `json:"total_duration_ms"`
}

type LLMExecutionTrace struct {
    Round            int       `json:"round"`
    ModelName        string    `json:"model_name"`
    PromptTokens     int64     `json:"prompt_tokens"`
    CompletionTokens int64     `json:"completion_tokens"`
    DurationMs       int       `json:"duration_ms"`
    FinishReason     string    `json:"finish_reason"`
    ErrorClass       string    `json:"error_class,omitempty"`
    CreatedAt        time.Time `json:"created_at"`
}

type ToolEvidenceTrace struct {
    EvidenceID    string    `json:"evidence_id"`
    SourceType    string    `json:"source_type"`
    SourceTool    string    `json:"source_tool"`
    ArgsJSON      string    `json:"args_json"`
    Summary       string    `json:"summary"`
    IsError       bool      `json:"is_error"`
    BlockedReason string    `json:"blocked_reason,omitempty"`
    DurationMs    int       `json:"duration_ms"`
    CollectedAt   time.Time `json:"collected_at"`
}
```

### 4.2 聚合关联规则（不改 `executions` 分区表 DDL）
1. **归属当前会话校验**：确认 `messageId` 属于 `conversation_id` 且为 `assistant` 终答行；查找紧邻其前的同会话 `user` 消息作为本回合起点 `turnStart`（无则取 `assistant.CreatedAt - 5m`），终点 `turnEnd = assistant.CreatedAt + 1s`；
2. **`executions` 精确归窗**：走 `idx_executions_conv_time` 查询 `conversation_id = ? AND created_at BETWEEN turnStart AND turnEnd ORDER BY created_at ASC`（同一会话内对话串行执行，时间窗无重叠）；
3. **`tool_evidences` 精确匹配**：按 `idx_tool_evidences_conv_msg (conversation_id, message_id)` 查询本轮全部工具调用与护栏拦截记录（同时彻底补齐历史回放缺失的 `is_error`、`duration_ms` 与 `evidence_id`）；
4. **`workflow_runs` / `swarm_runs` 关联**：按 `(conversation_id, message_id)` 查询关联运行摘要（若存在，带出节点步数/状态及跳转链接）。
5. **跨模块依赖合规**：`chat` 本就处于依赖图最外层（`chat → swarm / workflow / guardrail / agent / platform`），在 `chat/service` 分次调用下游 `api` 组装，严禁跨表 SQL JOIN。

---

## 5. 前端交互规格

1. **气泡底部轻量入口**：每条已完成（或失败中断）的助手终答气泡底部显示精简元信息栏与「查看轨迹」按钮（无阻塞开销，点击时按需懒加载 `GET .../trace`）；流式 `tool_result` 帧若携带 `evidence_id` / `duration_ms`，同步在 `ToolActivityCard.vue` 头部渲染微徽标。
2. **`ChatTraceDrawer.vue`（侧滑 640px）**：
   - **顶部摘要条**：模型名、总轮数、总耗时、Prompt/Completion Token、工具调用/护栏拦截次数；
   - **分段轨迹时间线**：
     - Tab 1「执行轨迹」：按时间交错展示每轮 `LLM Call`（耗时/Token/`finish_reason`/`error_class`）与 `Tool Call`（参数/结果摘要/耗时/红态错误或橙态护栏拦截，点击 `evidence_id` 直接打开 `EvidenceViewerDrawer.vue` 查原始回显与 SHA-256）；
     - Tab 2「工作流 / 群智关联」（仅有关联 Run 时展示）：显示 `workflow_node_runs` 节点耗时列表，或 `swarm_run` 黑板结论摘要 + 一键跳转 `/swarm/runs/:runId/audit` 查看完整决策因果链。

---

## 6. 验收门

- [ ] 后端：`go test -race ./internal/chat/... ./internal/guardrail/...` 全绿（覆盖普通对话多轮工具轨迹聚合、护栏拦截记录可见、绑定 Workflow 对话返回 `workflow_run`、桥接 Swarm 对话返回 `swarm_run`、跨用户越权访问返 404）；
- [ ] 前端：`cd web && npm run type-check && npm run build` 全绿，零硬编码色值；
- [ ] 手动冒烟：在 `/chat` 对话触发 MCP/TaskWorkflow 工具 → 刷新页面后点击助手回复下方的「查看轨迹」→ 清晰看到每轮 LLM Token/耗时、工具调用 `is_error` 与可点击 `evidence_id` 原始证据；
- [ ] 可提交节点：`feat(chat): /chat 对话全链路轨迹聚合 API 与前端 ChatTraceDrawer 可视化`。
