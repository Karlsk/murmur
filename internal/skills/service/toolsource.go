package service

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Karlsk/murmur/internal/platform/tool"
	skillsapi "github.com/Karlsk/murmur/internal/skills/api"
)

const (
	// useSkillToolName 渐进披露按需加载工具名（spec 02 §3.2 冻结）。
	useSkillToolName = "use_skill"
	// errSkillNotAllowed 越权或未命中白名单时的统一错误观察文本（spec 02 §3.2 冻结，绝不泄露正文）。
	errSkillNotAllowed = "skill not allowed or not found"
)

var useSkillInputSchema = json.RawMessage(`{"type":"object","properties":{"skill_name":{"type":"string"}},"required":["skill_name"]}`)

type useSkillArgs struct {
	SkillName string `json:"skill_name"`
}

// skillToolSource 是受白名单严格约束的渐进披露 tool.Source 实现：
// 仅在构造时快照本次 ResolveForAgent 解析出的 enabled 技能正文，Invoke 零磁盘与零额外 DB 访问。
type skillToolSource struct {
	bodies map[string]string // 只读白名单：skill_name -> body
}

var _ tool.Source = (*skillToolSource)(nil)

func newSkillToolSource(enabledSkills []Skill) *skillToolSource {
	bodies := make(map[string]string, len(enabledSkills))
	for i := range enabledSkills {
		bodies[enabledSkills[i].Name] = enabledSkills[i].Body
	}
	return &skillToolSource{bodies: bodies}
}

// ResolveForAgent 按绑定 skillIDs 去重查询并仅保留 enabled=true 的技能，
// 返回用于 System Prompt 索引的摘要切片与受该白名单约束的 use_skill 工具源。
func (s *service) ResolveForAgent(ctx context.Context, skillIDs []uint64) ([]skillsapi.SkillSummarySchema, tool.Source, error) {
	uniqueIDs := dedupeUint64(skillIDs)
	if len(uniqueIDs) == 0 {
		return []skillsapi.SkillSummarySchema{}, newSkillToolSource(nil), nil
	}
	rows, err := s.store.ListByIDs(ctx, uniqueIDs)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve skills for agent: %w", err)
	}
	enabled := make([]Skill, 0, len(rows))
	summaries := make([]skillsapi.SkillSummarySchema, 0, len(rows))
	for i := range rows {
		if !rows[i].Enabled {
			continue
		}
		enabled = append(enabled, rows[i])
		summaries = append(summaries, toSummarySchema(&rows[i]))
	}
	return summaries, newSkillToolSource(enabled), nil
}

// Tools 当白名单为空时返回空切片（不暴露 use_skill）；否则返回标准 use_skill 定义。
func (ts *skillToolSource) Tools(_ context.Context) ([]tool.ToolDef, error) {
	if len(ts.bodies) == 0 {
		return []tool.ToolDef{}, nil
	}
	return []tool.ToolDef{
		{
			Name:        useSkillToolName,
			Description: "按需加载指定运维技能（SKILL.md）的完整作业指导正文。仅允许加载当前代理已绑定的技能。",
			InputSchema: useSkillInputSchema,
		},
	}, nil
}

// Invoke 按 skill_name 从最小权限白名单返回正文；越权/停用/未找到一律返回 IsError=true，不泄露任何正文。
func (ts *skillToolSource) Invoke(_ context.Context, call tool.ToolCall) tool.ToolResult {
	if call.Name != useSkillToolName {
		return tool.ToolResult{
			CallID:  call.ID,
			Name:    call.Name,
			IsError: true,
			Content: fmt.Sprintf("unknown tool %q", call.Name),
		}
	}
	var args useSkillArgs
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return tool.ToolResult{
			CallID:  call.ID,
			Name:    call.Name,
			IsError: true,
			Content: fmt.Sprintf("invalid arguments: %v", err),
		}
	}
	if args.SkillName == "" {
		return tool.ToolResult{
			CallID:  call.ID,
			Name:    call.Name,
			IsError: true,
			Content: "skill_name is required",
		}
	}
	body, ok := ts.bodies[args.SkillName]
	if !ok {
		return tool.ToolResult{
			CallID:  call.ID,
			Name:    call.Name,
			IsError: true,
			Content: errSkillNotAllowed,
		}
	}
	return tool.ToolResult{
		CallID:  call.ID,
		Name:    call.Name,
		Content: body,
	}
}

func dedupeUint64(ids []uint64) []uint64 {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[uint64]struct{}, len(ids))
	out := make([]uint64, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
