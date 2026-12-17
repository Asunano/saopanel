<script setup lang="ts">
// Live progress for one panel update task. The panel restarts during the
// install, so a failed poll is treated as "waiting for the panel" until the
// recovery cap; a terminal task still wins once it is readable again.
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ApiError } from '../../../api'
import { describeApiError } from '../../../errors'
import { getInstallTask, getInstallTaskLogs, type InstallTask, type JobLogLine, type JobLogPage } from '../../../api/tasks'
import { formatJobLogTime, formatJobTime, jobLogLevelClass } from '../../../components/shell/jobDetailModel'
import { jobStatusLabel, jobStatusTone } from '../../../components/shell/notificationModel'
import { UiAlert, UiButton, UiProgress, UiSpin, UiTag, statusColor } from '../../../components/ui'

const props = defineProps<{ taskId: string; version: string; fromVersion?: string }>()
const emit = defineEmits<{ done: [task: InstallTask]; reload: []; close: []; retry: [] }>()

const POLL_MS = 1000
const OFFLINE_MAX_MS = 150_000
const NOT_FOUND_GRACE_MS = 10_000
const TERMINAL = new Set(['succeeded', 'failed', 'canceled', 'timeout'])
const task = ref<InstallTask | null>(null)
const logs = ref<JobLogLine[]>([])
const truncated = ref(false)
const offline = ref(false)
const offlineDetail = ref('')
const offlineSince = ref<number | null>(null)
const error = ref('')
const loading = ref(true)
const now = ref(Date.now())
const autoScroll = ref(true)
const logBox = ref<HTMLElement | null>(null)
let timer: ReturnType<typeof setTimeout> | undefined
let seq = 0
let finished = false
let notFoundSince: number | null = null
const status = computed(() => task.value?.status || 'queued')
const terminal = computed(() => TERMINAL.has(status.value))
const succeeded = computed(() => status.value === 'succeeded')
const failed = computed(() => ['failed', 'canceled', 'timeout'].includes(status.value))
const offlineSeconds = computed(() =>
  offlineSince.value === null ? 0 : Math.max(0, Math.floor((now.value - offlineSince.value) / 1000)),
)

function stopTimer(): void {
  if (timer === undefined) return
  clearTimeout(timer)
  timer = undefined
}
function schedule(): void {
  stopTimer()
  if (finished) return
  timer = setTimeout(() => { timer = undefined; void load() }, POLL_MS)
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
  if (el) autoScroll.value = el.scrollHeight - el.scrollTop - el.clientHeight < 24
}
function applyLogs(page: JobLogPage): void {
  logs.value = page.items ?? []
  truncated.value = page.truncated === true
  scrollToBottom()
}
function clearOffline(): void {
  offline.value = false
  offlineDetail.value = ''
  offlineSince.value = null
  notFoundSince = null
}

function handleFailure(reason: unknown): void {
  const ms = Date.now()
  const code = reason instanceof ApiError ? reason.status : 0
  if (code === 403) {
    finished = true
    stopTimer()
    clearOffline()
    error.value = describeApiError(reason, '无法读取更新任务')
    return
  }
  if (code === 404) {
    if (notFoundSince === null) notFoundSince = ms
    offline.value = true
    offlineDetail.value = '尚未找到任务记录，等待面板恢复…'
    if (ms - notFoundSince >= NOT_FOUND_GRACE_MS) {
      finished = true
      stopTimer()
      offline.value = false
      error.value = '找不到该更新任务（可能尚未写入或已被清理）'
    } else schedule()
    return
  }
  if (offlineSince.value === null) offlineSince.value = ms
  offline.value = true
  offlineDetail.value = describeApiError(reason, '读取更新任务失败')
  if (ms - offlineSince.value >= OFFLINE_MAX_MS) {
    finished = true
    stopTimer()
    offline.value = false
    error.value = '等待面板恢复超时，请稍后重试'
  } else schedule()
}
async function load(): Promise<void> {
  if (finished) return
  const id = props.taskId
  const requestSeq = ++seq
  // Task and logs settle independently: one failed read keeps the other
  // result, and a failed task read still retries the pair.
  const [taskResult, logResult] = await Promise.allSettled([
    getInstallTask(id),
    getInstallTaskLogs(id, 1000),
  ])
  if (requestSeq !== seq || finished || id !== props.taskId) return
  now.value = Date.now()
  loading.value = false
  if (logResult.status === 'fulfilled') applyLogs(logResult.value)
  if (taskResult.status !== 'fulfilled') return handleFailure(taskResult.reason)
  const next = taskResult.value
  task.value = next
  clearOffline()
  error.value = ''
  if (TERMINAL.has(next.status)) {
    finished = true
    stopTimer()
    emit('done', next)
    window.dispatchEvent(new Event('saopanel:tasks-refresh'))
    return
  }
  schedule()
}
function reset(): void {
  stopTimer()
  seq += 1
  finished = false
  clearOffline()
  error.value = ''
  task.value = null
  logs.value = []
  truncated.value = false
  loading.value = true
  autoScroll.value = true
  void load()
}
function retryPolling(): void {
  stopTimer()
  seq += 1
  finished = false
  clearOffline()
  error.value = ''
  loading.value = !task.value
  void load()
}
watch(() => props.taskId, reset)
onMounted(reset)
onBeforeUnmount(() => { finished = true; seq += 1; stopTimer() })
</script>

