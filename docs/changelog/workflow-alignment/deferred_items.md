# Workflow 对齐递延与既有清单勾销对照（workflow-alignment / deferred_items）

> 本清单对照既有 [docs/changelog/workflow/deferred_items.md](../workflow/deferred_items.md)，明确哪些项在一期/本专题闭环，哪些项继续递延。

## 1. 既有遗留项闭环对照表

| 原 `workflow/deferred_items.md` 编号 | 事项 | 归属与状态 |
|---|---|---|
| `#3` 工具形态（task 型虚拟工具 Option 2） | `task` 型 Workflow 注册为虚拟工具 | **提前至一期关闭**：见 [swarm-phase1/impl_spec_05_task_workflow_as_tool.md](../swarm-phase1/impl_spec_05_task_workflow_as_tool.md) |
| `#4` Agent 绑定按类型把关 | 管道仅 `chat` 型 / 工具仅 `task` 型 | **提前至一期关闭**：随 `swarm-phase1` spec 05 同步收紧 |
| `#8` 异步执行 / 挂起恢复 | 长流程与审批断点 | **本专题关闭**：见 [impl_spec_04_workflow_hitl_checkpoint.md](./impl_spec_04_workflow_hitl_checkpoint.md) |
| `#9` builtin 工具机制 | 非 MCP 来源的内置工具 | **一期 + 本专题关闭**：`use_skill`（一期）、黑板原语（一期）、`sandbox_analyze`（本专题）均经 `platform/tool.Source` 统一接入 |

## 2. 继续递延项（不在本专题实现）

1. **图内任意环（Arbitrary Cyclic Graph）**：
   - 维持 DAG + 受控 `foreach` 容器节点（避免任意回边导致保存期无法静态分析与死循环失控）；动态多轮推理与自组织回环统一归 `internal/swarm` 引擎负责，职责不重叠。
2. **自定义外部脚本容器镜像仓库管理**：
   - `sandbox_analyze` 先固定使用单一精简预置运维分析镜像（`python:3.12-alpine` + `jq` + 常用文本/网络解析库），暂不做用户上传自定义镜像。
3. **跨节点实时 SSE 逐节点推流（原 `#2`）**：
   - 当 Workflow 作为 `task` 工具被 Swarm 专家调用时，外层 Swarm SSE 已具备 `tool_call`/`tool_result` 实时态；工作流自身单节点实时推流维持按需触发。
