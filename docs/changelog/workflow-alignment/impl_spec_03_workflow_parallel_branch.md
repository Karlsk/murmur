# Workflow 对齐实现 spec 03：`parallel` 并行扇出/扇入节点

> **状态**：待后期闭环实施 ｜ **端**：后端 ｜ **预估**：2 人天  
> **上位契约**：[api_contract.md](./api_contract.md)（§1.3）  
> **前置依赖**：spec 01、spec 02（已执行迁移 `00033`）  
> **迁移假设**：零迁移

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| Go 并发信号量与保序汇聚模式 | `/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/engine/agent_loop.go`<br>`/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/platform/reactloop/loop.go`（spec 01 升级后） | 同构的 `errgroup` + 按声明序归集输出 + `ctx` 取消传播 |
| 已有子工作流执行与变量池 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/workflow/service/{execute,execcontext}.go` | 需为 `execContext` 的 `childRunIDs` 追加并发互斥保护 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | `workflow/api` 新增 `NodeParallel`、`ParallelConfig`、`ParallelBranch` 校验（2..8 个分支、`branch_key` 唯一、仅引用 `task` 型工作流、计入 R11 环路/链深校验） | `internal/workflow/api/schema.go` |
| 2 | `workflow/service` 实现 `callParallel` 与 `execContext` 并发写安全加固 | `internal/workflow/service/parallel.go`<br>`internal/workflow/service/execcontext.go`<br>`internal/workflow/service/executor.go` |
| 3 | 竞态与容错单测（`fail_fast` 首错取消其余分支 vs `collect_all` 部分失败保留成功分支输出） | `internal/workflow/service/parallel_test.go` |

---

## 3. 冻结契约与行为语义

1. **并发扇出**：基于 `errgroup` 并发执行 2–8 个 `task` 型分支子工作流（如同时并行跑：分支 A 查 Prometheus 监控、分支 B 查 ES 日志、分支 C 查拓扑路径），总耗时取最慢分支而非串联累加。
2. **两种失败策略（`fail_mode`）**：
   - `fail_fast`（默认）：任一分支失败即取消 `gCtx` 中止其余分支，节点返回首个错误；
   - `collect_all`：单分支失败不取消其他分支，将每个分支写入 `{"<branch_key>": {"ok": true/false, "output": "...", "error": "..."}}`，由下游 `llm` 或 `condition` 节点容错汇总。
3. **变量池隔离**：每个分支执行时仅只读快照父 `execContext` 已有变量，绝不并发 mutate 父变量池，最终收敛成单一 JSON 对象写回 `ec.set(parallelNodeKey, mergedJSON)`。

---

## 4. 验收门

- [ ] `go test -race ./internal/workflow/...` 零竞态全绿；
- [ ] 验证 3 个各耗时 200ms 的模拟分支并行总耗时 `< 350ms`，且 `fail_fast` 模式下慢分支被及时 `ctx.Done()` 取消；
- [ ] 可提交节点：`feat(workflow): parallel 并行扇出扇入节点与并发上下文安全加固`。
