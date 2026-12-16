# Swarm Phase 1 实现 spec 05：`task` 型 Workflow 虚拟工具化（随一期落地）

> **状态**：已实施（2026-12-16，分支 `025-task-workflow-as-tool`） ｜ **端**：后端 ｜ **预估**：1.5 人天
> **上位契约**：[db_model.md](./db_model.md)（`00026`）、[swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)（ADR-08）、[workflow-task-tool-memo.md](../../tools/workflow-task-tool-memo.md)（Option 2）  
> **前置依赖**：spec 03、spec 04  
> **迁移**：`migrations/00026_agent_workflow_tools.sql`

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| Option 2 设计备忘录 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/docs/tools/workflow-task-tool-memo.md` | **直接落地**：每个已发布 `task` 型 workflow 映射为一个虚拟工具，参数 Schema 由 `input_schema` 生成 |
| 现有 Workflow 执行与 schema 校验 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/workflow/service/execute.go`<br>`/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/workflow/api/schema.go` | 直接复用 `WorkflowService.Execute` 与 `SchemaField` |
| 现有 MCP `ToolSource` 实现范式 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/mcp/service/toolsource.go` | 同构实现 `platform/tool.Source` 接口，与 MCP 共享同一条 `reactloop` 与 `guardrail` 链路 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 迁移 SQL（逐字取自 `db_model.md` §2.4：含 `agent_workflow_tools`、`workflow_runs.trigger_source` 加宽 `'tool'/'swarm'`、及 `idx_workflow_runs_conv_msg` 局部索引） | `migrations/00026_agent_workflow_tools.sql` |
| 2 | `workflow` 侧新增 `ToolSourceFor(workflowIDs)`：将已发布 `task` 型 workflow 包装为 `platform/tool.Source` | `internal/workflow/api/api.go`<br>`internal/workflow/service/toolsource.go` |
| 3 | `agent` 侧新增 `workflow_tool_ids` 绑定 CRUD 与类型把关（管道 `workflow_id` 仅允许 `chat` 型 / 工具 `workflow_tool_ids` 仅允许 `task` 型） | `internal/agent/{api,service,store}/...` |
| 4 | 组合根接线：把 Workflow 虚拟工具源统一注入 `agent` 试跑、`chat` 与后续 `swarm` | `internal/app/server.go` |

---

## 3. 冻结契约

### 3.1 虚拟工具命名与参数 Schema 映射（Option 2）
- **工具名**：若绑定行设置了 `tool_alias`，用 `wf__<tool_alias>`；否则用 `wf__<workflow_id>`（或 slug 化 `wf__<slug>_<id>`，保证全局零重名、绝不与 MCP `{server}__{tool}` 冲突）；
- **工具描述**：直接取 `workflow.description`（为空时兜底 `workflow.name`）；
- **参数 JSON Schema**：
  - 若 `workflow.input_schema` 非空：将每个 `SchemaField{name, type, required, description}` 映射为标准 JSON Schema `properties` + `required`；Invoke 校验必填与类型后以单层 JSON 对象文本传入；
  - 若 `workflow.input_schema` 为空：回退为 `{"type":"object","properties":{"input":{"type":"string"}},"required":["input"]}`；Invoke 解包 `args["input"]` 纯字符串原文传入 `ExecuteWorkflowReq.Input`（严禁双重 JSON 包裹）；
- **执行链路**：调用 `WorkflowService.Execute(ctx, ExecuteWorkflowReq{ID: wfID, Input: execInput, TriggerSource: "tool"})`：
  - 仅放行 `status == published && type == task`（停用、草稿或非 task 返回工具级 `IsError: true`，严禁 Trial 放行）；
  - 与 MCP 工具共享 spec 04 的 `GuardrailHook`，执行结果自动落盘 `tool_evidences`（`source_type = "workflow_tool"`）并颁发 `evidence_id`；按已批准 D2 决议，`wf__` 虚拟工具跳过 15s 只读结果缓存以隔离跨专家同别名与实时状态检查；
  - 工具触发的嵌套深度经私有 `ctx` 键在 `walk` / `Execute` / `toolsource.Invoke` 全程传递，受既有 `workflow` 最大深度限制（`maxNestLevel = 2`）保护（防 `workflow -> react 节点 -> workflow 工具` 无限递归）。

### 3.2 Agent 绑定类型把关（关闭 `workflow/deferred_items.md` #4）
- 通过组合根向 `agent` 注入窄接口 `WorkflowTypeChecker{GetWorkflowType(ctx, id) (string, error)}`（不违反依赖方向）：
  - `agent.workflow_id`（对话管道）：仅允许绑定 `type == "chat"` 的工作流；
  - `agent.workflow_tool_ids`（工具绑定）：仅允许绑定 `type == "task"` 的工作流；类型不符返回 `400 VALIDATION_FAILED`。

---

## 4. 任务清单与实施顺序

1. 落盘 `00026_agent_workflow_tools.sql` 并验证 `up -> down -> up`；
2. 在 `internal/workflow/service/toolsource.go` 实现 `ToolSourceFor`（Schema 生成 + 嵌套深度 ctx 传递 + 调 `Execute`）；
3. 扩展 `agent` 模块支持 `workflow_tool_ids` 事务同步与 `chat/task` 类型把关；
4. 在 `agent` 试跑与 `chat` 路径合并 MCP + Workflow + Skill 三类 `tool.Source` 进同一 `tool.Registry`；
5. 编写单测覆盖：Schema 生成、未发布/非 task 拒绝、与 Guardrail 联调生成 `evidence_id`、循环递归深度拦截。

---

## 5. 验收门

- [ ] `make migrate up/down/up` 幂等通过；
- [ ] `go test -race ./internal/workflow/... ./internal/agent/...` 全绿；
- [ ] 单专家试跑可直接调用一个已发布的 `task` 型 Workflow 工具并产出带 `evidence_id` 的结果；
- [ ] 删除已被 Agent 绑定的 `task` 型 Workflow 返回 `409 WORKFLOW_IN_USE`；
- [ ] 可提交节点：`feat(workflow): 00026 task 型 Workflow 注册为 Agent 虚拟工具并收紧类型绑定`。
