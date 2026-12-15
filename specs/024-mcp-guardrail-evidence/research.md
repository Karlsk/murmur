# Technical Research & Decisions: 安全护栏网关与全局 Evidence（spec 04）

**Feature**: `024-mcp-guardrail-evidence` | **Date**: 2026-12-15

## Decision 1: `tool.HookDecision` 增量支持 `CachedResult`（解除 15s 只读缓存与 `ToolHook` 形态的接缝）

- **Context**: spec 04 §2 #3 要求 `GuardrailService.BuildToolHook(scope)` 实现 spec 01 的 `tool.ToolHook`，并在 `BeforeExecute` 承担 15s 只读幂等缓存命中返回。但 spec 01 交付的 `reactloop.preflightTools` 当前仅在 `HookDeny`/`HookAsk` 时短路，对 `HookAllow` 恒调用 `reg.Invoke`。
- **Decision**: 在 `internal/platform/tool/hook.go` 的 `HookDecision` 结构体增量增加可选字段 `CachedResult *ToolResult`（零值 `nil`，既有结构体字面量与所有调用方 100% 源码兼容）；在 `internal/platform/reactloop/loop.go` 的 `preflightTools` / `runPreparedCall` 中，当 `HookAllow` 携带非空 `CachedResult` 时跳过 `reg.Invoke`，仍按洋葱模型逆序执行已通过 Hook 的 `AfterExecute`（确保缓存命中依然落盘本次运行的 `tool_evidences` 并注入 `[evidence_id: ...]` 头部）。
- **Flagged for Step 5**: 属于触碰前序篇（spec 01）公共类型的纯增量改动，将在 Step 5 明确提请用户确认。

## Decision 2: 逻辑名 + 裸名 + 派生名双匹配机制（零改动 `mcp/api`）

- **Context**: `internal/mcp/service/toolsource.go` 冻结 LLM 调用名为 `s{serverID}__{toolName}`，而管理员配规则更常写 `<server_name>__<raw_tool_name>` 或裸 `<raw_tool_name>`（如 `display_bgp_peer`）或 `wf__<slug>`。
- **Decision**: `guardrail` 按 `CLAUDE.md` 允许依赖 `mcp/api`，在 `guardrail/service` 注入窄接口 `mcpServerGetter`（仅 `Get(ctx, mcpapi.GetMCPServerReq) (*mcpapi.MCPServerDetailSchema, error)`，由组合根直接传入 `mcpServerSvc`，原生享受 `mcp` 的 Cache-Aside 缓存）。收到 `s12__display_bgp_peer` 时解析出 `serverID=12`、`rawName=display_bgp_peer`，构造候选名列表 `[s12__display_bgp_peer, display_bgp_peer, <serverName>__display_bgp_peer]`，对每条规则的 `tool_pattern`（支持 `*` 通配）任一命中即匹配。

## Decision 3: MCP `stdio` 运行时命令白名单二次校验（`pml` P0-01）

- **Context**: `internal/mcp/api/schema.go` 与 `internal/mcp/service/mcpclient.go` 当前仅校验 `command != ""`，存在绕过注册（或库中历史脏行）拉起 `bash -c` 等任意 Shell 进程的风险。
- **Decision**: 借鉴 `pml-langgraph-agent/app/services/agents/mcp_stdio_registry.py`，在 `internal/mcp/api` 导出 `ValidateStdioCommand(command string) error`：
  1. 无条件禁止 Shell 解释器黑名单：`sh`, `bash`, `zsh`, `dash`, `fish`, `ksh`, `csh`, `tcsh`, `cmd`, `powershell`, `pwsh`；
  2. 可执行文件名（basename 去除 `.exe` 后小写）必须在默认白名单 `{npx, uvx, uv, node, python, python3, deno, bun, docker}` 中（100% 兼容 `internal/mcp` 既有单测的 `npx` 与 `uvx`）；
  3. 禁止内联代码执行参数：`python`/`python3` 的 `-c`，以及 `node` 的 `-e`/`--eval`/`-p`/`--print`。
  在 `validateMCPServer`（注册/更新）与 `mcpclient.go` 的 `newTransport`（拉起子进程前）双处调用。

## Decision 4: 纯标准库 ULID 生成（零新增第三方依赖）

- **Context**: `go.mod` 中无第三方 ULID 库，而 `tool_evidences.evidence_id` 格式要求 `ev_<ulid>`（Crockford Base32 26 字符，前 48 bit 毫秒时间戳 + 后 80 bit `crypto/rand` 随机数）。
- **Decision**: 在 `internal/guardrail/service/ulid.go` 用约 30 行纯 Go 标准库实现单调/安全随机 ULID（`ev_` + 26 位 Crockford Base32），零新增第三方依赖。

## Decision 5: Redis 15s 只读缓存与 200ms 短超时 Fail-Open 降级

- **Context**: 参照 `pml` Valkey 故障降级方案与 spec 04 §3.2，护栏只读缓存绝不能因 Redis 不可用/超时导致应急排障 500 或长阻塞。
- **Decision**: 定义窄接口 `roCache`（默认实现包装 `*redis.Client`，key 通过 `redisx.Key("guardrail", "ro", sha256Hex)` 生成 `hify:guardrail:ro:<sha256>`，TTL 15s）；每次 Get/Set 均派生 `context.WithTimeout(ctx, 200*time.Millisecond)`；任意错误或超时记 `slog.WarnContext` 并静默回退（读失败视为 miss 直通工具，写失败不影响返回）；单测用 `miniredis`（已在 `go.mod`）验证真实命中、TTL 与关闭故障降级。

## Decision 6: `agent/service` 接入 `GuardrailHook` 与 `fk_agents_permission_group` 翻译

- **Context**: spec 03 在 `agent/service` 预留了函数式 `Option`，`00025` 将正式加上 `fk_agents_permission_group` 外键，spec 04 §4 #5 要求将 `GuardrailHook` 接入单专家试跑路径。
- **Decision**: 在 `agent/service` 增加 `WithGuardrail(guardrailHookBuilder)` 选项，在 `TestRun` 期间按当前 Agent 的 `PermissionGroupID` 与 `ID` 实时构建 `GuardrailHook` 并追加至 `reactloop.Config.ToolHooks`；同时在 `translateAgentFK` 增加 `fk_agents_permission_group` → `guardrailapi.ErrPermissionGroupNotFound` 翻译，并在 `agent/handler` 映射 404。
