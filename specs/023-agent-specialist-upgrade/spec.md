# Feature Specification: 统一一等公民 Agent 升级、专家绑定与单专家独立试跑

**Feature Branch**: `023-agent-specialist-upgrade`

**Created**: 2026-12-14

**Status**: Draft

**Input**: User description: "swarm-phase1 spec 03 需求：在既有 Agent 模型与接口上做纯向后兼容的增量升级，引入一等公民角色模型（coordinator/specialist/reviewer/edge_device）、执行形态、专长说明、轮数预算、权限组配置位、标签、MCP Server 整服与 Skill 渐进披露多对多绑定、按角色筛选列表、统一能力画像导出（AgentCard），以及与会话严格隔离的单专家独立试跑与结构化 Trace 落盘查询能力。"

## User Scenarios & Testing *(mandatory)*

### User Story 1 - 一等公民专家配置、多能力绑定与向后兼容管理 (Priority: P1)

运维管理员可以在统一的 Agent 管理界面中，创建和编辑不同角色的智能体（总控 `coordinator`、领域专家 `specialist`、评审员 `reviewer`、设备端 `edge_device`），为其配置执行形态、专长触发说明（`when_to_use`）、推理轮数上限（1~32）、安全权限组标识、标签，以及精细工具白名单（上限放宽至 64）、MCP Server 整服动态绑定（上限 32）与运维技能绑定（上限 32）；管理员可以按角色筛选 Agent 列表，并查看每个 Agent 绑定的工具、知识库、MCP Server 与技能数量。旧版客户端不传任何新增字段时，系统自动补齐默认角色、执行形态与轮数上限，保持完全兼容。

**Why this priority**: 统一一等公民 Agent 模型是整个群智运维战队（协调者 + 领域专家 + 评审员）和单专家独立试跑的资产底座，且必须对既有对话与工作流零破坏。

**Independent Test**: 可通过旧版最小请求体与新版全字段请求体分别执行创建、更新、详情与按角色分页列表，验证默认值填充、多对多绑定事务一致性、超限与重复 ID 校验、非法角色拦截以及引用不存在技能或 MCP Server 时的明确错误返回。

**Acceptance Scenarios**:

1. **Given** 调用方使用旧版请求体（不传 `role`、`runtime_kind`、`max_rounds`、`skill_ids`、`mcp_server_ids`、`labels`），**When** 创建 Agent，**Then** 系统自动设置 `role=specialist`、`runtime_kind=local_react`、`max_rounds=8`、`labels={}`，详情返回空数组而非空值。
2. **Given** 管理员提交 `role=coordinator`、`when_to_use`、`max_rounds=16`、`labels={"domain":"bgp"}` 以及合法的 `mcp_server_ids`、`tool_ids`（最多 64 个）与 `skill_ids`，**When** 创建或整体更新 Agent，**Then** 主记录与各绑定关系在同一原子事务内落库或全量替换，详情完整返回全部新增字段与绑定列表。
3. **Given** 库中存在多种角色的 Agent，**When** 管理员携带 `role=specialist` 查询列表，**Then** 仅返回匹配角色的 Agent，且每项包含 `tool_count`、`kb_count`、`skill_count`、`mcp_server_count` 批量聚合统计。
4. **Given** 某技能或 MCP Server 已被 Agent 绑定，**When** 尝试删除该技能或 MCP Server，**Then** 数据库外键限制阻止误删；当删除 Agent 本身时，其下挂的绑定关系自动级联清理。

---

### User Story 2 - 隔离式单专家独立试跑与结构化 Trace 回溯 (Priority: P1)

在将专家纳入群智战队前，运维管理员可以针对单个 Agent 输入排查问题直接发起一次独立试跑。系统自动加载该专家的主模型、系统提示词、MCP Server 整服与精细工具白名单并集，以及所绑启用技能的渐进披露目录和 `use_skill` 按需加载工具，经升级版 ReAct 循环（支持并发工具、上下文压缩、停滞检测及可注入安全护栏钩子位）完成推理并返回最终回答、轮数、耗时与结构化事件流（`llm_call` / `tool_call` / `tool_result`）。整个试跑过程严格隔离，绝不创建或污染任何对话会话与消息表，仅记录结构化试跑 Trace 与模型执行日志；无论试跑成功或失败均落盘 Trace，供管理员后续通过游标分页列表与详情接口回溯分析。

**Why this priority**: 单专家独立验证与 Trace 排障是确保多专家编排前每个专家提示词、工具集和技能配置正确的核心工程闭环。

**Independent Test**: 可通过模拟模型与工具源对绑定了工具与技能的 Agent 发起试跑，验证：系统提示词末尾包含技能目录索引、并发工具与 `use_skill` 正常执行、会话表零写入、模型执行日志落盘、成功与失败两条路径均写入结构化 Trace，且可通过游标分页列表与单条详情查询回放。

