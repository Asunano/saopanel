// Pure shapes and labels for the job/alert tray. The composable owns the
// requests; this file owns the vocabulary so a job kind never guesses a route
// in two places.

export type JobOrigin = 'node' | 'panel'
export type JobStatusTone = 'success' | 'danger' | 'warning' | 'info' | 'neutral'

export interface ShellJob {
  id: string
  kind: string
  target: string
  dest?: string
  node: string
  status: string
  progress: number
  message?: string
  created_at: string
  started_at?: string
  finished_at?: string
  exit_code?: number
  from_version?: string
  trigger?: string
  origin?: JobOrigin
}

export interface ShellJobList {
  jobs: ShellJob[]
  count: number
}

export const ALERT_PAGE = '/monitor?tab=alerts&sub=events'

const RUNNING = new Set(['queued', 'starting', 'running'])

export function isRunningJob(job: ShellJob): boolean {
  return RUNNING.has(job.status)
}

export function isOpenAlert(alert: { status: string }): boolean {
  return alert.status !== 'closed'
}

export function jobKindLabel(kind: string): string {
  const labels: Record<string, string> = {
    backup: '备份',
    scan: '扫描',
    probe: '探测',
    app_install: '安装应用',
    app_uninstall: '卸载应用',
    app_start: '启动应用',
    app_stop: '停止应用',
    app_reload: '重载应用',
    'appstore.install': '安装应用',
    'appstore.upgrade': '升级应用',
    'appstore.start': '启动应用',
    'appstore.stop': '停止应用',
    'appstore.reload': '重载应用',
    'appstore.uninstall': '卸载应用',
    cron_run: '计划任务',
    site_backup: '站点备份',
    site_restore: '站点恢复',
    site_clone: '站点克隆',
    database_dump: '数据库导出',
    database_import: '数据库导入',
    panel_install: '安装面板',
    panel_update: '升级面板',
  }
  return labels[kind] ?? kind
}

export function jobStatusLabel(status: string): string {
  if (status === 'queued') return '排队中'
  if (status === 'starting') return '启动中'
  if (status === 'running') return '运行中'
  if (status === 'succeeded') return '成功'
  if (status === 'failed') return '失败'
  if (status === 'canceled' || status === 'cancelled') return '已取消'
  if (status === 'timeout') return '超时'
  if (status === 'interrupted') return '已中断'
  return status
}

export function jobStatusTone(status: string): JobStatusTone {
  switch (status) {
    case 'succeeded':
      return 'success'
    case 'failed':
      return 'danger'
    case 'timeout':
      return 'warning'
    case 'canceled':
    case 'cancelled':
    case 'interrupted':
      return 'neutral'
    case 'queued':
    case 'starting':
    case 'running':
      return 'info'
    default:
      return 'neutral'
  }
}

export function jobPagePath(job: Pick<ShellJob, 'kind'>): string {
  switch (job.kind) {
    case 'cron_run':
      return '/cron'
    case 'backup':
    case 'site_backup':
    case 'site_restore':
    case 'site_clone':
      return '/site'
    case 'database_dump':
    case 'database_import':
      return '/database'
    case 'scan':
      return '/security'
    case 'app_install':
    case 'app_uninstall':
    case 'app_start':
    case 'app_stop':
    case 'app_reload':
    case 'appstore.install':
    case 'appstore.upgrade':
    case 'appstore.start':
    case 'appstore.stop':
    case 'appstore.reload':
    case 'appstore.uninstall':
      return '/appstore'
    case 'probe':
      return '/system'
    case 'panel_install':
    case 'panel_update':
      return '/settings?tab=update'
    default:
      return '/dashboard'
  }
}
