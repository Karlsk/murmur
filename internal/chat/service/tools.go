package service

// tools：chat 工具循环的工具侧装配（chat_tool_loop_spec.md §5 + swarm-phase1 spec 05 §4.4）——
// 将 MCP（精细 ToolIDs ∪ 整服 MCPServerIDs）、task 型 WorkflowToolIDs 与 SkillIDs 三类工具源
// 合并进同一 tool.Registry，并按需产出技能渐进披露目录提示词片段。
//
// 降级链（工具不是对话硬依赖，mirror RAG 先例）：
//   - 四类绑定全空 → 零下游交互，直接返回 nil, ""（原路径语义）；
//   - 单个来源缺失 / ID 脏数据 / Registry 构建或 eino 转换失败 → WARN 后降级，不阻断对话；
//   - 若整体降级为无工具，同步丢弃技能目录提示词，避免提示词引导模型调用不可用工具。

import (
	"context"
	"log/slog"
	"strconv"

	agentapi "github.com/Karlsk/murmur/internal/agent/api"
	mcpapi "github.com/Karlsk/murmur/internal/mcp/api"
	"github.com/Karlsk/murmur/internal/platform/llm"
	"github.com/Karlsk/murmur/internal/platform/tool"
)

// loadToolRegistry 保留既有签名（单测与内部调用兼容），仅返回聚合后的 Registry。
func (s *chatService) loadToolRegistry(ctx context.Context, a *agentapi.AgentDetailSchema) *tool.Registry {
	reg, _ := s.loadToolBundle(ctx, a)
	return reg
}

// loadToolBundle 聚合 MCP（精细 + 整服并集）、Workflow 虚拟工具与 Skill（use_skill + 目录提示词）
// 到单个 tool.Registry。
func (s *chatService) loadToolBundle(ctx context.Context, a *agentapi.AgentDetailSchema) (*tool.Registry, string) {
	if len(a.ToolIDs) == 0 && len(a.MCPServerIDs) == 0 && len(a.WorkflowToolIDs) == 0 && len(a.SkillIDs) == 0 {
		return nil, ""
	}

	var (
		sources     []tool.Source
		skillPrompt string
	)

	// 1. MCP 工具源（ToolIDs ∪ MCPServerIDs 并集去重由 mcp/service.ToolSourceFor 原生支持）
	if len(a.ToolIDs) > 0 || len(a.MCPServerIDs) > 0 {
		if s.toolSources == nil {
			slog.WarnContext(ctx, "chat: mcp tool source factory missing; skip mcp tools", "agent_id", a.ID)
		} else {
			toolIDs, ok1 := parseUint64IDs(ctx, a.ID, "tool_id", a.ToolIDs)
			serverIDs, ok2 := parseUint64IDs(ctx, a.ID, "mcp_server_id", a.MCPServerIDs)
			if ok1 && ok2 && (len(toolIDs) > 0 || len(serverIDs) > 0) {
				sources = append(sources, s.toolSources.ToolSourceFor(mcpapi.ToolSourceReq{
					ToolIDs:   toolIDs,
					ServerIDs: serverIDs,
				}))
			}
		}
	}

	// 2. task 型 Workflow 虚拟工具源（优先经组合根注入的别名包装解析器；未注入时兼容直调 WorkflowService.ToolSourceFor）
	if len(a.WorkflowToolIDs) > 0 {
		if wfIDs, ok := parseUint64IDs(ctx, a.ID, "workflow_tool_id", a.WorkflowToolIDs); ok && len(wfIDs) > 0 {
			switch {
			case s.workflowTools != nil:
				agentID, err := strconv.ParseUint(a.ID, 10, 64)
				if err != nil {
					slog.WarnContext(ctx, "chat: agent id not numeric; skip workflow tools", "agent_id", a.ID)
				} else if src := s.workflowTools.ResolveWorkflowTools(agentID, wfIDs); src != nil {
					sources = append(sources, src)
				}
			case s.workflows != nil:
				if tf, ok := s.workflows.(interface{ ToolSourceFor([]uint64) tool.Source }); ok {
					if src := tf.ToolSourceFor(wfIDs); src != nil {
						sources = append(sources, src)
					}
				} else {
					slog.WarnContext(ctx, "chat: workflow tool source resolver missing; skip workflow tools", "agent_id", a.ID)
				}
			default:
				slog.WarnContext(ctx, "chat: workflow tool source resolver missing; skip workflow tools", "agent_id", a.ID)
			}
		}
	}

	// 3. Skills 渐进披露（use_skill 工具源 + 技能目录提示词片段）
	if len(a.SkillIDs) > 0 {
		if s.skills == nil {
			slog.WarnContext(ctx, "chat: skill resolver missing; skip skills", "agent_id", a.ID)
		} else if skillIDs, ok := parseUint64IDs(ctx, a.ID, "skill_id", a.SkillIDs); ok && len(skillIDs) > 0 {
			prompt, src, err := s.skills.ResolveSkills(ctx, skillIDs)
			if err != nil {
				slog.WarnContext(ctx, "chat: resolve skills failed; skip skills", "agent_id", a.ID, "err", err)
			} else {
				if src != nil {
					sources = append(sources, src)
					skillPrompt = prompt
				}
			}
		}
	}

	if len(sources) == 0 {
		return nil, ""
	}

	reg, err := tool.NewRegistry(ctx, sources...)
	if err != nil {
		slog.WarnContext(ctx, "chat: build tool registry failed; degrade to no tools", "agent_id", a.ID, "err", err)
		return nil, ""
	}
	defs := reg.Defs()
	if len(defs) == 0 {
		return nil, "" // 全部被过滤（server 停用 / workflow 未发布等）：同无工具路径
	}
	if err := llm.ValidateTools(defs); err != nil {
		slog.WarnContext(ctx, "chat: tool schema not convertible; degrade to no tools", "agent_id", a.ID, "err", err)
		return nil, ""
	}
	return reg, skillPrompt
}

func parseUint64IDs(ctx context.Context, agentID, field string, raw []string) ([]uint64, bool) {
	if len(raw) == 0 {
		return nil, true
	}
	ids := make([]uint64, 0, len(raw))
	for _, id := range raw {
		n, err := strconv.ParseUint(id, 10, 64)
		if err != nil {
			slog.WarnContext(ctx, "chat: agent binding id not numeric; skip source",
				"agent_id", agentID, "field", field, "value", id)
			return nil, false
		}
		ids = append(ids, n)
	}
	return ids, true
}
