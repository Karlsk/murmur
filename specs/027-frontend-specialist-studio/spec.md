# Feature Specification: 前端——统一专家 Agent 库配置与单专家独立试跑台

**Feature Branch**: `027-frontend-specialist-studio`  
**Created**: 2026-12-16  
**Status**: Draft  
**Source Spec**: [impl_spec_11_frontend_specialist_studio.md](../../docs/changelog/swarm-phase1/impl_spec_11_frontend_specialist_studio.md)

## User Scenarios & Testing

### User Story 1 — 统一专家库列表与按角色筛选（Priority: P1）

平台运维/配置管理员在 `/agent` 页面顶部按角色 Tab（全部 / 主控 Coordinator / 领域专家 Specialist / 评审 Reviewer / 设备 Edge）快速浏览与筛选所有一等公民 Agent，并一眼识别每个 Agent 的角色、运行形态、关联模型、能力授权规模（MCP Server / 精细工具 / Skill / 知识库 / 安全护栏权限组）与启停状态，同时不破坏存量编辑、删除与对话入口。

**Independent Test**: 切换全部 5 个角色 Tab 验证按 `role` 查询参数刷新并重置到第 1 页；验证列表中角色徽标、能力计数徽标、权限组绑定状态、悬空模型兜底显示与删除确认（409 `AGENT_IN_USE` 由统一拦截器提示）工作正常。

### User Story 2 — 分 Tab 专家配置抽屉与最小权限可视化（Priority: P1）

管理员点击「创建 Agent」或「编辑」时打开宽幅配置抽屉 `AgentFormDrawer.vue`，分三个清晰 Tab 完成全量配置：
1. **基础与专长**：名称、描述、角色（`coordinator`/`specialist`/`reviewer`/`edge_device`）、运行形态（`local_react`/`workflow_backed`/`remote_edge`）、主模型、对话管道工作流（仅筛 `type === 'chat'` 且已发布）、专长说明（`when_to_use`）、自定义标签（`labels` 键值对）、System Prompt、Temperature、最大输出 Token、上下文轮数与启停开关；
2. **能力授权**：MCP Server 整服多选（上限 32）、精细 MCP 工具多选（上限 64）、运维技能 Skill 多选（上限 32）、**`task` 型 Workflow 虚拟工具多选**（仅筛 `type === 'task'` 且 `status === 'published'`，展示 `wf__<id>` 虚拟工具名与入参字段预览，上限 32）及知识库 RAG 绑定（上限 10 + `rag_top_k` / `rag_min_similarity`）；
3. **安全与预算**：安全护栏权限组（`permission_group_id` 单选可清空，带安全模式徽标提示）、ReAct 最大工具轮数（`max_rounds`，1~32，默认 8），以及顶部/底部**有效权限摘要卡片**（直观汇总 `MCP Server N 个 + 精细工具 M 个 + Skill K 个 + Task Workflow J 个 + 安全模式`）。

**Independent Test**: 创建或编辑专家时验证 chat 工作流与 task 工作流严格分流；验证 `labels` 增删、各多选上限、PUT 显式携带 `enabled` 与所有数值型 ID 转换（`Number()`），保存后列表立即刷新。

### User Story 3 — 单专家独立试跑台、历史 Trace 与证据侧滑抽屉（Priority: P1）

管理员在列表点击「试跑」打开 `AgentTestDialog.vue`，输入排障问题执行隔离单专家试跑（`POST /agents/:id/test`，5 分钟超时），在弹窗内直接查看终答、耗时、轮次、模型及按 `seq` 排序的 `llm_call` / `tool_call` / `tool_result` 折叠瀑布流；可点击「历史记录」抽屉/视图分页浏览该专家历史试跑记录（游标分页 `GET /agents/:id/test-traces`）并加载任意一次完整 Trace（`GET /agents/:id/test-traces/:traceId`）；点击 Trace 事件中的 `evidence_id` 徽标可立即侧滑查看不可变原始证据（`GET /evidences/:evidenceId`）。

