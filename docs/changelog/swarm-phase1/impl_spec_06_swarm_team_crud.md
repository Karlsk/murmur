# Swarm Phase 1 实现 spec 06：`internal/swarm` 战队 CRUD 与 `AgentInvoker` 位置透明抽象

> **状态**：待实施 ｜ **端**：后端 ｜ **预估**：1.5 人天  
> **上位契约**：[db_model.md](./db_model.md)（`00027`）、[api_contract.md](./api_contract.md)（§1.4 / §2.3）、[swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)（ADR-01 / ADR-06）  
> **前置依赖**：spec 03、spec 04、spec 05  
> **迁移**：`migrations/00027_swarm_teams.sql`

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| `SubAgent` 隔离引擎与提示词分层装配 | `/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/subagent/runner.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/subagent/registry.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/subagent/prompt.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/context/builder.go` | **直接借鉴核心模式**：`denyTaskHook` 防裸递归、为每次专家调用构造独立隔离的 `tool.Registry` + 分层系统提示词（基础人设 + Skill 索引 + 黑板摘要）+ 独立 `max_rounds` 预算 |
| `Team` 编排与发布校验 | `/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/app/api/v1/apps.py`<br>`/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/app/services/agents/assembly.py`（`validate_publish`） | 参考发布前强校验所有引用成员/模型/工具的有效性 |
| `Swarm` 提示词组装 | `/Users/gaorenjie/Documents/Coding/aiops-workspace/synapse-os/docs/Design/03_SuperAgent动态规划Re-plan与MCP安全护栏网关详细设计.md`（§2.1） | 参考动态把战队旗下所有专家的 `AgentCard`（`name + role + when_to_use`）注入主控提示词 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 迁移 SQL（逐字取自 `db_model.md` §2.5） | `migrations/00027_swarm_teams.sql` |
| 2 | 平台共享纯类型包（一期沉淀，二期无损导出给 `pkg/swarmproto`） | `internal/platform/swarmtypes/types.go` |
| 3 | `swarm/api` 契约层（`TeamService`、`RunService` 骨架、Schema 与哨兵错误） | `internal/swarm/api/{api,schema,errors}.go` |
| 4 | `swarm/store` 战队读写 + `swarm/service` 战队 CRUD/发布校验 | `internal/swarm/store/team_store.go`<br>`internal/swarm/service/{model,team_service}.go` |
| 5 | `AgentInvoker` 抽象接口 + `LocalInvoker` 实现（按 `runtime_kind` 路由至 `local_react` 或 `workflow_backed`，为二期 `remote_edge` 留出注册位） | `internal/swarm/service/invoker.go`<br>`internal/swarm/service/local_invoker.go` |
| 6 | `swarm/handler` 战队 7 个端点 + 组合根接线 | `internal/swarm/handler/team_handler.go`<br>`internal/app/server.go` |

---

## 3. 冻结契约

### 3.1 位置透明调用契约（`AgentInvoker`）
```go
type TaskEnvelope struct {
    RunID            uint64
    StepKey          string
    Depth            int      // 协作跳数，用于有边界自组织控制
    Instruction      string
    BlackboardBrief  string   // 裁剪后的当前共享黑板增量视图（避免全量长文本污染）
    SafetyMode       string   // STRICT_READ_ONLY | APPROVAL_ON_WRITE
    ExtraTools       []tool.Source // 本次注入的黑板原语（record_finding / request_assist）
}

type TaskResult struct {
    AgentID        uint64
    AgentName      string
    Status         string   // succeeded | failed | waiting_approval | unreachable
    FinalText      string
    EvidenceIDs    []string
    TokensIn       int
    TokensOut      int
    ApprovalSignal *reactloop.ApprovalSignal
    ErrorMsg       string
}

type AgentInvoker interface {
    Supports(kind swarmtypes.RuntimeKind) bool
    Invoke(ctx context.Context, card swarmtypes.AgentCard, req TaskEnvelope, sink EventSink) (*TaskResult, error)
}
```
> 路由器 `CompositeInvoker` 按 `card.RuntimeKind` 自动分发：一期内置 `LocalInvoker`（处理 `local_react` 和 `workflow_backed`），二期注册 `EdgeStreamInvoker`（处理 `remote_edge`），上层编排器零改动。

### 3.2 战队发布强校验（`POST /api/v1/swarm/teams/{id}/publish`）
1. `coordinator_agent_id` 对应 Agent 存在、已启用且 `role == "coordinator"`；
2. 至少包含 1 名启用态 `specialist` 成员，且成员中不得重复包含主控自身；
3. 当 `require_review_change == true` 时，提示告警或强制校验至少包含 1 名 `reviewer` 成员；
4. 所有绑定模型、Skill、MCP 工具与 `task` 型 Workflow 均处于有效启用态，任一缺失返回 `400 SWARM_TEAM_INVALID` 并列出完整清单。

---

## 4. 任务清单与实施顺序

1. 落盘 `00027_swarm_teams.sql` 并验证 `up -> down -> up`；
2. 创建 `internal/platform/swarmtypes/types.go`（`AgentRole`/`RuntimeKind`/`RiskLevel`/`EvidenceEnvelope`/`AgentCard`）；
3. 实现 `swarm/api`、`swarm/store/team_store.go` 与 `swarm/service/team_service.go`（含发布强校验）；
4. 实现 `AgentInvoker` 与 `LocalInvoker`（复刻 `harness9/internal/subagent/runner.go` 的隔离注册表、`denyTaskHook` 防裸递归、融合 `GuardrailHook` 与 `skills` 渐进披露）；
5. 注册 `/api/v1/swarm/teams*` 路由并完成单测。

---

## 5. 验收门

- [ ] `make migrate up/down/up` 幂等通过；
- [ ] `go test -race ./internal/swarm/...` 全绿（含战队发布校验、`LocalInvoker` 隔离执行与禁递归保护）；
- [ ] 遵守依赖方向验证：`agent` 与 `workflow` 均不 import `swarm`；
- [ ] 可提交节点：`feat(swarm): 00027 群智战队 CRUD 与位置透明 AgentInvoker/LocalInvoker`。
