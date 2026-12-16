# Tasks — Swarm Phase 1 spec 11 前端统一专家 Agent 库与单专家试跑台

**Input**: [spec.md](spec.md) · [plan.md](plan.md) · [research.md](research.md) · [contracts/frontend-api.md](contracts/frontend-api.md) · [quickstart.md](quickstart.md)

**Tests**: 自动化门禁为 `cd web && npm run type-check && npm run build`、零硬编码色值 grep、零后端触碰检查、`git diff --check`，以及 `quickstart.md` 手工冒烟清单。

## Phase 1: API 契约层升级

- [X] T001 [P] 升级 `web/src/api/agent.ts`，对齐 `contracts/frontend-api.md` §1：新增 `AgentRole`/`AgentRuntimeKind`/`TraceEventType`、业务校验常量、`AgentBase`/`AgentItem`/`AgentDetail`/`AgentSaveData` 专家扩展字段、`getAgentList` 的 `role` 筛选参数，以及 `testAgent`（300s 超时）、`listAgentTestTraces`（游标分页）、`getAgentTestTrace`。
- [X] T002 [P] 补充 `web/src/api/workflow.ts` 的 `WorkflowItem.input_schema?: SchemaField[] | null` 字段声明，支持 task 型工作流虚拟工具入参字段预览。

## Phase 2: 专家配置抽屉（US2）

- [X] T003 [US2] 新增 `web/src/views/agent/AgentFormDrawer.vue`：三 Tab 配置抽屉（「基础与专长」「能力授权」「安全与预算」），严格分流已发布 `chat` 对话管道工作流与已发布 `task` 虚拟工具工作流（预览 `wf__<id>` 与入参字段），内置 `labels` 键值对编辑器、有效权限摘要卡片、`generation` 防竞态详情回填与全量 PUT 提交（数值型 ID 经 `Number()` 转换、显式携带 `enabled`），样式 100% 仅用 `--hf-*` token。

## Phase 3: 单专家独立试跑台与 Trace / Evidence 抽屉（US3）

- [X] T004 [P] [US3] 新增 `web/src/views/agent/AgentTraceDrawer.vue`：支持游标分页查看指定专家历史试跑记录（加载更多）、点击加载单条 Trace 完整 `events` 折叠瀑布流（`llm_call` / `tool_call` / `tool_result`）、自动识别并渲染可点击 `evidence_id` 徽标、点击侧滑调用 `getEvidence` 展示不可变原始证据，样式 100% 仅用 `--hf-*` token。
- [X] T005 [P] [US3] 新增 `web/src/views/agent/AgentTestDialog.vue`：单专家独立试跑弹窗，输入排障问题调用 `testAgent`，展示状态/轮次/耗时/模型指标、Markdown 终答（`mdRender` 净化）、按 `seq` 排序的 `llm_call` / `tool_call` / `tool_result` 折叠时间线、可点击 `evidence_id` 徽标（联动证据展示）与「查看历史试跑」入口，样式 100% 仅用 `--hf-*` token。

## Phase 4: 统一专家库列表页升级（US1）

- [X] T006 [US1] 升级 `web/src/views/agent/AgentList.vue`：新增顶部角色筛选 Tab（全部 / 主控 Coordinator / 领域专家 Specialist / 评审 Reviewer / 设备 Edge），展示角色徽标、能力绑定徽标（MCP Server / 精细工具 / Skill / 知识库）与安全护栏权限组标识，保留删除确认流程，并联动 `AgentFormDrawer`、`AgentTestDialog` 与 `AgentTraceDrawer`，样式 100% 仅用 `--hf-*` token。

## Phase 5: 文档同步与门禁验收

- [X] T007 [P] 同步文档：更新 `web/README.md` 目录结构记录新增 `views/agent/` 子组件，更新 `docs/changelog/swarm-phase1/impl_spec_11_frontend_specialist_studio.md` 状态头。
- [X] T008 按 `specs/027-frontend-specialist-studio/quickstart.md` 执行全量前端验收门：`cd web && npm run type-check && npm run build`、硬编码色值 grep 为空、`internal/` 与 `migrations/` 零修改、`git diff --check`，回填勾选并输出验收报告（未经授权不自动 commit/push）。

## Dependencies & Execution Order

T001、T002 并行 → T003（配置抽屉）与 T004、T005（Trace 抽屉与试跑弹窗）可并行推进 → T006 集成升级 `AgentList.vue` → T007 同步文档 → T008 验收门。
