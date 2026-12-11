# 群体智能运维平台融合架构设计总纲（ADR 与模块契约）

> **文档状态**：定稿（2026-12-11）  
> **目标代码仓**：`/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all`（基于 `go-hify` Go 1.26 + Gin + PG17/pgvector + Redis + `cloudwego/eino` + MCP Go SDK + Vue 3；**实际 Go module 名以仓内 `go.mod` 为准：`github.com/Karlsk/murmur`**，Redis 前缀保持 `hify:`）  
> **定位**：面向企业私有化单租户部署的**群体智能运维平台（Swarm AIOps）**——实现“中心多专家 Agent +（二期）网络设备分布式 Agent”的自组织、协同认知、协同决策、全链路可审计、结果可信闭环。  
> **上位规范**：严格遵循本仓 [CLAUDE.md](../../CLAUDE.md)《代码组织规范》（四层子包 `api/service/store/handler`、编译器级单向依赖、组合根显式注入、禁止 GORM AutoMigrate）与 [data-model.md](./data-model.md)。

---

## 1. 融合架构全景与三大代码参考源

本架构**不推倒重写基础平台**，而是以 `synapse-os-all`（原 `go-hify`）为唯一主干，定向吸收三方最成熟的工程资产：

| 参考代码源 | 本地绝对路径 | 吸收与搬迁定位 | 明确剥离（不搬） |
|---|---|---|---|
| **主干基座 (`synapse-os-all`)** | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all` | Go 1.26 + Gin + PG17/pgvector + Redis + `eino` + MCP SDK + `platform/reactloop` + `internal/workflow` + Vue 3 前端 | 保持单租户最简登录，不引入重型多租户复杂性 |
| **轻量 Agent 内核 (`harness9`)** | `/Users/gaorenjie/Documents/Coding/Goland/harness9` | **核心可近乎原样搬迁**：并发工具执行、渐进式上下文压缩 + 孤立工具对修复、Hook 决策链（`Allow/Ask/Deny`）、`DangerHook`、`Offload`、Plan 免疫与停滞 Nudge、`UseSkillTool` 渐进披露、`SubAgent` 隔离执行、可选 Docker 沙箱封装 | 剥离 SQLite 存储、本地文件 Plan、Bubbletea TUI、Wails 桌面壳、自带 LLM Provider |
| **多专家资产与审计模型 (`pml-langgraph-agent`)** | `/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent` | `AgentApp + SubAgentConfig` 专长路由（`when_to_use`）、最小权限 MCP/Skill 绑定、单专家独立试跑、`PermissionGroup` HITL 审批组、`RunTracer` 结构化 Trace、前端管理台交互范式 | 剥离 Python/LangGraph 运行时与 `deepagents` 依赖 |
| **安全护栏参考 (`synapse-os`)** | `/Users/gaorenjie/Documents/Coding/aiops-workspace/synapse-os` | 抗 DNS Rebinding SSRF（`internal/core/egress`）与只读安全护栏设计思想（`docs/Design/03_*.md`） | 不搬原版个人办公 SuperAgent、IM 收件箱分诊与 CLI 子进程池 |

```mermaid
flowchart TB
    subgraph L5["接入与控制台层 (Vue 3 + Gin Handler)"]
        UI["Vue 3 控制台<br/>专家库 / Skill / 护栏 / 战队工作台 / HITL审批 / 决策回放 / 边缘舰队"]
        API["REST & SSE API (/api/v1/*)<br/>告警 Webhook · 群智运行流 · 审批恢复"]
    end

    subgraph L4["群体智能与对话编排层"]
        SWARM["internal/swarm（群智协同内核）<br/>SwarmTeam · 共享认知黑板 · 动态Plan/Re-plan<br/>受控自组织 AssistRequest · 交叉验证/评审制衡 · 决策审计"]
        CHAT["internal/chat（对话与群智桥接）"]
        WF["internal/workflow（确定性微流程与 task 工具源）"]
    end

    subgraph L3["资产、技能与云边接入层"]
        AGENT["internal/agent（统一一等公民 Agent）<br/>coordinator / specialist / reviewer / edge_device"]
        SKILL["internal/skills（SKILL.md 资产与渐进披露）"]
        GUARD["internal/guardrail（权限组 / 参数护栏 / 只读锁 / Evidence 落盘）"]
        EDGE["internal/edge（二期：双向 mTLS 长连接网关 / 能力令牌）"]
    end

    subgraph L2["工具、知识与模型底座"]
        MCP["internal/mcp（MCP Server/Tool + Guarded 调用链）"]
        RAG["internal/rag（PG17 pgvector 知识/案例检索）"]
        PROV["internal/provider（eino 多模型管理）"]
    end

    subgraph L1["平台共享内核 (internal/platform + pkg/swarmproto)"]
        LOOP["platform/reactloop（吸收 harness9 内核）<br/>并发工具 · 渐进压缩 · 停滞检测 · Hook链 · Plan免疫"]
        TOOL["platform/tool（统一 Tool Registry：MCP + TaskWorkflow + Skill + Sandbox）"]
        PROTO["pkg/swarmproto（二期云边共享协议：AgentCard / Evidence / CapabilityToken）"]
    end

    subgraph EDGE_NODE["二期：网络设备端分布式智能体 (cmd/edge-agent)"]
        DEV["静态 Go 二进制（复用 swarmproto + 精简 reactloop）<br/>本地感知 · 大日志就地摘要 · 验签执行 · 死人开关自动回滚"]
    end

    UI --> API
    API --> SWARM & CHAT & WF & AGENT & SKILL & GUARD & EDGE
    SWARM --> AGENT & SKILL & GUARD & WF & EDGE & LOOP & TOOL
    CHAT --> SWARM & AGENT & WF & LOOP
    WF --> MCP & RAG & PROV & LOOP & TOOL
    AGENT --> PROV & MCP & SKILL & WF
    GUARD --> MCP
    EDGE <--> |"双向 mTLS gRPC/WS (由内向外)"| DEV
    EDGE --> PROTO
    DEV --> PROTO
