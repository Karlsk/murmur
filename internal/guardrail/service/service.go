package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	guardrailapi "github.com/Karlsk/murmur/internal/guardrail/api"
	mcpapi "github.com/Karlsk/murmur/internal/mcp/api"
	"github.com/Karlsk/murmur/internal/platform/authctx"
	"github.com/Karlsk/murmur/internal/platform/errs"
	"github.com/Karlsk/murmur/internal/platform/page"
	platformschema "github.com/Karlsk/murmur/internal/platform/schema"
)

const (
	pgCodeUniqueViolation = "23505"
	pgCodeFKViolation     = "23503"
)

// mcpServerGetter 窄接口：仅用于按 serverID 解析逻辑名 <server_name>__<tool>（mcpServerSvc 天然满足）。
type mcpServerGetter interface {
	Get(ctx context.Context, req mcpapi.GetMCPServerReq) (*mcpapi.MCPServerDetailSchema, error)
}

// Option 为 guardrail service 注入可选依赖（MCP Server 逻辑名解析与 Redis 15s 只读缓存）。
type Option func(*guardrailService)

// WithMCPServers 注入 MCP Server 查询接口以支持逻辑名 <server_name>__<raw_tool> 双匹配。
func WithMCPServers(g mcpServerGetter) Option {
	return func(s *guardrailService) { s.mcpServers = g }
}

// WithRedis 注入 Redis 客户端以启用 L0_READ_ONLY 工具的 15s 只读幂等缓存（200ms Fail-Open）。
func WithRedis(rdb *redis.Client) Option {
	return func(s *guardrailService) {
		if rdb != nil {
			s.cache = &redisROCache{rdb: rdb}
		}
	}
}

type guardrailService struct {
	store      Store
	mcpServers mcpServerGetter
	cache      roCache
}

// New 构造 guardrail 模块对外双面孔：GuardrailService 与 EvidenceService（共享同一实例）。
func New(store Store, opts ...Option) (guardrailapi.GuardrailService, guardrailapi.EvidenceService) {
	s := &guardrailService{store: store}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s, s
}

// ---- PermissionGroup CRUD ----

func (s *guardrailService) Create(ctx context.Context, req guardrailapi.UpsertPermissionGroupReq) (*guardrailapi.PermissionGroupDetailSchema, error) {
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", errs.ErrValidationFailed, err)
	}
	g := &PermissionGroup{
		Name:        strings.TrimSpace(req.Name),
		Description: req.Description,
		SafetyMode:  req.SafetyMode,
		CreatedBy:   usernameFromCtx(ctx),
	}
	err := s.store.WithTx(ctx, func(tx Store) error {
		if err := tx.CreateGroup(ctx, g); err != nil {
			if isPGCode(err, pgCodeUniqueViolation) {
				return guardrailapi.ErrPermissionGroupNameConflict
			}
			return fmt.Errorf("create permission group: %w", err)
		}
		rules := buildRuleModels(g.ID, req.Rules)
		if err := tx.CreateRules(ctx, rules); err != nil {
			return fmt.Errorf("create guardrail rules: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.loadGroupDetail(ctx, g)
}

func (s *guardrailService) List(ctx context.Context, req guardrailapi.ListPermissionGroupsReq) (*guardrailapi.PermissionGroupListResult, error) {
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", errs.ErrValidationFailed, err)
	}
	res, err := s.store.ListGroups(ctx, page.NewOffset(req.Page, req.PageSize))
	if err != nil {
		return nil, fmt.Errorf("list permission groups: %w", err)
	}
	ids := make([]uint64, len(res.Items))
	for i := range res.Items {
		ids[i] = res.Items[i].ID
	}
	counts, err := s.store.CountRulesByGroupIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("count guardrail rules: %w", err)
	}
	items := make([]guardrailapi.PermissionGroupListItem, 0, len(res.Items))
	for i := range res.Items {
		items = append(items, guardrailapi.PermissionGroupListItem{
			PermissionGroupSchema: toGroupSchema(&res.Items[i]),
			RuleCount:             counts[res.Items[i].ID],
		})
	}
	return &guardrailapi.PermissionGroupListResult{
		Items:    items,
		Page:     res.Page,
		PageSize: res.PageSize,
		Total:    res.Total,
	}, nil
}

func (s *guardrailService) Get(ctx context.Context, id uint64) (*guardrailapi.PermissionGroupDetailSchema, error) {
	if id == 0 {
		return nil, guardrailapi.ErrPermissionGroupNotFound
	}
	g, err := s.store.GetGroupByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, guardrailapi.ErrPermissionGroupNotFound
		}
		return nil, fmt.Errorf("get permission group %d: %w", id, err)
	}
	return s.loadGroupDetail(ctx, g)
}

