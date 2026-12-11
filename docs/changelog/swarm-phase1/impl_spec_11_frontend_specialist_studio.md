# Swarm Phase 1 实现 spec 11：前端——统一专家 Agent 库配置与单专家独立试跑台

> **状态**：待实施 ｜ **端**：前端（Vue 3 + TS + Element Plus） ｜ **预估**：2 人天  
> **上位契约**：[api_contract.md](./api_contract.md)（§1.2 / §2.1）、spec 03 & spec 05 契约  
> **前置依赖**：spec 03、spec 05、spec 10  
> **迁移假设**：零迁移（纯前端交付）

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 参考说明 |
|---|---|---|
| 专家列表、单专家试跑弹窗与 Trace 历史查看 | `/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/agent-web/src/views/agent/SubAgentList.vue`<br>`/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/agent-web/src/views/agent/SubAgentTestDialog.vue`<br>`/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/agent-web/src/views/agent/SubAgentTraceDetailDialog.vue`<br>`/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/agent-web/src/views/agent/SubAgentTraceHistoryDialog.vue` | **高度参考交互布局**：单专家快捷试跑窗口 + 结构化 `llm_call`/`tool_call`/`tool_result` 折叠时间线 |
| 本仓现有 Agent 页面与 API | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/web/src/views/agent/AgentList.vue`<br>`/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/web/src/api/agent.ts` | 在现有 `/agents` 页面增量升级，不破坏存量编辑与对话入口 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 升级 `agent.ts` API 类型（支持 `role`/`runtime_kind`/`when_to_use`/`max_rounds`/`permission_group_id`/`mcp_server_ids`/`skill_ids`/`workflow_tool_ids`/`labels` + 试跑与 Trace 接口） | `web/src/api/agent.ts` |
| 2 | 升级 `AgentList.vue`：顶部角色筛选 Tab（全部 / 主控 Coordinator / 领域专家 Specialist / 评审 Reviewer / 设备 Edge），展示绑定数量徽标（MCP / Skill / Workflow 工具 / 护栏组） | `web/src/views/agent/AgentList.vue` |
| 3 | 专家表单抽屉/弹窗：分 Tab 配置「基础与专长（`when_to_use` + `labels`）」「能力授权（MCP Server + 精细 Tool + Skill + **`task` 型 Workflow 虚拟工具**）」「安全与预算（PermissionGroup + `max_rounds`）」 | `web/src/views/agent/AgentFormDrawer.vue` |
| 4 | 单专家独立试跑台与 Trace 详情抽屉（点击 `evidence_id` 直接侧滑展示原始证据） | `web/src/views/agent/AgentTestDialog.vue`<br>`web/src/views/agent/AgentTraceDrawer.vue` |

---

## 3. 核心交互规格

1. **管道与工具严格分流展示**：
   - 现有“对话管道工作流”下拉框仅筛选 `type === 'chat'` 的已发布工作流；
   - 新增“绑定任务工作流工具”多选框仅筛选 `type === 'task'` 的已发布工作流，并预览其自动生成的虚拟工具名（如 `wf__sdn_check`）与参数字段。
2. **最小权限清晰可视化**：
   - 展示专家当前有效权限摘要（`MCP Server N 个 + 精细工具 M 个 + Skill K 个 + Task Workflow J 个 + 安全模式`），防止运维误授写权限。
3. **单专家试跑闭环**：
   - 在专家卡片点击「试跑」输入排障问题（如“查 PE-01 上 BGP 邻居为何 Idle”），返回终答后直接在下方展示按 `seq` 排序的 `llm_call` / `tool_call` / `tool_result` 瀑布流与可点击的 `evidence_id` 徽标；支持查看历史试跑记录对比回归。

---

## 4. 验收门

- [ ] `cd web && npm run type-check && npm run build` 全绿；
- [ ] 手动冒烟：创建 `coordinator`（总控）、`specialist`（BGP 专家，绑定 Skill + MCP + `task` 型 Workflow + `STRICT_READ_ONLY` 权限组）、`reviewer`（变更评审专家）；单专家试跑展示完整 Trace 与可点击 `evidence_id`；
- [ ] 可提交节点：`feat(web): 统一专家 Agent 配置抽屉、task 工作流工具绑定与单专家试跑台`。
