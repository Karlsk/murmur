# Workflow 对齐实现 spec 05：独立无网只读代码分析沙箱 Tool（`sandbox_analyze`）

> **状态**：待后期闭环实施 ｜ **端**：后端 ｜ **预估**：1.5 人天  
> **上位契约**：[db_model.md](./db_model.md)（`00035`）、[api_contract.md](./api_contract.md)（§3）、[swarm-architecture-adr.md](../../design/swarm-architecture-adr.md)（ADR-09）  
> **前置依赖**：`swarm-phase1` spec 04（`tool_evidences`）  
> **迁移**：`migrations/00035_sandbox_executions.sql`

---

## 1. 参考代码位置（借鉴 `harness9` 沙箱抽象并加固为服务端断网只读版）

| 能力模块 | 参考代码绝对路径 | 搬迁/参考说明 |
|---|---|---|
| Docker 沙箱容器管理与执行抽象 | `/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/sandbox/config.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/sandbox/container.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/sandbox/docker_environment.go`<br>`/Users/gaorenjie/Documents/Coding/Goland/harness9/internal/sandbox/manager.go` | **直接借鉴 `Environment` / `Manager` / `docker exec` 封装**；**强制加固**：改为 `--network=none` 完全断网、`--read-only` 根文件系统、仅 `:ro` 只读挂载证据目录、硬配额 `--memory=512m --cpus=1 --pids-limit=64` |
| 安全子进程组查杀参考 | `/Users/gaorenjie/Documents/Coding/aiops-workspace/synapse-os/synapse-server/internal/runtime/launcher/` | 参考 `Setpgid: true` 超时强制整组清理与容器 `docker rm -f` 兜底回收 |

---

## 2. 交付物

| # | 交付物 | 路径 |
|---|---|---|
| 1 | 迁移 SQL（逐字取自 `db_model.md` §2.3） | `migrations/00035_sandbox_executions.sql` |
| 2 | 独立沙箱执行器（配置开关 `SANDBOX_ENABLED=false` 默认关闭、临时只读证据目录构建、断网容器运行与 `defer` 必回收） | `internal/guardrail/sandbox/{config,runner,toolsource}.go` |
| 3 | 审计落库（写 `sandbox_executions` 并自动将 stdout 分析结果注册为新的 `tool_evidences(source_type="sandbox")` 返回 `evidence_id`） | `internal/guardrail/store/sandbox_store.go` |
| 4 | 单测与可选 Docker 集成测试（无 Docker 环境自动 `t.Skip`） | `internal/guardrail/sandbox/runner_test.go` |

---

## 3. 冻结契约与服务端安全红线

1. **绝不耦合 `reactloop`**：仅以标准 `platform/tool.Source` 暴露单一工具 `sandbox_analyze`，默认关闭，且仅对显式开启权限的专家（如日志分析专家、大路由表/配置 Diff 专家）可见。
2. **6 条不可绕过的容器安全参数**：
   ```text
   docker run --rm --network=none --read-only \
     --cap-drop=ALL --security-opt=no-new-privileges \
     --user=65534:65534 --memory=512m --cpus=1.0 --pids-limit=64 \
     --tmpfs=/tmp:rw,noexec,nosuid,size=64m \
     -v <ephemeralEvidenceDir>:/work/evidences:ro \
     <SANDBOX_IMAGE> <python3|sh> -c <script>
   ```
3. **超时必销毁**：单次执行硬超时 ≤ 30s；触发超时立即 `docker rm -f <containerName>` 防止僵尸容器泄漏；`stdout/stderr` 各硬截断 64KB 防 OOM。
4. **证据闭环**：所有传入的 `evidence_ids` 必须先校验属于当前 Run，从 `tool_evidences` 导出到临时只读目录 `/work/evidences/<evidence_id>.txt`；脚本分析输出自动生成新 `evidence_id`，实现“原始万行路由表 `ev_1` → 沙箱统计结果 `ev_2` → 专家结论引用 `ev_2`”的完整可审计链。

---

## 4. 验收门

- [ ] `make migrate up/down/up` 幂等通过；
- [ ] `go test -race ./internal/guardrail/sandbox/...` 全绿（验证命令行参数强制包含 `--network=none` / `--read-only` / `--cap-drop=ALL`、越权 `evidence_id` 拒止、`SANDBOX_ENABLED=false` 返回明确提示）；
- [ ] Docker 环境实测：验证容器内无法 `ping`/连外网或内网管理 IP、无法写入 `/work/evidences`、超时容器 100% 自动销毁；
- [ ] 可提交节点：`feat(guardrail): 00035 独立无网只读代码分析沙箱 Tool (sandbox_analyze)`。
