# Implementation Plan — 专家任务工具

**Branch** `025-task-workflow-as-tool` · **Date** 2026-12-16 · [需求](spec.md) · [分篇](../../docs/changelog/swarm-phase1/impl_spec_05_task_workflow_as_tool.md)

## Summary

按分篇 §2 四项交付和 §4 顺序推进。先在隔离库验证 00026，再实现 Workflow 来源、Agent 绑定，最后接线试跑与普通对话。§3 冻结契约按用户六项补充及已确认 D1、D2 执行。每项先写失败测试，最小实现通过再重构，禁止跳过断言。当前为设计阶段。

## Technical Context

Go 1.26 + Gin + GORM（pgx 驱动，唯一冲突 23505 / FK 23503 经 *pgconn.PgError 判定与分发）。迁移走 goose SQL 只增不改（动手前先 make migrate-status 确认下一号为 00026）。禁 AutoMigrate。

- 目标为单机 Docker Compose 后端，PG17 + pgvector、Redis 7、现有 `platform/tool`、`reactloop`、`llm`。无新三方库和配置。
- 20–50 人、3–5 QPS，最多 32 个任务绑定。任务定义按本轮一次加载，优先一次显式列批查工作流元数据，映射恢复输入顺序，不逐项加载整图。实际调用按原执行器实时读图。
- 同包单测用 sqlmock、httptest、stub，零真实外部服务。真实迁移仅在独立 PG17 验证。每项完结须全仓 build、vet、race 通过，验收时相关业务包分别 ≥80%。

## Constitution Check

| 宪章条款 | 设计前约束 | 设计后核对 |
|---|---|---|
| I 简洁 | 复用现有循环 | 无新引擎、服务或路由 |
| II 四层 DAG | 只经下游 api 与组合根适配 | Agent 不引 Workflow，Chat 不引 Skills、Guardrail，Store 只读写本域 |
| III LLM | 统一入口 | 复用 llm 和 reactloop，工具不新增重试与 SDK |
| IV SSE | 断连传播、流后报错走事件 | 不改 SSE 事件格式、管道优先级，保留两种模式 |
| V PG | 增量迁移、短事务、无软删 | 复合键遵循既有关联表例外，D1 处理存量表索引，预检在事务外 |
| VI 成本与审计 | 复用预算和日志 | 保留 executions、试跑轨迹、运行记录、护栏证据，D2 限定缓存例外 |
| VII 契约与安全 | `respond`、既有错误码、无凭据 | 字符串响应 ID、空数组、内部触发来源、权限失败关闭 |

设计前后七项均通过。运行时证据以实施后的实测为准。

## Project Structure

### Documentation (this feature)

[研究记录](research.md) · [数据模型](data-model.md) · [接口契约](contracts/workflow-tool.md) · [复验指南](quickstart.md) · [质量清单](checklists/requirements.md) · [任务](tasks.md)

### Source Code (repository root)

| §2 | 文件 | 设计及测试边界 |
|---|---|---|
| 1 | `migrations/00026_agent_workflow_tools.sql` | D1、全列注释、来源 CHECK、局部索引、失败重试与回滚保护 |
| 2 | `internal/workflow/api/{api,schema}.go`、`internal/workflow/service/{service,execute,toolsource}.go`、`internal/workflow/store/store.go` | 增加工具工厂、内部 TriggerSource、批量定义查询、实时状态检查、私有 ctx 深度。同步 `internal/workflow/handler/handler_test.go` 等接口替身 |
| 3 | `internal/agent/api/schema.go`、`internal/agent/service/{model,service,toolsource}.go`、`internal/agent/store/store.go`、`internal/agent/handler/handler_test.go` | ID 校验及事务同步、类型适配、别名映射、FK 和缓存。复用既有 handler 的 400/404，Workflow 409 增加真实约束名回归 |
| 4 | `internal/agent/service/testrunner.go`、`internal/chat/service/{service,tools,turn}.go`、`internal/app/server.go`、`internal/guardrail/service/hook.go` | D2、试跑及普通 Chat 单 Registry、Skill 目录、每轮 Hook、证据归属、RAG → Workflow → Agent → Chat。保留工作流来源供后续 Swarm 使用 |

### 关键执行顺序

1. `Execute` 从私有 ctx 值恢复 `ec.depth`，缺省 0。共享 `walk` 将当前深度写回子上下文，`executeChild` 只沿用原有一次加一。`Invoke` 在加载和执行前检查当前深度加一是否超过 `maxNestLevel=2`，通过后将新深度传给 `Execute`。不改变同级调用共享的父上下文，不脱钩取消。用可注入测试来源把 ReAct 调用重入同一工作流，验证实际阻断。
2. 工具触发固定 `TriggerSource="tool"`，优先于会话推断。`Execute` 只在工具路径强制 task、published，保持手动 trial、子流 workflow 与原 chat 语义。写入和输出由现有执行器负责。
3. Agent 类型预检与来源工厂按[契约](contracts/workflow-tool.md)分离。用 Agent 域的共享解析函数对专家绑定取交集并包装别名，组合根构造后注入 Chat，无需让 Chat 依赖 Agent 的实现。事务保留交集行，按新外键翻译 23503。`cacheKeyDetail` 改为 `detail:v3:%d`，提交后删除，回滚不删。禁止从旧键回填。
4. Chat 仅当四组 ID 都为空才走空工具路径。解析 MCP 单项与整服并集、Workflow 与 Skill，一轮只构建一个 Registry，保留 `llm.ValidateTools` 和现有失败降级。技能目录只随可用技能工具加入原系统提示，保留 RAG。Guardrail 每轮用真实专家、权限组、会话、用户消息构建。缺失策略不得无护栏执行。处理 `WaitingApproval` 时不执行、不伪造成功。试跑沿用独立 Trace。后续 spec 14 的终答关联查询不在本篇。

### 参考代码吸收与剥离

- **直接复用** [执行器](../../internal/workflow/service/execute.go) 与 [SchemaField](../../internal/workflow/api/schema.go#L328-L369)，沿用超时、默认填充、实时发布检查与运行记录。参考 [MCP 来源](../../internal/mcp/service/toolsource.go) 转写惰性加载互斥、失败可重试、绑定路由和截断边界。
- **仅借鉴设计** [Option 2](../../docs/tools/workflow-task-tool-memo.md) 采用一任务一工具，命名按本篇 §3.1 选择稳定数字 ID 与绑定别名。
- **剥离** 不引入通用 run_task、MCP 传输和发现、第三方 SDK、全局定义缓存、新图节点配置、额外审批协议或跨域 JOIN。

## Complexity Tracking

无新增架构层或依赖。D1 的非事务索引是 PG 约束，需用真实 PG 验证重试。D2 只对 `wf__` 隔离结果缓存，避免变更通用键格式。实施后同步上位数据库文档、spec 04 缓存例外、spec 05 变更记录、Workflow 递延项、工程数据模型及 CLAUDE/AGENTS 索引和错误码说明。
