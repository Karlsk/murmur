<template>
  <el-drawer
    v-model="visible"
    :title="isEdit ? '编辑专家 Agent' : '创建专家 Agent'"
    size="780px"
    :close-on-click-modal="false"
    destroy-on-close
    class="agent-drawer"
    @closed="onClosed"
  >
    <div v-loading="loading" class="agent-drawer__body">
      <!-- 最小权限可视化摘要条：实时汇总当前授权范围与护栏状态 -->
      <div
        class="agent-drawer__summary"
        :class="{ 'agent-drawer__summary--warn': hasToolAccessWithoutGuardrail }"
      >
        <div class="agent-drawer__summary-head">
          <span class="agent-drawer__summary-title">有效权限摘要</span>
          <span
            class="agent-drawer__mode-pill"
            :class="`agent-drawer__mode-pill--${selectedSafetyTone}`"
          >
            {{ selectedSafetyLabel }}
          </span>
        </div>
        <div class="agent-drawer__summary-metrics">
          <span class="agent-drawer__metric">
            MCP Server <strong>{{ form.mcpServerIds.length }}</strong> 个
          </span>
          <span class="agent-drawer__metric">
            精细工具 <strong>{{ form.toolIds.length }}</strong> 个
          </span>
          <span class="agent-drawer__metric">
            Skill <strong>{{ form.skillIds.length }}</strong> 个
          </span>
          <span class="agent-drawer__metric">
            Task 工作流 <strong>{{ form.workflowToolIds.length }}</strong> 个
          </span>
          <span class="agent-drawer__metric">
            知识库 <strong>{{ form.kbIds.length }}</strong> 个
          </span>
        </div>
        <div v-if="hasToolAccessWithoutGuardrail" class="agent-drawer__summary-alert">
          当前已授权外部工具但未绑定安全护栏权限组，建议在「安全与预算」中绑定 STRICT_READ_ONLY 或写审批权限组。
        </div>
      </div>

      <el-form
        ref="formRef"
        :model="form"
        :rules="rules"
        label-position="top"
        :disabled="submitting"
      >
        <el-tabs v-model="activeTab" class="agent-drawer__tabs">
          <!-- Tab 1：基础与专长 -->
          <el-tab-pane label="基础与专长" name="basic">
            <div class="agent-drawer__grid-2">
              <el-form-item label="专家名称" prop="name">
                <el-input v-model="form.name" :maxlength="128" placeholder="如 BGP 路由诊断专家" />
              </el-form-item>

              <el-form-item label="主模型" prop="modelId">
                <el-select
                  v-model="form.modelId"
                  :loading="optionsLoading"
                  placeholder="选择启用的对话模型"
                  class="agent-drawer__full"
                >
                  <el-option-group
                    v-for="group in modelGroups"
                    :key="group.name"
                    :label="group.name"
                  >
                    <el-option
                      v-for="m in group.models"
                      :key="m.id"
                      :label="m.name"
                      :value="m.id"
                    />
                  </el-option-group>
                </el-select>
              </el-form-item>
            </div>

            <div class="agent-drawer__grid-2">
              <el-form-item label="专家角色（Role）" prop="role">
                <el-select v-model="form.role" class="agent-drawer__full">
                  <el-option
                    v-for="opt in ROLE_OPTIONS"
                    :key="opt.value"
                    :label="opt.label"
                    :value="opt.value"
                  />
                </el-select>
              </el-form-item>

              <el-form-item label="运行形态（Runtime Kind）" prop="runtimeKind">
                <el-select v-model="form.runtimeKind" class="agent-drawer__full">
                  <el-option
                    v-for="opt in RUNTIME_OPTIONS"
                    :key="opt.value"
                    :label="opt.label"
                    :value="opt.value"
                  />
                </el-select>
              </el-form-item>
            </div>

            <el-form-item label="专长与触发边界（when_to_use）" prop="whenToUse">
              <el-input
                v-model="form.whenToUse"
                type="textarea"
                :rows="3"
                :maxlength="AGENT_MAX_WHEN_TO_USE"
                show-word-limit
                placeholder="描述该专家擅长的故障域与委派条件，供总控 Coordinator 决策何时调用"
              />
            </el-form-item>

            <el-form-item label="简短描述" prop="description">
              <el-input
                v-model="form.description"
                :maxlength="512"
                placeholder="用途说明（可选）"
              />
            </el-form-item>

            <!-- 管道工作流：严格仅筛选 type === 'chat' 且已发布 -->
            <el-form-item label="对话管道工作流（仅 chat 型已发布）">
              <el-select
                v-model="form.workflowId"
                clearable
                :loading="optionsLoading"
                placeholder="不绑定则走常规模型对话（可选）"
                class="agent-drawer__full"
              >
                <el-option
                  v-for="w in chatWorkflowOptions"
                  :key="w.id"
                  :label="w.name"
                  :value="w.id"
                />
              </el-select>
              <span class="agent-drawer__hint">
                仅展示已发布的 chat 型工作流；task 型工作流请前往「能力授权」作为虚拟工具绑定
              </span>
            </el-form-item>

            <!-- 标签键值对 labels -->
            <el-form-item label="标签（labels）">
              <div class="agent-drawer__labels">
                <div
                  v-for="(pair, idx) in form.labelRows"
                  :key="idx"
                  class="agent-drawer__label-row"
                >
                  <el-input
                    v-model="pair.key"
                    placeholder="键（如 domain / vendor）"
                    size="small"
                    class="agent-drawer__mono-input"
                  />
                  <el-input
                    v-model="pair.value"
                    placeholder="值（如 bgp / huawei）"
                    size="small"
                    class="agent-drawer__mono-input"
                  />
                  <el-button link type="danger" size="small" @click="removeLabelRow(idx)">
                    删除
                  </el-button>
                </div>
                <el-button size="small" plain @click="addLabelRow">
                  <el-icon><Plus /></el-icon>
                  添加标签
                </el-button>
              </div>
            </el-form-item>

            <el-form-item label="System Prompt" prop="systemPrompt">
              <el-input
                v-model="form.systemPrompt"
                type="textarea"
                :rows="5"
                placeholder="角色指令与排障准则（可选）"
              />
            </el-form-item>

            <el-form-item label="Temperature" prop="temperature">
              <el-slider
                v-model="form.temperature"
                :min="0"
                :max="1"
                :step="0.1"
                :marks="TEMP_MARKS"
                show-input
                :show-input-controls="false"
                class="agent-drawer__slider"
              />
            </el-form-item>

            <div class="agent-drawer__grid-3">
              <el-form-item label="最大输出 Token" prop="maxOutputTokens">
                <el-input-number
                  v-model="form.maxOutputTokens"
                  :min="1"
                  clearable
                  placeholder="跟随默认"
                  class="agent-drawer__full"
                />
              </el-form-item>

              <el-form-item label="上下文轮数" prop="maxContextTurns">
                <el-input-number
                  v-model="form.maxContextTurns"
                  :min="1"
                  :max="100"
                  class="agent-drawer__full"
                />
              </el-form-item>

              <el-form-item label="启用状态" prop="enabled">
                <div class="agent-drawer__switch-wrap">
                  <el-switch v-model="form.enabled" />
                  <span class="agent-drawer__switch-text">
                    {{ form.enabled ? '启用' : '停用' }}
                  </span>
                </div>
              </el-form-item>
            </div>
          </el-tab-pane>

          <!-- Tab 2：能力授权 -->
          <el-tab-pane label="能力授权" name="capabilities">
            <el-form-item label="MCP Server 整服授权">
              <el-select
                v-model="form.mcpServerIds"
                multiple
                filterable
                :loading="optionsLoading"
                :multiple-limit="AGENT_MAX_MCP_SERVERS"
                placeholder="选择已启用的 MCP Server（最多 32 个）"
                class="agent-drawer__full"
              >
                <el-option
                  v-for="s in mcpServerOptions"
                  :key="s.id"
                  :label="`${s.name}（${s.tool_count} 个工具）`"
                  :value="s.id"
                />
              </el-select>
              <span class="agent-drawer__hint">
                整服绑定将授权该服务下全部工具；若需最小权限收口，请使用下方「精细 MCP 工具」
              </span>
            </el-form-item>

            <el-form-item label="精细 MCP 工具白名单">
              <el-select
                v-model="form.toolIds"
                multiple
                filterable
                :loading="optionsLoading"
                :multiple-limit="AGENT_MAX_TOOLS"
                placeholder="按服务分组选择具体 MCP 工具（最多 64 个）"
                class="agent-drawer__full"
              >
                <el-option-group
                  v-for="g in toolGroups"
                  :key="g.name"
                  :label="g.name"
                >
                  <el-option
                    v-for="t in g.tools"
                    :key="t.id"
                    :label="t.name"
                    :value="t.id"
                  />
                </el-option-group>
              </el-select>
            </el-form-item>

            <el-form-item label="运维技能（Skill 渐进披露）">
              <el-select
                v-model="form.skillIds"
                multiple
                filterable
                :loading="optionsLoading"
                :multiple-limit="AGENT_MAX_SKILLS"
                placeholder="选择启用的 SKILL.md 技能（最多 32 个）"
                class="agent-drawer__full"
              >
                <el-option
                  v-for="sk in skillOptions"
                  :key="sk.id"
                  :label="`${sk.name} (v${sk.version})${sk.description ? ` — ${sk.description}` : ''}`"
                  :value="sk.id"
                />
              </el-select>
            </el-form-item>

            <!-- task 型 Workflow 虚拟工具：严格仅筛选 type === 'task' 且 published -->
            <el-form-item label="任务工作流虚拟工具（仅 task 型已发布）">
              <el-select
                v-model="form.workflowToolIds"
                multiple
                filterable
                :loading="optionsLoading"
                :multiple-limit="AGENT_MAX_WORKFLOW_TOOLS"
                placeholder="选择已发布的 task 型工作流作为虚拟工具（最多 32 个）"
                class="agent-drawer__full"
              >
                <el-option
                  v-for="w in taskWorkflowOptions"
                  :key="w.id"
                  :label="`wf__${w.id} · ${w.name}`"
                  :value="w.id"
                />
              </el-select>

              <div v-if="selectedTaskWorkflows.length > 0" class="agent-drawer__wf-preview">
                <div
                  v-for="wf in selectedTaskWorkflows"
                  :key="wf.id"
                  class="agent-drawer__wf-card"
                >
                  <div class="agent-drawer__wf-card-head">
                    <span class="agent-drawer__wf-tool-name">wf__{{ wf.id }}</span>
                    <span class="agent-drawer__wf-name">{{ wf.name }}</span>
                  </div>
                  <div class="agent-drawer__wf-params">
                    <span class="agent-drawer__wf-params-label">入参：</span>
                    <template v-if="wf.input_schema && wf.input_schema.length > 0">
                      <span
                        v-for="field in wf.input_schema"
                        :key="field.name"
                        class="agent-drawer__param-chip"
                      >
                        {{ field.name }}: {{ field.type }}{{ field.required ? ' *' : '' }}
                      </span>
                    </template>
                    <span v-else class="agent-drawer__param-chip">input: string *</span>
                  </div>
                </div>
              </div>
              <span v-else class="agent-drawer__hint">
                已发布的 task 型工作流将自动映射为 wf__&lt;id&gt; 虚拟工具供 ReAct 循环调用
              </span>
            </el-form-item>

            <el-form-item label="知识库（RAG 检索注入）">
              <el-select
                v-model="form.kbIds"
                multiple
                filterable
                :loading="optionsLoading"
                :multiple-limit="AGENT_MAX_KBS"
                placeholder="选择启用的知识库（最多 10 个）"
                class="agent-drawer__full"
              >
                <el-option
                  v-for="kb in kbOptions"
                  :key="kb.value"
                  :label="kb.label"
                  :value="kb.value"
                />
              </el-select>
            </el-form-item>

            <div class="agent-drawer__grid-2">
              <el-form-item label="RAG 检索片段数（Top-K）" prop="ragTopK">
                <el-input-number v-model="form.ragTopK" :min="1" :max="20" class="agent-drawer__full" />
              </el-form-item>
              <el-form-item label="RAG 相似度阈值" prop="ragMinSimilarity">
                <el-input-number
                  v-model="form.ragMinSimilarity"
                  :min="0"
                  :max="1"
                  :step="0.05"
                  :precision="2"
                  class="agent-drawer__full"
                />
              </el-form-item>
            </div>
          </el-tab-pane>

          <!-- Tab 3：安全与预算 -->
          <el-tab-pane label="安全与预算" name="safety">
            <el-form-item label="安全护栏权限组（PermissionGroup）">
              <el-select
                v-model="form.permissionGroupId"
                clearable
                filterable
                :loading="optionsLoading"
                placeholder="未绑定则不启用自定义权限组策略（推荐绑定只读锁）"
                class="agent-drawer__full"
              >
                <el-option
                  v-for="pg in permissionGroupOptions"
                  :key="pg.id"
                  :label="`${pg.name} · ${SAFETY_LABEL[pg.safety_mode]}（${pg.rule_count} 条规则）`"
                  :value="pg.id"
                />
              </el-select>

              <div
                v-if="selectedPermissionGroup"
                class="agent-drawer__pg-card"
                :class="`agent-drawer__pg-card--${SAFETY_TONE[selectedPermissionGroup.safety_mode]}`"
              >
                <div class="agent-drawer__pg-card-head">
                  <strong>{{ selectedPermissionGroup.name }}</strong>
                  <span>{{ SAFETY_LABEL[selectedPermissionGroup.safety_mode] }}</span>
                </div>
                <p class="agent-drawer__pg-card-desc">
                  {{ selectedPermissionGroup.description || SAFETY_DESC[selectedPermissionGroup.safety_mode] }}
                </p>
              </div>
              <span v-else class="agent-drawer__hint">
                可在「安全护栏」页面创建权限组并干跑试算，再绑定至专家 Agent
              </span>
            </el-form-item>

            <el-form-item label="ReAct 最大工具调用轮数（max_rounds）" prop="maxRounds">
              <div class="agent-drawer__rounds-row">
                <el-input-number
                  v-model="form.maxRounds"
                  :min="AGENT_MIN_ROUNDS"
                  :max="AGENT_MAX_ROUNDS"
                />
                <span class="agent-drawer__hint">
                  单次对话或试跑允许的最大工具调用轮数（1~32，默认 8），防止死循环与 token 失控
                </span>
              </div>
            </el-form-item>
          </el-tab-pane>
        </el-tabs>
      </el-form>
    </div>

    <template #footer>
      <div class="agent-drawer__footer">
        <el-button :disabled="submitting" @click="visible = false">取消</el-button>
        <el-button
          type="primary"
          :loading="submitting"
          :disabled="loading"
          @click="onSubmit"
        >
          {{ isEdit ? '保存更改' : '创建专家' }}
        </el-button>
      </div>
    </template>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import type { FormInstance, FormRules } from 'element-plus'