```

---

## 2. 核心架构决策记录（ADR-01 ~ ADR-10）

### ADR-01：统一一等公民 `Agent` 模型，取代 `Agent` / `SubAgent` 二元分裂
- **背景**：一期先做 `Super` 路由 + 专家（BGP、IS-IS、路由、拓扑、日志、告警、监控、变更方案）协同；后续需要把专家提升为独立参与黑板讨论与决策的群智成员，二期还需接入网络设备端分布式 Agent。
- **决策**：在 `agents` 表统一建模，新增 `role`（`coordinator | specialist | reviewer | edge_device`）、`runtime_kind`（`local_react | workflow_backed | remote_edge`）、`when_to_use`（供主控路由与自组织撮合的能力说明）、`max_rounds`、`permission_group_id`、`skill_ids`、`workflow_tool_ids`；用 `swarm_teams` + `swarm_team_members` 组装战队。
- **收益**：同一专家既可独立对话/单测，也可加入多个战队，并平滑演进为二期分布式群智一等公民，零表结构推倒。

### ADR-02：升级 `platform/reactloop` 吸收 `harness9` 核心（近乎原样搬迁内核、剥离本地壳）
- **背景**：现有 `synapse-os-all/internal/platform/reactloop/loop.go` 工具调用为串行、无上下文压缩、无停滞检测、无工具执行前 Hook 拦截。
- **决策**：直接搬迁 `harness9`（`v2.0.0 / 107f920`）下列成熟机制至 `internal/platform/reactloop` 与 `internal/platform/tool`：
  - 并发工具执行（信号量限流 `MaxConcurrentTools` + 单工具超时与审批 ctx 隔离）：参考 `harness9/internal/engine/{agent_loop,tools_exec,loop_phases}.go`；
  - 五档分级渐进式上下文压缩（`ProgressiveCompactor`：60%/70%/80%/95% 分级 offload/摘要/结构化 5 项 `Anchor` 锚点/截断保命 + `repairOrphanedToolPairs` 双向孤立工具对修复）：参考 `harness9/internal/memory/{progressive_compactor,anchor,compaction_offloader,compaction,summarization,token}.go`；
  - 停滞检测 Nudge（`StallNudge`）、流中途重试与工具大结果卸载（`OffloadHook`）：参考 `harness9/internal/engine/{nudge,retry}.go`、`harness9/internal/hooks/offload.go`；
  - 前置/后置 Hook 拦截链（`Allow / Ask / Deny` 三态决策 + `DangerHook`）：参考 `harness9/internal/hooks/{hook,decision,danger_hook}.go`、`harness9/internal/permission/{hook,rules}.go`；
  - 原生 Plan 免疫压缩与防作弊状态机校验：参考 `harness9/internal/planning/plan.go`、`harness9/internal/tools/plan_write.go`。
- **硬边界**：绝不引入 `harness9` 的 SQLite、本地文件 Plan、TUI、Wails 与自带 LLM SDK；LLM 统一走 `platform/llm`（`eino`），持久化统一走 PG17。

### ADR-03：集中式 Guarded MCP 护栏与全网同构 `Evidence` 证据机制
- **背景**：运维排障可信性的第一前提是“不误操作生产网元”与“结论句句有据”。
- **决策**：新增 `internal/guardrail` 模块，统一包裹 `platform/tool.Registry` 执行入口（MCP 工具、`task` 型 Workflow 工具、设备端工具均走同一护栏链）：
  1. **最小权限白名单**：仅允许执行当前 Agent 显式绑定的工具集；
  2. **会话安全模式锁**：`SwarmRun` 默认开启 `STRICT_READ_ONLY`（仅放行 `risk_level = L0_READ_ONLY`）；变更执行仅在审批通过并签发一次性放行上下文后允许 `L2_HIGH_CHANGE`；
  3. **参数级正则黑名单**（升级 `harness9/internal/hooks/danger_hook.go`）：即使同一个 CLI/MCP 工具，也按参数规则拦截 `undo`、`reset bgp`、`reboot`、`shutdown`、`rm -rf` 等高危指令；
  4. **短时只读幂等缓存（带 Redis 故障降级）**：Redis 15s 缓存同参数只读采集（key 遵循 `hify:guardrail:ro:<sha256>`，200ms 短超时，Redis 故障自动降级直通不阻断排障）；
  5. **Fail-Closed 安全红线**：`permission_group_id` 悬空/缺失立即拒绝执行（禁静默降级无审批）；MCP `stdio` 启动命令在拉起子进程前必须二次校验；
  6. **自动证据化（Evidence Grounding）**：每次工具成功执行后自动生成不可变 `evidence` 记录（含 `evidence_id`、`raw_sha256`、原始回显截断/归档、摘要、采集时间、来源 Agent 与 `device_id`），并以 `[evidence_id: ev_xxx]` 注入回喂给 LLM，强制结论引用。

### ADR-04：共享认知黑板（Shared Blackboard）与有边界自组织（Bounded Self-Organization）
- **背景**：纯“主控→子专家返回长文本”会导致跨域线索丢失与盲人摸象；完全无约束的专家互调又会引发死循环与 Token 爆炸。
- **决策**：
  - 每次 `SwarmRun` 维护一张结构化**共享认知黑板**（PG 持久化 + 内存热态）：`PlanSteps`（动态计划表）、`Evidences`（带 `evidence_id` 的客观事实）、`Hypotheses`（根因假设：`open | confirmed | refuted` + 支撑/反驳 `evidence_id`）、`Findings`（各专家结构化发现）；
  - **受控自组织协议**：禁止专家直接裸递归调用其他专家（沿用 `harness9/internal/subagent/runner.go` 的 `denyTaskHook` 防线），改为允许专家调用黑板原语 `request_assist(target_domain, question, evidence_ids)` 向协调内核发起协查；协调器在**最大协作深度（默认 ≤3 跳）+ 单 Run 最大专家调用次数（默认 ≤16 次）+ 预算上限**内自动撮合并唤醒目标专家，将结果回写黑板。

### ADR-05：协同决策、交叉复核与分权评审制衡
- **背景**：单脑汇总容易漏掉冲突或盲信有缺陷的变更方案。
- **决策**：
  1. **冲突检测与定向复核**：当两份 `Finding` 对同一目标实体（如某台 PE/接口）结论矛盾时，主控或内核自动标记冲突并触发定向复核；
  2. **证据强校验**：最终结案前校验所有 `confirmed` 假设与最终结论引用的 `evidence_id` 均真实存在于本次 Run 的 `tool_evidences` 表中（严格先于 `reviewer` 评审执行），杜绝幻觉编造；
  3. **变更方案独立评审（Critique & Veto）**：凡涉及变更方案输出（如修复 CLI/切流方案），强制经 `role = reviewer` 的评审专家独立检查（依据黑板原始证据核对风险、影响面、回滚方案），评审意见为 `veto` 时退回修改；`approve` 后进入 **HITL 人工审批门禁**（`waiting_approval` 状态，持久化等待人工批准/拒绝）。

### ADR-06：`AgentInvoker` 位置透明抽象（一期本地、二期无缝接设备端）
- **背景**：二期必须接入运行在网络设备侧的分布式 Go 智能体。
- **决策**：`internal/swarm` 绝不直接硬耦合 `reactloop.Run`，全部通过统一接口调用：
  ```go
  type AgentInvoker interface {
      Invoke(ctx context.Context, target AgentEndpoint, req TaskEnvelope, sink EventSink) (*TaskResult, error)
  }
  ```
  - 一期：`LocalInvoker`（`runtime_kind = local_react` 走升级版 `reactloop`；`workflow_backed` 走 `workflow.Execute`）；
  - 二期：`EdgeStreamInvoker`（`runtime_kind = remote_edge` 经 `internal/edge` 双向 mTLS 长连接派发至设备端 `edge-agent`）。

### ADR-07：二期云边分布式群智——由内向外长连接、断网降级与零信任变更
- **决策**：
  - 设备端 `cmd/edge-agent` 编译为单一轻量 Go 静态二进制，**主动由内向外**连接中心 `internal/edge` 网关（gRPC Bidirectional Stream / WebSocket + mTLS 双向证书认证），上报 `AgentCard`（`device_id`、`vendor`、`region`、能力与本地工具清单）；
  - **断网可信降级**：设备失联时 `EdgeStreamInvoker` 明确返回 `ERR_EDGE_UNREACHABLE`，黑板记录该节点状态为 `unreachable`（**绝不混同于“检查正常”**），按策略自动回退中心带外 MCP 代理或标记证据缺失；
  - **零信任变更 + 死人开关**：设备端只读诊断自治，但任何写变更必须携带中心签发、带短有效期与命令哈希白名单的 `CapabilityToken`（Ed25519 签名），设备验签后方可执行，且高危网络变更必须启用**本地自动回滚定时器（Dead-Man's Switch）**，在中心确认失联超时后自动回滚。

### ADR-08：`task` 型 Workflow 一期即工具化，Workflow 自身能力后期闭环
- **决策**：
  - **一期（归入 `swarm-phase1`）**：立即落地 [workflow-task-tool-memo.md](../tools/workflow-task-tool-memo.md) Option 2——每个已发布的 `task` 型 Workflow 注册为一个标准虚拟工具（`wf__<slug>`），参数 Schema 由 `input_schema` 生成，与 MCP 共用 `platform/tool.Source`、共用 Guardrail 与 `evidence_id`；`agent` 绑定时严格区分管道（仅 `chat` 型）与工具（仅 `task` 型）。
  - **后期闭环（归入 `workflow-alignment`）**：逐步补齐 `transform`（确定性 JSONPath/正则转换）、`foreach`（批处理巡检循环）、`parallel`（并行分支）与 `HITL` 挂起恢复，对上层 Agent 调用完全透明。

### ADR-09：代码分析沙箱独立工具化（不耦合 `reactloop`）
- **决策**：借鉴 `harness9/internal/sandbox` 的容器隔离抽象，但定位为**独立、默认关闭、仅按需授权的只读数据分析 Tool（`sandbox_analyze`）**（归入 `workflow-alignment` 后期闭环），强制 `--network=none`、只读根文件系统、仅只读挂载当前 Run 的证据文件目录、CPU/内存/30s 超时硬配额，专门解决大日志/万行路由表统计分析问题。

### ADR-10：模块依赖拓扑与四层规范对齐
严格遵守 `CLAUDE.md`《跨模块调用规则》——跨模块只依赖下游 `api/` 包，组合根 `internal/app/server.go` 显式注入：

```mermaid
graph TD
    chat --> swarm
    chat --> workflow
    chat --> agent
    chat --> mcp
    chat --> rag
    chat --> provider

    swarm --> agent
    swarm --> skills
    swarm --> guardrail
    swarm --> workflow
    swarm --> edge
    swarm --> mcp
    swarm --> rag
    swarm --> provider

    workflow --> guardrail
    workflow --> mcp
    workflow --> rag
    workflow --> provider
    workflow --> agent

    agent --> provider
    agent --> mcp
    agent --> skills
    agent --> workflow
    agent --> guardrail

    guardrail --> mcp
    edge --> platform
    skills --> platform
    rag --> provider
    provider --> platform
    mcp --> platform
