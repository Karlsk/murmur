# Workflow 对齐实现 spec 02：`foreach` 受控批处理循环节点

> **状态**：待后期闭环实施 ｜ **端**：后端 ｜ **预估**：2 人天  
> **上位契约**：[api_contract.md](./api_contract.md)（§1.2）、[swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)（ADR-08）  
> **前置依赖**：spec 01（已执行迁移 `00033`）  
> **迁移假设**：零迁移

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| 批量告警循环巡检业务场景 | `/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/app/sdn/config/sdn_alert_inspection.yaml`（`prepare_check` → 设备巡检循环） | 用受控 `foreach` 容器节点替代手写队列弹出与条件回边，彻底消除无限循环隐患 |
| 已有子工作流调用与防环校验 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/workflow/service/execute.go`（`executeChild`）<br>`/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/workflow/service/executor.go`（`callWorkflow`） | 直接复用 `executeChild` 跑每一次迭代，自动继承嵌套深度上限、父子 `parent_run_id` 关联与超时控制 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | `workflow/api` 新增 `NodeForeach`、`ForeachConfig` 与校验（`workflow_id` 仅限已发布 `task` 型、`max_iterations ∈ [1,100]`、`max_parallel ∈ [1,8]`、计入 R11 环与链深检测） | `internal/workflow/api/schema.go` |
| 2 | `workflow/service` 实现 `callForeach`（解析 JSON 数组 → `errgroup` 有界并发/串行执行 `executeChild` → 按 `on_item_error` 收集结果 → 写结构化汇总输出） | `internal/workflow/service/foreach.go`<br>`internal/workflow/service/executor.go` |
| 3 | 全量单测（含空数组短路、超过 `max_iterations` 截断/拒止、`continue_collect` 单条失败不拖垮批次、`max_parallel=4` 竞态验证） | `internal/workflow/service/foreach_test.go` |

---

## 3. 冻结契约与行为语义

1. **空数组优雅短路**：当 `items_ref` 解析为空数组 `[]` 时，直接返回 `{"items":[],"succeeded":0,"failed":0}`，不调用子工作流、不报错（天然覆盖 SDN 零告警短路场景）。
2. **硬上限护栏**：输入数组长度超过 `max_iterations`（默认 20，上限 100）时直接返回 `400 VALIDATION_FAILED`（或截断告警），杜绝告警风暴把网关打爆。
3. **迭代变量注入**：每轮迭代支持在 `input_mapping` 中解析 `{{item}}`、`{{item.<field>}}`、`{{index}}` 以及父图变量池所有上游节点输出。
4. **轨迹完整关联**：每次迭代产生的子 `workflow_run` 均自动回填 `parent_run_id`（并发安全加锁追加至 `ec.childRunIDs`），事后可逐条下钻查看每台设备的巡检轨迹。

---

## 4. 验收门

- [ ] `go test -race ./internal/workflow/...` 全绿（覆盖空数组、串行与并行迭代、`fail_fast` vs `continue_collect`、子 run 轨迹回填、环路拦截）；
- [ ] 用 `api` + `transform` + `foreach(子 task 工作流)` + `llm` 完整复现 `sdn_alert_inspection` 场景；
- [ ] 可提交节点：`feat(workflow): foreach 受控批处理循环节点`。
