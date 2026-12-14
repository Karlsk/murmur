// Package handler 是 skills 模块的 HTTP 接入层：薄绑定，无业务逻辑——
// 绑定校验 → 调本模块 api.SkillService → errors.Is 映射哨兵 → respond 信封输出。
package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Karlsk/murmur/internal/platform/respond"
	skillsapi "github.com/Karlsk/murmur/internal/skills/api"
)

// Handler 持有 skillsapi.SkillService 接口。
type Handler struct {
	svc skillsapi.SkillService
}

// New 创建 skills HTTP Handler。
func New(svc skillsapi.SkillService) *Handler {
	return &Handler{svc: svc}
}

// RegisterRoutes 注册 /api/v1/skills 的 5 个 REST 端点（api_contract §1.1）。
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup) {
	g := rg.Group("/skills")
	g.POST("", h.create)
	g.GET("", h.list)
	g.GET("/:id", h.get)
	g.PUT("/:id", h.update)
	g.DELETE("/:id", h.delete)
}

type skillIDReq struct {
	ID uint64 `uri:"id" binding:"required,gt=0"`
}

func (skillIDReq) Validate() error { return nil }

func (h *Handler) create(c *gin.Context) {
	var req skillsapi.CreateSkillReq
	if !respond.BindJSON(c, &req) {
		return
	}
	res, err := h.svc.Create(c.Request.Context(), req)
	if err != nil {
		failSkill(c, err)
		return
	}
	respond.Created(c, res)
}

func (h *Handler) list(c *gin.Context) {
	var req skillsapi.ListSkillsReq
	if !respond.BindQuery(c, &req) {
		return
	}
	res, err := h.svc.List(c.Request.Context(), req)
	if err != nil {
		respond.FailFromSentinel(c, err)
		return
	}
	respond.OKWithOffset(c, res.Items, res.Page, res.PageSize, res.Total)
}

func (h *Handler) get(c *gin.Context) {
	var idReq skillIDReq
	if !respond.BindUri(c, &idReq) {
		return
	}
	res, err := h.svc.Get(c.Request.Context(), idReq.ID)
	if err != nil {
		failSkill(c, err)
		return
	}
	respond.OK(c, res)
}

func (h *Handler) update(c *gin.Context) {
	var idReq skillIDReq
	if !respond.BindUri(c, &idReq) {
		return
	}
	var req skillsapi.UpdateSkillReq
	req.ID = idReq.ID
	if !respond.BindJSON(c, &req) {
		return
	}
	res, err := h.svc.Update(c.Request.Context(), req)
	if err != nil {
		failSkill(c, err)
		return
	}
	respond.OK(c, res)
}

func (h *Handler) delete(c *gin.Context) {
	var idReq skillIDReq
	if !respond.BindUri(c, &idReq) {
		return
	}
	if err := h.svc.Delete(c.Request.Context(), idReq.ID); err != nil {
		failSkill(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func failSkill(c *gin.Context, err error) {
	switch {
	case errors.Is(err, skillsapi.ErrSkillNotFound):
		respond.Fail(c, http.StatusNotFound, skillsapi.ErrSkillNotFound.Error(), "技能不存在")
	case errors.Is(err, skillsapi.ErrSkillNameConflict):
		respond.Fail(c, http.StatusConflict, skillsapi.ErrSkillNameConflict.Error(), "同名技能已存在")
	case errors.Is(err, skillsapi.ErrSkillInUse):
		respond.Fail(c, http.StatusConflict, skillsapi.ErrSkillInUse.Error(), "该技能正被 Agent 引用，无法删除；请先解绑或改为停用")
	default:
		respond.FailFromSentinel(c, err)
	}
}
