# Implementation Plan: 统一一等公民 Agent 升级、专家绑定与单专家独立试跑

**Branch**: `023-agent-specialist-upgrade` | **Date**: 2026-12-14 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/023-agent-specialist-upgrade/spec.md` 与上位定稿文档 [impl_spec_03_agent_specialist_upgrade.md](../../docs/changelog/swarm-phase1/impl_spec_03_agent_specialist_upgrade.md)、[db_model.md](../../docs/changelog/swarm-phase1/db_model.md)（`00024`）、[api_contract.md](../../docs/changelog/swarm-phase1/api_contract.md)（§1.2 / §2.1）、[swarm-architecture-adr.md](../../docs/design/swarm-architecture-adr.md)（ADR-01 & §3）。

## Summary

以纯向后兼容方式升级 `internal/agent` 四层模块：前置逐字落盘 ADR §3 冻结的纯标准库类型包 `internal/platform/swarmtypes/types.go`（解除 spec 03 §3.3 对 `swarmtypes.AgentCard` 的编译前置依赖）；落盘迁移 `migrations/00024_agent_specialist_upgrade.sql`；扩展 `agent/api`（新增 `role`/`runtime_kind`/`when_to_use`/`max_rounds`/`permission_group_id`/`mcp_server_ids`/`skill_ids`/`labels`、放宽 `MaxToolBindings=64`、按 `role` 筛选列表、`GetAgentCard`/`ListAgentCards`、单专家试跑 `TestRun` 与游标分页 Trace 查询）；扩展 `agent/store` 事务内原子替换 `agent_skills` / `agent_mcp_servers` 与 `agent_test_traces` keyset 游标查询；实现 `agent/service/testrunner.go`（装配主模型 + `mcp` Server/Tool 并集 + `skills` 渐进披露与 `use_skill` + 升级版 `reactloop` 并发/压缩/停滞检测 + 预留 `toolHooks` 位 + 写 `executions` 与 `agent_test_traces`、严禁触碰会话表）；注册新 HTTP 路由并在 `internal/app/server.go` 完成组合根装配。

## Technical Context

**Language/Version**: Go 1.26 + Gin + GORM（pgx 驱动，唯一冲突 `23505` / FK `23503` 经 `*pgconn.PgError` 判定与分发）。迁移走 goose SQL 只增不改（紧接 `00023_skills_schema.sql`，新增 `00024_agent_specialist_upgrade.sql`）。禁 AutoMigrate。

**Primary Dependencies**: Go 标准库、`github.com/gin-gonic/gin`（仅 `handler`）、`gorm.io/gorm` + `github.com/jackc/pgx/v5/pgconn`（仅 `store`/`service`）、下游模块 `api`（`provider/api`、`mcp/api`、`skills/api`）、平台基建 `internal/platform/{authctx,cache,db,errs,llm,logging,page,reactloop,respond,schema,swarmtypes,tool}`；测试用 `testify`、`sqlmock`、`httptest`、`eino/schema`（test 豁免面）。零新增第三方依赖。

**Storage**: PostgreSQL 17（`00024` 升级 `agents` + 新建 `agent_skills` / `agent_mcp_servers` / `agent_test_traces`）；Redis 延续 `NameAgent` `detail:{id}` Cache-Aside 写时删 key。

**Testing**: 同包 `*_test.go`（`api/schema_test.go`、`store/store_test.go`、`service/{service,testrunner}_test.go`、`handler/handler_test.go`），`sqlmock` / `httptest` / stub + fake `llm.Streamer` 隔离，零真实 PG / Redis / 网络 / LLM；覆盖率 ≥80%；全仓 `-race` 零回归。

**Target Platform**: Linux / macOS 服务端（Docker Compose 单机 2C4G）

**Project Type**: 模块化单体业务域增量升级（`internal/agent/{api,service,store,handler}` + `internal/platform/swarmtypes` + `internal/app/server.go`）

**Performance Goals**: `List` 列表按当页批量 `GROUP BY` 计数（`tools`/`kbs`/`skills`/`mcp_servers` 均单 SQL，零 N+1）；`agent_test_traces` 列表采用 keyset 游标分页（`(created_at, id)` 倒序，禁 `OFFSET`，显式排除大列 `events`）；`TestRun` 启用 `MaxConcurrentTools: 4` 有界并发。

**Constraints**: `agent` 严禁 import `workflow`/`rag`/`chat`/`guardrail`/`swarm`；`platform/swarmtypes` 仅依赖 Go 标准库；`TestRun` 绝不写 `conversations`/`messages`；`00024` 暂不对 `permission_group_id` 查表（外键归 spec 04 `00025`）。

**Scale/Scope**: 1 份 SQL 迁移 + 1 个纯标准库平台类型包 + `internal/agent` 四层升级 + `internal/app/server.go` 装配 + 配套单测。

## Constitution Check

| 宪法条款 | 判定 | 依据与说明 |
|---|---|---|
| **I. Simplicity First** | PASS | 复用既有 `mcp.ToolSourceFor` 并集解析、既有 `skills.ResolveForAgent` 渐进披露与既有 `platform/reactloop`、`platform/logging.ExecutionStore`；`New` 用函数式 `Option` 保持旧单测零破坏 |
| **II. 模块化单体与单向依赖** | PASS | `agent → provider, mcp, skills, platform` 严格遵守 CLAUDE.md《依赖方向》（禁止 `agent → workflow`/`rag`/`chat`/`guardrail`/`swarm`）；`platform/swarmtypes` 仅标准库；`store` 只操作 `agents`/`agent_tools`/`agent_knowledge_bases`/`agent_skills`/`agent_mcp_servers`/`agent_test_traces` |
| **III. 统一 LLM 接入层** | PASS | `TestRun` 一律通过 `providerapi.ModelService.ResolveLLMConfig` → `llm.Manager.Client` → `reactloop.Run` 调用，不碰上游 SDK |
| **IV. SSE 流式链路完整性** | PASS | `POST /agents/{id}/test` 按 `api_contract.md` §1.2 为阻塞 JSON 端点（200），不引入额外 SSE 复杂度 |
| **V. 数据库纪律（PG17）** | PASS | `00024` 逐字对齐 `db_model.md` §2.2；`text + CHECK` 枚举；无软删；每个 FK 单独建索引；`agent_test_traces` 走 keyset 游标分页且禁 `SELECT *`；事务仅包 DB 写，LLM/工具调用全部在事务外 |
| **VI. 可观测与成本护栏** | PASS | `TestRun` 每轮调用记 `executions`（`ConversationID=nil`）并落盘 `agent_test_traces`（成功/失败均记） |
| **VII. 统一契约与安全基线** | PASS | `respond` 信封、ID 字符串化、`[]`/`{}` 非 `null`、`authctx` 记 `created_by`、跨 `agent_id` 查 Trace 返回 404 防越权、明文 API Key 仅在构建 `llm.Client` 瞬间存在不入日志/Trace |

## 模块落位与参考代码吸收/剥离映射

### 模块落位（对照 spec §2 交付物表）

| # | 交付物 | 目标路径 | 依赖红线 |
|---|---|---|---|
| 0 | （前置依赖顺延补齐）跨模块冻结纯类型包（ADR §3 逐字落盘，待 Step 5 确认） | `internal/platform/swarmtypes/types.go` | 仅 Go 标准库（`time`），零 `internal/` 依赖 |
| 1 | 冻结迁移 SQL（逐字取自 `db_model.md` §2.2） | `migrations/00024_agent_specialist_upgrade.sql` | 紧接 `00023`，只增不改既有迁移 |
| 2 | `agent/api` 增量扩展（新字段、`MaxToolBindings=64`、`ListAgentsReq.Role`、`GetAgentCard`/`ListAgentCards`、`TestAgentReq`/`TestAgentResult`/`TraceEventSchema`、游标 Trace 列表与详情、哨兵 `ErrTestTraceNotFound`） | `internal/agent/api/{api,schema,errors}.go`<br>`internal/agent/api/schema_test.go` | 仅标准库 + `platform/{schema,swarmtypes}`（禁 gin/gorm/业务模块） |
| 3 | `agent/store` 扩展（`selectAgent` 扩 6 列、`ListAgents` 支持 `role` 过滤、`ListAgentsByIDs`、`agent_skills` 与 `agent_mcp_servers` 读写与批量计数、`agent_test_traces` 创建/游标分页/按 `(agent_id, id)` 查询） | `internal/agent/store/store.go`<br>`internal/agent/store/store_test.go` | 仅 `agent/service` + `platform/page` + `gorm`；禁 `SELECT *` |
| 4 | `agent/service` 扩展（`model.go` 扩 `Agent` + `AgentSkill` / `AgentMCPServer` / `AgentTestTrace`；`service.go` 事务同步 4 张绑定表、按 `role` 列表、批量计数、`GetAgentCard`/`ListAgentCards`、`ListTestTraces`/`GetTestTrace`；`testrunner.go` 独立试跑与 Trace/Executions 采集、预留 `toolHooks` 位） | `internal/agent/service/{model,service,testrunner}.go`<br>`internal/agent/service/{service,testrunner}_test.go` | 仅 `agent/api` + `provider/api` + `mcp/api` + `skills/api` + `platform/*`；禁 `workflow`/`rag`/`chat`/`guardrail`/`swarm`/`gin` |
| 5 | `agent/handler` 新增 3 条试跑与 Trace 路由 + 哨兵映射 + 组合根装配 | `internal/agent/handler/handler.go`<br>`internal/agent/handler/handler_test.go`<br>`internal/app/server.go` | Handler 仅持 `agentapi.AgentService`；`server.go` 注入 `skillsSvc`/`llmManager`/`execStore` |

### 参考代码吸收与剥离映射（三方核对结论）

1. **借鉴核心算法并按本仓 Go 规范重写**：
   - `pml-langgraph-agent/app/services/agents/test_runner.py` → `internal/agent/service/testrunner.go`：吸收「单次隔离试跑（不写会话/消息）+ 成功/失败双路径落盘 Trace（落盘失败记 WARN 不掩盖主结果）+ MCP Server 整服与精细工具并集 + Skill 装配」模式；底层 100% 替换为本仓 `reactloop.Run` + `mcp.ToolSourceFor` + `skills.ResolveForAgent`。
   - `pml-langgraph-agent/app/services/agents/run_tracer.py` → `internal/agent/service/testrunner.go`：吸收按单调 `seq` 采集 `llm_call` / `tool_call` / `tool_result` 结构化事件流及字段长度截断保护（20,000 rune 上限，防巨型回显撑爆 JSONB 行）；通过 `reactloop.Hooks` 采集。
   - `harness9/internal/subagent/{definition,runner}.go` → `internal/agent/service/testrunner.go`：吸收 `max_rounds` 独立轮数预算、并发工具上限、停滞检测、上下文压缩与可注入 `ToolHooks` 链设计。
2. **明确剥离红线（绝不搬迁）**：
   - `pml-langgraph-agent` 的 Python / LangChain / LangGraph / `deepagents` / Langfuse / 临时目录 `tmp_skills_root` 磁盘物化；
   - `harness9` 的本地文件 `settingsPath`、TUI `ApprovalFn`、Docker/Seatbelt 沙箱包装。

## Project Structure

### Documentation (this feature)

```text
specs/023-agent-specialist-upgrade/
├── spec.md
├── checklists/
│   └── requirements.md
├── plan.md
├── research.md
├── data-model.md
├── contracts/
│   └── agent-specialist-api.md
├── quickstart.md
└── tasks.md
```

### Source Code (repository root)

```text
migrations/
└── 00024_agent_specialist_upgrade.sql

internal/platform/swarmtypes/
└── types.go                    # 提前逐字落盘 ADR §3 纯标准库契约

internal/agent/
├── api/
│   ├── api.go
│   ├── errors.go
│   ├── schema.go
│   └── schema_test.go
├── service/
│   ├── model.go
│   ├── service.go
│   ├── service_test.go
│   ├── testrunner.go
│   └── testrunner_test.go
├── store/
│   ├── store.go
│   └── store_test.go
└── handler/
    ├── handler.go
    └── handler_test.go

internal/app/
└── server.go
```

## Complexity Tracking

无 Constitution Check 违规项。
