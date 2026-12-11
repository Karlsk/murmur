# Swarm Phase 1 实现 spec 12：前端——群智战队编排与实时排障协同工作台

> **状态**：待实施 ｜ **端**：前端（Vue 3 + TS + Element Plus） ｜ **预估**：2 人天  
> **上位契约**：[api_contract.md](./api_contract.md)（§1.4 / §2.3 / §3）  
> **前置依赖**：spec 06、spec 07、spec 09、spec 11  
> **迁移假设**：零迁移（纯前端交付）

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 参考说明 |
|---|---|---|
| 子代理运行抽屉与多源流式消息呈现 | `/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/agent-web/src/views/chat/ChatSubAgentRunDrawer.vue`<br>`/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/agent-web/src/views/agent/AgentAppOverview.vue` | 参考主控与多专家实时流式分源卡片展示 |
| 本仓现有 SSE 客户端与聊天组件 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/web/src/utils/sse.ts`<br>`/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/web/src/components/chat/ToolActivityCard.vue` | 复用 SSE 消费器，扩展支持 `Last-Event-ID` 断点续传与 Swarm 10 类事件分发 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | Swarm API 与 SSE Composable（支持自动重连 + `Last-Event-ID` + 状态机同步） | `web/src/api/swarm.ts`<br>`web/src/composables/useSwarmRun.ts` |
| 2 | 群智战队列表与编排页（`/swarm/teams`：选主控、多选专家与评审成员、配置 `safety_mode` / `max_assist_depth` / `max_worker_calls` / `output_schema`、发布/停用） | `web/src/views/swarm/SwarmTeamList.vue`<br>`web/src/views/swarm/SwarmTeamEditorDialog.vue` |
| 3 | 实时群智排障协同工作台（`/swarm/workbench/:teamId` 或 `/swarm/runs/:runId`）：三栏联动视图 | `web/src/views/swarm/SwarmWorkbench.vue`<br>`web/src/views/swarm/PlanBoardPanel.vue`<br>`web/src/views/swarm/BlackboardPanel.vue`<br>`web/src/views/swarm/AgentSwimlanePanel.vue` |
| 4 | 路由与导航接入 | `web/src/router/index.ts` |

---

## 3. 核心交互规格（三栏实时协同工作台）

1. **左栏——动态 Plan 演进板（`PlanBoardPanel`）**：
   - 实时渲染 `plan_updated` 推送的排查步骤（状态图标：`pending` / `running` / `done` / `skipped` / `failed` + 目标专家名 + 剪枝/追加原因）；支持切换查看 `plan_version` 历史演进 Diff。
2. **中栏——多专家实时协同泳道（`AgentSwimlanePanel`）**：
   - 按触发时间轴展示主控规划、并发派发的各位专家（如 BGP 专家、拓扑专家、日志专家）折叠/展开流式输出卡片；
   - 自组织协查（`assist_requested`）以清晰连线/缩进徽标展示 `BGP专家 → 请求协查[optical] → 光模块专家 (depth=1)`；
   - 顶部提供「中止运行」按钮与 Token/专家调用预算进度条（如 `worker_calls: 5 / 16`）。
3. **右栏——共享认知黑板（`BlackboardPanel`）**：
   - 3 个 Tab 实时刷新：**假设（Hypotheses）**（置信度条 + `open/confirmed/refuted` 标签 + 支撑/反驳 `evidence_id`）、**发现（Findings）**（冲突发现高亮红色警告徽标）、**证据池（Evidences）**（点击任一 `ev_xxx` 弹出原始回显与 SHA-256 摘要抽屉）。
4. **断线刷新无损旁观**：页面刷新后从路由 `runId` 自动拉取 `GET /runs/{runId}` + `GET /blackboard`，若状态仍为 `running`/`waiting_approval`，自动连接 `GET /runs/{runId}/stream` 无缝续看。

---

## 4. 验收门

- [ ] `cd web && npm run type-check && npm run build` 全绿；
- [ ] 手动冒烟：创建并发布一个含“主控 + 3 专家 + 1 评审”的战队，发起排障任务，观察左中右三栏实时同步刷新，刷新浏览器后状态不丢失且继续流式更新；
- [ ] 可提交节点：`feat(web): 群智战队编排与实时三栏协同排障工作台`。