import {
  AGENT_DEFAULT_ROUNDS,
  AGENT_MAX_KBS,
  AGENT_MAX_MCP_SERVERS,
  AGENT_MAX_ROUNDS,
  AGENT_MAX_SKILLS,
  AGENT_MAX_TOOLS,
  AGENT_MAX_WHEN_TO_USE,
  AGENT_MAX_WORKFLOW_TOOLS,
  AGENT_MIN_ROUNDS,
  createAgent,
  getAgent,
  updateAgent,
  type AgentRole,
  type AgentRuntimeKind,
  type AgentSaveData,
} from '@/api/agent'
import { getModelList, getProviderList, type ModelItem } from '@/api/provider'
import { getMcpServer, getMcpServerList, type McpServerItem, type McpTool } from '@/api/mcp'
import { getSkillList, type SkillSummary } from '@/api/skills'
import { getPermissionGroupList, type PermissionGroupItem, type SafetyMode } from '@/api/guardrail'
import { getKnowledgeBaseList } from '@/api/rag'
import { getWorkflowList, type WorkflowItem } from '@/api/workflow'
import { notifySuccess } from '@/utils/notify'

const emit = defineEmits<{
  saved: []
}>()

const ROLE_OPTIONS: Array<{ value: AgentRole; label: string }> = [
  { value: 'specialist', label: '领域专家（specialist）' },
  { value: 'coordinator', label: '主控协调者（coordinator）' },
  { value: 'reviewer', label: '评审把关者（reviewer）' },
  { value: 'edge_device', label: '边端设备代理（edge_device）' },
]

