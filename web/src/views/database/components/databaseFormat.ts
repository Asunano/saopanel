import type { DatabaseServer, ServerDatabaseBackup } from '../../../api/database'

export function charsetFor(server: DatabaseServer): string {
  return server.engine === 'postgres' ? 'UTF8' : 'utf8mb4'
}

export function stateLabel(state: string): string {
  if (!state) return '—'
  if (state === 'ready' || state === 'online' || state === 'running') return '可用'
  if (state === 'stale') return '目录过期'
  return state
}

export function stateTone(state: string): 'success' | 'warning' | 'neutral' {
  if (state === 'ready' || state === 'online' || state === 'running') return 'success'
  if (state === 'stale') return 'warning'
  return 'neutral'
}

export function size(bytes: number): string {
  if (!bytes) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / 1024 / 1024).toFixed(1)} MiB`
  return `${(bytes / 1024 / 1024 / 1024).toFixed(2)} GiB`
}

/** The engine product name the program card shows. */
export function engineLabel(engine: string): string {
  if (engine === 'mariadb' || engine === 'mysql') return 'MariaDB'
  if (engine === 'postgresql' || engine === 'postgres') return 'PostgreSQL'
  if (engine === 'sqlite') return 'SQLite'
  return engine
}

/** Application lifecycle words from the install ledger. */
export function programStateLabel(state: string): string {
  switch (state) {
    case 'running':
      return '运行中'
    case 'stopped':
      return '已停止'
    case 'installing':
      return '安装中'
    case 'removing':
      return '卸载中'
    case 'failed':
      return '失败'
    case 'not_installed':
      return '未安装'
    default:
      return state || '未知'
  }
}

export function programStateTone(state: string): 'success' | 'warning' | 'danger' | 'neutral' {
  if (state === 'running') return 'success'
  if (state === 'installing' || state === 'removing' || state === 'stopped') return 'warning'
  if (state === 'failed') return 'danger'
  return 'neutral'
}

/** A human duration for the program's approximate uptime. */
export function duration(seconds: number): string {
  if (!seconds || seconds <= 0) return '—'
  const days = Math.floor(seconds / 86400)
  const hours = Math.floor((seconds % 86400) / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  if (days > 0) return `${days} 天 ${hours} 小时`
  if (hours > 0) return `${hours} 小时 ${minutes} 分`
  return `${Math.max(1, minutes)} 分`
}

/** A backup row reports a job state, not the schema catalogue's state. */
const BACKUP_STATE_LABELS: Record<string, string> = {
  queued: '排队中',
  running: '执行中',
  ready: '可用',
  failed: '失败',
  canceled: '已取消',
  missing: '文件缺失',
}

export function backupStateLabel(state: string): string {
  return BACKUP_STATE_LABELS[state] ?? state
}

export function backupStateTone(
  state: string,
): 'success' | 'warning' | 'danger' | 'info' | 'neutral' {
  if (state === 'ready') return 'success'
  if (state === 'running') return 'info'
  if (state === 'queued') return 'warning'
  if (state === 'failed' || state === 'missing') return 'danger'
  return 'neutral'
}

/** The catalogue id addresses a backup; a legacy row falls back to its name. */
export function backupRowKey(row: ServerDatabaseBackup): string {
  return row.id ?? row.backup_name
}

export function timeLabel(value: string): string {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString()
}
