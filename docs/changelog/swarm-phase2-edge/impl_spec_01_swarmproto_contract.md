# Swarm Phase 2 实现 spec 01：`pkg/swarmproto` 云边共享协议与令牌签名包

> **状态**：待二期实施 ｜ **端**：共享 Go 包（中心 + 设备端复用） ｜ **预估**：1.5 人天  
> **上位契约**：[api_contract.md](./api_contract.md)（§2 / §3）、[swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)（ADR-06 / ADR-07）  
> **前置依赖**：`swarm-phase1` spec 06（`internal/platform/swarmtypes`）  
> **迁移假设**：零迁移（纯 Go 零外部重依赖协议包，供 `synapse-os-all` 与 `cmd/edge-agent` 共用）

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| 一期核心类型基线 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/platform/swarmtypes/types.go` | 将 `AgentCard`、`EvidenceEnvelope`、`AgentRole`、`RuntimeKind` 提升/透传至 `pkg/swarmproto` |
| 密码学常量时间校验与签名参考 | `/Users/gaorenjie/Documents/Coding/aiops-workspace/synapse-os/synapse-server/internal/core/crypto/cipher.go` | 参考 Go 标准库 `crypto/ed25519` + `crypto/sha256` 零 CGO 纯静态安全实现 |
| 标准化事件流模型 | `/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/schema/stream.go` | 参考流式事件帧抽象 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 云边统一流帧协议（`StreamFrame`、`FrameType`、`HelloPayload`、`HeartbeatPayload`、`TaskDispatchPayload`、`TaskEventPayload`、`TaskResultPayload`、`AckPayload`） | `pkg/swarmproto/frame.go` |
| 2 | 共享能力画像与证据信封（`AgentCard`、`EvidenceEnvelope`、`CollectMode`） | `pkg/swarmproto/types.go` |
| 3 | Ed25519 零信任变更能力令牌签发、规范化 JSON 编码、验签、命令哈希比对与时效校验 | `pkg/swarmproto/token.go` |
| 4 | 全量单测（含篡改载荷验签失败、过期拒止、跨设备 `device_id` 拒止、规范化 JSON 跨平台稳定性） | `pkg/swarmproto/*_test.go` |

---

## 3. 冻结契约

1. **零 CGO & 零重依赖红线**：`pkg/swarmproto` 仅允许依赖 Go 标准库，确保设备端 `cmd/edge-agent` 在 ARM64/AMD64 路由器/交换机容器交叉编译体积极小（<20MB）。
2. **令牌规范化签名算法**：
   - `SignCapabilityToken(priv ed25519.PrivateKey, payload CapabilityTokenPayload) (*SignedCapabilityToken, error)`
   - `VerifyCapabilityToken(pub ed25519.PublicKey, tok *SignedCapabilityToken, expectDeviceID string, now time.Time) error`
   - 验签同时校验：签名合法性、`tok.Payload.DeviceID == expectDeviceID`、`now <= ExpiresAtUnix`（容忍 ≤30s 时钟漂移）、`CommandSHA256 == sha256(canonical(AllowedCommands))`。

---

## 4. 验收门

- [ ] `go test -race ./pkg/swarmproto/...` 全绿（覆盖篡改、重放元数据校验、过期、跨设备隔离）；
- [ ] `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./pkg/swarmproto/...` 交叉编译通过；
- [ ] 可提交节点：`feat(swarmproto): 云边共享流帧协议、Evidence 信封与 Ed25519 能力令牌包`。