const RUNTIME_OPTIONS: Array<{ value: AgentRuntimeKind; label: string }> = [
  { value: 'local_react', label: '本地 ReAct 循环（local_react）' },
  { value: 'workflow_backed', label: '工作流驱动（workflow_backed）' },
  { value: 'remote_edge', label: '远端边端代理（remote_edge）' },
]

const SAFETY_LABEL: Record<SafetyMode, string> = {
  STRICT_READ_ONLY: '强制只读锁',
  APPROVAL_ON_WRITE: '写操作审批',
  PERMISSIVE: '宽松放行',
}

const SAFETY_TONE: Record<SafetyMode, 'success' | 'warning' | 'danger'> = {
  STRICT_READ_ONLY: 'success',
  APPROVAL_ON_WRITE: 'warning',
  PERMISSIVE: 'danger',
}

const SAFETY_DESC: Record<SafetyMode, string> = {
  STRICT_READ_ONLY: '默认仅放行 L0 只读白名单，高危与写入操作直接拒绝。',
  APPROVAL_ON_WRITE: '只读放行，写入与变更类工具挂起进入人工审批（HITL）。',
  PERMISSIVE: '除显式拒绝与内置高危防呆外默认放行，请谨慎使用。',
}

const TEMP_MARKS: Record<number, string> = { 0: '0', 0.5: '0.5', 1: '1' }

