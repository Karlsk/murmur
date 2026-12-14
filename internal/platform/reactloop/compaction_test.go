package reactloop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Karlsk/murmur/internal/platform/llm"
	"github.com/Karlsk/murmur/internal/platform/tool"
)

func repeatASCII(n int) string {
	return strings.Repeat("a", n)
}

func testToolResultMsg(id, name, content string) llm.Message {
	return llm.Message{Role: llm.RoleTool, ToolCallID: id, ToolName: name, Content: content}
}

func testAssistantToolCallMsg(id, name, args string) llm.Message {
	return llm.Message{
		Role:      llm.RoleAssistant,
		ToolCalls: []tool.ToolCall{{ID: id, Name: name, Arguments: json.RawMessage(args)}},
	}
}

// ---- Token 估算测试 ----

func TestEstimateTokensAndFormat(t *testing.T) {
	msgs := []llm.Message{
		{Role: llm.RoleSystem, Content: repeatASCII(40)}, // 40 bytes
		{Role: llm.RoleAssistant, ToolCalls: []tool.ToolCall{
			{ID: "call_1", Name: "net__bgp", Arguments: json.RawMessage(`{"peer":"10.0.0.1"}`)}, // 6+8+19 = 33
		}},
		{Role: llm.RoleTool, ToolCallID: "call_1", ToolName: "net__bgp", Content: repeatASCII(27)}, // 6+8+27 = 41
	}
	// total = 40 + 33 + 41 = 114 -> 114 / 4 = 28
	assert.Equal(t, 28, EstimateTokens(msgs))

	defs := []tool.ToolDef{
		{Name: "net__bgp", Description: "show bgp peer", InputSchema: json.RawMessage(`{"type":"object"}`)},
	}
	// (8 + 13 + 17) / 4 = 9
	assert.Equal(t, 9, EstimateToolTokens(defs))

	assert.Equal(t, "500", FormatTokenCount(500))
	assert.Equal(t, "45.2K", FormatTokenCount(45200))
	assert.Equal(t, "1.2M", FormatTokenCount(1_200_000))
}

// ---- SlidingWindowCompactor 测试 ----

