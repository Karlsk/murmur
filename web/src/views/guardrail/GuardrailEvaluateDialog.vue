<template>
  <el-dialog
    v-model="visible"
    title="护栏干跑试算器"
    width="720px"
    :close-on-click-modal="false"
    destroy-on-close
    class="eval-dialog"
    @closed="onClosed"
  >
    <div v-if="targetGroup" class="eval-dialog__target">
      <div class="eval-dialog__target-info">
        <span class="eval-dialog__target-label">目标权限组</span>
        <span class="eval-dialog__target-name">{{ targetGroup.name }}</span>
      </div>
      <span
        class="eval-dialog__mode-badge"
        :class="`eval-dialog__mode-badge--${SAFETY_MODE_META[targetGroup.safety_mode].tone}`"
      >
        {{ SAFETY_MODE_META[targetGroup.safety_mode].label }}
      </span>
    </div>

    <div class="eval-dialog__presets">
      <span class="eval-dialog__presets-label">快捷测试示例：</span>
      <el-button size="small" @click="fillReadOnlySample">
        只读示例：display bgp peer
      </el-button>
      <el-button size="small" @click="fillHighRiskSample">
        高危示例：reset bgp all
      </el-button>
    </div>

    <el-form
      ref="formRef"
      :model="form"
      :rules="rules"
      label-position="top"
      :disabled="evaluating"
    >
      <el-form-item label="工具调用名（tool_name）" prop="toolName">
        <el-input
          v-model="form.toolName"
          placeholder="如 s1__display_bgp_peer / s1__cli_exec / wf__net_check"
          class="eval-dialog__mono-input"
        />
      </el-form-item>

      <el-form-item label="调用参数 JSON（选填，留空按 {} 处理）" prop="argsText">
        <el-input
          v-model="form.argsText"
          type="textarea"
          :rows="5"
          placeholder='如 {"cmd": "display bgp peer"}'
          class="eval-dialog__mono-textarea"
        />
      </el-form-item>
    </el-form>

    <div class="eval-dialog__action-bar">
      <span class="eval-dialog__dry-run-note">
        纯只读试算：不会真实调用外部工具，也不产生证据落盘
      </span>
      <el-button type="primary" :loading="evaluating" @click="runEvaluate">
        执行试算
      </el-button>
    </div>

    <div
      v-if="result"
      class="eval-dialog__result"
      :class="`eval-dialog__result--${ACTION_META[result.action].tone}`"
    >
      <div class="eval-dialog__result-header">
        <div class="eval-dialog__result-badges">
          <span
            class="eval-dialog__decision-badge"
            :class="`eval-dialog__decision-badge--${ACTION_META[result.action].tone}`"
          >
            {{ ACTION_META[result.action].label }}
          </span>
          <span class="eval-dialog__risk-badge">
            {{ RISK_LABEL[result.risk_level] }}
          </span>
          <span v-if="result.builtin_triggered" class="eval-dialog__builtin-badge">
            内置高危防呆命中
          </span>
        </div>
      </div>

      <div class="eval-dialog__result-grid">
        <div class="eval-dialog__result-row">
          <span class="eval-dialog__result-key">判定原因</span>
          <span class="eval-dialog__result-val">{{ result.reason || '—' }}</span>
        </div>

        <div class="eval-dialog__result-row">
          <span class="eval-dialog__result-key">命中模式</span>
          <span class="eval-dialog__result-val eval-dialog__result-val--mono">
            {{ result.matched_pattern || '默认安全模式兜底（未命中自定义规则）' }}
          </span>
        </div>

        <div v-if="result.matched_rule_id" class="eval-dialog__result-row">
          <span class="eval-dialog__result-key">规则 ID</span>
          <span class="eval-dialog__result-val eval-dialog__result-val--mono">
            {{ result.matched_rule_id }}
          </span>
        </div>

        <div class="eval-dialog__result-row">
          <span class="eval-dialog__result-key">候选匹配名</span>
          <div class="eval-dialog__candidates">
            <span
              v-for="name in result.candidate_names"
              :key="name"
              class="eval-dialog__candidate-chip"
            >
              {{ name }}
            </span>
            <span v-if="result.candidate_names.length === 0" class="eval-dialog__result-muted">
              —
            </span>
          </div>
        </div>
      </div>
    </div>

    <template #footer>
      <el-button @click="visible = false">关闭</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import type { FormInstance, FormRules } from 'element-plus'