interface LabelRow {
  key: string
  value: string
}

interface AgentDrawerForm {
  name: string
  description: string
  role: AgentRole
  runtimeKind: AgentRuntimeKind
  whenToUse: string
  modelId: string
  workflowId: string
  systemPrompt: string
  temperature: number
  maxOutputTokens: number | null
  maxContextTurns: number
  enabled: boolean
  mcpServerIds: string[]
  toolIds: string[]
  skillIds: string[]
  workflowToolIds: string[]
  kbIds: string[]
  ragTopK: number
  ragMinSimilarity: number
  permissionGroupId: string
  maxRounds: number
  labelRows: LabelRow[]
}

const visible = ref(false)
const loading = ref(false)
const optionsLoading = ref(false)
const submitting = ref(false)
const editingId = ref<string | null>(null)
const activeTab = ref<'basic' | 'capabilities' | 'safety'>('basic')
const formRef = ref<FormInstance>()

/** 递增代数：防止连续切换编辑对象或关闭抽屉后旧异步响应覆盖新状态 */
let loadGeneration = 0

const form = reactive<AgentDrawerForm>({
  name: '',
  description: '',
  role: 'specialist',
  runtimeKind: 'local_react',
  whenToUse: '',
  modelId: '',
  workflowId: '',
  systemPrompt: '',
  temperature: 0.7,
  maxOutputTokens: null,
  maxContextTurns: 10,
  enabled: true,
  mcpServerIds: [],
  toolIds: [],
  skillIds: [],
  workflowToolIds: [],
  kbIds: [],
  ragTopK: 3,
  ragMinSimilarity: 0.75,
  permissionGroupId: '',
  maxRounds: AGENT_DEFAULT_ROUNDS,
  labelRows: [],
})

