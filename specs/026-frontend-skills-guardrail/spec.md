# Feature Specification — 前端 Skill 技能库与安全护栏/权限组管理页

**Feature Branch** `026-frontend-skills-guardrail` · **Created** 2026-12-16 · **Status** 待任务评审

**Input** [Swarm Phase 1 impl_spec_10_frontend_skills_guardrail.md](../../docs/changelog/swarm-phase1/impl_spec_10_frontend_skills_guardrail.md)（纯前端交付，零后端改动、零迁移）。为管理员和网络运维人员提供 Skill 技能资产管理页（`/skills`）与安全护栏/权限组管理页（`/guardrails`），覆盖增删改查、Markdown 实时预览、规则优先级表格配置、一键网络运维护栏模板及护栏干跑试算器。

## Clarifications

### Session 2026-12-16

- 无未决契约冲突。侧边栏导航在本仓由 `web/src/App.vue` 与 `web/src/router/index.ts` 共同维护；外部参考 `pml-langgraph-agent` 的磁盘同步、目录对账、LLM 生成草稿及按名称寻址的 PATCH 端点明确剥离，严格对接本仓 `/api/v1/skills` 与 `/api/v1/permission-groups`（含 `/evaluate`）。

## User Scenarios & Testing *(mandatory)*

### User Story 1 - 管理 Skill 技能库与 Markdown 正文 (Priority: P1)

运维人员希望在控制台集中查看、创建、编辑、启停和删除可复用运维 SOP（`SKILL.md`），并在编辑时实时预览 Markdown 排版与确认最新版本号。

**Why this priority**: Skill 技能资产是专家渐进披露（`use_skill`）的前置配置入口，列表与编辑弹窗构成最基础的管理闭环。

**Independent Test**: 独立访问 `/skills`，完成新建 Skill → 列表展示等宽名称、`v1` 版本、启停态与更新时间 → 编辑正文切换分栏/预览并保存确认提示 `v2` → 删除未引用 Skill 成功，删除被 Agent 引用的 Skill 时展示冲突提示且保留原行。

**Acceptance Scenarios**:

1. **Given** 已登录控制台进入 `/skills`，**When** 页面加载，**Then** 表格展示技能名称（等宽标签）、描述、版本号（`v1`/`v2`）、启停态、更新时间及编辑/删除操作，并支持偏移分页与空态展示。
2. **Given** 点击「新建技能」，**When** 输入符合命名规范的名称、描述、Markdown 正文并切换「编辑 / 预览 / 分栏」模式，**Then** 预览区安全渲染 Markdown；提交后创建成功、弹窗关闭、列表刷新并提示创建后的版本号。
3. **Given** 点击某条技能的「编辑」，**When** 弹窗打开异步加载完整 `body` 后修改正文或停用状态并保存，**Then** 整体提交保留 `enabled` 状态，成功后提示最新版本号（正文或描述变化时版本递增）并刷新列表。
4. **Given** 某技能正被 Agent 绑定，**When** 点击「删除」并确认，**Then** 收到 409 引用冲突提示（提示先解绑或改为停用），不重复弹窗，且该技能留在列表中。

---

### User Story 2 - 管理安全护栏与权限组规则链 (Priority: P1)

安全管理员希望配置命名权限组及其默认安全模式（强只读 / 写前审批 / 放行）和按优先级排序的参数级规则链，并能一键填入网络运维只读护栏模板降低误配成本。

**Why this priority**: 权限组与参数护栏是防止高危运维命令（如 `undo`、`reset bgp`、`reboot`、`shutdown`）误执行的核心安全配置面。

**Independent Test**: 独立访问 `/guardrails`，新建权限组并点击「一键填入网络运维只读护栏模板」→ 增删与调整规则优先级 → 保存并再次打开编辑验证规则按优先级回填 → 删除被引用权限组展示 409 冲突提示。

**Acceptance Scenarios**:

