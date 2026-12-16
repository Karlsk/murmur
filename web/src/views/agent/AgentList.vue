<template>
  <div>
    <PageHeader
      title="专家 Agent 库"
      description="统一管理总控、领域专家、评审与边端代理：配置模型、MCP 工具、Skill、Task 工作流与安全护栏，并支持单专家隔离试跑"
    >
      <template #actions>
        <el-button type="primary" @click="openCreate">
          <el-icon><Plus /></el-icon>
          创建专家
        </el-button>
      </template>
    </PageHeader>

    <el-tabs v-model="activeRole" class="agent-role-tabs">
      <el-tab-pane
        v-for="tab in ROLE_TABS"
        :key="tab.value"
        :label="tab.label"
        :name="tab.value"
      />
    </el-tabs>

    <HifyTable
      :key="activeRole"
      ref="tableRef"
      :columns="columns"
      :api="fetchAgentList"
    >
      <template #name="{ row }">
        <div class="agent-name-cell">
          <span class="agent-name">{{ row.name }}</span>
          <span v-if="row.when_to_use || row.description" class="agent-sub">
            {{ row.when_to_use || row.description }}
          </span>
        </div>
      </template>

      <template #role="{ row }">
        <span
          class="agent-role-badge"
          :class="`agent-role-badge--${row.role}`"
        >
          {{ ROLE_LABEL[row.role as AgentRole] || row.role }}
        </span>
      </template>

      <template #modelName="{ row }">
        <span :class="{ 'model-dangling': !row.model_name }">
          {{ row.model_name || `#${row.model_id}` }}
        </span>
      </template>

      <template #capabilities="{ row }">
        <div class="agent-caps">
          <span v-if="row.mcp_server_count > 0" class="agent-cap-chip">
            MCP {{ row.mcp_server_count }}
          </span>
          <span v-if="row.tool_count > 0" class="agent-cap-chip">
            工具 {{ row.tool_count }}
          </span>
          <span v-if="row.skill_count > 0" class="agent-cap-chip">
            Skill {{ row.skill_count }}
          </span>
          <span v-if="row.kb_count > 0" class="agent-cap-chip">
            KB {{ row.kb_count }}
          </span>
          <span
            v-if="
              row.mcp_server_count === 0 &&
              row.tool_count === 0 &&
              row.skill_count === 0 &&
              row.kb_count === 0
            "
            class="agent-cap-empty"
          >
            纯对话
          </span>
        </div>
      </template>

      <template #guardrail="{ row }">
        <template v-if="row.permission_group_id">
          <span
            class="agent-pg-badge"
            :class="`agent-pg-badge--${guardrailTone(row.permission_group_id)}`"
          >
            {{ guardrailLabel(row.permission_group_id) }}
          </span>
        </template>
        <span v-else class="agent-cap-empty">未绑定</span>
      </template>

      <template #enabled="{ row }">
        <el-tag :type="row.enabled ? 'success' : 'info'" size="small">
          {{ row.enabled ? '启用' : '停用' }}
        </el-tag>
      </template>

      <template #createdAt="{ row }">
        <span class="agent-time">{{ formatDateTime(row.created_at) }}</span>
      </template>

      <template #actions="{ row }">
        <el-button link type="primary" @click="openTest(row)">试跑</el-button>
        <el-button link type="primary" @click="openHistory(row)">历史</el-button>
        <el-button link type="primary" @click="openEdit(row)">编辑</el-button>
        <el-button link type="danger" @click="remove(row)">删除</el-button>
      </template>
    </HifyTable>

    <AgentFormDrawer ref="drawerRef" @saved="onSaved" />
    <AgentTestDialog
      ref="testRef"
      @open-trace="onOpenTrace"
      @open-evidence="onOpenEvidence"
    />
    <AgentTraceDrawer ref="traceRef" />
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import PageHeader from '@/components/PageHeader.vue'
import HifyTable, { type HifyTableColumn } from '@/components/HifyTable.vue'
import { BREAKPOINTS } from '@/composables/useBreakpoint'
import { useConfirm } from '@/composables/useConfirm'
import type { PageQuery } from '@/types'
import {
  deleteAgent,
  getAgentList,
  type AgentItem,
  type AgentRole,
} from '@/api/agent'
import { getPermissionGroupList, type PermissionGroupItem, type SafetyMode } from '@/api/guardrail'
import AgentFormDrawer from './AgentFormDrawer.vue'
import AgentTestDialog, { type TestTargetAgent } from './AgentTestDialog.vue'
import AgentTraceDrawer, { type TraceTargetAgent } from './AgentTraceDrawer.vue'

type RoleTabValue = 'all' | AgentRole

const ROLE_TABS: Array<{ value: RoleTabValue; label: string }> = [
  { value: 'all', label: '全部专家' },
  { value: 'coordinator', label: '主控 Coordinator' },
  { value: 'specialist', label: '领域专家 Specialist' },
  { value: 'reviewer', label: '评审 Reviewer' },
  { value: 'edge_device', label: '边端设备 Edge' },
]

const ROLE_LABEL: Record<AgentRole, string> = {
  coordinator: '主控',
  specialist: '领域专家',
  reviewer: '评审',
  edge_device: '边端设备',
}

const SAFETY_TONE: Record<SafetyMode, 'success' | 'warning' | 'danger'> = {
  STRICT_READ_ONLY: 'success',
  APPROVAL_ON_WRITE: 'warning',
  PERMISSIVE: 'danger',
}

