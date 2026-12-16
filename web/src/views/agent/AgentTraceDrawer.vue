<template>
  <el-drawer
    v-model="visible"
    :title="targetAgent ? `试跑历史与 Trace · ${targetAgent.name}` : '试跑历史与 Trace'"
    size="980px"
    destroy-on-close
    class="trace-drawer"
    @closed="onClosed"
  >
    <div class="trace-drawer__layout">
      <!-- 左侧：游标分页历史试跑列表 -->
      <aside class="trace-drawer__sidebar">
        <div class="trace-drawer__sidebar-head">
          <span class="trace-drawer__section-title">历史记录（{{ traces.length }}）</span>
          <el-button link type="primary" size="small" :loading="listLoading" @click="reloadList">
            刷新
          </el-button>
        </div>

        <div v-loading="listLoading && traces.length === 0" class="trace-drawer__list">
          <button
            v-for="item in traces"
            :key="item.id"
            type="button"
            class="trace-drawer__item"
            :class="{ 'trace-drawer__item--active': selectedTraceId === item.id }"
            @click="selectTrace(item.id)"
          >
            <div class="trace-drawer__item-top">
              <span
                class="trace-drawer__status-dot"
                :class="`trace-drawer__status-dot--${item.status}`"
              />
              <span class="trace-drawer__item-id">#{{ item.id }}</span>
              <span class="trace-drawer__item-meta">
                {{ item.rounds }} 轮 · {{ formatDuration(item.duration_ms) }}
              </span>
            </div>
            <div class="trace-drawer__item-prompt">{{ item.prompt }}</div>
            <div class="trace-drawer__item-time">{{ formatDateTime(item.created_at) }}</div>
          </button>

          <el-empty
            v-if="!listLoading && traces.length === 0"
            description="暂无试跑记录"
            :image-size="60"
          />

          <div v-if="hasMore" class="trace-drawer__more">
            <el-button size="small" :loading="listLoading" @click="loadMore">
              加载更多
            </el-button>
          </div>
        </div>
      </aside>

      <!-- 右侧：Trace 详情与事件瀑布流 -->
      <section v-loading="detailLoading" class="trace-drawer__detail">
        <template v-if="detail">
          <div class="trace-drawer__overview">
            <div class="trace-drawer__overview-head">
              <el-tag :type="detail.status === 'succeeded' ? 'success' : 'danger'" size="small">
                {{ detail.status === 'succeeded' ? '成功' : '失败' }}
              </el-tag>
              <span class="trace-drawer__overview-meta">
                模型：<code>{{ detail.model_name || '—' }}</code>
              </span>
              <span class="trace-drawer__overview-meta">轮次：{{ detail.rounds }}</span>
              <span class="trace-drawer__overview-meta">
                耗时：{{ formatDuration(detail.duration_ms) }}
              </span>
              <span class="trace-drawer__overview-meta">
                Token：{{ totalTokens }}
              </span>
            </div>

            <div class="trace-drawer__block">
              <div class="trace-drawer__block-label">输入问题（Prompt）</div>
              <pre class="trace-drawer__pre">{{ detail.prompt }}</pre>
            </div>

            <div v-if="detail.error_msg" class="trace-drawer__error-box">
              {{ detail.error_msg }}
            </div>

            <div v-if="detail.output" class="trace-drawer__block">
              <div class="trace-drawer__block-label">最终回答</div>
              <div class="trace-drawer__markdown" v-html="renderedOutput" />
            </div>
          </div>

          <div class="trace-drawer__events-section">
            <div class="trace-drawer__section-title">
              执行事件瀑布流（{{ sortedEvents.length }}）
            </div>

            <div v-if="sortedEvents.length > 0" class="trace-drawer__events">
              <div
                v-for="ev in sortedEvents"
                :key="ev.seq"
                class="trace-drawer__event"
                :class="{ 'trace-drawer__event--failed': ev.status === 'failed' || ev.is_error }"
              >
                <button
                  type="button"
                  class="trace-drawer__event-head"
                  @click="toggleEvent(ev.seq)"
                >
                  <span class="trace-drawer__event-seq">#{{ ev.seq }}</span>
                  <span
                    class="trace-drawer__event-badge"
                    :class="`trace-drawer__event-badge--${ev.type}`"
                  >
                    {{ EVENT_LABEL[ev.type] }}
                  </span>
                  <span class="trace-drawer__event-name">
                    {{ ev.type === 'llm_call' ? ev.model || 'LLM' : ev.tool_name || '工具' }}
                  </span>
                  <span class="trace-drawer__event-round">R{{ ev.round }}</span>
                  <span class="trace-drawer__event-dur">
                    {{ formatDuration(ev.duration_ms) }}
                  </span>
                </button>

                <!-- 可点击 evidence_id 徽标 -->
                <div v-if="extractEvidenceIds(ev).length > 0" class="trace-drawer__ev-bar">
                  <span class="trace-drawer__ev-label">证据：</span>
                  <button
                    v-for="evId in extractEvidenceIds(ev)"
                    :key="evId"
                    type="button"
                    class="trace-drawer__ev-chip"
                    @click.stop="openEvidence(evId)"
                  >
                    {{ evId }}
                  </button>
                </div>

                <div v-if="isExpanded(ev.seq)" class="trace-drawer__event-body">
                  <div v-if="ev.token_in || ev.token_out" class="trace-drawer__token-line">
                    输入 Token：{{ ev.token_in ?? 0 }} · 输出 Token：{{ ev.token_out ?? 0 }}
                  </div>
                  <div v-if="ev.args && Object.keys(ev.args).length > 0" class="trace-drawer__sub">
                    <div class="trace-drawer__sub-label">调用参数</div>
                    <pre class="trace-drawer__pre">{{ formatJson(ev.args) }}</pre>
                  </div>
                  <div v-if="ev.output" class="trace-drawer__sub">
                    <div class="trace-drawer__sub-label">输出内容</div>
                    <pre class="trace-drawer__pre">{{ ev.output }}</pre>
                  </div>
                  <div v-if="ev.error" class="trace-drawer__error-box">
                    {{ ev.error }}
                  </div>
                </div>
              </div>
            </div>
            <el-empty v-else description="本次试跑无事件记录" :image-size="56" />
          </div>
        </template>
        <el-empty v-else-if="!detailLoading" description="选择左侧历史记录查看完整 Trace" />
      </section>
    </div>

    <!-- 嵌套侧滑：不可变原始证据详情 -->
    <el-drawer
      v-model="evidenceVisible"
      :title="`原始证据 · ${activeEvidenceId}`"
      size="560px"
      append-to-body
      destroy-on-close
    >
      <div v-loading="evidenceLoading" class="trace-drawer__evidence">
        <template v-if="evidenceDetail">
          <div class="trace-drawer__ev-meta">
            <div><span>来源工具：</span><code>{{ evidenceDetail.source_tool }}</code></div>
            <div><span>来源类型：</span><code>{{ evidenceDetail.source_type }}</code></div>
            <div><span>耗时：</span>{{ formatDuration(evidenceDetail.duration_ms) }}</div>
            <div><span>采集时间：</span>{{ formatDateTime(evidenceDetail.collected_at) }}</div>
            <div class="trace-drawer__ev-sha">
              <span>SHA-256：</span><code>{{ evidenceDetail.raw_sha256 }}</code>
            </div>
          </div>

          <div v-if="evidenceDetail.blocked_reason" class="trace-drawer__error-box">
            护栏拦截原因：{{ evidenceDetail.blocked_reason }}
          </div>

          <div v-if="evidenceDetail.summary" class="trace-drawer__block">
            <div class="trace-drawer__block-label">证据摘要</div>
            <pre class="trace-drawer__pre">{{ evidenceDetail.summary }}</pre>
          </div>

          <div class="trace-drawer__block">
            <div class="trace-drawer__block-label">调用参数</div>
            <pre class="trace-drawer__pre">{{ formatJsonText(evidenceDetail.args_json) }}</pre>
          </div>

          <div class="trace-drawer__block">
            <div class="trace-drawer__block-label">
              原始内容{{ evidenceDetail.raw_truncated ? '（已截断）' : '' }}
            </div>
            <pre class="trace-drawer__pre trace-drawer__pre--tall">{{ evidenceDetail.raw_content || '—' }}</pre>
          </div>
        </template>
        <el-empty v-else-if="!evidenceLoading" description="未查询到证据内容" />
      </div>
    </el-drawer>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  getAgentTestTrace,
  listAgentTestTraces,
  type TestTraceDetail,
  type TestTraceSummary,
  type TraceEvent,
  type TraceEventType,
} from '@/api/agent'
import { getEvidence, type EvidenceDetail } from '@/api/guardrail'
import { mdRender } from '@/utils/markdown'