func (s *guardrailService) Update(ctx context.Context, id uint64, req guardrailapi.UpsertPermissionGroupReq) (*guardrailapi.PermissionGroupDetailSchema, error) {
	if id == 0 {
		return nil, guardrailapi.ErrPermissionGroupNotFound
	}
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", errs.ErrValidationFailed, err)
	}
	g, err := s.store.GetGroupByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, guardrailapi.ErrPermissionGroupNotFound
		}
		return nil, fmt.Errorf("get permission group %d: %w", id, err)
	}
	g.Name = strings.TrimSpace(req.Name)
	g.Description = req.Description
	g.SafetyMode = req.SafetyMode

	err = s.store.WithTx(ctx, func(tx Store) error {
		if err := tx.UpdateGroup(ctx, g); err != nil {
			if isPGCode(err, pgCodeUniqueViolation) {
				return guardrailapi.ErrPermissionGroupNameConflict
			}
			return fmt.Errorf("update permission group %d: %w", id, err)
		}
		if err := tx.DeleteRulesByGroup(ctx, id); err != nil {
			return fmt.Errorf("clear guardrail rules %d: %w", id, err)
		}
		if err := tx.CreateRules(ctx, buildRuleModels(id, req.Rules)); err != nil {
			return fmt.Errorf("replace guardrail rules %d: %w", id, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.loadGroupDetail(ctx, g)
}

func (s *guardrailService) Delete(ctx context.Context, id uint64) error {
	if id == 0 {
		return guardrailapi.ErrPermissionGroupNotFound
	}
	if err := s.store.DeleteGroup(ctx, id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return guardrailapi.ErrPermissionGroupNotFound
		}
		if isPGCode(err, pgCodeFKViolation) {
			return guardrailapi.ErrPermissionGroupInUse
		}
		return fmt.Errorf("delete permission group %d: %w", id, err)
	}
	return nil
}

// Evaluate 干跑评估接口（POST /api/v1/permission-groups/:id/evaluate）。
func (s *guardrailService) Evaluate(ctx context.Context, req guardrailapi.EvaluateReq) (*guardrailapi.EvaluateResult, error) {
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", errs.ErrValidationFailed, err)
	}
	g, err := s.store.GetGroupByID(ctx, req.GroupID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, guardrailapi.ErrPermissionGroupNotFound
		}
		return nil, fmt.Errorf("get permission group %d: %w", req.GroupID, err)
	}
	rules, err := s.store.ListRulesByGroup(ctx, g.ID)
	if err != nil {
		return nil, fmt.Errorf("list guardrail rules %d: %w", g.ID, err)
	}
	candidates := s.resolveCandidateNames(ctx, req.ToolName)
	res := evaluatePolicy(g.SafetyMode, rules, candidates, req.Args)
	return &res, nil
}

// resolveCandidateNames 为单次工具调用构建双匹配候选名称集：
// 原始名 + （若符合 s{serverID}__{rawTool}）裸名 rawTool + 逻辑名 <serverName>__<rawTool>。
func (s *guardrailService) resolveCandidateNames(ctx context.Context, toolName string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, 3)
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		if _, dup := seen[v]; dup {
			return
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	add(toolName)
	if serverID, rawTool, ok := parseDerivedMCPName(toolName); ok {
		add(rawTool)
		if s.mcpServers != nil {
			sv, err := s.mcpServers.Get(ctx, mcpapi.GetMCPServerReq{ID: serverID})
			if err != nil {
				slog.WarnContext(ctx, "guardrail: resolve mcp server logical name failed", "server_id", serverID, "err", err)
			} else if sv != nil && sv.Name != "" {
				add(sv.Name + "__" + rawTool)
			}
		}
	}
	return out
}

func (s *guardrailService) loadGroupDetail(ctx context.Context, g *PermissionGroup) (*guardrailapi.PermissionGroupDetailSchema, error) {
	rules, err := s.store.ListRulesByGroup(ctx, g.ID)
	if err != nil {
		return nil, fmt.Errorf("list guardrail rules %d: %w", g.ID, err)
	}
	ruleSchemas := make([]guardrailapi.GuardrailRuleSchema, 0, len(rules))
	for i := range rules {
		ruleSchemas = append(ruleSchemas, toRuleSchema(&rules[i]))
	}
	return &guardrailapi.PermissionGroupDetailSchema{
		PermissionGroupSchema: toGroupSchema(g),
		Rules:                 ruleSchemas,
	}, nil
}

func buildRuleModels(groupID uint64, reqs []guardrailapi.GuardrailRuleReq) []GuardrailRule {
	out := make([]GuardrailRule, 0, len(reqs))
	for _, r := range reqs {
		prio := r.Priority
		if prio == 0 {
			prio = guardrailapi.DefaultRulePriority
		}
		enabled := true
		if r.Enabled != nil {
			enabled = *r.Enabled
		}
		out = append(out, GuardrailRule{
			PermissionGroupID: groupID,
			ToolPattern:       strings.TrimSpace(r.ToolPattern),
			RiskLevel:         r.RiskLevel,
			Action:            r.Action,
			ArgRegex:          r.ArgRegex,
			Reason:            r.Reason,
			Priority:          prio,
			Enabled:           enabled,
		})
	}
	return out
}

func toGroupSchema(g *PermissionGroup) guardrailapi.PermissionGroupSchema {
	return guardrailapi.PermissionGroupSchema{
		BaseSchema: platformschema.BaseSchema{
			ID:        strconv.FormatUint(g.ID, 10),
			CreatedAt: g.CreatedAt,
			UpdatedAt: g.UpdatedAt,
		},
		Name:        g.Name,
		Description: g.Description,
		SafetyMode:  g.SafetyMode,
		CreatedBy:   g.CreatedBy,
	}
}

func toRuleSchema(r *GuardrailRule) guardrailapi.GuardrailRuleSchema {
	return guardrailapi.GuardrailRuleSchema{
		BaseSchema: platformschema.BaseSchema{
			ID:        strconv.FormatUint(r.ID, 10),
			CreatedAt: r.CreatedAt,
			UpdatedAt: r.UpdatedAt,
		},
		PermissionGroupID: strconv.FormatUint(r.PermissionGroupID, 10),
		ToolPattern:       r.ToolPattern,
		RiskLevel:         r.RiskLevel,
		Action:            r.Action,
		ArgRegex:          r.ArgRegex,
		Reason:            r.Reason,
		Priority:          r.Priority,
		Enabled:           r.Enabled,
	}
}

func isPGCode(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}

func usernameFromCtx(ctx context.Context) string {
	if u, ok := authctx.UserFrom(ctx); ok && u != nil {
		return u.Username
	}
	return ""
}