**Acceptance Scenarios**:

1. **Given** 一个绑定了 MCP Server、精细工具与启用技能的专家 Agent，**When** 发起单专家试跑并输入排障提示词，**Then** 系统自动装配工具并集与 `use_skill` 工具、在系统提示词末尾追加技能目录、完成多轮推理并返回 `status=succeeded`、终答、轮数、耗时、事件流及落盘后的 `trace_id`。
2. **Given** 试跑过程中上游模型调用失败，**When** 试跑结束，**Then** 系统仍落盘 `status=failed` 且包含已采集事件与错误信息的 Trace 记录，并返回明确的失败结果或错误，不遗留半残会话数据。
3. **Given** 某专家已有多条历史试跑记录，**When** 管理员按游标分页查询该专家的试跑历史列表，**Then** 按创建时间倒序返回不含冗长事件明细的摘要列表及下一页游标；**When** 查询指定 `traceId` 详情，**Then** 返回包含完整 `events` 时间线的详情记录，不存在或不属于该专家时返回 404。

---

### User Story 3 - 统一能力画像（AgentCard）导出 (Priority: P2)

群智协同编排与后续分布式边缘调度层可以按单个或批量 ID 读取任意 Agent 的标准能力画像（`AgentCard`），获取其标识、名称、角色、执行形态、专长说明（`when_to_use`）、标签及在线状态（中心本地专家恒为在线），用于主控路由、自组织协查撮合与统一视图展示。

**Why this priority**: `AgentCard` 是群智战队（spec 06/07）与二期云边分布式群智的跨模块冻结契约，提前在 `agent` 服务接口落位可确保后续模块零返工。

**Independent Test**: 可针对单个与批量 Agent ID 调用能力画像导出接口，验证字段完整映射、批量去重与缺项处理、不存在单条返回 404 以及本地专家 `Online=true`。

**Acceptance Scenarios**:

1. **Given** 库中存在多个不同角色的专家 Agent，**When** 按单个 ID 请求能力画像，**Then** 返回对应 `AgentCard`（含角色、执行形态、`when_to_use`、`labels` 与 `Online=true`）；ID 不存在时返回未找到错误。
2. **Given** 传入包含多个（含重复）ID 的列表，**When** 批量请求能力画像，**Then** 单次批量查询返回所有存在的 `AgentCard` 列表；空入参返回空列表而非空值。

---

### Edge Cases

- **权限组分步可编译边界**：本篇落盘 `permission_group_id` 列但外键由后续护栏篇（`00025`）补加，因此本篇配置保存暂不查询尚未建表的权限组表，且试跑执行器预留可选工具拦截钩子注入位（本篇默认空），待护栏篇落地后在组合根无损接入。
- **重复绑定 ID**：`tool_ids`、`knowledge_base_ids`、`mcp_server_ids`、`skill_ids` 中任一包含重复 ID 或超上限（工具 64、知识库 10、Server 32、技能 32）时，入口校验阶段立即返回 400。
- **停用技能与停用 MCP Server**：试跑期间所绑技能已停用时由 `skills` 解析器静默过滤；所绑 MCP 工具或 Server 全部不可用时按空工具或失败清晰处理，不崩溃。
- **Trace 落盘故障不掩盖试跑主结果**：试跑执行日志或 Trace 写入失败时记录告警日志，不导致服务端 panic。
- **跨 Agent 访问 Trace 越权防护**：查询 `GET /api/v1/agents/{id}/test-traces/{traceId}` 时，若 `traceId` 存在但归属另一 `agent_id`，必须返回 404，不得泄露其他专家的试跑轨迹。
- **既有对话与工作流零回归**：现有 `chat`（通过窄接口读取 `AgentDetailSchema`）和 `workflow` 在不改业务语义的前提下 100% 保持通过。

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: 系统 MUST 通过新增数据库迁移为 `agents` 表增加 `role`、`runtime_kind`、`when_to_use`、`max_rounds`、`permission_group_id`、`labels` 列及索引，并新建 `agent_skills`、`agent_mcp_servers`（均对被引用表 `ON DELETE RESTRICT`、对 `agents` `ON DELETE CASCADE`）与 `agent_test_traces` 表。
- **FR-002**: 系统 MUST 在 Agent 创建、更新与查询契约中增量支持上述全部新字段与 `mcp_server_ids`、`skill_ids` 绑定，将单 Agent 精细工具绑定上限从 10 放宽至 64；未传新增字段时默认 `role=specialist`、`runtime_kind=local_react`、`max_rounds=8`、`labels={}`，100% 兼容存量请求。
- **FR-003**: 系统 MUST 在同一数据库事务内原子写入/全量替换 `agents` 行及全部绑定表（`agent_tools`、`agent_knowledge_bases`、`agent_skills`、`agent_mcp_servers`），并在提交后失效详情缓存；引用不存在的技能或 MCP Server 时翻译并返回明确 404 哨兵错误。
- **FR-004**: 系统 MUST 支持 `GET /api/v1/agents?role=...` 按角色筛选偏移分页列表，并批量聚合返回当页每个 Agent 的模型名、工具数、知识库数、技能数与 MCP Server 数（禁 N+1 查询）。
- **FR-005**: 系统 MUST 提供跨模块共享的纯类型契约（`AgentRole`、`RuntimeKind`、`RiskLevel`、`EvidenceEnvelope`、`AgentCard`），并在 Agent 服务接口暴露单条与批量 `AgentCard` 导出能力。
- **FR-006**: 系统 MUST 提供 `POST /api/v1/agents/{id}/test` 单专家独立试跑能力：装配主模型、MCP Server 与精细工具并集、绑定启用技能的目录索引与 `use_skill` 工具，经升级版 ReAct 循环（支持并发工具、上下文压缩、停滞检测与预留工具拦截钩子位）执行，严禁创建或修改对话会话与消息表，仅记录模型执行日志与 `agent_test_traces`。
- **FR-007**: 系统 MUST 在单专家试跑成功或失败时均持久化结构化 `agent_test_traces` 记录（含 `status`、`rounds`、`duration_ms`、`output`、`error_msg` 及按序号排列的 `llm_call`/`tool_call`/`tool_result` 事件流与 `created_by` 审计字段）。
- **FR-008**: 系统 MUST 提供 `GET /api/v1/agents/{id}/test-traces`（游标分页、按创建时间倒序、列表摘要不含 `events` 大列）与 `GET /api/v1/agents/{id}/test-traces/{traceId}`（校验归属 `agent_id`，返回完整事件流，不存在或归属不匹配返 404）。
- **FR-009**: 系统 MUST 严格遵守模块单向依赖红线：`agent` 仅允许依赖 `provider`、`mcp`、`skills` 与 `platform`，绝不 import `workflow`、`rag`、`chat`、`guardrail` 或 `swarm`。

