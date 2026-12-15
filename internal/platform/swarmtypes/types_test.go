package swarmtypes

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConstantsPinned(t *testing.T) {
	assert.Equal(t, AgentRole("coordinator"), RoleCoordinator)
	assert.Equal(t, AgentRole("specialist"), RoleSpecialist)
	assert.Equal(t, AgentRole("reviewer"), RoleReviewer)
	assert.Equal(t, AgentRole("edge_device"), RoleEdgeDevice)

	assert.Equal(t, RuntimeKind("local_react"), RuntimeLocalReact)
	assert.Equal(t, RuntimeKind("workflow_backed"), RuntimeWorkflowBacked)
	assert.Equal(t, RuntimeKind("remote_edge"), RuntimeRemoteEdge)

	assert.Equal(t, RiskLevel("L0_READ_ONLY"), RiskReadOnly)
	assert.Equal(t, RiskLevel("L1_LOW_WRITE"), RiskLowWrite)
	assert.Equal(t, RiskLevel("L2_HIGH_CHANGE"), RiskHighChange)
}

func TestAgentCard_JSON(t *testing.T) {
	card := AgentCard{
		AgentID:     "42",
		Name:        "BGP 路由专家",
		Role:        RoleSpecialist,
		RuntimeKind: RuntimeLocalReact,
		WhenToUse:   "排查 BGP 邻居震荡与路由黑洞",
		Labels:      map[string]string{"domain": "bgp", "vendor": "cisco"},
		Online:      true,
	}

	raw, err := json.Marshal(card)
	require.NoError(t, err)

	var decoded AgentCard
	require.NoError(t, json.Unmarshal(raw, &decoded))
	assert.Equal(t, card, decoded)

	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	assert.Equal(t, "42", m["agent_id"])
	assert.Equal(t, "specialist", m["role"])
	assert.Equal(t, "local_react", m["runtime_kind"])
	assert.Equal(t, true, m["online"])
}

func TestEvidenceEnvelope_JSON(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	ev := EvidenceEnvelope{
		EvidenceID:      "ev-1",
		RunID:           "run-1",
		ProducerAgentID: "7",
		SourceType:      "mcp",
		SourceTool:      "s1__show_bgp",
		ArgsJSON:        `{"vrf":"default"}`,
		Summary:         "neighbor 10.0.0.1 Established",
		RawSHA256:       "abc123",
		CollectedAt:     now,
	}

	raw, err := json.Marshal(ev)
	require.NoError(t, err)

	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	_, hasDevice := m["device_id"]
	assert.False(t, hasDevice, "device_id 为空时 omitempty 省略")
	assert.Equal(t, "ev-1", m["evidence_id"])
	assert.Equal(t, "mcp", m["source_type"])

	var decoded EvidenceEnvelope
	require.NoError(t, json.Unmarshal(raw, &decoded))
	assert.Equal(t, ev, decoded)
}
