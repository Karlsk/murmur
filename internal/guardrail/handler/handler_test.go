package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	guardrailapi "github.com/Karlsk/murmur/internal/guardrail/api"
	"github.com/Karlsk/murmur/internal/platform/errs"
	"github.com/Karlsk/murmur/internal/platform/schema"
	"github.com/Karlsk/murmur/internal/platform/tool"
)

type fakeGuardrailSvc struct {
	injected   error
	detail     *guardrailapi.PermissionGroupDetailSchema
	listRes    *guardrailapi.PermissionGroupListResult
	evalRes    *guardrailapi.EvaluateResult
	evDetail   *guardrailapi.EvidenceDetailSchema
	gotEvalReq guardrailapi.EvaluateReq
	gotUpdate  uint64
}

func (f *fakeGuardrailSvc) Create(_ context.Context, req guardrailapi.UpsertPermissionGroupReq) (*guardrailapi.PermissionGroupDetailSchema, error) {
	if f.injected != nil {
		return nil, f.injected
	}
	return &guardrailapi.PermissionGroupDetailSchema{
		PermissionGroupSchema: guardrailapi.PermissionGroupSchema{
			BaseSchema: schema.BaseSchema{ID: "1"},
			Name:       req.Name,
			SafetyMode: req.SafetyMode,
		},
		Rules: []guardrailapi.GuardrailRuleSchema{},
	}, nil
}

func (f *fakeGuardrailSvc) List(_ context.Context, req guardrailapi.ListPermissionGroupsReq) (*guardrailapi.PermissionGroupListResult, error) {
	if f.injected != nil {
		return nil, f.injected
	}
	if f.listRes != nil {
		return f.listRes, nil
	}
	return &guardrailapi.PermissionGroupListResult{Items: []guardrailapi.PermissionGroupListItem{}, Page: 1, PageSize: 20, Total: 0}, nil
}

func (f *fakeGuardrailSvc) Get(_ context.Context, _ uint64) (*guardrailapi.PermissionGroupDetailSchema, error) {
	if f.injected != nil {
		return nil, f.injected
	}
	if f.detail == nil {
		return nil, guardrailapi.ErrPermissionGroupNotFound
	}
	return f.detail, nil
}

func (f *fakeGuardrailSvc) Update(_ context.Context, id uint64, req guardrailapi.UpsertPermissionGroupReq) (*guardrailapi.PermissionGroupDetailSchema, error) {
	if f.injected != nil {
		return nil, f.injected
	}
	f.gotUpdate = id
	return &guardrailapi.PermissionGroupDetailSchema{
		PermissionGroupSchema: guardrailapi.PermissionGroupSchema{
			BaseSchema: schema.BaseSchema{ID: "1"},
			Name:       req.Name,
			SafetyMode: req.SafetyMode,
		},
		Rules: []guardrailapi.GuardrailRuleSchema{},
	}, nil
}

func (f *fakeGuardrailSvc) Delete(_ context.Context, _ uint64) error {
	return f.injected
}

func (f *fakeGuardrailSvc) Evaluate(_ context.Context, req guardrailapi.EvaluateReq) (*guardrailapi.EvaluateResult, error) {
	if f.injected != nil {
		return nil, f.injected
	}
	f.gotEvalReq = req
	if f.evalRes != nil {
		return f.evalRes, nil
	}
	return &guardrailapi.EvaluateResult{Action: "deny", RiskLevel: "L2_HIGH_CHANGE", Reason: "blocked", CandidateNames: []string{req.ToolName}}, nil
}

func (f *fakeGuardrailSvc) BuildToolHook(guardrailapi.HookScope) tool.ToolHook { return nil }

func (f *fakeGuardrailSvc) GetByEvidenceID(_ context.Context, _ string) (*guardrailapi.EvidenceDetailSchema, error) {
	if f.injected != nil {
		return nil, f.injected
	}
	if f.evDetail == nil {
		return nil, guardrailapi.ErrEvidenceNotFound
	}
	return f.evDetail, nil
}

func (f *fakeGuardrailSvc) ValidateCitations(context.Context, uint64, []string) ([]string, error) {
	return []string{}, nil
}

func (f *fakeGuardrailSvc) ListByRunID(context.Context, uint64) ([]guardrailapi.EvidenceSummarySchema, error) {
	return []guardrailapi.EvidenceSummarySchema{}, nil
}

func (f *fakeGuardrailSvc) ListByConversationMessage(context.Context, uint64, uint64) ([]guardrailapi.EvidenceSummarySchema, error) {
	return []guardrailapi.EvidenceSummarySchema{}, nil
}

func newTestRouter(svc *fakeGuardrailSvc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	New(svc, svc).RegisterRoutes(r.Group("/api/v1"))
	return r
}