<template>
  <div class="update-progress">
    <div class="top">
      <div class="version-flow">
        v{{ fromVersion || task?.from_version || '—' }} → v{{ version || task?.target || '—' }}
      </div>
      <UiSpin v-if="loading && !task" :size="14" aria-label="正在读取更新任务" />
      <UiTag v-if="task" size="small" :color="statusColor(jobStatusTone(task.status))">
        {{ jobStatusLabel(task.status) }}
      </UiTag>
      <UiTag v-else size="small" color="gray">—</UiTag>
    </div>

    <div class="progress-row">
      <UiProgress
        class="progress-bar"
        :percent="(task?.progress ?? 0) / 100"
        :show-text="false"
        size="small"
      />
      <span class="percent">{{ task?.progress ?? 0 }}%</span>
    </div>
    <p v-if="task?.message" class="current-message">{{ task.message }}</p>

    <UiAlert v-if="error" type="error" title="无法读取更新任务" :closable="false" class="alert">
      {{ error }}
      <template #action>
        <UiButton size="mini" @click="retryPolling">重试</UiButton>
      </template>
    </UiAlert>

    <UiAlert
      v-if="offline"
      type="warning"
      title="面板正在重启，等待恢复…"
      :closable="false"
      class="alert"
    >
      正在等待重新连接，已等待 {{ offlineSeconds }} 秒。{{ offlineDetail }}
    </UiAlert>

    <UiAlert v-if="succeeded" type="success" title="更新成功" :closable="false" class="alert">
      更新完成，面板已升级到 v{{ version || task?.target || '—' }}。
    </UiAlert>

    <UiAlert
      v-if="failed"
      type="error"
      :title="status === 'canceled' ? '更新已取消' : status === 'timeout' ? '更新超时' : '更新失败'"
      :closable="false"
      class="alert"
    >
      {{ task?.message || '安装器未返回详细消息' }}
      <span v-if="task?.exit_code !== undefined && task?.exit_code !== null">
        （退出码 {{ task.exit_code }}）
      </span>
    </UiAlert>

    <dl class="progress-meta">
      <div class="meta-row"><dt>任务 ID</dt><dd class="mono">{{ task?.id || taskId }}</dd></div>
      <div class="meta-row"><dt>状态</dt><dd>{{ task ? jobStatusLabel(task.status) : '—' }}</dd></div>
      <div class="meta-row"><dt>进度</dt><dd>{{ task?.progress ?? 0 }}%</dd></div>
      <div class="meta-row"><dt>开始时间</dt><dd>{{ formatJobTime(task?.started_at) }}</dd></div>
      <div class="meta-row"><dt>结束时间</dt><dd>{{ formatJobTime(task?.finished_at) }}</dd></div>
      <div class="meta-row"><dt>退出码</dt><dd>{{ task?.exit_code ?? '—' }}</dd></div>
      <div class="meta-row"><dt>更新源</dt><dd>{{ task?.trigger || '—' }}</dd></div>
      <div class="meta-row"><dt>消息</dt><dd>{{ task?.message || '—' }}</dd></div>
    </dl>

    <section class="logs" aria-labelledby="update-logs-title">
      <div class="logs-head">
        <h4 id="update-logs-title" class="logs-title">安装日志</h4>
        <UiTag size="small" color="gray">{{ logs.length }} 行</UiTag>
        <UiTag v-if="truncated" size="small" color="orange">较早日志已截断</UiTag>
      </div>
      <div
        ref="logBox"
        class="log-box"
        role="log"
        aria-live="polite"
        aria-label="安装日志"
        tabindex="0"
        @scroll="onScroll"
      >
        <div v-if="!logs.length && !terminal && !error" class="log-empty">
          <UiSpin :size="14" />
          <span>等待安装器输出日志…</span>
        </div>
        <p v-else-if="!logs.length" class="log-empty">暂无日志输出</p>
        <div
          v-for="line in logs"
          :key="line.seq"
          class="log-line"
          :class="jobLogLevelClass(line.level)"
        >
          <span v-if="line.ts" class="log-ts">{{ formatJobLogTime(line.ts) }}</span>
          <span v-if="line.level" class="log-level">{{ line.level }}</span>
          <span class="log-text">{{ line.line }}</span>
        </div>
      </div>
    </section>

    <div v-if="succeeded || failed" class="actions">
      <template v-if="succeeded">
        <UiButton type="primary" @click="emit('reload')">刷新页面</UiButton>
        <UiButton @click="emit('close')">关闭</UiButton>
      </template>
      <template v-else>
        <UiButton type="primary" @click="emit('retry')">重新检查更新</UiButton>
        <UiButton @click="emit('close')">关闭</UiButton>
      </template>
    </div>

    <div v-else-if="!error && !terminal && (!!task || offline)" class="background">
      <p class="hint">可在后台继续，关闭弹窗后可在通知与任务查看。</p>
      <UiButton size="small" @click="emit('close')">后台运行</UiButton>
    </div>
  </div>
</template>

<style scoped src="./UpdateProgress.css"></style>
