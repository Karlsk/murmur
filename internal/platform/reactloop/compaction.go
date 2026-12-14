package reactloop

import (
	"fmt"

	"github.com/Karlsk/murmur/internal/platform/llm"
	"github.com/Karlsk/murmur/internal/platform/tool"
)

// charsPerToken 是字节数到 token 数的轻量保守估算比例（字符数÷4）。
const charsPerToken = 4

// Compactor 在每轮发往 LLM 前裁剪历史消息，防止超出模型上下文窗口。
type Compactor interface {
	Compact(msgs []llm.Message) []llm.Message
}

// ForceCompactor 扩展 Compactor，支持跳过阈值检查的强制截断压缩（紧急兜底）。
type ForceCompactor interface {
	Compactor
	CompactForce(msgs []llm.Message) []llm.Message
}

// RecordedCompactor 扩展 Compactor，同时返回本次压缩的完整审计记录。
type RecordedCompactor interface {
	Compactor
	CompactWithRecord(msgs []llm.Message) ([]llm.Message, CompactionRecord)
}

// EstimateTokens 估算消息列表的总 token 数（字节数÷4）。
// 计入正文、工具调用 ID/名/参数以及工具结果关联 ID/名。
func EstimateTokens(msgs []llm.Message) int {
	total := 0
	for _, m := range msgs {
		total += len(m.Content) + len(m.ToolCallID) + len(m.ToolName)
		for _, tc := range m.ToolCalls {
			total += len(tc.ID) + len(tc.Name) + len(tc.Arguments)
		}
	}
	return total / charsPerToken
}

// EstimateToolTokens 估算工具定义清单的 token 用量（字节数÷4）。
func EstimateToolTokens(defs []tool.ToolDef) int {
	total := 0
	for _, d := range defs {
		total += len(d.Name) + len(d.Description) + len(d.InputSchema)
	}
	return total / charsPerToken
}

