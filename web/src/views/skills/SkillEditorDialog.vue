<template>
  <el-dialog
    v-model="visible"
    :title="dialogTitle"
    width="920px"
    :close-on-click-modal="false"
    destroy-on-close
    class="skill-dialog"
    @closed="onClosed"
  >
    <div v-loading="loading" class="skill-dialog__body">
      <el-form
        ref="formRef"
        :model="form"
        :rules="rules"
        label-position="top"
        :disabled="submitting"
      >
        <div class="skill-dialog__meta-row">
          <el-form-item label="技能名称（Slug）" prop="name" class="skill-dialog__name-item">
            <el-input
              v-model="form.name"
              :maxlength="SKILL_MAX_NAME"
              placeholder="如 bgp_flap_triage（小写字母/数字开头，仅含 a-z 0-9 _ -）"
              class="skill-dialog__mono-input"
            />
          </el-form-item>

          <el-form-item label="状态" prop="enabled" class="skill-dialog__switch-item">
            <div class="skill-dialog__switch-wrap">
              <el-switch v-model="form.enabled" />
              <span class="skill-dialog__switch-label">
                {{ form.enabled ? '启用' : '停用' }}
              </span>
            </div>
          </el-form-item>
        </div>

        <el-form-item label="简短描述（渐进披露摘要）" prop="description">
          <el-input
            v-model="form.description"
            :maxlength="SKILL_MAX_DESC"
            show-word-limit
            placeholder="简述该技能适用的排障场景，Agent 将先读描述再按需展开全文"
          />
        </el-form-item>

        <el-form-item prop="body" class="skill-dialog__editor-item">
          <template #label>
            <div class="skill-dialog__editor-header">
              <span class="skill-dialog__editor-title">
                SKILL.md 正文
                <span class="skill-dialog__char-count">
                  {{ form.body.length }} / {{ SKILL_MAX_BODY }}
                </span>
              </span>
              <el-radio-group v-model="viewMode" size="small">
                <el-radio-button value="edit">编辑</el-radio-button>
                <el-radio-button value="split">分栏</el-radio-button>
                <el-radio-button value="preview">预览</el-radio-button>
              </el-radio-group>
            </div>
          </template>

          <div
            class="skill-dialog__workspace"
            :class="`skill-dialog__workspace--${viewMode}`"
          >
            <div v-if="viewMode !== 'preview'" class="skill-dialog__pane skill-dialog__pane--edit">
              <el-input
                v-model="form.body"
                type="textarea"
                :rows="16"
                resize="none"
                :maxlength="SKILL_MAX_BODY"
                placeholder="# 技能名称&#10;&#10;## 适用场景&#10;- ...&#10;&#10;## 排障步骤&#10;1. ..."
                class="skill-dialog__textarea"
              />
            </div>

            <div
              v-if="viewMode !== 'edit'"
              class="skill-dialog__pane skill-dialog__pane--preview"
            >
              <!-- mdRender 已内置 DOMPurify 净化，防 XSS -->
              <div
                v-if="form.body.trim()"
                class="skill-dialog__markdown"
                v-html="renderedBody"
              />
              <div v-else class="skill-dialog__preview-empty">
                在左侧输入 Markdown 内容后，此处实时渲染预览
              </div>
            </div>
          </div>
        </el-form-item>
      </el-form>
    </div>

    <template #footer>
      <div class="skill-dialog__footer">
        <span v-if="isEdit && currentVersion > 0" class="skill-dialog__version-hint">
          当前版本 v{{ currentVersion }}（修改描述或正文后将自动递增版本号）
        </span>
        <span v-else class="skill-dialog__version-hint">
          创建后初始版本为 v1
        </span>
        <div class="skill-dialog__footer-actions">
          <el-button :disabled="submitting" @click="visible = false">取消</el-button>
          <el-button
            type="primary"
            :loading="submitting"
            :disabled="loading"
            @click="onSubmit"
          >
            {{ isEdit ? '保存更改' : '创建技能' }}
          </el-button>
        </div>
      </div>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import type { FormInstance, FormRules } from 'element-plus'