export interface TraceTargetAgent {
  id: string
  name: string
}

const EVENT_LABEL: Record<TraceEventType, string> = {
  llm_call: 'LLM',
  tool_call: '调用工具',
  tool_result: '工具返回',
}

const EVIDENCE_ID_RE = /\bev_[a-zA-Z0-9_-]+\b/g

const visible = ref(false)
const targetAgent = ref<TraceTargetAgent | null>(null)

const traces = ref<TestTraceSummary[]>([])
const listLoading = ref(false)
const hasMore = ref(false)
const nextCursor = ref('')

const selectedTraceId = ref<string | null>(null)
const detail = ref<TestTraceDetail | null>(null)
const detailLoading = ref(false)
const expandedSeqs = ref<number[]>([])

const evidenceVisible = ref(false)
const activeEvidenceId = ref('')
const evidenceDetail = ref<EvidenceDetail | null>(null)
const evidenceLoading = ref(false)

let listGen = 0
let detailGen = 0
let evidenceGen = 0

const sortedEvents = computed(() =>
  [...(detail.value?.events ?? [])].sort((a, b) => a.seq - b.seq),
)

const totalTokens = computed(() =>
  sortedEvents.value.reduce((acc, ev) => acc + (ev.token_in ?? 0) + (ev.token_out ?? 0), 0),
)