```

> **依赖无环自证**：`agent` 不依赖 `swarm`；`workflow` 不依赖 `swarm`；`guardrail` 只依赖 `mcp` 与 `platform`；`skills` 与 `edge` 只依赖 `platform`（及共享纯协议包 `pkg/swarmproto`）；`swarm` 位于 `chat` 之下、所有领域资产之上，全图严格 DAG 无环。  
> **注意 `agent` 与 `workflow` 的既有约束**：原 `CLAUDE.md` 中 `workflow → agent` 已存在，为避免 `agent ↔ workflow` 环路，**`agent` 绑定 `workflow_tool_ids` 延用 `workflow_id` 的既有做法——`agent` 不 import `workflow/api`，通过组合根注入窄接口或 DB FK RESTRICT 校验存在性**（与原 `agent/api/schema.go` 第 116 行先例完全一致）。

---

## 3. 全仓跨模块冻结核心契约

以下纯数据结构位于 `internal/platform/swarmtypes`（一期）并在二期无损提升/别名导出至 `pkg/swarmproto`（供 `cmd/edge-agent` 共用）：

```go
// AgentRole 一等公民 Agent 角色枚举。
type AgentRole string

const (
    RoleCoordinator AgentRole = "coordinator" // 总控规划与协同调度（Super）
    RoleSpecialist  AgentRole = "specialist"  // 领域专家（BGP/IS-IS/路由/拓扑/日志/告警/监控/变更）
    RoleReviewer    AgentRole = "reviewer"    // 独立评审与制衡专家（风险/安全/回滚审查）
    RoleEdgeDevice  AgentRole = "edge_device" // 二期：网络设备端分布式智能体
)

