package api

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Karlsk/murmur/internal/platform/schema"
)

const (
	// MaxNameLen / MaxDescriptionLen / MaxBodyLen 字段长度上限（与 api_contract §2.1 binding tag 对齐）。
	MaxNameLen        = 64
	MaxDescriptionLen = 512
	MaxBodyLen        = 65536
)

// skillNamePattern 冻结命名规则（spec 02 §4.1）：小写字母/数字开头，仅允许 [a-z0-9_-]，总长 1~64。
var skillNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ---- 响应 Schema ----

// SkillSummarySchema 技能摘要视图（列表与 ResolveForAgent 返回；不含全文 body）。
type SkillSummarySchema struct {
	schema.BaseSchema        // id 字符串化 + created_at / updated_at
	Name              string `json:"name"`
	Description       string `json:"description"`
	ContentHash       string `json:"content_hash"`
	Version           int    `json:"version"`
	Enabled           bool   `json:"enabled"`
	CreatedBy         string `json:"created_by"`
}

// SkillDetailSchema 技能详情视图（Create / Get / Update 返回；含完整 SKILL.md 正文）。
type SkillDetailSchema struct {
	SkillSummarySchema
	Body string `json:"body"`
}

// SkillListResult 技能偏移分页列表结果；Items 由 service 保证非 nil（空返 []）。
type SkillListResult struct {
	Items    []SkillSummarySchema `json:"items"`
	Page     int                  `json:"page"`
	PageSize int                  `json:"page_size"`
	Total    int64                `json:"total"`
}

// ---- 请求 Req ----

// CreateSkillReq 创建技能请求（api_contract §2.1 冻结）。Enabled 未传默认 true。
type CreateSkillReq struct {
	Name        string `json:"name" binding:"required,min=1,max=64"`
	Description string `json:"description" binding:"omitempty,max=512"`
	Body        string `json:"body" binding:"required,min=1,max=65536"`
	Enabled     *bool  `json:"enabled"`
}

// Validate 校验名称正则与字段长度上限（直调 service 与 HTTP 绑定共用）。
func (r CreateSkillReq) Validate() error {
	return validateSkillFields(r.Name, r.Description, r.Body)
}

// UpdateSkillReq 整体更新技能请求（PUT 语义）。
// ID 带 json:"-"：handler 先绑路径 :id 再赋入，防止 body 中 {"id":...} 改写目标 ID。
type UpdateSkillReq struct {
	ID          uint64 `json:"-"`
	Name        string `json:"name" binding:"required,min=1,max=64"`
	Description string `json:"description" binding:"omitempty,max=512"`
	Body        string `json:"body" binding:"required,min=1,max=65536"`
	Enabled     *bool  `json:"enabled"`
}

// Validate 校验路径 ID 非零与字段合法性。
func (r UpdateSkillReq) Validate() error {
	if r.ID == 0 {
		return fmt.Errorf("id 必填")
	}
	return validateSkillFields(r.Name, r.Description, r.Body)
}

// ListSkillsReq 偏移分页查询参数（配置表偏移分页）。
type ListSkillsReq struct {
	Page     int `form:"page" binding:"omitempty,min=1"`
	PageSize int `form:"page_size" binding:"omitempty,min=1,max=100"`
}

// Validate 当前无跨字段规则。
func (r ListSkillsReq) Validate() error { return nil }

func validateSkillFields(name, description, body string) error {
	if !skillNamePattern.MatchString(name) {
		return fmt.Errorf("name 须匹配 ^[a-z0-9][a-z0-9_-]{0,63}$")
	}
	if utf8.RuneCountInString(description) > MaxDescriptionLen {
		return fmt.Errorf("description 长度不能超过 %d", MaxDescriptionLen)
	}
	bodyLen := utf8.RuneCountInString(body)
	if bodyLen == 0 || bodyLen > MaxBodyLen {
		return fmt.Errorf("body 长度须在 1~%d 之间", MaxBodyLen)
	}
	return nil
}

// FormatSkillsPrompt 按 spec 02 §3.2 冻结格式渲染 System Prompt 极简技能目录索引。
// 仅注入 name + description，不注入全文；空集合返回空字符串（调用方跳过整段注入）。
func FormatSkillsPrompt(skills []SkillSummarySchema) string {
	if len(skills) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("## Available Skills (Progressive Disclosure)\n")
	sb.WriteString("仅在需要对应运维 SOP 时调用 `use_skill(skill_name)` 获取全文：")
	for _, s := range skills {
		fmt.Fprintf(&sb, "\n- `%s`: %s", s.Name, s.Description)
	}
	return sb.String()
}
