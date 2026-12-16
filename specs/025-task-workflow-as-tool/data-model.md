# 00026 数据模型与恢复边界

以 [db_model §2.4](../../docs/changelog/swarm-phase1/db_model.md#L217-L251) 为准，实施时同步 D1 与全列中文注释。仅追加 `00026_agent_workflow_tools.sql`。

## Agent 绑定 `agent_workflow_tools`

| 列 | 类型及约束 | 用途与删除行为 |
|---|---|---|
| `agent_id` | bigint NOT NULL | 引用 agents，删除专家时 CASCADE 清理绑定 |
| `workflow_id` | bigint NOT NULL | 引用 workflows，仍绑定时 RESTRICT 保护任务 |
| `tool_alias` | text NOT NULL DEFAULT `''` | 可选调用别名，空值用工作流 ID |
| `created_at` | timestamptz NOT NULL DEFAULT now() | 首次绑定时间，保留项不重置 |

主键 `(agent_id, workflow_id)` 支持按专家读。普通索引 `idx_agent_workflow_tools_wf_id(workflow_id)` 支持反向检查。沿用纯关联表复合主键惯例，无代理主键、软删除、别名全局唯一约束。表与四列均写 COMMENT ON。

绑定前验证 ID 上限、去重、存在性和类型。Agent 更新行后同事务删除该专家集合外的绑定，空集显式按 agent_id 删除。新增 ID 批量写入，冲突目标仅限复合主键，保留行不改动。失败整笔回滚。提交后失效详情键，关联表读写只在 Agent 域。

## 运行记录与证据

`workflow_runs.trigger_source` 的约束 `workflow_runs_trigger_source_check` 由 `console/chat/workflow` 扩为 `console/chat/workflow/tool/swarm`。本篇工具写 `tool`，普通子流继续写 `workflow`，`swarm` 仅为兼容预留。`idx_workflow_runs_conv_msg` 按 `(conversation_id, message_id) WHERE conversation_id IS NOT NULL` 建立。沿用 00025 的 `tool_evidences`，不增加证据列。普通对话护栏关联本轮会话和已持久化的用户消息，试跑两项为空。群智 run_id 不填工作流运行编号。

## D1 的事务边界与重试

1. 文件使用 `-- +goose NO TRANSACTION`。并发 DDL 每条独立执行。只在执行本迁移时处理由本迁移拥有的同名局部索引，先 `DROP INDEX CONCURRENTLY IF EXISTS idx_workflow_runs_conv_msg`，再 `CREATE INDEX CONCURRENTLY`。即使上一次中断残留 INVALID 索引，重跑也会重建。正常已 applied 时 goose 不再执行。
2. 其余 Up 语句以 `StatementBegin/StatementEnd` 组合成一次原子执行，建表及新表索引支持已存在重试，CHECK 在同组内替换，补齐注释。核实 PG 实际定义与 `indisvalid`。不得清空或重建已有绑定。失败可能单独留下新局部索引，重跑按第 1 条处理。
3. Down 先以原子组恢复旧 CHECK 并删除绑定表，随后独立并发删除局部索引。若存在 `tool/swarm` 历史，旧 CHECK 必须拒绝且原子组回滚，保留原 CHECK、绑定和历史。禁止通过清理运行记录强行回退。若索引删除中断，支持再次 Down。
4. 仅在无业务数据的隔离 PG17 做 up → down → up 和中断重试。验证新外键、四列注释、两个索引、CHECK 及重复 up 无变化。含绑定的真实库回退前须另行备份和评估，正常 Down 会移除绑定表。
