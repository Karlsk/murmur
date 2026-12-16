<template>
  <el-dialog
    v-model="visible"
    :title="isEdit ? '编辑权限组' : '新建权限组'"
    width="1080px"
    :close-on-click-modal="false"
    destroy-on-close
    class="guardrail-dialog"
    @closed="onClosed"
  >
    <div v-loading="loading" class="guardrail-dialog__body">
      <el-form
        ref="formRef"
        :model="form"
        :rules="formRules"
        label-position="top"
        :disabled="submitting"
      >
        <div class="guardrail-dialog__meta-grid">
          <el-form-item label="权限组名称" prop="name">
            <el-input
              v-model="form.name"
              :maxlength="GUARDRAIL_MAX_NAME"
              placeholder="如 netops-strict-readonly"
            />
          </el-form-item>

          <el-form-item label="安全模式" prop="safety_mode">
            <el-select v-model="form.safety_mode" class="guardrail-dialog__full-width">
              <el-option
                v-for="opt in SAFETY_MODE_OPTIONS"
                :key="opt.value"
                :label="opt.label"
                :value="opt.value"
              />
            </el-select>
          </el-form-item>
        </div>

        <div
          class="guardrail-dialog__mode-hint"
          :class="`guardrail-dialog__mode-hint--${currentModeTone}`"
        >
          {{ currentModeDesc }}
        </div>

        <el-form-item label="描述" prop="description" class="guardrail-dialog__desc-item">
          <el-input
            v-model="form.description"
            :maxlength="GUARDRAIL_MAX_DESC"
            show-word-limit
            placeholder="说明该权限组适用的专家角色与边界约束"
          />
        </el-form-item>
      </el-form>

      <div class="guardrail-dialog__rules-section">
        <div class="guardrail-dialog__rules-header">
          <div class="guardrail-dialog__rules-title-wrap">
            <span class="guardrail-dialog__rules-title">护栏规则链</span>
            <span class="guardrail-dialog__rules-count">
              {{ form.rules.length }} / {{ GUARDRAIL_MAX_RULES }}
            </span>
            <span class="guardrail-dialog__rules-tip">
              按 priority 升序匹配（数字越小越优先）；arg_regex 使用 Go RE2 语法（不支持前瞻/后瞻）
            </span>
          </div>

          <div class="guardrail-dialog__rules-actions">
            <el-button
              size="small"
              :disabled="submitting"
              @click="applyNetopsTemplate"
            >
              一键填入网络运维只读护栏模板
            </el-button>
            <el-button
              size="small"
              type="primary"
              plain
              :disabled="submitting || form.rules.length >= GUARDRAIL_MAX_RULES"
              @click="addRule"
            >
              <el-icon><Plus /></el-icon>
              新增规则
            </el-button>
          </div>
        </div>

        <div v-if="ruleValidationError" class="guardrail-dialog__rule-error">
          {{ ruleValidationError }}
        </div>

        <el-table
          :data="form.rules"
          border
          size="small"
          max-height="340"
          empty-text="暂无自定义规则（保存时提交空规则数组 []，仅由安全模式与内置防呆兜底）"
          class="guardrail-dialog__table"
        >
          <el-table-column label="优先级" width="112">
            <template #default="{ row }">
              <el-input-number
                v-model="row.priority"
                :min="GUARDRAIL_MIN_PRIORITY"
                :max="GUARDRAIL_MAX_PRIORITY"
                :step="10"
                controls-position="right"
                size="small"
                class="guardrail-dialog__priority-input"
              />
            </template>
          </el-table-column>

          <el-table-column label="工具通配符 *" min-width="150">
            <template #default="{ row }">
              <el-input
                v-model="row.tool_pattern"
                :maxlength="GUARDRAIL_MAX_PATTERN"
                size="small"
                placeholder="如 *display* / * / wf__*"
                class="guardrail-dialog__mono-input"
              />
            </template>
          </el-table-column>

          <el-table-column label="风险等级" width="136">
            <template #default="{ row }">
              <el-select v-model="row.risk_level" size="small" class="guardrail-dialog__full-width">
                <el-option
                  v-for="opt in RISK_LEVEL_OPTIONS"
                  :key="opt.value"
                  :label="opt.label"
                  :value="opt.value"
                />
              </el-select>
            </template>
          </el-table-column>

          <el-table-column label="动作" width="106">
            <template #default="{ row }">
              <el-select v-model="row.action" size="small" class="guardrail-dialog__full-width">
                <el-option
                  v-for="opt in ACTION_OPTIONS"
                  :key="opt.value"
                  :label="opt.label"
                  :value="opt.value"
                />
              </el-select>
            </template>
          </el-table-column>

          <el-table-column label="参数正则（Go RE2）" min-width="190">
            <template #default="{ row }">
              <el-input
                v-model="row.arg_regex"
                :maxlength="GUARDRAIL_MAX_REGEX"
                size="small"
                placeholder="可选，如 (?i)\bundo\s+"
                class="guardrail-dialog__mono-input"
              />
            </template>
          </el-table-column>

          <el-table-column label="命中原因" min-width="150">
            <template #default="{ row }">
              <el-input
                v-model="row.reason"
                :maxlength="GUARDRAIL_MAX_REASON"
                size="small"
                placeholder="命中时向用户展示的说明"
              />
            </template>
          </el-table-column>

          <el-table-column label="启用" width="66" align="center">
            <template #default="{ row }">
              <el-switch v-model="row.enabled" size="small" />
            </template>
          </el-table-column>

          <el-table-column label="操作" width="64" align="center">
            <template #default="{ $index }">
              <el-button
                link
                type="danger"
                size="small"
                :disabled="submitting"
                @click="removeRule($index)"
              >
                删除
              </el-button>
            </template>
          </el-table-column>
        </el-table>
      </div>
    </div>

    <template #footer>
      <div class="guardrail-dialog__footer">
        <span class="guardrail-dialog__footer-note">
          保存时后端将对全部参数正则执行 Go RE2 语法校验
        </span>
        <div class="guardrail-dialog__footer-actions">
          <el-button :disabled="submitting" @click="visible = false">取消</el-button>
          <el-button
            type="primary"
            :loading="submitting"
            :disabled="loading"
            @click="onSubmit"
          >
            {{ isEdit ? '保存更改' : '创建权限组' }}
          </el-button>
        </div>
      </div>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { ElMessageBox, type FormInstance, type FormRules } from 'element-plus'
