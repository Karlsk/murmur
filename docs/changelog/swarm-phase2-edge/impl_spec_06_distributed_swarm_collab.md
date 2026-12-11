# Swarm Phase 2 实现 spec 06：云边多节点协同取证与跨网元黑板因果聚合

> **状态**：待二期实施 ｜ **端**：后端 ｜ **预估**：1.5 人天  
> **上位契约**：[db_model.md](./db_model.md)（`00032`）、[swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)（ADR-04 / ADR-07）  
> **前置依赖**：spec 03、spec 04、spec 05  
> **迁移**：`migrations/00032_distributed_swarm_evidence_ext.sql`

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| 一期黑板与自组织协调器 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/swarm/service/{blackboard,orchestrator,coordinator_tools}.go` | 增量扩展 `dispatch_edge_devices` 按拓扑标签/设备 ID 并行联动多台设备 Agent |
| 一期全局证据存储 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/guardrail/service/evidence.go` | 补齐 `collect_mode` 与 `edge_node_id` 字段落库 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 迁移 SQL（逐字取自 `db_model.md` §2.3） | `migrations/00032_distributed_swarm_evidence_ext.sql` |
| 2 | 主控与专家的云边联动原语：`dispatch_edge_devices(device_ids[], instruction)`（沿故障路径并行唤醒多台 PE/CE 设备上的 Edge Agent 同时取证） | `internal/swarm/service/edge_tools.go` |
| 3 | 跨网元黑板时间轴对齐视图（按 `device_id` + `collected_at` 对齐多设备证据，自动标出 `unreachable_devices` 清单，辅助 BGP/IS-IS/拓扑中心专家做跨域根因推理） | `internal/swarm/service/blackboard.go` |
| 4 | 分布式变更协同闭环：中心变更方案审批通过 → 自动为涉及的每台目标设备签发独立 `CapabilityToken` → 按批次/灰度顺序下发并逐台验收 `confirm`（任一台触发回滚则阻断后续批次） | `internal/swarm/service/distributed_rollout.go` |

---

## 3. 冻结契约与核心场景

1. **云边联合排查闭环**：
   - 场景：中心“拓扑专家”查出故障 SRv6/BGP 路径经过 `[PE-01, P-02, PE-03]` → 主控或路由专家调用 `dispatch_edge_devices(["PE-01","P-02","PE-03"], "检查接口错包与邻居震荡日志")` → `errgroup` 并行经 `EdgeStreamInvoker` 在 3 台设备上就地采集摘要并带 `evidence_id` 写回同一中心黑板 → 中心专家群综合 3 台设备证据 + 监控/告警数据完成跨域根因收敛。
2. **灰度安全门禁**：多设备协同变更默认串行/分批执行（`batch_size = 1`），前一台设备未收到 `confirmed` 或触发 `deadman_rollback`，立刻中止剩余设备变更，杜绝全网级联故障。

---

## 4. 验收门

- [ ] `make migrate up/down/up` 幂等通过；
- [ ] `go test -race ./internal/swarm/...` 全绿（模拟 3 台模拟设备其中 2 台在线 + 1 台失联，验证黑板准确记录 `unreachable_devices` 且中心专家基于 2 台真实证据 + 1 台失联事实推理；验证多设备灰度变更遇回滚立即熔断后续设备）；
- [ ] 可提交节点：`feat(swarm): 00032 云边多设备并行联动取证与灰度协同变更闭环`。
