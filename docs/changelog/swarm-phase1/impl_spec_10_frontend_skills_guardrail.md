# Swarm Phase 1 实现 spec 10：前端——Skill 技能库与安全护栏/权限组管理页

> **状态**：待实施 ｜ **端**：前端（Vue 3 + TS + Element Plus） ｜ **预估**：1.5 人天  
> **上位契约**：[api_contract.md](./api_contract.md)（§1.1 / §1.3）、`web/README.md`（设计系统 `--hf-*` 语义 token、零硬编码色值）  
> **前置依赖**：spec 02、spec 04  
> **迁移假设**：零迁移（纯前端交付，禁触 `internal/` 与 `migrations/`）

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 参考说明 |
|---|---|---|
| Skill 列表与正文弹窗交互 | `/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/agent-web/src/views/skill/SkillList.vue`<br>`/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/agent-web/src/views/skill/SkillContentDialog.vue` | 参考 Skill 列表字段、Markdown 正文编辑与版本展示 |
| PermissionGroup 列表交互 | `/Users/gaorenjie/Documents/Coding/Company/pml-langgraph-agent/agent-web/src/views/settings/PermissionGroupList.vue` | 参考权限组配置形态，升级增加 `safety_mode` 与参数正则规则行编辑器 |
| 本仓现有组件与风格基线 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/web/src/components/{HifyTable,HifyFormDialog,PageHeader}.vue`<br>`/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/web/src/views/mcp/McpServerList.vue` | 严格复用 `HifyTable`、`HifyFormDialog`、`useConfirm` 与 `utils/request.ts` |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | Skills & Guardrail TypeScript API 模块 | `web/src/api/skills.ts`<br>`web/src/api/guardrail.ts` |
| 2 | Skill 技能库页面（列表 + 版本号/启停态 + Markdown 编辑器弹窗 + 409 `SKILL_IN_USE` 提示） | `web/src/views/skills/SkillList.vue`<br>`web/src/views/skills/SkillEditorDialog.vue` |
| 3 | 安全护栏与权限组页面（列表 + 规则优先级表格编辑器 + **护栏干跑试算器弹窗**调 `/evaluate`） | `web/src/views/guardrail/PermissionGroupList.vue`<br>`web/src/views/guardrail/GuardrailRuleEditorDialog.vue`<br>`web/src/views/guardrail/GuardrailEvaluateDialog.vue` |
| 4 | 路由与侧边栏导航登记（`/skills`、`/guardrails`） | `web/src/router/index.ts` |

---

## 3. 核心交互规格

1. **Skill 管理页（`/skills`）**：
   - 列：`name`（等宽字体标签）、`description`、`version`（`v1`/`v2`）、`enabled`、`updated_at`、操作（编辑/删除）；
   - 编辑弹窗支持分栏或切换预览 Markdown（复用现有 `web/src/utils/markdown.ts`），保存时展示更新后的版本号。
2. **安全护栏与权限组页（`/guardrails`）**：
   - 权限组卡片/表格展示 `safety_mode` 徽标（`STRICT_READ_ONLY` 绿色安全锁 / `APPROVAL_ON_WRITE` 琥珀色 / `PERMISSIVE` 红色警示）；
   - 规则编辑弹窗支持动态增删规则行（`priority`、`tool_pattern`、`risk_level`、`action: allow/ask/deny`、`arg_regex`、`reason`），内置“一键填入网络运维只读护栏模板”按钮（预填拦截 `undo`/`reset bgp`/`reboot`/`shutdown` 等常用正则）；
   - **护栏试算器**：输入任意 `tool_name` 与参数 JSON，点击「试算」实时展示命中规则与最终 `allow / ask / deny` 判定结果。

---

## 4. 验收门

- [ ] `cd web && npm run type-check && npm run build` 全绿；
- [ ] 新增代码无硬编码色值（仅使用 `--hf-*` CSS 变量）；
- [ ] 手动冒烟：创建/编辑/删冲突（409）Skill、创建权限组并添加参数正则规则、护栏试算器验证放行 `display bgp peer` 且拦截 `reset bgp all`；
- [ ] 可提交节点：`feat(web): Skill 技能库与安全护栏/权限组管理页面`。