func TestSlidingWindowCompactor(t *testing.T) {
	t.Run("no compaction when under limit", func(t *testing.T) {
		c := &SlidingWindowCompactor{MaxMessages: 10}
		input := []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			{Role: llm.RoleUser, Content: "u1"},
			{Role: llm.RoleAssistant, Content: "a1"},
		}
		got := c.Compact(input)
		assert.Len(t, got, 3)
	})

	t.Run("basic compaction keeps system and tail", func(t *testing.T) {
		input := []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			{Role: llm.RoleUser, Content: "u1"},
			{Role: llm.RoleAssistant, Content: "a1"},
			{Role: llm.RoleUser, Content: "u2"},
			{Role: llm.RoleAssistant, Content: "a2"},
			{Role: llm.RoleUser, Content: "u3"},
		}
		c := &SlidingWindowCompactor{MaxMessages: 4}
		got := c.Compact(input)
		require.Len(t, got, 4)
		assert.Equal(t, llm.RoleSystem, got[0].Role)
		assert.Equal(t, "u2", got[1].Content)
		assert.Equal(t, "u3", got[3].Content)
	})

	t.Run("backtracks orphan tool result to include assistant call", func(t *testing.T) {
		input := []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			{Role: llm.RoleUser, Content: "u1"},
			testAssistantToolCallMsg("tc1", "net__bgp", `{}`),
			testToolResultMsg("tc1", "net__bgp", "obs"),
			{Role: llm.RoleAssistant, Content: "a2"},
			{Role: llm.RoleUser, Content: "u3"},
		}
		c := &SlidingWindowCompactor{MaxMessages: 4}
		got := c.Compact(input)
		require.Len(t, got, 5)
		assert.Equal(t, llm.RoleSystem, got[0].Role)
		require.Len(t, got[1].ToolCalls, 1)
		assert.Equal(t, "tc1", got[2].ToolCallID)
		assert.Equal(t, llm.RoleTool, got[2].Role)
	})

	t.Run("defaults and edge cases", func(t *testing.T) {
		cDefault := &SlidingWindowCompactor{MaxMessages: 0}
		assert.Len(t, cDefault.Compact([]llm.Message{{Role: llm.RoleSystem, Content: "sys"}, {Role: llm.RoleUser, Content: "u1"}}), 2)

		cMin := &SlidingWindowCompactor{MaxMessages: 1}
		gotMin := cMin.Compact([]llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			{Role: llm.RoleUser, Content: "u1"},
			{Role: llm.RoleAssistant, Content: "a1"},
		})
		require.Len(t, gotMin, 2)
		assert.Equal(t, llm.RoleSystem, gotMin[0].Role)

		assert.Empty(t, cDefault.Compact(nil))

		noSys := []llm.Message{{Role: llm.RoleUser, Content: "u1"}, {Role: llm.RoleUser, Content: "u2"}, {Role: llm.RoleUser, Content: "u3"}}
		assert.Len(t, (&SlidingWindowCompactor{MaxMessages: 2}).Compact(noSys), 3)
	})

	t.Run("B-type orphan tool_call without result gets RoleTool stub", func(t *testing.T) {
		input := []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			{Role: llm.RoleUser, Content: "old"},
			testAssistantToolCallMsg("tc_done", "read", `{}`),
			testToolResultMsg("tc_done", "read", "ok"),
			testAssistantToolCallMsg("tc_pending", "net__bgp", `{}`),
			{Role: llm.RoleUser, Content: "latest"},
		}
		got := (&SlidingWindowCompactor{MaxMessages: 3}).Compact(input)
		var stub *llm.Message
		for i := range got {
			if got[i].ToolCallID == "tc_pending" {
				stub = &got[i]
			}
		}
		require.NotNil(t, stub, "missing tool_result stub for tc_pending")
		assert.Equal(t, llm.RoleTool, stub.Role)
		assert.Equal(t, "net__bgp", stub.ToolName)
	})

	t.Run("A-type orphan tool_result without call is removed", func(t *testing.T) {
		input := []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			testAssistantToolCallMsg("tc_a", "net__bgp", `{}`),
			{Role: llm.RoleUser, Content: "middle"},
			testToolResultMsg("tc_a", "net__bgp", "ok"),
			{Role: llm.RoleUser, Content: "latest"},
		}
		got := (&SlidingWindowCompactor{MaxMessages: 3}).Compact(input)
		for _, m := range got {
			assert.NotEqual(t, "tc_a", m.ToolCallID, "orphaned tool_result must be removed")
		}
	})
}

// ---- TokenBudgetCompactor 测试 ----

