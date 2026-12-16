/**
 * Agent 模块 API 层：类型、校验常量与请求方法的唯一事实源（对齐后端 internal/agent/api 契约）。
 *
 * 字段名直接用后端 JSON snake_case（对齐 api/provider.ts 先例）。
 * ID 序列化为字符串（防 JS 超 2^53 丢精度）——URL 路径参数原样传字符串；
 * 请求 body 的外键字段（model_id / workflow_id / permission_group_id / *_ids）为 Go uint64，
 * 提交处用 Number() 转换（踩坑 #8）。
 */
import { del, get, getCursorList, getList, post, put } from '@/utils/request'
import type { PageQuery } from '@/types'

// ---- 枚举与常量（对齐 internal/agent/api/schema.go） ----

/** 一等公民专家角色 */
export type AgentRole = 'coordinator' | 'specialist' | 'reviewer' | 'edge_device'

/** Agent 运行形态 */
export type AgentRuntimeKind = 'local_react' | 'workflow_backed' | 'remote_edge'

/** 单专家试跑事件类型 */
export type TraceEventType = 'llm_call' | 'tool_call' | 'tool_result'

export const AGENT_MAX_TOOLS = 64
export const AGENT_MAX_MCP_SERVERS = 32
export const AGENT_MAX_SKILLS = 32
export const AGENT_MAX_WORKFLOW_TOOLS = 32
export const AGENT_MAX_KBS = 10
export const AGENT_MIN_ROUNDS = 1
export const AGENT_MAX_ROUNDS = 32
export const AGENT_DEFAULT_ROUNDS = 8
export const AGENT_MAX_WHEN_TO_USE = 2000
export const AGENT_MAX_TEST_PROMPT = 16000

// ---- 类型（对齐 internal/agent/api/schema.go） ----

/** Agent 基础字段（创建 / 更新 / 详情共有；对齐后端 AgentSchema） */
export interface AgentBase {
  id: string
  name: string
  description: string
  model_id: string
  fallback_model_id: string | null
  system_prompt: string
  temperature: number
  max_output_tokens: number | null
  /** 多轮对话携带的最大历史轮数（缺省 10） */
  max_context_turns: number
  /** false=停用（保留配置，新会话被拒） */
  enabled: boolean
  /** RAG 检索注入取回片段数（1-20，默认 3） */
  rag_top_k: number
  /** RAG 检索注入相似度过滤阈值（0-1，默认 0.75） */
  rag_min_similarity: number
  /** 绑定的对话管道工作流 id（后端 *string 字符串化；null = 未绑定） */
  workflow_id: string | null
  /** 专家角色 */
  role: AgentRole
  /** 运行形态 */
  runtime_kind: AgentRuntimeKind
  /** 专长边界与触发说明 */
  when_to_use: string
  /** ReAct 工具调用轮数上限（1~32，默认 8） */
  max_rounds: number
  /** 绑定的安全护栏权限组 id（null = 未绑定） */
  permission_group_id: string | null
  /** 标签键值对（后端恒非 null，空为 {}） */
  labels: Record<string, string>
  created_at: string
  updated_at: string
}

/** 列表项：基础 + 当页批量现读的聚合列（后端 List withAggregates） */
export interface AgentItem extends AgentBase {
  /** 关联模型展示名；空串 = 悬空引用（模型已被删），展示时 fallback model_id */
  model_name: string
  /** 绑定精细 MCP 工具数 */
  tool_count: number
  /** 绑定知识库数（RAG 检索注入范围） */
  kb_count: number
  /** 绑定运维技能数 */
  skill_count: number
  /** 绑定 MCP Server 整服数 */
  mcp_server_count: number
}

/** 详情：基础 + 全部绑定 id 列表（后端恒非 null，空绑定返 []） */
export interface AgentDetail extends AgentBase {
  tool_ids: string[]
  knowledge_base_ids: string[]
  mcp_server_ids: string[]
  skill_ids: string[]
  workflow_tool_ids: string[]
}

/** 列表查询参数（支持按 role 筛选） */
export interface AgentListQuery extends PageQuery {
  role?: AgentRole
}

