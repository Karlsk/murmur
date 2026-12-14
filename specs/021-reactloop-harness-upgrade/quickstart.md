# Quickstart & Verification Guide: `platform/reactloop` 升级

**Feature**: `021-reactloop-harness-upgrade` | **Date**: 2026-12-14

## Prerequisites

- Go 1.26（已安装）
- 零外部依赖（无需 PostgreSQL、Redis 或真实 LLM Key）

## Verification Commands

### 1. 目标包单元测试 + 竞态检测 + 覆盖率（≥80%）

```bash
go test -race -count=1 -cover ./internal/platform/reactloop/... ./internal/platform/tool/...
```

**Expected**: 全部用例 PASS，无 DATA RACE，两个包覆盖率均 ≥80%。

### 2. 既有消费方零回归（`chat` + `workflow`）

```bash
go test -race -count=1 ./internal/chat/... ./internal/workflow/...
```

**Expected**: 全部既有单测零代码改动 100% PASS。

### 3. 全仓构建、静态检查与全量竞态测试

```bash
go build ./... && go vet ./... && go test ./... -race -count=1
```

**Expected**: 零编译错误、零 vet 告警、全仓所有包 PASS。

### 4. 依赖方向与反污染 grep 核查

```bash
# 确认 production 代码无 cloudwego/eino 泄漏出 platform/llm
grep -rn 'cloudwego/eino' internal/ | grep -v platform/llm | grep -v '_test.go' || true

# 确认 platform/tool 与 platform/reactloop 无业务域依赖、无本地磁盘写（os.WriteFile / os.MkdirAll）
grep -rn 'internal/\(agent\|chat\|workflow\|mcp\|rag\|provider\|guardrail\|skills\|swarm\|edge\|auth\)' internal/platform/reactloop/ internal/platform/tool/ || true
grep -rn 'os\.WriteFile\|os\.MkdirAll\|os\.OpenFile' internal/platform/reactloop/ internal/platform/tool/ || true
```

**Expected**: 三条 grep 均输出为空。
