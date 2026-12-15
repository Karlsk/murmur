# Quickstart & Verification: 安全护栏网关与全局 Evidence（spec 04）

## 1. 模块单测与覆盖率（≥80%）

```bash
go test -race -count=1 -cover ./internal/guardrail/... ./internal/platform/tool/... ./internal/platform/reactloop/...
```

## 2. 联动模块回归（`mcp` + `agent`）

```bash
go test -race -count=1 ./internal/mcp/... ./internal/agent/...
```

## 3. 全仓门禁与依赖红线

```bash
go build ./... && go vet ./... && go test ./... -race -count=1
grep -rnE '"github.com/Karlsk/murmur/internal/(agent|workflow|swarm|chat|skills|rag|provider)' internal/guardrail/ || echo "GUARDRAIL_DEPS_OK"
grep -rn '"github.com/Karlsk/murmur/internal/guardrail' internal/mcp/ || echo "MCP_DEPS_OK"
gofmt -l internal/guardrail internal/mcp internal/agent internal/platform/tool internal/platform/reactloop internal/app/server.go
```

## 4. 实库迁移验证（待本地 PostgreSQL 就绪后人工复验）

```bash
make migrate-up && make migrate-down && make migrate-up && make migrate-status
```
