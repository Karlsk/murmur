# Research & 3-Way Diff Decisions: 统一一等公民 Agent 升级（spec 03）

**Feature**: `023-agent-specialist-upgrade` | **Date**: 2026-12-14  
**Reference Sources**:
- `docs/changelog/swarm-phase1/impl_spec_03_agent_specialist_upgrade.md`、`db_model.md`（`00024`）、`api_contract.md`（§1.2 / §2.1）、`docs/design/swarm-architecture-adr.md`（ADR-01 & §3）
- 参考源码：`harness9/internal/subagent/{definition,runner}.go`、`pml-langgraph-agent/app/{models/agent_assets,services/agents/test_runner,services/agents/run_tracer}.py`
- 本仓既有基线：`internal/agent/{api,service,store,handler}`、`internal/workflow/service/executor.go`（`callReact`）、`internal/platform/logging/{model,store}.go`、`internal/platform/page/cursor.go`

---

## Decision 1: 提前落盘 `internal/platform/swarmtypes/types.go`（ADR §3 冻结契约）

- **Decision**: 在本篇先行创建纯标准库包 `internal/platform/swarmtypes/types.go`，逐字落盘 `docs/design/swarm-architecture-adr.md` §3 定义的 `AgentRole`、`RuntimeKind`、`RiskLevel`、`EvidenceEnvelope`、`AgentCard`。
- **Rationale**: `impl_spec_03` §3.3 明确要求在 `agent/api` 导出 `GetAgentCard(ctx, id) (*swarmtypes.AgentCard, error)` 与 `ListAgentCards(ctx, ids) ([]swarmtypes.AgentCard, error)`，而 `swarmtypes` 原先排在 spec 06 交付物清单里。若不在 spec 03 先行落盘该 60 行纯标准库包，spec 03 无法独立编译；提前落盘后 spec 06 直接复用，零重复、零冲突。
- **Alternatives considered**: 先在 `agent/api` 自建临时 `AgentCard` 再在 spec 06 改签名（违反禁止改前序公开接口红线，否决）。

## Decision 2: `agent/service.New` 采用函数式 `Option` 保持向后兼容与 spec 04 接缝

- **Decision**: 保持 `New(store Store, models providerapi.ModelService, tools mcpapi.MCPClientService, cm cacheManager, opts ...Option) agentapi.AgentService` 签名向后兼容，新增：
  - `WithSkills(skills skillsapi.SkillService) Option`
  - `WithLLMClients(clients llmClientFactory) Option`（窄接口 `Client(provider string, opts llm.UpstreamOptions) (*llm.Client, error)`，`*llm.Manager` 原生满足）
  - `WithExecutions(execs executionWriter) Option`（窄接口 `Create(ctx context.Context, e *logging.Execution) error`，`*logging.ExecutionStore` 原生满足）
  - `WithToolHooks(hooks ...tool.ToolHook) Option`（spec 03 §4.2 显式要求的 spec 04 护栏注入位，本篇默认 `nil`）
- **Rationale**: 既让既有 30+ 处 `agent/service/service_test.go` 用例零破坏直接编译，又为组合根 `internal/app/server.go` 和未来 spec 04 注入 `GuardrailHook` 提供清晰、无侵入的接缝。

## Decision 3: 单专家试跑（`testrunner.go`）执行、Trace 采集与故障语义

