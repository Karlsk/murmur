# Research & Three-Way Alignment — Spec 10 前端 Skill 与安全护栏

2026-12-16 · 基线 `main @ b00a7e7` · [spec.md](spec.md) · [impl_spec_10](../../docs/changelog/swarm-phase1/impl_spec_10_frontend_skills_guardrail.md)

## 1. 基线与前置核实

- **前端构建基线**：`cd web && npm run type-check && npm run build` 已通过（`vue-tsc --noEmit` + `vite build`，0 错误，1.86s）。
- **后端前置接口核实**：
  - `internal/skills/handler/handler.go`：已挂载 `POST/GET/GET:id/PUT:id/DELETE:id` 于 `/api/v1/skills`。名称校验正则 `^[a-z0-9][a-z0-9_-]{0,63}$`，列表走 `OKWithOffset`（不含 `body`），详情与增改返回 `SkillDetailSchema`（含 `body` 与 `version`），删除被引用返 `409 SKILL_IN_USE`。
  - `internal/guardrail/handler/handler.go`：已挂载 `POST/GET/GET:id/PUT:id/DELETE:id` 与 `POST /:id/evaluate` 于 `/api/v1/permission-groups`，以及 `GET /api/v1/evidences/:evidenceId`。列表项含 `rule_count` 不含 `rules`；详情含 `rules[]`；Upsert 要求 `rules` 必填（可为空数组 `[]`，最多 100 条），`arg_regex` 由 Go RE2 校验；删除被引用返 `409 PERMISSION_GROUP_IN_USE`。
- **本仓前端底座核实**：
  - `web/src/components/{HifyTable,HifyFormDialog,PageHeader}.vue`
  - `web/src/composables/{useConfirm,useBreakpoint}.ts`
  - `web/src/utils/{request,notify,markdown}.ts`（`mdRender` 已内置 `marked` + `DOMPurify` XSS 净化）
  - `web/src/assets/styles/tokens.css`（全量 `--hf-*` 语义 token）
  - 侧边栏菜单硬编码在 `web/src/App.vue`（L16–L46），路由定义在 `web/src/router/index.ts`。

## 2. 三方差异核对（外部参考 ↔ 本仓代码 ↔ Spec 10）

| 维度 | 外部参考（`pml-langgraph-agent/agent-web`） | 本仓现状与 Spec 10 冻结契约 | 决策 |
|---|---|---|---|
| Skill 寻址与编辑 | 按 `name` 寻址，`PATCH /skills/{name}`，带磁盘同步、目录对账与 LLM 生成草稿弹窗 | 按字符串 `id` 寻址，`PUT /api/v1/skills/:id` 全量更新，自动递增 `version` | **仅借鉴**编辑弹窗异步拉取 `body` 的 generation 防竞态与名称正则提示；**彻底剥离**磁盘同步、目录对账、LLM 生成草稿及 PATCH 语义 |
| Skill Markdown 预览 | 仅提供只读 `<pre>` 文本查看弹窗 | Spec 10 §3.1 要求编辑弹窗内支持分栏或切换预览 Markdown，复用 `web/src/utils/markdown.ts` | 在 `SkillEditorDialog.vue` 提供「编辑 / 分栏 / 预览」切换，使用 `mdRender` 净化渲染 |
| PermissionGroup 规则 | 仅支持 `tool_names` 多选下拉 | 本仓升级为 `safety_mode` + 优先级规则行表（`priority`/`tool_pattern`/`risk_level`/`action`/`arg_regex`/`reason`/`enabled`）+ 干跑试算器 `/evaluate` | 完全按本仓 `internal/guardrail/api/schema.go` 实现规则表格编辑器、一键网络运维只读护栏模板（Go RE2 合法正则）与试算器弹窗 |
| 样式与组件体系 | `WebAgent*` 私有组件 + `--color-*` / `--radius-*` 变量 | 本仓 `PageHeader` / `HifyTable` / `HifyFormDialog` / `useConfirm` + `--hf-*` 语义 token | 100% 使用本仓组件与 `--hf-*` 变量，零硬编码色值 |
| 错误弹窗处理 | `request` 层统一提示 | 本仓 `request.ts` 对 4xx/5xx 已在拦截器自动 `ElMessage.error(error.response?.data?.error?.message)` | `useConfirm` 与表单提交失败不再重复弹 toast；409 冲突文案由后端 `SKILL_IN_USE`/`PERMISSION_GROUP_IN_USE` 准确提供，确认框内提前说明引用限制 |
