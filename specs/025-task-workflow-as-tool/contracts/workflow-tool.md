# 任务工具的调用与绑定契约

[分篇 §3](../../../docs/changelog/swarm-phase1/impl_spec_05_task_workflow_as_tool.md#L31-L47) · [一期 API §2.1](../../../docs/changelog/swarm-phase1/api_contract.md#L61-L90) · [已确认调整](../spec.md#L7-L12)

## Agent 管理

沿用 `/api/v1/agents` 的 POST、`/api/v1/agents/{id}` 的 GET、PUT、DELETE。没有新增路由。写入增量字段为 `WorkflowToolIDs []uint64`，JSON `workflow_tool_ids`，绑定规则 `omitempty,max=32,dive,gt=0`，服务内直调也检查数量、非零及重复。示例仅展示与本篇相关字段。

```json
{"workflow_id":12,"workflow_tool_ids":[21,22]}
```

详情对应字段如下，未绑定时管道为 `null`，工具为 `[]`。不暴露别名写入参数。

```json
{"workflow_id":"12","workflow_tool_ids":["21","22"]}
```

| 情况 | 结果 |
|---|---|
| 管道非 chat、工具非 task、非法或重复 ID | 400 `VALIDATION_FAILED` |
| 预检找不到工作流或关联写入时目标消失 | 404 `WORKFLOW_NOT_FOUND` |
| 删除被管道或工具引用的工作流 | 409 `WORKFLOW_IN_USE` |
| 更新时缺省、null 或空数组 | 清空对应工具绑定，成功后详情返回空数组 |

## 模块边界

- `workflow/api.WorkflowService` 增加 `ToolSourceFor(workflowIDs []uint64) tool.Source`，原 `Execute` 签名不变。`ExecuteWorkflowReq.TriggerSource` 为可选内部 string，使用 `json:"-"`，外部执行请求不得覆盖。留空保留 console/chat 推断，显式 tool 必须通过实时 task、published 检查，禁止 Trial 放行。
- `agent/service.WorkflowTypeChecker` 提供 `GetWorkflowType(ctx context.Context, id uint64) (string, error)`。组合根适配 `workflowSvc.Get`，翻译缺失为 `agentapi.ErrWorkflowNotFound`，其余故障保留错误链。
- `agent/service.WorkflowToolSourceFactory` 只需 `ToolSourceFor([]uint64) tool.Source`。组合根一次性注入。Agent 侧在构建来源时按专家读取绑定，取请求清单与该专家绑定的交集，构造当前轮别名映射。组合根向 Chat 注入同一解析逻辑，参数限 ctx、专家 ID、工作流 ID 集合，返回 `tool.Source` 与错误。禁止 Chat 自行读取绑定表。
- Chat 的技能解析仅返回格式化目录、`tool.Source` 和错误。护栏构造器接收权限组、专家、会话和用户消息标识，返回 `tool.ToolHook`。由 app 适配具体 API。保留原有构造调用兼容性。

## 工具清单与执行

- 默认 `wf__21`，绑定别名 `inspect` 时只公开 `wf__inspect`。名称按供应商允许字符和 64 字符上限校验，歧义或非法名称阻止该清单建立。内部转回原名执行后将 `ToolResult.Name` 恢复为公开名，保留 `CallID`。未注册名不得直接解析为 ID。描述取 description，空则取 name。
- 非空 schema 以 object 为根，`properties` 保留每个字段的 type、description，按声明提取 required 名。只接收对象，保持数值、布尔类型，序列化一次传入 Input，沿用 Execute 的 optional 默认补齐。空 schema 明确使用以下工具定义。

```json
{"type":"object","properties":{"input":{"type":"string"}},"required":["input"]}
```

- 空 schema 的 `{"input":"机房 A"}` 只传原文 `机房 A`，缺字段、null 或非字符串失败。发布状态变化、未知名、错误参数、深度超限或执行失败返回 `IsError=true`，保留调用锚点并限制错误长度，不回传底层凭据或 SQL。成功返回工作流终稿。
- `wf__` 保留完整前后置护栏，跳过只读结果缓存读写。成功落盘后由现有 Hook 添加证据头，`source_type=workflow_tool`。拒绝按既有规则记拦截证据，待审批零执行，试跑和对话提示需要审批，不新增恢复协议。未持久化成功时不生成可引用的证据头。
