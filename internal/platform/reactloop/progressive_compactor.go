package reactloop

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Karlsk/murmur/internal/platform/llm"
)

// CompactionTier 标识五档渐进式压缩的触发档位。
type CompactionTier int

const (
	TierNone      CompactionTier = iota // <60%：无操作
	TierWarn                            // 60%-70%：仅 offload 超大工具结果，零 LLM 消耗
	TierSoft                            // 70%-80%：摘要旧头部前半段 + offload
	TierFull                            // 80%-95%：全头摘要 + 5 项结构化锚点提取 + offload
	TierEmergency                       // ≥95%：跳过 LLM 强制截断保命
)

// AnchorType 标识五类固定结构化上下文锚点。
type AnchorType string

const (
	AnchorUserIntent        AnchorType = "user_intent"
	AnchorExecutionProgress AnchorType = "execution_progress"
	AnchorKeyDecision       AnchorType = "key_decision"
	AnchorTriedSolution     AnchorType = "tried_solution"
	AnchorNextStep          AnchorType = "next_step"
)

var allAnchorTypes = []AnchorType{
	AnchorUserIntent,
	AnchorExecutionProgress,
	AnchorKeyDecision,
	AnchorTriedSolution,
	AnchorNextStep,
}

var anchorHeaderMap = map[string]AnchorType{
	"User Intent":        AnchorUserIntent,
	"Execution Progress": AnchorExecutionProgress,
	"Key Decisions":      AnchorKeyDecision,
	"Tried Solutions":    AnchorTriedSolution,
	"Next Steps":         AnchorNextStep,
}

var anchorTypeHeader = map[AnchorType]string{
	AnchorUserIntent:        "User Intent",
	AnchorExecutionProgress: "Execution Progress",
	AnchorKeyDecision:       "Key Decisions",
	AnchorTriedSolution:     "Tried Solutions",
	AnchorNextStep:          "Next Steps",
}

const (
	compactionMarker              = "[Context Compaction]"
	maxInlinePreviewRunes         = 1000
	compactionSummarySystemPrompt = `You are a context compaction engine. Analyze the conversation and produce a structured compaction preserving essential context. Output only the compaction - no preamble.`

	compactionFirstTemplate = `Produce a structured compaction of the following conversation in this exact format:

## Anchors

### User Intent
<one concise sentence>

### Execution Progress
- <key milestone>

### Key Decisions
- <decision: rationale>

### Tried Solutions
- <approach: outcome>

### Next Steps
- <pending task>

## Summary
<supplementary context not captured in anchors>

Rules:
- Each anchor section MUST be present (use "- N/A" if nothing applies)
- Be concise: each item one line
- [evidence_id: ...] or [offloaded: ...] entries indicate large outputs stored externally

Conversation:
%s`

	compactionIncrementalTemplate = `Update the existing compaction by merging in new conversation content. Output the merged compaction in the same format - no preamble.

<previous-compaction>
%s
</previous-compaction>

New conversation to merge:
%s`
)

// Anchor 是单个结构化上下文锚点，跨轮压缩保留。
type Anchor struct {
	Type    AnchorType `json:"type"`
	Content string     `json:"content"`
}

// ParseAnchorsAndSummary 从摘要文本中解析固定五类锚点（缺失填 "N/A"）与 Summary 段。
func ParseAnchorsAndSummary(text string) ([]Anchor, string) {
	parsed := make(map[AnchorType]string, len(allAnchorTypes))
	lines := strings.Split(text, "\n")
	var currentType AnchorType
	var currentLines []string
	var summaryLines []string
	inSummary := false

	flushCurrent := func() {
		if currentType != "" {
			parsed[currentType] = strings.TrimSpace(strings.Join(currentLines, "\n"))
			currentType = ""
			currentLines = nil
		}
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "## Summary" {
			flushCurrent()
			inSummary = true
			continue
		}
		if inSummary {
			summaryLines = append(summaryLines, line)
			continue
		}
		if strings.HasPrefix(trimmed, "### ") {
			flushCurrent()
			header := strings.TrimPrefix(trimmed, "### ")
			if at, ok := anchorHeaderMap[header]; ok {
				currentType = at
			}
			continue
		}
		if currentType != "" {
			currentLines = append(currentLines, line)
		}
	}
	flushCurrent()

	result := make([]Anchor, 0, len(allAnchorTypes))
	for _, at := range allAnchorTypes {
		content := parsed[at]
		if content == "" {
			content = "N/A"
		}
		result = append(result, Anchor{Type: at, Content: content})
	}
	return result, strings.TrimSpace(strings.Join(summaryLines, "\n"))
}

