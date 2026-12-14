package api

import "errors"

// skills 模块哨兵错误：Error() 即错误码（MODULE_REASON），与 ADR §5 与 CLAUDE.md 一致。
// 跨模块消费方与 handler 一律用 errors.Is 判断。
var (
	// ErrSkillNotFound 技能不存在（404）。
	ErrSkillNotFound = errors.New("SKILL_NOT_FOUND")

	// ErrSkillNameConflict 技能名称已存在（409；uq_skills_name 唯一约束 23505 翻译）。
	ErrSkillNameConflict = errors.New("SKILL_NAME_CONFLICT")

	// ErrSkillInUse 技能被 Agent 绑定无法删除（409；agent_skills FK RESTRICT 的 23503 翻译）。
	ErrSkillInUse = errors.New("SKILL_IN_USE")
)