**Independent Test**: 在 `AgentTestDialog` 提交排障 prompt，验证运行中状态、成功/失败双态展示、按 `seq` 折叠时间线展开、从列表或弹窗打开 `AgentTraceDrawer` 浏览游标分页历史并加载单条 Trace 详情，点击 `evidence_id` 展示原始证据摘要与内容。

## Requirements

### Functional Requirements

- **FR-001**: 升级 `web/src/api/agent.ts`，对齐后端 `internal/agent/api/schema.go` 全部专家字段（`role`、`runtime_kind`、`when_to_use`、`max_rounds`、`permission_group_id`、`labels`、`skill_count`、`mcp_server_count`、`mcp_server_ids`、`skill_ids`、`workflow_tool_ids`）、`getAgentList` 的 `role` 筛选参数、单专家试跑 `testAgent`（300s 超时）、历史试跑游标列表 `listAgentTestTraces` 及详情 `getAgentTestTrace`。
- **FR-002**: 补充 `web/src/api/workflow.ts` 的 `WorkflowItem.input_schema?: SchemaField[] | null` 字段声明（后端 `WorkflowSummarySchema` 已返回），支持前端零额外请求预览 task 型工作流参数字段。
- **FR-003**: 升级 `web/src/views/agent/AgentList.vue`，新增顶部角色筛选 Tab（全部 / `coordinator` / `specialist` / `reviewer` / `edge_device`），展示角色徽标、能力绑定计数（MCP Server / 工具 / Skill / 知识库）、安全护栏权限组标识，并保留编辑、试跑、历史 Trace、删除操作。
- **FR-004**: 新增 `web/src/views/agent/AgentFormDrawer.vue`，三 Tab 布局（基础与专长 / 能力授权 / 安全与预算），严格分流 `chat` 管道工作流（`type === 'chat' && status === 'published'`）与 `task` 虚拟工具工作流（`type === 'task' && status === 'published'`），预览 `wf__<id>` 虚拟工具名与入参字段，展示最小权限摘要卡片，支持 `labels` 动态键值对增删与编辑态异步拉取详情 `generation` 防竞态。
- **FR-005**: 新增 `web/src/views/agent/AgentTestDialog.vue`，支持输入排障问题执行单专家试跑，实时渲染终答（`mdRender` 净化）、状态/耗时/轮次/模型指标、按 `seq` 排序的 `llm_call` / `tool_call` / `tool_result` 可折叠事件瀑布流、提取/展示可点击的 `evidence_id` 徽标，以及快捷打开历史 Trace 抽屉入口。
- **FR-006**: 新增 `web/src/views/agent/AgentTraceDrawer.vue`，支持以游标分页（加载更多）查看目标专家的历史试跑列表、点击任意记录加载完整 `events` 时间线（`generation` 防竞态），以及点击事件内 `evidence_id` 徽标侧滑展示不可变证据详情（调用 `@/api/guardrail` 的 `getEvidence`）。
- **FR-007**: 全部新增与修改的前端样式严格仅使用 `--hf-*` 语义 token，零硬编码色值；零后端文件改动、零数据库迁移。

### Out of Scope（明确不做）

- 不修改 `internal/` 或 `migrations/` 任何文件；
- 不新增路由或修改侧边栏菜单（复用现有 `/agent` 路由升级）；
- 不搬迁参考仓库 `pml-langgraph-agent` 的 `--color-*` 变量、`WebAgent*` 私有组件或 `PATCH /subagents/{name}` 路径。

## Success Criteria

- **SC-001**: `cd web && npm run type-check && npm run build` 退出码 0。
- **SC-002**: 对新增与修改的 `web/src/api/agent.ts`、`web/src/views/agent/*` 执行硬编码色值正则检查零命中。
- **SC-003**: `git diff --name-only HEAD -- internal/ migrations/` 为空，`git diff --check` 为空。
- **SC-004**: 覆盖 spec 11 §4 全部手动冒烟场景（`coordinator`/`specialist`/`reviewer` 创建、管道与 task 工作流分流预览、单专家试跑瀑布流与可点击 `evidence_id`）。
