<template>
  <div>
    <PageHeader
      title="安全护栏"
      description="配置 Agent 工具调用权限组、只读锁、白名单与高危参数正则拦截策略，支持无副作用干跑试算"
    >
      <template #actions>
        <el-button type="primary" @click="openCreate">
          <el-icon><Plus /></el-icon>
          新建权限组
        </el-button>
      </template>
    </PageHeader>

    <HifyTable ref="tableRef" :columns="columns" :api="getPermissionGroupList">
      <template #name="{ row }">
        <span class="pg-name">{{ row.name }}</span>
      </template>

      <template #safetyMode="{ row }">
        <span
          class="pg-mode-badge"
          :class="`pg-mode-badge--${SAFETY_MODE_META[row.safety_mode as SafetyMode].tone}`"
        >
          <el-icon v-if="row.safety_mode === 'STRICT_READ_ONLY'" :size="12">
            <Lock />
          </el-icon>
          <span>{{ SAFETY_MODE_META[row.safety_mode as SafetyMode].label }}</span>
        </span>
      </template>

      <template #ruleCount="{ row }">
        <span class="pg-count">{{ row.rule_count }}</span>
      </template>

      <template #description="{ row }">
        <span v-if="row.description" class="pg-desc">{{ row.description }}</span>
        <span v-else class="pg-desc pg-desc--empty">—</span>
      </template>

      <template #updatedAt="{ row }">
        <span class="pg-time">{{ formatDateTime(row.updated_at) }}</span>
      </template>

      <template #actions="{ row }">
        <el-button link type="primary" @click="openEvaluate(row)">试算</el-button>
        <el-button link type="primary" @click="openEdit(row)">编辑</el-button>
        <el-button link type="danger" @click="remove(row)">删除</el-button>
      </template>
    </HifyTable>

    <GuardrailRuleEditorDialog ref="editorRef" @saved="onSaved" />
    <GuardrailEvaluateDialog ref="evaluateRef" />
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { Lock } from '@element-plus/icons-vue'
import PageHeader from '@/components/PageHeader.vue'
import HifyTable, { type HifyTableColumn } from '@/components/HifyTable.vue'
import { BREAKPOINTS } from '@/composables/useBreakpoint'
import { useConfirm } from '@/composables/useConfirm'
import {
  deletePermissionGroup,
  getPermissionGroupList,
  type PermissionGroupItem,
  type SafetyMode,
} from '@/api/guardrail'
import GuardrailRuleEditorDialog from './GuardrailRuleEditorDialog.vue'
import GuardrailEvaluateDialog, { type EvaluateTargetGroup } from './GuardrailEvaluateDialog.vue'

const SAFETY_MODE_META: Record<
  SafetyMode,
  { label: string; tone: 'success' | 'warning' | 'danger' }
> = {
  STRICT_READ_ONLY: { label: '强制只读锁', tone: 'success' },
  APPROVAL_ON_WRITE: { label: '写操作审批', tone: 'warning' },
  PERMISSIVE: { label: '宽松放行', tone: 'danger' },
}

const tableRef = ref<{ refresh: () => void }>()
const editorRef = ref<{ open: (id?: string) => void }>()
const evaluateRef = ref<{ open: (group: EvaluateTargetGroup) => void }>()

const columns: HifyTableColumn[] = [
  { label: '权限组名称', slot: 'name', width: 220 },
  { label: '安全模式', slot: 'safetyMode', width: 150 },
  { label: '规则数', slot: 'ruleCount', width: 84 },
  { label: '描述', slot: 'description' },
  { label: '更新时间', slot: 'updatedAt', width: 156, hideBelow: BREAKPOINTS.md },
  { label: '操作', slot: 'actions', width: 170, align: 'right' },
]

function openCreate(): void {
  editorRef.value?.open()
}

function openEdit(row: PermissionGroupItem): void {
  editorRef.value?.open(row.id)
}

function openEvaluate(row: PermissionGroupItem): void {
  evaluateRef.value?.open({
    id: row.id,
    name: row.name,
    safety_mode: row.safety_mode,
  })
}

function onSaved(): void {
  tableRef.value?.refresh()
}

function remove(row: PermissionGroupItem): void {
  void useConfirm({
    message: `删除权限组「${row.name}」？其下全部护栏规则将一并删除；若正被 Agent 引用将无法删除。`,
    api: () => deletePermissionGroup(row.id),
  }).then((ok) => {
    if (ok) tableRef.value?.refresh()
  })
}

function formatDateTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n: number): string => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(
    d.getHours(),
  )}:${pad(d.getMinutes())}`
}
</script>

<style scoped>
.pg-name {
  color: var(--hf-text-1);
  font-weight: var(--hf-font-weight-medium);
}

.pg-mode-badge {
  display: inline-flex;
  align-items: center;
  gap: var(--hf-space-1);
  padding: 2px var(--hf-space-2);
  border: 1px solid transparent;
  border-radius: var(--hf-radius-xs);
  font-size: var(--hf-font-size-xs);
  font-weight: var(--hf-font-weight-medium);
}

.pg-mode-badge--success {
  border-color: var(--hf-success-border);
  background-color: var(--hf-success-soft);
  color: var(--hf-success-hover);
}

.pg-mode-badge--warning {
  border-color: var(--hf-warning-border);
  background-color: var(--hf-warning-soft);
  color: var(--hf-warning-hover);
}

.pg-mode-badge--danger {
  border-color: var(--hf-danger-border);
  background-color: var(--hf-danger-soft);
  color: var(--hf-danger-hover);
}

.pg-count {
  display: inline-block;
  min-width: 24px;
  text-align: center;
  padding: 1px var(--hf-space-2);
  border-radius: var(--hf-radius-xs);
  background-color: var(--hf-bg-subtle);
  color: var(--hf-text-2);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.pg-desc {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--hf-text-2);
}

.pg-desc--empty {
  color: var(--hf-text-3);
}

.pg-time {
  color: var(--hf-text-3);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}
</style>