- **Decision**:
  - 试跑不读取缓存，直读 DB 获取最新 `Agent` 及 3 组运行时绑定（`tool_ids`、`mcp_server_ids`、`skill_ids`）；Agent 不存在返回 `ErrAgentNotFound`（404）。
  - 装配工具源列表 `sources []tool.Source`：
    1. 若 `len(toolIDs) > 0 || len(serverIDs) > 0`：追加 `s.tools.ToolSourceFor(mcpapi.ToolSourceReq{ToolIDs: toolIDs, ServerIDs: serverIDs})`（复用 `mcp` 原生并集逻辑，spec §3.1）；
    2. 若 `len(skillIDs) > 0 && s.skills != nil`：调用 `summaries, skillSrc, err := s.skills.ResolveForAgent(ctx, skillIDs)`，若 `len(summaries) > 0` 则在 `systemPrompt` 末尾追加 `skillsapi.FormatSkillsPrompt(summaries)` 并追加 `skillSrc`；
    3. 经 `tool.NewRegistry(ctx, sources...)` 构建统一注册表（若 `len(reg.Defs()) == 0` 传 `nil` 走纯推理直答）。
  - 调用升级版 `reactloop.Run`：
    - `Stream: false`（阻塞模式，匹配 `POST /agents/{id}/test` 200 响应契约）
    - `MaxRounds: a.MaxRounds`
    - `MaxConcurrentTools: 4`
    - `ToolTimeout: 60 * time.Second`
    - `Compactor: reactloop.NewTokenBudgetCompactor(128_000)`
    - `StallWindow: 3`
    - `ToolHooks: s.toolHooks`
  - 通过 `reactloop.Hooks` 采集单调递增 `seq` 的结构化事件（`llm_call` / `tool_call` / `tool_result`），并在 `OnRound` 写入 `executions`（`ConversationID: nil`，与 `workflow` `callReact` 一致，写失败仅 `slog.WarnContext` 不阻断主流程）。
  - 无论 `reactloop.Run` 成功、遇到 `WaitingApproval` 还是返回错误，均将 `AgentTestTrace` 落库（成功 `status = "succeeded"`，失败或挂起拒绝 `status = "failed"` + `error_msg`），落库失败仅 `slog.WarnContext` 不掩盖试跑结果；试跑本身是诊断动作，返回 `200 TestAgentResult`（携带 `status: succeeded | failed`、`trace_id`、`error_msg`、`events`，对齐 `pml-langgraph-agent` 与本仓 `mcp Discover` / `provider TestConnection` 动作型端点惯例），仅配置缺失（如 Agent 404、模型 404、未配置 LLM 工厂 500）返回 HTTP 错误。
- **Rationale**: 前端试跑台（spec 11）在专家执行报错时也需要展示 `trace_id`、`status="failed"`、`error_msg` 与已发生的 `events` 瀑布流，动作型端点返回 200 + `TestAgentResult` 最契合用户排障体验。

## Decision 4: `agent_test_traces` 游标分页键设计

- **Decision**: 对应索引 `idx_agent_test_traces_agent_created ON agent_test_traces (agent_id, created_at DESC)`，采用复合 keyset 游标 `{CreatedAt time.Time, ID uint64}`，按 `ORDER BY created_at DESC, id DESC` 排序：
  - 翻页条件：`WHERE agent_id = ? AND (created_at < ? OR (created_at = ? AND id < ?))`；
  - 使用 `platform/page.NewCursor`、`FetchN()`、`NewCursorResult`、`DecodeCursor`；
  - 列表查询显式列清单排除大列 `events`（`SELECT id, agent_id, agent_name, status, prompt, model_name, rounds, duration_ms, output, error_msg, created_by, created_at`）；详情查询再读 `events` 并校验 `WHERE id = ? AND agent_id = ?` 防跨 Agent 越权读取。

## Decision 5: `agent_skills` 与 `agent_mcp_servers` 绑定校验与事务同步

- **Decision**:
  - `Create` / `Update` 在事务内与 `agent_tools` / `agent_knowledge_bases` 同事务先删后插 `agent_skills` 与 `agent_mcp_servers`；
  - `agent_skills` 写入撞 PG `23503` → 翻译为 `skillsapi.ErrSkillNotFound`（404 `SKILL_NOT_FOUND`）；
  - `agent_mcp_servers` 写入撞 PG `23503` → 翻译为 `mcpapi.ErrMCPServerNotFound`（404 `MCP_SERVER_NOT_FOUND`）；
  - `ListAgents` 当 `req.Role != ""` 时在 `Count` 与 `Find` 均加 `WHERE role = ?`，并批量聚合 `CountSkillsByAgentIDs` 与 `CountMCPServersByAgentIDs`（与既有 `CountToolsByAgentIDs` / `CountKBsByAgentIDs` 完全一致，零 N+1）。
  - 注意：`chat` 通过窄接口 `agentGetter.Get` 获取 `AgentDetailSchema`，既有字段全保留且零语义变更；`internal/agent/handler/handler_test.go` 的 mock `AgentService` 同步补齐新增方法。
