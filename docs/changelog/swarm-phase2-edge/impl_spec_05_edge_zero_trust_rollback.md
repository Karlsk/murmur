# Swarm Phase 2 实现 spec 05：零信任变更能力令牌与设备端死人开关自动回滚

> **状态**：待二期实施 ｜ **端**：云端 + 设备端 ｜ **预估**：2 人天  
> **上位契约**：[db_model.md](./db_model.md)（`00031`）、[api_contract.md](./api_contract.md)（§1 / §3）、[swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)（ADR-07）  
> **前置依赖**：spec 01、spec 04、`swarm-phase1` spec 08  
> **迁移**：`migrations/00031_edge_capability_tokens.sql`

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| Ed25519 令牌签发与验签 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/pkg/swarmproto/token.go` | 直接消费 spec 01 冻结签名结构 |
| 中心 HITL 审批门禁 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/swarm/service/approval_service.go` | 审批 `approve` 回调触发 `EdgeService.IssueCapabilityToken` |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 迁移 SQL（逐字取自 `db_model.md` §2.2） | `migrations/00031_edge_capability_tokens.sql` |
| 2 | 中心令牌签发、吊销、确认与回滚服务（`edge_capability_tokens` + `edge_action_logs`） | `internal/edge/store/token_store.go`<br>`internal/edge/service/token_service.go` |
| 3 | 设备端零信任变更执行器与**死人开关（Dead-Man's Switch）**：验签 + 防重放表 + 命令哈希白名单校验 + 执行变更后启动不可取消的倒计时回滚定时器（或调用设备原生 `commit confirmed`） | `internal/edgeagent/executor.go`<br>`internal/edgeagent/deadman.go` |
| 4 | 中心 HTTP 路由（`/api/v1/edge/tokens*` 与 `/nodes/{deviceId}/actions`） | `internal/edge/handler/token_handler.go` |

---

## 3. 冻结契约与安全红线

### 3.1 完整零信任执行与死人开关状态机
```mermaid
stateDiagram-v2
    [*] --> issued : 中心多专家评审 + 人类审批通过 -> Ed25519 签发短时令牌
    issued --> revoked : 消费前被管理员紧急撤销
    issued --> consumed : 设备验签通过、防重放登记、开始执行变更并启动 Dead-Man 定时器(默认180s)
    consumed --> confirmed : 中心验收业务与连通性正常 -> 下发签名 token_confirm 解除定时器
    consumed --> rolled_back : 超时未收到 confirm（如变更把管理链路切死）或收到 token_rollback -> 设备本地强制执行 RollbackPlan
```

### 3.2 设备端 5 条硬防线（缺一不可）
1. **必须独立验签**：使用启动握手或预置配置里的中心 `Ed25519` 公钥验证 `SignedCapabilityToken.Signature`；
2. **严格作用域匹配**：`token.DeviceID == localDeviceID`、未过期、待执行命令序列逐条匹配 `AllowedCommands` 且摘要等于 `CommandSHA256`；
3. **单次消费防重放**：本地持久化/内存登记已消费 `token_id`（直至过期后清理），同一令牌严禁二次执行；
4. **必须携带非空 `RollbackPlan`**：高危变更令牌若缺少回滚命令序列，设备端直接拒执行；
5. **死人开关脱离网络运行**：定时器完全在设备本地时钟驱动，**即使变更把管理口/BGP/IGP 全部切死导致与中心彻底失联**，到期后设备端仍自动执行 `RollbackPlan` 恢复网络，并在链路恢复后通过 `evidence_sync` 上报 `deadman_rollback` 审计事件！

---

## 4. 验收门

- [ ] `make migrate up/down/up` 幂等通过；
- [ ] `go test -race ./internal/edge/... ./internal/edgeagent/...` 全绿：
  - 模拟篡改命令、过期令牌、重放令牌均被设备端硬拦截；
  - 模拟变更执行后**主动断开云边连接**，验证到期后设备自动触发 `deadman_rollback` 执行 `RollbackPlan`，重连后补传回滚审计日志至 `edge_action_logs`；
  - 模拟变更后中心发送 `token_confirm`，验证定时器安全解除且状态转为 `confirmed`；
- [ ] 可提交节点：`feat(edge): 00031 Ed25519 零信任变更令牌与设备端死人开关自动回滚`。