/** 创建 / 整体更新载荷（PUT 全量提交；enabled 必带——漏发会被后端置回启用） */
export interface AgentSaveData {
  name: string
  description?: string
  model_id: number
  fallback_model_id?: number
  /** 绑定对话管道工作流 id（仅 chat 型）；undefined = 不绑定 / PUT 解绑 */
  workflow_id?: number
  system_prompt?: string
  temperature?: number
  max_output_tokens?: number
  max_context_turns?: number
  enabled?: boolean
  tool_ids?: number[]
  knowledge_base_ids?: number[]
  rag_top_k?: number
  rag_min_similarity?: number
  role?: AgentRole
  runtime_kind?: AgentRuntimeKind
  when_to_use?: string
  max_rounds?: number
  /** 绑定安全护栏权限组 id；undefined = 不绑定 / PUT 解绑 */
  permission_group_id?: number
  mcp_server_ids?: number[]
  skill_ids?: number[]
  /** 绑定 task 型工作流虚拟工具 id 数组 */
  workflow_tool_ids?: number[]
  labels?: Record<string, string>
}

// ---- 单专家试跑与 Trace 契约（swarm-phase1 spec 03 §3.2） ----

/** 单次试跑内按序采集的结构化事件 */
export interface TraceEvent {
  seq: number
  type: TraceEventType
  round: number
  started_at: string
  duration_ms: number
  status: 'succeeded' | 'failed'
  model?: string
  tool_name?: string
  tool_call_id?: string
  args?: Record<string, unknown>
  output?: string
  error?: string
  is_error?: boolean
  token_in?: number
  token_out?: number
  /** 兼容扩展字段：若后端显式透传顶层 evidence_id 可直接消费 */
  evidence_id?: string
}

/** 单专家试跑结果（动作端点：成功/执行期失败均 HTTP 200，成败见 status） */
export interface TestAgentResult {
  trace_id: string
  status: 'succeeded' | 'failed'
  model_name: string
  rounds: number
  duration_ms: number
  output: string
  error_msg?: string
  events: TraceEvent[]
}

/** 单专家试跑历史列表摘要项（不含 events） */
export interface TestTraceSummary {
  id: string
  agent_id: string
  agent_name: string
  status: 'succeeded' | 'failed'
  prompt: string
  model_name: string
  rounds: number
  duration_ms: number
  output: string
  error_msg?: string
  created_by: string
  created_at: string
}

/** 单专家试跑详情（含完整 events 时间线） */
export interface TestTraceDetail extends TestTraceSummary {
  events: TraceEvent[]
}

// ---- 请求方法 ----

/** Agent 列表（偏移分页 + 可选 role 筛选；HifyTable 数据源） */
export function getAgentList(params?: AgentListQuery) {
  return getList<AgentItem>('/agents', params)
}

/** Agent 详情（含全量绑定 id；编辑抽屉回填用） */
export function getAgent(id: string) {
  return get<AgentDetail>(`/agents/${id}`)
}

export function createAgent(data: AgentSaveData) {
  return post<AgentBase>('/agents', data)
}

export function updateAgent(id: string, data: AgentSaveData) {
  return put<AgentBase>(`/agents/${id}`, data)
}

/** 删除 Agent（真删；有历史会话时返回 409 AGENT_IN_USE；204 无响应体） */
export function deleteAgent(id: string) {
  return del<void>(`/agents/${id}`)
}

/** 工具绑定结果（全量替换后的最终态；空绑定返 [] 不返 null） */
export interface BindToolsResult {
  tool_ids: string[]
}

/** 全量替换 Agent 的精细 MCP 工具绑定（PUT；空数组 = 解绑全部，上限 64 个） */
export function bindMcpTools(id: string, toolIds: number[]) {
  return put<BindToolsResult>(`/agents/${id}/mcp-tools`, { tool_ids: toolIds })
}

/**
 * 单专家隔离试跑（POST /agents/:id/test）：
 * 可能触发多轮 ReAct 与外部工具调用，超时放宽至 5 分钟（与 executeWorkflow 同款）。
 */
export function testAgent(id: string, prompt: string) {
  return post<TestAgentResult>(`/agents/${id}/test`, { prompt }, { timeout: 300_000 })
}

/** 单专家试跑历史列表（游标分页，最新在前） */
export function listAgentTestTraces(
  id: string,
  params?: { limit?: number; cursor?: string },
) {
  return getCursorList<TestTraceSummary>(`/agents/${id}/test-traces`, params)
}

/** 单专家试跑 Trace 详情（含完整 events 时间线） */
export function getAgentTestTrace(id: string, traceId: string) {
  return get<TestTraceDetail>(`/agents/${id}/test-traces/${traceId}`)
}