import {
  GUARDRAIL_MAX_DESC,
  GUARDRAIL_MAX_NAME,
  GUARDRAIL_MAX_PATTERN,
  GUARDRAIL_MAX_PRIORITY,
  GUARDRAIL_MAX_REASON,
  GUARDRAIL_MAX_REGEX,
  GUARDRAIL_MAX_RULES,
  GUARDRAIL_MIN_PRIORITY,
  createPermissionGroup,
  getPermissionGroup,
  updatePermissionGroup,
  type GuardrailAction,
  type GuardrailRuleSaveData,
  type PermissionGroupDetail,
  type PermissionGroupSaveData,
  type RiskLevel,
  type SafetyMode,
} from '@/api/guardrail'
import { notifySuccess } from '@/utils/notify'

const emit = defineEmits<{
  saved: [group: PermissionGroupDetail]
}>()

interface EditableRule {
  priority: number
  tool_pattern: string
  risk_level: RiskLevel
  action: GuardrailAction
  arg_regex: string
  reason: string
  enabled: boolean
}

interface GroupForm {
  name: string
  description: string
  safety_mode: SafetyMode
  rules: EditableRule[]
}

const SAFETY_MODE_OPTIONS: Array<{
  value: SafetyMode
  label: string
  tone: 'success' | 'warning' | 'danger'
  desc: string
}> = [
  {
    value: 'STRICT_READ_ONLY',
    label: 'STRICT_READ_ONLY（强制只读锁）',
    tone: 'success',
    desc: '强制只读锁：默认仅放行 L0 只读白名单工具，任何写操作或高危命令均直接拒绝，适合日常只读排障与巡检专家。',
  },
  {
    value: 'APPROVAL_ON_WRITE',
    label: 'APPROVAL_ON_WRITE（写操作审批）',
    tone: 'warning',
    desc: '写操作审批：L0 只读工具自动放行，L1/L2 变更类调用挂起进入人工审批（HITL），内置高危防呆仍直接拦截。',
  },
  {
    value: 'PERMISSIVE',
    label: 'PERMISSIVE（宽松放行）',
    tone: 'danger',
    desc: '宽松放行：未命中显式 deny/ask 规则时默认放行（内置高危防呆仍生效），仅建议在隔离演练环境谨慎使用。',
  },
]