// FormatTokenCount 将 token 数格式化为可读字符串（如 "45.2K"、"1.2M"、"500"）。
func FormatTokenCount(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fK", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

// SlidingWindowCompactor 保留首条 system 消息及最近 MaxMessages-1 条消息。
// MaxMessages <= 0 时默认 100；最小为 2（system + 至少 1 条非 system 消息）。
type SlidingWindowCompactor struct {
	MaxMessages int
}

// Compact 执行滑动窗口裁剪：遇到窗口起点为工具结果时向前回溯，并执行双向工具对修复。
func (c *SlidingWindowCompactor) Compact(msgs []llm.Message) []llm.Message {
	if len(msgs) == 0 || msgs[0].Role != llm.RoleSystem {
		return msgs
	}

	limit := c.MaxMessages
	if limit <= 0 {
		limit = 100
	}
	if limit < 2 {
		limit = 2
	}
	if len(msgs) <= limit {
		return msgs
	}

	startIdx := len(msgs) - limit + 1
	for startIdx > 1 && isToolResultMsg(msgs[startIdx]) {
		startIdx--
	}

	result := make([]llm.Message, 0, len(msgs)-startIdx+1)
	result = append(result, msgs[0])
	result = append(result, msgs[startIdx:]...)
	return repairOrphanedToolPairs(result)
}

// TokenBudgetCompactor 按估算 token 预算剥离旧头部消息，保留首条 system 与尾部最近消息。
type TokenBudgetCompactor struct {
	MaxTokens       int // 压缩目标上限（<=0 默认 160_000）
	MinTailMessages int // 无论预算如何必须保留的最近非 system 消息数（<=0 默认 6）
}

// NewTokenBudgetCompactor 按模型 contextWindow 的 80% 构造 TokenBudgetCompactor。
func NewTokenBudgetCompactor(contextWindow int) *TokenBudgetCompactor {
	return &TokenBudgetCompactor{
		MaxTokens:       contextWindow * 80 / 100,
		MinTailMessages: 6,
	}
}

// Compact 在估算 token 超出 MaxTokens 时从旧头部裁剪，始终保留 system 与最近 MinTailMessages 条。
func (c *TokenBudgetCompactor) Compact(msgs []llm.Message) []llm.Message {
	if len(msgs) == 0 || msgs[0].Role != llm.RoleSystem {
		return msgs
	}
	if EstimateTokens(msgs) <= c.maxTokens() {
		return msgs
	}

	minTail := c.minTail()
	rest := msgs[1:]
	if len(rest) <= minTail {
		return msgs
	}

	tail := rest[len(rest)-minTail:]
	for headEnd := len(rest) - minTail; headEnd > 0; headEnd-- {
		candidate := make([]llm.Message, 0, 1+headEnd+minTail)
		candidate = append(candidate, msgs[0])
		candidate = append(candidate, rest[:headEnd]...)
		candidate = append(candidate, tail...)
		if EstimateTokens(candidate) <= c.maxTokens() {
			return repairOrphanedToolPairs(candidate)
		}
	}

	result := make([]llm.Message, 0, 1+len(tail))
	result = append(result, msgs[0])
	result = append(result, tail...)
	return repairOrphanedToolPairs(result)
}

// CompactForce 跳过预算检查直接执行紧急有损截断：
// 无条件保留 system 与首条任务消息，再从最新消息向前按剩余预算贪心纳入，
// 单条超预算则跳过，最后执行双向孤立工具对修复。
func (c *TokenBudgetCompactor) CompactForce(msgs []llm.Message) []llm.Message {
	if len(msgs) == 0 || msgs[0].Role != llm.RoleSystem {
		return msgs
	}
	rest := msgs[1:]
	if len(rest) == 0 {
		return msgs
	}

	task := rest[0]
	tail := rest[1:]

	budget := c.maxTokens() - EstimateTokens([]llm.Message{msgs[0], task})
	keep := make([]bool, len(tail))
	for i := len(tail) - 1; i >= 0; i-- {
		cost := EstimateTokens(tail[i : i+1])
		if cost <= budget {
			budget -= cost
			keep[i] = true
		}
	}

	result := make([]llm.Message, 0, 2+len(tail))
	result = append(result, msgs[0], task)
	for i := range keep {
		if keep[i] {
			result = append(result, tail[i])
		}
	}
	return repairOrphanedToolPairs(result)
}

func (c *TokenBudgetCompactor) maxTokens() int {
	if c.MaxTokens <= 0 {
		return 160_000
	}
	return c.MaxTokens
}

func (c *TokenBudgetCompactor) minTail() int {
	if c.MinTailMessages <= 0 {
		return 6
	}
	return c.MinTailMessages
}

func isToolResultMsg(m llm.Message) bool {
	return m.Role == llm.RoleTool || m.ToolCallID != ""
}

// repairOrphanedToolPairs 执行双向工具对完整性修复：
//  1. 删除无对应 assistant tool_call 的孤立 tool 结果消息；
//  2. 为缺少结果的 assistant tool_call 补齐 RoleTool 占位消息（带 ToolCallID 与 ToolName）。
func repairOrphanedToolPairs(msgs []llm.Message) []llm.Message {
	calledIDs := make(map[string]bool)
	for _, m := range msgs {
		if m.Role == llm.RoleAssistant {
			for _, tc := range m.ToolCalls {
				if tc.ID != "" {
					calledIDs[tc.ID] = true
				}
			}
		}
	}
	resultIDs := make(map[string]bool)
	for _, m := range msgs {
		if m.ToolCallID != "" {
			resultIDs[m.ToolCallID] = true
		}
	}

	result := make([]llm.Message, 0, len(msgs))
	for _, m := range msgs {
		if isToolResultMsg(m) && !calledIDs[m.ToolCallID] {
			continue
		}
		result = append(result, m)
		if m.Role == llm.RoleAssistant && len(m.ToolCalls) > 0 {
			for _, tc := range m.ToolCalls {
				if tc.ID != "" && !resultIDs[tc.ID] {
					result = append(result, llm.Message{
						Role:       llm.RoleTool,
						Content:    "[工具结果不可用：上下文已被压缩]",
						ToolCallID: tc.ID,
						ToolName:   tc.Name,
					})
				}
			}
		}
	}
	return result
}
