# Swarm Phase 2 实现 spec 02：`internal/edge` 双向 mTLS 长连接注册与舰队管理网关

> **状态**：待二期实施 ｜ **端**：后端 ｜ **预估**：2 人天  
> **上位契约**：[db_model.md](./db_model.md)（`00030`）、[api_contract.md](./api_contract.md)（§1 / §2）  
> **前置依赖**：spec 01  
> **迁移**：`migrations/00030_edge_nodes_registry.sql`

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| 每公司/每端独立 WebSocket 长连接与防过期句柄污染设计 | `/Users/gaorenjie/Documents/Coding/aiops-workspace/synapse-os/docs/SuperAgent/06_个人SuperAgent编排器与IM收件箱分诊.md`（§3.1 / §3.2） | 参考连接表生命周期、重连时核验句柄防止旧连接退出误置新连接为 `offline`、优雅停机清理 |
| 本仓四层模块样板 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/mcp/{api,service,store,handler}` | 严格按 `internal/edge/{api,service,store,handler}` 四层组织 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 迁移 SQL（逐字取自 `db_model.md` §2.1） | `migrations/00030_edge_nodes_registry.sql` |
| 2 | `edge/api` 契约（`EdgeService`、舰队管理 Schema、哨兵错误 `ErrEdgeNodeNotFound`/`ErrEdgeUnreachable`/`ErrEdgeRevoked`） | `internal/edge/api/{api,schema,errors}.go` |
| 3 | `edge/store`（`edge_nodes`、`edge_heartbeats` 读写与清理） | `internal/edge/store/store.go` |
| 4 | 双向 mTLS 长连接会话 Hub（维护 `map[deviceID]*EdgeConn`、证书指纹校验、`hello`/`heartbeat`/`ack` 处理、45s 失联看门狗、紧急 `Revoke` 强断连接） | `internal/edge/service/{model,service,hub,watchdog}.go` |
| 5 | `edge/handler`（管理面 REST + `wss://.../api/v1/edge/stream` 双向流端点）+ 组合根接线 | `internal/edge/handler/{handler,stream_handler}.go`<br>`internal/app/server.go` |

---

## 3. 冻结契约与安全红线

1. **零信任准入**：建连必须验证客户端 TLS 证书由受信任 CA 签发，提取客户端证书 `SHA-256` 指纹核对 `edge_nodes.cert_fingerprint` 且 `status != "revoked"`；不匹配直接拒绝握手并记安全审计日志。
2. **原子句柄替换（防重连竞态）**：设备网络闪断重连时，若旧连接尚未释放，新连接注册必须原子替换旧连接并主动关闭旧连接；连接退出清理时仅当 `hub.conns[deviceID] == thisConn` 时才将数据库置为 `offline`。
3. **关联一等公民 Agent**：调用 `POST /api/v1/edge/nodes` 预注册设备时，在事务内同步在 `agents` 表创建对应的 `role = "edge_device", runtime_kind = "remote_edge"` 记录（或关联已有记录），使其立即可被加入任意 `SwarmTeam`！
4. **心跳保活与采样保留**：每 15s 收到 `heartbeat` 更新内存态与 `last_heartbeat_at`，每分钟抽样落盘一条 `edge_heartbeats`（自动清理超过 7 天明细）；连续 45s 无心跳看门狗标记 `offline`。

---

## 4. 验收门

- [ ] `make migrate up/down/up` 幂等通过；
- [ ] `go test -race ./internal/edge/...` 全绿（覆盖 mTLS 指纹拒止、并发重连不误标 offline、45s 超时掉线、吊销立即强断连接）；
- [ ] `POST /api/v1/edge/nodes/{deviceId}/ping` 可测得模拟客户端端到端 RTT；
- [ ] 可提交节点：`feat(edge): 00030 双向 mTLS 设备长连接注册网关与舰队管理`。
