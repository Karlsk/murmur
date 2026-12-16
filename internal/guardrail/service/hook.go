package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	guardrailapi "github.com/Karlsk/murmur/internal/guardrail/api"
	"github.com/Karlsk/murmur/internal/platform/redisx"
	"github.com/Karlsk/murmur/internal/platform/swarmtypes"
	"github.com/Karlsk/murmur/internal/platform/tool"
)

const (
	roCacheTTL             = 15 * time.Second
	roCacheOpTimeout       = 200 * time.Millisecond
	evidencePersistTimeout = 5 * time.Second
	maxEvidenceRawLen      = 256 * 1024 // 256KB 原文落盘上限（超出截断并置 raw_truncated=true）
	maxEvidenceSumRune     = 300
)

type roCache interface {
	Get(ctx context.Context, key string) (string, bool, error)
	Set(ctx context.Context, key, val string, ttl time.Duration) error
}

type redisROCache struct {
	rdb *redis.Client
}

func (c *redisROCache) Get(ctx context.Context, key string) (string, bool, error) {
	cctx, cancel := context.WithTimeout(ctx, roCacheOpTimeout)
	defer cancel()
	val, err := c.rdb.Get(cctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

func (c *redisROCache) Set(ctx context.Context, key, val string, ttl time.Duration) error {
	cctx, cancel := context.WithTimeout(ctx, roCacheOpTimeout)
	defer cancel()
	return c.rdb.Set(cctx, key, val, ttl).Err()
}

type callMeta struct {
	startedAt time.Time
	cacheKey  string
	cacheable bool
	fromCache bool
}

type guardrailHook struct {
	svc   *guardrailService
	scope guardrailapi.HookScope

	mu    sync.Mutex
	calls map[string]callMeta
}

// BuildToolHook 按给定作用域构造实现 platform/tool.ToolHook 的护栏实例。
func (s *guardrailService) BuildToolHook(scope guardrailapi.HookScope) tool.ToolHook {
	return &guardrailHook{
		svc:   s,
		scope: scope,
		calls: make(map[string]callMeta),
	}
}

// BeforeExecute 执行 spec 04 §3.1 四步硬门禁与 15s 只读幂等缓存查询：
//  1. 缺失权限组 Fail-Closed 硬拒绝 + 组级/会话级安全模式“只严不松”合并；
//  2. 逻辑名/裸名/派生名双匹配规则链 + 内置运维防呆；
//  3. 审批一次性放行令牌（仅跳过匹配 call.ID 的 HookAsk，绝不绕过 STRICT_READ_ONLY 或 HookDeny）；
//  4. L0_READ_ONLY && Allow 时查 Redis 15s 只读缓存（200ms 超时 Fail-Open 降级）。
func (h *guardrailHook) BeforeExecute(ctx context.Context, call tool.ToolCall, args map[string]any) (context.Context, tool.HookDecision, error) {
	effectiveMode := h.scope.SafetyMode
	var rules []GuardrailRule

	if h.scope.PermissionGroupID != nil && *h.scope.PermissionGroupID > 0 {
		gid := *h.scope.PermissionGroupID
		g, err := h.svc.store.GetGroupByID(ctx, gid)
		if err != nil {
			reason := fmt.Sprintf("权限组 #%d 加载失败或不存在，已按 Fail-Closed 拒绝执行", gid)
			slog.ErrorContext(ctx, "guardrail: fail-closed due to missing or unreadable permission group",
				"permission_group_id", gid, "tool", call.Name, "err", err)
			h.recordBlockedEvidence(ctx, call, args, reason)
			return ctx, tool.HookDecision{
				Action:    tool.HookDeny,
				Reason:    reason,
				RiskLevel: string(swarmtypes.RiskHighChange),
			}, nil
		}
		effectiveMode = stricterSafetyMode(g.SafetyMode, h.scope.SafetyMode)
		rules, err = h.svc.store.ListRulesByGroup(ctx, g.ID)
		if err != nil {
			reason := fmt.Sprintf("权限组 #%d 规则链加载失败，已按 Fail-Closed 拒绝执行", gid)
			slog.ErrorContext(ctx, "guardrail: fail-closed due to rule load error",
				"permission_group_id", gid, "tool", call.Name, "err", err)
			h.recordBlockedEvidence(ctx, call, args, reason)
			return ctx, tool.HookDecision{
				Action:    tool.HookDeny,
				Reason:    reason,
				RiskLevel: string(swarmtypes.RiskHighChange),
			}, nil
		}
	}

	candidates := h.svc.resolveCandidateNames(ctx, call.Name)
	eval := evaluatePolicy(effectiveMode, rules, candidates, args)

	var ruleID uint64
	if eval.MatchedRuleID != nil {
		ruleID, _ = strconv.ParseUint(*eval.MatchedRuleID, 10, 64)
	}

	switch eval.Action {
	case guardrailapi.ActionDeny:
		h.recordBlockedEvidence(ctx, call, args, eval.Reason)
		return ctx, tool.HookDecision{
			Action:    tool.HookDeny,
			Reason:    eval.Reason,
			RiskLevel: eval.RiskLevel,
			RuleID:    ruleID,
		}, nil

	case guardrailapi.ActionAsk:
		if approvedID, ok := guardrailapi.ApprovedCallIDFrom(ctx); ok && approvedID == call.ID {
			slog.InfoContext(ctx, "guardrail: call approved by HITL token", "call_id", call.ID, "tool", call.Name)
		} else {
			return ctx, tool.HookDecision{
				Action:    tool.HookAsk,
				Reason:    eval.Reason,
				RiskLevel: eval.RiskLevel,
				RuleID:    ruleID,
			}, nil
		}
	}

	// 允许执行：记录起始时间；仅对经规则显式标注为 L0_READ_ONLY 且 Allow 的非工作流调用启用 15s 只读幂等缓存，
	// 防止 PERMISSIVE / 未绑权限组下的未知或写工具被误缓存；wf__ 虚拟工具按 spec 05 D2 跳过只读结果缓存，
	// 避免不同 Agent 同别名串用结果或绕过工作流实时发布状态检查（权限/审批/Evidence 完整保留）。
	meta := callMeta{startedAt: time.Now()}
	if !strings.HasPrefix(call.Name, "wf__") && eval.MatchedRuleID != nil && eval.RiskLevel == string(swarmtypes.RiskReadOnly) && eval.Action == guardrailapi.ActionAllow && h.svc.cache != nil {
		ck := buildROCacheKey(call.Name, args)
		meta.cacheKey = ck
		meta.cacheable = true
		cached, hit, err := h.svc.cache.Get(ctx, ck)
		if err != nil {
			slog.WarnContext(ctx, "guardrail: readonly cache read failed; fail-open", "tool", call.Name, "err", err)
		} else if hit {
			meta.fromCache = true
			h.trackCall(call.ID, meta)
			return ctx, tool.HookDecision{
				Action:    tool.HookAllow,
				Reason:    eval.Reason,
				RiskLevel: eval.RiskLevel,
				RuleID:    ruleID,
				CachedResult: &tool.ToolResult{
					CallID:  call.ID,
					Name:    call.Name,
					Content: cached,
				},
			}, nil
		}
	}

	h.trackCall(call.ID, meta)
	return ctx, tool.HookDecision{
		Action:    tool.HookAllow,
		Reason:    eval.Reason,
		RiskLevel: eval.RiskLevel,
		RuleID:    ruleID,
	}, nil
}

// AfterExecute 回填 15s 只读缓存（非错误、非缓存命中）、脱钩父 ctx 取消同步落盘不可变 Evidence，
// 并按 spec 04 §3.2 冻结格式前置 [evidence_id: ev_... | tool: ... | collected_at: ...] 头部。
func (h *guardrailHook) AfterExecute(ctx context.Context, call tool.ToolCall, args map[string]any, res tool.ToolResult) tool.ToolResult {
	meta, hasMeta := h.popCall(call.ID)
	durMs := 0
	if hasMeta {
		durMs = int(time.Since(meta.startedAt).Milliseconds())
	}

	// 1. 回填 L0 只读 15s 缓存（仅回源且成功的调用回填，写失败仅 WARN 不影响返回）。
	if meta.cacheable && !meta.fromCache && !res.IsError && h.svc.cache != nil {
		if err := h.svc.cache.Set(context.WithoutCancel(ctx), meta.cacheKey, res.Content, roCacheTTL); err != nil {
			slog.WarnContext(ctx, "guardrail: readonly cache write failed; ignored", "tool", call.Name, "err", err)
		}
	}

	// 2. 同步落盘不可变 tool_evidences（脱钩请求取消 ctx，防止用户断连丢审计证据）。
	now := time.Now().UTC()
	eid := newEvidenceID(now)
	rawContent, truncated := truncateBytesUTF8(res.Content, maxEvidenceRawLen)
	hash := sha256Hex(res.Content)

	ev := &ToolEvidence{
		EvidenceID:      eid,
		RunID:           h.scope.RunID,
		ConversationID:  h.scope.ConversationID,
		MessageID:       h.scope.MessageID,
		ProducerAgentID: h.scope.ProducerAgentID,
		DeviceID:        h.scope.DeviceID,
		SourceType:      resolveSourceType(h.scope.SourceType, call.Name),
		SourceTool:      call.Name,
		ArgsJSON:        nonNilArgs(args),
		Summary:         truncateRunes(res.Content, maxEvidenceSumRune),
		RawContent:      rawContent,
		RawTruncated:    truncated,
		RawSHA256:       hash,
		IsError:         res.IsError,
		DurationMs:      durMs,
		CollectedAt:     now,
	}
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), evidencePersistTimeout)
	defer cancel()
	if err := h.svc.store.CreateEvidence(persistCtx, ev); err != nil {
		slog.ErrorContext(ctx, "guardrail: persist tool evidence failed", "evidence_id", eid, "tool", call.Name, "err", err)
		return res
	}

	res.Content = formatEvidenceHeader(eid, call.Name, now) + "\n" + res.Content
	return res
}

