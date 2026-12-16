# Implementation Plan: 前端——统一专家 Agent 库配置与单专家独立试跑台

**Branch**: `027-frontend-specialist-studio` | **Date**: 2026-12-16 | **Spec**: [spec.md](spec.md)

## Technical Context

- **Stack**: Vue 3.5 + TypeScript 5.9 + Element Plus 2.14 + Vite 8.2
- **Design System**: `web/src/assets/styles/tokens.css`（全部样式仅使用 `--hf-*` 语义变量，零硬编码色值）
- **Backend Scope**: 零后端改动、零迁移（依赖已合入的 spec 03 / spec 05 / spec 10）
- **Verification Gate**: `cd web && npm run type-check && npm run build` + 硬编码色值 grep 为空 + `internal/`/`migrations/` 零改动 + `git diff --check`

## Module Mapping

| 交付物 | 文件路径 | 职责 |
|---|---|---|
| Agent API 升级 | `web/src/api/agent.ts` | 专家扩展字段、role 查询参数、单专家试跑与 Trace 游标/详情接口 |
| Workflow 摘要类型补充 | `web/src/api/workflow.ts` | `WorkflowItem` 补充可选 `input_schema?: SchemaField[] | null` |
| 专家配置抽屉 | `web/src/views/agent/AgentFormDrawer.vue` | 三 Tab（基础与专长 / 能力授权 / 安全与预算）、chat/task 工作流严格分流 + `wf__<id>` 与入参预览、有效权限摘要、`labels` 键值对编辑器 |
| 单专家试跑弹窗 | `web/src/views/agent/AgentTestDialog.vue` | 排障 prompt 输入、执行试跑、终答 Markdown 渲染、按 `seq` 折叠瀑布流与可点击 `evidence_id` |
| Trace 历史与证据抽屉 | `web/src/views/agent/AgentTraceDrawer.vue` | 游标分页历史试跑列表、单条 Trace 完整事件流详情、点击 `evidence_id` 侧滑展示不可变证据（`getEvidence`） |
| 专家列表页升级 | `web/src/views/agent/AgentList.vue` | 顶部角色筛选 Tab、能力徽标与护栏组标识、联动表单抽屉 / 试跑台 / 历史 Trace 抽屉 |
| 文档同步 | `web/README.md`、`docs/changelog/swarm-phase1/impl_spec_11_frontend_specialist_studio.md` | 更新目录说明与 spec 状态头 |

## Reference Absorption & Exclusion

- **吸收**：`pml-langgraph-agent` 参考组件中的异步 `generation` 防竞态、单专家试跑结果指标栏、按 `seq` 排序的可折叠 `llm_call`/`tool_call`/`tool_result` 事件瀑布流与历史 Trace 列表交互。
- **剥离**：`WebAgent*` 私有组件、`--color-*` 样式变量、`PATCH /subagents/{name}` 接口、偏移分页历史（改用本仓游标分页 `getCursorList`）。
