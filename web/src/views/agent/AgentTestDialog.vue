<template>
  <el-dialog
    v-model="visible"
    :title="targetAgent ? `单专家独立试跑台 · ${targetAgent.name}` : '单专家独立试跑台'"
    width="860px"
    :close-on-click-modal="false"
    destroy-on-close
    class="test-dialog"
    @closed="onClosed"
  >
    <div class="test-dialog__body">
      <div class="test-dialog__notice">
        <span>隔离单专家试跑：直接调用该专家绑定的模型、MCP 工具、Skill、Task 工作流与护栏，不影响任何会话历史。</span>
        <el-button
          v-if="targetAgent"
          link
          type="primary"
          size="small"
          @click="emitOpenHistory"
        >
          查看历史试跑
        </el-button>
      </div>

      <div class="test-dialog__presets">
        <span class="test-dialog__presets-label">快捷排障示例：</span>
        <el-button size="small" :disabled="running" @click="fillSampleBgp">
          查 PE-01 上 BGP 邻居为何 Idle
        </el-button>
        <el-button size="small" :disabled="running" @click="fillSampleInterface">
          排查核心交换机端口丢包与光功率异常
        </el-button>
      </div>

      <el-input
        v-model="prompt"
        type="textarea"
        :rows="4"
        :maxlength="AGENT_MAX_TEST_PROMPT"
        show-word-limit
        :disabled="running"
        placeholder="输入排障问题或指令，点击「开始试跑」验证该专家的推理与工具调用链"
      />

      <div class="test-dialog__run-bar">
        <span class="test-dialog__run-hint">
          {{ running ? '专家正在执行 ReAct 推理与工具调用，请稍候…' : '支持多轮 ReAct 工具调用（超时上限 5 分钟）' }}
        </span>
        <el-button
          type="primary"
          :loading="running"
          :disabled="prompt.trim().length === 0"
          @click="runTest"
        >
          开始试跑
        </el-button>
      </div>

      <!-- 试跑结果与按 seq 排序的事件瀑布流 -->
      <div v-if="result" class="test-dialog__result">
        <div class="test-dialog__metrics">
          <el-tag :type="result.status === 'succeeded' ? 'success' : 'danger'" size="small">
            {{ result.status === 'succeeded' ? '试跑成功' : '试跑失败' }}
          </el-tag>
          <span class="test-dialog__metric">
            模型：<code>{{ result.model_name || '—' }}</code>
          </span>
          <span class="test-dialog__metric">轮次：{{ result.rounds }}</span>
          <span class="test-dialog__metric">耗时：{{ formatDuration(result.duration_ms) }}</span>
          <span class="test-dialog__metric">Token：{{ totalTokens }}</span>
          <el-button
            v-if="result.trace_id"
            link
            type="primary"
            size="small"
            class="test-dialog__open-trace"
            @click="emitOpenTrace(result.trace_id)"
          >
            在 Trace 抽屉中打开 #{{ result.trace_id }}
          </el-button>
        </div>

        <div v-if="result.error_msg" class="test-dialog__error">
          {{ result.error_msg }}
        </div>

        <div v-if="result.output" class="test-dialog__answer-wrap">
          <div class="test-dialog__block-title">最终回答</div>
          <div class="test-dialog__markdown" v-html="renderedOutput" />
        </div>

        <div class="test-dialog__events-wrap">
          <div class="test-dialog__block-title">
            执行轨迹瀑布流（{{ sortedEvents.length }} 步）
          </div>
          <div v-if="sortedEvents.length > 0" class="test-dialog__events">
            <div
              v-for="ev in sortedEvents"
              :key="ev.seq"
              class="test-dialog__event"
              :class="{ 'test-dialog__event--failed': ev.status === 'failed' || ev.is_error }"
            >
              <button
                type="button"
                class="test-dialog__event-head"
                @click="toggleEvent(ev.seq)"
              >
                <span class="test-dialog__event-seq">#{{ ev.seq }}</span>
                <span
                  class="test-dialog__event-badge"
                  :class="`test-dialog__event-badge--${ev.type}`"
                >
                  {{ EVENT_LABEL[ev.type] }}
                </span>
                <span class="test-dialog__event-name">
                  {{ ev.type === 'llm_call' ? ev.model || 'LLM' : ev.tool_name || '工具' }}
                </span>
                <span class="test-dialog__event-round">R{{ ev.round }}</span>
                <span class="test-dialog__event-dur">{{ formatDuration(ev.duration_ms) }}</span>
              </button>

              <div v-if="extractEvidenceIds(ev).length > 0" class="test-dialog__ev-bar">
                <span class="test-dialog__ev-label">证据：</span>
                <button
                  v-for="evId in extractEvidenceIds(ev)"
                  :key="evId"
                  type="button"
                  class="test-dialog__ev-chip"
                  @click.stop="emit('open-evidence', evId)"
                >
                  {{ evId }}
                </button>
              </div>

              <div v-if="isExpanded(ev.seq)" class="test-dialog__event-body">
                <div v-if="ev.token_in || ev.token_out" class="test-dialog__token-line">
                  输入 Token：{{ ev.token_in ?? 0 }} · 输出 Token：{{ ev.token_out ?? 0 }}
                </div>
                <div v-if="ev.args && Object.keys(ev.args).length > 0" class="test-dialog__sub">
                  <div class="test-dialog__sub-label">调用参数</div>
                  <pre class="test-dialog__pre">{{ JSON.stringify(ev.args, null, 2) }}</pre>
                </div>
                <div v-if="ev.output" class="test-dialog__sub">
                  <div class="test-dialog__sub-label">输出内容</div>
                  <pre class="test-dialog__pre">{{ ev.output }}</pre>
                </div>
                <div v-if="ev.error" class="test-dialog__error">
                  {{ ev.error }}
                </div>
              </div>
            </div>
          </div>
          <div v-else class="test-dialog__empty-events">本次试跑无事件记录</div>
        </div>
      </div>
    </div>

    <template #footer>
      <el-button @click="visible = false">关闭</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  AGENT_MAX_TEST_PROMPT,
  testAgent,
  type TestAgentResult,
  type TraceEvent,
  type TraceEventType,
} from '@/api/agent'
import { mdRender } from '@/utils/markdown'
import { notifySuccess } from '@/utils/notify'

