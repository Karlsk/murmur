// Package service 是 guardrail 模块的业务层：包含权限组 CRUD、规则评估引擎、
// 运行时 GuardrailHook（含 15s 只读缓存与后置不可变 Evidence 落盘）及 EvidenceService。
package service

import (
	"context"
	"time"

	"github.com/Karlsk/murmur/internal/platform/db"
	"github.com/Karlsk/murmur/internal/platform/page"
)

// PermissionGroup 对应 permission_groups 表（00025）：安全权限组主表，无软删。
type PermissionGroup struct {
	db.BaseMutable
	Name        string `gorm:"not null"`
	Description string `gorm:"not null"`
	SafetyMode  string `gorm:"not null"` // STRICT_READ_ONLY | APPROVAL_ON_WRITE | PERMISSIVE
	CreatedBy   string `gorm:"not null"`
}

func (PermissionGroup) TableName() string { return "permission_groups" }

// GuardrailRule 对应 guardrail_rules 表（00025）：参数级护栏规则链。
// 严禁对 Priority / Enabled 加 GORM default tag（防止零值 false 被静默覆盖）。
type GuardrailRule struct {
	db.BaseMutable
	PermissionGroupID uint64 `gorm:"not null"`
	ToolPattern       string `gorm:"not null"`
	RiskLevel         string `gorm:"not null"` // L0_READ_ONLY | L1_LOW_WRITE | L2_HIGH_CHANGE
	Action            string `gorm:"not null"` // allow | ask | deny
	ArgRegex          string `gorm:"not null"`
	Reason            string `gorm:"not null"`
	Priority          int    `gorm:"not null"`
	Enabled           bool   `gorm:"not null"`
}

func (GuardrailRule) TableName() string { return "guardrail_rules" }

// ToolEvidence 对应 tool_evidences 表（00025）：全网同构不可变证据记录。
// 严禁对布尔/数值列加 GORM default tag。
type ToolEvidence struct {
	ID              uint64 `gorm:"primaryKey;autoIncrement"`
	EvidenceID      string `gorm:"not null"`
	RunID           *uint64
	ConversationID  *uint64
	MessageID       *uint64
	ProducerAgentID *uint64
	DeviceID        string         `gorm:"not null"`
	SourceType      string         `gorm:"not null"` // mcp | workflow_tool | edge_agent | sandbox
	SourceTool      string         `gorm:"not null"`
	ArgsJSON        map[string]any `gorm:"type:jsonb;serializer:json"`
	Summary         string         `gorm:"not null"`
	RawContent      string         `gorm:"not null"`
	RawTruncated    bool           `gorm:"not null"`
	RawSHA256       string         `gorm:"not null"`
	IsError         bool           `gorm:"not null"`
	BlockedReason   string         `gorm:"not null"`
	DurationMs      int            `gorm:"not null"`
	CollectedAt     time.Time      `gorm:"type:timestamptz;not null;default:now()"`
}

func (ToolEvidence) TableName() string { return "tool_evidences" }

// Store 是 guardrail 模块的数据层接口，仅操作 permission_groups / guardrail_rules / tool_evidences。
// 错误原样上抛，业务哨兵翻译（23505 / 23503 / gorm.ErrRecordNotFound）在 service 层完成。
type Store interface {
	CreateGroup(ctx context.Context, g *PermissionGroup) error
	GetGroupByID(ctx context.Context, id uint64) (*PermissionGroup, error)
	ListGroups(ctx context.Context, p page.OffsetParams) (page.OffsetResult[PermissionGroup], error)
	UpdateGroup(ctx context.Context, g *PermissionGroup) error
	DeleteGroup(ctx context.Context, id uint64) error

	ListRulesByGroup(ctx context.Context, groupID uint64) ([]GuardrailRule, error)
	CountRulesByGroupIDs(ctx context.Context, ids []uint64) (map[uint64]int64, error)
	DeleteRulesByGroup(ctx context.Context, groupID uint64) error
	CreateRules(ctx context.Context, rules []GuardrailRule) error

	CreateEvidence(ctx context.Context, e *ToolEvidence) error
	GetEvidenceByEID(ctx context.Context, evidenceID string) (*ToolEvidence, error)
	ListEvidenceIDsByRunID(ctx context.Context, runID uint64, evidenceIDs []string) ([]string, error)
	ListEvidencesByRunID(ctx context.Context, runID uint64) ([]ToolEvidence, error)
	ListEvidencesByConvMsg(ctx context.Context, conversationID, messageID uint64) ([]ToolEvidence, error)

	WithTx(ctx context.Context, fn func(tx Store) error) error
}