const isEdit = computed(() => editingId.value !== null)

// ---- 下拉选项源 ----
const modelGroups = ref<Array<{ name: string; models: ModelItem[] }>>([])
const mcpServerOptions = ref<McpServerItem[]>([])
const toolGroups = ref<Array<{ name: string; tools: McpTool[] }>>([])
const skillOptions = ref<SkillSummary[]>([])
const workflowList = ref<WorkflowItem[]>([])
const kbOptions = ref<Array<{ value: string; label: string }>>([])
const permissionGroupOptions = ref<PermissionGroupItem[]>([])

/** 对话管道工作流：仅筛选已发布的 chat 型 */
const chatWorkflowOptions = computed(() =>
  workflowList.value.filter((w) => w.type === 'chat' && w.status === 'published'),
)

/** 任务工作流虚拟工具：仅筛选已发布的 task 型 */
const taskWorkflowOptions = computed(() =>
  workflowList.value.filter((w) => w.type === 'task' && w.status === 'published'),
)

const selectedTaskWorkflows = computed(() => {
  const byId = new Map(taskWorkflowOptions.value.map((w) => [w.id, w]))
  return form.workflowToolIds
    .map((id) => byId.get(id))
    .filter((w): w is WorkflowItem => w !== undefined)
})

const selectedPermissionGroup = computed(
  () => permissionGroupOptions.value.find((pg) => pg.id === form.permissionGroupId) ?? null,
)

const selectedSafetyLabel = computed(() =>
  selectedPermissionGroup.value
    ? `护栏：${SAFETY_LABEL[selectedPermissionGroup.value.safety_mode]}`
    : '护栏：未绑定',
)

const selectedSafetyTone = computed<'success' | 'warning' | 'danger' | 'neutral'>(() =>
  selectedPermissionGroup.value
    ? SAFETY_TONE[selectedPermissionGroup.value.safety_mode]
    : 'neutral',
)

