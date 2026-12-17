// One poller for the topbar tray: node jobs from the agent v1 BFF, panel
// installer/upgrader history from /api/install-tasks and unclosed alerts from
// the monitor module. Polling is paused while the document is hidden and the
// interval is deliberately slow; this is a badge, not a metric dashboard.

import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { request } from '../api'
import { describeApiError } from '../errors'
import { describeMonitorError, listEvents, type AlertEvent } from '../api/monitor'
import { listInstallTasks, type InstallTask } from '../api/tasks'
import {
  isOpenAlert,
  isRunningJob,
  type ShellJob,
} from '../components/shell/notificationModel'

export const SHELL_POLL_MS = 30_000

function messageOf(error: unknown): string {
  return describeApiError(error)
}

interface NodeJob {
  id: string
  kind: string
  target: string
  node_id: string
  status: string
  progress: number
  message?: string
  exit_code?: number
  created_at: string
  started_at?: string
  finished_at?: string
}

interface NodeJobList {
  ok: boolean
  data: { items: NodeJob[]; has_more: boolean }
  error?: { code?: string; message?: string }
}

async function listNodeJobs(): Promise<ShellJob[]> {
  const body = await request<NodeJobList>('/api/v1/jobs?limit=50', {}, 15_000)
  if (body.ok !== true) throw new Error(body.error?.message || '无法读取节点任务')
  return (body.data.items ?? []).map((job) => ({
    id: job.id,
    kind: job.kind,
    target: job.target,
    node: job.node_id,
    status: job.status,
    progress: job.progress ?? 0,
    message: job.message,
    created_at: job.created_at,
    started_at: job.started_at,
    finished_at: job.finished_at,
    exit_code: job.exit_code,
    origin: 'node',
  }))
}

function panelJob(task: InstallTask): ShellJob {
  return {
    id: task.id,
    kind: task.kind,
    target: task.target,
    node: task.node_id,
    status: task.status,
    progress: task.progress ?? 0,
    message: task.message,
    created_at: task.created_at,
    started_at: task.started_at,
    finished_at: task.finished_at,
    exit_code: task.exit_code,
    from_version: task.from_version,
    trigger: task.trigger,
    origin: 'panel',
  }
}

function createdTime(job: ShellJob): number {
  if (!job.created_at) return -Infinity
  const time = Date.parse(job.created_at)
  return Number.isNaN(time) ? -Infinity : time
}

function sortJobs(jobs: ShellJob[]): ShellJob[] {
  return jobs.sort((a, b) => {
    const left = createdTime(a)
    const right = createdTime(b)
    if (left === right) return 0
    return right > left ? 1 : -1
  })
}

export function useShellActivity() {
  const jobs = ref<ShellJob[]>([])
  const alerts = ref<AlertEvent[]>([])
  const loading = ref(true)
  const refreshing = ref(false)
  const error = ref('')
  const refreshedAt = ref(0)
  let nodeJobs: ShellJob[] = []
  let panelJobs: ShellJob[] = []
  let timer: ReturnType<typeof setInterval> | undefined
  let inFlight = false

  const runningJobs = computed(() => jobs.value.filter(isRunningJob))
  const recentJobs = computed(() =>
    jobs.value.filter((job) => !isRunningJob(job)).slice(0, 20),
  )
  const allOpenAlerts = computed(() =>
    alerts.value
      .filter(isOpenAlert)
      .slice()
      .sort((a, b) => b.updated_at - a.updated_at)
  )
  const openAlerts = computed(() => allOpenAlerts.value.slice(0, 8))
  const openAlertCount = computed(() => allOpenAlerts.value.length)
  const badgeCount = computed(() => runningJobs.value.length + openAlertCount.value)
  const lastUpdated = computed(() =>
    refreshedAt.value
      ? new Date(refreshedAt.value * 1000).toLocaleTimeString('zh-CN', { hour12: false })
      : '',
  )

  async function refresh(): Promise<void> {
    if (inFlight) return
    inFlight = true
    refreshing.value = true
    if (!jobs.value.length && !alerts.value.length) loading.value = true
    const results = await Promise.allSettled([
      listNodeJobs(),
      listInstallTasks(20),
      listEvents('all', '', 100),
    ])
    const issues: string[] = []
    if (results[0].status === 'fulfilled') {
      nodeJobs = results[0].value
    } else {
      issues.push(`任务：${messageOf(results[0].reason)}`)
    }
    if (results[1].status === 'fulfilled') {
      panelJobs = results[1].value.map(panelJob)
    } else {
      issues.push(`面板任务：${messageOf(results[1].reason)}`)
    }
    if (results[2].status === 'fulfilled') {
      alerts.value = results[2].value
    } else {
      issues.push(`告警：${describeMonitorError(results[2].reason)}`)
    }
    jobs.value = sortJobs([...nodeJobs, ...panelJobs])
    error.value = issues.join('；')
    refreshedAt.value = Math.floor(Date.now() / 1000)
    loading.value = false
    refreshing.value = false
    inFlight = false
  }

  function stopTimer(): void {
    if (timer !== undefined) {
      clearInterval(timer)
      timer = undefined
    }
  }

  function startTimer(): void {
    stopTimer()
    if (!document.hidden) timer = setInterval(() => void refresh(), SHELL_POLL_MS)
  }

  function onVisibility(): void {
    if (document.hidden) {
      stopTimer()
      return
    }
    startTimer()
    void refresh()
  }

  function onTasksRefresh(): void {
    void refresh()
  }

  onMounted(() => {
    document.addEventListener('visibilitychange', onVisibility)
    window.addEventListener('saopanel:tasks-refresh', onTasksRefresh)
    startTimer()
    void refresh()
  })

  onBeforeUnmount(() => {
    document.removeEventListener('visibilitychange', onVisibility)
    window.removeEventListener('saopanel:tasks-refresh', onTasksRefresh)
    stopTimer()
  })

  return {
    runningJobs,
    recentJobs,
    openAlerts,
    openAlertCount,
    badgeCount,
    loading,
    refreshing,
    error,
    lastUpdated,
    refresh,
  }
}