func (h *guardrailHook) recordBlockedEvidence(ctx context.Context, call tool.ToolCall, args map[string]any, reason string) {
	now := time.Now().UTC()
	eid := newEvidenceID(now)
	ev := &ToolEvidence{
		EvidenceID:      eid,
		RunID:           h.scope.RunID,
		ConversationID:  h.scope.ConversationID,
		MessageID:       h.scope.MessageID,
		ProducerAgentID: h.scope.ProducerAgentID,
		DeviceID:        h.scope.DeviceID,
		SourceType:      resolveSourceType(h.scope.SourceType, call.Name),
		SourceTool:      call.Name,
		ArgsJSON:        nonNilArgs(args),
		Summary:         truncateRunes("BLOCKED: "+reason, maxEvidenceSumRune),
		RawContent:      "",
		RawTruncated:    false,
		RawSHA256:       sha256Hex(""),
		IsError:         true,
		BlockedReason:   reason,
		DurationMs:      0,
		CollectedAt:     now,
	}
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), evidencePersistTimeout)
	defer cancel()
	if err := h.svc.store.CreateEvidence(persistCtx, ev); err != nil {
		slog.ErrorContext(ctx, "guardrail: persist blocked evidence failed", "evidence_id", eid, "tool", call.Name, "err", err)
	}
}