import {
  evaluatePermissionGroup,
  type EvaluateGuardrailResult,
  type GuardrailAction,
  type RiskLevel,
  type SafetyMode,
} from '@/api/guardrail'

export interface EvaluateTargetGroup {
  id: string
  name: string
  safety_mode: SafetyMode
}

const SAFETY_MODE_META: Record<
  SafetyMode,
  { label: string; tone: 'success' | 'warning' | 'danger' }
> = {
  STRICT_READ_ONLY: { label: '强制只读锁', tone: 'success' },
  APPROVAL_ON_WRITE: { label: '写操作审批', tone: 'warning' },
  PERMISSIVE: { label: '宽松放行', tone: 'danger' },
}

const ACTION_META: Record<
  GuardrailAction,
  { label: string; tone: 'success' | 'warning' | 'danger' }
> = {
  allow: { label: '允许执行 · allow', tone: 'success' },
  ask: { label: '需要审批 · ask', tone: 'warning' },
  deny: { label: '拒绝拦截 · deny', tone: 'danger' },
}

const RISK_LABEL: Record<RiskLevel, string> = {
  L0_READ_ONLY: 'L0_READ_ONLY',
  L1_LOW_WRITE: 'L1_LOW_WRITE',
  L2_HIGH_CHANGE: 'L2_HIGH_CHANGE',
}

interface EvaluateForm {
  toolName: string
  argsText: string
}

const visible = ref(false)
const evaluating = ref(false)
const targetGroup = ref<EvaluateTargetGroup | null>(null)
const result = ref<EvaluateGuardrailResult | null>(null)
const formRef = ref<FormInstance>()

const form = reactive<EvaluateForm>({
  toolName: '',
  argsText: '',
})

function validateArgsJson(
  _rule: unknown,
  value: string,
  callback: (error?: Error) => void,
): void {
  const trimmed = value.trim()
  if (!trimmed) {
    callback()
    return
  }
  let parsed: unknown
  try {
    parsed = JSON.parse(trimmed)
  } catch {
    callback(new Error('参数不是合法的 JSON 格式'))
    return
  }
  if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) {
    callback(new Error('参数必须是 JSON 对象，例如 {"cmd": "display bgp peer"}'))
    return
  }
  callback()
}

const rules: FormRules<EvaluateForm> = {
  toolName: [{ required: true, message: '请输入工具调用名', trigger: 'blur' }],
  argsText: [{ validator: validateArgsJson, trigger: 'blur' }],
}

function open(group: EvaluateTargetGroup): void {
  targetGroup.value = group
  form.toolName = ''
  form.argsText = ''
  result.value = null
  visible.value = true
  formRef.value?.clearValidate()
}

function onClosed(): void {
  evaluating.value = false
  targetGroup.value = null
  result.value = null
  form.toolName = ''
  form.argsText = ''
}

function fillReadOnlySample(): void {
  form.toolName = 's1__display_bgp_peer'
  form.argsText = JSON.stringify({ cmd: 'display bgp peer' }, null, 2)
  result.value = null
  formRef.value?.clearValidate()
}

function fillHighRiskSample(): void {
  form.toolName = 's1__cli_exec'
  form.argsText = JSON.stringify({ cmd: 'reset bgp all' }, null, 2)
  result.value = null
  formRef.value?.clearValidate()
}

function parseArgs(text: string): Record<string, unknown> {
  const trimmed = text.trim()
  if (!trimmed) return {}
  return JSON.parse(trimmed) as Record<string, unknown>
}

async function runEvaluate(): Promise<void> {
  if (!targetGroup.value) return
  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid) return

  evaluating.value = true
  try {
    result.value = await evaluatePermissionGroup(targetGroup.value.id, {
      tool_name: form.toolName.trim(),
      args: parseArgs(form.argsText),
    })
  } catch {
    // 统一拦截器已提示错误
  } finally {
    evaluating.value = false
  }
}

defineExpose({ open })
</script>

<style scoped>
.eval-dialog__target {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--hf-space-3);
  margin-bottom: var(--hf-space-4);
  padding: var(--hf-space-3) var(--hf-space-4);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-md);
  background-color: var(--hf-bg-subtle);
}

.eval-dialog__target-info {
  display: flex;
  align-items: baseline;
  gap: var(--hf-space-2);
  min-width: 0;
}

.eval-dialog__target-label {
  color: var(--hf-text-3);
  font-size: var(--hf-font-size-xs);
  flex-shrink: 0;
}

.eval-dialog__target-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--hf-text-1);
  font-size: var(--hf-font-size-base);
  font-weight: var(--hf-font-weight-semibold);
}

