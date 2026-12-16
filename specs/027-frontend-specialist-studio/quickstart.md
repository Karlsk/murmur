# Quickstart & Verification — Spec 11

## 自动化门禁

```bash
cd web && npm run type-check && npm run build
grep -rnE '(#[0-9a-fA-F]{3,8}\b|rgba?\(|hsla?\()' web/src/api/agent.ts web/src/views/agent/ || echo "CLEAN"
git diff --name-only HEAD -- internal/ migrations/
git diff --check
```

## 人工冒烟清单

1. 进入 `/agent`，切换顶部 5 个角色 Tab（全部 / 主控 / 领域专家 / 评审 / 设备），确认列表按 `role` 过滤且回到第 1 页。
2. 点击「创建 Agent」，在抽屉中分别创建：
   - `coordinator`（总控）
   - `specialist`（BGP 专家：配置 `when_to_use` + `labels`、绑定 MCP Server + 精细工具 + Skill + 已发布 `task` 型 Workflow，核对虚拟工具名 `wf__<id>` 与入参预览、绑定 `STRICT_READ_ONLY` 权限组与 `max_rounds`，核对顶部有效权限摘要）
   - `reviewer`（变更评审专家）
3. 核对「基础与专长」中对话管道工作流下拉仅显示已发布的 `chat` 型工作流，「能力授权」中任务工作流工具多选仅显示已发布的 `task` 型工作流。
4. 在专家行点击「试跑」，输入排障问题执行，核对终答、`llm_call` / `tool_call` / `tool_result` 折叠瀑布流；若工具结果含 `evidence_id`，点击徽标确认侧滑展示原始证据详情。
5. 点击「历史」打开 `AgentTraceDrawer`，核对游标分页加载与切换查看历史 Trace 详情。