const hasToolAccessWithoutGuardrail = computed(
  () =>
    !form.permissionGroupId &&
    (form.mcpServerIds.length > 0 ||
      form.toolIds.length > 0 ||
      form.workflowToolIds.length > 0),
)

const rules: FormRules<AgentDrawerForm> = {
  name: [{ required: true, message: '请输入专家名称', trigger: 'blur' }],
  modelId: [{ required: true, message: '请选择主模型', trigger: 'change' }],
  maxContextTurns: [{ required: true, message: '请输入上下文轮数', trigger: 'blur' }],
  maxRounds: [{ required: true, message: '请输入最大工具轮数', trigger: 'blur' }],
}

function resetForm(): void {
  form.name = ''
  form.description = ''
  form.role = 'specialist'
  form.runtimeKind = 'local_react'
  form.whenToUse = ''
  form.modelId = ''
  form.workflowId = ''
  form.systemPrompt = ''
  form.temperature = 0.7
  form.maxOutputTokens = null
  form.maxContextTurns = 10
  form.enabled = true
  form.mcpServerIds = []
  form.toolIds = []
  form.skillIds = []
  form.workflowToolIds = []
  form.kbIds = []
  form.ragTopK = 3
  form.ragMinSimilarity = 0.75
  form.permissionGroupId = ''
  form.maxRounds = AGENT_DEFAULT_ROUNDS
  form.labelRows = []
  activeTab.value = 'basic'
  formRef.value?.clearValidate()
}

function addLabelRow(): void {
  form.labelRows.push({ key: '', value: '' })
}

function removeLabelRow(index: number): void {
  form.labelRows.splice(index, 1)
}

async function loadAllOptions(): Promise<void> {
  optionsLoading.value = true
  try {
    const [providersPage, serversPage, skillsPage, workflowsPage, kbsPage, pgPage] =
      await Promise.all([
        getProviderList({ page: 1, page_size: 100 }),
        getMcpServerList({ page: 1, page_size: 100 }),
        getSkillList({ page: 1, page_size: 100 }),
        getWorkflowList({ page: 1, page_size: 100 }),
        getKnowledgeBaseList({ page: 1, page_size: 100 }),
        getPermissionGroupList({ page: 1, page_size: 100 }),
      ])

    const enabledProviders = providersPage.list.filter((p) => p.enabled)
    const mGroups = await Promise.all(
      enabledProviders.map(async (p) => {
        const mp = await getModelList(p.id, { page: 1, page_size: 100 })
        return {
          name: p.name,
          models: mp.list.filter((m) => m.capability === 'chat' && m.enabled),
        }
      }),
    )
    modelGroups.value = mGroups.filter((g) => g.models.length > 0)

    const enabledServers = serversPage.list.filter((s) => s.enabled)
    mcpServerOptions.value = enabledServers
    const tGroups = await Promise.all(
      enabledServers.map(async (s) => ({
        name: s.name,
        tools: (await getMcpServer(s.id)).tools,
      })),
    )
    toolGroups.value = tGroups.filter((g) => g.tools.length > 0)

    skillOptions.value = skillsPage.list.filter((sk) => sk.enabled)
    workflowList.value = workflowsPage.list
    kbOptions.value = kbsPage.list
      .filter((kb) => kb.enabled)
      .map((kb) => ({ value: kb.id, label: kb.name }))
    permissionGroupOptions.value = pgPage.list
  } catch {
    // 拦截器已提示
  } finally {
    optionsLoading.value = false
  }
}

async function open(id?: string): Promise<void> {
  const gen = ++loadGeneration
  resetForm()
  editingId.value = id ?? null
  visible.value = true

  loading.value = true
  try {
    if (!id) {
      await loadAllOptions()
      return
    }
    const [, detail] = await Promise.all([loadAllOptions(), getAgent(id)])
    if (gen !== loadGeneration || !visible.value) return
    form.name = detail.name
    form.description = detail.description
    form.role = detail.role
    form.runtimeKind = detail.runtime_kind
    form.whenToUse = detail.when_to_use
    form.modelId = detail.model_id
    form.workflowId = detail.workflow_id ?? ''
    form.systemPrompt = detail.system_prompt
    form.temperature = detail.temperature
    form.maxOutputTokens = detail.max_output_tokens
    form.maxContextTurns = detail.max_context_turns
    form.enabled = detail.enabled
    form.mcpServerIds = [...detail.mcp_server_ids]
    form.toolIds = [...detail.tool_ids]
    form.skillIds = [...detail.skill_ids]
    form.workflowToolIds = [...detail.workflow_tool_ids]
    form.kbIds = [...detail.knowledge_base_ids]
    form.ragTopK = detail.rag_top_k
    form.ragMinSimilarity = detail.rag_min_similarity
    form.permissionGroupId = detail.permission_group_id ?? ''
    form.maxRounds = detail.max_rounds
    form.labelRows = Object.entries(detail.labels ?? {}).map(([key, value]) => ({
      key,
      value,
    }))
  } catch {
    if (gen === loadGeneration) {
      visible.value = false
    }
  } finally {
    if (gen === loadGeneration) {
      loading.value = false
    }
  }
}

