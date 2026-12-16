/**
 * Guardrail 模块 API 层：权限组、护栏规则、干跑试算与证据查询的唯一事实源
 * （对齐后端 internal/guardrail/api 契约）。
 *
 * 字段名直接用后端 JSON snake_case，ID 序列化为字符串。
 * 列表返回聚合摘要（含 rule_count、不含 rules），编辑回填须经 getPermissionGroup(id) 拉取详情。
 */
import { del, get, getList, post, put } from '@/utils/request'
import type { PageQuery } from '@/types'

// ---- 枚举与常量（对齐 internal/guardrail/api/schema.go） ----

/** 权限组安全模式：STRICT_READ_ONLY 强制只读锁 / APPROVAL_ON_WRITE 写操作需审批 / PERMISSIVE 宽松放行 */
export type SafetyMode = 'STRICT_READ_ONLY' | 'APPROVAL_ON_WRITE' | 'PERMISSIVE'

/** 工具调用风险等级 */
export type RiskLevel = 'L0_READ_ONLY' | 'L1_LOW_WRITE' | 'L2_HIGH_CHANGE'

/** 护栏判定动作 */
export type GuardrailAction = 'allow' | 'ask' | 'deny'

export const GUARDRAIL_MAX_NAME = 64
export const GUARDRAIL_MAX_DESC = 512
export const GUARDRAIL_MAX_RULES = 100
export const GUARDRAIL_MAX_PATTERN = 128
export const GUARDRAIL_MAX_REGEX = 512
export const GUARDRAIL_MAX_REASON = 256
export const GUARDRAIL_MIN_PRIORITY = 1
export const GUARDRAIL_MAX_PRIORITY = 10000

// ---- 类型（对齐 internal/guardrail/api/schema.go） ----

/** 权限组列表项（聚合 rule_count，不含 rules 明细） */
export interface PermissionGroupItem {
  id: string
  name: string
  description: string
  safety_mode: SafetyMode
  created_by: string
  created_at: string
  updated_at: string
  rule_count: number
}

/** 单条护栏规则（按 priority ASC, id ASC 排序） */
export interface GuardrailRuleItem {
  id: string
  permission_group_id: string
  tool_pattern: string
  risk_level: RiskLevel
  action: GuardrailAction
  arg_regex: string
  reason: string
  priority: number
  enabled: boolean
  created_at: string
  updated_at: string
}

/** 权限组详情（含完整 rules 规则链） */
export interface PermissionGroupDetail extends Omit<PermissionGroupItem, 'rule_count'> {
  rules: GuardrailRuleItem[]
}

/** 单条规则保存载荷（arg_regex 须为合法 Go RE2 正则） */
export interface GuardrailRuleSaveData {
  tool_pattern: string
  risk_level: RiskLevel
  action: GuardrailAction
  arg_regex?: string
  reason?: string
  priority?: number
  enabled?: boolean
}

/** 权限组创建 / 全量更新载荷（rules 恒为数组，空传 []） */
export interface PermissionGroupSaveData {
  name: string
  description?: string
  safety_mode: SafetyMode
  rules: GuardrailRuleSaveData[]
}

/** 护栏干跑试算请求载荷（无副作用） */
export interface EvaluateGuardrailData {
  tool_name: string
  args?: Record<string, unknown>
}

/** 护栏干跑试算结果 */
export interface EvaluateGuardrailResult {
  action: GuardrailAction
  risk_level: RiskLevel
  reason: string
  matched_rule_id?: string
  matched_pattern?: string
  builtin_triggered?: boolean
  candidate_names: string[]
}

/** 不可变证据详情（预留导出，供后续 spec 11/13/14 复用） */
export interface EvidenceDetail {
  id: string
  evidence_id: string
  run_id?: string
  conversation_id?: string
  message_id?: string
  producer_agent_id?: string
  device_id?: string
  source_type: string
  source_tool: string
  args_json: Record<string, unknown>
  summary: string
  raw_content: string
  raw_truncated: boolean
  raw_sha256: string
  is_error: boolean
  blocked_reason?: string
  duration_ms: number
  collected_at: string
}

// ---- 请求方法 ----

/** 权限组列表（偏移分页；HifyTable 数据源） */
export function getPermissionGroupList(params?: PageQuery) {
  return getList<PermissionGroupItem>('/permission-groups', params)
}

/** 权限组详情（含 rules 规则链；编辑弹窗回填用） */
export function getPermissionGroup(id: string) {
  return get<PermissionGroupDetail>(`/permission-groups/${id}`)
}

export function createPermissionGroup(data: PermissionGroupSaveData) {
  return post<PermissionGroupDetail>('/permission-groups', data)
}

export function updatePermissionGroup(id: string, data: PermissionGroupSaveData) {
  return put<PermissionGroupDetail>(`/permission-groups/${id}`, data)
}

/** 删除权限组（被 Agent 引用时返回 409 PERMISSION_GROUP_IN_USE，由拦截器统一提示；204 无响应体） */
export function deletePermissionGroup(id: string) {
  return del<void>(`/permission-groups/${id}`)
}

/** 干跑试算单次工具调用的护栏判定（只读无副作用） */
export function evaluatePermissionGroup(id: string, data: EvaluateGuardrailData) {
  return post<EvaluateGuardrailResult>(`/permission-groups/${id}/evaluate`, data)
}

/** 按全局 evidence_id 查询不可变证据详情 */
export function getEvidence(evidenceId: string) {
  return get<EvidenceDetail>(`/evidences/${evidenceId}`)
}
