# 二期云边分布式群智接口与流协议契约（swarm-phase2-edge / api_contract）

> 状态：**契约定稿，待二期实施**（2026-12-11）；前置数据模型见 [db_model.md](./db_model.md)；上位架构见 [swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)。

---

## 1. 管理面 REST 路由总表（`internal/edge`）

| 方法 | 路径 | 语义 | 成功码 |
|---|---|---|---|
| POST | `/api/v1/edge/nodes` | 预注册设备节点（自动创建/关联 `role=edge_device, runtime_kind=remote_edge` 的 Agent 记录，返回证书签发信息） | 201 |
| GET | `/api/v1/edge/nodes` | 舰队列表（支持按 `status`/`region`/`vendor` 过滤，偏移分页） | 200 |
| GET | `/api/v1/edge/nodes/{deviceId}` | 设备详情（能力画像、最近心跳、最近动作日志） | 200 |
| PUT | `/api/v1/edge/nodes/{deviceId}` | 更新拓扑标签（`region`/`labels`/`mgmt_ip`） | 200 |
| POST | `/api/v1/edge/nodes/{deviceId}/revoke` | 紧急吊销设备证书并强断开长连接（`status=revoked`） | 200 |
| POST | `/api/v1/edge/nodes/{deviceId}/ping` | 主动探测设备端长连接往返 RTT | 200 |
| GET | `/api/v1/edge/tokens` | 查询已签发的变更能力令牌列表（支持按 `device_id`/`status` 筛选） | 200 |
| POST | `/api/v1/edge/tokens/{tokenId}/revoke` | 紧急撤销尚未消费的变更令牌 | 200 |
| POST | `/api/v1/edge/tokens/{tokenId}/confirm` | 变更验收通过，向设备下发 `confirm` 解除死人开关回滚定时器 | 200 |
| POST | `/api/v1/edge/tokens/{tokenId}/rollback` | 主动下发紧急回滚指令 | 200 |
| GET | `/api/v1/edge/nodes/{deviceId}/actions` | 设备端动作与自动回滚审计日志（游标分页） | 200 |

---

## 2. 云边双向流控制协议（`pkg/swarmproto`）

接入端点：`wss://<center>/api/v1/edge/stream`（或独立 mTLS gRPC 端口 `:19443`，`EdgeControlService.Connect` 双向流）。  
鉴权红线：**强制 mTLS 双向证书校验**，握手阶段核验客户端证书 `SHA-256` 指纹与 `edge_nodes.cert_fingerprint` 一致且 `status != revoked`。

### 2.1 统一流帧结构（JSON / Protobuf 同构）
```go
type StreamFrame struct {
    FrameID     string          `json:"frame_id"`      // 幂等去重 UUID
    Type        FrameType       `json:"type"`
    DeviceID    string          `json:"device_id"`
    RunID       string          `json:"run_id,omitempty"`
    TaskID      string          `json:"task_id,omitempty"`
    TimestampMS int64           `json:"timestamp_ms"`
    Payload     json.RawMessage `json:"payload"`
}
```

### 2.2 帧类型定义表

| `FrameType` | 方向 | 核心载荷 | 语义与保障 |
|---|---|---|---|
| `hello` | 边 → 云 | `agent_version`, `vendor`, `model_name`, `capabilities[]`, `public_key_id` | 建连注册，中心置 `online` 并刷新 `capabilities_json` |
| `hello_ack` | 云 → 边 | `heartbeat_interval_s`, `center_ed25519_pub_pem`, `server_time_ms` | 下发中心验签公钥与心跳节拍 |
| `heartbeat` | 边 → 云 | `cpu_pct`, `mem_mb`, `active_tasks`, `buffered_evs` | 默认 15s 一次；连续 3 次超时（45s）中心自动标 `offline` |
| `task_dispatch` | 云 → 边 | `TaskEnvelope{instruction, context_facts, allowed_tools, max_rounds, timeout_s, capability_token?}` | 派发只读排查或带签名令牌的变更任务 |
| `task_event` | 边 → 云 | `kind (delta|tool_call|evidence)`, `data` | 流式回传过程与本地生成的 `EvidenceEnvelope` |
| `task_result` | 边 → 云 | `status (succeeded|failed|rolled_back)`, `summary`, `evidence_ids[]`, `error` | 任务终态回传，触发中心黑板更新 |
| `task_cancel` | 云 → 边 | `task_id`, `reason` | 级联取消设备端活跃任务 |
| `token_confirm` | 云 → 边 | `token_id`, `signature` | 确认变更健康，解除设备本地死人开关 |
| `token_rollback` | 云 → 边 | `token_id`, `reason`, `signature` | 立即触发设备本地回滚 |
| `evidence_sync` | 边 → 云 | `evidences[]`（断网期间本地环形缓存） | 断网重连后补传本地观测证据（`collect_mode=edge_buffered`） |
| `ack` | 双向 | `ack_frame_id`, `ok`, `error` | 关键指令（`task_dispatch`/`token_confirm`/`token_rollback`）应用层可靠确认 |

---

## 3. 零信任变更能力令牌结构（`CapabilityToken`）

```go
type CapabilityTokenPayload struct {
    TokenID         string   `json:"token_id"`
    DeviceID        string   `json:"device_id"`
    RunID           string   `json:"run_id"`
    ApprovalID      string   `json:"approval_id"`
    AllowedCommands []string `json:"allowed_commands"` // 精确命令列表或白名单模板
    CommandSHA256   string   `json:"command_sha256"`   // 变更脚本/CLI 完整摘要
    RollbackPlan    []string `json:"rollback_plan"`    // 设备端预置回滚命令序列
    DeadmanTimeoutS int      `json:"deadman_timeout_s"`
    IssuedAtUnix    int64    `json:"issued_at_unix"`
    ExpiresAtUnix   int64    `json:"expires_at_unix"`  // 短有效期（默认 ≤ 10min）
}

type SignedCapabilityToken struct {
    Payload   CapabilityTokenPayload `json:"payload"`
    Signature string                 `json:"signature"` // Ed25519(canonical_json(Payload)) Base64
}
```
> 设备端硬规则：验签不通过、时钟偏移过期、`device_id` 不匹配、`token_id` 已在本地防重放表出现、或实际命令与 `AllowedCommands`/`CommandSHA256` 不一致，**一律本地硬拒绝执行并回传安全告警**。