const RISK_LEVEL_OPTIONS: Array<{ value: RiskLevel; label: string }> = [
  { value: 'L0_READ_ONLY', label: 'L0 只读' },
  { value: 'L1_LOW_WRITE', label: 'L1 低危写入' },
  { value: 'L2_HIGH_CHANGE', label: 'L2 高危变更' },
]

const ACTION_OPTIONS: Array<{ value: GuardrailAction; label: string }> = [
  { value: 'allow', label: 'allow 放行' },
  { value: 'ask', label: 'ask 审批' },
  { value: 'deny', label: 'deny 拒绝' },
]

/** 网络运维只读护栏预设模板：全部参数正则严格遵循 Go RE2 语法 */
const NETOPS_READONLY_TEMPLATE: EditableRule[] = [
  {
    priority: 10,
    tool_pattern: '*',
    risk_level: 'L2_HIGH_CHANGE',
    action: 'deny',
    arg_regex: '(?i)\\bundo\\s+[a-z0-9_/-]+',
    reason: '禁止执行 undo 删除或回退网络设备配置',
    enabled: true,
  },
  {
    priority: 20,
    tool_pattern: '*',
    risk_level: 'L2_HIGH_CHANGE',
    action: 'deny',
    arg_regex: '(?i)\\breset\\s+bgp\\b',
    reason: '禁止执行 reset bgp 会话复位命令',
    enabled: true,
  },
  {
    priority: 30,
    tool_pattern: '*',
    risk_level: 'L2_HIGH_CHANGE',
    action: 'deny',
    arg_regex: '(?i)\\b(reboot|reload|shutdown)\\b',
    reason: '禁止执行 reboot / reload / shutdown 设备重启或关机命令',
    enabled: true,
  },
  {
    priority: 40,
    tool_pattern: '*',
    risk_level: 'L2_HIGH_CHANGE',
    action: 'deny',
    arg_regex: '(?i)\\b(delete\\s+\\S+|format\\s+\\S+)\\b',
    reason: '禁止执行 delete / format 文件或存储擦除命令',
    enabled: true,
  },
  {
    priority: 100,
    tool_pattern: '*display*',
    risk_level: 'L0_READ_ONLY',
    action: 'allow',
    arg_regex: '',
    reason: '放行 display 类只读状态采集工具',
    enabled: true,
  },
  {
    priority: 110,
    tool_pattern: '*show*',
    risk_level: 'L0_READ_ONLY',
    action: 'allow',
    arg_regex: '',
    reason: '放行 show 类只读状态采集工具',
    enabled: true,
  },
  {
    priority: 120,
    tool_pattern: '*get*',
    risk_level: 'L0_READ_ONLY',
    action: 'allow',
    arg_regex: '',
    reason: '放行 get 类只读查询工具',
    enabled: true,
  },
  {
    priority: 130,
    tool_pattern: 'wf__*',
    risk_level: 'L0_READ_ONLY',
    action: 'allow',
    arg_regex: '',
    reason: '放行只读 task 型工作流虚拟工具',
    enabled: true,
  },
]

const visible = ref(false)
const loading = ref(false)
const submitting = ref(false)
const editingId = ref<string | null>(null)
const ruleValidationError = ref('')
const formRef = ref<FormInstance>()

/** 递增代数：防止连续切换编辑对象或关闭弹窗后旧异步详情覆盖新状态 */
let loadGeneration = 0

const form = reactive<GroupForm>({
  name: '',
  description: '',
  safety_mode: 'STRICT_READ_ONLY',
  rules: [],
})

const isEdit = computed(() => editingId.value !== null)

