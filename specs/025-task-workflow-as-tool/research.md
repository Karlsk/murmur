# 基线调查与决策

2026-12-16 · 主线 `c79afe8` · [规格与澄清](spec.md) · [原始交付范围](../../docs/changelog/swarm-phase1/impl_spec_05_task_workflow_as_tool.md)

## 基线证据

- `main` 工作区干净，spec 03、04 四层实现、MCP 并集、技能解析与护栏 Hook 均在。Go 全仓 build、vet、race 已通过，当前未实施 00026。
- 默认开发库 `localhost:5433` 连接被拒。使用本地镜像新建仅绑定回环地址的隔离 PG17，`make migrate-up` 与 `make migrate-status` 实测 1–25 全部 applied，验证后销毁。未向已有 Compose 库写入。实施前重建该隔离基线。
- 核实项目现有 Gin、GORM、pgx v5、goose v3.27.3、sqlmock。无需新增依赖。已实读 spec §1 全部四份本仓参考，另做只读四层核查。

## 决策及替代方案

| 主题 | 事实与取舍 | 采用方案 |
|---|---|---|
| D1 迁移 | [冻结 DDL](../../docs/changelog/swarm-phase1/db_model.md#L217-L251) 的普通索引会阻塞已有运行表写入。[仓规](../../CLAUDE.md#L930-L935) 要求并发添加索引。goose 默认开事务，`IF NOT EXISTS` 还可能误认失败后留下的无效索引 | 用户已确认在同一 00026 关闭 goose 外层事务，独立并发建运行表局部索引。新表和约束变更保持原子性。详见[重试设计](data-model.md) |
| D2 别名 | [绑定表](../../docs/changelog/swarm-phase1/db_model.md#L221-L228) 别名属于专家与任务的组合，只有任务 ID 无法区分。删后重插会清除别名 | 用户确认由 Agent 侧按绑定包装工具名，保留未解绑行。对外仍只收 ID，无编辑别名入口。重名阻止路由建立 |
| D2 缓存 | [只读缓存键](../../internal/guardrail/service/hook.go#L282-L285) 只含调用名与参数，[命中路径](../../internal/platform/reactloop/loop.go#L418-L450) 跳过执行，两个专家同名工具可串用结果 | 用户确认仅对 `wf__` 禁止结果缓存读写。保留前置策略和后置 Evidence。无需修改键格式或扩大其他工具的缓存范围 |
| 发布与授权 | [Option 2](../../docs/tools/workflow-task-tool-memo.md) 按工作流授权。统一 `run_task` 会暴露未授权目标。`Get` 可读详情缓存，正式执行直读实时图 | 定义按绑定过滤。调用只走本轮映射，执行快照复查 `published && task`。预检只校验类型和存在性，实际运行不接受试运行豁免 |
| 输入与来源 | [字段契约](../../internal/workflow/api/schema.go#L328-L369) 有可选默认值。[执行器](../../internal/workflow/service/execute.go#L106-L143) 已补默认，触发来源仅从会话推断 | 声明字段时传对象文本，无声明时只传解包后的字符串。显式内部 `tool` 优先于会话推断，旧调用保持原状 |
| 深度 | [普通子图](../../internal/workflow/service/execute.go#L329-L373) 递增本地深度，重新进入顶层会归零。[图内 ReAct](../../internal/workflow/service/executor.go#L403-L407) 目前只装配 MCP | `walk` 向下传当前深度，工具和普通子流各自加一。用测试源模拟回调到自身，复用真实执行和 ReAct 路径，不增加图节点字段 |
| 接线 | [组合根](../../internal/app/server.go#L153-L212) 当前先构建 Agent。[普通对话](../../internal/chat/service/turn.go#L90-L124) 先分流管道，仅从 ToolIDs 加载工具，默认没有运行期护栏 | RAG → Workflow → Agent → Chat。沿用 [ADR-10 末段](../../docs/design/swarm-architecture-adr.md#L177-L178) 和仓规禁止反向依赖。Chat 经组合根适配 Skill 和护栏，保留固定管道优先 |
| 删除与失败 | [删除逻辑](../../internal/workflow/service/service.go#L772-L786) 已将删除时 23503 翻译为 `WORKFLOW_IN_USE`。现有测试仅覆盖旧管道外键 | 增加新约束名回归，沿用既有 409。Agent 写入时检查器缺失目标与关联表 23503 都映射本域 404，不误报模型不存在 |

## 参考边界

复用 [MCP 来源](../../internal/mcp/service/toolsource.go) 的互斥惰性加载、成功才缓存清单、按名路由和有界错误文本，转写[并发与重试用例](../../internal/mcp/service/toolsource_test.go#L87-L128)。清单缓存只在本轮存在，与 D2 禁用的执行结果缓存相互独立。工作流直接复用本仓执行器及 SchemaField，剥离 MCP 拨号、服务发现、外部 SDK 和独立循环。无外部源码依赖。
