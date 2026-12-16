# Tasks — Swarm Phase 1 spec 10 前端 Skill 技能库与安全护栏/权限组管理页

**Input**: [spec.md](spec.md) · [plan.md](plan.md) · [research.md](research.md) · [contracts/frontend-api.md](contracts/frontend-api.md) · [quickstart.md](quickstart.md)

**Tests**: 本仓前端无单测框架（见 `web/package.json`），自动化门禁为 `cd web && npm run type-check && npm run build`、零硬编码色值 grep、零后端触碰检查，以及 `quickstart.md` 手工冒烟清单。

## Phase 1: Setup & API 契约层

- [X] T001 [P] 新增 Skills API 模块 `web/src/api/skills.ts`，对齐 `specs/026-frontend-skills-guardrail/contracts/frontend-api.md` 的 `SkillSummary` / `SkillDetail` / `SkillSaveData`、命名正则常量及 `getSkillList` / `getSkill` / `createSkill` / `updateSkill` / `deleteSkill`。
- [X] T002 [P] 新增 Guardrail API 模块 `web/src/api/guardrail.ts`，对齐 `specs/026-frontend-skills-guardrail/contracts/frontend-api.md` 的 `SafetyMode` / `RiskLevel` / `GuardrailAction` / `PermissionGroupItem` / `PermissionGroupDetail` / `GuardrailRuleSaveData` / `PermissionGroupSaveData` / `EvaluateGuardrailData` / `EvaluateGuardrailResult` / `EvidenceDetail` 及全部请求方法。

## Phase 2: User Story 1 — Skill 技能库管理页（P1 🎯 MVP）

**Goal**: 交付 `/skills` 列表页与 Markdown 编辑/预览弹窗，完整打通创建、编辑（含版本号反馈与异步防竞态）、启停与删除（含 409 `SKILL_IN_USE` 处理）。

- [X] T003 [US1] 新增 Skill 编辑器弹窗 `web/src/views/skills/SkillEditorDialog.vue`：支持创建/编辑双态、编辑打开异步加载 `getSkill(id)` 的 generation 防竞态、名称正则与长度校验、编辑/分栏/预览三模式（复用 `web/src/utils/markdown.ts` 的 `mdRender`）、PUT 显式回传 `enabled`、保存成功后提示最新版本号（`vN`），全部样式仅用 `--hf-*` token。
- [X] T004 [US1] 新增 Skill 技能库列表页 `web/src/views/skills/SkillList.vue`：复用 `PageHeader`、`HifyTable`（列：等宽 `name` 标签、`description`、`vN` 版本号、`enabled`、`updated_at`（窄屏 `hideBelow`）、编辑/删除操作）与 `useConfirm` 删除流程（409 `SKILL_IN_USE` 由统一拦截器提示不重复弹窗）。

## Phase 3: User Story 2 — 安全护栏与权限组管理页（P1）

**Goal**: 交付 `/guardrails` 列表页与规则优先级表格编辑器弹窗，支持 `safety_mode` 三态语义徽标、动态增删规则行与一键网络运维只读护栏模板（Go RE2 合法正则）。

- [X] T005 [US2] 新增权限组规则编辑弹窗 `web/src/views/guardrail/GuardrailRuleEditorDialog.vue`：支持创建/编辑双态（编辑异步加载 `getPermissionGroup(id)` 防竞态）、`safety_mode` 三选一说明、规则优先级表格动态增删行（`priority` / `tool_pattern` / `risk_level` / `action` / `arg_regex` / `reason` / `enabled`，上限 100 条，空传 `[]`）及「一键填入网络运维只读护栏模板」按钮（预填只读放行 + `undo`/`reset bgp`/`reboot`/`shutdown`/`delete`/`format` RE2 拦截正则），全部样式仅用 `--hf-*` token。
- [X] T006 [US2] 新增权限组列表页 `web/src/views/guardrail/PermissionGroupList.vue`：复用 `PageHeader`、`HifyTable`（列：`name`、`safety_mode` 绿锁/琥珀/红警徽标、`rule_count`、`description`、`updated_at`（窄屏 `hideBelow`）、试算/编辑/删除操作）与 `useConfirm` 删除流程，联动规则编辑弹窗与干跑试算器弹窗。

## Phase 4: User Story 3 — 护栏干跑试算器弹窗（P1）

**Goal**: 交付无副作用的护栏干跑试算器弹窗，支持输入工具名与参数 JSON、快捷示例、调用 `/evaluate` 并清晰呈现 `allow`/`ask`/`deny` 判定及命中明细。

- [X] T007 [US3] 新增护栏干跑试算器弹窗 `web/src/views/guardrail/GuardrailEvaluateDialog.vue`：展示目标权限组名与 `safety_mode`、提供只读/高危快捷测试示例按钮、前端校验参数为合法 JSON 对象（空按 `{}`）、调用 `evaluatePermissionGroup` 实时渲染判定徽标（`allow`/`ask`/`deny`）、风险等级、判定原因、命中规则与 `builtin_triggered` 内置防呆高亮、`candidate_names` 候选匹配名，全部样式仅用 `--hf-*` token。

## Phase 5: 路由登记、侧边栏接入与门禁验收

- [X] T008 注册 `/skills` 与 `/guardrails` 路由和侧边栏入口：更新 `web/src/router/index.ts`（`meta.title` 分别为「技能库」与「安全护栏」）与 `web/src/App.vue`（深色侧边栏 `<el-menu>` 新增两项入口及图标引入）。
- [X] T009 [P] 同步文档：更新 `web/README.md` 目录结构记录新增 API 与 views，更新 `docs/changelog/swarm-phase1/impl_spec_10_frontend_skills_guardrail.md` 状态头。
- [X] T010 按 `specs/026-frontend-skills-guardrail/quickstart.md` 执行全量前端验收门：`cd web && npm run type-check && npm run build`、新增文件硬编码色值 grep 为空、`internal/` 与 `migrations/` 零修改检查、`git diff --check`，输出验收报告与人工冒烟清单（未经授权不自动 commit/push）。

## Dependencies & Execution Order

T001、T002 可并行 → US1（T003 → T004）与 US2/US3（T005、T007 → T006）可分别按模块推进 → T008 接通路由与侧边栏 → T009 同步文档 → T010 全量验收。

## Implementation Strategy

先完成 API 模块（T001–T002），再依次落地 Skill 技能库页面（US1）和安全护栏/权限组页面及试算器（US2–US3），最后接入路由侧边栏并过全量前端编译与色值门禁。可提交节点：`feat(web): Skill 技能库与安全护栏/权限组管理页面`（按用户偏好将代码与文档拆开 commit）。