export interface TestTargetAgent {
  id: string
  name: string
}

const emit = defineEmits<{
  'open-trace': [agent: TestTargetAgent, traceId?: string]
  'open-evidence': [evidenceId: string]
}>()

const EVENT_LABEL: Record<TraceEventType, string> = {
  llm_call: 'LLM',
  tool_call: '调用工具',
  tool_result: '工具返回',
}

const EVIDENCE_ID_RE = /\bev_[a-zA-Z0-9_-]+\b/g

const visible = ref(false)
const targetAgent = ref<TestTargetAgent | null>(null)
const prompt = ref('')
const running = ref(false)
const result = ref<TestAgentResult | null>(null)
const expandedSeqs = ref<number[]>([])

let runGen = 0

const sortedEvents = computed(() =>
  [...(result.value?.events ?? [])].sort((a, b) => a.seq - b.seq),
)

const totalTokens = computed(() =>
  sortedEvents.value.reduce((acc, ev) => acc + (ev.token_in ?? 0) + (ev.token_out ?? 0), 0),
)

const renderedOutput = computed(() => mdRender(result.value?.output ?? ''))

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

function fillSampleBgp(): void {
  prompt.value = '查 PE-01 上 BGP 邻居为何处于 Idle 状态，给出排查步骤与只读证据。'
}

function fillSampleInterface(): void {
  prompt.value = '排查核心交换机上行接口丢包与光模块光功率是否异常，严禁执行任何写配置命令。'
}

async function runTest(): Promise<void> {
  if (!targetAgent.value || running.value) return
  const text = prompt.value.trim()
  if (!text) return

  const gen = ++runGen
  const agent = targetAgent.value
  running.value = true
  result.value = null
  expandedSeqs.value = []

  try {
    const res = await testAgent(agent.id, text)
    if (gen !== runGen || !visible.value) return
    result.value = res
    if (res.status === 'succeeded') {
      notifySuccess(`试跑完成 · ${res.rounds} 轮 · ${formatDuration(res.duration_ms)}`)
    }
  } catch {
    // 统一拦截器已提示
  } finally {
    if (gen === runGen) {
      running.value = false
    }
  }
}

function emitOpenHistory(): void {
  if (!targetAgent.value) return
  emit('open-trace', targetAgent.value)
}

function emitOpenTrace(traceId: string): void {
  if (!targetAgent.value) return
  emit('open-trace', targetAgent.value, traceId)
}

function open(agent: TestTargetAgent): void {
  runGen++
  targetAgent.value = agent
  prompt.value = ''
  running.value = false
  result.value = null
  expandedSeqs.value = []
  visible.value = true
}

function onClosed(): void {
  runGen++
  running.value = false
  targetAgent.value = null
  result.value = null
  expandedSeqs.value = []
}

function formatDuration(ms: number): string {
  if (ms < 1000) return `${ms}ms`
  return `${(ms / 1000).toFixed(2)}s`
}

defineExpose({ open })
</script>

<style scoped>
.test-dialog__body {
  display: flex;
  flex-direction: column;
  gap: var(--hf-space-3);
}

.test-dialog__notice {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--hf-space-3);
  padding: var(--hf-space-2) var(--hf-space-3);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-sm);
  background-color: var(--hf-bg-subtle);
  color: var(--hf-text-2);
  font-size: var(--hf-font-size-xs);
}

.test-dialog__presets {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--hf-space-2);
}

.test-dialog__presets-label {
  color: var(--hf-text-3);
  font-size: var(--hf-font-size-xs);
}

