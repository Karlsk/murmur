# Swarm Phase 1 实现 spec 04：安全护栏网关（`internal/guardrail`）、只读锁与全局 `Evidence` 落盘

> **状态**：待实施 ｜ **端**：后端 ｜ **预估**：2 人天  
> **上位契约**：[db_model.md](./db_model.md)（`00025`）、[api_contract.md](./api_contract.md)（§1.3 / §2.2）、[swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)（ADR-03）  
> **前置依赖**：spec 01、spec 03  
> **迁移**：`migrations/00025_guardrail_evidence_schema.sql`

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| 危险命令参数检测 + 规则权限 Hook | `/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/hooks/danger_hook.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/permission/hook.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/permission/rules.go` | **直接搬迁规则引擎思想**：将硬编码的 `bash` 危险子串升级为可配置的 `(tool_pattern, risk_level, arg_regex, action)` 规则链 + 内置网络运维高危默认模板（`undo`/`reset bgp`/`reboot`/`shutdown`/`delete`/`format`） |
| 权限组模型与审批映射 | `/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/app/models/agent_assets.py`（`PermissionGroup`）<br>`/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/app/services/agents/assembly.py`（`resolve_interrupt_on`） | 参考权限组生命周期与 CRUD |
| 只读护栏与 15s 幂等缓存设计 | `/Users/gaorenjie/Documents/Coding/aiops-workspace/synapse-os/docs/Design/03_SuperAgent动态规划Re-plan与MCP安全护栏网关详细设计.md`（§3） | 参考 `STRICT_READ_ONLY` 硬拦截、`L0/L1/L2` 风险分级与只读工具短时缓存 |
| 权限组安全红线与 Redis 故障降级实践 | `/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/docs/security-risks.md`<br>`/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/docs/valkey-degradation-plan.md`<br>`/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/app/core/mcp_client.py` | **直接吸收 P0 实战教训**：P0-01 MCP stdio 运行时二次校验、P0-04 权限组缺失 Fail-Closed 拒绝降级 + `*` 全路径覆盖、Redis 故障短超时自动降级；`mcp_client.py` 作后期 MCP 会话池加固参考 |
| SSRF 出口防护与子进程组安全参考 | `/Users/gaorenjie/Documents/Coding/aiops-workspace/synapse-os/synapse-server/internal/core/egress/guard.go`<br>`/Users/gaorenjie/Documents/Coding/aiops-workspace/synapse-os/synapse-server/internal/runtime/launcher/` | 可选复用于外链/HTTP MCP 出口校验及 `stdio` 子进程 `Setpgid: true` 安全清理 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 迁移 SQL（逐字取自 `db_model.md` §2.3） | `migrations/00025_guardrail_evidence_schema.sql` |
| 2 | `guardrail/api` 契约（`GuardrailService`、`EvidenceService`、哨兵错误 `ErrGuardrailBlocked`/`ErrPermissionGroupInUse`/`ErrEvidenceNotFound`） | `internal/guardrail/api/{api,schema,errors}.go` |
| 3 | `guardrail/service` 规则评估引擎 + `BuildToolHook(scope)`（实现 spec 01 的 `tool.ToolHook`）+ Redis 15s 只读幂等缓存 + `Evidence` 自动落盘 | `internal/guardrail/service/{model,service,evaluator,hook,evidence}.go` |
| 4 | `guardrail/store`（GORM CRUD + 证据读写与按 `run_id` 批量验证存在性） | `internal/guardrail/store/store.go` |
| 5 | `guardrail/handler`（权限组 CRUD、干跑测试 `/evaluate`、证据查询 `/evidences/{evidenceId}`）+ 组合根接线 | `internal/guardrail/handler/handler.go`<br>`internal/app/server.go` |

---

## 3. 冻结契约

### 3.1 护栏评估优先级（`BeforeExecute` 确定性顺序）
当任意 Agent 或 Swarm 专家调用工具 `(toolName, args)` 时，按以下 4 步硬门禁串行评估：
1. **安全模式与缺失组 Fail-Closed 硬锁**：
   - 若 Agent 显式配置了 `permission_group_id` 但运行时加载缺失，**立即返回 `HookDeny` 拒绝执行并记 ERROR**（严禁静默降级为无审批放行——规避 `pml` P0-04）；
   - 若当前会话处于 `STRICT_READ_ONLY`，任何未明确标注为 `L0_READ_ONLY` 的工具或命中非只读规则直接返回 `HookDeny("STRICT_READ_ONLY 模式下禁止非只读工具")`；
   - `*` 通配与严格审批策略必须统一覆盖主控、所有专家的 MCP 工具及 `task` 型 Workflow 虚拟工具，无一例外；