// MergeAnchors 合并新旧锚点：newAnchors 中非 "N/A" 且非空的值覆盖旧值，始终返回固定 5 项有序切片。
func MergeAnchors(oldAnchors, newAnchors []Anchor) []Anchor {
	m := make(map[AnchorType]string, len(allAnchorTypes))
	for _, a := range oldAnchors {
		m[a.Type] = a.Content
	}
	for _, a := range newAnchors {
		trimmed := strings.TrimSpace(a.Content)
		if trimmed != "" && trimmed != "N/A" && trimmed != "- N/A" {
			m[a.Type] = a.Content
		}
	}
	result := make([]Anchor, 0, len(allAnchorTypes))
	for _, at := range allAnchorTypes {
		content := m[at]
		if content == "" {
			content = "N/A"
		}
		result = append(result, Anchor{Type: at, Content: content})
	}
	return result
}

// OffloadEntry 记录压缩期被外存或截断替换的大工具结果元数据（无本地文件路径）。
type OffloadEntry struct {
	ToolCallID string `json:"tool_call_id"`
	ToolName   string `json:"tool_name"`
	Ref        string `json:"ref"`
	Bytes      int    `json:"bytes"`
	Lines      int    `json:"lines"`
}

// OffloadFunc 是压缩期大工具结果的外存回调（如写入 PG tool_evidences 并返回引用占位符）。
// 严禁写入本地磁盘。
type OffloadFunc func(ctx context.Context, msg llm.Message) (OffloadEntry, string, error)

// CompactionRecord 记录单次压缩的完整审计指标。
type CompactionRecord struct {
	Timestamp        time.Time      `json:"timestamp"`
	Tier             CompactionTier `json:"tier"`
	TokensBefore     int            `json:"tokens_before"`
	TokensAfter      int            `json:"tokens_after"`
	MsgsBefore       int            `json:"msgs_before"`
	MsgsAfter        int            `json:"msgs_after"`
	Anchors          []Anchor       `json:"anchors"`
	Offloaded        []OffloadEntry `json:"offloaded"`
	Summarized       int            `json:"summarized"`
	PreservedTail    int            `json:"preserved_tail"`
	SummaryText      string         `json:"summary_text"`
	CompressionRatio float64        `json:"compression_ratio"`
	Duration         time.Duration  `json:"duration"`
	Error            string         `json:"error,omitempty"`
}

// Summarizer 抽象摘要所需的非流式 LLM 调用能力；*llm.Client 直接原生满足。
type Summarizer interface {
	Generate(ctx context.Context, msgs []llm.Message, opts *llm.CallOptions) (*llm.Final, error)
}

// ProgressiveCompactor 按上下文 token 占比分级触发五档压缩（TierNone/Warn/Soft/Full/Emergency），
// 编排无磁盘回调 offload、结构化五项锚点提取、增量 LLM 摘要与紧急截断回退。
type ProgressiveCompactor struct {
	Provider        Summarizer
	ContextWindow   int
	MinTailMessages int
	Fallback        Compactor
	offloader       OffloadFunc
	previewLines    int

	lastSummary string
	lastAnchors []Anchor

	WarnThreshold      float64
	SoftThreshold      float64
	FullThreshold      float64
	EmergencyThreshold float64
	OffloadThreshold   int
}