func TestTokenBudgetCompactor(t *testing.T) {
	t.Run("no compaction needed", func(t *testing.T) {
		c := NewTokenBudgetCompactor(10_000)
		input := []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			{Role: llm.RoleUser, Content: "hello"},
			{Role: llm.RoleAssistant, Content: "hi"},
		}
		assert.Len(t, c.Compact(input), 3)
	})

	t.Run("compacts old messages and preserves MinTailMessages", func(t *testing.T) {
		c := &TokenBudgetCompactor{MaxTokens: 100, MinTailMessages: 2}
		input := []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			{Role: llm.RoleUser, Content: repeatASCII(400)},
			{Role: llm.RoleAssistant, Content: repeatASCII(400)},
			{Role: llm.RoleUser, Content: "recent user"},
			{Role: llm.RoleAssistant, Content: "recent assistant"},
		}
		got := c.Compact(input)
		require.GreaterOrEqual(t, len(got), 3)
		assert.Equal(t, llm.RoleSystem, got[0].Role)
		assert.LessOrEqual(t, EstimateTokens(got), 100)
	})

	t.Run("tiny budget still preserves system plus MinTailMessages", func(t *testing.T) {
		c := &TokenBudgetCompactor{MaxTokens: 1, MinTailMessages: 2}
		input := []llm.Message{
			{Role: llm.RoleSystem, Content: "s"},
			{Role: llm.RoleUser, Content: repeatASCII(1000)},
			{Role: llm.RoleAssistant, Content: repeatASCII(1000)},
			{Role: llm.RoleUser, Content: repeatASCII(1000)},
			{Role: llm.RoleAssistant, Content: repeatASCII(1000)},
		}
		got := c.Compact(input)
		assert.Len(t, got, 3)
		assert.Equal(t, llm.RoleSystem, got[0].Role)
	})

	t.Run("empty and no-system unchanged", func(t *testing.T) {
		c := &TokenBudgetCompactor{MaxTokens: 1}
		assert.Empty(t, c.Compact(nil))
		noSys := []llm.Message{
			{Role: llm.RoleUser, Content: repeatASCII(1000)},
			{Role: llm.RoleAssistant, Content: repeatASCII(1000)},
		}
		assert.Len(t, c.Compact(noSys), 2)
	})

	t.Run("repairs orphaned tool_result after compaction", func(t *testing.T) {
		c := &TokenBudgetCompactor{MaxTokens: 1, MinTailMessages: 2}
		input := []llm.Message{
			{Role: llm.RoleSystem, Content: "s"},
			testAssistantToolCallMsg("old_call", "net__bgp", `{}`),
			testToolResultMsg("old_call", "net__bgp", "result"),
			{Role: llm.RoleUser, Content: repeatASCII(10)},
		}
		got := c.Compact(input)
		for _, m := range got {
			assert.NotEqual(t, "old_call", m.ToolCallID)
		}
	})

	t.Run("CompactForce keeps task anchor and respects budget", func(t *testing.T) {
		c := &TokenBudgetCompactor{MaxTokens: 600, MinTailMessages: 6}
		big := repeatASCII(2000) // ~500 tokens
		input := []llm.Message{
			{Role: llm.RoleSystem, Content: "sys prompt"},
			{Role: llm.RoleUser, Content: "task: diagnose BGP flap"},
			{Role: llm.RoleAssistant, Content: big},
			{Role: llm.RoleUser, Content: big},
			{Role: llm.RoleAssistant, Content: "recent tail"},
		}
		got := c.CompactForce(input)
		require.NotEmpty(t, got)
		assert.Equal(t, llm.RoleSystem, got[0].Role)
		var contents []string
		for _, m := range got {
			contents = append(contents, m.Content)
		}
		assert.Contains(t, contents, "task: diagnose BGP flap")
		assert.Contains(t, contents, "recent tail")
		assert.LessOrEqual(t, EstimateTokens(got), c.MaxTokens)
	})

	t.Run("CompactForce skips giant tail message", func(t *testing.T) {
		c := &TokenBudgetCompactor{MaxTokens: 300, MinTailMessages: 6}
		giant := repeatASCII(4000)
		input := []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			{Role: llm.RoleUser, Content: "task prompt"},
			testToolResultMsg("c1", "net__logs", giant),
		}
		got := c.CompactForce(input)
		var contents []string
		for _, m := range got {
			contents = append(contents, m.Content)
		}
		assert.Contains(t, contents, "task prompt")
		assert.NotContains(t, contents, giant)
	})
}

// ---- Anchor 解析与合并测试 ----

func TestAnchorsParseAndMerge(t *testing.T) {
	t.Run("well-formed", func(t *testing.T) {
		raw := `## Anchors

### User Intent
Investigate core router BGP flap

### Execution Progress
- Checked PE1 peers

### Key Decisions
- Focus on hold timer expiry

### Tried Solutions
- Ping peer: reachable

### Next Steps
- Inspect interface CRC errors

## Summary
PE1 BGP session flapped 3 times in 10 minutes.`

		anchors, summary := ParseAnchorsAndSummary(raw)
		require.Len(t, anchors, 5)
		assert.Equal(t, AnchorUserIntent, anchors[0].Type)
		assert.Contains(t, anchors[0].Content, "BGP flap")
		assert.Equal(t, AnchorKeyDecision, anchors[2].Type)
		assert.Contains(t, anchors[2].Content, "hold timer")
		assert.Equal(t, AnchorNextStep, anchors[4].Type)
		assert.Contains(t, summary, "PE1 BGP session flapped")
	})

	t.Run("missing sections fill N/A", func(t *testing.T) {
		raw := "## Anchors\n\n### User Intent\nFix link\n\n## Summary\nShort."
		anchors, summary := ParseAnchorsAndSummary(raw)
		require.Len(t, anchors, 5)
		assert.Equal(t, "Fix link", anchors[0].Content)
		for _, a := range anchors[1:] {
			assert.Equal(t, "N/A", a.Content)
		}
		assert.Equal(t, "Short.", summary)
	})

	t.Run("malformed fills all N/A", func(t *testing.T) {
		anchors, summary := ParseAnchorsAndSummary("unstructured text")
		require.Len(t, anchors, 5)
		for _, a := range anchors {
			assert.Equal(t, "N/A", a.Content)
		}
		assert.Empty(t, summary)
	})

	t.Run("merge preserves old and skips N/A", func(t *testing.T) {
		oldA := []Anchor{
			{Type: AnchorUserIntent, Content: "old intent"},
			{Type: AnchorKeyDecision, Content: "old decision"},
		}
		newA := []Anchor{
			{Type: AnchorUserIntent, Content: "updated intent"},
			{Type: AnchorKeyDecision, Content: "N/A"},
			{Type: AnchorNextStep, Content: "new step"},
		}
		merged := MergeAnchors(oldA, newA)
		require.Len(t, merged, 5)
		byType := map[AnchorType]string{}
		for _, a := range merged {
			byType[a.Type] = a.Content
		}
		assert.Equal(t, "updated intent", byType[AnchorUserIntent])
		assert.Equal(t, "old decision", byType[AnchorKeyDecision])
		assert.Equal(t, "new step", byType[AnchorNextStep])
		assert.Equal(t, "N/A", byType[AnchorTriedSolution])
	})
}

