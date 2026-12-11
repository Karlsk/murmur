# Swarm Phase 2 实现 spec 08：前端——云边联合排障工作台与分布式审计视图增强

> **状态**：待二期实施 ｜ **端**：前端（Vue 3 + TS + Element Plus） ｜ **预估**：1.5 人天  
> **上位契约**：[api_contract.md](./api_contract.md)、`swarm-phase1` spec 12 & 13  
> **前置依赖**：spec 06、spec 07、`swarm-phase1` spec 12/13  
> **迁移假设**：零迁移（纯前端增量增强）

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 参考说明 |
|---|---|---|
| 一期工作台与审计页基线 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/web/src/views/swarm/{SwarmWorkbench,AgentSwimlanePanel,BlackboardPanel,SwarmDecisionAuditView}.vue`<br>`/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/web/src/components/EvidenceViewerDrawer.vue` | 在一期组件上做平滑增量增强，不破坏一期纯中心排障体验 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 泳道组件增强：区分渲染「中心专家泳道」与「设备端 Edge Agent 泳道」（带 `device_id` / `region` / 采集路径标签 `edge_direct` / `oob_fallback`） | `web/src/views/swarm/AgentSwimlanePanel.vue` |
| 2 | 黑板与工作台顶部增加**失联设备警示条**（展示 `unreachable_devices` 列表，明确提醒运维证据缺失范围） | `web/src/views/swarm/SwarmWorkbench.vue`<br>`web/src/views/swarm/BlackboardPanel.vue` |
| 3 | 证据查看器增强：展示 `collect_mode`（设备直采/断网补传/带外回退）与 `device_id`；决策审计页新增分布式变更令牌状态与死人开关倒计时/回滚事件节点 | `web/src/components/EvidenceViewerDrawer.vue`<br>`web/src/views/swarm/SwarmDecisionAuditView.vue` |

---

## 3. 验收门

- [ ] `cd web && npm run type-check && npm run build` 全绿；
- [ ] 手动冒烟：运行一次云边联合排查（中心专家 + 多台设备含 1 台失联），页面清晰区分中心与设备泳道、突出显示失联设备警告，并能在审计页追踪令牌签发 → 变更应用 → 确认或自动回滚全流程；
- [ ] 可提交节点：`feat(web): 云边联合排障泳道、失联警示与分布式变更审计视图`。