1. **Given** 已登录控制台进入 `/guardrails`，**When** 页面加载，**Then** 表格展示权限组名称、`safety_mode` 语义徽标（`STRICT_READ_ONLY` 绿色安全锁 / `APPROVAL_ON_WRITE` 琥珀色 / `PERMISSIVE` 红色警示）、规则数、描述、更新时间及试算/编辑/删除操作。
2. **Given** 打开权限组新建/编辑弹窗，**When** 点击「一键填入网络运维只读护栏模板」，**Then** 规则表自动填入典型只读放行规则与 `undo`/`reset bgp`/`reboot`/`shutdown`/`delete`/`format` 高危参数拦截规则，用户可继续增删行、编辑 `priority` / `tool_pattern` / `risk_level` / `action` / `arg_regex` / `reason` / `enabled`。
3. **Given** 规则表包含非法正则表达式，**When** 点击保存，**Then** 后端返回校验错误提示并保持弹窗打开，保留用户已编辑的规则行供修正。
4. **Given** 权限组规则为空数组，**When** 保存权限组，**Then** 请求显式发送 `rules: []` 并保存成功；编辑已存在权限组时先加载完整规则链并按优先级回填。

---

### User Story 3 - 护栏干跑试算器验证策略命中 (Priority: P1)

运维和安全人员希望在不真正调用外部工具的前提下，输入任意工具名与参数 JSON，即时验证某个权限组的最终判定结果（`allow` / `ask` / `deny`）及命中依据。

**Why this priority**: 试算器是验证护栏规则与内置高危防呆是否符合预期的唯一离线手段，直接决定运维上线前信心。

**Independent Test**: 在 `/guardrails` 点击目标权限组的「试算」，分别输入只读命令（如 `display bgp peer`）与高危命令（如 `reset bgp all`），确认返回与高亮展示 `allow` 与 `deny` 判定、风险等级、命中规则或内置防呆标记及候选匹配工具名。

**Acceptance Scenarios**:

1. **Given** 在 `/guardrails` 点击某权限组的「试算」打开试算器弹窗，**When** 输入合法 `tool_name` 与参数 JSON 并点击「试算」，**Then** 调用干跑评估接口并即时展示 `allow`（绿）/ `ask`（琥珀）/ `deny`（红）判定徽标、风险等级、判定原因、命中规则/模式、是否触发内置防呆及候选匹配工具名列表。
2. **Given** 试算器中参数输入框留空，**When** 点击「试算」，**Then** 按空对象 `{}` 发送请求并返回评估结果；若输入非合法 JSON 对象，则前端拦截并给出清晰格式错误，不发起无效请求。
3. **Given** 处于 `STRICT_READ_ONLY` 且配置只读模板的权限组，**When** 试算只读工具调用（如 `display bgp peer`）与高危调用（如 `reset bgp all`），**Then** 前者显示 `allow`，后者显示 `deny` 并给出具体拦截原因或内置防呆提示。

---

### Edge Cases