import {
  SKILL_MAX_BODY,
  SKILL_MAX_DESC,
  SKILL_MAX_NAME,
  SKILL_NAME_RE,
  createSkill,
  getSkill,
  updateSkill,
  type SkillDetail,
  type SkillSaveData,
} from '@/api/skills'
import { mdRender } from '@/utils/markdown'
import { notifySuccess } from '@/utils/notify'

type EditorViewMode = 'edit' | 'split' | 'preview'

const emit = defineEmits<{
  saved: [skill: SkillDetail]
}>()

const visible = ref(false)
const loading = ref(false)
const submitting = ref(false)
const editingId = ref<string | null>(null)
const currentVersion = ref(0)
const viewMode = ref<EditorViewMode>('split')
const formRef = ref<FormInstance>()

/** 递增代数：防止连续切换编辑对象或关闭弹窗后旧异步详情覆盖新状态 */
let loadGeneration = 0

interface SkillForm {
  name: string
  description: string
  body: string
  enabled: boolean
}

const form = reactive<SkillForm>({
  name: '',
  description: '',
  body: '',
  enabled: true,
})

const isEdit = computed(() => editingId.value !== null)
const dialogTitle = computed(() =>
  isEdit.value
    ? `编辑技能${currentVersion.value > 0 ? ` · v${currentVersion.value}` : ''}`
    : '新建技能',
)

const renderedBody = computed(() => mdRender(form.body))

function validateSkillName(
  _rule: unknown,
  value: string,
  callback: (error?: Error) => void,
): void {
  const trimmed = value.trim()
  if (!trimmed) {
    callback(new Error('请输入技能名称'))
    return
  }
  if (!SKILL_NAME_RE.test(trimmed)) {
    callback(
      new Error('须以小写字母或数字开头，仅含小写字母、数字、下划线或连字符（1~64 位）'),
    )
    return
  }
  callback()
}

function validateSkillBody(
  _rule: unknown,
  value: string,
  callback: (error?: Error) => void,
): void {
  if (!value.trim()) {
    callback(new Error('请输入 SKILL.md 正文内容'))
    return
  }
  if (value.length > SKILL_MAX_BODY) {
    callback(new Error(`正文长度不能超过 ${SKILL_MAX_BODY} 字符`))
    return
  }
  callback()
}

const rules: FormRules<SkillForm> = {
  name: [{ required: true, validator: validateSkillName, trigger: 'blur' }],
  description: [
    { max: SKILL_MAX_DESC, message: `描述长度不能超过 ${SKILL_MAX_DESC} 字符`, trigger: 'blur' },
  ],
  body: [{ required: true, validator: validateSkillBody, trigger: 'blur' }],
}

function resetForm(): void {
  form.name = ''
  form.description = ''
  form.body = ''
  form.enabled = true
  currentVersion.value = 0
  viewMode.value = 'split'
  formRef.value?.clearValidate()
}

/** 打开弹窗：传 id 为编辑态（异步拉取详情），不传为创建态 */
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
    const detail = await getSkill(id)
    if (gen !== loadGeneration || !visible.value) return
    form.name = detail.name
    form.description = detail.description
    form.body = detail.body
    form.enabled = detail.enabled
    currentVersion.value = detail.version
  } catch {
    // 错误已由统一拦截器提示，拉取失败则关闭弹窗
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

async function onSubmit(): Promise<void> {
  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid) return

  const payload: SkillSaveData = {
    name: form.name.trim(),
    description: form.description.trim(),
    body: form.body,
    enabled: form.enabled,
  }

  submitting.value = true
  try {
    const saved = editingId.value
      ? await updateSkill(editingId.value, payload)
      : await createSkill(payload)
    notifySuccess(
      editingId.value ? `保存成功 · v${saved.version}` : `创建成功 · v${saved.version}`,
    )
    visible.value = false
    emit('saved', saved)
  } catch {
    // HTTP 错误已由统一拦截器提示；保持弹窗打开，保留用户编辑内容
  } finally {
    submitting.value = false
  }
}

defineExpose({ open })
</script>

<style scoped>
.skill-dialog__body {
  min-height: 200px;
}

.skill-dialog__meta-row {
  display: flex;
  align-items: flex-start;
  gap: var(--hf-space-5);
}

.skill-dialog__name-item {
  flex: 1;
  min-width: 0;
}

