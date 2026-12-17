// Pure shape/formatting helpers for ShellJobDetail. Keeping them out of the
// SFC leaves the component inside the script-size budget and makes the merge
// rules testable without a DOM.

import type { InstallTask, NodeJob } from '../../api/tasks'
import type { ShellJob } from './notificationModel'

export function mergeInstallTask(task: InstallTask, base: ShellJob): ShellJob {
  return {
    ...base,
    id: task.id,
    kind: task.kind,
    target: task.target || base.target,
    node: task.node_id || base.node,
    status: task.status,
    progress: task.progress ?? base.progress,
    message: task.message ?? base.message,
    created_at: task.created_at || base.created_at,
    started_at: task.started_at ?? base.started_at,
    finished_at: task.finished_at ?? base.finished_at,
    exit_code: task.exit_code ?? base.exit_code,
    from_version: task.from_version ?? base.from_version,
    trigger: task.trigger ?? base.trigger,
    origin: 'panel',
  }
}

export function mergeNodeJob(job: NodeJob, base: ShellJob): ShellJob {
  return {
    ...base,
    id: job.id,
    kind: job.kind,
    target: job.target || base.target,
    node: job.node_id || base.node,
    status: job.status,
    progress: job.progress ?? base.progress,
    message: job.message ?? base.message,
    created_at: job.created_at || base.created_at,
    started_at: job.started_at ?? base.started_at,
    finished_at: job.finished_at ?? base.finished_at,
    exit_code: job.exit_code ?? base.exit_code,
    origin: 'node',
  }
}

export function formatJobTime(value?: string): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString('zh-CN', { hour12: false })
}

export function formatJobLogTime(value?: string): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleTimeString('zh-CN', { hour12: false })
}

export function jobLogLevelClass(level?: string): string {
  if (level === 'error') return 'is-error'
  if (level === 'warn' || level === 'warning') return 'is-warn'
  return ''
}

export function jobOriginText(job: ShellJob): string {
  return job.origin === 'panel' ? '面板' : `节点：${job.node || '未指定'}`
}

export function jobVersionText(job: ShellJob): string {
  if (job.origin === 'panel') {
    return job.from_version ? `${job.from_version} → ${job.target || '—'}` : job.target || '—'
  }
  return job.target || '—'
}

export function jobExitCodeText(job: ShellJob): string {
  return job.exit_code === undefined || job.exit_code === null ? '—' : String(job.exit_code)
}
