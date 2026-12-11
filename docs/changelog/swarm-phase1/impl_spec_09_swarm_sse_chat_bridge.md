# Swarm Phase 1 实现 spec 09：SwarmRun 实时 SSE 事件流与 Chat/Webhook 接入桥接

> **状态**：待实施 ｜ **端**：后端 ｜ **预估**：1.5 人天  
> **上位契约**：[api_contract.md](./api_contract.md)（§1.4 / §3）、[swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)（ADR-10）  
> **前置依赖**：spec 07、spec 08  
> **迁移假设**：零迁移（纯运行时流控、SSE 端点与 `chat`/告警 Webhook 接入层）

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| 流式事件抽象与子代理进度透传 | `/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/engine/stream.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/hooks/subagent_progress.go` | 参考统一 `EventSink` 与多并发专家事件汇聚推送 |
| SSE 断线重连与多人旁观回放模式 | `/Users/gaorenjie/Documents/Coding/aiops-workspace/synapse-os/docs/SuperAgent/04_Agent管理_多轮对话_长期记忆与团队协作.md`（§3.3 `LiveTurn`） | 参考内存中按 `runId` 维护有界事件缓冲，先回放历史再无缝订阅实时增量帧（慢订阅者非阻塞丢弃，绝不阻塞主执行） |
| 实时 SSE 独立交付与 Redis 故障降级 | `/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/docs/valkey-degradation-plan.md` | 参考实时 SSE 推流与回放存储解耦、Redis 故障短超时切进程内降级 |
| 本仓现有 SSE 规范与聊天管道 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/chat/handler/`<br>`/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/chat/service/` | 复用本仓 SSE Header 规范（`X-Accel-Buffering: no` / 无 gzip / 客户端断连管理） |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 内存活跃流 Hub（按 `run_id` 管理多订阅者扇出、支持 `Last-Event-ID` 从 `swarm_trace_events` 补发后再接实时流、慢客户端非阻塞保护） | `internal/swarm/service/stream_hub.go` |
| 2 | `SwarmRun` HTTP Handler（`POST /teams/{id}/runs` 同步 SSE 或异步 `202`、`GET /runs`、`GET /runs/{runId}`、`GET /runs/{runId}/stream`、`POST /runs/{runId}/cancel`、`GET /runs/{runId}/blackboard`） | `internal/swarm/handler/run_handler.go` |
| 3 | 告警 Webhook 触发适配（支持夜莺/Prometheus/Alertmanager JSON 载荷标准化注入 `input_context`，异步启动 `SwarmRun` 返回 `202 {run_id}`） | `internal/swarm/handler/webhook_handler.go` |
| 4 | `chat` 模块轻量桥接：支持在控制台对话中指定 `swarm_team_id` 启动排障并把最终结论回写为对话消息（`chat → swarm/api` 单向合法依赖） | `internal/chat/service/swarm_bridge.go` |

---

## 3. 冻结契约与流控红线

1. **客户端断连不杀后台排障**：
   - `POST /teams/{id}/runs` 启动的执行协程必须使用 `context.WithoutCancel(reqCtx)`（仅受全局 `Shutdown` 或显式 `POST /runs/{runId}/cancel` 中止）；
   - 刷新浏览器或网络抖动仅关闭当前 SSE 订阅者，随后通过 `GET /runs/{runId}/stream` + `Last-Event-ID` 无缝恢复观看，绝不中断正在进行的故障排查！
2. **慢订阅者隔离与实时流/回放解耦**：每个订阅者 channel 设固定缓冲（如 128 帧），满时非阻塞丢弃该慢客户端并提示重连，严禁阻塞 `SwarmOrchestrator` 并发专家执行；**单条 `swarm_trace_events` 写库瞬时失败仅记 WARN，绝不中断当前在线 SSE 实时帧交付**。
3. **心跳保活**：每 15 秒无业务事件时发送 SSE 注释帧 `: ping\n\n`，防止 nginx / 负载均衡 60s 空闲断流。
4. **告警 Webhook 幂等防风暴（带 Redis 故障降级）**：支持请求头 `X-Idempotency-Key`（或载荷指纹）经 Redis 60s 去重（200ms 短超时）；**Redis 不可用时自动降级为有界进程内 TTL Map（上限 10,000 key）继续防风暴，确保告警入口永不因 Redis 抖动返 500**。

---

## 4. 任务清单与实施顺序

1. 实现 `stream_hub.go`（`Publish` / `Subscribe(runID, afterSeq)` / 终态自动关闭 + 竞态单测）；
2. 实现 `run_handler.go` 全部运行/黑板/流端点与 `webhook_handler.go`（含 Redis 60s 幂等防风暴）；
3. 实现 `internal/chat/service/swarm_bridge.go` 并在 `internal/app/server.go` 完成全部 `swarm` 路由注册与优雅停机钩子（停机时取消活跃 `SwarmRun`）；
4. 编写端到端 HTTP SSE 集成测试（`httptest.Server` 验证事件序、断线重连 `Last-Event-ID` 补发、Webhook 幂等去重）。

---

## 5. 验收门

- [ ] `go test -race ./internal/swarm/... ./internal/chat/...` 全绿；
- [ ] SSE 实测验证：断线重连后不丢关键事件（`plan_updated` / `approval_required` / `run_finished`），客户端关闭连接不杀后台 Run；
- [ ] `POST /api/v1/swarm/teams/{id}/runs` 告警 JSON 触发可 202 返回 `run_id` 并通过 `/stream` 旁观全过程；
- [ ] 可提交节点：`feat(swarm): 实时 SSE 断点流 Hub、告警 Webhook 触发与 Chat 桥接`。
