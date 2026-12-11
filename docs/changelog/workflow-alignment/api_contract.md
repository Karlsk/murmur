# Workflow 对齐与沙箱工具接口契约（workflow-alignment / api_contract）

> 状态：**契约定稿，待后期闭环实施**（2026-12-11）；前置数据模型见 [db_model.md](./db_model.md)；承接既有 [docs/changelog/workflow/api_contract.md](../workflow/api_contract.md) 纯增量扩展。

---

## 1. 新增节点密封 `NodeConfig` 契约（`internal/workflow/api`）

### 1.1 `TransformConfig`（确定性数据提取/转换，替代重型 Python 节点）
```go
type TransformOp struct {
    TargetKey string            `json:"target_key" binding:"required,max=64"`
    Kind      string            `json:"kind" binding:"required,oneof=jsonpath regex_extract map_lookup template"`
    SourceRef string            `json:"source_ref" binding:"required"` // 如 "{{get_token}}" 或 "{{pe_info.content.0}}"
    Expr      string            `json:"expr,omitempty"`                // jsonpath 表达式 / 正则 / 模板
    Mapping   map[string]string `json:"mapping,omitempty"`             // map_lookup 查表字典（如厂商命令映射）
    Default   string            `json:"default,omitempty"`
}

type TransformConfig struct {
    Ops []TransformOp `json:"ops" binding:"required,min=1,max=32,dive"`
}
```
输出：将全部 `target_key` 组装为 JSON 对象写入变量池（支持 `{{node.target_key}}` 一级下钻）。

### 1.2 `ForeachConfig`（受控批处理循环，覆盖 SDN 批量告警巡检）
```go
type ForeachConfig struct {
    ItemsRef      string            `json:"items_ref" binding:"required"` // 指向 JSON 数组（如 "{{get_alerts.data}}"）
    WorkflowID    uint64            `json:"workflow_id,string" binding:"required,gt=0"` // 被循环调用的 task 型子工作流
    InputMapping  map[string]string `json:"input_mapping,omitempty"`      // 支持 {{item}} / {{item.field}} / {{index}}
    MaxIterations int               `json:"max_iterations,omitempty"`     // 1..100，默认 20（硬防无限循环）
    MaxParallel   int               `json:"max_parallel,omitempty"`       // 1..8，默认 1（串行）；>1 时 errgroup 并发
    OnItemError   string            `json:"on_item_error,omitempty"`      // fail_fast(默认) | continue_collect
}
```
输出：JSON 数组 `{"items": [...], "succeeded": N, "failed": M}`。

### 1.3 `ParallelConfig`（并行扇出/扇入）
```go
type ParallelBranch struct {
    BranchKey    string            `json:"branch_key" binding:"required,max=64"`
    WorkflowID   uint64            `json:"workflow_id,string" binding:"required,gt=0"` // task 型子工作流
    InputMapping map[string]string `json:"input_mapping,omitempty"`
}

type ParallelConfig struct {
    Branches []ParallelBranch `json:"branches" binding:"required,min=2,max=8,dive"`
    FailMode string           `json:"fail_mode,omitempty"` // fail_fast(默认) | collect_all
}
```
输出：JSON 对象 `{"<branch_key>": <branch_output_or_error>, ...}`。

---

## 2. 新增 HTTP 路由（HITL 审批恢复）

| 方法 | 路径 | 语义 | 成功码 |
|---|---|---|---|
| GET | `/api/v1/workflows/approvals` | 查询待审批的工作流节点列表（`status=pending`） | 200 |
| POST | `/api/v1/workflows/{id}/runs/{runId}/resume` | 提交审批结论（`decision: approve | reject`, `comment`）并从 Checkpoint 恢复执行剩余图 | 200 |

```go
type ResumeWorkflowRunReq struct {
    ApprovalID uint64 `json:"approval_id" binding:"required,gt=0"`
    Decision   string `json:"decision" binding:"required,oneof=approve reject"`
    Comment    string `json:"comment" binding:"omitempty,max=1000"`
}
```

---

## 3. 独立无网代码分析沙箱 Tool 契约（`sandbox_analyze`）

作为 `platform/tool.Source` 的可选工具注册（默认关闭，仅通过 `agent` 显式授权）：

```json
{
  "name": "sandbox_analyze",
  "description": "在完全断网的只读隔离容器内执行 Python/Shell 分析脚本，用于统计大日志、大路由表或大配置 Diff。待分析数据通过 evidence_ids 挂载至 /work/evidences/<evidence_id>.txt（只读）。",
  "input_schema": {
    "type": "object",
    "properties": {
      "language": { "type": "string", "enum": ["python", "shell"] },
      "script": { "type": "string", "maxLength": 16384 },
      "evidence_ids": { "type": "array", "items": { "type": "string" }, "maxItems": 10 },
      "timeout_sec": { "type": "integer", "minimum": 1, "maximum": 30 }
    },
    "required": ["language", "script"]
  }
}
```
> 安全硬约束：`--network=none`、`--read-only`、`--cap-drop=ALL`、`--pids-limit=64`、`--memory=512m`、`--cpus=1.0`、仅只读挂载 `/work/evidences/`、非 root UID 运行、输出自动生成新 `evidence_id`。
