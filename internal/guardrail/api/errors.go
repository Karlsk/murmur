package api

import "errors"

// guardrail 模块哨兵错误：Error() 即错误码，与 CLAUDE.md 错误码表严格一致。
var (
	// ErrGuardrailBlocked 命中只读锁、工具白名单拒绝或高危参数正则拦截（403）。
	ErrGuardrailBlocked = errors.New("GUARDRAIL_BLOCKED")

	// ErrPermissionGroupNotFound 权限组不存在（404；含 agent fk_agents_permission_group 23503 翻译）。
	ErrPermissionGroupNotFound = errors.New("PERMISSION_GROUP_NOT_FOUND")

	// ErrPermissionGroupNameConflict 权限组名称冲突（409；uq_permission_groups_name 23505 翻译）。
	ErrPermissionGroupNameConflict = errors.New("PERMISSION_GROUP_NAME_CONFLICT")

	// ErrPermissionGroupInUse 权限组正被 Agent 引用不可删（409；fk_agents_permission_group RESTRICT 23503 翻译）。
	ErrPermissionGroupInUse = errors.New("PERMISSION_GROUP_IN_USE")

	// ErrEvidenceNotFound 按 evidence_id 查询证据不存在（404）。
	ErrEvidenceNotFound = errors.New("EVIDENCE_NOT_FOUND")

	// ErrEvidenceCitationInvalid 结案结论引用了伪造或非本次 Run 的 evidence_id（422）。
	ErrEvidenceCitationInvalid = errors.New("EVIDENCE_CITATION_INVALID")
)
