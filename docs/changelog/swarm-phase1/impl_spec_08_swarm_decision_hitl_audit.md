# Swarm Phase 1 实现 spec 08：协同决策、变更独立评审、HITL 审批断点与全链路决策审计

> **状态**：待实施 ｜ **端**：后端 ｜ **预估**：2 人天  
> **上位契约**：[db_model.md](./db_model.md)（`00029`）、[api_contract.md](./api_contract.md)（§1.4 / §2.3）、[swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)（ADR-05）  
> **前置依赖**：spec 04、spec 07  
> **迁移**：`migrations/00029_swarm_decisions_approvals.sql`

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| 引擎级生命周期观察者、可观测属性与审批超时隔离 | `/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/engine/observer.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/engine/permission.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/engine/tools_exec.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/observability/observer.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/observability/hook.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/observability/attributes.go` | 参考无侵入 `Observer` / `Hook` / `Attributes` 采集全链路事件与 Span 属性、`tools_exec.go` 审批等待与单工具超时 `ctx` 物理隔离 |
| HITL 中断投影与断点恢复语义 | `/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/app/services/agents/runtime.py`（`project_interrupt`）<br>`/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/app/services/agents/run_tracer.py` | 参考稳定前端审批投影结构与按序 `seq` Trace 事件流 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 迁移 SQL（逐字取自 `db_model.md` §2.7） | `migrations/00029_swarm_decisions_approvals.sql` |
| 2 | 审批与审计事件存储层（`swarm_approvals` + `swarm_trace_events`） | `internal/swarm/store/decision_store.go` |
| 3 | 协同决策校验器与独立评审门禁（证据强引用校验 + 冲突未决提醒 + 变更方案自动拉起 `reviewer` 评审/Veto） | `internal/swarm/service/decision_gate.go` |
| 4 | HITL 审批挂起与恢复执行器（保存 `checkpoint_state` → `waiting_approval` → `DecideApproval` 恢复执行或终止） | `internal/swarm/service/approval_service.go` |
| 5 | 全链路决策因果审计记录器与查询 API（`GET /runs/{runId}/audit-trace`、`GET /approvals`、`POST /approvals/{id}/decide`） | `internal/swarm/service/audit_recorder.go`<br>`internal/swarm/handler/decision_handler.go` |

---

## 3. 冻结契约：可信决策与制衡三道硬门禁

当主控调用 `complete_run` 或任意专家触发 `HookAsk` 时，依次经过以下硬门禁：

### 门禁 1：证据强溯源校验（防幻觉，严格先于门禁 2 执行）
- 收集 `complete_run.cited_evidence_ids` 及黑板上所有 `status == confirmed` 假设的 `supporting_evidences`；
- 调用 `guardrail.ValidateCitations(runID, evidenceIDs)`：
  - 若存在伪造或不属于本次 Run 的 `evidence_id`，直接向主控返回工具级 `IsError: true`（`EVIDENCE_CITATION_INVALID: 以下 evidence_id 不存在... 请仅引用真实采集证据或标记为 uncertain`），逼迫主控修正，**不许带假证据进入门禁 2（避免浪费 `reviewer` Token）更不许结案**；
  - 若声明了 `team.output_schema`，同时执行严格 JSON 字段与类型校验（复用 `workflow` 的 `validateOutputSchema` 语义）。

### 门禁 2：变更方案分权评审制衡（`Critique & Veto`）
- 若 `complete_run` 携带非空 `change_proposal` 且 `team.require_review_change == true`：
  1. 内核自动挑选战队内 `member_role == "reviewer"` 的评审专家（未配置则直接拒绝或告警）；
  2. 将 `change_proposal` + 黑板全部客观 `Evidences` 摘要独立交由 `reviewer` 审查（评审专家采用独立隔离上下文，看不到主控的倾向性游说，仅依据事实评估：根因是否充分、影响面是否评估、是否有回滚步骤、命令是否合规）；
  3. 评审专家返回结构化意见 `{verdict: "approved" | "vetoed", risk_score, issues[], comment}` 并记入 `swarm_trace_events(review_completed)`；
  4. 若为 `vetoed`（最多允许返工 2 轮）：将驳回理由直接退回给主控/变更专家修改方案，**不允许直接提交人类审批**；
  5. 若为 `approved`：自动创建 `swarm_approvals(approval_type="change_plan", review_verdict="approved")` 并挂起 Run（`status = "waiting_approval"`），等待人类最终拍板！

### 门禁 3：HITL 人工审批挂起与断点恢复
- 触发源：（a）工具层 `GuardrailHook` 返回 `HookAsk`（`approval_type = "tool_call"`）；（b）评审通过的变更方案（`approval_type = "change_plan"`）。
- 挂起时持久化 `checkpoint_state`（含主控/专家上下文消息序列、待执行工具调用或变更方案、当前 `plan_version` 与剩余预算），推送 `approval_required` SSE 事件；**审批等待完全脱离单工具超时计时（工具超时仅在批准恢复真正执行工具时重新起算，审批本身受独立 `approval_ttl` 约束，默认 30 分钟）**；
- 人类调用 `POST /api/v1/swarm/approvals/{approvalId}/decide`：
  - 原子条件更新 `WHERE id = ? AND status = 'pending'`（防止并发重复审批，重复返回 `409 SWARM_APPROVAL_EXPIRED`）；
  - `approve`：注入一次性放行令牌 `ApprovedCallID`（针对 `tool_call`）或标记变更已授权，后台恢复 Run 继续执行并写审计事件 `approval_decided`；
  - `reject`：记录审批意见，按场景将“拒绝原因”喂回主控（允许改方案）或直接优雅终止。

---

## 4. 任务清单与实施顺序

1. 落盘 `00029_swarm_decisions_approvals.sql` 并验证 `up -> down -> up`；
2. 实现 `audit_recorder.go`（原子递增 `seq` 写 `swarm_trace_events`，覆盖全生命周期 8 类事件）；
3. 实现 `decision_gate.go`（证据强校验 + `output_schema` 校验 + `reviewer` 独立评审与 Veto 返工循环）；
4. 实现 `approval_service.go`（`HookAsk` / `change_plan` 挂起 Checkpoint 落库、原子审批与断点恢复）；
5. 注册审批与审计回放路由，编写单元测试（覆盖伪造 `evidence_id` 拒结案、评审 `veto` 退回、并发重复审批 409、审批通过后断点续跑）。

---

## 5. 验收门

- [ ] `make migrate up/down/up` 幂等通过；
- [ ] `go test -race ./internal/swarm/...` 全绿（含证据防伪、评审一票否决、HITL 审批并发防重、Checkpoint 恢复）；
- [ ] `GET /api/v1/swarm/runs/{runId}/audit-trace` 能完整还原“Plan 演进 → 专家采集 → 自组织协查 → 评审意见 → 人类审批 → 终态结论”整条因果链；
- [ ] 可提交节点：`feat(swarm): 00029 证据强溯源校验、变更独立评审制衡、HITL 审批与决策审计`。
