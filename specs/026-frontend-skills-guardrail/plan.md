# Implementation Plan — Spec 10 前端 Skill 技能库与安全护栏/权限组管理页

**Branch**: `026-frontend-skills-guardrail` | **Date**: 2026-12-16 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/026-frontend-skills-guardrail/spec.md` and [impl_spec_10_frontend_skills_guardrail.md](../../docs/changelog/swarm-phase1/impl_spec_10_frontend_skills_guardrail.md)

## Summary

纯前端交付（零后端改动、零迁移）：新增 `skills` 与 `guardrail` 两个 TypeScript API 模块、Skill 技能库管理页与 Markdown 分栏预览编辑器弹窗、安全护栏与权限组管理页（含规则优先级行编辑器、一键网络运维只读护栏模板及干跑试算器弹窗），并在 `router/index.ts` 与 `App.vue` 登记 `/skills` 和 `/guardrails` 路由及侧边栏入口。全部视觉样式严格使用 `web/src/assets/styles/tokens.css` 的 `--hf-*` 语义变量。

## Technical Context

- **技术栈**：Vue 3.5（`<script setup lang="ts">`）+ TypeScript 5.9 + Element Plus 2.14（全量引入）+ `@element-plus/icons-vue` + Vite 8.2 + axios + `marked` + `dompurify`（经 `@/utils/markdown`）。不新增任何 npm 依赖。
- **数据层**：纯 REST 调用 `/api/v1/skills*`、`/api/v1/permission-groups*`、`/api/v1/evidences/:evidenceId`，走 `@/utils/request`（自动拆信封、统一错误 toast、HttpOnly cookie）。
- **验证门禁**：`cd web && npm run type-check && npm run build` 零错误；静态 grep 校验新增文件零硬编码色值、零 `internal/`/`migrations/` 变更、零未净化 `v-html`。

## Constitution Check

| 宪章原则 | 检查结果 | 说明 |
|---|---|---|
| I. Simplicity First | ✅ 通过 | 复用既有 `PageHeader`/`HifyTable`/`HifyFormDialog`/`useConfirm`/`mdRender`，无多余抽象或新依赖 |
| II. 模块化与单向依赖 | ✅ 通过 | `views → api → utils/request`，无反向/循环依赖，零触碰 `internal/` |
| III. 统一 LLM 接入层 | ✅ N/A | 纯前端配置页，不直接调用 LLM |
| IV. SSE 流式链路 | ✅ N/A | 本篇全为 REST 配置与干跑接口 |
| V. 数据库纪律 | ✅ 通过 | 零迁移，不修改 `migrations/` |
| VI. 可观测与成本护栏 | ✅ 通过 | 前端直接支撑安全护栏策略配置与试算验证 |
| VII. 统一契约与安全基线 | ✅ 通过 | snake_case、ID 字符串、空数组 `[]`、`mdRender` DOMPurify 净化、零硬编码色值 |

## Project Structure

### Documentation (this feature)

```text
specs/026-frontend-skills-guardrail/
├── spec.md
├── plan.md
├── research.md
├── quickstart.md
├── contracts/frontend-api.md
├── checklists/requirements.md
└── tasks.md
```

### Source Code (repository root)

| Spec §2 交付物 | 落位路径 | 职责说明 |
|---|---|---|
| 1. Skills & Guardrail API 模块 | `web/src/api/skills.ts`<br>`web/src/api/guardrail.ts` | 对齐后端 `internal/{skills,guardrail}/api/schema.go` 的 TS 类型、校验常量与 REST 请求方法 |
| 2. Skill 技能库页面 | `web/src/views/skills/SkillList.vue`<br>`web/src/views/skills/SkillEditorDialog.vue` | 列表（等宽名称、`vN`、`enabled`、`updated_at`、409 删除冲突处理）+ 编辑器弹窗（异步拉 `body` 防竞态、编辑/分栏/预览切换、复用 `mdRender`、保存展示最新版本号） |
| 3. 安全护栏与权限组页面 | `web/src/views/guardrail/PermissionGroupList.vue`<br>`web/src/views/guardrail/GuardrailRuleEditorDialog.vue`<br>`web/src/views/guardrail/GuardrailEvaluateDialog.vue` | 列表（`safety_mode` 绿/琥珀/红语义徽标、`rule_count`）+ 规则优先级表格编辑器（动态增删行 + 一键网络运维只读护栏模板，Go RE2 合法正则）+ 护栏干跑试算器弹窗（JSON 校验、快捷用例、判定/命中/内置防呆/候选名展示） |
| 4. 路由与侧边栏导航登记 | `web/src/router/index.ts`<br>`web/src/App.vue` | 注册 `/skills`、`/guardrails` 路由与深色侧边栏导航菜单项 |
| 5. 前端文档同步 | `web/README.md`<br>`docs/changelog/swarm-phase1/impl_spec_10_frontend_skills_guardrail.md` | 更新目录结构事实源与 spec 10 状态头 |

### 参考代码吸收与剥离映射

1. **借鉴交互模式**：参考 `pml-langgraph-agent/agent-web/src/views/skill/{SkillList,SkillContentDialog}.vue` 的编辑前异步拉取正文 generation 防竞态逻辑、名称正则 `^[a-z0-9][a-z0-9_-]*$` 前端校验；参考 `PermissionGroupList.vue` 列表管理动线。
2. **严格复用本仓底座**：`PageHeader`、`HifyTable`、`HifyFormDialog`（或按复杂表格表单需要使用受控 `el-dialog` 并沿用同样关闭重置语义）、`useConfirm`、`useBreakpoint`、`utils/request.ts`、`utils/notify.ts`、`utils/markdown.ts` 与 `tokens.css` `--hf-*` 语义变量。
3. **明确剥离红线**：绝不搬迁 `pml` 的磁盘同步、目录对账、LLM 自动生成正文弹窗、`PATCH /skills/{name}`、`WebAgent*` 组件和 `--color-*` 变量；绝不修改 `internal/` 或 `migrations/`。

## Complexity Tracking

无架构违例，无需额外复杂度登记。
