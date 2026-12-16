# Research & Technical Decisions — Spec 11

## 1. 后端真实契约核对结论

- **Agent 列表与详情**：
  - `GET /agents?page=&page_size=&role=` 支持 `role` 可选过滤（`coordinator | specialist | reviewer | edge_device`）。
  - `AgentListItem` 包含 `model_name`、`tool_count`、`kb_count`、`skill_count`、`mcp_server_count`、`role`、`runtime_kind`、`permission_group_id`、`labels`（不含 `workflow_tool_count`，权限摘要中的 `workflow_tool_ids.length` 在 `AgentFormDrawer` 详情加载与编辑态精确展示）。
  - `AgentDetailSchema` 包含 `tool_ids`、`knowledge_base_ids`、`mcp_server_ids`、`skill_ids`、`workflow_tool_ids`（全字符串数组，非 null）。
  - 请求体 ID 类外键（`model_id`、`fallback_model_id`、`workflow_id`、`permission_group_id`、`tool_ids`、`knowledge_base_ids`、`mcp_server_ids`、`skill_ids`、`workflow_tool_ids`）均为 Go `uint64`，前端提交必须 `Number()` 转换。
- **task 型 Workflow 虚拟工具预览**：
  - `internal/workflow/service/toolsource.go` L183：`name := fmt.Sprintf("wf__%d", wf.ID)`。
  - `internal/workflow/api/schema.go` L624：`WorkflowSummarySchema` 已返回 `input_schema: SchemaField[] | null`；在 `web/src/api/workflow.ts` 的 `WorkflowItem` 补充可选 `input_schema?: SchemaField[] | null` 即可零额外请求预览参数字段（空时显示默认 `{ input: string }`）。
- **单专家试跑与 Trace / Evidence**：
  - `POST /agents/:id/test`：同步动作端点，可能经历多轮 ReAct，设置 `timeout: 300_000`（5 分钟）；返回 `TestAgentResult`（`trace_id`, `status: 'succeeded' | 'failed'`, `model_name`, `rounds`, `duration_ms`, `output`, `error_msg?`, `events`）。
  - `GET /agents/:id/test-traces?limit=&cursor=`：游标分页（`getCursorList<TestTraceSummary>`）。
  - `GET /agents/:id/test-traces/:traceId`：返回 `TestTraceDetail`（摘要 + 完整 `events`）。
  - `evidence_id` 提取：后端 `TraceEventSchema` 当前在 `output` 文本中可能含 `ev_[a-zA-Z0-9_-]+`（且兼容未来顶层 `evidence_id?: string`），前端统一提取去重为可点击徽标，点击经 `getEvidence(evidenceId)` 侧滑展示。

## 2. 外部参考代码吸收与剥离

- **吸收**：`SubAgentTestDialog.vue`、`SubAgentTraceDetailDialog.vue`、`SubAgentTraceHistoryDialog.vue` 的 `generation` 异步防竞态、按 `seq` 排序的 `llm_call`/`tool_call`/`tool_result` 可折叠事件时间线与指标汇总栏。
- **剥离**：`WebAgent*` 私有组件、`--color-*` 样式变量、`PATCH /subagents/{name}` 路径、偏移分页历史（本仓为游标分页）。