// ---- ProgressiveCompactor 五档压缩测试 ----

type mockSummarizer struct {
	calls [][]llm.Message
	reply string
	err   error
}

func (m *mockSummarizer) Generate(ctx context.Context, msgs []llm.Message, _ *llm.CallOptions) (*llm.Final, error) {
	m.calls = append(m.calls, msgs)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if m.err != nil {
		return nil, m.err
	}
	return &llm.Final{Content: m.reply}, nil
}

const sampleAnchorReply = `## Anchors

### User Intent
Diagnose BGP flap on PE1

### Execution Progress
- Collected peer status

### Key Decisions
- Check interface errors next

### Tried Solutions
- Verified loopback reachability

### Next Steps
- Run display interface

## Summary
PE1 has intermittent BGP resets.`

func TestProgressiveCompactor_FiveTiers(t *testing.T) {
	t.Run("TierNone under 60% and ContextWindow=0", func(t *testing.T) {
		sum := &mockSummarizer{reply: sampleAnchorReply}
		c := NewProgressiveCompactor(sum, 100_000)
		msgs := []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			{Role: llm.RoleUser, Content: "hello"},
		}
		got, rec := c.CompactWithRecord(msgs)
		assert.Equal(t, TierNone, rec.Tier)
		assert.Len(t, got, 2)
		assert.Empty(t, sum.calls)

		cZero := NewProgressiveCompactor(sum, 0)
		_, recZero := cZero.CompactWithRecord(msgs)
		assert.Equal(t, TierNone, recZero.Tier)
	})

	t.Run("TierWarn 60-70% offloads large tool_result via callback without mutating input", func(t *testing.T) {
		big := strings.Repeat(strings.Repeat("x", 19)+"\n", 500) // 10000 bytes
		msgs := []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			testAssistantToolCallMsg("call-1", "net__logs", `{}`),
			testToolResultMsg("call-1", "net__logs", big),
			{Role: llm.RoleAssistant, Content: "t1"},
			{Role: llm.RoleUser, Content: "t2"},
			{Role: llm.RoleAssistant, Content: "t3"},
			{Role: llm.RoleUser, Content: "t4"},
			{Role: llm.RoleAssistant, Content: "t5"},
			{Role: llm.RoleUser, Content: "t6"},
		}
		sum := &mockSummarizer{reply: sampleAnchorReply}
		var offloadedIDs []string
		offloadFn := func(_ context.Context, msg llm.Message) (OffloadEntry, string, error) {
			offloadedIDs = append(offloadedIDs, msg.ToolCallID)
			return OffloadEntry{
				ToolCallID: msg.ToolCallID,
				ToolName:   msg.ToolName,
				Ref:        "ev_001",
				Bytes:      len(msg.Content),
				Lines:      strings.Count(msg.Content, "\n") + 1,
			}, "[evidence_id: ev_001 | summary: log snippet]", nil
		}
		// ratio ≈ 0.625 -> TierWarn
		c := NewProgressiveCompactor(sum, EstimateTokens(msgs)*8/5, WithProgressiveOffloader(offloadFn))
		c.OffloadThreshold = 100

		snap := append([]llm.Message(nil), msgs...)
		got, rec := c.CompactWithRecord(msgs)

		assert.Equal(t, TierWarn, rec.Tier)
		assert.Empty(t, sum.calls, "TierWarn must not invoke LLM")
		require.Len(t, rec.Offloaded, 1)
		assert.Equal(t, "ev_001", rec.Offloaded[0].Ref)
		assert.Equal(t, []string{"call-1"}, offloadedIDs)
		assert.Less(t, rec.TokensAfter, rec.TokensBefore)

		// Input slice must NOT be mutated (issue #117 regression)
		for i := range snap {
			assert.Equal(t, snap[i].Content, msgs[i].Content)
		}
		assert.Equal(t, "[evidence_id: ev_001 | summary: log snippet]", got[2].Content)
	})

	t.Run("TierWarn without custom offloader falls back to zero-disk preview truncation", func(t *testing.T) {
		big := strings.Repeat("line\n", 1000) // 5000 bytes
		msgs := []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			testAssistantToolCallMsg("call-2", "net__logs", `{}`),
			testToolResultMsg("call-2", "net__logs", big),
			{Role: llm.RoleAssistant, Content: "t1"},
			{Role: llm.RoleUser, Content: "t2"},
			{Role: llm.RoleAssistant, Content: "t3"},
			{Role: llm.RoleUser, Content: "t4"},
			{Role: llm.RoleAssistant, Content: "t5"},
			{Role: llm.RoleUser, Content: "t6"},
		}
		c := NewProgressiveCompactor(&mockSummarizer{}, EstimateTokens(msgs)*8/5)
		c.OffloadThreshold = 100
		got, rec := c.CompactWithRecord(msgs)
		assert.Equal(t, TierWarn, rec.Tier)
		require.Len(t, rec.Offloaded, 1)
		assert.Contains(t, got[2].Content, "[offloaded:")
		assert.Less(t, len(got[2].Content), len(big))
	})

	t.Run("TierWarn inline truncation caps single-line giant JSON by runes", func(t *testing.T) {
		giantSingleLine := `{"data":"` + strings.Repeat("高危路由条目", 2000) + `"}` // 单行无换行，超 12000 rune
		msgs := []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			testAssistantToolCallMsg("call-json", "net__routes", `{}`),
			testToolResultMsg("call-json", "net__routes", giantSingleLine),
			{Role: llm.RoleAssistant, Content: "t1"},
			{Role: llm.RoleUser, Content: "t2"},
			{Role: llm.RoleAssistant, Content: "t3"},
			{Role: llm.RoleUser, Content: "t4"},
			{Role: llm.RoleAssistant, Content: "t5"},
			{Role: llm.RoleUser, Content: "t6"},
		}
		c := NewProgressiveCompactor(&mockSummarizer{}, EstimateTokens(msgs)*8/5)
		c.OffloadThreshold = 100
		got, rec := c.CompactWithRecord(msgs)
		assert.Equal(t, TierWarn, rec.Tier)
		require.Len(t, rec.Offloaded, 1)
		assert.Contains(t, got[2].Content, "[offloaded:")
		assert.Contains(t, got[2].Content, "…")
		assert.Less(t, rec.TokensAfter, rec.TokensBefore, "单行大 JSON 截断后必须显著降低 token")
	})

	t.Run("TierSoft 70-80% summarizes older half of head and keeps recent half", func(t *testing.T) {
		sum := &mockSummarizer{reply: sampleAnchorReply}
		msgs := []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			{Role: llm.RoleUser, Content: repeatASCII(1000)},
			{Role: llm.RoleAssistant, Content: repeatASCII(1000)},
			{Role: llm.RoleUser, Content: "head_recent_1"},
			{Role: llm.RoleAssistant, Content: "head_recent_2"},
			{Role: llm.RoleUser, Content: "tail1"},
			{Role: llm.RoleAssistant, Content: "tail2"},
		}
		// ratio ≈ 0.75 -> TierSoft
		window := EstimateTokens(msgs) * 100 / 75
		c := NewProgressiveCompactor(sum, window)
		c.MinTailMessages = 2

		got, rec := c.CompactWithRecord(msgs)
		assert.Equal(t, TierSoft, rec.Tier)
		assert.Len(t, sum.calls, 1)
		assert.Equal(t, 2, rec.Summarized)
		assert.Equal(t, 4, rec.PreservedTail)
		assert.True(t, strings.HasPrefix(got[1].Content, "[Context Compaction]"))
		assert.Equal(t, "head_recent_1", got[2].Content)
	})

	t.Run("TierFull 80-95% summarizes full head, extracts 5 anchors, supports incremental merge", func(t *testing.T) {
		sum := &mockSummarizer{reply: sampleAnchorReply}
		msgs := []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			{Role: llm.RoleUser, Content: repeatASCII(2000)},
			{Role: llm.RoleAssistant, Content: repeatASCII(2000)},
			{Role: llm.RoleUser, Content: repeatASCII(2000)},
			{Role: llm.RoleAssistant, Content: repeatASCII(2000)},
			{Role: llm.RoleUser, Content: "tail1"},
			{Role: llm.RoleAssistant, Content: "tail2"},
		}
		// 8000/4 = 2000 tokens; window=2400 -> ratio ≈ 83.3% -> TierFull
		c := NewProgressiveCompactor(sum, 2400)
		c.MinTailMessages = 2
		c.SetLastSummary("prior summary")
		c.SetLastAnchors([]Anchor{{Type: AnchorKeyDecision, Content: "keep old decision"}})

		got, rec := c.CompactWithRecord(msgs)
		assert.Equal(t, TierFull, rec.Tier)
		require.Len(t, rec.Anchors, 5)
		assert.Equal(t, 4, rec.Summarized)
		assert.Equal(t, 2, rec.PreservedTail)
		assert.Less(t, rec.TokensAfter, rec.TokensBefore)
		assert.True(t, strings.HasPrefix(got[1].Content, "[Context Compaction]"))
		require.Len(t, sum.calls, 1)
		assert.Contains(t, sum.calls[0][1].Content, "prior summary")
	})

	t.Run("TierEmergency >=95% skips LLM and forces truncation", func(t *testing.T) {
		sum := &mockSummarizer{reply: sampleAnchorReply}
		msgs := []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			{Role: llm.RoleUser, Content: "task: root cause"},
			{Role: llm.RoleAssistant, Content: repeatASCII(4000)},
			{Role: llm.RoleUser, Content: "tail"},
		}
		c := NewProgressiveCompactor(sum, 1000)
		c.Fallback = NewTokenBudgetCompactor(400)

		got, rec := c.CompactWithRecord(msgs)
		assert.Equal(t, TierEmergency, rec.Tier)
		assert.Empty(t, sum.calls)
		assert.NotEmpty(t, rec.Error)
		assert.Equal(t, llm.RoleSystem, got[0].Role)

		// CompactForce delegates directly to emergency truncation
		forced := c.CompactForce(msgs)
		assert.Equal(t, llm.RoleSystem, forced[0].Role)
	})

	t.Run("LLM failure falls back to Fallback compactor", func(t *testing.T) {
		sum := &mockSummarizer{err: errors.New("llm down")}
		msgs := []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			{Role: llm.RoleUser, Content: repeatASCII(2000)},
			{Role: llm.RoleAssistant, Content: repeatASCII(2000)},
			{Role: llm.RoleUser, Content: "t1"},
			{Role: llm.RoleAssistant, Content: "t2"},
		}
		c := NewProgressiveCompactor(sum, 1200)
		c.MinTailMessages = 2

		got, rec := c.CompactWithRecord(msgs)
		assert.NotEmpty(t, rec.Error)
		assert.Equal(t, llm.RoleSystem, got[0].Role)
		// Also test Compact() wrapper
		assert.Equal(t, llm.RoleSystem, c.Compact(msgs)[0].Role)
	})

	t.Run("CompactWithRecordContext cancels summarizer on canceled ctx", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		sum := &mockSummarizer{reply: sampleAnchorReply}
		msgs := []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			{Role: llm.RoleUser, Content: repeatASCII(2000)},
			{Role: llm.RoleAssistant, Content: repeatASCII(2000)},
			{Role: llm.RoleUser, Content: "t1"},
			{Role: llm.RoleAssistant, Content: "t2"},
		}
		c := NewProgressiveCompactor(sum, 1200)
		c.MinTailMessages = 2

		_, rec := c.CompactWithRecordContext(ctx, msgs)
		assert.NotEmpty(t, rec.Error, "canceled ctx should fail summarizer and fall back")
	})
}
