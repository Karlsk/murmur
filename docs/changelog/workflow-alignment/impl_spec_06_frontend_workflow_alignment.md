# Workflow 对齐实现 spec 06：前端——新节点可视化编辑与工作流 HITL 审批恢复

> **状态**：待后期闭环实施 ｜ **端**：前端（Vue 3 + TS + Element Plus + `@vue-flow`） ｜ **预估**：1.5 人天  
> **上位契约**：[api_contract.md](./api_contract.md)（§1 / §2）  
> **前置依赖**：spec 01~04  
> **迁移假设**：零迁移（纯前端交付）

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 参考说明 |
|---|---|---|
| 本仓现有工作流画布、节点检查器与运行历史 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/web/src/views/workflow/{CanvasEditor,NodeInspector,graph,WorkflowRunsPanel}.vue` | 在现有 Vue Flow 画布与检查器上增量新增 3 类节点表单，零破坏存量 8 类节点 |
| 循环节点与调试界面交互参考 | `/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/agent-web/src/views/workflow/panel/LoopNodeForm.vue` | 参考批处理循环入参映射与错误策略表单布局 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | `workflow.ts` API 与 `graph.ts` 类型扩展（新增 `transform`/`foreach`/`parallel` 节点与 `listApprovals`/`resumeRun` 接口） | `web/src/api/workflow.ts`<br>`web/src/views/workflow/graph.ts` |
| 2 | `CanvasEditor.vue` 左侧节点面板与 `NodeInspector.vue` 新增 3 类节点专属表单：`TransformNodeForm`（动态增删算子行）、`ForeachNodeForm`（选 `task` 型子流 + `items_ref` + 并发/上限配置）、`ParallelNodeForm`（2–8 路分支选择与映射） | `web/src/views/workflow/CanvasEditor.vue`<br>`web/src/views/workflow/NodeInspector.vue` |
| 3 | `WorkflowRunsPanel.vue` 支持 `waiting_approval` 状态徽标与一键弹出审批恢复对话框（调用 `POST /runs/{runId}/resume`） | `web/src/views/workflow/WorkflowRunsPanel.vue`<br>`web/src/views/workflow/WorkflowResumeDialog.vue` |

---

## 3. 核心交互规格

1. **双模式（JSON ↔ 拖拽画布）无损往返**：3 类新节点在 JSON 编辑器与 Vue Flow 画布间双向解析/序列化完全一致，外键 `workflow_id` 保持字符串形态。
2. **审批状态清晰联动**：运行历史中 `waiting_approval` 态置顶高亮并显示「待审批节点 `<pending_node_key>`」，运维人员点击「去审批」可查看暂停时的上下文与待执行操作，提交批准/拒绝后自动刷新运行终态与全部节点轨迹。

---

## 4. 验收门

- [ ] `cd web && npm run type-check && npm run build` 全绿；
- [ ] 新增代码无硬编码色值（全部引用 `--hf-*` token）；
- [ ] 手动冒烟：在拖拽画布中拼装并保存包含 `transform` + `foreach` + `parallel` 的巡检工作流、切换 JSON 模式往返一致、触发一次工作流审批挂起并点击批准恢复跑通；
- [ ] 可提交节点：`feat(web): 工作流编辑器补齐 transform/foreach/parallel 节点与 HITL 审批恢复`。
