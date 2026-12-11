# Swarm Phase 1 实现 spec 03：统一一等公民 Agent 升级、专家绑定与单专家独立试跑

> **状态**：待实施 ｜ **端**：后端 ｜ **预估**：2 人天  
> **上位契约**：[db_model.md](./db_model.md)（`00024`）、[api_contract.md](./api_contract.md)（§1.2 / §2.1）、[swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)（ADR-01）  
> **前置依赖**：spec 01、spec 02  
> **迁移**：`migrations/00024_agent_specialist_upgrade.sql`

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| SubAgent 专长定义与工具白名单解析 | `/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/subagent/definition.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/subagent/runner.go` | 参考 `ResolveTools` 工具集解析与 `max_turns` 独立预算 |
| `SubAgentConfig` + 单专家独立试跑 + `RunTracer` | `/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/app/models/agent_assets.py`<br>`/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/app/services/agents/test_runner.py`<br>`/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/app/services/agents/run_tracer.py` | 参考 `when_to_use` 字段、单专家隔离试跑（不污染会话）及 `llm_call/tool_call` 结构化 Trace 落盘 |
| 本仓既有 `agent` 模块 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/agent/{api,service,store,handler}` | 在现有 `agents` 表和 API 上做纯向后兼容的增量扩展 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 迁移 SQL（逐字取自 `db_model.md` §2.2） | `migrations/00024_agent_specialist_upgrade.sql` |
| 2 | `agent/api` 增量扩展：`role`/`runtime_kind`/`when_to_use`/`max_rounds`/`permission_group_id`/`mcp_server_ids`/`skill_ids`/`labels` + 单专家试跑与 Trace Schema | `internal/agent/api/{api,schema,errors}.go` |
| 3 | `agent/store` 扩展：`agent_skills`、`agent_mcp_servers` 事务同步、`agent_test_traces` 写入与游标查询 | `internal/agent/store/store.go` |
| 4 | `agent/service` 扩展：支持按 `role` 过滤列表、`BuildAgentCard(id)`、单专家独立试跑 `TestRun(ctx, req)`（经升级版 `reactloop` 执行并记录 Trace） | `internal/agent/service/{model,service,testrunner}.go` |
| 5 | `agent/handler` 新增 `/agents/{id}/test` 与 `/agents/{id}/test-traces*` 路由 | `internal/agent/handler/handler.go` |

---

## 3. 冻结契约

### 3.1 工具集解析语义（复用既有 `mcp` Server 并集 + 精细 Tool 白名单）
- `agents` 允许同时绑定 `mcp_server_ids`（动态全量加载该 Server 下所有启用工具）与 `tool_ids`（精细工具白名单，上限从 `10` 放宽至 `64`）；
- 本仓既有 `internal/mcp/service/toolsource.go`（`boundToolSource`）**已原生支持 `mcpapi.ToolSourceReq{ToolIDs, ServerIDs}` 并集解析**，本篇直接复用传入，无需重复实现并集逻辑；
- 若绑定了 `skill_ids`，自动装配 `skills.ResolveForAgent(skill_ids)` 提供的 `use_skill` 工具并在系统提示词末尾追加技能索引。

### 3.2 单专家试跑契约
```go
type TestAgentReq struct {
    AgentID uint64 `json:"-"`
    Prompt  string `json:"prompt" binding:"required,min=1,max=16000"`
}

type TestAgentResult struct {
    TraceID    string             `json:"trace_id"`
    Status     string             `json:"status"` // succeeded | failed
    ModelName  string             `json:"model_name"`
    Rounds     int                `json:"rounds"`
    DurationMs int                `json:"duration_ms"`
    Output     string             `json:"output"`
    ErrorMsg   string             `json:"error_msg,omitempty"`
    Events     []TraceEventSchema `json:"events"` // llm_call / tool_call / tool_result
}
```

### 3.3 `AgentCard` 导出方法（供 `internal/swarm` 与二期 `edge` 消费）
```go
GetAgentCard(ctx context.Context, id uint64) (*swarmtypes.AgentCard, error)
ListAgentCards(ctx context.Context, ids []uint64) ([]swarmtypes.AgentCard, error)
```

---

## 4. 行为语义与不变量

1. **零回归兼容**：旧请求不传 `role`/`runtime_kind`/`max_rounds` 时默认 `specialist` / `local_react` / `8`。
2. **依赖方向与 spec 03→04 分步可编译接缝**：`agent` 允许依赖 `provider`、`mcp`、`skills`、`platform`；`00024` 落盘 `permission_group_id` 列但外键由 `00025`（spec 04）补加，因此本篇暂不对 `permission_group_id` 查 `permission_groups` 表，`testrunner.go` 预留可选 `toolHooks []tool.ToolHook` 构造/注入位（本篇默认 `nil`，待 spec 04 落地后在组合根注入 `GuardrailHook`），确保本篇独立可编译、全绿提交。
3. **试跑严格隔离**：`POST /agents/{id}/test` 不创建 `conversations` / `messages` 行，仅写 `agent_test_traces` 与 `executions`，且复用 spec 01 的 `reactloop`（并发工具 + 压缩 + 停滞检测）。
4. **删除保护**：当 `skills` 或 `mcp_servers` 被 `agent_skills` / `agent_mcp_servers` 绑定时，数据库 FK `RESTRICT` 阻止误删。

---

## 5. 任务清单与实施顺序

1. 落盘 `00024_agent_specialist_upgrade.sql` 并验证 `up -> down -> up`；
2. 扩展 `agent/api` Schema（放宽 `MaxToolBindings=64`、补齐新字段与 `TestAgentReq/Result`）；
3. 扩展 `agent/store` 事务内全量替换 `agent_skills` / `agent_mcp_servers` 与 `agent_test_traces` 读写；
4. 实现 `testrunner.go`（装配模型 + 工具并集 + Skill 索引 + `reactloop.Hooks` 采集 Trace 落库）；
5. 接线 `handler` 与 `internal/app/server.go`，补齐单元与集成测试。

---

## 6. 验收门

- [ ] `make migrate up/down/up` 幂等通过；
- [ ] `go test -race ./internal/agent/...` 全绿（含向后兼容旧创建请求、多角色筛选、单专家试跑 Trace 完整落盘）；
- [ ] `go build ./... && go vet ./...` 零告警；
- [ ] 可提交节点：`feat(agent): 00024 统一一等公民 Agent 角色模型、Skill/Server 绑定与单专家试跑`。
