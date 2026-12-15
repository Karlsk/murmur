# Specification Quality Checklist: 安全护栏网关、只读锁与全局 Evidence

- [x] 所有用户故事均可独立测试（US1 权限组 CRUD & 干跑、US2 运行时 Hook / 只读缓存 / stdio 二次校验、US3 Evidence 落盘 / 查询 / 防伪校验）
- [x] 功能需求与 spec 04 §2/§3/§4/§5 及上位契约 `db_model.md`（`00025`）、`api_contract.md`（§1.3 / §2.2）逐条对齐
- [x] 依赖红线与 `CLAUDE.md`《依赖方向》一致（`guardrail → mcp, platform`；`agent → ..., guardrail, platform`）
- [x] 软门禁扩展点已显式识别并待 Step 5 确认（`tool.HookDecision.CachedResult` 纯增量字段、CRUD 哨兵 `PERMISSION_GROUP_NOT_FOUND` / `PERMISSION_GROUP_NAME_CONFLICT`、`mcp` stdio 默认白名单集合）
