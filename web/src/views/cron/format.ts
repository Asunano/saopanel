// Table columns and display strings for the cron page. They live here so the
// view stays inside its size budget and the mapping stays in one place: the
// status words appear in the table, in the history dialog and in the toast.

import type { CronTask, TaskType } from '../../api/cron'
import type { StatusTone } from '../../components/ui'

export interface CronColumn {
  title: string
  dataIndex: string
  slotName: string
  width?: number
}

export const columns: CronColumn[] = [
  { title: '任务', dataIndex: 'name', slotName: 'name', width: 230 },
  { title: '类型', dataIndex: 'type', slotName: 'type', width: 80 },
  { title: '表达式', dataIndex: 'expr', slotName: 'expr', width: 92 },
  { title: '上次结果', dataIndex: 'last_status', slotName: 'last', width: 170 },
  { title: '上次执行', dataIndex: 'last_run_at', slotName: 'lastRun', width: 120 },
  { title: '下次运行', dataIndex: 'next_run', slotName: 'next', width: 100 },
  { title: '启用', dataIndex: 'enabled', slotName: 'enabled', width: 60 },
  { title: '操作', dataIndex: 'id', slotName: 'actions', width: 100 },
]

// A phone keeps the task identity, its latest result and the two row actions.
// Type and schedule remain available in the task sheet and run history.
export const mobileColumns: CronColumn[] = [
  { title: '任务', dataIndex: 'name', slotName: 'name', width: 96 },
  { title: '状态', dataIndex: 'last_status', slotName: 'last', width: 80 },
  { title: '操作', dataIndex: 'id', slotName: 'actions', width: 80 },
]

export const statusText: Record<string, string> = {
  queued: '排队中',
  starting: '启动中',
  running: '运行中',
  submitted: '已提交',
  skipped_overlap: '上次未结束，已跳过',
  missed: '错过窗口',
  succeeded: '成功',
  failed: '失败',
  timeout: '超时',
  canceled: '已取消',
}

export function statusShort(status: string): string {
  if (status === 'skipped_overlap') return '已跳过'
  if (status === 'missed') return '错过'
  if (status === 'submitted') return '已提交'
  if (status === 'starting') return '启动中'
  return statusText[status] ?? status
}

export const when = (iso?: string) => (iso ? new Date(iso).toLocaleString() : '—')

export const nextWhen = (iso?: string) => {
  if (!iso) return '—'
  const at = new Date(iso)
  if (Number.isNaN(at.getTime())) return iso
  return at.toLocaleString('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}

export function lastRunWhen(epoch?: number): string {
  if (!epoch || epoch <= 0) return '—'
  const value = new Date(epoch > 1e12 ? epoch : epoch * 1000)
  if (Number.isNaN(value.getTime())) return '—'
  return value.toLocaleString('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}

export const typeText: Record<TaskType, string> = {
  shell: 'Shell',
  backup: '备份',
  url: 'URL 检查',
  log: '日志清理',
  database_backup: '数据库备份',
}

export const typeToneMap: Record<TaskType, StatusTone> = {
  shell: 'neutral',
  backup: 'info',
  url: 'success',
  log: 'warning',
  database_backup: 'info',
}

export function typeLabel(type: string): string {
  return typeText[type as TaskType] ?? type
}

export function typeTone(type: string): StatusTone {
  return typeToneMap[type as TaskType] ?? 'neutral'
}

export function statusTone(status: string): StatusTone {
  if (status === 'succeeded') return 'success'
  if (status === 'failed' || status === 'timeout') return 'danger'
  if (status === 'running' || status === 'queued' || status === 'starting') return 'info'
  return 'warning'
}

export function durationText(ms?: number): string {
  if (!ms || ms <= 0) return ''
  if (ms < 1000) return `${ms}ms`
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`
  return `${Math.floor(ms / 60_000)}m${Math.round((ms % 60_000) / 1000)}s`
}

// taskSummary is the one-line body under the name: what this task actually
// does, without opening it.
export function taskSummary(task: CronTask): string {
  switch (task.type) {
    case 'backup':
      return `${task.params?.source ?? ''} → ${task.params?.dest ?? ''}`
    case 'url':
      return `${task.params?.method ?? 'GET'} ${task.params?.url ?? ''}`
    case 'log':
      return `${task.params?.path ?? ''} / ${task.params?.pattern ?? ''}`
    default:
      return task.command
  }
}
