# Swarm Phase 2 实现 spec 03：`EdgeStreamInvoker` 与设备失联可信降级机制

> **状态**：待二期实施 ｜ **端**：后端 ｜ **预估**：1.5 人天  
> **上位契约**：[swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)（ADR-06 / ADR-07）、[swarm-phase1/impl_spec_06_swarm_team_crud.md](../swarm-phase1/impl_spec_06_swarm_team_crud.md)  
> **前置依赖**：spec 02、`swarm-phase1` spec 06/07  
> **迁移假设**：零迁移（纯接口实现与编排层接入）

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| 一期位置透明调用接口 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/swarm/service/invoker.go`<br>`/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/swarm/service/local_invoker.go` | 实现同一个 `AgentInvoker` 接口，注册进 `CompositeInvoker`，上层编排器与黑板零改造 |
| 流式事件透传 | `/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/hooks/subagent_progress.go` | 将远端 `task_event` 帧无损翻译为本仓 `EventSink` 事件推给前端泳道 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | `EdgeService.DispatchTask(ctx, deviceID, req, onEvent)` 下发/等待/取消方法 | `internal/edge/api/api.go`<br>`internal/edge/service/dispatch.go` |
| 2 | `EdgeStreamInvoker`（实现 `swarm.AgentInvoker`，`Supports(RuntimeRemoteEdge) == true`） | `internal/swarm/service/edge_invoker.go` |
| 3 | 设备失联可信降级策略处理器（区分 `unreachable` 与 `normal`，可选回退中心带外 MCP 采集并显式标记 `collect_mode=oob_fallback`） | `internal/swarm/service/edge_fallback.go` |
| 4 | 组合根接线（将 `EdgeStreamInvoker` 注册进 `CompositeInvoker`） | `internal/app/server.go` |

---

## 3. 冻结契约与可信降级语义

1. **端到端派发与取消传播**：
   - `EdgeStreamInvoker.Invoke` 生成唯一 `task_id`，发送 `task_dispatch` 帧并等待应用层 `ack`（超时 5s）；
   - 流式接收 `task_event`：实时把远端流分片和远端 `EvidenceEnvelope` 同步落盘 `tool_evidences`（`collect_mode = "edge_direct"`）并推入中心 `StreamHub`；
   - 父 `ctx` 被取消（用户点停止或总预算超限）时，立即向设备发送 `task_cancel` 帧中止设备端执行。
2. **故障期失联红线（绝不误判为正常！）**：
   - 若设备 `status != online`、建连中断或任务途中断流超过重连窗口：
     - **策略 A（若该设备配置了中心带外管理 MCP 回退）**：自动触发中心带外只读 MCP 代理补采，证据标注 `collect_mode = "oob_fallback"`；
     - **策略 B（无带外回退或带外亦不可达）**：`TaskResult.Status` 必须返回 `"unreachable"`，黑板写入 `swarm_findings(verdict = "unreachable")` 并向主控显式提示“设备 `<device_id>` 失联，无法采证——可能是管理链路中断或设备宕机，**严禁将其视为正常**”。

---

## 4. 验收门

- [ ] `go test -race ./internal/edge/... ./internal/swarm/...` 全绿（模拟在线正常取证、执行途中拔网线触发 `unreachable`、有带外配置时自动回退 `oob_fallback`、父 ctx 取消下发 `task_cancel`）；
- [ ] `SwarmOrchestrator` 核心编排代码零破坏性改动；
- [ ] 可提交节点：`feat(swarm): EdgeStreamInvoker 云边透明调度与设备失联可信降级`。