function onClosed(): void {
  loadGeneration++
  loading.value = false
  submitting.value = false
  editingId.value = null
  resetForm()
}

function buildLabelsMap(): Record<string, string> {
  const result: Record<string, string> = {}
  for (const row of form.labelRows) {
    const k = row.key.trim()
    if (k) {
      result[k] = row.value.trim()
    }
  }
  return result
}

async function onSubmit(): Promise<void> {
  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid) {
    activeTab.value = 'basic'
    return
  }

  const payload: AgentSaveData = {
    name: form.name.trim(),
    description: form.description.trim(),
    model_id: Number(form.modelId),
    workflow_id: form.workflowId === '' ? undefined : Number(form.workflowId),
    system_prompt: form.systemPrompt,
    temperature: form.temperature,
    max_output_tokens: form.maxOutputTokens ?? undefined,
    max_context_turns: form.maxContextTurns,
    enabled: form.enabled,
    role: form.role,
    runtime_kind: form.runtimeKind,
    when_to_use: form.whenToUse.trim(),
    max_rounds: form.maxRounds,
    permission_group_id:
      form.permissionGroupId === '' ? undefined : Number(form.permissionGroupId),
    mcp_server_ids: form.mcpServerIds.map(Number),
    tool_ids: form.toolIds.map(Number),
    skill_ids: form.skillIds.map(Number),
    workflow_tool_ids: form.workflowToolIds.map(Number),
    knowledge_base_ids: form.kbIds.map(Number),
    rag_top_k: form.ragTopK,
    rag_min_similarity: form.ragMinSimilarity,
    labels: buildLabelsMap(),
  }

  submitting.value = true
  try {
    if (editingId.value) {
      await updateAgent(editingId.value, payload)
      notifySuccess('专家配置已更新')
    } else {
      await createAgent(payload)
      notifySuccess('专家已创建')
    }
    visible.value = false
    emit('saved')
  } catch {
    // 拦截器已提示，保留用户输入
  } finally {
    submitting.value = false
  }
}

defineExpose({ open })
</script>

<style scoped>
.agent-drawer__body {
  display: flex;
  flex-direction: column;
  gap: var(--hf-space-4);
}

.agent-drawer__summary {
  padding: var(--hf-space-3) var(--hf-space-4);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-md);
  background-color: var(--hf-bg-subtle);
}

.agent-drawer__summary--warn {
  border-color: var(--hf-warning-border);
  background-color: var(--hf-warning-soft);
}

.agent-drawer__summary-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--hf-space-2);
  margin-bottom: var(--hf-space-2);
}

.agent-drawer__summary-title {
  color: var(--hf-text-1);
  font-size: var(--hf-font-size-sm);
  font-weight: var(--hf-font-weight-semibold);
}

.agent-drawer__mode-pill {
  padding: 2px var(--hf-space-2);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-xs);
  font-size: var(--hf-font-size-xs);
  font-weight: var(--hf-font-weight-medium);
}

.agent-drawer__mode-pill--success {
  border-color: var(--hf-success-border);
  background-color: var(--hf-success-soft);
  color: var(--hf-success-hover);
}

.agent-drawer__mode-pill--warning {
  border-color: var(--hf-warning-border);
  background-color: var(--hf-warning-soft);
  color: var(--hf-warning-hover);
}

.agent-drawer__mode-pill--danger {
  border-color: var(--hf-danger-border);
  background-color: var(--hf-danger-soft);
  color: var(--hf-danger-hover);
}