.test-dialog__run-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--hf-space-3);
}

.test-dialog__run-hint {
  color: var(--hf-text-3);
  font-size: var(--hf-font-size-xs);
}

.test-dialog__result {
  display: flex;
  flex-direction: column;
  gap: var(--hf-space-3);
  padding: var(--hf-space-4);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-md);
  background-color: var(--hf-bg-page);
}

.test-dialog__metrics {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--hf-space-3);
}

.test-dialog__metric {
  color: var(--hf-text-2);
  font-size: var(--hf-font-size-xs);
}

.test-dialog__metric code {
  font-family: var(--hf-font-mono);
  color: var(--hf-text-1);
}

.test-dialog__open-trace {
  margin-left: auto;
}

.test-dialog__error {
  padding: var(--hf-space-2) var(--hf-space-3);
  border: 1px solid var(--hf-danger-border);
  border-radius: var(--hf-radius-sm);
  background-color: var(--hf-danger-soft);
  color: var(--hf-danger-hover);
  font-size: var(--hf-font-size-xs);
  word-break: break-word;
}

.test-dialog__block-title {
  margin-bottom: var(--hf-space-1);
  color: var(--hf-text-2);
  font-size: var(--hf-font-size-xs);
  font-weight: var(--hf-font-weight-semibold);
}

.test-dialog__markdown {
  max-height: 260px;
  overflow-y: auto;
  padding: var(--hf-space-3);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-sm);
  background-color: var(--hf-bg-container);
  color: var(--hf-text-1);
  font-size: var(--hf-font-size-sm);
  line-height: var(--hf-leading-relaxed);
  word-break: break-word;
}

.test-dialog__events {
  display: flex;
  flex-direction: column;
  gap: var(--hf-space-2);
  max-height: 280px;
  overflow-y: auto;
}

.test-dialog__event {
  flex-shrink: 0;
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-sm);
  background-color: var(--hf-bg-container);
  overflow: hidden;
}

.test-dialog__event--failed {
  border-color: var(--hf-danger-border);
}

.test-dialog__event-head {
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

.test-dialog__event-seq {
  color: var(--hf-text-3);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.test-dialog__event-badge {
  padding: 1px var(--hf-space-2);
  border-radius: var(--hf-radius-xs);
  font-size: var(--hf-font-size-xs);
  font-weight: var(--hf-font-weight-medium);
}

.test-dialog__event-badge--llm_call {
  background-color: var(--hf-primary-50);
  color: var(--hf-primary-700);
}

.test-dialog__event-badge--tool_call {
  background-color: var(--hf-accent-50);
  color: var(--hf-accent-700);
}

.test-dialog__event-badge--tool_result {
  background-color: var(--hf-success-soft);
  color: var(--hf-success-hover);
}

.test-dialog__event-name {
  color: var(--hf-text-1);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
  font-weight: var(--hf-font-weight-medium);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.test-dialog__event-round {
  margin-left: auto;
  color: var(--hf-text-3);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.test-dialog__event-dur {
  color: var(--hf-text-2);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.test-dialog__ev-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--hf-space-1);
  padding: var(--hf-space-1) var(--hf-space-3);
  border-top: 1px solid var(--hf-border-2);
  background-color: var(--hf-bg-page);
}

.test-dialog__ev-label {
  color: var(--hf-text-3);
  font-size: var(--hf-font-size-xs);
}

.test-dialog__ev-chip {
  padding: 1px var(--hf-space-2);
  border: 1px solid var(--hf-primary-200);
  border-radius: var(--hf-radius-xs);
  background-color: var(--hf-primary-50);
  color: var(--hf-primary-700);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
  cursor: pointer;
}

.test-dialog__ev-chip:hover {
  background-color: var(--hf-primary-100);
}

.test-dialog__event-body {
  display: flex;
  flex-direction: column;
  gap: var(--hf-space-2);
  padding: var(--hf-space-3);
  border-top: 1px solid var(--hf-border-2);
}

.test-dialog__token-line {
  color: var(--hf-text-3);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
}

.test-dialog__sub {
  display: flex;
  flex-direction: column;
  gap: var(--hf-space-1);
}

.test-dialog__sub-label {
  color: var(--hf-text-2);
  font-size: var(--hf-font-size-xs);
}

.test-dialog__pre {
  margin: 0;
  padding: var(--hf-space-2) var(--hf-space-3);
  border: 1px solid var(--hf-border-1);
  border-radius: var(--hf-radius-sm);
  background-color: var(--hf-bg-page);
  color: var(--hf-text-1);
  font-family: var(--hf-font-mono);
  font-size: var(--hf-font-size-xs);
  line-height: var(--hf-leading-relaxed);
  max-height: 200px;
  overflow: auto;
  white-space: pre-wrap;
  word-break: break-word;
}

.test-dialog__empty-events {
  color: var(--hf-text-3);
  font-size: var(--hf-font-size-xs);
}
</style>