const activeRole = ref<RoleTabValue>('all')
const tableRef = ref<{ refresh: () => void }>()
const drawerRef = ref<{ open: (id?: string) => void }>()
const testRef = ref<{ open: (agent: TestTargetAgent) => void }>()
const traceRef = ref<{
  open: (agent: TraceTargetAgent, initialTraceId?: string) => void
  openEvidence: (evidenceId: string) => void
}>()

const pgMap = ref<Record<string, PermissionGroupItem>>({})

const columns: HifyTableColumn[] = [
  { label: '专家名称', slot: 'name' },
  { label: '角色', slot: 'role', width: 100 },
  { label: '关联模型', slot: 'modelName', width: 160 },
  { label: '能力授权', slot: 'capabilities', width: 220 },
  { label: '安全护栏', slot: 'guardrail', width: 150 },
  { label: '状态', slot: 'enabled', width: 76 },
  { label: '创建时间', slot: 'createdAt', width: 146, hideBelow: BREAKPOINTS.md },
  { label: '操作', slot: 'actions', width: 204, align: 'right' },
]

function fetchAgentList(params: PageQuery) {
  return getAgentList({
    ...params,
    role: activeRole.value === 'all' ? undefined : activeRole.value,
  })
}

async function loadPermissionGroups(): Promise<void> {
  try {
    const page = await getPermissionGroupList({ page: 1, page_size: 100 })
    const map: Record<string, PermissionGroupItem> = {}
    for (const item of page.list) {
      map[item.id] = item
    }
    pgMap.value = map
  } catch {
    // 列表主数据不受影响
  }
}

function guardrailLabel(pgId: string): string {
  return pgMap.value[pgId]?.name ?? `权限组 #${pgId}`
}

function guardrailTone(pgId: string): 'success' | 'warning' | 'danger' | 'neutral' {
  const mode = pgMap.value[pgId]?.safety_mode
  return mode ? SAFETY_TONE[mode] : 'neutral'
}

function openCreate(): void {
  drawerRef.value?.open()
}

function openEdit(row: AgentItem): void {
  drawerRef.value?.open(row.id)
}

function openTest(row: AgentItem): void {
  testRef.value?.open({ id: row.id, name: row.name })
}

function openHistory(row: AgentItem): void {
  traceRef.value?.open({ id: row.id, name: row.name })
}

function onOpenTrace(agent: TestTargetAgent, traceId?: string): void {
  traceRef.value?.open(agent, traceId)
}

function onOpenEvidence(evidenceId: string): void {
  traceRef.value?.openEvidence(evidenceId)
}

function onSaved(): void {
  void loadPermissionGroups()
  tableRef.value?.refresh()
}

function remove(row: AgentItem): void {
  void useConfirm({
    message: `删除专家「${row.name}」？将永久删除其配置与能力绑定；有历史会话时无法删除（可先删会话或改为停用）。`,
    api: () => deleteAgent(row.id),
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

onMounted(() => {
  void loadPermissionGroups()
})
</script>

<style scoped>
.agent-role-tabs {
  margin-bottom: var(--hf-space-3);
}

.agent-role-tabs :deep(.el-tabs__header) {
  margin-bottom: 0;
}

.agent-name-cell {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.agent-name {
  color: var(--hf-text-1);
  font-weight: var(--hf-font-weight-medium);
}

.agent-sub {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--hf-text-3);
  font-size: var(--hf-font-size-xs);
}

.agent-role-badge {
  display: inline-block;
  padding: 2px var(--hf-space-2);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-xs);
  font-size: var(--hf-font-size-xs);
  font-weight: var(--hf-font-weight-medium);
}

.agent-role-badge--coordinator {
  border-color: var(--hf-primary-200);
  background-color: var(--hf-primary-50);
  color: var(--hf-primary-700);
}

.agent-role-badge--specialist {
  border-color: var(--hf-accent-200);
  background-color: var(--hf-accent-50);
  color: var(--hf-accent-700);
}

.agent-role-badge--reviewer {
  border-color: var(--hf-warning-border);
  background-color: var(--hf-warning-soft);
  color: var(--hf-warning-hover);
}

.agent-role-badge--edge_device {
  border-color: var(--hf-info-border);
  background-color: var(--hf-info-soft);
  color: var(--hf-info-hover);
}

.model-dangling {
  color: var(--hf-text-3);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.agent-caps {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--hf-space-1);
}

.agent-cap-chip {
  padding: 1px var(--hf-space-2);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-xs);
  background-color: var(--hf-bg-subtle);
  color: var(--hf-text-2);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.agent-cap-empty {
  color: var(--hf-text-3);
  font-size: var(--hf-font-size-xs);
}

.agent-pg-badge {
  display: inline-block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  padding: 2px var(--hf-space-2);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-xs);
  font-size: var(--hf-font-size-xs);
  font-weight: var(--hf-font-weight-medium);
}

.agent-pg-badge--success {
  border-color: var(--hf-success-border);
  background-color: var(--hf-success-soft);
  color: var(--hf-success-hover);
}

.agent-pg-badge--warning {
  border-color: var(--hf-warning-border);
  background-color: var(--hf-warning-soft);
  color: var(--hf-warning-hover);
}

.agent-pg-badge--danger {
  border-color: var(--hf-danger-border);
  background-color: var(--hf-danger-soft);
  color: var(--hf-danger-hover);
}

.agent-pg-badge--neutral {
  border-color: var(--hf-border-1);
  background-color: var(--hf-bg-subtle);
  color: var(--hf-text-2);
}

.agent-time {
  color: var(--hf-text-3);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}
</style>