func (h *guardrailHook) trackCall(callID string, meta callMeta) {
	h.mu.Lock()
	h.calls[callID] = meta
	h.mu.Unlock()
}

func (h *guardrailHook) popCall(callID string) (callMeta, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	m, ok := h.calls[callID]
	delete(h.calls, callID)
	return m, ok
}

func buildROCacheKey(toolName string, args map[string]any) string {
	digest := sha256Hex(toolName + "|" + canonicalArgsJSON(args))
	return redisx.Key("guardrail", "ro", digest)
}

func formatEvidenceHeader(evidenceID, toolName string, collectedAt time.Time) string {
	return fmt.Sprintf("[evidence_id: %s | tool: %s | collected_at: %s]",
		evidenceID, toolName, collectedAt.UTC().Format(time.RFC3339))
}

func resolveSourceType(explicit, toolName string) string {
	if explicit != "" {
		return explicit
	}
	switch {
	case strings.HasPrefix(toolName, "wf__"):
		return guardrailapi.SourceTypeWorkflowTool
	case toolName == "sandbox_analyze":
		return guardrailapi.SourceTypeSandbox
	default:
		return guardrailapi.SourceTypeMCP
	}
}

func nonNilArgs(args map[string]any) map[string]any {
	if args == nil {
		return map[string]any{}
	}
	return args
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func truncateRunes(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit]) + "…"
}

func truncateBytesUTF8(s string, maxBytes int) (string, bool) {
	if len(s) <= maxBytes {
		return s, false
	}
	// 沿 UTF-8 字符边界回退避免截裂中文
	cut := maxBytes
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut], true
}
