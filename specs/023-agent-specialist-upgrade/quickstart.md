# Quickstart & Verification Guide: 统一一等公民 Agent 升级（spec 03）

**Feature**: `023-agent-specialist-upgrade` | **Date**: 2026-12-14

## 1. 目标包单元测试、竞态与覆盖率（≥80%）

```bash
go test -race -count=1 -cover ./internal/agent/... ./internal/platform/swarmtypes/...
```

**Expected**: 全部包 PASS，无 DATA RACE，覆盖率 ≥80%。

## 2. 上下游模块零回归验证

```bash
go test -race -count=1 ./internal/chat/... ./internal/workflow/... ./internal/mcp/... ./internal/skills/...
```

**Expected**: 全部既有测试 100% PASS。

## 3. 全仓构建、静态检查与全量竞态测试

```bash
go build ./... && go vet ./... && go test ./... -race -count=1
```

**Expected**: 零错误、零告警、全仓全绿。

## 4. 依赖方向红线核查

```bash
# agent 严禁 import workflow / rag / chat / guardrail / swarm
grep -rn 'internal/\(workflow\|rag\|chat\|guardrail\|swarm\)' internal/agent/ || true

# platform/swarmtypes 严禁 import internal/
grep -rn 'github.com/Karlsk/murmur/internal' internal/platform/swarmtypes/ || true
```

**Expected**: 两条 grep 均输出为空。

## 5. 实库迁移幂等验证（需本地 PG 就绪）

```bash
make migrate-up && make migrate-down && make migrate-up && make migrate-status
```

**Expected**: `00024_agent_specialist_upgrade.sql` 正向建表/加列与回滚均幂等通过。
