# Spec 05 复验指南

从仓库根目录执行。以下为实施后复验步骤，当前仅基线已通过。需要 Go 1.26、Python 3、Docker 和本地 `pgvector/pgvector:pg17` 镜像，沿用开发环境配置。

## 隔离迁移

在子 shell 运行，临时库只监听回环，退出时仅清理本次创建的容器。实施前在还没有 00026 的分支状态下执行至首次 status，确认 25 条 applied，保留该独立库供追加迁移。以下完整命令用于实施后的全量复验。

```bash
(
  set -eu
  export POSTGRES_PASSWORD="$(openssl rand -hex 24)"
  cid=$(docker run --rm -d -p 127.0.0.1::5432 --tmpfs /var/lib/postgresql/data:rw -m 512m \
    -e POSTGRES_PASSWORD -e POSTGRES_USER=spec05 -e POSTGRES_DB=spec05 pgvector/pgvector:pg17)
  trap 'docker stop "$cid" >/dev/null' EXIT
  addr=$(docker port "$cid" 5432/tcp)
  export PG_DSN="host=127.0.0.1 port=${addr##*:} user=spec05 dbname=spec05 password=$POSTGRES_PASSWORD sslmode=disable connect_timeout=5"
  python3 - "$cid" <<'PY'
import subprocess, sys
with subprocess.Popen(['docker', 'logs', '-f', sys.argv[1]], stdout=subprocess.PIPE,
                      stderr=subprocess.STDOUT, text=True) as logs:
    try:
        for line in logs.stdout:
            if 'PostgreSQL init process complete' in line:
                break
        if not any('ready to accept connections' in line for line in logs.stdout):
            raise SystemExit('PG 初始化失败')
    finally:
        logs.terminate()
PY
  docker exec "$cid" pg_isready -h 127.0.0.1 -U spec05 -d spec05
  make migrate-up
  make migrate-status
  docker exec "$cid" psql -U spec05 -d spec05 -c '\d+ agent_workflow_tools' -c '\d+ workflow_runs'
  make migrate-down
  make migrate-status
  make migrate-up
  make migrate-up
  make migrate-status
)
```

确认应用 26 → 25（26 pending）→ 26，重复 Up 无变化，四列注释、复合主键、CASCADE/RESTRICT、五值 CHECK 和索引谓词与[数据模型](data-model.md)一致。启动若尚未就绪，重新执行前先定位 Docker 初始化原因。禁止在真实业务库执行 Down。

另在独立 25 版测试库复现局部索引已建但其他 DDL 尚未提交的状态，执行 Up 后检查 `pg_index.indisvalid` 和 `pg_get_indexdef`。再用一次真实工具运行或符合外键的测试数据写入 `tool`，验证 Down 被旧 CHECK 拒绝，绑定、五值约束与运行历史仍在。销毁该测试库，不删除真实运行行。

## 自动化验收

```bash
go build ./... && go vet ./... && go test ./... -race -count=1
go test -race -count=1 -cover ./internal/workflow/... ./internal/agent/... ./internal/chat/... ./internal/guardrail/...
go test -race -count=1 ./internal/mcp/... ./internal/skills/... ./internal/platform/tool/... ./internal/platform/reactloop/...
git grep -nE '"github.com/Karlsk/murmur/internal/workflow/' -- 'internal/agent/*.go' 'internal/agent/**/*.go'
git grep -nE '"github.com/Karlsk/murmur/internal/(skills|guardrail)/' -- 'internal/chat/*.go' 'internal/chat/**/*.go'
diff -q CLAUDE.md AGENTS.md
git diff --check
```

Go 命令全绿，改动业务包各 ≥80%。两组 grep 预期无命中（退出码 1）。文档一致，格式检查无输出，历史迁移无改动。

## 业务复验

1. 在专用开发环境按 [Workflow 手测](../../docs/testing/workflow-manual-test.md) 发布文本回显任务及有类型声明的任务。用 [Agent 手测](../../docs/testing/agent-manual-test.md) 现有请求加[增量字段](contracts/workflow-tool.md)，替换为实际 ID。读取详情，核对空数组、保留项和错误类型 400，验证受引用删除 409。
2. 单专家试跑调用回显任务，核对工具结果的证据头、证据详情中的 `workflow_tool` 与运行来源 `tool`，确认没有新增对话记录。停用后不得成功执行。用同参数和同别名分别试跑两个不同任务，期望结果各自独立。
3. 按 [Chat 手测](../../docs/testing/chat-manual-test.md) 验证普通对话两种输出模式、MCP 整服并集、工作流、技能目录与证据。验证权限拒绝和待审批无任务执行，固定管道仍直接终答。真实供应商测试单独记录，勿将密钥放入日志或提交。
