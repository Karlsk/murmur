# Feature Specification: 安全护栏网关（`internal/guardrail`）、只读锁与全局 `Evidence` 落盘

**Feature Branch**: `024-mcp-guardrail-evidence`  
**Created**: 2026-12-15  
**Status**: Draft  
**Input**: `swarm-phase1 spec 04` 需求：建设平台统一安全护栏与不可变证据模块 `internal/guardrail`，包括权限组与规则链 CRUD、干跑评估 `/evaluate`、运行时 `ToolHook`（安全模式与缺失组 Fail-Closed、优先级规则双名匹配、内置运维高危防呆、MCP `stdio` 运行时命令白名单二次校验、审批放行令牌、Redis 15s 只读幂等缓存与 200ms 短超时 Fail-Open 降级、后置自动落盘不可变 `tool_evidences` 颁发 `ev_<ulid>` 并前置头部）、证据查询与防伪引用校验 `ValidateCitations`，以及将 `GuardrailHook` 与权限组外键接入 spec 03 单专家试跑路径。

---

## User Scenarios & Testing *(mandatory)*

### User Story 1 - 权限组与参数级规则链配置及干跑验证 (Priority: P1)

运维安全管理员可以在管理台创建、查看、整体更新和删除安全权限组（`permission_groups`），为每个权限组指定全局安全模式（`STRICT_READ_ONLY` / `APPROVAL_ON_WRITE` / `PERMISSIVE`）并内嵌按优先级排序的护栏规则链（`guardrail_rules`：工具匹配模式、风险级别 `L0_READ_ONLY`/`L1_LOW_WRITE`/`L2_HIGH_CHANGE`、动作 `allow`/`ask`/`deny`、参数正则 `arg_regex`、原因与启用开关）。保存时系统校验每条正则语法合法性（非法正则即时 400 拒绝），被 Agent 引用的权限组删除时由数据库外键保护返回 409；管理员还可调用 `/evaluate` 干跑接口输入任意工具名与参数，即时预演精确命中的规则与最终决策。

**Why this priority**: 权限组与规则链是所有护栏决策与人工审批门禁的声明式事实源，干跑能力可让管理员在上线前安全验证规则效果。

**Independent Test**: 可独立完成权限组 CRUD、非法正则 400 拦截、同名冲突 409、被引用删除 409、以及 `/evaluate` 对 `STRICT_READ_ONLY`、逻辑名/派生名双匹配、`arg_regex` 命中和内置运维高危模式兜底的精确干跑结果验证。

**Acceptance Scenarios**:

1. **Given** 管理员提交含有效规则链的权限组创建或更新请求，**When** 保存权限组，**Then** 主记录与规则链在同一事务内原子落库/全量替换，详情按 `priority ASC, id ASC` 返回全部规则；若任一规则的 `arg_regex` 编译失败则立即返回 400。
2. **Given** 某权限组已被 Agent 的 `permission_group_id` 引用，**When** 尝试删除该权限组，**Then** 返回 409 `PERMISSION_GROUP_IN_USE` 且不删除记录；未被引用时真删并级联清理其 `guardrail_rules`。
3. **Given** 管理员对已建权限组调用 `POST /api/v1/permission-groups/{id}/evaluate`，传入 `tool_name`（逻辑名如 `net_mcp__display_bgp_peer`、裸名 `display_bgp_peer` 或运行时派生名 `s1__display_bgp_peer`）与 `args`，**When** 评估完成，**Then** 返回精确的最终动作（`allow`/`ask`/`deny`）、风险级别、命中规则 ID（若命中规则）与拦截/放行原因。

---

### User Story 2 - 运行时安全护栏 Hook、只读幂等缓存与 MCP `stdio` 二次校验 (Priority: P1)

当单专家试跑或后续群智专家通过 `reactloop` 调用任意 MCP / Workflow 工具时，平台自动挂接 `GuardrailHook` 串行执行四步硬门禁：缺失权限组 Fail-Closed 拒绝 + `STRICT_READ_ONLY` 只读硬锁、按 `priority ASC` 逻辑名/派生名双匹配规则链、内置运维毁灭性命令兜底防呆（`undo`/`reset bgp`/`reboot`/`shutdown`/`delete`/`format` 及破坏性 shell 模式）、以及 HITL 审批一次性放行令牌；同时在 `internal/mcp` 拉起 `stdio` 子进程前二次校验命令白名单。对判定为 `L0_READ_ONLY` 且 `allow` 的工具，系统尝试读取 Redis 15s 只读幂等缓存（200ms 短超时），命中直接跳过上游工具调用，Redis 故障或超时自动 Fail-Open 直通工具并记告警。

**Why this priority**: 这是平台生产运维的头号安全防线，必须阻断误变更、权限组缺失静默降级、绕过注册校验拉起非法子进程及重复只读轮询。

