# Quickstart Validation Guide — Spec 10 前端 Skill 与安全护栏

从仓库根目录执行。需要 Node.js / npm（`web/node_modules` 已安装）；手工冒烟需要后端服务与本地 PG/Redis 就绪（`make start`）。

## 1. 自动化门禁（必过）

```bash
# 1. 类型检查与生产构建
cd web && npm run type-check && npm run build && cd ..

# 2. 硬编码色值检查（新增/修改文件不得出现 #hex / rgb( / rgba( / hsl(）
git grep -nE '(#[0-9a-fA-F]{3,8}\b|rgba?\(|hsla?\()' -- \
  web/src/api/skills.ts web/src/api/guardrail.ts \
  web/src/views/skills/ web/src/views/guardrail/

# 3. 确认未触碰后端与迁移
git diff --name-only HEAD -- internal/ migrations/

# 4. 格式与空白检查
git diff --check
```

预期：命令 1 退出码 0；命令 2 无输出（退出码 1）；命令 3 无输出；命令 4 无输出。

## 2. 手工冒烟路径（`make start` 后）

1. **导航与权限**：登录控制台，确认左侧深色侧边栏出现「技能库」（`/skills`）与「安全护栏」（`/guardrails`），折叠侧边栏后图标正常显示，顶栏面包屑与浏览器标签标题随路由切换。
2. **Skill 技能库（`/skills`）**：
   - 新建技能 `bgp-flap-triage`，填写描述与含标题/代码块/列表的 Markdown 正文，在弹窗内切换「编辑 / 分栏 / 预览」确认 Markdown 渲染正确；保存后提示包含 `v1`，列表出现等宽名称、`v1` 标签与启用态。
   - 点击「编辑」确认自动回填完整正文，修改正文并保存，确认提示包含 `v2` 且列表版本更新为 `v2`；再次编辑关闭「启用」开关并保存，确认状态切为「停用」。
   - 将该 Skill 绑定至任意 Agent 后回到 `/skills` 点击「删除」，确认弹出 409 引用冲突提示且列表保留该行；解绑后再删除成功。
3. **安全护栏与权限组（`/guardrails`）**：
   - 点击「新建权限组」，输入名称 `netops-readonly`，选择 `STRICT_READ_ONLY`，点击「一键填入网络运维只读护栏模板」，确认规则表自动填入只读放行与 `undo`/`reset bgp`/`reboot`/`shutdown`/`delete`/`format` 高危拦截规则；保存后列表出现绿色安全锁徽标与对应规则数。
   - 点击「编辑」确认规则按优先级回填，尝试填写非法正则 `[unclosed` 点击保存，确认报错且弹窗保持打开不丢内容；修正后保存成功。
   - 点击「试算」打开干跑试算器：
     - 输入工具名 `s1__display_bgp_peer`、参数 `{"cmd":"display bgp peer"}`，点击「试算」→ 展示绿色 `allow` 判定、风险等级 `L0_READ_ONLY` 及命中规则。
     - 输入工具名 `s1__cli_exec`、参数 `{"cmd":"reset bgp all"}`，点击「试算」→ 展示红色 `deny` 判定及拦截原因/内置防呆标记。
   - 绑定到任意 Agent 后删除该权限组确认 409 冲突提示；解绑后删除成功。
