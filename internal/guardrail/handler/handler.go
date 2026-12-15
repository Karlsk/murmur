// Package handler 是 guardrail 模块的 HTTP 层：薄绑定，无业务逻辑——
// 负责参数校验、调本模块 api 接口、哨兵错误映射与 respond 统一信封。
package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	guardrailapi "github.com/Karlsk/murmur/internal/guardrail/api"
	"github.com/Karlsk/murmur/internal/platform/respond"
)

// Handler 持本模块双 api 接口（GuardrailService + EvidenceService）。
type Handler struct {
	guardrails guardrailapi.GuardrailService
	evidences  guardrailapi.EvidenceService
}

// New 创建 Handler。
func New(guardrails guardrailapi.GuardrailService, evidences guardrailapi.EvidenceService) *Handler {
	return &Handler{guardrails: guardrails, evidences: evidences}
}

// RegisterRoutes 注册权限组 6 条路由与原始证据查询 1 条路由（api_contract §1.3）。
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup) {
	pg := rg.Group("/permission-groups")
	pg.POST("", h.createGroup)
	pg.GET("", h.listGroups)
	pg.GET("/:id", h.getGroup)
	pg.PUT("/:id", h.updateGroup)
	pg.DELETE("/:id", h.deleteGroup)
	pg.POST("/:id/evaluate", h.evaluate)

	rg.GET("/evidences/:evidenceId", h.getEvidence)
}

func (h *Handler) createGroup(c *gin.Context) {
	var req guardrailapi.UpsertPermissionGroupReq
	if !respond.BindJSON(c, &req) {
		return
	}
	res, err := h.guardrails.Create(c.Request.Context(), req)
	if err != nil {
		failGuardrail(c, err)
		return
	}
	respond.Created(c, res)
}

func (h *Handler) listGroups(c *gin.Context) {
	var req guardrailapi.ListPermissionGroupsReq
	if !respond.BindQuery(c, &req) {
		return
	}
	res, err := h.guardrails.List(c.Request.Context(), req)
	if err != nil {
		failGuardrail(c, err)
		return
	}
	respond.OKWithOffset(c, res.Items, res.Page, res.PageSize, res.Total)
}

func (h *Handler) getGroup(c *gin.Context) {
	var idReq guardrailapi.GetPermissionGroupReq
	if !respond.BindUri(c, &idReq) {
		return
	}
	res, err := h.guardrails.Get(c.Request.Context(), idReq.ID)
	if err != nil {
		failGuardrail(c, err)
		return
	}
	respond.OK(c, res)
}

func (h *Handler) updateGroup(c *gin.Context) {
	var idReq guardrailapi.GetPermissionGroupReq
	if !respond.BindUri(c, &idReq) {
		return
	}
	var req guardrailapi.UpsertPermissionGroupReq
	if !respond.BindJSON(c, &req) {
		return
	}
	res, err := h.guardrails.Update(c.Request.Context(), idReq.ID, req)
	if err != nil {
		failGuardrail(c, err)
		return
	}
	respond.OK(c, res)
}

func (h *Handler) deleteGroup(c *gin.Context) {
	var idReq guardrailapi.GetPermissionGroupReq
	if !respond.BindUri(c, &idReq) {
		return
	}
	if err := h.guardrails.Delete(c.Request.Context(), idReq.ID); err != nil {
		failGuardrail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) evaluate(c *gin.Context) {
	var idReq guardrailapi.GetPermissionGroupReq
	if !respond.BindUri(c, &idReq) {
		return
	}
	var req guardrailapi.EvaluateReq
	req.GroupID = idReq.ID
	if !respond.BindJSON(c, &req) {
		return
	}
	res, err := h.guardrails.Evaluate(c.Request.Context(), req)
	if err != nil {
		failGuardrail(c, err)
		return
	}
	respond.OK(c, res)
}

func (h *Handler) getEvidence(c *gin.Context) {
	var req guardrailapi.GetEvidenceReq
	if !respond.BindUri(c, &req) {
		return
	}
	res, err := h.evidences.GetByEvidenceID(c.Request.Context(), req.EvidenceID)
	if err != nil {
		failGuardrail(c, err)
		return
	}
	respond.OK(c, res)
}

func failGuardrail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, guardrailapi.ErrGuardrailBlocked):
		respond.Fail(c, http.StatusForbidden, guardrailapi.ErrGuardrailBlocked.Error(), "工具调用被安全护栏拦截")
	case errors.Is(err, guardrailapi.ErrPermissionGroupNotFound):
		respond.Fail(c, http.StatusNotFound, guardrailapi.ErrPermissionGroupNotFound.Error(), "权限组不存在")
	case errors.Is(err, guardrailapi.ErrPermissionGroupNameConflict):
		respond.Fail(c, http.StatusConflict, guardrailapi.ErrPermissionGroupNameConflict.Error(), "权限组名称已存在")
	case errors.Is(err, guardrailapi.ErrPermissionGroupInUse):
		respond.Fail(c, http.StatusConflict, guardrailapi.ErrPermissionGroupInUse.Error(), "权限组正被 Agent 引用，无法删除")
	case errors.Is(err, guardrailapi.ErrEvidenceNotFound):
		respond.Fail(c, http.StatusNotFound, guardrailapi.ErrEvidenceNotFound.Error(), "证据不存在")
	case errors.Is(err, guardrailapi.ErrEvidenceCitationInvalid):
		respond.Fail(c, http.StatusUnprocessableEntity, guardrailapi.ErrEvidenceCitationInvalid.Error(), "引用的证据标识无效或不属于本次运行")
	default:
		respond.FailFromSentinel(c, err)
	}
}
