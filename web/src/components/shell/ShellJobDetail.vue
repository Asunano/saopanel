<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { describeApiError } from '../../errors'
import {
  getInstallTask,
  getInstallTaskLogs,
  getNodeJob,
  getNodeJobLogs,
  type JobLogLine,
  type JobLogPage,
} from '../../api/tasks'
import { UiAlert, UiButton, UiProgress, UiSpin, UiTag, statusColor } from '../ui'
import {
  formatJobLogTime,
  formatJobTime,
  jobExitCodeText,
  jobLogLevelClass,
  jobOriginText,
  jobVersionText,
  mergeInstallTask,
  mergeNodeJob,
} from './jobDetailModel'
import {
  isRunningJob,
  jobKindLabel,
  jobPagePath,
  jobStatusLabel,
  jobStatusTone,
  type ShellJob,
} from './notificationModel'

const props = defineProps<{ job: ShellJob }>()
const emit = defineEmits<{ back: []; changed: [] }>()
const router = useRouter()

const DETAIL_POLL_MS = 1500

const current = ref<ShellJob>({ ...props.job })
const logPage = ref<JobLogPage>({ items: [] })
const loading = ref(true)
const refreshing = ref(false)
const error = ref('')
const autoScroll = ref(true)
const logBox = ref<HTMLElement | null>(null)
let loaded = false
let activeSeq = 0
let timer: ReturnType<typeof setInterval> | undefined

const logs = computed<JobLogLine[]>(() => logPage.value.items ?? [])
const isFailed = computed(
  () => current.value.status === 'failed' || current.value.status === 'timeout',
)
const title = computed(() => {
  const job = current.value
  return `${jobKindLabel(job.kind)} · ${job.target || job.from_version || job.id}`
})
const originText = computed(() => jobOriginText(current.value))
const versionText = computed(() => jobVersionText(current.value))
const progressText = computed(() => `${current.value.progress ?? 0}%`)
const percent = computed(() => Math.min(1, Math.max(0, (current.value.progress ?? 0) / 100)))
const exitCodeText = computed(() => jobExitCodeText(current.value))

async function fetchDetail(job: ShellJob): Promise<ShellJob> {
  if (job.origin === 'panel') return mergeInstallTask(await getInstallTask(job.id), job)
  return mergeNodeJob(await getNodeJob(job.id), job)
}

function fetchLogs(job: ShellJob): Promise<JobLogPage> {
  return job.origin === 'panel'
    ? getInstallTaskLogs(job.id, 1000)
    : getNodeJobLogs(job.id, 1000)
}

function stopTimer(): void {
  if (timer !== undefined) {
    clearInterval(timer)
    timer = undefined
  }
}

function syncTimer(): void {
  stopTimer()
  if (!document.hidden && isRunningJob(current.value)) {
    timer = setInterval(() => void load(), DETAIL_POLL_MS)
  }
}

function scrollToBottom(): void {
  if (!autoScroll.value) return
  void nextTick(() => {
    const el = logBox.value
    if (el) el.scrollTop = el.scrollHeight
  })
}

function onScroll(): void {
  const el = logBox.value
  if (!el) return
  autoScroll.value = el.scrollHeight - el.scrollTop - el.clientHeight < 24
}

function applyLogs(page: JobLogPage): void {
  logPage.value = { ...page, items: page.items ?? [] }
  scrollToBottom()
}

async function load(manual = false): Promise<void> {
  const source = { ...props.job }
  const seq = ++activeSeq
  if (manual) refreshing.value = true
  else if (!loaded) loading.value = true
  const beforeStatus = current.value.status
  const [detailResult, logResult] = await Promise.allSettled([
    fetchDetail(source),
    fetchLogs(source),
  ])
  if (seq !== activeSeq) return
  const issues: string[] = []
  if (detailResult.status === 'fulfilled') {
    const next = detailResult.value
    current.value = next
    if (next.status !== beforeStatus) emit('changed')
  } else {
    issues.push(`详情：${describeApiError(detailResult.reason)}`)
  }
  if (logResult.status === 'fulfilled') applyLogs(logResult.value)
  else issues.push(`日志：${describeApiError(logResult.reason)}`)
  error.value = issues.join('；')
  loaded = true
  loading.value = false
  refreshing.value = false
  syncTimer()
}

function refreshNow(): void {
  void load(true)
}

function onVisibility(): void {
  if (document.hidden) {
    stopTimer()
    return
  }
  if (isRunningJob(current.value)) {
    syncTimer()
    void load()
  }
}

function openPage(): void {
  emit('back')
  void router.push(jobPagePath(current.value))
}

watch(
  () => `${props.job.origin ?? 'node'}:${props.job.id}`,
  () => {
    activeSeq += 1
    stopTimer()
    loaded = false
    current.value = { ...props.job }
    logPage.value = { items: [] }
    error.value = ''
    loading.value = true
    refreshing.value = false
    autoScroll.value = true
    void load()
  },
)

onMounted(() => {
  document.addEventListener('visibilitychange', onVisibility)
  void load()
})

onBeforeUnmount(() => {
  activeSeq += 1
  document.removeEventListener('visibilitychange', onVisibility)
  stopTimer()
})
</script>