func doReq(t *testing.T, r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

type envelope struct {
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Error   *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func parseEnv(t *testing.T, b []byte) envelope {
	t.Helper()
	var e envelope
	require.NoError(t, json.Unmarshal(b, &e), "body: %s", b)
	return e
}

func TestPermissionGroupEndpoints(t *testing.T) {
	t.Run("POST /permission-groups 201 与 400 非法正则 与 409 重名", func(t *testing.T) {
		svc := &fakeGuardrailSvc{}
		r := newTestRouter(svc)

		w := doReq(t, r, http.MethodPost, "/api/v1/permission-groups",
			`{"name":"core-ro","safety_mode":"STRICT_READ_ONLY","rules":[{"tool_pattern":"display_*","risk_level":"L0_READ_ONLY","action":"allow"}]}`)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

		wBad := doReq(t, r, http.MethodPost, "/api/v1/permission-groups",
			`{"name":"bad","safety_mode":"STRICT_READ_ONLY","rules":[{"tool_pattern":"*","risk_level":"L2_HIGH_CHANGE","action":"deny","arg_regex":"[bad("}]}`)
		assert.Equal(t, http.StatusBadRequest, wBad.Code, wBad.Body.String())
		assert.Equal(t, errs.ErrValidationFailed.Error(), parseEnv(t, wBad.Body.Bytes()).Error.Code)

		svc.injected = guardrailapi.ErrPermissionGroupNameConflict
		wConflict := doReq(t, r, http.MethodPost, "/api/v1/permission-groups",
			`{"name":"dup","safety_mode":"STRICT_READ_ONLY","rules":[]}`)
		assert.Equal(t, http.StatusConflict, wConflict.Code)
		assert.Equal(t, guardrailapi.ErrPermissionGroupNameConflict.Error(), parseEnv(t, wConflict.Body.Bytes()).Error.Code)
	})

	t.Run("GET list / detail / PUT update / DELETE 204 & 409 in-use", func(t *testing.T) {
		svc := &fakeGuardrailSvc{
			detail: &guardrailapi.PermissionGroupDetailSchema{
				PermissionGroupSchema: guardrailapi.PermissionGroupSchema{BaseSchema: schema.BaseSchema{ID: "1"}, Name: "core-ro"},
				Rules:                 []guardrailapi.GuardrailRuleSchema{},
			},
		}
		r := newTestRouter(svc)

		wList := doReq(t, r, http.MethodGet, "/api/v1/permission-groups?page=1&page_size=20", "")
		assert.Equal(t, http.StatusOK, wList.Code)

		wGet := doReq(t, r, http.MethodGet, "/api/v1/permission-groups/1", "")
		assert.Equal(t, http.StatusOK, wGet.Code)

		wPut := doReq(t, r, http.MethodPut, "/api/v1/permission-groups/1",
			`{"name":"core-v2","safety_mode":"APPROVAL_ON_WRITE","rules":[]}`)
		assert.Equal(t, http.StatusOK, wPut.Code)
		assert.Equal(t, uint64(1), svc.gotUpdate)

		wDel := doReq(t, r, http.MethodDelete, "/api/v1/permission-groups/1", "")
		assert.Equal(t, http.StatusNoContent, wDel.Code)

		svc.injected = guardrailapi.ErrPermissionGroupInUse
		wInUse := doReq(t, r, http.MethodDelete, "/api/v1/permission-groups/1", "")
		assert.Equal(t, http.StatusConflict, wInUse.Code)
		assert.Equal(t, guardrailapi.ErrPermissionGroupInUse.Error(), parseEnv(t, wInUse.Body.Bytes()).Error.Code)
	})

	t.Run("POST /permission-groups/:id/evaluate 200 与 404", func(t *testing.T) {
		svc := &fakeGuardrailSvc{}
		r := newTestRouter(svc)

		w := doReq(t, r, http.MethodPost, "/api/v1/permission-groups/3/evaluate",
			`{"tool_name":"s1__reset_bgp","args":{"peer":"10.0.0.1"}}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, uint64(3), svc.gotEvalReq.GroupID)
		assert.Equal(t, "s1__reset_bgp", svc.gotEvalReq.ToolName)

		svc.injected = guardrailapi.ErrPermissionGroupNotFound
		w404 := doReq(t, r, http.MethodPost, "/api/v1/permission-groups/999/evaluate", `{"tool_name":"x"}`)
		assert.Equal(t, http.StatusNotFound, w404.Code)
		assert.Equal(t, guardrailapi.ErrPermissionGroupNotFound.Error(), parseEnv(t, w404.Body.Bytes()).Error.Code)
	})
}

func TestEvidenceEndpoints(t *testing.T) {
	svc := &fakeGuardrailSvc{
		evDetail: &guardrailapi.EvidenceDetailSchema{
			EvidenceSummarySchema: guardrailapi.EvidenceSummarySchema{ID: "1", EvidenceID: "ev_01TEST", SourceTool: "s1__show"},
			RawContent:            "raw text",
		},
	}
	r := newTestRouter(svc)

	w := doReq(t, r, http.MethodGet, "/api/v1/evidences/ev_01TEST", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	svc.evDetail = nil
	w404 := doReq(t, r, http.MethodGet, "/api/v1/evidences/ev_MISSING", "")
	assert.Equal(t, http.StatusNotFound, w404.Code)
	assert.Equal(t, guardrailapi.ErrEvidenceNotFound.Error(), parseEnv(t, w404.Body.Bytes()).Error.Code)

	svc.injected = guardrailapi.ErrGuardrailBlocked
	w403 := doReq(t, r, http.MethodGet, "/api/v1/evidences/ev_X", "")
	assert.Equal(t, http.StatusForbidden, w403.Code)
	assert.Equal(t, guardrailapi.ErrGuardrailBlocked.Error(), parseEnv(t, w403.Body.Bytes()).Error.Code)

	svc.injected = guardrailapi.ErrEvidenceCitationInvalid
	w422 := doReq(t, r, http.MethodGet, "/api/v1/evidences/ev_X", "")
	assert.Equal(t, http.StatusUnprocessableEntity, w422.Code)
	assert.Equal(t, guardrailapi.ErrEvidenceCitationInvalid.Error(), parseEnv(t, w422.Body.Bytes()).Error.Code)
}
