# 一期群智运维平台递延事项清单（swarm-phase1 / deferred_items）

> 性质：**锁方向、缓实现清单**——避免一期范围膨胀，所有递延项已预留架构接缝，后续纯增量演进。

## 1. 多租户强隔离（`tenant_id` + 每租户 DEK 信封加密）
- **决策（2026-12-11 用户确认）**：一期保持单租户企业内部私有化部署（沿用 `synapse-os-all` 最简登录）。
- **未来触发**：若进入商业多租户 SaaS 售卖阶段，参考 `/Users/gaorenjie/Documents/Coding/aiops-workspace/synapse-os/synapse-server/internal/core/{tenant,crypto}` 补齐 `company_id` 隔离。

## 2. 专家级长期案例记忆自动蒸馏（Episodic Memory）
- **一期现状**：共享黑板聚焦**单次故障 Run 内的短期协同认知**；历史案例检索暂用现有 `internal/rag`（PG17 pgvector）挂载“历史故障案例库”。
- **二期规划**：在 `swarm_runs` 结案并经人工验收通过后，自动提取 `(症状, 证据链摘要, 根因, 修复方案)` 写入专家专属案例向量库（参考 `harness9/internal/ltm/{extractor,store}.go`）。

## 3. 资产包一键导入/导出（Bundle Import/Export）
- **参考**：`pml-langgraph-agent/app/services/bundle.py` 与 `agent-web/src/views/bundle/BundleImportExport.vue`。
- **规划**：一期聚焦运行与协同闭环；二期按需补齐将整套“网络排障战队（Team + 专家 + Skills + 护栏规则 + Task Workflow）”打包为 JSON/YAML 跨环境迁移。

## 4. 离线群智评测框架（Swarm Eval Suite）
- **参考**：`harness9/internal/evals/` 与 `pml-langgraph-agent/evals/`。
- **规划**：基于一期沉淀的 `swarm_trace_events` 与 `tool_evidences`，二期构建故障回放数据集自动评估“根因命中率 / 证据引用准确率 / 护栏拦截率”。

## 5. 无网代码分析沙箱工具与 Workflow 高阶节点
- 已拆入 [docs/changelog/workflow-alignment/](../workflow-alignment/) 独立闭环。