<template>
  <div class="job-detail">
    <div class="detail-top">
      <UiButton size="mini" type="text" @click="emit('back')">← 返回任务列表</UiButton>
      <UiButton size="mini" :loading="refreshing" @click="refreshNow">刷新</UiButton>
    </div>

    <header class="detail-head">
      <div class="detail-title-row">
        <h3 class="detail-title">{{ title }}</h3>
        <UiTag size="small" :color="statusColor(jobStatusTone(current.status))">
          {{ jobStatusLabel(current.status) }}
        </UiTag>
        <UiSpin v-if="loading" :size="14" />
      </div>
      <div class="progress-row">
        <UiProgress
          class="detail-progress"
          :percent="percent"
          :show-text="false"
          size="small"
        />
        <span class="detail-percent">{{ progressText }}</span>
      </div>
    </header>

    <UiAlert v-if="error" type="error" :closable="false" class="detail-error">
      {{ error }}
      <template #action>
        <UiButton size="mini" @click="refreshNow">重试</UiButton>
      </template>
    </UiAlert>

    <dl class="detail-meta">
      <div class="meta-row"><dt>任务 ID</dt><dd class="mono">{{ current.id }}</dd></div>
      <div class="meta-row"><dt>来源</dt><dd>{{ originText }}</dd></div>
      <div class="meta-row"><dt>目标</dt><dd class="mono">{{ current.target || '—' }}</dd></div>
      <div class="meta-row"><dt>状态</dt><dd>{{ jobStatusLabel(current.status) }}</dd></div>
      <div class="meta-row"><dt>进度</dt><dd>{{ progressText }}</dd></div>
      <div class="meta-row"><dt>触发</dt><dd>{{ current.trigger || '—' }}</dd></div>
      <div class="meta-row"><dt>版本</dt><dd class="mono">{{ versionText }}</dd></div>
      <div class="meta-row"><dt>创建时间</dt><dd>{{ formatJobTime(current.created_at) }}</dd></div>
      <div class="meta-row"><dt>开始时间</dt><dd>{{ formatJobTime(current.started_at) }}</dd></div>
      <div class="meta-row"><dt>结束时间</dt><dd>{{ formatJobTime(current.finished_at) }}</dd></div>
      <div class="meta-row"><dt>退出码</dt><dd>{{ exitCodeText }}</dd></div>
      <div class="meta-row" :class="{ 'is-error': isFailed }">
        <dt>消息</dt>
        <dd>{{ current.message || '—' }}</dd>
      </div>
    </dl>

    <section class="detail-logs" aria-labelledby="job-detail-logs-title">
      <div class="logs-head">
        <h4 id="job-detail-logs-title" class="logs-title">任务日志</h4>
        <UiTag size="small" color="gray">{{ logs.length }} 行</UiTag>
        <UiTag v-if="logPage.truncated" size="small" color="orange">较早日志已截断</UiTag>
        <UiButton class="logs-refresh" size="mini" :loading="refreshing" @click="refreshNow">
          刷新
        </UiButton>
      </div>
      <div
        ref="logBox"
        class="log-box"
        role="log"
        aria-live="polite"
        aria-label="任务日志"
        tabindex="0"
        @scroll="onScroll"
      >
        <UiSpin v-if="loading && !logs.length" class="log-loading" tip="正在读取任务日志…" />
        <p v-else-if="!logs.length" class="log-empty">暂无日志输出</p>
        <div
          v-for="line in logs"
          :key="line.seq"
          class="log-line"
          :class="[jobLogLevelClass(line.level), line.stream]"
        >
          <span v-if="line.ts" class="log-ts">{{ formatJobLogTime(line.ts) }}</span>
          <span v-if="line.level" class="log-level" :class="jobLogLevelClass(line.level)">
            {{ line.level }}
          </span>
          <span class="log-text">{{ line.line }}</span>
        </div>
      </div>
    </section>

    <div class="detail-actions">
      <UiButton size="small" @click="openPage">打开相关页面</UiButton>
    </div>
  </div>
</template>

<style scoped>
.job-detail {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
  min-width: 0;
}
.detail-top,
.detail-title-row,
.progress-row,
.logs-head,
.detail-actions {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}
.detail-top { justify-content: space-between; }
.detail-head {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  min-width: 0;
}
.detail-title-row { min-width: 0; }
.detail-title {
  flex: 1;
  min-width: 0;
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
  overflow-wrap: anywhere;
}
.progress-row { width: 100%; }
.detail-progress { flex: 1; min-width: 0; }
.detail-percent {
  flex: 0 0 auto;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  font-variant-numeric: tabular-nums;
}
.detail-error { margin: 0; }
.detail-meta {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(200px, 100%), 1fr));
  gap: var(--sp-8) var(--sp-12);
  margin: 0;
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-2);
}
.meta-row { display: flex; flex-direction: column; gap: var(--sp-4); min-width: 0; }
.meta-row dt {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
.meta-row dd {
  margin: 0;
  font-size: var(--fs-body);
  overflow-wrap: anywhere;
}
.meta-row.is-error dd {
  color: rgb(var(--danger-6));
}
.mono { font-family: var(--font-mono); font-size: var(--fs-hint); }
.detail-logs {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  min-width: 0;
}
.logs-head { flex-wrap: wrap; }
.logs-title { margin: 0; font-size: var(--fs-body); font-weight: 600; }
.logs-refresh { margin-left: auto; }
.log-box {
  min-height: var(--size-120);
  max-height: 45vh;
  overflow: auto;
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  line-height: 1.6;
}
.log-line {
  display: flex;
  gap: var(--sp-8);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.log-ts,
.log-level {
  flex: 0 0 auto;
  color: var(--color-text-3);
}
.log-line.is-error .log-level,
.log-line.is-error .log-text,
.log-line.stderr .log-text {
  color: rgb(var(--danger-6));
}
.log-line.is-warn .log-level,
.log-line.is-warn .log-text {
  color: rgb(var(--warning-6));
}
.log-text { min-width: 0; }
.log-empty,
.log-loading {
  margin: 0;
  padding: var(--sp-16);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  text-align: center;
}
</style>