const currentModeMeta = computed(
  () =>
    SAFETY_MODE_OPTIONS.find((item) => item.value === form.safety_mode) ??
    SAFETY_MODE_OPTIONS[0],
)
const currentModeTone = computed(() => currentModeMeta.value.tone)
const currentModeDesc = computed(() => currentModeMeta.value.desc)

const formRules: FormRules<GroupForm> = {
  name: [
    { required: true, message: '请输入权限组名称', trigger: 'blur' },
    { max: GUARDRAIL_MAX_NAME, message: `名称长度不能超过 ${GUARDRAIL_MAX_NAME} 字符`, trigger: 'blur' },
  ],
  safety_mode: [{ required: true, message: '请选择安全模式', trigger: 'change' }],
  description: [
    { max: GUARDRAIL_MAX_DESC, message: `描述长度不能超过 ${GUARDRAIL_MAX_DESC} 字符`, trigger: 'blur' },
  ],
}

function resetForm(): void {
  form.name = ''
  form.description = ''
  form.safety_mode = 'STRICT_READ_ONLY'
  form.rules = []
  ruleValidationError.value = ''
  formRef.value?.clearValidate()
}

async function open(id?: string): Promise<void> {
  const gen = ++loadGeneration
  resetForm()
  editingId.value = id ?? null
  visible.value = true

  if (!id) {
    loading.value = false
    return
  }

  loading.value = true
  try {
    const detail = await getPermissionGroup(id)
    if (gen !== loadGeneration || !visible.value) return
    form.name = detail.name
    form.description = detail.description
    form.safety_mode = detail.safety_mode
    form.rules = detail.rules.map((r) => ({
      priority: r.priority,
      tool_pattern: r.tool_pattern,
      risk_level: r.risk_level,
      action: r.action,
      arg_regex: r.arg_regex,
      reason: r.reason,
      enabled: r.enabled,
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

function addRule(): void {
  if (form.rules.length >= GUARDRAIL_MAX_RULES) return
  ruleValidationError.value = ''
  const nextPriority =
    form.rules.length > 0
      ? Math.min(
          GUARDRAIL_MAX_PRIORITY,
          Math.max(...form.rules.map((r) => r.priority || 100)) + 10,
        )
      : 100
  form.rules.push({
    priority: nextPriority,
    tool_pattern: '',
    risk_level: 'L0_READ_ONLY',
    action: 'allow',
    arg_regex: '',
    reason: '',
    enabled: true,
  })
}

function removeRule(index: number): void {
  ruleValidationError.value = ''
  form.rules.splice(index, 1)
}

async function applyNetopsTemplate(): Promise<void> {
  if (form.rules.length > 0) {
    try {
      await ElMessageBox.confirm(
        '将使用「网络运维只读护栏模板」覆盖当前规则列表，并将安全模式设为 STRICT_READ_ONLY，是否继续？',
        '应用预设模板',
        {
          confirmButtonText: '确认覆盖',
          cancelButtonText: '取消',
          type: 'warning',
        },
      )
    } catch {
      return
    }
  }

  form.safety_mode = 'STRICT_READ_ONLY'
  form.rules = NETOPS_READONLY_TEMPLATE.map((item) => ({ ...item }))
  ruleValidationError.value = ''
  notifySuccess('已填入网络运维只读护栏模板（8 条规则）')
}

function validateRules(): boolean {
  ruleValidationError.value = ''
  if (form.rules.length > GUARDRAIL_MAX_RULES) {
    ruleValidationError.value = `规则数量不能超过 ${GUARDRAIL_MAX_RULES} 条`
    return false
  }
  for (let i = 0; i < form.rules.length; i++) {
    const row = form.rules[i]
    const lineNo = i + 1
    if (!row.tool_pattern.trim()) {
      ruleValidationError.value = `第 ${lineNo} 条规则的「工具通配符」不能为空`
      return false
    }
    if (
      !Number.isInteger(row.priority) ||
      row.priority < GUARDRAIL_MIN_PRIORITY ||
      row.priority > GUARDRAIL_MAX_PRIORITY
    ) {
      ruleValidationError.value = `第 ${lineNo} 条规则的「优先级」须在 ${GUARDRAIL_MIN_PRIORITY} ~ ${GUARDRAIL_MAX_PRIORITY} 之间`
      return false
    }
  }
  return true
}

async function onSubmit(): Promise<void> {
  const formValid = await formRef.value?.validate().catch(() => false)
  const rulesValid = validateRules()
  if (!formValid || !rulesValid) return

  const serializedRules: GuardrailRuleSaveData[] = form.rules.map((r) => ({
    tool_pattern: r.tool_pattern.trim(),
    risk_level: r.risk_level,
    action: r.action,
    arg_regex: r.arg_regex.trim(),
    reason: r.reason.trim(),
    priority: r.priority,
    enabled: r.enabled,
  }))

  const payload: PermissionGroupSaveData = {
    name: form.name.trim(),
    description: form.description.trim(),
    safety_mode: form.safety_mode,
    rules: serializedRules,
  }

  submitting.value = true
  try {
    const saved = editingId.value
      ? await updatePermissionGroup(editingId.value, payload)
      : await createPermissionGroup(payload)
    notifySuccess(editingId.value ? '权限组更新成功' : '权限组创建成功')
    visible.value = false
    emit('saved', saved)
  } catch {
    // 后端校验（含 Go RE2 正则不合法等）已由统一拦截器提示，保持弹窗打开保留用户输入
  } finally {
    submitting.value = false
  }
}

defineExpose({ open })
</script>

<style scoped>
.guardrail-dialog__body {
  min-height: 240px;
}

.guardrail-dialog__meta-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: var(--hf-space-4);
}

.guardrail-dialog__full-width {
  width: 100%;
}

.guardrail-dialog__mode-hint {
  margin-bottom: var(--hf-space-4);
  padding: var(--hf-space-2) var(--hf-space-3);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-sm);
  font-size: var(--hf-font-size-xs);
  line-height: var(--hf-leading-normal);
}

.guardrail-dialog__mode-hint--success {
  border-color: var(--hf-success-border);
  background-color: var(--hf-success-soft);
  color: var(--hf-success-hover);
}

.guardrail-dialog__mode-hint--warning {
  border-color: var(--hf-warning-border);
  background-color: var(--hf-warning-soft);
  color: var(--hf-warning-hover);
}

.guardrail-dialog__mode-hint--danger {
  border-color: var(--hf-danger-border);
  background-color: var(--hf-danger-soft);
  color: var(--hf-danger-hover);
}

.guardrail-dialog__desc-item {
  margin-bottom: var(--hf-space-4);
}

.guardrail-dialog__rules-section {
  padding-top: var(--hf-space-3);
  border-top: 1px solid var(--hf-border-2);
}

.guardrail-dialog__rules-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--hf-space-3);
  margin-bottom: var(--hf-space-3);
}

.guardrail-dialog__rules-title-wrap {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: var(--hf-space-2);
}

.guardrail-dialog__rules-title {
  color: var(--hf-text-1);
  font-size: var(--hf-font-size-base);
  font-weight: var(--hf-font-weight-semibold);
}

.guardrail-dialog__rules-count {
  color: var(--hf-text-3);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.guardrail-dialog__rules-tip {
  color: var(--hf-text-3);
  font-size: var(--hf-font-size-xs);
}

.guardrail-dialog__rules-actions {
  display: flex;
  align-items: center;
  gap: var(--hf-space-2);
}

.guardrail-dialog__rule-error {
  margin-bottom: var(--hf-space-3);
  padding: var(--hf-space-2) var(--hf-space-3);
  border: 1px solid var(--hf-danger-border);
  border-radius: var(--hf-radius-sm);
  background-color: var(--hf-danger-soft);
  color: var(--hf-danger-hover);
  font-size: var(--hf-font-size-xs);
}

.guardrail-dialog__table {
  width: 100%;
}

.guardrail-dialog__priority-input {
  width: 90px;
}

.guardrail-dialog__mono-input :deep(.el-input__inner) {
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.guardrail-dialog__footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--hf-space-4);
}

.guardrail-dialog__footer-note {
  color: var(--hf-text-3);
  font-size: var(--hf-font-size-xs);
}

.guardrail-dialog__footer-actions {
  display: flex;
  align-items: center;
  gap: var(--hf-space-2);
}
</style>
