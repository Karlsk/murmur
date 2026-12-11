# Workflow 对齐实现 spec 04：工作流 HITL 审批挂起与 Checkpoint 断点恢复

> **状态**：待后期闭环实施 ｜ **端**：后端 ｜ **预估**：2 人天  
> **上位契约**：[db_model.md](./db_model.md)（`00034`）、[api_contract.md](./api_contract.md)（§2）  
> **前置依赖**：`swarm-phase1` spec 04（`GuardrailHook` `HookAsk` 机制）、spec 01~03  
> **迁移**：`migrations/00034_workflow_hitl_checkpoints.sql`

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| 一期 Swarm HITL 挂起与原子审批模式 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/swarm/service/approval_service.go` | 同构的 `checkpoint_state` 序列化与 `WHERE id=? AND status='pending'` 并发防重审批 |
| LangGraph Checkpoint 恢复语义参考 | `/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/app/services/agents/runtime.py`（resume detection） | 参考暂停后原样恢复节点图与变量池继续往下游走 |
| 本仓现有 `workflow/service/execute.go` | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/workflow/service/execute.go` | 扩展 `walk()` 支持从指定 `startNodeKey` + 已恢复变量池 `ec` 继续游走 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 迁移 SQL（逐字取自 `db_model.md` §2.2） | `migrations/00034_workflow_hitl_checkpoints.sql` |
| 2 | `workflow/store` 新增 `workflow_approvals` CRUD、挂起 Run 更新与 Checkpoint 读写 | `internal/workflow/store/approval_store.go` |
| 3 | `workflow/service` 扩展 `walk()` 与 `Execute`：当 `tool` 或 `react` 节点命中 `GuardrailHook` 返回 `HookAsk` 时，落库 `workflow_runs(status=waiting_approval, checkpoint_state=...)` + `workflow_approvals(pending)`；实现 `ResumeRun(ctx, req)` 原子审批并续跑剩余节点 | `internal/workflow/service/resume.go`<br>`internal/workflow/service/execute.go` |
| 4 | `workflow/handler` 新增 `GET /api/v1/workflows/approvals` 与 `POST /api/v1/workflows/{id}/runs/{runId}/resume` | `internal/workflow/handler/handler.go` |

---

## 3. 冻结契约与行为语义

1. **Checkpoint 快照内容**：包含 `vars`（当前已执行节点的全部变量池输出）、`steps`（已落盘的 `node_runs` 步数 `seq`）、`pending_node_key`、`pending_tool_call`、`workflow_snapshot`（冻结挂起时的图定义，防止等待审批期间有人修改工作流导致恢复错乱）。
2. **恢复语义**：
   - `decision == "approve"`：将已批准的工具调用标记一次性放行，重入 `pending_node_key` 完成该节点执行，随后沿 `workflow_snapshot` 跑完剩余节点并最终把 `workflow_runs.status` 更新为 `succeeded`（或 `failed`）；
   - `decision == "reject"`：直接将 `workflow_runs.status` 置为 `cancelled`，写入审批拒绝意见，不执行高危节点。
3. **对 `task` 工具调用方兼容**：若被 `Swarm` 专家调用的 `task` 型 Workflow 触发审批挂起，向上返回 `WaitingApproval` 信号，由外层 `Swarm` 统一展示审批卡，体验完全一致。

---

## 4. 验收门

- [ ] `make migrate up/down/up` 幂等通过；
- [ ] `go test -race ./internal/workflow/...` 全绿（覆盖命中 `HookAsk` 挂起、`approve` 断点续跑出终稿、`reject` 取消、并发重复审批返 `409 WORKFLOW_RESUME_INVALID`）；
- [ ] 可提交节点：`feat(workflow): 00034 工作流 HITL 审批挂起与 Checkpoint 断点恢复`。
