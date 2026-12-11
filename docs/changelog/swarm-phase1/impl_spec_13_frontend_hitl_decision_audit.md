# Swarm Phase 1 实现 spec 13：前端——变更评审/HITL 审批中心与决策因果链回放审计页

> **状态**：待实施 ｜ **端**：前端（Vue 3 + TS + Element Plus） ｜ **预估**：1.5 人天  
> **上位契约**：[api_contract.md](./api_contract.md)（§1.4 / §2.3）、spec 08 契约  
> **前置依赖**：spec 08、spec 12  
> **迁移假设**：零迁移（纯前端交付）

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 参考说明 |
|---|---|---|
| HITL 审批卡片交互 | `/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/agent-web/src/views/chat/ChatHilCard.vue` | 参考审批入参清晰展示与 Approve/Reject 二次确认体验 |
| 运行历史与 Trace 抽屉 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/web/src/views/workflow/WorkflowRunsPanel.vue`<br>`/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/agent-web/src/views/chat/ChatTraceDrawer.vue` | 参考运行列表筛选与时序审计详情展示 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 审批卡组件（嵌入工作台实时弹窗 + 独立审批中心 `/swarm/approvals` 复用） | `web/src/views/swarm/ApprovalDecisionCard.vue`<br>`web/src/views/swarm/SwarmApprovalList.vue` |
| 2 | 全链路决策因果链回放与运行历史页（`/swarm/runs` + `/swarm/runs/:runId/audit`） | `web/src/views/swarm/SwarmRunHistory.vue`<br>`web/src/views/swarm/SwarmDecisionAuditView.vue` |
| 3 | 通用原始证据查看抽屉（展示 `evidence_id`、`raw_sha256`、`collected_at`、脱敏参数与原始工具回显，支持全文搜索与复制） | `web/src/components/EvidenceViewerDrawer.vue` |
| 4 | 路由接入（`/swarm/approvals`、`/swarm/runs`） | `web/src/router/index.ts` |

---

## 3. 核心交互规格

1. **变更评审 + HITL 审批卡（`ApprovalDecisionCard`）**：
   - 当工作台收到 `approval_required` 事件或在审批中心打开待批单时，清晰展示 4 块关键决策信息：
     1. **待批内容**：具体高危工具及参数，或变更方案 CLI + 回滚步骤；
     2. **独立评审结论**：来自 `reviewer` 专家的 `approved / vetoed` 标记、风险说明与检查要点；
     3. **支撑证据链**：全部引用的 `evidence_id` 可点击直接打开 `EvidenceViewerDrawer` 核对设备原始回显；
     4. **审批操作区**：必填或可选审批备注 + 「批准继续执行」/「拒绝」按钮（高危变更强制二次确认框，防误点）。
2. **全链路决策因果回放（`SwarmDecisionAuditView`）**：
   - 基于 `GET /api/v1/swarm/runs/{runId}/audit-trace` 渲染完整可过滤的时间轴（按事件类型过滤：`Plan演进` / `专家取证` / `自组织协查` / `冲突检测` / `评审意见` / `人工审批`）；
   - 每条结论中的 `[evidence_id: ev_xxx]` 自动解析为可点击高亮徽标，实现“从最终根因/方案一键下钻到原始采集回显与 SHA-256 校验值”的完整可信审计体验；
   - 支持导出本次排障审计报告（Markdown/JSON 纯前端导出，便于运维事后复盘归档）。

---

## 4. 验收门

- [ ] `cd web && npm run type-check && npm run build` 全绿；
- [ ] 手动冒烟：触发一次需要人类审批的变更方案或高危工具调用 → 审批卡展示评审结论与可点击证据 → 点击批准后 Run 自动恢复至 `succeeded` → 在决策审计页完整回放并导出报告；
- [ ] 可提交节点：`feat(web): 变更评审 HITL 审批中心、证据核验抽屉与决策因果回放审计页`。