.agent-drawer__mode-pill--neutral {
  border-color: var(--hf-border-1);
  background-color: var(--hf-bg-container);
  color: var(--hf-text-3);
}

.agent-drawer__summary-metrics {
  display: flex;
  flex-wrap: wrap;
  gap: var(--hf-space-3);
  color: var(--hf-text-2);
  font-size: var(--hf-font-size-xs);
}

.agent-drawer__metric strong {
  color: var(--hf-text-1);
  font-family: var(--hf-font-mono);
}

.agent-drawer__summary-alert {
  margin-top: var(--hf-space-2);
  color: var(--hf-warning-hover);
  font-size: var(--hf-font-size-xs);
}

.agent-drawer__grid-2 {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: var(--hf-space-4);
}

.agent-drawer__grid-3 {
  display: grid;
  grid-template-columns: 1fr 1fr 1fr;
  gap: var(--hf-space-4);
}

.agent-drawer__full {
  width: 100%;
}

.agent-drawer__hint {
  display: block;
  margin-top: var(--hf-space-1);
  color: var(--hf-text-3);
  font-size: var(--hf-font-size-xs);
  line-height: var(--hf-leading-normal);
}

.agent-drawer__labels {
  display: flex;
  flex-direction: column;
  gap: var(--hf-space-2);
  width: 100%;
}

.agent-drawer__label-row {
  display: grid;
  grid-template-columns: 1fr 1fr auto;
  align-items: center;
  gap: var(--hf-space-2);
}

.agent-drawer__mono-input :deep(.el-input__inner) {
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.agent-drawer__slider {
  width: 100%;
  padding-right: var(--hf-space-3);
}

.agent-drawer__switch-wrap {
  display: flex;
  align-items: center;
  gap: var(--hf-space-2);
  height: 32px;
}

.agent-drawer__switch-text {
  color: var(--hf-text-2);
  font-size: var(--hf-font-size-sm);
}

.agent-drawer__wf-preview {
  display: flex;
  flex-direction: column;
  gap: var(--hf-space-2);
  width: 100%;
  margin-top: var(--hf-space-2);
}

.agent-drawer__wf-card {
  padding: var(--hf-space-2) var(--hf-space-3);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-sm);
  background-color: var(--hf-bg-page);
}

.agent-drawer__wf-card-head {
  display: flex;
  align-items: center;
  gap: var(--hf-space-2);
  margin-bottom: var(--hf-space-1);
}

.agent-drawer__wf-tool-name {
  padding: 1px var(--hf-space-2);
  border: 1px solid var(--hf-primary-200);
  border-radius: var(--hf-radius-xs);
  background-color: var(--hf-primary-50);
  color: var(--hf-primary-700);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
  font-weight: var(--hf-font-weight-medium);
}

.agent-drawer__wf-name {
  color: var(--hf-text-1);
  font-size: var(--hf-font-size-sm);
  font-weight: var(--hf-font-weight-medium);
}

.agent-drawer__wf-params {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--hf-space-1);
}

.agent-drawer__wf-params-label {
  color: var(--hf-text-3);
  font-size: var(--hf-font-size-xs);
}

.agent-drawer__param-chip {
  padding: 1px var(--hf-space-2);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-xs);
  background-color: var(--hf-bg-container);
  color: var(--hf-text-2);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.agent-drawer__pg-card {
  width: 100%;
  margin-top: var(--hf-space-2);
  padding: var(--hf-space-3);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-sm);
}

.agent-drawer__pg-card--success {
  border-color: var(--hf-success-border);
  background-color: var(--hf-success-soft);
  color: var(--hf-success-hover);
}

.agent-drawer__pg-card--warning {
  border-color: var(--hf-warning-border);
  background-color: var(--hf-warning-soft);
  color: var(--hf-warning-hover);
}

.agent-drawer__pg-card--danger {
  border-color: var(--hf-danger-border);
  background-color: var(--hf-danger-soft);
  color: var(--hf-danger-hover);
}

.agent-drawer__pg-card-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: var(--hf-font-size-sm);
  margin-bottom: var(--hf-space-1);
}

.agent-drawer__pg-card-desc {
  margin: 0;
  font-size: var(--hf-font-size-xs);
  line-height: var(--hf-leading-normal);
}

.agent-drawer__rounds-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--hf-space-3);
}

.agent-drawer__footer {
  display: flex;
  justify-content: flex-end;
  gap: var(--hf-space-2);
}
</style>
