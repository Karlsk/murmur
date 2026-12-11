# Swarm Phase 1 实现 spec 07：共享认知黑板、动态 Plan/Re-plan 与有边界自组织调度引擎

> **状态**：待实施 ｜ **端**：后端 ｜ **预估**：2 人天  
> **上位契约**：[db_model.md](./db_model.md)（`00028`）、[api_contract.md](./api_contract.md)（§1.4 / §2.3）、[swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)（ADR-04）  
> **前置依赖**：spec 06  
> **迁移**：`migrations/00028_swarm_runs_blackboard.sql`

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| 动态 Plan 工具（含防作弊状态机）+ 并发子代理任务派发 | `/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/planning/plan.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/tools/plan_write.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/subagent/task_tool.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/subagent/tracker.go` | **直接搬迁防作弊校验**：`plan_write.go`（单次最多允许 1 个 `pending` 直跳 `completed`、禁 `cancelled` 直跳 `completed`、已完成步骤自动保留）、`PlanStore.FormatPlan()` 压缩免疫、多子代理并发 `Tracker` |
| 动态规划 & `errgroup` 并行派发设计 | `/Users/gaorenjie/Documents/Coding/aiops-workspace/synapse-os/docs/Design/03_SuperAgent动态规划Re-plan与MCP安全护栏网关详细设计.md`（§1 / §2.2） | 参考 `update_investigation_plan`、`dispatch_specialist_workers` 主从上下文隔离返回浓缩摘要 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 迁移 SQL（逐字取自 `db_model.md` §2.6） | `migrations/00028_swarm_runs_blackboard.sql` |
| 2 | 黑板存储层（`swarm_runs` + `plan_steps` + `hypotheses` + `findings` + `assist_requests`） | `internal/swarm/store/run_store.go` |
| 3 | 共享认知黑板管理器（线程安全读写、增量视图渲染器、冲突检测器） | `internal/swarm/service/blackboard.go` |
| 4 | 主控内置原语工具源（`update_plan` / `dispatch_workers` / `update_hypothesis` / `read_blackboard` / `complete_run`） | `internal/swarm/service/coordinator_tools.go` |
| 5 | 专家内置黑板协作工具源（`record_finding` / `propose_hypothesis` / `request_assist`） | `internal/swarm/service/worker_tools.go` |
| 6 | 群智核心调度循环（`SwarmOrchestrator`：初始化黑板 → 驱动主控 → `errgroup` 并发专家 → 处理受控自组织 `AssistRequest` → 取消传播） | `internal/swarm/service/orchestrator.go` |

---

## 3. 冻结契约：主控与专家的共享黑板原语

### 3.1 暴露给主控（`coordinator`）的 5 个内置原语
| 工具名 | 参数摘要 | 行为 |
|---|---|---|
| `update_plan` | `steps: [{step_key, goal, target_agent_id?, status, reason}]` | 递增 `plan_version` 落库 `swarm_plan_steps`，推送 `plan_updated` 事件；内置搬迁自 `harness9/internal/tools/plan_write.go` 的**防作弊状态机校验**（单次最多允许 1 个 `pending`/新步骤直跳 `done`、`skipped` 禁直跳 `done`、已完成步骤自动保留防幻觉伪造进度）；作为权威锚点免受上下文压缩 |
| `dispatch_workers` | `tasks: [{step_key, agent_id, instruction}]` | 校验预算 `worker_calls < max_worker_calls` 后用 `errgroup` 并发调用 `CompositeInvoker.Invoke`；每个专家在独立子上下文运行，仅将**浓缩发现 + `evidence_id` 列表**回喂主控 |
| `update_hypothesis` | `hypothesis_key, statement, status, confidence, supporting_evidences[], refuting_evidences[]` | 写入/更新 `swarm_hypotheses`（维护根因假设演化） |
| `read_blackboard` | `section (all|findings|hypotheses|evidences)` | 按需查看黑板最新全量或增量状态 |
| `complete_run` | `final_output, final_structured?, cited_evidence_ids[], change_proposal?` | 提交最终结论（触发 spec 08 的证据校验、变更评审与结案） |

### 3.2 暴露给专家（`specialist`）的 3 个黑板协同原语
| 工具名 | 参数摘要 | 行为与安全边界 |
|---|---|---|
| `record_finding` | `domain, target_entity, verdict (normal|abnormal|uncertain|unreachable), summary, evidence_ids[]` | 将本专家结构化发现写入 `swarm_findings`；自动触发冲突检测（同一 `target_entity` 出现相反 `verdict` 时标记 `conflict_with` 并推送 `conflict_detected`） |
| `propose_hypothesis` | `hypothesis_key, statement, supporting_evidences[]` | 允许专家直接向共享黑板提出或补充假设 |
| `request_assist` | `target_domain, question, evidence_ids[]` | **有边界的自组织核心**：检查 `currentDepth < team.max_assist_depth` 且 `worker_calls < team.max_worker_calls`；按 `target_domain` 匹配战队内最合适的目标专家 `AgentCard`，由协调器立即派发协查（`depth = currentDepth + 1`），把协查结论写回 `swarm_assist_requests` 并直接返回给发起专家！超预算时明确拒绝（`status = rejected_budget`），绝不死循环 |

---

## 4. 行为语义与并发安全

1. **主从上下文物理隔离**：专家调用底层 MCP 工具产生的几千行原始回显，保留在专家独立子上下文和 `tool_evidences` 表中，绝不直接灌回主控上下文（节省 60%+ Token）。
2. **有界并发与取消传播**：每次 `SwarmRun` 在内存维护 `activeRuns map[uint64]context.CancelFunc`，调用 `POST /runs/{runId}/cancel` 时级联取消主控及所有正在运行的并发专家与协查子任务。
3. **增量黑板注入**：唤醒任意专家时，由 `blackboard.RenderBrief(maxChars=4000)` 注入当前已确认的 `Findings`、`Hypotheses` 与相关 `evidence_id` 摘要，让后入场的专家（如路由/光模块专家）立刻共享前序专家（告警/拓扑专家）的认知成果。

---

## 5. 任务清单与实施顺序

1. 落盘 `00028_swarm_runs_blackboard.sql` 并验证 `up -> down -> up`；
2. 实现 `run_store.go` 与 `blackboard.go`（含实体冲突检测与增量视图渲染）；
3. 实现 `coordinator_tools.go` 与 `worker_tools.go`（均实现 `platform/tool.Source`）；
4. 实现 `orchestrator.go`（Run 生命周期、预算原子计数、`errgroup` 并行派发、受控 `request_assist` 撮合、取消机制）；
5. 编写端到端 Mock LLM 集成测试：模拟“PE 端口 Down → 主控并行派发告警+拓扑+BGP专家 → BGP 专家发起 `request_assist` 拉起光模块专家 → 汇总进黑板”（验证深度超限拦截、预算熔断、冲突标记、`go test -race` 零竞态）。

---

## 6. 验收门

- [ ] `make migrate up/down/up` 幂等通过；
- [ ] `go test -race ./internal/swarm/...` 全绿，覆盖并发派发、自组织 `request_assist` 跳数与预算硬拦截、冲突检测、取消级联；
- [ ] `GET /api/v1/swarm/runs/{runId}/blackboard` 完整返回 Plan/Hypotheses/Findings/AssistRequests/Evidences；
- [ ] 可提交节点：`feat(swarm): 00028 共享认知黑板、动态 Plan/Re-plan 与有边界自组织引擎`。