**Independent Test**: 通过真实 `reactloop.Run` + `GuardrailHook` + `miniredis` / 故障 Redis 桩验证：缺失组 Fail-Closed、`STRICT_READ_ONLY` 拦截非只读工具、`arg_regex` 阻断、`ask` 触发 `WaitingApproval`、注入 `ApprovedCallID` 后单次放行、L0 只读 15s 缓存命中（工具底层调用次数为 1 而非 2）、Redis 故障自动降级直通，以及 `mcp` `stdio` 启动黑名单拦截。

**Acceptance Scenarios**:

1. **Given** Agent 绑定了已不存在的 `permission_group_id`，**When** 运行时调用任意工具，**Then** `BeforeExecute` 立即返回 `HookDeny` 并记录 ERROR 日志，绝不静默放行。
2. **Given** 会话或权限组处于 `STRICT_READ_ONLY`，**When** 模型尝试调用未明确标注为 `L0_READ_ONLY` 的工具或命中非只读规则，**Then** `BeforeExecute` 返回 `HookDeny("STRICT_READ_ONLY 模式下禁止非只读工具")`。
3. **Given** 某工具被规则判定为 `L0_READ_ONLY` 且 `allow`，**When** 15 秒内以相同工具名与规范化参数重复调用，**Then** 第二次直接命中 Redis 缓存跳过底层执行；若 Redis 不可用或超过 200ms，自动 Fail-Open 正常调用底层工具并记 WARN。
4. **Given** 库中存在 `transport=stdio` 且 `command="bash -c ..."` 的非法配置，**When** `mcp` 尝试拉起子进程，**Then** `newTransport` 二次白名单校验直接报错拒绝，不启动任何子进程。

---

### User Story 3 - 全局不可变 `Evidence` 自动落盘、头部注入与防伪引用校验 (Priority: P1)

每次工具调用结束后（无论成功、报错或缓存命中），`GuardrailHook.AfterExecute` 均使用脱钩请求取消的上下文同步持久化一条不可变 `tool_evidences` 记录，自动生成 `ev_<ulid>` 唯一标识并计算 `raw_sha256`（对超大输出做安全截断标记 `raw_truncated`），随后在回喂给 LLM 的 `ToolResult.Content` 顶部前置标准化证据头部 `[evidence_id: ev_... | tool: ... | collected_at: ...]`。运维人员和审计界面可通过 `GET /api/v1/evidences/{evidenceId}` 查阅原始证据，后续群智结案评审可通过 `ValidateCitations(ctx, runID, evidenceIDs)` 强校验结论引用的每条 `evidence_id` 确实属于当次运行且未伪造。

**Why this priority**: 不可变证据信封与 `evidence_id` 防伪校验是「结果可信闭环」与事后全链路审计的基石。

**Independent Test**: 验证工具成功/失败调用均落盘 `tool_evidences` 并产出合法 `ev_<ulid>` 与 `raw_sha256`、返回文本包含规定格式头部、`GET /api/v1/evidences/{evidenceId}` 200/404 响应正确、`ValidateCitations` 准确返回归属不匹配或不存在的伪造 `evidence_id` 列表。

**Acceptance Scenarios**:

1. **Given** 专家完成一次工具调用（成功或 `IsError=true`），**When** `AfterExecute` 执行完毕，**Then** `tool_evidences` 写入一条含 `ev_<ulid>`、`raw_sha256`、`args_json`、`raw_content` 与耗时的记录，且 `ToolResult.Content` 前置标准 `[evidence_id: ... | tool: ... | collected_at: ...]` 头部。
2. **Given** 管理员通过 `GET /api/v1/evidences/{evidenceId}` 查询已有证据，**When** 证据存在，**Then** 返回完整原始证据详情；不存在返回 404 `EVIDENCE_NOT_FOUND`。
3. **Given** 某 `run_id=10` 存在证据 `ev_A` 与 `ev_B`，而 `ev_C` 属于 `run_id=11`、`ev_FAKE` 不存在，**When** 调用 `ValidateCitations(ctx, 10, ["ev_A", "ev_C", "ev_FAKE"])`，**Then** 返回 `missing = ["ev_C", "ev_FAKE"]`。

---

### Edge Cases

