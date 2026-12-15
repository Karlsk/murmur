# Implementation Plan: 安全护栏网关（`internal/guardrail`）、只读锁与全局 `Evidence` 落盘

**Branch**: `024-mcp-guardrail-evidence` | **Date**: 2026-12-15 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/024-mcp-guardrail-evidence/spec.md` 与上位定稿文档 [impl_spec_04_mcp_guardrail_evidence.md](../../docs/changelog/swarm-phase1/impl_spec_04_mcp_guardrail_evidence.md)、[db_model.md](../../docs/changelog/swarm-phase1/db_model.md)（`00025`）、[api_contract.md](../../docs/changelog/swarm-phase1/api_contract.md)（§1.3 / §2.2）、[swarm-architecture-adr.md](../../docs/design/swarm-architecture-adr.md)（ADR-03）。

## Summary

新建完整四层业务域 `internal/guardrail/{api,service,store,handler}` 并落盘 `migrations/00025_guardrail_evidence_schema.sql`：实现权限组与参数级正则规则链的事务化 CRUD 与干跑评估 `/evaluate`；实现运行时 `GuardrailHook`（缺失组 Fail-Closed、安全模式硬锁、逻辑名/裸名/派生名双匹配、内置网络运维高危防呆、HITL `ApprovedCallID` 单次放行、Redis 15s 只读幂等缓存 + 200ms 短超时 Fail-Open 降级、`AfterExecute` 脱钩取消 ctx 自动落盘 `ev_<ulid>` 不可变证据与标准头部注入）；实现 `EvidenceService`（详情查询与 `ValidateCitations` 防伪校验）；加固 `internal/mcp` 的 `stdio` 命令白名单注册+运行时二次校验；在 `platform/tool.HookDecision` 与 `platform/reactloop` 增量支持 `CachedResult` 短路跳过底层执行；并将 `GuardrailHook` 与 `fk_agents_permission_group` 404 翻译接入 `internal/agent` 与 `internal/app/server.go`。

## Technical Context

**Language/Version**: Go 1.26 + Gin + GORM（pgx 驱动，唯一冲突 `23505` / FK `23503` 经 `*pgconn.PgError` 判定与分发）。迁移走 goose SQL 只增不改（紧接 `00024_agent_specialist_upgrade.sql`，新增 `00025_guardrail_evidence_schema.sql`）。禁 AutoMigrate。

**Primary Dependencies**: Go 标准库（含 `crypto/rand` + `crypto/sha256` 纯标准库 ULID）、`github.com/gin-gonic/gin`（仅 `handler`）、`gorm.io/gorm` + `github.com/jackc/pgx/v5/pgconn`、`github.com/redis/go-redis/v9`、下游模块 `mcp/api`、平台基建 `internal/platform/{authctx,db,errs,page,redisx,respond,schema,swarmtypes,tool}`；测试用 `testify`、`sqlmock`、`miniredis/v2`、`httptest`。零新增第三方依赖。

**Storage**: PostgreSQL 17（`00025` 新建 `permission_groups`/`guardrail_rules`/`tool_evidences` + 为 `agents` 补加 `fk_agents_permission_group`）；Redis 7（`hify:guardrail:ro:<sha256>`，15s TTL，200ms 短超时 Fail-Open）。

**Testing**: 同包 `*_test.go`，`sqlmock` + `miniredis` + `httptest` + stub 隔离，零真实 PG / Redis / 网络 / LLM；`internal/guardrail/...` 各包覆盖率 ≥80%；全仓 `-race` 零回归。

**Constraints**: `guardrail` 仅可 import `mcp/api` 与 `platform/*`（严禁 `agent`/`workflow`/`swarm`/`chat`/`skills`/`rag`/`provider`）；`agent` 允许 import `guardrail/api`；`mcp` 严禁反向 import `guardrail`。

## Constitution Check

| 宪法条款 | 判定 | 依据与说明 |
|---|---|---|
| **I. Simplicity First** | PASS | 纯标准库 ULID（~30 行，零新依赖）；复用既有 `mcpServerSvc.Get` 解析逻辑名与既有 `miniredis` / `redisx.Key` |
| **II. 模块化单体与单向依赖** | PASS | `guardrail → mcp, platform`、`agent → ..., guardrail, platform`，严格单向无环；`mcp` 的 stdio 校验收口于 `mcp/api` + `mcp/service`，零反向依赖 |
| **III. 统一 LLM 接入层** | PASS | 不触碰任何 LLM SDK |
| **IV. SSE 流式链路完整性** | PASS | 本篇全部为 JSON 同步端点与同步 `ToolHook`（200ms 缓存预算 + 脱钩取消 ctx 落盘 Evidence） |
| **V. 数据库纪律（PG17）** | PASS | `00025` 逐字对齐 `db_model.md` §2.3；`text + CHECK`；无软删；`fk_agents_permission_group ON DELETE RESTRICT`；禁 `SELECT *`；禁 GORM 数值/布尔 `default:` tag |
| **VI. 可观测与成本护栏** | PASS | 缺失权限组 Fail-Closed 记 ERROR、Redis 故障降级记 WARN、全量工具执行强制落盘不可变 `tool_evidences` |
| **VII. 统一契约与安全基线** | PASS | `respond` 信封、ID 字符串化、`[]`/`{}` 非 `null`、`hify:` Redis 前缀、`stdio` 双层白名单校验防任意命令执行 |

## 模块落位与参考代码吸收/剥离映射

### 模块落位（对照 spec 04 §2 交付物表）

| # | 交付物 | 目标路径 | 依赖红线 |
|---|---|---|---|
| 0 | （增量接缝，待 Step 5 确认）`HookDecision.CachedResult` + `reactloop` 缓存短路保留 `AfterExecute` | `internal/platform/tool/hook.go`<br>`internal/platform/reactloop/loop.go` | 纯增量字段，既有 `ToolHook` 签名零变化 |
| 1 | 冻结迁移 SQL（逐字取自 `db_model.md` §2.3） | `migrations/00025_guardrail_evidence_schema.sql` | 紧接 `00024`，只增不改既有迁移 |
| 2 | `guardrail/api` 契约（`GuardrailService`、`EvidenceService`、`HookScope`、`WithApprovedCallID`、Schema、正则校验、哨兵） | `internal/guardrail/api/{api,schema,errors}.go`<br>`internal/guardrail/api/schema_test.go` | 仅标准库 + `platform/{schema,swarmtypes,tool}` |
| 3 | `guardrail/store`（权限组与规则 CRUD、批量规则计数、证据读写与按 `run_id` 批量验证存在性） | `internal/guardrail/store/store.go`<br>`internal/guardrail/store/store_test.go` | 仅 `guardrail/service` + `platform/page` + `gorm`；禁 `SELECT *` |
| 4 | `guardrail/service`（`model`、权限组 CRUD、`evaluator` 规则/内置高危引擎、`hook` 四步硬门禁 + 15s Redis 缓存 + `AfterExecute` 证据落盘、`evidence` 查询与 `ValidateCitations`、`ulid` 生成器） | `internal/guardrail/service/{model,service,evaluator,hook,evidence,ulid}.go`<br>`internal/guardrail/service/{service,evaluator,hook,evidence}_test.go` | 仅 `guardrail/api` + `mcp/api` + `platform/*` + `go-redis` + `gorm`/`pgconn` |
| 5 | `guardrail/handler`（7 条 REST 路由）+ `mcp` stdio 二次校验 + `agent` 接线 `GuardrailHook` 与 FK 翻译 + `internal/app/server.go` 组合根装配 | `internal/guardrail/handler/{handler,handler_test}.go`<br>`internal/mcp/api/schema.go`, `internal/mcp/service/mcpclient.go`<br>`internal/agent/{service/service.go,service/testrunner.go,handler/handler.go}`<br>`internal/app/server.go` | 严守单向依赖，所有前序模块测试全绿零回归 |

### 参考代码吸收与剥离映射（三方核对结论）

1. **核心算法吸收与 Go 重写**：
   - `harness9/internal/hooks/danger_hook.go` & `permission/{hook,rules}.go` → `guardrail/service/evaluator.go`：吸收「优先级首条命中 + 通配符匹配 + 内置危险命令模式」思想，升级为支持 `tool_pattern`（`*` 通配、逻辑名/裸名/派生名双匹配）+ `arg_regex`（规范化 JSON 参数正则）+ 网络运维高危模式（`undo`/`reset bgp`/`reboot`/`shutdown`/`delete`/`format` 及破坏性 shell 模式）。
   - `pml-langgraph-agent/docs/security-risks.md`（P0-01 / P0-04）& `mcp_stdio_registry.py` → `mcp/api` + `mcp/service/mcpclient.go` + `guardrail/service/hook.go`：吸收 **P0-01**（stdio 注册+启动前双层命令白名单与 Shell 黑名单/内联执行禁止）与 **P0-04**（权限组引用 `ON DELETE RESTRICT` + 缺失组 Fail-Closed 拒绝降级 + `*` 通配覆盖全工具无例外）。
   - `pml-langgraph-agent/docs/valkey-degradation-plan.md` & `synapse-os` §3 → `guardrail/service/hook.go`：吸收 `STRICT_READ_ONLY` 硬拦截 + Redis 15s 只读缓存 200ms 短超时 Fail-Open 降级。
2. **明确剥离红线（绝不搬迁）**：
   - `harness9` 的本地磁盘 JSON 规则文件 `settingsPath` 与 TUI 阻塞审批 `ApprovalFn`；
   - `pml-langgraph-agent` 的 Python SlowAPI 限流、LangGraph 中间件、`mcp_client.py` 长连接池（spec 04 明确标注仅作后期参考）。