// ProgressiveOption 配置 ProgressiveCompactor 可选项。
type ProgressiveOption func(*ProgressiveCompactor)

// WithProgressiveOffloader 注入无磁盘大结果外存回调（如 PG tool_evidences 落库）。
func WithProgressiveOffloader(fn OffloadFunc) ProgressiveOption {
	return func(c *ProgressiveCompactor) { c.offloader = fn }
}

// WithProgressivePreviewLines 设置默认内存截断占位符保留的预览行数（默认 10）。
func WithProgressivePreviewLines(n int) ProgressiveOption {
	return func(c *ProgressiveCompactor) { c.previewLines = n }
}

// NewProgressiveCompactor 构造默认阈值 60%/70%/80%/95% 的 ProgressiveCompactor。
func NewProgressiveCompactor(p Summarizer, contextWindow int, opts ...ProgressiveOption) *ProgressiveCompactor {
	c := &ProgressiveCompactor{
		Provider:           p,
		ContextWindow:      contextWindow,
		MinTailMessages:    6,
		Fallback:           NewTokenBudgetCompactor(contextWindow),
		previewLines:       10,
		WarnThreshold:      0.60,
		SoftThreshold:      0.70,
		FullThreshold:      0.80,
		EmergencyThreshold: 0.95,
		OffloadThreshold:   4000,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// SetLastSummary 设置上次压缩的摘要正文（增量合并用）。
func (c *ProgressiveCompactor) SetLastSummary(s string) { c.lastSummary = s }

// SetLastAnchors 设置上次压缩的锚点列表（增量合并用）。
func (c *ProgressiveCompactor) SetLastAnchors(a []Anchor) { c.lastAnchors = a }

// Compact 实现 Compactor 接口。
func (c *ProgressiveCompactor) Compact(msgs []llm.Message) []llm.Message {
	res, _ := c.CompactWithRecordContext(context.Background(), msgs)
	return res
}

// CompactWithContext 携带会话 ctx 执行压缩（供 reactloop 取消摘要调用）。
func (c *ProgressiveCompactor) CompactWithContext(ctx context.Context, msgs []llm.Message) []llm.Message {
	res, _ := c.CompactWithRecordContext(ctx, msgs)
	return res
}

// CompactForce 实现 ForceCompactor 接口，跳过阈值检查直接执行紧急截断。
func (c *ProgressiveCompactor) CompactForce(msgs []llm.Message) []llm.Message {
	res, _ := c.tierEmergency(msgs)
	return res
}

// CompactWithRecord 实现 RecordedCompactor 接口。
func (c *ProgressiveCompactor) CompactWithRecord(msgs []llm.Message) ([]llm.Message, CompactionRecord) {
	return c.CompactWithRecordContext(context.Background(), msgs)
}

// CompactWithRecordContext 携带 ctx 执行五档渐进压缩并返回审计记录。
func (c *ProgressiveCompactor) CompactWithRecordContext(ctx context.Context, msgs []llm.Message) ([]llm.Message, CompactionRecord) {
	start := time.Now()
	tier := c.determineTier(msgs)
	tokensBefore := EstimateTokens(msgs)
	msgsBefore := len(msgs)

	var result []llm.Message
	var record CompactionRecord

	switch tier {
	case TierNone:
		result = msgs
	case TierWarn:
		result, record = c.tierWarn(ctx, msgs)
	case TierSoft:
		result, record = c.tierSoft(ctx, msgs)
	case TierFull:
		result, record = c.tierFull(ctx, msgs)
	case TierEmergency:
		result, record = c.tierEmergency(msgs)
	}

	record.Timestamp = time.Now().UTC()
	record.Tier = tier
	record.TokensBefore = tokensBefore
	record.TokensAfter = EstimateTokens(result)
	record.MsgsBefore = msgsBefore
	record.MsgsAfter = len(result)
	record.Duration = time.Since(start)
	if tokensBefore > 0 {
		record.CompressionRatio = float64(record.TokensAfter) / float64(tokensBefore)
	}
	return result, record
}

func (c *ProgressiveCompactor) determineTier(msgs []llm.Message) CompactionTier {
	if c.ContextWindow <= 0 {
		return TierNone
	}
	ratio := float64(EstimateTokens(msgs)) / float64(c.ContextWindow)
	warnT := orDefaultFloat(c.WarnThreshold, 0.60)
	softT := orDefaultFloat(c.SoftThreshold, 0.70)
	fullT := orDefaultFloat(c.FullThreshold, 0.80)
	emergT := orDefaultFloat(c.EmergencyThreshold, 0.95)
	switch {
	case ratio >= emergT:
		return TierEmergency
	case ratio >= fullT:
		return TierFull
	case ratio >= softT:
		return TierSoft
	case ratio >= warnT:
		return TierWarn
	default:
		return TierNone
	}
}

func (c *ProgressiveCompactor) splitHeadTail(msgs []llm.Message) ([]llm.Message, []llm.Message) {
	if len(msgs) == 0 || msgs[0].Role != llm.RoleSystem {
		return nil, msgs
	}
	minTail := c.minTail()
	rest := msgs[1:]
	if len(rest) <= minTail {
		return nil, rest
	}
	headEnd := len(rest) - minTail
	return rest[:headEnd], rest[headEnd:]
}

func (c *ProgressiveCompactor) tierWarn(ctx context.Context, msgs []llm.Message) ([]llm.Message, CompactionRecord) {
	head, tail := c.splitHeadTail(msgs)
	if head == nil {
		return msgs, CompactionRecord{}
	}
	head, offloaded := c.offloadHead(ctx, head)
	result := make([]llm.Message, 0, 1+len(head)+len(tail))
	result = append(result, msgs[0])
	result = append(result, head...)
	result = append(result, tail...)
	result = repairOrphanedToolPairs(result)
	return result, CompactionRecord{Offloaded: offloaded, PreservedTail: len(tail)}
}

func (c *ProgressiveCompactor) tierSoft(ctx context.Context, msgs []llm.Message) ([]llm.Message, CompactionRecord) {
	head, tail := c.splitHeadTail(msgs)
	if head == nil {
		return msgs, CompactionRecord{}
	}
	mid := len(head) / 2
	if mid == 0 {
		mid = 1
	}
	headOldest := head[:mid]
	headRecent := head[mid:]

	headOldest, offloaded := c.offloadHead(ctx, headOldest)
	summary, anchors, err := c.summarizeAndExtract(ctx, headOldest)
	if err != nil {
		return c.fallbackCompact(msgs, "LLM summary failed in TierSoft")
	}

	compactionMsg := c.buildCompactionMsg(anchors, summary, offloaded)
	result := make([]llm.Message, 0, 2+len(headRecent)+len(tail))
	result = append(result, msgs[0])
	result = append(result, compactionMsg)
	result = append(result, headRecent...)
	result = append(result, tail...)
	result = repairOrphanedToolPairs(result)

	c.updateLastState(summary, anchors)
	return result, CompactionRecord{
		Anchors:       anchors,
		Offloaded:     offloaded,
		Summarized:    len(headOldest),
		PreservedTail: len(tail) + len(headRecent),
		SummaryText:   summary,
	}
}

func (c *ProgressiveCompactor) tierFull(ctx context.Context, msgs []llm.Message) ([]llm.Message, CompactionRecord) {
	head, tail := c.splitHeadTail(msgs)
	if head == nil {
		return msgs, CompactionRecord{}
	}

	head, offloaded := c.offloadHead(ctx, head)
	summary, anchors, err := c.summarizeAndExtract(ctx, head)
	if err != nil {
		return c.fallbackCompact(msgs, "LLM summary failed in TierFull")
	}

	compactionMsg := c.buildCompactionMsg(anchors, summary, offloaded)
	result := make([]llm.Message, 0, 2+len(tail))
	result = append(result, msgs[0])
	result = append(result, compactionMsg)
	result = append(result, tail...)
	result = repairOrphanedToolPairs(result)

	c.updateLastState(summary, anchors)
	return result, CompactionRecord{
		Anchors:       anchors,
		Offloaded:     offloaded,
		Summarized:    len(head),
		PreservedTail: len(tail),
		SummaryText:   summary,
	}
}

func (c *ProgressiveCompactor) tierEmergency(msgs []llm.Message) ([]llm.Message, CompactionRecord) {
	var result []llm.Message
	if fc, ok := c.fallback().(ForceCompactor); ok {
		result = fc.CompactForce(msgs)
	} else {
		result = c.fallback().Compact(msgs)
	}
	preserved := len(result) - 1
	if preserved < 0 {
		preserved = 0
	}
	return result, CompactionRecord{
		PreservedTail: preserved,
		Error:         "emergency fallback: forced truncation",
	}
}

// offloadHead 对 head 做防御性拷贝（不改写调用方原始切片），将超过 OffloadThreshold 的
// tool_result 交由外存回调或纯内存预览截断替换（零本地磁盘 I/O，单条失败 fail-open）。
func (c *ProgressiveCompactor) offloadHead(ctx context.Context, head []llm.Message) ([]llm.Message, []OffloadEntry) {
	threshold := c.OffloadThreshold
	if threshold <= 0 {
		threshold = 4000
	}
	out := make([]llm.Message, len(head))
	copy(out, head)

	var entries []OffloadEntry
	for i := range out {
		if !isToolResultMsg(out[i]) || len(out[i].Content) <= threshold {
			continue
		}
		if alreadyOffloaded(out[i].Content) {
			continue
		}
		var (
			entry       OffloadEntry
			placeholder string
			err         error
		)
		if c.offloader != nil {
			entry, placeholder, err = c.offloader(ctx, out[i])
			if err != nil {
				continue // fail-open：单条外存失败跳过
			}
		} else {
			entry, placeholder = c.inlineTruncateOffload(out[i])
		}
		out[i].Content = placeholder
		entries = append(entries, entry)
	}
	return out, entries
}

func alreadyOffloaded(content string) bool {
	return strings.HasPrefix(content, "[evidence_id:") || strings.HasPrefix(content, "[offloaded:")
}

func (c *ProgressiveCompactor) inlineTruncateOffload(msg llm.Message) (OffloadEntry, string) {
	lines := strings.Split(msg.Content, "\n")
	totalLines := len(lines)
	previewEnd := c.previewLines
	if previewEnd <= 0 {
		previewEnd = 10
	}
	if previewEnd > totalLines {
		previewEnd = totalLines
	}
	preview := strings.Join(lines[:previewEnd], "\n")
	if r := []rune(preview); len(r) > maxInlinePreviewRunes {
		preview = string(r[:maxInlinePreviewRunes]) + "…"
	}
	ref := "inline:" + msg.ToolCallID
	entry := OffloadEntry{
		ToolCallID: msg.ToolCallID,
		ToolName:   msg.ToolName,
		Ref:        ref,
		Bytes:      len(msg.Content),
		Lines:      totalLines,
	}
	placeholder := fmt.Sprintf(
		"[offloaded: %s | %d 行 / %d bytes]\n预览（前 %d 行）：\n%s\n...（完整结果已省略）",
		ref, totalLines, len(msg.Content), previewEnd, preview,
	)
	return entry, placeholder
}

func (c *ProgressiveCompactor) summarizeAndExtract(ctx context.Context, head []llm.Message) (string, []Anchor, error) {
	if c.Provider == nil {
		return "", nil, fmt.Errorf("summarizer provider is nil")
	}

	var lines []string
	for _, m := range head {
		if isToolResultMsg(m) {
			lines = append(lines, fmt.Sprintf("[tool_result %s]: %s", m.ToolCallID, m.Content))
			continue
		}
		if m.Content != "" {
			lines = append(lines, fmt.Sprintf("[%s]: %s", m.Role, m.Content))
		}
		for _, tc := range m.ToolCalls {
			lines = append(lines, fmt.Sprintf("[tool_call %s(%s)]: %s", tc.Name, tc.ID, string(tc.Arguments)))
		}
	}
	conversationText := strings.Join(lines, "\n")

	var userContent string
	if c.lastSummary != "" {
		prevCompaction := c.lastSummary
		if len(c.lastAnchors) > 0 {
			prevCompaction = c.formatAnchors(c.lastAnchors) + "\n\n## Summary\n" + c.lastSummary
		}
		userContent = fmt.Sprintf(compactionIncrementalTemplate, prevCompaction, conversationText)
	} else {
		userContent = fmt.Sprintf(compactionFirstTemplate, conversationText)
	}

	if ctx == nil {
		ctx = context.Background()
	}
	sumCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	resp, err := c.Provider.Generate(sumCtx, []llm.Message{
		{Role: llm.RoleSystem, Content: compactionSummarySystemPrompt},
		{Role: llm.RoleUser, Content: userContent},
	}, nil)
	if err != nil {
		return "", nil, err
	}
	if resp == nil {
		return "", nil, fmt.Errorf("summarizer returned nil final")
	}

	anchors, summary := ParseAnchorsAndSummary(resp.Content)
	if len(c.lastAnchors) > 0 {
		anchors = MergeAnchors(c.lastAnchors, anchors)
	}
	return summary, anchors, nil
}

func (c *ProgressiveCompactor) buildCompactionMsg(anchors []Anchor, summary string, offloaded []OffloadEntry) llm.Message {
	var sb strings.Builder
	sb.WriteString(compactionMarker)
	sb.WriteString("\n## Anchors\n\n")
	sb.WriteString(c.formatAnchors(anchors))
	sb.WriteString("\n\n## Summary\n")
	sb.WriteString(summary)
	if len(offloaded) > 0 {
		sb.WriteString("\n\n## Offloaded References\n")
		for _, e := range offloaded {
			sb.WriteString(fmt.Sprintf("- %s (%d行) - offloaded tool result\n", e.Ref, e.Lines))
		}
	}
	return llm.Message{Role: llm.RoleUser, Content: sb.String()}
}

func (c *ProgressiveCompactor) formatAnchors(anchors []Anchor) string {
	var sb strings.Builder
	for _, a := range anchors {
		header := anchorTypeHeader[a.Type]
		sb.WriteString("### ")
		sb.WriteString(header)
		sb.WriteString("\n")
		sb.WriteString(a.Content)
		sb.WriteString("\n\n")
	}
	return strings.TrimSpace(sb.String())
}

func (c *ProgressiveCompactor) updateLastState(summary string, anchors []Anchor) {
	c.lastSummary = summary
	c.lastAnchors = anchors
}

func (c *ProgressiveCompactor) fallbackCompact(msgs []llm.Message, reason string) ([]llm.Message, CompactionRecord) {
	result := c.fallback().Compact(msgs)
	preserved := len(result) - 1
	if preserved < 0 {
		preserved = 0
	}
	return result, CompactionRecord{
		PreservedTail: preserved,
		Error:         reason,
	}
}

func (c *ProgressiveCompactor) fallback() Compactor {
	if c.Fallback != nil {
		return c.Fallback
	}
	return &TokenBudgetCompactor{
		MaxTokens:       c.ContextWindow * 80 / 100,
		MinTailMessages: c.minTail(),
	}
}

func (c *ProgressiveCompactor) minTail() int {
	if c.MinTailMessages <= 0 {
		return 6
	}
	return c.MinTailMessages
}

func orDefaultFloat(v, fallback float64) float64 {
	if v > 0 {
		return v
	}
	return fallback
}
