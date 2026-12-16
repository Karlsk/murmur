/**
 * Skills 模块 API 层：类型、校验常量与请求方法的唯一事实源（对齐后端 internal/skills/api 契约）。
 *
 * 字段名直接用后端 JSON snake_case，ID 序列化为字符串。
 * 列表返回摘要（不含 body），编辑回填须经 getSkill(id) 拉取详情。
 */
import { del, get, getList, post, put } from '@/utils/request'
import type { PageQuery } from '@/types'

// ---- 校验常量（对齐 internal/skills/api/schema.go） ----

/** Skill 名称格式：小写字母或数字开头，仅含小写字母、数字、下划线、连字符，1~64 位 */
export const SKILL_NAME_RE = /^[a-z0-9][a-z0-9_-]{0,63}$/
export const SKILL_MAX_NAME = 64
export const SKILL_MAX_DESC = 512
export const SKILL_MAX_BODY = 65536

// ---- 类型（对齐 internal/skills/api/schema.go） ----

/** Skill 列表摘要（不含 body；version 仅在 description 或 body 变化时递增） */
export interface SkillSummary {
  id: string
  name: string
  description: string
  content_hash: string
  version: number
  enabled: boolean
  created_by: string
  created_at: string
  updated_at: string
}

/** Skill 详情（含完整 Markdown 正文 body） */
export interface SkillDetail extends SkillSummary {
  body: string
}

/** 创建 / 全量更新载荷（PUT 必须显式携带 enabled，避免被后端缺省置为 true） */
export interface SkillSaveData {
  name: string
  description?: string
  body: string
  enabled: boolean
}

// ---- 请求方法 ----

/** Skill 列表（偏移分页；HifyTable 数据源） */
export function getSkillList(params?: PageQuery) {
  return getList<SkillSummary>('/skills', params)
}

/** Skill 详情（含完整 Markdown body；编辑弹窗回填用） */
export function getSkill(id: string) {
  return get<SkillDetail>(`/skills/${id}`)
}

export function createSkill(data: SkillSaveData) {
  return post<SkillDetail>('/skills', data)
}

export function updateSkill(id: string, data: SkillSaveData) {
  return put<SkillDetail>(`/skills/${id}`, data)
}

/** 删除 Skill（被 Agent 引用时返回 409 SKILL_IN_USE，由拦截器统一提示；204 无响应体） */
export function deleteSkill(id: string) {
  return del<void>(`/skills/${id}`)
}
