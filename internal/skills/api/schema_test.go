package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSentinelErrors(t *testing.T) {
	assert.Equal(t, "SKILL_NOT_FOUND", ErrSkillNotFound.Error())
	assert.Equal(t, "SKILL_NAME_CONFLICT", ErrSkillNameConflict.Error())
	assert.Equal(t, "SKILL_IN_USE", ErrSkillInUse.Error())
}

func TestCreateSkillReqValidate(t *testing.T) {
	tests := []struct {
		name    string
		req     CreateSkillReq
		wantErr bool
	}{
		{
			name: "valid minimal",
			req:  CreateSkillReq{Name: "bgp-peer-diagnosis", Description: "BGP SOP", Body: "# SOP"},
		},
		{
			name: "valid underscore and digits",
			req:  CreateSkillReq{Name: "01_isis_flap-v2", Body: "content"},
		},
		{
			name:    "uppercase rejected",
			req:     CreateSkillReq{Name: "BGP-Peer", Body: "content"},
			wantErr: true,
		},
		{
			name:    "space rejected",
			req:     CreateSkillReq{Name: "bgp peer", Body: "content"},
			wantErr: true,
		},
		{
			name:    "leading hyphen rejected",
			req:     CreateSkillReq{Name: "-bgp", Body: "content"},
			wantErr: true,
		},
		{
			name:    "leading underscore rejected",
			req:     CreateSkillReq{Name: "_bgp", Body: "content"},
			wantErr: true,
		},
		{
			name:    "name over 64 chars rejected",
			req:     CreateSkillReq{Name: strings.Repeat("a", 65), Body: "content"},
			wantErr: true,
		},
		{
			name:    "empty name rejected",
			req:     CreateSkillReq{Name: "", Body: "content"},
			wantErr: true,
		},
		{
			name:    "description over 512 chars rejected",
			req:     CreateSkillReq{Name: "ok-name", Description: strings.Repeat("d", 513), Body: "content"},
			wantErr: true,
		},
		{
			name:    "empty body rejected",
			req:     CreateSkillReq{Name: "ok-name", Body: ""},
			wantErr: true,
		},
		{
			name:    "body over 65536 chars rejected",
			req:     CreateSkillReq{Name: "ok-name", Body: strings.Repeat("b", 65537)},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.req.Validate()
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestUpdateSkillReqValidate(t *testing.T) {
	req := UpdateSkillReq{ID: 0, Name: "bgp-sop", Body: "body"}
	require.Error(t, req.Validate(), "id=0 must fail")

	req.ID = 10
	require.NoError(t, req.Validate())

	// JSON unmarshal must ignore "id" in body (json:"-" protection)
	var decoded UpdateSkillReq
	decoded.ID = 7
	err := json.Unmarshal([]byte(`{"id":999,"name":"bgp-sop","description":"d","body":"b"}`), &decoded)
	require.NoError(t, err)
	assert.Equal(t, uint64(7), decoded.ID)
}

func TestSkillSummaryJSONOmitsBody(t *testing.T) {
	summary := SkillSummarySchema{
		Name:        "bgp-peer-diagnosis",
		Description: "BGP 排错 SOP",
		ContentHash: "abc123",
		Version:     2,
		Enabled:     true,
		CreatedBy:   "admin",
	}
	summary.ID = "42"

	b, err := json.Marshal(summary)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(b, &m))
	assert.Equal(t, "42", m["id"])
	assert.Equal(t, "bgp-peer-diagnosis", m["name"])
	_, hasBody := m["body"]
	assert.False(t, hasBody, "summary must NOT serialize body")

	detail := SkillDetailSchema{SkillSummarySchema: summary, Body: "# Full SOP"}
	b2, err := json.Marshal(detail)
	require.NoError(t, err)
	var m2 map[string]any
	require.NoError(t, json.Unmarshal(b2, &m2))
	assert.Equal(t, "# Full SOP", m2["body"])
}

func TestFormatSkillsPrompt(t *testing.T) {
	assert.Equal(t, "", FormatSkillsPrompt(nil))
	assert.Equal(t, "", FormatSkillsPrompt([]SkillSummarySchema{}))

	out := FormatSkillsPrompt([]SkillSummarySchema{
		{Name: "bgp-peer-diagnosis", Description: "BGP 邻居状态震荡与排错标准作业书"},
		{Name: "isis-flap-check", Description: "IS-IS 邻接震荡排查"},
	})
	want := "## Available Skills (Progressive Disclosure)\n" +
		"仅在需要对应运维 SOP 时调用 `use_skill(skill_name)` 获取全文：\n" +
		"- `bgp-peer-diagnosis`: BGP 邻居状态震荡与排错标准作业书\n" +
		"- `isis-flap-check`: IS-IS 邻接震荡排查"
	assert.Equal(t, want, out)
}