const renderedOutput = computed(() => mdRender(detail.value?.output ?? ''))

function extractEvidenceIds(ev: TraceEvent): string[] {
  const ids = new Set<string>()
  if (ev.evidence_id) ids.add(ev.evidence_id)
  if (ev.output) {
    const matches = ev.output.match(EVIDENCE_ID_RE)
    if (matches) {
      for (const m of matches) ids.add(m)
    }
  }
  return Array.from(ids)
}

function toggleEvent(seq: number): void {
  const idx = expandedSeqs.value.indexOf(seq)
  if (idx >= 0) {
    expandedSeqs.value.splice(idx, 1)
  } else {
    expandedSeqs.value.push(seq)
  }
}

function isExpanded(seq: number): boolean {
  return expandedSeqs.value.includes(seq)
}

async function fetchTraces(reset: boolean, preferTraceId?: string): Promise<void> {
  if (!targetAgent.value) return
  const gen = ++listGen
  const agentId = targetAgent.value.id
  listLoading.value = true
  try {
    const res = await listAgentTestTraces(agentId, {
      limit: 20,
      cursor: reset ? undefined : nextCursor.value || undefined,
    })
    if (gen !== listGen || !visible.value) return
    traces.value = reset ? res.list : [...traces.value, ...res.list]
    hasMore.value = res.hasMore
    nextCursor.value = res.nextCursor ?? ''

    if (reset) {
      const targetId = preferTraceId ?? traces.value[0]?.id ?? null
      if (targetId) {
        void selectTrace(targetId)
      } else {
        selectedTraceId.value = null
        detail.value = null
      }
    }
  } catch {
    // 拦截器已提示
  } finally {
    if (gen === listGen) {
      listLoading.value = false
    }
  }
}

async function selectTrace(traceId: string): Promise<void> {
  if (!targetAgent.value) return
  const gen = ++detailGen
  selectedTraceId.value = traceId
  expandedSeqs.value = []
  detailLoading.value = true
  try {
    const res = await getAgentTestTrace(targetAgent.value.id, traceId)
    if (gen !== detailGen || !visible.value) return
    detail.value = res
  } catch {
    if (gen === detailGen) {
      detail.value = null
    }
  } finally {
    if (gen === detailGen) {
      detailLoading.value = false
    }
  }
}

function reloadList(): void {
  void fetchTraces(true, selectedTraceId.value ?? undefined)
}

function loadMore(): void {
  if (!hasMore.value || listLoading.value) return
  void fetchTraces(false)
}

async function openEvidence(evidenceId: string): Promise<void> {
  const gen = ++evidenceGen
  activeEvidenceId.value = evidenceId
  evidenceDetail.value = null
  evidenceVisible.value = true
  evidenceLoading.value = true
  try {
    const res = await getEvidence(evidenceId)
    if (gen !== evidenceGen || !evidenceVisible.value) return
    evidenceDetail.value = res
  } catch {
    // 拦截器已提示
  } finally {
    if (gen === evidenceGen) {
      evidenceLoading.value = false
    }
  }
}

function open(agent: TraceTargetAgent, initialTraceId?: string): void {
  targetAgent.value = agent
  traces.value = []
  hasMore.value = false
  nextCursor.value = ''
  selectedTraceId.value = null
  detail.value = null
  expandedSeqs.value = []
  visible.value = true
  void fetchTraces(true, initialTraceId)
}