- **逻辑名与派生名双匹配**：当模型调用 `s1__display_bgp_peer` 时，评估器自动构造候选名集合 `{s1__display_bgp_peer, display_bgp_peer, <server_name>__display_bgp_peer}`；只要任一候选名匹配规则的 `tool_pattern`（支持 `*` 通配，如 `*`、`s1__*`、`net_mcp__*`、`*bgp*`），即视为工具名匹配。
- **`*` 通配优先级与安全覆盖**：在 `APPROVAL_ON_WRITE` 模式下，若规则表未显式命中但工具未标注为只读（或命中 `L1`/`L2`），按规则与内置高危模式评估；若某条 `priority` 更高的 `*` 规则明确设置 `ask` 或 `deny`，则覆盖所有 MCP 工具与 `wf__*` 虚拟工具（无一例外，规避 `pml` P0-04）。
- **审批一次性放行令牌（`ApprovedCallID`）**：仅跳过对应 `call.ID` 的 `HookAsk`，绝不跳过 `STRICT_READ_ONLY` 硬锁或 `HookDeny`（显式拒绝 / 缺失组 Fail-Closed / 内置毁灭性拦截在 `STRICT_READ_ONLY` 下仍拒绝）。
- **Evidence 落盘故障不导致业务崩溃**：若 `tool_evidences` 写库瞬时失败，记录 ERROR 日志并原样返回工具输出，不 panic。
- **Agent 创建/更新引用不存在的 `permission_group_id`**：`00025` 添加 `fk_agents_permission_group` 后，`agent/service` 须识别该约束名并翻译为 `guardrailapi.ErrPermissionGroupNotFound`（404），避免误报 `MODEL_NOT_FOUND`。

---

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: 系统 MUST 通过迁移 `00025_guardrail_evidence_schema.sql` 建表 `permission_groups`、`guardrail_rules`、`tool_evidences`，并为 `agents.permission_group_id` 添加 `fk_agents_permission_group`（`ON DELETE RESTRICT`）外键。
- **FR-002**: 系统 MUST 提供权限组 CRUD（`POST/GET/PUT/DELETE /api/v1/permission-groups` 及 `/{id}`，偏移分页，内嵌 `rules[]` 事务原子全量替换；保存期编译校验 `arg_regex`，非法返 400；同名冲突返 409；被 Agent 引用删除返 409 `PERMISSION_GROUP_IN_USE`）。
- **FR-003**: 系统 MUST 提供 `POST /api/v1/permission-groups/{id}/evaluate` 干跑评估端点与可复用评估引擎，按 `priority ASC, id ASC` 执行逻辑名/裸名/派生名双匹配（支持 `*` 通配）+ `arg_regex` 规范化 JSON 参数匹配 + 安全模式硬锁 + 内置网络运维高危命令防呆。
- **FR-004**: 系统 MUST 通过 `GuardrailService.BuildToolHook(scope)` 产出实现 `tool.ToolHook` 的运行时护栏：执行四步硬门禁（缺失组 Fail-Closed、安全模式锁、规则链双匹配、内置防呆、HITL `ApprovedCallID` 单次放行）+ Redis 15s 只读幂等缓存（`hify:guardrail:ro:<sha256>`，≤200ms 超时 Fail-Open 降级）+ 后置 `AfterExecute` 自动落盘不可变 `tool_evidences`（脱钩取消 ctx、生成 `ev_<ulid>`、计算 `raw_sha256`、前置统一证据头部）。
- **FR-005**: 系统 MUST 在 `internal/mcp` 注册校验与 `stdio` 子进程启动前（`newTransport`）双层强制执行命令白名单与 Shell 解释器/内联执行黑名单校验（规避 `pml` P0-01）。
- **FR-006**: 系统 MUST 提供 `EvidenceService`（`GetByEvidenceID` → `GET /api/v1/evidences/{evidenceId}`，不存在返 404 `EVIDENCE_NOT_FOUND`；`ValidateCitations(ctx, runID, evidenceIDs)` 批量核验归属与防伪；`ListByRunID` / `ListByConversationMessage` 供后续群智与对话轨迹消费）。
- **FR-007**: 系统 MUST 将 `GuardrailHook` 接入 spec 03 单专家试跑路径（`agent/service/testrunner.go` 与 `internal/app/server.go`），并更新 `agent/service` 的 `translateAgentFK` 正确翻译 `fk_agents_permission_group` 为 404。
- **FR-008**: 系统 MUST 严格遵守单向依赖红线：`guardrail → mcp, platform`（严禁 import `agent`/`workflow`/`swarm`/`chat`/`skills`/`rag`/`provider`）；`agent → provider, mcp, skills, guardrail, platform`。

---

## Success Criteria *(mandatory)*

- **SC-001**: `internal/guardrail/...`、`internal/mcp/...`、`internal/agent/...`、`internal/platform/reactloop` 全部单元测试在 `-race` 下 100% 通过，且 `internal/guardrail/...` 各子包覆盖率 ≥80%。
- **SC-002**: 表驱动单测 100% 覆盖：`STRICT_READ_ONLY` 硬锁、缺失权限组 Fail-Closed、逻辑名/派生名双匹配、`arg_regex` 阻断与保存期非法正则 400、`Ask` 触发与 `ApprovedCallID` 单次放行、内置网络运维高危拦截、MCP `stdio` 运行时黑名单拦截、Redis 15s 只读缓存命中与故障 200ms Fail-Open 降级、`Evidence` 自动落盘/头部注入与 `ValidateCitations` 防伪校验，以及单专家试跑接入 `GuardrailHook`。
- **SC-003**: 全仓 `go build ./... && go vet ./... && go test ./... -race -count=1` 全绿零回归，依赖方向静态 grep 零违规。