- 编辑弹窗打开后若用户快速关闭或切换到另一条记录，晚返回的详情响应不得覆盖当前弹窗表单内容（防竞态）。
- 列表为空时展示标准空态；请求失败由统一请求层提示错误，业务组件不重复弹出错误提示。
- Skill 名称不符合 `^[a-z0-9][a-z0-9_-]{0,63}$`、正文超长或为空时，提交前在表单字段级明确提示。
- 权限组规则数达到 100 条上限时禁止继续新增规则行；每条规则 `tool_pattern` 为空或 `priority` 超出 `1~10000` 时表单校验拦截。
- 窄屏（`≤992px`）下通过既有 `hideBelow` 隐藏次要时间列，侧边栏折叠状态下 `/skills` 与 `/guardrails` 图标与悬停标题正常展示。

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: 系统 MUST 在主导航侧边栏与路由中提供 `/skills`（技能库）和 `/guardrails`（安全护栏）两个受登录态保护的管理页面入口，且与面包屑和浏览器标题联动。
- **FR-002**: Skill 管理页 MUST 以偏移分页表格展示 `name`（等宽标签）、`description`、`version`（`vN`）、`enabled`、`updated_at` 及编辑/删除操作。
- **FR-003**: Skill 编辑器弹窗 MUST 支持创建与编辑（编辑前异步加载完整 `body` 并防竞态），校验名称格式与必填字段，提供 Markdown 编辑/预览/分栏切换（安全净化渲染），提交 PUT 时显式保留 `enabled`，保存后反馈最新版本号。
- **FR-004**: Skill 删除操作 MUST 经统一危险确认流程执行；遇到 `409 SKILL_IN_USE` 引用冲突时清晰呈现失败提示且保留数据行，不重复弹错。
- **FR-005**: 安全护栏页 MUST 以偏移分页表格展示权限组 `name`、`safety_mode` 三态语义徽标（绿锁 / 琥珀 / 红警）、`rule_count`、`description`、`updated_at` 及试算/编辑/删除操作。
- **FR-006**: 权限组规则编辑弹窗 MUST 支持权限组基础信息与规则链的整体保存（始终传 `rules` 数组，上限 100 条），支持动态增删规则行并编辑 `priority`、`tool_pattern`、`risk_level`、`action`、`arg_regex`、`reason`、`enabled`。
- **FR-007**: 权限组规则编辑弹窗 MUST 提供「一键填入网络运维只读护栏模板」操作，预填常用只读放行规则与 `undo` / `reset bgp` / `reboot` / `shutdown` / `delete` / `format` 拦截规则，且所有预填正则均兼容后端正则引擎。
- **FR-008**: 护栏干跑试算器弹窗 MUST 支持输入 `tool_name` 与参数 JSON（空按 `{}`，校验合法 JSON 对象）、快捷填充示例、调用干跑接口，并清晰展示最终 `allow / ask / deny` 判定、风险等级、原因、命中规则/内置防呆标记与候选工具名。
- **FR-009**: 所有新增页面与弹窗的视觉样式 MUST 严格使用设计系统 `--hf-*` 语义 CSS 变量，零硬编码色值，且不修改任何后端代码或数据库迁移。

### Key Entities

- **Skill（运维技能）**: 具唯一规范化名称、描述、Markdown 正文、自增版本号、启停状态与时间戳的可复用 SOP 资产。
- **PermissionGroup（安全权限组）**: 具唯一名称、描述、默认安全模式（`STRICT_READ_ONLY` / `APPROVAL_ON_WRITE` / `PERMISSIVE`）及下挂按优先级排序的护栏规则列表。
- **GuardrailRule（护栏规则）**: 隶属权限组，包含优先级、工具名通配模式、风险等级、动作（`allow`/`ask`/`deny`）、参数匹配正则、拦截原因与启用开关。
- **EvaluateResult（护栏试算结果）**: 针对指定权限组、工具名和参数 JSON 的干跑评估结论，包含最终动作、风险等级、原因、命中规则标识/模式、内置防呆标志与候选工具名。

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: 前端全量类型检查与生产构建一次性零报错通过，所有新增路由与组件正常打包产出。
- **SC-002**: 全部新增前端视图和组件文件中硬编码色值数量为 0，100% 复用既有表格、弹窗、确认框、请求与 Markdown 净化底座。
- **SC-003**: 管理员可在 `/skills` 完整走通新建、分栏预览编辑并见版本号递增、以及 409 冲突提示保留列表状态。
- **SC-004**: 管理员可在 `/guardrails` 一键填入网络运维护栏模板保存权限组，并在试算器中一次验证只读命令返回 `allow`、高危命令返回 `deny`。

## Assumptions

- 后端 spec 02（`internal/skills`）与 spec 04（`internal/guardrail`）已合入 `main` 并通过验收，所有 REST 端点均已挂载在 `/api/v1`。
- 本篇仅交付纯前端页面与 API 层，不包含 Agent 专家扩展页与单专家试跑工作台（归 spec 11）、群智战队工作台（归 spec 12/13）及后端任何改动。