function onClosed(): void {
  listGen++
  detailGen++
  evidenceGen++
  targetAgent.value = null
  traces.value = []
  detail.value = null
  evidenceVisible.value = false
}

function formatDuration(ms: number): string {
  if (ms < 1000) return `${ms}ms`
  return `${(ms / 1000).toFixed(2)}s`
}

function formatDateTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n: number): string => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(
    d.getHours(),
  )}:${pad(d.getMinutes())}`
}

function formatJson(obj: Record<string, unknown>): string {
  return JSON.stringify(obj, null, 2)
}

function formatJsonText(raw: unknown): string {
  if (raw === null || raw === undefined || raw === '') return '{}'
  if (typeof raw === 'string') {
    try {
      return JSON.stringify(JSON.parse(raw), null, 2)
    } catch {
      return raw
    }
  }
  return JSON.stringify(raw, null, 2)
}

defineExpose({ open, openEvidence })
</script>

<style scoped>
.trace-drawer__layout {
  display: grid;
  grid-template-columns: 280px 1fr;
  gap: var(--hf-space-4);
  height: calc(100vh - 110px);
  min-height: 480px;
}

.trace-drawer__sidebar {
  display: flex;
  flex-direction: column;
  border-right: 1px solid var(--hf-border-2);
  padding-right: var(--hf-space-3);
  overflow: hidden;
}

.trace-drawer__sidebar-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: var(--hf-space-2);
}

.trace-drawer__section-title {
  color: var(--hf-text-1);
  font-size: var(--hf-font-size-sm);
  font-weight: var(--hf-font-weight-semibold);
}

.trace-drawer__list {
  flex: 1;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: var(--hf-space-2);
}

.trace-drawer__item {
  width: 100%;
  text-align: left;
  padding: var(--hf-space-2) var(--hf-space-3);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-sm);
  background-color: var(--hf-bg-container);
  cursor: pointer;
  transition:
    border-color var(--hf-duration-fast) var(--hf-ease-in-out),
    background-color var(--hf-duration-fast) var(--hf-ease-in-out);
}

.trace-drawer__item:hover {
  border-color: var(--hf-border-3);
  background-color: var(--hf-bg-subtle);
}

.trace-drawer__item--active {
  border-color: var(--hf-primary-400);
  background-color: var(--hf-primary-50);
}

.trace-drawer__item-top {
  display: flex;
  align-items: center;
  gap: var(--hf-space-2);
  margin-bottom: var(--hf-space-1);
}

.trace-drawer__status-dot {
  width: 8px;
  height: 8px;
  border-radius: var(--hf-radius-full);
  flex-shrink: 0;
}

.trace-drawer__status-dot--succeeded {
  background-color: var(--hf-success);
}

.trace-drawer__status-dot--failed {
  background-color: var(--hf-danger);
}

.trace-drawer__item-id {
  color: var(--hf-text-1);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
  font-weight: var(--hf-font-weight-semibold);
}

.trace-drawer__item-meta {
  margin-left: auto;
  color: var(--hf-text-3);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.trace-drawer__item-prompt {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--hf-text-2);
  font-size: var(--hf-font-size-xs);
  margin-bottom: var(--hf-space-1);
}

.trace-drawer__item-time {
  color: var(--hf-text-3);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.trace-drawer__more {
  display: flex;
  justify-content: center;
  padding: var(--hf-space-2) 0;
}

.trace-drawer__detail {
  overflow-y: auto;
  padding-right: var(--hf-space-1);
  display: flex;
  flex-direction: column;
  gap: var(--hf-space-4);
}

.trace-drawer__overview {
  display: flex;
  flex-direction: column;
  gap: var(--hf-space-3);
  padding: var(--hf-space-3) var(--hf-space-4);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-md);
  background-color: var(--hf-bg-page);
}

.trace-drawer__overview-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--hf-space-3);
}

.trace-drawer__overview-meta {
  color: var(--hf-text-2);
  font-size: var(--hf-font-size-xs);
}

.trace-drawer__overview-meta code {
  font-family: var(--hf-font-mono);
  color: var(--hf-text-1);
}

.trace-drawer__block {
  display: flex;
  flex-direction: column;
  gap: var(--hf-space-1);
}

.trace-drawer__block-label {
  color: var(--hf-text-3);
  font-size: var(--hf-font-size-xs);
  font-weight: var(--hf-font-weight-medium);
}

.trace-drawer__pre {
  margin: 0;
  padding: var(--hf-space-2) var(--hf-space-3);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-sm);
  background-color: var(--hf-bg-container);
  color: var(--hf-text-1);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
  line-height: var(--hf-leading-relaxed);
  max-height: 220px;
  overflow: auto;
  white-space: pre-wrap;
  word-break: break-word;
}

.trace-drawer__pre--tall {
  max-height: 360px;
}

.trace-drawer__markdown {
  padding: var(--hf-space-3);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-sm);
  background-color: var(--hf-bg-container);
  color: var(--hf-text-1);
  font-size: var(--hf-font-size-sm);
  line-height: var(--hf-leading-relaxed);
  word-break: break-word;
}

.trace-drawer__error-box {
  padding: var(--hf-space-2) var(--hf-space-3);
  border: 1px solid var(--hf-danger-border);
  border-radius: var(--hf-radius-sm);
  background-color: var(--hf-danger-soft);
  color: var(--hf-danger-hover);
  font-size: var(--hf-font-size-xs);
  word-break: break-word;
}

.trace-drawer__events-section {
  display: flex;
  flex-direction: column;
  gap: var(--hf-space-2);
}

.trace-drawer__events {
  display: flex;
  flex-direction: column;
  gap: var(--hf-space-2);
}

.trace-drawer__event {
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-sm);
  background-color: var(--hf-bg-container);
  overflow: hidden;
}

.trace-drawer__event--failed {
  border-color: var(--hf-danger-border);
}

.trace-drawer__event-head {
  display: flex;
  align-items: center;
  gap: var(--hf-space-2);
  width: 100%;
  padding: var(--hf-space-2) var(--hf-space-3);
  border: none;
  background-color: var(--hf-bg-subtle);
  cursor: pointer;
  text-align: left;
}

.trace-drawer__event-seq {
  color: var(--hf-text-3);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.trace-drawer__event-badge {
  padding: 1px var(--hf-space-2);
  border-radius: var(--hf-radius-xs);
  font-size: var(--hf-font-size-xs);
  font-weight: var(--hf-font-weight-medium);
}

.trace-drawer__event-badge--llm_call {
  background-color: var(--hf-primary-50);
  color: var(--hf-primary-700);
}

.trace-drawer__event-badge--tool_call {
  background-color: var(--hf-accent-50);
  color: var(--hf-accent-700);
}

.trace-drawer__event-badge--tool_result {
  background-color: var(--hf-success-soft);
  color: var(--hf-success-hover);
}

.trace-drawer__event-name {
  color: var(--hf-text-1);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
  font-weight: var(--hf-font-weight-medium);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.trace-drawer__event-round {
  margin-left: auto;
  color: var(--hf-text-3);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.trace-drawer__event-dur {
  color: var(--hf-text-2);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.trace-drawer__ev-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--hf-space-1);
  padding: var(--hf-space-1) var(--hf-space-3);
  border-top: 1px solid var(--hf-border-2);
  background-color: var(--hf-bg-page);
}

.trace-drawer__ev-label {
  color: var(--hf-text-3);
  font-size: var(--hf-font-size-xs);
}

.trace-drawer__ev-chip {
  padding: 1px var(--hf-space-2);
  border: 1px solid var(--hf-primary-200);
  border-radius: var(--hf-radius-xs);
  background-color: var(--hf-primary-50);
  color: var(--hf-primary-700);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
  cursor: pointer;
}

.trace-drawer__ev-chip:hover {
  background-color: var(--hf-primary-100);
}

.trace-drawer__event-body {
  display: flex;
  flex-direction: column;
  gap: var(--hf-space-2);
  padding: var(--hf-space-3);
  border-top: 1px solid var(--hf-border-2);
}

.trace-drawer__token-line {
  color: var(--hf-text-3);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.trace-drawer__sub {
  display: flex;
  flex-direction: column;
  gap: var(--hf-space-1);
}

.trace-drawer__sub-label {
  color: var(--hf-text-2);
  font-size: var(--hf-font-size-xs);
}

.trace-drawer__evidence {
  display: flex;
  flex-direction: column;
  gap: var(--hf-space-3);
}

.trace-drawer__ev-meta {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: var(--hf-space-2);
  padding: var(--hf-space-3);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-sm);
  background-color: var(--hf-bg-subtle);
  font-size: var(--hf-font-size-xs);
  color: var(--hf-text-2);
}

.trace-drawer__ev-meta code {
  font-family: var(--hf-font-mono);
  color: var(--hf-text-1);
}

.trace-drawer__ev-sha {
  grid-column: 1 / -1;
  word-break: break-all;
}
</style>