// RuntimeKind 位置透明执行形态。
type RuntimeKind string

const (
    RuntimeLocalReact      RuntimeKind = "local_react"     // 中心进程内升级版 reactloop
    RuntimeWorkflowBacked  RuntimeKind = "workflow_backed" // 中心确定性 workflow 包装
    RuntimeRemoteEdge      RuntimeKind = "remote_edge"     // 二期：远端设备 edge-agent
)

// RiskLevel 工具与护栏风险分级。
type RiskLevel string

const (
    RiskReadOnly   RiskLevel = "L0_READ_ONLY"   // 只读采集与查询
    RiskLowWrite   RiskLevel = "L1_LOW_WRITE"   // 低风险写/预检/工单更新
    RiskHighChange RiskLevel = "L2_HIGH_CHANGE" // 高危网络变更（强制评审 + HITL 审批）
)

// EvidenceEnvelope 全网同构证据信封（中心 MCP / TaskWorkflow / 二期设备 Agent 统一格式）。
type EvidenceEnvelope struct {
    EvidenceID      string    `json:"evidence_id"`       // ev_<ulid/snowflake>
    RunID           string    `json:"run_id"`
    ProducerAgentID string    `json:"producer_agent_id"` // 产出该证据的专家/设备 Agent ID
    DeviceID        string    `json:"device_id,omitempty"`
    SourceType      string    `json:"source_type"`       // mcp | workflow_tool | edge_agent | sandbox
    SourceTool      string    `json:"source_tool"`       // 工具全名（如 net__display_bgp_peer）
    ArgsJSON        string    `json:"args_json"`         // 脱敏后的入参 JSON
    Summary         string    `json:"summary"`           // 截断摘要（喂回 LLM 与前端展示）
    RawSHA256       string    `json:"raw_sha256"`        // 原始回显完整性摘要
    CollectedAt     time.Time `json:"collected_at"`      // UTC 采集时间
}

