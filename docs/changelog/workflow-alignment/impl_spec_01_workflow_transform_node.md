# Workflow 对齐实现 spec 01：`transform` 确定性数据提取与映射节点

> **状态**：待后期闭环实施 ｜ **端**：后端 ｜ **预估**：1.5 人天  
> **上位契约**：[db_model.md](./db_model.md)（`00033`）、[api_contract.md](./api_contract.md)（§1.1）  
> **前置依赖**：现有 `internal/workflow`（spec 01~20）  
> **迁移**：`migrations/00033_workflow_node_types_align.sql`（一次加宽 `transform`/`foreach`/`parallel` 三类 CHECK，供 spec 01~03 共用）

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| 真实运维场景（提取 Token、厂商命令映射、正则解析接口状态） | `/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/app/sdn/config/sdn_alert_inspection.yaml`（`extract_token` / `pick_vendor` / `parse_result` 节点） | 用零外部依赖、100% 确定性的 `transform` 节点直接替代这类轻量 Python 清洗节点 |
| 本仓既有密封 `NodeConfig` 与执行器 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/workflow/api/schema.go`<br>`/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/internal/workflow/service/executor.go`<br>`/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/go.mod`（已内置 `github.com/tidwall/gjson`！） | 直接复用仓内已有 `tidwall/gjson` 做零反射 JSONPath 提取，无需新增第三方依赖 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 迁移 SQL（逐字取自 `db_model.md` §2.1） | `migrations/00033_workflow_node_types_align.sql` |
| 2 | `workflow/api` 新增 `NodeTransform`、`TransformConfig`、`TransformOp` 校验（含正则合法性保存期校验、R10 变量引用扫描） | `internal/workflow/api/schema.go` |
| 3 | `workflow/service` 执行器新增 `callTransform`（支持 `jsonpath` / `regex_extract` / `map_lookup` / `template` 四类算子） | `internal/workflow/service/transform.go`<br>`internal/workflow/service/executor.go` |
| 4 | 全量表驱动单测（直接用 SDN 告警 JSON、`display ip interface brief` 回显、厂商映射字典验证） | `internal/workflow/service/transform_test.go` |

---

## 3. 冻结契约与行为语义

1. **4 类确定性算子**：
   - `jsonpath`：基于 `gjson.Get(source, expr)` 提取标量/对象/数组，缺失时回落 `default`；
   - `regex_extract`：基于 Go `regexp`（RE2 线性时间，天然免疫 ReDoS）提取首个捕获组（无捕获组取整段匹配）；
   - `map_lookup`：用 `source` 查 `mapping` 字典（如 `{"H3C":"dis ip int br","Huawei":"dis ip int br"}`），未命中取 `default`；
   - `template`：复用 `execContext.render` 拼接模板字符串。
2. **输出规范**：按声明序执行全部 `ops`（后序 op 可引用前序同节点结果），将 `map[target_key]any` 序列化为 JSON 对象输出，后续节点可直接通过 `{{transform_node.access_token}}` 一级下钻引用。

---

## 4. 验收门

- [ ] `make migrate up/down/up` 幂等通过；
- [ ] `go test -race ./internal/workflow/...` 全绿，验证 SDN `extract_token` + `pick_vendor` + `parse_result` 场景 100% 等价跑通且耗时 `< 1ms`；
- [ ] 可提交节点：`feat(workflow): 00033 节点类型加宽与 transform 确定性提取转换节点`。
