package app

// adapters.go：组合根（internal/app）专属跨模块窄接口适配器（swarm-phase1 spec 05）。
// 用于在不破坏 CLAUDE.md《依赖方向》的前提下，将 workflow / skills / guardrail 能力桥接给 agent 与 chat：
//   - agent 绝不 import workflow/api；
//   - chat 绝不 import skills/api 或 guardrail/api，亦不直读 agent_workflow_tools 表。

import (
	"context"
	"errors"

	agentapi "github.com/Karlsk/murmur/internal/agent/api"
	agentsvc "github.com/Karlsk/murmur/internal/agent/service"
	chatsvc "github.com/Karlsk/murmur/internal/chat/service"
	guardrailapi "github.com/Karlsk/murmur/internal/guardrail/api"
	"github.com/Karlsk/murmur/internal/platform/tool"
	skillsapi "github.com/Karlsk/murmur/internal/skills/api"
	workflowapi "github.com/Karlsk/murmur/internal/workflow/api"
)

type workflowTypeCheckerAdapter struct {
	wf workflowapi.WorkflowService
}

func newWorkflowTypeChecker(wf workflowapi.WorkflowService) agentsvc.WorkflowTypeChecker {
	return &workflowTypeCheckerAdapter{wf: wf}
}

func (a *workflowTypeCheckerAdapter) GetWorkflowType(ctx context.Context, id uint64) (string, error) {
	detail, err := a.wf.Get(ctx, workflowapi.GetWorkflowReq{ID: id})
	if err != nil {
		if errors.Is(err, workflowapi.ErrWorkflowNotFound) {
			return "", agentapi.ErrWorkflowNotFound
		}
		return "", err
	}
	return detail.Type, nil
}

type chatSkillsAdapter struct {
	skills skillsapi.SkillService
}

func newChatSkillsAdapter(skills skillsapi.SkillService) chatsvc.SkillSourceResolver {
	return &chatSkillsAdapter{skills: skills}
}

func (a *chatSkillsAdapter) ResolveSkills(ctx context.Context, skillIDs []uint64) (string, tool.Source, error) {
	summaries, src, err := a.skills.ResolveForAgent(ctx, skillIDs)
	if err != nil {
		return "", nil, err
	}
	return skillsapi.FormatSkillsPrompt(summaries), src, nil
}

type chatWorkflowToolsAdapter struct {
	store interface {
		ListWorkflowToolsByAgent(ctx context.Context, agentID uint64) ([]agentsvc.AgentWorkflowTool, error)
	}
	wf agentsvc.WorkflowToolSourceFactory
}

func newChatWorkflowToolsAdapter(store interface {
	ListWorkflowToolsByAgent(ctx context.Context, agentID uint64) ([]agentsvc.AgentWorkflowTool, error)
}, wf agentsvc.WorkflowToolSourceFactory) chatsvc.WorkflowToolSourceResolver {
	return &chatWorkflowToolsAdapter{store: store, wf: wf}
}

func (a *chatWorkflowToolsAdapter) ResolveWorkflowTools(agentID uint64, workflowToolIDs []uint64) tool.Source {
	return agentsvc.BuildWorkflowToolSource(a.store, a.wf, agentID, workflowToolIDs)
}

type chatToolHookAdapter struct {
	guardrail guardrailapi.GuardrailService
}

func newChatToolHookAdapter(g guardrailapi.GuardrailService) chatsvc.ToolHookFactory {
	return &chatToolHookAdapter{guardrail: g}
}

func (a *chatToolHookAdapter) BuildToolHook(scope chatsvc.ToolHookScope) tool.ToolHook {
	if a.guardrail == nil {
		return nil
	}
	var agentIDPtr, convIDPtr, msgIDPtr *uint64
	if scope.AgentID > 0 {
		v := scope.AgentID
		agentIDPtr = &v
	}
	if scope.ConversationID > 0 {
		v := scope.ConversationID
		convIDPtr = &v
	}
	if scope.MessageID > 0 {
		v := scope.MessageID
		msgIDPtr = &v
	}
	return a.guardrail.BuildToolHook(guardrailapi.HookScope{
		PermissionGroupID: scope.PermissionGroupID,
		ProducerAgentID:   agentIDPtr,
		ConversationID:    convIDPtr,
		MessageID:         msgIDPtr,
	})
}