### Key Entities

- **一等公民专家 Agent（Agent）**: 统一承载 `coordinator` / `specialist` / `reviewer` / `edge_device` 四类角色的智能体配置实体，关联主/备用模型、MCP 工具、MCP Server、知识库、运维技能、工作流与权限组配置位。
- **能力画像（AgentCard）**: 跨模块共享的只读能力摘要，描述 Agent 身份、角色、执行形态、专长路由说明、标签与在线状态。
- **单专家试跑轨迹（AgentTestTrace）**: 独立试跑产生的不可变审计记录，弱引用 `agent_id`（删除 Agent 后留档），保存输入提示词、状态、耗时、轮数、输出、错误信息与结构化事件流。
- **试跑轨迹事件（TraceEvent）**: 单次试跑内按序采集的细粒度事件（`llm_call` / `tool_call` / `tool_result`），记录模型/工具名、参数、输出、耗时、Token 用量与错误状态。

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: `internal/agent/...`（`api`/`store`/`service`/`handler`）与 `internal/platform/swarmtypes` 全部单元测试在竞态检测下 100% 通过，且语句覆盖率均 ≥80%。
- **SC-002**: 自动化测试覆盖旧版请求零破坏兼容、按 `role` 筛选列表、64 工具上限与多表事务同步、`AgentCard` 单条/批量导出、以及单专家试跑（含工具并集 + Skill 渐进披露 + Trace 落盘与游标查询）全部路径。
- **SC-003**: 现有 `chat`、`workflow`、`mcp`、`skills` 等全仓所有既有单元测试在零回归前提下 100% 通过，构建与静态检查零告警。
- **SC-004**: 依赖方向静态核查证明 `internal/agent/` 零 `workflow`/`rag`/`chat`/`guardrail`/`swarm` import，且 `internal/platform/swarmtypes/` 仅依赖 Go 标准库。

## Assumptions

- `internal/platform/swarmtypes/types.go`（ADR §3 冻结纯类型包）按原路线图列在 spec 06，但 spec 03 §3.3 的 `GetAgentCard`/`ListAgentCards` 直接依赖 `swarmtypes.AgentCard`，因此本篇提前逐字落盘该纯标准库类型包（不提前引入任何 spec 06 的业务表或代码），确保 spec 03 独立编译通过、spec 06 直接复用。
- `workflow_tool_ids`（`agent_workflow_tools` 表）归属 spec 05（迁移 `00026`），不在本篇 `00024` 范围内。
- `permission_group_id` 的外键约束与 `GuardrailHook` 注入归属 spec 04（迁移 `00025`），本篇按 spec 03 §4.2 落盘列、保留 `toolHooks` 构造位并默认 `nil`。
- 因当前本地 PostgreSQL（`127.0.0.1:5433`）未启动，实库迁移 `make migrate-up && make migrate-down && make migrate-up` 将同 spec 02 一并列为环境就绪后的人工验证项。
