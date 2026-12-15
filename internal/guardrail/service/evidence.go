package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gorm.io/gorm"

	guardrailapi "github.com/Karlsk/murmur/internal/guardrail/api"
)

// GetByEvidenceID 按全局唯一 evidence_id 查询原始不可变证据详情（GET /api/v1/evidences/:evidenceId）。
func (s *guardrailService) GetByEvidenceID(ctx context.Context, evidenceID string) (*guardrailapi.EvidenceDetailSchema, error) {
	eid := strings.TrimSpace(evidenceID)
	if eid == "" {
		return nil, guardrailapi.ErrEvidenceNotFound
	}
	ev, err := s.store.GetEvidenceByEID(ctx, eid)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, guardrailapi.ErrEvidenceNotFound
		}
		return nil, fmt.Errorf("get evidence %q: %w", eid, err)
	}
	return toEvidenceDetail(ev), nil
}

// ValidateCitations 核验 evidenceIDs 是否全部真实存在且归属于指定 runID（spec 04 §3.2）。
// 返回缺失或归属不匹配的 evidence_id 列表（去重、保序、全合法返回非 nil 空切片）。
func (s *guardrailService) ValidateCitations(ctx context.Context, runID uint64, evidenceIDs []string) ([]string, error) {
	if len(evidenceIDs) == 0 {
		return []string{}, nil
	}
	uniq := make([]string, 0, len(evidenceIDs))
	seen := make(map[string]struct{}, len(evidenceIDs))
	for _, id := range evidenceIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		uniq = append(uniq, id)
	}
	if len(uniq) == 0 {
		return []string{}, nil
	}
	found, err := s.store.ListEvidenceIDsByRunID(ctx, runID, uniq)
	if err != nil {
		return nil, fmt.Errorf("validate evidence citations for run %d: %w", runID, err)
	}
	foundSet := make(map[string]struct{}, len(found))
	for _, id := range found {
		foundSet[id] = struct{}{}
	}
	missing := make([]string, 0)
	for _, id := range uniq {
		if _, ok := foundSet[id]; !ok {
			missing = append(missing, id)
		}
	}
	return missing, nil
}

// ListByRunID 返回指定群智运行下的全部证据摘要（不含 raw_content 大列）。
func (s *guardrailService) ListByRunID(ctx context.Context, runID uint64) ([]guardrailapi.EvidenceSummarySchema, error) {
	rows, err := s.store.ListEvidencesByRunID(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("list evidences by run %d: %w", runID, err)
	}
	out := make([]guardrailapi.EvidenceSummarySchema, 0, len(rows))
	for i := range rows {
		out = append(out, toEvidenceSummary(&rows[i]))
	}
	return out, nil
}

// ListByConversationMessage 返回单轮对话消息关联的全部证据摘要（供 spec 14 轨迹聚合使用）。
func (s *guardrailService) ListByConversationMessage(ctx context.Context, conversationID, messageID uint64) ([]guardrailapi.EvidenceSummarySchema, error) {
	rows, err := s.store.ListEvidencesByConvMsg(ctx, conversationID, messageID)
	if err != nil {
		return nil, fmt.Errorf("list evidences by conv %d msg %d: %w", conversationID, messageID, err)
	}
	out := make([]guardrailapi.EvidenceSummarySchema, 0, len(rows))
	for i := range rows {
		out = append(out, toEvidenceSummary(&rows[i]))
	}
	return out, nil
}

func toEvidenceSummary(e *ToolEvidence) guardrailapi.EvidenceSummarySchema {
	args := e.ArgsJSON
	if args == nil {
		args = map[string]any{}
	}
	return guardrailapi.EvidenceSummarySchema{
		ID:              strconv.FormatUint(e.ID, 10),
		EvidenceID:      e.EvidenceID,
		RunID:           optUint64Str(e.RunID),
		ConversationID:  optUint64Str(e.ConversationID),
		MessageID:       optUint64Str(e.MessageID),
		ProducerAgentID: optUint64Str(e.ProducerAgentID),
		DeviceID:        e.DeviceID,
		SourceType:      e.SourceType,
		SourceTool:      e.SourceTool,
		ArgsJSON:        args,
		Summary:         e.Summary,
		RawTruncated:    e.RawTruncated,
		RawSHA256:       e.RawSHA256,
		IsError:         e.IsError,
		BlockedReason:   e.BlockedReason,
		DurationMs:      e.DurationMs,
		CollectedAt:     e.CollectedAt,
	}
}

func toEvidenceDetail(e *ToolEvidence) *guardrailapi.EvidenceDetailSchema {
	return &guardrailapi.EvidenceDetailSchema{
		EvidenceSummarySchema: toEvidenceSummary(e),
		RawContent:            e.RawContent,
	}
}

func optUint64Str(v *uint64) *string {
	if v == nil {
		return nil
	}
	s := strconv.FormatUint(*v, 10)
	return &s
}
