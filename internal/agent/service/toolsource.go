package service

// toolsource.go：Agent 绑定级 task 型工作流别名解析与双向路由包装（spec 05 D2）。
// 仅依赖标准库与 platform/tool（严禁 import internal/workflow/api），
// 供 agent 单专家试跑与组合根适配给 chat 共用：
//   - 按 agentID 实时读 agent_workflow_tools，与请求清单取交集（过期授权自动剔除）；
//   - 若绑定行设置了 tool_alias，公开 wf__<tool_alias> 并屏蔽原始 wf__<id>；
//   - 校验别名字符集 [a-zA-Z0-9_-] 与总长度 ≤ 64，拒绝本轮公开名冲突；
//   - Invoke 反向路由回内部 wf__<id>，返回前还原公开名与原始 CallID。

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/Karlsk/murmur/internal/platform/tool"
)

const (
	workflowToolPrefix = "wf__"
	maxToolCallNameLen = 64
)

// workflowToolBindingReader 供 BuildWorkflowToolSource 消费的最小读取接口（Store 天然满足）。
type workflowToolBindingReader interface {
	ListWorkflowToolsByAgent(ctx context.Context, agentID uint64) ([]AgentWorkflowTool, error)
}

// aliasedWorkflowToolSource 包装底层 WorkflowToolSourceFactory 返回的 tool.Source，
// 在本轮内按专家当前绑定关系应用 tool_alias 并做严格白名单双向路由。
type aliasedWorkflowToolSource struct {
	reader       workflowToolBindingReader
	factory      WorkflowToolSourceFactory
	agentID      uint64
	requestedIDs []uint64 // nil = 使用该专家 DB 中全部当前绑定；非 nil = 与 DB 当前绑定取交集

	mu            sync.Mutex
	loaded        bool
	inner         tool.Source
	defs          []tool.ToolDef
	publicToInner map[string]string
}

var _ tool.Source = (*aliasedWorkflowToolSource)(nil)

// BuildWorkflowToolSource 构造按当前 Agent 绑定与 tool_alias 包装后的工作流虚拟工具源。
// 组合根（internal/app/server.go）可经本函数直接为 chat 注入同一解析逻辑，确保 chat 不触碰 agent_workflow_tools 表。
func BuildWorkflowToolSource(reader workflowToolBindingReader, factory WorkflowToolSourceFactory, agentID uint64, requestedIDs []uint64) tool.Source {
	var reqCopy []uint64
	if requestedIDs != nil {
		reqCopy = append([]uint64(nil), requestedIDs...)
	}
	return &aliasedWorkflowToolSource{
		reader:       reader,
		factory:      factory,
		agentID:      agentID,
		requestedIDs: reqCopy,
	}
}

func (s *aliasedWorkflowToolSource) Tools(ctx context.Context) ([]tool.ToolDef, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	out := make([]tool.ToolDef, len(s.defs))
	copy(out, s.defs)
	return out, nil
}

func (s *aliasedWorkflowToolSource) Invoke(ctx context.Context, call tool.ToolCall) tool.ToolResult {
	if err := s.ensure(ctx); err != nil {
		return tool.ToolResult{
			CallID:  call.ID,
			Name:    call.Name,
			IsError: true,
			Content: fmt.Sprintf("加载工作流工具绑定失败: %v", err),
		}
	}
	innerName, ok := s.publicToInner[call.Name]
	if !ok || s.inner == nil {
		return tool.ToolResult{
			CallID:  call.ID,
			Name:    call.Name,
			IsError: true,
			Content: fmt.Sprintf("未知工作流工具 %q：不在当前 Agent 授权清单内", call.Name),
		}
	}
	innerCall := call
	innerCall.Name = innerName
	res := s.inner.Invoke(ctx, innerCall)
	res.CallID = call.ID
	res.Name = call.Name
	return res
}

func (s *aliasedWorkflowToolSource) ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loaded {
		return nil
	}
	if s.factory == nil || s.reader == nil || s.agentID == 0 {
		s.defs = nil
		s.publicToInner = map[string]string{}
		s.loaded = true
		return nil
	}
	if s.requestedIDs != nil && len(s.requestedIDs) == 0 {
		s.defs = nil
		s.publicToInner = map[string]string{}
		s.loaded = true
		return nil
	}

	bindings, err := s.reader.ListWorkflowToolsByAgent(ctx, s.agentID)
	if err != nil {
		return fmt.Errorf("list agent %d workflow tools: %w", s.agentID, err)
	}
	aliasByWFID := make(map[uint64]string, len(bindings))
	for i := range bindings {
		aliasByWFID[bindings[i].WorkflowID] = bindings[i].ToolAlias
	}

	var activeIDs []uint64
	if s.requestedIDs == nil {
		activeIDs = make([]uint64, 0, len(bindings))
		for i := range bindings {
			activeIDs = append(activeIDs, bindings[i].WorkflowID)
		}
	} else {
		seen := make(map[uint64]struct{}, len(s.requestedIDs))
		activeIDs = make([]uint64, 0, len(s.requestedIDs))
		for _, id := range s.requestedIDs {
			if _, dup := seen[id]; dup {
				continue
			}
			if _, bound := aliasByWFID[id]; !bound {
				continue // 过期授权清单项自动过滤
			}
			seen[id] = struct{}{}
			activeIDs = append(activeIDs, id)
		}
	}

	if len(activeIDs) == 0 {
		s.defs = nil
		s.publicToInner = map[string]string{}
		s.loaded = true
		return nil
	}

	inner := s.factory.ToolSourceFor(activeIDs)
	if inner == nil {
		s.defs = nil
		s.publicToInner = map[string]string{}
		s.loaded = true
		return nil
	}
	innerDefs, err := inner.Tools(ctx)
	if err != nil {
		return err
	}

	defs := make([]tool.ToolDef, 0, len(innerDefs))
	publicToInner := make(map[string]string, len(innerDefs))
	for _, d := range innerDefs {
		publicName := d.Name
		if wfID, ok := parseWorkflowToolID(d.Name); ok {
			if alias := aliasByWFID[wfID]; alias != "" {
				candidate, err := formatAliasedWorkflowToolName(alias)
				if err != nil {
					return fmt.Errorf("workflow %d tool_alias %q: %w", wfID, alias, err)
				}
				publicName = candidate
			}
		}
		if _, dup := publicToInner[publicName]; dup {
			return fmt.Errorf("duplicate workflow tool name %q for agent %d", publicName, s.agentID)
		}
		publicToInner[publicName] = d.Name
		d.Name = publicName
		defs = append(defs, d)
	}

	s.inner = inner
	s.defs = defs
	s.publicToInner = publicToInner
	s.loaded = true
	return nil
}

func parseWorkflowToolID(name string) (uint64, bool) {
	if !strings.HasPrefix(name, workflowToolPrefix) {
		return 0, false
	}
	id, err := strconv.ParseUint(strings.TrimPrefix(name, workflowToolPrefix), 10, 64)
	if err != nil || id == 0 {
		return 0, false
	}
	return id, true
}

func formatAliasedWorkflowToolName(alias string) (string, error) {
	name := workflowToolPrefix + alias
	if len(name) > maxToolCallNameLen {
		return "", fmt.Errorf("tool name %q exceeds max length %d", name, maxToolCallNameLen)
	}
	for _, r := range alias {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
		default:
			return "", fmt.Errorf("contains invalid character %q (allowed: a-zA-Z0-9_-)", r)
		}
	}
	return name, nil
}
