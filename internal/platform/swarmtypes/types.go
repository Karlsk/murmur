// Package swarmtypes 定义群体智能运维跨模块冻结纯数据结构（ADR §3）：
// 仅依赖 Go 标准库，零 internal/ 依赖；二期云边协议包 pkg/swarmproto 可直接复用/别名导出。
package swarmtypes

import "time"

type AgentRole string

const (
	RoleCoordinator AgentRole = "coordinator"
	RoleSpecialist  AgentRole = "specialist"
	RoleReviewer    AgentRole = "reviewer"
	RoleEdgeDevice  AgentRole = "edge_device"
)

type RuntimeKind string

const (
	RuntimeLocalReact     RuntimeKind = "local_react"
	RuntimeWorkflowBacked RuntimeKind = "workflow_backed"
	RuntimeRemoteEdge     RuntimeKind = "remote_edge"
)

type RiskLevel string

const (
	RiskReadOnly   RiskLevel = "L0_READ_ONLY"
	RiskLowWrite   RiskLevel = "L1_LOW_WRITE"
	RiskHighChange RiskLevel = "L2_HIGH_CHANGE"
)

// EvidenceEnvelope 全局不可变证据信封（本地 MCP、云端 Specialist、设备端 Edge Agent 同构）。
type EvidenceEnvelope struct {
	EvidenceID      string    `json:"evidence_id"`
	RunID           string    `json:"run_id"`
	ProducerAgentID string    `json:"producer_agent_id"`
	DeviceID        string    `json:"device_id,omitempty"` // 二期设备端填充
	SourceType      string    `json:"source_type"`         // mcp | workflow | edge_cli | netconf | gnmi | skill | sandbox
	SourceTool      string    `json:"source_tool"`
	ArgsJSON        string    `json:"args_json"`
	Summary         string    `json:"summary"`
	RawSHA256       string    `json:"raw_sha256"`
	CollectedAt     time.Time `json:"collected_at"`
}

// AgentCard 统一能力画像（中心 Specialist 与二期 Edge Agent 共用）。
type AgentCard struct {
	AgentID     string            `json:"agent_id"`
	Name        string            `json:"name"`
	Role        AgentRole         `json:"role"`
	RuntimeKind RuntimeKind       `json:"runtime_kind"`
	WhenToUse   string            `json:"when_to_use"`
	Labels      map[string]string `json:"labels,omitempty"`
	Online      bool              `json:"online"` // 本地常为 true；二期由 edge heartbeat 维护
}
