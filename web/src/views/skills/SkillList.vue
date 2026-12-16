<template>
  <div>
    <PageHeader
      title="技能库"
      description="管理渐进披露的 SKILL.md 运维技能资产，供专家 Agent 按需加载执行规范"
    >
      <template #actions>
        <el-button type="primary" @click="openCreate">
          <el-icon><Plus /></el-icon>
          新建技能
        </el-button>
      </template>
    </PageHeader>

    <HifyTable ref="tableRef" :columns="columns" :api="getSkillList">
      <template #name="{ row }">
        <span class="skill-name">{{ row.name }}</span>
      </template>

      <template #description="{ row }">
        <span v-if="row.description" class="skill-desc">{{ row.description }}</span>
        <span v-else class="skill-desc skill-desc--empty">—</span>
      </template>

      <template #version="{ row }">
        <span class="skill-version">v{{ row.version }}</span>
      </template>

      <template #status="{ row }">
        <el-tag :type="row.enabled ? 'success' : 'info'" size="small">
          {{ row.enabled ? '启用' : '停用' }}
        </el-tag>
      </template>

      <template #updatedAt="{ row }">
        <span class="skill-time">{{ formatDateTime(row.updated_at) }}</span>
      </template>

      <template #actions="{ row }">
        <el-button link type="primary" @click="openEdit(row)">编辑</el-button>
        <el-button link type="danger" @click="remove(row)">删除</el-button>
      </template>
    </HifyTable>

    <SkillEditorDialog ref="editorRef" @saved="onSaved" />
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import PageHeader from '@/components/PageHeader.vue'
import HifyTable, { type HifyTableColumn } from '@/components/HifyTable.vue'
import { BREAKPOINTS } from '@/composables/useBreakpoint'
import { useConfirm } from '@/composables/useConfirm'
import { deleteSkill, getSkillList, type SkillSummary } from '@/api/skills'
import SkillEditorDialog from './SkillEditorDialog.vue'

const tableRef = ref<{ refresh: () => void }>()
const editorRef = ref<{ open: (id?: string) => void }>()

const columns: HifyTableColumn[] = [
  { label: '技能名称', slot: 'name', width: 220 },
  { label: '描述', slot: 'description' },
  { label: '版本', slot: 'version', width: 84 },
  { label: '状态', slot: 'status', width: 88 },
  { label: '更新时间', slot: 'updatedAt', width: 156, hideBelow: BREAKPOINTS.md },
  { label: '操作', slot: 'actions', width: 130, align: 'right' },
]

function openCreate(): void {
  editorRef.value?.open()
}

function openEdit(row: SkillSummary): void {
  editorRef.value?.open(row.id)
}

function onSaved(): void {
  tableRef.value?.refresh()
}

function remove(row: SkillSummary): void {
  void useConfirm({
    message: `删除技能「${row.name}」？若该技能正被 Agent 引用将无法删除（可先解绑或改为停用）。`,
    api: () => deleteSkill(row.id),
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
.skill-name {
  display: inline-block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  padding: 2px var(--hf-space-2);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-xs);
  background-color: var(--hf-bg-subtle);
  color: var(--hf-text-1);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
  font-weight: var(--hf-font-weight-medium);
}

.skill-desc {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--hf-text-2);
}

.skill-desc--empty {
  color: var(--hf-text-3);
}

.skill-version {
  display: inline-block;
  padding: 2px var(--hf-space-2);
  border: 1px solid var(--hf-primary-200);
  border-radius: var(--hf-radius-xs);
  background-color: var(--hf-primary-50);
  color: var(--hf-primary-700);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
  font-weight: var(--hf-font-weight-medium);
}

.skill-time {
  color: var(--hf-text-3);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}
</style>
