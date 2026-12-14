# Quickstart & Verification Guide: `internal/skills` 模块

**Feature**: `022-skills-module` | **Date**: 2026-12-14

## 1. 模块单元测试、竞态与覆盖率（≥80%）

```bash
go test -race -count=1 -cover ./internal/skills/...
```

**Expected**: `api`、`store`、`service`、`handler` 4 个子包全部 PASS，零 DATA RACE，每包语句覆盖率 ≥80%。

## 2. 全仓构建、静态检查与全量竞态测试

```bash
go build ./... && go vet ./... && go test ./... -race -count=1
```

**Expected**: 零错误、零告警、全仓所有包 PASS。

## 3. 依赖方向与无盘红线核查

```bash
# skills 不得 import 任何业务域（仅允许 platform）
grep -rn 'internal/\(agent\|chat\|workflow\|mcp\|rag\|provider\|guardrail\|swarm\|edge\|auth\)' internal/skills/ || true

# skills/api 不得 import gin / gorm
grep -rn 'gin-gonic/gin\|gorm.io/gorm' internal/skills/api/ || true

# skills/service 不得出现 gin
grep -rn 'gin-gonic/gin' internal/skills/service/ || true

# skills 禁止本地磁盘读写
grep -rn 'os\.ReadFile\|os\.WriteFile\|os\.MkdirAll\|os\.Open' internal/skills/ || true
```

**Expected**: 四条 grep 均输出为空。

## 4. 数据库迁移幂等验证（需本地 PG 就绪）

```bash
make migrate-up && make migrate-down && make migrate-up && make migrate-status
```

**Expected**: `00023_skills_schema.sql` 正常建表、回滚、再建表且 `migrate-status` 显示全部 applied。
