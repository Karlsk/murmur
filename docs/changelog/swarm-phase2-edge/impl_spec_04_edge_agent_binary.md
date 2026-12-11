# Swarm Phase 2 实现 spec 04：设备端轻量静态二进制 `cmd/edge-agent`

> **状态**：待二期实施 ｜ **端**：设备端 Go 二进制（Linux ARM64 / AMD64） ｜ **预估**：2 人天  
> **上位契约**：[api_contract.md](./api_contract.md)（§2）、[swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)（ADR-07）  
> **前置依赖**：spec 01、spec 02  
> **迁移假设**：零迁移（独立构建目标 `cmd/edge-agent`，零 CGO、零数据库依赖）

---

## 1. 参考代码位置（直接复用 `harness9` 精简思想与本仓 `reactloop`）

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| 轻量显式 ReAct 循环与并发工具 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/platform/reactloop/loop.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/engine/agent_loop.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/engine/tools_exec.go` | 可选模式复用同一套极简 Go Loop（设备端内存极受限时默认可跑纯确定性本地工具模式） |
| 高危命令拦截与安全路径校验 | `/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/hooks/danger_hook.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/tools/safe_path.go` | **直接搬迁**至设备端本地防线：无有效签名令牌时，本地硬拒绝任何非白名单只读命令 |
| 指数退避断线重连 | `/Users/gaorenjie/Documents/Coding/aiops-workspace/synapse-os/docs/SuperAgent/06_个人SuperAgent编排器与IM收件箱分诊.md`（§3.2：`5s -> 10s -> ... -> 300s` + Jitter） | 参考设备网络波动时的可靠自愈重连与防连接风暴 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 设备端二进制入口与配置加载（YAML + 证书路径 + 只读命令白名单） | `cmd/edge-agent/main.go`<br>`internal/edgeagent/config.go` |
| 2 | 由内向外双向 mTLS 长连接客户端（自动指数退避重连 + 15s 心跳 + 应用层 `ack`） | `internal/edgeagent/client.go` |
| 3 | 本地只读采集与大日志就地过滤器（执行设备本地只读 CLI/NETCONF/gNMI/syslog 切片，就地统计摘要并计算 `raw_sha256` 封装 `EvidenceEnvelope`，避免把几十 MB 原始日志拖回中心） | `internal/edgeagent/collector.go`<br>`internal/edgeagent/summarizer.go` |
| 4 | 断网本地有界环形证据缓存（默认上限 16MB / 500 条，重连后自动经 `evidence_sync` 补传中心） | `internal/edgeagent/ringbuffer.go` |
| 5 | 交叉编译 Makefile 目标与精简 Dockerfile（`scratch`/`distroless`，目标镜像 <25MB） | `Makefile`<br>`deploy/edge-agent/Dockerfile` |

---

## 3. 冻结契约与设备资源红线

1. **资源硬预算**：单进程空闲 RSS `< 25 MB`，活跃采集峰值 `< 80 MB`，单静态二进制（`CGO_ENABLED=0 -ldflags="-s -w"`）`< 20 MB`，支持 `linux/amd64` 与 `linux/arm64`。
2. **默认只读锁死**：未收到合法签名 `CapabilityToken`（spec 05）时，设备端只允许执行配置文件显式声明的 `readonly_commands` 白名单（如 `display bgp peer`、`display isis peer`、`display interface`、`show bgp summary`），从源头杜绝被注入越权修改配置。
3. **就地压缩传回**：本地采集输出超过 16KB 时，在设备端完成关键异常行过滤/统计摘要（保留原始全文哈希 `raw_sha256` 与本地环形引用），仅回传高信噪比摘要给中心黑板。

---

## 4. 验收门

- [ ] `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o bin/edge-agent-arm64 ./cmd/edge-agent` 成功且体积 `< 20 MB`；
- [ ] `go test -race ./internal/edgeagent/...` 全绿（覆盖断网环形缓存与重连补传、非白名单只读命令本地硬拒、大输出就地摘要 + SHA-256 一致性）；
- [ ] 本地联调：启动 `edge-agent` 连入中心 `internal/edge`，完成 `hello -> heartbeat -> task_dispatch -> evidence -> task_result` 全闭环；
- [ ] 可提交节点：`feat(edge-agent): 轻量设备端静态二进制、本地只读取证摘要与断网缓存补传`。