// AgentCard 统一能力画像（一期本地专家 + 二期设备 Agent 通用）。
type AgentCard struct {
    AgentID     string            `json:"agent_id"`
    Name        string            `json:"name"`
    Role        AgentRole         `json:"role"`
    RuntimeKind RuntimeKind       `json:"runtime_kind"`
    WhenToUse   string            `json:"when_to_use"`
    Labels      map[string]string `json:"labels,omitempty"` // 如 domain=bgp, vendor=huawei, region=east
    Online      bool              `json:"online"`           // 本地恒为 true，设备端由心跳驱动
}
```

---

## 4. 三期路线图与迁移号段总表

现有最新迁移：`00022_workflow_react_node.sql`。后续迁移号段严格按专题顺序预留：

| 专题目录 | 迁移号段 | 新增/改造核心表 | Spec 数量 | 定位 |
|---|---|---|---|---|
| [docs/changelog/swarm-phase1/](../changelog/swarm-phase1/) | `00023` ~ `00029` | `skills`、`agents` 升级 + `agent_skills` + `agent_mcp_servers`、`permission_groups` + `guardrail_rules` + `tool_evidences`、`agent_workflow_tools`、`swarm_teams` + `swarm_team_members`、`swarm_runs` + `swarm_plan_steps` + `swarm_hypotheses` + `swarm_findings` + `swarm_assist_requests`、`swarm_approvals` + `swarm_trace_events` | **14 篇**（9 后端 + 4 前端 + 1 全栈对话轨迹） | **一期核心**：升级 `reactloop`（搬迁 `harness9`）、专家库、护栏与证据、`task` 型 Workflow 工具化、黑板协同与决策审批审计、`/chat` 对话全链路轨迹可视化 |
| [docs/changelog/swarm-phase2-edge/](../changelog/swarm-phase2-edge/) | `00030` ~ `00032` | `edge_nodes` + `edge_heartbeats`、`edge_capability_tokens` + `edge_action_logs`、`tool_evidences` 与 `swarm_runs` 云边扩展列 | **8 篇**（6 后端/边端 + 2 前端） | **二期分布式**：`pkg/swarmproto`、mTLS 双向长连接网关、轻量设备端 `cmd/edge-agent`、零信任令牌与死人开关自动回滚 |
| [docs/changelog/workflow-alignment/](../changelog/workflow-alignment/) | `00033` ~ `00035` | `workflow_nodes` 类型加宽（`transform`/`foreach`/`parallel`）、`workflow_runs` HITL Checkpoint 列、`sandbox_executions` | **6 篇**（5 后端 + 1 前端） | **Workflow 闭环**：补齐批循环、并行、确定性转换、工作流审批恢复与独立无网代码分析沙箱 Tool |

---

## 5. 统一错误码扩展表（汇总同步 `CLAUDE.md`）

| 错误码 | HTTP 状态 | 所属模块 | 语义 |
|---|---|---|---|
| `SKILL_NAME_CONFLICT` / `SKILL_NOT_FOUND` / `SKILL_IN_USE` | 409 / 404 / 409 | `skills` | 技能名冲突 / 不存在 / 被 Agent 绑定不可删 |
| `GUARDRAIL_BLOCKED` | 403 | `guardrail` | 命中只读锁、工具白名单拒绝或参数高危正则拦截 |
| `PERMISSION_GROUP_IN_USE` | 409 | `guardrail` | 权限组正被 Agent 引用不可删 |
| `EVIDENCE_NOT_FOUND` / `EVIDENCE_CITATION_INVALID` | 404 / 422 | `guardrail` / `swarm` | 证据不存在 / 最终结论引用了伪造的 `evidence_id` |
| `SWARM_TEAM_NOT_PUBLISHED` / `SWARM_TEAM_INVALID` | 409 / 400 | `swarm` | 战队未发布或成员配置非法（如缺少 coordinator） |
| `SWARM_BUDGET_EXCEEDED` | 429 | `swarm` | 超过单次 Run 的最大跳数/最大专家调用/Token 预算 |
| `SWARM_APPROVAL_REQUIRED` / `SWARM_APPROVAL_EXPIRED` | 409 / 410 | `swarm` | Run 处于等待审批态或审批单已过期/已终态 |
| `EDGE_NODE_UNREACHABLE` / `EDGE_NODE_REVOKED` | 503 / 403 | `edge` | 设备 Agent 失联（绝不视为正常）/ 证书已吊销 |
| `EDGE_TOKEN_INVALID` / `EDGE_ROLLBACK_TRIGGERED` | 403 / 409 | `edge` | 变更能力令牌验签失败或过期 / 已触发本地自动回滚 |
| `WORKFLOW_WAIT_APPROVAL` / `WORKFLOW_RESUME_INVALID` | 202 / 409 | `workflow` | 工作流已挂起等待审批 / 非 waiting 态不可恢复 |