.skill-dialog__switch-item {
  flex-shrink: 0;
  width: 116px;
}

.skill-dialog__switch-wrap {
  display: flex;
  align-items: center;
  gap: var(--hf-space-2);
  height: 32px;
}

.skill-dialog__switch-label {
  color: var(--hf-text-2);
  font-size: var(--hf-font-size-sm);
}

.skill-dialog__mono-input :deep(.el-input__inner) {
  font-family: var(--hf-font-mono);
}

.skill-dialog__editor-item :deep(.el-form-item__label) {
  width: 100%;
  padding-right: 0;
}

.skill-dialog__editor-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  width: 100%;
  gap: var(--hf-space-3);
}

.skill-dialog__editor-title {
  display: inline-flex;
  align-items: baseline;
  gap: var(--hf-space-2);
}

.skill-dialog__char-count {
  color: var(--hf-text-3);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
  font-weight: var(--hf-font-weight-normal);
}

.skill-dialog__workspace {
  display: grid;
  width: 100%;
  gap: var(--hf-space-3);
}

.skill-dialog__workspace--edit,
.skill-dialog__workspace--preview {
  grid-template-columns: 1fr;
}

.skill-dialog__workspace--split {
  grid-template-columns: 1fr 1fr;
}

.skill-dialog__pane {
  min-width: 0;
}

.skill-dialog__textarea :deep(.el-textarea__inner) {
  height: 360px;
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-sm);
  line-height: var(--hf-leading-relaxed);
}

.skill-dialog__pane--preview {
  height: 360px;
  overflow-y: auto;
  padding: var(--hf-space-3) var(--hf-space-4);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-sm);
  background-color: var(--hf-bg-page);
}

.skill-dialog__preview-empty {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 100%;
  color: var(--hf-text-3);
  font-size: var(--hf-font-size-sm);
}

.skill-dialog__markdown {
  color: var(--hf-text-1);
  font-size: var(--hf-font-size-sm);
  line-height: var(--hf-leading-relaxed);
  word-break: break-word;
}

.skill-dialog__markdown :deep(h1),
.skill-dialog__markdown :deep(h2),
.skill-dialog__markdown :deep(h3),
.skill-dialog__markdown :deep(h4) {
  margin: var(--hf-space-4) 0 var(--hf-space-2);
  color: var(--hf-text-1);
  font-weight: var(--hf-font-weight-semibold);
  line-height: var(--hf-leading-tight);
}

.skill-dialog__markdown :deep(h1:first-child),
.skill-dialog__markdown :deep(h2:first-child),
.skill-dialog__markdown :deep(h3:first-child) {
  margin-top: 0;
}

.skill-dialog__markdown :deep(h1) {
  font-size: var(--hf-font-size-lg);
}

.skill-dialog__markdown :deep(h2) {
  font-size: var(--hf-font-size-md);
}

.skill-dialog__markdown :deep(p) {
  margin: 0 0 var(--hf-space-2);
}

.skill-dialog__markdown :deep(ul),
.skill-dialog__markdown :deep(ol) {
  margin: 0 0 var(--hf-space-2);
  padding-left: var(--hf-space-5);
}

.skill-dialog__markdown :deep(code) {
  padding: 1px var(--hf-space-1);
  border-radius: var(--hf-radius-xs);
  background-color: var(--hf-bg-muted);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.skill-dialog__markdown :deep(pre) {
  margin: var(--hf-space-2) 0;
  padding: var(--hf-space-3);
  overflow-x: auto;
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-sm);
  background-color: var(--hf-bg-container);
}

.skill-dialog__markdown :deep(pre code) {
  padding: 0;
  background-color: transparent;
}

.skill-dialog__markdown :deep(blockquote) {
  margin: var(--hf-space-2) 0;
  padding: var(--hf-space-2) var(--hf-space-3);
  border-left: 3px solid var(--hf-primary-300);
  background-color: var(--hf-bg-subtle);
  color: var(--hf-text-2);
}

.skill-dialog__footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--hf-space-4);
}

.skill-dialog__version-hint {
  color: var(--hf-text-3);
  font-size: var(--hf-font-size-xs);
}

.skill-dialog__footer-actions {
  display: flex;
  align-items: center;
  gap: var(--hf-space-2);
}
</style>
