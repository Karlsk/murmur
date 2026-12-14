package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Karlsk/murmur/internal/platform/tool"
	skillsapi "github.com/Karlsk/murmur/internal/skills/api"
)

func init() {
	gin.SetMode(gin.TestMode)
}

type stubSkillService struct {
	createFn func(ctx context.Context, req skillsapi.CreateSkillReq) (*skillsapi.SkillDetailSchema, error)
	listFn   func(ctx context.Context, req skillsapi.ListSkillsReq) (*skillsapi.SkillListResult, error)
	getFn    func(ctx context.Context, id uint64) (*skillsapi.SkillDetailSchema, error)
	updateFn func(ctx context.Context, req skillsapi.UpdateSkillReq) (*skillsapi.SkillDetailSchema, error)
	deleteFn func(ctx context.Context, id uint64) error
}

func (s *stubSkillService) Create(ctx context.Context, req skillsapi.CreateSkillReq) (*skillsapi.SkillDetailSchema, error) {
	return s.createFn(ctx, req)
}
func (s *stubSkillService) List(ctx context.Context, req skillsapi.ListSkillsReq) (*skillsapi.SkillListResult, error) {
	return s.listFn(ctx, req)
}
func (s *stubSkillService) Get(ctx context.Context, id uint64) (*skillsapi.SkillDetailSchema, error) {
	return s.getFn(ctx, id)
}
func (s *stubSkillService) Update(ctx context.Context, req skillsapi.UpdateSkillReq) (*skillsapi.SkillDetailSchema, error) {
	return s.updateFn(ctx, req)
}
func (s *stubSkillService) Delete(ctx context.Context, id uint64) error {
	return s.deleteFn(ctx, id)
}
func (s *stubSkillService) ResolveForAgent(context.Context, []uint64) ([]skillsapi.SkillSummarySchema, tool.Source, error) {
	return nil, nil, nil
}

func setupRouter(svc skillsapi.SkillService) *gin.Engine {
	r := gin.New()
	v1 := r.Group("/api/v1")
	New(svc).RegisterRoutes(v1)
	return r
}

func TestHandler_CRUDAndErrors(t *testing.T) {
	detail := &skillsapi.SkillDetailSchema{
		SkillSummarySchema: skillsapi.SkillSummarySchema{Name: "bgp-sop", Description: "d", Version: 1, Enabled: true},
		Body:               "# SOP",
	}
	detail.ID = "1"

	t.Run("POST /api/v1/skills 201", func(t *testing.T) {
		r := setupRouter(&stubSkillService{
			createFn: func(_ context.Context, req skillsapi.CreateSkillReq) (*skillsapi.SkillDetailSchema, error) {
				assert.Equal(t, "bgp-sop", req.Name)
				return detail, nil
			},
		})
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/skills", bytes.NewBufferString(`{"name":"bgp-sop","description":"d","body":"# SOP"}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusCreated, w.Code)
	})

	t.Run("POST invalid name 400 and conflict 409", func(t *testing.T) {
		r := setupRouter(&stubSkillService{
			createFn: func(_ context.Context, _ skillsapi.CreateSkillReq) (*skillsapi.SkillDetailSchema, error) {
				return nil, skillsapi.ErrSkillNameConflict
			},
		})
		// Invalid name caught by Validate -> 400
		wBad := httptest.NewRecorder()
		reqBad := httptest.NewRequest(http.MethodPost, "/api/v1/skills", bytes.NewBufferString(`{"name":"Bad Name","body":"x"}`))
		reqBad.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(wBad, reqBad)
		assert.Equal(t, http.StatusBadRequest, wBad.Code)

		// Conflict -> 409 SKILL_NAME_CONFLICT
		wDup := httptest.NewRecorder()
		reqDup := httptest.NewRequest(http.MethodPost, "/api/v1/skills", bytes.NewBufferString(`{"name":"bgp-sop","body":"x"}`))
		reqDup.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(wDup, reqDup)
		assert.Equal(t, http.StatusConflict, wDup.Code)
		assert.Contains(t, wDup.Body.String(), "SKILL_NAME_CONFLICT")
	})

	t.Run("GET /api/v1/skills 200 offset pagination", func(t *testing.T) {
		r := setupRouter(&stubSkillService{
			listFn: func(_ context.Context, req skillsapi.ListSkillsReq) (*skillsapi.SkillListResult, error) {
				assert.Equal(t, 2, req.Page)
				assert.Equal(t, 10, req.PageSize)
				return &skillsapi.SkillListResult{Items: []skillsapi.SkillSummarySchema{detail.SkillSummarySchema}, Page: 2, PageSize: 10, Total: 11}, nil
			},
		})
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/skills?page=2&page_size=10", nil))
		assert.Equal(t, http.StatusOK, w.Code)
		var env map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
		assert.Equal(t, true, env["success"])
	})

	t.Run("GET /api/v1/skills/:id 200 and 404", func(t *testing.T) {
		r := setupRouter(&stubSkillService{
			getFn: func(_ context.Context, id uint64) (*skillsapi.SkillDetailSchema, error) {
				if id == 1 {
					return detail, nil
				}
				return nil, skillsapi.ErrSkillNotFound
			},
		})
		wOK := httptest.NewRecorder()
		r.ServeHTTP(wOK, httptest.NewRequest(http.MethodGet, "/api/v1/skills/1", nil))
		assert.Equal(t, http.StatusOK, wOK.Code)
		assert.Contains(t, wOK.Body.String(), "# SOP")

		w404 := httptest.NewRecorder()
		r.ServeHTTP(w404, httptest.NewRequest(http.MethodGet, "/api/v1/skills/99", nil))
		assert.Equal(t, http.StatusNotFound, w404.Code)
		assert.Contains(t, w404.Body.String(), "SKILL_NOT_FOUND")
	})

	t.Run("PUT /api/v1/skills/:id ignores body id and returns 200", func(t *testing.T) {
		r := setupRouter(&stubSkillService{
			updateFn: func(_ context.Context, req skillsapi.UpdateSkillReq) (*skillsapi.SkillDetailSchema, error) {
				assert.Equal(t, uint64(5), req.ID, "路径 id 不得被 body id 覆盖")
				return detail, nil
			},
		})
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/skills/5", bytes.NewBufferString(`{"id":999,"name":"bgp-sop","body":"# v2"}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("DELETE /api/v1/skills/:id 204 and 409 SKILL_IN_USE", func(t *testing.T) {
		r := setupRouter(&stubSkillService{
			deleteFn: func(_ context.Context, id uint64) error {
				if id == 1 {
					return nil
				}
				return skillsapi.ErrSkillInUse
			},
		})
		w204 := httptest.NewRecorder()
		r.ServeHTTP(w204, httptest.NewRequest(http.MethodDelete, "/api/v1/skills/1", nil))
		assert.Equal(t, http.StatusNoContent, w204.Code)

		w409 := httptest.NewRecorder()
		r.ServeHTTP(w409, httptest.NewRequest(http.MethodDelete, "/api/v1/skills/2", nil))
		assert.Equal(t, http.StatusConflict, w409.Code)
		assert.Contains(t, w409.Body.String(), "SKILL_IN_USE")
	})
}
