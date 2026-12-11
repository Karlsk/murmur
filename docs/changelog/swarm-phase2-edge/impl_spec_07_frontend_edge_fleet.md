# Swarm Phase 2 实现 spec 07：前端——分布式设备 Agent 舰队与令牌管理页

> **状态**：待二期实施 ｜ **端**：前端（Vue 3 + TS + Element Plus） ｜ **预估**：1.5 人天  
> **上位契约**：[api_contract.md](./api_contract.md)（§1）  
> **前置依赖**：spec 02、spec 05  
> **迁移假设**：零迁移（纯前端交付）

---

## 1. 参考代码位置

| 能力模块 | 参考代码绝对路径 | 参考说明 |
|---|---|---|
| 本仓现有表格、状态徽标与抽屉风格 | `/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/web/src/views/mcp/McpServerList.vue`<br>`/Users/gaorenjie/Documents/Coding/Learning/synapse-os-all/web/src/components/{HifyTable,PageHeader}.vue` | 严格复用 `--hf-*` token 与列表/详情抽屉布局 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | Edge 舰队与令牌 API 模块 | `web/src/api/edge.ts` |
| 2 | 分布式设备舰队管理页（`/edge/nodes`：在线/离线/已吊销筛选、拓扑区域/厂商标签、CPU/内存/缓存证据数、一键 Ping 测延迟、预注册设备与紧急吊销证书） | `web/src/views/edge/EdgeFleetList.vue`<br>`web/src/views/edge/EdgeNodeDetailDrawer.vue` |
| 3 | 变更能力令牌管控页（`/edge/tokens`：查看已签发/已消费/已确认/已回滚令牌、剩余死人开关倒计时、一键「确认验收」或「紧急回滚/撤销」） | `web/src/views/edge/EdgeTokenList.vue` |
| 4 | 路由与导航登记 | `web/src/router/index.ts` |

---

## 3. 核心交互规格

1. **舰队状态一目了然**：顶部汇总卡展示 `在线设备数 / 离线设备数 / 已吊销 / 活跃变更令牌数`；离线超过 45s 自动高亮告警态。
2. **高危应急操作保护**：「吊销设备证书」「紧急回滚」「撤销令牌」均需二次确认弹窗并展示影响设备 `device_id` 与管理 IP。
3. **设备详情抽屉**：展示设备上报的 `capabilities_json`（本地白名单工具清单）、最近心跳资源曲线与 `edge_action_logs` 审计流水。

---

## 4. 验收门

- [ ] `cd web && npm run type-check && npm run build` 全绿；
- [ ] 手动冒烟：预注册设备、查看在线心跳与 Ping RTT、在令牌页确认验收/触发紧急回滚、吊销设备后状态立即变为 `revoked`；
- [ ] 可提交节点：`feat(web): 分布式设备 Agent 舰队管理与变更能力令牌管控页面`。