.eval-dialog__mode-badge {
  display: inline-flex;
  align-items: center;
  padding: 2px var(--hf-space-2);
  border: 1px solid transparent;
  border-radius: var(--hf-radius-xs);
  font-size: var(--hf-font-size-xs);
  font-weight: var(--hf-font-weight-medium);
  flex-shrink: 0;
}

.eval-dialog__mode-badge--success {
  border-color: var(--hf-success-border);
  background-color: var(--hf-success-soft);
  color: var(--hf-success-hover);
}

.eval-dialog__mode-badge--warning {
  border-color: var(--hf-warning-border);
  background-color: var(--hf-warning-soft);
  color: var(--hf-warning-hover);
}

.eval-dialog__mode-badge--danger {
  border-color: var(--hf-danger-border);
  background-color: var(--hf-danger-soft);
  color: var(--hf-danger-hover);
}

.eval-dialog__presets {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--hf-space-2);
  margin-bottom: var(--hf-space-4);
}

.eval-dialog__presets-label {
  color: var(--hf-text-2);
  font-size: var(--hf-font-size-xs);
}

.eval-dialog__mono-input :deep(.el-input__inner),
.eval-dialog__mono-textarea :deep(.el-textarea__inner) {
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-sm);
}

.eval-dialog__action-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--hf-space-3);
  margin-bottom: var(--hf-space-4);
}

.eval-dialog__dry-run-note {
  color: var(--hf-text-3);
  font-size: var(--hf-font-size-xs);
}

.eval-dialog__result {
  padding: var(--hf-space-4);
  border: 1px solid var(--hf-border-1);
  border-left-width: 4px;
  border-radius: var(--hf-radius-md);
  background-color: var(--hf-bg-container);
}

.eval-dialog__result--success {
  border-color: var(--hf-success-border);
  border-left-color: var(--hf-success);
  background-color: var(--hf-success-soft);
}

.eval-dialog__result--warning {
  border-color: var(--hf-warning-border);
  border-left-color: var(--hf-warning);
  background-color: var(--hf-warning-soft);
}

.eval-dialog__result--danger {
  border-color: var(--hf-danger-border);
  border-left-color: var(--hf-danger);
  background-color: var(--hf-danger-soft);
}

.eval-dialog__result-header {
  margin-bottom: var(--hf-space-3);
}

.eval-dialog__result-badges {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--hf-space-2);
}

.eval-dialog__decision-badge {
  display: inline-flex;
  align-items: center;
  padding: 2px var(--hf-space-2);
  border-radius: var(--hf-radius-xs);
  color: var(--hf-text-inverse);
  font-size: var(--hf-font-size-xs);
  font-weight: var(--hf-font-weight-semibold);
}

.eval-dialog__decision-badge--success {
  background-color: var(--hf-success);
}

.eval-dialog__decision-badge--warning {
  background-color: var(--hf-warning-hover);
}

.eval-dialog__decision-badge--danger {
  background-color: var(--hf-danger);
}

.eval-dialog__risk-badge {
  padding: 2px var(--hf-space-2);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-xs);
  background-color: var(--hf-bg-container);
  color: var(--hf-text-2);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.eval-dialog__builtin-badge {
  padding: 2px var(--hf-space-2);
  border: 1px solid var(--hf-danger-border);
  border-radius: var(--hf-radius-xs);
  background-color: var(--hf-bg-container);
  color: var(--hf-danger-hover);
  font-size: var(--hf-font-size-xs);
  font-weight: var(--hf-font-weight-semibold);
}

.eval-dialog__result-grid {
  display: flex;
  flex-direction: column;
  gap: var(--hf-space-2);
}

.eval-dialog__result-row {
  display: grid;
  grid-template-columns: 88px 1fr;
  align-items: baseline;
  gap: var(--hf-space-2);
  font-size: var(--hf-font-size-sm);
}

.eval-dialog__result-key {
  color: var(--hf-text-2);
  font-size: var(--hf-font-size-xs);
}

.eval-dialog__result-val {
  color: var(--hf-text-1);
  word-break: break-word;
}

.eval-dialog__result-val--mono {
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.eval-dialog__candidates {
  display: flex;
  flex-wrap: wrap;
  gap: var(--hf-space-1);
}

.eval-dialog__candidate-chip {
  padding: 1px var(--hf-space-2);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-xs);
  background-color: var(--hf-bg-container);
  color: var(--hf-text-1);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.eval-dialog__result-muted {
  color: var(--hf-text-3);
}
</style>