2. **规则按 `priority ASC` 首条命中（MCP 逻辑名与派生名双匹配）**：由于本仓既有 `internal/mcp/service/toolsource.go` 冻结的 LLM 调用名为 `s{serverID}__{toolName}`（如 `s1__display_bgp_peer`），评估器必须对同一调用同时尝试匹配 **逻辑名 `<server_name>__<raw_tool_name>` / 裸 `<raw_tool_name>`** 与 **运行时派生名 `s{serverID}__{toolName}` / `wf__<slug>`**（支持 `*` 通配），且满足（`arg_regex == ""` 或 `regexp.Match(arg_regex, canonicalArgsJSON)`）→ 返回规则指定的 `allow | ask | deny`；
3. **内置运维防呆兜底 + MCP `stdio` 运行时二次校验**：即使未配自定义规则，默认拦截常见毁灭性参数模式；同时在 `internal/mcp` 真正拉起 `stdio` 子进程前二次执行命令白名单校验（规避 `pml` P0-01 绕过注册校验漏洞）；
4. **审批放行令牌**：若 `ctx` 中携带已批准的 `ApprovedCallID`（由 HITL 恢复流程注入），对应那次工具调用跳过 `HookAsk` 放行一次。

### 3.2 只读幂等缓存（带 Redis 故障降级）与自动证据化（`AfterExecute`）
- **Redis 15s 只读缓存 + 200ms 短超时降级**：对经规则显式标注为 `L0_READ_ONLY` 且 `Allow` 的非工作流工具调用（`wf__` 虚拟工具按 spec 05 D2 跳过只读结果缓存以防跨专家同别名串结果或绕过发布状态校验，仍完整保留权限/审批/Evidence 链路），按 `hify:guardrail:ro:<sha256(toolName+canonicalArgs)>` 查 Redis（读写超时 ≤ 200ms）；命中则直接返回缓存输出；**Redis 不可用或超时时自动 Fail-Open 直通底层工具并记 WARN 指标，绝不因缓存故障导致应急排障 500**；
- **自动颁发 `evidence_id`**：每次工具执行完（无论成功或报错），同步（脱钩取消 ctx）落盘 `tool_evidences` 生成 `ev_<ulid>`，计算 `raw_sha256`，并将返回给 LLM 的 `ToolResult.Content` 前置统一头部：
  ```text
  [evidence_id: ev_01JXYZ... | tool: s1__display_bgp_peer | collected_at: 2026-12-11T06:00:00Z]
  <截断后的工具输出>
  ```
- **证据引用强校验 API（供 spec 08 结案前调用）**：
  ```go
  ValidateCitations(ctx context.Context, runID uint64, evidenceIDs []string) (missing []string, err error)
  ```

---

## 4. 任务清单与实施顺序

1. 落盘 `00025_guardrail_evidence_schema.sql` 并验证 `up -> down -> up`；
2. 实现 `guardrail/api` 契约与正则编译保存期校验（非法 regex 保存即 400 拒）；
3. 实现 `evaluator.go`（规则匹配 + 内置运维高危模式 + 干跑 `/evaluate`）；
4. 实现 `hook.go`（实现 `tool.ToolHook`：前置拦截 + 15s 只读缓存 + 后置 `Evidence` 落盘与头部注入）；
5. 将 `GuardrailHook` 接入 spec 03 的单专家试跑路径，编写全量表驱动单测（覆盖 `STRICT_READ_ONLY`、正则拦截、`Ask` 触发、缓存命中、`evidence_id` 防伪校验）。

---

## 5. 验收门

- [ ] `make migrate up/down/up` 幂等通过；
- [ ] `go test -race ./internal/guardrail/...` 全绿（100% 覆盖 `STRICT_READ_ONLY`、`arg_regex` 阻断、Redis 15s 只读缓存、Evidence 落盘与 `ValidateCitations`）；
- [ ] `/api/v1/permission-groups/{id}/evaluate` 干跑返回精确命中规则与决策；
- [ ] 可提交节点：`feat(guardrail): 00025 权限组、参数级安全护栏、只读缓存与全局 Evidence 机制`。
